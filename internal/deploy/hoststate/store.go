// Package hoststate keeps private deployment recovery data on the target Docker host.
package hoststate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"goforj.dev/internal/compose"
)

const helperImage = "alpine@sha256:469c9ea410b9215eaee7976ba6c0639039b444be8e5d638f7abbada189971eb2"

// maxState accommodates active and pending settings, including two sets
// of override files and the JSON encoding of their binary content.
const maxState = 48 << 20
const maxBlob = int64(8 << 30)
const stateLabel = "dev.goforj.deploy.state"
const projectLabel = "dev.goforj.deploy.project"

var projectName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,127}$`)
var blobDigest = regexp.MustCompile(`^[a-f0-9]{64}$`)

// ErrCleanupUnconfirmed requires retaining the host lock until helper removal is confirmed.
var ErrCleanupUnconfirmed = errors.New("deployment state helper cleanup could not be confirmed; retain the deployment host lock")

// Store addresses one Compose project's private volume through its selected daemon.
// Callers must hold the deployment host lock when changing state or pruning blobs.
type Store struct {
	Project string
	Args    []string
}

// volume verifies ownership without implicitly provisioning volumes on reads.
func (s Store) volume(ctx context.Context, create bool) (bool, error) {
	if !projectName.MatchString(s.Project) {
		return false, errors.New("invalid deployment state project")
	}
	name := "forj-deploy-state-" + s.Project
	output, err := s.volumeLabels(ctx, name)
	if err != nil {
		return false, err
	}
	if output == "" {
		if !create {
			return false, nil
		}
		if err := compose.Docker(ctx, s.Args, "volume", "create", "--label", stateLabel+"=1", "--label", projectLabel+"="+s.Project, name).Run(); err != nil {
			return false, errors.New("create deployment state volume failed")
		}
		output, err = s.volumeLabels(ctx, name)
		if err != nil {
			return false, err
		}
	}
	if output != name+"|1|"+s.Project {
		return false, errors.New("deployment state volume ownership mismatch")
	}
	return true, nil
}

// volumeLabels reads existence and ownership in a single Docker round trip.
func (s Store) volumeLabels(ctx context.Context, name string) (string, error) {
	output, err := compose.Docker(ctx, s.Args, "volume", "ls", "--filter", "name=^"+name+"$", "--format", `{{.Name}}|{{.Label "dev.goforj.deploy.state"}}|{{.Label "dev.goforj.deploy.project"}}`).Output()
	if err != nil {
		return "", errors.New("list deployment state volume failed")
	}
	return strings.TrimSpace(string(output)), nil
}

// readHelper mounts recovery data read-only for queries and downloads.
func (s Store) readHelper(ctx context.Context, input io.Reader, output io.Writer, script string, args ...string) error {
	return s.runHelper(ctx, true, input, output, script, args...)
}

// helper isolates private data from networking, daemon logs, and the image filesystem.
func (s Store) helper(ctx context.Context, input io.Reader, output io.Writer, script string, args ...string) error {
	return s.runHelper(ctx, false, input, output, script, args...)
}

// runHelper leaves image provisioning to Docker and keeps payloads off logs and arguments.
func (s Store) runHelper(ctx context.Context, readonly bool, input io.Reader, output io.Writer, script string, args ...string) (result error) {
	mount := "type=volume,src=forj-deploy-state-" + s.Project + ",dst=/state"
	if readonly {
		mount += ",readonly"
	}

	// Creation must finish before cancellation can trigger cleanup: otherwise a
	// delayed daemon response could create a helper after its cleanup already ran.
	command := []string{"create", "--pull=missing", "--network=none", "--log-driver=none", "--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges", "-i", "--mount", mount, helperImage, "sh", "-eu", "-c", "umask 077\n" + script, "hoststate"}
	if readonly {
		command[0] = "run"
		command = append(command[:1], append([]string{"--rm"}, command[1:]...)...)
		cmd := compose.Docker(ctx, s.Args, append(command, args...)...)
		cmd.Stdin, cmd.Stdout = input, output
		if err := cmd.Run(); err != nil {
			return errors.New("read deployment state helper failed; check Docker access, data integrity, and pinned Alpine image availability")
		}
		return nil
	}
	creation, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
	defer cancel()
	created, err := compose.Docker(creation, s.Args, append(command, args...)...).Output()
	if err != nil {
		return errors.New("create deployment state helper failed; registry access to the pinned Alpine image is required on first use")
	}
	id := strings.TrimSpace(string(created))
	if !blobDigest.MatchString(id) {
		return ErrCleanupUnconfirmed
	}
	var once sync.Once
	var cleanupErr error
	cleanup := func() error {
		once.Do(func() { cleanupErr = s.removeHelper(ctx, id) })
		return cleanupErr
	}
	defer func() {
		if err := cleanup(); err != nil {
			result = errors.Join(result, err)
		}
	}()
	cmd := compose.Docker(ctx, s.Args, "start", "--attach", "--interactive", id)
	cmd.Stdin, cmd.Stdout = input, output
	// CommandContext waits for Cancel to finish before Run returns, so callers
	// cannot release their host lock while this helper can still change state.
	cmd.Cancel = func() error {
		err := cleanup()
		_ = cmd.Process.Kill()
		return err
	}
	if err := cmd.Run(); err != nil {
		return errors.New("deployment state helper failed; check Docker access and data integrity")
	}
	return nil
}

// removeHelper confirms the exact helper is gone before its caller can unlock.
func (s Store) removeHelper(ctx context.Context, id string) error {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if err := compose.Docker(cleanup, s.Args, "rm", "--force", id).Run(); err == nil {
		return nil
	}
	output, err := compose.Docker(cleanup, s.Args, "ps", "--all", "--filter", "id="+id, "--format", "{{.ID}}").Output()
	if err != nil || len(bytes.TrimSpace(output)) != 0 {
		return ErrCleanupUnconfirmed
	}
	return nil
}

// Load returns verified private state, or nil when no state has been saved.
func (s Store) Load(ctx context.Context) ([]byte, error) {
	exists, err := s.volume(ctx, false)
	if err != nil || !exists {
		return nil, err
	}
	var output bytes.Buffer
	err = s.readHelper(ctx, nil, &boundedWriter{writer: &output, remaining: maxState + 256}, `test ! -L /state/state.json
if [ ! -e /state/state.json ]; then exit 0; fi
test -f /state/state.json
printf "present\n"
test "$(stat -c %s /state/state.json)" -le "$1"
cat /state/state.json`, strconv.Itoa(maxState+128))
	if err != nil {
		return nil, err
	}
	if output.Len() == 0 {
		return nil, nil
	}
	payload, ok := bytes.CutPrefix(output.Bytes(), []byte("present\n"))
	if !ok {
		return nil, errors.New("invalid deployment state response")
	}
	header, data, ok := bytes.Cut(payload, []byte("\n"))
	parts := strings.Fields(string(header))
	if !ok || len(parts) != 2 || !blobDigest.MatchString(parts[1]) {
		return nil, errors.New("invalid deployment state header")
	}
	size, err := strconv.Atoi(parts[0])
	if err != nil || size != len(data) || size > maxState {
		return nil, errors.New("invalid deployment state size")
	}
	digest := sha256.Sum256(data)
	if hex.EncodeToString(digest[:]) != parts[1] {
		return nil, errors.New("deployment state checksum mismatch")
	}
	return data, nil
}

// stateWriteScript commits only a complete, checksum-verified stream.
var stateWriteScript = strings.ReplaceAll(`chmod 700 /state
test ! -L /state/state.json
tmp=$(mktemp /state/.state.XXXXXX)
trap 'rm -f "$tmp" "$tmp.data"' EXIT HUP INT TERM
IFS=' ' read -r size digest
case "$size" in ''|*[!0-9]*) exit 1;; esac
test "$size" -le MAX_STATE
dd iflag=fullblock of="$tmp.data" bs=65536 count=$((size / 65536 + 1)) 2>/dev/null
test "$(stat -c %s "$tmp.data")" = "$size"
test "$(sha256sum "$tmp.data" | cut -d ' ' -f 1)" = "$digest"
printf '%s %s\n' "$size" "$digest" > "$tmp"
cat "$tmp.data" >> "$tmp"
chmod 600 "$tmp"
sync "$tmp"
mv -f "$tmp" /state/state.json
sync /state`, "MAX_STATE", strconv.Itoa(maxState))

// Save atomically replaces state after checking the complete transferred payload.
func (s Store) Save(ctx context.Context, data []byte) error {
	if len(data) > maxState {
		return errors.New("deployment state exceeds size limit")
	}
	if _, err := s.volume(ctx, true); err != nil {
		return err
	}
	digest := sha256.Sum256(data)
	header := fmt.Sprintf("%d %x\n", len(data), digest)
	return s.helper(ctx, io.MultiReader(strings.NewReader(header), bytes.NewReader(data)), nil, stateWriteScript)
}

// Put streams a verified local blob only when the same verified content is absent.
func (s Store) Put(ctx context.Context, digest, path string) error {
	return s.PutAll(ctx, map[string]string{digest: path})
}

// PutAll verifies existing content in one read-only helper and uploads only missing
// digests sequentially. Corrupt existing content fails before any upload begins.
func (s Store) PutAll(ctx context.Context, sources map[string]string) error {
	digests := make([]string, 0, len(sources))
	for digest := range sources {
		if !blobDigest.MatchString(digest) {
			return errors.New("invalid deployment blob digest")
		}
		digests = append(digests, digest)
	}
	if len(digests) == 0 {
		return nil
	}
	slices.Sort(digests)
	if _, err := s.volume(ctx, true); err != nil {
		return err
	}
	var output bytes.Buffer
	if err := s.readHelper(ctx, strings.NewReader(strings.Join(digests, "\n")+"\n"), &boundedWriter{writer: &output, remaining: int64(len(digests)) * 65}, `test ! -L /state/blobs
if [ -e /state/blobs ]; then test -d /state/blobs; fi
`+digestLoop(`
 p=/state/blobs/$digest
 test ! -L "$p"
 if [ -e "$p" ]; then
  test -f "$p"
  test "$(stat -c %s "$p")" -le 8589934592
  test "$(sha256sum "$p" | cut -d ' ' -f 1)" = "$digest"
 else
  printf '%s\n' "$digest"
 fi`), strconv.Itoa(len(digests))); err != nil {
		return err
	}
	if output.Len() == 0 {
		return nil
	}
	missing := strings.Split(strings.TrimSuffix(output.String(), "\n"), "\n")
	for i, digest := range missing {
		if _, ok := sources[digest]; !ok || (i > 0 && missing[i-1] >= digest) {
			return errors.New("invalid deployment blob response")
		}
	}
	for _, digest := range missing {
		if err := s.putMissing(ctx, digest, sources[digest]); err != nil {
			return err
		}
	}
	return nil
}

// putMissing atomically publishes a checksum-verified blob under the host lock.
func (s Store) putMissing(ctx context.Context, digest, path string) error {
	sourceInfo, err := os.Lstat(path)
	if err != nil || !sourceInfo.Mode().IsRegular() {
		return errors.New("invalid deployment blob source")
	}
	file, err := os.Open(path)
	if err != nil {
		return errors.New("open deployment blob failed")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxBlob {
		return errors.New("invalid deployment blob file")
	}
	return s.helper(ctx, io.LimitReader(file, maxBlob+1), nil, `chmod 700 /state
test ! -L /state/blobs
mkdir -p /state/blobs
chmod 700 /state/blobs
test ! -L /state/blobs/$1
tmp=$(mktemp /state/blobs/.blob.XXXXXX)
trap 'rm -f "$tmp"' EXIT HUP INT TERM
dd iflag=fullblock of="$tmp" bs=65536 count=131073 2>/dev/null
test "$(stat -c %s "$tmp")" = "$2"
test "$(sha256sum "$tmp" | cut -d ' ' -f 1)" = "$1"
chmod 600 "$tmp"
sync "$tmp"
mv -f "$tmp" /state/blobs/$1
sync /state/blobs`, digest, strconv.FormatInt(info.Size(), 10))
}

// Get verifies a streamed blob before atomically replacing the local destination.
func (s Store) Get(ctx context.Context, digest, path string) error {
	if !blobDigest.MatchString(digest) {
		return errors.New("invalid deployment blob digest")
	}
	exists, err := s.volume(ctx, false)
	if err != nil {
		return err
	}
	if !exists {
		return errors.New("deployment blob is absent")
	}
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return errors.New("deployment blob destination is a symlink")
	} else if err != nil && !os.IsNotExist(err) {
		return errors.New("inspect deployment blob destination failed")
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".forj-blob-*")
	if err != nil {
		return errors.New("create deployment blob destination failed")
	}
	defer os.Remove(file.Name())
	defer file.Close()
	hash := sha256.New()
	writer := &boundedWriter{writer: io.MultiWriter(file, hash), remaining: maxBlob}
	err = s.readHelper(ctx, nil, writer, `test ! -L /state/blobs
test -d /state/blobs
p=/state/blobs/$1
test ! -L "$p"
test -f "$p"
test "$(stat -c %s "$p")" -le 8589934592
dd iflag=fullblock if="$p" bs=65536 count=131073 2>/dev/null`, digest)
	if err != nil {
		return err
	}
	if hex.EncodeToString(hash.Sum(nil)) != digest {
		return errors.New("deployment blob checksum mismatch")
	}
	if file.Sync() != nil || file.Close() != nil {
		return errors.New("flush deployment blob destination failed")
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return errors.New("replace deployment blob destination failed")
	}
	return nil
}

// boundedWriter limits host output before it can fill the local filesystem.
type boundedWriter struct {
	writer    io.Writer
	remaining int64
}

// Write refuses bytes beyond the declared recovery blob limit.
func (w *boundedWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > w.remaining {
		return 0, errors.New("deployment blob exceeds size limit")
	}
	n, err := w.writer.Write(p)
	w.remaining -= int64(n)
	return n, err
}

// Prune removes only canonical blob files absent from the caller's retained set.
func (s Store) Prune(ctx context.Context, keep []string) error {
	for _, digest := range keep {
		if !blobDigest.MatchString(digest) {
			return errors.New("invalid retained deployment blob digest")
		}
	}
	exists, err := s.volume(ctx, false)
	if err != nil || !exists {
		return err
	}
	return s.helper(ctx, strings.NewReader(strings.Join(keep, "\n")+"\n"), nil, `test ! -L /state/blobs
if [ ! -e /state/blobs ]; then exit 0; fi
test -d /state/blobs
keep=$(cat)
for p in /state/blobs/*; do
 test ! -L "$p"
 name=${p##*/}
 test "${#name}" = 64 || continue
 case "$name" in *[!a-f0-9]*) continue;; esac
 test -f "$p" || exit 1
done
for p in /state/blobs/*; do
 name=${p##*/}
 test "${#name}" = 64 || continue
 case "$name" in *[!a-f0-9]*) continue;; esac
 test -f "$p" || exit 1
 found=0
 for retained in $keep; do [ "$retained" != "$name" ] || found=1; done
 [ "$found" = 1 ] || rm -f "$p"
done`)
}

// digestLoop requires a complete batch so a truncated transport cannot report success.
func digestLoop(body string) string {
	return `count=0
while IFS= read -r digest; do
 count=$((count+1))
` + body + `
done
test "$count" = "$1"`
}

// Check verifies referenced blobs exist as bounded regular files in one helper call.
// Downloads additionally verify checksums before exposing the content locally.
func (s Store) Check(ctx context.Context, digests []string) error {
	for _, digest := range digests {
		if !blobDigest.MatchString(digest) {
			return errors.New("invalid deployment blob digest")
		}
	}
	if len(digests) == 0 {
		return nil
	}
	exists, err := s.volume(ctx, false)
	if err != nil {
		return err
	}
	if !exists {
		return errors.New("deployment blobs are absent")
	}
	return s.readHelper(ctx, strings.NewReader(strings.Join(digests, "\n")+"\n"), nil, `test ! -L /state/blobs
test -d /state/blobs
`+digestLoop(`
 p=/state/blobs/$digest
 test ! -L "$p"
 test -f "$p"
 test "$(stat -c %s "$p")" -le 8589934592`), strconv.Itoa(len(digests)))
}

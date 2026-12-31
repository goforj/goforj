// Package hoststate keeps private deployment recovery data on the target Docker host.
package hoststate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"goforj.dev/internal/compose"
)

const helperImage = compose.AlpineImage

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
	// UploadProgress optionally reports bytes sent to Docker during slow uploads.
	// The file count includes only uncached executables.
	UploadProgress func(file, count int, sent, size int64)
}

// Exists verifies ownership without reading a deployment's private settings.
func (s Store) Exists(ctx context.Context) (bool, error) {
	return s.volume(ctx, false)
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
	} else {
		script = abandonedUploadCleanupScript + script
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
			var exit *exec.ExitError
			if errors.As(err, &exit) && exit.ExitCode() == 125 {
				return fmt.Errorf("Docker could not start the deployment state helper. Check Docker access. If the pinned helper image is unavailable, run docker pull %s on the same Docker target with registry access, then retry", helperImage)
			}
			return errors.New("read deployment state helper failed. Check Docker access and data integrity")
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

// abandonedUploadCleanupScript reclaims only upload scratch files while the host
// lock excludes writers. A preceding helper must be confirmed gone before that
// lock is released, so cleanup also covers forced termination without a trap.
// Run before allocating new files so an interrupted upload cannot exhaust space
// needed for its replacement. Unknown files and symlinks remain untouched.
const abandonedUploadCleanupScript = `for p in /state/.state.?????? /state/.state.??????.data; do
 name=${p##*/}
 suffix=${name#.state.}
 suffix=${suffix%.data}
 case "$suffix" in *[!a-zA-Z0-9]*) continue;; esac
 if [ ! -L "$p" ] && [ -f "$p" ]; then rm -f "$p"; fi
done
test ! -L /state/blobs
for p in /state/blobs/.blob.??????; do
 name=${p##*/}
 suffix=${name#.blob.}
 case "$suffix" in *[!a-zA-Z0-9]*) continue;; esac
 if [ ! -L "$p" ] && [ -f "$p" ]; then rm -f "$p"; fi
done
`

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
	for i, digest := range missing {
		if err := s.putMissing(ctx, digest, sources[digest], i+1, len(missing)); err != nil {
			return err
		}
	}
	return nil
}

// putMissing atomically publishes a checksum-verified blob under the host lock.
func (s Store) putMissing(ctx context.Context, digest, path string, index, count int) error {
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
	input := s.trackUpload(io.LimitReader(file, maxBlob+1), index, count, info.Size())
	return s.helper(ctx, input, nil, blobWriteScript, digest, strconv.FormatInt(info.Size(), 10))
}

// trackUpload reports progress as Docker consumes the stream. Fast uploads
// stay silent and cancellation never has to join a reporting goroutine.
func (s Store) trackUpload(input io.Reader, index, count int, size int64) io.Reader {
	if s.UploadProgress == nil {
		return input
	}
	return &uploadReader{Reader: input, report: func(sent int64) {
		s.UploadProgress(index, count, sent, size)
	}}
}

// uploadReader counts only bytes already handed to the Docker client. The host still
// validates the full size and digest before committing the build.
type uploadReader struct {
	io.Reader
	next   time.Time
	sent   int64
	report func(int64)
}

// Read samples the previous read on the next request so a blocked pipe
// cannot appear to have finished transferring its final chunk.
func (r *uploadReader) Read(p []byte) (int, error) {
	now := time.Now()
	if r.sent == 0 {
		r.next = now.Add(5 * time.Second)
	} else if !now.Before(r.next) {
		r.report(r.sent)
		r.next = now.Add(30 * time.Second)
	}
	n, err := r.Reader.Read(p)
	r.sent += int64(n)
	return n, err
}

// blobWriteScript publishes a complete verified blob without replacing committed
// content until the stream has passed its size and digest checks.
const blobWriteScript = `chmod 700 /state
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
sync /state/blobs`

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

// Prune reclaims abandoned uploads and canonical blobs absent from the retained set.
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

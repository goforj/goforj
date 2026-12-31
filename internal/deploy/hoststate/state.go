package hoststate

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"goforj.dev/internal/compose"
)

// maxState accommodates active and pending settings, including two sets
// of override files and the JSON encoding of their binary content.
const maxState = 48 << 20

// stateCompressionThreshold avoids gzip startup cost for ordinary settings.
const stateCompressionThreshold = 128 << 10

// maxStateTransfer includes framing and gzip expansion of incompressible state.
const maxStateTransfer = maxState + (64 << 10)

// Load returns verified private state, or nil when no state has been saved.
func (s Store) Load(ctx context.Context) ([]byte, error) {
	exists, err := s.volume(ctx, false)
	if err != nil || !exists {
		return nil, err
	}
	var output bytes.Buffer
	threshold := 0
	if s.sshTransport(ctx) {
		threshold = stateCompressionThreshold
	}
	err = s.readHelper(ctx, nil, &boundedWriter{writer: &output, remaining: maxStateTransfer}, stateReadScript, strconv.Itoa(maxState+128), strconv.Itoa(threshold))
	if err != nil {
		return nil, err
	}
	return decodeStateResponse(output.Bytes())
}

// sshTransport follows compose.Docker's selection precedence for generated target flags.
// Named contexts stay plaintext because discovering their transport adds a daemon call.
func (s Store) sshTransport(ctx context.Context) bool {
	if len(s.Args) != 0 {
		return len(s.Args) == 2 && s.Args[0] == "--host" && strings.HasPrefix(s.Args[1], "ssh://")
	}
	return compose.DockerContext(ctx) == "" && os.Getenv("DOCKER_CONTEXT") == "" && strings.HasPrefix(os.Getenv("DOCKER_HOST"), "ssh://")
}

// stateReadScript keeps the disk format intact and compresses only large SSH responses.
const stateReadScript = `test ! -L /state/state.json
if [ ! -e /state/state.json ]; then exit 0; fi
test -f /state/state.json
size=$(stat -c %s /state/state.json)
test "$size" -le "$1"
if [ "$2" -gt 0 ] && [ "$size" -ge "$2" ]; then
 printf "present-gzip\n"
 gzip -1c /state/state.json
else
 printf "present\n"
 cat /state/state.json
fi`

// decodeStateResponse bounds the shared disk header before allocating or checking state.
// Compressed transfers must contain one complete gzip member, including its trailer.
func decodeStateResponse(response []byte) ([]byte, error) {
	if len(response) > maxStateTransfer {
		return nil, errors.New("invalid deployment state response")
	}
	if len(response) == 0 {
		return nil, nil
	}
	payload, compressed := bytes.CutPrefix(response, []byte("present-gzip\n"))
	if !compressed {
		var ok bool
		payload, ok = bytes.CutPrefix(response, []byte("present\n"))
		if !ok {
			return nil, errors.New("invalid deployment state response")
		}
	}
	input := bytes.NewReader(payload)
	var stream io.Reader = input
	if compressed {
		gzipStream, err := gzip.NewReader(input)
		if err != nil {
			return nil, errors.New("invalid deployment state response")
		}
		defer gzipStream.Close()
		gzipStream.Multistream(false)
		stream = gzipStream
	}
	reader := bufio.NewReaderSize(stream, 128)
	header, err := reader.ReadSlice('\n')
	if err != nil {
		return nil, errors.New("invalid deployment state header")
	}
	parts := strings.Fields(string(header))
	if len(parts) != 2 || !blobDigest.MatchString(parts[1]) {
		return nil, errors.New("invalid deployment state header")
	}
	size, err := strconv.Atoi(parts[0])
	if err != nil || size < 0 || size > maxState {
		return nil, errors.New("invalid deployment state size")
	}
	var data []byte
	if compressed {
		data = make([]byte, size)
		if _, err := io.ReadFull(reader, data); err != nil {
			return nil, errors.New("invalid deployment state size")
		}
		if _, err := reader.ReadByte(); err != io.EOF || input.Len() != 0 {
			return nil, errors.New("invalid deployment state response")
		}
	} else {
		data = payload[len(header):]
		if len(data) != size {
			return nil, errors.New("invalid deployment state size")
		}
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

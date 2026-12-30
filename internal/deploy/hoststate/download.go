package hoststate

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Get verifies a streamed blob before atomically replacing the local destination.
func (s Store) Get(ctx context.Context, digest, path string) error {
	return s.GetAll(ctx, map[string][]string{digest: {path}})
}

// GetAll streams each digest once and verifies the complete batch before replacing
// destinations. Repeated content can be restored to multiple private build contexts.
func (s Store) GetAll(ctx context.Context, destinations map[string][]string) error {
	digests := make([]string, 0, len(destinations))
	paths := make(map[string]bool)
	for digest, targets := range destinations {
		if !blobDigest.MatchString(digest) {
			return errors.New("invalid deployment blob digest")
		}
		for _, path := range targets {
			path = filepath.Clean(path)
			if paths[path] {
				return errors.New("duplicate deployment blob destination")
			}
			paths[path] = true
			if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
				return errors.New("deployment blob destination is a symlink")
			} else if err != nil && !os.IsNotExist(err) {
				return errors.New("inspect deployment blob destination failed")
			}
		}
		if len(targets) > 0 {
			digests = append(digests, digest)
		}
	}
	if len(digests) == 0 {
		return nil
	}
	slices.Sort(digests)
	exists, err := s.volume(ctx, false)
	if err != nil {
		return err
	}
	if !exists {
		return errors.New("deployment blob is absent")
	}
	staged := make(map[string]string, len(paths))
	defer func() {
		for _, temp := range staged {
			_ = os.Remove(temp)
		}
	}()
	if err := s.download(ctx, digests, destinations, staged); err != nil {
		return err
	}
	for _, digest := range digests {
		targets := destinations[digest]
		for _, path := range targets[1:] {
			file, err := os.Open(staged[targets[0]])
			if err != nil {
				return errors.New("open deployment blob destination failed")
			}
			temp, copyErr := stageBlob(ctx, file, path, digest)
			_ = file.Close()
			if copyErr != nil {
				return copyErr
			}
			staged[path] = temp
		}
	}
	return publishBlobs(ctx, digests, destinations, staged)
}

// download reads the batch from one helper. Close both ends of the pipe
// on failure so a malformed stream cannot leave the Docker client blocked.
func (s Store) download(ctx context.Context, digests []string, destinations map[string][]string, staged map[string]string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	reader, writer := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := s.readHelper(ctx, strings.NewReader(strings.Join(digests, "\n")+"\n"), writer, `test ! -L /state/blobs
test -d /state/blobs
`+digestLoop(`
 p=/state/blobs/$digest
 test ! -L "$p"
 test -f "$p"
 size=$(stat -c %s "$p")
 test "$size" -le 8589934592
 printf '%s %s\n' "$digest" "$size"
 dd iflag=fullblock if="$p" bs=65536 count=131073 2>/dev/null`), strconv.Itoa(len(digests)))
		_ = writer.CloseWithError(err)
		done <- err
	}()
	readErr := readBlobs(ctx, reader, digests, destinations, staged)
	_ = reader.CloseWithError(readErr)
	if readErr != nil {
		cancel()
	}
	return errors.Join(<-done, readErr)
}

// publishBlobs stops replacing destinations as soon as cancellation is observed.
func publishBlobs(ctx context.Context, digests []string, destinations map[string][]string, staged map[string]string) error {
	for _, digest := range digests {
		for _, path := range destinations[digest] {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := os.Rename(staged[path], path); err != nil {
				return errors.New("replace deployment blob destination failed")
			}
		}
	}
	return nil
}

// readBlobs rejects truncated, reordered, oversized and trailing host data.
func readBlobs(ctx context.Context, input io.Reader, digests []string, destinations map[string][]string, staged map[string]string) error {
	reader := bufio.NewReaderSize(input, 128)
	for _, digest := range digests {
		header, err := reader.ReadSlice('\n')
		if err != nil {
			return errors.New("invalid deployment blob response")
		}
		parts := strings.Fields(string(header))
		if len(parts) != 2 || parts[0] != digest {
			return errors.New("invalid deployment blob response")
		}
		size, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil || size < 0 || size > maxBlob {
			return errors.New("invalid deployment blob size")
		}
		payload := &io.LimitedReader{R: reader, N: size}
		path := destinations[digest][0]
		temp, err := stageBlob(ctx, payload, path, digest)
		if err != nil {
			return err
		}
		staged[path] = temp
		if payload.N != 0 {
			return errors.New("incomplete deployment blob response")
		}
	}
	if _, err := reader.ReadByte(); err != io.EOF {
		return errors.New("invalid deployment blob response")
	}
	return nil
}

// stageBlob keeps unverified bytes private and away from existing destinations.
func stageBlob(ctx context.Context, input io.Reader, path, digest string) (temp string, result error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".forj-blob-*")
	if err != nil {
		return "", errors.New("create deployment blob destination failed")
	}
	temp = file.Name()
	defer func() {
		_ = file.Close()
		if result == nil {
			result = ctx.Err()
		}
		if result != nil {
			_ = os.Remove(temp)
		}
	}()
	hash := sha256.New()
	if _, err := io.Copy(&boundedWriter{writer: io.MultiWriter(file, hash), remaining: maxBlob}, contextReader{ctx: ctx, reader: input}); err != nil {
		if ctx.Err() != nil {
			return temp, ctx.Err()
		}
		return temp, errors.New("read deployment blob failed")
	}
	if hex.EncodeToString(hash.Sum(nil)) != digest {
		return temp, errors.New("deployment blob checksum mismatch")
	}
	if file.Sync() != nil || file.Close() != nil {
		return temp, errors.New("flush deployment blob destination failed")
	}
	return temp, nil
}

// contextReader stops local copies between reads without buffering a complete blob.
type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

// Read prevents bytes read during cancellation from reaching a staged destination.
func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.reader.Read(p)
	if ctxErr := r.ctx.Err(); ctxErr != nil {
		return 0, ctxErr
	}
	return n, err
}

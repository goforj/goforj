//go:build darwin && cgo

package devwatch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/fsnotify/fsevents"
)

// darwinBackend watches whole directory trees without opening each file through kqueue.
func darwinBackend() devWatchBackend { return &fsEventsBackend{} }

type fsEventsBackend struct{}

// start subscribes before taking the baseline so edits during discovery are queued.
func (*fsEventsBackend) start(ctx context.Context, roots []string, descend, track func(string) bool) (devWatchBackendStart, error) {
	paths := make([]string, len(roots))
	for i, root := range roots {
		path, err := filepath.EvalSymlinks(root)
		if err != nil {
			return devWatchBackendStart{}, err
		}
		paths[i] = path
	}
	stream := &fsevents.EventStream{
		Paths:   paths,
		Flags:   fsevents.FileEvents | fsevents.WatchRoot | fsevents.NoDefer,
		Latency: 25 * time.Millisecond,
		Events:  make(chan []fsevents.Event, 16),
	}
	if err := stream.Start(); err != nil {
		return devWatchBackendStart{}, err
	}
	baseline, err := snapshotDevWatchRoots(ctx, roots, descend, track)
	if err != nil {
		stopEventStream(stream)
		return devWatchBackendStart{}, err
	}
	ctx, cancel := context.WithCancel(ctx)
	events := make(chan devWatchRawEvent, 256)
	updates := make(chan devWatchBackendUpdate, 16)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer close(events)
		defer close(updates)
		defer stopEventStream(stream)
		previous := baseline
		var retry <-chan time.Time
		for {
			select {
			case <-ctx.Done():
				return
			case batch := <-stream.Events:
				if !reconcileFileEvents(ctx, batch, paths, roots, descend, track, previous.files, events) || retry != nil {
					continue
				}
			case <-retry:
			}
			current, err := snapshotDevWatchRoots(ctx, roots, descend, track)
			if err != nil {
				if retry == nil {
					publishDevWatchBackendUpdate(ctx, updates, devWatchBackendUpdate{watchedDirectories: previous.directories, err: err})
				}
				retry = time.After(DefaultPollInterval)
				continue
			}
			if retry != nil || previous.directories != current.directories {
				publishDevWatchBackendUpdate(ctx, updates, devWatchBackendUpdate{healthy: true, watchedDirectories: current.directories})
			}
			retry = nil
			publishDevWatchSnapshotDiff(ctx, events, previous, current)
			previous = current
		}
	}()
	return devWatchBackendStart{
		events: events, updates: updates, watchedDirectories: baseline.directories,
		stop: func() error {
			cancel()
			<-done
			return nil
		},
	}, nil
}

// stopEventStream drains callbacks that may already be blocked delivering a batch.
func stopEventStream(stream *fsevents.EventStream) {
	done := make(chan struct{})
	go func() {
		stream.Stop()
		close(done)
	}()
	for {
		select {
		case <-done:
			return
		case <-stream.Events:
		}
	}
}

// reconcileFileEvents checks the final disk state because a single native event may
// combine a remove, rename and create. Directory moves and dropped events require a full diff.
func reconcileFileEvents(
	ctx context.Context,
	batch []fsevents.Event,
	paths, roots []string,
	descend, track func(string) bool,
	files map[string]devWatchFileFingerprint,
	events chan<- devWatchRawEvent,
) bool {
	const rescan = fsevents.MustScanSubDirs | fsevents.UserDropped | fsevents.KernelDropped |
		fsevents.RootChanged | fsevents.Mount | fsevents.Unmount
	for _, event := range batch {
		if event.Flags&rescan != 0 {
			return true
		}
		for i, path := range paths {
			// FSEvents reports canonical paths even for a Project opened under /tmp.
			rel, err := filepath.Rel(path, event.Path)
			if err != nil || !filepath.IsLocal(rel) {
				continue
			}
			name := filepath.Join(roots[i], rel)
			if event.Flags&fsevents.ItemIsDir != 0 {
				if descend(name) {
					return true
				}
				continue
			}
			if !track(name) {
				continue
			}
			before, known := files[name]
			info, err := os.Lstat(name)
			if errors.Is(err, os.ErrNotExist) {
				if known {
					delete(files, name)
					publishDevWatchRawEvent(ctx, events, devWatchRawEvent{path: name, op: OpRemove})
				}
				continue
			}
			if err != nil || info.IsDir() {
				return true
			}
			after := newDevWatchFileFingerprint(info)
			op := OpCreate
			if known {
				if after.matches(before) {
					continue
				}
				op = OpWrite
			}
			files[name] = after
			publishDevWatchRawEvent(ctx, events, devWatchRawEvent{path: name, op: op})
		}
	}
	return false
}

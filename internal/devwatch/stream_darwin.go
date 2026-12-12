package devwatch

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"
)

// These bits follow CoreServices/FSEvents.h. Creation options and event flags
// occupy separate namespaces in the native API.
const (
	nativeNoDefer    = 0x02
	nativeWatchRoot  = 0x04
	nativeFileEvents = 0x10

	nativeMustScanSubDirs = 0x01
	nativeUserDropped     = 0x02
	nativeKernelDropped   = 0x04
	nativeRootChanged     = 0x20
	nativeMount           = 0x40
	nativeUnmount         = 0x80
	nativeItemCreated     = 0x100
	nativeItemModified    = 0x1000
	nativeItemIsDir       = 0x20000
)

type nativeEventFlags uint32
type nativeEvent struct {
	Path  string
	Flags nativeEventFlags
}

type nativeEventStream struct {
	Paths             []string
	Flags             uint32
	Latency           time.Duration
	Events            chan []nativeEvent
	overflow          chan struct{}
	id, stream, queue uintptr
}

type coreServices struct {
	arrayCallbacks               uintptr
	stringCreate                 func(uintptr, string, uint32) uintptr
	arrayCreate                  func(uintptr, *uintptr, int, uintptr) uintptr
	release                      func(uintptr)
	create                       func(uintptr, uintptr, *[5]uintptr, uintptr, uint64, float64, uint32) uintptr
	setQueue                     func(uintptr, uintptr)
	queue                        func(string, uintptr) uintptr
	start                        func(uintptr) bool
	stop, invalidate, free, drop func(uintptr)
	callback                     uintptr
}

var (
	nativeAPI     coreServices
	loadNative    = sync.OnceValue(nativeAPI.bind)
	streamIDs     atomic.Uintptr
	activeStreams sync.Map
)

// bind loads the framework only when a watcher starts. Missing symbols let the
// engine select its existing polling fallback instead of breaking CLI startup.
func (a *coreServices) bind() error {
	_, err := purego.Dlopen("/System/Library/Frameworks/CoreServices.framework/CoreServices", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		return fmt.Errorf("load CoreServices: %w", err)
	}
	a.arrayCallbacks, err = purego.Dlsym(purego.RTLD_DEFAULT, "kCFTypeArrayCallBacks")
	if err != nil {
		return fmt.Errorf("resolve CFArray callbacks: %w", err)
	}
	for name, fn := range map[string]any{
		"CFStringCreateWithCString":     &a.stringCreate,
		"CFArrayCreate":                 &a.arrayCreate,
		"CFRelease":                     &a.release,
		"FSEventStreamCreate":           &a.create,
		"FSEventStreamSetDispatchQueue": &a.setQueue,
		"FSEventStreamStart":            &a.start,
		"FSEventStreamStop":             &a.stop,
		"FSEventStreamInvalidate":       &a.invalidate,
		"FSEventStreamRelease":          &a.free,
		"dispatch_queue_create":         &a.queue,
		"dispatch_release":              &a.drop,
	} {
		addr, err := purego.Dlsym(purego.RTLD_DEFAULT, name)
		if err != nil {
			return fmt.Errorf("resolve %s: %w", name, err)
		}
		purego.RegisterFunc(fn, addr)
	}
	// Callback slots live for the process lifetime. Use one across all streams.
	a.callback = purego.NewCallback(deliverNativeEvents)
	return nil
}

// deliverNativeEvents copies borrowed paths while they are valid. Never block
// a dispatch queue on a slow consumer or on a watcher shutting down.
func deliverNativeEvents(_ uintptr, id, n uintptr, paths **byte, flags *nativeEventFlags, _ uintptr) {
	v, ok := activeStreams.Load(id)
	if !ok {
		return
	}
	s := v.(*nativeEventStream)
	batch := make([]nativeEvent, n)
	for i, p := range unsafe.Slice(paths, n) {
		batch[i] = nativeEvent{unix.BytePtrToString(p), unsafe.Slice(flags, n)[i]}
	}
	select {
	case s.Events <- batch:
	default:
		select {
		case s.overflow <- struct{}{}:
		default:
		}
	}
}

// start registers an integer context so delayed callbacks cannot reference a
// released Go pointer or a new stream sharing the same native address.
func (s *nativeEventStream) start() error {
	if err := loadNative(); err != nil {
		return err
	}
	return s.subscribe(&nativeAPI)
}

// subscribe lets the CFArray retain each path for as long as the stream needs it.
func (s *nativeEventStream) subscribe(a *coreServices) error {
	if len(s.Paths) == 0 {
		return errors.New("FSEvents requires a root")
	}
	refs := make([]uintptr, len(s.Paths))
	for i, path := range s.Paths {
		const utf8Encoding = 0x08000100
		ref := a.stringCreate(0, path, utf8Encoding)
		if ref == 0 {
			return fmt.Errorf("encode FSEvents root %q", path)
		}
		refs[i] = ref
		defer a.release(ref)
	}
	arr := a.arrayCreate(0, &refs[0], len(refs), a.arrayCallbacks)
	if arr == 0 {
		return errors.New("create FSEvents root array")
	}
	defer a.release(arr)
	s.id = streamIDs.Add(1)
	context := [5]uintptr{0, s.id, 0, 0, 0}
	s.stream = a.create(0, a.callback, &context, arr, ^uint64(0), s.Latency.Seconds(), s.Flags)
	if s.stream == 0 {
		return errors.New("create FSEvents stream")
	}
	s.queue = a.queue("dev.goforj.devwatch", 0)
	if s.queue == 0 {
		a.free(s.stream)
		return errors.New("create FSEvents dispatch queue")
	}
	a.setQueue(s.stream, s.queue)
	s.overflow = make(chan struct{}, 1)
	activeStreams.Store(s.id, s)
	if !a.start(s.stream) {
		s.dispose(a)
		return errors.New("start FSEvents stream")
	}
	return nil
}

// stop ends delivery before invalidating the native stream.
func (s *nativeEventStream) stop() {
	nativeAPI.stop(s.stream)
	s.dispose(&nativeAPI)
}

// dispose releases both owners even if the native subscription failed to start.
func (s *nativeEventStream) dispose(a *coreServices) {
	activeStreams.Delete(s.id)
	a.invalidate(s.stream)
	a.free(s.stream)
	a.drop(s.queue)
}

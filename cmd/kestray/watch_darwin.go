//go:build darwin

package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
)

const (
	// Omit kFSEventStreamCreateFlagWatchRoot so macOS never opens a kernel
	// vnode descriptor on the volume root, allowing Finder / hdiutil to
	// unmount external drives cleanly at any time.
	fseCreateNoDefer    = 0x00000002
	fseCreateFileEvents = 0x00000010

	fseFlagMustScanSubDirs = 0x00000001
	fseFlagUserDropped     = 0x00000002
	fseFlagKernelDropped   = 0x00000004
	fseFlagEventIdsWrapped = 0x00000008
	fseFlagHistoryDone     = 0x00000010
	fseFlagRootChanged     = 0x00000020
	fseFlagUnmount         = 0x00000080

	fseUTF8Encoding = 0x08000100
	fseMaxRawQueue  = 4096
)

type fseStreamContext struct {
	version         uintptr
	info            uintptr
	retain          uintptr
	release         uintptr
	copyDescription uintptr
}

var (
	fseOnce    sync.Once
	fseLoadErr error

	fseStreamCreate     func(alloc, callback uintptr, ctx *fseStreamContext, paths uintptr, sinceWhen uint64, latency float64, flags uint32) uintptr
	fseStreamStart      func(stream uintptr) uint8
	fseStreamStop       func(stream uintptr)
	fseStreamInvalidate func(stream uintptr)
	fseStreamRelease    func(stream uintptr)
	fseStreamSetQueue   func(stream, queue uintptr)

	fseCFStringCreate func(alloc uintptr, s *byte, encoding uint32) uintptr
	fseCFArrayCreate  func(alloc uintptr, values *uintptr, n int, callbacks uintptr) uintptr
	fseCFRelease      func(ref uintptr)
	fseCFArrayCBs     uintptr

	fseQueueCreate func(label *byte, attr uintptr) uintptr
	fseSyncF       func(queue, context, work uintptr)
	fseRealpath    func(path, resolved *byte) uintptr

	fseEventCB       uintptr
	fseFlushCB       uintptr
	fseDispatchQueue uintptr

	fseNextID   atomic.Uint64
	fseRegistry = struct {
		sync.Mutex
		m map[uintptr]*darwinRootWatcher
	}{m: make(map[uintptr]*darwinRootWatcher)}
)

func loadFSEvents() error {
	fseOnce.Do(func() {
		fseLib, err := purego.Dlopen("/System/Library/Frameworks/CoreServices.framework/Frameworks/FSEvents.framework/FSEvents", purego.RTLD_LAZY|purego.RTLD_LOCAL)
		if err != nil {
			fseLib, err = purego.Dlopen("/System/Library/Frameworks/CoreServices.framework/CoreServices", purego.RTLD_LAZY|purego.RTLD_LOCAL)
			if err != nil {
				fseLoadErr = err
				return
			}
		}
		cfLib, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_LAZY|purego.RTLD_LOCAL)
		if err != nil {
			fseLoadErr = err
			return
		}
		cbs, err := purego.Dlsym(cfLib, "kCFTypeArrayCallBacks")
		if err != nil || cbs == 0 {
			fseLoadErr = errors.New("missing kCFTypeArrayCallBacks")
			return
		}
		fseCFArrayCBs = cbs
		purego.RegisterLibFunc(&fseStreamCreate, fseLib, "FSEventStreamCreate")
		purego.RegisterLibFunc(&fseStreamStart, fseLib, "FSEventStreamStart")
		purego.RegisterLibFunc(&fseStreamStop, fseLib, "FSEventStreamStop")
		purego.RegisterLibFunc(&fseStreamInvalidate, fseLib, "FSEventStreamInvalidate")
		purego.RegisterLibFunc(&fseStreamRelease, fseLib, "FSEventStreamRelease")
		purego.RegisterLibFunc(&fseStreamSetQueue, fseLib, "FSEventStreamSetDispatchQueue")
		purego.RegisterLibFunc(&fseCFStringCreate, cfLib, "CFStringCreateWithCString")
		purego.RegisterLibFunc(&fseCFArrayCreate, cfLib, "CFArrayCreate")
		purego.RegisterLibFunc(&fseCFRelease, cfLib, "CFRelease")
		purego.RegisterLibFunc(&fseQueueCreate, purego.RTLD_DEFAULT, "dispatch_queue_create")
		purego.RegisterLibFunc(&fseSyncF, purego.RTLD_DEFAULT, "dispatch_sync_f")

		rp := "realpath$DARWIN_EXTSN"
		if _, err := purego.Dlsym(purego.RTLD_DEFAULT, rp); err != nil {
			rp = "realpath"
		}
		purego.RegisterLibFunc(&fseRealpath, purego.RTLD_DEFAULT, rp)

		fseEventCB = purego.NewCallback(handleFSEvents)
		fseFlushCB = purego.NewCallback(func(uintptr) {})
		label := []byte("kestray.fsevents\x00")
		fseDispatchQueue = fseQueueCreate(&label[0], 0)
		runtime.KeepAlive(label)
		if fseDispatchQueue == 0 {
			fseLoadErr = errors.New("failed to create FSEvents dispatch queue")
		}
	})
	return fseLoadErr
}

func fsePtr(addr uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&addr))
}

func fseCString(p unsafe.Pointer) string {
	n := 0
	for *(*byte)(unsafe.Add(p, n)) != 0 {
		n++
	}
	return string(unsafe.Slice((*byte)(p), n))
}

func fseCanonicalPath(p string) string {
	in := append([]byte(p), 0)
	var out [1024]byte
	res := fseRealpath(&in[0], &out[0])
	runtime.KeepAlive(in)
	if res == 0 {
		if eval, err := filepath.EvalSymlinks(p); err == nil {
			return eval
		}
		return p
	}
	for i, b := range out {
		if b == 0 {
			return string(out[:i])
		}
	}
	return p
}

func handleFSEvents(_, info, numEvents, paths, flags, _ uintptr) uintptr {
	if info == 0 {
		return 0
	}
	fseRegistry.Lock()
	w := fseRegistry.m[info]
	fseRegistry.Unlock()
	if w == nil {
		return 0
	}
	pathArr := fsePtr(paths)
	flagArr := fsePtr(flags)
	w.rawMu.Lock()
	for i := range numEvents {
		rawPtr := *(*uintptr)(unsafe.Add(pathArr, i*unsafe.Sizeof(uintptr(0))))
		if rawPtr == 0 {
			continue
		}
		fl := *(*uint32)(unsafe.Add(flagArr, i*4))
		if fl&fseFlagHistoryDone != 0 {
			continue
		}
		ep := fseCString(fsePtr(rawPtr))
		if len(w.raw) < fseMaxRawQueue {
			w.raw = append(w.raw, fseRawEvent{path: ep, flags: fl})
		} else {
			w.overflow = true
		}
	}
	w.rawMu.Unlock()
	select {
	case w.wake <- struct{}{}:
	default:
	}
	return 0
}

type fseRawEvent struct {
	path  string
	flags uint32
}

type darwinRootWatcher struct {
	id     uintptr
	canon  string
	ignore func(rel string) bool

	ctx    context.Context
	cancel context.CancelFunc
	stream uintptr
	sctx   fseStreamContext

	rawMu    sync.Mutex
	raw      []fseRawEvent
	overflow bool
	wake     chan struct{}

	out  chan []string
	done chan struct{}

	errMu sync.Mutex
	err   error
}

func watchRoot(ctx context.Context, root string, ignore func(rel string) bool) (rootWatcher, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := loadFSEvents(); err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	canon := fseCanonicalPath(abs)
	info, err := os.Stat(canon)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("watch target is not a directory")
	}

	life, cancel := context.WithCancel(ctx)
	id := uintptr(fseNextID.Add(1))
	w := &darwinRootWatcher{
		id:     id,
		canon:  canon,
		ignore: ignore,
		ctx:    life,
		cancel: cancel,
		sctx:   fseStreamContext{info: id},
		wake:   make(chan struct{}, 1),
		out:    make(chan []string),
		done:   make(chan struct{}),
	}

	cpath := append([]byte(canon), 0)
	cfPath := fseCFStringCreate(0, &cpath[0], fseUTF8Encoding)
	runtime.KeepAlive(cpath)
	if cfPath == 0 {
		cancel()
		return nil, errors.New("failed to create watch CFString")
	}
	vals := []uintptr{cfPath}
	cfPaths := fseCFArrayCreate(0, &vals[0], 1, fseCFArrayCBs)
	runtime.KeepAlive(vals)
	fseCFRelease(cfPath)
	if cfPaths == 0 {
		cancel()
		return nil, errors.New("failed to create watch CFArray")
	}

	fseRegistry.Lock()
	fseRegistry.m[id] = w
	fseRegistry.Unlock()

	stream := fseStreamCreate(0, fseEventCB, &w.sctx, cfPaths, ^uint64(0), 0.05, fseCreateNoDefer|fseCreateFileEvents)
	fseCFRelease(cfPaths)
	if stream == 0 {
		fseRegistry.Lock()
		delete(fseRegistry.m, id)
		fseRegistry.Unlock()
		cancel()
		return nil, errors.New("failed to create FSEventStream")
	}
	w.stream = stream
	fseStreamSetQueue(stream, fseDispatchQueue)
	if fseStreamStart(stream) == 0 {
		fseStreamInvalidate(stream)
		fseSyncF(fseDispatchQueue, 0, fseFlushCB)
		fseRegistry.Lock()
		delete(fseRegistry.m, id)
		fseRegistry.Unlock()
		fseStreamRelease(stream)
		cancel()
		return nil, errors.New("failed to start FSEventStream")
	}

	go w.loop()
	return w, nil
}

func (w *darwinRootWatcher) Next(ctx context.Context) ([]string, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case dirs, ok := <-w.out:
		if !ok {
			return nil, w.finalErr()
		}
		return dirs, nil
	}
}

func (w *darwinRootWatcher) Close() error {
	w.cancel()
	<-w.done
	return nil
}

func (w *darwinRootWatcher) setErr(err error) {
	w.errMu.Lock()
	if w.err == nil {
		w.err = err
	}
	w.errMu.Unlock()
}

func (w *darwinRootWatcher) finalErr() error {
	w.errMu.Lock()
	defer w.errMu.Unlock()
	if w.err != nil {
		return w.err
	}
	return io.EOF
}

func (w *darwinRootWatcher) relative(eventPath string) (string, bool) {
	if w.canon == "/" {
		if eventPath == "/" {
			return "", true
		}
		if strings.HasPrefix(eventPath, "/") {
			return strings.Trim(eventPath, "/"), true
		}
		return "", false
	}
	clean := strings.TrimSuffix(eventPath, "/")
	if clean == w.canon {
		return "", true
	}
	prefix := w.canon + "/"
	if rel, ok := strings.CutPrefix(clean, prefix); ok {
		return rel, true
	}
	return "", false
}

func (w *darwinRootWatcher) absorb(dirty map[string]bool) (unmounted bool) {
	w.rawMu.Lock()
	events := w.raw
	w.raw = nil
	overflow := w.overflow
	w.overflow = false
	w.rawMu.Unlock()

	if overflow {
		dirty["."] = true
	}
	for _, ev := range events {
		rel, ok := w.relative(ev.path)
		if !ok {
			continue
		}
		if rel == "" && ev.flags&fseFlagUnmount != 0 {
			return true
		}
		if rel == "" && ev.flags&fseFlagRootChanged != 0 {
			if _, err := os.Stat(w.canon); err != nil {
				return true
			}
			dirty["."] = true
			continue
		}
		if ev.flags&(fseFlagUserDropped|fseFlagKernelDropped|fseFlagEventIdsWrapped) != 0 {
			dirty["."] = true
			continue
		}
		dir := "."
		if rel != "" {
			dir = path.Dir(rel)
		}
		if dir != "." && w.ignore != nil && w.ignore(filepath.FromSlash(dir)) {
			continue
		}
		if ev.flags&fseFlagMustScanSubDirs != 0 {
			if rel != "" && w.ignore != nil && w.ignore(filepath.FromSlash(rel)) {
				dirty[dir] = true
			} else {
				dirty["."] = true
			}
			continue
		}
		dirty[dir] = true
	}
	return false
}

func collapseWatchDirs(dirty map[string]bool) []string {
	if len(dirty) == 0 {
		return nil
	}
	if dirty["."] {
		return []string{"."}
	}
	paths := make([]string, 0, len(dirty))
	for p := range dirty {
		paths = append(paths, p)
	}
	sort.Slice(paths, func(i, j int) bool {
		if a, b := strings.Count(paths[i], "/"), strings.Count(paths[j], "/"); a != b {
			return a < b
		}
		return paths[i] < paths[j]
	})
	var out []string
	for _, p := range paths {
		covered := false
		for q := path.Dir(p); q != "." && q != ""; q = path.Dir(q) {
			if dirty[q] {
				covered = true
				break
			}
		}
		if !covered {
			out = append(out, filepath.FromSlash(p))
		}
	}
	sort.Strings(out)
	return out
}

func (w *darwinRootWatcher) loop() {
	defer func() {
		fseStreamStop(w.stream)
		fseStreamInvalidate(w.stream)
		fseSyncF(fseDispatchQueue, 0, fseFlushCB)
		fseRegistry.Lock()
		delete(fseRegistry.m, w.id)
		fseRegistry.Unlock()
		fseStreamRelease(w.stream)
		close(w.out)
		close(w.done)
	}()

	const (
		debounce = 350 * time.Millisecond
		maxDelay = 1500 * time.Millisecond
	)
	dirty := make(map[string]bool)
	pending := make(map[string]bool)
	var batch []string
	var timer *time.Timer
	var timerC <-chan time.Time
	var first time.Time
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()

	schedule := func() {
		if timerC == nil {
			first = time.Now()
		}
		delay := max(time.Duration(0), min(debounce, time.Until(first.Add(maxDelay))))
		if timer == nil {
			timer = time.NewTimer(delay)
		} else {
			timer.Reset(delay)
		}
		timerC = timer.C
	}

	for {
		var outCh chan []string
		if len(batch) > 0 {
			outCh = w.out
		}
		select {
		case <-w.ctx.Done():
			return
		case <-w.wake:
			if w.absorb(dirty) {
				w.setErr(errVolumeUnmounted)
				return
			}
			if len(dirty) > 0 {
				schedule()
			}
		case <-timerC:
			timerC = nil
			for d := range dirty {
				pending[d] = true
			}
			clear(dirty)
			batch = collapseWatchDirs(pending)
		case outCh <- batch:
			batch = nil
			clear(pending)
		}
	}
}

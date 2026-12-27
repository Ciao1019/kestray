//go:build darwin

package main

import (
	"math"
	"os"
	"runtime"
	"sync"
	"time"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo"
)

const (
	islandSupported        = true
	macFloatingWindowLevel = 3
	// NSMainMenuWindowLevel (24) + 3: sits above the menu bar, below screen saver/lock screen.
	macIslandWindowLevel = 27
	// Pure borderless nonactivating panel (NO NSWindowStyleMaskTitled).
	macStyleBorderlessNonactivating = 1 << 7
	// canJoinAllSpaces | stationary | ignoresCycle | fullScreenAuxiliary
	macIslandCollectionBehavior = (1 << 0) | (1 << 4) | (1 << 6) | (1 << 8)
)

type nsPoint struct{ X, Y float64 }
type nsSize struct{ Width, Height float64 }
type nsRect struct {
	Origin nsPoint
	Size   nsSize
}
type nsEdgeInsets struct{ Top, Left, Bottom, Right float64 }

var (
	islandObjcOnce sync.Once
	islandObjcErr  error
	msgNSRect      func(id objc.ID, sel objc.SEL) nsRect
	msgEdgeInsets  func(id objc.ID, sel objc.SEL) nsEdgeInsets
	msgNSPoint     func(id objc.ID, sel objc.SEL) nsPoint
)

func loadIslandObjc() error {
	islandObjcOnce.Do(func() {
		libObjC, err := purego.Dlopen("/usr/lib/libobjc.A.dylib", purego.RTLD_GLOBAL|purego.RTLD_NOW)
		if err != nil {
			islandObjcErr = err
			return
		}
		if _, err := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_GLOBAL|purego.RTLD_NOW); err != nil {
			islandObjcErr = err
			return
		}
		addr, err := purego.Dlsym(libObjC, "objc_msgSend")
		if err != nil {
			islandObjcErr = err
			return
		}
		stret := addr
		if runtime.GOARCH == "amd64" {
			stret, err = purego.Dlsym(libObjC, "objc_msgSend_stret")
			if err != nil {
				islandObjcErr = err
				return
			}
		}
		purego.RegisterFunc(&msgNSRect, stret)
		purego.RegisterFunc(&msgEdgeInsets, stret)
		// NSPoint is 16 bytes, returned via registers on both arm64 and amd64.
		purego.RegisterFunc(&msgNSPoint, addr)
	})
	return islandObjcErr
}

func islandClass(name string) objc.ID { return objc.ID(objc.GetClass(name)) }

func islandSend(id objc.ID, selector string, args ...any) objc.ID {
	return id.Send(objc.RegisterName(selector), args...)
}

func islandNSString(s string) objc.ID {
	return islandSend(islandClass("NSString"), "stringWithUTF8String:", s+"\x00")
}

func islandGoString(s objc.ID) string {
	if s == 0 {
		return ""
	}
	return objc.Send[string](s, objc.RegisterName("UTF8String"))
}

func islandWithPool(fn func()) {
	pool := islandSend(islandClass("NSAutoreleasePool"), "new")
	defer islandSend(pool, "drain")
	fn()
}

var (
	islandMetricsMu        sync.Mutex
	cachedPrimaryScreenH   float64
	cachedNaturalScrolling bool
	cachedNaturalScrollAt  time.Time
)

func refreshIslandScreenMetrics() {
	if err := loadIslandObjc(); err != nil {
		return
	}
	var h float64
	islandWithPool(func() {
		nsScreen := islandClass("NSScreen")
		if nsScreen == 0 {
			return
		}
		screens := islandSend(nsScreen, "screens")
		if screens == 0 || int(islandSend(screens, "count")) == 0 {
			return
		}
		first := islandSend(screens, "objectAtIndex:", 0)
		h = msgNSRect(first, objc.RegisterName("frame")).Size.Height
	})
	if h > 0 {
		islandMetricsMu.Lock()
		cachedPrimaryScreenH = h
		islandMetricsMu.Unlock()
	}
}

func islandPrimaryScreenHeight() float64 {
	islandMetricsMu.Lock()
	h := cachedPrimaryScreenH
	islandMetricsMu.Unlock()
	if h > 0 {
		return h
	}
	refreshIslandScreenMetrics()
	islandMetricsMu.Lock()
	h = cachedPrimaryScreenH
	islandMetricsMu.Unlock()
	return h
}

func elevateIslandWindow(win *mygo.Window, aboveMenuBar bool) {
	if win == nil {
		return
	}
	handle := win.NativeHandle()
	if handle == 0 {
		return
	}
	if err := loadIslandObjc(); err != nil {
		return
	}
	nsWin := objc.ID(handle)
	level := uintptr(macFloatingWindowLevel)
	if aboveMenuBar {
		level = macIslandWindowLevel
		islandSend(nsWin, "setHidesOnDeactivate:", 0)
	}
	islandSend(nsWin, "setLevel:", level)
}

// configureIslandNSWindow strips NSWindowStyleMaskTitled once so AppKit never
// pushes the panel below the menu bar or enforces system corner clipping.
// Subsequent calls are no-ops unless the style mask or level drifted.
func configureIslandNSWindow(win *mygo.Window) {
	if win == nil {
		return
	}
	handle := win.NativeHandle()
	if handle == 0 {
		return
	}
	if err := loadIslandObjc(); err != nil {
		return
	}
	islandWithPool(func() {
		nsWin := objc.ID(handle)
		curMask := uintptr(islandSend(nsWin, "styleMask"))
		curLevel := uintptr(islandSend(nsWin, "level"))
		if curMask == macStyleBorderlessNonactivating {
			if curLevel != macIslandWindowLevel {
				islandSend(nsWin, "setLevel:", uintptr(macIslandWindowLevel))
			}
			return
		}
		islandSend(nsWin, "setStyleMask:", uintptr(macStyleBorderlessNonactivating))
		islandSend(nsWin, "setLevel:", uintptr(macIslandWindowLevel))
		islandSend(nsWin, "setOpaque:", 0)
		clear := islandSend(islandClass("NSColor"), "clearColor")
		islandSend(nsWin, "setBackgroundColor:", clear)
		islandSend(nsWin, "setHasShadow:", 0)
		islandSend(nsWin, "setMovable:", 0)
		islandSend(nsWin, "setHidesOnDeactivate:", 0)
		islandSend(nsWin, "setCollectionBehavior:", uintptr(macIslandCollectionBehavior))
		islandSend(nsWin, "setAcceptsMouseMovedEvents:", 1)
	})
}

// resignIslandKey returns keyboard focus to the previously active app
// without ordering out the notch panel (avoiding any single-frame flicker).
func resignIslandKey(win *mygo.Window) {
	if win == nil {
		return
	}
	handle := win.NativeHandle()
	if handle == 0 {
		return
	}
	if err := loadIslandObjc(); err != nil {
		return
	}
	islandWithPool(func() {
		nsWin := objc.ID(handle)
		islandSend(nsWin, "makeFirstResponder:", 0)
		if objc.Send[bool](nsWin, objc.RegisterName("isKeyWindow")) {
			islandSend(nsWin, "resignKeyWindow")
			ws := islandSend(islandClass("NSWorkspace"), "sharedWorkspace")
			if ws != 0 {
				front := islandSend(ws, "frontmostApplication")
				if front != 0 {
					pid := int(objc.Send[int32](front, objc.RegisterName("processIdentifier")))
					if pid != 0 && pid != os.Getpid() {
						islandSend(front, "activateWithOptions:", uintptr(0))
					}
				}
			}
		}
	})
}

func screenForDisplay(d mygo.Display) objc.ID {
	nsScreen := islandClass("NSScreen")
	if nsScreen == 0 {
		return 0
	}
	screens := islandSend(nsScreen, "screens")
	if screens != 0 {
		key := islandNSString("NSScreenNumber")
		count := int(islandSend(screens, "count"))
		for i := range count {
			s := islandSend(screens, "objectAtIndex:", i)
			desc := islandSend(s, "deviceDescription")
			if desc == 0 {
				continue
			}
			num := islandSend(desc, "objectForKey:", key)
			if num == 0 {
				continue
			}
			screenID := int64(objc.Send[uint32](num, objc.RegisterName("unsignedIntValue")))
			if screenID == d.ID {
				return s
			}
		}
	}
	return islandSend(nsScreen, "mainScreen")
}

func detectNotchGeometry(d mygo.Display) notchGeometry {
	geo := notchGeometry{
		DisplayBounds: d.Bounds,
		MenuBarHeight: max(24, d.WorkArea.Y-d.Bounds.Y),
	}
	if err := loadIslandObjc(); err != nil {
		return geo
	}
	screen := screenForDisplay(d)
	if screen == 0 {
		return geo
	}
	selInsets := objc.RegisterName("safeAreaInsets")
	selLeft := objc.RegisterName("auxiliaryTopLeftArea")
	selRight := objc.RegisterName("auxiliaryTopRightArea")
	selResponds := objc.RegisterName("respondsToSelector:")
	if !objc.Send[bool](screen, selResponds, selInsets) ||
		!objc.Send[bool](screen, selResponds, selLeft) ||
		!objc.Send[bool](screen, selResponds, selRight) {
		return geo
	}
	insets := msgEdgeInsets(screen, selInsets)
	if insets.Top <= 0 {
		return geo
	}
	frame := msgNSRect(screen, objc.RegisterName("frame"))
	left := msgNSRect(screen, selLeft)
	right := msgNSRect(screen, selRight)
	notchW := int(math.Round(frame.Size.Width - left.Size.Width - right.Size.Width))
	if notchW < 100 || notchW > 360 {
		notchW = 184
	}
	notchH := min(48, max(28, int(math.Round(insets.Top))))
	geo.HasNotch = true
	geo.NotchWidth = notchW
	geo.NotchHeight = notchH
	geo.MenuBarHeight = max(notchH, d.WorkArea.Y-d.Bounds.Y)
	return geo
}

func preferredIslandDisplay() mygo.Display {
	displays := mygo.Screen.Displays()
	var internal *mygo.Display
	for i := range displays {
		d := displays[i]
		if detectNotchGeometry(d).HasNotch {
			return d
		}
		if d.Internal && internal == nil {
			internal = &displays[i]
		}
	}
	if internal != nil {
		return *internal
	}
	return mygo.Screen.PrimaryDisplay()
}

// islandNaturalScrolling reports whether macOS natural scrolling is enabled.
// Cached briefly so 120Hz scroll streams do not query NSUserDefaults on every tick.
func islandNaturalScrolling() bool {
	now := time.Now()
	islandMetricsMu.Lock()
	if !cachedNaturalScrollAt.IsZero() && now.Sub(cachedNaturalScrollAt) < 3*time.Second {
		val := cachedNaturalScrolling
		islandMetricsMu.Unlock()
		return val
	}
	islandMetricsMu.Unlock()

	if err := loadIslandObjc(); err != nil {
		return true
	}
	natural := true
	islandWithPool(func() {
		defaults := islandSend(islandClass("NSUserDefaults"), "standardUserDefaults")
		if defaults == 0 {
			return
		}
		val := islandSend(defaults, "objectForKey:", islandNSString("com.apple.swipescrolldirection"))
		if val == 0 {
			return
		}
		natural = objc.Send[bool](val, objc.RegisterName("boolValue"))
	})
	islandMetricsMu.Lock()
	cachedNaturalScrolling = natural
	cachedNaturalScrollAt = now
	islandMetricsMu.Unlock()
	return natural
}

// --- Hit-testing & Finder drag-to-notch pointer router ---

type islandPointerRouter struct {
	mu                 sync.Mutex
	winHandle          uintptr
	hitRect            mygo.Rectangle
	dragTriggerRect    mygo.Rectangle
	dropZoneRect       mygo.Rectangle
	expanded           bool
	hovered            bool
	hoverSuppressUntil time.Time
	draggingOver       bool
	ignoring           bool
	hasIgnoring        bool
	onHoverChange      func(bool)
	onDragApproach     func(bool)

	globalMon   objc.ID
	localMon    objc.ID
	globalBlock objc.Block
	localBlock  objc.Block
}

func suppressIslandHover(d time.Duration) {
	r := &theIslandRouter
	r.mu.Lock()
	r.hoverSuppressUntil = time.Now().Add(d)
	r.hovered = false
	r.mu.Unlock()
}

var theIslandRouter islandPointerRouter

func pointInRect(x, y int, r mygo.Rectangle) bool {
	return r.Width > 0 && r.Height > 0 && x >= r.X && x <= r.X+r.Width && y >= r.Y && y <= r.Y+r.Height
}

func dragPasteboardHasFilesOrImages() bool {
	has := false
	islandWithPool(func() {
		pb := islandSend(islandClass("NSPasteboard"), "pasteboardWithName:", islandNSString("Apple CFPasteboard drag"))
		if pb == 0 {
			return
		}
		types := islandSend(pb, "types")
		if types == 0 {
			return
		}
		count := int(islandSend(types, "count"))
		for i := range count {
			t := islandGoString(islandSend(types, "objectAtIndex:", i))
			switch t {
			case "public.file-url", "NSFilenamesPboardType",
				"public.image", "public.png", "public.jpeg", "public.tiff", "public.heic":
				has = true
				return
			}
		}
	})
	return has
}

func (r *islandPointerRouter) handleEvent() {
	r.mu.Lock()
	handle := r.winHandle
	hit := r.hitRect
	trig := r.dragTriggerRect
	drop := r.dropZoneRect
	expanded := r.expanded
	wasHovered := r.hovered
	suppressed := !r.hoverSuppressUntil.IsZero() && time.Now().Before(r.hoverSuppressUntil)
	wasDragging := r.draggingOver
	hoverCB := r.onHoverChange
	dragCB := r.onDragApproach
	r.mu.Unlock()

	if handle == 0 {
		return
	}
	nsEvent := islandClass("NSEvent")
	if nsEvent == 0 {
		return
	}
	p := msgNSPoint(nsEvent, objc.RegisterName("mouseLocation"))
	primaryH := islandPrimaryScreenHeight()
	px := int(math.Round(p.X))
	py := int(math.Round(primaryH - p.Y))
	held := islandSend(nsEvent, "pressedMouseButtons") != 0

	var wantIgnore bool
	notifyDrag := -1  // -1 unchanged, 0 false, 1 true
	notifyHover := -1 // -1 unchanged, 0 false, 1 true

	if expanded {
		// While search is expanded, let clicks outside the NotchShape pass through
		// to other apps so they dismiss the panel naturally.
		wantIgnore = !pointInRect(px, py, hit)
		if wasDragging {
			notifyDrag = 0
		}
		if wasHovered {
			notifyHover = 0
		}
	} else if !held {
		if wasDragging {
			notifyDrag = 0
		}
		inHit := pointInRect(px, py, hit)
		wantIgnore = !inHit
		effectiveHover := inHit && !suppressed
		if effectiveHover != wasHovered {
			if effectiveHover {
				notifyHover = 1
			} else {
				notifyHover = 0
			}
		}
	} else {
		// Mouse button held: detect Finder / browser file & image drags approaching the top edge.
		if wasDragging {
			if pointInRect(px, py, drop) {
				wantIgnore = false
			} else {
				notifyDrag = 0
				wantIgnore = true
			}
		} else if pointInRect(px, py, trig) && dragPasteboardHasFilesOrImages() {
			notifyDrag = 1
			wantIgnore = false
			if wasHovered {
				notifyHover = 0
			}
		} else {
			inHit := pointInRect(px, py, hit)
			wantIgnore = !inHit
		}
	}

	r.mu.Lock()
	if notifyDrag != -1 {
		r.draggingOver = notifyDrag == 1
	}
	if notifyHover != -1 {
		r.hovered = notifyHover == 1
	}
	needSet := !r.hasIgnoring || r.ignoring != wantIgnore
	if needSet {
		r.ignoring = wantIgnore
		r.hasIgnoring = true
	}
	r.mu.Unlock()

	if needSet {
		nsWin := objc.ID(handle)
		if wantIgnore {
			islandSend(nsWin, "setIgnoresMouseEvents:", 1)
		} else {
			islandSend(nsWin, "setIgnoresMouseEvents:", 0)
		}
	}
	if notifyHover != -1 && hoverCB != nil {
		hoverCB(notifyHover == 1)
	}
	if notifyDrag != -1 && dragCB != nil {
		dragCB(notifyDrag == 1)
	}
}

func startIslandRouter(win *mygo.Window, onHoverChange, onDragApproach func(bool)) {
	if win == nil || win.NativeHandle() == 0 {
		return
	}
	if err := loadIslandObjc(); err != nil {
		return
	}
	stopIslandRouter()
	refreshIslandScreenMetrics()

	r := &theIslandRouter
	r.mu.Lock()
	r.winHandle = win.NativeHandle()
	r.onHoverChange = onHoverChange
	r.onDragApproach = onDragApproach
	r.hasIgnoring = false
	r.hovered = false
	r.draggingOver = false
	r.mu.Unlock()

	r.globalBlock = objc.NewBlock(func(_ objc.Block, _ objc.ID) {
		r.handleEvent()
	})
	r.localBlock = objc.NewBlock(func(_ objc.Block, ev objc.ID) objc.ID {
		r.handleEvent()
		return ev
	})
	// MouseMoved | LeftMouseDragged | LeftMouseUp | RightMouseUp
	const mask uintptr = (1 << 5) | (1 << 6) | (1 << 2) | (1 << 4)
	nsEvent := islandClass("NSEvent")
	g := islandSend(nsEvent, "addGlobalMonitorForEventsMatchingMask:handler:", mask, uintptr(r.globalBlock))
	l := islandSend(nsEvent, "addLocalMonitorForEventsMatchingMask:handler:", mask, uintptr(r.localBlock))
	if g != 0 {
		islandSend(g, "retain")
	}
	if l != 0 {
		islandSend(l, "retain")
	}
	r.mu.Lock()
	r.globalMon = g
	r.localMon = l
	r.mu.Unlock()

	// Set initial hit-test state immediately.
	r.handleEvent()
}

func stopIslandRouter() {
	r := &theIslandRouter
	r.mu.Lock()
	g, l := r.globalMon, r.localMon
	gb, lb := r.globalBlock, r.localBlock
	r.globalMon, r.localMon = 0, 0
	r.globalBlock, r.localBlock = 0, 0
	r.winHandle = 0
	r.onHoverChange = nil
	r.onDragApproach = nil
	r.hasIgnoring = false
	r.hovered = false
	r.draggingOver = false
	r.mu.Unlock()

	nsEvent := islandClass("NSEvent")
	if nsEvent != 0 {
		if g != 0 {
			islandSend(nsEvent, "removeMonitor:", g)
			islandSend(g, "release")
		}
		if l != 0 {
			islandSend(nsEvent, "removeMonitor:", l)
			islandSend(l, "release")
		}
	}
	if gb != 0 {
		gb.Release()
	}
	if lb != 0 {
		lb.Release()
	}
}

func updateIslandHitRects(hitRect, dragTriggerRect, dropZoneRect mygo.Rectangle, expanded bool) {
	r := &theIslandRouter
	r.mu.Lock()
	r.hitRect = hitRect
	r.dragTriggerRect = dragTriggerRect
	r.dropZoneRect = dropZoneRect
	r.expanded = expanded
	handle := r.winHandle
	r.mu.Unlock()
	if handle != 0 {
		r.handleEvent()
	}
}

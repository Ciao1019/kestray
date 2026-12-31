package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"kestray/internal/embedding"
	"kestray/internal/search"
)

func main() {
	if handled, code := maybeRunCLI(os.Args[1:], os.Stdout, os.Stderr); handled {
		os.Exit(code)
	}
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}
	registerUpdater()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var app *client
	mygo.App.OnWindowAllClosed(func() {})
	mygo.App.OnSecondInstance(func([]string, string) {
		if app != nil {
			app.showSettings()
		}
	})
	mygo.App.OnActivate(func(_ bool) {
		if app != nil {
			app.showSettings()
		}
	})
	mygo.App.WhenReady(func() {
		data, err := mygo.App.Path(mygo.PathUserData)
		if err != nil {
			mygo.Dialog.Error("无法创建数据目录", err.Error())
			mygo.App.Quit()
			return
		}
		index, err := search.Open(filepath.Join(data, "index"))
		if err != nil {
			mygo.Dialog.Error("无法打开索引", err.Error())
			mygo.App.Quit()
			return
		}
		resources, _ := mygo.App.Path(mygo.PathResources)
		app = newClient(ctx, index, resources, modelDir(resources, data), search.LocalRoots)
		app.folders = standardFolders()
		app.access = nativeDiskAccess()
		app.live = true
		app.desktop = true
		app.enableCommands = true
		app.listApps = mygo.Shell.InstalledApps
		app.fileIcon = mygo.Shell.FileIcon
		app.openAtLogin.Set(mygo.App.OpenAtLogin())

		// Leave the native window controls over the inset settings sidebar.
		app.settingsWin = mygo.NewWindow(mygo.WindowOptions{
			Title:          "Kestray",
			Width:          960,
			Height:         650,
			MinWidth:       540,
			MinHeight:      440,
			TitleBarStyle:  mygo.TitleBarHiddenInset,
			TitleBarHeight: toolbarHeight,
			Hidden:         mygo.App.WasOpenedAtLogin(),
			StateKey:       "settings",
			Content:        ui.View(app.settingsView),
		})
		app.settingsWin.OnClose(func(e *mygo.CloseEvent) {
			if !e.Quitting {
				e.PreventDefault()
				app.settingsWin.Hide()
			}
		})

		// The native material and shadow follow the panel all the way to its rounded edge.
		app.popupWin = mygo.NewWindow(mygo.WindowOptions{
			Title:         "Kestray 搜索",
			Panel:         true,
			Hidden:        true,
			Frameless:     true,
			Transparent:   true,
			Vibrancy:      mygo.VibrancyHUD,
			CornerRadius:  popupRadius,
			Width:         popupWidth,
			Height:        popupBarWindowHeight,
			DisableResize: true,
			Content:       ui.View(app.popupView),
		})
		app.popupWin.OnClose(func(e *mygo.CloseEvent) {
			if !e.Quitting {
				e.PreventDefault()
				app.hidePopup()
			}
		})
		app.popupWin.OnMove(func() {
			app.updatePopupRoom()
		})
		app.popupWin.OnBlur(func() {
			if app.pinned.Peek() || app.dragging || app.pickingImage || time.Now().Before(app.keepPopupOpenUntil) {
				return
			}
			app.hidePopup()
		})

		if app.tray == nil {
			app.setupTray()
		}
		if islandSupported {
			app.initIslandWindow()
		}
		app.initUpdater()
	})
	if err := mygo.App.Run(); err != nil {
		log.Print(err)
	}
	mygo.GlobalShortcut.UnregisterAll()
	cancel()
	if app != nil {
		if app.offUpdater != nil {
			app.offUpdater()
			app.offUpdater = nil
		}
		if app.offDisplays != nil {
			app.offDisplays()
			app.offDisplays = nil
		}
		stopIslandRouter()
		if app.islandWin != nil {
			app.islandWin.Hide()
		}
		if app.tray != nil {
			app.tray.Destroy()
		}
		app.stopSchedulerLoop()
		app.workers.Wait()
		if server := app.server.Peek(); server != nil {
			if app.index != nil {
				server.RemoveEndpoint(app.index.Dir())
			}
			server.Close()
		}
		app.index.Close()
	}
}

func modelDir(resources, data string) string {
	if dir := os.Getenv("KESTRAY_MODEL_DIR"); dir != "" {
		return dir
	}
	parent := resources
	if filepath.Base(filepath.Dir(resources)) == "Contents" {
		parent = filepath.Join(resources, "..", "..", "..")
	}
	if dir := filepath.Join(parent, "models"); embedding.Installed(dir) {
		return dir
	}
	return filepath.Join(data, "models")
}

type shortcutPreset struct {
	acc, macLabel, winLabel string
}

var shortcutPresets = []shortcutPreset{
	{"Alt+Space", "⌥ Space", "Alt + Space"},
	{"Alt+Shift+Space", "⌥ ⇧ Space", "Alt + Shift + Space"},
	{"CommandOrControl+Shift+Space", "⌘ ⇧ Space", "Ctrl + Shift + Space"},
	{"Ctrl+Space", "⌃ Space", "Ctrl + Space"},
}

func shortcutDisplay(acc string) string {
	for _, p := range shortcutPresets {
		if p.acc == acc {
			if runtime.GOOS == "darwin" {
				return p.macLabel
			}
			return p.winLabel
		}
	}
	return acc
}

type client struct {
	ctx                                    context.Context
	workers                                sync.WaitGroup
	index                                  *search.Index
	resources, models                      string
	settingsCtx, popupCtx                  *ui.Context
	settingsWin, popupWin, islandWin       *mygo.Window
	islandCtx                              *ui.Context
	islandEnabled                          *ui.Signal[bool]
	islandExpanded                         *ui.Signal[bool]
	islandHover, islandDropOver            *ui.Signal[bool]
	islandNotch, popupNotch                *ui.Signal[notchGeometry]
	islandDisplayID                        int64
	offDisplays                            func()
	updaterEnabled                         *ui.Signal[bool]
	autoCheckUpdates, autoDownloadUpdates  *ui.Signal[bool]
	availableUpdate                        *ui.Signal[string]
	lastUpdateCheck                        *ui.Signal[time.Time]
	offUpdater                             func()
	runUpdateCheck                         func()
	tray                                   *mygo.Tray
	desktop, started                       bool
	query, kind, loading, notice           *ui.Signal[string]
	drives                                 *ui.Signal[[]search.Drive]
	totals                                 *ui.Signal[search.Totals]
	downloaded                             *ui.Signal[int64]
	discover                               func() ([]string, error)
	folders                                []string
	scope                                  search.Scope
	scopeDraft                             *folderDraft
	pendingScopeTab                        string
	choosing                               *ui.Signal[bool]
	schedule                               *ui.Signal[search.UpdateSchedule]
	scheduleWaiting                        *ui.Signal[bool]
	manualOverride                         bool
	userPaused                             bool
	stopScheduler                          context.CancelFunc
	schedulerWG                            sync.WaitGroup
	now                                    func() time.Time
	access                                 *diskAccess
	modelError                             *ui.Signal[string]
	live                                   bool
	catalog                                context.Context
	stopCatalog, stopContent, stopEncoding context.CancelFunc
	stopMedia                              context.CancelFunc
	mediaStatus, mediaNotice               *ui.Signal[string]
	speechEnabled, videoSpeechEnabled      *ui.Signal[bool]
	savingMedia, compacting                *ui.Signal[bool]
	mediaAgain                             bool
	names, content, vectors                *ui.Signal[string]
	paused                                 *ui.Signal[bool]
	denied, failed                         *ui.Signal[int]
	changed                                map[change]bool
	syncing, contentAgain, encodeAgain     bool
	scanningNames, silentScan              bool
	savingScope                            bool
	lastUpdate                             time.Time
	searchAgain                            bool
	hits                                   *ui.Signal[[]search.Hit]
	chosen                                 *ui.Signal[int64]
	server                                 *ui.Signal[*embedding.Server]
	searching, ocr                         *ui.Signal[bool]
	browsingRecent, popupVisible           *ui.Signal[bool]
	imageQuery                             *ui.Signal[*queryImage]
	fileDropOver                           *ui.Signal[bool]
	pinned, widePopup                      *ui.Signal[bool]
	popupRoom                              *ui.Signal[int]
	popupFade, popupHeight                 *ui.Animated
	cancelRun                              func()
	settingsTab                            *ui.Signal[string]
	pickerOpen, peekExpanded               *ui.Signal[bool]
	pickerActive, peekFocus, shownSeq      *ui.Signal[int]
	peekID, running                        *ui.Signal[int64]
	lastRun                                *ui.Signal[string]
	peekSnapshot                           *ui.Signal[search.Hit]
	peekDraft                              *ui.Signal[string]
	peekBack                               bool
	shortcut, shortcutError                *ui.Signal[string]
	registeredShortcut                     string
	openAtLogin                            *ui.Signal[bool]
	input, peekInput                       *ui.TextInputElement
	list                                   *ui.ListElement[search.Hit, int64]
	listScroll                             *ui.ScrollState
	cancelTask, cancelSearch               context.CancelFunc
	cancelTimer                            func()
	openFile                               func(string) error
	revealFile                             func(string) error
	previewFile                            func(string) error
	listApps                               func() ([]mygo.InstalledApp, error)
	launchApp                              func(mygo.InstalledApp) error
	fileIcon                               func(string, int) ([]byte, error)
	pickImageFile                          func() (string, error)
	pickFolders                            func() ([]string, error)
	installedApps                          []mygo.InstalledApp
	appsLoadedAt                           time.Time
	iconCache                              map[string]*ui.Signal[*ui.Bitmap]
	enableCommands, loadingApps, dragging  bool
	pickingImage, pickingFolders           bool
	keepPopupOpenUntil                     time.Time
}

func newClient(ctx context.Context, index *search.Index, resources, models string, discover func() ([]string, error)) *client {
	var preview func(string) error
	if runtime.GOOS == "darwin" {
		preview = mygo.Shell.PreviewItem
	}
	return &client{
		ctx: ctx, index: index, discover: discover, resources: resources, models: models,
		openFile: mygo.Shell.OpenPath, revealFile: mygo.Shell.RevealItem,
		previewFile: preview, launchApp: mygo.Shell.LaunchApp,
		iconCache: make(map[string]*ui.Signal[*ui.Bitmap]),
		query:     ui.NewSignal(""), kind: ui.NewSignal(""), loading: ui.NewSignal(""), notice: ui.NewSignal(""),
		drives:     ui.NewSignalFunc[[]search.Drive](nil, nil),
		totals:     ui.NewSignal(search.Totals{}),
		downloaded: ui.NewSignal[int64](-1),
		choosing:   ui.NewSignal(false), modelError: ui.NewSignal(""),
		schedule:        ui.NewSignal(search.DefaultUpdateSchedule()),
		scheduleWaiting: ui.NewSignal(false),
		mediaStatus:     ui.NewSignal(""), mediaNotice: ui.NewSignal(""),
		speechEnabled: ui.NewSignal(true), videoSpeechEnabled: ui.NewSignal(false),
		savingMedia: ui.NewSignal(false), compacting: ui.NewSignal(false),
		names: ui.NewSignal(""), content: ui.NewSignal(""), vectors: ui.NewSignal(""),
		paused: ui.NewSignal(false), denied: ui.NewSignal(0), failed: ui.NewSignal(0),
		hits:   ui.NewSignalFunc[[]search.Hit](nil, nil),
		chosen: ui.NewSignal[int64](0), server: ui.NewSignal[*embedding.Server](nil),
		searching: ui.NewSignal(false), ocr: ui.NewSignal(true),
		browsingRecent: ui.NewSignal(false), popupVisible: ui.NewSignal(false),
		imageQuery: ui.NewSignal[*queryImage](nil), fileDropOver: ui.NewSignal(false),
		pinned: ui.NewSignal(false), widePopup: ui.NewSignal(false),
		popupRoom:     ui.NewSignal(popupExpandedHeight),
		islandEnabled: ui.NewSignal(false), islandExpanded: ui.NewSignal(false),
		islandHover: ui.NewSignal(false), islandDropOver: ui.NewSignal(false),
		islandNotch: ui.NewSignal(notchGeometry{}), popupNotch: ui.NewSignal(notchGeometry{}),
		updaterEnabled:   ui.NewSignal(false),
		autoCheckUpdates: ui.NewSignal(true), autoDownloadUpdates: ui.NewSignal(false),
		availableUpdate: ui.NewSignal(""), lastUpdateCheck: ui.NewSignal(time.Time{}),
		settingsTab: ui.NewSignal("overview"),
		pickerOpen:  ui.NewSignal(false), peekExpanded: ui.NewSignal(false),
		pickerActive: ui.NewSignal(0), peekFocus: ui.NewSignal(-1), shownSeq: ui.NewSignal(0),
		peekID: ui.NewSignal[int64](0), peekSnapshot: ui.NewSignal(search.Hit{}),
		running: ui.NewSignal[int64](0), lastRun: ui.NewSignal(""),
		peekDraft: ui.NewSignal(""),
		shortcut:  ui.NewSignal("Alt+Space"), shortcutError: ui.NewSignal(""),
		openAtLogin: ui.NewSignal(false),
	}
}

func (a *client) primaryCtx() *ui.Context {
	if a.settingsCtx != nil {
		return a.settingsCtx
	}
	return a.popupCtx
}

func (a *client) searchTimerCtx() *ui.Context {
	if a.popupCtx != nil {
		return a.popupCtx
	}
	return a.settingsCtx
}

func (a *client) toast(msg string) {
	if c := a.primaryCtx(); c != nil {
		c.Toast(msg)
	}
}

func (a *client) showErrorOn(c *ui.Context, err error) {
	if err == nil {
		return
	}
	if c != nil {
		c.Toast(err.Error())
	} else {
		a.toast(err.Error())
	}
}

func (a *client) showError(err error) {
	a.showErrorOn(nil, err)
}

func (a *client) rebuildTray() {
	if !a.desktop || a.tray == nil {
		return
	}
	a.tray.Destroy()
	a.tray = nil
	a.setupTray()
}

func (a *client) setupTray() {
	items := []*mygo.MenuItem{
		{Label: "搜索文件 (" + shortcutDisplay(a.shortcut.Peek()) + ")", Click: func(*mygo.MenuItem, *mygo.Window) { a.showPopup() }},
		{Label: "设置与索引进度…", Click: func(*mygo.MenuItem, *mygo.Window) { a.showSettings() }},
	}
	if islandSupported {
		islandLabel := "显示顶部灵动岛"
		if a.islandEnabled.Peek() {
			islandLabel = "隐藏顶部灵动岛"
		}
		items = append(items,
			mygo.Separator(),
			&mygo.MenuItem{Label: islandLabel, Click: func(*mygo.MenuItem, *mygo.Window) { a.toggleIslandEnabled() }},
		)
	}
	updateLabel := "检查更新…"
	if avail := a.availableUpdate.Peek(); avail != "" {
		updateLabel = "检查更新… (v" + avail + " 可用)"
	}
	items = append(items,
		mygo.Separator(),
		&mygo.MenuItem{Label: updateLabel, Click: func(*mygo.MenuItem, *mygo.Window) { a.checkForUpdates() }},
		&mygo.MenuItem{Label: "刷新索引", Click: func(*mygo.MenuItem, *mygo.Window) { a.refresh() }},
		&mygo.MenuItem{Label: "暂停索引", Click: func(*mygo.MenuItem, *mygo.Window) { a.pause() }},
		mygo.Separator(),
		&mygo.MenuItem{Label: "退出 Kestray", Role: mygo.RoleQuit},
	)
	menu := mygo.NewMenu(items)
	icon, template := trayIcon(runtime.GOOS)
	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:             "kestray",
		Icon:           icon,
		IconIsTemplate: template,
		ToolTip:        "Kestray 本地搜索",
		Menu:           menu,
	})
	if err != nil {
		log.Println("tray:", err)
		return
	}
	tray.SetAccessibilityLabel("Kestray 本地搜索")
	a.tray = tray
}

func (a *client) activeInput() *ui.TextInputElement {
	if a.inPeekPeek() && a.peekInput != nil {
		return a.peekInput
	}
	return a.input
}

func (a *client) focusActiveInput() {
	if inp := a.activeInput(); inp != nil {
		inp.Focus()
	}
}

func (a *client) focusAndSelectInput() {
	inp := a.activeInput()
	if inp == nil {
		return
	}
	q := []rune(a.activeInputValuePeek())
	inp.Focus()
	inp.SetTextSelection(0, len(q))
}

func (a *client) showPopup() {
	wasIsland := a.islandExpanded.Peek()
	reopening := !a.popupVisible.Peek() || wasIsland
	if wasIsland {
		a.islandExpanded.Set(false)
		if a.islandWin != nil {
			resignIslandKey(a.islandWin)
		}
	}
	a.islandHover.Set(false)
	a.islandDropOver.Set(false)
	a.popupVisible.Set(true)
	a.pickerOpen.Set(false)
	a.closePeek()
	a.shownSeq.Update(func(n int) int { return n + 1 })
	a.refreshApps(false)
	if reopening && a.popupExpandedPeek() {
		a.requestSearch()
	}
	if a.popupWin != nil {
		a.positionPopup()
		if a.popupFade != nil {
			a.popupWin.SetOpacity(float64(a.popupFade.Peek()))
		}
		a.popupWin.Show()
		elevateIslandWindow(a.popupWin, false)
		a.popupWin.Focus()
	}
	a.syncIslandWindow()
	if a.popupCtx != nil {
		a.popupCtx.Post(a.focusAndSelectInput)
	} else {
		a.focusAndSelectInput()
	}
}

func (a *client) showIslandPopup() {
	if !islandSupported || !a.islandEnabled.Peek() {
		a.showPopup()
		return
	}
	reopening := !a.popupVisible.Peek() || !a.islandExpanded.Peek()
	if a.popupWin != nil && a.popupWin.IsVisible() {
		a.popupWin.Hide()
	}
	a.islandHover.Set(false)
	a.islandDropOver.Set(false)
	a.islandExpanded.Set(true)
	a.popupVisible.Set(true)
	a.pickerOpen.Set(false)
	a.closePeek()
	a.shownSeq.Update(func(n int) int { return n + 1 })
	a.refreshApps(false)
	if reopening && a.popupExpandedPeek() {
		a.requestSearch()
	}
	if a.islandWin != nil {
		d := mygo.Screen.DisplayNearestPoint(mygo.Screen.CursorScreenPoint())
		if !a.islandWin.IsVisible() || d.ID != a.islandDisplayID {
			a.syncIslandDisplay(d)
			_, stageH := islandStageSize(a.islandNotch.Peek())
			a.popupRoom.Set(stageH - 20)
			if !a.islandWin.IsVisible() {
				a.islandWin.Show()
				configureIslandNSWindow(a.islandWin)
			}
		}
		a.islandWin.Focus()
	}
	if a.islandCtx != nil {
		a.popupCtx = a.islandCtx
		a.islandCtx.Post(a.focusAndSelectInput)
	} else {
		a.focusAndSelectInput()
	}
}

func (a *client) hidePopup() {
	wasIsland := a.islandExpanded.Peek()
	a.cancelPopupRun()
	a.islandExpanded.Set(false)
	a.popupVisible.Set(false)
	a.keepPopupOpenUntil = time.Time{}
	a.pickerOpen.Set(false)
	a.closePeek()
	a.peekBack = false
	a.clearSearch()
	if strings.TrimSpace(a.query.Peek()) == "" && a.kind.Peek() == "" && a.imageQuery.Peek() == nil {
		a.browsingRecent.Set(false)
	}
	if wasIsland && a.islandWin != nil {
		resignIslandKey(a.islandWin)
		if a.islandWin.IsVisible() {
			return
		}
	}
	if a.popupWin != nil && a.popupWin.IsVisible() {
		a.popupWin.Hide()
	}
	a.syncIslandWindow()
}

func (a *client) togglePopup() {
	if a.popupVisible.Peek() && !a.islandExpanded.Peek() && !a.popupDismissing() {
		a.dismissPopup()
	} else {
		a.showPopup()
	}
}

func (a *client) showSettings() {
	a.hidePopup()
	if a.settingsWin != nil {
		a.settingsWin.Show()
		a.settingsWin.Focus()
		mygo.App.Focus()
	}
}

func (a *client) applyShortcut(acc string, persist bool) {
	a.shortcut.Set(acc)
	a.shortcutError.Set("")
	if a.desktop {
		if a.registeredShortcut != "" {
			mygo.GlobalShortcut.Unregister(a.registeredShortcut)
			a.registeredShortcut = ""
		}
		if err := mygo.GlobalShortcut.Register(acc, a.togglePopup); err != nil {
			a.shortcutError.Set("快捷键 " + shortcutDisplay(acc) + " 已被其他应用占用，请切换其他组合键")
		} else {
			a.registeredShortcut = acc
		}
		a.rebuildTray()
	}
	if persist && a.index != nil {
		a.workers.Go(func() {
			if err := a.index.SetShortcut(context.WithoutCancel(a.ctx), acc); err != nil {
				a.post(a.ctx, func() { a.notice.Set(err.Error()) })
			}
		})
	}
}

func (a *client) toggleIslandEnabled() {
	next := !a.islandEnabled.Peek()
	if !next && a.islandExpanded.Peek() {
		a.hidePopup()
	}
	a.islandEnabled.Set(next)
	a.rebuildTray()
	a.syncIslandWindow()
	if a.index != nil {
		a.workers.Go(func() {
			if err := a.index.SetIslandEnabled(context.WithoutCancel(a.ctx), next); err != nil {
				a.post(a.ctx, func() { a.notice.Set("无法保存灵动岛设置 · " + err.Error()) })
			}
		})
	}
}

func (a *client) toggleOpenAtLogin() {
	next := !a.openAtLogin.Peek()
	if a.desktop {
		if err := mygo.App.SetOpenAtLogin(next); err != nil {
			a.toast("无法修改开机启动 · " + err.Error())
			return
		}
	}
	a.openAtLogin.Set(next)
}

func (a *client) startOnce() {
	if a.started || a.index == nil {
		return
	}
	a.started = true
	a.start()
}

// A desktop install must finish onboarding even if no standard folders
// could be discovered. Embedded clients without a picker supply their own roots.
func (a *client) needsScope() bool {
	return (a.desktop || a.folders != nil) && a.scope == nil
}

func (a *client) start() {
	a.refreshApps(true)
	if ocr, err := a.index.OCREnabled(a.ctx); err != nil {
		a.notice.Set(err.Error())
	} else {
		a.ocr.Set(ocr)
	}
	if enabled, err := a.index.SpeechEnabled(a.ctx); err != nil {
		a.notice.Set(err.Error())
	} else {
		a.speechEnabled.Set(enabled)
	}
	if enabled, err := a.index.VideoSpeechEnabled(a.ctx); err != nil {
		a.notice.Set(err.Error())
	} else {
		a.videoSpeechEnabled.Set(enabled)
	}
	if sc, err := a.index.Shortcut(a.ctx); err == nil && sc != "" {
		a.applyShortcut(sc, false)
	} else {
		a.applyShortcut("Alt+Space", false)
	}
	if islandSupported && a.index != nil {
		enabled, enabledErr := a.index.IslandEnabled(a.ctx)
		a.uiPost(func() {
			if enabledErr != nil {
				a.notice.Set(enabledErr.Error())
			} else {
				a.islandEnabled.Set(enabled)
			}
			a.rebuildTray()
			a.syncIslandWindow()
		})
	}
	auto, err := a.index.AutoModel(a.ctx)
	if err != nil {
		a.notice.Set(err.Error())
	} else if auto {
		a.toggleModel(!embedding.Installed(a.models))
	}
	sched := a.index.UpdateSchedule()
	a.schedule.Set(sched)
	a.scope, err = a.index.Scope(a.ctx)
	if err != nil {
		a.notice.Set(err.Error())
		return
	}
	if a.needsScope() {
		a.choosing.Set(true)
		return
	}
	// Only expose the previous catalog once this installation has a scope.
	if drives, err := a.index.Drives(a.ctx); err == nil && len(drives) > 0 {
		a.drives.Set(drives)
	}
	hasExisting := false
	if totals, err := a.index.Totals(a.ctx); err == nil {
		a.totals.Set(totals)
		hasExisting = totals.Entries > 0
	}
	a.restartScheduler()
	if sched.Enabled && !sched.Contains(a.currentTime()) {
		a.pauseForSchedule()
		return
	}
	a.startScan(hasExisting)
}

func (a *client) rememberModel(enabled bool) {
	a.workers.Go(func() {
		if err := a.index.SetAutoModel(context.WithoutCancel(a.ctx), enabled); err != nil {
			a.post(a.ctx, func() { a.notice.Set(err.Error()) })
		}
	})
}

func (a *client) task(message string) context.Context {
	ctx, cancel := context.WithCancel(a.ctx)
	a.cancelTask = cancel
	a.loading.Set(message)
	a.notice.Set("")
	a.modelError.Set("")
	return ctx
}

func (a *client) cancelModel() {
	if a.cancelTask != nil {
		a.cancelTask()
		a.rememberModel(false)
	}
}

func (a *client) finish(err error) {
	if a.cancelTask != nil {
		a.cancelTask()
		a.cancelTask = nil
	}
	a.loading.Set("")
	a.downloaded.Set(-1)
	if err != nil && !errors.Is(err, context.Canceled) {
		a.modelError.Set(err.Error())
		a.notice.Set("语义搜索暂不可用 · " + err.Error())
	}
}

func (a *client) toggleModel(download bool) {
	if a.loading.Peek() != "" {
		return
	}
	if server := a.server.Peek(); server != nil {
		if a.stopEncoding != nil {
			a.stopEncoding()
		}
		if a.index != nil {
			server.RemoveEndpoint(a.index.Dir())
		}
		a.vectors.Set("")
		a.server.Set(nil)
		a.encodeAgain = false
		a.rememberModel(false)
		if a.popupExpandedPeek() {
			a.requestSearch()
		}
		a.workers.Go(server.Close)
		return
	}
	ctx := a.task("正在校验本地模型…")
	if download {
		a.downloaded.Set(0)
		a.loading.Set("正在下载模型…")
	}
	a.workers.Go(func() {
		path, err := embedding.ServerPath(a.resources)
		if err == nil {
			err = embedding.Prepare(ctx, a.models, download, func(n int64) {
				if download {
					a.post(ctx, func() {
						a.downloaded.Set(n)
						a.loading.Set(fmt.Sprintf("下载模型 · %.1f / %.1f MB  %d%%", float64(n)/1e6, float64(embedding.ModelBytes())/1e6, 100*n/embedding.ModelBytes()))
					})
				}
			})
		}
		var server *embedding.Server
		if err == nil {
			a.post(ctx, func() { a.downloaded.Set(-1); a.loading.Set("正在启动 EmbeddingGemma 2…") })
			life, stop := context.WithCancel(a.ctx)
			detach := context.AfterFunc(ctx, stop)
			server, err = embedding.Start(life, path, a.models, os.Stderr)
			if !detach() || err != nil {
				stop()
				if server != nil {
					server.Close()
					server = nil
				}
				if err == nil {
					err = ctx.Err()
				}
			}
		}
		a.uiPost(func() {
			if server != nil && ctx.Err() != nil {
				a.workers.Go(server.Close)
				server = nil
			}
			a.finish(err)
			if server != nil {
				if a.index != nil {
					_ = server.WriteEndpoint(a.index.Dir())
				}
				a.server.Set(server)
				a.rememberModel(true)
				a.workers.Go(func() { a.index.WarmVectors(a.ctx) })
				if a.popupExpandedPeek() {
					a.requestSearch()
				}
				a.encode()
			}
		})
	})
}

func (a *client) clearSearch() {
	if a.cancelTimer != nil {
		a.cancelTimer()
		a.cancelTimer = nil
	}
	if a.cancelSearch != nil {
		a.cancelSearch()
		a.cancelSearch = nil
	}
	a.searchAgain = false
	a.searching.Set(false)
	a.setHits(nil)
}

func (a *client) requestSearch() {
	a.searchAgain = false
	if !a.popupExpandedPeek() {
		a.clearSearch()
		return
	}
	a.search(false)
}

// Background updates reconcile quietly only when a search/recent view is open.
func (a *client) updateResults(force bool) {
	if !a.popupExpandedPeek() {
		return
	}
	interval := 2 * time.Second
	if a.server.Peek() != nil && a.query.Peek() != "" {
		interval = 5 * time.Second
	}
	if !force && time.Since(a.lastUpdate) < interval {
		return
	}
	if a.searching.Peek() {
		a.searchAgain = a.searchAgain || force
		return
	}
	a.lastUpdate = time.Now()
	a.search(true)
}

func (a *client) searchDone() {
	a.searching.Set(false)
	if a.searchAgain {
		a.searchAgain = false
		a.updateResults(true)
	}
}

// Each keystroke starts a new lookup immediately. Background reconciliations
// never set searching=true or clear visible hits before replacements arrive.
func (a *client) search(background bool) {
	if a.cancelTimer != nil {
		a.cancelTimer()
		a.cancelTimer = nil
	}
	if a.cancelSearch != nil {
		a.cancelSearch()
		a.cancelSearch = nil
	}
	if !a.popupExpandedPeek() {
		a.setHits(nil)
		a.searching.Set(false)
		return
	}
	q, kind, server, imgQ := strings.TrimSpace(a.query.Peek()), a.kind.Peek(), a.server.Peek(), a.imageQuery.Peek()
	if imgQ != nil {
		pq := search.ParseQuery(q, kind, time.Now())
		if pq.Conflict || pq.Kind == search.App || pq.Kind == search.Command || pq.Kind == search.Calc || a.index == nil || len(a.drives.Peek()) == 0 || server == nil {
			a.setHits(nil)
			a.searching.Set(false)
			if server == nil && a.loading.Peek() == "" && embedding.Installed(a.models) {
				a.toggleModel(false)
			}
			return
		}
		ctx, cancel := context.WithCancel(a.ctx)
		a.cancelSearch = cancel
		if !background {
			a.searching.Set(true)
			a.lastUpdate = time.Now()
		}
		automatic := a.chosen.Peek()
		imgBytes := imgQ.data
		a.workers.Go(func() {
			hits, err := a.index.SearchImage(ctx, server, imgBytes, q, kind)
			a.post(ctx, func() {
				if err != nil {
					a.notice.Set("以图搜图不可用 · " + err.Error())
				} else {
					follow := !background && automatic == a.chosen.Peek()
					a.setHits(hits)
					if top := a.hits.Peek(); follow && len(top) > 0 {
						a.chosen.Set(top[0].ID)
						a.scrollListToTop()
					}
				}
				a.searchDone()
			})
		})
		return
	}
	launcherTop, appPaths := a.launcherHits(q, kind)
	pq := search.ParseQuery(q, kind, time.Now())
	if pq.Conflict || pq.Kind == search.App || pq.Kind == search.Command || pq.Kind == search.Calc || a.index == nil || len(a.drives.Peek()) == 0 {
		a.setHits(launcherTop)
		if !background && len(launcherTop) > 0 {
			a.scrollListToTop()
		}
		a.searching.Set(false)
		return
	}
	ctx, cancel := context.WithCancel(a.ctx)
	a.cancelSearch = cancel
	if !background {
		a.searching.Set(true)
		keep := slices.Clone(launcherTop)
		if pq.Text != "" {
			needle := strings.ToLower(pq.Text)
			for _, h := range a.hits.Peek() {
				if h.ID > 0 && !h.Semantic && pq.MatchHit(h) &&
					(len(search.Matches(h.Name(), pq.Text)) > 0 || (h.Body != "" && strings.Contains(strings.ToLower(h.Body), needle))) {
					if !(h.Kind == search.Directory && appPaths[h.Path]) {
						keep = append(keep, h)
					}
				}
			}
		}
		a.setHits(keep)
		if len(keep) > 0 {
			a.scrollListToTop()
		}
		a.lastUpdate = time.Now()
	}
	automatic := a.chosen.Peek()
	var lexical, semantic []search.Hit
	full := search.NeedsFullSearch(pq.Text)
	related := server != nil && strings.TrimSpace(pq.Text) != ""
	preview := true
	publish := func() {
		done := !preview && !full && !related
		if done || (!background && !preview) {
			follow := !background && automatic == a.chosen.Peek()
			merged := mergeWithLauncherHits(launcherTop, appPaths, search.MergeRelated(lexical, semantic))
			a.setHits(merged)
			if top := a.hits.Peek(); follow && len(top) > 0 {
				automatic = top[0].ID
				a.chosen.Set(automatic)
				a.scrollListToTop()
			}
		}
		if done {
			a.searchDone()
		}
	}
	a.workers.Go(func() {
		hits, err := a.index.SearchInstant(ctx, q, kind)
		a.post(ctx, func() {
			if !preview {
				return
			}
			preview = false
			if err == nil {
				lexical = hits
			} else if !full {
				a.notice.Set(err.Error())
			}
			publish()
		})
	})
	if !full && !related {
		return
	}
	timerCtx := a.searchTimerCtx()
	if timerCtx == nil {
		return
	}
	a.cancelTimer = timerCtx.After(130*time.Millisecond, func() {
		if ctx.Err() != nil {
			return
		}
		a.cancelTimer = nil
		if full {
			a.workers.Go(func() {
				hits, err := a.index.Search(ctx, q, kind)
				a.post(ctx, func() {
					full = false
					if err != nil {
						a.notice.Set(err.Error())
					} else {
						preview = false
						lexical = hits
					}
					publish()
				})
			})
		}
		if related {
			a.workers.Go(func() {
				hits, err := a.index.Related(ctx, server, q, kind, nil)
				a.post(ctx, func() {
					related = false
					if err != nil {
						a.notice.Set("语义搜索不可用 · " + err.Error())
					} else {
						semantic = hits
					}
					publish()
				})
			})
		}
	})
}

func (a *client) setHits(hits []search.Hit) {
	hits = groupHits(hits)
	if !slices.Equal(a.hits.Peek(), hits) {
		a.hits.Set(hits)
	}
	if pid := a.peekID.Peek(); pid != 0 {
		if len(hits) == 0 {
			a.closePeek()
		} else {
			for _, h := range hits {
				if h.ID == pid {
					a.peekSnapshot.Set(h)
					break
				}
			}
		}
	}
	for _, hit := range hits {
		if hit.ID == a.chosen.Peek() {
			return
		}
	}
	var first int64
	if len(hits) > 0 {
		first = hits[0].ID
	}
	a.chosen.Set(first)
}

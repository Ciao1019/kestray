package main

import (
	"cmp"
	"context"
	"errors"
	"hash/fnv"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"kestray/internal/i18n"
	"kestray/internal/search"
)

type systemCommand struct {
	id       string
	title    string
	subtitle string
	aliases  []string
	run      func(*client)
}

func trashConfirmation() mygo.MessageOptions {
	return mygo.MessageOptions{
		Title:              i18n.T("清空废纸篓"),
		Message:            i18n.T("确定要永久清空废纸篓中的所有项目吗？"),
		Detail:             i18n.T("此操作无法撤销。"),
		Buttons:            []string{i18n.T("取消"), i18n.T("清空废纸篓")},
		DefaultButton:      0,
		CancelButton:       0,
		DestructiveButtons: []int{1},
	}
}

func (a *client) builtinCommands() []systemCommand {
	power := systemCommand{
		id: "lock_screen", title: i18n.T("锁定屏幕"), subtitle: i18n.T("系统安全 · 锁定当前 Windows 会话"),
		aliases: []string{"lock", "lock screen", "锁屏", "锁定屏幕"},
		run: func(c *client) {
			c.hidePopup()
			c.workers.Go(func() {
				if err := lockOrSleepScreen(); err != nil {
					c.post(c.ctx, func() { c.toast(i18n.T("操作失败 · ") + err.Error()) })
				}
			})
		},
	}
	if runtime.GOOS == "darwin" {
		power.id = "display_sleep"
		power.title = i18n.T("关闭显示器")
		power.subtitle = i18n.T("系统电源 · 仅息屏，锁定时间取决于系统设置")
		power.aliases = []string{"display sleep", "sleep", "息屏", "显示器休眠"}
	}
	cmds := []systemCommand{
		{
			id:       "settings",
			title:    i18n.T("打开 Kestray 设置与索引进度"),
			subtitle: i18n.T("Kestray · 索引进度、搜索与识别、快捷键"),
			aliases:  []string{"settings", "preferences", "kestray", "设置", "索引进度", "偏好设置"},
			run: func(c *client) {
				c.showSettings()
			},
		},
		{
			id:       "refresh",
			title:    i18n.T("立即刷新文件索引"),
			subtitle: i18n.T("Kestray · 增量扫描本机磁盘最新变更"),
			aliases:  []string{"refresh", "reindex", "rescan", "刷新索引", "重新扫描", "更新索引"},
			run: func(c *client) {
				c.hidePopup()
				c.refresh()
			},
		},
		{
			id:       "check_updates",
			title:    i18n.T("检查软件更新"),
			subtitle: i18n.T("Kestray · 检查并安装 GitHub Releases 上的新版本"),
			aliases:  []string{"update", "updates", "check update", "check for updates", "检查更新", "更新", "升级"},
			run: func(c *client) {
				c.hidePopup()
				c.checkForUpdates()
			},
		},
		{
			id:       "copy_ip",
			title:    i18n.T("复制本机局域网 IP 地址"),
			subtitle: i18n.T("网络工具 · 检测当前活跃 IPv4 地址并复制到剪贴板"),
			aliases:  []string{"ip", "local ip", "lan ip", "ipv4", "本机ip", "局域网地址"},
			run: func(c *client) {
				ip := detectLocalIPv4()
				if ip == "" {
					c.showErrorOn(c.popupCtx, errors.New(i18n.T("未检测到活跃的局域网 IPv4 地址")))
					return
				}
				c.copyTextFromPopup(ip, i18n.T("已复制本机 IP: ")+ip)
			},
		},
		{
			id:       "dark_mode",
			title:    i18n.T("切换系统深色 / 浅色外观"),
			subtitle: i18n.T("系统外观 · 一键切换桌面深色与浅色主题"),
			aliases:  []string{"dark mode", "light mode", "theme", "appearance", "深色模式", "浅色模式", "暗黑模式", "切换外观", "夜间模式"},
			run: func(c *client) {
				c.hidePopup()
				c.workers.Go(func() {
					if err := toggleSystemDarkMode(); err != nil {
						c.post(c.ctx, func() { c.toast(i18n.T("切换外观失败 · ") + err.Error()) })
					}
				})
			},
		},
		power,
		{
			id:       "empty_trash",
			title:    i18n.T("清空废纸篓"),
			subtitle: i18n.T("系统维护 · 永久清理废纸篓中的已删除文件"),
			aliases:  []string{"trash", "empty trash", "recycle bin", "清空废纸篓", "清空回收站"},
			run: func(c *client) {
				if !c.desktop {
					return
				}
				c.hidePopup()
				c.workers.Go(func() {
					res, err := mygo.Dialog.Message(trashConfirmation())
					if err != nil || res.Button != 1 {
						return
					}
					if err := emptySystemTrash(); err != nil {
						c.post(c.ctx, func() { c.toast(i18n.T("清空废纸篓失败 · ") + err.Error()) })
					} else {
						c.post(c.ctx, func() { c.toast(i18n.T("废纸篓已清空")) })
					}
				})
			},
		},
	}
	if runtime.GOOS == "darwin" {
		cmds = append(cmds, systemCommand{
			id:       "toggle_hidden",
			title:    i18n.T("切换访达显示隐藏文件"),
			subtitle: i18n.T("访达设置 · 切换 Finder 是否显示以点号开头的隐藏文件"),
			aliases:  []string{"hidden files", "dotfiles", "finder hidden", "隐藏文件", "显示隐藏文件"},
			run: func(c *client) {
				c.hidePopup()
				c.workers.Go(func() {
					if err := toggleFinderHiddenFiles(); err != nil {
						c.post(c.ctx, func() { c.toast(i18n.T("切换失败 · ") + err.Error()) })
					} else {
						c.post(c.ctx, func() { c.toast(i18n.T("已切换访达隐藏文件显示状态")) })
					}
				})
			},
		})
	}
	return cmds
}

func negativeHashID(prefix, key string) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(prefix))
	_, _ = h.Write([]byte{':'})
	_, _ = h.Write([]byte(key))
	v := int64(h.Sum64() & 0x3fffffffffffffff)
	return -(v + 1000)
}

func appHitID(app mygo.InstalledApp) int64 {
	return negativeHashID("app", app.ID+"|"+app.Path)
}

func commandHitID(id string) int64 {
	return negativeHashID("cmd", id)
}

func bundleStem(appPath string) string {
	if appPath == "" || strings.HasPrefix(appPath, "shell:") {
		return ""
	}
	base := filepath.Base(appPath)
	ext := filepath.Ext(base)
	if strings.EqualFold(ext, ".app") || strings.EqualFold(ext, ".exe") || strings.EqualFold(ext, ".lnk") {
		return strings.TrimSuffix(base, ext)
	}
	return base
}

func friendlyAppSubtitle(app mygo.InstalledApp) string {
	loc := app.Path
	switch runtime.GOOS {
	case "darwin":
		dir := filepath.Dir(app.Path)
		if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(dir, home) {
			loc = "~" + dir[len(home):]
		} else {
			loc = dir
		}
	case "windows":
		if strings.HasPrefix(app.Path, "shell:") {
			loc = i18n.T("Windows 应用")
		} else {
			loc = filepath.Dir(app.Path)
		}
	}
	stem := bundleStem(app.Path)
	if stem != "" && !strings.EqualFold(stem, app.Name) {
		return stem + " · " + loc
	}
	return loc
}

func (a *client) refreshApps(force bool) {
	if a.listApps == nil || a.loadingApps {
		return
	}
	if !force && len(a.installedApps) > 0 && time.Since(a.appsLoadedAt) < 30*time.Second {
		return
	}
	a.loadingApps = true
	fn := a.listApps
	a.workers.Go(func() {
		apps, err := fn()
		a.uiPost(func() {
			a.loadingApps = false
			if err != nil {
				return
			}
			a.installedApps = apps
			a.appsLoadedAt = time.Now()
			if a.popupExpandedPeek() {
				a.updateResults(true)
			}
		})
	})
}

func (a *client) appIconSignal(path string) *ui.Signal[*ui.Bitmap] {
	if a.iconCache == nil {
		a.iconCache = make(map[string]*ui.Signal[*ui.Bitmap])
	}
	if sig, ok := a.iconCache[path]; ok {
		return sig
	}
	sig := ui.NewSignal[*ui.Bitmap](nil)
	a.iconCache[path] = sig
	if path == "" || a.fileIcon == nil {
		return sig
	}
	loader := a.fileIcon
	a.workers.Go(func() {
		data, err := loader(path, 72)
		if err != nil || len(data) == 0 {
			return
		}
		bmp, err := ui.DecodeBitmap(data)
		if err != nil || bmp == nil {
			return
		}
		a.uiPost(func() {
			sig.Set(bmp)
		})
	})
	return sig
}

// launcherHits computes instant in-memory matches across Calculator, Installed
// Applications, and System Quick Commands for the current raw query & UI kind.
func (a *client) launcherHits(rawQuery, uiKind string) (top []search.Hit, appPaths map[string]bool) {
	appPaths = make(map[string]bool, len(a.installedApps))
	for _, app := range a.installedApps {
		if app.Path != "" {
			appPaths[app.Path] = true
		}
	}

	pq := search.ParseQuery(rawQuery, uiKind, time.Now())
	if pq.Conflict {
		return nil, appPaths
	}

	// 1. Inline Calculator (only in "All" tab without file-only filters).
	if (pq.Kind == "" || pq.Kind == search.Calc) && !pq.HasFilePredicates() {
		if calcHit, ok := search.EvalCalc(rawQuery); ok {
			top = append(top, calcHit)
		}
	}

	// If filtered to a specific file kind (doc/pdf/image/audio/video/folder) or file extension/size/date,
	// skip apps and commands.
	if (pq.Kind != "" && pq.Kind != search.App && pq.Kind != search.Command) || pq.HasFilePredicates() {
		return top, appPaths
	}

	q := strings.TrimSpace(pq.Text)
	type scoredHit struct {
		hit      search.Hit
		tier     int
		rank     int
		frecency float64
	}
	var candidates []scoredHit

	// 2. Installed Applications
	if pq.Kind == "" || pq.Kind == search.App {
		for _, app := range a.installedApps {
			hit := search.Hit{
				ID:       appHitID(app),
				Path:     app.Path,
				Kind:     search.App,
				Source:   "app",
				Title:    app.Name,
				Subtitle: friendlyAppSubtitle(app),
				AppID:    app.ID,
			}
			frec := 0.0
			if a.index != nil {
				frec = a.index.Frecency(a.ctx, search.UsageKey(hit))
			}
			if q == "" {
				if pq.Kind == search.App || frec > 0 {
					candidates = append(candidates, scoredHit{hit: hit, tier: 0, rank: 0, frecency: frec})
				}
				continue
			}
			bestRank := -1
			if r, _ := search.MatchName(app.Name, q); r >= 0 {
				bestRank = r
			}
			if stem := bundleStem(app.Path); stem != "" && !strings.EqualFold(stem, app.Name) {
				if r, _ := search.MatchName(stem, q); r >= 0 && (bestRank < 0 || r < bestRank) {
					bestRank = r
				}
			}
			if bestRank >= 0 {
				tier := 0
				if bestRank >= 4 {
					tier = 1
				}
				candidates = append(candidates, scoredHit{hit: hit, tier: tier, rank: bestRank, frecency: frec})
			}
		}
	}

	// 3. System Quick Commands
	if a.enableCommands && (pq.Kind == "" || pq.Kind == search.Command) {
		for _, cmd := range a.builtinCommands() {
			hit := search.Hit{
				ID:       commandHitID(cmd.id),
				Kind:     search.Command,
				Source:   "command",
				Title:    cmd.title,
				Subtitle: cmd.subtitle,
				AppID:    cmd.id,
			}
			frec := 0.0
			if a.index != nil {
				frec = a.index.Frecency(a.ctx, search.UsageKey(hit))
			}
			if q == "" {
				if pq.Kind == search.Command {
					candidates = append(candidates, scoredHit{hit: hit, tier: 1, rank: 0, frecency: frec})
				}
				continue
			}
			bestRank := -1
			if r, _ := search.MatchName(cmd.title, q); r >= 0 {
				bestRank = r
			}
			for _, alias := range cmd.aliases {
				if r, _ := search.MatchName(alias, q); r >= 0 && (bestRank < 0 || r < bestRank) {
					bestRank = r
				}
			}
			if bestRank >= 0 {
				tier := 0
				if bestRank >= 4 {
					tier = 1
				}
				candidates = append(candidates, scoredHit{hit: hit, tier: tier, rank: bestRank, frecency: frec})
			}
		}
	}

	slices.SortStableFunc(candidates, func(x, y scoredHit) int {
		if c := cmp.Compare(x.tier, y.tier); c != 0 {
			return c
		}
		if x.frecency != y.frecency {
			return cmp.Compare(y.frecency, x.frecency)
		}
		if c := cmp.Compare(x.rank, y.rank); c != 0 {
			return c
		}
		if c := cmp.Compare(len(x.hit.Title), len(y.hit.Title)); c != 0 {
			return c
		}
		return strings.Compare(x.hit.Title, y.hit.Title)
	})

	limit := 100
	if pq.Kind == "" {
		if q == "" {
			limit = 4 // At most 4 frequently used apps at top of Recent view
		} else {
			limit = 10 // Keep file search results visible right underneath matching apps
		}
	}
	if len(candidates) > limit {
		candidates = candidates[:limit]
	}
	for _, c := range candidates {
		top = append(top, c.hit)
	}
	return top, appPaths
}

func mergeWithLauncherHits(launcher []search.Hit, appPaths map[string]bool, files []search.Hit) []search.Hit {
	if len(launcher) == 0 && len(appPaths) == 0 {
		return files
	}
	// Lexical and semantic results already have independent budgets.
	out := make([]search.Hit, 0, len(launcher)+len(files))
	out = append(out, launcher...)
	for _, h := range files {
		if h.Kind == search.Directory && appPaths[h.Path] {
			continue
		}
		out = append(out, h)
	}
	return out
}

func (a *client) recordHitUsage(h search.Hit) {
	if a.index == nil {
		return
	}
	key := search.UsageKey(h)
	if key == "" {
		return
	}
	a.workers.Go(func() {
		_ = a.index.RecordUse(context.WithoutCancel(a.ctx), key)
	})
}

func (a *client) copyTextFromPopup(value, toastMsg string) {
	c := a.popupCtx
	if c == nil {
		c = a.primaryCtx()
	}
	if c != nil {
		c.WriteClipboardThen(value, func(err error) {
			if err != nil {
				a.showErrorOn(c, err)
				return
			}
			a.finishPopupAction(toastMsg, nil)
		})
		return
	}
	a.hidePopup()
}

// Only report completion after the system has accepted the action.
// A pinned panel stays available for the next query.
func (a *client) finishPopupAction(message string, err error) {
	if err != nil {
		a.showErrorOn(a.popupCtx, err)
		return
	}
	a.lastRun.Set(message)
	if a.pinned.Peek() {
		return
	}
	if a.popupCtx == nil || a.popupCtx.Preferences().ReduceMotion || a.inPeekPeek() {
		a.hidePopup()
		return
	}
	// Keep the completed line visible briefly as the opened app takes
	// focus. A new query, pin or manual dismissal cancels this timer.
	a.keepPopupOpenUntil = time.Now().Add(620 * time.Millisecond)
	a.cancelRun = a.popupCtx.After(360*time.Millisecond, func() {
		a.cancelRun = nil
		a.dismissPopup()
	})
}

func (a *client) executeHit(h search.Hit) {
	switch h.Kind {
	case search.Calc:
		a.copyTextFromPopup(h.Body, i18n.T("计算结果已复制: ")+h.Body)
		return
	case search.Command:
		a.recordHitUsage(h)
		for _, cmd := range a.builtinCommands() {
			if cmd.id == h.AppID {
				cmd.run(a)
				return
			}
		}
		return
	case search.App:
		a.recordHitUsage(h)
		app := mygo.InstalledApp{Name: h.Title, ID: h.AppID, Path: h.Path}
		for _, candidate := range a.installedApps {
			if candidate.ID == h.AppID && candidate.Path == h.Path {
				app = candidate
				break
			}
		}
		if a.launchApp != nil {
			a.finishPopupAction(i18n.T("已启动：")+h.Name(), a.launchApp(app))
		} else if h.Path != "" {
			a.finishPopupAction(i18n.T("已打开：")+h.Name(), a.openFile(h.Path))
		}
		return
	}

	if _, err := os.Stat(h.Path); err != nil {
		a.showErrorOn(a.popupCtx, errors.New(i18n.T("文件已移动或无法访问，请刷新索引")))
		return
	}
	a.recordHitUsage(h)
	a.finishPopupAction(i18n.T("已打开：")+h.Name(), a.openFile(h.Path))
}

func canPreviewOrDragFile(h search.Hit) bool {
	if h.Path == "" || h.Kind == search.Calc || h.Kind == search.Command {
		return false
	}
	return !strings.HasPrefix(h.Path, "shell:")
}

func (a *client) previewSelectedFromPopup() {
	a.previewHitFromPopup(a.selected())
}

func (a *client) previewHitFromPopup(h search.Hit) {
	if h.ID == 0 || !canPreviewOrDragFile(h) || a.previewFile == nil {
		return
	}
	if _, err := os.Stat(h.Path); err != nil {
		a.showErrorOn(a.popupCtx, errors.New(i18n.T("文件不存在或无法预览")))
		return
	}
	// Quick Look panel on macOS takes key focus briefly when opening; keep
	// the search popup visible alongside the preview panel.
	a.keepPopupOpenUntil = time.Now().Add(900 * time.Millisecond)
	if err := a.previewFile(h.Path); err != nil {
		a.keepPopupOpenUntil = time.Time{}
		a.showErrorOn(a.popupCtx, err)
	}
}

func detectLocalIPv4() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			var ip net.IP
			switch v := addr.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil || ip.IsLoopback() {
				continue
			}
			if v4 := ip.To4(); v4 != nil && !v4.IsLinkLocalUnicast() {
				return v4.String()
			}
		}
	}
	return ""
}

func toggleSystemDarkMode() error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("osascript", "-e", `tell application "System Events" to tell appearance preferences to set dark mode to not dark mode`).Run()
	case "windows":
		script := `$p='HKCU:\SOFTWARE\Microsoft\Windows\CurrentVersion\Themes\Personalize'; $v=(Get-ItemProperty -Path $p -Name AppsUseLightTheme).AppsUseLightTheme; $n=1-$v; Set-ItemProperty -Path $p -Name AppsUseLightTheme -Value $n; Set-ItemProperty -Path $p -Name SystemUsesLightTheme -Value $n`
		return exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", script).Run()
	default:
		return errors.New(i18n.T("当前系统暂不支持自动切换外观"))
	}
}

func lockOrSleepScreen() error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("pmset", "displaysleepnow").Run()
	case "windows":
		return exec.Command("rundll32.exe", "user32.dll,LockWorkStation").Run()
	default:
		return errors.New(i18n.T("当前系统暂不支持锁屏指令"))
	}
}

func emptySystemTrash() error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("osascript", "-e", `tell application "Finder" to empty trash`).Run()
	case "windows":
		return exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", "Clear-RecycleBin -Force -ErrorAction SilentlyContinue").Run()
	default:
		return errors.New(i18n.T("当前系统暂不支持清空废纸篓"))
	}
}

func toggleFinderHiddenFiles() error {
	out, _ := exec.Command("defaults", "read", "com.apple.finder", "AppleShowAllFiles").Output()
	cur := strings.ToLower(strings.TrimSpace(string(out)))
	next := "true"
	if cur == "true" || cur == "1" || cur == "yes" {
		next = "false"
	}
	if err := exec.Command("defaults", "write", "com.apple.finder", "AppleShowAllFiles", "-bool", next).Run(); err != nil {
		return err
	}
	return exec.Command("killall", "Finder").Run()
}

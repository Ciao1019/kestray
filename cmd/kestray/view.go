package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"kestray/internal/embedding"
	"kestray/internal/extract"
	"kestray/internal/search"
)

var (
	muted    = s.Of(s.TextColor(s.Palette.TextMuted), s.FontSize(12.5))
	caption  = s.Of(muted, s.SingleLine(true), s.MinWidth(0))
	emphasis = s.Of(s.FontWeight(s.Semibold), s.FontSize(15), s.TextColor(s.Palette.Text))
	line     = s.Of(s.Align(s.Center), s.Gap(8))
	flex     = s.Of(s.Grow(1), s.MinWidth(0))
	fill     = s.Of(s.Width(s.Fill), s.Height(s.Fill))
	ghost    = s.Of(
		s.BorderWidth(0), s.Background(s.Transparent), s.TextColor(s.Palette.TextMuted),
		s.Radius(9), s.Padding(7, 11), s.Gap(6),
		s.Hover(s.TextColor(s.Palette.Text), s.Background(qaRowHover)),
		s.Pressed(s.Background(qaRowActive)),
	)
)

type category struct {
	kind, name, subtitle string
	icon                 *ui.SVG
}

var filters = []category{
	{"", "全部", "所有类型", iconLayers},
	{search.App, "应用", "本机程序", iconLayoutGrid},
	{extract.Document, "文档", "正文文档", iconFileText},
	{extract.PDF, "PDF", "PDF 文档", iconBookOpenText},
	{extract.Image, "图片", "图片与图上文字", iconImage},
	{extract.Audio, "音频", "音乐与语音文字", iconMusic},
	{extract.Video, "视频", "字幕与画面", iconVideo},
	{search.Directory, "文件夹", "目录位置", iconFolder},
}

func settingsThemes() (*ui.Theme, *ui.Theme) {
	light := ui.LightTheme().WithAccent(s.Hex("#242424"))
	dark := ui.DarkTheme().WithAccent(s.Hex("#E8E8E8"))
	light.Background, light.Surface, light.Border = s.Hex("#FFFFFF"), s.Hex("#F6F6F6"), s.Hex("#DEDEDE")
	dark.Background, dark.Surface, dark.Border = s.Hex("#191919"), s.Hex("#262626"), s.Hex("#444444")
	light.SurfaceHover, light.SurfacePressed = s.Hex("#EDEDED"), s.Hex("#E1E1E1")
	dark.SurfaceHover, dark.SurfacePressed = s.Hex("#323232"), s.Hex("#404040")
	dark.AccentText = s.Hex("#181818")
	for _, theme := range []*ui.Theme{light, dark} {
		theme.Text, theme.TextMuted = theme.Resolve(stInk), theme.Resolve(stSub)
		theme.InactiveAccent = theme.TextMuted
		theme.Danger, theme.Warning, theme.Success = theme.Text, theme.Text, theme.Text
	}
	return light, dark
}

func iconButton(icon *ui.SVG, label string, fn func()) ui.Element {
	return ui.Button("").Label(label).Tooltip(label).Style(ghost, s.Padding(7)).OnClick(fn).Children(func() {
		ui.Icon(icon).Style(s.FontSize(15.5))
	})
}

func (a *client) working() bool {
	return a.names.Get() != "" || a.content.Get() != "" || a.vectors.Get() != "" || a.mediaStatus.Get() != ""
}

func (a *client) workingPeek() bool {
	return a.scanningNames || a.syncing || a.names.Peek() != "" || a.content.Peek() != "" || a.vectors.Peek() != "" || a.mediaStatus.Peek() != ""
}

// view renders the settings and indexing window.
func (a *client) view() { a.settingsView() }

func (a *client) isFirstRunOnboarding() bool {
	return a.choosing.Get() && a.scope == nil
}

func (a *client) activeSection() string {
	if a.choosing.Get() {
		return "scope"
	}
	tab := a.settingsTab.Get()
	if tab == "" {
		return "overview"
	}
	return tab
}

func (a *client) selectSection(id string) {
	if id == "scope" {
		a.choosing.Set(true)
		return
	}
	a.choosing.Set(false)
	a.settingsTab.Set(id)
}

func (a *client) openScopeTab(tab string) {
	a.pendingScopeTab = tab
	if a.scopeDraft != nil {
		a.scopeDraft.tab.Set(tab)
	}
	a.selectSection("scope")
}

func (a *client) refreshLabel() string {
	if a.paused.Get() {
		return "继续索引"
	}
	return "刷新索引"
}

func ratio(done, total int) float64 {
	if total == 0 {
		return 0
	}
	return float64(done) / float64(total)
}

func counted(label string, done, total int) string {
	return fmt.Sprintf("%s · %s / %s · %d%%", label, formatIntComma(done), formatIntComma(total), 100*done/max(total, 1))
}

func (a *client) fraction() float64 {
	if a.loading.Get() != "" {
		if n := a.downloaded.Get(); n >= 0 {
			return float64(n) / float64(embedding.ModelBytes())
		}
		return -1
	}
	if a.names.Get() != "" {
		return -1
	}
	t := a.totals.Get()
	if a.content.Get() != "" && t.Read < t.Texts {
		return ratio(t.Read, t.Texts)
	}
	if a.vectors.Get() != "" && t.Eligible > 0 {
		return ratio(t.Encoded+t.SkippedVectors-(t.Refining-t.SkippedRefining), t.Eligible)
	}
	return -1
}

func (a *client) status() string {
	if a.paused.Get() {
		return "索引已暂停"
	}
	if msg := a.names.Get(); msg != "" {
		return msg
	}
	t := a.totals.Get()
	if a.content.Get() != "" && t.Read < t.Texts {
		return counted("正文与 OCR", t.Read, t.Texts)
	}
	if a.vectors.Get() != "" && t.Eligible > 0 {
		if n := t.Refining - t.SkippedRefining; n > 0 {
			return fmt.Sprintf("语义可搜 %d / %d · 还需补全 %d 个文件", t.Encoded, t.Eligible, n)
		}
		return counted("语义索引", t.Encoded+t.SkippedVectors, t.Eligible)
	}
	if msg := a.mediaStatus.Get(); msg != "" {
		return msg
	}
	msg := "索引就绪 · 实时监听中"
	if n := a.denied.Get(); n > 0 {
		msg += fmt.Sprintf(" · %d 项无权限", n)
	}
	if n := a.failed.Get(); n > 0 {
		msg += fmt.Sprintf(" · %d 项未完成", n)
	}
	return msg
}

func (a *client) move(delta int) {
	hits := a.hits.Peek()
	n := len(hits)
	if n == 0 {
		return
	}
	i := slices.IndexFunc(hits, func(h search.Hit) bool { return h.ID == a.chosen.Peek() })
	if i < 0 {
		i = 0
	} else {
		i = (i + delta%n + n) % n
	}
	a.chosen.Set(hits[i].ID)
	if a.list != nil {
		a.list.ScrollTo(i, 0, ui.Animation{Duration: motionPress, Ease: motionEase})
	}
}

func (a *client) selected() search.Hit {
	for _, hit := range a.hits.Get() {
		if hit.ID == a.chosen.Get() {
			return hit
		}
	}
	return search.Hit{}
}

func (a *client) openSelectedFromPopup() {
	if h := a.selected(); h.ID != 0 {
		a.openFromPopup(h)
	}
}

func (a *client) cancelPopupRun() {
	if a.cancelRun != nil {
		a.cancelRun()
		a.cancelRun = nil
		if a.running.Peek() == 0 {
			a.keepPopupOpenUntil = time.Time{}
		}
	}
	a.running.Set(0)
}

func (a *client) openFromPopup(h search.Hit) {
	if h.ID == 0 || a.running.Peek() != 0 || a.popupDismissing() {
		return
	}
	if a.popupCtx == nil || a.inPeekPeek() || a.pickerOpen.Peek() || a.popupCtx.Preferences().ReduceMotion {
		a.executeHit(h)
		return
	}
	a.cancelPopupRun()
	a.lastRun.Set("")
	a.running.Set(h.ID)
	a.cancelRun = a.popupCtx.After(popupRunDelay, func() {
		a.cancelRun = nil
		a.running.Set(0)
		if a.popupVisible.Peek() {
			a.executeHit(h)
		}
	})
}

func (a *client) revealSelectedFromPopup() {
	if h := a.selected(); h.ID != 0 && canPreviewOrDragFile(h) {
		a.hidePopup()
		a.showErrorOn(a.popupCtx, a.revealFile(h.Path))
	}
}

func middleTruncatePath(p string, maxRunes int) string {
	r := []rune(p)
	if len(r) <= maxRunes || maxRunes < 12 {
		return p
	}
	tail := maxRunes / 2
	head := maxRunes - tail - 1
	return string(r[:head]) + "…" + string(r[len(r)-tail:])
}

func formatIntComma(n int) string {
	if n < 0 {
		return "-" + formatIntComma(-n)
	}
	str := strconv.Itoa(n)
	if len(str) <= 3 {
		return str
	}
	var out strings.Builder
	rem := len(str) % 3
	if rem > 0 {
		out.WriteString(str[:rem])
		if len(str) > rem {
			out.WriteByte(',')
		}
	}
	for i := rem; i < len(str); i += 3 {
		if i > rem {
			out.WriteByte(',')
		}
		out.WriteString(str[i : i+3])
	}
	return out.String()
}

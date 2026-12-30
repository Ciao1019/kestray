package main

import (
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/audio"
	_ "github.com/egoist/mygo/audio/aac"
	_ "github.com/egoist/mygo/audio/aiff"
	_ "github.com/egoist/mygo/audio/flac"
	_ "github.com/egoist/mygo/audio/mp3"
	_ "github.com/egoist/mygo/audio/mp4"
	_ "github.com/egoist/mygo/audio/vorbis"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"

	"kestray/internal/extract"
	"kestray/internal/i18n"
	"kestray/internal/search"
)

func kindGlyph(kind string) *ui.SVG {
	switch kind {
	case search.Calc:
		return iconCalculator
	case search.Command:
		return iconZap
	}
	for _, f := range filters {
		if f.kind != "" && f.kind == kind {
			return f.icon
		}
	}
	return iconFileText
}

func kindLabel(kind string) string {
	switch kind {
	case search.App:
		return i18n.T("应用")
	case search.Calc:
		return i18n.T("计算器")
	case search.Command:
		return i18n.T("指令")
	case search.Directory:
		return i18n.T("文件夹")
	case extract.Document:
		return i18n.T("文档")
	case extract.PDF:
		return "PDF"
	case extract.Image:
		return i18n.T("图片")
	case extract.Video:
		return i18n.T("视频")
	case extract.Audio:
		return i18n.T("音频")
	default:
		return i18n.T("文件")
	}
}

func hitVerb(kind string) string {
	switch kind {
	case search.App:
		return i18n.T("启动")
	case search.Calc:
		return i18n.T("复制")
	case search.Command:
		return i18n.T("执行")
	default:
		return i18n.T("打开")
	}
}

func hitActionLabel(kind string) string {
	switch kind {
	case search.App:
		return i18n.T("启动应用")
	case search.Calc:
		return i18n.T("复制结果")
	case search.Command:
		return i18n.T("执行指令")
	case search.Directory:
		return i18n.T("打开文件夹")
	default:
		return i18n.T("打开文件")
	}
}

func friendlyDir(path string) string {
	if path == "" {
		return ""
	}
	dir := filepath.Dir(path)
	if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(dir, home) {
		rel := dir[len(home):]
		if rel == "" {
			return "~"
		}
		return "~" + rel
	}
	return dir
}

func compactOneLine(str string) string {
	return strings.Join(strings.Fields(str), " ")
}

const (
	listPadY          float32 = 6
	listPadX          float32 = 10
	groupHeaderFirstH float32 = 24
	groupHeaderH      float32 = 30
	resultRowH        float32 = 42
	resultRowMarginY  float32 = 1
)

func hitRowY(hits []search.Hit, id int64) (float32, bool) {
	if id == 0 {
		return 0, false
	}
	y := listPadY
	for i, h := range hits {
		if i == 0 {
			y += groupHeaderFirstH
		} else if hitGroupLabel(hits[i-1]) != hitGroupLabel(h) {
			y += groupHeaderH
		}
		if h.ID == id {
			return y + resultRowMarginY, true
		}
		y += resultRowH + resultRowMarginY*2
	}
	return 0, false
}

func (a *client) results(maxH func() float32, drawer *ui.Animated) {
	c := ui.Current()
	scroll := a.listScroll
	if scroll == nil {
		scroll = ui.NewScrollState()
	}
	// A spring keeps its speed when the selection changes on the way, so
	// a fast pointer does not restart the move from rest each time.
	pillY := ui.NewAnimated(0, ui.Animation{Spring: motionSpring})
	pillShown := ui.NewSignal(false)
	type pillTarget struct {
		y  float32
		ok bool
	}
	ui.Watch(func() pillTarget {
		y, ok := hitRowY(a.hits.Get(), a.chosen.Get())
		return pillTarget{y: y, ok: ok}
	}, func(t, _ pillTarget) {
		if !t.ok {
			pillShown.Set(false)
			return
		}
		if !pillShown.Peek() || c.Preferences().ReduceMotion {
			pillY.Jump(t.y)
		} else {
			pillY.Set(t.y)
		}
		pillShown.Set(true)
	})

	// Returning from preview fades the list in right away behind the
	// flying tile; returning from the filter panel still waits for it to
	// finish leaving.
	fromPeek := a.peekBack
	a.peekBack = false
	enter := motionInAfter
	if fromPeek {
		enter = motionIn
	}
	ui.Column().Style(
		s.Width(s.Fill), s.MinHeight(0), s.Overflow(s.Clip),
		s.Enter(s.Opacity(0.01)), ui.Animate(enter),
	).Children(func() {
		ui.Show(pillShown, func() {
			ui.Box().Style(
				s.Position(s.Absolute), s.Top(0), s.Left(listPadX), s.Right(listPadX),
				s.Height(resultRowH), s.Radius(10),
				s.Background(qaRowActive), s.BorderWidth(1), s.BorderColor(qaRowBorder),
				s.Y(func() float32 { return pillY.Get() - scroll.Y() }),
			).PassThrough(true).AccessHidden(true)
		})
		a.list = ui.List(a.hits, func(h search.Hit) int64 { return h.ID }, func(h search.Hit, r ui.ListRow) { a.row(h, r, drawer) }).
			Select(a.chosen).
			SelectionColor(s.Transparent).
			Overscan(8).
			RowLabel(func(h search.Hit) string { return h.Name() + " · " + h.Location() }).
			EstimatedRowHeight(resultRowH + resultRowMarginY*2).
			KeepOffset(true).
			MoveAnimation(ui.Animation{Duration: motionPress, Ease: motionEase}).
			RowStyle(s.Of(s.Padding(0), s.Background(s.Transparent)))
		a.list.KeepFocus().TabStop(false).TrackScroll(scroll)
		a.list.Style(
			s.Width(s.Fill),
			s.MaxHeight(maxH),
			s.Padding(listPadY, listPadX),
			s.Cursor(s.CursorDefault),
			s.Background(s.Transparent),
			s.BorderWidth(0),
		).Label(i18n.T("搜索结果"))
		list := a.list
		// The rows under the bottom edge fade out, as in the reference, until
		// the list reaches its end.
		ui.Show(func() bool { return !list.AtEnd() }, func() {
			ui.Box().Style(
				s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(0), s.Height(44),
				ui.GradientFill(listFade),
			).PassThrough(true)
		})
	})
	ui.OnCleanup(func() { a.list = nil })
}

var listFade = ui.LinearGradient{
	Angle: 180,
	From:  s.RGBA(31, 34, 33, 0),
	To:    s.RGBA(31, 34, 33, .88),
}

// Result tiles follow the reference: a pastel square with a tinted glyph.
type hitTile struct {
	bg, fg s.Color
	fill   ui.Gradient
}

var (
	tilePurple = hitTile{bg: s.LightDark(s.Hex("#ECECFF"), s.RGBA(139, 92, 246, 0.20)), fg: s.LightDark(s.Hex("#7547E8"), s.Hex("#B9A2FF"))}
	tileBlue   = hitTile{bg: s.LightDark(s.Hex("#E3EEFD"), s.RGBA(59, 130, 246, 0.20)), fg: s.LightDark(s.Hex("#0B6FB8"), s.Hex("#7DB8FF"))}
	tileCyan   = hitTile{bg: s.LightDark(s.Hex("#C9F3FC"), s.RGBA(34, 211, 238, 0.18)), fg: s.LightDark(s.Hex("#0E6F80"), s.Hex("#6AD8EC"))}
	tileRose   = hitTile{bg: s.LightDark(s.Hex("#FFE6E6"), s.RGBA(244, 63, 94, 0.18)), fg: s.LightDark(s.Hex("#C8323A"), s.Hex("#FF8E97"))}
	tilePink   = hitTile{bg: s.LightDark(s.Hex("#FBE4F2"), s.RGBA(236, 72, 153, 0.18)), fg: s.LightDark(s.Hex("#B5287A"), s.Hex("#F58FCB"))}
	tileOrange = hitTile{bg: s.LightDark(s.Hex("#FFEBD8"), s.RGBA(249, 115, 22, 0.18)), fg: s.LightDark(s.Hex("#B8560F"), s.Hex("#FFB070"))}
	tileGray   = hitTile{bg: s.LightDark(s.Hex("#F0F0F0"), s.RGBA(255, 255, 255, 0.08)), fg: s.LightDark(s.Hex("#555555"), s.Hex("#BBBBBB"))}
	tileAsk    = hitTile{fg: s.Hex("#FFFFFF"), fill: ui.LinearGradient{Angle: 180, From: s.Hex("#0085FF"), To: s.Hex("#8CC0FF")}}

	spinnerArc = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none"><path d="M18.36 5.64A9 9 0 1 0 18.36 18.36" stroke="currentColor" stroke-width="2" stroke-linecap="round"/></svg>`))
)

func tileFor(kind string) hitTile {
	switch kind {
	case search.Calc:
		return tileAsk
	case search.Command, extract.Document:
		return tilePurple
	case search.Directory:
		return tileBlue
	case extract.Image:
		return tileCyan
	case extract.PDF:
		return tileRose
	case extract.Audio:
		return tilePink
	case extract.Video:
		return tileOrange
	}
	return tileGray
}

func hitGroupLabel(h search.Hit) string {
	if h.Semantic {
		return i18n.T("语义相关")
	}
	return kindLabel(h.Kind)
}

// groupHits keeps lexical hits grouped by kind at the top in their original
// group order, and appends semantic hits under a separate bottom group so late
// semantic results never shift or reshuffle already visible lexical rows.
func groupHits(hits []search.Hit) []search.Hit {
	if len(hits) < 2 {
		return hits
	}
	var order []string
	groups := map[string][]search.Hit{}
	var semantic []search.Hit
	for _, h := range hits {
		if h.Semantic {
			semantic = append(semantic, h)
			continue
		}
		g := kindLabel(h.Kind)
		if _, ok := groups[g]; !ok {
			order = append(order, g)
		}
		groups[g] = append(groups[g], h)
	}
	out := make([]search.Hit, 0, len(hits))
	for _, g := range order {
		out = append(out, groups[g]...)
	}
	out = append(out, semantic...)
	return out
}

func (a *client) attachFileDrag(el ui.Element, h search.Hit) ui.Element {
	if !canPreviewOrDragFile(h) {
		return el
	}
	return el.DragDataFrom(func() transfer.Data {
		a.dragging = true
		a.keepPopupOpenUntil = time.Now().Add(600 * time.Millisecond)
		d, _ := transfer.FileData(h.Path)
		return d
	}, transfer.DragOptions{
		Operations: transfer.Copy,
		Done: func(transfer.Result) {
			a.dragging = false
			a.keepPopupOpenUntil = time.Now().Add(250 * time.Millisecond)
		},
	})
}

// Emphasize matched text independently of the row selection.
var matchStyle = s.Of(s.TextColor(qaMarkText))

func matchSpans(text string, hits []search.Match) []ui.Span {
	spans := make([]ui.Span, 0, 2*len(hits)+1)
	start := 0
	for _, hit := range hits {
		if start < hit.Start {
			spans = append(spans, ui.Span{Text: text[start:hit.Start]})
		}
		spans = append(spans, ui.Span{Text: text[hit.Start:hit.End], Style: matchStyle})
		start = hit.End
	}
	if start < len(text) {
		spans = append(spans, ui.Span{Text: text[start:]})
	}
	return spans
}

var titleFont = s.Of(s.FontSize(14.5), s.FontWeight(s.Medium))

func (a *client) rowTitle(c *ui.Context, name string) []ui.Span {
	hits := search.Matches(name, a.query.Get())
	spans := matchSpans(name, hits)
	// Keep a late match visible before SingleLine cuts the end of a long name.
	if len(hits) > 0 && utf8.RuneCountInString(name[:hits[0].Start]) > 12 {
		avail := min(float32(popupWidth), c.Size().Get().Width) - 240
		if avail > 120 && c.ShapeText(name[:hits[0].End], titleFont, 0).Width > avail {
			prefix := []rune(spans[0].Text)
			if len(prefix) > 10 {
				spans[0].Text = "…" + string(prefix[len(prefix)-10:])
			}
		}
	}
	return spans
}

// peekMatch names the tile of a hit in the list and in its preview, so
// that the one flies into the other as the preview opens and closes.
type peekMatch struct{ id int64 }

// hitTileStyle is the pastel square a hit shows in the list and in its
// preview.
func hitTileStyle(h search.Hit) s.Attr {
	t := tileFor(h.Kind)
	tile := s.Of(
		s.Width(30), s.Height(30), s.Radius(8), s.NoShrink(true),
		s.Align(s.Center), s.Justify(s.Center),
	)
	switch {
	case t.fill != nil:
		return s.Of(tile, ui.GradientFill(t.fill))
	case h.Kind != search.App || h.Path == "":
		return s.Of(tile, s.Background(t.bg))
	}
	return tile
}

// hitTileGlyph draws what a hit's tile shows at rest: the icon of an app
// once it is loaded, its glyph until then. extra styles the glyph, as the
// pop it makes when a running row comes back to rest.
func (a *client) hitTileGlyph(h search.Hit, extra ...s.Attr) {
	t := tileFor(h.Kind)
	glyph := func() {
		style := []s.Attr{s.FontSize(16), s.TextColor(t.fg), s.NoShrink(true)}
		ui.Icon(kindGlyph(h.Kind)).Style(append(style, extra...)...)
	}
	if h.Kind != search.App || h.Path == "" {
		glyph()
		return
	}
	sig := a.appIconSignal(h.Path)
	ui.DynamicOn(sig.Get, func(bmp *ui.Bitmap) {
		if bmp == nil {
			glyph()
			return
		}
		ui.Image(bmp).Fit(ui.Contain).Style(s.Width(30), s.Height(30), s.NoShrink(true))
	})
}

// rowTile draws the reference's pastel icon square. While the row runs, the
// glyph gives way to a turning arc.
func (a *client) rowTile(h search.Hit, running func() bool) {
	t := tileFor(h.Kind)
	swap := ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: motionEnter, Ease: motionEase}})
	ui.Box().Style(hitTileStyle(h), ui.Animate(flyMatch(h.ID))).Children(func() {
		ui.Show(running, func() {
			spin := ui.Loop(800*time.Millisecond, ui.Linear)
			ui.Icon(spinnerArc).Style(
				s.FontSize(16), s.TextColor(t.fg),
				s.Rotate(func() float32 { return spin.Get() * 360 }),
				s.Enter(s.Opacity(0.01), s.Scale(0.6)), swap,
			)
		}, func() {
			a.hitTileGlyph(h, s.Enter(s.Opacity(0.01), s.Scale(0.6)), swap)
		})
	})
}

func (a *client) rowDetailText(h search.Hit) string {
	if h.Subtitle != "" {
		return h.Subtitle
	}
	if h.Source != "name" {
		loc := h.Location()
		if h.Body != "" {
			snippet := compactOneLine(h.Excerpt(a.query.Get(), 30))
			if snippet != "" {
				return loc + " · " + snippet
			}
		}
		return loc
	}
	return friendlyDir(h.Path)
}

func semanticBadge() {
	ui.Row().Style(
		s.Align(s.Center), s.Gap(3), s.Padding(3, 7), s.Radius(8), s.NoShrink(true),
		s.Background(qaTagBg),
	).Children(func() {
		ui.Icon(iconBrainCircuit).Style(s.FontSize(12), s.TextColor(qaText))
		ui.Text(i18n.T("语义匹配")).Style(s.FontSize(10.5), s.FontWeight(s.Medium), s.TextColor(qaText), s.NoWrap(true))
	})
}

func (a *client) scrollListToTop() {
	if a.list != nil {
		a.list.ScrollTo(0, s.Start)
	} else if a.listScroll != nil {
		a.listScroll.ScrollTo(0, 0)
	}
}

func (a *client) row(h search.Hit, r ui.ListRow, drawer *ui.Animated) {
	c := ui.Current()
	selected := func() bool { return a.chosen.Get() == h.ID }
	running := func() bool { return a.running.Get() == h.ID }
	// A row heads its group when the hit above it is in another group.
	headed := func() bool {
		i, hits := r.Index(), a.hits.Get()
		if i <= 0 || i >= len(hits) {
			return i == 0
		}
		return hitGroupLabel(hits[i-1]) != hitGroupLabel(hits[i])
	}
	delay := float32(min(ui.Untrack(r.Index), 4)) * 24
	ui.Column().Style(s.Width(s.Fill)).Children(func() {
		ui.Show(headed, func() {
			ui.Row().Style(
				s.Width(s.Fill),
				s.Height(groupHeaderH),
				s.When(func() bool { return r.Index() == 0 }, s.Height(groupHeaderFirstH)),
				s.Align(s.End),
				s.Padding(0, 10, 5, 10),
				drawerReveal(drawer, delay+20),
			).Children(func() {
				ui.Text(hitGroupLabel(h)).Style(
					s.FontSize(11.5), s.FontWeight(s.Semibold),
					s.LetterSpacing(0.3), s.TextColor(qaMuted), s.SingleLine(true),
				)
			})
		})

		row := ui.Row().Style(
			drawerReveal(drawer, delay+40),
			s.Align(s.Center),
			s.Width(s.Fill),
			s.Height(resultRowH),
			s.Margin(resultRowMarginY, 0),
			s.Padding(0, 10),
			s.Gap(10),
			s.Radius(10),
			s.Cursor(s.CursorDefault),
			s.Background(s.Transparent),
		)
		down := ui.NewSignal(false)
		row.KeepFocus().Tooltip(h.Name())
		row.OnHover(func(in bool) {
			if in {
				if a.chosen.Peek() != h.ID {
					a.chosen.Set(h.ID)
				}
			} else {
				// A drag that takes the pointer away never releases the row.
				down.Set(false)
			}
		})
		var pressX, pressY float32
		var pressed bool
		row.ObserveInput(func(ev ui.InputEvent) {
			if ev.Button != 0 {
				return
			}
			switch ev.Kind {
			case ui.InputPointerDown:
				pressed = true
				pressX, pressY = ev.X, ev.Y
				down.Set(true)
				a.chosen.Set(h.ID)
			case ui.InputPointerUp:
				down.Set(false)
				if !pressed {
					return
				}
				pressed = false
				dx := ev.X - pressX
				dy := ev.Y - pressY
				if !ev.Canceled && !a.dragging && dx*dx+dy*dy <= 36 {
					a.openFromPopup(h)
				}
			}
		})
		a.attachFileDrag(row, h)

		row.Children(func() {
			// The press feedback sits on a wrapper of its own: a transition
			// on the row would animate the reveal's opacity and pose too,
			// which change every frame.
			ui.Row().Style(flex, s.Align(s.Center), s.Gap(10),
				s.When(down.Get, s.Scale(0.975), s.Opacity(0.82)), ui.Animate(stEase),
			).PassThrough(true).Children(func() {
				a.rowTile(h, running)

				// Title, then the detail in grey, as "Export tokens  tokens.css".
				ui.Row().Style(s.Align(s.Center), s.Gap(8), flex, s.Width(0)).Children(func() {
					if h.Kind == search.Calc {
						ui.Text(h.Name()).Style(s.SingleLine(true), s.MinWidth(0), titleFont, s.TextColor(qaText)).PassThrough(true)
					} else {
						ui.Spans(func() []ui.Span { return a.rowTitle(c, h.Name()) }).
							Style(s.SingleLine(true), s.MinWidth(0), titleFont, s.TextColor(qaText)).
							PassThrough(true)
					}

					if h.Subtitle != "" || h.Source != "name" || h.Path != "" {
						ui.Text(func() string { return a.rowDetailText(h) }).
							Style(
								s.FontSize(12.5), s.TextColor(qaMuted),
								s.When(selected, s.TextColor(qaSubtle)),
								s.SingleLine(true), s.MinWidth(0), s.Shrink(2),
								s.MaxWidth(s.Percent(45)),
							).PassThrough(true)
					}

					if h.Semantic {
						semanticBadge()
					}
				})

				// The selected row shows its key, on a white cap.
				ui.Show(func() bool { return selected() && !running() }, func() {
					ui.Box().Style(
						s.NoShrink(true),
						s.Enter(s.Opacity(0.01), s.Scale(0.92)),
						s.Exit(s.Opacity(0), s.Scale(0.92)),
						ui.Animate(motionPop),
					).Children(func() {
						kbdKeyOn("↵", qaKbdOnRow)
					})
				})
			})
		})
	})
}

type peekAction struct {
	id, label string
	hints     []string
	run       func()
}

func (a *client) peekActions(h search.Hit) []peekAction {
	if h.ID == 0 {
		return nil
	}
	mod := modKeySymbol()
	actions := []peekAction{
		{
			id:    "open",
			label: hitActionLabel(h.Kind),
			hints: []string{"↵"},
			run:   func() { a.openFromPopup(h) },
		},
	}
	if canPreviewOrDragFile(h) {
		actions = append(actions,
			peekAction{
				id:    "reveal",
				label: i18n.T("在文件夹中显示"),
				hints: []string{mod, "↵"},
				run: func() {
					a.hidePopup()
					a.showErrorOn(a.popupCtx, a.revealFile(h.Path))
				},
			},
			peekAction{
				id:    "copy_path",
				label: i18n.T("复制路径"),
				run: func() {
					if c := a.popupCtx; c != nil {
						c.WriteClipboardThen(h.Path, func(err error) {
							if err != nil {
								a.showErrorOn(c, err)
							} else {
								c.Toast(i18n.T("路径已复制"))
							}
						})
					}
				},
			},
		)
		if h.Kind != search.App && a.previewFile != nil {
			actions = append(actions, peekAction{
				id:    "quicklook",
				label: i18n.T("系统快速预览"),
				hints: []string{"Space"},
				run:   func() { a.previewHitFromPopup(h) },
			})
		}
	}
	return actions
}

type peekIdentity struct {
	id         int64
	path, kind string
	page       int
	start, end int64
}

// peekPanel renders Petrichor QuickAskWikiPeek's in-place card view inside the
// floating bar: slide-in motion, kind/metadata bar, full highlighted title,
// clamped/expandable excerpt or image/media player, and keyboard action chips.
func (a *client) peekPanel(maxH func() float32) {
	key := func() peekIdentity {
		h := a.currentPeekHit()
		return peekIdentity{id: h.ID, path: h.Path, kind: h.Kind, page: h.Page, start: h.Start, end: h.End}
	}
	ui.DynamicOn(key, func(k peekIdentity) {
		if k.id == 0 {
			return
		}
		h := a.currentPeekHitPeek()
		enterX := float32(16)
		if a.peekBack {
			enterX = -16
		}
		ui.ScrollView().Style(
			s.Width(s.Fill),
			s.MaxHeight(maxH),
			s.Padding(12, 18, 16, 18),
			s.Enter(s.Opacity(0.01), s.X(enterX)),
			// It goes back the way it came, and quicker than it came.
			s.Exit(s.Opacity(0), s.X(enterX)),
			ui.Animate(motionIn),
		).KeepFocus().Selectable().Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(12), s.MinWidth(0)).Children(func() {
				// 1. Top meta row (.quick-ask-peek__meta).
				ui.Row().Style(s.Align(s.Center), s.Wrap(true), s.Gap(8), s.Width(s.Fill)).Children(func() {
					// The tile the row showed flies here as the preview opens.
					ui.Box().Style(hitTileStyle(h), ui.Animate(flyMatch(h.ID))).Children(func() {
						a.hitTileGlyph(h)
					})
					ui.Box().Style(s.Padding(3, 7), s.Radius(8), s.Background(qaTagBg)).Children(func() {
						ui.Text(kindLabel(h.Kind)).Style(s.FontSize(10.5), s.FontWeight(s.Semibold), s.TextColor(qaText))
					})
					ui.Show(func() bool { return a.currentPeekHit().Semantic }, semanticBadge)
					metaParts := []string{}
					if h.Source != "name" && h.Kind != search.App && h.Kind != search.Calc && h.Kind != search.Command {
						metaParts = append(metaParts, h.Location())
					}
					if h.Modified > 0 {
						metaParts = append(metaParts, time.Unix(0, h.Modified).Format("2006-01-02 15:04"))
					}
					if h.Size > 0 {
						metaParts = append(metaParts, sizeText(h.Size))
					}
					if len(metaParts) > 0 {
						ui.Text(strings.Join(metaParts, "  ·  ")).Style(s.FontSize(12), s.TextColor(qaSubtle))
					}
				})

				// 2. Title (.quick-ask-peek__title).
				activeTerm := func() string {
					if d := strings.TrimSpace(a.peekDraft.Get()); d != "" {
						return d
					}
					return a.query.Get()
				}
				if h.Kind == search.Calc {
					ui.Text(h.Title).Style(s.FontSize(22), s.FontWeight(s.Semibold), s.TextColor(qaText), s.BreakAll(true)).Selectable()
				} else {
					ui.Spans(func() []ui.Span {
						name := h.Name()
						return matchSpans(name, search.Matches(name, activeTerm()))
					}).Style(s.FontSize(19), s.FontWeight(s.Semibold), s.LineHeight(1.35), s.TextColor(qaText), s.BreakAll(true)).Selectable()
				}

				// 3. Path / Subtitle (.quick-ask-peek__aliases).
				if h.Path != "" {
					pEl := ui.Text(h.Path).Style(s.FontSize(12), s.TextColor(qaMuted), s.LineHeight(1.4), s.BreakAll(true)).Selectable()
					a.attachFileDrag(pEl, h)
				} else if h.Subtitle != "" && h.Body == "" {
					ui.Text(h.Subtitle).Style(s.FontSize(13), s.TextColor(qaSubtle), s.LineHeight(1.5))
				}

				if h.Problem != "" {
					ui.Text(h.Problem).Style(s.FontSize(12), s.TextColor(s.Palette.Danger), s.BreakAll(true))
				}

				// 4. Image / Audio-Video Player / Clamped Body Summary.
				if h.Kind == extract.Image {
					a.preview(h)
				}
				if playable(h) {
					a.media(h, false)
				}
				bodyText := strings.TrimSpace(h.Body)
				if bodyText == "" && h.Subtitle != "" && h.Path != "" {
					bodyText = h.Subtitle
				}
				if bodyText != "" && h.Kind != search.Calc {
					const clampLimit = 260
					longBody := utf8.RuneCountInString(bodyText) > clampLimit
					ui.Box().Style(
						s.Width(s.Fill), s.Padding(11, 13), s.Radius(12),
						s.Background(qaTagBg),
					).Children(func() {
						ui.Spans(func() []ui.Span {
							q := activeTerm()
							shown := bodyText
							if longBody && !a.peekExpanded.Get() {
								shown = h.Excerpt(q, clampLimit)
							}
							return matchSpans(shown, search.Matches(shown, q))
						}).Style(s.FontSize(13.5), s.LineHeight(1.72), s.TextColor(qaText)).Selectable()
					})
					if longBody {
						more := ui.ButtonBase().
							Label(i18n.T("展开或收起全文")).
							Style(s.BorderWidth(0), s.Background(s.Transparent), s.Padding(0, 2)).
							OnClick(func() {
								a.peekExpanded.Update(func(v bool) bool { return !v })
								a.focusActiveInput()
							})
						more.KeepFocus()
						more.Children(func() {
							ui.Text(func() string {
								if a.peekExpanded.Get() {
									return i18n.T("收起")
								}
								return i18n.T("展开全文")
							}).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(qaText))
						})
					}
				} else if h.Kind == search.Calc && h.Subtitle != "" {
					ui.Box().Style(s.Width(s.Fill), s.Padding(10, 12), s.Radius(12), s.Background(qaTagBg)).Children(func() {
						ui.Text(h.Subtitle).Style(s.FontSize(13), s.TextColor(qaSubtle))
					})
				}

				// 5. Keyboard-navigable Quick Action Chips (.quick-ask-peek__chips).
				actions := a.peekActions(h)
				if len(actions) > 0 {
					ui.Column().Style(s.Width(s.Fill), s.Gap(6), s.Padding(4, 0, 0, 0)).Children(func() {
						ui.Text(i18n.T("快捷操作")).Style(s.FontSize(11), s.FontWeight(s.Semibold), s.LetterSpacing(0.5), s.TextColor(qaSubtle))
						ui.Row().Style(s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
							for i, act := range actions {
								idx := i
								action := act
								focused := func() bool { return a.peekFocus.Get() == idx }
								defaultPrimary := func() bool { return idx == 0 && a.peekFocus.Get() < 0 }
								chip := ui.ButtonBase().
									Label(action.label).
									Style(
										s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(6),
										s.Height(30), s.Padding(0, 10), s.Radius(10),
										s.BorderWidth(1), s.BorderColor(s.Transparent),
										s.Background(qaTagBg), s.TextColor(qaText),
										s.Hover(s.Background(qaRowActive)),
										s.When(defaultPrimary, s.Background(qaChipBg), s.BorderColor(qaBorder)),
										s.When(focused, s.BorderColor(qaText), s.Background(qaRowActive)),
									).
									OnHover(func(in bool) {
										if in {
											a.peekFocus.Set(idx)
										}
									}).
									OnClick(action.run)
								chip.KeepFocus()
								chip.Children(func() {
									ui.Text(action.label).Style(s.FontSize(12.5), s.TextColor(qaText), s.NoWrap(true))
									if len(action.hints) > 0 {
										ui.Row().Style(s.Align(s.Center), s.Gap(3), s.NoShrink(true)).Children(func() {
											for _, h := range action.hints {
												kbdKey(h)
											}
										})
									}
								})
							}
						})
					})
				}
			})
		})
	})
}

func (a *client) hitLocation(h search.Hit) {
	ui.Row().Style(line).Children(func() {
		ui.Text(h.Location()).Style(s.FontSize(12.5), s.TextColor(qaText), s.FontWeight(s.Semibold))
		ui.Show(func() bool { return a.currentPeekHit().Semantic }, func() {
			ui.Text(i18n.T("语义匹配")).Style(s.FontSize(12), s.TextColor(qaSubtle))
		})
	})
}

func sizeText(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	if n < 1<<20 {
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}

func previewData(ctx context.Context, h search.Hit) ([]byte, error) {
	if h.Kind == extract.Video {
		return extract.VideoFrameAt(ctx, h.Path, h.Start)
	}
	f, err := os.Open(h.Path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	config, _, err := image.DecodeConfig(f)
	if err != nil {
		return nil, err
	}
	if config.Height <= 0 || config.Width > 32000000/config.Height {
		return nil, errors.New(i18n.T("图片过大"))
	}
	if _, err = f.Seek(0, 0); err != nil {
		return nil, err
	}
	return io.ReadAll(io.LimitReader(f, 24<<20))
}

// Delay only the decoder. Keyboard navigation and new queries can replace
// a selection before it opens a file. Never construct a player to preview it.
func (a *client) preview(h search.Hit) {
	if h.Kind == extract.Image && h.Size > 24<<20 {
		return
	}
	c := ui.Current()
	ctx, cancel := context.WithCancel(a.ctx)
	bitmap := ui.NewSignal[*ui.Bitmap](nil)
	failed := ui.NewSignal(false)
	stop := c.After(160*time.Millisecond, func() {
		a.workers.Go(func() {
			var img *ui.Bitmap
			if ctx.Err() == nil && search.CanRead(h.Path, h.Size, h.Modified) {
				if data, err := previewData(ctx, h); err == nil && ctx.Err() == nil {
					img, _ = ui.DecodeBitmapScaled(data, 640)
				}
			}
			c.Post(func() {
				if ctx.Err() == nil {
					bitmap.Set(img)
					failed.Set(img == nil)
				}
			})
		})
	})
	ui.OnCleanup(func() { stop(); cancel() })
	ui.DynamicOn(bitmap.Get, func(img *ui.Bitmap) {
		if h.Kind == extract.Video {
			if img == nil {
				ui.Text(func() string {
					if failed.Get() {
						return i18n.T("暂无预览")
					}
					return i18n.T("正在加载画面…")
				}).Style(s.FontSize(12), s.TextColor(qaMuted))
			} else {
				ui.Image(img).Fit(ui.Contain).Style(fill, s.Radius(10)).Label(i18n.T("视频预览"))
			}
		} else if img != nil {
			im := ui.Image(img).Fit(ui.Contain).Style(s.Width(s.Fill), s.Height(168), s.Radius(10), s.Background(qaTagBg))
			a.attachFileDrag(im, h)
		}
	})
}

func playable(h search.Hit) bool {
	return h.Kind == extract.Video || (h.Kind == extract.Audio && (h.Source == "clip" || h.Source == "transcript"))
}

// Both audio.Player and ui.VideoPlayer report the actual playback position.
// Wall-clock timers alone would cut off delayed seeks and buffered playback.
type clipPlayer interface {
	Play()
	Pause()
	Playing() bool
	Position() time.Duration
	Seek(time.Duration)
	Err() error
	Close()
}

func openAudio(path string) (*audio.Player, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	player, err := audio.OpenStream(f)
	if err != nil {
		f.Close()
	}
	return player, err
}

func (a *client) media(h search.Hit, compact bool) {
	c := ui.Current()
	ctx, cancel := context.WithCancel(a.ctx)
	ui.OnCleanup(cancel)
	player := ui.NewSignal[clipPlayer](nil)
	loading := ui.NewSignal(false)
	open := func() {
		if loading.Peek() || player.Peek() != nil {
			return
		}
		loading.Set(true)
		a.workers.Go(func() {
			var stream *audio.Player
			var err error
			if !search.CanRead(h.Path, h.Size, h.Modified) {
				err = errors.New(i18n.T("文件已更改或暂时不可读，请刷新索引"))
			} else if h.Kind == extract.Audio && ctx.Err() == nil {
				stream, err = openAudio(h.Path)
			}
			// System video players must be created on the UI thread.
			c.Post(func() {
				if ctx.Err() != nil {
					if stream != nil {
						stream.Close()
					}
					return
				}
				loading.Set(false)
				var p clipPlayer = stream
				if err == nil && h.Kind == extract.Video {
					p, err = video.Open(h.Path)
				}
				if err != nil {
					a.showErrorOn(c, err)
					return
				}
				p.Seek(time.Duration(h.Start) * time.Millisecond)
				p.Play()
				player.Set(p)
			})
		})
	}
	if h.Kind == extract.Video {
		area := s.Of(s.Width(s.Fill), s.Height(func() float32 {
			return max(84, min(168, c.Size().Get().Height-320))
		}))
		if compact {
			area = s.Of(s.Width(148), s.Height(84))
		}
		ui.Box().Style(area, s.Radius(10), s.Background(qaTagBg), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.DynamicOn(player.Get, func(p clipPlayer) {
				if v, ok := p.(*ui.VideoPlayer); ok {
					ui.Video(v).Fit(ui.Contain).Style(fill, s.Position(s.Absolute), s.Insets(0), s.Radius(10)).Label(i18n.T("视频播放"))
				}
			})
			ui.Show(func() bool {
				v, ok := player.Get().(*ui.VideoPlayer)
				return !ok || !v.Ready()
			}, func() { a.preview(h) })
		})
	}
	controls := func() {
		if compact && h.Source == "name" {
			ui.Text(h.Name()).Style(caption)
		} else if h.Source != "name" {
			a.hitLocation(h)
		}
		ui.DynamicOn(player.Get, func(p clipPlayer) {
			if p == nil {
				btn := ui.Button(func() string {
					if loading.Get() {
						return i18n.T("正在打开…")
					}
					if h.Source == "name" {
						return i18n.T("播放视频")
					}
					return i18n.T("播放命中片段")
				}).Disabled(loading).
					Style(
						s.Padding(6, 12), s.Radius(9),
						s.BorderWidth(1), s.BorderColor(qaBorder),
						s.Background(qaKbdBg), s.TextColor(qaText), s.FontSize(12.5),
						s.Hover(s.Background(qaRowActive)),
					).
					OnClick(open)
				btn.KeepFocus()
			} else {
				a.playback(h, p, func() { player.Set(nil) })
			}
		})
	}
	if compact {
		ui.Column().Style(flex, s.Width(0), s.Gap(8)).Children(controls)
	} else {
		controls()
	}
}

func (a *client) playback(h search.Hit, p clipPlayer, closePlayer func()) {
	c := ui.Current()
	const tick = 80 * time.Millisecond
	start, end := time.Duration(h.Start)*time.Millisecond, time.Duration(h.End)*time.Millisecond
	position := ui.NewSignal(start)
	paused := ui.NewSignal(false)
	finished := false
	var stop func()
	var update func()
	update = func() {
		if err := p.Err(); err != nil {
			a.showErrorOn(c, err)
			closePlayer()
			return
		}
		now := p.Position()
		position.Set(now)
		if !p.Playing() || end > start && now >= end {
			p.Pause()
			finished = true
			paused.Set(true)
			return
		}
		stop = c.After(tick, update)
	}
	stop = c.After(tick, update)
	ui.OnCleanup(func() { stop(); p.Close() })
	play := func(restart bool) {
		stop()
		if restart || finished {
			p.Seek(start)
			position.Set(start)
			finished = false
		}
		p.Play()
		paused.Set(false)
		stop = c.After(tick, update)
	}
	ui.Row().Style(line).Children(func() {
		btn := ui.Button(func() string {
			if paused.Get() {
				if finished {
					return i18n.T("重新播放")
				}
				return i18n.T("继续播放")
			}
			return i18n.T("暂停")
		}).Style(
			s.Padding(5, 11), s.Radius(9),
			s.BorderWidth(1), s.BorderColor(qaBorder),
			s.Background(qaKbdBg), s.TextColor(qaText), s.FontSize(12),
		).OnClick(func() {
			if paused.Peek() {
				play(false)
			} else {
				stop()
				p.Pause()
				paused.Set(true)
			}
		})
		btn.KeepFocus()
		ui.Text(func() string {
			sec := int64(position.Get() / time.Second)
			return fmt.Sprintf("%02d:%02d", sec/60, sec%60)
		}).Style(s.FontSize(12), s.TextColor(qaSubtle), s.NoWrap(true))
		ui.Box().Style(flex)
		rBtn := iconButton(iconRotateCCW, i18n.T("从头重播"), func() { play(true) })
		rBtn.KeepFocus()
		xBtn := iconButton(iconX, i18n.T("关闭播放"), closePlayer)
		xBtn.KeepFocus()
	})
}

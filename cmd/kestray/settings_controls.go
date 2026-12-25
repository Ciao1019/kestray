package main

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	stCanvas       = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#191919"))
	stSide         = s.LightDark(s.Hex("#F2F2F2"), s.Hex("#232323"))
	stCard         = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#303030"))
	stEdge         = s.LightDark(s.RGBA(0, 0, 0, 0.075), s.RGBA(255, 255, 255, 0.075))
	stHair         = s.LightDark(s.Hex("#EDEDED"), s.Hex("#303030"))
	stHover        = s.LightDark(s.RGBA(0, 0, 0, 0.038), s.RGBA(255, 255, 255, 0.055))
	stSelect       = s.LightDark(s.Hex("#EAEAEA"), s.Hex("#383838"))
	stFill         = s.LightDark(s.RGBA(0, 0, 0, 0.055), s.RGBA(255, 255, 255, 0.09))
	stFillHover    = s.LightDark(s.RGBA(0, 0, 0, 0.085), s.RGBA(255, 255, 255, 0.13))
	stInk          = s.LightDark(s.Hex("#1D1D1D"), s.Hex("#F5F5F5"))
	stSub          = s.LightDark(s.Hex("#666666"), s.Hex("#ABABAB"))
	stFaint        = s.LightDark(s.Hex("#888888"), s.Hex("#A0A0A0"))
	stIcon         = s.LightDark(s.Hex("#424242"), s.Hex("#DADADA"))
	stHeading      = s.LightDark(s.Hex("#161616"), s.Hex("#FAFAFA"))
	stMuted        = s.LightDark(s.Hex("#737373"), s.Hex("#B4B4B4"))
	stButtonBg     = s.LightDark(s.Hex("#FFFFFF"), s.RGBA(255, 255, 255, 0.10))
	stButtonHover  = s.LightDark(s.Hex("#F7F7F7"), s.RGBA(255, 255, 255, 0.14))
	stButtonPress  = s.LightDark(s.Hex("#EDEDED"), s.RGBA(255, 255, 255, 0.18))
	stButtonEdge   = s.LightDark(s.RGBA(0, 0, 0, 0.11), s.RGBA(255, 255, 255, 0.08))
	stTrack        = s.LightDark(s.Hex("#EEEEEE"), s.Hex("#393939"))
	stSwitchOff    = s.LightDark(s.Hex("#E4E4E1"), s.Hex("#505053"))
	stSwitchOn     = s.LightDark(s.Hex("#2C5BFF"), s.Hex("#456DFF"))
	stWhite        = s.Hex("#FFFFFF")
	stBlue         = s.LightDark(s.Hex("#3984EF"), s.Hex("#68A6FF"))
	stGreen        = s.LightDark(s.Hex("#60C570"), s.Hex("#73D58B"))
	stBarGreen     = s.LightDark(s.Hex("#A0DAA8"), s.Hex("#569F6A"))
	stOrange       = s.LightDark(s.Hex("#F66A21"), s.Hex("#FF9A63"))
	stWarning      = s.LightDark(s.Hex("#B74C14"), s.Hex("#FFAC79"))
	stButtonShadow = s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: s.RGBA(0, 0, 0, 0.045)})
	stCardShadow   = s.Shadow(
		s.BoxShadow{Y: 1, Blur: 2, Color: s.RGBA(0, 0, 0, 0.045)},
		s.BoxShadow{Y: 2, Blur: 6, Spread: -3, Color: s.RGBA(0, 0, 0, 0.055)},
	)

	stButton = s.Of(
		s.Height(28), s.Padding(0, 11), s.Radius(7), s.NoShrink(true), s.Gap(6),
		s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(stInk),
		s.Background(stButtonBg), s.BorderWidth(1), s.BorderColor(stButtonEdge), stButtonShadow,
		s.Hover(s.Background(stButtonHover)), s.Pressed(s.Background(stButtonPress)),
		ui.Animate(stEase),
	)
	stPrimary = s.Of(
		stButton, s.TextColor(s.Palette.AccentText),
		s.Background(s.Palette.Accent), s.BorderColor(s.RGBA(0, 0, 0, 0.08)),
		s.Hover(s.Background(s.Palette.AccentHover)), s.Pressed(s.Background(s.Palette.AccentPressed)),
	)
	stLink = s.Of(
		s.Height(26), s.Padding(0, 6), s.BorderWidth(0), s.Radius(6), s.NoShrink(true),
		s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(stSub), s.Background(s.Transparent),
		s.Hover(s.Background(stHover), s.TextColor(stInk)), s.Pressed(s.Background(stFillHover)),
		ui.Animate(stEase),
	)
	stTitle   = s.Of(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(stInk))
	stDetail  = s.Of(s.FontSize(13), s.LineHeight(1.4), s.TextColor(stMuted))
	stNumber  = s.Of(s.FontSize(13), s.FontFeatures(`"tnum"`), s.TextColor(stSub), s.NoWrap(true))
	stSection = s.Of(s.FontSize(19), s.FontWeight(s.Semibold), s.LetterSpacing(-0.45), s.TextColor(stHeading))
	stBar     = s.Of(s.Height(4), s.Radius(2), s.Background(stTrack), s.TextColor(stGreen))
)

// progressBar shows a fraction that eases to its new value instead of
// jumping there, and the bar of unknown length while it is unknown.
func progressBar(fraction func() float64, label string) {
	eased := ui.Spring(func() float32 { return float32(max(0, fraction())) }, motionDrift)
	ui.Show(func() bool { return fraction() >= 0 }, func() {
		ui.ProgressBar(func() float64 { return float64(eased.Get()) }).Label(label).Style(stBar)
	}, func() {
		ui.ProgressBar(-1).Label(label).Style(stBar)
	})
}

func settingIcon(icon *ui.SVG, size float32) {
	ui.Icon(icon).Style(s.FontSize(size), s.TextColor(stIcon), s.NoShrink(true))
}

// All settings rows share the same neutral tile, including the folder tree.
func itemIcon(icon *ui.SVG) {
	ui.Box().Style(
		s.Width(32), s.Height(32), s.Radius(8), s.NoShrink(true),
		s.Align(s.Center), s.Justify(s.Center), s.Background(stHover),
	).AccessHidden(true).Children(func() {
		settingIcon(icon, 18)
	})
}

func divider() {
	ui.Box().Style(s.Width(s.Fill), s.Height(1), s.NoShrink(true), s.Background(stHair))
}

func card(body func()) {
	ui.Column().Style(s.Width(s.Fill), s.Radius(12), s.Overflow(s.Clip),
		s.Background(stCard), s.BorderWidth(1), s.BorderColor(stEdge), stCardShadow).Children(body)
}

func sectionHeading(title string, count func() int, trailing func()) {
	ui.Row().Style(line, s.Height(32), s.NoShrink(true)).Children(func() {
		ui.Text(title).Style(stSection).Role(ui.RoleHeading)
		if count != nil {
			ui.Text(func() string { return formatIntComma(count()) }).Style(stNumber, s.FontSize(14), s.TextColor(stFaint))
		}
		if trailing != nil {
			ui.Box().Style(flex)
			trailing()
		}
	})
}

func section(title string, count func() int, trailing, body func()) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		sectionHeading(title, count, trailing)
		ui.Column().Style(s.Width(s.Fill)).Children(body)
	})
}

func footnote[V ui.StringValue](text V) ui.Element {
	return ui.Text(text).Style(stDetail)
}

func settingRow(icon *ui.SVG, title string, detail func() string, trailing func()) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(14), s.Padding(12, 0), s.MinHeight(67)).Children(func() {
		itemIcon(icon)
		ui.Column().Style(flex, s.Width(0), s.Gap(2)).Children(func() {
			ui.Text(title).Style(stTitle, s.SingleLine(true)).TooltipTruncated()
			ui.Text(detail).Style(stDetail)
		})
		if trailing != nil {
			trailing()
		}
	})
	divider()
}

func pageHeader(title, subtitle string) {
	ui.Column().Style(s.Gap(7)).Children(func() {
		ui.Text(title).Role(ui.RoleHeading).Style(s.FontSize(28), s.FontWeight(s.Semibold), s.LetterSpacing(-0.6), s.TextColor(stHeading))
		ui.Text(subtitle).Style(stDetail, s.FontSize(14))
	})
}

func keycap(label string) {
	ui.Box().Style(
		s.MinWidth(22), s.Height(22), s.Padding(0, 6), s.Radius(5),
		s.Align(s.Center), s.Justify(s.Center),
		s.Background(stCard), s.BorderWidth(1), s.BorderColor(stHair),
		s.Shadow(s.BoxShadow{Y: 1, Color: stHair}),
	).Children(func() {
		ui.Text(label).Style(s.FontSize(11.5), s.FontWeight(s.Semibold), s.TextColor(stSub), s.NoWrap(true))
	})
}

func keycaps(tokens ...string) {
	ui.Row().Style(s.Align(s.Center), s.Gap(4), s.NoShrink(true)).Children(func() {
		for _, t := range tokens {
			keycap(t)
		}
	})
}

func splitShortcutTokens(label string) []string {
	parts := strings.Fields(label)
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "+" {
			out = append(out, p)
		}
	}
	return out
}

package main

import (
	_ "embed"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

//go:generate go run scripts/icons.go

//go:embed design/logo/v2/kestray-64.png
var kestrelPNG []byte

//go:embed design/logo/v2/kestray-template.png
var kestrelTemplatePNG []byte

// Both windows keep the name as text and share a small transparent bitmap.
var kestrel, _ = ui.DecodeBitmap(kestrelPNG)

func brandIcon() {
	ui.Image(kestrel).Style(s.Width(20), s.Height(20), s.NoShrink(true)).AccessHidden(true)
}

func trayIcon(goos string) (png []byte, template bool) {
	if goos == "windows" {
		return kestrelPNG, false
	}
	return kestrelTemplatePNG, true
}

// A folder, slipped notes and a lens. Kept as shapes so the artwork stays
// crisp at every window scale.
var illustration = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 196 144">
<ellipse cx="96" cy="128" rx="69" ry="6" fill="#138877" opacity=".09"/>
<path d="M34 55Q34 48 42 48H77L89 58H151Q158 58 158 65V116Q158 124 150 124H42Q34 124 34 116Z" fill="#0F7667"/>
<path d="M48 34L118 20Q122 19 123 24L137 95L58 108L45 40Q44 35 48 34Z" fill="#A6D9CE" stroke="#479D90" stroke-width="1.2"/>
<path d="M73 22L140 31Q145 32 144 37L134 111L62 103L68 27Q68 22 73 22Z" fill="#FCFFFE" stroke="#89B6B1" stroke-width="1.2"/>
<path d="M81 38L112 42M79 48L130 55M78 57L116 62" stroke="#B2CCC7" stroke-width="4" stroke-linecap="round"/>
<path d="M26 68Q25 61 32 61H76L85 70H155Q162 70 161 77L155 117Q154 125 146 125H43Q35 125 34 117Z" fill="#62C9AF" stroke="#198B77" stroke-width="1.4"/>
<path d="M43 76H65" stroke="#CBF6E7" stroke-width="4" stroke-linecap="round"/>
<path d="M148 104L170 126" stroke="#125B54" stroke-width="11" stroke-linecap="round"/>
<circle cx="133" cy="91" r="25" fill="#D9FFF1" stroke="#125B54" stroke-width="6"/>
<path d="M120 89Q121 80 130 78" fill="none" stroke="#FFFFFF" stroke-width="5" stroke-linecap="round"/>
<path d="M163 30V44M156 37H170M28 27V35M24 31H32" stroke="#57B49D" stroke-width="2.5" stroke-linecap="round"/>
<circle cx="177" cy="65" r="2.5" fill="#8EBDB6"/><circle cx="15" cy="96" r="2.5" fill="#8EBDB6"/>
</svg>`))

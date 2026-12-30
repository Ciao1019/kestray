package main

import (
	"context"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"kestray/internal/i18n"
)

// interfaceLanguages are the choices in the settings. Each language is named
// in itself, so that it can be found from any other.
var interfaceLanguages = []struct{ tag, label string }{
	{"", "跟随系统"},
	{i18n.Chinese, "简体中文"},
	{i18n.English, "English"},
}

func systemLanguage() string { return i18n.Pick(mygo.App.PreferredLanguages()) }

// loadLanguage shows the language saved in the settings. The command line has
// no window to pick one in and follows the system.
func (a *client) loadLanguage() {
	tag, err := a.index.Language(a.ctx)
	if err != nil {
		a.notice.Set(err.Error())
		return
	}
	a.showLanguage(tag)
}

func (a *client) showLanguage(tag string) {
	if tag == "" {
		i18n.SetLanguage(systemLanguage())
	} else {
		i18n.SetLanguage(tag)
	}
	a.language.Set(tag)
}

func (a *client) setLanguage(tag string) {
	if tag == a.language.Peek() {
		return
	}
	a.showLanguage(tag)
	a.rebuildTray()
	if a.index == nil {
		return
	}
	a.workers.Go(func() {
		if err := a.index.SetLanguage(context.WithoutCancel(a.ctx), tag); err != nil {
			a.post(a.ctx, func() { a.notice.Set(i18n.T("无法保存语言设置 · ") + err.Error()) })
		}
	})
}

func (a *client) languageSection() {
	section(i18n.T("语言"), nil, nil, func() {
		settingRow(iconLanguages, i18n.T("界面语言"), func() string {
			return i18n.T("菜单、提示和搜索结果使用的语言，不影响可搜索的内容")
		}, func() {
			ui.RadioGroup(func() {
				for _, option := range interfaceLanguages {
					label := i18n.T(option.label)
					active := func() bool { return a.language.Get() == option.tag }
					// Set by setLanguage alone, which a click calls once.
					ui.ButtonBase().Role(ui.RoleRadio).Label(label).Checked(active).Style(
						line, s.Height(24), s.Padding(0, 10), s.Radius(7), s.BorderWidth(0), s.NoShrink(true),
						s.Background(s.Transparent), s.TextColor(stSub), s.Hover(s.TextColor(stInk)),
						s.When(active, s.Background(stCard), stCardShadow, s.TextColor(stHeading)),
						ui.Animate(stEase),
					).OnClick(func() { a.setLanguage(option.tag) }).Children(func() {
						ui.Text(label).Style(s.FontSize(12.5), s.NoWrap(true))
					})
				}
			}).Label(i18n.T("界面语言")).Style(
				s.Direction(s.Horizontal), s.Padding(3), s.Gap(2), s.Radius(10), s.NoShrink(true), s.Background(stSide),
			)
		})
	})
}

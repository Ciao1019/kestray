package main

import (
	"fmt"
	"runtime"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"kestray/internal/embedding"
	"kestray/internal/i18n"
)

func (a *client) launcherPage() {
	pageHeader(i18n.T("快捷键与启动"), i18n.T("选一组顺手的快捷键，随时在任何界面打开搜索框。"))

	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		section(i18n.T("呼出搜索框"), nil, nil, func() {
			ui.RadioGroup(func() {
				for i, preset := range shortcutPresets {
					if i > 0 {
						divider()
					}
					label := shortcutDisplay(preset.acc)
					active := func() bool { return a.shortcut.Get() == preset.acc }
					row := ui.RadioBase(a.shortcut, preset.acc).Label(i18n.T("快捷键 ")+label).Style(
						s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(10),
						s.Width(s.Fill), s.Height(46), s.Padding(0, 8),
						s.BorderWidth(0), s.Radius(6), s.Background(s.Transparent),
						s.Hover(s.Background(stHover)),
						ui.Animate(stEase),
					).OnChange(func() { a.applyShortcut(preset.acc, true) })
					row.Children(func() {
						keycaps(splitShortcutTokens(label)...)
						ui.Box().Style(flex)
						ui.Show(active, func() {
							ui.Icon(iconCheck).Style(s.TextColor(stBlue), s.FontSize(16))
						})
					})
				}
			}).Style(s.Gap(0)).Label(i18n.T("全局快捷键"))
		})
		ui.Show(func() bool { return a.shortcutError.Get() != "" }, func() {
			footnote(a.shortcutError).Style(s.TextColor(stWarning))
		})
	})

	if islandSupported {
		section(i18n.T("灵动岛"), nil, nil, func() {
			settingRow(iconLayers, i18n.T("顶部灵动岛"), func() string {
				return i18n.T("在屏幕顶部常驻状态胶囊，支持悬停查看进度、滚轮/点击展开与拖入搜图；快捷键仍呼出居中搜索框")
			}, func() {
				toggle(i18n.T("顶部灵动岛"), a.islandEnabled, nil, a.toggleIslandEnabled)
			})
		})
	}

	if a.desktop {
		section(i18n.TC("settings", "启动"), nil, nil, func() {
			settingRow(iconLogIn, i18n.T("开机自动启动"), func() string {
				return i18n.T("开机后在菜单栏后台运行，随时按快捷键打开搜索")
			}, func() {
				toggle(i18n.T("开机自动启动"), a.openAtLogin, nil, a.toggleOpenAtLogin)
			})
		})
	}

	a.languageSection()

	mod := modKeySymbol()
	reveal := i18n.T("在资源管理器中显示")
	if runtime.GOOS == "darwin" {
		reveal = i18n.T("在访达中显示")
	}
	type shortcutTip struct {
		label string
		keys  []string
	}
	tips := []shortcutTip{
		{i18n.T("切换检索类型"), []string{"Tab"}},
		{i18n.T("浏览最近修改"), []string{"↓"}},
		{i18n.T("打开所选文件"), []string{"↩"}},
		{reveal, []string{mod, "↩"}},
	}
	if runtime.GOOS == "darwin" {
		tips = append(tips, shortcutTip{i18n.T("快速预览"), []string{mod, "Y"}})
	}
	tips = append(tips, shortcutTip{i18n.T("清空输入或收起"), []string{"Esc"}})
	section(i18n.T("搜索框内"), func() int { return len(tips) }, nil, func() {
		for i, t := range tips {
			if i > 0 {
				divider()
			}
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Height(46), s.Padding(0, 8)).Children(func() {
				ui.Text(t.label).Style(flex, s.FontSize(13), s.TextColor(stInk))
				keycaps(t.keys...)
			})
		}
	})
}

func (a *client) aiPage(c *ui.Context) {
	pageHeader(i18n.T(searchRecognitionLabel), i18n.T("语义搜索、文字识别和语音转写都在本机完成，文件不会上传到云端。"))

	section(i18n.T("语义搜索"), nil, func() {
		ui.ButtonBase().Label(i18n.T("模型说明")).Style(stLink, s.Gap(3)).
			OnClick(func() { a.showError(mygo.Shell.OpenExternal(embedding.ModelCard)) }).
			Children(func() {
				ui.Text(i18n.T("模型说明"))
				ui.Icon(iconArrowUpRight).Style(s.FontSize(13))
			})
	}, func() {
		settingRow(iconBrainCircuit, i18n.T("按意思找文件"), func() string {
			if m := a.loading.Get(); m != "" {
				return m
			}
			if a.server.Get() != nil {
				return i18n.T("运行中 · 忘了原话也能搜到相关的文档、图片和录音")
			}
			if a.modelError.Get() != "" {
				return i18n.T("暂时无法开启，可以点右侧重试")
			}
			if embedding.Installed(a.models) {
				return i18n.T("已准备就绪，开启后即可按意思搜索所选文件夹")
			}
			return i18n.T("首次开启需下载约 865 MB 离线包，之后完全断网可用")
		}, func() {
			ui.Show(func() bool { return a.loading.Get() != "" }, func() {
				ui.Button(i18n.T("取消")).Style(stButton).OnClick(a.cancelModel)
			}, func() {
				ui.Button(func() string {
					switch {
					case a.server.Get() != nil:
						return i18n.T("关闭语义搜索")
					case a.modelError.Get() != "":
						return i18n.T("重试")
					case embedding.Installed(a.models):
						return i18n.T("开启语义搜索")
					default:
						return i18n.T("下载并开启")
					}
				}).Style(stPrimary, s.When(func() bool { return a.server.Get() != nil }, stButton)).
					OnClick(func() { a.toggleModel(!embedding.Installed(a.models)) })
			})
		})
		ui.Show(func() bool { return a.modelError.Get() != "" && a.loading.Get() == "" }, func() {
			footnote(a.modelError).Style(s.PaddingTop(8), s.TextColor(stWarning))
		})
		ui.Show(func() bool {
			return a.loading.Get() != "" && (a.downloaded.Get() >= 0 || !c.Preferences().ReduceMotion)
		}, func() { progressBar(a.fraction, i18n.T("模型准备进度")) })
	})

	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		section(i18n.T("内容识别"), nil, nil, func() {
			settingRow(iconScanText, i18n.T("图片、扫描件与视频字幕"), func() string {
				t := a.totals.Get()
				if !a.ocr.Get() {
					return i18n.T("已暂停识别新文件，之前识别过的文字仍可搜到")
				}
				if t.Videos == 0 {
					return i18n.T("自动识别图片、扫描件和视频里的文字，方便直接搜索")
				}
				if t.SkippedScreen > 0 {
					return fmt.Sprintf(i18n.T("视频已处理 %s / %s 个，跳过 %s 个"), formatIntComma(t.Videos-t.PendingScreen+t.SkippedScreen), formatIntComma(t.Videos), formatIntComma(t.SkippedScreen))
				}
				return fmt.Sprintf(i18n.T("已识别 %s / %s 个视频中的字幕"), formatIntComma(t.Videos-t.PendingScreen), formatIntComma(t.Videos))
			}, func() {
				toggle(i18n.T("图片、扫描件与视频字幕"), a.ocr, a.savingMedia, a.toggleOCR)
			})

			settingRow(iconAudioLines, i18n.T("音频语音转写"), func() string {
				t := a.totals.Get()
				if !a.speechEnabled.Get() {
					return i18n.T("已暂停识别新音频，之前识别过的文字仍可搜到")
				}
				if t.Audio == 0 {
					return i18n.T("自动把录音、播客和歌曲里的声音转成文字，搜到后可直接跳到对应位置")
				}
				msg := fmt.Sprintf(i18n.T("音频已处理 %s / %s 个，%s 个含人声或歌词"), formatIntComma(t.Audio-t.PendingSpeech+t.SkippedSpeech), formatIntComma(t.Audio), formatIntComma(t.Spoken))
				if t.SkippedSpeech > 0 {
					msg += fmt.Sprintf(i18n.T("，跳过 %s 个"), formatIntComma(t.SkippedSpeech))
				}
				return msg
			}, func() {
				toggle(i18n.T("音频语音转写"), a.speechEnabled, a.savingMedia, a.toggleSpeech)
			})

			settingRow(iconVideo, i18n.T("无字幕视频音轨转写"), func() string {
				t := a.totals.Get()
				if !a.videoSpeechEnabled.Get() {
					return i18n.T("默认关闭 · 开启后仅对没有外挂或内封字幕的视频转写说话内容")
				}
				if t.Videos == 0 {
					return i18n.T("自动为无外挂或内封字幕的视频转写音轨，搜原话即可定位到对应画面")
				}
				if rem := t.PendingVideoSpeech - t.SkippedVideoSpeech; rem > 0 {
					return fmt.Sprintf(i18n.T("还有 %s 个无字幕视频待检查或转写音轨"), formatIntComma(rem))
				}
				if t.SkippedVideoSpeech > 0 {
					return fmt.Sprintf(i18n.T("已完成本轮无字幕视频音轨检查，跳过 %s 个"), formatIntComma(t.SkippedVideoSpeech))
				}
				return i18n.T("已完成当前范围内的无字幕视频音轨转写")
			}, func() {
				toggle(i18n.T("无字幕视频音轨转写"), a.videoSpeechEnabled, a.savingMedia, a.toggleVideoSpeech)
			})
		})
		ui.Show(func() bool { return a.mediaNotice.Get() != "" }, func() {
			footnote(a.mediaNotice).Style(s.TextColor(stInk))
		})
	})
}

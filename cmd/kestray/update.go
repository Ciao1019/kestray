package main

import (
	"fmt"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"kestray/internal/i18n"
)

const updateCheckInterval = 12 * time.Hour

func registerUpdater() {
	mygo.Use(updater.New(updater.Options{
		Interval:      updateCheckInterval,
		OfferRelaunch: true,
		Icon:          kestrelPNG,
	}))
}

func (a *client) initUpdater() {
	mygo.Updater.ConfirmStart()
	if prev := mygo.Updater.RolledBack(); prev != "" {
		msg := fmt.Sprintf(i18n.T("检测到新版本启动异常，已自动回滚（%s）"), prev)
		a.notice.Set(msg)
		a.toast(msg)
	}
	a.syncUpdaterState(false)
	if a.offUpdater != nil {
		a.offUpdater()
	}
	a.offUpdater = updater.OnChange(func() {
		a.syncUpdaterState(true)
	})
}

func (a *client) syncUpdaterState(refreshTray bool) {
	prevAvail := a.availableUpdate.Peek()
	avail := updater.AvailableVersion()
	a.updaterEnabled.Set(mygo.Updater.Enabled())
	a.autoCheckUpdates.Set(updater.AutomaticChecks())
	a.autoDownloadUpdates.Set(updater.AutomaticDownloads())
	a.availableUpdate.Set(avail)
	a.lastUpdateCheck.Set(updater.LastCheck())
	if refreshTray && avail != prevAvail {
		a.rebuildTray()
	}
}

func (a *client) checkForUpdates() {
	if a.runUpdateCheck != nil {
		a.runUpdateCheck()
		return
	}
	updater.CheckForUpdates()
}

func (a *client) toggleAutoCheckUpdates() {
	next := !a.autoCheckUpdates.Peek()
	updater.SetAutomaticChecks(next)
	a.autoCheckUpdates.Set(next)
}

func (a *client) toggleAutoDownloadUpdates() {
	next := !a.autoDownloadUpdates.Peek()
	updater.SetAutomaticDownloads(next)
	a.autoDownloadUpdates.Set(next)
}

func (a *client) currentAppVersion() string {
	if v := mygo.App.Version(); v != "" {
		return v
	}
	return i18n.T("开发版")
}

func (a *client) updateStatusText() string {
	cur := a.currentAppVersion()
	if avail := a.availableUpdate.Get(); avail != "" {
		return fmt.Sprintf(i18n.T("发现新版本 v%s（当前 %s），点击右侧立即下载并安装"), avail, cur)
	}
	if !a.updaterEnabled.Get() {
		return fmt.Sprintf(i18n.T("当前版本 %s · 开发构建或只读目录不支持应用内自动更新"), cur)
	}
	if last := a.lastUpdateCheck.Get(); !last.IsZero() {
		return fmt.Sprintf(i18n.T("当前版本 %s · 上次检查：%s"), cur, last.Local().Format("01-02 15:04"))
	}
	return fmt.Sprintf(i18n.T("当前版本 %s · 支持签名校验与增量更新"), cur)
}

func (a *client) updateSection() {
	section(i18n.T("软件更新"), nil, nil, func() {
		settingRow(iconDownload, i18n.T("软件更新"), a.updateStatusText, func() {
			ui.Button(func() string {
				if a.availableUpdate.Get() != "" {
					return i18n.T("立即更新")
				}
				return i18n.T("检查更新")
			}).Style(stButton, s.When(func() bool { return a.availableUpdate.Get() != "" }, stPrimary)).
				OnClick(a.checkForUpdates)
		})
		divider()
		settingRow(iconRotateCW, i18n.T("自动检查更新"), func() string {
			return i18n.T("启动后自动检查 GitHub Releases 上的新版本（每 12 小时一次）")
		}, func() {
			toggle(i18n.T("自动检查更新"), a.autoCheckUpdates, nil, a.toggleAutoCheckUpdates)
		})
		ui.Show(a.autoCheckUpdates.Get, func() {
			divider()
			settingRow(iconZap, i18n.T("自动下载并安装更新"), func() string {
				return i18n.T("后台静默下载已签名的更新包，就绪后提示重启生效")
			}, func() {
				toggle(i18n.T("自动下载并安装更新"), a.autoDownloadUpdates, nil, a.toggleAutoDownloadUpdates)
			})
		})
	})
}

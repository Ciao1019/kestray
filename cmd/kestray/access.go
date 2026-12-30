package main

import (
	"context"
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/permissionflow"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"kestray/internal/i18n"
)

// Full Disk Access has no macOS consent sheet. Only an explicit click
// should open System Settings. Checks are passive and may be inconclusive.
const checkingAccess permissionflow.Status = -1

type diskAccess struct {
	status    *ui.Signal[permissionflow.Status]
	dismissed *ui.Signal[bool]
	check     func() (permissionflow.Status, error)
	guide     func(context.Context) (permissionflow.Status, error)
	cancel    context.CancelFunc
}

func newDiskAccess(check func() (permissionflow.Status, error), guide func(context.Context) (permissionflow.Status, error)) *diskAccess {
	return &diskAccess{
		status: ui.NewSignal(checkingAccess), dismissed: ui.NewSignal(false),
		check: check, guide: guide,
	}
}

func nativeDiskAccess() *diskAccess {
	if runtime.GOOS != "darwin" {
		return nil
	}
	return newDiskAccess(func() (permissionflow.Status, error) {
		return permissionflow.Check(permissionflow.FullDiskAccess)
	}, func(ctx context.Context) (permissionflow.Status, error) {
		status, err := permissionflow.Guide(ctx, permissionflow.FullDiskAccess, permissionflow.GuideOptions{})
		if err != nil && ctx.Err() == nil {
			// The user can add the app with "+" even without the drag panel.
			err = mygo.Shell.OpenExternal("x-apple.systempreferences:com.apple.preference.security?Privacy_AllFiles")
		}
		return status, err
	})
}

func (d *diskAccess) granted() bool { return d.status.Get() == permissionflow.Granted }

func (a *client) watchDiskAccess() {
	c := ui.Current()
	ui.Watch(c.WindowActive().Get, func(active, _ bool) {
		if active {
			a.updateDiskAccess(false)
		}
	})
}

func (a *client) requestDiskAccess() { a.updateDiskAccess(true) }

func (a *client) updateDiskAccess(guide bool) {
	d := a.access
	if d.cancel != nil {
		d.cancel()
	}
	ctx, cancel := context.WithCancel(a.ctx)
	d.cancel = cancel
	a.workers.Go(func() {
		var status permissionflow.Status
		var err error
		if guide {
			status, err = d.guide(ctx)
		} else {
			status, err = d.check()
		}
		a.post(ctx, func() {
			cancel()
			d.cancel = nil
			if err != nil {
				if guide {
					a.toast(i18n.T("请打开「系统设置 → 隐私与安全性 → 完全磁盘访问权限」"))
				}
				status = permissionflow.Unknown
			}
			previous := d.status.Peek()
			d.status.Set(status)
			if status != permissionflow.Granted || previous == permissionflow.Granted {
				return
			}
			d.dismissed.Set(false)
			if previous == checkingAccess {
				return
			}
			// Never start reading files before the user's first selection or
			// resume a deliberately paused scan. Recheck previously skipped paths.
			if a.catalog != nil && a.catalog.Err() == nil && !a.paused.Peek() {
				a.pause()
				a.refresh()
			}
		})
	})
}

func (a *client) diskAccessBanner() {
	d := a.access
	ui.Show(func() bool {
		return d.status.Get() != checkingAccess && !d.granted() && !d.dismissed.Get()
	}, func() {
		narrow := func() bool { return ui.Current().Size().Get().Width < 680 }
		bannerFrame(a.bannerWidth, func() {
			settingIcon(iconShield, 16)
			ui.Text(func() string {
				if narrow() {
					return i18n.T("开启完全磁盘访问权限，搜索更多文件。")
				}
				return i18n.T("为 Kestray 开启完全磁盘访问权限，即可搜索更多受保护位置中的文件。")
			}).Style(flex, s.FontSize(12.5), s.LineHeight(1.4), s.TextColor(stInk))
			ui.Button(i18n.T("打开隐私设置")).Style(stButton, s.Height(26), s.FontSize(12)).OnClick(a.requestDiskAccess)
			closeButton(i18n.T("关闭权限提示"), func() { d.dismissed.Set(true) })
		})
	})
}

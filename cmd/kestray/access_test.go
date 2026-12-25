package main

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/plugins/permissionflow"
	"github.com/egoist/mygo/ui"
)

// Exercise the complete UI with an injected macOS permission state. Never
// open System Settings or probe the test runner's own protected files.
func TestFullDiskAccess(t *testing.T) {
	root, folders, idx := folderFixture(t)
	if err := idx.SetAutoModel(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	var scans, guides atomic.Int32
	var permitted atomic.Bool
	check := func() (permissionflow.Status, error) {
		if permitted.Load() {
			return permissionflow.Granted, nil
		}
		return permissionflow.Denied, nil
	}
	a := newClient(t.Context(), idx, "", t.TempDir(), func() ([]string, error) {
		scans.Add(1)
		return []string{root}, nil
	})
	a.folders = folders
	a.access = newDiskAccess(check, func(context.Context) (permissionflow.Status, error) {
		guides.Add(1)
		return check()
	})
	tt := ui.NewTester(a.view, 980, 660)
	tt.SetReduceMotion(true)
	settle(a, tt)
	click := func(name string) {
		t.Helper()
		if err := tt.Click(name); err != nil {
			t.Fatal(err, tt.Texts())
		}
		settle(a, tt)
	}
	change := func(on bool) {
		tt.SetWindowActive(false)
		permitted.Store(on)
		tt.SetWindowActive(true)
		settle(a, tt)
	}
	if !tt.HasText("完全磁盘访问权限") || !tt.HasText("展开查看") || tt.HasText("6 项") || guides.Load() != 0 {
		t.Fatal(tt.Texts())
	}
	click("查看 Documents 的子文件夹")
	click("Archive")
	click("打开隐私设置")
	if guides.Load() != 1 || !tt.HasText("完全磁盘访问权限") {
		t.Fatal(tt.Texts())
	}
	change(true)
	if tt.HasText("打开隐私设置") || !tt.HasText("18 项") || scans.Load() != 0 {
		t.Fatal(tt.Texts())
	}
	if box, ok := tt.AccessByRole(ui.RoleTreeItem, "Documents"); !ok || !box.Mixed {
		t.Fatalf("selection lost during grant: %+v", box)
	}
	click("开始索引")
	if scans.Load() != 1 || a.totals.Peek().Read != 2 {
		t.Fatal(scans.Load(), tt.Texts())
	}
	change(false)
	if !tt.HasText("完全磁盘访问权限") {
		t.Fatal(tt.Texts())
	}
	capture(t, tt, "access-search")
	click("快捷键")
	click("关闭权限提示")
	if tt.HasText("为 Kestray 开启完全磁盘访问权限") {
		t.Fatal(tt.Texts())
	}
	click("概览")
	tt.Resize(540, 440)
	capture(t, tt, "access-dialog")
	permitted.Store(true)
	click("打开隐私设置")
	if !tt.HasText("已开启完全磁盘访问权限") || scans.Load() != 2 || guides.Load() != 2 {
		t.Fatal(scans.Load(), guides.Load(), tt.Texts())
	}
	a.pause()
	change(false)
	change(true)
	if !a.paused.Peek() || scans.Load() != 2 || tt.HasText("打开隐私设置") {
		t.Fatal(tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Error(u)
	}
}

func pendingDiskAccess() *diskAccess {
	return newDiskAccess(func() (permissionflow.Status, error) { return permissionflow.Denied, nil },
		func(context.Context) (permissionflow.Status, error) { return permissionflow.Denied, nil })
}

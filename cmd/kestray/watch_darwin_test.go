//go:build darwin

package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"kestray/internal/search"
)

// Regression test for issue #3: watching a mounted volume must not hold open
// directory handles that prevent `hdiutil detach` / Finder eject ("资源忙"),
// and unmounting the volume must cleanly refresh online drives.
func TestMountedVolumeWatchDoesNotBlockUnmount(t *testing.T) {
	if _, err := exec.LookPath("hdiutil"); err != nil {
		t.Skip("hdiutil unavailable")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fallback := filepath.Join(base, "local")
	mnt := filepath.Join(base, "vol")
	for _, d := range []string{fallback, mnt} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(fallback, "keep.txt"), []byte("anchor"), 0600); err != nil {
		t.Fatal(err)
	}

	dmg := filepath.Join(base, "removable.dmg")
	if out, err := exec.CommandContext(t.Context(), "hdiutil", "create", "-size", "10m", "-fs", "HFS+", "-volname", "KestrayUnmountTest", dmg).CombinedOutput(); err != nil {
		t.Fatalf("hdiutil create: %v: %s", err, out)
	}
	if out, err := exec.CommandContext(t.Context(), "hdiutil", "attach", dmg, "-mountpoint", mnt, "-nobrowse").CombinedOutput(); err != nil {
		t.Fatalf("hdiutil attach: %v: %s", err, out)
	}
	attached := true
	defer func() {
		if attached {
			_ = exec.Command("hdiutil", "detach", mnt, "-force").Run()
		}
	}()

	var mounted atomic.Bool
	mounted.Store(true)

	ctx, cancel := context.WithCancel(t.Context())
	index, err := search.Open(filepath.Join(base, "index"))
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	a := newClient(ctx, index, "", filepath.Join(base, "models"), func() ([]string, error) {
		if mounted.Load() {
			return []string{fallback, mnt}, nil
		}
		return []string{fallback}, nil
	})
	defer func() {
		cancel()
		a.workers.Wait()
		index.Close()
	}()
	if err := index.SetAutoModel(ctx, false); err != nil {
		t.Fatal(err)
	}
	if err := index.SetScope(ctx, search.Scope{"": true}); err != nil {
		t.Fatal(err)
	}
	a.live = true

	tt := ui.NewTester(a.popupView, 760, 520)
	defer tt.Close()

	wait := func(desc string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			tt.Advance(100 * time.Millisecond)
			if msg := a.notice.Peek(); msg != "" {
				t.Fatalf("%s: unexpected notice %q", desc, msg)
			}
			if cond() {
				return
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s (drives=%+v)", desc, a.drives.Peek())
	}

	hasDrive := func(path string) bool {
		return slices.ContainsFunc(a.drives.Peek(), func(d search.Drive) bool { return d.Path == path })
	}

	wait("initial volume scan", func() bool {
		return hasDrive(mnt) && a.names.Peek() == ""
	})

	// Verify live FSEvents notifications work on the mounted volume.
	sub := filepath.Join(mnt, "docs")
	if err := os.Mkdir(sub, 0755); err != nil {
		t.Fatal(err)
	}
	note := filepath.Join(sub, "eject-check.md")
	if err := os.WriteFile(note, []byte("无句柄监听验证"), 0644); err != nil {
		t.Fatal(err)
	}
	wait("live file change on mounted volume", func() bool {
		hits, err := index.SearchInstant(ctx, "eject-check", "")
		return err == nil && len(hits) == 1
	})

	// Detach WITHOUT -force while Kestray's watcher is active on mnt.
	mounted.Store(false)
	out, err := exec.CommandContext(t.Context(), "hdiutil", "detach", mnt).CombinedOutput()
	if err != nil {
		t.Fatalf("hdiutil detach failed while watcher active: %v\n%s", err, out)
	}
	attached = false

	// Unmount event should automatically refresh online drives well before the 15s poll interval.
	wait("unmounted volume removed from online drives", func() bool {
		return !hasDrive(mnt) && hasDrive(fallback)
	})
}

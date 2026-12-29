//go:build darwin

package search

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"golang.org/x/sys/unix"
)

func TestSkipVolumeStatfs(t *testing.T) {
	const localBrowsable = uint32(unix.MNT_LOCAL)
	if skipVolumeStatfs(localBrowsable, "apfs") {
		t.Fatal("expected local browsable apfs volume to be kept")
	}
	// Read-only physical drives (e.g. macOS built-in NTFS) remain indexable;
	// disk images are filtered separately via DiskArbitration.
	if skipVolumeStatfs(localBrowsable|unix.MNT_RDONLY, "ntfs") {
		t.Fatal("expected read-only physical ntfs volume to pass statfs filter")
	}
	for _, tc := range []struct {
		name   string
		flags  uint32
		fstype string
	}{
		{"network", 0, "smbfs"},
		{"dontbrowse", localBrowsable | unix.MNT_DONTBROWSE, "apfs"},
		{"snapshot", localBrowsable | mntSnapshot, "apfs"},
		{"iso9660", localBrowsable, "cd9660"},
		{"udf", localBrowsable, "udf"},
		{"nullfs", localBrowsable, "nullfs"},
	} {
		if !skipVolumeStatfs(tc.flags, tc.fstype) {
			t.Errorf("expected %s (%#x, %s) to be skipped", tc.name, tc.flags, tc.fstype)
		}
	}
}

func TestDiskImageExcludedFromLocalRoots(t *testing.T) {
	if !loadDiskArbitration() {
		t.Fatal("failed to load DiskArbitration")
	}
	session := daSessionCreate(0)
	if session == 0 {
		t.Fatal("failed to create DASession")
	}
	defer daCFRelease(session)

	if isDiskImage(session, "", "/") {
		t.Fatal("boot volume / must not be classified as a disk image")
	}

	roots, err := LocalRoots()
	if err != nil {
		t.Fatalf("LocalRoots: %v", err)
	}
	if !slices.Contains(roots, "/") {
		t.Fatalf("LocalRoots missing /: %v", roots)
	}
	for _, r := range roots {
		if r != "/" && isDiskImage(session, "", r) {
			t.Fatalf("LocalRoots included mounted disk image %q", r)
		}
	}

	if _, err := exec.LookPath("hdiutil"); err != nil {
		t.Skip("hdiutil unavailable")
	}
	tmp := t.TempDir()
	dmg := filepath.Join(tmp, "fixture.dmg")
	mnt := filepath.Join(tmp, "mnt")
	if err := os.Mkdir(mnt, 0755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.CommandContext(t.Context(), "hdiutil", "create", "-size", "8m", "-fs", "HFS+", "-volname", "KestrayFixture", dmg).CombinedOutput(); err != nil {
		t.Fatalf("hdiutil create: %v: %s", err, out)
	}
	if out, err := exec.CommandContext(t.Context(), "hdiutil", "attach", dmg, "-readonly", "-mountpoint", mnt, "-nobrowse").CombinedOutput(); err != nil {
		t.Fatalf("hdiutil attach: %v: %s", err, out)
	}
	defer exec.Command("hdiutil", "detach", mnt, "-force").Run()

	var st unix.Statfs_t
	if err := unix.Statfs(mnt, &st); err != nil {
		t.Fatalf("statfs %s: %v", mnt, err)
	}
	bsdFrom := unix.ByteSliceToString(st.Mntfromname[:])
	if !isDiskImage(session, bsdFrom, mnt) {
		t.Fatalf("expected %s (%s) to be detected as a disk image", mnt, bsdFrom)
	}
	if !isDiskImage(session, "", mnt) {
		t.Fatalf("expected volume-path fallback for %s to detect disk image", mnt)
	}
}

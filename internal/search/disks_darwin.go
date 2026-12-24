package search

import (
	"path/filepath"
	"slices"

	"golang.org/x/sys/unix"
)

// LocalRoots treats the merged macOS system/data tree as one volume. Other
// APFS mounts (Preboot, VM, snapshots, etc.) aren't Finder volumes.
func LocalRoots() ([]string, error) {
	n, err := unix.Getfsstat(nil, unix.MNT_NOWAIT)
	if err != nil {
		return nil, err
	}
	mounts := make([]unix.Statfs_t, n+8)
	n, err = unix.Getfsstat(mounts, unix.MNT_NOWAIT)
	if err != nil {
		return nil, err
	}
	roots := []string{"/"}
	for i := range min(n, len(mounts)) {
		m := &mounts[i]
		path := unix.ByteSliceToString(m.Mntonname[:])
		if filepath.Dir(path) == "/Volumes" && m.Flags&unix.MNT_LOCAL != 0 && m.Flags&unix.MNT_DONTBROWSE == 0 {
			roots = append(roots, path)
		}
	}
	slices.Sort(roots)
	return slices.Compact(roots), nil
}

func skipMount(path string) bool {
	switch path {
	case "/dev", "/net", "/Network", "/Volumes", "/System/Volumes", "/home", "/cores":
		return true
	}
	return false
}

package search

import (
	"golang.org/x/sys/windows"
)

func LocalRoots() ([]string, error) {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil, err
	}
	var roots []string
	for i := range 26 {
		if mask&(1<<i) == 0 {
			continue
		}
		path := string(rune('A'+i)) + ":\\"
		ptr, err := windows.UTF16PtrFromString(path)
		if err != nil {
			return nil, err
		}
		switch windows.GetDriveType(ptr) {
		case windows.DRIVE_FIXED, windows.DRIVE_REMOVABLE:
			roots = append(roots, path)
		}
	}
	return roots, nil
}

func skipMount(string) bool { return false }

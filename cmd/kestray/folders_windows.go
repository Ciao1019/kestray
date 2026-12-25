package main

import (
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/sys/windows"
)

// Windows known folders can be moved to another drive or into OneDrive.
func standardFolders() []string {
	paths := []string{}
	for _, id := range []*windows.KNOWNFOLDERID{windows.FOLDERID_Documents, windows.FOLDERID_Pictures, windows.FOLDERID_Videos, windows.FOLDERID_Music, windows.FOLDERID_Desktop, windows.FOLDERID_Downloads} {
		path, err := windows.KnownFolderPath(id, windows.KF_FLAG_DONT_VERIFY)
		if err != nil || !filepath.IsAbs(path) || strings.HasPrefix(path, `\\`) {
			continue
		}
		if !slices.ContainsFunc(paths, func(p string) bool { return strings.EqualFold(p, path) }) {
			paths = append(paths, path)
		}
	}
	return paths
}

//go:build !windows

package main

import (
	"slices"

	"github.com/egoist/mygo"
)

func standardFolders() []string {
	paths := []string{}
	for _, name := range []mygo.PathName{mygo.PathDocuments, mygo.PathPictures, mygo.PathVideos, mygo.PathMusic, mygo.PathDesktop, mygo.PathDownloads} {
		if path, err := mygo.App.Path(name); err == nil && path != "" && !slices.Contains(paths, path) {
			paths = append(paths, path)
		}
	}
	return paths
}

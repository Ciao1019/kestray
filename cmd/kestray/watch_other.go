//go:build !darwin

package main

import (
	"context"
	"time"

	"github.com/egoist/mygo"
)

func watchRoot(ctx context.Context, root string, ignore func(rel string) bool) (rootWatcher, error) {
	w, err := mygo.WatchFiles(ctx, root, mygo.FileWatchOptions{
		Recursive: true, HintsOnly: true,
		Debounce: 350 * time.Millisecond, MaxDelay: 1500 * time.Millisecond,
		Ignore: func(rel string, _ bool) bool { return ignore(rel) },
	})
	if err != nil {
		return nil, err
	}
	return &mygoRootWatcher{w: w}, nil
}

type mygoRootWatcher struct {
	w *mygo.FileWatcher
}

func (m *mygoRootWatcher) Next(ctx context.Context) ([]string, error) {
	events, err := m.w.Next(ctx)
	if err != nil {
		return nil, err
	}
	dirs := make([]string, 0, len(events))
	for _, e := range events {
		if e.Op == mygo.FileRemove && e.Path == "." {
			return nil, errVolumeUnmounted
		}
		dirs = append(dirs, e.Path)
	}
	return dirs, nil
}

func (m *mygoRootWatcher) Close() error {
	return m.w.Close()
}

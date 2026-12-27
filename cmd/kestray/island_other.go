//go:build !darwin

package main

import (
	"time"

	"github.com/egoist/mygo"
)

const islandSupported = false

func elevateIslandWindow(_ *mygo.Window, _ bool)          {}
func configureIslandNSWindow(_ *mygo.Window)              {}
func resignIslandKey(_ *mygo.Window)                      {}
func startIslandRouter(_ *mygo.Window, _, _ func(bool))   {}
func stopIslandRouter()                                   {}
func updateIslandHitRects(_, _, _ mygo.Rectangle, _ bool) {}
func refreshIslandScreenMetrics()                         {}
func suppressIslandHover(_ time.Duration)                 {}

func detectNotchGeometry(d mygo.Display) notchGeometry {
	return notchGeometry{
		DisplayBounds: d.Bounds,
		MenuBarHeight: max(24, d.WorkArea.Y-d.Bounds.Y),
	}
}

func preferredIslandDisplay() mygo.Display {
	return mygo.Screen.PrimaryDisplay()
}

func islandNaturalScrolling() bool {
	return false
}

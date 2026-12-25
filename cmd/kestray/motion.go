package main

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// Every transition in both windows takes its timing from this table, so
// that the feel of the app changes in one place: what leaves is quicker
// than what came, and what answers a pointer is quicker than what moves
// a panel.
const (
	motionPress  = 140 * time.Millisecond // hover, press, selection, scrolling
	motionResize = 170 * time.Millisecond // window height, sidebar width
	motionEnter  = 240 * time.Millisecond // panels, pages and tiles coming in
	motionExit   = 120 * time.Millisecond // leaving
	motionWindow = 290 * time.Millisecond // the popup window itself
)

var (
	// motionEase moves what comes in and what follows a target; motionOut
	// is the curve of what leaves.
	motionEase = qaEase
	motionOut  = ui.EaseOut
	// motionSpring follows a value that is retargeted on the way, as the
	// selection pill under a fast pointer.
	motionSpring = ui.SpringOptions{Stiffness: 500, Damping: 38}
	// motionDrift is for a value that only creeps, as the progress of an
	// index that keeps filling.
	motionDrift = ui.SpringOptions{Stiffness: 120, Damping: 22}
)

var (
	// stEase answers a pointer or a key at once.
	stEase = &ui.Transition{Animation: ui.Animation{Duration: motionPress, Ease: motionEase}}
	// motionIn brings an element in and takes it out again, quicker than
	// it came. An Enter or an Exit plays all it says, whatever it names.
	motionIn = &ui.Transition{
		Animation:    ui.Animation{Duration: motionEnter, Ease: motionEase},
		ExitDuration: motionExit,
		ExitEase:     motionOut,
	}
	// motionInAfter is motionIn for an element that takes the place of
	// siblings that are leaving: it waits, unseen, until they are gone.
	motionInAfter = &ui.Transition{
		Animation:    ui.Animation{Duration: motionEnter, Ease: motionEase},
		ExitDuration: motionExit,
		ExitEase:     motionOut,
		AfterExits:   true,
	}
	// motionPop is for the small parts that come and go with what the
	// user types: they answer a pointer at once, and leave at once.
	motionPop = &ui.Transition{
		Animation:    ui.Animation{Duration: motionPress, Ease: motionEase},
		ExitDuration: motionExit,
		ExitEase:     motionOut,
	}
)

// flyMatch makes an element the twin of another with an equal Match: it
// comes from where that one showed, and goes back there when it leaves.
func flyMatch(id int64) *ui.Transition {
	return &ui.Transition{Match: peekMatch{id}, Fly: true, Animation: ui.Animation{Spring: motionSpring}}
}

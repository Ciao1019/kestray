package main

import (
	"os"
	"runtime"
	"testing"

	"github.com/ebitengine/purego"
)

// AVFoundation dispatches player updates to the main queue. Only the
// opt-in native video test needs an application run loop in the test binary.
func init() {
	if os.Getenv("KESTRAY_TEST_FFMPEG") != "" {
		runtime.LockOSThread()
	}
}

func TestMain(m *testing.M) {
	if os.Getenv("KESTRAY_TEST_FFMPEG") == "" {
		os.Exit(m.Run())
	}
	cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_NOW)
	if err != nil {
		panic(err)
	}
	var run func()
	purego.RegisterLibFunc(&run, cf, "CFRunLoopRun")
	go func() { os.Exit(m.Run()) }()
	run()
}

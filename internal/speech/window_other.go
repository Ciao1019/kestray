//go:build !windows

package speech

import "os/exec"

func hideWindow(*exec.Cmd) {}

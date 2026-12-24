//go:build !windows

package extract

import "os/exec"

func backgroundMedia(*exec.Cmd) {}

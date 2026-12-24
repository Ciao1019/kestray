//go:build !windows

package embedding

import "os/exec"

func hideWindow(*exec.Cmd) {}

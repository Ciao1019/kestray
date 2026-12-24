package extract

import (
	"os/exec"
	"syscall"
)

func backgroundMedia(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true} }

package extract

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/windows"

	"kestray/internal/i18n"
)

// The worker is scoped to one scan. Reuse the WinRT engine and tear down
// PowerShell when the scan finishes. Paths only cross stdin as JSON data.
//
//go:embed winrt.ps1
var winRT string

type Reader struct {
	SkipOCR bool
	cmd     *exec.Cmd
	in      io.WriteCloser
	out     *bufio.Reader
}

func (r *Reader) Close() {
	if r.cmd != nil {
		r.in.Close()
		process := r.cmd.Process
		timer := time.AfterFunc(2*time.Second, func() { _ = process.Kill() })
		_ = r.cmd.Wait()
		timer.Stop()
		r.cmd = nil
	}
}

func (r *Reader) image(ctx context.Context, path string) (string, error) {
	return r.recognize(ctx, path, 0)
}

func (r *Reader) recognize(ctx context.Context, path string, page int) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if r.cmd == nil {
		powershell := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
		cmd := exec.Command(powershell, "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", winRT)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		in, err := cmd.StdinPipe()
		if err != nil {
			return "", err
		}
		out, err := cmd.StdoutPipe()
		if err != nil {
			in.Close()
			return "", err
		}
		if err := cmd.Start(); err != nil {
			return "", err
		}
		r.cmd, r.in, r.out = cmd, in, bufio.NewReader(out)
	}
	proc := r.cmd.Process
	deadline, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	stop := context.AfterFunc(deadline, func() { _ = proc.Kill() })
	defer stop()
	if err := json.NewEncoder(r.in).Encode(map[string]any{"path": path, "page": page}); err != nil {
		r.Close()
		return "", err
	}
	line, err := r.out.ReadBytes('\n')
	if err != nil {
		r.Close()
		return "", fmt.Errorf(i18n.T("WinRT OCR 不可用 %w"), err)
	}
	var result struct{ Text, Error string }
	if err := json.Unmarshal(line, &result); err != nil {
		return "", err
	}
	if result.Error != "" {
		return "", errors.New(result.Error)
	}
	return result.Text, nil
}

// Placeholder reports whether opening the file could download cloud data.
func Placeholder(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Win32FileAttributeData)
	const mask = windows.FILE_ATTRIBUTE_OFFLINE | windows.FILE_ATTRIBUTE_RECALL_ON_OPEN | windows.FILE_ATTRIBUTE_RECALL_ON_DATA_ACCESS
	return ok && stat.FileAttributes&mask != 0
}

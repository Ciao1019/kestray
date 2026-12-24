package embedding

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"time"
)

func ServerPath(resources string) (string, error) {
	name := "llama-server"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if chosen := os.Getenv("KESTRAY_LLAMA_SERVER"); chosen != "" {
		if !filepath.IsAbs(chosen) {
			return "", errors.New("请指定 llama-server 绝对路径")
		}
		return chosen, nil
	}
	for _, dir := range []string{filepath.Join(resources, "llama"), "/opt/homebrew/bin", "/usr/local/bin"} {
		path := filepath.Join(dir, name)
		if info, err := os.Stat(path); filepath.IsAbs(path) && err == nil && info.Mode().IsRegular() {
			return path, nil
		}
	}
	if path, err := exec.LookPath(name); err == nil && filepath.IsAbs(path) {
		return path, nil
	}
	return "", errors.New("找不到 llama-server，请先安装 llama.cpp 或设置 KESTRAY_LLAMA_SERVER")
}

type Server struct {
	*Client
	cancel context.CancelFunc
	done   chan struct{}
}

func (s *Server) Close() {
	s.cancel()
	s.http.CloseIdleConnections()
	<-s.done
}

// Start runs a single model on an ephemeral loopback port. Keep its bearer
// token out of argv. The parent context controls the server's lifetime.
func Start(ctx context.Context, binary, dir string, diagnostics io.Writer) (*Server, error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	s := &Server{Client: localClient(port, rand.Text()), cancel: cancel, done: make(chan struct{})}
	cmd := exec.CommandContext(ctx, binary,
		"--host", "127.0.0.1", "--port", strconv.Itoa(port), "--alias", "embeddinggemma-2",
		"--model", filepath.Join(dir, weights[0].name), "--mmproj", filepath.Join(dir, weights[1].name),
		"--embedding", "--pooling", "mean", "--parallel", "4", "--kv-unified", "--ctx-size", "8192",
		"--batch-size", "8192", "--ubatch-size", "8192", "--no-ui")
	cmd.Env = append(os.Environ(), "LLAMA_API_KEY="+s.key)
	cmd.Stdout, cmd.Stderr = diagnostics, diagnostics
	hideWindow(cmd)
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	go func() { _ = cmd.Wait(); close(s.done) }()
	startup, stop := context.WithTimeout(ctx, 90*time.Second)
	defer stop()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	var lastErr error
	for {
		select {
		case <-startup.Done():
			s.Close()
			if lastErr != nil {
				return nil, fmt.Errorf("模型启动超时 %w", lastErr)
			}
			return nil, startup.Err()
		case <-s.done:
			s.Close()
			return nil, errors.New("llama-server 已退出，请检查版本和模型文件")
		case <-tick.C:
			_, lastErr = s.Query(startup, "Kestray")
			if lastErr == nil {
				return s, nil
			}
		}
	}
}

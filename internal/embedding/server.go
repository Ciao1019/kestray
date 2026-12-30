package embedding

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"time"

	"kestray/internal/i18n"
)

func ServerPath(resources string) (string, error) {
	name := "llama-server"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if chosen := os.Getenv("KESTRAY_LLAMA_SERVER"); chosen != "" {
		if !filepath.IsAbs(chosen) {
			return "", errors.New(i18n.T("请指定 llama-server 绝对路径"))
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
	return "", errors.New(i18n.T("找不到 llama-server，请先安装 llama.cpp 或设置 KESTRAY_LLAMA_SERVER"))
}

type Server struct {
	*Client
	port   int
	cancel context.CancelFunc
	done   chan struct{}
}

const endpointFileName = "embedding-endpoint.json"

type endpointRecord struct {
	Port int    `json:"port"`
	Key  string `json:"key"`
	PID  int    `json:"pid"`
}

// WriteEndpoint publishes the local loopback port and bearer token into a
// user-private (0600) file inside indexDir so same-user CLI / MCP invocations
// can reuse the running desktop embedding server without loading a second model.
func (s *Server) WriteEndpoint(indexDir string) error {
	if s == nil || indexDir == "" || s.port <= 0 || s.key == "" {
		return nil
	}
	data, err := json.Marshal(endpointRecord{Port: s.port, Key: s.key, PID: os.Getpid()})
	if err != nil {
		return err
	}
	tmp := filepath.Join(indexDir, endpointFileName+".tmp")
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	_, wErr := f.Write(data)
	cErr := f.Close()
	if wErr != nil || cErr != nil {
		_ = os.Remove(tmp)
		return cmpErr(wErr, cErr)
	}
	return os.Rename(tmp, filepath.Join(indexDir, endpointFileName))
}

func cmpErr(a, b error) error {
	if a != nil {
		return a
	}
	return b
}

// RemoveEndpoint deletes the endpoint discovery file if it belongs to this server.
func (s *Server) RemoveEndpoint(indexDir string) {
	if s == nil || indexDir == "" {
		return
	}
	p := filepath.Join(indexDir, endpointFileName)
	raw, err := os.ReadFile(p)
	if err != nil {
		return
	}
	var rec endpointRecord
	if json.Unmarshal(raw, &rec) == nil && rec.Port == s.port {
		_ = os.Remove(p)
	}
}

// Attach connects to an already-running local desktop embedding server recorded
// in indexDir, verifying liveness over loopback before returning the client.
func Attach(ctx context.Context, indexDir string) (*Client, bool) {
	if indexDir == "" {
		return nil, false
	}
	raw, err := os.ReadFile(filepath.Join(indexDir, endpointFileName))
	if err != nil {
		return nil, false
	}
	var rec endpointRecord
	if err := json.Unmarshal(raw, &rec); err != nil || rec.Port < 1024 || rec.Port > 65535 || rec.Key == "" {
		return nil, false
	}
	c := localClient(rec.Port, rec.Key)
	pingCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(pingCtx, http.MethodGet, c.url+"/health", nil)
	if err != nil {
		return nil, false
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, false
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, false
	}
	return c, true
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
	s := &Server{Client: localClient(port, rand.Text()), port: port, cancel: cancel, done: make(chan struct{})}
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
				return nil, fmt.Errorf(i18n.T("模型启动超时 %w"), lastErr)
			}
			return nil, startup.Err()
		case <-s.done:
			s.Close()
			return nil, errors.New(i18n.T("llama-server 已退出，请检查版本和模型文件"))
		case <-tick.C:
			_, lastErr = s.Query(startup, "Kestray")
			if lastErr == nil {
				return s, nil
			}
		}
	}
}

// Package embedding manages a loopback-only llama.cpp process.
package embedding

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"kestray/internal/i18n"
)

const (
	ModelCard = "https://hf-mirror.com/google/embeddinggemma-2"
	revision  = "6ea3e3a309d12a4779cfda98b8c19800d2d5da71"
	baseURL   = "https://hf-mirror.com/ggml-org/embeddinggemma-2-GGUF/resolve/" + revision + "/"
	ModelID   = "embeddinggemma-2-Q8_0-" + revision
)

type weight struct {
	name, digest string
	size         int64
}

var weights = []weight{
	{"embeddinggemma-2-Q8_0.gguf", "2188ac1deca4b77dffefd603c2776a9d76d9d74ec01841392982ebb840b09135", 309855456},
	{"mmproj-embeddinggemma-2-Q8_0.gguf", "0531309472a6bc6f4b146c3736eee7795ec9db1903c25490d3c937490cef6dd8", 554821056},
}

func ModelBytes() int64 {
	var size int64
	for _, w := range weights {
		size += w.size
	}
	return size
}

func Installed(dir string) bool {
	for _, w := range weights {
		fi, err := os.Stat(filepath.Join(dir, w.name))
		if err != nil || !fi.Mode().IsRegular() || fi.Size() != w.size {
			return false
		}
	}
	return true
}

// Prepare is the sole internet-facing operation. Existing files are never
// replaced. Only publish a download after its size and SHA-256 match.
func Prepare(ctx context.Context, dir string, download bool, progress func(int64)) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	var done int64
	for _, w := range weights {
		if err := ctx.Err(); err != nil {
			return err
		}
		path := filepath.Join(dir, w.name)
		f, err := os.Open(path)
		if err == nil {
			err = w.check(f, io.Discard)
			f.Close()
		} else if errors.Is(err, os.ErrNotExist) && download {
			err = w.fetch(ctx, dir, func(n int64) { progress(done + n) })
		}
		if err != nil {
			return fmt.Errorf("%s · %w", w.name, err)
		}
		done += w.size
		progress(done)
	}
	return nil
}

func (w weight) check(src io.Reader, dst io.Writer) error {
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(dst, hash), io.LimitReader(src, w.size+1))
	if err != nil {
		return err
	}
	if n != w.size || fmt.Sprintf("%x", hash.Sum(nil)) != w.digest {
		return errors.New(i18n.T("模型校验失败，请检查文件版本和完整性"))
	}
	return nil
}

type progressWriter struct {
	w           io.Writer
	count, last int64
	update      func(int64)
}

func (p *progressWriter) Write(b []byte) (int, error) {
	n, err := p.w.Write(b)
	p.count += int64(n)
	if p.count-p.last >= 2<<20 {
		p.last = p.count
		p.update(p.count)
	}
	return n, err
}

func (w weight) fetch(ctx context.Context, dir string, progress func(int64)) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+w.name, nil)
	if err != nil {
		return err
	}
	client := http.Client{Timeout: 30 * time.Minute}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New(resp.Status)
	}
	f, err := os.CreateTemp(dir, ".gguf-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = w.check(resp.Body, &progressWriter{w: f, update: progress})
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, w.name))
}

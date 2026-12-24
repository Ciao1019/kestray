//go:build !darwin && !windows

package extract

import (
	"context"
	"errors"
	"os"
)

type Reader struct {
	SkipOCR bool
}

func (*Reader) Close() {}
func (r *Reader) image(ctx context.Context, path string) (string, error) {
	return r.recognize(ctx, path, 0)
}
func (*Reader) recognize(context.Context, string, int) (string, error) {
	return "", errors.ErrUnsupported
}

// Placeholder reports whether opening the file could download cloud data.
func Placeholder(os.FileInfo) bool { return false }

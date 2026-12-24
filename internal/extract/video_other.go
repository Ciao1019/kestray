//go:build !darwin

package extract

import (
	"context"
	"os"
)

func (r *Reader) recognizeFrame(ctx context.Context, data []byte) (string, error) {
	file, err := os.CreateTemp("", "kestray-frame-*.jpg")
	if err != nil {
		return "", err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(data)
	closeErr := file.Close()
	if err != nil {
		return "", err
	}
	if closeErr != nil {
		return "", closeErr
	}
	return r.image(ctx, file.Name())
}

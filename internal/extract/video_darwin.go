package extract

import (
	"context"
	"runtime"
)

func (*Reader) recognizeFrame(ctx context.Context, data []byte) (string, error) {
	if err := loadApple(); err != nil {
		return "", err
	}
	defer pool()()
	image := send(class("NSData"), "dataWithBytes:length:", &data[0], len(data))
	runtime.KeepAlive(data)
	return recognize(ctx, "initWithData:options:", image)
}

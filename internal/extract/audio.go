package extract

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"

	"github.com/egoist/mygo/audio"
	_ "github.com/egoist/mygo/audio/aac"
	_ "github.com/egoist/mygo/audio/aiff"
	_ "github.com/egoist/mygo/audio/flac"
	_ "github.com/egoist/mygo/audio/mp3"
	_ "github.com/egoist/mygo/audio/mp4"
	_ "github.com/egoist/mygo/audio/vorbis"

	"kestray/internal/i18n"
)

// Clips streams 10 second windows, recording half-open millisecond offsets.
// Only one window is decoded at a time. llama.cpp handles resampling.
func Clips(ctx context.Context, path string, visit func(start, end int64, wav []byte) error) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	d, _, err := audio.NewDecoder(f)
	if err != nil {
		return err
	}
	if closer, ok := d.(io.Closer); ok {
		defer closer.Close()
	}
	rate, channels := d.SampleRate(), d.Channels()
	if rate <= 0 || rate > 192000 || channels < 1 || channels > 2 {
		return errors.New(i18n.T("不支持此音频的采样率或声道数"))
	}
	samples := make([]float32, 10*rate*channels)
	var frames int64
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		used := 0
		for used < len(samples) {
			n, err := d.Read(samples[used:])
			used += n
			if err == io.EOF {
				break
			}
			if err != nil {
				return err
			}
			if n == 0 {
				return io.ErrNoProgress
			}
		}
		if used == 0 {
			return nil
		}
		count := used / channels
		if channels == 2 {
			for i := range count {
				samples[i] = (samples[2*i] + samples[2*i+1]) / 2
			}
		}
		var buf bytes.Buffer
		if err := audio.NewSound(rate, 1, samples[:count]).WriteWAV(&buf); err != nil {
			return err
		}
		from := frames * 1000 / int64(rate)
		frames += int64(count)
		if err := visit(from, frames*1000/int64(rate), buf.Bytes()); err != nil {
			return err
		}
		if used < len(samples) {
			return nil
		}
	}
}

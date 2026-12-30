package extract

import (
	"context"
	"errors"
	"image"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/audio"
	_ "github.com/egoist/mygo/audio/aac"
	_ "github.com/egoist/mygo/audio/aiff"
	_ "github.com/egoist/mygo/audio/flac"
	_ "github.com/egoist/mygo/audio/mp3"
	"github.com/egoist/mygo/audio/mp4"
	_ "github.com/egoist/mygo/audio/vorbis"
	"github.com/egoist/mygo/plugins/audiocapture"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"

	"kestray/internal/i18n"
)

func nativeFrames(ctx context.Context, path string, at int64, visit frameVisit) error {
	r, err := video.NewReader(path, video.ReaderOptions{MaxWidth: frameSize, MaxHeight: frameSize})
	if err != nil {
		return err
	}
	defer r.Close()
	duration := max(r.Duration().Milliseconds(), 1)
	step := frameInterval(duration)
	if at >= 0 {
		step = duration
	}
	for t := min(max(0, at), duration-1); t < duration; t += step {
		if err := ctx.Err(); err != nil {
			return err
		}
		frame, _, err := r.Frame(time.Duration(t) * time.Millisecond)
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := visit(t, min(t+step, duration), videoFrame{Image: frameImage(frame)}); err != nil {
			return err
		}
	}
	return nil
}

// The native decoder returns upright, possibly padded 4:2:0 planes.
// Convert video range to the full range JPEG expects.
func frameImage(f *ui.YUVImage) *image.YCbCr {
	out := image.NewYCbCr(image.Rect(0, 0, f.Width, f.Height), image.YCbCrSubsampleRatio420)
	for y := range f.Height {
		copy(out.Y[y*out.YStride:], f.Planes[0][y*f.Strides[0]:][:f.Width])
	}
	cw, ch := (f.Width+1)/2, (f.Height+1)/2
	for y := range ch {
		cb, cr := out.Cb[y*cw:], out.Cr[y*cw:]
		row := f.Planes[1][y*f.Strides[1]:]
		if f.Format == ui.I420 {
			copy(cb, row[:cw])
			copy(cr, f.Planes[2][y*f.Strides[2]:][:cw])
		} else {
			for x := range cw {
				cb[x], cr[x] = row[2*x], row[2*x+1]
			}
		}
	}
	if !f.FullRange {
		for i, y := range out.Y {
			out.Y[i] = byte(min(255, max(0, ((int(y)-16)*255+109)/219)))
		}
		for _, plane := range [][]byte{out.Cb, out.Cr} {
			for i, c := range plane {
				plane[i] = byte(min(255, max(0, ((int(c)-16)*255+112)/224)))
			}
		}
	}
	if f.Matrix == ui.BT709 || f.Matrix == ui.BT2020 {
		// JPEG uses BT.601. Apply the source YCbCr → RGB → BT.601
		// matrix in fixed point, sharing one chroma sample per 2x2 block.
		m := [6]int{104, 201, 1014, -113, -74, 1007}
		if f.Matrix == ui.BT2020 {
			m = [6]int{121, 108, 1019, -61, -86, 1000}
		}
		clamp := func(v int) byte { return byte(min(255, max(0, v))) }
		for y := range ch {
			for x := range cw {
				i := y*cw + x
				u, v := int(out.Cb[i])-128, int(out.Cr[i])-128
				dy := (m[0]*u + m[1]*v + 512) >> 10
				out.Cb[i] = clamp(128 + ((m[2]*u + m[3]*v + 512) >> 10))
				out.Cr[i] = clamp(128 + ((m[4]*u + m[5]*v + 512) >> 10))
				for py := 2 * y; py < min(2*y+2, f.Height); py++ {
					for px := 2 * x; px < min(2*x+2, f.Width); px++ {
						idx := py*out.YStride + px
						out.Y[idx] = clamp(int(out.Y[idx]) + dy)
					}
				}
			}
		}
	}
	return out
}

func nativeAudio(ctx context.Context, path string, w *pcmChunks) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	d, _, err := audio.NewDecoder(f)
	if errors.Is(err, audio.ErrFormat) && strings.EqualFold(filepath.Ext(path), ".mov") {
		// Older QuickTime files can omit the leading ftyp box.
		d, err = mp4.NewDecoder(f)
	}
	if err != nil {
		if strings.Contains(err.Error(), "mp4: no sound track") {
			return ErrNoAudio
		}
		return err
	}
	if closer, ok := d.(io.Closer); ok {
		defer closer.Close()
	}
	rate, ch := d.SampleRate(), d.Channels()
	if rate < 1000 || rate > 384000 || ch < 1 || ch > 8 {
		return errors.New(i18n.T("不支持此音频的采样率或声道数"))
	}
	src := make([]float32, 4096*ch)
	r := audiocapture.NewResampler(audiocapture.Format{SampleRate: rate, Channels: ch}, audiocapture.PresetSpeech)
	dst := make([]float32, 2*r.MaxOutputSamples(len(src)))
	pcm := make([]byte, len(dst)*2)
	var frames, written int64
	write := func(n int) error {
		// Floating-point phase accumulation can produce one extra sample
		// on Flush. Limit the stream to its exact rational duration.
		want := (frames*audioRate + int64(rate) - 1) / int64(rate)
		n = min(n, int(want-written))
		written += int64(n)
		return w.write(pcm[:audiocapture.Float32ToPCM16(pcm, dst[:n])])
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := d.Read(src)
		if err != nil && err != io.EOF {
			return err
		}
		frames += int64(n / ch)
		if err := write(r.Process(dst, src[:n])); err != nil {
			return err
		}
		if err == io.EOF {
			return write(r.Flush(dst))
		}
		if n == 0 {
			return io.ErrNoProgress
		}
	}
}

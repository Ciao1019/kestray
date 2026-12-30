package extract

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"

	"kestray/internal/i18n"
)

// ErrNoAudio is normal for muted videos and screen recordings.
var ErrNoAudio = errors.New("媒体没有音轨")

const (
	maxFrameSamples = 120
	frameSize       = 1120
	audioRate       = 16000
	pcmClipBytes    = 10 * audioRate * 2
)

type mediaVisit = func(start, end int64, data []byte) error

func mediaPath(ctx context.Context, path string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	fi, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() || Placeholder(fi) {
		return "", errors.New(i18n.T("媒体路径不是普通文件"))
	}
	return path, nil
}

// VideoFrames returns representative JPEGs, each with its half-open time
// range in milliseconds. Keep one pending image so static scenes have a
// single entry covering the whole interval.
func VideoFrames(ctx context.Context, path string, visit mediaVisit) error {
	path, err := mediaPath(ctx, path)
	if err != nil {
		return err
	}
	s := scenes{visit: visit}
	if err := decodeFrames(ctx, path, -1, s.add); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.data == nil {
		return errors.New(i18n.T("未能读取视频画面"))
	}
	if err := visit(s.start, s.end, s.data); err != nil {
		return err
	}
	return ctx.Err()
}

// VideoFrameAt reads a preview without decoding preceding scenes.
func VideoFrameAt(ctx context.Context, path string, ms int64) ([]byte, error) {
	path, err := mediaPath(ctx, path)
	if err != nil {
		return nil, err
	}
	var data []byte
	err = decodeFrames(ctx, path, max(ms, 0), func(_, _ int64, frame videoFrame) error {
		data, err = frame.jpeg()
		return err
	})
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, errors.New(i18n.T("未能读取视频画面"))
	}
	return data, ctx.Err()
}

func frameInterval(ms int64) int64 {
	return max(1000, (ms+maxFrameSamples-1)/maxFrameSamples)
}

// Hold only the last accepted JPEG. Sample decoded pixels before compressing
// native frames, and reuse the JPEG from the optional FFmpeg decoder as-is.
type videoFrame struct {
	image.Image
	encoded []byte
}

func (f videoFrame) jpeg() ([]byte, error) {
	if f.encoded != nil {
		return f.encoded, nil
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, f.Image, &jpeg.Options{Quality: 85}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

type frameVisit func(start, end int64, frame videoFrame) error

type scenes struct {
	visit      mediaVisit
	start, end int64
	data       []byte
	signature  frameSignature
}

type frameSignature struct {
	color [16 * 12 * 3]byte
	luma  [160 * 96]byte
}

// Sparse RGB captures hue changes and cuts. Compare small tiles separately
// to retain a new line on a slide even if the whole frame barely changed.
func (s *scenes) add(start, end int64, frame videoFrame) error {
	var next frameSignature
	var delta int
	b := frame.Bounds()
	for y := range 12 {
		for x := range 16 {
			r, g, bv, _ := frame.At(b.Min.X+(2*x+1)*b.Dx()/32, b.Min.Y+(2*y+1)*b.Dy()/24).RGBA()
			for i, c := range [3]uint32{r, g, bv} {
				k := (16*y+x)*3 + i
				next.color[k] = byte(c >> 8)
				diff := int(next.color[k]) - int(s.signature.color[k])
				delta += max(diff, -diff)
			}
		}
	}
	var tiles [20 * 12]int
	var changed, total int
	for y := range 96 {
		py := b.Min.Y + (2*y+1)*b.Dy()/192
		for x := range 160 {
			px := b.Min.X + (2*x+1)*b.Dx()/320
			i := y*160 + x
			if img, ok := frame.Image.(*image.YCbCr); ok {
				next.luma[i] = img.Y[img.YOffset(px, py)]
			} else {
				r, g, b, _ := frame.At(px, py).RGBA()
				next.luma[i] = byte((77*r + 150*g + 29*b) >> 16)
			}
			diff := int(next.luma[i]) - int(s.signature.luma[i])
			if max(diff, -diff) > 48 {
				k := (y/8)*20 + x/8
				tiles[k]++
				total++
				if tiles[k] == 6 {
					changed++
				}
			}
		}
	}
	if s.data != nil {
		cut := delta >= 26*len(next.color)
		drift := delta >= 6*len(next.color) && start-s.start >= 10000
		local := changed >= 2 && total < len(next.luma)/8
		if !cut && !drift && !local {
			s.end = end
			return nil
		}
		if err := s.visit(s.start, start, s.data); err != nil {
			return err
		}
	}
	data, err := frame.jpeg()
	if err != nil {
		return err
	}
	s.start, s.end, s.signature, s.data = start, end, next, data
	return nil
}

// MediaAudio streams ten-second 16 kHz mono PCM WAVs for speech recognition.
// Offsets are in milliseconds. The final chunk is not padded with silence.
func MediaAudio(ctx context.Context, path string, visit mediaVisit) error {
	path, err := mediaPath(ctx, path)
	if err != nil {
		return err
	}
	w := pcmChunks{ctx: ctx, visit: visit}
	if err := decodeAudio(ctx, path, &w); err != nil {
		return err
	}
	if w.start == 0 && len(w.data) == 0 {
		return ErrNoAudio
	}
	if err := w.flush(); err != nil {
		return err
	}
	return ctx.Err()
}

type pcmChunks struct {
	ctx   context.Context
	start int64
	visit mediaVisit
	data  []byte
}

func (p *pcmChunks) write(src []byte) error {
	for len(src) > 0 {
		if err := p.ctx.Err(); err != nil {
			return err
		}
		if p.data == nil {
			p.data = make([]byte, 0, pcmClipBytes)
		}
		n := min(len(src), pcmClipBytes-len(p.data))
		p.data = append(p.data, src[:n]...)
		src = src[n:]
		if len(p.data) == pcmClipBytes {
			if err := p.flush(); err != nil {
				return err
			}
		}
	}
	return nil
}

func (p *pcmChunks) flush() error {
	if err := p.ctx.Err(); err != nil {
		return err
	}
	if len(p.data) == 0 {
		return nil
	}
	if len(p.data)%2 != 0 {
		return errors.New(i18n.T("音频解码数据不完整"))
	}
	wav := make([]byte, 44+len(p.data))
	copy(wav, "RIFF")
	binary.LittleEndian.PutUint32(wav[4:], uint32(len(wav)-8))
	copy(wav[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(wav[16:], 16)
	binary.LittleEndian.PutUint16(wav[20:], 1)
	binary.LittleEndian.PutUint16(wav[22:], 1)
	binary.LittleEndian.PutUint32(wav[24:], audioRate)
	binary.LittleEndian.PutUint32(wav[28:], 2*audioRate)
	binary.LittleEndian.PutUint16(wav[32:], 2)
	binary.LittleEndian.PutUint16(wav[34:], 16)
	copy(wav[36:], "data")
	binary.LittleEndian.PutUint32(wav[40:], uint32(len(p.data)))
	copy(wav[44:], p.data)
	end := p.start + (int64(len(p.data))*1000+audioRate*2-1)/(audioRate*2)
	if err := p.visit(p.start, end, wav); err != nil {
		return err
	}
	p.start, p.data = end, p.data[:0]
	return nil
}

// FrameOCR uses the same on-device reader as still images.
func FrameOCR(ctx context.Context, data []byte) (string, error) {
	var reader Reader
	defer reader.Close()
	return reader.FrameOCR(ctx, data)
}

// FrameOCR on a Reader reuses the Windows OCR worker across frames.
func (r *Reader) FrameOCR(ctx context.Context, data []byte) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if len(data) == 0 || r.SkipOCR {
		return "", nil
	}
	return r.recognizeFrame(ctx, data)
}

package extract

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/audio"
	"github.com/egoist/mygo/ui"
)

func TestMediaAudio(t *testing.T) {
	// Use a non-integral sample ratio and a clip spanning two windows.
	const rate = 44100
	stereo := make([]float32, 2*rate*43/4)
	for i := 0; i < len(stereo); i += 2 {
		stereo[i] = 0.75
		stereo[i+1] = -0.25
	}
	var input bytes.Buffer
	if err := audio.NewSound(rate, 2, stereo).WriteWAV(&input); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "sample.wav")
	if err := os.WriteFile(path, input.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	var windows [][2]int64
	err := MediaAudio(t.Context(), path, func(start, end int64, wav []byte) error {
		windows = append(windows, [2]int64{start, end})
		d, format, err := audio.NewDecoder(bytes.NewReader(wav))
		if err != nil {
			t.Fatal(err)
		}
		if format != "wav" || d.SampleRate() != 16000 || d.Channels() != 1 || d.Len() != (end-start)*16 {
			t.Fatalf("%s %d Hz %d channels, %d samples for [%d, %d)", format, d.SampleRate(), d.Channels(), d.Len(), start, end)
		}
		var buf [256]float32
		if _, err := d.Read(buf[:]); err != nil {
			t.Fatal(err)
		}
		if s := buf[128]; s < 0.249 || s > 0.251 {
			t.Fatalf("downmix: got %.5f, want .25", s)
		}
		return nil
	})
	if err != nil || len(windows) != 2 || windows[0] != [2]int64{0, 10000} || windows[1] != [2]int64{10000, 10750} {
		t.Fatalf("windows %v: %v", windows, err)
	}
	if err := MediaAudio(t.Context(), path, func(int64, int64, []byte) error { return io.ErrClosedPipe }); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal(err)
	}
}

func TestSceneCaptionsAndNoise(t *testing.T) {
	var windows [][2]int64
	s := scenes{visit: func(start, end int64, data []byte) error {
		windows = append(windows, [2]int64{start, end})
		if _, err := jpeg.Decode(bytes.NewReader(data)); err != nil {
			return err
		}
		return nil
	}}
	img := image.NewGray(image.Rect(0, 0, 640, 384))
	add := func(ms int64) {
		t.Helper()
		if err := s.add(ms, ms+1000, videoFrame{Image: img}); err != nil {
			t.Fatal(err)
		}
	}
	add(0)
	draw.Draw(img, img.Bounds(), image.NewUniform(color.Gray{Y: 2}), image.Point{}, draw.Src)
	add(1000)
	// A new line, under 1% of the image. Leave it static for ten seconds.
	for x := 180; x < 400; x += 12 {
		draw.Draw(img, image.Rect(x, 320, x+8, 336), image.White, image.Point{}, draw.Src)
	}
	add(2000)
	add(12000)
	draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
	add(13000)
	if len(windows) != 2 || windows[0] != [2]int64{0, 2000} || windows[1] != [2]int64{2000, 13000} {
		t.Fatalf("expected background, caption, and cut. got %v", windows)
	}
}

func TestFrameColorMatrix(t *testing.T) {
	for _, test := range []struct {
		matrix  ui.YUVMatrix
		y, u, v byte
	}{
		{ui.BT601, 81, 90, 240}, {ui.BT709, 63, 102, 240}, {ui.BT2020, 74, 97, 240},
	} {
		for _, format := range []ui.YUVFormat{ui.I420, ui.NV12} {
			f := &ui.YUVImage{Width: 3, Height: 3, Matrix: test.matrix, Format: format, Strides: [3]int{4, 4, 4}}
			f.Planes[0] = bytes.Repeat([]byte{test.y, test.y, test.y, 0}, 3)
			if format == ui.I420 {
				f.Planes[1] = bytes.Repeat([]byte{test.u, test.u, 0, 0}, 2)
				f.Planes[2] = bytes.Repeat([]byte{test.v, test.v, 0, 0}, 2)
			} else {
				f.Planes[1] = bytes.Repeat([]byte{test.u, test.v}, 4)
			}
			r, g, b, _ := frameImage(f).At(2, 2).RGBA()
			if r < 64000 || g > 1500 || b > 1500 {
				t.Fatalf("matrix %d, format %d: %d %d %d", test.matrix, format, r, g, b)
			}
		}
	}
}

func TestVideoLimits(t *testing.T) {
	for _, ms := range []int64{1, 999, 1001, 120000, 120001, 3600000, 86400000} {
		step := frameInterval(ms)
		if step < 1000 || (ms+step-1)/step > maxFrameSamples {
			t.Fatalf("sampling %d every %d", ms, step)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := VideoFrames(ctx, "", nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := VideoFrameAt(ctx, "", 0); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := MediaAudio(ctx, "", nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := FrameOCR(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := VideoFrameAt(t.Context(), t.TempDir(), 0); err == nil {
		t.Fatal("accepted a directory")
	}
}

// Opt in to testing real codecs by setting KESTRAY_TEST_FFMPEG to a local
// FFmpeg executable with lavfi, libx264, and AAC support.
func TestVideoCodecs(t *testing.T) {
	ff := os.Getenv("KESTRAY_TEST_FFMPEG")
	if ff == "" {
		t.Skip("KESTRAY_TEST_FFMPEG not set")
	}
	t.Setenv("KESTRAY_FFMPEG", ff)
	run := func(args ...string) {
		t.Helper()
		if b, err := exec.CommandContext(t.Context(), ff, append([]string{"-nostdin", "-hide_banner", "-loglevel", "error"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v", b, err)
		}
	}
	dir := t.TempDir()
	sound := filepath.Join(dir, "有声.mp4")
	silent := filepath.Join(dir, "静音.mp4")
	run("-f", "lavfi", "-i", "color=red:size=256x144:rate=10:d=2",
		"-f", "lavfi", "-i", "color=blue:size=256x144:rate=10:d=2",
		"-f", "lavfi", "-i", "sine=frequency=500:duration=4",
		"-filter_complex", "[0:v][1:v]concat=n=2:v=1:a=0[out]", "-map", "[out]", "-map", "2:a",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", sound)
	run("-i", sound, "-an", "-c:v", "copy", silent)
	assertFrame := func(frame []byte, red bool) {
		t.Helper()
		img, err := jpeg.Decode(bytes.NewReader(frame))
		if err != nil {
			t.Fatal(err)
		}
		r, _, b, _ := img.At(10, 10).RGBA()
		if (red && r < b) || (!red && r > b) || max(r, b) < 55000 {
			t.Fatalf("unexpected color %d %d, want red=%v", r, b, red)
		}
	}
	var windows [][2]int64
	err := VideoFrames(t.Context(), sound, func(start, end int64, data []byte) error {
		windows = append(windows, [2]int64{start, end})
		assertFrame(data, start == 0)
		return nil
	})
	if err != nil || len(windows) != 2 || windows[0] != [2]int64{0, 2000} || windows[1] != [2]int64{2000, 4000} {
		t.Fatalf("scenes %v: %v", windows, err)
	}
	if err := VideoFrames(t.Context(), sound, func(int64, int64, []byte) error { return io.ErrClosedPipe }); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal(err)
	}
	preview, err := VideoFrameAt(t.Context(), silent, 2500)
	if err != nil {
		t.Fatal(err)
	}
	assertFrame(preview, false)
	checkAudio := func(start, end int64, wav []byte) error {
		if start != 0 || end < 3950 || end > 4050 {
			t.Fatalf("audio %d %d", start, end)
		}
		return nil
	}
	if err := MediaAudio(t.Context(), sound, checkAudio); err != nil {
		t.Fatal(err)
	}
	mkv := filepath.Join(dir, "影片.mkv")
	run("-i", sound, "-c", "copy", mkv)
	if err := MediaAudio(t.Context(), mkv, checkAudio); err != nil {
		t.Fatal(err)
	}
	var seen int
	if err := ffmpegFrames(t.Context(), ff, mkv, 2500, func(start, end int64, frame videoFrame) error {
		seen++
		assertFrame(frame.encoded, false)
		return nil
	}); err != nil || seen != 1 {
		t.Fatalf("preview count %d: %v", seen, err)
	}
	if duration := ffmpegDuration(t.Context(), ff, mkv); duration < 3950 || duration > 4050 {
		t.Fatalf("duration %d", duration)
	}
	muted := filepath.Join(dir, "静音.mkv")
	run("-i", silent, "-c", "copy", muted)
	for _, path := range []string{silent, muted} {
		if err := MediaAudio(t.Context(), path, func(int64, int64, []byte) error { return errors.New("unexpected audio") }); !errors.Is(err, ErrNoAudio) {
			t.Fatal(err)
		}
	}
	// A local playlist disguised as video must not follow its entries.
	playlist := filepath.Join(dir, "bad.mkv")
	if err := os.WriteFile(playlist, []byte("ffconcat version 1.0\nfile '"+sound+"'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := MediaAudio(t.Context(), playlist, func(int64, int64, []byte) error { t.Fatal("opened playlist"); return nil }); err == nil {
		t.Fatal("accepted a playlist")
	}
}

func TestMediaLogLimit(t *testing.T) {
	var log mediaLog
	if n, err := io.Copy(&log, bytes.NewReader(make([]byte, 1<<20))); err != nil || n != 1<<20 || log.buf.Len() != 65536 {
		t.Fatalf("write %d, retained %d: %v", n, log.buf.Len(), err)
	}
}

func TestSubtitleParsersAndFLACKind(t *testing.T) {
	for _, ext := range []string{".flac", ".mp3", ".m4a", ".ogg", ".opus", ".wav", ".aac", ".wma", ".caf"} {
		if got := Kind("/tmp/sample" + ext); got != Audio {
			t.Fatalf("Kind(%s) = %q, want Audio", ext, got)
		}
	}
	dir := t.TempDir()
	videoPath := filepath.Join(dir, "demo.mp4")
	if err := os.WriteFile(videoPath, []byte("stub"), 0600); err != nil {
		t.Fatal(err)
	}
	ass := "[Events]\nDialogue: 0,0:00:02.50,0:00:06.25,Default,,0,0,0,,{\\an8}第一句字幕\\N换行内容\n"
	if err := os.WriteFile(filepath.Join(dir, "demo.ass"), []byte(ass), 0600); err != nil {
		t.Fatal(err)
	}
	cues, err := VideoSubtitles(t.Context(), videoPath)
	if err != nil || len(cues) != 1 || cues[0].Start != 2500 || cues[0].End != 6250 || cues[0].Text != "第一句字幕 换行内容" {
		t.Fatalf("ASS subtitles parsed %+v, err=%v", cues, err)
	}

	flacPath := filepath.Join(dir, "Mojito.flac")
	if err := os.WriteFile(flacPath, []byte("stub"), 0600); err != nil {
		t.Fatal(err)
	}
	lrc := "[00:00.00]作词 : 黄俊郎\n[00:16.59]麻烦给我的爱人来一杯Mojito\n[00:20.79]我喜欢阅读她微醺时的眼眸\n"
	if err := os.WriteFile(filepath.Join(dir, "Mojito.lrc"), []byte(lrc), 0600); err != nil {
		t.Fatal(err)
	}
	lyrics, err := AudioLyrics(t.Context(), flacPath)
	if err != nil || len(lyrics) != 3 || lyrics[1].Start != 16590 || lyrics[1].End != 20790 || !bytes.Contains([]byte(lyrics[1].Text), []byte("Mojito")) {
		t.Fatalf("LRC parsed %+v, err=%v", lyrics, err)
	}
}

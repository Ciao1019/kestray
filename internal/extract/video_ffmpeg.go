package extract

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/jpeg"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"kestray/internal/i18n"
)

// Prefer the system's video decoder and the built-in audio readers. Never
// retry a visitor error or emit the same interval twice on a partial decode.
func decodeFrames(ctx context.Context, path string, at int64, visit frameVisit) error {
	started := false
	err := nativeFrames(ctx, path, at, func(start, end int64, frame videoFrame) error {
		started = true
		return visit(start, end, frame)
	})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err == nil || started {
		return err
	}
	bin := ffmpegPath()
	if bin == "" {
		return err
	}
	return ffmpegFrames(ctx, bin, path, at, visit)
}

func decodeAudio(ctx context.Context, path string, w *pcmChunks) error {
	err := nativeAudio(ctx, path, w)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err == nil || errors.Is(err, ErrNoAudio) || w.start > 0 || len(w.data) > 0 {
		return err
	}
	bin := ffmpegPath()
	if bin == "" {
		return err
	}
	cmd := ffmpegCommand(ctx, bin, path, -1, "-map", "0:a:0", "-vn", "-ac", "1", "-ar", "16000", "-f", "s16le", "pipe:1")
	return ffmpegStream(ctx, cmd, func(r io.Reader) error {
		buf := make([]byte, 32768)
		for {
			n, err := r.Read(buf)
			if e := w.write(buf[:n]); e != nil {
				return e
			}
			if err == io.EOF {
				return nil
			}
			if err != nil {
				return err
			}
		}
	})
}

func ffmpegPath() string {
	if chosen := os.Getenv("KESTRAY_FFMPEG"); chosen != "" {
		if filepath.IsAbs(chosen) {
			return chosen
		}
		return ""
	}
	name := "ffmpeg"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		if runtime.GOOS == "darwin" {
			dir = filepath.Join(dir, "..", "Resources")
		}
		bin := filepath.Join(dir, "ffmpeg", name)
		if fi, err := os.Stat(bin); err == nil && fi.Mode().IsRegular() {
			return bin
		}
	}
	if runtime.GOOS != "windows" {
		for _, dir := range []string{"/opt/homebrew/bin", "/usr/local/bin"} {
			bin := filepath.Join(dir, name)
			if fi, err := os.Stat(bin); err == nil && fi.Mode().IsRegular() {
				return bin
			}
		}
	}
	if bin, err := exec.LookPath(name); err == nil && filepath.IsAbs(bin) {
		return bin
	}
	return ""
}

// Only accept regular local media. Explicitly exclude playlist and concat
// demuxers so an indexed file cannot open a URL or a second local file.
func ffmpegCommand(ctx context.Context, bin, path string, seek int64, output ...string) *exec.Cmd {
	args := []string{"-nostdin", "-hide_banner", "-nostats", "-loglevel", "error", "-threads", "1", "-filter_threads", "1",
		"-protocol_whitelist", "file", "-format_whitelist", "mov,matroska,webm,avi,mpeg,mpegts,flv,asf,aac,wav,mp3,ogg,flac,aiff,caf,amr"}
	if seek >= 0 {
		args = append(args, "-ss", fmt.Sprintf("%dms", seek))
	}
	args = append(args, "-i", path, "-threads", "1")
	cmd := exec.CommandContext(ctx, bin, append(args, output...)...)
	backgroundMedia(cmd)
	return cmd
}

// Keep a bounded header for stream and duration detection. The raw messages
// can contain paths and arbitrary media metadata and are never returned.
type mediaLog struct{ buf bytes.Buffer }

func (m *mediaLog) Write(p []byte) (int, error) {
	n := min(len(p), 65536-m.buf.Len())
	m.buf.Write(p[:n])
	return len(p), nil
}

func ffmpegStream(ctx context.Context, cmd *exec.Cmd, read func(io.Reader) error) error {
	var log mediaLog
	cmd.Stderr = &log
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	readErr := read(out)
	if readErr != nil {
		_ = cmd.Process.Kill()
	}
	waitErr := cmd.Wait()
	if err := ctx.Err(); err != nil {
		return err
	}
	if readErr != nil {
		return readErr
	}
	if waitErr != nil {
		if bytes.Contains(log.buf.Bytes(), []byte("Library not loaded:")) {
			return errors.New(i18n.T("本机 FFmpeg 缺少运行库，修复后请刷新索引"))
		}
		if strings.Contains(log.buf.String(), "matches no streams") && slices.Contains(cmd.Args, "0:a:0") {
			return ErrNoAudio
		}
		return fmt.Errorf(i18n.T("FFmpeg 解码失败 %w"), waitErr)
	}
	return nil
}

func ffmpegDuration(ctx context.Context, bin, path string) int64 {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var log mediaLog
	cmd := ffmpegCommand(ctx, bin, path, -1, "-loglevel", "info", "-map", "0:V:0", "-t", "0", "-c", "copy", "-f", "null", "-")
	cmd.Stderr = &log
	if cmd.Run() != nil {
		return 0
	}
	for line := range strings.SplitSeq(log.buf.String(), "\n") {
		text, ok := strings.CutPrefix(line, "  Duration: ")
		if !ok {
			continue
		}
		stamp, _, _ := strings.Cut(text, ",")
		fields := strings.Split(stamp, ":")
		if len(fields) != 3 {
			continue
		}
		d, err := time.ParseDuration(fields[0] + "h" + fields[1] + "m" + fields[2] + "s")
		if err == nil && d > 0 {
			return d.Milliseconds()
		}
	}
	return 0
}

func ffmpegFrames(ctx context.Context, bin, path string, at int64, visit frameVisit) error {
	count := 1
	var duration, step int64
	filter := fmt.Sprintf("scale='min(iw,%d)':'min(ih,%d)':force_original_aspect_ratio=decrease", frameSize, frameSize)
	if at < 0 {
		duration = ffmpegDuration(ctx, bin, path)
		step = frameInterval(duration)
		count = maxFrameSamples
		if duration > 0 {
			count = int((duration + step - 1) / step)
		}
		filter = fmt.Sprintf("fps=1000/%d:start_time=0:round=up:eof_action=pass,", step) + filter
	}
	cmd := ffmpegCommand(ctx, bin, path, at, "-map", "0:V:0", "-an", "-vf", filter, "-frames:v", strconv.Itoa(count), "-c:v", "mjpeg", "-q:v", "3", "-f", "image2pipe", "pipe:1")
	return ffmpegStream(ctx, cmd, func(r io.Reader) error {
		frames := bufio.NewScanner(r)
		frames.Buffer(nil, frameSize*frameSize*4)
		// FFmpeg emits plain JPEGs with byte-stuffed scan data and no
		// embedded thumbnail. Each EOI terminates exactly one picture.
		scanned := 0
		frames.Split(func(data []byte, eof bool) (int, []byte, error) {
			if end := bytes.Index(data[scanned:], []byte{0xff, 0xd9}); end >= 0 {
				end += scanned + 2
				scanned = 0
				return end, data[:end], nil
			}
			scanned = max(0, len(data)-1)
			if eof && len(data) != 0 {
				return 0, nil, io.ErrUnexpectedEOF
			}
			return 0, nil, nil
		})
		for start := max(at, 0); frames.Scan(); start += step {
			if err := ctx.Err(); err != nil {
				return err
			}
			data := bytes.Clone(frames.Bytes())
			img, err := jpeg.Decode(bytes.NewReader(data))
			if err != nil {
				return err
			}
			end := start + step
			if duration > 0 {
				end = min(end, duration)
			}
			if err := visit(start, end, videoFrame{img, data}); err != nil {
				return err
			}
		}
		return frames.Err()
	})
}

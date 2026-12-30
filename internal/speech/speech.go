// Package speech transcribes media locally. Audio is piped to whisper.cpp in
// bounded windows and is never sent to a server or written to a temporary file.
package speech

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"kestray/internal/extract"
	"kestray/internal/i18n"
)

const (
	modelName = "ggml-small-q5_1.bin"
	vadName   = "ggml-silero-v6.2.0.bin"
	windowMS  = 120_000
	wavHeader = 44
	pcmPerMS  = 32 // 16 kHz, one signed 16-bit sample per frame
)

type Engine struct {
	life                      context.Context
	cancel                    context.CancelFunc
	slot                      chan struct{}
	cli, model, vad, language string
	cpuOnly                   bool // accessed only while holding slot
}

func regular(path string) bool {
	if !filepath.IsAbs(path) {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Size() > 0
}

func findCLI(resources string) string {
	if path := os.Getenv("KESTRAY_WHISPER_CLI"); path != "" {
		return path
	}
	name := "whisper-cli"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	for _, dir := range []string{filepath.Join(resources, "speech"), "/opt/homebrew/bin", "/usr/local/bin"} {
		if path := filepath.Join(dir, name); regular(path) {
			return path
		}
	}
	path, _ := exec.LookPath(name)
	return path
}

// Open only checks local assets. Decoding and model loading happen in the
// background caller of Transcribe, independently of semantic search.
func Open(ctx context.Context, resources, models string) (*Engine, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cli := findCLI(resources)
	if !regular(cli) {
		return nil, errors.New(i18n.T("找不到本地 whisper-cli，请设置 KESTRAY_WHISPER_CLI 绝对路径"))
	}
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(cli); err != nil || info.Mode().Perm()&0111 == 0 {
			return nil, errors.New(i18n.T("本地 whisper-cli 缺少执行权限"))
		}
	}
	parent := resources
	if filepath.Base(filepath.Dir(resources)) == "Contents" {
		parent = filepath.Join(resources, "..", "..", "..")
	}
	model := os.Getenv("KESTRAY_WHISPER_MODEL")
	var vad string
	for _, dir := range []string{filepath.Dir(model), models, filepath.Join(parent, "models")} {
		if path := filepath.Join(dir, modelName); model == "" && regular(path) {
			model = path
		}
		if path := filepath.Join(dir, vadName); vad == "" && regular(path) {
			vad = path
		}
	}
	if !regular(model) {
		return nil, errors.New(i18n.T("找不到本地语音模型，请设置 KESTRAY_WHISPER_MODEL 绝对路径"))
	}
	language := strings.ToLower(strings.TrimSpace(os.Getenv("KESTRAY_WHISPER_LANGUAGE")))
	if language == "" {
		language = "auto"
	}
	life, cancel := context.WithCancel(ctx)
	return &Engine{life: life, cancel: cancel, slot: make(chan struct{}, 1), cli: cli, model: model, vad: vad, language: language}, nil
}

func (e *Engine) Close() { e.cancel() }

// Transcribe visits recognized utterances with millisecond offsets on the
// original timeline. A muted video returns extract.ErrNoAudio. Silence is OK.
func (e *Engine) Transcribe(ctx context.Context, path string, visit func(start, end int64, text string) error) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-e.life.Done():
		return e.life.Err()
	case e.slot <- struct{}{}:
	}
	defer func() { <-e.slot }()
	if err := e.life.Err(); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(e.life, cancel)
	defer stop()

	// Amortize model loading across decoder chunks without buffering whole files.
	var wav []byte
	var first, last int64
	flush := func(window []byte, end int64) error {
		if len(window) == 0 || bytes.Count(window[wavHeader:], []byte{0}) == len(window)-wavHeader {
			return ctx.Err()
		}
		binary.LittleEndian.PutUint32(window[4:], uint32(len(window)-8))
		binary.LittleEndian.PutUint32(window[40:], uint32(len(window)-wavHeader))
		out, err := e.recognize(ctx, window)
		if err != nil {
			return err
		}
		return segments(ctx, out, first, end, visit)
	}
	err := extract.MediaAudio(ctx, path, func(start, end int64, chunk []byte) error {
		if len(wav) == 0 {
			first = start
			wav = append(wav, chunk[:wavHeader]...)
		}
		wav = append(wav, chunk[wavHeader:]...)
		last = end
		if end-first > windowMS {
			cut := quietBoundary(wav[wavHeader:])
			n := wavHeader + cut*pcmPerMS
			if err := flush(wav[:n], first+cut); err != nil {
				return err
			}
			first += cut
			wav = append(wav[:wavHeader], wav[n:]...)
		}
		return nil
	})
	if err != nil {
		return err
	}
	return flush(wav, last)
}

// Look for a pause near the end of a window to avoid splitting words.
// Use the middle of the quietest 200 ms. Ties favour the latest pause.
func quietBoundary(pcm []byte) int64 {
	var cut, lowest int64
	for end := windowMS; end > windowMS-8000; end -= 200 {
		var energy int64
		for i := (end - 200) * pcmPerMS; i < end*pcmPerMS; i += 2 {
			sample := int64(int16(binary.LittleEndian.Uint16(pcm[i:])))
			energy += sample * sample
		}
		if cut == 0 || energy < lowest {
			lowest, cut = energy, int64(end-100)
			if energy == 0 {
				break
			}
		}
	}
	return cut
}

func (e *Engine) recognize(ctx context.Context, wav []byte) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Minute)
	defer cancel()
	// A non-"-" output basename enables timestamped stdout when stdin is
	// used. No file format is selected, so whisper-cli writes no files.
	// Greedy decoding (--beam-size 1 --best-of 1 --no-fallback) avoids 5x beam
	// expansion and 6x temperature retries on BGM/noise, cutting latency ~17x.
	threads := strconv.Itoa(min(max(runtime.GOMAXPROCS(0)/2, 3), 6))
	args := []string{"--file", "-", "--output-file", "transcript", "--no-prints",
		"--model", e.model, "--language", e.language, "--threads", threads,
		"--beam-size", "1", "--best-of", "1", "--no-fallback", "--suppress-nst"}
	if e.vad != "" {
		args = append(args, "--vad", "--vad-model", e.vad, "--vad-speech-pad-ms", "150")
	}
	if e.language == "auto" || e.language == "zh" {
		args = append(args, "--prompt", "以下是普通话的简体中文转录。")
	}
	for {
		if e.cpuOnly {
			args = append(args, "--no-gpu")
		}
		cmd := exec.CommandContext(ctx, e.cli, args...)
		cmd.Dir = filepath.Dir(e.cli)
		hideWindow(cmd)
		var diagnostics bytes.Buffer
		cmd.Stdin, cmd.Stderr = bytes.NewReader(wav), &diagnostics
		out, err := cmd.Output()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			// On Macs without Metal access whisper.cpp can abort during
			// GPU initialization. Retry that window once on CPU.
			var exit *exec.ExitError
			if runtime.GOOS == "darwin" && !e.cpuOnly && errors.As(err, &exit) && exit.ExitCode() == -1 {
				e.cpuOnly = true
				continue
			}
			return nil, fmt.Errorf(i18n.T("本地语音转写失败 %w"), err)
		}
		// The CLI may exit successfully after skipping an unreadable input.
		if bytes.Contains(diagnostics.Bytes(), []byte("error:")) {
			return nil, errors.New(i18n.T("本地语音转写失败，请检查模型、语言和运行库"))
		}
		return out, nil
	}
}

var timestamp = regexp.MustCompile(`^\[(\d{2}):(\d{2}):(\d{2})\.(\d{3}) --> (\d{2}):(\d{2}):(\d{2})\.(\d{3})\]\s*(.*)$`)

func millis(parts []string) int64 {
	var t int64
	for i, scale := range []int64{3600000, 60000, 1000, 1} {
		n, _ := strconv.ParseInt(parts[i], 10, 64)
		t += n * scale
	}
	return t
}

func segments(ctx context.Context, data []byte, first, last int64, visit func(int64, int64, string) error) error {
	for line := range strings.Lines(string(data)) {
		if err := ctx.Err(); err != nil {
			return err
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		m := timestamp.FindStringSubmatch(line)
		if m == nil {
			return errors.New(i18n.T("无法解析本地语音转写时间戳"))
		}
		start, end := first+millis(m[1:5]), min(last, first+millis(m[5:9]))
		text := strings.TrimSpace(m[9])
		if end > start && text != "" {
			if err := visit(start, end, text); err != nil {
				return err
			}
		}
	}
	return ctx.Err()
}

// BatchCue represents a recognized utterance mapped back to a specific input file.
type BatchCue struct {
	Start, End int64
	Text       string
}

// BatchResult holds the outcome for one file in TranscribeBatch.
type BatchResult struct {
	Cues []BatchCue
	Err  error
}

// TranscribeBatch packs multiple short audio files into shared <=120s PCM
// streams separated by 1.6s of silence so whisper-cli loads its 190 MB model
// and Metal shaders once per batch instead of once per file. Files longer than
// 75s or failing decode are automatically handled individually.
func (e *Engine) TranscribeBatch(ctx context.Context, paths []string) ([]BatchResult, error) {
	out := make([]BatchResult, len(paths))
	if len(paths) == 0 {
		return out, nil
	}
	const (
		maxPackFileMS = 75_000
		maxPackWinMS  = 115_000
		silenceGapMS  = 1600
	)
	type sliceSpan struct {
		idx        int
		offsetMS   int64
		durationMS int64
	}
	var packedPCM []byte
	var packedMS int64
	var spans []sliceSpan
	gapBytes := make([]byte, silenceGapMS*pcmPerMS)

	flushPack := func() error {
		if len(spans) == 0 {
			return nil
		}
		defer func() {
			packedPCM = packedPCM[:0]
			packedMS = 0
			spans = spans[:0]
		}()
		if bytes.Count(packedPCM, []byte{0}) == len(packedPCM) {
			return ctx.Err()
		}
		// Acquire the engine slot for this combined window.
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-e.life.Done():
			return e.life.Err()
		case e.slot <- struct{}{}:
		}
		wav := make([]byte, wavHeader+len(packedPCM))
		copy(wav, "RIFF")
		binary.LittleEndian.PutUint32(wav[4:], uint32(len(wav)-8))
		copy(wav[8:], "WAVEfmt ")
		binary.LittleEndian.PutUint32(wav[16:], 16)
		binary.LittleEndian.PutUint16(wav[20:], 1)
		binary.LittleEndian.PutUint16(wav[22:], 1)
		binary.LittleEndian.PutUint32(wav[24:], 16000)
		binary.LittleEndian.PutUint32(wav[28:], 32000)
		binary.LittleEndian.PutUint16(wav[32:], 2)
		binary.LittleEndian.PutUint16(wav[34:], 16)
		copy(wav[36:], "data")
		binary.LittleEndian.PutUint32(wav[40:], uint32(len(packedPCM)))
		copy(wav[44:], packedPCM)

		rawOut, recErr := e.recognize(ctx, wav)
		<-e.slot
		if recErr != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// Fall back individually so one problematic stream never loses siblings.
			for _, sp := range spans {
				var cues []BatchCue
				err := e.Transcribe(ctx, paths[sp.idx], func(s, end int64, txt string) error {
					cues = append(cues, BatchCue{Start: s, End: end, Text: txt})
					return nil
				})
				out[sp.idx] = BatchResult{Cues: cues, Err: err}
			}
			return nil
		}
		parseErr := segments(ctx, rawOut, 0, packedMS, func(s, end int64, txt string) error {
			mid := (s + end) / 2
			for _, sp := range spans {
				fileStart := sp.offsetMS
				fileEnd := sp.offsetMS + sp.durationMS
				if mid >= fileStart-300 && mid <= fileEnd+300 {
					localStart := max(0, s-fileStart)
					localEnd := min(sp.durationMS, end-fileStart)
					if localEnd <= localStart {
						localEnd = min(sp.durationMS, localStart+500)
					}
					if localEnd > localStart {
						out[sp.idx].Cues = append(out[sp.idx].Cues, BatchCue{
							Start: localStart,
							End:   localEnd,
							Text:  txt,
						})
					}
					break
				}
			}
			return nil
		})
		if parseErr != nil {
			// A malformed timestamp cannot be assigned to a single file.
			// Discard partial cues and leave the affected pack retryable.
			for _, sp := range spans {
				out[sp.idx] = BatchResult{Err: parseErr}
			}
		}
		return ctx.Err()
	}

	for i, path := range paths {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		var filePCM []byte
		var fileDur int64
		tooLong := false
		err := extract.MediaAudio(ctx, path, func(start, end int64, chunk []byte) error {
			if end > maxPackFileMS {
				tooLong = true
				return io.EOF
			}
			filePCM = append(filePCM, chunk[wavHeader:]...)
			fileDur = end
			return nil
		})
		if tooLong {
			if err := flushPack(); err != nil {
				return out, err
			}
			var cues []BatchCue
			tErr := e.Transcribe(ctx, path, func(s, end int64, txt string) error {
				cues = append(cues, BatchCue{Start: s, End: end, Text: txt})
				return nil
			})
			out[i] = BatchResult{Cues: cues, Err: tErr}
			continue
		}
		if err != nil {
			if errors.Is(err, extract.ErrNoAudio) {
				continue
			}
			out[i] = BatchResult{Err: err}
			continue
		}
		if len(filePCM) == 0 || fileDur <= 0 {
			continue
		}
		neededMS := fileDur
		if len(spans) > 0 {
			neededMS += silenceGapMS
		}
		if len(spans) > 0 && packedMS+neededMS > maxPackWinMS {
			if err := flushPack(); err != nil {
				return out, err
			}
		}
		if len(spans) > 0 {
			packedPCM = append(packedPCM, gapBytes...)
			packedMS += silenceGapMS
		}
		spans = append(spans, sliceSpan{idx: i, offsetMS: packedMS, durationMS: fileDur})
		packedPCM = append(packedPCM, filePCM...)
		packedMS += fileDur
	}
	if err := flushPack(); err != nil {
		return out, err
	}
	return out, ctx.Err()
}

// TranscribeFiles implements search.BatchTranscriber without coupling packages.
func (e *Engine) TranscribeFiles(ctx context.Context, paths []string, visit func(fileIndex int, start, end int64, text string) error) ([]error, error) {
	results, err := e.TranscribeBatch(ctx, paths)
	if err != nil {
		return nil, err
	}
	errs := make([]error, len(results))
	for i, res := range results {
		if res.Err != nil {
			errs[i] = res.Err
			continue
		}
		for _, cue := range res.Cues {
			if vErr := visit(i, cue.Start, cue.End, cue.Text); vErr != nil {
				return nil, vErr
			}
		}
	}
	return errs, nil
}

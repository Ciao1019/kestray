package speech

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/audio"
)

func TestQuietBoundary(t *testing.T) {
	pcm := bytes.Repeat([]byte{1, 0}, windowMS*pcmPerMS/2)
	clear(pcm[115000*pcmPerMS : 115200*pcmPerMS])
	if got := quietBoundary(pcm); got != 115100 {
		t.Fatalf("split inside speech at %d ms", got)
	}
	clear(pcm)
	if got := quietBoundary(pcm); got != 119900 {
		t.Fatalf("expected latest pause, got %d ms", got)
	}
}

func TestSegmentsOffsetClampAndSkipEmpty(t *testing.T) {
	input := "\r\n[00:00:00.200 --> 00:00:02.040]   中文识别\r\n" +
		"[00:00:02.040 --> 00:00:03.000]    \r\n" +
		"[00:01:59.000 --> 00:02:00.150]   search\n" +
		"[00:02:01.000 --> 00:02:02.000]   past end\n"
	type line struct {
		start, end int64
		text       string
	}
	var got []line
	err := segments(t.Context(), []byte(input), 120000, 240000, func(start, end int64, text string) error {
		got = append(got, line{start, end, text})
		return nil
	})
	if err != nil || len(got) != 2 || got[0] != (line{120200, 122040, "中文识别"}) || got[1] != (line{239000, 240000, "search"}) {
		t.Fatalf("segments = %v, %v", got, err)
	}
}

func TestSegmentErrors(t *testing.T) {
	input := []byte("[00:00:00.000 --> 00:00:01.500] a\n[00:00:01.500 --> 00:00:03.000] b")
	stop := errors.New("stop")
	count := 0
	visit := func(int64, int64, string) error { count++; return stop }
	if err := segments(t.Context(), input, 0, 3000, visit); !errors.Is(err, stop) || count != 1 {
		t.Fatalf("stop returned %v after %d visits", err, count)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := segments(ctx, input, 0, 3000, visit); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := segments(t.Context(), []byte("no timestamps"), 0, 3000, visit); err == nil {
		t.Fatal("malformed output lost silently")
	}
	if err := segments(t.Context(), nil, 0, 3000, visit); err != nil {
		t.Fatal(err)
	}
}

func TestOpenAndCancel(t *testing.T) {
	root := t.TempDir()
	models := filepath.Join(root, "models")
	if err := os.Mkdir(models, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{modelName, vadName} {
		if err := os.WriteFile(filepath.Join(models, name), []byte("test"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("KESTRAY_WHISPER_MODEL", "")
	t.Setenv("KESTRAY_WHISPER_CLI", "./whisper-cli")
	t.Setenv("KESTRAY_WHISPER_LANGUAGE", "")
	if _, err := Open(t.Context(), root, models); err == nil {
		t.Fatal("accepted a relative executable")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("KESTRAY_WHISPER_CLI", self)
	e, err := Open(t.Context(), filepath.Join(root, "test.app", "Contents", "Resources"), "")
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if e.language != "auto" || e.model != filepath.Join(models, modelName) || e.vad != filepath.Join(models, vadName) {
		t.Fatal("failed to discover local speech assets")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := e.Transcribe(ctx, "", nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	e.Close()
	if err := e.Transcribe(t.Context(), "", nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	t.Setenv("KESTRAY_WHISPER_MODEL", "./missing.bin")
	if _, err := Open(t.Context(), root, models); err == nil {
		t.Fatal("ignored an invalid explicit model")
	}
}

func TestCloseStopsActiveTranscription(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX shell as a stand-in for the decoder")
	}
	dir := t.TempDir()
	cli := filepath.Join(dir, "whisper-cli")
	if err := os.WriteFile(cli, []byte("#!/bin/sh\ncat >/dev/null\ntouch ready\nexec sleep 30\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KESTRAY_WHISPER_CLI", cli)
	t.Setenv("KESTRAY_WHISPER_MODEL", cli)
	e, err := Open(t.Context(), dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	path := filepath.Join(dir, "sample.wav")
	out, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	pcm := make([]float32, 16000)
	pcm[8000] = 0.5
	if err := audio.NewSound(16000, 1, pcm).WriteWAV(out); err != nil {
		out.Close()
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- e.Transcribe(t.Context(), path, nil)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(dir, "ready")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("decoder did not start")
		}
		select {
		case err := <-done:
			t.Fatalf("transcription returned early: %v", err)
		case <-time.After(10 * time.Millisecond):
		}
	}
	e.Close()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Close returned %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("decoder still running after Close")
	}
}

// Opt in with KESTRAY_SPEECH_SAMPLE and KESTRAY_SPEECH_EXPECT. Leave the
// latter empty to check a non-speech sample for hallucinated transcripts.
func TestLocalInference(t *testing.T) {
	path := os.Getenv("KESTRAY_SPEECH_SAMPLE")
	if path == "" {
		t.Skip("no local sample requested")
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	e, err := Open(t.Context(), filepath.Join(root, "resources", runtime.GOOS+"-"+runtime.GOARCH), filepath.Join(root, ".cache", "models"))
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	var text strings.Builder
	err = e.Transcribe(t.Context(), path, func(start, end int64, part string) error {
		if start < 0 || end <= start {
			t.Fatalf("invalid range %d-%d", start, end)
		}
		t.Logf("speech %d-%d ms", start, end)
		text.WriteString(part)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	expect := os.Getenv("KESTRAY_SPEECH_EXPECT")
	if (expect == "" && text.Len() != 0) || !strings.Contains(text.String(), expect) {
		t.Fatal("unexpected transcript")
	}
}

func TestTranscribeBatchTimelineMapping(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX shell stub")
	}
	dir := t.TempDir()
	callsFile := filepath.Join(dir, "calls")
	cli := filepath.Join(dir, "whisper-cli")
	// File 0: 0..2000ms, gap 1600ms -> File 1: 3600..5600ms, gap 1600ms -> File 2: 7200..9200ms.
	script := "#!/bin/sh\ncat >/dev/null\necho x >> '" + callsFile + "'\n" +
		"echo '[00:00:00.200 --> 00:00:01.800] 第一条语音'\n" +
		"echo '[00:00:03.900 --> 00:00:05.400] 第二条语音'\n" +
		"echo '[00:00:07.500 --> 00:00:09.000] 第三条语音'\n"
	if err := os.WriteFile(cli, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KESTRAY_WHISPER_CLI", cli)
	t.Setenv("KESTRAY_WHISPER_MODEL", cli)
	e, err := Open(t.Context(), dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()

	var paths []string
	for i := range 3 {
		p := filepath.Join(dir, filepath.Base(t.Name())+string(rune('0'+i))+".wav")
		f, err := os.Create(p)
		if err != nil {
			t.Fatal(err)
		}
		pcm := make([]float32, 16000*2)
		pcm[1000] = 0.4
		if err := audio.NewSound(16000, 1, pcm).WriteWAV(f); err != nil {
			f.Close()
			t.Fatal(err)
		}
		f.Close()
		paths = append(paths, p)
	}

	results, err := e.TranscribeBatch(t.Context(), paths)
	if err != nil || len(results) != 3 {
		t.Fatalf("TranscribeBatch failed: %v, len=%d", err, len(results))
	}
	callsRaw, err := os.ReadFile(callsFile)
	if err != nil || len(bytes.Split(bytes.TrimSpace(callsRaw), []byte("\n"))) != 1 {
		t.Fatalf("expected 3 short files packed into 1 whisper-cli call, got %q (%v)", callsRaw, err)
	}
	wants := []struct {
		start, end int64
		text       string
	}{
		{200, 1800, "第一条语音"},
		{300, 1800, "第二条语音"},
		{300, 1800, "第三条语音"},
	}
	for i, w := range wants {
		if results[i].Err != nil || len(results[i].Cues) != 1 {
			t.Fatalf("file %d result: %+v", i, results[i])
		}
		c := results[i].Cues[0]
		if c.Start != w.start || c.End != w.end || c.Text != w.text {
			t.Fatalf("file %d cue=%+v, want %+v", i, c, w)
		}
	}

	// A valid cue followed by malformed output must not commit a partial
	// transcript for the first file or mark its siblings as silence.
	bad := "#!/bin/sh\ncat >/dev/null\necho '[00:00:00.200 --> 00:00:01.800] partial'\necho 'invalid timestamp'\n"
	if err := os.WriteFile(cli, []byte(bad), 0700); err != nil {
		t.Fatal(err)
	}
	results, err = e.TranscribeBatch(t.Context(), paths)
	if err != nil || len(results) != len(paths) {
		t.Fatal(results, err)
	}
	for i, result := range results {
		if result.Err == nil || len(result.Cues) != 0 {
			t.Fatalf("invalid pack accepted at %d: %+v", i, result)
		}
	}
}

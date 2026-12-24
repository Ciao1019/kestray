package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"kestray/internal/embedding"
	"kestray/internal/extract"
	"kestray/internal/search"
)

// TestLocalVideo runs the real media pipeline, including search as you type.
// Only the generated fixture and a decoy document enter the temporary index.
// FFmpeg creates the sample. The app decodes it using the built-in readers.
func TestLocalVideo(t *testing.T) {
	bundle, ffmpeg := os.Getenv("KESTRAY_TEST_BUNDLE"), os.Getenv("KESTRAY_TEST_FFMPEG")
	if bundle == "" || ffmpeg == "" {
		t.Skip("set KESTRAY_TEST_BUNDLE and KESTRAY_TEST_FFMPEG for local video search")
	}
	bundle, err := filepath.Abs(bundle)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("KESTRAY_FFMPEG", "disabled")
	resources := filepath.Join(bundle, "Contents", "Resources")
	models := modelDir(resources, t.TempDir())
	if !embedding.Installed(models) {
		t.Fatal("missing local weights", models)
	}
	dir, src := t.TempDir(), t.TempDir()
	run := func(tool string, args ...string) {
		t.Helper()
		if out, err := exec.CommandContext(t.Context(), tool, args...).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v, %s", tool, err, out)
		}
	}
	run("swift", "testdata/samples.swift", src)
	voice := filepath.Join(src, "voice.aiff")
	run("say", "-v", "Tingting", "-o", voice, "今天下午三点召开产品会议，讨论视频搜索和语音识别的进度。")
	video := filepath.Join(dir, "演示录像.mp4")
	// Three four-second scenes. Spoken words start two seconds in and
	// are absent from the on-screen text and video filename.
	args := []string{"-nostdin", "-loglevel", "error"}
	for _, image := range []string{"alpha.png", "vision.png", "beta.png"} {
		args = append(args, "-loop", "1", "-framerate", "5", "-t", "4", "-i", filepath.Join(src, image))
	}
	const scale = "scale=800:800:force_original_aspect_ratio=decrease,pad=800:800:(ow-iw)/2:(oh-ih)/2:white,setsar=1"
	args = append(args, "-i", voice, "-filter_complex",
		"[0:v]"+scale+"[a];[1:v]"+scale+"[b];[2:v]"+scale+"[c];[a][b][c]concat=n=3:v=1:a=0[v];[3:a]adelay=2000:all=1,apad=whole_dur=12[voice]",
		"-map", "[v]", "-map", "[voice]", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-ar", "44100", "-t", "12", video)
	run(ffmpeg, args...)
	if err := os.WriteFile(filepath.Join(dir, "产品会议.txt"), []byte("全文搜索"), 0600); err != nil {
		t.Fatal(err)
	}

	idx, err := search.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer idx.Close()
	if err := idx.SetScope(t.Context(), search.Scope{"": true}.WithFolders([]string{dir})); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	a := newClient(ctx, idx, resources, models, func() ([]string, error) { return []string{dir}, nil })
	a.folders = []string{dir}
	defer func() {
		cancel()
		a.workers.Wait()
		if server := a.server.Peek(); server != nil {
			server.Close()
		}
	}()
	a.browsingRecent.Set(true)
	tt := ui.NewTester(a.popupView, 760, 520)
	tt.SetReduceMotion(true)
	settle(a, tt)
	totals := a.totals.Peek()
	if a.server.Peek() == nil || a.failed.Peek() != 0 || a.notice.Peek() != "" || a.mediaNotice.Peek() != "" ||
		totals.Videos != 1 || totals.PendingSpeech != 0 || totals.PendingScreen != 0 || totals.Encoded != 2 || totals.Refining != 0 {
		t.Fatalf("index incomplete: %+v, %s, %s, %v", totals, a.notice.Peek(), a.mediaNotice.Peek(), tt.Texts())
	}
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if err := tt.Click("视频"); err != nil {
		t.Fatal(err)
	}
	settle(a, tt)
	if hits := a.hits.Peek(); a.kind.Peek() != extract.Video || len(hits) != 1 || hits[0].Path != video {
		t.Fatalf("video filter failed: %v", tt.Texts())
	}
	for _, tc := range []struct {
		query, source    string
		earliest, latest int64
	}{
		{"全文搜索", "frame_ocr", 4000, 5000},
		{"蓝色正方形", "frame", 8000, 9000},
	} {
		tt.Key(ui.Cmd, ui.KeyK)
		tt.Key(0, ui.KeyEscape)
		tt.Type(tc.query)
		if tc.source != "frame" {
			// The exact result must already be published before the UI's
			// deferred model lookup fires.
			a.workers.Wait()
			tt.Advance(time.Millisecond)
			if hits := a.hits.Peek(); len(hits) == 0 || hits[0].Source != tc.source || !strings.Contains(hits[0].Body, tc.query) {
				t.Errorf("%q missing instant result: %+v", tc.query, hits)
			}
		}
		settle(a, tt)
		hits := a.hits.Peek()
		if len(hits) == 0 || a.notice.Peek() != "" {
			t.Errorf("no result for %q: %v", tc.query, tt.Texts())
			continue
		}
		for _, h := range hits {
			if h.Path != video || h.Kind != extract.Video {
				t.Errorf("video filter leaked a result: %+v", h)
			}
		}
		h := hits[0]
		t.Logf("%q -> %s, %d–%d ms, cosine %.3f", tc.query, h.Source, h.Start, h.End, h.Score)
		if h.Source != tc.source || h.Semantic != (tc.source == "frame") || h.Start < tc.earliest || h.Start > tc.latest || h.End <= h.Start || h.End > 12100 {
			t.Errorf("unexpected match for %q: %+v", tc.query, h)
		}
		capture(t, tt, "video-search-"+tc.source)
	}
}

package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/audio"
	"github.com/egoist/mygo/ui"

	"kestray/internal/extract"
	"kestray/internal/search"
)

func mediaResults(t *testing.T, path string) (*client, *ui.Tester) {
	t.Helper()
	a := newClient(t.Context(), nil, "", t.TempDir(), nil)
	a.drives.Set([]search.Drive{{Path: "/", Files: 2}})
	a.query.Set("项目")
	h := search.Hit{ID: 1, Kind: extract.Video, Path: path, Source: "frame_ocr", Start: 2000, End: 4000, Body: "春季项目进度安排，讨论视频搜索和语音识别的进度。", Semantic: true}
	if f, err := os.Stat(path); err == nil {
		h.Size, h.Modified = f.Size(), f.ModTime().UnixNano()
	}
	a.setHits([]search.Hit{h, {ID: 2, Path: filepath.Join(filepath.Dir(path), "讨论录音.wav"), Kind: extract.Audio, Source: "transcript", Body: "我们先看一下项目的时间表。", Start: 10000, End: 14000}})
	tt := ui.NewTester(a.popupView, 760, 520)
	t.Cleanup(func() { tt.Close(); a.workers.Wait() })
	return a, tt
}

func findHitByKind(hits []search.Hit, kind string) (int, search.Hit) {
	for i, h := range hits {
		if h.Kind == kind {
			return i, h
		}
	}
	return -1, search.Hit{}
}

func TestMediaSelection(t *testing.T) {
	a, tt := mediaResults(t, filepath.Join(t.TempDir(), "项目评审.mp4"))
	if !tt.HasText("语义匹配") || !tt.HasText("画面文字 · 00:02 – 00:04 · 春季项目进度安排，讨论视频搜索和语音识别的进度。") {
		t.Fatal(tt.Texts())
	}
	hits := append([]search.Hit(nil), a.hits.Peek()...)
	vidIdx, _ := findHitByKind(hits, extract.Video)
	if vidIdx < 0 {
		t.Fatal("missing video hit")
	}
	hits[vidIdx].Semantic = false
	a.setHits(hits)
	tt.Frame()
	if tt.HasText("语义匹配") {
		t.Fatalf("stale semantic marker under same ID: %q", tt.Texts())
	}
	// Audio (non-semantic) is first and already selected; open its in-place Peek Card via Cmd+Y.
	tt.Key(ui.Cmd, ui.KeyY)
	settle(a, tt)
	if !tt.HasText("语音文字 · 00:10 – 00:14") || !tt.HasText("播放命中片段") || tt.HasText("暂无预览") {
		t.Fatal(tt.Texts())
	}
	tt.Resize(540, 410)
	if err := tt.Click("播放命中片段"); err != nil {
		t.Fatal(err)
	}
	settle(a, tt)
	if !tt.HasText("文件已更改") || tt.HasText("关闭播放") {
		t.Fatal(tt.Texts())
	}
	// Exit Peek back to list, move down to video hit, and enter Peek Card to verify poster & playback button.
	tt.Key(0, ui.KeyEscape)
	tt.Key(0, ui.KeyDown)
	tt.Key(ui.Cmd, ui.KeyY)
	settle(a, tt)
	if !tt.HasText("暂无预览") || !tt.HasText("播放命中片段") {
		t.Fatal(tt.Texts())
	}
	tt.Resize(720, 540)
	tt.Frame()
	capture(t, tt, "video-short")
	if err := tt.Click("播放命中片段"); err != nil {
		t.Fatal(err)
	}
	settle(a, tt)
	if u := tt.Untracked(); len(u) != 0 {
		t.Fatal(u)
	}
}

func TestTranscriptPlayback(t *testing.T) {
	dir := t.TempDir()
	a, tt := mediaResults(t, filepath.Join(dir, "项目评审.mp4"))
	var wav bytes.Buffer
	if err := audio.NewSound(16000, 1, make([]float32, 16000*15)).WriteWAV(&wav); err != nil {
		t.Fatal(err)
	}
	_, h := findHitByKind(a.hits.Peek(), extract.Audio)
	if h.ID == 0 {
		t.Fatal("missing audio hit")
	}
	if err := os.WriteFile(h.Path, wav.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Stat(h.Path)
	if err != nil {
		t.Fatal(err)
	}
	h.Size, h.Modified = f.Size(), f.ModTime().UnixNano()
	a.setHits([]search.Hit{h})
	a.openPeek(h)
	tt.Frame()
	tt.Frame()
	if err := tt.Click("播放命中片段"); err != nil {
		t.Fatal(err)
	}
	a.workers.Wait()
	tt.Advance(100 * time.Millisecond)
	if !tt.HasExactText("00:10") || !tt.HasExactText("暂停") {
		t.Fatalf("transcript playback did not start at ten seconds: %v", tt.Texts())
	}
	if err := tt.Click("暂停"); err != nil {
		t.Fatal(err)
	}
	capture(t, tt, "audio-transcript")
	a.setHits(nil)
	tt.Frame()
	if tt.HasText("关闭播放") {
		t.Fatal("stale playback controls after selection cleared")
	}
}

type fakeClip struct {
	playing, closed bool
	at              time.Duration
}

func (p *fakeClip) Play()                   { p.playing = true }
func (p *fakeClip) Pause()                  { p.playing = false }
func (p *fakeClip) Playing() bool           { return p.playing }
func (p *fakeClip) Position() time.Duration { return p.at }
func (p *fakeClip) Seek(d time.Duration)    { p.at = d }
func (p *fakeClip) Err() error              { return nil }
func (p *fakeClip) Close()                  { p.closed = true; p.playing = false }

func TestClipControls(t *testing.T) {
	p := &fakeClip{playing: true, at: 11 * time.Second}
	a := newClient(t.Context(), nil, "", t.TempDir(), nil)
	visible := ui.NewSignal(true)
	tt := ui.NewTester(func() {
		ui.Show(visible, func() {
			a.playback(search.Hit{Start: 10000, End: 12000}, p, func() { visible.Set(false) })
		})
	}, 260, 54)
	defer tt.Close()
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err, tt.Texts())
		}
	}
	tt.Advance(100 * time.Millisecond)
	click("暂停")
	tt.Advance(4 * time.Second)
	if p.playing || !tt.HasText("00:11") {
		t.Fatal(p, tt.Texts())
	}
	click("继续播放")
	if !p.playing || p.at != 11*time.Second {
		t.Fatal(p)
	}
	p.at = 12 * time.Second
	tt.Advance(100 * time.Millisecond)
	if p.playing {
		t.Fatal("did not stop at end of segment")
	}
	click("重新播放")
	if !p.playing || p.at != 10*time.Second {
		t.Fatal(p)
	}
	p.at = 11 * time.Second
	click("从头重播")
	if !p.playing || p.at != 10*time.Second {
		t.Fatal(p)
	}
	click("关闭播放")
	if p.playing || !p.closed {
		t.Fatal(p)
	}
}

// Exercise the real system video decoder and player with a silent fixture.
func TestVideoPlayerUI(t *testing.T) {
	ff := os.Getenv("KESTRAY_TEST_FFMPEG")
	if ff == "" {
		t.Skip("KESTRAY_TEST_FFMPEG not set")
	}
	path := filepath.Join(t.TempDir(), "项目评审.mp4")
	if b, err := exec.CommandContext(t.Context(), ff, "-nostdin", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc2=size=320x180:rate=10:duration=5", "-c:v", "libx264", "-an", path).CombinedOutput(); err != nil {
		t.Fatalf("%s: %v", b, err)
	}
	a, tt := mediaResults(t, path)
	_, vid := findHitByKind(a.hits.Peek(), extract.Video)
	a.openPeek(vid)
	settle(a, tt)
	for _, compact := range []bool{false, true} {
		name := "video"
		if compact {
			name += "-small"
			tt.Resize(540, 410)
			tt.SetDark(true)
			settle(a, tt)
		}
		if _, ok := tt.Find("视频预览"); !ok || tt.HasText("关闭播放") {
			t.Fatal(tt.Texts())
		}
		capture(t, tt, name)
		if err := tt.Click("播放命中片段"); err != nil {
			t.Fatal(err)
		}
		a.workers.Wait()
		tt.Frame()
		if !tt.HasText("暂停") || !tt.HasExactText("00:02") {
			t.Fatalf("failed to start at hit: %q", tt.Texts())
		}
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			if _, still := tt.Find("视频预览"); !still {
				break
			}
			time.Sleep(15 * time.Millisecond)
			tt.Frame()
		}
		tt.Advance(100 * time.Millisecond)
		if _, still := tt.Find("视频预览"); still || !tt.HasExactText("00:02") {
			t.Fatalf("player did not reach the indexed scene: %q", tt.Texts())
		}
		if err := tt.Click("暂停"); err != nil {
			t.Fatal(err)
		}
		hits := append([]search.Hit(nil), a.hits.Peek()...)
		if vi, _ := findHitByKind(hits, extract.Video); vi >= 0 {
			hits[vi].Semantic = !hits[vi].Semantic
		}
		a.setHits(hits)
		tt.Frame()
		if !tt.HasText("继续播放") {
			t.Fatal("rerank reset player", tt.Texts())
		}
		capture(t, tt, name+"-paused")
		if err := tt.Click("从头重播"); err != nil {
			t.Fatal(err)
		}
		if err := tt.Click("关闭播放"); err != nil {
			t.Fatal(err)
		}
		if !tt.HasText("播放命中片段") {
			t.Fatal(tt.Texts())
		}
	}
	if u := tt.Untracked(); len(u) != 0 {
		t.Fatal(u)
	}
}

package search

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/audio"
	"kestray/internal/embedding"
	"kestray/internal/extract"
)

type testSpeech func(context.Context, string, func(int64, int64, string) error) error

func (fn testSpeech) Transcribe(ctx context.Context, path string, visit func(int64, int64, string) error) error {
	return fn(ctx, path, visit)
}

func TestTimedTextAndAudioOrder(t *testing.T) {
	for _, order := range []string{"transcribe-first", "encode-first"} {
		t.Run(order, func(t *testing.T) {
			x, root := tempIndex(t)
			ctx := t.Context()
			var wav bytes.Buffer
			check(t, audio.NewSound(16000, 1, make([]float32, 16000*3)).WriteWAV(&wav))
			check(t, os.WriteFile(filepath.Join(root, "track.wav"), wav.Bytes(), 0600))
			p, err := x.ScanNames(ctx, nil)
			check(t, err)
			if p.Media != 1 {
				t.Fatal(p)
			}
			model := new(fakeModel)
			if order == "encode-first" {
				_, err = x.Encode(ctx, model, nil)
				check(t, err)
			}
			fn := testSpeech(func(ctx context.Context, path string, visit func(int64, int64, string) error) error {
				if err := visit(300, 900, "  项目  安排 "); err != nil {
					return err
				}
				return visit(1700, 2200, "项目预算")
			})
			p, err = x.IndexMedia(ctx, fn, nil)
			check(t, err)
			if p.Updated != 1 || p.Failed != 0 {
				t.Fatal(p)
			}
			hits := matches(t, x, "项目", extract.Audio, 2)
			if hits[0].Source != "transcript" || hits[0].Start != 300 || hits[1].End != 2200 {
				t.Fatal(hits)
			}
			_, err = x.Encode(ctx, model, nil)
			check(t, err)
			related, err := x.Related(ctx, model, "计划", extract.Audio, nil)
			check(t, err)
			if len(related) != 2 || !related[0].Semantic || related[0].Source != "transcript" {
				t.Fatal(related)
			}
			_, err = x.ScanNames(ctx, nil)
			check(t, err)
			p, err = x.IndexMedia(ctx, fn, nil)
			check(t, err)
			_, err = x.Encode(ctx, model, nil)
			check(t, err)
			totals, err := x.Totals(ctx)
			check(t, err)
			if p.Processed != 0 || model.calls != 3 || totals.Refining != 0 || totals.Encoded != 1 || totals.PendingSpeech != 0 || totals.Audio != 1 || totals.Spoken != 1 {
				t.Fatal(p, totals, model.calls)
			}
			check(t, x.SetScope(ctx, Scope{"": false}))
			matches(t, x, "项目", "", 0)
			matches(t, x, "track.wav", "", 1)
			totals, err = x.Totals(ctx)
			check(t, err)
			if totals != (Totals{Entries: 1}) {
				t.Fatal(totals)
			}
		})
	}
}

func TestMediaResumesAndIsolatesFailures(t *testing.T) {
	x, root := tempIndex(t)
	ctx := t.Context()
	for _, name := range []string{"a.mp4", "b.m4a", "c.flac", "d.mp3", "silent.mov"} {
		check(t, os.WriteFile(filepath.Join(root, name), nil, 0600))
	}
	check(t, x.SetOCREnabled(ctx, false))
	check(t, x.SetSpeechEnabled(ctx, false))
	_, err := x.ScanNames(ctx, nil)
	check(t, err)
	totals, err := x.Totals(ctx)
	check(t, err)
	// Videos only enter PendingScreen (2); only audio files enter PendingSpeech (3).
	if totals.Videos != 2 || totals.Audio != 3 || totals.PendingSpeech != 3 || totals.PendingScreen != 2 {
		t.Fatal(totals)
	}
	attempts := 0
	fn := testSpeech(func(ctx context.Context, path string, visit func(int64, int64, string) error) error {
		attempts++
		if filepath.Ext(path) == ".mp4" || filepath.Ext(path) == ".mov" {
			t.Fatalf("video audio track should never be transcribed: %s", path)
		}
		if filepath.Base(path) == "d.mp3" {
			// Silence / pure instrumental returns no words without error.
			return nil
		}
		if err := visit(2300, 5400, "音频语音检索"); err != nil {
			return err
		}
		if filepath.Base(path) == "c.flac" && attempts <= 2 {
			return errors.New("failed after partial result")
		}
		return nil
	})
	p, err := x.IndexMedia(ctx, fn, nil)
	check(t, err)
	if p.Processed != 0 || attempts != 0 {
		t.Fatal(p)
	}
	check(t, x.SetSpeechEnabled(ctx, true))
	p, err = x.IndexMedia(ctx, fn, nil)
	check(t, err)
	if p.Failed != 1 || p.Updated != 2 || attempts != 3 {
		t.Fatal(p, attempts)
	}
	matches(t, x, "音频语音检索", "video", 0)
	matches(t, x, "音频语音检索", "audio", 1)
	pending, err := x.PendingSpeech(ctx)
	check(t, err)
	if pending {
		t.Fatal("retry loop")
	}
	check(t, x.Close())
	y, err := Open(x.private)
	check(t, err)
	defer y.Close()
	check(t, y.SetRoots(ctx, []string{t.TempDir()}))
	p, err = y.IndexMedia(ctx, fn, nil)
	check(t, err)
	if p.Processed != 0 {
		t.Fatal("processed offline media", p)
	}
	check(t, y.SetRoots(ctx, []string{root}))
	cancelCtx, stop := context.WithCancel(ctx)
	defer stop()
	_, err = y.IndexMedia(cancelCtx, testSpeech(func(ctx context.Context, path string, visit func(int64, int64, string) error) error {
		check(t, visit(0, 100, "不能保存"))
		stop()
		return nil
	}), nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	matches(t, y, "不能保存", "", 0)
	p, err = y.IndexMedia(ctx, fn, nil)
	check(t, err)
	if p.Updated != 1 || attempts != 4 {
		t.Fatal(p, attempts)
	}
	hits := matches(t, y, "音频语音检索", "audio", 2)
	h := hits[0]
	if h.Start != 2300 || h.End != 5400 {
		t.Fatal(h)
	}
	var videoID int64
	check(t, y.db.QueryRow("SELECT id FROM files WHERE path=?", filepath.Join(root, "a.mp4")).Scan(&videoID))
	check(t, y.saveTrack(ctx, videoID, screenTrack, []timedText{{6000, 8000, "画面文字", "frame_ocr"}}))
	matches(t, y, "画面文字", "video", 1)
	totals, err = y.Totals(ctx)
	check(t, err)
	if totals.PendingScreen != 1 || totals.PendingSpeech != 0 || totals.Spoken != 2 {
		t.Fatal(totals)
	}
	var flacID int64
	check(t, y.db.QueryRow("SELECT file FROM parts WHERE id=?", h.ID).Scan(&flacID))
	check(t, os.WriteFile(h.Path, []byte("replacement"), 0600))
	p, err = y.SyncDirectory(ctx, root, root)
	check(t, err)
	if p.Media != 1 {
		t.Fatal(p)
	}
	check(t, y.saveTrack(ctx, flacID, speechTrack, []timedText{{0, 1, "旧转写", "transcript"}}))
	matches(t, y, "旧转写", "", 0)
	totals, err = y.Totals(ctx)
	check(t, err)
	if totals.PendingScreen != 1 || totals.PendingSpeech != 1 || totals.Videos != 2 || totals.Audio != 3 || totals.Spoken != 1 {
		t.Fatal(totals)
	}
	check(t, y.SetScope(ctx, Scope{"": false}))
	totals, err = y.Totals(ctx)
	check(t, err)
	if totals != (Totals{Entries: 5}) {
		t.Fatal(totals)
	}
}

func TestVoiceAndClipOverlap(t *testing.T) {
	speech := Hit{ID: 1, Path: "track.wav", Source: "transcript", Start: 9900, End: 15500}
	clip := Hit{ID: 2, Path: speech.Path, Source: "clip", Start: 10000, End: 20000, Semantic: true}
	other := Hit{ID: 3, Path: speech.Path, Source: "transcript", Start: 15500, End: 18000, Semantic: true}
	if got := MergeRelated([]Hit{speech}, []Hit{clip, other}); len(got) != 2 || got[0].ID != 1 || got[1].ID != 3 {
		t.Fatal(got)
	}
}

func TestHintWhileDiscoveringAnotherDirectory(t *testing.T) {
	x, root := tempIndex(t)
	ctx := t.Context()
	child := filepath.Join(root, "newdir")
	check(t, os.Mkdir(child, 0700))
	check(t, os.WriteFile(filepath.Join(child, "child.md"), []byte("已有内容"), 0600))
	hints := make(chan DirectoryChange, 2)
	var staged, seen bool
	p, err := x.ScanNamesLive(ctx, hints, func(p Progress) {
		if !staged {
			staged = true
			check(t, os.WriteFile(filepath.Join(root, "live.md"), []byte("新文件"), 0600))
			hints <- DirectoryChange{Root: root, Path: root}
			hints <- DirectoryChange{Root: root, Path: child}
			return
		}
		if p.Updated == 2 {
			matches(t, x, "live.md", "", 1)
			matches(t, x, "child.md", "", 0)
			seen = true
		}
	})
	check(t, err)
	if !seen || p.Updated != 3 || p.Failed > 0 {
		t.Fatal(p)
	}
	matches(t, x, "child.md", "", 1)
}

func TestMediaPriorityUpgrade(t *testing.T) {
	dir, root := t.TempDir(), t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(dir, "index.sqlite"))
	check(t, err)
	db.SetMaxOpenConns(1)
	for _, migration := range []string{schema, diskSchema, progressSchema, semanticSchema, refinementSchema, mediaSchema, scopeSchema} {
		_, err = db.Exec(migration)
		check(t, err)
	}
	_, err = db.Exec("INSERT INTO folders(path,online) VALUES(?,1)", root)
	check(t, err)
	for _, kind := range []string{"doc", "audio", "video"} {
		_, err = db.Exec("INSERT INTO files(root,path,kind,bytes,modified,problem,model,state,semantic) VALUES(?,?,?,0,0,'',?,2,1)", root, filepath.Join(root, kind), kind, embedding.ModelID)
		check(t, err)
	}
	_, err = db.Exec(`INSERT INTO vector_backfill SELECT id,root FROM files;
 INSERT INTO parts(file,source,start,end,body,folded) VALUES
  (2,'transcript',0,1000,'audio-hello','audio-hello'),
  (3,'transcript',0,1000,'video-speech','video-speech');`)
	check(t, err)
	check(t, db.Close())
	x, err := Open(dir)
	check(t, err)
	defer x.Close()
	todo, err := x.pendingVectors(t.Context(), 0, true)
	check(t, err)
	totals, err := x.Totals(t.Context())
	check(t, err)
	// Upgrading strips legacy video speech tracks while keeping audio speech tracks.
	if len(todo) != 3 || totals.Spoken != 1 || totals.Refining != 3 || totals.PendingSpeech != 1 || totals.PendingScreen != 1 {
		t.Fatal(todo, totals)
	}
	matches(t, x, "audio-hello", extract.Audio, 1)
	matches(t, x, "video-speech", extract.Video, 0)
	check(t, x.SetScope(t.Context(), Scope{"": false}))
	totals, err = x.Totals(t.Context())
	check(t, err)
	if totals != (Totals{Entries: 3}) {
		t.Fatal(totals)
	}
}

func TestVideoSidecarSubtitlesAndWholeMachineAudio(t *testing.T) {
	x, root := tempIndex(t)
	ctx := t.Context()
	docsDir := filepath.Join(root, "Documents")
	musicOutside := filepath.Join(root, "周杰伦")
	excludedDir := filepath.Join(docsDir, "Excluded")
	for _, d := range []string{docsDir, musicOutside, excludedDir} {
		check(t, os.MkdirAll(d, 0700))
	}

	// Video + sidecar SRT inside checked Documents folder.
	videoPath := filepath.Join(docsDir, "course.mp4")
	srtPath := filepath.Join(docsDir, "course.zh.srt")
	check(t, os.WriteFile(videoPath, []byte("stub"), 0600))
	check(t, os.WriteFile(srtPath, []byte("1\n00:00:12,000 --> 00:00:16,500\n<i>欢迎来到分布式架构课程</i>\n\n"), 0600))

	// Audio files outside Documents (should STILL be transcribed!), plus doc/video outside (should NOT).
	flacOutside := filepath.Join(musicOutside, "龙拳.flac")
	mp3Outside := filepath.Join(musicOutside, "录音.mp3")
	docOutside := filepath.Join(musicOutside, "歌词本.md")
	videoOutside := filepath.Join(musicOutside, "mv.mp4")
	check(t, os.WriteFile(flacOutside, []byte("stub"), 0600))
	check(t, os.WriteFile(mp3Outside, []byte("stub"), 0600))
	check(t, os.WriteFile(docOutside, []byte("不应提取未勾选目录文档正文"), 0600))
	check(t, os.WriteFile(videoOutside, []byte("stub"), 0600))

	// Audio inside explicitly unchecked subfolder must stay excluded.
	check(t, os.WriteFile(filepath.Join(excludedDir, "skip.mp3"), []byte("stub"), 0600))

	scope := Scope{"": false}.With(docsDir, true).With(excludedDir, false)
	check(t, x.SetScope(ctx, scope))
	_, err := scan(ctx, x)
	check(t, err)

	totals, err := x.Totals(ctx)
	check(t, err)
	if totals.Audio != 2 || totals.PendingSpeech != 2 || totals.Videos != 1 || totals.PendingScreen != 1 {
		t.Fatalf("unexpected media scope totals: %+v", totals)
	}
	matches(t, x, "不应提取未勾选目录文档正文", "", 0)

	fn := testSpeech(func(ctx context.Context, path string, visit func(int64, int64, string) error) error {
		switch filepath.Base(path) {
		case "龙拳.flac":
			return visit(5000, 9000, "以敦煌为圆心的东北东")
		case "录音.mp3":
			return visit(1000, 3000, "下午开会讨论产品路线")
		default:
			t.Fatalf("unexpected transcription target: %s", path)
			return nil
		}
	})
	p, err := x.IndexMedia(ctx, fn, nil)
	check(t, err)
	if p.Updated != 3 || p.Failed != 0 {
		t.Fatalf("expected 2 audio + 1 video subtitle updated, got %+v", p)
	}

	subHits := matches(t, x, "分布式架构课程", extract.Video, 1)
	if subHits[0].Source != "subtitle" || subHits[0].Start != 12000 || subHits[0].Location() != "视频字幕 · 00:12 – 00:16" {
		t.Fatalf("unexpected subtitle hit: %+v (%s)", subHits[0], subHits[0].Location())
	}
	flacHits := matches(t, x, "敦煌为圆心", extract.Audio, 1)
	if flacHits[0].Path != flacOutside || flacHits[0].Source != "transcript" {
		t.Fatalf("unexpected FLAC hit: %+v", flacHits[0])
	}
	matches(t, x, "产品路线", extract.Audio, 1)
}

func TestOptInSubtitlelessVideoAudioTranscription(t *testing.T) {
	x, root := tempIndex(t)
	ctx := t.Context()

	subVideo := filepath.Join(root, "movie_with_sub.mp4")
	subSRT := filepath.Join(root, "movie_with_sub.srt")
	rawVideo := filepath.Join(root, "meeting_recording.mp4")
	mutedVideo := filepath.Join(root, "silent_screen.mp4")
	check(t, os.WriteFile(subVideo, []byte("stub"), 0600))
	check(t, os.WriteFile(subSRT, []byte("1\n00:00:04,000 --> 00:00:07,000\n已有外挂字幕台词\n"), 0600))
	check(t, os.WriteFile(rawVideo, []byte("stub"), 0600))
	check(t, os.WriteFile(mutedVideo, []byte("stub"), 0600))

	_, err := scan(ctx, x)
	check(t, err)

	// Default is off: no video enters video speech transcription.
	if on, err := x.VideoSpeechEnabled(ctx); err != nil || on {
		t.Fatalf("expected video speech default off, got %v %v", on, err)
	}
	totals, err := x.Totals(ctx)
	check(t, err)
	if totals.PendingVideoSpeech != 0 {
		t.Fatalf("expected 0 pending video speech when disabled, got %+v", totals)
	}

	// Enable video speech transcription: existing videos are queued, and videos
	// with subtitles must skip Whisper while subtitle-less videos transcribe.
	check(t, x.SetVideoSpeechEnabled(ctx, true))
	totals, err = x.Totals(ctx)
	check(t, err)
	if totals.PendingVideoSpeech != 3 {
		t.Fatalf("expected 3 videos queued before subtitle check, got %+v", totals)
	}

	var transcribed []string
	fn := testSpeech(func(ctx context.Context, path string, visit func(int64, int64, string) error) error {
		transcribed = append(transcribed, filepath.Base(path))
		if filepath.Base(path) == "silent_screen.mp4" {
			return extract.ErrNoAudio
		}
		return visit(15000, 19500, "下周三发布桌面搜索新版本")
	})
	_, err = x.IndexMedia(ctx, fn, nil)
	check(t, err)

	// movie_with_sub.mp4 had sidecar subtitles, so Whisper must NOT be called on it.
	for _, name := range transcribed {
		if name == "movie_with_sub.mp4" {
			t.Fatalf("expected subtitled video to skip Whisper transcription, got calls %v", transcribed)
		}
	}
	if len(transcribed) != 2 {
		t.Fatalf("expected Whisper to inspect 2 subtitle-less videos, got %v", transcribed)
	}

	totals, err = x.Totals(ctx)
	check(t, err)
	if totals.PendingVideoSpeech != 0 || totals.SkippedVideoSpeech != 0 || totals.PendingSpeech != 0 {
		t.Fatalf("expected video speech queue drained cleanly, got %+v", totals)
	}

	subHits := matches(t, x, "已有外挂字幕台词", extract.Video, 1)
	if subHits[0].Source != "subtitle" {
		t.Fatalf("expected subtitle hit, got %+v", subHits[0])
	}
	voiceHits := matches(t, x, "发布桌面搜索新版本", extract.Video, 1)
	if voiceHits[0].Source != "transcript" || voiceHits[0].Start != 15000 || voiceHits[0].Location() != "语音文字 · 00:15 – 00:19" {
		t.Fatalf("unexpected video transcript hit: %+v (%s)", voiceHits[0], voiceHits[0].Location())
	}

	// Newly added video while setting is enabled automatically receives videoSpeechTrack.
	newVideo := filepath.Join(root, "new_clip.mp4")
	check(t, os.WriteFile(newVideo, []byte("stub"), 0600))
	_, err = x.SyncDirectory(ctx, root, root)
	check(t, err)
	if pending, err := x.PendingSpeech(ctx); err != nil || !pending {
		t.Fatalf("expected newly synced video to mark PendingSpeech=true, got %v %v", pending, err)
	}
}

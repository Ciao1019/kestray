package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"kestray/internal/search"
	"kestray/internal/speech"
)

// All signals and work scheduling live on the UI thread. Every scan owns
// its readers and watchers. Ignore late messages from a retired scan.
func (a *client) uiPost(fn func()) {
	if c := a.primaryCtx(); c != nil {
		c.Post(fn)
	}
}

func (a *client) post(ctx context.Context, fn func()) {
	a.uiPost(func() {
		if ctx.Err() == nil {
			fn()
		}
	})
}

func (a *client) stopWork() {
	if a.stopCatalog != nil {
		a.stopCatalog()
	}
	a.stopContent = nil
	a.stopEncoding = nil
	a.stopMedia = nil
	a.mediaStatus.Set("")
	a.mediaAgain = false
	a.scanningNames = false
	a.silentScan = false
	a.names.Set("")
	a.content.Set("")
	a.vectors.Set("")
	a.contentAgain, a.encodeAgain, a.syncing = false, false, false
	a.changed = make(map[change]bool)
}

func (a *client) pause() {
	a.stopWork()
	a.paused.Set(true)
	a.userPaused = true
	a.manualOverride = false
	a.scheduleWaiting.Set(false)
}

func (a *client) refresh() {
	a.userPaused = false
	a.scheduleWaiting.Set(false)
	if sched := a.schedule.Peek(); sched.Enabled && !sched.Contains(a.currentTime()) {
		a.manualOverride = true
	} else {
		a.manualOverride = false
	}
	a.startScan(false)
}

func (a *client) startScan(silent bool) {
	if a.index == nil || a.savingScope {
		return
	}
	if a.scanningNames {
		if !silent && a.silentScan {
			a.silentScan = false
			a.names.Set("正在检查本机磁盘…")
		}
		return
	}
	// Tray, shortcut and launcher can all request a scan during onboarding.
	if a.needsScope() {
		a.choosing.Set(true)
		a.toast("请先保存索引范围")
		return
	}
	a.stopWork()
	a.paused.Set(false)
	ctx, cancel := context.WithCancel(a.ctx)
	a.catalog, a.stopCatalog = ctx, cancel
	a.notice.Set("")
	a.denied.Set(0)
	a.failed.Set(0)
	a.mediaNotice.Set("")
	a.scanningNames = true
	a.silentScan = silent
	if !silent {
		a.names.Set("正在检查本机磁盘…")
	}
	hints := make(chan search.DirectoryChange, 128)
	a.workers.Go(func() {
		roots, err := a.discover()
		if err == nil {
			err = a.index.SetRoots(ctx, roots)
		}
		if err != nil {
			a.post(ctx, func() {
				a.scanningNames = false
				a.silentScan = false
				a.names.Set("")
				a.notice.Set(err.Error())
				a.maybeFinishManualOverride()
			})
			return
		}
		a.publishDrives(ctx, false)
		// Resume existing work without waiting for a new full disk pass.
		a.post(ctx, func() {
			t := a.totals.Peek()
			a.indexMedia()
			if t.Read < t.Texts {
				a.extract()
			}
			if t.VectorWorkPending() {
				a.encode()
			}
			// Quietly populate only if the popup is currently open and waiting for initial hits.
			if a.popupExpandedPeek() && len(a.hits.Peek()) == 0 {
				a.updateResults(true)
			}
		})
		if a.live {
			a.monitor(ctx, roots, hints)
		}
		p, err := a.index.ScanNamesLive(ctx, hints, a.progress(ctx, a.names, "增量扫描"))
		a.publishDrives(ctx, false)
		a.post(ctx, func() {
			a.scanningNames = false
			a.silentScan = false
			a.names.Set("")
			a.record(p, err)
			if err == nil {
				a.syncChanges()
				a.indexMedia()
				a.extract()
				a.encode()
			}
			if p.Updated > 0 && a.popupExpandedPeek() {
				a.updateResults(true)
			}
			a.maybeFinishManualOverride()
		})
	})
}

func (a *client) compactIndex() {
	if a.index == nil || a.compacting.Peek() || a.working() {
		return
	}
	a.compacting.Set(true)
	a.notice.Set("")
	a.workers.Go(func() {
		err := a.index.Compact(a.ctx)
		a.post(a.ctx, func() {
			a.compacting.Set(false)
			if err != nil {
				a.notice.Set("压缩索引库失败 · " + err.Error())
			} else {
				a.toast("索引库已压缩优化")
			}
		})
	})
}

func (a *client) publishDrives(ctx context.Context, update bool) {
	drives, err := a.index.Drives(ctx)
	var totals search.Totals
	if err == nil {
		totals, err = a.index.Totals(ctx)
	}
	a.post(ctx, func() {
		if err != nil {
			a.notice.Set(err.Error())
			return
		}
		previous := a.drives.Peek()
		volumesChanged := !slices.EqualFunc(previous, drives, func(a, b search.Drive) bool { return a.Path == b.Path })
		if !slices.Equal(previous, drives) {
			a.drives.Set(drives)
		}
		if a.totals.Peek() != totals {
			a.totals.Set(totals)
		}
		if (update || volumesChanged) && a.popupExpandedPeek() {
			a.updateResults(true)
		}
	})
}

func (a *client) record(p search.Progress, err error) {
	if err != nil {
		a.notice.Set(err.Error())
	}
	a.denied.Set(a.denied.Peek() + p.Denied)
	a.failed.Set(a.failed.Peek() + p.Failed - p.Denied)
}

// Progress updates feed the Settings & Indexing Dashboard calmly without
// spamming background searches in the Search Popup.
func (a *client) progress(ctx context.Context, stage *ui.Signal[string], label string) func(search.Progress) {
	var last, fill time.Time
	var prev, media, scheduled int
	return func(p search.Progress) {
		newMedia := p.Media != media
		if !newMedia && time.Since(last) < 500*time.Millisecond {
			return
		}
		last = time.Now()
		media = p.Media
		a.publishDrives(ctx, false)
		changed := p.Updated+p.Refined != prev || stage == a.content
		prev = p.Updated + p.Refined
		advance := (stage == a.content || scheduled != prev) && time.Since(fill) > 2*time.Second
		if advance {
			fill = last
			scheduled = prev
		}
		a.post(ctx, func() {
			if !(stage == a.names && a.silentScan) {
				if p.Pruned > 0 {
					stage.Set(fmt.Sprintf("清理冗余缓存索引 · 已移除 %d 条记录", p.Pruned))
				} else {
					stage.Set(fmt.Sprintf("%s · 已处理 %d 项", label, p.Processed))
				}
			}
			// Only surface newly indexed matches mid-pass if the user typed a query
			// that currently has zero hits; never churn an already-populated result list.
			if changed && strings.TrimSpace(a.query.Peek()) != "" && len(a.hits.Peek()) == 0 {
				a.updateResults(false)
			}
			t := a.totals.Peek()
			if newMedia && stage == a.names {
				a.indexMedia()
				a.encode()
			}
			if advance && stage == a.names && t.Read < t.Texts {
				a.extract()
			}
			if advance && (stage == a.content || stage == a.mediaStatus) && t.VectorWorkPending() {
				a.encode()
			}
		})
	}
}

// Start content work as soon as names are available. Coalesce notifications
// arriving while the reader is already draining SQLite's pending rows.
func (a *client) extract() {
	if a.catalog == nil || a.catalog.Err() != nil {
		return
	}
	if a.content.Peek() != "" {
		a.contentAgain = true
		return
	}
	ctx, cancel := context.WithCancel(a.catalog)
	a.stopContent = cancel
	a.content.Set("正在读取正文和图片文字…")
	a.workers.Go(func() {
		p, err := a.index.Extract(ctx, a.progress(ctx, a.content, "正文与 OCR"))
		a.publishDrives(ctx, false)
		a.post(ctx, func() {
			cancel()
			a.content.Set("")
			a.record(p, err)
			if p.Processed > 0 && a.popupExpandedPeek() {
				a.updateResults(true)
			}
			if err == nil {
				a.encode()
			}
			if a.contentAgain {
				a.contentAgain = false
				if err == nil {
					a.extract()
				}
			}
			a.maybeFinishManualOverride()
		})
	})
}

type mediaSettingKind int

const (
	mediaSettingOCR mediaSettingKind = iota
	mediaSettingSpeech
	mediaSettingVideoSpeech
)

func (a *client) toggleOCR()         { a.toggleMediaSetting(mediaSettingOCR) }
func (a *client) toggleSpeech()      { a.toggleMediaSetting(mediaSettingSpeech) }
func (a *client) toggleVideoSpeech() { a.toggleMediaSetting(mediaSettingVideoSpeech) }

func (a *client) toggleMediaSetting(which mediaSettingKind) {
	if a.index == nil || a.savingMedia.Peek() {
		return
	}
	enabled, save := a.ocr, a.index.SetOCREnabled
	switch which {
	case mediaSettingSpeech:
		enabled, save = a.speechEnabled, a.index.SetSpeechEnabled
	case mediaSettingVideoSpeech:
		enabled, save = a.videoSpeechEnabled, a.index.SetVideoSpeechEnabled
	case mediaSettingOCR:
		if a.stopContent != nil {
			a.stopContent()
			a.stopContent = nil
		}
		a.content.Set("")
		a.contentAgain = false
	}
	if a.stopMedia != nil {
		a.stopMedia()
		a.stopMedia = nil
	}
	a.mediaStatus.Set("")
	a.mediaNotice.Set("")
	a.mediaAgain = false
	next := !enabled.Peek()
	a.savingMedia.Set(true)
	a.workers.Go(func() {
		err := save(context.WithoutCancel(a.ctx), next)
		a.publishDrives(a.ctx, false)
		a.post(a.ctx, func() {
			a.savingMedia.Set(false)
			if err != nil {
				a.notice.Set(err.Error())
			} else {
				enabled.Set(next)
			}
			if which == mediaSettingOCR {
				a.extract()
			}
			a.indexMedia()
		})
	})
}

func (a *client) indexMedia() {
	if a.catalog == nil || a.catalog.Err() != nil || a.savingMedia.Peek() {
		return
	}
	if a.mediaStatus.Peek() != "" {
		a.mediaAgain = true
		return
	}
	t := a.totals.Peek()
	voice := (a.speechEnabled.Peek() && t.PendingSpeech > t.SkippedSpeech) ||
		(a.videoSpeechEnabled.Peek() && t.PendingVideoSpeech > t.SkippedVideoSpeech)
	if !voice && (!a.ocr.Peek() || t.PendingScreen <= t.SkippedScreen) {
		return
	}
	ctx, cancel := context.WithCancel(a.catalog)
	a.stopMedia = cancel
	a.mediaStatus.Set("正在处理音视频…")
	a.workers.Go(func() {
		var engine search.Transcriber
		if voice {
			pending, err := a.index.PendingSpeech(ctx)
			if pending {
				var local *speech.Engine
				local, err = speech.Open(ctx, a.resources, a.models)
				if err == nil {
					engine = local
					defer local.Close()
				}
			}
			if err != nil {
				a.post(ctx, func() { a.mediaNotice.Set(err.Error()) })
			}
		}
		p, err := a.index.IndexMedia(ctx, engine, a.progress(ctx, a.mediaStatus, "音视频识别"))
		a.publishDrives(ctx, false)
		a.post(ctx, func() {
			cancel()
			a.stopMedia = nil
			a.mediaStatus.Set("")
			a.record(p, err)
			if p.LastError != "" {
				a.mediaNotice.Set(p.LastError)
			}
			if p.Updated > 0 {
				if a.popupExpandedPeek() {
					a.updateResults(true)
				}
			}
			// Always resume deferred vector encoding once media GPU work frees up.
			a.encode()
			if a.mediaAgain {
				a.mediaAgain = false
				if err == nil {
					a.indexMedia()
				}
			}
			a.maybeFinishManualOverride()
		})
	})
}

func (a *client) encode() {
	server := a.server.Peek()
	if server == nil || a.catalog == nil || a.catalog.Err() != nil {
		return
	}
	if a.vectors.Peek() != "" {
		a.encodeAgain = true
		return
	}
	// While Whisper / Vision is running, continue encoding documents, PDFs,
	// images, videos, and already-transcribed audio. Only defer audio files
	// that still have pending media_work rows; indexMedia() triggers encode()
	// again once it finishes to pick up transcribed audio.
	deferAudio := a.mediaStatus.Peek() != ""
	ctx, cancel := context.WithCancel(a.catalog)
	a.stopEncoding = cancel
	a.vectors.Set("正在生成语义向量…")
	a.workers.Go(func() {
		p, err := a.index.EncodeWithOptions(ctx, server, search.EncodeOptions{DeferPendingAudio: deferAudio}, a.progress(ctx, a.vectors, "语义向量"))
		a.publishDrives(ctx, false)
		a.post(ctx, func() {
			cancel()
			a.vectors.Set("")
			a.record(p, err)
			if (p.Updated > 0 || p.Refined > 0) && strings.TrimSpace(a.query.Peek()) != "" {
				a.updateResults(true)
			}
			if a.encodeAgain {
				a.encodeAgain = false
				if err == nil {
					a.encode()
				}
			}
			a.maybeFinishManualOverride()
		})
	})
}

type change struct{ root, dir string }

var errVolumeUnmounted = errors.New("volume unmounted")

type rootWatcher interface {
	Next(ctx context.Context) ([]string, error)
	Close() error
}

// HintsOnly uses one native stream per volume (FSEvents on macOS,
// ReadDirectoryChangesW on Windows) without a second in-memory file tree.
func (a *client) monitor(ctx context.Context, roots []string, hints chan<- search.DirectoryChange) {
	var rescanOnce sync.Once
	rescanIfVolumesChanged := func() bool {
		current, err := a.discover()
		if err != nil || slices.Equal(current, roots) {
			return false
		}
		rescanOnce.Do(func() {
			a.post(ctx, func() {
				a.scanningNames = false
				a.silentScan = false
				a.names.Set("")
				a.refresh()
			})
		})
		return true
	}
	for _, root := range roots {
		w, err := watchRoot(ctx, root, func(rel string) bool {
			return a.index.IgnoreChange(filepath.Join(root, rel))
		})
		if err != nil {
			a.post(ctx, func() { a.notice.Set(root + " 暂时无法监听变更，可手动刷新") })
			continue
		}
		a.workers.Go(func() {
			defer w.Close()
			var lastRootHint time.Time
			for {
				dirs, err := w.Next(ctx)
				if err != nil {
					if errors.Is(err, errVolumeUnmounted) {
						rescanIfVolumesChanged()
						return
					}
					a.post(ctx, func() { a.notice.Set(root + " 的变更监听已停止，请刷新索引") })
					return
				}
				// An overflow is reported as a single "." hint. Let the watcher
				// coalesce bursts rather than continuously walking the volume.
				if len(dirs) == 1 && dirs[0] == "." {
					if wait := 15*time.Second - time.Since(lastRootHint); wait > 0 {
						select {
						case <-ctx.Done():
							return
						case <-time.After(wait):
						}
					}
					lastRootHint = time.Now()
				}
				a.post(ctx, func() {
					for _, rel := range dirs {
						path := filepath.Join(root, rel)
						a.changed[change{root, path}] = true
						if a.scanningNames && a.scope.Includes(path) {
							select {
							case hints <- search.DirectoryChange{Root: root, Path: path}:
							default:
							}
						}
					}
					a.syncChanges()
				})
			}
		})
	}
	a.workers.Go(func() {
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if rescanIfVolumesChanged() {
					return
				}
			}
		}
	})
}

func (a *client) syncChanges() {
	if a.syncing || a.scanningNames || len(a.changed) == 0 {
		return
	}
	changes, ctx := a.changed, a.catalog
	a.changed = make(map[change]bool)
	a.syncing = true
	a.workers.Go(func() {
		var total search.Progress
		var err error
		for c := range changes {
			// Hints collected across multiple batches may overlap.
			covered := false
			for dir := c.dir; dir != c.root && dir != filepath.Dir(dir); {
				dir = filepath.Dir(dir)
				if changes[change{c.root, dir}] {
					covered = true
					break
				}
			}
			if covered {
				continue
			}
			var p search.Progress
			p, err = a.index.SyncDirectory(ctx, c.root, c.dir)
			if err != nil {
				break
			}
			total.Updated += p.Updated
			total.Media += p.Media
			total.Failed += p.Failed
			total.Denied += p.Denied
		}
		if total.Updated > 0 {
			a.publishDrives(ctx, true)
		}
		a.post(ctx, func() {
			a.syncing = false
			a.record(total, err)
			if total.Media > 0 {
				a.indexMedia()
				a.encode()
			}
			if total.Updated > 0 {
				a.extract()
			}
			a.syncChanges()
			a.maybeFinishManualOverride()
		})
	})
}

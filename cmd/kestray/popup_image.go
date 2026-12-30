package main

import (
	"bytes"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"

	"kestray/internal/embedding"
	"kestray/internal/i18n"
	"kestray/internal/search"
)

type queryImage struct {
	name  string
	path  string
	data  []byte
	mime  string
	thumb *ui.Bitmap
}

func decodeQueryThumbnail(data []byte) *ui.Bitmap {
	if bmp, err := ui.DecodeBitmap(data); err == nil && bmp != nil {
		return bmp
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil || img == nil {
		return nil
	}
	return ui.NewBitmap(img)
}

func (a *client) setQueryImageBytes(name, sourcePath string, raw []byte) bool {
	normalized, mime, err := search.PrepareQueryImage(raw)
	if err != nil {
		a.showErrorOn(a.popupCtx, err)
		return false
	}
	if strings.TrimSpace(name) == "" {
		name = i18n.T("参考图片")
	}
	a.cancelPopupRun()
	a.closePeek()
	a.pickerOpen.Set(false)
	a.imageQuery.Set(&queryImage{
		name:  name,
		path:  sourcePath,
		data:  normalized,
		mime:  mime,
		thumb: decodeQueryThumbnail(normalized),
	})
	if a.server.Peek() == nil && a.loading.Peek() == "" && embedding.Installed(a.models) {
		a.toggleModel(false)
	}
	a.focusActiveInput()
	return true
}

func (a *client) setQueryImageFromPath(path string) bool {
	normalized, mime, err := search.LoadQueryImage(path)
	if err != nil {
		a.showErrorOn(a.popupCtx, err)
		return false
	}
	a.cancelPopupRun()
	a.closePeek()
	a.pickerOpen.Set(false)
	a.imageQuery.Set(&queryImage{
		name:  filepath.Base(path),
		path:  path,
		data:  normalized,
		mime:  mime,
		thumb: decodeQueryThumbnail(normalized),
	})
	if a.server.Peek() == nil && a.loading.Peek() == "" && embedding.Installed(a.models) {
		a.toggleModel(false)
	}
	a.focusActiveInput()
	return true
}

func (a *client) clearQueryImage() {
	if a.imageQuery.Peek() == nil {
		return
	}
	a.imageQuery.Set(nil)
	if strings.TrimSpace(a.query.Peek()) == "" && a.kind.Peek() == "" {
		a.browsingRecent.Set(false)
	}
	a.focusActiveInput()
}

func (a *client) handleDroppedFiles(files []string) {
	if len(files) == 0 {
		return
	}
	for _, p := range files {
		if a.setQueryImageFromPath(p) {
			return
		}
	}
}

func (a *client) tryPasteImageFromClipboard() bool {
	c := a.popupCtx
	if c == nil || a.inPeekPeek() {
		return false
	}
	clip := c.Clipboard()
	data := clip.Data(
		transfer.FileList,
		transfer.PNG,
		transfer.Format("image/jpeg"),
		transfer.Format("image/webp"),
		transfer.Format("image/bmp"),
	)
	if files, err := data.Files(); err == nil && len(files) > 0 {
		for _, p := range files {
			if normalized, _, lErr := search.LoadQueryImage(p); lErr == nil {
				return a.setQueryImageBytes(filepath.Base(p), p, normalized)
			}
		}
	}
	// Avoid hijacking rich text / spreadsheet cell copies that carry plain
	// text first alongside a secondary raster preview on the clipboard.
	if strings.TrimSpace(clip.Text()) != "" {
		formats := clip.Formats()
		imageFirst := len(formats) > 0 && strings.HasPrefix(string(formats[0]), "image/")
		if !imageFirst {
			return false
		}
	}
	for _, f := range []transfer.Format{transfer.PNG, "image/jpeg", "image/webp", "image/bmp"} {
		if raw, err := data.Read(f); err == nil && len(raw) > 0 {
			return a.setQueryImageBytes(i18n.T("剪贴板图片"), "", raw)
		}
	}
	return false
}

func (a *client) chooseImageForSearch() {
	if a.pickingImage {
		return
	}
	picker := a.pickImageFile
	if picker == nil {
		if !a.desktop {
			return
		}
		picker = func() (string, error) {
			paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
				Parent:      a.popupWin,
				Title:       i18n.T("选择用于搜索的参考图片"),
				ButtonLabel: i18n.T("以图搜图"),
				Filters: []mygo.FileFilter{{
					Name:       i18n.TC("filter", "图片"),
					Extensions: []string{"png", "jpg", "jpeg", "webp", "bmp"},
					MIMETypes:  []string{"image/png", "image/jpeg", "image/webp", "image/bmp"},
				}},
			})
			if err != nil || len(paths) == 0 {
				return "", err
			}
			return paths[0], nil
		}
	}
	a.pickingImage = true
	a.workers.Go(func() {
		chosen, err := picker()
		a.uiPost(func() {
			a.pickingImage = false
			a.keepPopupOpenUntil = time.Now().Add(400 * time.Millisecond)
			if err != nil {
				a.showErrorOn(a.popupCtx, err)
				return
			}
			if chosen != "" {
				a.setQueryImageFromPath(chosen)
			}
			if a.popupWin != nil && a.popupVisible.Peek() {
				a.popupWin.Focus()
			}
			a.focusActiveInput()
		})
	})
}

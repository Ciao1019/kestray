// Package extract reads local files without changing them or fetching dependencies.
package extract

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/go-enry/go-enry/v2"
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"

	"kestray/internal/i18n"
)

const (
	Document = "doc"
	PDF      = "pdf"
	Image    = "image"
	Audio    = "audio"
	Video    = "video"
	Other    = "other"

	maxText         = 8 << 20
	maxDataText     = 512 << 10
	maxPages        = 1500
	minOCRDimension = 128
)

func hasProseLanguage(path string) bool {
	base := filepath.Base(path)
	langs := enry.GetLanguagesByFilename(base, nil, nil)
	if len(langs) == 0 {
		langs = enry.GetLanguagesByExtension(base, nil, nil)
	}
	for _, lang := range langs {
		if enry.GetLanguageType(lang) == enry.Prose {
			return true
		}
	}
	return false
}

func isRichDocumentExt(ext string) bool {
	switch ext {
	case ".docx", ".xlsx", ".pptx", ".epub":
		return true
	default:
		return false
	}
}

// Extensions that Linguist may map to markup/data/programming languages, but
// which represent sidecar media tracks, vector/3D graphics, lockfiles, or
// binary/container formats that should not be indexed as standalone documents.
var nonDocumentExts = map[string]bool{
	".srt": true, ".vtt": true, ".ass": true, ".ssa": true, ".lrc": true,
	".svg": true, ".eps": true, ".ps": true, ".ai": true,
	".stl": true, ".obj": true, ".mtl": true, ".gltf": true, ".dae": true, ".ply": true,
	".plist": true, ".nib": true, ".xib": true, ".storyboard": true,
	".lock": true, ".sum": true,
	".doc": true, ".xls": true, ".ppt": true, ".rtf": true, ".pages": true, ".numbers": true, ".key": true,
	".mobi": true, ".azw": true, ".azw3": true, ".djvu": true, ".chm": true,
	".zip": true, ".tar": true, ".gz": true, ".bz2": true, ".xz": true, ".7z": true, ".rar": true, ".zst": true,
	".dmg": true, ".pkg": true, ".iso": true, ".exe": true, ".msi": true, ".apk": true, ".ipa": true,
	".dll": true, ".so": true, ".dylib": true, ".a": true, ".o": true, ".wasm": true, ".class": true, ".jar": true,
	".bin": true, ".dat": true, ".db": true, ".sqlite": true, ".sqlite3": true,
	".ttf": true, ".otf": true, ".woff": true, ".woff2": true, ".eot": true, ".ico": true, ".icns": true,
}

func hasRecognizedTextLanguage(base, ext string) bool {
	if len(ext) < 2 || len(ext) > 12 || nonDocumentExts[ext] {
		return false
	}
	for _, lang := range enry.GetLanguagesByExtension(base, nil, nil) {
		switch enry.GetLanguageType(lang) {
		case enry.Programming, enry.Markup, enry.Data, enry.Prose:
			return true
		}
	}
	return false
}

// IsSemantic reports whether a file should receive semantic embeddings.
// Programming, data, markup, log, and configuration files remain full-text
// searchable via FTS5 without spending model inference time on them.
func IsSemantic(path string) bool {
	switch Kind(path) {
	case PDF, Image, Audio, Video:
		return true
	case Document:
		ext := strings.ToLower(filepath.Ext(path))
		if isRichDocumentExt(ext) || ext == ".mdx" {
			return true
		}
		if ext == ".log" || enry.IsConfiguration(path) {
			return false
		}
		return hasProseLanguage(path)
	default:
		return false
	}
}

// IsVendorPath reports whether a slash-normalized relative path belongs to a
// vendored or third-party dependency directory according to GitHub Linguist.
func IsVendorPath(relPath string) bool {
	slash := filepath.ToSlash(relPath)
	if slash == "" || slash == "." {
		return false
	}
	return enry.IsVendor(slash) || enry.IsVendor(slash+"/")
}

func isNonProseDocument(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return !isRichDocumentExt(ext) && !IsSemantic(path)
}

// ExceedsLimit reports whether a plain-text or data document exceeds the
// built-in content extraction size limit and should be indexed by name only.
// Rich archive formats (docx/xlsx/pptx/epub) and media/PDFs are checked
// during extraction instead because container size does not match text bytes.
func ExceedsLimit(path string, size int64) bool {
	if Kind(path) != Document {
		return false
	}
	ext := strings.ToLower(filepath.Ext(path))
	if isRichDocumentExt(ext) {
		return false
	}
	if isNonProseDocument(path) {
		return size > maxDataText
	}
	return size > maxText
}

// IsSmallImage reports whether an image's decoded dimensions are smaller than
// the OCR/visual threshold (e.g. UI icons and favicons).
func IsSmallImage(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	cfg, _, err := image.DecodeConfig(f)
	return err == nil && cfg.Width < minOCRDimension && cfg.Height < minOCRDimension
}

type Page struct {
	Number int // one-based for PDF, zero for other files
	Text   string
	OCR    bool
}

type formatError string

func (err formatError) Error() string { return string(err) }

// Permanent distinguishes a file-format or size limit from a temporary I/O error.
func Permanent(err error) bool {
	var format formatError
	var syntax *xml.SyntaxError
	return errors.As(err, &format) || errors.As(err, &syntax) || errors.Is(err, zip.ErrFormat) || errors.Is(err, zip.ErrChecksum)
}

func Kind(path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".md", ".mdx", ".markdown", ".txt", ".log", ".csv", ".tsv", ".json", ".yaml", ".yml", ".toml", ".xml",
		".go", ".py", ".js", ".ts", ".rs", ".docx", ".xlsx", ".pptx", ".epub":
		return Document
	case ".pdf":
		return PDF
	case ".png", ".jpg", ".jpeg", ".bmp", ".tif", ".tiff", ".heic", ".webp":
		return Image
	case ".mp3", ".wav", ".m4a", ".m4b", ".m4r", ".aac", ".flac", ".ogg", ".oga", ".opus", ".aiff", ".aif", ".caf", ".wma", ".amr", ".alac", ".weba", ".mka":
		return Audio
	case ".mp4", ".m4v", ".mov", ".mkv", ".avi", ".webm", ".mpg", ".mpeg", ".m2ts", ".3gp", ".flv", ".wmv":
		return Video
	default:
		if hasRecognizedTextLanguage(filepath.Base(path), ext) {
			return Document
		}
		return Other
	}
}

func (r *Reader) Read(ctx context.Context, path string) ([]Page, error) {
	var body string
	var err error
	switch Kind(path) {
	case PDF:
		return r.pdf(ctx, path)
	case Image:
		if r.SkipOCR || IsSmallImage(path) {
			return nil, nil
		}
		body, err = r.image(ctx, path)
	case Document:
		switch strings.ToLower(filepath.Ext(path)) {
		case ".docx":
			body, err = docx(path)
		case ".xlsx":
			return xlsx(ctx, path)
		case ".pptx":
			return pptx(ctx, path)
		case ".epub":
			return epub(ctx, path)
		default:
			var f *os.File
			f, err = os.Open(path)
			if err == nil {
				defer f.Close()
				limit := int64(maxText)
				nonProse := isNonProseDocument(path)
				if nonProse {
					limit = maxDataText
				}
				var raw []byte
				raw, err = io.ReadAll(io.LimitReader(f, limit+1))
				if err != nil {
					return nil, err
				}
				if nonProse && (int64(len(raw)) > limit || bytes.IndexByte(raw, 0) >= 0 || !utf8.Valid(raw) || enry.IsGenerated(path, raw)) {
					return nil, nil
				}
				if len(raw) > maxText {
					return nil, formatError(i18n.T("正文超过 8 MiB，仅索引文件名"))
				}
				if !utf8.Valid(raw) {
					return nil, formatError(i18n.T("文档不是 UTF-8 编码"))
				}
				body = strings.TrimPrefix(string(raw), "\ufeff")
			}
		}
	default:
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(body) > maxText {
		return nil, formatError(i18n.T("正文超过 8 MiB，仅索引文件名"))
	}
	return []Page{{Text: body, OCR: Kind(path) == Image}}, nil
}

func docx(path string) (string, error) {
	z, err := zip.OpenReader(path)
	if err != nil {
		return "", err
	}
	defer z.Close()
	f, err := z.Open("word/document.xml")
	if err != nil {
		return "", err
	}
	defer f.Close()
	const maxXML = 32 << 20
	src := &io.LimitedReader{R: f, N: maxXML}
	d := xml.NewDecoder(src)
	var text strings.Builder
	for {
		token, err := d.Token()
		if src.N == 0 || text.Len() > maxText {
			return "", formatError(i18n.T("Word 文档过大"))
		}
		if err == io.EOF {
			return text.String(), nil
		}
		if err != nil {
			return "", err
		}
		if e, ok := token.(xml.StartElement); ok {
			switch e.Name.Local {
			case "t":
				var s string
				if err := d.DecodeElement(&s, &e); err != nil {
					return "", err
				}
				text.WriteString(s)
			case "br", "p", "tab":
				text.WriteByte(' ')
			}
		}
	}
}

package extract

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"syscall"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"golang.org/x/sys/unix"

	"kestray/internal/i18n"
)

// Keep the system frameworks loaded. The Go process owns no OCR weights.
var loadApple = sync.OnceValue(func() error {
	for _, name := range []string{"Vision", "PDFKit"} {
		if _, err := purego.Dlopen("/System/Library/Frameworks/"+name+".framework/"+name, purego.RTLD_LAZY|purego.RTLD_LOCAL); err != nil {
			return err
		}
	}
	return nil
})

type Reader struct {
	SkipOCR bool
}

func (*Reader) Close() {}

func class(name string) objc.ID { return objc.ID(objc.GetClass(name)) }
func send(id objc.ID, selector string, args ...any) objc.ID {
	return id.Send(objc.RegisterName(selector), args...)
}
func ns(s string) objc.ID { return send(class("NSString"), "stringWithUTF8String:", s+"\x00") }
func value(s objc.ID) string {
	if s == 0 {
		return ""
	}
	return objc.Send[string](s, objc.RegisterName("UTF8String"))
}
func fileURL(path string) objc.ID { return send(class("NSURL"), "fileURLWithPath:", ns(path)) }

// An autorelease pool must be popped on the very same thread. Page-local
// pools also release each rendered scan before decoding the next one.
func pool() func() {
	runtime.LockOSThread()
	p := send(class("NSAutoreleasePool"), "new")
	return func() {
		send(p, "drain")
		runtime.UnlockOSThread()
	}
}

func (*Reader) image(ctx context.Context, path string) (string, error) {
	if err := loadApple(); err != nil {
		return "", err
	}
	defer pool()()
	return recognize(ctx, "initWithURL:options:", fileURL(path))
}

func recognize(ctx context.Context, initializer string, src objc.ID) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	request := send(class("VNRecognizeTextRequest"), "new")
	defer send(request, "release")
	languages := send(class("NSMutableArray"), "array")
	for _, lang := range []string{"zh-Hans", "zh-Hant", "en-US"} {
		send(languages, "addObject:", ns(lang))
	}
	send(request, "setRecognitionLanguages:", languages)
	send(request, "setRecognitionLevel:", 0) // VNRequestTextRecognitionLevelAccurate
	handler := send(send(class("VNImageRequestHandler"), "alloc"), initializer, src, send(class("NSDictionary"), "dictionary"))
	defer send(handler, "release")
	var failure objc.ID
	requests := send(class("NSArray"), "arrayWithObject:", request)
	if !objc.Send[bool](handler, objc.RegisterName("performRequests:error:"), requests, &failure) {
		return "", fmt.Errorf(i18n.T("Apple Vision 识别失败 %s"), value(send(failure, "localizedDescription")))
	}
	results := send(request, "results")
	lines := make([]string, 0, int(send(results, "count")))
	for i := range int(send(results, "count")) {
		observation := send(results, "objectAtIndex:", i)
		top := send(send(observation, "topCandidates:", 1), "firstObject")
		lines = append(lines, value(send(top, "string")))
	}
	return strings.Join(lines, "\n"), nil
}

func (r *Reader) pdf(ctx context.Context, path string) ([]Page, error) {
	if err := loadApple(); err != nil {
		return nil, err
	}
	defer pool()()
	doc := send(send(class("PDFDocument"), "alloc"), "initWithURL:", fileURL(path))
	defer send(doc, "release")
	if doc == 0 || send(doc, "isLocked") != 0 {
		return nil, errors.New(i18n.T("PDF 无法读取或已加密"))
	}
	n := int(send(doc, "pageCount"))
	var pages []Page
	var firstErr error
	for i := range min(n, maxPages) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		p, err := pdfPage(ctx, doc, i, r.SkipOCR)
		if err != nil && firstErr == nil {
			firstErr = fmt.Errorf(i18n.T("第 %d 页 %w"), i+1, err)
		}
		pages = append(pages, p)
	}
	if n > maxPages {
		return pages, fmt.Errorf(i18n.T("PDF 只读取前 %d 页"), maxPages)
	}
	return pages, firstErr
}

func pdfPage(ctx context.Context, doc objc.ID, index int, skipOCR bool) (Page, error) {
	defer pool()()
	page := send(doc, "pageAtIndex:", index)
	p := Page{Number: index + 1, Text: value(send(page, "string"))}
	if strings.TrimSpace(p.Text) != "" || skipOCR {
		return p, nil
	}
	size := struct{ Width, Height float64 }{1800, 1800}
	img := send(page, "thumbnailOfSize:forBox:", size, 1)
	data := send(img, "TIFFRepresentation")
	if data == 0 {
		return p, errors.New(i18n.T("PDF 页面渲染失败"))
	}
	p.OCR = true
	var err error
	p.Text, err = recognize(ctx, "initWithData:options:", data)
	return p, err
}

// Placeholder reports whether opening the file could download cloud data.
func Placeholder(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Flags&unix.SF_DATALESS != 0
}

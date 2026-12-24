//go:build !darwin

package extract

import (
	"context"
	"fmt"
	"strings"

	"github.com/ledongthuc/pdf"
)

func (r *Reader) pdf(ctx context.Context, path string) (pages []Page, err error) {
	// The PDF reader can panic while parsing damaged object graphs.
	defer func() {
		if recover() != nil {
			err = fmt.Errorf("PDF 格式损坏")
		}
	}()
	f, doc, err := pdf.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	n := doc.NumPage()
	for i := 1; i <= min(n, maxPages); i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		body, readErr := doc.Page(i).GetPlainText(nil)
		p := Page{Number: i, Text: body}
		if (readErr != nil || strings.TrimSpace(body) == "") && !r.SkipOCR {
			p.OCR = true
			p.Text, readErr = r.recognize(ctx, path, i)
			if readErr != nil && err == nil {
				err = fmt.Errorf("第 %d 页 %w", i, readErr)
			}
		}
		pages = append(pages, p)
	}
	if n > maxPages {
		err = fmt.Errorf("PDF 只读取前 %d 页", maxPages)
	}
	return pages, err
}

package extract

import (
	"archive/zip"
	"cmp"
	"context"
	"encoding/xml"
	"io"
	"path"
	"slices"
	"strconv"
	"strings"

	"kestray/internal/i18n"
)

const (
	maxOfficeXML        = 32 << 20
	maxSharedStringsXML = 64 << 20
)

func zipFileMap(z *zip.ReadCloser) map[string]*zip.File {
	m := make(map[string]*zip.File, len(z.File))
	for _, f := range z.File {
		clean := strings.TrimPrefix(path.Clean(strings.ReplaceAll(f.Name, `\`, "/")), "/")
		if _, exists := m[clean]; !exists {
			m[clean] = f
		}
	}
	return m
}

func resolveZipRel(baseFile, target string) string {
	target = strings.ReplaceAll(strings.TrimSpace(target), `\`, "/")
	if idx := strings.IndexByte(target, '#'); idx >= 0 {
		target = target[:idx]
	}
	if target == "" {
		return ""
	}
	if strings.HasPrefix(target, "/") {
		return strings.TrimPrefix(path.Clean(target), "/")
	}
	return strings.TrimPrefix(path.Clean(path.Join(path.Dir(baseFile), target)), "/")
}

func parsePackageRels(f *zip.File) (map[string]string, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	src := &io.LimitedReader{R: rc, N: maxOfficeXML}
	d := xml.NewDecoder(src)
	rels := make(map[string]string)
	for {
		tok, err := d.Token()
		if src.N == 0 {
			return nil, formatError(i18n.T("文档关联表过大"))
		}
		if err == io.EOF {
			return rels, nil
		}
		if err != nil {
			return nil, err
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "Relationship" {
			continue
		}
		var id, target, mode string
		for _, attr := range se.Attr {
			switch attr.Name.Local {
			case "Id":
				id = attr.Value
			case "Target":
				target = attr.Value
			case "TargetMode":
				mode = attr.Value
			}
		}
		if id != "" && target != "" && !strings.EqualFold(mode, "External") {
			rels[id] = target
		}
	}
}

// pptx extracts text slide-by-slide (1-based slide numbers), appending any
// linked speaker notes onto the corresponding slide.
func pptx(ctx context.Context, filePath string) ([]Page, error) {
	z, err := zip.OpenReader(filePath)
	if err != nil {
		return nil, err
	}
	defer z.Close()

	files := zipFileMap(z)
	type slideEntry struct {
		num      int
		name     string
		file     *zip.File
		relsPath string
	}
	var slides []slideEntry
	for name, f := range files {
		rest, ok := strings.CutPrefix(name, "ppt/slides/slide")
		if !ok {
			continue
		}
		numStr, ok := strings.CutSuffix(rest, ".xml")
		if !ok || numStr == "" {
			continue
		}
		n, err := strconv.Atoi(numStr)
		if err != nil || n <= 0 {
			continue
		}
		slides = append(slides, slideEntry{
			num:      n,
			name:     name,
			file:     f,
			relsPath: "ppt/slides/_rels/slide" + numStr + ".xml.rels",
		})
	}
	slices.SortFunc(slides, func(a, b slideEntry) int {
		return cmp.Compare(a.num, b.num)
	})
	if len(slides) > maxPages {
		slides = slides[:maxPages]
	}

	var pages []Page
	totalBytes := 0
	for _, s := range slides {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var b strings.Builder
		if err := appendDrawingMLText(s.file, &b, maxText-totalBytes); err != nil {
			return nil, err
		}
		if relFile, ok := files[s.relsPath]; ok {
			if rels, err := parsePackageRels(relFile); err == nil {
				for _, target := range rels {
					resolved := resolveZipRel(s.name, target)
					if strings.HasPrefix(resolved, "ppt/notesSlides/") {
						if noteFile, ok := files[resolved]; ok {
							if b.Len() > 0 {
								b.WriteByte('\n')
							}
							if err := appendDrawingMLText(noteFile, &b, maxText-totalBytes-b.Len()); err != nil {
								return nil, err
							}
						}
					}
				}
			}
		}
		text := strings.TrimSpace(b.String())
		totalBytes += len(text)
		if totalBytes > maxText {
			return nil, formatError(i18n.T("演示文稿正文超过 8 MiB，仅索引文件名"))
		}
		if text != "" {
			pages = append(pages, Page{Number: s.num, Text: text})
		}
	}
	return pages, nil
}

func appendDrawingMLText(f *zip.File, out *strings.Builder, budget int) error {
	if budget < 0 {
		return formatError(i18n.T("演示文稿正文超过 8 MiB，仅索引文件名"))
	}
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	src := &io.LimitedReader{R: rc, N: maxOfficeXML}
	d := xml.NewDecoder(src)
	startLen := out.Len()
	for {
		tok, err := d.Token()
		if src.N == 0 || out.Len()-startLen > budget {
			return formatError(i18n.T("演示文稿正文超过 8 MiB，仅索引文件名"))
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		switch e := tok.(type) {
		case xml.StartElement:
			switch e.Name.Local {
			case "t":
				var s string
				if err := d.DecodeElement(&s, &e); err != nil {
					return err
				}
				out.WriteString(s)
			case "br", "tab":
				out.WriteByte(' ')
			}
		case xml.EndElement:
			switch e.Name.Local {
			case "p", "tc", "tr":
				out.WriteByte(' ')
			}
		}
	}
}

// xlsx extracts text worksheet-by-worksheet (1-based sheet numbers), resolving
// shared strings and inline/formula result values.
func xlsx(ctx context.Context, filePath string) ([]Page, error) {
	z, err := zip.OpenReader(filePath)
	if err != nil {
		return nil, err
	}
	defer z.Close()

	files := zipFileMap(z)
	var shared []string
	if ssFile, ok := files["xl/sharedStrings.xml"]; ok {
		shared, err = parseXLSXSharedStrings(ssFile)
		if err != nil {
			return nil, err
		}
	}

	sheets := resolveXLSXSheets(files)
	if len(sheets) > maxPages {
		sheets = sheets[:maxPages]
	}

	var pages []Page
	totalBytes := 0
	for i, sh := range sheets {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		body, err := extractXLSXSheet(sh.file, sh.title, shared, maxText-totalBytes)
		if err != nil {
			return nil, err
		}
		totalBytes += len(body)
		if totalBytes > maxText {
			return nil, formatError(i18n.T("表格正文超过 8 MiB，仅索引文件名"))
		}
		if body != "" {
			pages = append(pages, Page{Number: i + 1, Text: body})
		}
	}
	return pages, nil
}

func parseXLSXSharedStrings(f *zip.File) ([]string, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	src := &io.LimitedReader{R: rc, N: maxSharedStringsXML}
	d := xml.NewDecoder(src)
	var out []string
	var cur strings.Builder
	inSI := false
	phoneticDepth := 0
	totalChars := 0
	const maxSharedChars = maxText * 2

	for {
		tok, err := d.Token()
		if src.N == 0 || totalChars > maxSharedChars {
			return nil, formatError(i18n.T("表格共享字符串表过大"))
		}
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		switch e := tok.(type) {
		case xml.StartElement:
			switch e.Name.Local {
			case "si":
				inSI = true
				cur.Reset()
			case "rPh":
				if inSI {
					phoneticDepth++
				}
			case "t":
				if inSI && phoneticDepth == 0 {
					var s string
					if err := d.DecodeElement(&s, &e); err != nil {
						return nil, err
					}
					cur.WriteString(s)
					totalChars += len(s)
				}
			}
		case xml.EndElement:
			switch e.Name.Local {
			case "rPh":
				if phoneticDepth > 0 {
					phoneticDepth--
				}
			case "si":
				if inSI {
					out = append(out, cur.String())
					inSI = false
				}
			}
		}
	}
}

type xlsxSheet struct {
	title string
	file  *zip.File
}

func resolveXLSXSheets(files map[string]*zip.File) []xlsxSheet {
	var sheets []xlsxSheet
	wbFile, hasWB := files["xl/workbook.xml"]
	if hasWB {
		var rels map[string]string
		if relFile, ok := files["xl/_rels/workbook.xml.rels"]; ok {
			rels, _ = parsePackageRels(relFile)
		}
		if rc, err := wbFile.Open(); err == nil {
			src := &io.LimitedReader{R: rc, N: maxOfficeXML}
			d := xml.NewDecoder(src)
			for {
				tok, err := d.Token()
				if err != nil {
					break
				}
				se, ok := tok.(xml.StartElement)
				if !ok || se.Name.Local != "sheet" {
					continue
				}
				var name, rid, sheetID string
				for _, attr := range se.Attr {
					switch attr.Name.Local {
					case "name":
						name = strings.TrimSpace(attr.Value)
					case "id":
						rid = attr.Value
					case "sheetId":
						sheetID = attr.Value
					}
				}
				var targetPath string
				if rid != "" && rels != nil {
					if t, ok := rels[rid]; ok {
						targetPath = resolveZipRel("xl/workbook.xml", t)
					}
				}
				if targetPath == "" && sheetID != "" {
					targetPath = "xl/worksheets/sheet" + sheetID + ".xml"
				}
				if f, ok := files[targetPath]; ok {
					sheets = append(sheets, xlsxSheet{title: name, file: f})
				}
			}
			_ = rc.Close()
		}
	}
	if len(sheets) > 0 {
		return sheets
	}

	type fallbackSheet struct {
		num  int
		file *zip.File
	}
	var fb []fallbackSheet
	for name, f := range files {
		rest, ok := strings.CutPrefix(name, "xl/worksheets/sheet")
		if !ok {
			continue
		}
		numStr, ok := strings.CutSuffix(rest, ".xml")
		if !ok || numStr == "" {
			continue
		}
		n, err := strconv.Atoi(numStr)
		if err != nil || n <= 0 {
			continue
		}
		fb = append(fb, fallbackSheet{num: n, file: f})
	}
	slices.SortFunc(fb, func(a, b fallbackSheet) int {
		return cmp.Compare(a.num, b.num)
	})
	for _, item := range fb {
		sheets = append(sheets, xlsxSheet{file: item.file})
	}
	return sheets
}

func extractXLSXSheet(f *zip.File, title string, shared []string, budget int) (string, error) {
	if budget < 0 {
		return "", formatError(i18n.T("表格正文超过 8 MiB，仅索引文件名"))
	}
	rc, err := f.Open()
	if err != nil {
		return "", err
	}
	defer rc.Close()
	src := &io.LimitedReader{R: rc, N: maxSharedStringsXML}
	d := xml.NewDecoder(src)

	var out strings.Builder
	if title != "" {
		out.WriteString(title)
	}
	hasCells := false
	cellType := ""
	inCell := false
	inIS := false
	phoneticDepth := 0

	appendCell := func(val string) {
		val = strings.TrimSpace(val)
		if val == "" {
			return
		}
		if out.Len() > 0 {
			out.WriteByte(' ')
		}
		out.WriteString(val)
		hasCells = true
	}

	for {
		tok, err := d.Token()
		if src.N == 0 || out.Len() > budget {
			return "", formatError(i18n.T("表格正文超过 8 MiB，仅索引文件名"))
		}
		if err == io.EOF {
			if !hasCells {
				return "", nil
			}
			return strings.TrimSpace(out.String()), nil
		}
		if err != nil {
			return "", err
		}
		switch e := tok.(type) {
		case xml.StartElement:
			switch e.Name.Local {
			case "c":
				inCell = true
				inIS = false
				cellType = ""
				for _, attr := range e.Attr {
					if attr.Name.Local == "t" {
						cellType = attr.Value
						break
					}
				}
			case "is":
				if inCell {
					inIS = true
				}
			case "rPh":
				if inIS {
					phoneticDepth++
				}
			case "t":
				if inCell && inIS && phoneticDepth == 0 {
					var s string
					if err := d.DecodeElement(&s, &e); err != nil {
						return "", err
					}
					appendCell(s)
				}
			case "v":
				if inCell && cellType != "e" {
					var raw string
					if err := d.DecodeElement(&raw, &e); err != nil {
						return "", err
					}
					if cellType == "s" {
						if idx, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && idx >= 0 && idx < len(shared) {
							appendCell(shared[idx])
						}
					} else if cellType != "b" {
						appendCell(raw)
					}
				}
			}
		case xml.EndElement:
			switch e.Name.Local {
			case "rPh":
				if phoneticDepth > 0 {
					phoneticDepth--
				}
			case "is":
				inIS = false
			case "c":
				inCell = false
				inIS = false
				cellType = ""
			case "row":
				if hasCells && out.Len() > 0 {
					out.WriteByte('\n')
				}
			}
		}
	}
}

// epub extracts chapter text in spine reading order (1-based chapter numbers).
func epub(ctx context.Context, filePath string) ([]Page, error) {
	z, err := zip.OpenReader(filePath)
	if err != nil {
		return nil, err
	}
	defer z.Close()

	files := zipFileMap(z)
	chapters := resolveEPUBChapters(files)
	if len(chapters) > maxPages {
		chapters = chapters[:maxPages]
	}

	var pages []Page
	totalBytes := 0
	chapterNum := 0
	for _, chFile := range chapters {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		text, err := extractXHTMLText(chFile, maxText-totalBytes)
		if err != nil {
			return nil, err
		}
		totalBytes += len(text)
		if totalBytes > maxText {
			return nil, formatError(i18n.T("电子书正文超过 8 MiB，仅索引文件名"))
		}
		if text != "" {
			chapterNum++
			pages = append(pages, Page{Number: chapterNum, Text: text})
		}
	}
	return pages, nil
}

func resolveEPUBChapters(files map[string]*zip.File) []*zip.File {
	var opfPath string
	if container, ok := files["META-INF/container.xml"]; ok {
		if rc, err := container.Open(); err == nil {
			src := &io.LimitedReader{R: rc, N: maxOfficeXML}
			d := xml.NewDecoder(src)
			for {
				tok, err := d.Token()
				if err != nil {
					break
				}
				se, ok := tok.(xml.StartElement)
				if !ok || se.Name.Local != "rootfile" {
					continue
				}
				for _, attr := range se.Attr {
					if attr.Name.Local == "full-path" && attr.Value != "" {
						opfPath = strings.TrimPrefix(path.Clean(strings.ReplaceAll(attr.Value, `\`, "/")), "/")
						break
					}
				}
				if opfPath != "" {
					break
				}
			}
			_ = rc.Close()
		}
	}
	if opfPath == "" || files[opfPath] == nil {
		for name := range files {
			if strings.HasSuffix(strings.ToLower(name), ".opf") {
				opfPath = name
				break
			}
		}
	}

	var ordered []*zip.File
	seen := make(map[string]bool)
	if opfFile, ok := files[opfPath]; ok {
		if rc, err := opfFile.Open(); err == nil {
			src := &io.LimitedReader{R: rc, N: maxOfficeXML}
			d := xml.NewDecoder(src)
			manifest := make(map[string]string)
			var spine []string
			for {
				tok, err := d.Token()
				if err != nil {
					break
				}
				se, ok := tok.(xml.StartElement)
				if !ok {
					continue
				}
				switch se.Name.Local {
				case "item":
					var id, href, mediaType string
					for _, attr := range se.Attr {
						switch attr.Name.Local {
						case "id":
							id = attr.Value
						case "href":
							href = attr.Value
						case "media-type":
							mediaType = strings.ToLower(attr.Value)
						}
					}
					if id != "" && href != "" && isEPUBTextItem(href, mediaType) {
						manifest[id] = resolveZipRel(opfPath, href)
					}
				case "itemref":
					for _, attr := range se.Attr {
						if attr.Name.Local == "idref" && attr.Value != "" {
							spine = append(spine, attr.Value)
							break
						}
					}
				}
			}
			_ = rc.Close()

			for _, idref := range spine {
				target, ok := manifest[idref]
				if !ok || seen[target] {
					continue
				}
				if f, ok := files[target]; ok {
					seen[target] = true
					ordered = append(ordered, f)
				}
			}
		}
	}
	if len(ordered) > 0 {
		return ordered
	}

	var names []string
	for name := range files {
		if isEPUBTextItem(name, "") && !strings.EqualFold(path.Base(name), "nav.xhtml") {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	for _, name := range names {
		ordered = append(ordered, files[name])
	}
	return ordered
}

func isEPUBTextItem(href, mediaType string) bool {
	switch mediaType {
	case "application/xhtml+xml", "text/html":
		return true
	}
	if mediaType != "" {
		return false
	}
	switch strings.ToLower(path.Ext(href)) {
	case ".xhtml", ".html", ".htm":
		return true
	default:
		return false
	}
}

func extractXHTMLText(f *zip.File, budget int) (string, error) {
	if budget < 0 {
		return "", formatError(i18n.T("电子书正文超过 8 MiB，仅索引文件名"))
	}
	rc, err := f.Open()
	if err != nil {
		return "", err
	}
	defer rc.Close()
	src := &io.LimitedReader{R: rc, N: maxOfficeXML}
	d := xml.NewDecoder(src)
	d.Strict = false
	d.AutoClose = xml.HTMLAutoClose
	d.Entity = xml.HTMLEntity

	var out strings.Builder
	skipDepth := 0
	for {
		tok, err := d.Token()
		if src.N == 0 || out.Len() > budget {
			return "", formatError(i18n.T("电子书正文超过 8 MiB，仅索引文件名"))
		}
		if err == io.EOF {
			return strings.TrimSpace(out.String()), nil
		}
		if err != nil {
			// Loose HTML5 chapters in EPUBs can end with unclosed tags; keep
			// any text already decoded before the malformed tail.
			if out.Len() > 0 {
				return strings.TrimSpace(out.String()), nil
			}
			return "", err
		}
		switch e := tok.(type) {
		case xml.StartElement:
			name := strings.ToLower(e.Name.Local)
			switch name {
			case "script", "style", "head", "svg", "math":
				skipDepth++
			case "br", "hr":
				if skipDepth == 0 {
					out.WriteByte(' ')
				}
			}
		case xml.EndElement:
			name := strings.ToLower(e.Name.Local)
			switch name {
			case "script", "style", "head", "svg", "math":
				if skipDepth > 0 {
					skipDepth--
				}
			case "p", "div", "section", "article", "h1", "h2", "h3", "h4", "h5", "h6", "li", "tr", "td", "th", "blockquote", "dd", "dt", "figcaption":
				if skipDepth == 0 {
					out.WriteByte(' ')
				}
			}
		case xml.CharData:
			if skipDepth == 0 {
				out.Write(e)
			}
		}
	}
}

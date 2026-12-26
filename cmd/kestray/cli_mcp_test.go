package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kestray/internal/embedding"
	"kestray/internal/search"
)

func setupSampleCatalogForCLI(t *testing.T) (indexDir, rootDir, xlsxPath, imgPath string, writer *search.Index) {
	t.Helper()
	rootDir = t.TempDir()
	resolvedRoot, err := filepath.EvalSymlinks(rootDir)
	if err == nil {
		rootDir = resolvedRoot
	}
	indexDir = t.TempDir()
	resolvedIdx, err := filepath.EvalSymlinks(indexDir)
	if err == nil {
		indexDir = resolvedIdx
	}

	writer, err = search.Open(indexDir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if err := writer.SetOCREnabled(ctx, false); err != nil {
		t.Fatal(err)
	}
	if err := writer.SetRoots(ctx, []string{rootDir}); err != nil {
		t.Fatal(err)
	}
	if err := writer.SetScope(ctx, search.Scope{"": true}); err != nil {
		t.Fatal(err)
	}

	// 1. Markdown + Swift code + XLSX workbook + PNG image.
	if err := os.WriteFile(filepath.Join(rootDir, "项目季度合同.md"), []byte("甲乙双方确认本地检索模块交付验收"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootDir, "QueryRouter.swift"), []byte("struct ReadonlyMCPHandler { func dispatchJSONRPC() {} }\n"), 0600); err != nil {
		t.Fatal(err)
	}

	xlsxPath = filepath.Join(rootDir, "年度预算.xlsx")
	zf, err := os.Create(xlsxPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(zf)
	for name, body := range map[string]string{
		"xl/sharedStrings.xml":       `<sst><si><t>推理服务器采购</t></si></sst>`,
		"xl/workbook.xml":            `<workbook xmlns:r="r"><sheets><sheet name="硬件预算" sheetId="1" r:id="rId1"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<Relationships><Relationship Id="rId1" Target="worksheets/sheet1.xml"/></Relationships>`,
		"xl/worksheets/sheet1.xml":   `<worksheet><sheetData><row><c t="s"><v>0</v></c></row></sheetData></worksheet>`,
	} {
		w, cErr := zw.Create(name)
		if cErr != nil {
			t.Fatal(cErr)
		}
		if _, wErr := w.Write([]byte(body)); wErr != nil {
			t.Fatal(wErr)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zf.Close(); err != nil {
		t.Fatal(err)
	}

	img := image.NewRGBA(image.Rect(0, 0, 160, 160))
	for y := range 160 {
		for x := range 160 {
			img.SetRGBA(x, y, color.RGBA{R: 30, G: 144, B: 255, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	imgPath = filepath.Join(rootDir, "blueprint.png")
	if err := os.WriteFile(imgPath, pngBuf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}

	if _, err := writer.ScanNames(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Extract(ctx, nil); err != nil {
		t.Fatal(err)
	}
	return indexDir, rootDir, xlsxPath, imgPath, writer
}

// startMockLoopbackLlama runs an in-process HTTP server speaking llama.cpp's
// /health and /v1/embeddings endpoints on 127.0.0.1 and writes embedding-endpoint.json.
func startMockLoopbackLlama(t *testing.T, indexDir string) *embedding.Client {
	t.Helper()
	const token = "test-loopback-secret"
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	mux.HandleFunc("/v1/embeddings", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		var req struct {
			Input any `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		count := 1
		if arr, ok := req.Input.([]any); ok {
			// Media passes [{"content": [...]}], Documents passes ["...", "..."].
			if len(arr) > 0 {
				if _, isStr := arr[0].(string); isStr {
					count = len(arr)
				}
			}
		}
		vec := make([]float32, embedding.Dimensions)
		vec[0] = 1.0
		type item struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		}
		data := make([]item, count)
		for i := range count {
			data[i] = item{Index: i, Embedding: vec}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	})

	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })

	port := ln.Addr().(*net.TCPAddr).Port
	rec, _ := json.Marshal(map[string]any{"port": port, "key": token, "pid": os.Getpid()})
	epPath := filepath.Join(indexDir, "embedding-endpoint.json")
	if err := os.WriteFile(epPath, rec, 0600); err != nil {
		t.Fatal(err)
	}

	client, ok := embedding.Attach(t.Context(), indexDir)
	if !ok || client == nil {
		t.Fatal("expected embedding.Attach to connect to mock loopback server")
	}
	return client
}

func TestCLIDispatchLeavesDesktopLaunchUntouched(t *testing.T) {
	if handled, _ := maybeRunCLI(nil, &bytes.Buffer{}, &bytes.Buffer{}); handled {
		t.Fatal("empty args must launch desktop GUI")
	}
	if handled, _ := maybeRunCLI([]string{"-psn_0_12345"}, &bytes.Buffer{}, &bytes.Buffer{}); handled {
		t.Fatal("macOS launchd -psn argument must launch desktop GUI")
	}
	var out bytes.Buffer
	if handled, code := maybeRunCLI([]string{"--version"}, &out, &bytes.Buffer{}); !handled || code != 0 || !strings.Contains(out.String(), "kestray") {
		t.Fatalf("unexpected --version result: handled=%v code=%d out=%q", handled, code, out.String())
	}
}

func TestReadOnlyCLISearchReadStatusAndDesktopSemanticReuse(t *testing.T) {
	indexDir, _, xlsxPath, imgPath, writer := setupSampleCatalogForCLI(t)
	// Keep writer open concurrently to prove CLI runs strictly read-only alongside desktop app!
	defer writer.Close()

	// 1. Offline semantic fallback: lexical + Pinyin + XLSX sheet search works with zero model running.
	var out, errOut bytes.Buffer
	handled, code := maybeRunCLI([]string{"search", "--json", "--index", indexDir, "推理服务器采购"}, &out, &errOut)
	if !handled || code != 0 {
		t.Fatalf("CLI search failed: code=%d stderr=%s", code, errOut.String())
	}
	var resp cliSearchResponse
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.SemanticMode != "offline" || resp.Count != 1 || resp.Hits[0].Path != xlsxPath || resp.Hits[0].Page != 1 {
		t.Fatalf("unexpected offline CLI search response: %+v", resp)
	}

	// Pinyin search via CLI.
	out.Reset()
	_, code = maybeRunCLI([]string{"search", "--json", "--index", indexDir, "xmjdht"}, &out, &errOut)
	if code != 0 || json.Unmarshal(out.Bytes(), &resp) != nil || resp.Count != 1 || resp.Hits[0].Name != "项目季度合同.md" {
		t.Fatalf("expected Pinyin hit via CLI, got code=%d resp=%+v", code, resp)
	}

	// 2. Attach mock desktop semantic server, encode catalog vectors, and test hybrid + image CLI search.
	client := startMockLoopbackLlama(t, indexDir)
	if _, err := writer.Encode(t.Context(), client, nil); err != nil {
		t.Fatal(err)
	}

	out.Reset()
	_, code = maybeRunCLI([]string{"status", "--json", "--index", indexDir}, &out, &errOut)
	if code != 0 {
		t.Fatalf("status failed: %s", errOut.String())
	}
	var st cliStatusResponse
	if err := json.Unmarshal(out.Bytes(), &st); err != nil || !st.DesktopSemantic || st.Totals.Entries < 4 {
		t.Fatalf("unexpected status response: %+v err=%v", st, err)
	}

	out.Reset()
	_, code = maybeRunCLI([]string{"search", "--json", "--index", indexDir, "--image", imgPath, "--kind", "image"}, &out, &errOut)
	if code != 0 || json.Unmarshal(out.Bytes(), &resp) != nil {
		t.Fatalf("CLI image search failed: code=%d stderr=%s", code, errOut.String())
	}
	if resp.SemanticMode != "desktop" || resp.Count != 1 || resp.Hits[0].Path != imgPath || !resp.Hits[0].Semantic {
		t.Fatalf("unexpected CLI image search response: %+v", resp)
	}

	// 3. Read indexed chunks of the XLSX file directly from read-only SQLite.
	out.Reset()
	_, code = maybeRunCLI([]string{"read", "--json", "--index", indexDir, "--page", "1", xlsxPath}, &out, &errOut)
	if code != 0 || !strings.Contains(out.String(), "推理服务器采购") {
		t.Fatalf("CLI read failed: code=%d out=%s stderr=%s", code, out.String(), errOut.String())
	}
}

func TestMCPStdioServerNewlineAndFramed(t *testing.T) {
	indexDir, _, xlsxPath, imgPath, writer := setupSampleCatalogForCLI(t)
	defer writer.Close()
	client := startMockLoopbackLlama(t, indexDir)
	if _, err := writer.Encode(t.Context(), client, nil); err != nil {
		t.Fatal(err)
	}

	svc, err := openCLIService(indexDir, false, false)
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()

	// 1. Standard MCP newline-delimited JSON-RPC 2.0 session.
	requests := []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		fmt.Sprintf(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"search_files","arguments":{"query":"dispatchJSONRPC"}}}`),
		fmt.Sprintf(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"search_by_image","arguments":{"image_path":%q,"kind":"image"}}}`, imgPath),
		fmt.Sprintf(`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"read_file_index","arguments":{"path":%q,"page":1}}}`, xlsxPath),
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"index_status","arguments":{}}}`,
	}
	in := strings.NewReader(strings.Join(requests, "\n") + "\n")
	var out bytes.Buffer
	if err := serveMCP(t.Context(), in, &out, svc); err != nil && !strings.Contains(err.Error(), "EOF") {
		t.Fatalf("serveMCP unexpected error: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	// Notification has no response -> 6 responses for 6 requests with IDs.
	if len(lines) != 6 {
		t.Fatalf("expected 6 JSON-RPC responses, got %d:\n%s", len(lines), out.String())
	}
	if !strings.Contains(lines[0], `"protocolVersion":"2025-03-26"`) {
		t.Fatalf("unexpected initialize response: %s", lines[0])
	}
	if !strings.Contains(lines[1], `"search_files"`) || !strings.Contains(lines[1], `"search_by_image"`) {
		t.Fatalf("unexpected tools/list response: %s", lines[1])
	}
	if !strings.Contains(lines[2], "QueryRouter.swift") || strings.Contains(lines[2], `"isError":true`) {
		t.Fatalf("unexpected search_files response: %s", lines[2])
	}
	if !strings.Contains(lines[3], "blueprint.png") || strings.Contains(lines[3], `"isError":true`) {
		t.Fatalf("unexpected search_by_image response: %s", lines[3])
	}
	if !strings.Contains(lines[4], "推理服务器采购") || strings.Contains(lines[4], `"isError":true`) {
		t.Fatalf("unexpected read_file_index response: %s", lines[4])
	}
	if !strings.Contains(lines[5], `\"desktop_semantic_active\": true`) {
		t.Fatalf("unexpected index_status response: %s", lines[5])
	}

	// 2. Content-Length framed transport check.
	pingBody := `{"jsonrpc":"2.0","id":99,"method":"ping"}`
	framedIn := strings.NewReader(fmt.Sprintf("Content-Length: %d\r\n\r\n%s", len(pingBody), pingBody))
	out.Reset()
	_ = serveMCP(t.Context(), framedIn, &out, svc)
	if !strings.HasPrefix(out.String(), "Content-Length:") || !strings.Contains(out.String(), `"id":99`) {
		t.Fatalf("unexpected Content-Length framed response: %q", out.String())
	}
}

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"kestray/internal/embedding"
	"kestray/internal/i18n"
	"kestray/internal/search"
)

const kestrayVersion = "0.0.1"

func maybeRunCLI(args []string, stdout, stderr io.Writer) (bool, int) {
	if len(args) == 0 {
		return false, 0
	}
	switch args[0] {
	case "search", "query":
		return true, runSearchCLI(args[1:], stdout, stderr)
	case "read":
		return true, runReadCLI(args[1:], stdout, stderr)
	case "status":
		return true, runStatusCLI(args[1:], stdout, stderr)
	case "mcp":
		return true, runMCPCLI(args[1:], os.Stdin, stdout, stderr)
	case "version", "--version", "-v":
		fmt.Fprintln(stdout, "kestray "+kestrayVersion)
		return true, 0
	case "help", "--help", "-h":
		printCLIUsage(stdout)
		return true, 0
	default:
		return false, 0
	}
}

func printCLIUsage(w io.Writer) {
	fmt.Fprint(w, i18n.T(`Kestray 本地只读命令行与 MCP 服务

用法:
  kestray                          启动桌面客户端
  kestray search [选项] <关键词>   只读检索本机文件、正文、OCR、语音与字幕
  kestray search --image <图片>    使用参考图片执行本机以图搜图（可叠加筛选词）
  kestray read [选项] <文件路径>   读取已索引文件的正文分段、页码或音视频转写
  kestray status [--json]          查看在线磁盘与索引统计状态
  kestray mcp [--semantic]         启动标准 stdio MCP Server 供本地 AI Agent 调用
  kestray version                  显示版本号

常用选项:
  --json           输出结构化 JSON
  --kind <类型>    按类型过滤 (doc | pdf | image | audio | video | folder)
  --image <路径>   指定以图搜图的本地参考图片 (PNG / JPEG / WebP / BMP)
  --limit <数量>   最大返回条数 (默认 20，最大 100)
  --semantic       若桌面端未开启语义服务，临时拉起本机向量模型完成检索
  --no-semantic    仅执行关键词、拼音与条件筛选，不连接向量模型
  --index <目录>   自定义只读索引目录 (默认读取本机 Kestray 用户数据目录)
`))
}

func resolveDefaultIndexDir(override string) (string, error) {
	if override != "" {
		return override, nil
	}
	if env := strings.TrimSpace(os.Getenv("KESTRAY_INDEX_DIR")); env != "" {
		return env, nil
	}
	cfg, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	for _, appName := range []string{"Kestray", "kestray"} {
		candidate := filepath.Join(cfg, appName, "index")
		if info, statErr := os.Stat(filepath.Join(candidate, "index.sqlite")); statErr == nil && info.Mode().IsRegular() {
			return candidate, nil
		}
	}
	return filepath.Join(cfg, "Kestray", "index"), nil
}

func resolveCLIResourcesAndModels(indexDir string) (resources, models string) {
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		// macOS .app bundle: Contents/MacOS/kestray -> Contents/Resources
		if filepath.Base(exeDir) == "MacOS" && filepath.Base(filepath.Dir(exeDir)) == "Contents" {
			resources = filepath.Join(filepath.Dir(exeDir), "Resources")
		} else {
			resources = exeDir
		}
	}
	dataDir := filepath.Dir(indexDir)
	models = modelDir(resources, dataDir)
	return resources, models
}

// cliService wraps a strictly read-only *search.Index and an optional semantic
// encoder (preferring the already-running desktop server, or an on-demand child
// server when allowSpawn is true).
type cliService struct {
	index        *search.Index
	indexDir     string
	noSemantic   bool
	allowSpawn   bool
	ownedServer  *embedding.Server
	injectedEnc  search.Encoder
	injectedMode string
}

func openCLIService(indexOverride string, noSemantic, allowSpawn bool) (*cliService, error) {
	dir, err := resolveDefaultIndexDir(indexOverride)
	if err != nil {
		return nil, err
	}
	idx, err := search.OpenReadOnly(dir)
	if err != nil {
		return nil, err
	}
	return &cliService{
		index:      idx,
		indexDir:   idx.Dir(),
		noSemantic: noSemantic,
		allowSpawn: allowSpawn,
	}, nil
}

func (s *cliService) Close() error {
	if s.ownedServer != nil {
		s.ownedServer.Close()
		s.ownedServer = nil
	}
	if s.index != nil {
		return s.index.Close()
	}
	return nil
}

// encoder resolves an active Encoder:
// 1. Injected test encoder (if set)
// 2. Running desktop app's loopback llama-server via endpoint discovery (0ms)
// 3. On-demand spawned llama-server if s.allowSpawn (--semantic) is enabled
func (s *cliService) encoder(ctx context.Context) (search.Encoder, string, error) {
	if s.noSemantic {
		return nil, "disabled", nil
	}
	if s.injectedEnc != nil {
		mode := s.injectedMode
		if mode == "" {
			mode = "attached"
		}
		return s.injectedEnc, mode, nil
	}
	if client, ok := embedding.Attach(ctx, s.indexDir); ok {
		return client, "desktop", nil
	}
	if s.ownedServer != nil {
		return s.ownedServer, "spawned", nil
	}
	if !s.allowSpawn {
		return nil, "offline", nil
	}
	resources, models := resolveCLIResourcesAndModels(s.indexDir)
	if !embedding.Installed(models) {
		return nil, "offline", errors.New(i18n.T("未找到本地 EmbeddingGemma 2 模型权重，请先在桌面端下载或设置 KESTRAY_MODEL_DIR"))
	}
	bin, err := embedding.ServerPath(resources)
	if err != nil {
		return nil, "offline", err
	}
	srv, err := embedding.Start(context.Background(), bin, models, io.Discard)
	if err != nil {
		return nil, "offline", err
	}
	s.ownedServer = srv
	return srv, "spawned", nil
}

type cliHitJSON struct {
	Path     string  `json:"path"`
	Name     string  `json:"name"`
	Kind     string  `json:"kind"`
	Source   string  `json:"source"`
	Location string  `json:"location"`
	Page     int     `json:"page,omitempty"`
	StartMS  int64   `json:"start_ms,omitempty"`
	EndMS    int64   `json:"end_ms,omitempty"`
	Bytes    int64   `json:"bytes"`
	Modified string  `json:"modified,omitempty"`
	Semantic bool    `json:"semantic,omitempty"`
	Score    float32 `json:"score,omitempty"`
	Excerpt  string  `json:"excerpt,omitempty"`
}

type cliSearchResponse struct {
	Query        string       `json:"query"`
	Kind         string       `json:"kind,omitempty"`
	Image        string       `json:"image,omitempty"`
	SemanticMode string       `json:"semantic_mode"`
	Count        int          `json:"count"`
	Hits         []cliHitJSON `json:"hits"`
}

func formatHitsJSON(hits []search.Hit, query string, limit int) []cliHitJSON {
	if limit > 0 && len(hits) > limit {
		hits = hits[:limit]
	}
	out := make([]cliHitJSON, len(hits))
	for i, h := range hits {
		var modStr string
		if h.Modified > 0 {
			modStr = time.Unix(0, h.Modified).Format(time.RFC3339)
		}
		excerpt := ""
		if h.Source != "name" && h.Body != "" {
			excerpt = compactOneLine(h.Excerpt(query, 180))
		}
		out[i] = cliHitJSON{
			Path:     h.Path,
			Name:     h.Name(),
			Kind:     h.Kind,
			Source:   h.Source,
			Location: h.Location(),
			Page:     h.Page,
			StartMS:  h.Start,
			EndMS:    h.End,
			Bytes:    h.Size,
			Modified: modStr,
			Semantic: h.Semantic,
			Score:    h.Score,
			Excerpt:  excerpt,
		}
	}
	return out
}

func (s *cliService) executeSearch(ctx context.Context, query, kind, imagePath string, limit int) (cliSearchResponse, error) {
	if limit <= 0 {
		limit = 20
	}
	limit = min(limit, 100)

	resp := cliSearchResponse{
		Query:        query,
		Kind:         kind,
		Image:        imagePath,
		SemanticMode: "offline",
	}

	if imagePath != "" {
		if s.noSemantic {
			return resp, errors.New(i18n.T("以图搜图依赖语义向量编码器，不能与 --no-semantic 同时使用"))
		}
		imgBytes, _, err := search.LoadQueryImage(imagePath)
		if err != nil {
			return resp, err
		}
		enc, mode, err := s.encoder(ctx)
		resp.SemanticMode = mode
		if err != nil {
			return resp, err
		}
		if enc == nil {
			return resp, errors.New(i18n.T("桌面端语义服务当前未运行；请开启桌面端语义搜索，或在命令中加上 --semantic"))
		}
		hits, err := s.index.SearchImage(ctx, enc, imgBytes, query, kind)
		if err != nil {
			return resp, err
		}
		resp.Hits = formatHitsJSON(hits, query, limit)
		resp.Count = len(resp.Hits)
		return resp, nil
	}

	hits, err := s.index.Search(ctx, query, kind)
	if err != nil {
		return resp, err
	}
	pq := search.ParseQuery(query, kind, time.Now())
	if !s.noSemantic && strings.TrimSpace(pq.Text) != "" {
		enc, mode, encErr := s.encoder(ctx)
		resp.SemanticMode = mode
		if encErr != nil && s.allowSpawn {
			return resp, encErr
		}
		if enc != nil {
			if merged, rErr := s.index.Related(ctx, enc, query, kind, hits); rErr == nil {
				hits = merged
			}
		}
	} else if s.noSemantic {
		resp.SemanticMode = "disabled"
	}

	resp.Hits = formatHitsJSON(hits, query, limit)
	resp.Count = len(resp.Hits)
	return resp, nil
}

func runSearchCLI(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("kestray search", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		asJSON     = fs.Bool("json", false, i18n.T("输出 JSON"))
		kind       = fs.String("kind", "", i18n.T("类型过滤 (doc|pdf|image|audio|video|folder)"))
		imagePath  = fs.String("image", "", i18n.T("以图搜图参考图片路径"))
		limit      = fs.Int("limit", 20, i18n.T("最大结果数 (1..100)"))
		semantic   = fs.Bool("semantic", false, i18n.T("未连接桌面语义服务时临时启动本机向量模型"))
		noSemantic = fs.Bool("no-semantic", false, i18n.T("禁用语义向量检索"))
		indexDir   = fs.String("index", "", i18n.T("索引目录路径"))
	)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	query := strings.TrimSpace(strings.Join(fs.Args(), " "))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	svc, err := openCLIService(*indexDir, *noSemantic, *semantic)
	if err != nil {
		fmt.Fprintln(stderr, i18n.T("错误:"), err)
		return 1
	}
	defer svc.Close()

	resp, err := svc.executeSearch(ctx, query, strings.TrimSpace(*kind), strings.TrimSpace(*imagePath), *limit)
	if err != nil {
		fmt.Fprintln(stderr, i18n.T("错误:"), err)
		return 1
	}

	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(resp)
		return 0
	}

	if len(resp.Hits) == 0 {
		fmt.Fprintln(stdout, i18n.T("未找到匹配结果"))
		return 0
	}
	for i, h := range resp.Hits {
		tag := h.Kind + " · " + h.Location
		if h.Semantic {
			tag += fmt.Sprintf(i18n.T(" · 语义 %.2f"), h.Score)
		}
		fmt.Fprintf(stdout, "%2d. [%s] %s\n", i+1, tag, h.Path)
		if h.Excerpt != "" {
			fmt.Fprintf(stdout, "    %s\n", h.Excerpt)
		}
	}
	return 0
}

func runReadCLI(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("kestray read", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		asJSON   = fs.Bool("json", false, i18n.T("输出 JSON"))
		page     = fs.Int("page", 0, i18n.T("按页码/工作表/章节过滤 (从 1 开始)"))
		startMS  = fs.Int64("start-ms", 0, i18n.T("起始毫秒时间戳"))
		endMS    = fs.Int64("end-ms", 0, i18n.T("结束毫秒时间戳"))
		limit    = fs.Int("limit", 50, i18n.T("最大分段条数 (默认 50，最大 200)"))
		indexDir = fs.String("index", "", i18n.T("索引目录路径"))
	)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() == 0 {
		fmt.Fprintln(stderr, i18n.T("用法: kestray read [选项] <文件绝对路径>"))
		return 2
	}
	target := fs.Arg(0)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	svc, err := openCLIService(*indexDir, true, false)
	if err != nil {
		fmt.Fprintln(stderr, i18n.T("错误:"), err)
		return 1
	}
	defer svc.Close()

	parts, err := svc.index.ReadFileParts(ctx, target, *page, *startMS, *endMS, *limit)
	if err != nil {
		fmt.Fprintln(stderr, i18n.T("错误:"), err)
		return 1
	}
	if *asJSON {
		type partJSON struct {
			Source   string `json:"source"`
			Location string `json:"location"`
			Page     int    `json:"page,omitempty"`
			StartMS  int64  `json:"start_ms,omitempty"`
			EndMS    int64  `json:"end_ms,omitempty"`
			Body     string `json:"body"`
		}
		items := make([]partJSON, len(parts))
		for i, p := range parts {
			items[i] = partJSON{
				Source:   p.Source,
				Location: p.Location(),
				Page:     p.Page,
				StartMS:  p.Start,
				EndMS:    p.End,
				Body:     p.Body,
			}
		}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(map[string]any{
			"path":  filepath.Clean(target),
			"count": len(items),
			"parts": items,
		})
		return 0
	}

	if len(parts) == 0 {
		fmt.Fprintln(stdout, i18n.T("该文件暂无已索引的正文或转写片段"))
		return 0
	}
	for _, p := range parts {
		fmt.Fprintf(stdout, "[%s] %s\n", p.Location(), p.Body)
	}
	return 0
}

type cliStatusResponse struct {
	IndexDir        string         `json:"index_dir"`
	DesktopSemantic bool           `json:"desktop_semantic_active"`
	Drives          []search.Drive `json:"drives"`
	Totals          search.Totals  `json:"totals"`
}

func (s *cliService) collectStatus(ctx context.Context) (cliStatusResponse, error) {
	drives, err := s.index.Drives(ctx)
	if err != nil {
		return cliStatusResponse{}, err
	}
	totals, err := s.index.ReadTotals(ctx)
	if err != nil {
		return cliStatusResponse{}, err
	}
	_, desktopActive := embedding.Attach(ctx, s.indexDir)
	if s.injectedEnc != nil {
		desktopActive = true
	}
	return cliStatusResponse{
		IndexDir:        s.indexDir,
		DesktopSemantic: desktopActive,
		Drives:          drives,
		Totals:          totals,
	}, nil
}

func runStatusCLI(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("kestray status", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		asJSON   = fs.Bool("json", false, i18n.T("输出 JSON"))
		indexDir = fs.String("index", "", i18n.T("索引目录路径"))
	)
	if err := fs.Parse(args); err != nil {
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	svc, err := openCLIService(*indexDir, true, false)
	if err != nil {
		fmt.Fprintln(stderr, i18n.T("错误:"), err)
		return 1
	}
	defer svc.Close()

	st, err := svc.collectStatus(ctx)
	if err != nil {
		fmt.Fprintln(stderr, i18n.T("错误:"), err)
		return 1
	}
	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(st)
		return 0
	}
	semLabel := i18n.T("未运行（自动降级为关键词+拼音检索）")
	if st.DesktopSemantic {
		semLabel = i18n.T("运行中（可直接复用本地语义向量）")
	}
	fmt.Fprintf(stdout, i18n.T("索引目录: %s\n"), st.IndexDir)
	fmt.Fprintf(stdout, i18n.T("桌面语义服务: %s\n"), semLabel)
	fmt.Fprintf(stdout, i18n.T("在线磁盘: %d 个 | 总条目: %d | 正文已读: %d/%d | 语义已编码: %d/%d | 音频: %d | 视频: %d\n"),
		len(st.Drives), st.Totals.Entries, st.Totals.Read, st.Totals.Texts,
		st.Totals.Encoded, st.Totals.Eligible, st.Totals.Audio, st.Totals.Videos)
	return 0
}

func runMCPCLI(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("kestray mcp", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		semantic   = fs.Bool("semantic", false, i18n.T("未连接桌面语义服务时按需拉起本机向量模型"))
		noSemantic = fs.Bool("no-semantic", false, i18n.T("禁用语义向量检索"))
		indexDir   = fs.String("index", "", i18n.T("索引目录路径"))
	)
	if err := fs.Parse(args); err != nil {
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	svc, err := openCLIService(*indexDir, *noSemantic, *semantic)
	if err != nil {
		fmt.Fprintln(stderr, "kestray mcp:", err)
		return 1
	}
	defer svc.Close()

	if err := serveMCP(ctx, stdin, stdout, svc); err != nil && !errors.Is(err, io.EOF) {
		fmt.Fprintln(stderr, "kestray mcp:", err)
		return 1
	}
	return 0
}

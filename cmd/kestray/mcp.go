package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

type jsonRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type jsonRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *jsonRPCError   `json:"error,omitempty"`
}

type jsonRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// serveMCP implements the Model Context Protocol (MCP) stdio transport over
// JSON-RPC 2.0, supporting both official newline-delimited JSON messages and
// Content-Length header framing.
func serveMCP(ctx context.Context, in io.Reader, out io.Writer, svc *cliService) error {
	reader := bufio.NewReaderSize(in, 64<<10)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		payload, framed, err := readMCPMessage(reader)
		if err != nil {
			return err
		}
		if len(bytes.TrimSpace(payload)) == 0 {
			continue
		}
		var req jsonRPCRequest
		if err := json.Unmarshal(payload, &req); err != nil {
			resp := jsonRPCResponse{
				JSONRPC: "2.0",
				ID:      json.RawMessage("null"),
				Error:   &jsonRPCError{Code: -32700, Message: "Parse error: " + err.Error()},
			}
			if wErr := writeMCPMessage(out, resp, framed); wErr != nil {
				return wErr
			}
			continue
		}

		// JSON-RPC notifications omit "id" and must never receive a response.
		if len(req.ID) == 0 {
			continue
		}

		resp := handleMCPRequest(ctx, req, svc)
		if err := writeMCPMessage(out, resp, framed); err != nil {
			return err
		}
	}
}

func readMCPMessage(r *bufio.Reader) ([]byte, bool, error) {
	for {
		line, err := r.ReadBytes('\n')
		if err != nil && len(line) == 0 {
			return nil, false, err
		}
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) == 0 {
			if err != nil {
				return nil, false, err
			}
			continue
		}
		if trimmed[0] == '{' || trimmed[0] == '[' {
			return trimmed, false, nil
		}
		// Content-Length framed transport.
		contentLen := -1
		for {
			header := strings.TrimSpace(string(line))
			if header == "" {
				break
			}
			if k, v, ok := strings.Cut(header, ":"); ok && strings.EqualFold(strings.TrimSpace(k), "Content-Length") {
				n, convErr := strconv.Atoi(strings.TrimSpace(v))
				if convErr != nil || n < 0 || n > 16<<20 {
					return nil, true, errors.New("invalid MCP Content-Length")
				}
				contentLen = n
			}
			line, err = r.ReadBytes('\n')
			if err != nil && len(line) == 0 {
				return nil, true, err
			}
		}
		if contentLen < 0 {
			return nil, true, errors.New("missing MCP Content-Length header")
		}
		body := make([]byte, contentLen)
		if _, err := io.ReadFull(r, body); err != nil {
			return nil, true, err
		}
		return body, true, nil
	}
}

func writeMCPMessage(w io.Writer, resp jsonRPCResponse, framed bool) error {
	raw, err := json.Marshal(resp)
	if err != nil {
		return err
	}
	if framed {
		if _, err := fmt.Fprintf(w, "Content-Length: %d\r\n\r\n", len(raw)); err != nil {
			return err
		}
		_, err = w.Write(raw)
		return err
	}
	raw = append(raw, '\n')
	_, err = w.Write(raw)
	return err
}

func negotiateMCPVersion(clientVersion string) string {
	switch clientVersion {
	case "2024-11-05", "2025-03-26", "2025-06-18":
		return clientVersion
	default:
		return "2024-11-05"
	}
}

func handleMCPRequest(ctx context.Context, req jsonRPCRequest, svc *cliService) jsonRPCResponse {
	switch req.Method {
	case "initialize":
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &params)
		return jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": negotiateMCPVersion(params.ProtocolVersion),
				"capabilities": map[string]any{
					"tools": map[string]any{},
				},
				"serverInfo": map[string]any{
					"name":    "kestray",
					"version": kestrayVersion,
				},
			},
		}

	case "ping":
		return jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{},
		}

	case "tools/list":
		return jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"tools": mcpToolDefinitions(),
			},
		}

	case "tools/call":
		var call struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &call); err != nil {
			return jsonRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &jsonRPCError{Code: -32602, Message: "Invalid tool call params: " + err.Error()},
			}
		}
		res, isErr := executeMCPTool(ctx, svc, call.Name, call.Arguments)
		textBytes, _ := json.MarshalIndent(res, "", "  ")
		return jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"content": []map[string]any{
					{"type": "text", "text": string(textBytes)},
				},
				"isError": isErr,
			},
		}

	default:
		return jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &jsonRPCError{Code: -32601, Message: "Method not found: " + req.Method},
		}
	}
}

func mcpToolDefinitions() []map[string]any {
	return []map[string]any{
		{
			"name":        "search_files",
			"description": "Search local files, document text (Markdown, TXT, DOCX, XLSX, PPTX, EPUB, PDF, source code), image OCR, audio Whisper transcripts, and video subtitles/frames in Kestray's read-only index. Supports inline filters such as 'pdf:合同', '.xlsx', 'in:Documents', '>10mb', 'today', '7d', '30d', Pinyin filename matching, and hybrid local semantic search.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{
						"type":        "string",
						"description": "Keywords, natural-language concept, and/or inline filters (e.g. '.xlsx 预算', 'in:Design 登录', '7d 会议').",
					},
					"kind": map[string]any{
						"type":        "string",
						"description": "Optional file kind filter: doc, pdf, image, audio, video, or folder.",
						"enum":        []string{"", "doc", "pdf", "image", "audio", "video", "folder"},
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "Maximum number of hits to return (default 20, max 100).",
					},
				},
				"required": []string{"query"},
			},
		},
		{
			"name":        "search_by_image",
			"description": "Find visually or semantically similar local photos, design assets, and video frames given a local reference image path using Kestray's EmbeddingGemma 2 multimodal index.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"image_path": map[string]any{
						"type":        "string",
						"description": "Absolute path to a local PNG, JPEG, WebP, or BMP reference image.",
					},
					"filter": map[string]any{
						"type":        "string",
						"description": "Optional inline filters or refinement text (e.g. 'video:', 'in:Design', '30d').",
					},
					"kind": map[string]any{
						"type":        "string",
						"description": "Optional file kind filter (e.g. 'image' or 'video').",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "Maximum number of visual hits to return (default 15, max 24).",
					},
				},
				"required": []string{"image_path"},
			},
		},
		{
			"name":        "read_file_index",
			"description": "Read already-extracted text chunks, PDF/PPTX pages, XLSX sheets, EPUB chapters, image OCR text, audio transcripts, or video subtitles for an indexed file path without re-parsing the original file.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path": map[string]any{
						"type":        "string",
						"description": "Absolute path of the indexed file.",
					},
					"page": map[string]any{
						"type":        "integer",
						"description": "Optional 1-based page/sheet/chapter number.",
					},
					"start_ms": map[string]any{
						"type":        "integer",
						"description": "Optional start timestamp in milliseconds for audio/video transcripts or subtitles.",
					},
					"end_ms": map[string]any{
						"type":        "integer",
						"description": "Optional end timestamp in milliseconds for audio/video transcripts or subtitles.",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "Maximum number of indexed chunks to return (default 50, max 200).",
					},
				},
				"required": []string{"path"},
			},
		},
		{
			"name":        "index_status",
			"description": "Inspect Kestray's online drives, indexed file/text/vector/media counts, and whether the local semantic embedding service is active.",
			"inputSchema": map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
	}
}

func executeMCPTool(ctx context.Context, svc *cliService, name string, rawArgs json.RawMessage) (any, bool) {
	switch name {
	case "search_files":
		var args struct {
			Query string `json:"query"`
			Kind  string `json:"kind"`
			Limit int    `json:"limit"`
		}
		if len(rawArgs) > 0 {
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return map[string]string{"error": err.Error()}, true
			}
		}
		resp, err := svc.executeSearch(ctx, args.Query, args.Kind, "", args.Limit)
		if err != nil {
			return map[string]string{"error": err.Error()}, true
		}
		return resp, false

	case "search_by_image":
		var args struct {
			ImagePath string `json:"image_path"`
			Filter    string `json:"filter"`
			Kind      string `json:"kind"`
			Limit     int    `json:"limit"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return map[string]string{"error": err.Error()}, true
		}
		if strings.TrimSpace(args.ImagePath) == "" {
			return map[string]string{"error": "image_path is required"}, true
		}
		limit := args.Limit
		if limit <= 0 {
			limit = 15
		}
		resp, err := svc.executeSearch(ctx, args.Filter, args.Kind, args.ImagePath, limit)
		if err != nil {
			return map[string]string{"error": err.Error()}, true
		}
		return resp, false

	case "read_file_index":
		var args struct {
			Path    string `json:"path"`
			Page    int    `json:"page"`
			StartMS int64  `json:"start_ms"`
			EndMS   int64  `json:"end_ms"`
			Limit   int    `json:"limit"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return map[string]string{"error": err.Error()}, true
		}
		if strings.TrimSpace(args.Path) == "" {
			return map[string]string{"error": "path is required"}, true
		}
		parts, err := svc.index.ReadFileParts(ctx, args.Path, args.Page, args.StartMS, args.EndMS, args.Limit)
		if err != nil {
			return map[string]string{"error": err.Error()}, true
		}
		type item struct {
			Source   string `json:"source"`
			Location string `json:"location"`
			Page     int    `json:"page,omitempty"`
			StartMS  int64  `json:"start_ms,omitempty"`
			EndMS    int64  `json:"end_ms,omitempty"`
			Body     string `json:"body"`
		}
		items := make([]item, len(parts))
		for i, p := range parts {
			items[i] = item{
				Source:   p.Source,
				Location: p.Location(),
				Page:     p.Page,
				StartMS:  p.Start,
				EndMS:    p.End,
				Body:     p.Body,
			}
		}
		return map[string]any{
			"path":  args.Path,
			"count": len(items),
			"parts": items,
		}, false

	case "index_status":
		st, err := svc.collectStatus(ctx)
		if err != nil {
			return map[string]string{"error": err.Error()}, true
		}
		return st, false

	default:
		return map[string]string{"error": "unknown tool: " + name}, true
	}
}

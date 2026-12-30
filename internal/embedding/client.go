package embedding

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"time"

	"kestray/internal/i18n"
)

const Dimensions = 768

type Vector [Dimensions]float32

type Client struct {
	url, key string
	http     *http.Client
}

func localClient(port int, key string) *Client {
	return &Client{
		url: fmt.Sprintf("http://127.0.0.1:%d", port), key: key,
		http: &http.Client{
			Transport: &http.Transport{
				Proxy:               nil,
				IdleConnTimeout:     30 * time.Second,
				MaxIdleConnsPerHost: 8,
				MaxConnsPerHost:     8,
			},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
			Timeout:       90 * time.Second,
		},
	}
}

// Concurrency matches llama-server's --parallel slot count.
func (c *Client) Concurrency() int { return 4 }

type Document struct {
	Name, Body string
}

func (c *Client) Query(ctx context.Context, query string) (Vector, error) {
	return c.embed(ctx, "task: search result | query: "+query)
}
func (c *Client) Document(ctx context.Context, name, body string) (Vector, error) {
	return c.embed(ctx, "title: "+name+" | text: "+body)
}
func (c *Client) Documents(ctx context.Context, docs []Document) ([]Vector, error) {
	if len(docs) == 0 {
		return nil, nil
	}
	inputs := make([]string, len(docs))
	for i, d := range docs {
		inputs[i] = "title: " + d.Name + " | text: " + d.Body
	}
	return c.embedBatch(ctx, inputs, len(docs))
}

// The model's search prefixes apply only to text. Supply actual media bytes,
// never the file path, OCR transcript or a caption in their place.
func (c *Client) Media(ctx context.Context, mime string, data []byte) (Vector, error) {
	type object = map[string]any
	encoded := base64.StdEncoding.EncodeToString(data)
	var part object
	if mime == "audio/wav" {
		part = object{"type": "input_audio", "input_audio": object{"format": "wav", "data": encoded}}
	} else {
		part = object{"type": "image_url", "image_url": object{"url": "data:" + mime + ";base64," + encoded}}
	}
	return c.embed(ctx, []object{{"content": []object{part}}})
}

func (c *Client) embed(ctx context.Context, input any) (Vector, error) {
	vecs, err := c.embedBatch(ctx, input, 1)
	if err != nil {
		return Vector{}, err
	}
	return vecs[0], nil
}

func (c *Client) embedBatch(ctx context.Context, input any, count int) ([]Vector, error) {
	payload, err := json.Marshal(map[string]any{"model": "embeddinggemma-2", "input": input, "encoding_format": "float"})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url+"/v1/embeddings", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.key)
	response, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf(i18n.T("本地 llama.cpp 返回 %s"), response.Status)
	}
	var decoded struct {
		Data []struct {
			Index     int
			Embedding []float32
		}
	}
	limit := int64(max(1<<20, count*(256<<10)))
	if err := json.NewDecoder(io.LimitReader(response.Body, limit)).Decode(&decoded); err != nil {
		return nil, err
	}
	if len(decoded.Data) != count {
		return nil, errors.New(i18n.T("需要一组 768 维向量，请检查 EmbeddingGemma 2 配置"))
	}
	out := make([]Vector, count)
	seen := make([]bool, count)
	for _, item := range decoded.Data {
		if item.Index < 0 || item.Index >= count || seen[item.Index] {
			return nil, errors.New(i18n.T("模型返回向量索引无效"))
		}
		if len(item.Embedding) != Dimensions {
			return nil, errors.New(i18n.T("需要一组 768 维向量，请检查 EmbeddingGemma 2 配置"))
		}
		var v Vector
		copy(v[:], item.Embedding)
		var norm float64
		for _, x := range v {
			norm += float64(x) * float64(x)
		}
		if norm == 0 || math.IsInf(norm, 0) || math.IsNaN(norm) {
			return nil, errors.New(i18n.T("模型返回无效向量"))
		}
		scale := math.Sqrt(norm)
		for i := range v {
			v[i] = float32(float64(v[i]) / scale)
		}
		out[item.Index] = v
		seen[item.Index] = true
	}
	return out, nil
}

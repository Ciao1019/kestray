package embedding

import (
	"encoding/json"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (fn transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func TestWireFormat(t *testing.T) {
	client := localClient(56789, "test")
	var payload string
	response := []float32{3, 4}
	client.http.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != "http://127.0.0.1:56789/v1/embeddings" || r.Header.Get("Authorization") != "Bearer test" {
			t.Fatal("unexpected endpoint or token")
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		payload = string(body)
		data, _ := json.Marshal(response)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"data":[{"embedding":` + string(data) + `}]}`))}, nil
	})
	if _, err := client.Query(t.Context(), "query"); err == nil {
		t.Fatal("accepted wrong dimension")
	}
	response = make([]float32, Dimensions)
	if _, err := client.Query(t.Context(), "query"); err == nil {
		t.Fatal("accepted zero vector")
	}
	response[0] = 3
	response[1] = 4
	v, err := client.Query(t.Context(), "飞机")
	if err != nil || math.Abs(float64(v[0])-.6) > .00001 || !strings.Contains(payload, "task: search result | query: 飞机") {
		t.Fatal(err, payload)
	}
	if _, err = client.Document(t.Context(), "book", "chapter"); err != nil || !strings.Contains(payload, "title: book | text: chapter") {
		t.Fatal(err, payload)
	}
	if _, err = client.Media(t.Context(), "image/png", []byte("abc")); err != nil || !strings.Contains(payload, "data:image/png;base64,YWJj") || strings.Contains(payload, "title:") {
		t.Fatal(err, payload)
	}
	if _, err = client.Media(t.Context(), "audio/wav", []byte("abc")); err != nil || !strings.Contains(payload, `"input_audio":{"data":"YWJj"`) {
		t.Fatal(err, payload)
	}
}

func TestRejectDamagedModel(t *testing.T) {
	w := weight{"test", "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad", 3}
	for _, s := range []string{"a", "abc", "abd", "abcd"} {
		if err := w.check(strings.NewReader(s), io.Discard); (err == nil) != (s == "abc") {
			t.Fatal(s, err)
		}
	}
}

func TestBatchDocuments(t *testing.T) {
	client := localClient(56789, "test")
	var payload struct {
		Input []string `json:"input"`
	}
	body := ""
	client.http.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			t.Fatal(err)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})

	v0 := make([]float32, Dimensions)
	v0[0], v0[1] = 3, 4
	v1 := make([]float32, Dimensions)
	v1[0], v1[1] = 5, 12
	b0, _ := json.Marshal(v0)
	b1, _ := json.Marshal(v1)
	// Return out-of-order indices to ensure results are reassembled by index.
	body = `{"data":[{"index":1,"embedding":` + string(b1) + `},{"index":0,"embedding":` + string(b0) + `}]}`

	vecs, err := client.Documents(t.Context(), []Document{
		{Name: "a.md", Body: "alpha"},
		{Name: "b.md", Body: "beta"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(payload.Input) != 2 || payload.Input[0] != "title: a.md | text: alpha" || payload.Input[1] != "title: b.md | text: beta" {
		t.Fatalf("unexpected batch input: %#v", payload.Input)
	}
	if len(vecs) != 2 || math.Abs(float64(vecs[0][0])-0.6) > 1e-5 || math.Abs(float64(vecs[1][0])-5.0/13.0) > 1e-5 {
		t.Fatalf("unexpected vectors: %v %v", vecs[0][:2], vecs[1][:2])
	}

	// Duplicate index must be rejected.
	body = `{"data":[{"index":0,"embedding":` + string(b0) + `},{"index":0,"embedding":` + string(b1) + `}]}`
	if _, err := client.Documents(t.Context(), []Document{{Name: "a", Body: "1"}, {Name: "b", Body: "2"}}); err == nil {
		t.Fatal("accepted duplicate index")
	}

	// Count mismatch must be rejected.
	body = `{"data":[{"index":0,"embedding":` + string(b0) + `}]}`
	if _, err := client.Documents(t.Context(), []Document{{Name: "a", Body: "1"}, {Name: "b", Body: "2"}}); err == nil {
		t.Fatal("accepted mismatched count")
	}
}

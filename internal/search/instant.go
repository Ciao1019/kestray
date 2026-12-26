package search

import (
	"context"
	"crypto/sha256"
	"reflect"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"kestray/internal/embedding"
)

// Each keystroke gets a bounded first pass. The ordinary Search pass can
// finish less common substring matches and rerank a larger candidate set
// once typing settles. Empty input already uses the recent-file index.
func NeedsFullSearch(query string) bool { return strings.TrimSpace(query) != "" }

func (x *Index) SearchInstant(ctx context.Context, query, kind string) ([]Hit, error) {
	return x.lexical(ctx, query, kind, true)
}

func phrase(text string) string {
	return `"` + strings.ReplaceAll(text, `"`, `""`) + `"`
}

// The tokenizer emits no terms for one- and two-rune phrases. Use the
// existing FTS5 vocabulary to expand a literal prefix into a few complete
// trigrams. This reads a bounded range of the dictionary, not the corpus.
// A Han character between two others also has a predictable trigram.
func (x *Index) shortTerms(ctx context.Context, q, end string, limit int) (string, error) {
	var terms []string
	seen := make(map[string]bool, limit*2)
	addPrefix := func(lo, hi string, capN int) error {
		rows, err := x.reader.QueryContext(ctx, "SELECT term FROM word_terms WHERE term>=? AND term<? LIMIT ?", lo, hi, capN)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var term string
			if err := rows.Scan(&term); err != nil {
				return err
			}
			if !seen[term] {
				seen[term] = true
				terms = append(terms, phrase(term))
			}
		}
		return rows.Err()
	}
	if r, n := utf8.DecodeRuneInString(q); n == len(q) && unicode.Is(unicode.Han, r) {
		terms = append(terms, phrase("\u200b"+q+"\u200b"))
		seen["\u200b"+q+"\u200b"] = true
		if err := addPrefix("\u200b"+q, "\u200b"+q+string(utf8.MaxRune), max(4, limit/2)); err != nil {
			return "", err
		}
	}
	if err := addPrefix(q, end, limit); err != nil {
		return "", err
	}
	if err := addPrefix(" "+q, " "+q+string(utf8.MaxRune), max(4, limit/2)); err != nil {
		return "", err
	}
	return strings.Join(terms, " OR "), nil
}

// Keep only the last query embedding across background index refreshes
// and filter changes. Never cache results, paths or stored document vectors.
// Every pass still checks current disk visibility, model and file state.
type queryCache struct {
	mu      sync.Mutex
	encoder Encoder
	query   string
	vector  embedding.Vector
	expires time.Time
}

func (c *queryCache) embed(ctx context.Context, encoder Encoder, query string) (embedding.Vector, error) {
	if err := ctx.Err(); err != nil {
		return embedding.Vector{}, err
	}
	// Don't compare an encoder whose concrete value contains slices or maps.
	if !reflect.ValueOf(encoder).Comparable() {
		return encoder.Query(ctx, query)
	}
	c.mu.Lock()
	if c.encoder == encoder && c.query == query && time.Now().Before(c.expires) {
		v := c.vector
		c.mu.Unlock()
		return v, nil
	}
	c.mu.Unlock()
	// No lock across inference. A new query can start while the old one
	// is being cancelled by the local model server.
	v, err := encoder.Query(ctx, query)
	if err == nil && ctx.Err() == nil {
		c.mu.Lock()
		c.encoder, c.query, c.vector, c.expires = encoder, query, v, time.Now().Add(30*time.Second)
		c.mu.Unlock()
	}
	return v, err
}

// Cache only the last query image vector so layering kind/path/time filters
// onto an attached image stays instantaneous without re-encoding pixels.
type imageQueryCache struct {
	mu      sync.Mutex
	encoder Encoder
	digest  [32]byte
	vector  embedding.Vector
	expires time.Time
}

func (c *imageQueryCache) embed(ctx context.Context, encoder Encoder, mime string, data []byte) (embedding.Vector, error) {
	if err := ctx.Err(); err != nil {
		return embedding.Vector{}, err
	}
	sum := sha256.Sum256(data)
	comparable := reflect.ValueOf(encoder).Comparable()
	if comparable {
		c.mu.Lock()
		if c.encoder == encoder && c.digest == sum && time.Now().Before(c.expires) {
			v := c.vector
			c.mu.Unlock()
			return v, nil
		}
		c.mu.Unlock()
	}
	v, err := encoder.Media(ctx, mime, data)
	if err == nil && ctx.Err() == nil && comparable {
		c.mu.Lock()
		c.encoder, c.digest, c.vector, c.expires = encoder, sum, v, time.Now().Add(60*time.Second)
		c.mu.Unlock()
	}
	return v, err
}

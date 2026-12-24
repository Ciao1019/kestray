package search

import (
	"cmp"
	"context"
	"database/sql"
	"slices"
	"sync"
	"time"
)

const usageSchema = `
CREATE TABLE IF NOT EXISTS usage_stats(
 target TEXT PRIMARY KEY,
 opens INTEGER NOT NULL,
 last_used INTEGER NOT NULL
);`

type usageEntry struct {
	opens    int
	lastUsed int64
}

type usageCache struct {
	mu     sync.RWMutex
	loaded bool
	items  map[string]usageEntry
}

// UsageKey returns the persistent identifier used to track launch/open frequency.
func UsageKey(h Hit) string {
	switch h.Kind {
	case App:
		if h.AppID != "" {
			return "app:" + h.AppID
		}
		return "app:" + h.Path
	case Command:
		return "cmd:" + h.AppID
	default:
		return h.Path
	}
}

func frecencyScore(e usageEntry, nowNano int64) float64 {
	if e.opens <= 0 {
		return 0
	}
	ageHours := float64(max(int64(0), nowNano-e.lastUsed)) / float64(time.Hour)
	var decay float64
	switch {
	case ageHours <= 4:
		decay = 4.0
	case ageHours <= 24:
		decay = 2.5
	case ageHours <= 24*7:
		decay = 1.5
	case ageHours <= 24*30:
		decay = 1.0
	default:
		decay = 0.5
	}
	return float64(e.opens) * decay
}

func (x *Index) ensureUsageLoaded(ctx context.Context) {
	if x == nil || x.reader == nil {
		return
	}
	x.usage.mu.RLock()
	loaded := x.usage.loaded
	x.usage.mu.RUnlock()
	if loaded {
		return
	}
	rows, err := x.reader.QueryContext(ctx, "SELECT target, opens, last_used FROM usage_stats")
	if err != nil {
		return
	}
	defer rows.Close()
	items := make(map[string]usageEntry)
	for rows.Next() {
		var target string
		var e usageEntry
		if err := rows.Scan(&target, &e.opens, &e.lastUsed); err == nil {
			items[target] = e
		}
	}
	x.usage.mu.Lock()
	if !x.usage.loaded {
		x.usage.items = items
		x.usage.loaded = true
	} else {
		for k, v := range items {
			if _, exists := x.usage.items[k]; !exists {
				x.usage.items[k] = v
			}
		}
	}
	x.usage.mu.Unlock()
}

// RecordUse records that target was opened or executed by the user, immediately
// updating the in-memory Frecency mirror and persisting to SQLite.
func (x *Index) RecordUse(ctx context.Context, target string) error {
	if x == nil || target == "" {
		return nil
	}
	x.ensureUsageLoaded(ctx)
	now := time.Now().UnixNano()

	x.usage.mu.Lock()
	if x.usage.items == nil {
		x.usage.items = make(map[string]usageEntry)
		x.usage.loaded = true
	}
	cur := x.usage.items[target]
	cur.opens++
	cur.lastUsed = now
	x.usage.items[target] = cur
	x.usage.mu.Unlock()

	if x.db == nil {
		return nil
	}
	return x.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO usage_stats(target, opens, last_used)
			VALUES(?, 1, ?)
			ON CONFLICT(target) DO UPDATE SET opens=opens+1, last_used=excluded.last_used`, target, now)
		return err
	})
}

// Frecency returns the time-decayed frequency score for target (0 if unused).
func (x *Index) Frecency(ctx context.Context, target string) float64 {
	if x == nil || target == "" {
		return 0
	}
	x.ensureUsageLoaded(ctx)
	now := time.Now().UnixNano()
	x.usage.mu.RLock()
	e := x.usage.items[target]
	x.usage.mu.RUnlock()
	return frecencyScore(e, now)
}

func (x *Index) hasUsage(ctx context.Context) bool {
	if x == nil {
		return false
	}
	x.ensureUsageLoaded(ctx)
	x.usage.mu.RLock()
	n := len(x.usage.items)
	x.usage.mu.RUnlock()
	return n > 0
}

// rerankByFrecency promotes frequently opened files while keeping exact name
// matches ahead of body-only matches and leaving ties completely stable.
func (x *Index) rerankByFrecency(ctx context.Context, hits []Hit, emptyQuery bool) {
	if len(hits) <= 1 || !x.hasUsage(ctx) {
		return
	}
	now := time.Now().UnixNano()
	x.usage.mu.RLock()
	scores := make([]float64, len(hits))
	anyUsed := false
	for i, h := range hits {
		s := frecencyScore(x.usage.items[UsageKey(h)], now)
		scores[i] = s
		if s > 0 {
			anyUsed = true
		}
	}
	x.usage.mu.RUnlock()
	if !anyUsed {
		return
	}

	type indexedHit struct {
		hit   Hit
		score float64
		tier  int
	}
	wrapped := make([]indexedHit, len(hits))
	for i, h := range hits {
		tier := 0
		if !emptyQuery && h.Source != "name" {
			tier = 1
		}
		wrapped[i] = indexedHit{hit: h, score: scores[i], tier: tier}
	}
	slices.SortStableFunc(wrapped, func(a, b indexedHit) int {
		if c := cmp.Compare(a.tier, b.tier); c != 0 {
			return c
		}
		return cmp.Compare(b.score, a.score)
	})
	for i, w := range wrapped {
		hits[i] = w.hit
	}
}

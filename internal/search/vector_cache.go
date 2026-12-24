package search

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/binary"
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"kestray/internal/embedding"
	"kestray/internal/extract"
)

const vectorDim = embedding.Dimensions

// vectorCache keeps a compact int8 quantized mirror of committed vectors in
// memory (768 B instead of 3,072 B per vector) for fast candidate prefiltering.
// SQLite remains authoritative: top candidates are always revalidated and
// rescored with exact float32 cosine against current online visibility.
type vectorCache struct {
	mu       sync.Mutex
	gen      atomic.Uint64
	loaded   uint64
	changes  sync.Mutex // independent of mu: commits never wait for a similarity scan
	tracking bool
	dirty    map[int64]struct{}
	slots    map[int64]int
	roots    map[string]uint16
	parts    []int64
	rootIDs  []uint16
	kinds    []uint8
	data     []int8
}

func (c *vectorCache) invalidate() {
	c.gen.Add(1)
}

// Capture the actual row changes, including foreign-key cascades and REPLACE.
// The journal lives only on the single writer connection. Rollback discards
// the journal with the transaction, and a new process starts with a cold cache.
const vectorJournal = `
CREATE TEMP TABLE changed_vectors(part INTEGER PRIMARY KEY);
CREATE TEMP TRIGGER vector_added AFTER INSERT ON main.vectors BEGIN
 INSERT INTO changed_vectors VALUES(new.part) ON CONFLICT DO NOTHING;
END;
CREATE TEMP TRIGGER vector_removed AFTER DELETE ON main.vectors BEGIN
 INSERT INTO changed_vectors VALUES(old.part) ON CONFLICT DO NOTHING;
END;
CREATE TEMP TRIGGER vector_updated AFTER UPDATE ON main.vectors BEGIN
 INSERT INTO changed_vectors VALUES(old.part),(new.part) ON CONFLICT DO NOTHING;
END;`

func (c *vectorCache) commit(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, "DELETE FROM changed_vectors RETURNING part")
	if err != nil {
		return err
	}
	defer rows.Close()
	var changed []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return err
		}
		changed = append(changed, id)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(changed) == 0 {
		return tx.Commit()
	}
	c.changes.Lock()
	defer c.changes.Unlock()
	if err := tx.Commit(); err != nil {
		return err
	}
	// Avoid retaining an unbounded change set during a long idle scan.
	if c.tracking && len(c.dirty)+len(changed) > 65536 {
		c.dirty = nil
		c.tracking = false
		c.invalidate()
	} else if c.tracking {
		if c.dirty == nil {
			c.dirty = make(map[int64]struct{}, len(changed))
		}
		for _, id := range changed {
			c.dirty[id] = struct{}{}
		}
	}
	return nil
}

// WarmVectors preloads the quantized in-memory vector cache in the background
// so the user's very first semantic query hits the sub-10ms warm path.
func (x *Index) WarmVectors(ctx context.Context) {
	var until int64
	if err := x.reader.QueryRowContext(ctx, "SELECT coalesce(max(part),0) FROM vectors").Scan(&until); err != nil || until == 0 {
		return
	}
	c := &x.vectors
	c.mu.Lock()
	defer c.mu.Unlock()
	_ = x.syncVectorCache(ctx)
}

func kindCode(kind string) uint8 {
	switch kind {
	case extract.Document:
		return 1
	case extract.PDF:
		return 2
	case extract.Image:
		return 3
	case extract.Audio:
		return 4
	case extract.Video:
		return 5
	default:
		return 6
	}
}

func quantizeVector(v *embedding.Vector) [vectorDim]int8 {
	var out [vectorDim]int8
	for i, f := range v {
		scaled := float64(f) * 127.0
		if scaled >= 127 {
			out[i] = 127
		} else if scaled <= -127 {
			out[i] = -127
		} else {
			out[i] = int8(math.RoundToEven(scaled))
		}
	}
	return out
}

func quantizeBlob(blob []byte, dst []int8) bool {
	if len(blob) != 4*vectorDim || len(dst) < vectorDim {
		return false
	}
	for i := range vectorDim {
		f := math.Float32frombits(binary.LittleEndian.Uint32(blob[4*i:]))
		scaled := float64(f) * 127.0
		if scaled >= 127 {
			dst[i] = 127
		} else if scaled <= -127 {
			dst[i] = -127
		} else {
			dst[i] = int8(math.RoundToEven(scaled))
		}
	}
	return true
}

func dotInt8(a []int8, b *[vectorDim]int8) int32 {
	var s0, s1, s2, s3 int32
	for i := 0; i < vectorDim; i += 4 {
		s0 += int32(a[i]) * int32(b[i])
		s1 += int32(a[i+1]) * int32(b[i+1])
		s2 += int32(a[i+2]) * int32(b[i+2])
		s3 += int32(a[i+3]) * int32(b[i+3])
	}
	return s0 + s1 + s2 + s3
}

// Called with mu held. The reader takes a WAL snapshot after draining
// the journal. Commits during that read stay queued for the next search.
func (x *Index) syncVectorCache(ctx context.Context) error {
	c := &x.vectors
	c.changes.Lock()
	c.tracking = true
	dirty := c.dirty
	c.dirty = nil
	c.changes.Unlock()
	gen := c.gen.Load()
	if c.slots == nil || c.loaded != gen || len(dirty) > len(c.parts)/2 {
		c.loaded = gen
		c.roots = make(map[string]uint16, 4)
		c.slots = make(map[int64]int)
		c.parts = c.parts[:0]
		c.rootIDs = c.rootIDs[:0]
		c.kinds = c.kinds[:0]
		c.data = c.data[:0]
		if err := x.loadVectors(ctx, nil); err != nil {
			c.invalidate()
			return err
		}
		return nil
	}
	if len(dirty) == 0 {
		return nil
	}
	ids := make([]any, 0, len(dirty))
	for id := range dirty {
		if slot, ok := c.slots[id]; ok {
			last := len(c.parts) - 1
			if slot != last {
				c.parts[slot], c.rootIDs[slot], c.kinds[slot] = c.parts[last], c.rootIDs[last], c.kinds[last]
				copy(c.data[slot*vectorDim:], c.data[last*vectorDim:])
				c.slots[c.parts[slot]] = slot
			}
			delete(c.slots, id)
			c.parts, c.rootIDs, c.kinds, c.data = c.parts[:last], c.rootIDs[:last], c.kinds[:last], c.data[:last*vectorDim]
		}
		ids = append(ids, id)
	}
	for batch := range slices.Chunk(ids, 512) {
		if err := x.loadVectors(ctx, batch); err != nil {
			c.invalidate()
			return err
		}
	}
	return nil
}

func (x *Index) loadVectors(ctx context.Context, ids []any) error {
	c := &x.vectors
	query := `SELECT v.part,f.root,f.kind,v.value
		FROM vectors v CROSS JOIN parts p ON p.id=v.part CROSS JOIN files f ON f.id=p.file
		WHERE f.model=?`
	if len(ids) > 0 {
		query += " AND v.part IN (" + strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + ")"
	}
	rows, err := x.reader.QueryContext(ctx, query+" ORDER BY v.part", append([]any{embedding.ModelID}, ids...)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	var buf [vectorDim]int8
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return err
		}
		var part int64
		var root, kind string
		var blob sql.RawBytes
		if err := rows.Scan(&part, &root, &kind, &blob); err != nil {
			return err
		}
		if !quantizeBlob(blob, buf[:]) {
			continue
		}
		rid, ok := c.roots[root]
		if !ok {
			rid = uint16(len(c.roots) + 1)
			c.roots[root] = rid
		}
		c.slots[part] = len(c.parts)
		c.parts = append(c.parts, part)
		c.rootIDs = append(c.rootIDs, rid)
		c.kinds = append(c.kinds, kindCode(kind))
		c.data = append(c.data, buf[:]...)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return nil
}

// searchCandidates scans the quantized in-memory mirror and returns up to
// limit candidate part IDs for exact float32 verification in SQLite.
func (x *Index) searchCandidates(ctx context.Context, q *embedding.Vector, kind string, until int64, limit int) ([]int64, error) {
	return x.filteredCandidates(ctx, q, kind, until, limit, nil)
}

func (x *Index) filteredCandidates(ctx context.Context, q *embedding.Vector, kind string, until int64, limit int, allowed map[int64]bool) ([]int64, error) {
	onlineRows, err := x.reader.QueryContext(ctx, "SELECT path FROM folders WHERE online=1")
	if err != nil {
		return nil, err
	}
	onlinePaths := make([]string, 0, 4)
	for onlineRows.Next() {
		var p string
		if err := onlineRows.Scan(&p); err != nil {
			onlineRows.Close()
			return nil, err
		}
		onlinePaths = append(onlinePaths, p)
	}
	onlineRows.Close()
	if err := onlineRows.Err(); err != nil || len(onlinePaths) == 0 {
		return nil, err
	}

	c := &x.vectors
	c.mu.Lock()
	defer c.mu.Unlock()

	if err := x.syncVectorCache(ctx); err != nil {
		return nil, err
	}
	if len(c.parts) == 0 {
		return nil, nil
	}

	onlineIDs := make(map[uint16]bool, len(onlinePaths))
	var onlineMask uint64
	useMask := true
	for _, p := range onlinePaths {
		if id, ok := c.roots[p]; ok {
			if id < 64 {
				onlineMask |= 1 << id
			} else {
				useMask = false
			}
			onlineIDs[id] = true
		}
	}
	if len(onlineIDs) == 0 {
		return nil, nil
	}

	var wantKind uint8
	if kind != "" {
		wantKind = kindCode(kind)
	}
	q8 := quantizeVector(q)
	// 0.52 * 127 * 127 = 8387 leaves generous margin below the 0.65 float32 cutoff.
	const minDot = int32(8387)
	type cand struct {
		id  int64
		dot int32
	}
	top := make([]cand, 0, limit+1)
	for i, part := range c.parts {
		if i&1023 == 0 && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if part > until || wantKind != 0 && c.kinds[i] != wantKind || allowed != nil && !allowed[part] {
			continue
		}
		rid := c.rootIDs[i]
		if useMask {
			if onlineMask&(1<<rid) == 0 {
				continue
			}
		} else if !onlineIDs[rid] {
			continue
		}
		dot := dotInt8(c.data[i*vectorDim:(i+1)*vectorDim], &q8)
		if dot < minDot || (len(top) == limit && dot <= top[len(top)-1].dot) {
			continue
		}
		pos, _ := slices.BinarySearchFunc(top, dot, func(m cand, s int32) int { return cmp.Compare(s, m.dot) })
		top = slices.Insert(top, pos, cand{id: part, dot: dot})
		if len(top) > limit {
			top = top[:limit]
		}
	}
	out := make([]int64, len(top))
	for i, item := range top {
		out[i] = item.id
	}
	return out, nil
}

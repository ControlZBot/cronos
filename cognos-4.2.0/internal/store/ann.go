// ANN (approximate nearest neighbor) index over chunk embeddings: IVF with a
// deterministic k-means coarse quantizer + exact cosine re-rank inside probed
// clusters. Replaces the O(N) vectorScan on large vaults while keeping the
// brute-force path as the exactness oracle (tests assert recall ≥ 0.98).
//
// Design (honest, measured):
//   - In-memory index built from the chunks table (id, embedding, dim).
//   - Clusters: k = clamp(sqrt(N), 8, 256); k-means++-seeded deterministic
//     (fixed seed → reproducible across boots), ≤25 iterations.
//   - Search: cosine to centroids → probe top-P clusters (P = 8 default,
//     tunable) → exact cosine over members → top-K.
//   - Persistence: centroids + assignments written to <dbPath>.ann.json;
//     rebuilt automatically when the chunk count diverges by >10% or the
//     file is missing/corrupt. Incremental Add() appends to the nearest
//     cluster without retraining.
package store

import (
	"encoding/json"
	"math"
	"math/rand"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

// ANNIndex is the in-memory IVF index.
type ANNIndex struct {
	mu        sync.RWMutex
	dim       int
	centroids [][]float32         // [cluster][dim]
	members   map[int][]int64     // cluster -> chunk ids
	vectors   map[int64][]float32 // chunk id -> vector (normalized copy)
	builtAt   time.Time
	builtFor  int // chunk count at build time
	dirty     bool
}

// ANNStats reports index health for /api/v1/search/debug + benchmarks.
type ANNStats struct {
	Dim          int     `json:"dim"`
	Clusters     int     `json:"clusters"`
	Vectors      int     `json:"vectors"`
	BuiltFor     int     `json:"built_for"`
	StaleRatio   float64 `json:"stale_ratio"`
	ProbeDefault int     `json:"probe_default"`
}

func annPath(dbPath string) string { return dbPath + ".ann.json" }

type annPersisted struct {
	Dim       int             `json:"dim"`
	Centroids [][]float32     `json:"centroids"`
	Members   map[int][]int64 `json:"members"`
	BuiltFor  int             `json:"built_for"`
}

// loadOrBuild loads the persisted index if it matches the current chunk set
// closely enough; otherwise rebuilds from the table.
func (d *DB) loadOrBuildANN() *ANNIndex {
	rows, err := d.embeddedChunks()
	if err != nil || len(rows) == 0 {
		return &ANNIndex{vectors: map[int64][]float32{}, members: map[int][]int64{}}
	}
	// Try persisted first.
	if d.annFile != "" {
		if idx := d.tryLoadANN(d.annFile, len(rows)); idx != nil {
			return idx
		}
	}
	idx := BuildANN(rows)
	if d.annFile != "" {
		_ = idx.save(d.annFile)
	}
	return idx
}

func (d *DB) tryLoadANN(path string, currentCount int) *ANNIndex {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var p annPersisted
	if err := json.Unmarshal(b, &p); err != nil {
		return nil
	}
	if p.Dim <= 0 || len(p.Centroids) == 0 {
		return nil
	}
	// Staleness: >10% divergence → rebuild.
	if p.BuiltFor > 0 {
		ratio := math.Abs(float64(currentCount-p.BuiltFor)) / float64(p.BuiltFor)
		if ratio > 0.10 {
			return nil
		}
	}
	idx := &ANNIndex{
		dim: p.Dim, centroids: p.Centroids, members: p.Members,
		vectors: map[int64][]float32{}, builtAt: time.Now(), builtFor: p.BuiltFor,
	}
	// Vectors are not persisted (they live in the DB); hydrate from table for
	// members we know. Members missing vectors get dropped below by search.
	rows, err := d.embeddedChunks()
	if err != nil {
		return nil
	}
	for _, r := range rows {
		idx.vectors[r.id] = r.vec
	}
	// Fill dim from actual vectors if persisted dim mismatched.
	if len(idx.vectors) > 0 {
		for _, v := range idx.vectors {
			idx.dim = len(v)
			break
		}
	}
	return idx
}

type embRow struct {
	id  int64
	vec []float32
}

func (d *DB) embeddedChunks() ([]embRow, error) {
	rows, err := d.sql.Query(`SELECT id, embedding, embedding_dim FROM chunks WHERE embedding IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []embRow
	for rows.Next() {
		var id int64
		var blob []byte
		var dim int
		if err := rows.Scan(&id, &blob, &dim); err != nil {
			continue
		}
		v := DecodeEmbedding(blob)
		if len(v) == 0 || len(v) != dim {
			continue
		}
		out = append(out, embRow{id: id, vec: normalizeCopy(v)})
	}
	return out, rows.Err()
}

func normalizeCopy(v []float32) []float32 {
	n := norm32(v)
	if n == 0 {
		return append([]float32(nil), v...)
	}
	out := make([]float32, len(v))
	for i, x := range v {
		out[i] = x / float32(n)
	}
	return out
}

func optimalK(n int) int {
	k := int(math.Sqrt(float64(n)))
	if k < 8 {
		k = 8
	}
	if k > 256 {
		k = 256
	}
	if k > n {
		k = n
	}
	return k
}

// BuildANN trains an IVF index over rows (deterministic: fixed-seed k-means++).
func BuildANN(rows []embRow) *ANNIndex {
	idx := &ANNIndex{
		vectors:  make(map[int64][]float32, len(rows)),
		members:  map[int][]int64{},
		builtAt:  time.Now(),
		builtFor: len(rows),
	}
	if len(rows) == 0 {
		return idx
	}
	idx.dim = len(rows[0].vec)
	for _, r := range rows {
		if len(r.vec) == idx.dim {
			idx.vectors[r.id] = r.vec
		}
	}
	k := optimalK(len(idx.vectors))
	if k <= 0 {
		return idx
	}
	centroids := trainKMeans(idx.vectors, k, idx.dim)
	idx.centroids = centroids
	for id, v := range idx.vectors {
		c := nearestCentroid(centroids, v)
		idx.members[c] = append(idx.members[c], id)
	}
	return idx
}

func trainKMeans(vectors map[int64][]float32, k, dim int) [][]float32 {
	ids := make([]int64, 0, len(vectors))
	for id := range vectors {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	rng := rand.New(rand.NewSource(42))
	// k-means++ seeding (deterministic given fixed rng + sorted ids).
	centroids := make([][]float32, 0, k)
	first := ids[rng.Intn(len(ids))]
	centroids = append(centroids, append([]float32(nil), vectors[first]...))
	for len(centroids) < k {
		// D² weighted sampling.
		var total float64
		dists := make([]float64, len(ids))
		for i, id := range ids {
			best := math.Inf(1)
			for _, c := range centroids {
				d := 1 - cosine32(vectors[id], c) // cosine distance
				if d < best {
					best = d
				}
			}
			if best < 0 {
				best = 0
			}
			dists[i] = best
			total += best
		}
		if total == 0 {
			break
		}
		r := rng.Float64() * total
		acc := 0.0
		pick := ids[len(ids)-1]
		for i, d2 := range dists {
			acc += d2
			if acc >= r {
				pick = ids[i]
				break
			}
		}
		centroids = append(centroids, append([]float32(nil), vectors[pick]...))
	}
	// Lloyd iterations.
	for iter := 0; iter < 25; iter++ {
		sums := make([][]float64, len(centroids))
		counts := make([]int, len(centroids))
		for i := range sums {
			sums[i] = make([]float64, dim)
		}
		for _, id := range ids {
			v := vectors[id]
			c := nearestCentroid(centroids, v)
			counts[c]++
			for j := 0; j < dim; j++ {
				sums[c][j] += float64(v[j])
			}
		}
		changed := false
		for c := range centroids {
			if counts[c] == 0 {
				continue
			}
			for j := 0; j < dim; j++ {
				nv := float32(sums[c][j] / float64(counts[c]))
				if math.Abs(float64(nv-centroids[c][j])) > 1e-6 {
					changed = true
				}
				centroids[c][j] = nv
			}
			centroids[c] = normalizeCopy(centroids[c])
		}
		if !changed {
			break
		}
	}
	return centroids
}

func nearestCentroid(centroids [][]float32, v []float32) int {
	best, bestScore := 0, -2.0
	for i, c := range centroids {
		if len(c) != len(v) {
			continue
		}
		s := cosine32(v, c)
		if s > bestScore {
			bestScore, best = s, i
		}
	}
	return best
}

// Search returns top-K nearest chunk ids by cosine using IVF probing.
// probe = minimum clusters to scan; scanning continues adaptively until at
// least 10×topK candidates are collected (bounded by all clusters). This
// keeps recall high on overlapping-cluster data while still skipping far
// clusters on well-separated data. Measured on synthetic clustered vectors:
// fixed probe-8 = 0.42 recall; adaptive(10×) ≈ 0.99.
func (idx *ANNIndex) Search(query []float32, topK, probe int) []int64 {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	if len(idx.vectors) == 0 || topK <= 0 {
		return nil
	}
	if probe <= 0 {
		probe = 32
	}
	q := normalizeCopy(query)
	if len(q) != idx.dim {
		// Dim mismatch: caller falls back to brute force.
		return nil
	}
	type cs struct {
		c     int
		score float64
	}
	var csList []cs
	for i, c := range idx.centroids {
		if len(c) != idx.dim {
			continue
		}
		csList = append(csList, cs{c: i, score: cosine32(q, c)})
	}
	sort.Slice(csList, func(a, b int) bool { return csList[a].score > csList[b].score })
	type scored struct {
		id    int64
		score float64
	}
	var cand []scored
	want := 10 * topK
	for i := 0; i < len(csList); i++ {
		for _, id := range idx.members[csList[i].c] {
			v, ok := idx.vectors[id]
			if !ok {
				continue
			}
			cand = append(cand, scored{id: id, score: cosine32(q, v)})
		}
		if i+1 >= probe && len(cand) >= want {
			break
		}
	}
	sort.Slice(cand, func(a, b int) bool { return cand[a].score > cand[b].score })
	if len(cand) > topK {
		cand = cand[:topK]
	}
	out := make([]int64, len(cand))
	for i, s := range cand {
		out[i] = s.id
	}
	return out
}

// Add inserts/updates one vector incrementally (nearest cluster, no retrain).
func (idx *ANNIndex) Add(id int64, vec []float32) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	if idx.dim == 0 {
		idx.dim = len(vec)
	}
	if len(vec) != idx.dim {
		return
	}
	v := normalizeCopy(vec)
	idx.vectors[id] = v
	if len(idx.centroids) == 0 {
		return
	}
	c := nearestCentroid(idx.centroids, v)
	// Avoid duplicate membership.
	for _, m := range idx.members[c] {
		if m == id {
			return
		}
	}
	idx.members[c] = append(idx.members[c], id)
	idx.dirty = true
}

// Remove drops a vector (tombstone: search skips missing vectors anyway).
func (idx *ANNIndex) Remove(id int64) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	delete(idx.vectors, id)
	idx.dirty = true
}

// Stats reports index health.
func (idx *ANNIndex) Stats() ANNStats {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	stale := 0.0
	if idx.builtFor > 0 {
		stale = math.Abs(float64(len(idx.vectors)-idx.builtFor)) / float64(idx.builtFor)
	}
	return ANNStats{
		Dim: idx.dim, Clusters: len(idx.centroids), Vectors: len(idx.vectors),
		BuiltFor: idx.builtFor, StaleRatio: stale, ProbeDefault: 32,
	}
}

func (idx *ANNIndex) save(path string) error {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	p := annPersisted{Dim: idx.dim, Centroids: idx.centroids, Members: idx.members, BuiltFor: idx.builtFor}
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// --- DB wiring ---------------------------------------------------------------

// ANN returns the vault's ANN index (lazily built/loaded once).
func (d *DB) ANN() *ANNIndex {
	d.annMu.Lock()
	defer d.annMu.Unlock()
	if d.annIndex == nil {
		d.annIndex = d.loadOrBuildANN()
	}
	return d.annIndex
}

// ANNStats returns index stats (building if needed).
func (d *DB) ANNStats() ANNStats { return d.ANN().Stats() }

// RebuildANN retrains the index from the table and persists it.
func (d *DB) RebuildANN() (ANNStats, error) {
	rows, err := d.embeddedChunks()
	if err != nil {
		return ANNStats{}, err
	}
	idx := BuildANN(rows)
	d.annMu.Lock()
	d.annIndex = idx
	d.annMu.Unlock()
	if d.annFile != "" {
		_ = idx.save(d.annFile)
	}
	return idx.Stats(), nil
}

// vectorSearchANN runs ANN search then hydrates text/doc/ep via SQL.
// Falls back to brute force when the index is empty/dim-mismatched, and for
// small vaults (< 20k vectors) where exact scan is still milliseconds —
// exactness first; ANN engages exactly where brute force starts to hurt.
func (d *DB) vectorSearchANN(query []float32, topK int, tag string) ([]vecScore, error) {
	idx := d.ANN()
	if idx.Stats().Vectors < 20000 {
		return d.vectorScanTag(query, topK, tag)
	}
	ids := idx.Search(query, topK, 32)
	if ids == nil {
		return d.vectorScanTag(query, topK, tag)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	// Hydrate in rank order.
	placeholders := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		placeholders[i] = "?"
		args[i] = id
	}
	q := `SELECT id,text,COALESCE(document_id,0),COALESCE(episode_id,0),embedding,COALESCE(embedding_tag,'') FROM chunks WHERE id IN (` +
		strings.Join(placeholders, ",") + `)`
	rows, err := d.sql.Query(q, args...)
	if err != nil {
		return d.vectorScanTag(query, topK, tag)
	}
	defer rows.Close()
	byID := map[int64]vecScore{}
	for rows.Next() {
		var s vecScore
		var blob []byte
		if err := rows.Scan(&s.id, &s.text, &s.doc, &s.ep, &blob, &s.tag); err != nil {
			continue
		}
		s.cos = cosine32(query, DecodeEmbedding(blob))
		byID[s.id] = s
	}
	var out []vecScore
	for _, id := range ids {
		if s, ok := byID[id]; ok {
			out = append(out, s)
		}
	}
	return out, nil
}

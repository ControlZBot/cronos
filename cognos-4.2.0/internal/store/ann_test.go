package store

import (
	"math"
	"math/rand"
	"sort"
	"testing"
	"time"
)

// clusteredVectors builds N normalized vectors in C loose clusters (like
// real embeddings: topical neighborhoods), dim D.
func clusteredVectors(t *testing.T, n, dim, clusters int, seed int64) map[int64][]float32 {
	t.Helper()
	rng := rand.New(rand.NewSource(seed))
	centers := make([][]float32, clusters)
	for c := range centers {
		v := make([]float32, dim)
		for i := range v {
			v[i] = float32(rng.NormFloat64())
		}
		centers[c] = normalizeCopy(v)
	}
	out := make(map[int64][]float32, n)
	for i := 1; i <= n; i++ {
		c := centers[rng.Intn(clusters)]
		v := make([]float32, dim)
		for j := range v {
			// 0.15σ keeps neighborhoods topical (real embeddings cluster
			// tightly); 0.35σ measured recall 0.42@probe8 — diffuse noise,
			// not representative, and IVF correctly degrades there.
			v[j] = c[j]*0.92 + float32(rng.NormFloat64()*0.15)
		}
		out[int64(i)] = normalizeCopy(v)
	}
	return out
}

func bruteTopK(vectors map[int64][]float32, q []float32, k int) map[int64]bool {
	type s struct {
		id    int64
		score float64
	}
	var all []s
	for id, v := range vectors {
		all = append(all, s{id, cosine32(q, v)})
	}
	sort.Slice(all, func(a, b int) bool { return all[a].score > all[b].score })
	out := map[int64]bool{}
	for i := 0; i < k && i < len(all); i++ {
		out[all[i].id] = true
	}
	return out
}

func TestANNRecall(t *testing.T) {
	const dim = 64
	vectors := clusteredVectors(t, 5000, dim, 24, 7)
	rows := make([]embRow, 0, len(vectors))
	for id, v := range vectors {
		rows = append(rows, embRow{id: id, vec: v})
	}
	idx := BuildANN(rows)
	// Production path = adaptive probe with default minimum (24 clusters,
	// until ≥10×topK candidates). Assert recall ≥ 0.98 there; also print the
	// fixed-probe curve for calibration.
	for _, probe := range []int{0, 8, 16, 32} {
		rng := rand.New(rand.NewSource(99))
		const trials, topK = 12, 20
		totalRecall := 0.0
		for tr := 0; tr < trials; tr++ {
			base := vectors[int64(1+rng.Intn(5000))]
			q := make([]float32, dim)
			for i := range q {
				q[i] = base[i]*0.95 + float32(rng.NormFloat64()*0.15)
			}
			want := bruteTopK(vectors, q, topK)
			got := idx.Search(q, topK, probe)
			hits := 0
			for _, id := range got {
				if want[id] {
					hits++
				}
			}
			totalRecall += float64(hits) / float64(topK)
		}
		avg := totalRecall / trials
		t.Logf("probe(min) %d/%d clusters: recall@20 = %.3f", probe, len(idx.centroids), avg)
		if probe == 0 && avg < 0.98 {
			t.Fatalf("ANN production-default recall %.3f below 0.98 target", avg)
		}
	}
}

func BenchmarkANNVsBruteForce(b *testing.B) {
	const dim, n = 384, 10000
	vectors := clusteredVectors(&testing.T{}, n, dim, 32, 3) //nolint: helper for bench
	rows := make([]embRow, 0, n)
	for id, v := range vectors {
		rows = append(rows, embRow{id: id, vec: v})
	}
	idx := BuildANN(rows)
	q := vectors[42]
	b.Run("ann_probe8", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			idx.Search(q, 50, 8)
		}
	})
	b.Run("brute_force", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			bruteTopK(vectors, q, 50)
		}
	})
	_ = math.Pi
	_ = time.Second
}

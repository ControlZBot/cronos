package store

import "testing"

// recallAtK: fraction of queries whose gold chunk is in top-k.
func recallAtK(ranks []int, k int) float64 {
	if len(ranks) == 0 {
		return 0
	}
	hit := 0
	for _, r := range ranks {
		if r > 0 && r <= k {
			hit++
		}
	}
	return float64(hit) / float64(len(ranks))
}

// mrr: mean reciprocal rank.
func mrr(ranks []int) float64 {
	if len(ranks) == 0 {
		return 0
	}
	sum := 0.0
	for _, r := range ranks {
		if r > 0 {
			sum += 1.0 / float64(r)
		}
	}
	return sum / float64(len(ranks))
}

func rankOf(hits []Hit, id int64) int {
	for i, h := range hits {
		if h.ChunkID == id {
			return i + 1
		}
	}
	return 0
}

// evalCase is one golden query with its gold chunk id.
type evalCase struct {
	cat  string
	q    string
	gold int64
}

func seedEvalVault(t *testing.T, db *DB) (map[string]int64, []evalCase) {
	t.Helper()
	doc, _, err := db.InsertDocument("eval", "paste", "", HashText("eval-seed"), "{}")
	if err != nil {
		t.Fatal(err)
	}
	texts := map[string]string{
		"port":       "the cognos daemon listens on port 8080 for local api calls",
		"pasta":      "cooking recipes for pasta tomato sauce and basil",
		"tunnel":     "adb reverse forwards the phone port to the daemon",
		"zebra":      "zebra stripes are black and white patterns on the savanna",
		"thermals":   "snapdragon thermal throttling thresholds kick in at eighty five degrees",
		"battery":    "battery saver pauses background synchronisation overnight",
		"prune":      "prune deletes chunks older than the retention window",
		"echo":       "the echo chamber amplifies repeated claims without evidence",
		"wal":        "wal mode keeps sqlite writes durable with synchronous normal",
		"garden":     "garden irrigation timers water the beds at dawn daily",
		"update_old": "cognos listens on port 8080 (legacy config, since replaced)",
		"update_new": "cognos listens on port 9090 after the config migration",
		// Lexical confusers: many chunks share the gold query terms, so
		// BM25 alone ranks the gold chunk below distractors while the
		// query vector (same hash space) still separates them.
		"conf1": "the api service listens for local calls on a network socket",
		"conf2": "local calls through the api use a daemon socket endpoint",
		"conf3": "the daemon exposes a local endpoint for api requests",
		"conf4": "network port summaries for the local service daemon config",
		"conf5": "api daemon local port listener notes and troubleshooting",
		"conf6": "the phone forwards adb traffic to the daemon socket",
		"conf7": "reverse tunnel setup notes for the phone and daemon",
		"conf8": "adb forwarding troubleshooting for the local tunnel",
	}
	ids := map[string]int64{}
	idx := 0
	for key, tx := range texts {
		id, err := db.InsertChunk(doc.ID, 0, idx, tx, HashEmbedding(tx))
		if err != nil {
			t.Fatal(err)
		}
		ids[key] = id
		idx++
	}
	// Knowledge-update fixture: single-valued predicate supersedes.
	sess, _ := db.CreateSession("eval", "")
	ep := &Episode{SessionID: sess.ID, Role: "user", Content: "cognos moved to 9090"}
	_ = db.AppendEpisode(ep)
	if _, _, err := db.UpsertRelation("cognos", "listens_on_port", "8080", "value", 0.7, ep.ID, "llm"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.UpsertRelation("cognos", "listens_on_port", "9090", "value", 0.7, ep.ID, "llm"); err != nil {
		t.Fatal(err)
	}
	cases := []evalCase{
		{"exact", "cognos daemon port", ids["port"]},
		{"exact", "adb reverse tunnel", ids["tunnel"]},
		{"exact", "pasta tomato basil cooking", ids["pasta"]},
		{"exact", "snapdragon thermal throttling", ids["thermals"]},
		{"exact", "wal sqlite synchronous durable", ids["wal"]},
		// Paraphrases share few/no keywords with gold — BM25 should miss,
		// dense/hybrid should still find them.
		{"paraphrase", "which socket does the local service answer on", ids["port"]},
		{"paraphrase", "how does the handset reach the daemon", ids["tunnel"]},
		{"paraphrase", "overheating limits on the phone chip", ids["thermals"]},
		{"update", "cognos port now", ids["update_new"]},
	}
	return ids, cases
}

// TestEvalGoldenStrategies runs the golden set across retrieval legs.
// Baseline (v3.9, cand=50, RRF k=60): hybrid must never lose to either
// single leg on this seeded vault. Numbers printed for the tuning record.
func TestEvalGoldenStrategies(t *testing.T) {
	db := mustOpen(t)
	_, cases := seedEvalVault(t, db)
	run := func(name string, fn func(string) ([]Hit, error)) []int {
		ranks := make([]int, 0, len(cases))
		for _, c := range cases {
			hits, err := fn(c.q)
			if err != nil {
				t.Fatalf("%s query %q: %v", name, c.q, err)
			}
			ranks = append(ranks, rankOf(hits, c.gold))
		}
		t.Logf("eval %-12s recall@8=%.3f mrr=%.3f", name, recallAtK(ranks, 8), mrr(ranks))
		return ranks
	}
	bm25 := run("bm25-only", func(q string) ([]Hit, error) {
		return db.HybridSearch(q, SearchParams{Limit: 8})
	})
	dense := run("dense-only", func(q string) ([]Hit, error) {
		return db.HybridSearch("", SearchParams{Limit: 8, QueryVec: HashEmbedding(q)})
	})
	hybrid := run("hybrid-50", func(q string) ([]Hit, error) {
		return db.HybridSearch(q, SearchParams{Limit: 8, QueryVec: HashEmbedding(q)})
	})
	wide := run("hybrid-200", func(q string) ([]Hit, error) {
		return db.HybridSearch(q, SearchParams{Limit: 8, QueryVec: HashEmbedding(q), CandK: 200})
	})
	rb, rd, rh, rw := recallAtK(bm25, 8), recallAtK(dense, 8), recallAtK(hybrid, 8), recallAtK(wide, 8)
	if rh < rb || rh < rd {
		t.Fatalf("hybrid recall@8 %.3f below a single leg (bm25 %.3f dense %.3f)", rh, rb, rd)
	}
	if rw < rh {
		t.Fatalf("wide recall@8 %.3f below hybrid-50 %.3f", rw, rh)
	}
	if rh < 0.5 {
		t.Fatalf("hybrid recall@8 %.3f below floor 0.5", rh)
	}
	// Knowledge-update: the newest fact must be the active one.
	act, err := db.ActiveRelationsFiltered("cognos", "listens_on_port", 5)
	if err != nil || len(act) != 1 || act[0].Object != "9090" {
		t.Fatalf("update case: active=%+v err=%v, want single 9090", act, err)
	}
}

// TestTraceAggregatorMath: synthetic traces aggregate per-section averages.
func TestTraceAggregatorMath(t *testing.T) {
	db := mustOpen(t)
	sess, _ := db.CreateSession("agg", "")
	for i, tj := range []string{
		`{"budget_tokens":1000,"sections":[{"name":"system","tokens":100,"items":1},{"name":"rag","tokens":300,"items":4}]}`,
		`{"budget_tokens":2000,"sections":[{"name":"system","tokens":200,"items":1},{"name":"graph","tokens":400,"items":9}]}`,
	} {
		ep := &Episode{SessionID: sess.ID, Role: "user", Content: "x", ContextTraceJSON: tj}
		_ = i
		if err := db.AppendEpisode(ep); err != nil {
			t.Fatal(err)
		}
	}
	agg, err := db.TraceSectionAverages(10)
	if err != nil {
		t.Fatal(err)
	}
	if agg.Samples != 2 {
		t.Fatalf("samples=%d want 2", agg.Samples)
	}
	if agg.Sections["rag"].AvgTokens != 150 || agg.Sections["system"].AvgTokens != 150 || agg.Sections["graph"].AvgTokens != 200 {
		t.Fatalf("section averages wrong: %+v", agg.Sections)
	}
}

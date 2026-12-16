package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"cognos/internal/memory"
	"cognos/internal/store"
)

// The money test: chat A states a unique fact the heuristic extractor will
// NOT turn into a triple; after consolidation, a FRESH chat B packs the raw
// words via cross-chat recall (trace + user payload).
func TestCrossChatRecall(t *testing.T) {
	db, err := store.Open(storeTestPath(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.SQL().Close()
	svc := &memory.Service{DB: db}

	sessA, err := db.CreateSession("chat A", "auto_hybrid")
	if err != nil {
		t.Fatal(err)
	}
	const secretFact = "the mauve quokka keeps its spare keys inside the hollowed-out banjo"
	if _, err := db.AddEpisode(sessA.ID, "user", secretFact, "", "", 0, 0, 0, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AddEpisode(sessA.ID, "assistant", "Noted — the mauve quokka's spare keys live in the banjo.", "", "", 0, 0, 0, nil, nil); err != nil {
		t.Fatal(err)
	}
	// Consolidation indexes episodes (writer queue path, called directly here).
	if _, err := svc.ConsolidateSession(context.Background(), sessA.ID); err != nil {
		t.Fatal(err)
	}

	sessB, err := db.CreateSession("chat B", "auto_hybrid")
	if err != nil {
		t.Fatal(err)
	}
	_, userText, trace, err := memory.Pack(db, memory.PackInput{
		BudgetTokens: 4096, SessionID: sessB.ID,
		Query:       "where does the mauve quokka keep its spare keys?",
		RecentTurns: nil,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(userText, "mauve quokka") || !strings.Contains(userText, "banjo") {
		t.Fatalf("cross-chat recall missing from packed payload:\n%s", userText)
	}
	if len(trace.CrossChatHits) == 0 {
		t.Fatalf("trace has no cross_chat_hits: %+v", trace)
	}
	if trace.RecallMode == "" {
		t.Fatal("recall_mode not recorded")
	}
	// Same-session turns must NOT double-surface as cross-chat.
	_, userA, traceA, _ := memory.Pack(db, memory.PackInput{
		BudgetTokens: 4096, SessionID: sessA.ID,
		Query: "where does the mauve quokka keep its spare keys?",
	})
	if len(traceA.CrossChatHits) != 0 {
		t.Fatalf("same-session leaked into cross-chat: %+v", traceA.CrossChatHits)
	}
	_ = userA
	t.Logf("recall_mode=%s cross_hits=%d", trace.RecallMode, len(trace.CrossChatHits))
}

// Backfill: historical episodes get indexed once; second pass is a no-op.
func TestBackfillIdempotent(t *testing.T) {
	db, err := store.Open(storeTestPath(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.SQL().Close()
	svc := &memory.Service{DB: db}
	sess, _ := db.CreateSession("hist", "auto_hybrid")
	for i := 0; i < 3; i++ {
		_, _ = db.AddEpisode(sess.ID, "user", "historical turn about purple otters number "+strings.Repeat("x", i+1), "", "", 0, 0, 0, nil, nil)
	}
	n1, err := svc.BackfillEpisodes(100)
	if err != nil || n1 != 3 {
		t.Fatalf("first backfill n=%d err=%v (want 3)", n1, err)
	}
	n2, _ := svc.BackfillEpisodes(100)
	if n2 != 0 {
		t.Fatalf("second backfill n=%d (want 0, idempotent)", n2)
	}
	total, chunked, _ := db.EpisodeBackfillStats()
	if total != 3 || chunked != 3 {
		t.Fatalf("stats total=%d chunked=%d", total, chunked)
	}
}

// Graph hybrid: relevant fact via keyword wins; 1-hop neighbor present+labelled.
func TestGraphHybridRetrieval(t *testing.T) {
	db, err := store.Open(storeTestPath(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.SQL().Close()
	// alpha --knows--> beta ; beta --likes--> gamma ; unrelated fact.
	mustRel := func(s, p, o string) {
		if _, _, err := db.UpsertRelation(s, p, o, "concept", 0.8, 0, "test"); err != nil {
			t.Fatal(err)
		}
	}
	mustRelLow := func(s, p, o string) {
		if _, _, err := db.UpsertRelation(s, p, o, "concept", 0.8, 0, "test"); err != nil {
			t.Fatal(err)
		}
		// Drop salience so the keyword/salience pass alone can't surface it —
		// only 1-hop expansion from a direct hit should bring it in.
		if _, err := db.SQL().Exec(`UPDATE relations SET salience=0.01 WHERE subject_id=(SELECT id FROM entities WHERE norm_name=?)`, s); err != nil {
			t.Fatal(err)
		}
	}
	mustRel("alpha", "knows", "beta")
	mustRelLow("beta", "likes", "gamma")
	mustRel("weather", "is", "sunny")
	if _, err := db.RefreshAllGraphEmbeddings(nil, 100); err != nil {
		t.Fatal(err)
	}
	// Tight direct budget (1): the low-salience beta fact can only surface
	// through 1-hop expansion, and must be labeled as such.
	out := db.GraphRetrieveHybrid("who does alpha know", store.HashEmbedding("who does alpha know"), 1)
	if len(out) == 0 {
		t.Fatal("no graph results")
	}
	var sawDirect, sawHop bool
	for _, sr := range out {
		if sr.Relation.Subject == "alpha" && sr.Hop == 0 {
			sawDirect = true
		}
		if sr.Relation.Subject == "beta" && sr.Hop == 1 {
			sawHop = true
		}
	}
	if !sawDirect {
		t.Fatalf("direct alpha fact missing: %+v", out)
	}
	if !sawHop {
		t.Fatalf("1-hop beta fact missing: %+v", out)
	}
}

// Interop endpoints: /v1/models lists memory pseudo-model; agent card honest.
func TestInteropEndpoints(t *testing.T) {
	ts, tok := newTestServer(t)
	code, body := doReq(t, "GET", ts.URL+"/v1/models", tok, nil)
	if code != 200 {
		t.Fatalf("models status %d: %s", code, body)
	}
	if !strings.Contains(string(body), "cognos-memory") {
		t.Fatalf("models missing cognos-memory: %s", body)
	}
	code, body = doReq(t, "GET", ts.URL+"/.well-known/agent.json", "", nil)
	if code != 200 {
		t.Fatalf("agent card status %d", code)
	}
	if !strings.Contains(string(body), `"streaming":false`) && !strings.Contains(string(body), `"streaming": false`) {
		t.Fatalf("card must honestly state streaming=false: %s", body)
	}
	// A2A-lite: unknown method errors; tasks/send requires message.
	code, body = doReq(t, "POST", ts.URL+"/a2a", tok, jsonBody(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "nope/nope", "params": map[string]any{},
	}))
	if code != 200 || !strings.Contains(string(body), `"code":-32601`) && !strings.Contains(string(body), `"code": -32601`) {
		t.Fatalf("a2a unknown method: %d %s", code, body)
	}
	// Embeddings endpoint works with hash fallback (no provider).
	code, body = doReq(t, "POST", ts.URL+"/v1/embeddings", tok, jsonBody(map[string]any{
		"model": "hash384", "input": []string{"hello memory"},
	}))
	if code != 200 {
		t.Fatalf("embeddings status %d: %s", code, body)
	}
	var embResp struct {
		Data []struct {
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &embResp); err != nil || len(embResp.Data) != 1 || len(embResp.Data[0].Embedding) == 0 {
		t.Fatalf("embeddings payload bad: %s err=%v", body, err)
	}
	// Unauthenticated /v1 must 401.
	code, _ = doReq(t, "GET", ts.URL+"/v1/models", "wrong-token", nil)
	if code != http.StatusUnauthorized {
		t.Fatalf("models auth status %d (want 401)", code)
	}
}

// SKILL.md round-trip: export → import preserves steps exactly.
func TestSkillMarkdownRoundTrip(t *testing.T) {
	ts, tok := newTestServer(t)
	md := "---\nname: morning-brief\n" +
		"description: Compile the daily brief\n" +
		"---\n\n# morning-brief\n\nCompile the daily brief\n\n## Steps\n\n" +
		"- Step 1: `device_info` {}\n" +
		"- Step 2: `memory_search` {\"query\":\"brief\"}\n\n" +
		"<!-- cognos:steps-json\n[{\"args\":{},\"tool\":\"device_info\"},{\"args\":{\"query\":\"brief\"},\"tool\":\"memory_search\"}]\n-->\n"
	code, body := doReq(t, "POST", ts.URL+"/api/v1/skills/import", tok, strings.NewReader(md))
	if code != 200 {
		t.Fatalf("import status %d: %s", code, body)
	}
	code, body = doReq(t, "GET", ts.URL+"/api/v1/skills/export/morning-brief", tok, nil)
	if code != 200 {
		t.Fatalf("export status %d: %s", code, body)
	}
	if !strings.Contains(string(body), "cognos:steps-json") || !strings.Contains(string(body), "device_info") {
		t.Fatalf("export not lossless: %s", body)
	}
}

// Share ingest: text lands in memory (searchable).
func TestShareIngest(t *testing.T) {
	ts, tok := newTestServer(t)
	code, body := doReq(t, "POST", ts.URL+"/api/v1/share/ingest", tok, jsonBody(map[string]any{
		"title": "shared note", "text": "the violet badger collects postage stamps from Liechtenstein",
	}))
	if code != 200 {
		t.Fatalf("share status %d: %s", code, body)
	}
	code, body = doReq(t, "GET", ts.URL+"/api/v1/search?q=violet+badger", tok, nil)
	if code != 200 || !strings.Contains(string(body), "badger") {
		t.Fatalf("shared text not searchable: %d %s", code, body)
	}
}

// Bridge status is honest when the wrapper isn't running.
func TestBridgeStatusHonest(t *testing.T) {
	ts, tok := newTestServer(t)
	code, body := doReq(t, "GET", ts.URL+"/api/v1/bridge/status", tok, nil)
	if code != 200 {
		t.Fatalf("bridge status %d", code)
	}
	if !strings.Contains(string(body), `"available":false`) && !strings.Contains(string(body), `"available": false`) {
		t.Fatalf("bridge should report unavailable in test env: %s", body)
	}
}

// storeTestPath mirrors other tests' temp DB helper location.
func storeTestPath(t *testing.T) string {
	t.Helper()
	return t.TempDir() + "/test.db"
}

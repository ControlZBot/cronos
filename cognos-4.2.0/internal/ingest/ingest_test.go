package ingest

import (
	"path/filepath"
	"strings"
	"testing"

	"cognos/internal/store"
)

func TestChunkAndDedupe(t *testing.T) {
	chunks := ChunkText("# Title\n\n"+strings.Repeat("paragraph text here. ", 300), DefaultChunkOptions)
	if len(chunks) == 0 {
		t.Fatal("no chunks")
	}
	for _, c := range chunks {
		if len([]rune(c)) > DefaultChunkOptions.MaxChars+100 {
			t.Fatalf("chunk too large: %d chars", len([]rune(c)))
		}
	}

	db, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.SQL().Close()
	text := "cognos ingest dedupe probe sentence with unique zebra content."
	n, err := IngestText(db, "probe", "paste", text)
	if err != nil || n == 0 {
		t.Fatalf("first ingest n=%d err=%v", n, err)
	}
	_, err = IngestText(db, "probe again", "paste", text)
	if err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("second ingest must dedupe, err=%v", err)
	}
	hits, err := db.SearchHybrid("zebra content", 5, 60)
	if err != nil || len(hits) == 0 {
		t.Fatalf("ingested text unsearchable: hits=%v err=%v", hits, err)
	}
}

func TestStripHTML(t *testing.T) {
	html := `<html><head><title>T</title><style>.x{}</style></head><body><nav>menu junk</nav><article><h1>Head</h1><p>Hello&nbsp;world &amp; friends.</p><script>alert(1)</script></article></body></html>`
	out := StripHTML(html)
	if !strings.Contains(out, "Hello world & friends.") {
		t.Fatalf("strip failed: %q", out)
	}
	if strings.Contains(out, "menu junk") || strings.Contains(out, "alert(1)") {
		t.Fatalf("nav/script leaked: %q", out)
	}
}

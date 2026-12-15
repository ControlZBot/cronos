package ingest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cognos/internal/store"
)

const rssSample = `<?xml version="1.0"?><rss version="2.0"><channel>
<title>Tech Daily</title>
<item><title>Go 1.24 Released</title><link>https://go.dev/blog</link>
<guid>g1</guid><pubDate>Mon, 01 Jan 2024 00:00:00 GMT</pubDate>
<description>&lt;p&gt;New &lt;b&gt;release&lt;/b&gt; notes.&lt;/p&gt;</description></item>
<item><title>SQLite Tips</title><link>https://example.com/sqlite</link>
<guid>g2</guid><description>Pragmas for speed.</description></item>
</channel></rss>`

const atomSample = `<?xml version="1.0"?><feed xmlns="http://www.w3.org/2005/Atom">
<title>Atom Feed</title>
<entry><title>Hello World</title><id>urn:1</id><updated>2024-01-01T00:00:00Z</updated>
<link rel="alternate" href="https://example.com/hello"/><summary>First post.</summary></entry>
</feed>`

func TestParseFeeds(t *testing.T) {
	items, title, err := ParseFeed([]byte(rssSample))
	if err != nil || title != "Tech Daily" || len(items) != 2 {
		t.Fatalf("rss: title=%q n=%d err=%v", title, len(items), err)
	}
	if items[0].Title != "Go 1.24 Released" || items[0].GUID != "g1" {
		t.Fatalf("rss item0 wrong: %+v", items[0])
	}
	items, title, err = ParseFeed([]byte(atomSample))
	if err != nil || title != "Atom Feed" || len(items) != 1 {
		t.Fatalf("atom: title=%q n=%d err=%v", title, len(items), err)
	}
	if items[0].Link != "https://example.com/hello" {
		t.Fatalf("atom link = %q", items[0].Link)
	}
}

func TestWatchScanDetectsChanges(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "notes.md")
	if err := os.WriteFile(p, []byte("# hello\nworld"), 0o644); err != nil {
		t.Fatal(err)
	}
	changed, state, err := ScanFolder(dir, map[string]string{})
	if err != nil || len(changed) != 1 {
		t.Fatalf("first scan: changed=%v err=%v", changed, err)
	}
	changed, _, err = ScanFolder(dir, state)
	if err != nil || len(changed) != 0 {
		t.Fatalf("second scan should be clean: changed=%v err=%v", changed, err)
	}
	if err := os.WriteFile(p, []byte("# hello\nedited"), 0o644); err != nil {
		t.Fatal(err)
	}
	changed, _, err = ScanFolder(dir, state)
	if err != nil || len(changed) != 1 {
		t.Fatalf("edit not detected: changed=%v err=%v", changed, err)
	}
	// Non-ingestable extension ignored.
	_ = os.WriteFile(filepath.Join(dir, "img.png"), []byte{0x89, 0x50}, 0o644)
	changed, _, _ = ScanFolder(dir, state)
	for _, c := range changed {
		if strings.HasSuffix(c, ".png") {
			t.Fatal("png must not be scanned for ingest")
		}
	}
}

func TestCartridgeBuildSearchRoundTrip(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "v.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	doc, _, err := db.InsertDocument("zebras", "paste", "", "h1", "{}")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertChunk(doc.ID, 0, 0, "zebras stripes are unique identifiers", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertChunk(doc.ID, 0, 1, "quantum zebra entanglement explained", nil); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "cart.cogcar")
	n, _, err := db.BuildCartridge(out, "Zebra Pack", []int64{doc.ID})
	if err != nil || n < 2 {
		t.Fatalf("build: n=%d err=%v", n, err)
	}
	hits, err := db.SearchCartridge(out, "zebras", 5)
	if err != nil || len(hits) == 0 {
		t.Fatalf("cartridge search: hits=%d err=%v", len(hits), err)
	}
	meta := store.CartridgeMeta(out)
	if meta["title"] != "Zebra Pack" {
		t.Fatalf("meta title = %q", meta["title"])
	}
}

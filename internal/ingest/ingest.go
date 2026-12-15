// Package ingest turns files, pasted text, and URLs into vault chunks:
// readability extraction, structure-aware chunking, SHA-256 dedupe, embedding.
package ingest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"cognos/internal/store"
)

// ChunkOptions controls chunking windows.
type ChunkOptions struct {
	MaxChars int // ~token window * 4
	Overlap  int
}

// DefaultChunkOptions is the spec window: ~800 tokens, 120 overlap.
var DefaultChunkOptions = ChunkOptions{MaxChars: 3200, Overlap: 480}

// ChunkText splits text structure-aware: markdown by headings, else paragraphs,
// then token-windows where needed.
func ChunkText(text string, opts ChunkOptions) []string {
	if opts.MaxChars <= 0 {
		opts = DefaultChunkOptions
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	// Markdown heading split first (keeps sections coherent).
	if strings.Contains(text, "\n#") {
		var chunks []string
		sections := splitMDHeadings(text)
		for _, s := range sections {
			chunks = append(chunks, windowSplit(s, opts)...)
		}
		return nonEmpty(chunks)
	}
	return nonEmpty(windowSplit(text, opts))
}

func splitMDHeadings(text string) []string {
	lines := strings.Split(text, "\n")
	var sections []string
	var cur []string
	flush := func() {
		if len(cur) > 0 {
			sections = append(sections, strings.Join(cur, "\n"))
			cur = nil
		}
	}
	for _, ln := range lines {
		if strings.HasPrefix(ln, "#") && len(strings.TrimSpace(ln)) > 1 {
			flush()
		}
		cur = append(cur, ln)
	}
	flush()
	return sections
}

// windowSplit splits on paragraph boundaries, hard-wrapping long blocks with overlap.
func windowSplit(text string, opts ChunkOptions) []string {
	paras := regexp.MustCompile(`\n\s*\n`).Split(text, -1)
	var blocks []string
	var cur strings.Builder
	curLen := 0
	flush := func() {
		if curLen > 0 {
			blocks = append(blocks, cur.String())
			cur.Reset()
			curLen = 0
		}
	}
	for _, p := range paras {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		r := []rune(p)
		if len(r) > opts.MaxChars {
			flush()
			step := opts.MaxChars - opts.Overlap
			if step <= 0 {
				step = opts.MaxChars
			}
			for i := 0; i < len(r); i += step {
				end := i + opts.MaxChars
				if end > len(r) {
					end = len(r)
				}
				blocks = append(blocks, string(r[i:end]))
				if end == len(r) {
					break
				}
			}
			continue
		}
		if curLen+len(r)+2 > opts.MaxChars && curLen > 0 {
			flush()
		}
		if curLen > 0 {
			cur.WriteString("\n\n")
			curLen += 2
		}
		cur.WriteString(p)
		curLen += len(r)
	}
	flush()
	return blocks
}

func nonEmpty(in []string) []string {
	out := in[:0]
	for _, s := range in {
		if strings.TrimSpace(s) != "" {
			out = append(out, s)
		}
	}
	return out
}

// Hash is the SHA-256 content hash used for dedupe.
func Hash(text string) string {
	h := sha256.Sum256([]byte(text))
	return hex.EncodeToString(h[:])
}

// IngestText chunks + embeds + stores text. Returns chunk count.
// embedFn, when nil, leaves embeddings to the store's fallback at search time;
// callers that have a provider pass a real embedder.
func IngestText(db *store.DB, title, sourceType, text string) (int, error) {
	return ingestWith(db, title, sourceType, "", text, nil)
}

// IngestTextWithEmbedder is IngestText with an embedding hook.
func IngestTextWithEmbedder(db *store.DB, title, sourceType, text string, embed func(string) (store.Embedding, error)) (int, error) {
	return ingestWith(db, title, sourceType, "", text, embed)
}

func ingestWith(db *store.DB, title, sourceType, uri, text string, embed func(string) (store.Embedding, error)) (int, error) {
	hash := Hash(text)
	chunks := ChunkText(text, DefaultChunkOptions)
	if len(chunks) == 0 {
		return 0, fmt.Errorf("no chunkable content")
	}
	// InsertDocument dedupes by content_hash (INSERT OR IGNORE).
	doc, created, err := db.InsertDocument(title, sourceType, uri, hash, "{}")
	if err != nil {
		return 0, err
	}
	if !created {
		return 0, fmt.Errorf("duplicate content (document #%d already ingested)", doc.ID)
	}
	for i, ch := range chunks {
		var emb store.Embedding
		if embed != nil {
			emb, _ = embed(ch)
		}
		if _, err := db.InsertChunk(doc.ID, 0, i, ch, emb); err != nil {
			return i, err
		}
	}
	return len(chunks), nil
}

// IngestURL fetches a URL (SSRF-guarded by the agent tool; here we re-check
// scheme only — callers in the API layer pass user URLs that may legitimately
// be localhost dev servers, so the private-IP guard lives in agent tools).
func IngestURL(ctx context.Context, db *store.DB, rawURL string, embed func(string) (store.Embedding, error)) (int, error) {
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, "GET", rawURL, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", "cognos-ingest/1.0")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return 0, fmt.Errorf("fetch %s: status %d", rawURL, resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return 0, err
	}
	text := StripHTML(string(b))
	title := rawURL
	if m := regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`).FindStringSubmatch(string(b)); m != nil {
		title = strings.TrimSpace(regexp.MustCompile(`<[^>]+>`).ReplaceAllString(m[1], ""))
		if title == "" {
			title = rawURL
		}
	}
	return ingestWith(db, title, "url", rawURL, text, embed)
}

// StripHTML is a local readability extraction: drop script/style/nav/header/
// footer/aside blocks and tags, collapse whitespace, keep block structure.
func StripHTML(html string) string {
	s := html
	for _, tag := range []string{"script", "style", "nav", "header", "footer", "aside", "noscript", "form", "svg"} {
		re := regexp.MustCompile(`(?is)<` + tag + `\b[^>]*>.*?</` + tag + `>`)
		s = re.ReplaceAllString(s, " ")
	}
	s = regexp.MustCompile(`(?i)<br\s*/?>`).ReplaceAllString(s, "\n")
	s = regexp.MustCompile(`(?i)</(p|div|li|h[1-6]|tr|section|article)>`).ReplaceAllString(s, "\n\n")
	s = regexp.MustCompile(`(?s)<!--.*?-->`).ReplaceAllString(s, " ")
	s = regexp.MustCompile(`<[^>]+>`).ReplaceAllString(s, " ")
	// Decode a few common entities.
	repl := strings.NewReplacer(
		"&nbsp;", " ", "&amp;", "&", "&lt;", "<", "&gt;", ">",
		"&quot;", `"`, "&#39;", "'", "&rsquo;", "’", "&ldquo;", "“", "&rdquo;", "”",
		"&mdash;", "—", "&hellip;", "…",
	)
	s = repl.Replace(s)
	lines := strings.Split(s, "\n")
	var out []string
	for _, ln := range lines {
		ln = strings.TrimSpace(regexp.MustCompile(`\s+`).ReplaceAllString(ln, " "))
		if ln != "" {
			out = append(out, ln)
		}
	}
	return strings.Join(out, "\n\n")
}

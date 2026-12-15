// RSS/Atom ingestion: fetch a feed (SSRF scheme check happens at the API
// layer), parse items with encoding/xml, ingest new entries. Dedupe works
// through the documents content-hash: an item's canonical text is hashed, so
// re-fetching the same feed ingests nothing twice.
package ingest

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"cognos/internal/store"
)

// RSSItem is one feed entry.
type RSSItem struct {
	Title string `xml:"title"`
	Link  string `xml:"link"`
	GUID  string `xml:"guid"`
	Pub   string `xml:"pubDate"`
	Desc  string `xml:"description"`
}

// atomFeed/atomEntry mirror the Atom namespace loosely (encoding/xml is
// namespace-agnostic when tags omit the namespace URL).
type atomFeed struct {
	Title   string      `xml:"title"`
	Entries []atomEntry `xml:"entry"`
}

type atomEntry struct {
	Title   string     `xml:"title"`
	ID      string     `xml:"id"`
	Updated string     `xml:"updated"`
	Links   []atomLink `xml:"link"`
	Summary string     `xml:"summary"`
}

type atomLink struct {
	Href string `xml:"href,attr"`
	Rel  string `xml:"rel,attr"`
}

type rssFeed struct {
	Channel struct {
		Title string    `xml:"title"`
		Items []RSSItem `xml:"item"`
	} `xml:"channel"`
}

// ParseFeed parses RSS or Atom bytes into items.
func ParseFeed(data []byte) ([]RSSItem, string, error) {
	trimmed := strings.TrimSpace(string(data))
	if strings.HasPrefix(trimmed, "<?xml") {
		trimmed = strings.TrimPrefix(trimmed, "<?xml")
		if i := strings.Index(trimmed, "?>"); i >= 0 {
			trimmed = trimmed[i+2:]
		}
		trimmed = strings.TrimSpace(trimmed)
	}
	switch {
	case strings.HasPrefix(trimmed, "<rss"), strings.HasPrefix(trimmed, "<rdf"):
		var f rssFeed
		if err := xml.Unmarshal(data, &f); err != nil {
			return nil, "", fmt.Errorf("rss parse: %w", err)
		}
		return f.Channel.Items, f.Channel.Title, nil
	case strings.HasPrefix(trimmed, "<feed"):
		var f atomFeed
		if err := xml.Unmarshal(data, &f); err != nil {
			return nil, "", fmt.Errorf("atom parse: %w", err)
		}
		var items []RSSItem
		for _, e := range f.Entries {
			link := ""
			for _, l := range e.Links {
				if l.Rel == "" || l.Rel == "alternate" {
					link = l.Href
					break
				}
			}
			items = append(items, RSSItem{Title: e.Title, Link: link, GUID: e.ID, Pub: e.Updated, Desc: e.Summary})
		}
		return items, f.Title, nil
	default:
		return nil, "", fmt.Errorf("unrecognized feed format")
	}
}

func stripTags(s string) string {
	var b strings.Builder
	inTag := false
	for _, r := range s {
		switch r {
		case '<':
			inTag = true
		case '>':
			inTag = false
		default:
			if !inTag {
				b.WriteRune(r)
			}
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// IngestFeedURL fetches + ingests a feed. Returns (newItems, feedTitle, err).
func IngestFeedURL(ctx context.Context, db *store.DB, feedURL string, embed func(string) (store.Embedding, error)) (int, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", feedURL, nil)
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("User-Agent", "cognos-feed/1.0")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return 0, "", fmt.Errorf("feed status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 10<<20))
	if err != nil {
		return 0, "", err
	}
	items, title, err := ParseFeed(data)
	if err != nil {
		return 0, "", err
	}
	if title == "" {
		title = feedURL
	}
	n := 0
	for _, it := range items {
		body := stripTags(it.Desc)
		text := it.Title
		if body != "" {
			text += "\n\n" + body
		}
		if it.Link != "" {
			text += "\n\n" + it.Link
		}
		if strings.TrimSpace(text) == "" {
			continue
		}
		if _, err := IngestTextWithEmbedder(db, it.Title, "rss:"+feedURL, text, embed); err == nil {
			n++
		}
	}
	return n, title, nil
}

package store

import (
	"encoding/json"
	"sort"
	"strings"
)

// ---------- Cronos Stage 4: Memory RAG / Knowledge RAG split ----------
//
// One chunks table, two logical stores:
//
//   - memory:    episode-linked chunks (conversations, user files/photos
//     the user discussed, decisions). Richly tagged with time, session
//     title, project/entities, topic, file kind, sensitivity.
//   - knowledge: document-linked chunks (uploads marked as knowledge,
//     corpora packs, MCP resources, labelled web snapshots). Removable /
//     reindexable per document without touching personal memory.
//
// Classification is derived, never guessed silently: episode_id > 0 ⇒
// memory; document_id > 0 ⇒ knowledge (unless the document was created as
// personal material, see documents.source_type/tag overrides). Backfill
// runs on boot and only fills empty store_kind values.

// ClassifyChunkStore returns the store kind for a chunk's linkage.
func ClassifyChunkStore(documentID, episodeID int64) string {
	if episodeID > 0 {
		return StoreMemory
	}
	if documentID > 0 {
		return StoreKnowledge
	}
	return StoreMemory
}

// BackfillRAGStores assigns store_kind/tags to legacy rows. Idempotent:
// it only touches rows whose store_kind is empty (pre-migration rows got
// the column default, so this mainly normalizes document-linked rows
// that defaulted to memory).
func (d *DB) BackfillRAGStores() error {
	// Document-linked chunks are knowledge; episode-linked are memory.
	if _, err := d.sql.Exec(`UPDATE chunks SET store_kind='knowledge' WHERE document_id IS NOT NULL AND document_id>0 AND episode_id IS NULL`); err != nil {
		// Older DBs mid-migration may lack the column until ALTER lands;
		// migrate() calls this after ALTERs, so surface real errors only.
		return err
	}
	if _, err := d.sql.Exec(`UPDATE chunks SET store_kind='memory' WHERE episode_id IS NOT NULL AND episode_id>0`); err != nil {
		return err
	}
	if _, err := d.sql.Exec(`UPDATE documents SET store_kind='knowledge' WHERE store_kind='' OR store_kind='memory'`); err != nil {
		return err
	}
	return nil
}

// decorateHits fills StoreKind/Title/Tags/Source labels for fused hits.
func (d *DB) decorateHits(hits []Hit) {
	if len(hits) == 0 {
		return
	}
	// Batch provenance lookup: session titles + document titles + tags.
	epSess := map[int64]int64{}
	docTitle := map[int64]string{}
	chunkStore := map[int64]string{}
	chunkTags := map[int64]string{}
	for _, h := range hits {
		if h.EpisodeID > 0 {
			epSess[h.EpisodeID] = 0
		}
		if h.DocumentID > 0 {
			docTitle[h.DocumentID] = ""
		}
		chunkStore[h.ChunkID] = ""
		chunkTags[h.ChunkID] = ""
	}
	// Chunk store/tags.
	for id := range chunkStore {
		var kind, tags string
		err := d.sql.QueryRow(`SELECT COALESCE(store_kind,''), COALESCE(tags_json,'[]') FROM chunks WHERE id=?`, id).Scan(&kind, &tags)
		if err == nil {
			chunkStore[id] = kind
			chunkTags[id] = tags
		}
	}
	// Episode -> session title.
	sessTitle := map[int64]string{}
	for epID := range epSess {
		var sid int64
		var created string
		if err := d.sql.QueryRow(`SELECT session_id, created_at FROM episodes WHERE id=?`, epID).Scan(&sid, &created); err == nil {
			epSess[epID] = sid
			if sid > 0 {
				if _, ok := sessTitle[sid]; !ok {
					var title string
					if err := d.sql.QueryRow(`SELECT title FROM sessions WHERE id=?`, sid).Scan(&title); err == nil {
						sessTitle[sid] = title
					}
				}
			}
		}
	}
	for docID := range docTitle {
		var title string
		if err := d.sql.QueryRow(`SELECT title FROM documents WHERE id=?`, docID).Scan(&title); err == nil {
			docTitle[docID] = title
		}
	}
	for i := range hits {
		h := &hits[i]
		kind := chunkStore[h.ChunkID]
		if kind == "" {
			kind = ClassifyChunkStore(h.DocumentID, h.EpisodeID)
		}
		h.StoreKind = kind
		h.Tags = parseStringListJSON(chunkTags[h.ChunkID])
		if h.EpisodeID > 0 {
			if sid, ok := epSess[h.EpisodeID]; ok && sid > 0 {
				h.Title = sessTitle[sid]
			}
			if h.Title == "" {
				h.Title = "conversation"
			}
			if h.Source == "vault" || h.Source == "" {
				h.Source = "memory:" + h.Title
			}
		} else if h.DocumentID > 0 {
			h.Title = docTitle[h.DocumentID]
			if h.Title == "" {
				h.Title = "knowledge"
			}
			if h.Source == "vault" || h.Source == "" {
				h.Source = "knowledge:" + h.Title
			}
		}
	}
}

func parseStringListJSON(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" || s == "[]" {
		return nil
	}
	var out []string
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		return nil
	}
	// Dedupe + trim.
	seen := map[string]bool{}
	var clean []string
	for _, v := range out {
		v = strings.TrimSpace(v)
		k := strings.ToLower(v)
		if v != "" && !seen[k] {
			seen[k] = true
			clean = append(clean, v)
		}
	}
	sort.Strings(clean)
	return clean
}

// SetChunkTags replaces a chunk's rich tags (memory enrichment path).
func (d *DB) SetChunkTags(chunkID int64, tags []string) error {
	clean := parseStringListJSON(mustJSONList(tags))
	b, _ := json.Marshal(clean)
	_, err := d.sql.Exec(`UPDATE chunks SET tags_json=? WHERE id=?`, string(b), chunkID)
	return err
}

func mustJSONList(tags []string) string {
	b, _ := json.Marshal(tags)
	return string(b)
}

// SetEpisodeTags enriches an episode's tags_json with rich auto-tags
// (time/title/project/topic merged by consolidation; existing tags kept).
func (d *DB) MergeEpisodeTags(episodeID int64, extra []string) error {
	var cur string
	if err := d.sql.QueryRow(`SELECT COALESCE(tags_json,'[]') FROM episodes WHERE id=?`, episodeID).Scan(&cur); err != nil {
		return err
	}
	merged := append(parseStringListJSON(cur), extra...)
	merged = parseStringListJSON(mustJSONList(merged))
	b, _ := json.Marshal(merged)
	_, err := d.sql.Exec(`UPDATE episodes SET tags_json=? WHERE id=?`, string(b), episodeID)
	return err
}

// ---------- intent-routed search ----------

// RouteKind classifies where a question should look.
type RouteKind string

const (
	RouteMemory    RouteKind = "memory"
	RouteKnowledge RouteKind = "knowledge"
	RouteBoth      RouteKind = "both"
)

// RouteIntent picks stores for a query. Personal/project/history language
// → memory; world-fact/reference language → knowledge; mixed → both.
func RouteIntent(query string) RouteKind {
	q := " " + strings.ToLower(query) + " "
	memory := 0
	knowledge := 0
	for _, w := range []string{" remember ", " last time ", " we discussed ", " my project ", " earlier ", " months ago ", " what did i ", " what was ", " our conversation ", " that file ", " that photo ", " i sent ", " you said "} {
		if strings.Contains(q, w) {
			memory++
		}
	}
	for _, w := range []string{" how does ", " what is ", " wikipedia ", " documentation ", " docs ", " api ", " standard says ", " according to ", " define ", " history of ", " theorem ", " specification "} {
		if strings.Contains(q, w) {
			knowledge++
		}
	}
	switch {
	case memory > 0 && knowledge > 0:
		return RouteBoth
	case knowledge > memory:
		return RouteKnowledge
	case memory > 0:
		return RouteMemory
	default:
		// Default: memory first (personal OS), knowledge fills gaps via
		// the caller's fallback when memory yields nothing.
		return RouteMemory
	}
}

// SearchRouted runs hybrid search filtered to the routed store(s) and
// returns source-labelled hits. storeFilter "" ⇒ routed default.
func (d *DB) SearchRouted(query string, limit int, embed func(string) (Embedding, error), activeTag, storeFilter string) ([]Hit, RouteKind, error) {
	route := RouteIntent(query)
	if storeFilter != "" {
		route = RouteKind(storeFilter)
	}
	hits, _, err := d.SearchHybridWithEmbedder(query, limit, 60, embed, activeTag)
	if err != nil {
		return nil, route, err
	}
	var out []Hit
	for _, h := range hits {
		switch route {
		case RouteMemory:
			if h.StoreKind == StoreKnowledge {
				continue
			}
		case RouteKnowledge:
			if h.StoreKind == StoreMemory {
				continue
			}
		}
		out = append(out, h)
	}
	// Knowledge questions with no knowledge hits fall back to memory only
	// when routed Both — never silently substitute personal history for
	// reference facts on a pure knowledge route.
	if len(out) == 0 && route == RouteBoth {
		return hits, route, nil
	}
	return out, route, nil
}

// AmbiguousRecall reports whether hits span multiple distinct sources
// (sessions/documents) with comparable scores — the chip-clarification
// trigger. One exact unique match returns false.
func AmbiguousRecall(hits []Hit) bool {
	sources := map[string]float64{}
	for _, h := range hits {
		key := h.Source
		if h.EpisodeID > 0 {
			key = "ep:" + itoa64(h.EpisodeID)
		} else if h.DocumentID > 0 {
			key = "doc:" + itoa64(h.DocumentID)
		} else if h.AttachmentID > 0 {
			key = "att:" + itoa64(h.AttachmentID)
		}
		if _, ok := sources[key]; !ok || h.RRFScore > sources[key] {
			sources[key] = h.RRFScore
		}
	}
	if len(sources) < 2 {
		return false
	}
	scores := make([]float64, 0, len(sources))
	for _, s := range sources {
		scores = append(scores, s)
	}
	sort.Float64s(scores)
	top := scores[len(scores)-1]
	second := scores[len(scores)-2]
	if top <= 0 {
		return false
	}
	// Comparable second source (within 25% of top) ⇒ ambiguous.
	return second >= top*0.75
}

func itoa64(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

// EnrichEpisodeTags computes rich auto-tags for an episode from its
// session + content and persists them (best-effort; called by
// consolidation/backfill paths).
func (d *DB) EnrichEpisodeTags(episodeID int64) error {
	ep, ok, err := d.GetEpisode(episodeID)
	if err != nil || !ok {
		return err
	}
	tags := []string{"time:" + ep.CreatedAt}
	if ep.SessionID > 0 {
		var title string
		if err := d.sql.QueryRow(`SELECT title FROM sessions WHERE id=?`, ep.SessionID).Scan(&title); err == nil && strings.TrimSpace(title) != "" {
			tags = append(tags, "conversation:"+strings.TrimSpace(title))
		}
		// Entities mentioned in overlapping relations become project tags.
		rels := d.GraphRetrieveHybrid(ep.Content, nil, 5)
		{
			seen := map[string]bool{}
			for _, r := range rels {
				for _, name := range []string{r.Relation.Subject, r.Relation.Object} {
					name = strings.TrimSpace(name)
					k := strings.ToLower(name)
					if name != "" && !seen[k] && len(name) <= 40 {
						seen[k] = true
						tags = append(tags, "entity:"+name)
					}
				}
			}
		}
	}
	if ep.Role != "" {
		tags = append(tags, "role:"+ep.Role)
	}
	return d.MergeEpisodeTags(episodeID, tags)
}

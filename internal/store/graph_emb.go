// Graph embeddings (v3.1): entity + relation vectors so graph retrieval is
// hybrid (keyword + dense) with 1-hop neighbor expansion. Vectors are derived
// from the human-readable text; the triples themselves stay auditable.
package store

import (
	"database/sql"
	"math"
	"sort"
	"strings"
	"time"
)

// EntityText builds the embeddable text for an entity: name + kind + its
// top relations as subject.
func (d *DB) EntityText(entityID int64) (string, error) {
	var name, kind string
	err := d.sql.QueryRow(`SELECT name, kind FROM entities WHERE id=?`, entityID).Scan(&name, &kind)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString(name)
	b.WriteString(" (")
	b.WriteString(kind)
	b.WriteString(")")
	rels, _ := d.ActiveRelationsFiltered(name, "", 8)
	for _, r := range rels {
		b.WriteString("; ")
		b.WriteString(r.Subject)
		b.WriteString(" ")
		b.WriteString(r.Predicate)
		b.WriteString(" ")
		b.WriteString(r.Object)
	}
	return b.String(), nil
}

// RefreshEntityEmbedding recomputes one entity's vector (embed nil ⇒ hash).
func (d *DB) RefreshEntityEmbedding(entityID int64, embed func(string) (Embedding, error)) error {
	text, err := d.EntityText(entityID)
	if err != nil {
		return err
	}
	var emb Embedding
	if embed != nil {
		emb, _ = embed(text)
	}
	if emb == nil {
		emb = HashEmbedding(text)
	}
	_, err = d.sql.Exec(`UPDATE entities SET embedding=?, embedding_tag=? WHERE id=?`,
		EncodeEmbedding(emb), fallbackTag(emb), entityID)
	return err
}

// RefreshRelationEmbedding embeds "subject predicate object".
func (d *DB) RefreshRelationEmbedding(relID int64, embed func(string) (Embedding, error)) error {
	var subj, pred, obj string
	err := d.sql.QueryRow(`SELECT s.name, r.predicate, COALESCE(r.object_text,'') FROM relations r JOIN entities s ON s.id=r.subject_id WHERE r.id=?`, relID).Scan(&subj, &pred, &obj)
	if err != nil {
		return err
	}
	text := subj + " " + pred + " " + obj
	var emb Embedding
	if embed != nil {
		emb, _ = embed(text)
	}
	if emb == nil {
		emb = HashEmbedding(text)
	}
	_, err = d.sql.Exec(`UPDATE relations SET embedding=?, embedding_tag=? WHERE id=?`,
		EncodeEmbedding(emb), fallbackTag(emb), relID)
	return err
}

// RefreshAllGraphEmbeddings recomputes entity+relation vectors (bounded).
func (d *DB) RefreshAllGraphEmbeddings(embed func(string) (Embedding, error), limit int) (int, error) {
	if limit <= 0 {
		limit = 500
	}
	n := 0
	var ents []int64
	rows, err := d.sql.Query(`SELECT id FROM entities ORDER BY id LIMIT ?`, limit)
	if err == nil {
		for rows.Next() {
			var id int64
			if rows.Scan(&id) == nil {
				ents = append(ents, id)
			}
		}
		rows.Close()
	}
	for _, id := range ents {
		if err := d.RefreshEntityEmbedding(id, embed); err == nil {
			n++
		}
	}
	var rels []int64
	rows2, err2 := d.sql.Query(`SELECT id FROM relations WHERE invalidated_at IS NULL ORDER BY id LIMIT ?`, limit)
	if err2 == nil {
		for rows2.Next() {
			var id int64
			if rows2.Scan(&id) == nil {
				rels = append(rels, id)
			}
		}
		rows2.Close()
	}
	for _, id := range rels {
		if err := d.RefreshRelationEmbedding(id, embed); err == nil {
			n++
		}
	}
	return n, nil
}

// cosineSim is the dense similarity used for graph scoring.
func cosineSim(a, b []float32) float64 {
	if len(a) == 0 || len(b) == 0 || len(a) != len(b) {
		if len(a) == 384 && len(b) == 384 {
			// fallthrough (same length)
		} else {
			return 0
		}
	}
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}

// ScoredRelation pairs a relation with its hybrid score + hop distance.
type ScoredRelation struct {
	Relation Relation
	Score    float64
	Hop      int // 0 = direct, 1 = neighbor expansion
}

// RelatedRelations returns relations touching an entity (either side), active only.
func (d *DB) RelatedRelations(entityID int64, limit int) ([]Relation, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := d.sql.Query(`
		SELECT r.id, r.subject_id, s.name, r.predicate, COALESCE(r.object_entity_id,0),
		       COALESCE(r.object_text,''), r.confidence, r.valid_from, COALESCE(r.invalidated_at,''),
		       r.salience, r.pinned, r.access_count, COALESCE(r.provenance_episode_id,0),
		       r.provenance, r.created_at
		FROM relations r JOIN entities s ON s.id=r.subject_id
		WHERE r.invalidated_at IS NULL AND (r.subject_id=? OR r.object_entity_id=?)
		ORDER BY r.salience DESC LIMIT ?`, entityID, entityID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Relation
	for rows.Next() {
		var r Relation
		var pinned int
		if err := rows.Scan(&r.ID, &r.SubjectID, &r.Subject, &r.Predicate, &r.ObjectEntityID,
			&r.Object, &r.Confidence, &r.ValidFrom, &r.InvalidatedAt, &r.Salience, &pinned,
			&r.AccessCount, &r.ProvenanceEpisode, &r.Provenance, &r.CreatedAt); err != nil {
			return nil, err
		}
		r.Pinned = pinned != 0
		r.Effective = r.SalienceEffective(time.Now(), 30)
		out = append(out, r)
	}
	return out, rows.Err()
}

// GraphRetrieveHybrid ranks active relations for a query: keyword overlap
// (existing) + dense cosine vs relation/entity vectors + 1-hop expansion
// (relations touching entities named in top direct hits).
func (d *DB) GraphRetrieveHybrid(query string, queryVec []float32, limit int) []ScoredRelation {
	if limit <= 0 {
		limit = 14
	}
	rels, _ := d.ActiveRelationsFiltered("", "", 200)
	q := strings.ToLower(query)
	words := strings.Fields(q)
	type cand struct {
		r     Relation
		score float64
	}
	var cands []cand
	seen := map[int64]bool{}
	now := time.Now()
	for _, r := range rels {
		hay := strings.ToLower(r.Subject + " " + r.Predicate + " " + r.Object)
		sc := r.SalienceEffective(now, 30)
		for _, w := range words {
			if strings.Contains(hay, w) {
				sc += 2
			}
		}
		if queryVec != nil {
			if v, err := d.relationVec(r.ID); err == nil && len(v) > 0 {
				sc += 3 * cosineSim(queryVec, v)
			}
		}
		cands = append(cands, cand{r, sc})
		// NOTE: seen[] is filled only with EMITTED direct hits below, so
		// low-ranked candidates remain eligible for 1-hop expansion.
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].score > cands[j].score })
	var out []ScoredRelation
	// Expansion keys on normalized NAMES, not ids: entities are kind-scoped
	// rows, so "beta" the object and "beta" the subject can be different ids.
	directNames := map[string]bool{}
	for _, c := range cands {
		if len(out) >= limit {
			break
		}
		out = append(out, ScoredRelation{Relation: c.r, Score: c.score, Hop: 0})
		seen[c.r.ID] = true
		if c.r.Subject != "" {
			directNames[normKey(c.r.Subject)] = true
		}
		if c.r.Object != "" {
			directNames[normKey(c.r.Object)] = true
		}
	}
	// 1-hop expansion: other relations touching those names (any kind row).
	for name := range directNames {
		if len(out) >= limit+6 {
			break
		}
		for _, eid := range d.entityIDsByNormName(name) {
			neigh, _ := d.RelatedRelations(eid, 12)
			for _, r := range neigh {
				if seen[r.ID] {
					continue
				}
				seen[r.ID] = true
				sc := r.SalienceEffective(now, 30) * 0.5
				if len(out) < limit+6 {
					out = append(out, ScoredRelation{Relation: r, Score: sc, Hop: 1})
				}
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Hop != out[j].Hop {
			return out[i].Hop < out[j].Hop
		}
		return out[i].Score > out[j].Score
	})
	if len(out) > limit+6 {
		out = out[:limit+6]
	}
	return out
}

// entityIDsByNormName resolves all kind rows for a normalized name.
func (d *DB) entityIDsByNormName(norm string) []int64 {
	rows, err := d.sql.Query(`SELECT id FROM entities WHERE norm_name=?`, norm)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			out = append(out, id)
		}
	}
	return out
}

func (d *DB) relationVec(relID int64) ([]float32, error) {
	var blob sql.RawBytes
	err := d.sql.QueryRow(`SELECT embedding FROM relations WHERE id=?`, relID).Scan(&blob)
	if err != nil {
		return nil, err
	}
	return DecodeEmbedding(blob), nil
}

// EntityVec returns an entity's stored vector (nil when absent).
func (d *DB) EntityVec(entityID int64) []float32 {
	var blob sql.RawBytes
	if err := d.sql.QueryRow(`SELECT embedding FROM entities WHERE id=?`, entityID).Scan(&blob); err != nil {
		return nil
	}
	return DecodeEmbedding(blob)
}

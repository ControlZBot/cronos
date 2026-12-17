package store

import "strings"

// AttachmentRecallHits matches query tokens against attachment filenames
// (score = matched-token fraction). excludeSensitive drops attachments
// bound to sensitive episodes (cloud-bound recalls).
func (d *DB) AttachmentRecallHits(q string, limit int, excludeSensitive bool) []Hit {
	rows, err := d.sql.Query(`SELECT id, filename, COALESCE(episode_id,0), size_bytes, COALESCE(created_at,'')
	 FROM attachments ORDER BY id DESC LIMIT 500`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	tokens := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(q), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-')
	}) {
		if len(w) >= 3 {
			tokens[w] = true
		}
	}
	if len(tokens) == 0 {
		return nil
	}
	var out []Hit
	for rows.Next() {
		var id, ep, size int64
		var name, created string
		if err := rows.Scan(&id, &name, &ep, &size, &created); err != nil {
			continue
		}
		lname := strings.ToLower(name)
		score := 0
		for tok := range tokens {
			if strings.Contains(lname, tok) {
				score++
			}
		}
		if score == 0 {
			continue
		}
		if excludeSensitive && ep > 0 && d.IsEpisodeSensitive(ep) {
			continue
		}
		preview := name
		if created != "" {
			preview = name + " · " + created
		}
		out = append(out, Hit{
			AttachmentID: id, EpisodeID: ep, Source: "attachment:" + name,
			Text: preview, RRFScore: float64(score) / float64(len(tokens)),
		})
		if len(out) >= limit {
			break
		}
	}
	return out
}

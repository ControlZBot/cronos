// Attachments: upload files to a session, extract text (OCR/transcribe when
// available), and attach them to chat turns. Images can ride along as
// OpenAI-style image_url parts for vision-capable providers.
package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"cognos/internal/store"
)

const maxAttachmentBytes = 25 << 20

func attachmentKind(mediaType, filename string) string {
	mt := strings.ToLower(mediaType)
	switch {
	case strings.HasPrefix(mt, "image/"):
		return "image"
	case strings.HasPrefix(mt, "audio/"):
		return "audio"
	case strings.HasPrefix(mt, "text/"), mt == "application/json",
		strings.HasSuffix(filename, ".md"), strings.HasSuffix(filename, ".txt"),
		strings.HasSuffix(filename, ".csv"), strings.HasSuffix(filename, ".json"):
		return "text"
	default:
		return "file"
	}
}

func (s *Server) attachmentsDir() string {
	d := filepath.Join(s.Cfg.DataDir, "attachments")
	_ = os.MkdirAll(d, 0o700)
	return d
}

// POST /api/v1/attachments?session_id=N  (multipart "file")
func (s *Server) uploadAttachment(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		writeErr(w, 405, "method_not_allowed", r.Method)
		return
	}
	if err := r.ParseMultipartForm(maxAttachmentBytes); err != nil {
		writeErr(w, 400, "bad_multipart", err.Error())
		return
	}
	sessionID, _ := strconv.ParseInt(r.FormValue("session_id"), 10, 64)
	f, hdr, err := r.FormFile("file")
	if err != nil {
		// Also accept "audio" (voice field name) for drop-in compat.
		var err2 error
		f, hdr, err2 = r.FormFile("audio")
		if err2 != nil {
			writeErr(w, 400, "missing_file", "file field required")
			return
		}
	}
	defer f.Close()

	mediaType := hdr.Header.Get("Content-Type")
	if mediaType == "" {
		mediaType = "application/octet-stream"
	}
	kind := attachmentKind(mediaType, hdr.Filename)

	// Stream to disk with size cap + sha256 in one pass.
	dir := s.attachmentsDir()
	tmp, err := os.CreateTemp(dir, "att-*")
	if err != nil {
		writeErr(w, 500, "temp_error", err.Error())
		return
	}
	h := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(f, maxAttachmentBytes+1))
	tmp.Close()
	if copyErr != nil {
		_ = os.Remove(tmp.Name())
		writeErr(w, 400, "read_error", copyErr.Error())
		return
	}
	if n > maxAttachmentBytes {
		_ = os.Remove(tmp.Name())
		writeErr(w, 400, "too_large", "attachment exceeds 25 MB")
		return
	}
	sum := hex.EncodeToString(h.Sum(nil))
	ext := filepath.Ext(hdr.Filename)
	final := filepath.Join(dir, sum[:12]+"-"+sanitizeName(strings.TrimSuffix(hdr.Filename, ext))+ext)
	if err := os.Rename(tmp.Name(), final); err != nil {
		_ = os.Remove(tmp.Name())
		writeErr(w, 500, "store_error", err.Error())
		return
	}

	att := &store.Attachment{
		SessionID: sessionID, Filename: hdr.Filename, MediaType: mediaType,
		Kind: kind, SizeBytes: n, SHA256: sum, Path: final,
	}
	// Extracted text: text files inline; images via OCR (linuxenv tesseract
	// when the media pack is installed); audio via whisper when installed.
	// Absence of a tool never fails the upload — extracted_text stays empty
	// and the UI says so honestly.
	switch kind {
	case "text":
		if b, err := os.ReadFile(final); err == nil && len(b) <= 200_000 {
			att.ExtractedText = string(b)
		}
	case "image":
		att.ExtractedText = s.extractImageText(r.Context(), final)
	case "audio":
		if txt, err := s.VoiceSvc.Transcribe(r.Context(), final); err == nil {
			att.ExtractedText = txt
		}
	}
	id, err := s.DB.AddAttachment(att)
	if err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	s.audit("attachment_upload", map[string]any{"id": id, "kind": kind, "bytes": n})
	writeJSON(w, 201, att)
}

func (s *Server) extractImageText(ctx context.Context, path string) string {
	if s.Linux == nil || !s.Linux.Installed() {
		return ""
	}
	// tesseract ships in the media pack; absence ⇒ honest empty.
	out, err := s.Linux.Exec(ctx, "tesseract "+shellQuote(path)+" stdout 2>/dev/null", 30*time.Second)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// GET /api/v1/attachments?session_id=N|episode_id=N ; GET /{id}
func (s *Server) listAttachments(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		writeErr(w, 405, "method_not_allowed", r.Method)
		return
	}
	sessionID, _ := strconv.ParseInt(r.URL.Query().Get("session_id"), 10, 64)
	episodeID, _ := strconv.ParseInt(r.URL.Query().Get("episode_id"), 10, 64)
	rows, err := s.DB.ListAttachments(sessionID, episodeID)
	if err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	if rows == nil {
		rows = []store.Attachment{}
	}
	writeJSON(w, 200, rows)
}

func (s *Server) getAttachment(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 4 {
		writeErr(w, 404, "not_found", "attachment id required")
		return
	}
	id, err := strconv.ParseInt(parts[3], 10, 64)
	if err != nil {
		writeErr(w, 400, "bad_id", "attachment id must be numeric")
		return
	}
	att, err := s.DB.GetAttachment(id)
	if err != nil {
		writeErr(w, 404, "not_found", "attachment not found")
		return
	}
	// Inline metadata JSON (bytes served via download path when needed).
	att.Path = filepath.Base(att.Path)
	writeJSON(w, 200, att)
}

// bindAttachmentsToEpisode links attachment ids to a freshly persisted episode.
func (s *Server) bindAttachmentsToEpisode(episodeID int64, ids []int64) {
	if len(ids) == 0 {
		return
	}
	_ = s.DB.SetEpisodeAttachments(episodeID, ids)
	for _, id := range ids {
		// best-effort backlink; ignore races with deletes
		_, _ = s.DB.SQL().Exec(`UPDATE attachments SET episode_id=? WHERE id=?`, episodeID, id)
	}
}

// attachmentParts builds OpenAI-style content parts for the given
// attachment ids: images as image_url (data URI), extracted text appended.
func (s *Server) attachmentParts(ids []int64) []map[string]any {
	var parts []map[string]any
	for _, id := range ids {
		att, err := s.DB.GetAttachment(id)
		if err != nil {
			continue
		}
		if att.Kind == "image" {
			if b, err := os.ReadFile(att.Path); err == nil && len(b) <= 5<<20 {
				parts = append(parts, map[string]any{
					"type": "image_url",
					"image_url": map[string]any{
						"url": "data:" + att.MediaType + ";base64," + b64(b),
					},
				})
			}
		}
		if att.ExtractedText != "" {
			parts = append(parts, map[string]any{
				"type": "text",
				"text": "[attachment " + att.Filename + " extracted text]\n" + truncateStr(att.ExtractedText, 8000),
			})
		}
	}
	return parts
}

func b64(b []byte) string {
	const tbl = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	var out strings.Builder
	out.Grow((len(b) + 2) / 3 * 4)
	for i := 0; i < len(b); i += 3 {
		var v uint32
		rem := len(b) - i
		v = uint32(b[i]) << 16
		if rem > 1 {
			v |= uint32(b[i+1]) << 8
		}
		if rem > 2 {
			v |= uint32(b[i+2])
		}
		out.WriteByte(tbl[(v>>18)&63])
		out.WriteByte(tbl[(v>>12)&63])
		if rem > 1 {
			out.WriteByte(tbl[(v>>6)&63])
		} else {
			out.WriteByte('=')
		}
		if rem > 2 {
			out.WriteByte(tbl[v&63])
		} else {
			out.WriteByte('=')
		}
	}
	return out.String()
}

var _ = json.Marshal

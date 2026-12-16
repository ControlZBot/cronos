// Voice endpoints: status, STT (multipart audio → transcript), TTS (text → WAV).
package api

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"cognos/internal/voice"
)

func (s *Server) voiceStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		writeErr(w, 405, "method_not_allowed", r.Method)
		return
	}
	writeJSON(w, 200, s.VoiceSvc.Status())
}

func (s *Server) voiceTranscribe(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		writeErr(w, 405, "method_not_allowed", r.Method)
		return
	}
	if err := r.ParseMultipartForm(25 << 20); err != nil {
		writeErr(w, 400, "bad_multipart", err.Error())
		return
	}
	f, hdr, err := r.FormFile("audio")
	if err != nil {
		writeErr(w, 400, "missing_audio", "audio file field required")
		return
	}
	defer f.Close()
	// Save to a temp file (whisper needs a path; webm/opus supported by
	// modern whisper-cli via ffmpeg-core… honest failure surfaces below).
	ext := filepath.Ext(hdr.Filename)
	if ext == "" {
		ext = ".webm"
	}
	tmpDir := filepath.Join(s.Cfg.DataDir, "scratch")
	_ = os.MkdirAll(tmpDir, 0o700)
	tmp, err := os.CreateTemp(tmpDir, "voice-*"+ext)
	if err != nil {
		writeErr(w, 500, "temp_error", err.Error())
		return
	}
	defer os.Remove(tmp.Name())
	if _, err := io.Copy(tmp, io.LimitReader(f, 25<<20)); err != nil {
		tmp.Close()
		writeErr(w, 400, "read_error", err.Error())
		return
	}
	tmp.Close()
	text, err := s.VoiceSvc.Transcribe(r.Context(), tmp.Name())
	if err != nil {
		var ce *voice.CapabilityError
		if errors.As(err, &ce) {
			writeJSON(w, 200, map[string]any{"ok": false, "capability_unavailable": true, "error": err.Error(), "capability": ce.Component})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	s.audit("voice_transcribe", map[string]any{"chars": len(text), "bytes": hdr.Size})
	writeJSON(w, 200, map[string]any{"ok": true, "text": text})
}

func (s *Server) voiceSynthesize(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		writeErr(w, 405, "method_not_allowed", r.Method)
		return
	}
	var body struct {
		Text string `json:"text"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, 400, "bad_json", err.Error())
		return
	}
	if strings.TrimSpace(body.Text) == "" {
		writeErr(w, 400, "empty_text", "text required")
		return
	}
	// Cap synthesis length (phone-friendly chunks).
	if len(body.Text) > 2000 {
		body.Text = body.Text[:2000]
	}
	wav, err := s.VoiceSvc.Synthesize(r.Context(), body.Text)
	if err != nil {
		var ce *voice.CapabilityError
		if errors.As(err, &ce) {
			writeJSON(w, 200, map[string]any{"ok": false, "capability_unavailable": true, "error": err.Error(), "capability": ce.Component})
			return
		}
		writeErr(w, 500, "synth_error", err.Error())
		return
	}
	w.Header().Set("Content-Type", "audio/wav")
	w.Header().Set("Content-Length", itoa(len(wav)))
	_, _ = w.Write(wav)
}

func itoa(n int) string {
	// small local helper (avoids strconv import churn in this file)
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

// Package voice wraps the local whisper.cpp (STT) and piper (TTS) binaries.
// Honest capability reporting: when the runtime/model is absent, callers get
// a structured CapabilityError, never fabricated transcripts or audio.
package voice

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"cognos/internal/download"
)

// CapabilityError marks a missing voice component (UI renders a Store CTA).
type CapabilityError struct{ Component string }

func (e *CapabilityError) Error() string {
	return fmt.Sprintf("capability_unavailable: %s not installed (Store → Voice)", e.Component)
}

// Service runs whisper/piper from the download manager's installed paths.
type Service struct {
	DL *download.Manager
	// Overrides for tests (fake binaries).
	WhisperBinOverride string
	PiperBinOverride   string
}

func (s *Service) whisperBin() string {
	if s.WhisperBinOverride != "" {
		return s.WhisperBinOverride
	}
	if s.DL == nil {
		return ""
	}
	return s.DL.WhisperPath()
}

func (s *Service) piperBin() string {
	if s.PiperBinOverride != "" {
		return s.PiperBinOverride
	}
	if s.DL == nil {
		return ""
	}
	return s.DL.PiperPath()
}

// Status reports what voice components exist (for the UI).
type Status struct {
	WhisperRuntime bool   `json:"whisper_runtime"`
	WhisperModel   string `json:"whisper_model,omitempty"`
	PiperRuntime   bool   `json:"piper_runtime"`
	PiperVoice     string `json:"piper_voice,omitempty"`
	ReadySTT       bool   `json:"ready_stt"`
	ReadyTTS       bool   `json:"ready_tts"`
}

// Status computes the speech capability report.
func (s *Service) Status() Status {
	st := Status{
		WhisperRuntime: s.whisperBin() != "",
		PiperRuntime:   s.piperBin() != "",
	}
	if s.DL != nil {
		st.WhisperModel = s.DL.WhisperModelPath()
		st.PiperVoice = s.DL.PiperVoicePath()
	}
	st.ReadySTT = st.WhisperRuntime && st.WhisperModel != ""
	st.ReadyTTS = st.PiperRuntime && st.PiperVoice != ""
	return st
}

// Transcribe runs whisper-cli over an audio file and returns the transcript.
// whisper-cli flags: -m model -f audio.wav -otxt -of <prefix> (writes .txt)
// or --no-timestamps with stdout capture on newer builds. We use -otxt and
// read the file (most portable across versions).
func (s *Service) Transcribe(ctx context.Context, audioPath string) (string, error) {
	bin := s.whisperBin()
	if bin == "" {
		return "", &CapabilityError{Component: "whisper.cpp runtime"}
	}
	model := ""
	if s.DL != nil {
		model = s.DL.WhisperModelPath()
	}
	if model == "" {
		return "", &CapabilityError{Component: "whisper model (ggml-tiny/base)"}
	}
	if _, err := os.Stat(audioPath); err != nil {
		return "", fmt.Errorf("audio file: %w", err)
	}
	prefix := strings.TrimSuffix(audioPath, filepath.Ext(audioPath)) + ".whisper"
	cctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	c := exec.CommandContext(cctx, bin, "-m", model, "-f", audioPath, "-otxt", "-of", prefix, "-nt", "-np")
	c.Env = scrubEnv()
	var buf bytes.Buffer
	c.Stdout = &buf
	c.Stderr = &buf
	if err := c.Run(); err != nil {
		// Fallback: stdout transcript (older builds without -np/-nt).
		c2 := exec.CommandContext(cctx, bin, "-m", model, "-f", audioPath, "-nt")
		c2.Env = scrubEnv()
		var b2 bytes.Buffer
		c2.Stdout = &b2
		c2.Stderr = &b2
		if err2 := c2.Run(); err2 != nil {
			return strings.TrimSpace(b2.String()), fmt.Errorf("whisper: %v (fallback: %v)", err, err2)
		}
		return strings.TrimSpace(b2.String()), nil
	}
	b, err := os.ReadFile(prefix + ".txt")
	if err != nil {
		return "", fmt.Errorf("whisper output missing: %w", err)
	}
	defer os.Remove(prefix + ".txt")
	return strings.TrimSpace(string(b)), nil
}

// Synthesize runs piper and returns WAV bytes.
func (s *Service) Synthesize(ctx context.Context, text string) ([]byte, error) {
	bin := s.piperBin()
	if bin == "" {
		return nil, &CapabilityError{Component: "piper runtime"}
	}
	voicePath := ""
	if s.DL != nil {
		voicePath = s.DL.PiperVoicePath()
	}
	if voicePath == "" {
		return nil, &CapabilityError{Component: "piper voice (en_US-lessac-medium)"}
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	c := exec.CommandContext(cctx, bin, "--model", voicePath, "--output_file", "-")
	c.Env = scrubEnv()
	c.Stdin = strings.NewReader(text)
	var outBuf, errBuf bytes.Buffer
	c.Stdout = &outBuf
	c.Stderr = &errBuf
	if err := c.Run(); err != nil {
		return nil, fmt.Errorf("piper: %v: %s", err, truncate(errBuf.String(), 500))
	}
	if outBuf.Len() == 0 {
		return nil, fmt.Errorf("piper produced no audio")
	}
	return outBuf.Bytes(), nil
}

func scrubEnv() []string {
	var out []string
	for _, e := range os.Environ() {
		k := e
		if i := strings.IndexByte(e, '='); i >= 0 {
			k = e[:i]
		}
		up := strings.ToUpper(k)
		if strings.Contains(up, "API_KEY") || strings.Contains(up, "TOKEN") || strings.Contains(up, "SECRET") || up == "COGNOS_TOKEN" {
			continue
		}
		out = append(out, e)
	}
	return out
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

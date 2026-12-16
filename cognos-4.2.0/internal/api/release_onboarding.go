package api

import (
	"fmt"
	"net/http"
	"runtime"
	"strings"

	"cognos/internal/download"
)

// onboardingStatusV2: extends onboardingStatus with voice/Linux/done flags.
func (s *Server) onboardingStatusV2(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, 405, "method_not_allowed", "GET only")
		return
	}
	rep := download.DetectEnv(s.Cfg.DataDir)
	provs, _ := s.DB.ListProviders()
	rep.Providers = len(provs)
	models := s.DL.InstalledModels()
	loadedID, _ := s.DB.GetSetting("local_model_id")
	hasDefault := false
	for _, im := range models {
		if im.ID == download.DefaultModelID {
			hasDefault = true
		}
	}
	done := false
	if v, ok := s.DB.GetSetting("onboarding_v1"); ok && strings.Contains(v, "\"done\":true") {
		done = true
	}
	ready := done || (rep.HasRuntime && len(models) > 0 && len(provs) > 0)
	vs := s.VoiceSvc.Status()
	writeJSON(w, 200, map[string]any{
		"env":               rep,
		"installed_models":  models,
		"has_default_model": hasDefault,
		"default_model_id":  download.DefaultModelID,
		"loaded_model_id":   strings.Trim(loadedID, "\""),
		"ready":             ready,
		"onboarding_done":   done,
		"voice_stt_ready":   vs.ReadySTT,
		"voice_tts_ready":   vs.ReadyTTS,
		"linux_installed":   s.Linux.Installed(),
		"next_steps":        onboardingNextSteps(rep, len(models), len(provs)),
	})
}

type onboardingInstallRequest struct {
	ModelID string `json:"model_id"`
	Voice   string `json:"voice"` // none|stt|tts|both
	Linux   bool   `json:"linux"`
}

type onboardingInstallResponse2 struct {
	RuntimeJob  string   `json:"runtime_job_id,omitempty"`
	ModelJob    string   `json:"model_job_id,omitempty"`
	VoiceJobs   []string `json:"voice_job_ids,omitempty"`
	LinuxJob    string   `json:"linux_job_id,omitempty"`
	Packs       []string `json:"packs,omitempty"`
	Errors      []string `json:"errors,omitempty"`
	Probability string   `json:"mode,omitempty"`
}

// onboardingInstallV2: optional choices; empty body = legacy behaviour.
func (s *Server) onboardingInstallV2(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method_not_allowed", "POST only")
		return
	}
	var req onboardingInstallRequest
	_ = decodeJSON(r, &req) // empty body tolerated
	resp := onboardingInstallResponse2{Probability: "async"}
	start := func(id string) (string, string) {
		it := download.ByID(id)
		if it == nil {
			return "", fmt.Sprintf("unknown item %q", id)
		}
		if it.SizeBytes > 0 {
			if _, free, err := download.StatFSFree(s.Cfg.DataDir); err == nil && free < it.SizeBytes*11/10 {
				return "", fmt.Sprintf("insufficient_space: need ~%d bytes for %s, only %d free", it.SizeBytes, id, free)
			}
		}
		j, err := s.DL.Start(id)
		if err != nil {
			return "", err.Error()
		}
		return j.ID, ""
	}
	if s.effectiveRuntimePath() == "" {
		if id, e := start("runtime-llamacpp"); e != "" {
			resp.Errors = append(resp.Errors, "runtime: "+e)
		} else {
			resp.RuntimeJob = id
		}
	}
	modelID := req.ModelID
	if modelID == "" {
		modelID = download.DefaultModelID
	}
	have := false
	for _, im := range s.DL.InstalledModels() {
		if im.ID == modelID {
			have = true
		}
	}
	if !have {
		if id, e := start(modelID); e != "" {
			resp.Errors = append(resp.Errors, "model: "+e)
		} else {
			resp.ModelJob = id
		}
	}
	voice := strings.ToLower(strings.TrimSpace(req.Voice))
	if voice == "stt" || voice == "both" {
		for _, vid := range []string{"runtime-whisper", "whisper-tiny"} {
			if id, e := start(vid); e == "" {
				resp.VoiceJobs = append(resp.VoiceJobs, id)
			} else {
				resp.Errors = append(resp.Errors, vid+": "+e)
			}
		}
	}
	if voice == "tts" || voice == "both" {
		for _, vid := range []string{"runtime-piper", "piper-voice-en", "piper-voice-en-json"} {
			if id, e := start(vid); e == "" {
				resp.VoiceJobs = append(resp.VoiceJobs, id)
			} else {
				resp.Errors = append(resp.Errors, vid+": "+e)
			}
		}
	}
	if req.Linux && !s.Linux.Installed() {
		rootfsID := "linux-alpine-arm64"
		if runtime.GOARCH == "amd64" {
			rootfsID = "linux-alpine-x86_64"
		}
		if id, e := start(rootfsID); e == "" {
			resp.LinuxJob = id
		} else {
			resp.Errors = append(resp.Errors, "linux: "+e)
		}
	}
	status := 202
	if resp.RuntimeJob == "" && resp.ModelJob == "" && len(resp.VoiceJobs) == 0 && resp.LinuxJob == "" && len(resp.Errors) > 0 {
		status = 500
	}
	writeJSON(w, status, resp)
}

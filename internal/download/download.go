// Package download is cognos's in-app acquisition layer: a resumable,
// verifiable download manager plus the static catalog of local models,
// the llama.cpp runtime, knowledge corpora and cloud-provider presets.
// Everything the plan calls "one download, everything inside" flows here:
// the user fetches ONE cognos binary, then the app fetches the rest.
package download

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	gosuntime "runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

// ---------- catalog ----------

// Tier is a coarse resource class used by the UI to warn/confirm.
type Tier string

const (
	TierPhone    Tier = "phone" // comfortable on a phone-class device
	TierBalanced Tier = "balanced"
	TierHeavy    Tier = "heavy" // desktop/GPU-class; phone will crawl
)

// Item is one catalog entry (model, runtime, corpus, or provider preset).
type Item struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"` // model | runtime | corpus | provider_preset
	Name        string `json:"name"`
	Description string `json:"description"`
	SizeBytes   int64  `json:"size_bytes,omitempty"`
	Tier        Tier   `json:"tier,omitempty"`
	// Model/runtime/corpus download fields:
	SourceURL string `json:"source_url,omitempty"`
	SHA256    string `json:"sha256,omitempty"`
	Filename  string `json:"filename,omitempty"` // models/<file>
	License   string `json:"license,omitempty"`
	Params    string `json:"params,omitempty"`
	// Provider preset fields:
	ProviderName  string   `json:"provider_name,omitempty"`
	ProviderKind  string   `json:"provider_kind,omitempty"` // local | cloud
	BaseURL       string   `json:"base_url,omitempty"`
	DefaultModels []string `json:"default_models,omitempty"`
	Roles         []string `json:"default_roles,omitempty"`
	NeedsAPIKey   bool     `json:"needs_api_key,omitempty"`
}

// Catalog returns the static v2 catalog. URLs are upstream-canonical
// (HuggingFace resolve, GitHub releases API for the runtime is resolved
// at install time, Project Gutenberg plain-text editions).
func Catalog() []Item {
	q := func(id, name, desc, repo, file, params string, size int64, tier Tier) Item {
		return Item{
			ID: id, Kind: "model", Name: name, Description: desc,
			SourceURL: fmt.Sprintf("https://huggingface.co/%s/resolve/main/%s", repo, file),
			Filename:  file, Params: params, SizeBytes: size, Tier: tier,
			License: "see model card on HuggingFace",
		}
	}
	items := []Item{
		q("qwen2.5-0.5b-q4", "Qwen2.5 0.5B Instruct · Q4_K_M", "Tiny, fastest phone model. Chat + tools basics; low quality ceiling.",
			"Qwen/Qwen2.5-0.5B-Instruct-GGUF", "qwen2.5-0.5b-instruct-q4_k_m.gguf", "0.5B", 397_000_000, TierPhone),
		q("qwen2.5-1.5b-q4", "Qwen2.5 1.5B Instruct · Q4_K_M", "Sweet spot for phones: decent reasoning, fast tokens.",
			"Qwen/Qwen2.5-1.5B-Instruct-GGUF", "qwen2.5-1.5b-instruct-q4_k_m.gguf", "1.5B", 986_000_000, TierPhone),
		q("qwen2.5-3b-q4", "Qwen2.5 3B Instruct · Q4_K_M", "Best phone quality here; slower, warmer. Mind battery/thermal.",
			"Qwen/Qwen2.5-3B-Instruct-GGUF", "qwen2.5-3b-instruct-q4_k_m.gguf", "3B", 1_930_000_000, TierBalanced),
		q("qwen2.5-7b-q4", "Qwen2.5 7B Instruct · Q4_K_M", "Desktop-class quality. On a phone expect a crawl — included for workstations.",
			"Qwen/Qwen2.5-7B-Instruct-GGUF", "qwen2.5-7b-instruct-q4_k_m.gguf", "7B", 4_680_000_000, TierHeavy),
		q("llama3.2-1b-q4", "Llama 3.2 1B Instruct · Q4_K_M", "Meta's tiny official model (bartowski mirror).",
			"bartowski/Llama-3.2-1B-Instruct-GGUF", "Llama-3.2-1B-Instruct-Q4_K_M.gguf", "1B", 806_000_000, TierPhone),
		q("llama3.2-3b-q4", "Llama 3.2 3B Instruct · Q4_K_M", "Meta 3B: strong tool calling for its size.",
			"bartowski/Llama-3.2-3B-Instruct-GGUF", "Llama-3.2-3B-Instruct-Q4_K_M.gguf", "3B", 2_020_000_000, TierBalanced),
		{ID: "runtime-llamacpp", Kind: "runtime", Name: "llama.cpp runtime", Tier: TierPhone,
			Description: "Local inference server (llama-server). Resolved from the latest GitHub release for your OS/arch at install time; extracted to <data>/runtime and exec-probed."},
		{ID: "runtime-qnn-genie", Kind: "runtime", Name: "Qualcomm QNN / Genie runtime (manual)", Tier: TierPhone,
			Description: "Hexagon NPU inference via Qualcomm AI Engine Direct (QNN) / Genie. There is NO redistributable one-click download: the QNN SDK (QAIRT) is gated by Qualcomm, ggml-qnn exists as upstream llama.cpp work (not a shipped release), and Genie needs QNN-converted models (not stock GGUF). Steps: (1) obtain the QNN SDK from Qualcomm, (2) build/fetch a Genie genie-t2t-run or ggml-qnn llama build for aarch64 Android, (3) paste its URL below (optional SHA-256) or place files in <data>/runtime/qnn/. cognos extracts, exec-probes, and only then reports it present — presence alone never claims NPU speed.",
			License:     "Qualcomm AI Engine Direct SDK terms apply (obtained directly from Qualcomm)",
			Filename:    "qnn.download.tar.gz"},
		{ID: "linux-alpine-arm64", Kind: "rootfs", Name: "Local Linux — Alpine (arm64)", Tier: TierPhone,
			Description: "Alpine minirootfs for your phone: a real, mutable Linux you own. Extracted to <data>/linux/alpine; agent runs commands inside it via linux_exec. SHA-256 pinned to Alpine's published .sha256; extraction is health-gated before the install is reported ready.",
			SourceURL:   "https://dl-cdn.alpinelinux.org/alpine/v3.20/releases/aarch64/alpine-minirootfs-3.20.3-aarch64.tar.gz",
			Filename:    "alpine-minirootfs-arm64.tar.gz", SizeBytes: 3_947_906,
			SHA256: "041fa34a81788242df9e78fa69b97ab45b8ec47ddbf88864755610414a7bf3de", License: "MIT (Alpine)"},
		{ID: "linux-alpine-x86_64", Kind: "rootfs", Name: "Local Linux — Alpine (x86_64)", Tier: TierPhone,
			Description: "Alpine minirootfs for x86_64 hosts. Extracted to <data>/linux/alpine; agent runs commands inside via linux_exec. SHA-256 pinned to Alpine's published .sha256; extraction is health-gated before the install is reported ready.",
			SourceURL:   "https://dl-cdn.alpinelinux.org/alpine/v3.20/releases/x86_64/alpine-minirootfs-3.20.3-x86_64.tar.gz",
			Filename:    "alpine-minirootfs-x86_64.tar.gz", SizeBytes: 3_490_290,
			SHA256: "d4e6fd67dcf75e40c451560ac7265166c2b72a0f38ddc9aae756a7de3d1efa0c", License: "MIT (Alpine)"},
		{ID: "linux-proot-next-arm64", Kind: "prootbin", Name: "Local Linux runner — proot-next (arm64)", Tier: TierPhone,
			Description: "Static proot-next 0.3.11 binary for Android phones without a system proot. SHA-256 pinned; installed to <data>/linux/proot and exec-probed. proot-next is opt-in (COGNOS_PROOT_NEXT=1) and only used after a live probe passes — Linux degrades honestly to chroot/jail instead of hanging if it doesn't work on your device.",
			SourceURL:   "https://github.com/selkies-project/proot-next/releases/download/0.3.11/proot-aarch64",
			Filename:    "proot-aarch64", SizeBytes: 7_551_168,
			SHA256: "dc87e02bbd233bb1739b5698bda0afe02f5f467df368486ae2af2c72a8d8823f", License: "MPL-2.0 (proot-next)"},
		{ID: "linux-proot-next-x86_64", Kind: "prootbin", Name: "Local Linux runner — proot-next (x86_64)", Tier: TierPhone,
			Description: "Static proot-next 0.3.11 binary for x86_64 hosts/emulators without a system proot. SHA-256 pinned; installed to <data>/linux/proot and exec-probed. Opt-in (COGNOS_PROOT_NEXT=1) and probe-gated like the arm64 build.",
			SourceURL:   "https://github.com/selkies-project/proot-next/releases/download/0.3.11/proot-x86_64",
			Filename:    "proot-x86_64", SizeBytes: 7_387_560,
			SHA256: "e3885742b77e3ebe6cf7fa8919d925fc3d33433b3b7d495a4ba4f0ec7ab6e93f", License: "MPL-2.0 (proot-next)"},
		{ID: "pack-dev", Kind: "pack", Name: "Linux pack: dev tools (apk)", Tier: TierBalanced,
			Description: "Inside your local Linux: python3, git, curl, build-base, ca-certificates via apk. Requires Local Linux installed first.",
			Filename:    "dev", License: "various (apk)"},
		{ID: "pack-media", Kind: "pack", Name: "Linux pack: media + OCR/PDF (apk)", Tier: TierBalanced,
			Description: "Inside your local Linux: ffmpeg, tesseract-ocr, poppler-utils via apk. Requires Local Linux installed first.",
			Filename:    "media", License: "various (apk)"},
		{ID: "runtime-whisper", Kind: "whisper_runtime", Name: "whisper.cpp runtime (speech-to-text)", Tier: TierPhone,
			Description: "Local speech recognition. Resolved from the latest whisper.cpp GitHub release for your OS/arch; extracted to <data>/runtime/whisper and exec-probed. Labelled unverified-size-only.", Filename: "whisper-cli"},
		{ID: "whisper-tiny", Kind: "whisper_model", Name: "Whisper tiny.en (39 MB)", Tier: TierPhone,
			Description: "Fastest English speech-to-text model (ggml-tiny.en). ~75 MB RAM. Install the whisper.cpp runtime first.",
			SourceURL:   "https://huggingface.co/ggerganov/whisper.cpp/resolve/main/ggml-tiny.en.bin", Filename: "ggml-tiny.en.bin", SizeBytes: 39_000_000, License: "MIT (whisper.cpp)"},
		{ID: "whisper-base", Kind: "whisper_model", Name: "Whisper base.en (142 MB)", Tier: TierBalanced,
			Description: "Better accuracy, still phone-friendly (ggml-base.en). ~390 MB RAM. Install the whisper.cpp runtime first.",
			SourceURL:   "https://huggingface.co/ggerganov/whisper.cpp/resolve/main/ggml-base.en.bin", Filename: "ggml-base.en.bin", SizeBytes: 142_000_000, License: "MIT (whisper.cpp)"},
		{ID: "runtime-piper", Kind: "piper_runtime", Name: "piper (text-to-speech)", Tier: TierPhone,
			Description: "Fast local neural TTS (piper). Resolved from the piper GitHub release for your OS/arch; extracted to <data>/runtime/piper and exec-probed. Labelled unverified-size-only.", Filename: "piper"},
		{ID: "piper-voice-en", Kind: "piper_voice", Name: "Piper voice: en_US-lessac-medium (~60 MB)", Tier: TierPhone,
			Description: "English neural voice for piper. Install the piper runtime first.",
			SourceURL:   "https://huggingface.co/rhasspy/piper-voices/resolve/main/en/en_US/lessac/medium/en_US-lessac-medium.onnx", Filename: "en_US-lessac-medium.onnx", SizeBytes: 63_000_000, License: "MIT (piper-voices)"},
		{ID: "piper-voice-en-json", Kind: "piper_voice", Name: "Piper voice config (en_US-lessac-medium)", Tier: TierPhone,
			Description: "Voice config JSON paired with en_US-lessac-medium.onnx. Install the piper runtime first.",
			SourceURL:   "https://huggingface.co/rhasspy/piper-voices/resolve/main/en/en_US/lessac/medium/en_US-lessac-medium.onnx.json", Filename: "en_US-lessac-medium.onnx.json", SizeBytes: 5_000, License: "MIT (piper-voices)"},
		{ID: "embed-nomic", Kind: "embedding_model", Name: "Embedding model: nomic-embed-text (274 MB)", Tier: TierBalanced,
			Description: "768-dim embedding model for semantic vault search (needs Ollama or any OpenAI-compatible /embeddings endpoint serving it). After installing: add the provider in Vault, then POST /api/v1/embeddings/reembed to retag the vault. Until then cognos uses its built-in hash384 fallback (labelled honestly).",
			SourceURL:   "https://huggingface.co/nomic-ai/nomic-embed-text-v1.5/resolve/main/nomic-embed-text-v1.5.Q4_K_M.gguf", Filename: "nomic-embed-text-v1.5.Q4_K_M.gguf", SizeBytes: 274_000_000, License: "Apache-2.0 (Nomic)"},
		{ID: "embed-minilm", Kind: "embedding_model", Name: "Embedding model: all-MiniLM-L6-v2 (90 MB)", Tier: TierPhone,
			Description: "384-dim fast embedding model (same dim as the hash fallback, real semantics). Serve via Ollama-compatible /embeddings, then re-embed to retag. Smallest real-embedding option for phones.",
			SourceURL:   "https://huggingface.co/sentence-transformers/all-MiniLM-L6-v2/resolve/main/onnx/model_quantized.onnx", Filename: "all-MiniLM-L6-v2-quantized.onnx", SizeBytes: 90_000_000, License: "Apache-2.0 (sentence-transformers)"},
		{ID: "corpus-moby-dick", Kind: "corpus", Name: "Moby Dick — Herman Melville", Tier: TierPhone,
			Description: "Project Gutenberg #2701 full text, ingested into your vault as searchable memory.",
			SourceURL:   "https://www.gutenberg.org/files/2701/2701-0.txt", SizeBytes: 1_240_000, Filename: "moby-dick.txt", License: "public domain"},
		{ID: "corpus-pride-prejudice", Kind: "corpus", Name: "Pride and Prejudice — Jane Austen", Tier: TierPhone,
			Description: "Project Gutenberg #1342 full text, ingested into your vault.",
			SourceURL:   "https://www.gutenberg.org/files/1342/1342-0.txt", SizeBytes: 700_000, Filename: "pride-and-prejudice.txt", License: "public domain"},
		{ID: "corpus-sherlock", Kind: "corpus", Name: "Adventures of Sherlock Holmes — Conan Doyle", Tier: TierPhone,
			Description: "Project Gutenberg #1661 full text, ingested into your vault.",
			SourceURL:   "https://www.gutenberg.org/files/1661/1661-0.txt", SizeBytes: 440_000, Filename: "sherlock-holmes.txt", License: "public domain"},
		{ID: "preset-openai", Kind: "provider_preset", Name: "OpenAI", ProviderName: "OpenAI", ProviderKind: "cloud",
			BaseURL: "https://api.openai.com/v1", DefaultModels: []string{"gpt-4o-mini", "gpt-4o"}, Roles: []string{"chat", "heavy"}, NeedsAPIKey: true,
			Description: "Cloud chat/heavy. Paste an API key to add."},
		{ID: "preset-openrouter", Kind: "provider_preset", Name: "OpenRouter", ProviderName: "OpenRouter", ProviderKind: "cloud",
			BaseURL: "https://openrouter.ai/api/v1", DefaultModels: []string{"openai/gpt-4o-mini"}, Roles: []string{"chat", "heavy"}, NeedsAPIKey: true,
			Description: "One key, hundreds of models."},
		{ID: "preset-groq", Kind: "provider_preset", Name: "Groq", ProviderName: "Groq", ProviderKind: "cloud",
			BaseURL: "https://api.groq.com/openai/v1", DefaultModels: []string{"llama-3.3-70b-versatile"}, Roles: []string{"chat", "heavy"}, NeedsAPIKey: true,
			Description: "Very fast cloud inference."},
		{ID: "preset-ollama", Kind: "provider_preset", Name: "Ollama (local)", ProviderName: "Ollama", ProviderKind: "local",
			BaseURL: "http://127.0.0.1:11434/v1", DefaultModels: []string{"llama3.2:3b"}, Roles: []string{"chat", "heavy"}, NeedsAPIKey: false,
			Description: "If you run Ollama yourself. No key needed; probe verifies reachability."},
		{ID: "preset-lmstudio", Kind: "provider_preset", Name: "LM Studio (local)", ProviderName: "LM Studio", ProviderKind: "local",
			BaseURL: "http://127.0.0.1:1234/v1", DefaultModels: []string{"local-model"}, Roles: []string{"chat", "heavy"}, NeedsAPIKey: false,
			Description: "If you run LM Studio yourself. No key needed; probe verifies reachability."},
	}
	return items
}

// ByID returns a catalog item (nil when unknown).
func ByID(id string) *Item {
	for _, it := range Catalog() {
		if it.ID == id {
			v := it
			return &v
		}
	}
	return nil
}

// DefaultModelID is the phone-tier model installed by one-tap onboarding.
const DefaultModelID = "qwen2.5-1.5b-q4"

// ---------- manager ----------

type JobStatus string

const (
	StatusQueued      JobStatus = "queued"
	StatusDownloading JobStatus = "downloading"
	StatusVerifying   JobStatus = "verifying"
	StatusInstalling  JobStatus = "installing"
	StatusDone        JobStatus = "done"
	StatusError       JobStatus = "error"
	StatusCancelled   JobStatus = "cancelled"
)

// Progress is emitted (throttled by the manager) for UI + /ws/events.
type Progress struct {
	JobID    string  `json:"job_id"`
	ItemID   string  `json:"item_id"`
	Status   string  `json:"status"`
	Bytes    int64   `json:"bytes"`
	Total    int64   `json:"total"`
	EtaSecs  float64 `json:"eta_secs,omitempty"`
	SpeedBPS float64 `json:"speed_bps,omitempty"`
	Message  string  `json:"message,omitempty"`
}

// Job is one download/install task. Safe for concurrent reads via snapshot copies.
type Job struct {
	ID        string    `json:"id"`
	ItemID    string    `json:"item_id"`
	Kind      string    `json:"kind"`
	Status    JobStatus `json:"status"`
	BytesDone int64     `json:"bytes_done"`
	Total     int64     `json:"total"`
	Checksum  string    `json:"checksum,omitempty"` // "sha256:<hex>" | "unverified-size-only"
	Error     string    `json:"error,omitempty"`
	Path      string    `json:"path,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`

	item   Item
	cancel context.CancelFunc
	done   chan struct{}
	start  time.Time
	hash   string // sha256 hex when verified
	lk     *sync.RWMutex
}

// Snapshot returns a JSON-safe copy.
func (j *Job) Snapshot() Job {
	j.lk.RLock()
	defer j.lk.RUnlock()
	cp := *j
	cp.lk = nil
	cp.item = j.item
	cp.cancel = nil
	cp.done = nil
	cp.start = j.start
	return cp
}

// Manager owns all download jobs for one data dir.
type Manager struct {
	DataDir    string
	Client     *http.Client
	OnProgress func(Progress)
	// OnComplete fires after a job reaches done (path + item). Used by the
	// API to ingest downloaded corpora. Must not block long.
	// Deprecated: prefer OnCompleteErr (error-returning); when both are
	// set, OnCompleteErr wins.
	OnComplete func(jobID, itemID, kind, path string)
	// OnCompleteErr is like OnComplete but may veto completion: returning
	// a non-nil error marks the job failed with that error (used for
	// rootfs/proot installs, where "downloaded" != "installed").
	OnCompleteErr func(jobID, itemID, kind, path string) error

	mu   sync.Mutex
	jobs map[string]*Job
	seq  int
}

// NewManager creates a manager rooted at dataDir.
func NewManager(dataDir string) *Manager {
	return &Manager{
		DataDir: dataDir,
		Client:  &http.Client{Timeout: 0}, // long transfers; ctx cancels
		jobs:    map[string]*Job{},
	}
}

func (m *Manager) emit(p Progress) {
	if m.OnProgress != nil {
		m.OnProgress(p)
	}
}

func (m *Manager) newJob(item Item) (*Job, context.Context) {
	m.mu.Lock()
	m.seq++
	id := fmt.Sprintf("dl-%d-%s", m.seq, item.ID)
	ctx, cancel := context.WithCancel(context.Background())
	j := &Job{
		ID: id, ItemID: item.ID, Kind: item.Kind, Status: StatusQueued,
		Total: item.SizeBytes, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
		item: item, cancel: cancel, done: make(chan struct{}), start: time.Now(),
		lk: &sync.RWMutex{},
	}
	m.jobs[id] = j
	m.mu.Unlock()
	return j, ctx
}

// Jobs lists current jobs (newest last).
func (m *Manager) Jobs() []Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Job, 0, len(m.jobs))
	for _, j := range m.jobs {
		out = append(out, j.Snapshot())
	}
	sort.Slice(out, func(a, b int) bool { return out[a].CreatedAt.Before(out[b].CreatedAt) })
	return out
}

// Job returns one job snapshot.
func (m *Manager) Job(id string) (Job, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[id]
	if !ok {
		return Job{}, false
	}
	return j.Snapshot(), true
}

// Start begins downloading catalog item itemID (idempotent-ish: a second
// call while one is active returns the existing job).
func (m *Manager) Start(itemID string) (Job, error) {
	item := ByID(itemID)
	if item == nil {
		return Job{}, fmt.Errorf("unknown catalog item %q", itemID)
	}
	if item.Kind == "provider_preset" {
		return Job{}, fmt.Errorf("provider presets are not downloadable — use the providers API")
	}
	m.mu.Lock()
	for _, j := range m.jobs {
		st := j.Snapshot().Status
		if j.ItemID == itemID && (st == StatusQueued || st == StatusDownloading || st == StatusVerifying || st == StatusInstalling) {
			m.mu.Unlock()
			return j.Snapshot(), nil
		}
	}
	m.mu.Unlock()
	j, ctx := m.newJob(*item)
	go m.run(ctx, j, *item)
	return j.Snapshot(), nil
}

// StartWithSource starts a catalog item with a user-supplied source URL +
// optional SHA-256 (v4.1 QNN path; also usable for any runtime item).
// The override replaces the item's SourceURL/SHA256 for this job only.
// Runtime items without a queueable catalog URL (e.g. QNN) REQUIRE an
// override — starting them bare fails honestly instead of faking a fetch.
func (m *Manager) StartWithSource(itemID, sourceURL, sha256Hex string) (Job, error) {
	item := ByID(itemID)
	if item == nil {
		return Job{}, fmt.Errorf("unknown catalog item %q", itemID)
	}
	if item.Kind == "provider_preset" {
		return Job{}, fmt.Errorf("provider presets are not downloadable — use the providers API")
	}
	sourceURL = strings.TrimSpace(sourceURL)
	sha256Hex = strings.ToLower(strings.TrimSpace(sha256Hex))
	if sourceURL == "" {
		sourceURL = item.SourceURL
	}
	if sourceURL == "" {
		return Job{}, fmt.Errorf("item %q has no catalog URL — supply source_url (Qualcomm-gated downloads cannot be bundled)", itemID)
	}
	if sha256Hex != "" && !isHex64(sha256Hex) {
		return Job{}, fmt.Errorf("sha256 must be 64 hex characters")
	}
	// De-dupe active jobs for the same item.
	m.mu.Lock()
	for _, j := range m.jobs {
		st := j.Snapshot().Status
		if j.ItemID == itemID && (st == StatusQueued || st == StatusDownloading || st == StatusVerifying || st == StatusInstalling) {
			m.mu.Unlock()
			return j.Snapshot(), nil
		}
	}
	m.mu.Unlock()
	ov := *item
	ov.SourceURL = sourceURL
	if sha256Hex != "" {
		ov.SHA256 = sha256Hex
	}
	j, ctx := m.newJob(ov)
	go m.run(ctx, j, ov)
	return j.Snapshot(), nil
}

func isHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// StartSynthetic downloads url → dest (resumable, .part-staged) outside the
// catalog — used by self-update so the release asset lands where the swap
// logic needs it. Returns the job id; poll Job(id) for completion or use
// WaitJob.
func (m *Manager) StartSynthetic(url, dest string, size int64) (string, error) {
	item := Item{
		ID:   "synthetic-" + fmt.Sprintf("%d", time.Now().UnixNano()),
		Kind: "synthetic", SourceURL: url, SizeBytes: size, Filename: filepath.Base(dest),
	}
	j, ctx := m.newJob(item)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				j.fail(fmt.Errorf("panic during synthetic download: %v", r))
			}
		}()
		j.start = time.Now()
		j.set(StatusDownloading, "")
		final, sum, err := m.fetch(ctx, j, url, dest, "", size)
		if err != nil {
			j.fail(err)
			return
		}
		j.finishOK(final, sum)
	}()
	return j.ID, nil
}

// WaitJob blocks until the job reaches a terminal state or ctx ends.
// Returns the final snapshot.
func (m *Manager) WaitJob(ctx context.Context, id string) (Job, error) {
	for {
		snap, ok := m.Job(id)
		if !ok {
			return Job{}, fmt.Errorf("job %s not found", id)
		}
		switch snap.Status {
		case StatusDone, StatusError, StatusCancelled:
			return snap, nil
		}
		select {
		case <-ctx.Done():
			return snap, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// Cancel stops a job (keeps .part for resume).
func (m *Manager) Cancel(id string) bool {
	m.mu.Lock()
	j, ok := m.jobs[id]
	m.mu.Unlock()
	if !ok || j.cancel == nil {
		return false
	}
	j.cancel()
	return true
}

// Resume restarts a cancelled/errored job from its .part file.
func (m *Manager) Resume(id string) (Job, error) {
	m.mu.Lock()
	j, ok := m.jobs[id]
	m.mu.Unlock()
	if !ok {
		return Job{}, fmt.Errorf("unknown job %q", id)
	}
	snap := j.Snapshot()
	if snap.Status == StatusDownloading || snap.Status == StatusVerifying || snap.Status == StatusInstalling || snap.Status == StatusQueued {
		return snap, nil
	}
	if snap.Status == StatusDone {
		return snap, nil
	}
	// fresh context; same job record
	ctx, cancel := context.WithCancel(context.Background())
	j.lk.Lock()
	j.cancel = cancel
	j.done = make(chan struct{})
	j.Status = StatusQueued
	j.Error = ""
	j.UpdatedAt = time.Now().UTC()
	item := j.item
	j.lk.Unlock()
	go m.run(ctx, j, item)
	return j.Snapshot(), nil
}

func (j *Job) set(status JobStatus, msg string) {
	j.lk.Lock()
	j.Status = status
	if msg != "" {
		j.Error = msg
	}
	j.UpdatedAt = time.Now().UTC()
	j.lk.Unlock()
}

func (j *Job) fail(err error) {
	j.lk.Lock()
	j.Status = StatusError
	j.Error = err.Error()
	j.UpdatedAt = time.Now().UTC()
	j.lk.Unlock()
	if j.done != nil {
		close(j.done)
	}
}

// complete fires the completion hooks for a finished download. The
// error-returning hook (OnCompleteErr) takes precedence and may veto
// completion; the legacy hook cannot fail the job.
func (m *Manager) complete(j *Job, item Item, path string) error {
	if m.OnCompleteErr != nil {
		if err := m.OnCompleteErr(j.ID, item.ID, item.Kind, path); err != nil {
			return fmt.Errorf("install step failed: %w", err)
		}
		return nil
	}
	if m.OnComplete != nil {
		m.OnComplete(j.ID, item.ID, item.Kind, path)
	}
	return nil
}

func (j *Job) finishOK(path, checksum string) {
	j.lk.Lock()
	j.Status = StatusDone
	j.Path = path
	j.Checksum = checksum
	j.Error = ""
	j.UpdatedAt = time.Now().UTC()
	j.lk.Unlock()
	if j.done != nil {
		close(j.done)
	}
}

// ---------- transfer engine ----------

var httpClientForTest *http.Client // nil in prod

func (m *Manager) client() *http.Client {
	if httpClientForTest != nil {
		return httpClientForTest
	}
	if m.Client != nil {
		return m.Client
	}
	return http.DefaultClient
}

// targetPath resolves the final destination for a catalog item.
func (m *Manager) targetPath(item Item) string {
	switch item.Kind {
	case "model":
		return filepath.Join(m.DataDir, "models", item.Filename)
	case "corpus":
		return filepath.Join(m.DataDir, "corpora", item.Filename)
	case "runtime":
		return filepath.Join(m.DataDir, "runtime", "llama-server.download.tar.gz")
	case "rootfs":
		return filepath.Join(m.DataDir, "linux", item.Filename)
	case "prootbin":
		return filepath.Join(m.DataDir, "linux", item.Filename+".download")
	case "pack":
		return filepath.Join(m.DataDir, "linux", "packs", item.Filename+".done")
	case "whisper_model":
		return filepath.Join(m.DataDir, "models", item.Filename)
	case "piper_voice":
		return filepath.Join(m.DataDir, "models", item.Filename)
	case "embedding_model":
		return filepath.Join(m.DataDir, "models", item.Filename)
	case "whisper_runtime":
		return filepath.Join(m.DataDir, "runtime", "whisper-cpp.download.tar.gz")
	case "piper_runtime":
		return filepath.Join(m.DataDir, "runtime", "piper.download.tar.gz")
	default:
		return filepath.Join(m.DataDir, "downloads", item.ID)
	}
}

func (m *Manager) run(ctx context.Context, j *Job, item Item) {
	defer func() {
		if r := recover(); r != nil {
			j.fail(fmt.Errorf("panic during download: %v", r))
		}
	}()
	j.start = time.Now()
	switch item.Kind {
	case "model", "corpus", "whisper_model", "piper_voice", "embedding_model":
		j.set(StatusDownloading, "")
		final, sum, err := m.fetch(ctx, j, item.SourceURL, m.targetPath(item), item.SHA256, item.SizeBytes)
		if err != nil {
			j.fail(err)
			return
		}
		j.finishOK(final, sum)
		if m.OnComplete != nil {
			m.OnComplete(j.ID, item.ID, item.Kind, final)
		}
	case "whisper_runtime":
		j.set(StatusDownloading, "")
		if err := m.installGenericRuntime(ctx, j, "whisper", "whisper-cli"); err != nil {
			j.fail(err)
			return
		}
		j.set(StatusDone, "installed")
		if m.OnComplete != nil {
			m.OnComplete(j.ID, item.ID, item.Kind, filepath.Join(m.DataDir, "runtime", "whisper", "whisper-cli"))
		}
	case "piper_runtime":
		j.set(StatusDownloading, "")
		if err := m.installGenericRuntime(ctx, j, "piper", "piper"); err != nil {
			j.fail(err)
			return
		}
		j.set(StatusDone, "installed")
		if m.OnComplete != nil {
			m.OnComplete(j.ID, item.ID, item.Kind, filepath.Join(m.DataDir, "runtime", "piper", "piper"))
		}
	case "runtime":
		j.set(StatusDownloading, "")
		if item.ID == "runtime-qnn-genie" {
			if err := m.installQNNRuntime(ctx, j, item); err != nil {
				j.fail(err)
				return
			}
			j.set(StatusDone, "installed")
			if m.OnComplete != nil {
				m.OnComplete(j.ID, item.ID, item.Kind, filepath.Join(m.DataDir, "runtime", "qnn"))
			}
			return
		}
		if item.SourceURL != "" {
			// User-supplied override URL for the llama.cpp runtime:
			// same fetch/extract/probe path, explicit source wins.
			if err := m.installRuntime(ctx, j, item.SourceURL, item.SizeBytes); err != nil {
				j.fail(err)
				return
			}
		} else if err := m.installRuntime(ctx, j, "", 0); err != nil {
			j.fail(err)
			return
		}
	case "rootfs":
		j.set(StatusDownloading, "")
		final, sum, err := m.fetch(ctx, j, item.SourceURL, m.targetPath(item), item.SHA256, item.SizeBytes)
		if err != nil {
			j.fail(err)
			return
		}
		// Extraction happens in the completion hook; a failed extract
		// must fail the job, not report "done" over a broken rootfs.
		if err := m.complete(j, item, final); err != nil {
			j.fail(err)
			return
		}
		j.finishOK(final, sum)
	case "prootbin":
		j.set(StatusDownloading, "")
		final, sum, err := m.fetch(ctx, j, item.SourceURL, m.targetPath(item), item.SHA256, item.SizeBytes)
		if err != nil {
			j.fail(err)
			return
		}
		if err := m.complete(j, item, final); err != nil {
			j.fail(err)
			return
		}
		j.finishOK(final, sum)
	case "pack":
		// Packs are applied by the API layer (they need the linuxenv runner);
		// the manager just marks intent via OnComplete.
		j.set(StatusDownloading, "")
		marker := m.targetPath(item)
		if err := os.MkdirAll(filepath.Dir(marker), 0o700); err != nil {
			j.fail(err)
			return
		}
		if err := os.WriteFile(marker, []byte(item.ID), 0o600); err != nil {
			j.fail(err)
			return
		}
		j.finishOK(marker, "pack")
		if m.OnComplete != nil {
			m.OnComplete(j.ID, item.ID, item.Kind, marker)
		}
	default:
		j.fail(fmt.Errorf("unsupported kind %q", item.Kind))
	}
}

// fetch downloads url → dest with Range resume, .part staging, atomic rename
// and SHA-256 verification when expectSHA is non-empty. Returns final path
// and a checksum label ("sha256:<hex>" or "unverified-size-only").
func (m *Manager) fetch(ctx context.Context, j *Job, rawURL, dest, expectSHA string, expectSize int64) (string, string, error) {
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return "", "", err
	}
	part := dest + ".part"
	var offset int64
	if st, err := os.Stat(part); err == nil {
		offset = st.Size()
	}
	j.lk.Lock()
	j.BytesDone = offset
	if expectSize > 0 {
		j.Total = expectSize
	}
	j.lk.Unlock()

	req, err := http.NewRequestWithContext(ctx, "GET", rawURL, nil)
	if err != nil {
		return "", "", err
	}
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	resp, err := m.client().Do(req)
	if err != nil {
		return "", "", fmt.Errorf("GET %s: %w", rawURL, err)
	}
	defer resp.Body.Close()

	resumed := false
	switch resp.StatusCode {
	case http.StatusPartialContent:
		resumed = true
	case http.StatusOK:
		offset = 0 // server ignored Range: restart from scratch
	default:
		return "", "", fmt.Errorf("GET %s: HTTP %d", rawURL, resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Range"); ct != "" {
		// bytes <start>-<end>/<total>
		var s, e, tot int64
		if _, err2 := fmt.Sscanf(ct, "bytes %d-%d/%d", &s, &e, &tot); err2 == nil {
			if s != offset {
				return "", "", fmt.Errorf("resume offset mismatch: server starts at %d, have %d", s, offset)
			}
			if tot > 0 {
				j.lk.Lock()
				j.Total = tot
				j.lk.Unlock()
			}
		}
	} else if resp.ContentLength >= 0 && !resumed {
		j.lk.Lock()
		j.Total = resp.ContentLength
		j.lk.Unlock()
	}

	flags := os.O_CREATE | os.O_WRONLY
	if resumed {
		flags |= os.O_APPEND
	} else {
		flags |= os.O_TRUNC
	}
	f, err := os.OpenFile(part, flags, 0o600)
	if err != nil {
		return "", "", err
	}
	defer f.Close()

	h := sha256.New()
	if resumed && offset > 0 {
		// Seed the hash with the already-downloaded prefix.
		pf, err := os.Open(part)
		if err != nil {
			return "", "", err
		}
		if _, err := io.CopyN(h, pf, offset); err != nil {
			pf.Close()
			return "", "", fmt.Errorf("hash prefix: %w", err)
		}
		pf.Close()
	}

	start := time.Now()
	var written int64
	lastEmit := time.Time{}
	buf := make([]byte, 256*1024)
	for {
		if ctx.Err() != nil {
			_ = f.Sync()
			j.set(StatusCancelled, "")
			// cancelled jobs surface as errors unless explicitly cancelled:
			j.lk.Lock()
			j.Status = StatusCancelled
			j.UpdatedAt = time.Now().UTC()
			j.lk.Unlock()
			if j.done != nil {
				close(j.done)
			}
			return "", "", ctx.Err()
		}
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				return "", "", fmt.Errorf("write part: %w", werr)
			}
			h.Write(buf[:n])
			written += int64(n)
			done := offset + written
			j.lk.Lock()
			j.BytesDone = done
			j.lk.Unlock()
			if time.Since(lastEmit) >= 250*time.Millisecond {
				lastEmit = time.Now()
				m.emitProgress(j, done, start)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return "", "", fmt.Errorf("read body: %w", rerr)
		}
	}
	if err := f.Sync(); err != nil {
		return "", "", err
	}
	if err := f.Close(); err != nil {
		return "", "", err
	}

	// Verify.
	j.set(StatusVerifying, "")
	sumHex := hex.EncodeToString(h.Sum(nil))
	label := "unverified-size-only"
	if expectSHA != "" {
		if !strings.EqualFold(sumHex, expectSHA) {
			_ = os.Remove(part)
			return "", "", fmt.Errorf("sha256 mismatch: got %s, want %s (download discarded)", sumHex, expectSHA)
		}
		label = "sha256:" + sumHex
	} else if expectSize > 0 {
		st, _ := os.Stat(part)
		if st == nil || st.Size() != expectSize {
			return "", "", fmt.Errorf("size mismatch: got %v, want %d bytes", st, expectSize)
		}
	}
	if err := os.Rename(part, dest); err != nil {
		return "", "", fmt.Errorf("rename into place: %w", err)
	}
	j.lk.Lock()
	j.hash = sumHex
	j.lk.Unlock()
	return dest, label, nil
}

func (m *Manager) emitProgress(j *Job, done int64, started time.Time) {
	j.lk.RLock()
	total := j.Total
	j.lk.RUnlock()
	elapsed := time.Since(started).Seconds()
	var speed, eta float64
	if elapsed > 0.2 && done > 0 {
		speed = float64(done) / elapsed
		if total > done && speed > 0 {
			eta = float64(total-done) / speed
		}
	}
	m.emit(Progress{
		JobID: j.ID, ItemID: j.ItemID, Status: string(StatusDownloading),
		Bytes: done, Total: total, EtaSecs: eta, SpeedBPS: speed,
	})
}

// ---------- runtime install ----------

type ghRelease struct {
	TagName string `json:"tag_name"`
	Assets  []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
		Size               int64  `json:"size"`
	} `json:"assets"`
}

// pickRuntimeAsset chooses the llama.cpp release asset for this platform.
func pickRuntimeAsset(assets []ghReleaseAsset, goos, goarch string) *ghReleaseAsset {
	noBad := func(n string) bool {
		l := strings.ToLower(n)
		for _, bad := range []string{"cuda", "vulkan", "win32-x64", "android", "ios", "sycl", "hip", "rocm"} {
			if strings.Contains(l, bad) {
				return false
			}
		}
		return true
	}
	want := func(n string) bool {
		l := strings.ToLower(n)
		switch goos {
		case "linux":
			if goarch == "arm64" {
				return strings.Contains(l, "ubuntu-aarch64") || strings.Contains(l, "linux-aarch64") || strings.Contains(l, "arm64")
			}
			return strings.Contains(l, "ubuntu-x64") || strings.Contains(l, "linux-x64") || strings.Contains(l, "x86_64")
		case "darwin":
			return strings.Contains(l, "macos") || strings.Contains(l, "darwin")
		case "windows":
			return strings.Contains(l, "win32") || strings.Contains(l, "windows")
		}
		return false
	}
	// Prefer tar.gz (universally extractable here), then zip.
	var best *ghReleaseAsset
	for i := range assets {
		a := &assets[i]
		if !noBad(a.Name) || !want(a.Name) {
			continue
		}
		if best == nil {
			best = a
			continue
		}
		if strings.HasSuffix(strings.ToLower(a.Name), ".tar.gz") && !strings.HasSuffix(strings.ToLower(best.Name), ".tar.gz") {
			best = a
		}
	}
	return best
}

type ghReleaseAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Size               int64  `json:"size"`
}

// RuntimeAssetURL resolves the latest llama.cpp release asset for this
// platform (network call; honest error when GitHub is unreachable).
func (m *Manager) RuntimeAssetURL(ctx context.Context) (url string, size int64, err error) {
	req, err := http.NewRequestWithContext(ctx, "GET",
		"https://api.github.com/repos/ggml-org/llama.cpp/releases/latest", nil)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("User-Agent", "cognos")
	resp, err := m.client().Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("github releases: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", 0, fmt.Errorf("github releases: HTTP %d", resp.StatusCode)
	}
	var rel struct {
		Assets []ghReleaseAsset `json:"assets"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return "", 0, err
	}
	asset := pickRuntimeAsset(rel.Assets, gosuntime.GOOS, gosuntime.GOARCH)
	if asset == nil {
		return "", 0, fmt.Errorf("no llama.cpp release asset for %s/%s — install llama-server manually and add a local provider", gosuntime.GOOS, gosuntime.GOARCH)
	}
	return asset.BrowserDownloadURL, asset.Size, nil
}

// installGenericRuntime downloads the latest GitHub release asset for a
// voice runtime (whisper.cpp / piper), extracts <binName> into
// <data>/runtime/<subdir>/, and exec-probes it. Same honesty rules as
// llama.cpp: no asset ⇒ error; probe failure ⇒ error; never fake success.
// repo mapping: name "whisper" → ggml-org/whisper.cpp, "piper" → rhasspy/piper.
func (m *Manager) installGenericRuntime(ctx context.Context, j *Job, name, binName string) error {
	repo := ""
	switch name {
	case "whisper":
		repo = "ggml-org/whisper.cpp"
	case "piper":
		repo = "rhasspy/piper"
	default:
		return fmt.Errorf("unknown generic runtime %q", name)
	}
	req, err := http.NewRequestWithContext(ctx, "GET",
		"https://api.github.com/repos/"+repo+"/releases/latest", nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "cognos")
	resp, err := m.client().Do(req)
	if err != nil {
		return fmt.Errorf("github releases (%s): %w", repo, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("github releases (%s): HTTP %d", repo, resp.StatusCode)
	}
	var rel struct {
		Assets []ghReleaseAsset `json:"assets"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return err
	}
	asset := pickVoiceAsset(rel.Assets, name, gosuntime.GOOS, gosuntime.GOARCH)
	if asset == nil {
		return fmt.Errorf("no %s release asset for %s/%s", name, gosuntime.GOOS, gosuntime.GOARCH)
	}
	destDir := filepath.Join(m.DataDir, "runtime", name)
	archive := filepath.Join(m.DataDir, "runtime", name+".download.tar.gz")
	if _, _, err := m.fetch(ctx, j, asset.BrowserDownloadURL, archive, "", asset.Size); err != nil {
		return err
	}
	installed, err := ExtractNamedBinary(archive, destDir, binName)
	if err != nil {
		return err
	}
	_ = os.Chmod(installed, 0o755)
	// Exec probe: --help must exit (any code) without exec failure.
	pctx, pcancel := context.WithTimeout(ctx, 10*time.Second)
	defer pcancel()
	pc := exec.CommandContext(pctx, installed, "--help")
	var pbuf bytes.Buffer
	pc.Stdout = &pbuf
	pc.Stderr = &pbuf
	_ = pc.Run() // exit code varies; exec failure shows as start error below
	if pbuf.Len() == 0 {
		// Try -h as fallback probe.
		pc2 := exec.CommandContext(pctx, installed, "-h")
		var b2 bytes.Buffer
		pc2.Stdout = &b2
		pc2.Stderr = &b2
		_ = pc2.Run()
		if b2.Len() == 0 {
			return fmt.Errorf("installed %s produced no output on --help/-h (probe failed)", installed)
		}
	}
	j.lk.Lock()
	j.Path = installed
	j.lk.Unlock()
	return nil
}

// pickVoiceAsset selects a release asset for whisper/piper by platform hints.
func pickVoiceAsset(assets []ghReleaseAsset, name, goos, goarch string) *ghReleaseAsset {
	want := []string{}
	switch goos {
	case "linux":
		if goarch == "arm64" {
			want = []string{"ubuntu-arm64", "linux-arm64", "arm64"}
		} else {
			want = []string{"ubuntu-x64", "linux-x64", "x64", "amd64"}
		}
	case "darwin":
		if goarch == "arm64" {
			want = []string{"macos-arm64", "darwin-arm64", "arm64"}
		} else {
			want = []string{"macos-x64", "darwin-x64", "x64"}
		}
	case "windows":
		want = []string{"win64", "windows-x64", "x64"}
	}
	for i := range assets {
		a := &assets[i]
		ln := strings.ToLower(a.Name)
		if !strings.HasSuffix(ln, ".tar.gz") && !strings.HasSuffix(ln, ".zip") && !strings.HasSuffix(ln, ".tgz") {
			continue
		}
		// Prefer binaries matching our name.
		if name == "whisper" && !strings.Contains(ln, "whisper") {
			continue
		}
		if name == "piper" && !strings.Contains(ln, "piper") {
			continue
		}
		for _, w := range want {
			if strings.Contains(ln, w) {
				return a
			}
		}
	}
	return nil
}

// ExtractNamedBinary pulls a named executable out of a .tar.gz into dir
// (traversal-safe, same rules as ExtractLlamaServer). Returns the path.
func ExtractNamedBinary(archive, dir, binName string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	f, err := os.Open(archive)
	if err != nil {
		return "", err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return "", fmt.Errorf("archive is not gzip: %w", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	cleanDir := filepath.Clean(dir)
	binBase := filepath.Base(binName)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		if filepath.Base(hdr.Name) != binBase && filepath.Base(hdr.Name) != binBase+".exe" {
			continue
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		out := filepath.Join(dir, filepath.Base(hdr.Name))
		if !strings.HasPrefix(filepath.Clean(out), cleanDir) {
			return "", fmt.Errorf("unsafe archive entry %q", hdr.Name)
		}
		of, err := os.OpenFile(out, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
		if err != nil {
			return "", err
		}
		if _, err := io.Copy(of, tr); err != nil {
			of.Close()
			return "", fmt.Errorf("extract %s: %w", binBase, err)
		}
		of.Close()
		_ = os.Chmod(out, 0o755)
		return out, nil
	}
	return "", fmt.Errorf("no %s binary inside %s", binBase, archive)
}

// installQNNRuntime (v4.1): fetch the user-supplied QNN/Genie archive,
// extract ALL regular files into <data>/runtime/qnn/ (traversal-safe),
// chmod executables, then exec-probe. Success requires a passing probe;
// probe failure keeps the files but returns an error (never fake-done).
func (m *Manager) installQNNRuntime(ctx context.Context, j *Job, item Item) error {
	if strings.TrimSpace(item.SourceURL) == "" {
		return fmt.Errorf("no source URL for QNN runtime — paste the URL of your Qualcomm SDK build / Genie binary archive")
	}
	destDir := filepath.Join(m.DataDir, "runtime", "qnn")
	archive := filepath.Join(m.DataDir, "runtime", "qnn.download.tar.gz")
	_, checksumLabel, err := m.fetch(ctx, j, item.SourceURL, archive, item.SHA256, item.SizeBytes)
	if err != nil {
		return err
	}
	j.lk.Lock()
	j.Checksum = checksumLabel
	j.lk.Unlock()
	if err := extractArchiveAll(archive, destDir); err != nil {
		return err
	}
	bin, probed := ProbeQNNBinaries(destDir)
	if !probed {
		return fmt.Errorf("QNN archive extracted to %s but no Genie/QNN binary passed the exec probe (looked for genie-t2t-run / genie-app / llama-server) — files kept, status remains present_unprobed", destDir)
	}
	j.lk.Lock()
	j.Path = bin
	j.lk.Unlock()
	_ = os.WriteFile(filepath.Join(destDir, ".cognos-qnn-probed"), []byte(bin), 0o600)
	return nil
}

// ProbeQNNBinaries exec-probes candidate binaries in dir (Genie first).
// Returns (path, true) on the first binary that runs --help/-h/--version
// with output and no exec failure. Exported for hardware detection reuse.
func ProbeQNNBinaries(dir string) (string, bool) {
	for _, name := range []string{"genie-t2t-run", "genie-t2e-run", "genie-app", "llama-server"} {
		p := filepath.Join(dir, name)
		if st, err := os.Stat(p); err != nil || st.IsDir() {
			continue
		}
		_ = os.Chmod(p, 0o755)
		for _, arg := range []string{"--help", "-h", "--version"} {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			out, err := exec.CommandContext(ctx, p, arg).CombinedOutput()
			cancel()
			if err == nil && len(out) > 0 {
				return p, true
			}
			// Some binaries exit non-zero on --help but still print usage:
			// that is a working binary, not an exec failure.
			if len(out) > 0 && !strings.Contains(string(out), "exec format error") && !strings.Contains(string(out), "No such file") {
				if exitErr, ok := err.(*exec.ExitError); ok && exitErr != nil {
					return p, true
				}
			}
		}
	}
	return "", false
}

// extractArchiveAll unpacks a .tar.gz into dir (traversal-safe: entries
// escaping dir are rejected; symlinks/hardlinks skipped, never followed).
func extractArchiveAll(archive, dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("QNN archive is not gzip tgz (got %w) — Genie/QNN builds ship as .tar.gz SDK archives or binaries; a bare binary should be placed directly under runtime/qnn/", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	cleanDir := filepath.Clean(dir)
	count := 0
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		out := filepath.Join(dir, hdr.Name)
		if !strings.HasPrefix(filepath.Clean(out), cleanDir+string(filepath.Separator)) {
			return fmt.Errorf("unsafe archive entry %q escapes install dir", hdr.Name)
		}
		if err := os.MkdirAll(filepath.Dir(out), 0o700); err != nil {
			return err
		}
		of, err := os.OpenFile(out, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o700)
		if err != nil {
			return err
		}
		if _, err := io.Copy(of, tr); err != nil {
			of.Close()
			return fmt.Errorf("extract %s: %w", hdr.Name, err)
		}
		of.Close()
		count++
	}
	if count == 0 {
		return fmt.Errorf("QNN archive contained no regular files")
	}
	return nil
}

// WhisperPath returns the installed whisper-cli path (or "").
func (m *Manager) WhisperPath() string {
	for _, n := range []string{"whisper-cli", "whisper-cli.exe", "main"} {
		p := filepath.Join(m.DataDir, "runtime", "whisper", n)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	// PATH fallback (honest: only when actually found).
	if p, err := exec.LookPath("whisper-cli"); err == nil {
		return p
	}
	return ""
}

// PiperPath returns the installed piper binary path (or "").
func (m *Manager) PiperPath() string {
	for _, n := range []string{"piper", "piper.exe"} {
		p := filepath.Join(m.DataDir, "runtime", "piper", n)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	if p, err := exec.LookPath("piper"); err == nil {
		return p
	}
	return ""
}

// WhisperModelPath returns an installed whisper model (prefers tiny).
func (m *Manager) WhisperModelPath() string {
	for _, n := range []string{"ggml-tiny.en.bin", "ggml-base.en.bin"} {
		p := filepath.Join(m.DataDir, "models", n)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

// PiperVoicePath returns the .onnx voice path (or "").
func (m *Manager) PiperVoicePath() string {
	p := filepath.Join(m.DataDir, "models", "en_US-lessac-medium.onnx")
	if st, err := os.Stat(p); err == nil && !st.IsDir() {
		return p
	}
	return ""
}

// InstallRuntime downloads + extracts llama-server into <data>/runtime and
// exec-probes it. Returns the installed binary path.
func (m *Manager) InstallRuntime(ctx context.Context) (string, error) {
	url, size, err := m.RuntimeAssetURL(ctx)
	if err != nil {
		return "", err
	}
	j, _ := m.newJob(Item{ID: "runtime-llamacpp", Kind: "runtime", SizeBytes: size})
	if err := m.installRuntime(ctx, j, url, size); err != nil {
		return "", err
	}
	if j.Path == "" {
		return "", fmt.Errorf("runtime install finished without a binary")
	}
	return j.Path, nil
}

func (m *Manager) installRuntime(ctx context.Context, j *Job, overrideURL string, overrideSize int64) error {
	urlStr, size := overrideURL, overrideSize
	if urlStr == "" {
		u, s, err := m.RuntimeAssetURL(ctx)
		if err != nil {
			return err
		}
		urlStr, size = u, s
	}
	dest := filepath.Join(m.DataDir, "runtime", "llama-server.download.tar.gz")
	j.set(StatusDownloading, "")
	archive, _, err := m.fetch(ctx, j, urlStr, dest, "", size)
	if err != nil {
		return err
	}
	j.set(StatusInstalling, "extracting llama-server…")
	bin, err := ExtractLlamaServer(archive, filepath.Join(m.DataDir, "runtime"))
	if err != nil {
		return err
	}
	// Exec probe: must actually run on this libc before we claim success.
	if _, err := exec.CommandContext(ctx, bin, "--version").CombinedOutput(); err != nil {
		return fmt.Errorf("llama-server installed but cannot execute here (%v) — archive=%s; try apk/apt llama.cpp or a local provider URL", err, archive)
	}
	j.finishOK(bin, "runtime-exec-probed")
	return nil
}

// ExtractLlamaServer pulls llama-server (or llama-server.exe) out of a
// .tar.gz release archive into dir (transitively, path-traversal safe).
func ExtractLlamaServer(archive, dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	f, err := os.Open(archive)
	if err != nil {
		return "", err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return "", fmt.Errorf("runtime archive is not gzip: %w", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	cleanDir := filepath.Clean(dir)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		name := filepath.Base(hdr.Name)
		if name != "llama-server" && name != "llama-server.exe" {
			continue
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		out := filepath.Join(dir, name)
		if !strings.HasPrefix(filepath.Clean(out), cleanDir) {
			return "", fmt.Errorf("unsafe archive entry %q", hdr.Name)
		}
		of, err := os.OpenFile(out, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
		if err != nil {
			return "", err
		}
		if _, err := io.Copy(of, tr); err != nil {
			of.Close()
			return "", fmt.Errorf("extract %s: %w", name, err)
		}
		of.Close()
		_ = os.Chmod(out, 0o755)
		return out, nil
	}
	return "", fmt.Errorf("no llama-server binary inside %s", archive)
}

// ---------- installed-state scanning ----------

// InstalledModel is a model file present under <data>/models.
type InstalledModel struct {
	ID       string `json:"id"` // catalog id when matched by filename, else "file:<name>"
	Filename string `json:"filename"`
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	Known    bool   `json:"known"`
}

// ModelsDir returns (creating if needed) the models directory.
func (m *Manager) ModelsDir() string {
	d := filepath.Join(m.DataDir, "models")
	_ = os.MkdirAll(d, 0o700)
	return d
}

// CorporaDir returns (creating if needed) the corpora directory.
func (m *Manager) CorporaDir() string {
	d := filepath.Join(m.DataDir, "corpora")
	_ = os.MkdirAll(d, 0o700)
	return d
}

// InstalledModels scans <data>/models for .gguf files (catalog-matched first).
func (m *Manager) InstalledModels() []InstalledModel {
	dir := m.ModelsDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	byFile := map[string]Item{}
	for _, it := range Catalog() {
		if it.Kind == "model" && it.Filename != "" {
			byFile[it.Filename] = it
		}
	}
	var out []InstalledModel
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".gguf") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		im := InstalledModel{Filename: e.Name(), Path: filepath.Join(dir, e.Name()), Size: info.Size(), ID: "file:" + e.Name()}
		if it, ok := byFile[e.Name()]; ok {
			im.ID = it.ID
			im.Known = true
		}
		out = append(out, im)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Filename < out[j].Filename })
	return out
}

// RuntimePath returns the installed managed llama-server binary path (or "").
func (m *Manager) RuntimePath() string {
	for _, n := range []string{"llama-server", "llama-server.exe"} {
		p := filepath.Join(m.DataDir, "runtime", n)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

// DeleteInstalled removes a model file or corpus file by catalog id or filename.
func (m *Manager) DeleteInstalled(id string) error {
	for _, im := range m.InstalledModels() {
		if im.ID == id || im.Filename == id {
			return os.Remove(im.Path)
		}
	}
	if it := ByID(id); it != nil && it.Kind == "corpus" {
		p := filepath.Join(m.CorporaDir(), it.Filename)
		if _, err := os.Stat(p); err == nil {
			return os.Remove(p)
		}
	}
	return fmt.Errorf("not installed: %q", id)
}

// ---------- environment / onboarding ----------

// EnvReport describes where cognos is running and what tools exist.
type EnvReport struct {
	Kind          string            `json:"kind"` // alpine-proot | termux | alpine | desktop:<os>
	OS            string            `json:"os"`
	Arch          string            `json:"arch"`
	Tools         map[string]string `json:"tools"` // name -> path or ""
	HasRuntime    bool              `json:"has_runtime"`
	RuntimePath   string            `json:"runtime_path,omitempty"`
	Models        int               `json:"models_installed"`
	Providers     int               `json:"providers_configured"`
	FreeDiskBytes int64             `json:"free_disk_bytes"`
	DataDir       string            `json:"data_dir"`
}

// DetectEnv classifies the runtime environment from signals available in
// PRoot/Termux/desktop (env vars, /proc, PATH lookups).
func DetectEnv(dataDir string) EnvReport {
	kind := "desktop:" + gosuntime.GOOS
	if _, err := os.Stat("/etc/alpine-release"); err == nil {
		kind = "alpine"
	}
	if isProot() {
		if kind == "alpine" {
			kind = "alpine-proot"
		} else {
			kind = "proot"
		}
	}
	if os.Getenv("TERMUX_VERSION") != "" || strings.Contains(os.Getenv("PREFIX"), "com.termux") {
		kind = "termux"
	}
	if os.Getenv("ANDROID_ROOT") != "" || os.Getenv("ANDROID_DATA") != "" {
		if kind == "desktop:"+gosuntime.GOOS {
			kind = "android"
		}
	}
	tools := map[string]string{}
	for _, t := range []string{"llama-server", "llama-cli", "python3", "apk", "git", "curl", "ollama"} {
		tools[t] = lookPath(t)
	}
	rep := EnvReport{
		Kind: kind, OS: gosuntime.GOOS, Arch: gosuntime.GOARCH,
		Tools: tools, DataDir: dataDir,
	}
	if rp := (&Manager{DataDir: dataDir}).RuntimePath(); rp != "" {
		rep.HasRuntime = true
		rep.RuntimePath = rp
	} else if tools["llama-server"] != "" {
		rep.HasRuntime = true
		rep.RuntimePath = tools["llama-server"]
	}
	rep.Models = len((&Manager{DataDir: dataDir}).InstalledModels())
	if _, free, err := StatFSFree(dataDir); err == nil {
		rep.FreeDiskBytes = free
	}
	return rep
}

func isProot() bool {
	if _, ok := os.LookupEnv("PROOT"); ok {
		return true
	}
	// musl libc is Alpine's signature; combined with /etc/alpine-release it's
	// handled above. proot also drops a marker in some builds.
	if _, err := os.Stat("/proc/sys/kernel/osrelease"); err != nil {
		return false
	}
	b, err := os.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		return false
	}
	return strings.Contains(string(b), "proot") || len(b) == 0
}

func lookPath(name string) string {
	p, err := exec.LookPath(name)
	if err != nil {
		return ""
	}
	return p
}

// MediaType helper kept for API handlers.
func MediaType(format string) string { return format }

// StatFSFree returns (totalBytes, freeBytes) for the filesystem holding path.
func StatFSFree(path string) (int64, int64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0, err
	}
	total := int64(st.Blocks) * int64(st.Bsize)
	free := int64(st.Bavail) * int64(st.Bsize)
	return total, free, nil
}

# EXPANDED_SPEC — Autonomous Cognitive OS (Synthesized from Live PRoot Audit)

> Seed: "Autonomous Cognitive OS & Agent Master Specification.md". This document is the
> mandatory pre-execution expansion: measured environment, committed architecture,
> subsystem designs with schemas/state machines, and a phased roadmap with acceptance
> criteria and benchmarks. Implementation follows these phases in order.

---

## 0. Live Environment Audit (measured 2025 in this exact container — not assumed)

| Probe | Result | Engineering consequence |
|---|---|---|
| CPU | 8 cores (Snapdragon 8 Elite class), `linux/arm64` | Parallel embeddings/search fine; keep goroutine pools ≤ cores. |
| RAM | MemTotal 23,547,972 kB (~23.5 GB visible); MemAvailable ~13.2 GB at idle | Daemon budget 15–35 MB RSS is realistic; never preload models. |
| Disk | 934 GB volume, 714 GB free (`/workspace`) | SQLite WAL + logs + cartridges are cheap; still cap logs. |
| OS | Alpine (musl), proot-as-root, userland visible (`ANDROID_ROOT=/system` etc.) | Binaries link musl-compatible; prefer CGO_ENABLED=1 static-ish build tested here. |
| Go | **go1.24.13 linux/arm64**, CGO_ENABLED=1, GOPROXY reachable (HTTP 200) | Primary language. Module downloads work today. |
| Rust | `rustc`/`cargo` **absent**; `apk` has `cargo` packages | Installable, but first build (rusqlite bundled SQLite + crates) on mobile is slow/fragile. Rejected for v1 (see §1). |
| gcc/cc/g++ | gcc 14.2.0 present | CGO SQLite (`mattn/go-sqlite3`) viable *now*, no install step. |
| SQLite | CLI 3.49.2; Python sqlite3 exposes **FTS5 OK** | FTS5 BM25 path proven in this environment. |
| Node | v22.23.5, npm registry reachable (HTTP 200) | Vite frontend build viable. |
| Thermal | `/sys/class/thermal/thermal_zone*/temp` readable: real zones 43,800–47,600 (millidegrees ⇒ 43.8–47.6 °C); some zones read stub values (0, 49) | Thermal router must plausibility-filter (accept 20,000–120,000 m°C) and ignore stubs. |
| Battery/power | `/sys/class/power_supply/` **empty** under proot | Battery % is `unknown` unless Termux:API bridge exists. Never fabricate. |
| Load/CPU% | `/proc/loadavg`, `/proc/stat` → Permission denied | CPU% via loadavg unavailable; use process self-stats + thermal + meminfo; degrade honestly in UI. |
| Memory info | `/proc/meminfo` readable | RAM telemetry real. |
| PTY | `/dev/ptmx` present; `pty.openpty()` works (`/dev/pts/3`); listing `/dev/pts/` denied | WebSocket PTY is feasible (openpty yes, enumerate no). creack/pty is acceptable. |
| Bind | `127.0.0.1` bind OK; `0.0.0.0` forbidden in this sandbox (errno 13) | **Bind 127.0.0.1 only, always.** Remote access via adb-forward/user choice documented, never default. |
| Network | `/proc/net/dev`, `/sys/class/net` empty-ish; HTTPS egress works (Go proxy, npm) | Outbound fetch/search possible; interface enumeration partial → capability detection. |
| Termux:API | `termux-battery-status` absent | Device bridge: capability-detect `termux-*` binaries; absent ⇒ honest "unavailable" states. |
| Shells | `/bin/sh` (ash), `/bin/bash` present | Runner default `/bin/sh`; bash available for user jobs. |

**Caveat register (honest degradation is a feature, not a bug):** battery %, load-average,
network-interface list, and `/dev/pts` enumeration are hidden by proot on this host. Every
subsystem that touches them must capability-detect and report `unsupported_in_proot` /
`unknown` rather than inventing numbers (anti-slop rule: no fake telemetry).

---

## 1. Language Decision: Go (committed, evidence-based)

**Decision: Go 1.24 + `mattn/go-sqlite3` (CGO, bundled SQLite with FTS5) + `embed.FS` frontend.**

Why, in this environment specifically:
- Go + gcc are **already installed and verified**; `go build` of a CGO SQLite binary takes
  seconds-to-a-minute on 8 mobile cores. Rust would require `apk add cargo/rustc` plus a
  long cold compile of `rusqlite/bundled` (compiles SQLite C amalgamation + full dep tree)
  inside a thermally-throttled phone container — the slowest possible loop for iteration.
- Go's stdlib covers the hard parts without frameworks: `net/http`, SSE streaming,
  WebSocket hand-rolled minimal (or `gorilla/websocket` — pure Go, no CGO), `os/exec`,
  `embed.FS` single-binary UI, goroutine workers for consolidation/scheduler.
- Single static-ish binary + embedded PWA = one `cp` to deploy on the ROG Phone 9 Pro.

Reversal triggers (documented, not vibes): if CGO SQLite proves unstable under proot
(memory fault, FTS5 missing), fall back to `modernc.org/sqlite` (pure Go, slower build,
~50 MB binaries) behind the same internal `store` interface. Rust remains a v2 option for
the embedding kernel only if profiling demands it.

**Frontend: Vite + Vanilla TypeScript** (spec allows Preact *or* vanilla TS). Vanilla keeps
the bundle tiny (no framework runtime), suits a hyper-responsive thumb-first PWA, and pairs
with a hand-rolled canvas graph + `@xterm/xterm` for the real PTY. Tailwind is replaced by
 disciplined CSS custom properties (one OLED palette, no utility-class soup in markup).

---

## 2. System Architecture

```
┌──────────────────────────── cognos (single Go binary) ────────────────────────────┐
│  HTTP API (/api/v1) + SSE chat streaming + WebSocket (PTY, telemetry, agent)      │
│  embed.FS ── Vite PWA (Console / Memory+Graph / Linux+Device / Vault+Settings)    │
├──────────────┬───────────────┬───────────────┬───────────────┬──────────────────┤
│ Memory Vault │ Consolidator  │ Router+Packer │ Agent Engine  │ Control Plane    │
│ SQLite WAL   │ async worker  │ providers     │ plan→act→     │ PTY · processes  │
│ FTS5+vector  │ heuristic+LLM │ thermal policy│ observe→verify│ device bridge    │
│ RRF fusion   │ JSON extract  │ token budgets │ tool registry │ scheduler/cron   │
│ temporal KG  │               │ context_trace │ step limits   │ ingestion        │
│ cartridges   │ Redactor      │               │               │                  │
└──────────────┴───────────────┴───────────────┴───────────────┴──────────────────┘
        local inference endpoints (llama.cpp/MNN…)        cloud OpenAI-compatible APIs
```

- **Concurrency model:** one writer goroutine owns SQLite writes via a bounded queue
  (WAL still allows concurrent readers); consolidation, decay, scheduler ticks, process
  supervision are independent workers with context cancellation. Chat streaming never
  blocks on consolidation (spec §3.2 hard requirement).
- **Data dir:** `$COGNOS_HOME` (default `./data`): `cognos.db`, `logs/`, `cartridges/`,
  `uploads/`, `token` (0600). All paths overridable by flags/env.
- **Security posture:** bind `127.0.0.1` only; optional `COGNOS_TOKEN` gates `/api/*`
  (static UI always served; token prompted once, kept in localStorage). Provider keys
  stored in SQLite, displayed masked (`sk-…4f2a`), **never** injected into child-process
  environments, **never** logged, redacted from outbound cloud payloads by the sanitizer.
- **Failure philosophy:** every external call has timeout + fallback; every degradation is
  surfaced in `context_trace`/UI badges — silent swallows are audit failures (§8).

---

## 3. Memory Vault (SQLite, WAL)

Pragmas on every connection: `journal_mode=WAL, synchronous=NORMAL, foreign_keys=ON,
temp_store=MEMORY, cache_size=-65536 (64 MB), busy_timeout=5000`, and `mmap_size=268435456`
applied best-effort (proot may ignore; failure is logged once, not fatal).

### 3.1 Schema (v1, migrations numbered)

- `sessions(id PK, title, provider_mode, created_at, updated_at)`
- `episodes(id PK, session_id FK, role, content, provider, model, latency_ms,
  tokens_in, tokens_out, tool_calls_json, context_trace_json, tags_json, created_at)`
- `rolling_summaries(session_id PK FK, summary_text, up_to_episode_id, token_est, updated_at)`
- `documents(id PK, title, source_type[file|paste|url|code], source_uri, content_hash UNIQUE,
  meta_json, created_at)`
- `chunks(id PK, document_id FK NULL, episode_id FK NULL, chunk_index, text, token_est,
  embedding BLOB(float32 LE) NULL, embedding_dim, created_at)`
- `chunks_fts` — FTS5 **external-content** table over `chunks(id,text)` with sync triggers
  (insert/update/delete), BM25 via `ORDER BY bm25(chunks_fts)`.
- `entities(id PK, kind[person|project|tool|place|concept|value], name, norm_name,
  UNIQUE(kind, norm_name), salience REAL, pinned INT, access_count, first_seen_at, last_seen_at)`
- `relations(id PK, subject_id FK, predicate, object_entity_id FK NULL, object_text NULL,
  confidence, valid_from, invalidated_at NULL, salience, pinned, access_count,
  provenance_episode_id FK, created_at, updated_at)` — **active** ⇔ `invalidated_at IS NULL`.
- `memory_events(id PK, relation_id FK NULL, entity_id FK NULL, event_type, detail_json, created_at)`
  types: `created | reinforced | contradicted | invalidated | pinned | unpinned | decayed | deduplicated`.
- `providers(id PK, name, kind[local|cloud], base_url, api_key, models_json, roles_json,
  enabled, priority, context_tokens, created_at)`
- `jobs(id PK, name, schedule_kind[interval|cron], schedule_expr, action, enabled,
  last_run_at, next_run_at, last_status, last_error)`
- `processes(id PK, name, pid, command, args_json, status, started_at, exited_at, exit_code,
  log_path, restart_policy, restart_count)`
- `cartridges(id PK, path, title, enabled, chunk_count, mounted_at)`
- `settings(key PK, value_json)` — budgets, redaction rules, thermal thresholds, agent limits.
- `consolidation_cursor(session_id PK, last_episode_id, updated_at)` — durable async progress.

### 3.2 Hybrid retrieval — BM25 ⊕ dense, fused with RRF

1. **Lexical:** FTS5 query (terms AND-ed/OR-ed with BM25 ranking); top 50.
2. **Dense:** cosine over `embedding` BLOBs. Embedding source priority: provider
   `/v1/embeddings` (role `embedding`) → deterministic offline fallback (below). Top 50.
3. **Fusion:** Reciprocal Rank Fusion, `score(d)=Σᵢ 1/(60+rankᵢ(d))`, dedupe by chunk id,
   re-rank; expose per-list ranks in `context_trace` (auditable, not magic).
4. **Graph boost:** chunks whose provenance episode links to high-salience active relations
   get a documented multiplicative bump (≤1.15×) — recorded in trace when applied.

**Offline fallback embedding (works out-of-the-box, zero config):** dim=384 deterministic
hashed TF: lowercase word unigrams+bigrams → FNV-1a hash → bucket, weight `1+ln(tf)`,
L2-normalized, stored float32. Honest trade-off: lexical-semantic overlap, not true
semantics — UI labels chunks embedded this way; re-embedding pass upgrades them when a real
embedding provider appears (background job, idempotent by `embedding_dim`+model tag).

### 3.3 Temporal graph: contradiction, invalidation, salience

- **Single-valued predicates registry** (settings-driven; defaults: `listens_on_port`,
  `version_is`, `located_at`, `uses_model`, `endpoint_is`, `prefers`, `runs_on`):
  inserting `(s,p,o₂)` while active `(s,p,o₁)`, o₁≠o₂ ⇒ old edge gets `invalidated_at=now`,
  events `invalidated`+`contradicted` logged with provenance; new edge active. History is
  never deleted — the graph remembers what it used to believe.
- Multi-valued predicates (e.g. `uses_tool`, `knows`) coexist; exact duplicates reinforce
  (`access_count++`, confidence nudges up, `reinforced` event) instead of duplicating rows.
- **Salience decay:** effective salience read-time computed:
  `s_eff = s · exp(−λ·Δdays_since_last_access)`, λ default 0.02/day (settings-tunable);
  `pinned=1` exempts. Retrieval/use calls `touch()` (access_count++, last_seen=now).
  A nightly `decay_pass` job materializes decayed scores and emits `decayed` events only
  when s_eff crosses <10% of stored — no event spam.

### 3.4 Knowledge cartridges (`.cartridge.db`)

Read-only SQLite packs with a minimal contract (`chunks`, `chunks_fts` FTS5 external over
chunks, optional `meta(key,value)`). Opened `mode=ro` on separate connections (never
ATTACHed into the personal DB — personal memory stays unpolluted). Search merges cartridge
hits through the same RRF (k offset documented in trace). Mount/unmount toggles per session
or globally; missing/corrupt file ⇒ cartridge marked `error` with reason, daemon unaffected.

---

## 4. Consolidation & Privacy Sanitizer

### 4.1 Async consolidator (off the streaming path)

Durable queue = `consolidation_cursor` + worker loop (also exposed as scheduler action).
On each pass: take episodes after cursor → extraction → graph/chunk writes → advance cursor
→ update `rolling_summaries` (LLM summary when available; else extractive: last open tasks +
pinned facts + first/last user intents — labeled `extractive` in DB/UI, never fake-prose).

Extraction output contract (validated JSON, schema-checked, one repair retry):
```json
{"facts":[{"subject":"…","predicate":"…","object":"…","kind":"value","confidence":0.0}],
 "decisions":["…"], "preferences":["…"], "open_tasks":["…"], "entities":["…"]}
```
- **LLM path:** provider role `consolidator`; strict JSON prompt; failure ⇒ heuristic.
- **Heuristic fallback (offline, deterministic):** pattern rules for preferences/decisions/
  tasks ("prefer…", "decided to…", "going with…", "remember to…", "todo:", port/version/
  path statements `X is on port N`, `X version Y`), plus capitalized-phrase entity spotting.
  Every heuristic fact carries `confidence ≤0.6` and `provenance=heuristic` — inspectable.
- Idempotent: findings hashed over (episode_range, extractor_version); re-runs dedupe.

### 4.2 Privacy redactor

Ordered rule list in settings (regex → mask), applied to **outbound cloud payloads only**;
local store keeps full fidelity. Defaults: OpenAI-style keys `sk-…`, GitHub tokens
`ghp_/gho_…`, `Bearer …`, AWS `AKIA…`, PEM private-key blocks, long hex/base64 secrets
(entropy-gated to avoid mangling hashes of code), mobile-private paths under
`/data/data/<pkg>/…` and `/storage/emulated/0/…` (basename preserved). Mask = `sk-…9f3c`
(first4…last4) for keys; full `▓▓▓` for key blocks. Rule hits counted in `context_trace`
(counts only — never the secret itself).

---

## 5. Inference Router, Thermal Policy & Context Packer

### 5.1 Providers & modes

OpenAI-compatible client (chat completions + SSE streaming, embeddings). Roles per provider:
`chat | consolidation | embedding | heavy`. Modes: `local_only | cloud_only | auto_hybrid`
(+ per-role overrides in settings). Attempt order = priority asc; **fallback triggers:**
connect error/timeout before first token, HTTP 429/5xx, empty stream ⇒ next provider;
mid-stream failure ⇒ stream closes with structured error event (no silent restart — user
sees it in Context X-Ray). Local endpoint default probe: `http://127.0.0.1:8080/v1`
(llama.cpp) — presence detected by `/models`, never assumed.

### 5.2 Thermal/battery policy (from real sensors, §0 filters)

Read max plausible zone temp each tick (5 s). Policy table (settings-tunable):

| Condition | Action |
|---|---|
| ≤55 °C | normal |
| 55–70 °C | prefer local (avoid radio+cloud latency heat is *not* claimed; rationale: keep cloud quota, log reason) — actually: cap context budget −25%, log `thermal_warn` |
| >70 °C | budget −50%, disable `heavy` role locally, prefer smallest local model / cloud if configured |
| >85 °C | pause agent heavy jobs (scheduler notes), chat falls to lightest configured provider |
| Battery ≤15% & known | budget −25%, warn badge (only when bridge knows battery; else policy inert) |

Every downshift writes a `context_trace.routing_note` — the user always sees *why*.

### 5.3 Context packer (strict budgets, auditable)

Token estimate: `ceil(chars/4)` per section (documented heuristic; provider `usage` wins
when returned). Allocation of budget B: system persona 12% · device/runtime context 5% ·
active graph triples 20% · RAG chunks 30% · rolling summary 10% · recent turns = remainder
(min 15% guaranteed; turns dropped oldest-first **and listed** in trace). Assembly order:
`[System] + [Device] + [Graph triples] + [RAG] + [Summary] + [Recent turns]`.
`context_trace` per response: mode, provider, model, latency, tok/s (when measurable),
sections with token counts, dropped items, retrieved triples/chunks w/ ranks, tools used,
routing notes, redaction counts. Fully visible in UI Context X-Ray.

### 5.4 Offline heuristic mode (honest, no fake intelligence)

With **zero providers configured**, chat still works as a real local tool:
memory/graph search answers ("what do you know about X" → real triples/chunks),
device/process/shell actions via tool calls parsed from plain commands, and an explicit
banner: *"No inference provider configured — heuristic mode. Add a local llama.cpp or cloud
endpoint in Vault & Settings."* It never impersonates an LLM.

---

## 6. Agent Engine & Tools

State machine per run: `planning → tool_call → observing → verifying → (done | failed | cancelled)`.
Defaults: max_steps=12, per-tool timeout 30 s (shell 120 s), total run budget 10 min,
cancellation via context + UI stop button; every transition streams over WebSocket.
Self-verification loop: write script → run → inspect stdout/stderr/exit → fix once with
error fed back (bounded by steps). Tool-call parsing tolerates strict-JSON models and
cloud tool-calling; imperfect outputs get JSON extraction (brace-balanced) + ≤1 repair
retry, failures surfaced verbatim in the run log.

**Tool registry v1:** `shell_exec(cmd, cwd?, timeout?)`, `python_exec(code)`,
`http_fetch(url)` (SSRF guard: private/link-local/metadata IPs blocked unless the URL host
is a configured local provider), `web_search(query)` (honest error if no search provider
configured — no fake results), `memory_search(q)`, `graph_list(s,p?)`,
`graph_upsert(...)`, `task_note(text)`, `device_info()`, `process_list()`,
`ingest_text(title,text)` / `ingest_url(url)`.

**Scheduler:** in-process; interval (`every 15m`) + 5-field cron parser (implement minimal,
no external cron lib). Actions: `consolidate`, `decay_pass`, `health_digest`, `shell:<cmd>`
(explicit user jobs only), `reembed_pass`. Jobs persist last/next run + status; missed runs
during downtime collapse to one catch-up (documented), never a thundering herd.

---

## 7. Control Plane & Device Bridge

- **PTY terminal:** `creack/pty` + per-session WebSocket (`/ws/pty/:id`): binary/text input
  frames, JSON resize frames, raw output streaming. Default shell `/bin/sh`. Sessions are
  named, closable, auto-reaped on socket close. (openpty verified working in proot, §0.)
- **Process supervisor:** spawn detached (Setsid), stdout/stderr → `logs/<name>.log`
  (rotate at 10 MB), status poller (pid liveness via signal 0 — PID-namespace-safe: it only
  supervises children it spawned), restart policies `never | on-failure:N`. UI: start/stop/
  restart/log-tail. Used for local LLM servers, tunnels, workers.
- **Device bridge interface** `DeviceBridge` with capability detection at boot:
  - `Telemetry()`: thermal zones (filtered), `/proc/meminfo`, storage via `statfs`,
    uptime from `/proc/uptime` (if readable), battery **only** via `termux-battery-status`
    when present, network = interface *names* when readable else `unknown`.
  - `Actions`: `notify`, `clipboard_read/write`, `open_url` — implemented via `termux-*`
    binaries when present; absent ⇒ structured `capability_unavailable` errors the UI
    renders as disabled buttons with tooltips. ADB-over-localhost: detected by probing
    `127.0.0.1:5037` version string; if a real adb server answers, shell commands route
    through it (capability-flagged), never assumed.
- **Sandboxes runner:** `shell_exec` runs `/bin/sh -c` with timeout-kill, cwd jail =
  project/data dirs (configurable allowlist), output cap 64 KB (tail-preserved marker when
  truncated, counted in trace), env scrubbed of provider keys/tokens. Python runner prefers
  `python3` file-mode (temp .py in data dir) over `-c` for traceability.

### Ingestion pipeline

Sources: file upload (multipart, ≤25 MB), paste text, URL→content (fetch + readability
extraction: strip script/style/nav/header/footer, keep block text — implemented locally,
no service), code/MD/JSON/CSV treated as text with structure-aware chunking (MD by headings,
code by blank-line/brace heuristics, JSON pretty-printed then windowed; all fall back to
token-window 800 tok / overlap 120). Dedupe by SHA-256 `content_hash`. Chunk → embed
(provider or fallback) → FTS + vector + provenance link to `documents`. Ingest is a job —
UI streams progress; failures show per-source errors.

---

## 8. API & Frontend Contract

REST `/api/v1`: `health, sessions CRUD, chat/stream (SSE), episodes, search?q=,
graph/{entities,relations} CRUD+pin/invalidate, memories/cartridges, providers CRUD,
ingest (file|paste|url), processes, jobs, device/telemetry, device/actions, settings,
pty sessions, agent/runs (+cancel), stats`. WebSockets: `/ws/pty/:id`, `/ws/events`
(telemetry ticks, agent transitions, job runs). Errors: JSON `{error:{code,message}}`,
proper HTTP codes; no handler returns placeholder/mock data — absence is an explicit
empty/error state.

**UI (mobile-first, OLED true-black `#000000`, thumb-zone bottom nav, 120 Hz-friendly
transform/opacity-only animations):** four decks —
1. **Console:** streaming chat, inline tool cards, per-turn **Context X-Ray** (expandable:
   routing decision, packer sections, triples, RAG hits w/ ranks, timing, redactions),
   mode/budget selector, stop button, provider status dot.
2. **Memory & Graph:** searchable facts/episodes, pin/invalidate/edit/delete, provenance
   jump-to-episode, canvas force-graph (custom, no lib; drag/pinch, tap node ⇒ facts),
   cartridge mount toggles.
3. **Linux & Device:** telemetry strip (thermal/mem/storage — unknowns shown as `—`),
   embedded xterm PTY, process/supervisor controls, quick actions.
4. **Vault & Settings:** ingestion (drag/file/paste/URL), providers+keys (masked), routing/
   thermal/budget policies, diagnostics (DB size, chunk counts, binary version, audit log).

Design language: near-black surfaces `#0a0a0a/#141414`, off-white `#ece9e2` text, single
signal-amber accent `#ffb000`, green/red status only; `ui-monospace` for data; no gradients,
no KPI-card slop — density comes from real telemetry, not decoration.

---

## 9. Phased Roadmap (acceptance criteria + benchmarks per phase)

- **P0 — Audit & spec (this document).** Accept: §0 measured facts; Go decision justified.
- **P1 — Skeleton:** module, config, store+migrations, `/health`, embedded empty UI shell,
  token gate. Accept: `go build` clean; boots <1 s; health 200; embedded assets served.
  Bench: cold-start time; idle RSS (target 15–35 MB).
- **P2 — Memory vault:** episodes/summaries, chunks+FTS5+fallback embeddings+RRF, temporal
  graph w/ contradiction+salience, cartridges. Accept: unit tests green (schema, FTS,
  RRF fusion order, invalidation on single-valued conflict, decay math, cartridge RO merge).
  Bench: search p95 over seeded 10k chunks <50 ms local (record actual).
- **P3 — Consolidation & privacy:** cursor worker, LLM-JSON + heuristic extractors,
  rolling summaries, redactor, packer w/ budgets+trace. Accept: tests — hashed-fact
  invalidation end-to-end (chat turn ⇒ fact ⇒ contradiction ⇒ invalidated), redaction
  corpus, packer never exceeds budget, dropped items listed.
- **P4 — Router & chat:** providers CRUD, modes/roles, SSE streaming, fallback chain,
  thermal policy, offline heuristic mode. Accept: integration test with local stub
  OpenAI-compat servers proving priority order + pre-token fallback + mid-stream error
  surfacing; packer trace correctness.
- **P5 — Agent & scheduler:** loop state machine, tool registry, repair parsing, cancel;
  cron/interval jobs. Accept: scripted stub-model run writes+executes+fixes a script in
  Alpine; step-limit + cancel tests; cron next-run correctness tests.
- **P6 — Control plane:** PTY WS, supervisor, device bridge capabilities, ingestion.
  Accept: PTY echo round-trip test; supervisor start/stop/log test; ingest dedupe +
  chunking tests; device telemetry shows real thermal/mem, battery `unknown` honestly.
- **P7 — UI decks:** Console+X-Ray, Memory/Graph canvas, Linux/Device + xterm, Vault/
  Settings. Accept: all routes 200, zero console errors in preview, mobile viewport
  (390×844) thumb targets ≥44 px, streaming feels instant (first token <300 ms local stub).
- **P8 — Hardening & delivery:** `go test ./...` full suite, benchmarks file, self-audit
  (§10), README runbook (build/run on ROG Phone 9 Pro + proot caveats), final binary build.

## 10. Self-Audit Checklist (blocking before "done")

- [ ] No `TODO`/mock/placeholder responses in any handler (grep-verified).
- [ ] No silent error swallows: every `err` returned, logged with context, or counted in trace.
- [ ] No secrets in logs/UI (keys masked; redactor corpus passes); token file mode 0600.
- [ ] Bind is `127.0.0.1` only; child envs scrubbed; http_fetch SSRF guard tested.
- [ ] Unknown telemetry renders as unknown (battery/load), never invented numbers.
- [ ] Tests: store/FTS/RRF, graph contradiction, packer budgets, redactor, router fallback,
      agent loop, PTY/supervisor/ingest — all green; benchmarks recorded in README.
- [ ] Binary boots from clean data dir; upgrade path = additive migrations only.

## 11. Risks & Open Questions

- proot hides `power_supply`/loadavg on this host — battery policy inert until a bridge
  (Termux:API/ADB) appears; designed-for, not blocking.
- `mattn/go-sqlite3` CGO build time on throttled CPU: first build may take minutes; cache
  `GOCACHE` persists in workspace. Pure-Go fallback interface kept (§1).
- Local models (llama.cpp Vulkan) are *endpoints*, out of binary scope; router+supervisor
  make them first-class, and probing is honest when absent.
- BM25+hash-embedding quality ceiling is real; RRF trace makes ranking inspectable, and
  provider embeddings upgrade quality without schema change.

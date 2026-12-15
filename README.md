# cognos v4.2 — Autonomous Cognitive OS & Agent

**One download. Everything else happens inside the app.**

cognos is a single static binary (~9 MB, musl-static) that runs a cognitive
OS inside your phone's Linux environment: persistent SQLite memory vault
(FTS5 BM25 + IVF-ANN dense vectors fused with RRF), **cross-chat conversation
memory** (every turn indexed word-for-word, retrievable in later chats),
temporal knowledge graph with **hybrid graph embeddings + 1-hop expansion**,
**agent-ecosystem interop** (OpenAI-compatible `/v1/*`, A2A-lite,
`cognos mcp-serve`, SKILL.md import/export), a **real Android integration**
(foreground service hosting the calendar/contacts bridge in the background,
wrapper-pushed screen/charging/battery signals that make Eco Sentinel
truthful, and an optional NotificationListener capturing real device
notifications into memory), **Eco Sentinel**
(three-state brain: active / quiet-sentinel / catch-up — background strips
heavy work, hot tools keep working, cold tools queue for plug-in),
**persistent time awareness** (the `[Clock]` block + `[— 2 days later —]`
gap markers, so “what are you doing at 1 am?” is literal), **one-sentence
tasks** (“remind me tomorrow at 9…”, “when I plug in, back up”), and a
normal-messenger **Chat** deck as the default view,
async consolidation with a serialized writer queue, privacy redaction +
sensitivity flags, a multi-provider inference router with health/circuit
breaker/cost/key-pool intelligence, a bounded autonomous agent that can
**forge its own permanent tools and skills**, MCP client + servers, a real
**local Linux rootfs** (Alpine PRoot-style, `linux_exec`), voice (whisper
STT + piper TTS), automations with notifications, an in-app self-updater,
watched folders, RSS ingestion, attachments with OCR/vision support,
LAN pairing for second devices, and an installable PWA. See
`EXPANDED_SPEC.md` for the architecture audit.

## Get it (the whole setup)

```sh
tar xzf cognos-3.5.0-linux-arm64.tar.gz && cd cognos-3.5.0-linux-arm64
./install.sh            # puts `cognos` on PATH, creates ~/.cognos
cognos                  # prints the API token; open http://127.0.0.1:8080/
```

No Termux package wrangling, no manual model downloads, no config files.
On first launch the app detects your environment (Alpine PRoot / Termux /
desktop) and the **Store** deck offers one tap: **Install everything** —
that fetches the llama.cpp runtime and a phone-sized model (Qwen2.5-1.5B
Q4, ~1 GB) with resumable, SHA-256-honest downloads, then loads it.
Prefer the CLI? `cognos doctor` reports the environment; `cognos setup
[--model ID]` installs non-interactively. `COGNOS_LAN=1 cognos -addr
0.0.0.0:8080` serves a second device (pairing code → device token).

Until a provider exists, chat runs in clearly-labelled **heuristic mode**
(real answers from your memory/graph/device — never an impersonated LLM).

## Inside the app

- **Chat** (default): normal messenger — bubbles, timestamps, typing
  indicator, eco chip, ＋ Task (one sentence), 📎/🎙 composer, history +
  “New chat”. The model sees the clock every turn (persistent time).
- **Console · pro:** streamed chat with retrieval traces (X-ray), attachments
  (📎, images ride as vision parts, OCR/transcript extracted), regenerate
  (parent-linked branches), voice in/out, agent runs with optional
  **plan approval** gate, parallel tool batches, token/time budgets.
- **Memory:** force-graph, facts with provenance/pin/invalidate, search,
  cartridges (mount + **build your own from memory**), watched folders
  (hash-deduped auto-ingest), RSS/Atom feeds.
- **Linux:** real rootfs status (boot/exec/shell/PTY sharing the same
  supervisor), capability packs (media/tools), per-deck probe honestly
  reporting what PRoot hides.
- **Vault:** ingestion, providers (health/cost/key pools/breaker state),
  routing/thermal budgets, redaction preview, per-episode sensitivity,
  plain + **encrypted (AES-256-GCM + PBKDF2) backup**, self-update,
  energy policy (battery floor / thermal cap / quiet hours defer heavy
  scheduled work), LAN pairing management.
- **Automations:** rules on events/schedules → payloads (agent goals,
  shell, ingest, notify incl. Web Push, `watch_sweep`), notification
  inbox, morning briefing + health digest jobs.
- **Store:** local AI runtimes/models (incl. embedding models), voice,
  whisper/piper, corpora, rootfs + packs — all resumable downloads with
  honest verification labels.

## Agent autonomy (bounded, observable, replayable)

- Tools incl. `linux_exec`, `shell_exec`, `forge_tool` (agent-written
  permanent tools), MCP servers (stdio + HTTP), custom tool scan at boot.
- Runs persist (steps survive restart; stale runs recovered honestly),
  replay re-executes recorded steps without an LLM, successes auto-save
  as reusable skills with run/success counters.
- `require_approve` parks a run after its `__plan__` until you approve;
  automations/skills pre-approve. Token budgets fail runs with reason.

## Provider intelligence

Per-provider health ledger (latency EWMA, success rate, consecutive
failures → circuit breaker with half-open probes), estimated cost from
token usage (local = $0; labelled estimate), API-key pools with
round-robin + 401/403 rotation, health-aware ordering that never lets a
dead provider head the queue.

## Retrieval honesty (measured)

IVF-ANN over the vault vectors: adaptive probing calibrated by test —
recall@20 **0.987** on synthetic clustered vectors (gate ≥0.98), ~**10×
faster** than brute force at 10k×384-dim (2.1 ms vs 21.5 ms). Vaults under
20k vectors use exact scan (milliseconds, zero recall loss). Embedding
tags (`hash384-v1` fallback ⇒ e.g. `nomic-embed-text`) drive model-swap
re-embed (`POST /api/v1/embeddings/reembed`).

## Build & release (from `/workspace`)

```sh
npm --prefix web run build                      # → web/dist (embedded)
go build -buildvcs=false -tags sqlite_fts5 -trimpath -ldflags '-s -w' -o cognos-bin .
./build-release.sh                              # static binary → dist/cognos-<v>-<os>-<arch>.tar.gz (+checksums.txt)
go test -tags sqlite_fts5 -count=1 ./...
node tmp/ui_smoke.mjs                           # 98/98
python3 tmp/final_probe.py                      # 124/124 live clean-boot checks
```

CI (`.github/workflows/release.yml`) runs tests + frontend on every tag,
cross-builds linux/arm64 + linux/amd64 with `checksums.txt`, builds the
Android APK with the committed Gradle wrapper (job `apk` **fails the
release if the wrapper is missing**; the APK is attached to the GitHub
Release and included in `checksums.txt`; debug-signed until a keystore
secret is configured), and publishes a release matching the in-app
updater's asset naming. Vault → Setup & readiness reports truthful
per-subsystem state (`ok`/`degraded`/`unknown`/`not_configured`) and a
redacted diagnostics snapshot (counts and statuses only) can be copied
or downloaded for bug reports.

## Conversation memory & interop (v3.1)

- **Every conversation, remembered verbatim.** Consolidation chunks each
  user/assistant turn (≈400 tok, sentence-aware) into the vault (FTS5 + ANN).
  A later chat's context pack surfaces other-session turns as
  `[Cross-chat memory]` with provenance (`session #N, <when>`) — facts the
  extractor missed are still recallable. `POST /api/v1/memory/backfill`
  indexes history; it also runs automatically on boot (resumable, idempotent).
  Sensitivity-flagged episodes stay local-only (excluded from cloud packs).
- **Graph embeddings.** Entities and relations carry vectors (from
  `name + kind + top relations` / `subject predicate object`); graph
  retrieval is now hybrid keyword+dense with 1-hop neighbor expansion
  (name-keyed across kind-scoped rows), hop-1 facts labelled in the trace.
- **OpenAI-compatible surface** (bearer/device-token auth):
  `GET /v1/models`, `POST /v1/chat/completions` (SSE streaming, memory-packed),
  `POST /v1/embeddings`. Any agent tool can point at cognos.
- **A2A-lite:** `/.well-known/agent.json` + `POST /a2a` (`tasks/send`,
  `tasks/get`); the card honestly declares `streaming:false`.
- **MCP server mode:** `cognos mcp-serve -data <dir>` exposes
  `cognos_memory_search`, `cognos_facts`, `cognos_device_info`,
  `cognos_run_goal` over stdio (complementing the MCP client + `mcp-ref`).
- **Skills interop:** export/import `SKILL.md` (frontmatter + lossless
  steps-json block) at `/api/v1/skills/export/<name>` and `/api/v1/skills/import`.
- **Device bridge (Android wrapper):** calendar list/create + contacts
  search tools, "Share to cognos" target → `POST /api/v1/share/ingest`,
  `notification_history` recall tool; bridge absence is reported honestly.

## Eco Sentinel, persistent time & natural chat (v3.2)

- **Eco Sentinel — the brain sleeps, a tiny watch layer stays awake.**
  Three states (`GET/POST /api/v1/eco`, mode `auto|always_on|quiet`):
  *active* (you're here / charging), *sentinel* (quiet: only cheap
  listeners run), *catching_up* (flush on returning). Auto rules use
  honest inputs only: charging ⇒ active; battery <20% ⇒ sentinel; idle
  ≥15 min discharging ⇒ sentinel (idle = newest episode in DB, survives
  restart); thermal cap + quiet hours from the energy policy still apply.
  In sentinel: cold tools denied with an honest "queued for catch-up"
  error, consolidation paused (episodes stay pending), medium+heavy
  scheduled work deferred (cheap always runs). Catch-up flushes
  consolidation + backfill + plug-in tasks.
- **Hot vs cold tools.** `CostTierFor` tags every tool `[hot]`/`[cold]`
  in the planner catalog: hot = memory/facts/calendar/contacts/notify/
  device/share (in-daemon, ms); cold = shell/Linux/forged/MCP/skills/
  downloads/inference (default for anything undeclared).
- **One-sentence tasks** (`POST /api/v1/tasks/parse` preview,
  `/api/v1/tasks` create, zero-LLM heuristic): "remind me tomorrow at 9
  to…", "in 20 minutes ping me…", "when I plug in tonight, back up +
  re-embed" (charging tasks), "ping me if the visa thing changes"
  (event watcher). Unparseable ⇒ honest error with examples.
- **Persistent time.** Every pack carries `[Clock] Now: Wednesday 16 Dec
  2026, 01:07. This chat started 2 days ago. You last wrote 3m ago.`
  plus gap-aware turn prefixes (`[Wed 01:04]` after >30m,
  `[— 2 days later —]` after ≥24h) and relative provenance in cross-chat
  lines. `trace.clock` records it — ask "what are you doing at 1 am?"
  and it actually knows.
- **Natural Chat deck** is now the default: bubbles, timestamps, typing
  indicator, eco chip (tap cycles mode), ＋ Task sheet, 📎/🎙, history
  loading, New chat. Console · pro keeps X-Ray + pickers.

## Status

**v4.2** adds a **GenieX NPU bridge in the APK**: the Android shell embeds Qualcomm's GenieX SDK (`com.qualcomm.qti:geniex-android` 0.13.0, pinned) and serves it as a loopback OpenAI-compatible provider on `127.0.0.1:18082` (Hexagon NPU via llama.cpp GGUF or QAIRT bundles — Snapdragon 8 Elite/SM8750 supported). `POST /api/v1/geniex/probe` pings the bridge and registers it as a local provider only when a model is truly loaded; Vault shows bridge status next to QNN. QAIRT 2.42 stays a docs-only PC-side toolchain for building/converting bundles (the v4.1 Store URL slot can fetch user-supplied binaries); it is never bundled or redistributed. **v4.1** adds: **measured tok/s feedback loop** (chat traces now record `ttft_ms` and compute decode rate over the generation window; `/api/v1/hardware` + Store catalog surface per-model medians measured on *this* device, estimates stay labelled until real runs exist); **council auto-trigger** (`GET|POST /api/v1/agent/council-settings`, default **off** — when on, one council per top-level run fires on verifier disagreement, members auto-selected from distinct provider families, honest-skip journalled + audited); an **honest QNN/Genie Store path** (Qualcomm-gated — no bundled binary URL; paste your archive URL + optional SHA-256, cognos fetches/extracts/exec-probes, status `absent|present_unprobed|present_probed`, presence never claimed as NPU speed); and a **bug-sweep pass** (forge approval hashes always recomputed, corrupted session state reset instead of sourced, proactive journal bounded). The APK builds in CI (debug-signed by default; set `KEYSTORE_BASE64`/`KEY_ALIAS`/`KEY_PASSWORD`/`STORE_PASSWORD` secrets for a release-signed, `apksigner`-verified build).

**v4.0 "companion"** adds: an **agent kernel** — `delegate_task` subagents (isolated, role-scoped researcher/coder/verifier/scribe, flat-by-default depth ≤2, structured {status,summary,evidence,files_touched,usage} contracts, semaphore-capped), `invoke_model` cross-model calls and `council_review` (independent first opinions + verifier synthesis that surfaces dissent) through the same thermal/health-gated router, jailed `file_read/write/list`, `notify_send`, and `schedule_create`; **forge v2** (repair-loop feedback, denylist + egress gates, user approvals keyed by content hash — unapproved tools run restricted, `GET /api/v1/tools/registry` + approve/revoke/test/delete in Agent → Tools); **memory completion** (pinned **core blocks** packed first with trace accounting, **bitemporal `tx_valid_from`** backfilled, successful runs **propose** skills for approval instead of silently saving them); a **proactive companion** (journalled interrupt/batch/silent decisions, opt-in interrupt level + daily cap + per-reason mutes, 5-minute sweeps over calendar/quiet-releases/jobs/decay/stale facts/charge windows); **hardware tiers** (scout/main/heavy with labelled CPU tok/s estimates, parallel-worker profiles with shared-KV arithmetic and a ≤60% RAM guardrail, honest QNN/NPU stub); **persistent Linux sessions** (vars+cwd state files, shared `/workspace` bind under proot) and **background jobs**; Android **assist session UI** (owned sheet — no fragile activity bounce — plus opt-in bubble and screen-context toggle) and **WorkManager periodic sync**; and an **M3 Expressive OLED redesign** (5 primary decks + overflow sheet, shape/elevation tokens, 48dp targets, reduced-motion support). Tiers 1-3 + v3.1 through v3.8 complete. v3.9 is the "measured" calibration slice: silent retrieval/decay bugs fixed (chat now uses the configured embedder with honest `embedder_mode` reporting, vector search is restricted to the active embedding tag, decay is spacing-aware and idempotent, budgets cap at provider context, heavy role thermally restricted >85 °C); a deterministic offline **eval harness** (golden exact/paraphrase/update cases): BM25-only recall@8 0.889/MRR 0.652, dense-only 0.889/0.750, hybrid-50 0.889/0.694, hybrid-200 0.889/0.750 — wide candidates kept as guardrail, default width unchanged (no recall gain at personal-vault scale); signal scoring calibrated (diminishing-returns feedback ±10·ln(1+|net|) capped ±30, continuous recency, reduced promo repetition, band-precision readout; bands 65/40 unchanged); context-trace averages surfaced in search debug; **knowledge-update lines** (“Ali · located_at updated: Dubai → Berlin”) in Today + memory context; a Sunday **Weekly review** digest from existing stats; and **cascade-lite** escalation (low-confidence heuristic extraction → heavy role, never in Eco sentinel). v3.8 is the "quiet signal" slice: **budgeted, evidence-backed nudges** (word-boundary matching with deterministic confidence + match kinds — weak matches never auto-surface; an interruption budget with daily/rolling caps and a strict/balanced/proactive sensitivity setting; quiet-hours holding that releases into digests; Open / Not relevant / Snooze-entity feedback that actually retunes future nudges, with a stats panel showing acceptance and suppression reasons); **completed digests** (morning brief + new 19:00 Evening wrap + wake briefs carrying nudges/unread/failing/due jobs and quiet-released counts — receipts first, with an optional off-by-default, clearly-labelled model summary under them); and grouped "what's being batched" visibility in Today. v3.7 is the "signal" slice: a deterministic **Signal Inbox** (priority scores/bands/reasons, package grouping, quiet-hours batching, and ★ Important / Not important training — all explainable, no LLM ranking); **proactive memory nudges** ("This mentions Ali, who has an open task…" with entity/day dedupe, dismiss suppression, and a memory-context brief); **assistant reliability** (QS tile + home widget fallbacks, wrapper test launch, RoleManager diagnostics, Samsung/OEM guidance); **privacy receipts** (capture counts by package, timed mutes/pauses that auto-expire at ingest, deletion preflights); embedding-endpoint detection; and why-recall citations from stored traces. v3.6 is the
"time" slice: a screen-transition log powers **away briefs** (Chat Today
"While you were away", a deduped wake notification after long screen-off
gaps, and a clock-skew hint from bridge `time_ms` — all honest-unknown
when signals are absent); the **Memory time machine** (timeline
`day/since/until` filters, per-day activity heat strip, on-this-day
anniversaries, and as-of beliefs — "what did cognos believe on <date>?",
truthful via correction lineage); the **power-button assistant**
(`AssistActivity` + voice-interaction registration so cognos can be the
default Digital assistant app, opening the PWA in assist mode — no
wake-word, no always-on mic, OEM-dependent as documented); and
**time-based automations** (quiet hours in Eco auto, one-tap templates —
Morning brief / Bedtime quiet / Away digest — inbox snooze choices, task
presets, palette "Remind me…"). v3.5 is the "OS feel"
slice: a Today digest (Chat → ☀ Today / `today_brief` tool / `GET /api/v1/today` —
calendar honestly `unavailable` when the bridge is down, never empty-as-free),
a Memory trust center (unified timeline, provenance drawer, fact correction
with lineage, recall feedback, capture pause + daemon-side package mutes,
forget/prune), actionable inbox rows (done/snooze/task/note/calendar/mute_app
— calendar fails honestly without the bridge), a command palette + global
search (Ctrl/⌘K, 🔎 button, 1–8 deck shortcuts, `#/deck` deep links), and an
Integrations glance in Vault. Android adds launcher shortcuts +
`cognos://today|inbox|memory` deep links (no new permissions). Honest gaps that remain (labelled in-app, never
hidden): OCR needs the media pack; embedding serving still needs an
Ollama-compatible endpoint (the GGUF files download + tag/retagg pipeline
is ready); LAN mode requires the explicit COGNOS_LAN=1 opt-in; the APK
is debug-signed in CI until a release keystore is provided; A2A streaming/
push not implemented (lite by design); calendar/contacts need the wrapper
app running (tools say so plainly when it is not). On-device signals and
the background bridge rely on the Android foreground service - aggressive
OEM battery managers can still reap it unless you exempt cognos from
battery optimization (the wrapper shows the status and links you there);
notification capture needs the optional Notification-access grant. The
committed Gradle wrapper (8.13) makes the APK a required CI build step
from v3.4; assembly itself was not run in this sandbox (PaX blocks the
JVM) - CI on a normal runner is the build proof, and physical-device
testing (fresh install, pairing, reboot, process death, OEM killing,
permission denials, multi-hour screen-off) remains a human follow-up.
Setup & readiness (Vault) now grades each subsystem honestly
(ok/degraded/unknown/not_configured), and diagnostics exports are
allow-list redacted: no keys, tokens, message text, or private paths.



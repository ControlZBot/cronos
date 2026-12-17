# Cronos UI Remake — Master Plan & Handoff

> **Read this whole file before touching code.** It is written so a fresh AI session (no memory of
> earlier work) can continue the remake without redesigning anything. Update the "Step log" and the
> checklist at the end of every step. Ship the **full source zip** after every step.

Status at time of writing: **Steps 0–9 done. Step 10 implementation is present; CI gates pass.**
The broad `data/` ignore rule had omitted the Android data layer during source import; it is now scoped to
the repository-root runtime data directory, and the Android source has been restored from the Step 9 archive.
The full Step 10 Android gates (`:app:lintDebug`, `:app:testDebugUnitTest`, `:app:assembleDebug`) passed
on commit `35d7d7e`. Android 15 emulator APK build, install, and launch also passed (run `50109749162`).
The release workflow's frontend build/type-check and Go FTS5 tests now pass after building `web/dist` before
Go compilation.

---------------------------------------------------------------------------------------------------
## 0. Rules for the next AI (non-negotiable)

1. **Native Android only.** Jetpack Compose + Material3. No WebView, no web tech, no Flutter.
2. **Do NOT redesign.** Continue the look/behaviour described in §2–§4. Reuse the components in §5.
   If you need a new component, build it in the same style and add it to §5.
3. **Do NOT change data/API behaviour.** ViewModels, `CognosApi`, Go daemon, JNI are stable. You may
   *add* small additive ViewModel methods (as step 2 did with `openSession`/`startBlank`, step 4 with
   `clearMsg`/`report`). Never remove or rename existing ones. Never invent endpoints: the project
   rule is an honest UI (no fake buttons — e.g. there is deliberately no "wipe all memory" and no
   chat rename/delete because the server has no such routes).
4. **Keep accessibility semantics** (`contentDescription` on every actionable thing, ≥40dp targets,
   `liveRegion` for transient feedback). Respect `rememberReducedMotion()`.
5. **Keep tests green.** `OrbThemesTest` pins `OrbThemes.byId(null) == COGNOS_RED`; `OrbTest` pins
   `CognosColors.Red` as the legacy orb colour. Do not change `Red`, and do not change `byId`'s fallback.
   The new default orb is `CRONOS_BLUE`, chosen in `OrbThemeStore` for first-run only.
6. **Every step ends with:** (a) full source zip, (b) updated §7 checklist + §6 log in this file,
   (c) a short list of "things to verify on device". Gates: `./gradlew :app:lintDebug :app:testDebugUnitTest :app:assembleDebug`.
7. One step at a time: finish and deliver a step completely before starting the next.

---------------------------------------------------------------------------------------------------
## 1. Project snapshot

* **Cronos** (internal package/name `cognos`): native Android client + embedded Go daemon
  (`libcognos.so`, started over JNI) running a local-first assistant: chat, memory, agent runs with
  approvals, automations/inbox, Linux sandbox, knowledge base, vault (providers/models), voice,
  overlay bubble, widgets, tiles.
* Repo layout: `android/` (Gradle app, package `com.cognos`), `internal/` + `main.go` (Go daemon),
  `android/jni/jni.go` (JNI bridge), `web/` (legacy web UI — ignore), docs: `AGENTS.md`,
  `AI-HANDOFF.md`, `EXPANDED_SPEC.md`, `.polydev/plan.md`.
* Toolchain: compileSdk 36, AGP 8.13.2, Gradle 8.13, minSdk 27, Compose BOM 2025.12.01, Kotlin 2.x,
  **Haze 1.7.2** (`dev.chrisbanes.haze:haze`) for real backdrop blur. Do **not** move to Haze 2.x: it
  requires compileSdk 37.1 (needs an AGP upgrade; deliberately postponed — do it as its own commit).
* Owner device: ROG Phone 9 Pro (24 GB, Android 15, very strong GPU) → real-time blur is fine.
  Still provide the no-blur fallback look for API 27–30 (Haze falls back to the tint).
* Daemon start order (already fixed, step 0): `CognosService` starts the Go daemon first on a worker
  thread, adopts the daemon-generated token into `TokenStore`, and only falls back to the tiny stub
  HTTP server if the native lib is unavailable. `ConnectionViewModel` starts the daemon off-main
  and adopts the token. `BootReceiver` exists. Don't regress this.

---------------------------------------------------------------------------------------------------
## 2. Owner's vision (their words, condensed — this is the product brief)

* "Main feeling of the app: **ChatGPT-dots, Claude-duet, Grok-bot, and iMessage**": a normal chat/
  messaging app **combined with technology-forward autonomous AI**. Powerful but **not cluttered**.
* Palette: **black / grey / blue only** (iMessage-like blue accent) **+ real glass** (true backdrop
  blur, not fake alpha) "not overly" — subtle, tasteful, with polish/effects.
* **No bottom navigation bar.** Easy navigation. A **Chats tab** (AI chat history = sessions)
  **in the middle of the app**, like a normal messaging app's conversation list — **not a side drawer**.
* Keep the custom systems ChatGPT doesn't have (settings, instructions, unified system, Linux,
  agent/approvals, memory, automations, vault…) **easily reachable** without clutter.
* Must be **proper native Android UI** that follows real Android/messaging-app conventions
  (edge-to-edge, IME insets, predictive back, pull-to-refresh), plus **UX improvements, not just
  restyling** (confirmations for destructive actions, visible feedback, sane back behaviour,
  dirty-state on forms, honest empty/error states).
* Work **sequentially**: finish a piece completely, deliver the zip, then the next.

---------------------------------------------------------------------------------------------------
## 3. Design language

### 3.1 Colour tokens (`ui/theme/Theme.kt` → `object CognosColors`; Material scheme in same file)
| token | value | use |
|---|---|---|
| Backdrop | `#07080A` | app background (Material `background`) |
| SurfaceLowest/Low/Surface/High/Highest | `#0A0B0E #0F1115 #14171C #1A1E24 #22272F` | layered surfaces |
| Outline / OutlineVariant | `#2E343E / #1E232A` | borders |
| **Accent** | `#0A84FF` | primary, user bubbles, selected states, links, send button |
| AccentSoft / AccentContainer / OnAccentContainer | `#64A8FF / #0B2A52 / #D2E5FF` | secondary accents |
| GlassTint | `#0D1015` | glass fill (alpha per strength) |
| TextPrimary / Secondary / Muted | `#F5F7FA / #B4BBC6 / #8791A0` | text |
| Green / Amber / ErrorRed | `#30D158 / #FFB340 / #FF6B61` | success / needs-attention / error. **Amber = "needs you / approval"** everywhere |
| Red (legacy) | `#FF3B30` | only: legacy orb theme, recording indicator, destructive, badges. **Never as brand accent.** |
Material `primary` = Accent, so any screen using `MaterialTheme.colorScheme.primary` is already blue.

### 3.2 Glass rules (`ui/components/Glass.kt`)
* Real blur via Haze: a `glassSource(state)` region is captured; `Modifier.glass(shape, strength)` surfaces
  placed **after** it as **siblings (never descendants)** blur it. Strengths: `Bar` (tint .55, blur 28dp)
  for bars; `Panel` (.72, 40dp) for anything carrying text (sheets, composer, toasts); `Chip` (.50, 22dp)
  for small buttons. 1dp top-light hairline border. No other glass decoration.
* **A screen that hosts glass creates its own state**: `val glass = rememberGlassState(); ProvideGlass(glass) { Box { Box(Modifier.glassSource(glass)) { AmbientBackdrop(); content } ; glassChrome } }`.
  (The shell also has a source around the whole NavHost; nesting is fine because each screen's glass
  uses its *own* state — never put a `glass()` element inside the same source it samples.)
* Use glass for **chrome only** (top bars, composers, sheets, toasts, pills). **Content cards are NOT
  glass**: `CognosColors.SurfaceHigh @ .78 alpha` + `0.5dp white@7% border`, radius 20dp.
* `AmbientBackdrop()` = backdrop colour + two soft radial glows (blue top-left, steel bottom-right).

### 3.3 Shape / spacing / type / motion
* Radii: cards 20dp; sheets/capsules 28–32dp; fields 14dp; chips/pills 10–20dp; icon tiles 9dp.
* Screen padding 16dp; vertical rhythm 12–14dp between cards; list rows 12dp vertical.
* Type: Material3 typography via theme. Section labels = `labelMedium` SemiBold UPPERCASE muted.
  Mono (`FontFamily.Monospace`) for ids, plans, commands, hashes.
* Motion: fades 120–200ms, sheets slide 200–260ms; no springs on layout; all gated by reduced-motion.
* Haptics: `HapticFeedbackType.TextHandleMove` on button/tab taps in glass components.
* Copy: plain, honest, short. Say what will happen before destructive actions. No emoji in chrome.

### 3.4 Interaction conventions
* Destructive/irreversible → `AlertDialog` confirm (delete tool, revoke device, restore snapshot/backup,
  enable high-access). Reversible → act immediately.
* Feedback → glass **toast** (Settings pattern) that persists regardless of scroll; or inline card.
* Forms → explicit **dirty state** (Unsaved change · Revert · Save), IME Done saves.
* Back → closes (in order): attach tray/inline tools → sheets → sub-page → leaves screen.
* Lists/pages that load from the daemon → pull-to-refresh where it's a list; honest Loading/Error/Empty
  states (`LoadingState`, `ErrorState`, `EmptyState` in `ui/components/States.kt`).

---------------------------------------------------------------------------------------------------
## 4. Architecture of the new UI (what exists now)

### 4.1 Navigation (`ui/shell/AppShell.kt`)
* `Routes`: `Chats="chats"` (**start destination**), `Chat="chat"` (conversation; nav pattern
  `chat?session={session}`, Long, default -1: **>0 open that session, 0 blank new chat, <0 keep current**),
  `Memory, Agent, Auto, Linux, More, Profile, Memories, Knowledge, Settings, Onboarding`.
  Deep links (`today/chat/assist` → Chat, `chats/history` → Chats) unchanged in `Routes.fromHost`.
* **No bottom bar.** Chats screen = conversation list. Orb button (top-left of Chats / grid button in
  other bars) opens the **Sections sheet** (2-col tiles with subtitles + Today + Terminal). Bottom glass
  pill on Chats starts a new chat.
* Chrome ownership: routes `Chats` and `Chat` draw **their own** glass top bar/composer edge-to-edge
  (`ownsChrome`). All other routes get the shell's `GlassTopBar` (back, title, Sections, Today).
  `edgeToEdge = ownsChrome || route in EdgeToEdgeRoutes` (set in AppShell.kt: Agent, Settings, Memory, Memories, Auto, Linux, More, Knowledge, Profile) ⇒ shell adds **no padding**; the screen scrolls
  *under* the glass bar and reads `LocalContentTopInset` (= status bar + 56dp) for its top content padding.
  Other routes (not yet migrated) are padded by the shell (top = status+56dp, bottom = nav bar).
  **When you migrate a screen, add its route to `EdgeToEdgeRoutes` in AppShell and use
  `LocalContentTopInset` + nav-bar bottom padding.**
* `LocalShellBack` (Glass.kt): a screen with internal sub-pages can set `title` and `handler` so the shell's
  back arrow steps back one page (Settings does this). Reset both in `DisposableEffect.onDispose`.
* Sheets in the shell (`GlassSheet`): Sections, Today (reuses legacy `TodayContent`), Terminal
  (`QuickTerminalContent`). Back closes them first (`BackHandler`).
* ViewModel scoping: `chatVm: ChatViewModel` and `chatsVm: ChatsViewModel` are **activity-scoped in
  AppShell** and passed in, so streaming survives navigation. Inside `ChatScreen`, nested composables get
  the same VM through `LocalChatVm` (never call `viewModel()` there — it would be nav-entry scoped).
* First-run: `OnboardingGateOverlay` is drawn last in the shell (covers chrome).

### 4.2 Insets pattern (copy this)
```kotlin
Column(Modifier.align(BottomCenter).fillMaxWidth()
    .onSizeChanged { bottomH = with(density){ it.height.toDp() } }          // measure OUTER size (incl. insets)
    .windowInsetsPadding(WindowInsets.ime.union(WindowInsets.navigationBars))) { composer… }
LazyColumn(contentPadding = PaddingValues(top = LocalContentTopInset.current + 8.dp, bottom = bottomH + 12.dp))
```
Manifest has `windowSoftInputMode="adjustResize"` + `enableOnBackInvokedCallback`.

### 4.3 Screen template (copy for each migration)
```kotlin
@Composable fun XScreen(modifier: Modifier = Modifier) {
  val vm: XViewModel = viewModel(); val state by vm.state.collectAsState()
  val glass = rememberGlassState(); val top = LocalContentTopInset.current
  ProvideGlass(glass) { Box(modifier.fillMaxSize()) {
     Box(Modifier.fillMaxSize().glassSource(glass)) { AmbientBackdrop(); /* LazyColumn(contentPadding top = top+8) */ }
     /* optional glass chrome: composer capsule, GlassSheet, toast */
  } }
}
```

---------------------------------------------------------------------------------------------------
## 5. Component inventory

**Shared (`ui/components/`)**
* `Glass.kt`: `LocalGlassState, rememberGlassState, ProvideGlass, glassSource, Modifier.glass(shape,
  GlassStrength, tint, edge), GlassPanel, GlassIconButton(icon, desc, onClick, badge), GlassBackButton,
  GlassTopBar(title, subtitle, leading, trailing), GlassTab/GlassTabBar (UNUSED now — no bottom bar; delete
  in cleanup), GlassSheet(visible,onDismiss,maxHeight){}, AmbientBackdrop, LocalContentTopInset, ShellBack/LocalShellBack`.
* `TimeText.kt`: `parseServerInstant`, `relativeTime(iso)` ("5m ago", "Yesterday", "4 Dec").
* Legacy still used: `Orb.kt (CognosOrb)`, `States.kt`, `QuietRows.kt`, `ModelCard.kt`, `CameraCapture.kt`,
  theme `Shapes2.kt (GlassSurface = OLD fake glass, SmoothShape)`, `Motion.kt`, `ReducedMotion.kt`.

**Kit (`ui/components/Kit.kt`, extracted in step 5, behaviour unchanged)** — use these, don't re-create:
* Cards/lists: `ContentCard(modifier, accent?, onClick?)` (solid content card), `GroupCard { }` + `RowDivider()` (grouped list
  container), `NavRow(icon, tileColor, title, subtitle, onClick)` (coloured icon tile + chevron), `ActionRow`, `InfoRow`, `SwitchRow`.
* Labels/status: `SectionLabel(text, tint?)`, `StatusPill(StatusTone, label)` + `StatusTone{Active,Done,Failed,Waiting,Neutral}`
  (`Amber`=Waiting=needs you), `TagChip(text)`, `InlineNote(text, isError)`.
* Controls: `Segmented(options, selected, enabled, onSelect)` (full-width pill), `SegmentedTabs(labels, badges, selected, onSelect)`
  (tabs with optional count badge), `DirtyField(label, value, saved, onChange, onSave, onRevert, …)` (Save/Revert only when changed),
  `GlassSearchField(value, onValueChange, placeholder)` (glass capsule; debounce in the caller), `ConfirmDialog(title,text,confirm,destructive,…)`.
* Feedback: `BoxScope.GlassToast(message, onDismiss)` (auto-dismiss, tap to dismiss, polite live region; call inside a Box inside `ProvideGlass`); `respectInsets=false` when a composer already sits at the bottom (put the toast in a Box with `padding(bottom = composerHeight)`).
* Feedback with an action: `BoxScope.GlassActionToast(message, actionLabel, onAction, respectInsets)` — **caller owns visibility/timing** (message = null hides it). Used for Undo (Auto).
* Time: `TimeText.kt` now also has `untilTime(iso)` ("in 5m", "due now", "Tue 9 Dec, 08:00").
* `ModelCard(item, ramTotalMb, status: Pair<StatusTone,String>? = null, footer)` (ui/components/ModelCard.kt) is now a **content card** (was old glass) with a status pill; onboarding still calls it unchanged (step 8 can pass `status`).
* `OrbThemePicker(selectedId, onPick)` (ui/components/OrbThemePicker.kt): wrapping grid of still orbs, 80dp cells, names up to 2 lines; used by Profile + Onboarding.
* Still private on purpose: `ApprovalCard`, `RunRow`, `RunDetail`, `ToolCardNew` (Agent only); Settings pages.
* Wrap a segmented control that floats over scrolling content in `Modifier.glass(RoundedCornerShape(16.dp), GlassStrength.Chip).padding(2.dp)`
  and align it `TopCenter` at `padding(top = LocalContentTopInset + 4.dp)` (Memory/Memories pattern); content top padding then = inset + 52dp + 8dp.

---------------------------------------------------------------------------------------------------
## 6. Step log (what was done — files are in the zip)

### Step 0 — Daemon unreachable/crash fix ✅
Root causes + fixes (all in zip): `CognosService.kt` (was a broken stub; now foreground service, starts Go
daemon first, worker-thread fallback, helper API restored), `NativeDaemon.kt` (+`adoptToken`),
`ConnectionViewModel.kt` (daemon start off main thread + token adoption), `BootReceiver.kt` (declared in
manifest but missing). Not restored: the original GenieX bridge/receivers/heartbeat parts of the service
(original file was lost) — `GenieXBridge.start/stop` are still called; verify behaviour.

### Step 1 — Design system + shell ✅
`Glass.kt` (Haze glass system), `Theme.kt` (graphite/blue palette; `CognosColors.Red` kept), gradle (Haze).
Shell rewritten (later reworked in step 2: tab bar removed).

### Step 2 — Chats list + conversation (chat-first) ✅
* New: `ui/chats/ChatsViewModel.kt` (sessions → title/preview via episodes, 6-way bounded concurrency,
  hides empty sessions), `ui/chats/ChatsScreen.kt` (glass top bar w/ orb→Sections, Today, New; search;
  "Needs you" card; rows w/ avatar/title/preview/time; streaming indicator; bottom "Message Cronos…" pill).
* `ChatViewModel`: +`openSession(id)`, +`startBlank()`.
* `ChatScreen`: own glass layer; list scrolls under glass top bar; floating glass composer capsule
  (attach tray, task, find-file, voice, send = blue circle); user bubbles blue gradient (right), assistant
  grey bubble + hairline (left); `LocalChatVm`; `onBack`, `onOpenSections`, `sessionArg`; BackHandler for tray.
* Orb: `OrbThemes.CRONOS_BLUE` (first in ALL), first-run default in `OrbThemeStore`.
* Manifest: `adjustResize`. Gradle: Haze 1.7.2.

### Step 3 — Agent & approvals ✅
`ui/agent/AgentScreen.kt` rewritten (VM unchanged): segmented **Activity | Tools & skills**; "Needs you"
section first (plans awaiting approval, restricted forged tools, proposed skills) with Approve/Reject;
run cards with status pills + subagent connector lines; run-detail glass sheet (plan, steps, error,
approve); floating glass goal composer with lock toggle ("ask before acting") + blue up-arrow; council
switch; tool registry actions with delete confirm; pull-to-refresh. `TimeText.kt` added.
Run-status colour mapping is heuristic (see §9).

### Step 4 — Settings ✅
`ui/settings/SettingsScreen.kt` rewritten (VM kept, +`clearMsg`, +`report`). Home = grouped list with colored
icon tiles (Profile, Knowledge base, Providers & models → Vault; Model & routing; Mode & trust; Decisions &
snapshots; Skills & connectors; Connections; Backup & restore; Devices & access; About & updates) + identity
strip (orb, version, mode) + amber "N decisions waiting" banner. Sub-pages animate; shell back arrow/title
follow (`LocalShellBack`). UX fixes: dirty-state fields (Save/Revert, IME Done), glass toast feedback,
confirm dialogs (high-access ON, snapshot restore, device revoke, backup restore), **restore dialog now asks
for the passphrase** (encrypted backups previously had no way to supply it), encrypt toggle persisted,
maintenance actions as rows, permissions rows, honest "no wipe all memory" note kept.
Shell: Settings added to `edgeToEdge`; `ShellBack` provided.

### Step 5 — Kit + Memory + Memories ✅
* **Kit.kt** created (see §5); Agent and Settings now import it (their private copies removed, `AgentCard`→`ContentCard`,
  `Tone`→`StatusTone`, Settings toast → `GlassToast`, `SettingField` → thin wrapper over `DirtyField`).
* **Memory** (`MemoryScreen.kt` rewritten; `MemoryViewModel` +`msg`,`busy`,`clearMsg`,`forget(rel)`,`pin(rel, block)`):
  edge-to-edge; sticky glass **Facts | Graph** control; **bottom glass search capsule** (300ms debounce, clear button, restores list when
  cleared, saved across rotation); Facts = pull-to-refresh list of cards (subject, predicate chip, object, meta); tap → glass detail sheet with
  all fields + **Pin to project / Pin to about-you / Forget (confirm)**; actions are hidden for **search hits** (their ids are chunk ids —
  forgetting them would delete the wrong row); Graph = full-bleed canvas, ring layout (two rings >12 nodes), real edges from relations,
  node size by degree, text labels, pinch/pan, **tap a node → sheet of its facts**; toast feedback; honest empty/error/loading.
* **Memories** (`MemoriesScreen.kt` rewritten; VM unchanged + `clearMsg`): sticky glass tabs **Pinned | Facts | Timeline | Capture**;
  Pinned = editor cards with char counter (amber >1800), dirty state Save/Revert; Facts = cards with Pin/Pin/Forget(confirm);
  Timeline = Recent/On-this-day segmented + dot-and-line rows (parses "time · kind · preview"); Capture = **a switch** (capture is a
  pause/resume control, not a composer) + notes. Toast feedback everywhere.
* Shell: `EdgeToEdgeRoutes` set (Agent, Settings, Memory, Memories). **Add each newly migrated route to that set.**

### Step 6 — Auto + Linux ✅
* **Auto** (`AutoScreen.kt` rewritten; `AutoViewModel` additive: `automationsLoading/Error`, `msg`, `hidden`, `pending`, `fires`,
  `act(n, snooze|dismiss|done)`, `undo()`, `loadFires(id)`, `clearMsg()`; old `actOnNotification`/`firesFor` kept): edge-to-edge; sticky glass
  **Inbox | Automations** control (Inbox badge = unread). Inbox = pull-to-refresh list; band filter chips (coloured dots + counts, no emoji);
  rows = kind tile (agent/rule/health/other), unread dot, title, `relativeTime`, 2-line preview, Now/Soon pill + first reason;
  **swipe right = snooze 1 h, left = dismiss**, both with an **Undo toast**. Undo is real: the daemon call is *deferred* 4.5 s in a
  ViewModel-independent scope (survives leaving the screen); the row is hidden locally meanwhile. TalkBack gets custom actions; the
  detail glass sheet has Mark done / Snooze 1 h / Dismiss. Automations = rule cards (On/Paused pill, trigger + action chips, last status
  pill + time, "Next in …", last error in ErrorRed); tap → glass sheet with trigger/action/next/last run, payload (mono), and a **History** list
  that loads with honest loading/error/empty (the old "(no fires yet — tap to load)" bug is gone). Honest note: rules can't be edited/removed here
  (server has `DELETE /automations/{id}` but no toggle/edit; deliberately not wired).
* **Linux** (`LinuxScreen.kt` rewritten; `LinuxViewModel` additive: `transcript`, `sessions`, `activeTarget`, `history`, `busy`, `stoppingId`, `msg`,
  `run()`, `selectTarget()`, `startSession()`, `readSession()`, `endSession()`, `clearTranscript()`, `stopProcess()`, `refreshProcesses()`;
  old `exec/session/connectPty/sendPty` kept): edge-to-edge terminal page. Top glass capsule = **Quick run · Live shell · sessions · +**.
  Collapsible status card (install pill, summary, telemetry, packs, Refresh) + "Processes · N" → glass sheet with **Stop (confirm)**.
  Transcript = per-target monospace card stream (`$ cmd` in blue, output TextPrimary, daemon `error` in ErrorRed, running spinner, Copy per card,
  display clipped to last 8000 chars — Copy has everything). Glass composer at bottom (monospace, IME Send, recent-command chips, blue run button
  → spinner while busy, disabled with honest placeholder when Local Linux isn't installed). Follow-the-tail with "↓ Latest" chip.
  Sessions: list merged from the daemon's `list` action; **End session confirms**; "Read output" appends the scrollback tail.
  Live shell = PTY output view (Connect/Disconnect); typed commands still go through exec (client socket is receive-only) and the UI says so.
* **API additions (additive):** `CognosApi.stopProcess(id)` → `POST /api/v1/processes/{id}/stop` (exists in Go); `LinuxSessionResponse.sessions`
  (action=list). Kit: `GlassActionToast`, `GlassToast(respectInsets)`. TimeText: `untilTime`. Shell: Auto + Linux in `EdgeToEdgeRoutes`.
* **Not done / deliberate:** no automation enable/disable toggle or delete (no server toggle; delete exists but wasn't in scope); no up/down history
  arrows (recent-command chips instead); no real PTY input (client limitation, unchanged).


### Step 7 — Vault (More) + Knowledge ✅
* **Vault** (`ui/vault/MoreScreen.kt` rewritten; `VaultViewModel` additive: `loadFailed`, `clearMsg()`): edge-to-edge grouped-list home like Settings →
  **Providers · Models · Downloads** / **Hardware · Setup & access**, sub-pages animate and own the shell back arrow/title via `LocalShellBack` (+`BackHandler`).
  Active-download card with progress at the top of home. Pull-to-refresh, honest Loading / Error("Vault unavailable" + Retry) states, glass toast for action results/errors.
  * Providers: cards (name, On/Off pill, kind·url mono, ctx/roles/masked key, models) + honest note that add/edit isn't in the app (no endpoint wired) + "Presets" (catalog `provider_preset`, **Add**).
  * Models: `Segmented` Models | Runtime | Packs. Model cards = `ModelCard` (tier/params/fit tags, size, RAM est., measured-vs-estimate tok/s) with pill **Loaded / Downloaded / Not downloaded / Downloading** and ONE primary action
    (Download · Load · Unload · determinate progress + Cancel while downloading). Non-model items use a simple content card.
  * Downloads: per-job cards (name from catalog, status pill, determinate bar, bytes, checksum label as the daemon reports it, error in ErrorRed, Cancel / Resume).
  * Hardware: class/RAM/thermal/storage card + disclaimer, Accelerators group (NPU, GenieX, Probe QNN, Probe GenieX), measured tok/s group, worker profiles.
  * Setup: Local AI status card (+ **Install everything** now behind a confirm dialog — it downloads GBs), permission rows (notification access, battery exemption, default assistant), **Daemon token** card
    (password transform, IME Done saves, never echoed/logged; saved ⇒ toast "reconnecting").
* **Knowledge** (`ui/knowledge/KnowledgeScreen.kt` rewritten; VM additive: `searchQuery`, `searching`, `ingestSeq`, `report()`, `clearMsg()`): edge-to-edge; stats card (docs/chunks, embedding mode, amber "Heads up" warning, **Rebuild search index → confirm**);
  document cards (type tile File/Web page/Pasted text, title, chunks, `relativeTime`, URL in mono, **delete → confirm dialog** naming the chunk count); cartridges as a `GroupCard` of `SwitchRow` mount switches;
  pull-to-refresh; bottom glass capsule = debounced (300 ms) search + blue **Add** circle; search replaces the list with result cards + honest "Searching…/No matches" (stale responses ignored).
  **Add = GlassSheet with Segmented File | Paste | URL** (busy ⇒ progress bar + status line, drafts cleared only after a successful ingest, URL field IME Go).
  Bug fixes: picked files keep their real display name (copied into a per-ingest cache folder; previously the title became `ingest-<ts>-…`); file-read failures now show a toast (previously abused `trySearch("__error__:…")`).
* Shell: `Routes.More` + `Routes.Knowledge` added to `EdgeToEdgeRoutes`; More title is now "Vault".
* `ModelCard` restyled to a content card (no `GlassSurface`), optional `status` pill; onboarding callers unchanged.
* **Not done / deliberate:** no provider add/edit/enable UI (no wired endpoint); no document size/preview (API has no size field); no URL/file progress percentage (daemon ingest is one request).


### Step 8 — Profile + Onboarding (+ orb theme picker) ✅
* **Profile** (`ProfileScreen.kt` rewritten; `ProfileViewModel` additive: `savedName/savedTone/savedInstructions`, `dirty`, `revert()`, `clearMsg()`): edge-to-edge. Header card = 96dp live orb (current theme) + editable assistant name
  (centred, counter, IME Done); Tone = `Segmented` (+ "Clear"); Custom instructions = card with `n/2000` counter (amber >1800); **Orb theme** = `OrbThemePicker` (Cronos Blue first, labels fit);
  About you = pinned-block content cards (tap → Memories) + rows to Memories / Settings / Voice status. **Dirty state:** floating glass pill "Unsaved changes · Revert · Save" only when changed; back arrow + system back ask "Discard changes?".
  Behaviour fix: picking a tone preset no longer silently overwrites custom instructions (only replaces empty/preset text; otherwise keeps them and says so).
* **Onboarding** (`OnboardingScreen.kt` restyled; all logic/VM calls kept): full-screen `AmbientBackdrop`, one **glass card per step** (steps scroll inside it ⇒ OK at 200% font), capsule progress dots (active = wide, blue), big 52dp blue **Continue**,
  quiet **Skip for now** (Voice, Linux set "none"/off and advance; Finish keeps `skipInstall`), Back (also system back inside the flow; the gate itself still can't be dismissed). Identity step: Tone segmented, orb picker, rounded fields.
  Inner panels are solid `ContentCard`s (no nested glass). **Bug fix:** `OnboardingUiState.orbThemeId` defaulted to Cognos Red and was written to `orb_theme_v1` on install, silently overriding the new Cronos Blue first-run default — default is now `CRONOS_BLUE`.
* Shell: `Routes.Profile` added to `EdgeToEdgeRoutes`.
* **Not done:** onboarding steps other than Identity still use legacy radio/switch rows inside the glass card (restyled container only); no per-step illustrations.

### Step 9 — System surfaces & resources ✅
* **Resources:** `themes.xml` + `values-v31/themes.xml` now use `@color/cronos_backdrop` (#07080A) for window/status/nav/splash and `cronos_accent` (#0A84FF)
  as `colorAccent`. New XML palette in `values/ic_launcher_colors.xml` (`cronos_*`, mirrors `CognosColors`). Launcher: foreground ring blue, eye/pupil #07080A,
  background #07080A, **new monochrome layer** (`ic_launcher_monochrome.xml`) for Android 13 themed icons. New `ic_stat_cronos.xml` (status-bar glyph, also the QS tile icon).
  **Widget** restyled: rounded translucent graphite container + hairline (`widget_bg`), blue "Ask Cronos" half, grey "Today" half, 48dp min targets, contentDescriptions (strings).
  **Shortcuts:** today/inbox/memory now have icons (`ic_shortcut_*`, blue disc + white glyph).
* **Overlay:** `OverlayPanel` no longer uses legacy `GlassSurface`/`SmoothShape`; new private `OverlaySurface` = GlassTint@.94 + light hairline, 28dp radius (a system overlay window can't
  backdrop-blur app content, so it's the tint-only look). Streaming glow, waveform, TypingDots default and the two chat glow spots (`ChatScreen` streaming tail + pulsing dot) use the **orb theme colour**
  (`OrbThemeStore.theme`), not `CognosColors.Red`. Ask button = Accent, field focus = Accent. Bubble window (`CognosBubbleService` morph box) = GlassTint + hairline instead of flat SurfaceHigh.
* **Assist session** (`CognosVoiceInteractionService`, platform Views): amber/black → blue/graphite: translucent rounded-top sheet with hairline, rounded fields/buttons, blue primary "Ask", tonal secondary buttons.
* **Notification:** foreground-service notification uses `ic_stat_cronos`, accent colour, secret on lock screen, "Cronos is running".
* **Naming:** user-visible "cognos" strings in system surfaces → "Cronos" (manifest label already was). Package/prefs names untouched.
* **Remaining red (intentional):** legacy orb theme, heart reaction + recording indicator in `ChatScreen` (step 10 reviews), `RedContainer` error tint.
* **Not done:** no real backdrop blur in the overlay (platform limit); widget has no dynamic content (by design); splash icon is the adaptive launcher icon.

### Step 10 — Chat deep polish (implementation in progress)
* **Chat layout & structure:** `ChatScreen.kt` reduced from the oversized single screen to orchestration;
  message grouping/bubbles/reactions/streaming/empty state moved into `ChatBubbles.kt`, tray/task/file flows
  into `ChatTray.kt`, and the reusable glass capsule frame into `ChatComposer.kt`. Existing ViewModel/API
  behaviour is retained.
* **Message UX:** long-press opens the shared glass action panel with reactions, Copy, Regenerate (assistant
  messages only), and Select text. Select text enters a `SelectionContainer` with a Done selecting action.
  Long-press uses haptic feedback. Find-in-chat filters the loaded conversation and displays a no-results
  state; opening search temporarily replaces the Eco/Sections quick controls so the field fits phone widths.
* **Answer rendering:** `ChatBlocks.kt` uses solid `ContentCard` surfaces for the existing choices, files,
  images, actions, questionnaire, and error block types. `Markdown.kt` adds code-language headers and a
  one-tap code-copy action, plus pipe-table parsing/rendering in a horizontally scrollable content card.
  Unknown server block types retain the existing safe fallback.
* **Attachments & form factor:** `PendingAttachment` adds an optional local path (no API change); selected
  image attachments show a downsampled local thumbnail loaded off the main thread, with a file-chip fallback
  if decoding is unavailable. At smallest-width ≥600dp, `AppShell` shows Chats at 360dp on the left and the
  active conversation on the right, with list selection updating the shared chat ViewModel.
* **Design acceptance so far:** no legacy `GlassSurface` calls remain in the chat screen/bubble/tray/block
  renderers. Chat content is solid graphite/blue; glass remains reserved for chrome and the long-press panel.
* **Build / QA status:** full Android gates (`:app:lintDebug :app:testDebugUnitTest :app:assembleDebug`)
  passed on commit `35d7d7e` (workflow run `50109749978`). Lint blockers found during validation were fixed:
  the Quick Settings tile uses the API-34 `PendingIntent` overload with a narrow suppression for the
  intentional pre-34 fallback; the bubble service uses the receiver-aware `clickable` modifier without
  an unnecessary `.then()`; and the manifest declares camera hardware as optional because camera permission
  is runtime/optional. Android 15 emulator APK build passed on the same source (run `50109749162`); the
  emulator install/launch also passed; physical-device and full visual/accessibility QA remain.
  Release CI run `50109810713` passed frontend build + TypeScript and Go FTS5 tests; Linux amd64 and arm64
  packaging passed; the Android APK job is running in release workflow run `50110539398`.
* **Not done / deliberately unchanged:** no chat rename/delete UI (the Go API has no routes); find-in-chat
  searches the currently loaded conversation messages only; image previews are for local attachments selected
  in this client. No on-device visual/accessibility pass has been performed yet.

---------------------------------------------------------------------------------------------------
## 7. Remaining steps (do in order; check off here when done)

Legend per step: **Files** · **Today** · **Target** · **UX fixes** · **Acceptance**.

### [x] Step 5 — Shared kit + Memory + Memories (DONE — see §6)

### [x] Step 6 — Auto (inbox & automations) + Linux (DONE — see §6)
* **Files:** `ui/auto/AutoScreen.kt (262)+AutoViewModel (89)`, `ui/linux/LinuxScreen.kt (272)+LinuxViewModel (153)`.
* **Auto today:** inbox cards (Open/Snooze/Dismiss), Automations list ("No rules yet.", trigger kind, Fires),
  `NotificationSheet`, `AutomationSheet`. **Target:** segmented **Inbox | Automations**; inbox rows like
  messaging notifications (app avatar tile, title, preview, time, swipe-or-button Snooze/Dismiss with Undo
  toast); automation cards with trigger chip + enable state + "Fires" history in glass sheet.
* **Linux today:** SectionCards (status, telemetry, processes), "Run in Linux" exec box, sessions
  (Session name, Start, Exec, Read tail), PTY flow. **Target:** terminal-like page: glass **command composer**
  at bottom (monospace, history up/down chips, blue run button), output as monospace card stream with
  stdout/stderr colouring (stderr = ErrorRed), session switcher chips on top, status/telemetry in a collapsible
  header card, processes in a sheet. Keep honest empty/not-installed states.
* **UX fixes:** run buttons disabled while busy with progress; copy-output action; confirm before killing
  processes; auto-scroll-to-tail with "↓ latest" chip (same as chat).
* **Acceptance:** both routes edge-to-edge; IME handled with the §4.2 pattern; reduced-motion respected.

### [x] Step 7 — More/Vault + Knowledge (DONE — see §6)
* **Files:** `ui/vault/MoreScreen.kt (475)+VaultViewModel (157)`, `ui/knowledge/KnowledgeScreen.kt (471)`.
* **Vault today:** providers (Bearer token, Save & connect), model catalog (`CatalogRow`), downloads
  (Resume/Cancel), hardware probe (QNN/GenieX), load/unload model, setup cards (notification access,
  battery, default apps). **Target:** grouped-list home like Settings (Providers · Models · Downloads ·
  Hardware · Setup) with sub-pages via `LocalShellBack`; model cards = content cards with size, quant,
  status pill (Loaded/Downloaded/Not downloaded), single primary action; downloads show determinate progress.
* **Knowledge today:** list of indexed docs, "Add to knowledge" (upload file / paste text / URL), Rebuild ANN.
  **Target:** doc list as cards with type icon/size/date; **Add** as a glass sheet with 3 segments (File | Paste | URL);
  progress + toast; delete/rebuild with confirm.
* **Acceptance:** `Routes.More`, `Routes.Knowledge` edge-to-edge; token field never logs/echoes (password transform).

### [x] Step 8 — Profile + Onboarding (+ orb theme picker) (DONE — see §6)
* **Files:** `ui/profile/ProfileScreen.kt (407)`, `ui/onboarding/OnboardingScreen.kt (632)+OnboardingViewModel (204)+OnboardingGate (29)`.
* **Profile target:** header with big orb + editable assistant name; Tone as segmented; Custom instructions as a
  multi-line card with character counter + dirty state (Save/Revert); About you card; **Orb theme picker**
  (`ThemeSwatch`) — add the new **Cronos Blue** swatch (it is first in `OrbThemes.ALL`) and make sure labels fit.
* **Onboarding target:** full-screen `AmbientBackdrop`, one glass card per step (Welcome · Identity · Brain · Voice ·
  Linux · Permissions · Backup · Finish), page-dots progress, big blue Continue, quiet "Skip for now", Back.
  Keep all logic (ggufChecker, device checks). First-run default orb = Cronos Blue.
* **Acceptance:** gate overlay still blocks until finished; works with font scale 200%.

### [x] Step 9 — System surfaces & resources (DONE — see §6)
* **Files:** `overlay/OverlayPanel.kt` (glow uses `CognosColors.Red` → switch to orb-theme/Accent), `CognosBubbleService`,
  `CognosWidgetProvider`, `CognosTileService`, `AssistActivity`, `CognosVoiceInteractionService`, notification styling,
  `res/values/themes.xml` (+`values-v31`; windowBackground/system bars `#000000` → `#07080A`), splash, launcher icon
  colours (`ic_launcher_colors.xml`, `ic_launcher_foreground.xml` red → blue), widget layout, shortcuts.
* **Acceptance:** no red brand colour left except recording/destructive/badge; assist overlay uses glass-style panel
  (translucent dark + hairline) consistent with the app.

### [~] Step 10 — Chat deep polish (implementation present; APK/emulator pass; full Android gates pending)
* **Files:** `ui/chat/ChatScreen.kt`, `ChatBubbles.kt`, `ChatComposer.kt`, `ChatTray.kt`,
  `ChatBlocks.kt`, `Markdown.kt`, `ChatViewModel.kt`; `ui/shell/AppShell.kt`.
* **Implemented:** content cards for existing structured answer blocks; Markdown code labels/copy and pipe tables;
  compact glass long-press actions (Copy, Regenerate, React, Select text); in-chat search; haptics; selectable
  message text; attachment chips with local image thumbnails; 600dp list-detail layout with a 360dp Chats pane.
* **Preserved:** streaming/typing indicator, orb, empty-state suggestions, day separators, scroll-to-latest,
  existing task composer and server action behaviour. No new chat rename/delete API or UI.
* **Acceptance:** no legacy `GlassSurface` in the chat renderers and source split into
  `ChatScreen/ChatComposer/ChatBubbles/ChatTray`; debug APK assembly and emulator install/launch passed.
  Dedicated lint/unit-test/assemble CI and physical-device/accessibility verification remain.
* **Only if the Go side is extended:** chat rename/delete (needs new `PATCH/DELETE /api/v1/sessions/{id}`); otherwise don't add UI.

### [ ] Step 11 — Cleanup, QA, release
* Delete dead code: `GlassTab/GlassTabBar`, old shell morph remnants (`CoachMarks`, unused imports), legacy
  `GlassSurface`/`SmoothShape` usages (migrate callers to `glass()`/`RoundedCornerShape`), `QuietRows` if unused.
* Quality: TalkBack pass on every screen; font scale 1.3/2.0; landscape; RTL smoke; API 27–30 look (no blur);
  dark-only is intentional; performance check of blur on scrolling lists (profile with system trace; lower `Panel`
  blur to 28dp if jank); battery check of Chats preview fan-out (`ChatsViewModel` fetches episodes for ≤60 sessions —
  if slow, add a server `last_message`/`title` field or cache previews in memory).
* Tests: add Compose UI tests for Chats list filtering, Settings dirty-state field, Agent approval card actions;
  keep `OrbThemesTest/OrbTest/ReleasePassTest/CognosApiTest/SeamlessMotionTest` green.
* Docs: update `AGENTS.md` + `AI-HANDOFF.md` (UI section: glass system, shell, routes, kit), bump version, update this file to "DONE".

---------------------------------------------------------------------------------------------------
## 8. UX improvement backlog (apply opportunistically inside the step that touches the screen)
* Every list: pull-to-refresh, empty state with one clear action, error state with Retry.
* Every destructive action: confirm; every successful write: toast; every failure: honest message with the reason.
* Forms: dirty state, IME Done = save, disable Save while busy, show progress.
* Long-running work (downloads, re-embed, backups): determinate/indeterminate progress + survive leaving the screen.
* Consistent time display via `relativeTime`. Consistent status pills (`StatusPill`).
* Never block the main thread; no network in composition.
* Keep `semantics` descriptive (state included: "selected", "recording", "N waiting").

---------------------------------------------------------------------------------------------------
## 9. Unverified assumptions / first things to fix at first build
1. **Nothing in steps 1–4 has been compiled.** Expect a few compile errors; fix minimally, don't redesign.
2. **Haze 1.7.2 API** (`hazeSource`, `hazeEffect(state){ blurRadius; backgroundColor; tints; noiseFactor }`, `HazeTint`,
   `rememberHazeState`) written from the 1.x API; if a name differs, adjust only `Glass.kt`.
3. `GraphicsLayer`/Haze nesting: if blur looks wrong in a screen that has its own glass inside the shell's source,
   remove `glassSource` from the shell root for that route (shell source only feeds the shell top bar).
4. Run-status strings in `AgentScreen.toneOf` are guessed (contains done/fail/run/…). Check real statuses from the daemon.
5. Types assumed for `PendingDecision.kind`, `SkillLifecycle.name/state`, `SnapshotsResponse.snapshots[].id` (used via string
   templates/`toString()` to stay safe); confirm they compile.
6. `ChatsViewModel` N+1 session preview fetch (see Step 11).
7. Original `CognosService` GenieX bridge/receivers/heartbeat were lost; only helper API + daemon start restored.
8. `.polydev/backups` were excluded from the source zip (size); not needed for the build.
9. **Step 6 assumptions to confirm at first build:** `SwipeToDismissBox`/`rememberSwipeToDismissBoxState` (material3 1.4: `dismissDirection`, content/background are `RowScope`
   lambdas); `Modifier.animateItem()` (foundation ≥1.7); `KeyboardOptions(autoCorrectEnabled=)`; `ScrollableState.scrollBy` import
   (`androidx.compose.foundation.gestures.scrollBy`); `FlowRow` (`ExperimentalLayoutApi`); icons `SmartToy, Bolt, Favorite, Snooze, ContentCopy,
   ExpandLess/More, ArrowUpward/Downward, Add` (material-icons-extended).
10. Inbox `kind` values and automation `last_status` / fire `status` strings are guessed (icon + `fireTone` heuristics). Confirm real values from the daemon.
11. `LinuxSessionResponse.sessions` assumes `action=list` items have the same `{name, mode, last_used}` fields as `session` (Go `SessionInfo` does).
12. Snooze duration is fixed at 60 min (unchanged from before); `done` is what the old "Open" button sent.

13. **Step 7 assumptions to confirm at first build:** `PullToRefreshBox` (material3 1.4); `FlowRow` in `ModelCard` (`ExperimentalLayoutApi`); icon names `Key, Memory, AutoAwesome, ContentPaste, Language, Settings` (material-icons-extended);
    `import ...outlined.Settings as SettingsIcon` alias beside `android.provider.Settings` in MoreScreen; `items(count, key){}` in `LazyColumn`; `TextField(minLines/maxLines)`.
14. Download job status strings are guessed (`downloading|queued|verifying|installing|running|pending` = active; `done|complete|completed|installed|success` = done; `error|failed` = failed; `cancelled|paused` = resumable). Confirm against `internal/download`.
15. "Loaded" pill compares `onboarding.loaded_model_id` with the catalog item id; if the daemon reports a different id shape (e.g. `file:<sha>-<name>`), models will show Downloaded instead of Loaded.
16. `DocumentInfo.source_type` values (`file|url|paste|…`) are guessed for the type tile/label; unknown values fall back to a generic document tile.

17. **Step 8 assumptions:** `Segmented(selected = null)` renders no selection (String?); `FlowRow` in `OrbThemePicker`; `WindowInsets.systemBars.union(WindowInsets.ime)` in onboarding; `TextStyle.merge`/`titleLarge.merge(TextStyle(textAlign=Center))` for the centred name field; `rememberSaveable { mutableStateOf(0) }` for the step.
18. Onboarding gate: `BackHandler` inside the overlay consumes system back while step>0 only; at step 0 back falls through to the app underneath — verify it can't leave the gate in a weird state on first run.

---------------------------------------------------------------------------------------------------
## 10. How to deliver a step
1. Implement; keep diffs scoped to the step's files + the shell route list.
2. Run gates (§0.6). If you cannot run them, say so explicitly and list what to verify.
3. Update §6 (log) and §7 (check the box) in this file.
4. Produce the **full source zip** (`cronos-full-stepN.zip`, excluding `build/`, `.gradle/`, `.polydev/backups/`).
5. Final message: what changed (UI + UX), what to verify on device, what's next.

18. **Step 9 assumptions:** `<monochrome>` in adaptive icon needs AGP ≥ 8.0 (OK); `R.drawable.ic_stat_cronos` resolved from `com.cognos` package; `isAllCaps`/`stateListAnimator` on platform `Button`;
    `OutlinedTextFieldDefaults.colors(focusedBorderColor, unfocusedBorderColor, cursorColor)` (material3 1.4); `Modifier.border(Dp, Brush, Shape)`; `SmoothShape` accepted by `border`; widget `android:minHeight` on TextView.
19. **Step 10 assumptions to verify:** the Markdown table renderer handles pipe tables with a header/separator row; local
    image previews depend on the temporary attachment file still existing; client-side find-in-chat only filters messages
    currently loaded in the thread; the expanded two-pane threshold uses `smallestScreenWidthDp >= 600`.

// Vault & Settings deck: ingestion (file/paste/URL), provider & key manager,
// routing/thermal/budget policies, jobs, diagnostics.
import { del, get, getToken, patch, post } from '../api';
import { el, fmtBytes } from '../util';
import { mountVaultV4 } from './v4sections';
import { mountCronosPanel } from './cronos';

export class VaultView {
  root: HTMLElement;
  private provBox: HTMLElement;
  private healthBox: HTMLElement;
  private redactOut: HTMLElement;
  private jobsBox: HTMLElement;
  private diagBox: HTMLElement;
  private ecoBox: HTMLElement;
  private deviceBox: HTMLElement;
  private readyBox: HTMLElement;
  private integBox: HTMLElement;
  private ingestOut: HTMLElement;
  private searchBox!: HTMLElement;

  constructor() {
    this.root = el('section', 'view');
    this.root.append(el('h2', 'sec', 'Ingest into memory vault'));

    const dz = el('div', 'dropzone', 'Drop a file here — or tap to browse (≤25 MB). Text, Markdown, code, JSON and CSV chunk automatically.');
    const fileIn = document.createElement('input');
    fileIn.type = 'file';
    fileIn.style.display = 'none';
    dz.addEventListener('click', () => fileIn.click());
    const drag = (on: boolean) => dz.classList.toggle('over', on);
    dz.addEventListener('dragover', (e) => { e.preventDefault(); drag(true); });
    dz.addEventListener('dragleave', () => drag(false));
    dz.addEventListener('drop', (e) => {
      e.preventDefault(); drag(false);
      const f = e.dataTransfer?.files?.[0];
      if (f) void this.uploadFile(f);
    });
    fileIn.addEventListener('change', () => {
      const f = fileIn.files?.[0];
      if (f) void this.uploadFile(f);
      fileIn.value = '';
    });
    this.root.append(dz, fileIn);

    const title = document.createElement('input');
    title.className = 'field';
    title.placeholder = 'Paste title (optional)';
    title.style.marginTop = '10px';
    const area = document.createElement('textarea');
    area.className = 'field';
    area.placeholder = '…or paste text to ingest';
    area.style.marginTop = '8px';
    const pasteBtn = el('button', 'btn primary', 'Ingest paste') as HTMLButtonElement;
    pasteBtn.style.marginTop = '8px';
    pasteBtn.addEventListener('click', async () => {
      const text = area.value.trim();
      if (!text) { window.alert('paste some text first'); return; }
      try {
        const r = await post('/api/v1/ingest', { title: title.value || 'paste', text, kind: 'paste' });
        area.value = '';
        this.showIngest(`Ingested ${r.chunks} chunks.`);
      } catch (e: any) { this.showIngest(e.message, true); }
    });
    const row = el('div', 'row');
    row.style.marginTop = '8px';
    const urlIn = document.createElement('input');
    urlIn.className = 'field';
    urlIn.placeholder = 'https://… URL to fetch + ingest';
    urlIn.inputMode = 'url';
    const urlBtn = el('button', 'btn', 'Fetch') as HTMLButtonElement;
    urlBtn.addEventListener('click', async () => {
      const url = urlIn.value.trim();
      if (!url) return;
      this.showIngest(`Fetching ${url}…`);
      try {
        const r = await post('/api/v1/ingest/url', { url });
        this.showIngest(`Ingested ${r.chunks} chunks from ${url}.`);
      } catch (e: any) { this.showIngest(e.message, true); }
    });
    row.append(urlIn, urlBtn);
    this.ingestOut = el('div', 'card mono dim', '');
    this.ingestOut.style.display = 'none';
    this.ingestOut.style.whiteSpace = 'pre-wrap';
    this.root.append(title, area, pasteBtn, row, this.ingestOut);

    this.root.append(el('h2', 'sec', 'Inference providers'));
    // Self-update card (v3)
    const upd = el('div', 'card');
    upd.id = 'update-box';
    upd.append(el('h3', '', 'App update'));
    const updStatus = el('div', 'mono', 'checking version…');
    upd.append(updStatus);
    const updRow = el('div', 'row');
    updRow.style.marginTop = '8px';
    const updCheck = el('button', 'btn small', 'Check for updates') as HTMLButtonElement;
    const updStage = el('button', 'btn small primary', 'Download + stage update') as HTMLButtonElement;
    const updOut = el('div', 'mono dim');
    updOut.style.whiteSpace = 'pre-wrap';
    updOut.style.wordBreak = 'break-word';
    const refreshUpd = async () => {
      try {
        const st = await get('/api/v1/update/status');
        updStatus.textContent = `running: ${st.current}${st.staged ? ' · UPDATE STAGED — restart cognos to apply' : ''}`;
      } catch { updStatus.textContent = 'update status unavailable'; }
    };
    updCheck.addEventListener('click', async () => {
      updOut.textContent = 'checking GitHub releases…';
      try {
        const r = await get('/api/v1/update/check');
        updOut.textContent = r.error
          ? `⚠ ${r.error}`
          : r.update_available
            ? `⬆ ${r.latest} available${r.asset ? ' (' + r.asset.name + ')' : ''}\n${(r.notes || '').slice(0, 600)}`
            : `✓ you're on the latest (${r.current})`;
      } catch (e: any) { updOut.textContent = e.message; }
    });
    updStage.addEventListener('click', async () => {
      if (!window.confirm('Download the update, verify its SHA-256 (when published), and stage it? Restart cognos afterwards to apply.')) return;
      updOut.textContent = 'downloading update…';
      try {
        const r = await post('/api/v1/update/stage', {});
        updOut.textContent = r.staged === false
          ? `nothing to do: ${r.reason || ''}`
          : `✓ staged ${r.release_tag} (${r.verified}) at ${r.staged_path}\nRestart cognos to apply — the previous binary is kept as .bak for rollback.`;
        void refreshUpd();
      } catch (e: any) { updOut.textContent = e.message; }
    });
    updRow.append(updCheck, updStage);
    upd.append(updRow, updOut);
    this.root.append(upd);
    void refreshUpd();

    this.provBox = el('div', 'card');
    this.provBox.append(el('div', 'dim', 'Loading providers…'));
    this.root.append(this.provBox);
    const addP = el('button', 'btn primary', '+ Add provider') as HTMLButtonElement;
    addP.style.marginBottom = '6px';
    addP.addEventListener('click', () => this.providerForm());
    this.root.append(addP);

    // Provider intelligence (Tier 2): health ledger, breaker, cost, key pools.
    this.root.append(el('h2', 'sec', 'Provider health & cost'));
    this.healthBox = el('div', 'card');
    this.healthBox.append(el('div', 'dim', 'Loading health…'));
    this.root.append(this.healthBox);
    const healthRow = el('div', 'row');
    healthRow.style.marginTop = '8px';
    const probeBtn = el('button', 'btn small', 'Probe all providers') as HTMLButtonElement;
    probeBtn.addEventListener('click', async () => {
      try { await post('/api/v1/providers/health/probe', {}); void this.refreshHealth(); }
      catch (e: any) { window.alert(e.message); }
    });
    const encBtn = el('button', 'btn small', 'Encrypted backup (passphrase)') as HTMLButtonElement;
    encBtn.title = 'Downloads an AES-256-GCM encrypted vault backup (.enc)';
    encBtn.addEventListener('click', () => this.downloadEncryptedBackup());
    const redactBtn = el('button', 'btn small', 'Redaction preview…') as HTMLButtonElement;
    redactBtn.addEventListener('click', () => this.redactPreview());
    healthRow.append(probeBtn, encBtn, redactBtn);
    this.root.append(healthRow);
    this.redactOut = el('div', 'card mono dim', '');
    this.redactOut.style.display = 'none';
    this.redactOut.style.whiteSpace = 'pre-wrap';
    this.redactOut.style.wordBreak = 'break-word';
    this.root.append(this.redactOut);

    this.root.append(el('h2', 'sec', 'Routing & budgets'));
    const pol = el('div', 'card');
    pol.id = 'policy-box';
    pol.append(el('div', 'dim', 'Loading settings…'));
    this.root.append(pol);

    this.root.append(el('h2', 'sec', 'Background jobs'));
    this.jobsBox = el('div', 'card');
    this.jobsBox.append(el('div', 'dim', 'Loading jobs…'));
    this.root.append(this.jobsBox);

    // v3.1 interop: OpenAI-compat, A2A-lite, MCP-serve.
    this.root.append(el('h2', 'sec', 'Agent ecosystem (interop)'));
    const interop = el('div', 'card');
    interop.append(el('div', 'dim',
      'External agents can use cognos as a memory-aware provider. Base URL = this daemon (loopback, or LAN with COGNOS_LAN=1 + pairing).'));
    const rows = el('div', 'mono dim');
    rows.style.whiteSpace = 'pre-wrap';
    rows.style.marginTop = '6px';
    rows.textContent =
      'OpenAI-compatible:  POST /v1/chat/completions (stream ✓) · GET /v1/models · POST /v1/embeddings\n' +
      'A2A-lite:          POST /a2a (tasks/send, tasks/get) · card at /.well-known/agent.json\n' +
      'MCP server mode:   cognos mcp-serve -data <dir>   (stdio: memory_search, facts, device_info, run_goal)\n' +
      'Skills:            GET /api/v1/skills/export/<name> · POST /api/v1/skills/import (SKILL.md)\n' +
      'Share target:      POST /api/v1/share/ingest  (Android "Share to cognos", or curl)';
    interop.append(rows);
    const copyRow = el('div', 'row');
    copyRow.style.marginTop = '8px';
    const copyBtn = el('button', 'btn small', 'Copy OpenAI config') as HTMLButtonElement;
    copyBtn.addEventListener('click', async () => {
      const host = location.origin;
      const cfg = JSON.stringify({
        provider: 'cognos', baseURL: host + '/v1',
        note: 'Authorization: Bearer <cognos token>; model "cognos-memory" packs graph+RAG+cross-chat recall',
      }, null, 2);
      try { await navigator.clipboard.writeText(cfg); window.alert('OpenAI-compatible config copied.'); }
      catch { window.alert(cfg); }
    });
    const cardBtn = el('button', 'btn small', 'Open agent card') as HTMLButtonElement;
    cardBtn.addEventListener('click', () => window.open('/.well-known/agent.json', '_blank'));
    copyRow.append(copyBtn, cardBtn);
    interop.append(copyRow);
    this.root.append(interop);

    // v3.2 Eco Sentinel: brain sleep states + tool tiers + catch-up.
    this.root.append(el('h2', 'sec', 'Eco Sentinel'));
    this.ecoBox = el('div', 'card');
    this.root.append(this.ecoBox);

    // v3.3 Android device: wrapper bridge + pushed signals + grants.
    this.root.append(el('h2', 'sec', 'Android device'));
    this.deviceBox = el('div', 'card');
    this.root.append(this.deviceBox);

    // v3.4 Setup & readiness + redacted diagnostics export.
    this.root.append(el('h2', 'sec', 'Setup & readiness'));
    this.readyBox = el('div', 'card');
    this.readyBox.append(el('div', 'dim', 'Loading readiness…'));
    this.root.append(this.readyBox);
    const readyRow = el('div', 'row');
    readyRow.style.marginTop = '8px';
    const copyDiag = el('button', 'btn small', 'Copy diagnostics') as HTMLButtonElement;
    copyDiag.addEventListener('click', () => void this.copyDiagnostics());
    const dlDiag = el('button', 'btn small', 'Download diagnostics') as HTMLButtonElement;
    dlDiag.addEventListener('click', () => void this.downloadDiagnostics());
    const diagOut = el('div', 'dim mono', '');
    diagOut.id = 'diag-export-out';
    diagOut.style.whiteSpace = 'pre-wrap';
    readyRow.append(copyDiag, dlDiag);
    this.root.append(readyRow, diagOut);

    // v3.5 Integrations: what is connected, at a glance.
    this.root.append(el('h2', 'sec', 'Integrations'));
    this.integBox = el('div', 'card');
    this.integBox.append(el('div', 'dim', 'Loading integrations…'));
    this.root.append(this.integBox);

    this.root.append(el('h2', 'sec', 'Diagnostics'));
    this.diagBox = el('div', 'card');
    this.root.append(this.diagBox);

    // v3.9 search debug (read-only): embedder mode, tag warning, traces.
    this.root.append(el('h2', 'sec', 'Search debug'));
    this.searchBox = el('div', 'card');
    this.searchBox.append(el('div', 'dim', 'Embedder mode · active tag · packing traces (read-only).'));
    const searchProbeBtn = el('button', 'btn small', 'Probe search') as HTMLButtonElement;
    searchProbeBtn.addEventListener('click', () => void this.refreshSearch());
    this.searchBox.append(searchProbeBtn);
    this.root.append(this.searchBox);
  }

  /** v3.9: read-only search diagnostics from /api/v1/search/debug. */
  async refreshSearch(): Promise<void> {
    const box = this.searchBox;
    if (!box) return;
    try {
      const sd: any = await get('/api/v1/search/debug?q=calibration');
      const tags = Object.entries(sd.tags || {}).map(([k, v]: any) => `${k || '(none)'} ×${v}`).join(', ') || '—';
      const ann = sd.ann || {};
      box.append(el('div', 'dim mono',
        `embedder_mode=${sd.embedder_mode || '?'} · active_tag=${sd.active_tag || '(none)'} · tags: ${tags}` +
        ` · ANN clusters=${ann.clusters ?? '?'} vectors=${ann.vectors ?? '?'} probe=${ann.probe_default ?? '?'}`));
      if (sd.warning) box.append(el('div', 'dim', '⚠ ' + sd.warning));
      const ta = sd.trace_avg || {};
      const secs = Object.entries(ta.sections || {}).slice(0, 6)
        .map(([k, v]: any) => `${k} ~${Math.round(v.avg_tokens || 0)}tok`).join(' · ');
      if (secs) box.append(el('div', 'dim mono', `Packing traces (${ta.samples ?? 0} samples): ${secs}`));
    } catch {
      box.append(el('div', 'dim', 'Search debug unavailable.'));
    }
  }

  mount(): void {
    void this.refreshProviders();
    void this.refreshHealth();
    void this.refreshPolicy();
    void this.refreshJobs();
    void this.refreshDiag();
    void this.refreshEco();
    void this.refreshDevice();
    void this.refreshReadiness();
    void this.refreshIntegrations();
    void this.refreshSearch();
    // v4 hardware tiers (mount-once).
    if (!this.root.querySelector('[data-v4-hardware]')) {
      const wrap = el('div', '');
      wrap.setAttribute('data-v4-hardware', '1');
      this.root.append(wrap);
      mountVaultV4(wrap);
    }
    // Cronos Stage 11 panel (mount-once).
    if (!this.root.querySelector('[data-cronos-panel]')) {
      const wrap = el('div', '');
      wrap.setAttribute('data-cronos-panel', '1');
      this.root.append(wrap);
      mountCronosPanel(wrap);
    }
  }

  /** v3.5: connections at a glance (bridge, providers, MCP, skills, voice…). */
  async refreshIntegrations(): Promise<void> {
    const box = this.integBox;
    if (!box) return;
    try {
      const r: any = await get('/api/v1/integrations');
      box.innerHTML = '';
      const glyph: Record<string, string> = { ok: '✓', degraded: '⚠', unknown: '?', not_configured: '○' };
      const label: Record<string, string> = { ok: 'connected', degraded: 'needs attention', unknown: 'unknown', not_configured: 'not set up' };
      for (const it of r.items || []) {
        const row = el('div', 'kv');
        row.append(
          el('span', 'k', `${glyph[it.status] || '?'} ${it.id}`),
          el('span', 'v', `${label[it.status] || it.status} — ${it.summary}`),
        );
        box.append(row);
        if (it.next) box.append(el('div', 'dim', `→ ${it.next}`));
      }
      if (!(r.items || []).length) box.textContent = 'No integrations reported.';
    } catch {
      box.textContent = 'Integrations unavailable.';
    }
  }

  /** v3.4: truthful per-subsystem readiness (ok/degraded/unknown/not_configured). */
  async refreshReadiness(): Promise<void> {
    const box = this.readyBox;
    if (!box) return;
    try {
      const r: any = await get('/api/v1/readiness');
      box.innerHTML = '';
      const glyph: Record<string, string> = {
        ok: '✓', degraded: '⚠', unknown: '?', not_configured: '○',
      };
      const label: Record<string, string> = {
        ok: 'ready', degraded: 'needs attention', unknown: 'unknown', not_configured: 'not set up',
      };
      for (const it of r.items || []) {
        const row = el('div', 'kv');
        row.append(
          el('span', 'k', `${glyph[it.status] || '?'} ${it.id}`),
          el('span', 'v', `${label[it.status] || it.status} — ${it.summary}`),
        );
        box.append(row);
        if (it.next) box.append(el('div', 'dim', `→ ${it.next}`));
      }
      box.append(el('div', 'dim', 'Status comes from live checks: unknown means cognos cannot tell from here, not that it is broken.'));
    } catch {
      box.textContent = 'Readiness unavailable.';
    }
  }

  private async fetchDiagnosticsText(): Promise<string> {
    const d: any = await get('/api/v1/diagnostics');
    return JSON.stringify(d, null, 2);
  }

  private diagNote(msg: string): void {
    const n = document.getElementById('diag-export-out');
    if (n) n.textContent = msg;
  }

  async copyDiagnostics(): Promise<void> {
    try {
      const text = await this.fetchDiagnosticsText();
      await navigator.clipboard.writeText(text);
      this.diagNote('✓ Redacted diagnostics copied. It contains counts and statuses only — no keys, tokens, or message text.');
    } catch (e: any) {
      this.diagNote('Copy failed: ' + (e?.message || e));
    }
  }

  async downloadDiagnostics(): Promise<void> {
    try {
      const text = await this.fetchDiagnosticsText();
      const blob = new Blob([text], { type: 'application/json' });
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = 'cognos-diagnostics.json';
      document.body.append(a);
      a.click();
      a.remove();
      URL.revokeObjectURL(url);
      this.diagNote('✓ Downloaded cognos-diagnostics.json (redacted).');
    } catch (e: any) {
      this.diagNote('Download failed: ' + (e?.message || e));
    }
  }

  async refreshEco(): Promise<void> {
    const box = (this as any).ecoBox as HTMLElement | undefined;
    if (!box) return;
    try {
      const st: any = await get('/api/v1/eco');
      box.innerHTML = '';
      const stateLabel = st.state === 'sentinel' ? '🌿 Quiet (sentinel)' : st.state === 'catching_up' ? '🔋 Catching up' : '⚡ Active';
      const head = el('div', 'kv');
      head.append(el('span', 'k', 'state'), el('span', 'v', `${stateLabel} · mode ${st.mode}`));
      const bat = el('div', 'kv');
      bat.append(el('span', 'k', 'power'), el('span', 'v', st.battery_known ? `${st.battery_pct}%${st.charging ? ' · charging' : ''}` : st.charging ? 'charging (level unknown)' : 'unknown'));
      const idle = el('div', 'kv');
      idle.append(el('span', 'k', 'idle'), el('span', 'v', `${Math.round(st.idle_min || 0)}m`));
      const def = el('div', 'kv');
      def.append(el('span', 'k', 'deferred'), el('span', 'v', `${st.deferred_jobs} jobs · ${st.pending_episodes} episodes · ${st.pending_charging_tasks || 0} plug-in tasks`));
      const cons = el('div', 'kv');
      cons.append(el('span', 'k', 'consolidation'), el('span', 'v', st.consolidation_running ? 'running' : 'paused (sentinel)'));
      box.append(head, bat, idle, def, cons);
      const sg = st.signals || {};
      const sgRow = el('div', 'kv');
      const sgText = !sg.present ? 'no wrapper reading yet'
        : !sg.fresh ? `stale (${sg.screen_age || '?'} old) — ignored`
        : `${sg.screen_on ? '📱 screen on' : '🌙 screen off'} · ${sg.screen_age || 'fresh'}`;
      sgRow.append(el('span', 'k', 'screen'), el('span', 'v', sgText));
      box.append(sgRow);
      if ((st.reasons || []).length) {
        box.append(el('div', 'dim mono', 'why: ' + st.reasons.join(' · ')));
      }
      if (st.last_catch_up_at) {
        box.append(el('div', 'dim mono', 'last catch-up: ' + st.last_catch_up_at));
      }
      const hot = el('div', 'dim mono', 'hot tools: ' + ((st.hot_tools || []).join(', ') || '—'));
      const cold = el('div', 'dim mono', 'cold tools (deferred in sentinel): shell/linux/forged/MCP/skills/downloads/inference');
      box.append(hot, cold);
      const row = el('div', 'row');
      row.style.marginTop = '8px';
      for (const m of ['auto', 'always_on', 'quiet']) {
        const b = el('button', 'btn small' + (st.mode === m ? ' primary' : ''), m === 'auto' ? 'Auto' : m === 'quiet' ? '🌿 Quiet' : '⚡ Always on') as HTMLButtonElement;
        b.addEventListener('click', async () => {
          try { await post('/api/v1/eco', { mode: m }); await this.refreshEco(); }
          catch (e: any) { window.alert(e?.message || e); }
        });
        row.append(b);
      }
      const cu = el('button', 'btn small', '🔋 Run catch-up now') as HTMLButtonElement;
      cu.addEventListener('click', async () => {
        try { const r: any = await post('/api/v1/eco', { catch_up: true }); box.append(el('div', 'dim', `catch-up done · state ${r.state}`)); await this.refreshEco(); }
        catch (e: any) { window.alert(e?.message || e); }
      });
      row.append(cu);
      box.append(row);

      // v3.6 quiet hours editor (auto mode only; manual modes win).
      try {
        const qh: any = await get('/api/v1/eco/quiet-hours');
        const qRow = el('div', 'row');
        qRow.style.marginTop = '8px';
        const en = el('label', '', 'Quiet hours ') as HTMLLabelElement;
        const cb = document.createElement('input');
        cb.type = 'checkbox';
        cb.checked = !!qh.enabled;
        const startIn = document.createElement('input');
        startIn.type = 'time';
        startIn.className = 'field';
        startIn.value = qh.start || '21:30';
        const endIn = document.createElement('input');
        endIn.type = 'time';
        endIn.className = 'field';
        endIn.value = qh.end || '07:00';
        const saveQ = el('button', 'btn small', 'Save quiet hours') as HTMLButtonElement;
        saveQ.addEventListener('click', async () => {
          try {
            const r: any = await post('/api/v1/eco/quiet-hours', { enabled: cb.checked, start: startIn.value, end: endIn.value });
            box.append(el('div', 'dim', r.active_now ? '🌙 Quiet hours are active now.' : 'Quiet hours saved.'));
          } catch (e: any) { window.alert(e?.message || e); }
        });
        en.append(cb);
        qRow.append(en, startIn, endIn, saveQ);
        box.append(qRow);
        box.append(el('div', 'dim mono', `quiet window ${qh.start || '21:30'}–${qh.end || '07:00'}${qh.active_now ? ' · ACTIVE NOW (auto → sentinel)' : qh.enabled ? ' · inactive now' : ' · disabled'}`));
      } catch { /* quiet hours editor optional */ }

      box.append(el('div', 'dim', 'Sentinel strips heavy work: cold tools denied (queued for catch-up), consolidation paused, medium/heavy jobs deferred. Cheap listeners (notify, timers, calendar) keep running.'));
      box.append(el('div', 'dim mono', 'Digest trust rule: summaries can be wrong — the receipt lines above them are the record. Nudge sensitivity/budget live in Memory → Capture & retention.'));
    } catch {
      box.textContent = 'Eco status unavailable.';
    }
  }

  /** v3.3: Android wrapper bridge + pushed signals + grant status. */
  async refreshDevice(): Promise<void> {
    const box = this.deviceBox;
    if (!box) return;
    box.innerHTML = '';
    let bridge: any = null;
    try { bridge = await get('/api/v1/bridge/status'); } catch { /* handled below */ }
    let sig: any = null;
    try { sig = await get('/api/v1/device/signals'); } catch { /* handled below */ }
    const alive = !!bridge?.available;
    const d = bridge?.detail || {};
    const row = (k: string, v: string) => {
      const r = el('div', 'kv');
      r.append(el('span', 'k', k), el('span', 'v', v));
      return r;
    };
    box.append(row('bridge', alive ? 'alive (foreground service)' : 'not reachable — open the cognos Android app'));
    if (alive) {
      box.append(row('screen', d.screen_on ? 'on' : 'off'));
      box.append(row('power', `${d.battery_pct >= 0 ? d.battery_pct + '%' : 'unknown'}${d.charging ? ' · charging' : ''}`));
      box.append(row('notification access', d.notif_access ? 'granted ✓' : 'not granted (open wrapper → Set up)'));
      box.append(row('battery exempt', d.battery_opt_exempt ? 'yes ✓' : 'no — OEM may kill the bridge'));
      // v3.6/v3.7 assistant rows: positively reported fields only.
      const da = (d as any).default_assistant;
      const roleHeld = (d as any).assistant_role_held;
      const testRes = (d as any).assist_test_last_result;
      const daPkg = (d as any).default_assistant_pkg;
      const assistText = da === true || roleHeld === true
        ? 'cognos is the default assistant ✓'
        : da === false || roleHeld === false
          ? `not default${daPkg ? ' (default: ' + daPkg + ')' : ''} — Settings → Default apps → Digital assistant app`
          : 'unknown — make cognos your Digital assistant app (Settings → Default apps)';
      box.append(row('assistant', assistText));
      if (testRes) box.append(row('assistant test', String(testRes) + ' — long-press behavior still depends on your phone maker'));
      box.append(el('div', 'dim', 'Samsung side key may still open Bixby (Settings → Advanced features → Side key). Fallbacks that always work: “Ask cognos” Quick Settings tile, home-screen widget, cognos://assist.'));
    }
    if (sig) {
      const txt = !sig.known ? 'no reading yet (wrapper must push once)'
        : !sig.fresh ? `stale (updated ${sig.updated_at})`
        : `${sig.screen_on ? 'screen on' : 'screen off'} · ${sig.charging ? 'charging' : 'discharging'} · battery ${sig.battery_pct >= 0 ? sig.battery_pct + '%' : '?'}`;
      box.append(row('last signals', txt));
    }
    box.append(el('div', 'dim', 'The foreground service keeps the bridge alive in the background and pushes screen/charging/battery to Eco Sentinel. OEM battery managers can still reap it — exempt cognos from battery optimization in the wrapper to be safe.'));
  }

  async refreshHealth(): Promise<void> {
    if (!this.healthBox) return;
    try {
      const rows: any[] = await get('/api/v1/providers/health');
      this.healthBox.innerHTML = '';
      if (!rows.length) {
        this.healthBox.append(el('div', 'dim', 'No providers configured yet.'));
        return;
      }
      for (const h of rows) {
        const pct = Math.round((h.success_rate || 0) * 100);
        const breaker = h.breaker_open ? ' ⛔ breaker open' : '';
        const cost = h.est_cost_usd > 0 ? ` · est $${h.est_cost_usd.toFixed(4)}` : '';
        const keys = h.key_pool_size > 0 ? ` · keys: ${(h.key_pool_masked || []).join(', ')}` : '';
        this.healthBox.append(el('div', 'mono', `${h.name} (${h.kind}): ${pct}% ok · ${Math.round(h.latency_ewma_ms || 0)}ms · ${h.calls} calls${breaker}${cost}${keys}`));
        if (h.last_error) {
          this.healthBox.append(el('div', 'err mono', `  last: ${h.last_error}`));
        }
      }
    } catch (e: any) {
      this.healthBox.innerHTML = '';
      this.healthBox.append(el('div', 'dim', 'health unavailable: ' + e.message));
    }
  }

  private downloadEncryptedBackup(): void {
    const pass = window.prompt('Backup passphrase (min 8 chars — you will need it to restore):');
    if (!pass || pass.length < 8) { window.alert('passphrase too short'); return; }
    const a = document.createElement('a');
    a.href = `/api/v1/backup?encrypted=1&passphrase=${encodeURIComponent(pass)}`;
    a.download = 'cognos-backup.enc';
    const tok = getToken();
    if (tok) {
      // Token-gated download: fetch as blob so the Authorization header rides along.
      void (async () => {
        const res = await fetch(a.href, { headers: { Authorization: `Bearer ${tok}` } });
        if (!res.ok) { window.alert('encrypted backup failed: HTTP ' + res.status); return; }
        const blob = await res.blob();
        const url = URL.createObjectURL(blob);
        a.href = url;
        a.click();
        setTimeout(() => URL.revokeObjectURL(url), 5000);
      })();
      return;
    }
    a.click();
  }

  private async redactPreview(): Promise<void> {
    const text = window.prompt('Paste text to see exactly what a cloud provider would receive (secrets masked):');
    if (!text) return;
    this.redactOut.style.display = 'block';
    try {
      const r = await post('/api/v1/privacy/redact-preview', { text });
      const hits = Object.entries(r.hits || {}).map(([k, v]) => `${k}×${v}`).join(', ') || 'no hits';
      this.redactOut.textContent = `cloud-bound payload (${hits}):\n${r.redacted}`;
    } catch (e: any) {
      this.redactOut.textContent = e.message;
    }
  }

  private showIngest(msg: string, bad = false): void {
    this.ingestOut.style.display = 'block';
    this.ingestOut.textContent = msg;
    this.ingestOut.className = `card mono ${bad ? 'err' : 'dim'}`;
  }

  private async uploadFile(f: File): Promise<void> {
    this.showIngest(`Uploading ${f.name} (${fmtBytes(f.size)})…`);
    const fd = new FormData();
    fd.append('file', f);
    try {
      const res = await fetch('/api/v1/ingest', { method: 'POST', body: fd, headers: authHeaders() });
      const j = await res.json().catch(() => ({}));
      if (!res.ok) throw new Error(j?.error?.message || `HTTP ${res.status}`);
      this.showIngest(`Ingested ${j.chunks} chunks from ${f.name}.`);
    } catch (e: any) { this.showIngest(e.message, true); }
  }

  async refreshProviders(): Promise<void> {
    this.provBox.innerHTML = '';
    let rows: any[] = [];
    try { rows = await get('/api/v1/providers'); } catch { rows = []; }
    if (!rows.length) {
      this.provBox.append(el('div', 'dim', 'No providers yet. Add a local llama.cpp endpoint (http://127.0.0.1:8080/v1) or a cloud OpenAI-compatible base URL + key. Until then cognos runs in honest heuristic mode.'));
      return;
    }
    for (const p of rows) {
      const row = el('div', 'listrow');
      const grow = el('div', 'grow');
      grow.append(el('div', 't1', `${p.name} · ${p.kind}`));
      grow.append(el('div', 't2', `${p.base_url} · key ${p.has_key ? p.api_key_masked : '(none)'} · ${(p.roles || []).join(',')} · prio ${p.priority}`));
      const probe = el('button', 'btn small', 'Probe') as HTMLButtonElement;
      probe.addEventListener('click', async () => {
        try {
          const r = await post('/api/v1/providers/probe', { provider_id: p.id });
          window.alert(r.reachable ? `Reachable. Models: ${(r.models || []).join(', ') || '(none listed)'}` : `Unreachable: ${r.error}`);
        } catch (e: any) { window.alert(e.message); }
      });
      const sw = document.createElement('label');
      sw.className = 'switch';
      const inp = document.createElement('input');
      inp.type = 'checkbox';
      inp.checked = !!p.enabled;
      inp.addEventListener('change', async () => {
        try { await patch(`/api/v1/providers/${p.id}`, { enabled: inp.checked }); }
        catch (e: any) { inp.checked = !inp.checked; window.alert(e.message); }
      });
      sw.append(inp, el('span', 'track'));
      const delb = el('button', 'iconbtn danger', '✕') as HTMLButtonElement;
      delb.addEventListener('click', async () => {
        if (!window.confirm(`Delete provider ${p.name}?`)) return;
        try { await del(`/api/v1/providers/${p.id}`); void this.refreshProviders(); }
        catch (e: any) { window.alert(e.message); }
      });
      row.append(grow, probe, sw, delb);
      this.provBox.append(row);
    }
  }

  private providerForm(): void {
    const back = el('div', 'modal-back');
    const m = el('div', 'modal');
    m.append(el('h3', '', 'Add provider'));
    const mk = (label: string, ph: string): HTMLInputElement => {
      m.append(el('label', 'lab', label));
      const i = document.createElement('input');
      i.className = 'field'; i.placeholder = ph;
      m.append(i);
      return i;
    };
    const name = mk('Name', 'e.g. llama-local or openrouter');
    const kind = mk('Kind (local | cloud)', 'auto from URL if blank');
    const url = mk('Base URL', 'http://127.0.0.1:8080/v1  or  https://openrouter.ai/api/v1');
    const key = mk('API key (stored locally, shown masked)', 'sk-… (blank for local)');
    const models = mk('Models (comma separated, optional)', 'llama3.1:8b, qwen2.5-coder');
    const roles = mk('Roles (comma separated)', 'chat, consolidation, embedding, heavy');
    const row = el('div', 'row');
    row.style.marginTop = '16px';
    const cancel = el('button', 'btn', 'Cancel') as HTMLButtonElement;
    cancel.addEventListener('click', () => back.remove());
    const save = el('button', 'btn primary', 'Save provider') as HTMLButtonElement;
    save.addEventListener('click', async () => {
      const split = (s: string) => s.split(',').map((x) => x.trim()).filter(Boolean);
      try {
        await post('/api/v1/providers', {
          name: name.value.trim(), kind: kind.value.trim() || undefined,
          base_url: url.value.trim(), api_key: key.value.trim(),
          models: split(models.value), roles: split(roles.value) || ['chat'],
          enabled: true, priority: 100, context_tokens: 8192,
        });
        back.remove();
        void this.refreshProviders();
      } catch (e: any) { window.alert(e.message); }
    });
    row.append(cancel, save);
    m.append(row);
    back.append(m);
    back.addEventListener('click', (e) => { if (e.target === back) back.remove(); });
    document.body.append(back);
  }

  async refreshPolicy(): Promise<void> {
    const box = this.root.querySelector('#policy-box') as HTMLElement | null;
    if (!box) return;
    let settings: Record<string, string> = {};
    try { settings = await get('/api/v1/settings'); } catch { settings = {}; }
    box.innerHTML = '';
    const modeNow = String(settings.routing_mode || 'auto_hybrid').replace(/"/g, '');
    box.append(el('label', 'lab', 'Routing mode'));
    const modeSel = document.createElement('select');
    modeSel.className = 'field';
    for (const [v, l] of [['auto_hybrid', 'Auto hybrid (fallback chain)'], ['local_only', 'Local only'], ['cloud_only', 'Cloud only']] as const) {
      const o = document.createElement('option'); o.value = v; o.textContent = l;
      if (v === modeNow) o.selected = true;
      modeSel.append(o);
    }
    modeSel.addEventListener('change', async () => {
      try { await post('/api/v1/settings', { routing_mode: modeSel.value }); }
      catch (e: any) { window.alert(e.message); }
    });
    box.append(modeSel);
    box.append(el('label', 'lab', 'Default context budget (tokens)'));
    const bRow = el('div', 'row');
    const bIn = document.createElement('input');
    bIn.className = 'field'; bIn.inputMode = 'numeric';
    bIn.value = String(settings.context_budget_tokens || '4096').replace(/"/g, '');
    const bSave = el('button', 'btn', 'Save') as HTMLButtonElement;
    bSave.addEventListener('click', async () => {
      try { await post('/api/v1/settings', { context_budget_tokens: bIn.value }); window.alert('Saved.'); }
      catch (e: any) { window.alert(e.message); }
    });
    bRow.append(bIn, bSave);
    box.append(bRow);
    const note = el('div', 'meta mono dim', 'Thermal policy (automatic): >55°C budget −25% · >70°C budget −50% + heavy restricted · >85°C halved. Battery ≤15% (when a bridge knows it) −25%. Every downshift is written into the turn\u2019s Context X-Ray.');
    note.style.marginTop = '10px';
    box.append(note);
  }

  async refreshJobs(): Promise<void> {
    this.jobsBox.innerHTML = '';
    let rows: any[] = [];
    try { rows = await get('/api/v1/jobs'); } catch { rows = []; }
    if (!rows.length) {
      this.jobsBox.append(el('div', 'dim', 'No jobs scheduled.'));
      return;
    }
    for (const j of rows) {
      const row = el('div', 'listrow');
      const grow = el('div', 'grow');
      grow.append(el('div', 't1', j.name));
      grow.append(el('div', 't2', `${j.schedule_kind} ${j.schedule_expr} → ${j.action} · ${j.last_status || 'never'}${j.last_error ? ' · ' + j.last_error : ''}`));
      const delb = el('button', 'iconbtn danger', '✕') as HTMLButtonElement;
      delb.addEventListener('click', async () => {
        if (!window.confirm(`Delete job ${j.name}?`)) return;
        try { await del(`/api/v1/jobs/${j.id}`); void this.refreshJobs(); }
        catch (e: any) { window.alert(e.message); }
      });
      row.append(grow, delb);
      this.jobsBox.append(row);
    }
  }

  async refreshDiag(): Promise<void> {
    this.diagBox.innerHTML = '';
    const kv = (k: string, v: string) => {
      const row = el('div', 'kv');
      row.append(el('span', 'k', k), el('span', 'v', v));
      return row;
    };
    try {
      const [h, st] = await Promise.all([get('/api/v1/health'), get('/api/v1/stats')]);
      this.diagBox.append(
        kv('daemon', h.status ? `up · ${Number(h.uptime_sec || 0).toFixed(0)}s` : '—'),
        kv('database', `${fmtBytes(st.db_bytes)} · ${st.db_path || '—'}`),
        kv('chunks indexed', String(st.chunks ?? '—')),
        kv('sessions', String(st.sessions ?? '—')),
        kv('active facts', String(st.active_facts ?? '—')),
        kv('providers', String(st.providers ?? '—')),
        kv('cartridge files', String((st.cartridges || []).length)),
        kv('embedding fallback', String(st.embedding_model || 'hash384-v1')),
        kv('bind', `${h.addr} (loopback only)`),
      );
    } catch (e: any) {
      this.diagBox.append(el('div', 'err', e.message));
    }
    const row = el('div', 'row');
    row.style.marginTop = '12px';
    const cons = el('button', 'btn', 'Consolidate now') as HTMLButtonElement;
    cons.addEventListener('click', async () => {
      try {
        const r = await post('/api/v1/consolidate', {});
        window.alert(`Consolidated ${r.processed} episodes across ${r.sessions} sessions.`);
      } catch (e: any) { window.alert(e.message); }
    });
    const tokBtn = el('button', 'btn danger', 'Reset API token') as HTMLButtonElement;
    tokBtn.addEventListener('click', () => {
      localStorage.removeItem('cognos_token');
      window.alert('Saved token cleared. Reload and paste the daemon token (data/token file or boot log).');
    });
    row.append(cons, tokBtn);
    this.diagBox.append(row);
  }
}

function authHeaders(): Record<string, string> {
  const t = localStorage.getItem('cognos_token') || '';
  return t ? { Authorization: `Bearer ${t}` } : {};
}

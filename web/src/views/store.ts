// Store deck — the in-app acquisition layer. One download (this binary)
// got the user here; models, the llama.cpp runtime, knowledge corpora and
// cloud presets are fetched from inside the app. Live progress arrives
// over /api/v1/ws/events (download_progress / download_done).
import { api, get, post, wsURL, getToken } from '../api';
import { el, fmtBytes, confirmAsync } from '../util';

interface CatalogItem {
  id: string; kind: string; name: string; description: string;
  size_bytes?: number; tier?: string; installed?: boolean;
  installed_size?: number; active_job_id?: string;
  needs_api_key?: boolean; base_url?: string; license?: string;
  params?: string;
  // v4.1 hardware tiers + measured tok/s (absent until measured).
  model_tier?: string; est_tok_s_cpu?: string;
  measured_tok_s?: { model: string; provider: string; samples: number; tok_s_median: number; tok_s_min: number; tok_s_max: number; last_measured_at: string; kind: string };
}
interface DLJob {
  id: string; item_id: string; kind: string; status: string;
  bytes_done: number; total: number; error?: string; path?: string;
}

const KIND_ICON: Record<string, string> = {
  model: '⬢', runtime: '⚙', corpus: '▤', provider_preset: '☁',
};

export class StoreView {
  root: HTMLElement;
  private listEl: HTMLElement;
  private statusEl: HTMLElement;
  private jobsEl: HTMLElement;
  private ws: WebSocket | null = null;
  private pollTimer: number | null = null;
  private catalog: CatalogItem[] = [];
  private jobs = new Map<string, DLJob>();

  constructor() {
    this.root = el('section', 'view');

    // readiness / onboarding card
    const readyCard = el('div', 'card');
    readyCard.append(el('h3', '', 'Set up local AI'));
    this.statusEl = el('div', 'dim', 'Checking environment…');
    const installBtn = el('button', 'btn primary', 'Install everything') as HTMLButtonElement;
    installBtn.style.width = '100%';
    installBtn.style.marginTop = '10px';
    installBtn.addEventListener('click', async () => {
      installBtn.disabled = true;
      installBtn.textContent = 'Starting…';
      try {
        const r = await post('/api/v1/onboarding/install', {});
        const parts = [
          r.runtime_job_id ? `runtime ${r.runtime_job_id}` : '',
          r.model_job_id ? `model ${r.model_job_id}` : '',
        ].filter(Boolean).join(' · ');
        this.statusEl.textContent = parts
          ? `Installing in the background: ${parts}. Progress below.`
          : 'Everything is already installed.';
        if (r.errors?.length) this.statusEl.append(el('div', 'err', r.errors.join('; ')));
        void this.refresh();
      } catch (e: any) {
        this.statusEl.textContent = `Install failed to start: ${e.message}`;
        installBtn.disabled = false;
        installBtn.textContent = 'Install everything';
      }
    });
    readyCard.append(this.statusEl, installBtn);
    this.root.append(readyCard);

    // downloads queue
    this.root.append(el('h2', 'sec', 'Downloads'));
    this.jobsEl = el('div');
    this.root.append(this.jobsEl);

    // catalog
    this.root.append(el('h2', 'sec', 'Catalog'));
    this.listEl = el('div');
    this.listEl.append(el('div', 'empty', 'Loading catalog…'));
    this.root.append(this.listEl);

    // your data
    this.root.append(el('h2', 'sec', 'Your data'));
    const dataCard = el('div', 'card');
    dataCard.append(el('h3', '', 'Backup & restore'));
    dataCard.append(el('div', 'dim', 'One zip holds your whole vault (memory, graph, providers, settings). Keys inside — treat the file as secret.'));
    const row = el('div', 'row');
    const dlBtn = el('button', 'btn primary', '⭳ Download backup') as HTMLButtonElement;
    dlBtn.addEventListener('click', () => this.downloadBackup());
    const fileIn = document.createElement('input');
    fileIn.type = 'file';
    fileIn.accept = '.zip,application/zip';
    fileIn.style.display = 'none';
    const upBtn = el('button', 'btn', '⭱ Restore…') as HTMLButtonElement;
    upBtn.addEventListener('click', () => fileIn.click());
    const restoreStatus = el('div', 'meta mono faint', '');
    fileIn.addEventListener('change', async () => {
      const f = fileIn.files?.[0];
      if (!f) return;
      if (!(await confirmAsync('Restore this backup? Your current vault will be replaced (kept as a pre-restore copy). Restart cognos afterwards.'))) return;
      restoreStatus.textContent = 'Uploading…';
      try {
        const fd = new FormData();
        fd.append('file', f);
        const r = await api('/api/v1/backup/import', { method: 'POST', body: fd });
        restoreStatus.textContent = r.restart_required
          ? '✓ Restored. Restart cognos to load the restored vault.'
          : '✓ Restored.';
      } catch (e: any) {
        restoreStatus.textContent = `Restore failed: ${e.message}`;
      }
      fileIn.value = '';
    });
    row.append(dlBtn, upBtn);
    dataCard.append(row, restoreStatus);
    this.root.append(dataCard);
  }

  mount(): void {
    void this.refresh();
    this.connectEvents();
    // Poll as a belt-and-braces fallback if the WS is unavailable.
    this.pollTimer = window.setInterval(() => void this.refreshJobs(), 4000);
  }

  destroy(): void {
    if (this.ws) { try { this.ws.close(); } catch { /* noop */ } this.ws = null; }
    if (this.pollTimer !== null) { window.clearInterval(this.pollTimer); this.pollTimer = null; }
  }

  private connectEvents(): void {
    if (this.ws) return;
    try {
      const url = wsURL('/api/v1/ws/events') + (wsURL('/api/v1/ws/events').includes('?') ? '&' : '?') + 'token=' + encodeURIComponent(getToken());
      this.ws = new WebSocket(url);
      this.ws.onmessage = (ev) => {
        if (ev.data === 'ping') return;
        try {
          const m = JSON.parse(ev.data);
          if (m.kind === 'download_progress' || m.kind === 'download_done') {
            void this.refreshJobs();
            void this.refreshCatalogOnly();
          }
        } catch { /* ignore */ }
      };
      this.ws.onclose = () => { this.ws = null; };
    } catch { /* poll fallback covers it */ }
  }

  async refresh(): Promise<void> {
    await Promise.allSettled([this.refreshCatalogOnly(), this.refreshJobs(), this.refreshOnboarding()]);
  }

  private async refreshOnboarding(): Promise<void> {
    try {
      const s = await get('/api/v1/onboarding/status');
      const env = s.env || {};
      const lines: string[] = [];
      lines.push(`Environment: ${env.kind || '?'} (${env.os || '?'}/${env.arch || '?'})`);
      lines.push(`Runtime: ${env.has_runtime ? `ready — ${env.runtime_path || 'llama-server'}` : 'not installed'}`);
      lines.push(`Local models: ${(s.installed_models || []).length} · Providers: ${env.providers_configured ?? '?'}`);
      if (s.loaded_model_id) lines.push(`Loaded: ${s.loaded_model_id}`);
      if (env.free_disk_bytes) lines.push(`Free disk: ${fmtBytes(env.free_disk_bytes)}`);
      this.statusEl.innerHTML = lines.map((l) => `<div>${l.replace(/</g, '&lt;')}</div>`).join('')
        + `<div class="faint" style="margin-top:6px">${(s.next_steps || []).join('<br>').replace(/</g, '&lt;')}</div>`;
    } catch (e: any) {
      this.statusEl.textContent = `Status unavailable: ${e.message}`;
    }
  }

  private async refreshJobs(): Promise<void> {
    try {
      const r = await get('/api/v1/store/downloads');
      this.jobs.clear();
      for (const j of (r.jobs || []) as DLJob[]) this.jobs.set(j.id, j);
      this.renderJobs();
    } catch { /* keep last render */ }
  }

  private async refreshCatalogOnly(): Promise<void> {
    try {
      const r = await get('/api/v1/store/catalog');
      this.catalog = (r.items || []) as CatalogItem[];
      this.renderCatalog();
    } catch (e: any) {
      this.listEl.innerHTML = '';
      this.listEl.append(el('div', 'empty', `Catalog unavailable: ${e.message}`));
    }
  }

  private renderJobs(): void {
    this.jobsEl.innerHTML = '';
    const active = [...this.jobs.values()].filter((j) => !['done', 'error', 'cancelled'].includes(j.status));
    const recent = [...this.jobs.values()].slice(-3);
    const show = active.length ? active : recent;
    if (!show.length) {
      this.jobsEl.append(el('div', 'empty', 'No downloads yet. Tap Download on any item — or “Install everything” above.'));
      return;
    }
    for (const j of show) {
      const card = el('div', 'card');
      const icon = KIND_ICON[j.kind] || '↓';
      const pct = j.total > 0 ? Math.min(100, Math.round((j.bytes_done / j.total) * 1000) / 10) : 0;
      const head = el('div', 'row');
      head.append(el('div', '', `${icon} ${j.item_id}`));
      head.append(el('span', 'pill ' + (j.status === 'done' ? 'ok' : j.status === 'error' ? 'bad' : 'hot'), j.status));
      card.append(head);
      const bar = el('div', 'dlbar');
      const fill = el('div', 'dlfill');
      fill.style.width = `${pct}%`;
      bar.append(fill);
      card.append(bar);
      card.append(el('div', 'meta mono faint', `${fmtBytes(j.bytes_done)} / ${j.total ? fmtBytes(j.total) : '?'} · ${pct}%`));
      if (j.error) card.append(el('div', 'err', j.error));
      if (['downloading', 'queued', 'verifying', 'installing'].includes(j.status)) {
        const acts = el('div', 'row');
        acts.style.marginTop = '8px';
        const cancel = el('button', 'btn small danger', 'Cancel') as HTMLButtonElement;
        cancel.addEventListener('click', async () => {
          try { await post(`/api/v1/store/downloads/${j.id}/cancel`, {}); } catch { /* noop */ }
          void this.refreshJobs();
        });
        acts.append(cancel);
        card.append(acts);
      } else if (j.status === 'error' || j.status === 'cancelled') {
        const acts = el('div', 'row');
        acts.style.marginTop = '8px';
        const resume = el('button', 'btn small', 'Resume') as HTMLButtonElement;
        resume.addEventListener('click', async () => {
          try { await post(`/api/v1/store/downloads/${j.id}/resume`, {}); } catch { /* noop */ }
          void this.refreshJobs();
        });
        acts.append(resume);
        card.append(acts);
      }
      this.jobsEl.append(card);
    }
  }

  private renderCatalog(): void {
    this.listEl.innerHTML = '';
    const groups: { kind: string; label: string }[] = [
      { kind: 'runtime', label: 'Runtime' },
      { kind: 'model', label: 'Local models (GGUF)' },
      { kind: 'provider_preset', label: 'Cloud & local providers' },
      { kind: 'corpus', label: 'Knowledge packs' },
    ];
    for (const g of groups) {
      const items = this.catalog.filter((i) => i.kind === g.kind);
      if (!items.length) continue;
      this.listEl.append(el('h2', 'sec', g.label));
      for (const it of items) this.listEl.append(this.itemCard(it));
    }
    if (!this.catalog.length) {
      this.listEl.append(el('div', 'empty', 'Catalog empty — daemon too old?'));
    }
  }

  private itemCard(it: CatalogItem): HTMLElement {
    const card = el('div', 'card');
    const head = el('div', 'row');
    const tierPill = it.tier ? el('span', 'pill ' + (it.tier === 'heavy' ? 'bad' : it.tier === 'balanced' ? 'hot' : 'ok'), it.tier) : null;
    const title = el('div', '', `${KIND_ICON[it.kind] || '•'} ${it.name}`);
    head.append(title);
    if (it.params) head.append(el('span', 'pill', it.params));
    if (it.model_tier) head.append(el('span', 'pill', it.model_tier));
    if (tierPill) head.append(tierPill);
    if (it.installed) head.append(el('span', 'pill ok', 'installed'));
    card.append(head);
    card.append(el('div', 'dim', it.description));
    const metaBits: string[] = [];
    if (it.size_bytes) metaBits.push(fmtBytes(it.size_bytes));
    if (it.installed_size) metaBits.push(`${fmtBytes(it.installed_size)} on disk`);
    if (it.base_url) metaBits.push(it.base_url);
    if (metaBits.length) card.append(el('div', 'meta mono faint', metaBits.join(' · ')));
    // v4.1: measured badge replaces bare estimate when samples exist.
    if (it.measured_tok_s) {
      const m = it.measured_tok_s;
      card.append(el('div', 'mono', `measured ${Number(m.tok_s_median).toFixed(1)} tok/s median (n=${m.samples}) on this device${it.est_tok_s_cpu ? ' · estimate: ' + it.est_tok_s_cpu : ''}`));
    } else if (it.est_tok_s_cpu) {
      card.append(el('div', 'meta mono faint', it.est_tok_s_cpu));
    }

    const acts = el('div', 'row');
    acts.style.marginTop = '10px';

    if (it.active_job_id) {
      acts.append(el('span', 'pill hot', 'downloading…'));
      const cancel = el('button', 'btn small danger', 'Cancel') as HTMLButtonElement;
      cancel.addEventListener('click', async () => {
        try { await post(`/api/v1/store/downloads/${it.active_job_id}/cancel`, {}); } catch { /* noop */ }
        void this.refresh();
      });
      acts.append(cancel);
    } else if (it.kind === 'provider_preset') {
      const add = el('button', 'btn small primary', it.needs_api_key ? 'Add (paste key)' : 'Add provider') as HTMLButtonElement;
      add.addEventListener('click', async () => {
        let key = '';
        if (it.needs_api_key) {
          const v = window.prompt(`API key for ${it.name}:`, '');
          if (v === null) return;
          key = v.trim();
          if (!key) return;
        }
        add.disabled = true;
        try {
          const r = await post(`/api/v1/store/presets/${it.id}`, { api_key: key });
          const note = r.probe_ok ? 'reachable ✓' : `added (probe: ${r.probe_note || 'unreachable'})`;
          window.alert(`${it.name} added — ${note}`);
        } catch (e: any) {
          window.alert(`Failed: ${e.message}`);
        }
        add.disabled = false;
        void this.refreshOnboarding();
      });
      acts.append(add);
    } else if (it.id === 'runtime-qnn-genie') {
      // v4.1 manual QNN path: Qualcomm-gated, no bundled URL. User pastes
      // their Genie/QNN archive URL (+ optional SHA-256); daemon fetches,
      // extracts, exec-probes. Installed chip only after probe passes.
      const urlIn = document.createElement('input');
      urlIn.placeholder = 'https://…/genie-qnn-android-aarch64.tar.gz';
      urlIn.style.cssText = 'flex:1;min-width:0';
      const shaIn = document.createElement('input');
      shaIn.placeholder = 'SHA-256 (optional)';
      shaIn.style.cssText = 'flex:1;min-width:0';
      const inst = el('button', 'btn small primary', '⭳ Install from URL') as HTMLButtonElement;
      inst.addEventListener('click', async () => {
        const url = urlIn.value.trim();
        if (!url) { window.alert('Paste the URL of your QNN/Genie archive first (Qualcomm-gated — cognos bundles no binary).'); return; }
        inst.disabled = true;
        try {
          await post('/api/v1/store/downloads', { item_id: it.id, source_url: url, sha256: shaIn.value.trim() });
          void this.refresh();
        } catch (e: any) {
          window.alert(`QNN install failed to start: ${e.message}`);
          inst.disabled = false;
        }
      });
      const probe = el('button', 'btn small', 'Probe files in runtime/qnn/') as HTMLButtonElement;
      probe.addEventListener('click', async () => {
        try {
          const r: any = await post('/api/v1/hardware/qnn-probe', {});
          window.alert(r.probed ? `Probe passed: ${r.bin} (status ${r.npu?.status})` : `No Genie/QNN binary passed the probe (status ${r.npu?.status}). Place a Genie build in runtime/qnn/ or install from URL.`);
        } catch (e: any) { window.alert(`Probe failed: ${e.message}`); }
        void this.refresh();
      });
      const row1 = el('div', 'row'); row1.append(urlIn, shaIn);
      const row2 = el('div', 'row'); row2.append(inst, probe);
      card.append(row1, row2);
      // v4.2 GenieX bridge: baked into the APK (Hexagon NPU). Probe asks
      // the daemon to ping the loopback bridge and register it as a
      // local provider when a model is loaded. Honest states only.
      const gxStatus = el('div', 'faint', 'GenieX bridge: probing…');
      const gxProbe = el('button', 'btn small', 'Probe GenieX bridge (NPU)') as HTMLButtonElement;
      gxProbe.addEventListener('click', async () => {
        gxProbe.disabled = true;
        try {
          const r: any = await post('/api/v1/geniex/probe', {});
          const g = r.geniex || {};
          if (!r.detected) {
            gxStatus.textContent = `GenieX bridge: not detected (${r.error || 'no answer on 127.0.0.1:18082'}). Open the Android app so the bridge starts, place a .gguf, then probe again.`;
          } else if (r.provider_registered) {
            gxStatus.textContent = `GenieX bridge: ✓ model "${g.model || ''}" (${g.runtime || ''} · ${g.compute_unit || 'default unit'}${g.chipset ? ' · ' + g.chipset : ''}) registered as local provider — chat to measure tok/s.`;
          } else {
            gxStatus.textContent = `GenieX bridge: alive (sdk ${g.sdk_version || '?'}) but no model loaded — place a .gguf in the app models dir, then probe again.`;
          }
        } catch (e: any) {
          gxStatus.textContent = `GenieX probe failed: ${e.message}`;
        }
        gxProbe.disabled = false;
      });
      const gxRow = el('div', 'row'); gxRow.append(gxProbe);
      card.append(gxRow, gxStatus);
    } else if (!it.installed) {
      const warn = it.tier === 'heavy'
        ? 'Heavy model — expect slow inference on a phone. Download anyway?'
        : null;
      const dl = el('button', 'btn small primary', `⭳ Download${it.size_bytes ? ' · ' + fmtBytes(it.size_bytes) : ''}`) as HTMLButtonElement;
      dl.addEventListener('click', async () => {
        if (warn && !(await confirmAsync(warn))) return;
        dl.disabled = true;
        try {
          await post('/api/v1/store/downloads', { item_id: it.id });
          void this.refresh();
        } catch (e: any) {
          window.alert(`Download failed to start: ${e.message}`);
          dl.disabled = false;
        }
      });
      acts.append(dl);
    } else {
      // installed
      if (it.kind === 'model') {
        const load = el('button', 'btn small primary', '▶ Load') as HTMLButtonElement;
        load.addEventListener('click', async () => {
          load.disabled = true;
          load.textContent = 'Starting…';
          try {
            const r = await post(`/api/v1/store/models/${encodeURIComponent(it.id)}/load`, {});
            window.alert(`Loaded ${it.id} on ${r.base_url}. Chat now uses your local model.`);
          } catch (e: any) {
            window.alert(`Load failed: ${e.message}`);
          }
          load.disabled = false;
          load.textContent = '▶ Load';
          void this.refreshOnboarding();
        });
        const unload = el('button', 'btn small', 'Unload') as HTMLButtonElement;
        unload.addEventListener('click', async () => {
          try { await post('/api/v1/store/models/unload', {}); window.alert('Local model unloaded.'); }
          catch (e: any) { window.alert(`Unload failed: ${e.message}`); }
          void this.refreshOnboarding();
        });
        acts.append(load, unload);
      }
      const del = el('button', 'btn small danger', 'Delete') as HTMLButtonElement;
      del.addEventListener('click', async () => {
        if (!(await confirmAsync(`Delete ${it.name} from this device?`))) return;
        try {
          await api(`/api/v1/store/items/${encodeURIComponent(it.id)}`, { method: 'DELETE' });
          void this.refresh();
        } catch (e: any) {
          window.alert(`Delete failed: ${e.message}`);
        }
      });
      acts.append(del);
    }
    if (acts.childElementCount) card.append(acts);
    return card;
  }

  private downloadBackup(): void {
    const a = document.createElement('a');
    a.href = '/api/v1/backup';
    a.download = 'cognos-backup.zip';
    // Auth: fetch→blob so the bearer header rides along.
    fetch('/api/v1/backup', { headers: { Authorization: `Bearer ${getToken()}` } })
      .then((r) => { if (!r.ok) throw new Error(`HTTP ${r.status}`); return r.blob(); })
      .then((b) => {
        a.href = URL.createObjectURL(b);
        a.click();
        setTimeout(() => URL.revokeObjectURL(a.href), 4000);
      })
      .catch((e) => window.alert(`Backup failed: ${e.message}`));
  }
}

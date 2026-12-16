// Memory & Graph deck: searchable facts/episodes, pin/invalidate/delete with
// provenance, custom canvas force-graph, cartridge toggles.
import { del, get, patch, post } from '../api';
import { el, fmtDate } from '../util';
import { mountMemoryV4 } from './v4sections';

interface Relation {
  id: number; subject: string; subject_id: number; predicate: string; object: string;
  confidence: number; salience: number; effective_salience: number; pinned: boolean;
  valid_from: string; invalidated_at: string; provenance: string;
  provenance_episode_id: number; access_count: number; created_at: string;
}
interface Hit { chunk_id: number; text: string; source: string; rrf_score: number; bm25_rank?: number; }
interface Node { id: string; label: string; rels: Relation[]; x: number; y: number; vx: number; vy: number; pinnedNode: boolean; }

export class MemoryView {
  root: HTMLElement;
  private factList: HTMLElement;
  private searchInput!: HTMLInputElement;
  private timelineList!: HTMLElement;
  private heatBox!: HTMLElement;
  private onThisDayBox!: HTMLElement;
  private asofBox!: HTMLElement;
  private timelineDay = '';
  private captureBox!: HTMLElement;
  private watchList!: HTMLElement;
  private graphCanvas: HTMLCanvasElement;
  private nodes: Node[] = [];
  private edges: { a: Node; b: Node; rel: Relation }[] = [];
  private raf = 0;
  private drag: Node | null = null;
  private pinchDist = 0;
  private scale = 1;
  private lastActive = true;

  constructor() {
    this.root = el('section', 'view');
    this.root.append(el('h2', 'sec', 'Memory graph'));
    const gw = el('div', 'graphwrap');
    this.graphCanvas = document.createElement('canvas');
    this.graphCanvas.height = 300;
    gw.append(this.graphCanvas);
    const hint = el('div', 'meta mono faint', 'drag nodes · pinch/scroll zoom · tap node to filter facts');
    hint.style.padding = '8px 12px';
    gw.append(hint);
    this.root.append(gw);

    const searchRow = el('div', 'row');
    searchRow.style.marginTop = '14px';
    const q = document.createElement('input');
    q.className = 'field';
    q.type = 'search';
    q.dataset.memorySearch = 'true';
    q.placeholder = 'Search facts & memory…';
    this.searchInput = q;
    const addBtn = el('button', 'btn primary', '+ Fact') as HTMLButtonElement;
    addBtn.addEventListener('click', () => this.addFact());
    searchRow.append(q, addBtn);
    this.root.append(searchRow);
    q.addEventListener('input', () => void this.refresh(q.value));

    this.root.append(el('h2', 'sec', 'Facts'));
    this.factList = el('div');
    this.root.append(this.factList);

    // v3.6 time machine: heat strip + on-this-day + as-of beliefs.
    this.root.append(el('h2', 'sec', 'Time machine'));
    this.heatBox = el('div', 'card');
    this.heatBox.append(el('div', 'dim', 'Loading activity…'));
    this.root.append(this.heatBox);
    this.onThisDayBox = el('div');
    this.root.append(this.onThisDayBox);
    this.asofBox = el('div', 'card');
    this.asofBox.append(el('div', 'dim', 'Pick a moment to see what cognos believed then. Corrections preserve history, so the past stays truthful.'));
    const asofRow = el('div', 'row');
    const asofIn = document.createElement('input');
    asofIn.className = 'field';
    asofIn.type = 'datetime-local';
    const asofBtn = el('button', 'btn small', 'Time travel') as HTMLButtonElement;
    asofBtn.addEventListener('click', () => void this.timeTravel(asofIn.value));
    asofRow.append(asofIn, asofBtn);
    this.asofBox.append(asofRow);
    const asofList = el('div');
    asofList.id = 'asof-list';
    this.asofBox.append(asofList);
    this.root.append(this.asofBox);

    // v3.5 trust center: unified timeline + capture/retention controls.
    this.root.append(el('h2', 'sec', 'Timeline'));
    const tlCard = el('div', 'card');
    const tlText = el('div', 'dim', 'Everything cognos remembers, newest first — facts, chunks, chats, inbox and device notifications in one stream.');
    this.timelineList = el('div');
    const tlBtn = el('button', 'btn small', 'Load older') as HTMLButtonElement;
    tlBtn.addEventListener('click', () => void this.refreshTimeline(true));
    tlCard.append(tlText, this.timelineList, tlBtn);
    this.root.append(tlCard);

    this.captureBox = el('div', 'card');
    this.root.append(el('h2', 'sec', 'Capture & retention'));
    this.root.append(this.captureBox);

    // v3.1: cross-chat conversation memory (episodes indexed for recall).
    const xcard = el('div', 'card');
    xcard.append(el('h3', '', 'Cross-chat memory'));
    const xstat = el('div', 'dim mono', 'Checking conversation index…');
    xstat.id = 'xchat-stat';
    const xrow = el('div', 'row');
    xrow.style.marginTop = '8px';
    const xbtn = el('button', 'btn small primary', 'Backfill conversations') as HTMLButtonElement;
    xbtn.addEventListener('click', async () => {
      xbtn.disabled = true;
      xbtn.textContent = 'Indexing…';
      try {
        const r = await post('/api/v1/memory/backfill?limit=2000', {});
        window.alert(`indexed ${r.indexed_this_pass ?? 0} episode(s). ${r.episodes_chunked}/${r.episodes_total} conversations now recallable cross-chat.`);
      } catch (e: any) { window.alert(e.message); }
      xbtn.disabled = false;
      xbtn.textContent = 'Backfill conversations';
      void this.refreshBackfillStatus();
    });
    const xbar = el('div', 'dim', 'Every chat turn is indexed word-for-word, so a later chat can recall what you said — even facts the extractor missed. Auto-indexes on consolidation; backfill covers history.');
    xrow.append(xbtn);
    xcard.append(xstat, xrow, xbar);
    this.root.append(xcard);

    this.root.append(el('h2', 'sec', 'Knowledge cartridges'));
    const cartBox = el('div', 'card');
    cartBox.id = 'cart-box';
    cartBox.append(el('div', 'dim', 'Loading cartridges…'));
    this.root.append(cartBox);

    // Knowledge expansion (Tier 2): watched folders, RSS, cartridge builder.
    const know = el('div', 'card');
    know.append(el('h3', '', 'Knowledge expansion'));
    this.watchList = el('div');
    const watchRow = el('div', 'row');
    watchRow.style.marginTop = '8px';
    const watchIn = document.createElement('input');
    watchIn.className = 'field';
    watchIn.placeholder = '/data/notes — folder to watch (ingests new/changed .txt/.md/.csv/.json)';
    const watchBtn = el('button', 'btn small primary', 'Watch') as HTMLButtonElement;
    watchBtn.addEventListener('click', async () => {
      const path = watchIn.value.trim();
      if (!path) return;
      try {
        const r = await post('/api/v1/knowledge/watches', { path, enabled: true });
        window.alert(`watching ${path} — ingested ${r.ingested_now ?? 0} files now. Add a watch_sweep automation (interval 5m) to keep it fresh.`);
        void this.refreshWatches();
      } catch (e: any) { window.alert(e.message); }
    });
    watchRow.append(watchIn, watchBtn);
    know.append(watchRow, this.watchList);
    const rssRow = el('div', 'row');
    rssRow.style.marginTop = '8px';
    const rssIn = document.createElement('input');
    rssIn.className = 'field';
    rssIn.placeholder = 'https://…/feed.xml — RSS/Atom feed to ingest';
    const rssBtn = el('button', 'btn small', 'Ingest feed') as HTMLButtonElement;
    rssBtn.addEventListener('click', async () => {
      const url = rssIn.value.trim();
      if (!url) return;
      rssBtn.textContent = 'Fetching…';
      try {
        const r = await post('/api/v1/knowledge/rss', { url });
        window.alert(`feed "${r.feed_title}": ${r.items_ingested} new item(s) ingested.`);
      } catch (e: any) { window.alert(e.message); }
      rssBtn.textContent = 'Ingest feed';
    });
    rssRow.append(rssIn, rssBtn);
    know.append(rssRow);
    const buildRow = el('div', 'chips');
    buildRow.style.marginTop = '8px';
    const buildBtn = el('button', 'chip', 'Build cartridge from all memory') as HTMLButtonElement;
    buildBtn.addEventListener('click', async () => {
      const title = window.prompt('Cartridge title:', 'my-memory-slice') || 'my-memory-slice';
      try {
        const r = await post('/api/v1/cartridges/build', { title });
        window.alert(`cartridge built: ${r.chunks} chunks → ${r.path}`);
        void this.loadCartridges();
      } catch (e: any) { window.alert(e.message); }
    });
    buildRow.append(buildBtn);
    know.append(buildRow);
    this.root.append(know);
    // v4 sections (core blocks + proactive journal), mount-once.
    mountMemoryV4(this.root);

    this.attachGraphInput();
    q.addEventListener('keydown', (e) => { if (e.key === 'Enter') void this.refresh(q.value); });
  }

  mount(): void {
    void this.refresh('');
    void this.loadCartridges();
    void this.refreshWatches();
    void this.refreshBackfillStatus();
    void this.refreshTimeline(false);
    void this.refreshCapture();
    void this.refreshHeat(28);
    void this.refreshOnThisDay();
    this.startGraph();
  }

  private timelineBefore = '';

  async refreshTimeline(older: boolean): Promise<void> {
    if (!this.timelineList) return;
    try {
      const params = new URLSearchParams({ limit: '40' });
      if (this.timelineDay) params.set('day', this.timelineDay);
      if (older && this.timelineBefore) params.set('before', this.timelineBefore);
      const r: any = await get('/api/v1/memory/timeline?' + params.toString());
      const items: any[] = r.items || [];
      if (!older) this.timelineList.innerHTML = '';
      if (!items.length) {
        if (!older) this.timelineList.append(el('div', 'dim', this.timelineDay ? 'Nothing remembered on ' + this.timelineDay + '.' : 'Timeline is empty. Chat, ingest, or grant notification access and rows appear here.'));
        return;
      }
      this.timelineBefore = items[items.length - 1].at || '';
      let lastDay = '';
      for (const it of items) {
        const dayKey = String(it.at || '').slice(0, 10);
        if (dayKey && dayKey !== lastDay) {
          lastDay = dayKey;
          const when = new Date(it.at);
          const todayKey = new Date().toISOString().slice(0, 10);
          const yKey = new Date(Date.now() - 86400000).toISOString().slice(0, 10);
          const label = dayKey === todayKey ? 'Today' : dayKey === yKey ? 'Yesterday' : when.toLocaleDateString(undefined, { weekday: 'short', month: 'short', day: 'numeric', year: 'numeric' });
          this.timelineList.append(el('div', 'tl-day mono dim', label));
        }
        const row = el('div', 'listrow');
        const grow = el('div', 'grow');
        grow.append(el('div', 't1', it.kind + ' · ' + it.source));
        grow.append(el('div', 't2', it.preview || ''));
        grow.append(el('div', 'meta mono dim', fmtDate(it.at) + ' · ' + relWhen(it.at)));
        const srcBtn = el('button', 'btn small', 'Source') as HTMLButtonElement;
        srcBtn.addEventListener('click', () => void this.showSource(it.kind, it.id, grow));
        row.append(grow, srcBtn);
        this.timelineList.append(row);
      }
    } catch { /* timeline optional */ }
  }

  async refreshHeat(days: number): Promise<void> {
    if (!this.heatBox) return;
    try {
      const r: any = await get('/api/v1/memory/activity?days=' + days);
      const items: any[] = r.items || [];
      this.heatBox.innerHTML = '';
      const head = el('div', 'row');
      head.append(el('span', '', 'Activity'));
      for (const d of [7, 28, 90]) {
        const b = el('button', 'btn small' + (d === days ? ' primary' : ''), d + 'd') as HTMLButtonElement;
        b.addEventListener('click', () => void this.refreshHeat(d));
        head.append(b);
      }
      const clear = el('button', 'btn small', 'All time') as HTMLButtonElement;
      clear.addEventListener('click', () => { this.timelineDay = ''; void this.refreshTimeline(false); });
      head.append(clear);
      this.heatBox.append(head);
      const strip = el('div', 'heatstrip');
      const max = Math.max(1, ...items.map((x: any) => Number(x.total || 0)));
      for (const it of items) {
        const total = Number(it.total || 0);
        const cell = el('button', 'heatcell' + (it.day === this.timelineDay ? ' on' : '')) as HTMLButtonElement;
        cell.style.opacity = String(0.25 + 0.75 * (total / max));
        cell.title = it.day + ': ' + total + ' item(s)';
        cell.setAttribute('aria-label', cell.title);
        cell.addEventListener('click', () => {
          this.timelineDay = it.day === this.timelineDay ? '' : it.day;
          void this.refreshTimeline(false);
          void this.refreshHeat(days);
        });
        strip.append(cell);
      }
      this.heatBox.append(strip);
      const note = this.timelineDay ? 'Showing ' + this.timelineDay + ' — tap the day again or All time to clear.' : 'Tap a day to filter the timeline.';
      this.heatBox.append(el('div', 'dim', note));
    } catch {
      this.heatBox.textContent = 'Activity unavailable.';
    }
  }

  async refreshOnThisDay(): Promise<void> {
    if (!this.onThisDayBox) return;
    try {
      const r: any = await get('/api/v1/memory/onthisday');
      const items: any[] = r.items || [];
      this.onThisDayBox.innerHTML = '';
      if (!items.length) return; // honest absence: no card at all
      const card = el('div', 'card');
      card.append(el('h3', '', '📅 On this day'));
      for (const it of items.slice(0, 10)) {
        const row = el('div', 'kv');
        row.append(el('span', 'k', String(it.year || '')), el('span', 'v', String(it.text || '')));
        card.append(row);
      }
      this.onThisDayBox.append(card);
    } catch { /* optional */ }
  }

  async timeTravel(value: string): Promise<void> {
    const list = this.root.querySelector('#asof-list') as HTMLElement | null;
    if (!list) return;
    list.innerHTML = '';
    if (!value) { list.append(el('div', 'dim', 'Choose a date and time first.')); return; }
    const iso = new Date(value).toISOString();
    try {
      const r: any = await get('/api/v1/memory/asof?t=' + encodeURIComponent(iso));
      const items: any[] = r.items || [];
      list.append(el('div', 'dim mono', 'Believed on ' + fmtDate(iso) + ' — ' + (r.count ?? items.length) + ' fact(s)'));
      for (const it of items.slice(0, 60)) {
        const row = el('div', 'kv');
        const until = it.until ? ' → ' + fmtDate(it.until) : '';
        row.append(el('span', 'k', 'since ' + fmtDate(it.since)), el('span', 'v', it.subject + ' ' + it.predicate + ' ' + it.object + until));
        list.append(row);
      }
      if (!items.length) list.append(el('div', 'dim', 'No facts believed at that moment.'));
    } catch (e: any) {
      list.append(el('div', 'dim', 'Time travel failed: ' + (e.message || e)));
    }
  }

  /** v3.7: deterministic context brief for an entity/fact subject. */
  async showContext(entity: string, anchor: HTMLElement): Promise<void> {
    try {
      const r: any = await get('/api/v1/memory/context?q=' + encodeURIComponent(entity));
      const panel = el('div', 'card');
      panel.append(el('div', 'dim mono', `Context for ${r.entity || entity} — ${r.counts?.facts ?? 0} fact(s) · ${r.counts?.tasks ?? 0} task(s) · ${r.counts?.notifications ?? 0} notification(s)`));
      for (const f of (r.facts || [])) {
        panel.append(el('div', 'kv', `${f.subject} ${f.predicate} ${f.object}`));
      }
      for (const t of (r.tasks || [])) {
        panel.append(el('div', 'kv', `task: ${t.name}${t.next_run_at ? ' · next ' + fmtDate(t.next_run_at) : ''}`));
      }
      for (const n of (r.notifications || [])) {
        panel.append(el('div', 'kv', `${n.kind}: ${String(n.title || '').slice(0, 120)}`));
      }
      if (!(r.facts || []).length && !(r.tasks || []).length && !(r.notifications || []).length) {
        panel.append(el('div', 'dim', 'No related memory found for this entity.'));
      }
      anchor.append(panel);
    } catch (e: any) { window.alert(e.message); }
  }

  async showSource(kind: string, id: number, anchor: HTMLElement): Promise<void> {
    try {
      const r: any = await get(`/api/v1/memory/source?type=${encodeURIComponent(kind)}&id=${id}`);
      const drawer = el('div', 'meta mono dim', JSON.stringify(r).slice(0, 900));
      // v3.7 why-recall: one human line, only when the trace recorded it.
      const why = r.chunk?.why_recalled || r.episode?.recall;
      if (why) {
        const bits: string[] = [];
        if (why.source) bits.push(String(why.source));
        if (why.mode) bits.push(String(why.mode));
        if (why.bm25_rank) bits.push(`bm25 #${why.bm25_rank}`);
        if (why.dense_rank) bits.push(`dense #${why.dense_rank}`);
        if (typeof why.score === 'number') bits.push(`score ${why.score.toFixed(4)}`);
        if (why.episode_id) bits.push(`in episode #${why.episode_id}`);
        if (bits.length) anchor.append(el('div', 'dim mono', 'Why this was recalled: ' + bits.join(' · ')));
      }
      if (r.chunk?.embedding_tag) anchor.append(el('div', 'dim mono', 'Embedding: ' + r.chunk.embedding_tag));
      const fb = el('div', 'row');
      const up = el('button', 'btn small', '👍 helpful') as HTMLButtonElement;
      const down = el('button', 'btn small', '👎 wrong') as HTMLButtonElement;
      up.addEventListener('click', async () => {
        try { await post('/api/v1/memory/feedback', { kind, target_id: id, verdict: 1 }); window.alert('Thanks — feedback recorded.'); }
        catch (e: any) { window.alert(e.message); }
      });
      down.addEventListener('click', async () => {
        try { await post('/api/v1/memory/feedback', { kind, target_id: id, verdict: -1 }); window.alert('Thanks — feedback recorded.'); }
        catch (e: any) { window.alert(e.message); }
      });
      fb.append(up, down);
      anchor.append(drawer, fb);
    } catch (e: any) { window.alert(e.message); }
  }

  async refreshCapture(): Promise<void> {
    if (!this.captureBox) return;
    try {
      const st: any = await get('/api/v1/memory/capture');
      this.captureBox.innerHTML = '';
      const pauseRow = el('div', 'row');
      const pauseBtn = el('button', 'btn small', st.paused ? '▶ Resume capture' : '⏸ Pause capture') as HTMLButtonElement;
      pauseBtn.addEventListener('click', async () => {
        try { await post('/api/v1/memory/capture', { paused: !st.paused }); void this.refreshCapture(); }
        catch (e: any) { window.alert(e.message); }
      });
      pauseRow.append(el('span', '', st.paused ? 'Device notification capture is PAUSED (daemon stores nothing).' : 'Device notification capture is on.'), pauseBtn);
      this.captureBox.append(pauseRow);

      // v3.7 timed pause presets (auto-resume at expiry, daemon-side).
      if (st.paused && st.paused_until) {
        this.captureBox.append(el('div', 'dim mono', `Paused until ${fmtDate(st.paused_until)} (auto-resumes).`));
      }
      const presetRow = el('div', 'row');
      for (const [preset, label] of [['1h', 'Pause 1h'], ['tonight', 'Pause tonight'], ['tomorrow', 'Pause to tomorrow 09:00']] as const) {
        const b = el('button', 'btn small', label) as HTMLButtonElement;
        b.addEventListener('click', async () => {
          try { await post('/api/v1/memory/capture', { paused: true, pause_preset: preset }); void this.refreshCapture(); }
          catch (e: any) { window.alert(e.message); }
        });
        presetRow.append(b);
      }
      this.captureBox.append(presetRow);

      // v3.7 privacy receipts: counts (metadata only).
      try {
        const pv: any = await get('/api/v1/memory/privacy?days=28');
        const c = pv.counts || {};
        const byPkg: string[] = Object.entries(c.by_package || {})
          .sort((a: any, b: any) => (b[1] as number) - (a[1] as number))
          .slice(0, 6).map(([k, v]: any) => `${k} ×${v}`);
        this.captureBox.append(el('div', 'dim mono',
          `Last 28d: ${c.device_notifications ?? 0} device · ${c.inbox ?? 0} inbox · ${c.facts ?? 0} fact(s)` +
          (byPkg.length ? ` — top: ${byPkg.join(', ')}` : '')));
      } catch { /* receipts optional */ }

      const mutes: string[] = st.muted_packages || [];
      const muteRows: any[] = st.mutes || mutes.map((p: string) => ({ package: p, indefinite: true }));
      this.captureBox.append(el('div', 'dim', muteRows.length ? 'Muted apps:' : 'No apps muted.'));
      for (const m of muteRows) {
        const row = el('div', 'kv');
        row.append(el('span', 'k', m.package), el('span', 'v', m.indefinite ? 'indefinitely' : 'until ' + fmtDate(m.expiry)));
        const unmute = el('button', 'btn small', 'Unmute') as HTMLButtonElement;
        unmute.addEventListener('click', async () => {
          if (m.indefinite) {
            try { await post('/api/v1/memory/capture', { mutes: mutes.filter((x: string) => x !== m.package) }); }
            catch (e: any) { window.alert(e.message); }
          } else {
            try { await post('/api/v1/memory/capture', { timed_mute: { package: m.package, minutes: -1 } }); }
            catch (e: any) { window.alert(e.message); }
          }
          void this.refreshCapture();
        });
        row.append(unmute);
        this.captureBox.append(row);
      }
      const muteIn = document.createElement('input');
      muteIn.className = 'field';
      muteIn.placeholder = 'package to mute, e.g. com.example.app';
      const muteBtn = el('button', 'btn small', 'Mute app') as HTMLButtonElement;
      muteBtn.addEventListener('click', async () => {
        const p = muteIn.value.trim();
        if (!p) return;
        try { await post('/api/v1/memory/capture', { mutes: [...mutes, p] }); void this.refreshCapture(); }
        catch (e: any) { window.alert(e.message); }
      });
      const muteRow = el('div', 'row');
      muteRow.append(muteIn, muteBtn);
      // v3.7 timed mute presets for the typed package.
      for (const [preset, label] of [['1h', 'Mute 1h'], ['tonight', 'Mute tonight'], ['tomorrow', 'Mute to tomorrow']] as const) {
        const b = el('button', 'btn small', label) as HTMLButtonElement;
        b.addEventListener('click', async () => {
          const p = muteIn.value.trim();
          if (!p) { window.alert('type a package first'); return; }
          try { await post('/api/v1/memory/capture', { timed_mute: { package: p, preset } }); void this.refreshCapture(); }
          catch (e: any) { window.alert(e.message); }
        });
        muteRow.append(b);
      }
      this.captureBox.append(muteRow);

      const pruneRow = el('div', 'row');
      const daysIn = document.createElement('input');
      daysIn.className = 'field';
      daysIn.placeholder = 'Keep last N days (e.g. 30)';
      daysIn.inputMode = 'numeric';
      const pruneBtn = el('button', 'btn small', 'Prune older') as HTMLButtonElement;
      pruneBtn.addEventListener('click', async () => {
        const n = Number(daysIn.value);
        if (!n || n <= 0) return;
        // v3.7 preflight: confirm with exact counts first.
        let counts = '';
        try {
          const pf: any = await get(`/api/v1/memory/preflight?retention_days=${n}`);
          counts = ` (would delete device ${pf.prune?.device_notifications ?? '?'} · read inbox ${pf.prune?.inbox_read ?? '?'})`;
        } catch { /* preflight optional */ }
        if (!window.confirm(`Delete device + read inbox notifications older than ${n} days${counts}? This cannot be undone.`)) return;
        try {
          const r: any = await post('/api/v1/memory/prune', { retention_days: n });
          window.alert(`pruned: device ${r.device_deleted ?? 0}, inbox (read) ${r.inbox_deleted ?? 0}.`);
        } catch (e: any) { window.alert(e.message); }
      });
      pruneRow.append(daysIn, pruneBtn);
      this.captureBox.append(pruneRow);

      // v3.9 calibration readouts: signal verdict precision + trace averages.
      try {
        const sig: any = await get('/api/v1/notifications/signal');
        const bp = sig.band_precision || {};
        if (bp.important !== undefined) {
          this.captureBox.append(el('div', 'dim mono',
            `Signal calibration: ${bp.important} important / ${bp.unimportant} unimportant verdicts (precision ${(Number(bp.precision || 0) * 100).toFixed(0)}%; bands 65/40 unchanged — diminishing-returns feedback since v3.9).`));
        }
        const sd: any = await get('/api/v1/search/debug?q=calibration');
        const ta = sd.trace_avg || {};
        const secs = ta.sections || {};
        const parts = Object.entries(secs).slice(0, 5).map(([k, v]: any) => `${k} ~${Math.round(v.avg_tokens || 0)}tok`);
        if (parts.length) {
          this.captureBox.append(el('div', 'dim mono',
            `Context packing (avg of ${ta.samples ?? 0} traces): ${parts.join(' · ')} — unused allocation rolls into recent turns.`));
        }
        if (sd.embedder_mode) {
          this.captureBox.append(el('div', 'dim mono',
            `Search embedder: ${sd.embedder_mode}${sd.active_tag ? ' · tag ' + sd.active_tag : ''}${sd.warning ? ' — ' + sd.warning : ''}`));
        }
      } catch { /* calibration readouts optional */ }

      // v3.8 nudges panel: live list + quality stats + controls.
      await this.renderNudgesPanel();

      this.captureBox.append(el('div', 'dim', 'Controls apply from now on. Stored rows remain until you prune them or forget a source (device notifications only).'));
    } catch {
      this.captureBox.textContent = 'Capture controls unavailable.';
    }
  }

  // v3.8: nudges live list (same actions as Chat Today), 28d quality
  // stats, sensitivity/budget controls, entity snoozes, reset.
  private async renderNudgesPanel(): Promise<void> {
    const box = this.captureBox;
    box.append(el('div', 'dim mono', '— nudges (proactive suggestions) —'));
    try {
      const [nr, stats]: any[] = await Promise.all([
        get('/api/v1/memory/nudges?limit=20').catch(() => ({ nudges: [] })),
        get('/api/v1/memory/nudges/stats?days=28').catch(() => null),
      ]);
      const items: any[] = nr.nudges || [];
      const q = document.createElement('div');
      q.className = 'mono dim';
      if (stats) {
        const acc = Number(stats.acceptance_rate || 0).toFixed(0);
        q.textContent = `${stats.created ?? 0} created · ${stats.opened ?? 0} opened · ${stats.dismissed ?? 0} dismissed · ${stats.not_relevant ?? 0} not relevant · ${stats.expired_unseen ?? 0} expired unseen (28d) · ${acc}% opened`;
        const suppr: string[] = Object.entries(stats.suppression_counts || {})
          .sort((a: any, b: any) => (b[1] as number) - (a[1] as number))
          .filter(([, v]: any) => Number(v) > 0)
          .slice(0, 5).map(([k, v]: any) => `${k} ×${v}`);
        q.textContent += suppr.length ? ` · suppressed: ${suppr.join(', ')}` : '';
      } else {
        q.textContent = 'Nudge stats unavailable.';
      }
      box.append(q);
      if (!items.length) {
        box.append(el('div', 'dim', stats && stats.created ? 'No live nudges right now.' : 'No nudges yet — mentions of saved people/tasks will appear here (and in Chat → Today).'));
      }
      for (const n of items.slice(0, 10)) {
        const row = el('div', 'kv');
        const band = n.band || 'digest';
        const conf = typeof n.confidence === 'number' && n.confidence > 0 ? ` · conf ${n.confidence}` : '';
        const mk = n.match_kind ? ` · ${n.match_kind}` : '';
        row.append(
          el('span', 'k', `🧠 [${band}] ${n.title || 'Related'}`),
          el('span', 'v', `${n.reason || n.body || ''}${mk}${conf}`),
        );
        const open = el('button', 'btn small', 'Open') as HTMLButtonElement;
        open.addEventListener('click', async () => {
          try { await post('/api/v1/memory/nudges/dismiss', { id: n.id, opened: true }); } catch { /* noop */ }
          void this.refreshCapture();
        });
        const nrBtn = el('button', 'btn small', 'Not relevant') as HTMLButtonElement;
        nrBtn.addEventListener('click', async () => {
          try { await post('/api/v1/memory/nudges/dismiss', { id: n.id, verdict: 'not_relevant' }); } catch { /* noop */ }
          void this.refreshCapture();
        });
        const snooze = el('button', 'btn small', 'Snooze entity') as HTMLButtonElement;
        snooze.addEventListener('click', async () => {
          try { await post('/api/v1/memory/nudges/dismiss', { id: n.id, snooze_days: 7 }); } catch { /* noop */ }
          void this.refreshCapture();
        });
        const dis = el('button', 'btn small', 'Dismiss') as HTMLButtonElement;
        dis.addEventListener('click', async () => {
          try { await post('/api/v1/memory/nudges/dismiss', { id: n.id }); } catch { /* noop */ }
          void this.refreshCapture();
        });
        row.append(open, nrBtn, snooze, dis);
        box.append(row);
      }

      // Controls: sensitivity, budget caps, snoozes, reset.
      const ctl: any = stats?.settings || (await get('/api/v1/memory/nudges/controls').catch(() => ({})));
      const sensRow = el('div', 'row');
      sensRow.append(el('span', 'k', 'sensitivity'));
      const sensSel = document.createElement('select');
      sensSel.className = 'field';
      for (const v of ['strict', 'balanced', 'proactive']) {
        const o = document.createElement('option');
        o.value = v;
        o.textContent = v;
        if ((ctl.sensitivity || 'balanced') === v) o.selected = true;
        sensSel.append(o);
      }
      const sensSave = el('button', 'btn small', 'Save sensitivity') as HTMLButtonElement;
      sensSave.addEventListener('click', async () => {
        try { await post('/api/v1/memory/nudges/controls', { sensitivity: sensSel.value }); void this.refreshCapture(); }
        catch (e: any) { window.alert(e.message); }
      });
      sensRow.append(sensSel, sensSave);
      if (ctl.sensitivity_fallback_note) sensRow.append(el('span', 'dim', ctl.sensitivity_fallback_note));
      box.append(sensRow);
      box.append(el('div', 'dim mono',
        `budget: max ${ctl.budget_daily_cap ?? '?'} surfaced/day · max ${ctl.budget_window_cap ?? '?'} per ${ctl.budget_window_hours ?? '?'}h`));

      const snoozes: any[] = ctl.snoozed_entities || [];
      if (snoozes.length) {
        box.append(el('div', 'dim', 'Snoozed entities:'));
        for (const sz of snoozes) {
          const row = el('div', 'kv');
          row.append(el('span', 'k', sz.entity), el('span', 'v', 'until ' + fmtDate(sz.until)));
          const clr = el('button', 'btn small', 'Clear snooze') as HTMLButtonElement;
          clr.addEventListener('click', async () => {
            try { await post('/api/v1/memory/nudges/controls', { clear_snooze: sz.entity }); void this.refreshCapture(); }
            catch (e: any) { window.alert(e.message); }
          });
          row.append(clr);
          box.append(row);
        }
      }

      const llmRow = el('div', 'row');
      const llmCb = document.createElement('input');
      llmCb.type = 'checkbox';
      llmCb.checked = !!ctl.digest_llm_summary;
      const llmLabel = el('label', '', ' Model summary in digests (off = receipts only)') as HTMLLabelElement;
      llmLabel.prepend(llmCb);
      const llmSave = el('button', 'btn small', 'Save') as HTMLButtonElement;
      llmSave.addEventListener('click', async () => {
        try { await post('/api/v1/memory/nudges/controls', { digest_llm_summary: llmCb.checked }); void this.refreshCapture(); }
        catch (e: any) { window.alert(e.message); }
      });
      llmRow.append(llmLabel, llmSave);
      box.append(llmRow);
      box.append(el('div', 'dim', 'Summaries can be wrong — the receipt lines above them are the record. The toggle never changes what gets delivered.'));

      const resetBtn = el('button', 'btn small danger', 'Reset nudge learning') as HTMLButtonElement;
      resetBtn.addEventListener('click', async () => {
        if (!window.confirm('Forget all nudge feedback, snoozes, and suppression counters? Stored nudges stay; only learning is cleared.')) return;
        try { await post('/api/v1/memory/nudges/reset', {}); void this.refreshCapture(); }
        catch (e: any) { window.alert(e.message); }
      });
      const resetRow = el('div', 'row');
      resetRow.append(el('span', 'dim', 'Learning looks wrong?'), resetBtn);
      box.append(resetRow);
    } catch { /* nudges panel optional */ }
  }

  async refreshBackfillStatus(): Promise<void> {
    const elx = this.root.querySelector('#xchat-stat') as HTMLElement | null;
    if (!elx) return;
    try {
      const r: any = await get('/api/v1/memory/backfill/status');
      const pct = Number(r.coverage_pct ?? 100).toFixed(0);
      elx.textContent = `${r.episodes_chunked}/${r.episodes_total} episodes indexed (${pct}%) · recall: ${r.recall || 'hybrid'} · auto-backfill on boot`;
    } catch {
      elx.textContent = 'Conversation index status unavailable.';
    }
  }

  async refreshWatches(): Promise<void> {
    if (!this.watchList) return;
    try {
      const rows: any[] = await get('/api/v1/knowledge/watches');
      this.watchList.innerHTML = '';
      for (const w of rows || []) {
        const row = el('div', 'mono dim', `${w.enabled ? '●' : '○'} ${w.path}`);
        const delBtn = el('button', 'btn small danger', 'Remove') as HTMLButtonElement;
        delBtn.addEventListener('click', async () => {
          try { await del(`/api/v1/knowledge/watches?path=${encodeURIComponent(w.path)}`); void this.refreshWatches(); }
          catch (e: any) { window.alert(e.message); }
        });
        const wrap = el('div', 'row');
        wrap.style.marginTop = '6px';
        wrap.append(row, delBtn);
        this.watchList.append(wrap);
      }
      if (!rows?.length) this.watchList.append(el('div', 'dim', 'No watched folders yet.'));
    } catch { /* watches optional */ }
  }

  unmount(): void {
    cancelAnimationFrame(this.raf);
  }

  async searchFromShell(query: string): Promise<void> {
    if (this.searchInput) this.searchInput.value = query;
    await this.refresh(query);
  }

  async refresh(query: string): Promise<void> {
    const [rels, search] = await Promise.all([
      get<Relation[]>(`/api/v1/graph/relations?active=true&limit=200`).catch(() => [] as Relation[]),
      query.trim()
        ? get<{ hits: Hit[]; cartridge_hits: Hit[] }>(`/api/v1/search?q=${encodeURIComponent(query)}&limit=8`).catch(() => ({ hits: [], cartridge_hits: [] }))
        : Promise.resolve({ hits: [], cartridge_hits: [] }),
    ]);
    const ql = query.trim().toLowerCase();
    const shown = ql
      ? rels.filter((r) => `${r.subject} ${r.predicate} ${r.object}`.toLowerCase().includes(ql))
      : rels;
    this.renderFacts(shown, search.hits, search.cartridge_hits);
    this.buildGraph(rels);
  }

  private renderFacts(rels: Relation[], hits: Hit[], cartHits: Hit[]): void {
    this.factList.innerHTML = '';
    if (!rels.length && !hits.length && !cartHits.length) {
      this.factList.append(el('div', 'empty', 'No facts yet. Chat with cognos (facts consolidate automatically), ingest documents, or tap + Fact.'));
      return;
    }
    for (const r of rels) this.factList.append(this.factCard(r));
    const allHits = [...hits, ...cartHits];
    if (allHits.length) {
      this.factList.append(el('h2', 'sec', 'Retrieved chunks'));
      for (const h of allHits) {
        const c = el('div', 'card');
        c.append(el('div', 'meta mono dim', `${h.source} · #${h.chunk_id} · rrf ${Number(h.rrf_score || 0).toFixed(4)}`));
        c.append(el('div', '', h.text.slice(0, 600)));
        this.factList.append(c);
      }
    }
  }

  private factCard(r: Relation): HTMLElement {
    const card = el('div', 'card fact');
    const body = el('div', 'body');
    const triple = el('div', 'triple');
    triple.append(document.createTextNode(`${r.subject} `));
    const pred = el('span', 'pred', r.predicate);
    triple.append(pred, document.createTextNode(` ${r.object}`));
    body.append(triple);
    const meta = el('div', 'meta mono dim',
      `conf ${Number(r.confidence).toFixed(2)} · salience ${Number(r.effective_salience ?? r.salience).toFixed(2)} · ×${r.access_count} · ${r.provenance} · ${fmtDate(r.created_at)}`);
    body.append(meta);
    if (r.pinned) body.append(el('div', 'meta mono amber', '📌 pinned — decay-exempt'));

    const acts = el('div', 'acts');
    const pin = el('button', `iconbtn ${r.pinned ? 'on' : ''}`, r.pinned ? '📌' : '📍') as HTMLButtonElement;
    pin.title = r.pinned ? 'Unpin' : 'Pin (decay-exempt)';
    pin.addEventListener('click', async () => {
      try { await patch(`/api/v1/graph/relations/${r.id}`, { pinned: !r.pinned }); void this.refresh(''); }
      catch (e: any) { window.alert(e.message); }
    });
    const inv = el('button', 'iconbtn', '⊘') as HTMLButtonElement;
    inv.title = 'Invalidate (keeps history)';
    inv.addEventListener('click', async () => {
      if (!window.confirm('Invalidate this fact? It stays in history, marked superseded.')) return;
      try { await patch(`/api/v1/graph/relations/${r.id}`, { invalidated: true }); void this.refresh(''); }
      catch (e: any) { window.alert(e.message); }
    });
    const delb = el('button', 'iconbtn danger', '✕') as HTMLButtonElement;
    delb.title = 'Delete permanently';
    delb.addEventListener('click', async () => {
      if (!window.confirm('Delete this fact permanently? (Invalidate keeps history.)')) return;
      try { await del(`/api/v1/graph/relations/${r.id}`); void this.refresh(''); }
      catch (e: any) { window.alert(e.message); }
    });
    const editb = el('button', 'iconbtn', '✎') as HTMLButtonElement;
    editb.title = 'Correct this fact (old row is superseded, kept in history)';
    editb.addEventListener('click', async () => {
      const obj = window.prompt('Correct object:', r.object);
      if (obj === null) return;
      const pred = window.prompt('Correct predicate:', r.predicate);
      if (pred === null) return;
      try { await patch(`/api/v1/graph/relations/${r.id}`, { object: obj.trim(), predicate: pred.trim() }); void this.refresh(''); }
      catch (e: any) { window.alert(e.message); }
    });
    const srcb = el('button', 'iconbtn', 'ⓘ') as HTMLButtonElement;
    srcb.title = 'Provenance & feedback';
    srcb.addEventListener('click', () => void this.showSource('fact', r.id, body));
    const ctxb = el('button', 'iconbtn', '🧩') as HTMLButtonElement;
    ctxb.title = 'Show context (related facts, tasks, notifications)';
    ctxb.addEventListener('click', () => void this.showContext(r.subject, body));
    acts.append(pin, editb, ctxb, srcb, inv, delb);
    card.append(body, acts);
    return card;
  }

  private async addFact(): Promise<void> {
    const subject = window.prompt('Subject (e.g. cognos):');
    if (!subject) return;
    const predicate = window.prompt('Predicate (e.g. listens_on_port, prefers, version_is):');
    if (!predicate) return;
    const object = window.prompt('Object:');
    if (!object) return;
    try {
      await post('/api/v1/graph/relations', { subject, predicate, object, confidence: 0.9 });
      void this.refresh('');
    } catch (e: any) { window.alert(e.message); }
  }

  async loadCartridges(): Promise<void> {
    const box = this.root.querySelector('#cart-box') as HTMLElement | null;
    if (!box) return;
    box.innerHTML = '';
    let rows: any[] = [];
    try { rows = await get('/api/v1/cartridges'); } catch { rows = []; }
    if (!rows.length) {
      box.append(el('div', 'dim', 'No cartridge packs mounted. Drop a .cartridge.db (chunks + chunks_fts tables) into data/cartridges/ and it appears here.'));
      return;
    }
    for (const c of rows) {
      const row = el('div', 'listrow');
      const grow = el('div', 'grow');
      grow.append(el('div', 't1', c.title || c.path.split('/').pop()));
      grow.append(el('div', 't2', `${c.path} · ${c.chunk_count ?? 0} chunks · ${c.status}`));
      const sw = document.createElement('label');
      sw.className = 'switch';
      const inp = document.createElement('input');
      inp.type = 'checkbox';
      inp.checked = !!c.enabled;
      inp.addEventListener('change', async () => {
        try { await post(`/api/v1/cartridges/${c.id}/toggle`, { enabled: inp.checked }); }
        catch (e: any) { inp.checked = !inp.checked; window.alert(e.message); }
      });
      const track = el('span', 'track');
      sw.append(inp, track);
      row.append(grow, sw);
      box.append(row);
    }
  }

  // ---------- canvas force graph (custom, no lib) ----------
  private buildGraph(rels: Relation[]): void {
    const map = new Map<string, Node>();
    const getNode = (label: string): Node => {
      const key = label.toLowerCase();
      let n = map.get(key);
      if (!n) {
        const ang = (map.size / Math.max(1, rels.length)) * Math.PI * 2;
        const rad = 60 + map.size * 8;
        n = {
          id: key, label, rels: [], pinnedNode: false,
          x: this.graphCanvas.width / 2 + Math.cos(ang) * rad,
          y: this.graphCanvas.height / 2 + Math.sin(ang) * rad * 0.6,
          vx: 0, vy: 0,
        };
        map.set(key, n);
      }
      return n;
    };
    this.edges = [];
    for (const r of rels.slice(0, 120)) {
      const a = getNode(r.subject);
      const b = getNode(r.object);
      a.rels.push(r);
      if (a !== b) this.edges.push({ a, b, rel: r });
    }
    this.nodes = [...map.values()].slice(0, 60);
  }

  private attachGraphInput(): void {
    const cv = this.graphCanvas;
    const pos = (e: PointerEvent) => {
      const rect = cv.getBoundingClientRect();
      return { x: ((e.clientX - rect.left) / rect.width) * cv.width, y: ((e.clientY - rect.top) / rect.height) * cv.height };
    };
    const hit = (p: { x: number; y: number }): Node | null => {
      let best: Node | null = null;
      let bd = 1e9;
      for (const n of this.nodes) {
        const d = Math.hypot(n.x - p.x, n.y - p.y);
        if (d < bd) { bd = d; best = n; }
      }
      return bd < 42 / this.scale ? best : null;
    };
    cv.addEventListener('pointerdown', (e) => {
      cv.setPointerCapture(e.pointerId);
      const n = hit(pos(e));
      if (n) { this.drag = n; n.pinnedNode = true; }
    });
    cv.addEventListener('pointermove', (e) => {
      if (this.drag) {
        const p = pos(e);
        this.drag.x = p.x; this.drag.y = p.y;
        this.drag.vx = 0; this.drag.vy = 0;
      }
    });
    const release = (e: PointerEvent) => {
      if (this.drag) {
        const wasDrag = this.drag;
        this.drag = null;
        wasDrag.pinnedNode = false;
        // tap (short press, small move) → filter facts by node
        const input = this.root.querySelector('input[type=search]') as HTMLInputElement | null;
        if (input) { input.value = wasDrag.label; void this.refresh(wasDrag.label); }
      }
    };
    cv.addEventListener('pointerup', release);
    cv.addEventListener('pointercancel', release);
    cv.addEventListener('wheel', (e) => {
      e.preventDefault();
      this.scale = Math.min(2.5, Math.max(0.4, this.scale + (e.deltaY < 0 ? 0.1 : -0.1)));
    }, { passive: false });
    cv.addEventListener('touchmove', (e) => {
      if (e.touches.length === 2) {
        const d = Math.hypot(e.touches[0].clientX - e.touches[1].clientX, e.touches[0].clientY - e.touches[1].clientY);
        if (this.pinchDist) this.scale = Math.min(2.5, Math.max(0.4, this.scale * (d / this.pinchDist)));
        this.pinchDist = d;
      }
    }, { passive: true });
    cv.addEventListener('touchend', () => { this.pinchDist = 0; });
  }

  private startGraph(): void {
    const step = () => {
      this.raf = requestAnimationFrame(step);
      const cv = this.graphCanvas;
      const rect = cv.getBoundingClientRect();
      const w = Math.round(rect.width), h = Math.round(rect.height);
      if (w > 0 && (cv.width !== w || cv.height !== h)) { cv.width = w; cv.height = h; }
      if (!w) return;
      const ctx = cv.getContext('2d');
      if (!ctx) return;
      // physics: springs + repulsion + centering
      for (const e of this.edges) {
        const dx = e.b.x - e.a.x, dy = e.b.y - e.a.y;
        const d = Math.max(1, Math.hypot(dx, dy));
        const f = (d - 130) * 0.002;
        const ux = (dx / d) * f, uy = (dy / d) * f;
        e.a.vx += ux; e.a.vy += uy; e.b.vx -= ux; e.b.vy -= uy;
      }
      for (let i = 0; i < this.nodes.length; i++) {
        const a = this.nodes[i];
        for (let j = i + 1; j < this.nodes.length; j++) {
          const b = this.nodes[j];
          const dx = b.x - a.x, dy = b.y - a.y;
          const d2 = dx * dx + dy * dy + 1;
          const f = 900 / d2;
          const d = Math.sqrt(d2);
          a.vx -= (dx / d) * f; a.vy -= (dy / d) * f;
          b.vx += (dx / d) * f; b.vy += (dy / d) * f;
        }
        a.vx += (w / 2 - a.x) * 0.004;
        a.vy += (h / 2 - a.y) * 0.004;
      }
      for (const n of this.nodes) {
        if (n.pinnedNode) continue;
        n.vx *= 0.82; n.vy *= 0.82;
        n.x += n.vx; n.y += n.vy;
      }
      // draw
      ctx.clearRect(0, 0, w, h);
      ctx.save();
      ctx.translate(w / 2, h / 2);
      ctx.scale(this.scale, this.scale);
      ctx.translate(-w / 2, -h / 2);
      ctx.strokeStyle = '#333';
      ctx.lineWidth = 1;
      for (const e of this.edges) {
        ctx.beginPath();
        ctx.moveTo(e.a.x, e.a.y);
        ctx.lineTo(e.b.x, e.b.y);
        ctx.stroke();
      }
      for (const n of this.nodes) {
        const r = 9 + Math.min(10, n.rels.length * 2);
        ctx.beginPath();
        ctx.arc(n.x, n.y, r, 0, Math.PI * 2);
        ctx.fillStyle = n.rels.some((x) => x.pinned) ? '#ffb000' : '#1c1c1c';
        ctx.fill();
        ctx.strokeStyle = '#ffb000';
        ctx.lineWidth = 1.5;
        ctx.stroke();
        ctx.fillStyle = '#ece9e2';
        ctx.font = '11px ui-monospace, monospace';
        ctx.textAlign = 'center';
        const label = n.label.length > 18 ? n.label.slice(0, 17) + '…' : n.label;
        ctx.fillText(label, n.x, n.y + r + 13);
      }
      ctx.restore();
    };
    cancelAnimationFrame(this.raf);
    this.raf = requestAnimationFrame(step);
  }
}

function relWhen(iso: string): string {
  const t = new Date(iso).getTime();
  if (!t) return '';
  const sec = Math.max(0, (Date.now() - t) / 1000);
  if (sec < 90) return 'just now';
  if (sec < 3600) return Math.round(sec / 60) + 'm ago';
  if (sec < 86400) return Math.round(sec / 3600) + 'h ago';
  const d = Math.round(sec / 86400);
  return d === 1 ? 'yesterday' : d + 'd ago';
}

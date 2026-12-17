// cognos PWA shell: top bar (live pills), four decks, thumb-zone bottom nav,
// token gate. Vanilla TS by design (tiny bundle, no framework runtime).
import './style.css';
import { get, getToken, post, setToken } from './api';
import { el } from './util';
import { ChatView } from './views/chat';
import { ConsoleView } from './views/console';
import { MemoryView } from './views/memory';
import { LinuxView } from './views/linux';
import { VaultView } from './views/vault';
import { StoreView } from './views/store';
import { AutoView } from './views/auto';
import { AgentView } from './views/agent';
import { mountPalette } from './palette';

type DeckId = 'chat' | 'console' | 'memory' | 'linux' | 'vault' | 'agent' | 'store' | 'auto';

// v4 shell: 5 primary destinations (M3 navigation guidance — fewer, clearer)
// + overflow sheet (Console/Auto/Store). All 8 hashes keep working.
const PRIMARY_DECKS: { id: DeckId; label: string; icon: string }[] = [
  { id: 'chat', label: 'Chat', icon: '💬' },
  { id: 'memory', label: 'Memory', icon: '⬡' },
  { id: 'agent', label: 'Agent', icon: '✦' },
  { id: 'linux', label: 'Linux', icon: '▣' },
  { id: 'vault', label: 'Vault', icon: '⚿' },
];
const OVERFLOW_DECKS: { id: DeckId; label: string; icon: string; hint: string }[] = [
  { id: 'console', label: 'Console · pro', icon: '⌬', hint: 'providers, profiles, raw status' },
  { id: 'auto', label: 'Automations', icon: '⚡', hint: 'rules, inbox, scheduled goals' },
  { id: 'store', label: 'Store', icon: '⭳', hint: 'models, local Linux, packs' },
];
const DECKS: { id: DeckId; label: string; icon: string }[] = [
  ...PRIMARY_DECKS,
  ...OVERFLOW_DECKS.map((d) => ({ id: d.id, label: d.label, icon: d.icon })),
];

class App {
  private views = new Map<DeckId, HTMLElement>();
  private mounted = new Set<DeckId>();
  private navBtns = new Map<DeckId, HTMLButtonElement>();
  private current: DeckId = 'chat';
  private chatView: ChatView;
  private consoleView: ConsoleView;
  private memoryView: MemoryView;
  private linuxView: LinuxView;
  private vaultView: VaultView;
  private storeView: StoreView;
  private autoView: AutoView;
  private agentView: AgentView;
  private palette?: { open(): void; close(): void; isOpen(): boolean };
  private bellBadge: HTMLElement;
  private moreBtn!: HTMLButtonElement;
  private overflowBack: HTMLElement | null = null;
  private overflowCleanup: (() => void) | null = null;
  private pillThermal: HTMLElement;
  private pillMode: HTMLElement;
  private pillDb: HTMLElement;

  constructor(root: HTMLElement) {
    root.innerHTML = '';

    // top bar (v4 slim): mark + deck title + status pills + search + bell.
    const top = el('header', 'topbar');
    const mark = el('div', 'logo-mark');
    const titles = el('div');
    const t1 = el('div', 'title', 'cognos');
    const t2 = el('div', 'sub', 'cognitive os · alpine proot');
    titles.append(t1, t2);
    const spacer = el('div', 'spacer');
    this.pillThermal = el('span', 'pill', '—°C');
    this.pillMode = el('span', 'pill hot', 'heuristic');
    this.pillDb = el('span', 'pill', 'db …');
    this.bellBadge = el('span', 'pill', '🔔 0');
    this.bellBadge.style.cursor = 'pointer';
    this.bellBadge.title = 'Notifications — open Automations';
    this.bellBadge.addEventListener('click', () => this.show('auto'));
    const searchBtn = el('button', 'pill', '🔎') as HTMLButtonElement;
    searchBtn.title = 'Search & actions (Ctrl/⌘K)';
    searchBtn.addEventListener('click', () => this.palette?.open());
    top.append(mark, titles, spacer, this.pillDb, this.pillThermal, this.pillMode, searchBtn, this.bellBadge);
    root.append(top);

    // views
    this.chatView = new ChatView();
    this.consoleView = new ConsoleView();
    this.memoryView = new MemoryView();
    this.linuxView = new LinuxView();
    this.vaultView = new VaultView();
    this.storeView = new StoreView();
    this.autoView = new AutoView();
    this.agentView = new AgentView();
    for (const [id, v] of [
      ['chat', this.chatView.root],
      ['console', this.consoleView.root],
      ['memory', this.memoryView.root],
      ['linux', this.linuxView.root],
      ['vault', this.vaultView.root],
      ['store', this.storeView.root],
      ['auto', this.autoView.root],
      ['agent', this.agentView.root],
    ] as [DeckId, HTMLElement][]) {
      v.id = `view-${id}`;
      this.views.set(id, v);
      root.append(v);
    }

    // bottom nav (v4): 4 primary + More (overflow sheet for the other 4).
    const nav = el('nav', 'bottomnav');
    const primaryNav = PRIMARY_DECKS.slice(0, 4); // Chat, Memory, Agent, Linux
    for (const d of primaryNav) {
      const b = el('button', 'navbtn') as HTMLButtonElement;
      b.dataset.deck = d.id;
      b.append(el('span', 'ico', d.icon), el('span', '', d.label));
      b.addEventListener('click', () => this.show(d.id));
      this.navBtns.set(d.id, b);
      nav.append(b);
    }
    const moreBtn = el('button', 'navbtn') as HTMLButtonElement;
    this.moreBtn = moreBtn;
    moreBtn.dataset.deck = 'more';
    moreBtn.setAttribute('aria-haspopup', 'menu');
    moreBtn.setAttribute('aria-expanded', 'false');
    moreBtn.setAttribute('aria-controls', 'overflow-sheet');
    moreBtn.setAttribute('aria-label', 'More sections');
    moreBtn.append(el('span', 'ico', '•••'), el('span', '', 'More'));
    moreBtn.addEventListener('click', () => this.openOverflow(root));
    nav.append(moreBtn);
    root.append(nav);

    // v3.5 OS shell: command palette + global search.
    this.palette = mountPalette(root, {
      decks: DECKS,
      go: (id) => this.show(id as DeckId),
      goSearch: (q) => {
        this.show('memory');
        void this.memoryView.searchFromShell(q);
      },
      action: async (name) => {
        switch (name) {
          case 'new-chat':
            this.show('chat');
            await this.chatView.newChat();
            break;
          case 'task':
            this.show('chat');
            await this.chatView.taskSheet();
            break;
          case 'today':
          case 'nudges': // v3.8: Nudges row jumps to Chat Today (where nudges live)
            this.show('chat');
            await this.chatView.todaySheet();
            break;
          case 'eco-cycle':
            this.show('chat');
            await this.chatView.cycleEco();
            break;
          case 'catch-up':
            try {
              await post('/api/v1/eco', { catch_up: true });
              window.alert('Eco catch-up started.');
            } catch (e: any) {
              window.alert('Catch-up failed: ' + (e?.message || e));
            }
            break;
          case 'backfill':
            this.show('memory');
            try {
              const r: any = await post('/api/v1/memory/backfill?limit=500', {});
              window.alert(`Indexed ${r.indexed_this_pass ?? 0} episode(s). ${r.episodes_chunked}/${r.episodes_total} now recallable.`);
              void this.memoryView.refreshBackfillStatus();
            } catch (e: any) {
              window.alert('Backfill failed: ' + (e?.message || e));
            }
            break;
          case 'copy-diagnostics':
            this.show('vault');
            await this.vaultView.copyDiagnostics();
            break;
          case 'readiness':
            this.show('vault');
            await this.vaultView.refreshReadiness();
            break;
          default:
            break;
        }
      },
    });

    // Hash deep links: #/chat etc. (manual edits / back-forward / links).
    window.addEventListener('hashchange', () => {
      const id = location.hash.replace('#/', '').trim().toLowerCase() as DeckId;
      if (DECKS.some((d) => d.id === id) && id !== this.current) {
        this.show(id, { pushHash: false });
      }
      if (id === 'chat') this.maybeAssist();
    });

    // Keyboard: Ctrl/Cmd+K palette; 1-8 jump decks when not typing.
    window.addEventListener('keydown', (e) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        if (this.palette?.isOpen()) this.palette.close();
        else this.palette?.open();
        return;
      }
      if (e.ctrlKey || e.metaKey || e.altKey) return;
      const t = e.target as HTMLElement | null;
      const typing = !!t && (t.tagName === 'INPUT' || t.tagName === 'TEXTAREA' || t.tagName === 'SELECT' || t.isContentEditable);
      if (typing) return;
      if (this.palette?.isOpen()) return;
      const n = Number(e.key);
      if (n >= 1 && n <= DECKS.length) {
        e.preventDefault();
        this.show(DECKS[n - 1].id);
      }
    });
  }

  // v4 overflow bottom-sheet: Vault + overflow decks (Console/Auto/Store).
  private closeOverflow(focusMore = false): void {
    const back = this.overflowBack;
    if (!back) return;
    this.overflowBack = null;
    this.moreBtn?.setAttribute('aria-expanded', 'false');
    back.remove();
    this.overflowCleanup?.();
    this.overflowCleanup = null;
    if (focusMore) this.moreBtn?.focus();
  }

  private openOverflow(root: HTMLElement): void {
    // Idempotent: a second More tap (or keyboard activation) closes the
    // sheet instead of stacking another identical backdrop.
    if (this.overflowBack) {
      this.closeOverflow(true);
      return;
    }
    const back = el('div', 'sheet-back');
    this.overflowBack = back;
    const sheet = el('div', 'sheet');
    sheet.id = 'overflow-sheet';
    sheet.setAttribute('role', 'menu');
    sheet.setAttribute('aria-label', 'More sections');
    sheet.append(el('div', 'sheet-handle'));
    this.moreBtn?.setAttribute('aria-expanded', 'true');
    const vaultRow = el('button', 'sheet-row') as HTMLButtonElement;
    vaultRow.setAttribute('role', 'menuitem');
    vaultRow.innerHTML = `<span>⚿ Vault</span><span class="faint">providers · hardware · backup</span>`;
    vaultRow.addEventListener('click', () => { this.closeOverflow(); this.show('vault'); });
    sheet.append(vaultRow);
    for (const d of OVERFLOW_DECKS) {
      const row = el('button', 'sheet-row') as HTMLButtonElement;
      row.setAttribute('role', 'menuitem');
      row.innerHTML = `<span>${d.icon} ${d.label}</span><span class="faint">${d.hint}</span>`;
      row.addEventListener('click', () => { this.closeOverflow(); this.show(d.id); });
      sheet.append(row);
    }
    back.append(sheet);
    const onBackdropClick = (e: Event) => { if (e.target === back) this.closeOverflow(true); };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        this.closeOverflow(true);
      }
    };
    back.addEventListener('click', onBackdropClick);
    document.addEventListener('keydown', onKeyDown, true);
    this.overflowCleanup = () => {
      back.removeEventListener('click', onBackdropClick);
      document.removeEventListener('keydown', onKeyDown, true);
    };
    root.append(back);
    requestAnimationFrame(() => back.classList.add('open'));
    vaultRow.focus();
  }

  show(id: DeckId, opts?: { pushHash?: boolean }): void {
    // Navigation from the palette, bell, keyboard shortcuts, or a deep link
    // should never leave the More sheet floating over the new deck.
    if (this.overflowBack) this.closeOverflow();
    this.current = id;
    if (opts?.pushHash !== false) {
      const want = '#/' + id;
      if (location.hash !== want) {
        // replaceState keeps back/forward from stacking one entry per tap;
        // hashchange below still routes manual edits and deep links.
        history.replaceState(null, '', want);
      }
    }
    for (const [k, v] of this.views) v.classList.toggle('active', k === id);
    for (const [k, b] of this.navBtns) b.classList.toggle('on', k === id);
    // Vault lives only in the More sheet (it is not a visible primary tab),
    // so light the More button while any overflow-owned deck is active.
    this.moreBtn?.classList.toggle(
      'on',
      id === 'vault' || OVERFLOW_DECKS.some((d) => d.id === id),
    );
    if (!this.mounted.has(id)) {
      this.mounted.add(id);
      if (id === 'chat') this.chatView.mount();
      if (id === 'console') this.consoleView.mount();
      if (id === 'memory') this.memoryView.mount();
      if (id === 'linux') this.linuxView.mount();
      if (id === 'vault') this.vaultView.mount();
      if (id === 'store') this.storeView.mount();
      if (id === 'auto') this.autoView.mount();
      if (id === 'agent') this.agentView.mount();
    } else {
      if (id === 'chat') this.chatView.mount();
      if (id === 'console') void this.consoleView.refreshStatus();
      if (id === 'memory') void this.memoryView.refresh('');
      if (id === 'linux') { void this.linuxView.refreshTelemetry(); void this.linuxView.refreshProcs(); void this.linuxView.refreshLinux(); }
      if (id === 'vault') void this.vaultView.refreshDiag();
      if (id === 'store') void this.storeView.refresh();
      if (id === 'auto') this.autoView.mount();
      if (id === 'agent') this.agentView.mount();
    }
    const v = this.views.get(id);
    if (v) v.scrollTop = 0;
  }

  async refreshPills(): Promise<void> {
    try {
      const [h, snap, provs] = await Promise.all([
        get('/api/v1/health').catch(() => null),
        get('/api/v1/device/telemetry').catch(() => null),
        get('/api/v1/providers').catch(() => [] as any[]),
      ]);
      this.pillDb.textContent = h ? 'db ok' : 'db ?';
      this.pillDb.className = 'pill ' + (h ? 'ok' : 'bad');
      if (snap?.has_thermal) {
        this.pillThermal.textContent = `${Number(snap.thermal_max_c).toFixed(0)}°C`;
        this.pillThermal.className = 'pill ' + (snap.thermal_max_c > 70 ? 'bad' : snap.thermal_max_c > 55 ? 'hot' : '');
      } else {
        this.pillThermal.textContent = '—°C';
      }
      const on = (provs || []).filter((p: any) => p.enabled).length;
      this.pillMode.textContent = on ? `${on} provider${on === 1 ? '' : 's'}` : 'heuristic';
      this.pillMode.className = 'pill ' + (on ? 'ok' : 'hot');
      // unread notification badge
      try {
        const n = await get('/api/v1/notifications');
        const unread = n?.unread ?? 0;
        this.bellBadge.textContent = `🔔 ${unread}`;
        this.bellBadge.className = 'pill ' + (unread > 0 ? 'hot' : '');
      } catch { this.bellBadge.textContent = '🔔 ?'; }
    } catch {
      this.pillDb.textContent = 'offline';
      this.pillDb.className = 'pill bad';
    }
  }

  /** v3.6: ?assist=1 opens Chat in assist mode (power-button entry). */
  private maybeAssist(): void {
    try {
      const q = new URLSearchParams(location.search);
      if (q.get('assist') === '1') {
        this.chatView.mountAssist();
      }
    } catch { /* assist is best-effort presentation only */ }
  }

  start(): void {
    const initial = location.hash.replace('#/', '').trim().toLowerCase() as DeckId;
    this.show(DECKS.some((d) => d.id === initial) ? initial : 'chat');
    if (initial === 'chat' || !initial) this.maybeAssist();
    void this.refreshPills();
    window.setInterval(() => void this.refreshPills(), 15000);
  }
}

async function ensureToken(): Promise<boolean> {
  if (getToken()) {
    try { await get('/api/v1/health'); return true; } catch { /* fall through to prompt */ }
  }
  for (let i = 0; i < 3; i++) {
    const t = window.prompt('cognos API token (see data/token file or the daemon boot log):', getToken() || '');
    if (!t) return false;
    setToken(t.trim());
    try { await get('/api/v1/health'); return true; } catch { /* retry */ }
  }
  return false;
}

// PWA: offline shell cache (API always live). Registration failure is fine.
if ('serviceWorker' in navigator) {
  window.addEventListener('load', () => {
    navigator.serviceWorker.register('/sw.js').catch(() => {});
  });
}

async function boot(): Promise<void> {
  const root = document.getElementById('app');
  if (!root) return;
  const ok = await ensureToken();
  if (!ok) {
    root.innerHTML = '';
    const box = el('div', 'view active');
    box.style.paddingTop = '40px';
    box.append(el('h2', 'sec', 'cognos — token required'));
    const p = el('p', 'dim', 'This daemon is token-gated. Find the token in data/token (0600) or the boot log line "cognos token: …", then reload.');
    const btn = el('button', 'btn primary', 'Reload') as HTMLButtonElement;
    btn.addEventListener('click', () => location.reload());
    box.append(p, btn);
    root.append(box);
    return;
  }
  new App(root).start();
}

void boot();

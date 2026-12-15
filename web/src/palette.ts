// Command palette + global search (v3.5 OS shell): fuzzy-jump to decks,
// run quick actions, and search memory/facts/tasks through the existing
// authenticated endpoints. No new search index. Keyboard: Ctrl/Cmd+K,
// arrows, Enter, Esc. Touch: tap rows. Shortcuts 1-8 jump decks (handled
// by the App shell) unless typing in a field.
import { get, post } from './api';
import { el } from './util';

export interface PaletteDeck { id: string; label: string; icon: string }

export interface PaletteHost {
  decks: PaletteDeck[];
  go(id: string): void;
  goSearch(query: string): void;
  action(name: string): void | Promise<void>;
}

interface Row { title: string; hint?: string; run: () => void }

const QUICK_ACTIONS: { name: string; label: string; keywords: string }[] = [
  { name: 'new-chat', label: 'New chat', keywords: 'chat new conversation' },
  { name: 'task', label: '＋ Task (one sentence)', keywords: 'task remind reminder ping schedule' },
  { name: 'today', label: '☀ Today brief', keywords: 'today brief morning calendar inbox' },
  { name: 'nudges', label: '🧠 Nudges', keywords: 'nudges related suggestions memory proactive' },
  { name: 'eco-cycle', label: 'Cycle Eco mode', keywords: 'eco sentinel quiet always-on energy' },
  { name: 'catch-up', label: 'Run Eco catch-up now', keywords: 'eco catch up flush consolidate deferred' },
  { name: 'backfill', label: 'Backfill conversations into memory', keywords: 'backfill index episodes memory' },
  { name: 'copy-diagnostics', label: 'Copy redacted diagnostics', keywords: 'diagnostics copy export bug report' },
  { name: 'readiness', label: 'Open Setup & readiness', keywords: 'readiness setup health status' },
];

export function mountPalette(parent: HTMLElement, host: PaletteHost) {
  const back = el('div', 'palette-back');
  back.style.display = 'none';
  const sheet = el('div', 'palette');
  const input = document.createElement('input');
  input.className = 'field palette-input';
  input.type = 'search';
  input.placeholder = 'Search memory, jump to a deck, run an action…';
  const list = el('div', 'palette-list');
  const foot = el('div', 'dim palette-foot', '↑↓ navigate · Enter open · Esc close · 1–8 jump decks · Ctrl/⌘K toggle');
  sheet.append(input, list, foot);
  back.append(sheet);
  parent.append(back);

  let rows: Row[] = [];
  let selected = 0;
  let searchTimer: number | undefined;
  let searchSeq = 0;

  function render(): void {
    list.innerHTML = '';
    rows.forEach((r, i) => {
      const b = el('button', 'palette-row' + (i === selected ? ' on' : '')) as HTMLButtonElement;
      const t = el('span', 'palette-title', r.title);
      b.append(t);
      if (r.hint) b.append(el('span', 'dim palette-hint', r.hint));
      b.addEventListener('click', () => { close(); r.run(); });
      b.addEventListener('mouseenter', () => { selected = i; render(); });
      list.append(b);
    });
    if (!rows.length) list.append(el('div', 'dim', 'No matches.'));
  }

  function staticRows(q: string): Row[] {
    const out: Row[] = [];
    const ql = q.trim().toLowerCase();
    for (const d of host.decks) {
      if (!ql || `${d.label} ${d.id}`.toLowerCase().includes(ql)) {
        out.push({ title: `${d.icon} ${d.label}`, hint: 'deck', run: () => host.go(d.id) });
      }
    }
    for (const a of QUICK_ACTIONS) {
      if (!ql || `${a.label} ${a.keywords}`.toLowerCase().includes(ql)) {
        out.push({ title: a.label, hint: 'action', run: () => void host.action(a.name) });
      }
    }
    // v3.6: free-text reminder straight from the palette input.
    if (ql.startsWith('remind ') || ql.startsWith('ping me ') || ql.startsWith('in ')) {
      const text = q.trim();
      out.push({
        title: `⏰ Remind: “${text.slice(0, 80)}”`,
        hint: 'creates a task',
        run: () => {
          void (async () => {
            try {
              const p: any = await post('/api/v1/tasks/parse', { text });
              const r: any = await post('/api/v1/tasks', { text });
              window.alert(`⏰ ${r.task?.title || p.title || 'reminder'} — ${r.task?.fire_at ? new Date(r.task.fire_at).toLocaleString() : 'scheduled'}`);
            } catch (e: any) {
              window.alert('Could not create that reminder: ' + (e?.message || e) + '\nTry: remind me in 20 minutes to stretch');
            }
          })();
        },
      });
    }
    return out;
  }

  async function liveRows(q: string): Promise<Row[]> {
    const out: Row[] = [];
    const query = q.trim();
    if (query.length < 2) return out;
    const settled = await Promise.allSettled([
      get<any>(`/api/v1/search?q=${encodeURIComponent(query)}&limit=6`),
      get<any[]>(`/api/v1/graph/relations?active=true&limit=200`),
      get<any>(`/api/v1/tasks/list`),
    ]);
    if (settled[0].status === 'fulfilled') {
      const r = settled[0].value;
      const hits = [...(r.hits || []), ...(r.cartridge_hits || [])];
      for (const h of hits.slice(0, 5)) {
        const preview = String(h.text || '').split('\n')[0].slice(0, 90);
        out.push({ title: `“${preview}”`, hint: `memory · ${h.source || ''}`, run: () => host.goSearch(query) });
      }
    }
    if (settled[1].status === 'fulfilled') {
      const rels = settled[1].value || [];
      const ql = query.toLowerCase();
      const matched = rels.filter((r: any) => `${r.subject} ${r.predicate} ${r.object}`.toLowerCase().includes(ql));
      for (const r of matched.slice(0, 5)) {
        out.push({
          title: `${r.subject} ${r.predicate} ${r.object}`,
          hint: 'fact',
          run: () => host.goSearch(query),
        });
      }
    }
    // v3.7: context brief row when the query matches an entity.
    try {
      const cb: any = await get<any>(`/api/v1/memory/context?q=${encodeURIComponent(query)}`);
      const c = cb?.counts || {};
      if ((c.facts || 0) + (c.tasks || 0) + (c.notifications || 0) > 0) {
        out.push({
          title: `🧩 Context: ${cb.entity || query}`,
          hint: `${c.facts || 0} fact(s) · ${c.tasks || 0} task(s) · ${c.notifications || 0} notification(s)`,
          run: () => host.goSearch(query),
        });
      }
    } catch { /* context optional */ }
    if (settled[2].status === 'fulfilled') {
      const t = settled[2].value;
      const names: string[] = [
        ...((t.jobs || []).map((j: any) => j.name)),
        ...((t.charging_tasks || []).map((x: any) => x.name)),
        ...((t.watchers || []).map((x: any) => x.name)),
      ].filter(Boolean);
      const ql = query.toLowerCase();
      for (const n of names.filter((n: string) => n.toLowerCase().includes(ql)).slice(0, 5)) {
        out.push({ title: n, hint: 'task / job', run: () => host.go('vault') });
      }
    }
    return out;
  }

  async function refresh(): Promise<void> {
    const q = input.value;
    const seq = ++searchSeq;
    rows = staticRows(q);
    selected = 0;
    render();
    if (q.trim().length >= 2) {
      const live = await liveRows(q);
      if (seq !== searchSeq) return; // stale search finished late
      rows = [...rows, ...live];
      if (selected > rows.length - 1) selected = Math.max(0, rows.length - 1);
      render();
    }
  }

  function open(): void {
    back.style.display = '';
    input.value = '';
    void refresh();
    window.setTimeout(() => input.focus(), 30);
  }

  function close(): void {
    back.style.display = 'none';
    searchSeq++; // invalidate in-flight live search
  }

  function isOpen(): boolean {
    return back.style.display !== 'none';
  }

  input.addEventListener('input', () => {
    window.clearTimeout(searchTimer);
    searchTimer = window.setTimeout(() => void refresh(), 180);
  });

  input.addEventListener('keydown', (e) => {
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      if (rows.length) { selected = (selected + 1) % rows.length; render(); }
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      if (rows.length) { selected = (selected - 1 + rows.length) % rows.length; render(); }
    } else if (e.key === 'Enter') {
      e.preventDefault();
      const r = rows[selected];
      close();
      r?.run();
    } else if (e.key === 'Escape') {
      e.preventDefault();
      close();
    }
  });

  back.addEventListener('click', (e) => {
    if (e.target === back) close();
  });

  return { open, close, isOpen };
}

// Automations deck: trigger→action rules, notification inbox, tools/MCP/
// skills registry, persistent run history. The control room for v3 autonomy.
import { get, post, del } from '../api';
import { el, fmtDate, fmtBytes } from '../util';

export class AutoView {
  root: HTMLElement;
  private rulesBox: HTMLElement;
  private inboxBox: HTMLElement;
  private deviceList!: HTMLElement;
  private toolsBox: HTMLElement;
  private runsBox: HTMLElement;
  private bellBadge: HTMLElement | null = null;

  constructor() {
    this.root = el('section', 'view');
    this.root.append(el('h2', 'sec', 'Automations'));

    const intro = el('div', 'card');
    intro.append(
      el('h3', '', 'Rules fire on events · schedules · telemetry'),
      el('div', 'dim', 'Triggers: cron/interval, on-event (ingest_done, fact_learned, download_done, process_exit, chat_turn, run_done), telemetry thresholds (thermal>=70, mem_avail_mb<500, disk_free_gb<5), startup. Actions: agent goal, shell, notify, ingest URL, consolidate, decay, webhook. Every fire is logged below.'));
    this.root.append(intro);

    // --- new rule form ---
    const form = el('div', 'card');
    form.append(el('h3', '', 'New / edit rule'));
    const nameIn = input('rule name (e.g. morning-briefing)');
    const trigSel = select([['interval', 'Interval (e.g. 1h)'], ['cron', 'Cron (5-field)'], ['event', 'On event'], ['telemetry', 'Telemetry threshold'], ['startup', 'On startup']]);
    const exprIn = input('trigger: interval expr / cron / event name / thermal>=70');
    const actSel = select([['agent_goal', 'Run agent goal'], ['shell', 'Shell command'], ['notify', 'Notify'], ['ingest_url', 'Ingest URL'], ['consolidate', 'Consolidate memory'], ['decay_pass', 'Decay pass'], ['webhook', 'Webhook POST']]);
    const payloadIn = input('payload JSON: {"goal":"…"} / {"command":"…"} / {"url":"…"} / {"title":"…","body":"…"}');
    const saveBtn = el('button', 'btn primary', 'Save rule') as HTMLButtonElement;
    saveBtn.addEventListener('click', async () => {
      const name = nameIn.value.trim();
      if (!name) { window.alert('name required'); return; }
      let payload: any = {};
      const raw = payloadIn.value.trim();
      if (raw) {
        try { payload = JSON.parse(raw); } catch { window.alert('payload must be valid JSON'); return; }
      }
      try {
        await post('/api/v1/automations', {
          name, trigger_kind: trigSel.value, trigger_expr: exprIn.value.trim(),
          action: actSel.value, action_payload: payload,
        });
        void this.refreshRules();
      } catch (e: any) { window.alert(e.message); }
    });
    form.append(nameIn, row2(trigSel, exprIn), actSel, payloadIn, saveBtn);
    this.root.append(form);

    this.rulesBox = el('div', 'card');
    this.rulesBox.append(el('h3', '', 'Rules'));
    this.rulesBox.append(el('div', 'dim', 'Loading…'));
    this.root.append(this.rulesBox);

    // --- templates (v3.6 one-tap) ---
    const tplBox = el('div', 'card');
    tplBox.append(el('h3', '', 'Templates — one tap, done'));
    tplBox.append(el('div', 'dim', 'Built-in daily rhythms. Creating twice never duplicates — you get an honest “already set up”.'));
    const tplList = el('div');
    tplList.id = 'tpl-list';
    tplList.append(el('div', 'dim', 'Loading templates…'));
    tplBox.append(tplList);
    this.root.append(tplBox);
    this.tplList = tplList;

    // --- inbox ---
    this.inboxBox = el('div', 'card');
    this.inboxBox.append(el('h3', '', 'Notifications inbox'));
    const markAll = el('button', 'btn small', 'Mark all read') as HTMLButtonElement;
    markAll.addEventListener('click', async () => {
      try { await post('/api/v1/notifications', { id: 0 }); void this.refreshInbox(); } catch { /* noop */ }
    });
    this.inboxBox.append(markAll);
    this.inboxList = el('div');
    this.inboxBox.append(this.inboxList);
    this.root.append(this.inboxBox);

    // --- device notifications (v3.5 actionable) ---
    const devBox = el('div', 'card');
    devBox.append(el('h3', '', 'Device notifications'));
    devBox.append(el('div', 'dim', 'Real phone notifications captured by the wrapper listener. Actions run daemon-side; muting applies from now on.'));
    const devRefresh = el('button', 'btn small', 'Refresh') as HTMLButtonElement;
    devRefresh.addEventListener('click', () => void this.refreshDeviceNotifs());
    devBox.append(devRefresh);
    this.deviceList = el('div');
    devBox.append(this.deviceList);
    this.root.append(devBox);

    // --- tools / MCP / skills ---
    this.toolsBox = el('div', 'card');
    this.toolsBox.append(el('h3', '', 'Tools registry (custom · MCP · skills)'));
    const reloadBtn = el('button', 'btn small', 'Reload custom tools from data/tools/') as HTMLButtonElement;
    reloadBtn.addEventListener('click', async () => {
      try {
        const r = await post('/api/v1/tools/reload', {});
        window.alert(`loaded: ${(r.loaded || []).join(', ') || '(none)'}${r.errors && Object.keys(r.errors).length ? '\nerrors: ' + JSON.stringify(r.errors) : ''}`);
        void this.refreshTools();
      } catch (e: any) { window.alert(e.message); }
    });
    this.toolsBox.append(reloadBtn);
    this.toolsList = el('div');
    this.toolsBox.append(this.toolsList);
    this.root.append(this.toolsBox);

    // --- runs history ---
    this.runsBox = el('div', 'card');
    this.runsBox.append(el('h3', '', 'Run history (persistent)'));
    this.runsList = el('div');
    this.runsBox.append(this.runsList);
    this.root.append(this.runsBox);
  }

  private inboxList!: HTMLElement;
  private tplList!: HTMLElement;
  private toolsList!: HTMLElement;
  private runsList!: HTMLElement;

  mount(): void {
    void this.refreshRules();
    void this.refreshInbox();
    void this.refreshTools();
    void this.refreshRuns();
    void this.refreshTemplates();
  }

  async refreshTemplates(): Promise<void> {
    if (!this.tplList) return;
    try {
      const r: any = await get('/api/v1/templates');
      const items: any[] = r.templates || [];
      this.tplList.innerHTML = '';
      for (const t of items) {
        const row = el('div', 'kv');
        row.append(el('span', 'k', t.name), el('span', 'v', t.state === 'set_up' ? 'set up' + (t.detail ? ' · ' + t.detail : '') : (t.desc || '')));
        const btn = el('button', 'btn small' + (t.state === 'set_up' ? '' : ' primary'), t.state === 'set_up' ? 'Set up ✓' : 'Set up') as HTMLButtonElement;
        const status = el('span', 'dim', '');
        btn.addEventListener('click', async () => {
          btn.disabled = true;
          try {
            const res: any = await post('/api/v1/templates', { id: t.id });
            status.textContent = res.message || 'done';
          } catch (e: any) {
            status.textContent = 'failed: ' + e.message;
          }
          btn.disabled = false;
          void this.refreshTemplates();
        });
        row.append(btn, status);
        this.tplList.append(row);
      }
      if (!items.length) this.tplList.append(el('div', 'dim', 'No templates available.'));
    } catch {
      this.tplList.textContent = 'Templates unavailable.';
    }
  }

  async refreshRules(): Promise<void> {
    try {
      const rows = await get('/api/v1/automations');
      const list = this.rulesBox.querySelectorAll('.rule-row');
      list.forEach((n) => n.remove());
      if (!rows || !rows.length) {
        this.rulesBox.append(el('div', 'dim rule-row', 'No rules yet — create one above. Tip: an event rule on ingest_done with a notify action makes a great first test.'));
        return;
      }
      for (const r of rows) {
        const row = el('div', 'rule-row card');
        row.style.margin = '8px 0';
        const en = r.enabled ? '●' : '○';
        row.append(el('div', '', `${en} ${r.name}`));
        row.append(el('div', 'dim', `${r.trigger_kind} ${r.trigger_expr || ''} → ${r.action}${r.last_status ? ' · last: ' + r.last_status + (r.last_error ? ' (' + r.last_error + ')' : '') : ''}`));
        const delBtn = el('button', 'btn small danger', 'Delete') as HTMLButtonElement;
        delBtn.addEventListener('click', async () => {
          if (!window.confirm(`delete rule ${r.name}?`)) return;
          try { await del(`/api/v1/automations/${r.id}`); void this.refreshRules(); } catch (e: any) { window.alert(e.message); }
        });
        const firesBtn = el('button', 'btn small', 'Fires') as HTMLButtonElement;
        const firesOut = el('div', 'mono dim');
        firesBtn.addEventListener('click', async () => {
          try {
            const fires = await get(`/api/v1/automations/${r.id}/fires`);
            firesOut.textContent = !fires?.length ? '(no fires yet)' : fires.map((f: any) => `${f.fired_at} ${f.status} — ${f.detail}`).join('\n');
          } catch (e: any) { firesOut.textContent = e.message; }
        });
        row.append(row2(delBtn, firesBtn), firesOut);
        this.rulesBox.append(row);
      }
    } catch (e: any) {
      this.rulesBox.append(el('div', 'dim rule-row', 'failed to load rules: ' + e.message));
    }
  }

  private signalFilter = '';

  async refreshInbox(): Promise<void> {
    try {
      const band = this.signalFilter ? `?band=${encodeURIComponent(this.signalFilter)}` : '';
      const r: any = await get('/api/v1/notifications/signal' + band);
      const rows: any[] = r.notifications || [];
      this.inboxList.innerHTML = '';
      // v3.7 filter chips
      const fRow = el('div', 'chipsrow');
      for (const f of ['', 'now', 'soon', 'later', 'quiet']) {
        const b = el('button', 'chip' + (f === this.signalFilter ? ' on' : ''), f || 'All') as HTMLButtonElement;
        b.addEventListener('click', () => { this.signalFilter = f; void this.refreshInbox(); });
        fRow.append(b);
      }
      const counts = r.band_counts || {};
      fRow.append(el('span', 'dim mono', `now ${counts.now ?? 0} · soon ${counts.soon ?? 0} · later ${counts.later ?? 0} · quiet ${counts.quiet ?? 0}`));
      this.inboxList.append(fRow);
      if (!rows.length) {
        this.inboxList.append(el('div', 'dim', 'Inbox empty. Agent completions, rule failures, and health digests land here.'));
        return;
      }
      for (const n of rows) {
        const item = el('div', 'card');
        item.style.margin = '8px 0';
        item.append(el('div', '', `${n.read ? '' : '● '}${n.title}`));
        item.append(el('div', 'dim', fmtDate(n.created_at) + ' · ' + (n.kind || 'info')));
        item.append(this.signalLine(n));
        if (n.body) {
          const body = el('div', 'mono');
          body.style.whiteSpace = 'pre-wrap';
          body.style.wordBreak = 'break-word';
          body.textContent = n.body;
          item.append(body);
        }
        item.append(this.actionRow('notification', n.id, !!n.read));
        this.inboxList.append(item);
      }
    } catch { /* inbox unavailable */ }
    void this.refreshDeviceNotifs();
  }

  // v3.7 signal: band chip + reason line ("Why now?" details are the line itself).
  private signalLine(n: any): HTMLElement {
    const wrap = el('div', 'row');
    const band = String(n.priority_band || 'later');
    const score = Number(n.priority_score ?? 0);
    const glyph: Record<string, string> = { now: '🔴 now', soon: '🟠 soon', later: '⚪ later', quiet: '🌙 quiet' };
    wrap.append(el('span', 'chip', `${glyph[band] || band} · ${score}`));
    const reasons: string[] = (n.priority_reasons || []) as string[];
    if (reasons.length) wrap.append(el('span', 'dim mono', reasons.join(' · ')));
    return wrap;
  }

  private actionRow(kind: string, id: number, read: boolean): HTMLElement {
    const wrap = el('div', 'row');
    const status = el('span', 'dim', '');
    const run = async (payload: any) => {
      try {
        const r: any = await post('/api/v1/notifications/action', { kind, id, ...payload });
        status.textContent = r.message || 'done';
      } catch (e: any) {
        status.textContent = 'failed: ' + e.message;
      }
      void this.refreshInbox();
    };
    const act = (action: string, label: string, extra?: any): HTMLButtonElement => {
      const b = el('button', 'btn small', label) as HTMLButtonElement;
      b.addEventListener('click', () => void run({ action, ...(extra || {}) }));
      return b;
    };
    wrap.append(
      act('done', '✓ Done'),
    );
    // v3.6 snooze choices: 15m / 1h / Tonight / Tomorrow.
    const now = new Date();
    const tonight = new Date(now); tonight.setHours(21, 0, 0, 0);
    const tom = new Date(now); tom.setDate(tom.getDate() + 1); tom.setHours(9, 0, 0, 0);
    const minsTonight = Math.max(1, Math.round((tonight.getTime() - now.getTime()) / 60000));
    const minsTom = Math.max(1, Math.round((tom.getTime() - now.getTime()) / 60000));
    wrap.append(
      act('snooze', '⏰ 15m', { minutes: 15 }),
      act('snooze', '⏰ 1h', { minutes: 60 }),
      act('snooze', '🌙 Tonight', { minutes: minsTonight }),
      act('snooze', '☀ Tomorrow', { minutes: minsTom }),
      act('task', '＋ Task'),
      act('note', '📝 Note'),
      act('calendar', '📅 Calendar'),
    );
    if (kind === 'device_notification') {
      wrap.append(act('mute_app', '🔇 Mute app'));
    }
    wrap.append(
      act('important', '★ Important'),
      act('unimportant', 'Not important'),
    );
    if (!read) wrap.append(act('dismiss', 'Dismiss'));
    wrap.append(status);
    return wrap;
  }

  async refreshDeviceNotifs(): Promise<void> {
    if (!this.deviceList) return;
    try {
      const band = this.signalFilter ? `?band=${encodeURIComponent(this.signalFilter)}` : '';
      const r: any = await get('/api/v1/notifications/signal' + band);
      const rows: any[] = r.device_notifications || [];
      const groups: any[] = r.groups?.device_notification || [];
      this.deviceList.innerHTML = '';
      if (!rows.length) {
        this.deviceList.append(el('div', 'dim', 'No device notifications captured yet. Grant Notification access in the wrapper app (Set up row), then notifications appear here.'));
        return;
      }
      // v3.7 grouped headers (collapse repeated packages; items below).
      if (groups.length > 1) {
        for (const g of groups) {
          const grow = el('div', 'kv');
          grow.append(el('span', 'k', `${g.key} ×${g.count}`), el('span', 'v', `${g.summary || ''} · ${g.unread} unread`));
          grow.append(this.signalLine(g.newest || {}));
          this.deviceList.append(grow);
        }
      }
      for (const n of rows.slice(0, 20)) {
        const item = el('div', 'card');
        item.style.margin = '8px 0';
        item.append(el('div', '', `${n.title || '(no title)'} — ${n.pkg}`));
        item.append(el('div', 'dim', fmtDate(n.posted_at)));
        item.append(this.signalLine(n));
        if (n.text) {
          const body = el('div', 'mono');
          body.style.whiteSpace = 'pre-wrap';
          body.style.wordBreak = 'break-word';
          body.textContent = n.text;
          item.append(body);
        }
        item.append(this.actionRow('device_notification', n.id, false));
        this.deviceList.append(item);
      }
    } catch { /* device list optional */ }
  }

  async refreshTools(): Promise<void> {
    try {
      const r = await get('/api/v1/tools');
      const tools = r.tools || [];
      this.toolsList.innerHTML = '';
      const groups: Record<string, any[]> = {};
      for (const t of tools) (groups[t.source] ||= []).push(t);
      for (const [src, list] of Object.entries(groups)) {
        this.toolsList.append(el('div', 'dim', `${src} (${list.length})`));
        const wrap = el('div', 'chips');
        for (const t of list) {
          const c = el('button', 'chip', t.name) as HTMLButtonElement;
          c.title = `${t.description || ''}${t.parameters ? '\n' + t.parameters : ''}${t.permissions?.length ? '\nperms: ' + t.permissions.join(',') : ''}`;
          c.addEventListener('click', () => window.alert(`${t.name} [${src}]\n${t.description || ''}\nparams: ${t.parameters || '(none)'}`));
          wrap.append(c);
        }
        this.toolsList.append(wrap);
      }
      // skills row
      try {
        const skills = await get('/api/v1/skills');
        if (skills?.length) {
          this.toolsList.append(el('div', 'dim', `skills (${skills.length})`));
          const wrap = el('div', 'chips');
          for (const sk of skills) {
            const c = el('button', 'chip', `✦ ${sk.name} · ${sk.success_count}/${sk.run_count}`) as HTMLButtonElement;
            c.title = sk.goal;
            c.addEventListener('click', async () => {
              try {
                const run = await post(`/api/v1/skills/${sk.id}/run`, {});
                window.alert(`skill run started: ${run.run_id}`);
              } catch (e: any) { window.alert(e.message); }
            });
            wrap.append(c);
          }
          this.toolsList.append(wrap);
        }
      } catch { /* skills optional */ }
    } catch (e: any) {
      this.toolsList.textContent = 'failed to load tools: ' + e.message;
    }
  }

  async refreshRuns(): Promise<void> {
    try {
      const r = await get('/api/v1/agent/runs/list');
      const runs = r.runs || [];
      this.runsList.innerHTML = '';
      if (!runs.length) {
        this.runsList.append(el('div', 'dim', 'No persisted runs yet. Successful runs auto-save as skills above.'));
        return;
      }
      for (const run of runs.slice(0, 20)) {
        const item = el('div', 'card');
        item.style.margin = '8px 0';
        item.append(el('div', '', `${run.status} · ${run.goal}`));
        item.append(el('div', 'dim', `${fmtDate(run.started_at)} · ${run.source || 'user'} · ${run.id}${run.error ? ' · ' + run.error : ''}`));
        const viewBtn = el('button', 'btn small', 'Steps') as HTMLButtonElement;
        const out = el('div', 'mono dim');
        viewBtn.addEventListener('click', async () => {
          try {
            const rec = await get(`/api/v1/agent/runs/${run.id}`);
            out.textContent = (rec.steps || []).map((s: any) => `${s.success ? '✓' : '✗'} ${s.tool} ${s.err || ''}\n${(s.output || '').slice(0, 300)}`).join('\n\n') || '(no steps)';
          } catch (e: any) { out.textContent = e.message; }
        });
        item.append(viewBtn, out);
        this.runsList.append(item);
      }
    } catch { /* optional */ }
  }
}

function input(placeholder: string): HTMLInputElement {
  const i = document.createElement('input');
  i.className = 'field';
  i.placeholder = placeholder;
  i.style.marginTop = '8px';
  return i;
}

function select(opts: [string, string][]): HTMLSelectElement {
  const s = document.createElement('select');
  s.className = 'field';
  s.style.marginTop = '8px';
  for (const [v, l] of opts) {
    const o = document.createElement('option');
    o.value = v; o.textContent = l; s.append(o);
  }
  return s;
}

function row2(a: HTMLElement, b: HTMLElement): HTMLElement {
  const r = el('div', 'row');
  r.style.marginTop = '8px';
  r.append(a, b);
  return r;
}

export { fmtBytes };

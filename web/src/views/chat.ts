// Chat deck (v3.2): normal-messenger view. Bubbles, small timestamps,
// typing indicator while streaming, auto-growing composer, eco chip,
// one-sentence tasks. Console remains the pro deck (X-Ray, pickers).
import { cronosAnswerDecision, get, getToken, post, streamChat } from '../api';
import { el, fmtDate } from '../util';

interface ChatMsg { role: string; content: string; created_at?: string }

export class ChatView {
  root: HTMLElement;
  private msgs: HTMLElement;
  private input: HTMLTextAreaElement;
  private sendBtn: HTMLButtonElement;
  private ecoChip: HTMLElement;
  private ecoMode = 'auto';
  private sessionId = 0;
  private busy = false;
  private abort: (() => void) | undefined;
  private pendingAttachments: { id: number; name: string }[] = [];
  private attBar: HTMLElement;
  private fileInput: HTMLInputElement;
  private recorder: MediaRecorder | null = null;
  private recChunks: Blob[] = [];
  private micBtn: HTMLButtonElement;
  private emptyState: HTMLElement;
  private todayBtn?: HTMLElement;
  private todayBox?: HTMLElement;

  constructor() {
    this.root = el('section', 'view');

    // header: eco chip + new chat + task
    const head = el('div', 'chathead');
    this.ecoChip = el('button', 'pill ecochip', '🌿 Eco …') as HTMLElement;
    this.ecoChip.title = 'Eco Sentinel — tap to cycle Auto / Quiet / Always-on';
    this.ecoChip.addEventListener('click', () => void this.cycleEco());
    const todayBtn = el('button', 'btn small', '☀ Today');
    todayBtn.title = 'Today: calendar, inbox, jobs, eco';
    todayBtn.addEventListener('click', () => void this.todaySheet());
    const taskBtn = el('button', 'btn small', '＋ Task');
    taskBtn.addEventListener('click', () => void this.taskSheet());
    const newBtn = el('button', 'btn small', '＋ New chat');
    newBtn.addEventListener('click', () => void this.newChat());
    head.append(todayBtn, taskBtn, newBtn);
    this.root.append(head);

    // messages
    this.msgs = el('div', 'chatmsgs');
    this.root.append(this.msgs);

    // empty state (hidden once history loads)
    this.emptyState = el('div', 'chatempty');
    const greet = el('div', 'chatgreet', `Hey 👋 I'm cognos — I remember our past chats, and I know what time it is. Ask me anything.`);
    this.emptyState.append(greet);
    const chips = el('div', 'chipsrow');
    for (const s of ['What do you remember about me?', "What's on my calendar?", 'Turn on Eco Sentinel']) {
      const c = el('button', 'chip', s) as HTMLButtonElement;
      c.addEventListener('click', () => {
        if (s === 'Turn on Eco Sentinel') void this.setEco('quiet');
        else { this.input.value = s; this.send(); }
      });
      chips.append(c);
    }
    this.todayBox = el('div', 'todaybox');
    this.emptyState.append(chips, this.todayBox);
    this.msgs.append(this.emptyState);

    // attachment bar
    this.attBar = el('div', 'attbar');
    this.root.append(this.attBar);

    // composer
    const comp = el('div', 'composer chatcomp');
    this.input = document.createElement('textarea');
    this.input.className = 'field chatin';
    this.input.placeholder = 'Message cognos…';
    this.input.rows = 1;
    this.input.addEventListener('keydown', (e) => {
      if (e.key === 'Enter' && !e.shiftKey) { e.preventDefault(); this.send(); }
    });
    this.input.addEventListener('input', () => this.autogrow());
    const attBtn = el('button', 'btn iconbtn', '📎') as HTMLButtonElement;
    attBtn.title = 'Attach a file';
    this.fileInput = document.createElement('input');
    this.fileInput.type = 'file';
    this.fileInput.accept = 'image/*,audio/*,text/*,.pdf,.md,.txt';
    this.fileInput.style.display = 'none';
    this.fileInput.addEventListener('change', () => {
      const f = this.fileInput.files?.[0];
      if (f) void this.uploadAttachment(f);
      this.fileInput.value = '';
    });
    attBtn.addEventListener('click', () => this.fileInput.click());
    const attachWrap = el('span');
    attachWrap.append(attBtn, this.fileInput);
    this.micBtn = el('button', 'btn iconbtn', '🎙') as HTMLButtonElement;
    this.micBtn.title = 'Voice note (hold-tap to record; sends as text)';
    this.micBtn.addEventListener('click', () => void this.toggleRec());
    this.sendBtn = el('button', 'btn primary sendbtn', '↑') as HTMLButtonElement;
    this.sendBtn.addEventListener('click', () => {
      if (this.busy) { this.abort?.(); return; }
      this.send();
    });
    comp.append(attachWrap, this.input, this.micBtn, this.sendBtn);
    this.root.append(comp);
  }

  mount(): void {
    void this.refreshEco();
    void this.loadHistory();
    void this.refreshTodayBox();
  }

  /** v3.6 assist mode (?assist=1): Today brief first, composer focused,
      quick chips wired to the same handlers as the normal buttons. */
  mountAssist(): void {
    this.mount();
    this.root.classList.add('assist-mode');
    const hasMic = typeof window !== 'undefined' && 'MediaRecorder' in window && !!(navigator as any).mediaDevices?.getUserMedia;
    const chips = el('div', 'chipsrow assistchips');
    const mk = (label: string, fn: () => void, show = true) => {
      if (!show) return;
      const b = el('button', 'chip', label) as HTMLButtonElement;
      b.addEventListener('click', fn);
      chips.append(b);
    };
    mk('☀ Today', () => void this.todaySheet());
    mk('⏰ Remind me…', () => void this.taskSheet());
    mk('🧠 Remember…', () => { this.input.value = 'remember: '; this.autogrow(); this.input.focus(); });
    mk('📅 Calendar', () => this.gotoDeck('auto'));
    mk('🎙 Talk', () => void this.toggleRec(), hasMic);
    if (!hasMic) chips.append(el('span', 'dim', '🎙 voice unavailable in this browser'));
    // Assist card sits above messages: Today brief first.
    const card = el('div', 'card assistcard');
    card.append(el('div', 'dim', 'Assistant — Today at a glance. Type or talk; tap a chip for quick actions.'));
    card.append(chips);
    this.root.insertBefore(card, this.root.children[1] || null);
    window.setTimeout(() => this.input.focus(), 300);
  }

  // --- today sheet (v3.5) ---

  private gotoDeck(id: string): void {
    const btn = document.querySelector(`button[data-deck="${id}"]`) as HTMLButtonElement | null;
    btn?.click();
    location.hash = '#/' + id;
  }

  async refreshTodayBox(): Promise<void> {
    if (!this.todayBox) return;
    try {
      const d: any = await get('/api/v1/today');
      this.todayBox.innerHTML = '';

      const now = d.now || {};
      const head = el('div', 'kv');
      head.append(el('span', 'k', 'now'), el('span', 'v', `${now.clock || ''} · eco ${now.eco_state || '?'}${now.eco_reasons?.length ? ' (' + now.eco_reasons.join('; ') + ')' : ''}`));
      this.todayBox.append(head);

      const cal = d.calendar || {};
      const calRow = el('div', 'kv');
      const calText = cal.status === 'ok'
        ? `${cal.count} upcoming (2 days)`
        : 'unavailable — bridge unreachable (unknown, not free)';
      calRow.append(el('span', 'k', 'calendar'), el('span', 'v', calText));
      this.todayBox.append(calRow);

      const inbox = d.inbox || {};
      const inRow = el('div', 'kv');
      inRow.append(el('span', 'k', 'inbox'), el('span', 'v', `${inbox.unread ?? 0} unread`));
      this.todayBox.append(inRow);

      const dev = d.device_notifications || {};
      const devRow = el('div', 'kv');
      devRow.append(el('span', 'k', 'device'), el('span', 'v', `${dev.count_shown ?? 0} recent notification(s)`));
      this.todayBox.append(devRow);

      const jobs = d.jobs || {};
      const jobRow = el('div', 'kv');
      const failedTxt = (jobs.failed || []).length ? `failed: ${(jobs.failed || []).join(', ')}` : 'no failures';
      jobRow.append(el('span', 'k', 'jobs'), el('span', 'v', failedTxt));
      this.todayBox.append(jobRow);

      const mem = d.memory || {};
      const memRow = el('div', 'kv');
      memRow.append(el('span', 'k', 'memory'), el('span', 'v', `${mem.episodes_indexed}/${mem.episodes_total} episodes indexed`));
      this.todayBox.append(memRow);

      const rdy = d.readiness || {};
      const rRow = el('div', 'kv');
      rRow.append(el('span', 'k', 'setup'), el('span', 'v', `${rdy.worst || 'ok'}${rdy.worst_item ? ' (' + rdy.worst_item + ')' : ''}`));
      this.todayBox.append(rRow);

      // v3.6 away section
      const away = d.away || {};
      if (away.status === 'ok') {
        const dn = away.device_notifications || {};
        const awayRow = el('div', 'kv');
        const awayText = `away ${away.away_text || '?'} · ${dn.count ?? 0} notification(s)${away.failed_jobs ? ' · ' + away.failed_jobs + ' failing job' : ''}${away.facts_learned ? ' · ' + away.facts_learned + ' fact(s)' : ''}`;
        awayRow.append(el('span', 'k', '🌙 away'), el('span', 'v', awayText));
        const tap = el('button', 'btn small', 'Triage') as HTMLButtonElement;
        tap.addEventListener('click', () => this.gotoDeck('auto'));
        awayRow.append(tap);
        this.todayBox.append(awayRow);
      } else if (away.status === 'unknown') {
        const unk = el('div', 'kv');
        unk.append(el('span', 'k', '🌙 away'), el('span', 'v', 'unknown — ' + (away.reason || 'no screen transitions yet')));
        this.todayBox.append(unk);
      }

      // v3.7 signal section: top priority items with reasons.
      const sig = d.signal || {};
      const sigTop: any[] = sig.top || [];
      if (sigTop.length) {
        this.todayBox.append(el('div', 'dim mono', '— signal —'));
        for (const it of sigTop.slice(0, 4)) {
          const row = el('div', 'kv');
          const bandGlyph: Record<string, string> = { now: '🔴', soon: '🟠', later: '⚪', quiet: '🌙' };
          const reasons = (it.priority_reasons || []).join(' · ');
          row.append(el('span', 'k', `${bandGlyph[it.priority_band] || ''} ${it.priority_band || ''}`), el('span', 'v', `${it.title || ''}${reasons ? ' (' + reasons + ')' : ''}`));
          const open = el('button', 'btn small', 'Open') as HTMLButtonElement;
          open.addEventListener('click', () => this.gotoDeck('auto'));
          row.append(open);
          this.todayBox.append(row);
        }
      }

      // v3.9 knowledge-update lines (supersession receipts, capped).
      const ku: any[] = mem.knowledge_updates || [];
      if (ku.length) {
        this.todayBox.append(el('div', 'dim mono', '— changed facts —'));
        for (const u of ku.slice(0, 3)) {
          const row = el('div', 'kv');
          row.append(el('span', 'k', '🔁 ' + (u.subject || '') + ' · ' + (u.predicate || '')),
            el('span', 'v', `${u.old_object || ''} → ${u.new_object || ''}`));
          const open = el('button', 'btn small', 'Open') as HTMLButtonElement;
          open.addEventListener('click', () => this.gotoDeck('memory'));
          row.append(open);
          this.todayBox.append(row);
        }
      }

      // v3.8 related-memory nudges ("because you saved this"): Open
      // records the outcome before navigating; Not relevant and
      // Snooze entity train future nudges down. Quality line on top.
      const nud = d.nudges || {};
      const nItems: any[] = nud.items || [];
      const nStats = nud.stats_28d || {};
      const qualityLine = nStats.created > 0
        ? `${nStats.created} in 28d · ${Math.round(Number(nStats.acceptance_rate || 0))}% opened`
        : '';
      if (nItems.length || nud.quiet_held > 0 || qualityLine) {
        this.todayBox.append(el('div', 'dim mono',
          '— related to what just arrived —' +
          (qualityLine ? ` (${qualityLine})` : '') +
          (nud.quiet_held > 0 ? ` · ${nud.quiet_held} held by quiet hours` : '')));
        for (const n of nItems.slice(0, 3)) {
          const row = el('div', 'kv');
          const bandTxt = n.band ? ` [${n.band}]` : '';
          const confTxt = typeof n.confidence === 'number' && n.confidence > 0 ? ` · conf ${n.confidence}` : '';
          row.append(el('span', 'k', '🧠 ' + (n.title || 'Related') + bandTxt), el('span', 'v', (n.reason || n.body || '') + confTxt));
          const open = el('button', 'btn small', 'Open') as HTMLButtonElement;
          open.addEventListener('click', async () => {
            try { await post('/api/v1/memory/nudges/dismiss', { id: n.id, opened: true }); } catch { /* noop */ }
            this.gotoDeck('memory');
          });
          const nr = el('button', 'btn small', 'Not relevant') as HTMLButtonElement;
          nr.addEventListener('click', async () => {
            try { await post('/api/v1/memory/nudges/dismiss', { id: n.id, verdict: 'not_relevant' }); } catch { /* noop */ }
            void this.refreshTodayBox();
          });
          const snooze = el('button', 'btn small', 'Snooze entity') as HTMLButtonElement;
          snooze.addEventListener('click', async () => {
            try { await post('/api/v1/memory/nudges/dismiss', { id: n.id, snooze_days: 7 }); } catch { /* noop */ }
            void this.refreshTodayBox();
          });
          const dis = el('button', 'btn small', 'Dismiss') as HTMLButtonElement;
          dis.addEventListener('click', async () => {
            try { await post('/api/v1/memory/nudges/dismiss', { id: n.id }); } catch { /* noop */ }
            void this.refreshTodayBox();
          });
          row.append(open, nr, snooze, dis);
          this.todayBox.append(row);
        }
      }

      const sugWrap = el('div', 'chipsrow');
      for (const sg of (d.suggestions || [])) {
        const chip = el('button', 'chip', sg.text) as HTMLButtonElement;
        chip.title = sg.text;
        chip.addEventListener('click', () => {
          if (sg.action === 'catch_up') {
            void post('/api/v1/eco', { catch_up: true }).then(() => void this.refreshTodayBox()).catch(() => void this.refreshTodayBox());
            return;
          }
          if (sg.action === 'backfill') {
            void post('/api/v1/memory/backfill?limit=500', {}).then(() => void this.refreshTodayBox()).catch(() => void this.refreshTodayBox());
            return;
          }
          if (sg.deck) this.gotoDeck(sg.deck);
        });
        sugWrap.append(chip);
      }
      if (sugWrap.children.length) this.todayBox.append(sugWrap);
    } catch {
      if (this.todayBox) this.todayBox.textContent = 'Today unavailable (daemon unreachable).';
    }
  }

  async todaySheet(): Promise<void> {
    await this.refreshTodayBox();
    if (this.todayBox) {
      this.todayBox.scrollIntoView({ behavior: 'smooth', block: 'center' });
    }
  }

  private autogrow(): void {
    this.input.style.height = 'auto';
    this.input.style.height = Math.min(this.input.scrollHeight, 120) + 'px';
  }

  private scroll(): void {
    requestAnimationFrame(() => {
      const v = this.msgs;
      v.scrollTop = v.scrollHeight;
    });
  }

  private setEmptyVisible(vis: boolean): void {
    this.emptyState.style.display = vis ? '' : 'none';
  }

  // --- Cronos Stage 11: structured blocks (questionnaire/files/choices) ---

  private renderBlocks(blocks: any[]): void {
    for (const b of blocks || []) {
      if (!b || typeof b !== 'object') continue;
      if (b.type === 'questionnaire') this.renderQuestionnaire(b);
      else if (b.type === 'choices') this.renderChoices(b);
      else if (b.type === 'files') this.renderFiles(b);
    }
    this.scroll();
  }

  private renderQuestionnaire(b: any): void {
    const wrap = el('div', 'brow them');
    const card = el('div', 'bubble bthem qcard');
    if (b.title) card.append(el('div', 'qtitle', String(b.title)));
    const answers: Record<string, string> = {};
    const questions: any[] = Array.isArray(b.questions) ? b.questions : [];
    for (const q of questions) {
      card.append(el('div', 'qprompt', String(q.prompt || '')));
      const opts = el('div', 'chipsrow');
      for (const o of q.options || []) {
        const chip = el('button', 'chip', String(o.label || o.id)) as HTMLButtonElement;
        if (o.description) chip.title = String(o.description);
        chip.addEventListener('click', () => {
          answers[q.id] = String(o.id);
          opts.querySelectorAll('.chip').forEach((n) => n.classList.remove('sel'));
          chip.classList.add('sel');
        });
        opts.append(chip);
      }
      card.append(opts);
      const custom = document.createElement('input');
      custom.className = 'field qcustom';
      custom.placeholder = 'Or type your own answer…';
      custom.addEventListener('input', () => { answers[q.id] = custom.value; });
      card.append(custom);
    }
    const row = el('div', 'chipsrow');
    const submit = el('button', 'btn primary small', 'Send answer') as HTMLButtonElement;
    submit.addEventListener('click', () => void this.submitQuestionnaire(b, answers, card));
    const skip = el('button', 'btn small', 'Skip (none)') as HTMLButtonElement;
    skip.addEventListener('click', async () => {
      await this.answerDecision(b.decision_id, 'skipped', { skipped: true });
      card.append(el('div', 'dim', 'Skipped — Cronos will proceed without this step.'));
      submit.disabled = true; skip.disabled = true;
    });
    row.append(submit, skip);
    card.append(row);
    wrap.append(card);
    this.msgs.append(wrap);
    this.setEmptyVisible(false);
  }

  private async submitQuestionnaire(b: any, answers: Record<string, string>, card: HTMLElement): Promise<void> {
    const filled = Object.values(answers).some((v) => String(v).trim() !== '');
    const decisionId = Number(b.decision_id) || 0;
    if (decisionId > 0) {
      try {
        await cronosAnswerDecision(decisionId, 'answered', { answers });
      } catch (e: any) {
        card.append(el('div', 'dim', 'Could not save answer: ' + (e?.message || e)));
        return;
      }
      card.append(el('div', 'dim', 'Answer saved ✓'));
    }
    // Continue the conversation with the answer (works with or without a
    // persisted decision id — the model sees the user's choice verbatim).
    const summary = Object.entries(answers)
      .filter(([, v]) => String(v).trim() !== '')
      .map(([k, v]) => `${k}: ${v}`)
      .join('; ');
    if (summary) {
      this.input.value = `Answer: ${summary}`;
      this.autogrow();
      this.send();
    } else if (!filled) {
      card.append(el('div', 'dim', 'Pick an option or type an answer first.'));
    }
  }

  private async answerDecision(id: any, status: string, answer: any): Promise<void> {
    const n = Number(id) || 0;
    if (!n) return;
    try { await cronosAnswerDecision(n, status, answer); } catch { /* best-effort */ }
  }

  private renderChoices(b: any): void {
    const wrap = el('div', 'brow them');
    const card = el('div', 'bubble bthem qcard');
    card.append(el('div', 'qprompt', String(b.prompt || 'Which one did you mean?')));
    const opts = el('div', 'chipsrow');
    for (const o of b.options || []) {
      const label = String(o.label || o.source || 'candidate');
      const chip = el('button', 'chip', label) as HTMLButtonElement;
      if (o.preview) chip.title = String(o.preview);
      chip.addEventListener('click', () => {
        this.input.value = `Use this one: ${label}${o.preview ? ' — ' + String(o.preview).slice(0, 120) : ''}`;
        this.autogrow();
        this.send();
      });
      opts.append(chip);
    }
    card.append(opts);
    wrap.append(card);
    this.msgs.append(wrap);
    this.setEmptyVisible(false);
  }

  private renderFiles(b: any): void {
    const wrap = el('div', 'brow them');
    const card = el('div', 'bubble bthem qcard');
    card.append(el('div', 'qprompt', 'Found file(s)'));
    for (const it of b.items || []) {
      const row = el('div', 'kv');
      row.append(el('span', 'k', String(it.label || it.source || 'file')),
        el('span', 'v', String(it.preview || '').slice(0, 140)));
      const use = el('button', 'btn small', 'Use') as HTMLButtonElement;
      use.addEventListener('click', () => {
        this.input.value = `Use file: ${String(it.label || it.source || '')}`;
        this.autogrow();
        this.send();
      });
      row.append(use);
      card.append(row);
    }
    wrap.append(card);
    this.msgs.append(wrap);
    this.setEmptyVisible(false);
  }

  private bubble(role: string, text: string, when?: string): { wrap: HTMLElement; body: HTMLElement } {
    const wrap = el('div', 'brow ' + (role === 'user' ? 'me' : 'them'));
    const b = el('div', 'bubble ' + (role === 'user' ? 'bme' : 'bthem'));
    const body = el('div', 'btext');
    body.textContent = text;
    b.append(body);
    if (when) b.append(el('div', 'btime', fmtDate(when)));
    wrap.append(b);
    this.msgs.append(wrap);
    this.setEmptyVisible(false);
    this.scroll();
    return { wrap, body };
  }

  async loadHistory(): Promise<void> {
    try {
      const sessions: any[] = await get('/api/v1/sessions');
      if (!sessions?.length) return;
      // latest updated session first (ListSessions orders by updated_at desc)
      const sess = sessions[0];
      this.sessionId = Number(sess.id) || 0;
      const eps: ChatMsg[] = await get(`/api/v1/sessions/${this.sessionId}/episodes`);
      if (!eps?.length) return;
      // keep last 50, oldest→newest as stored
      for (const e of eps.slice(-50)) {
        if (e.role === 'user' || e.role === 'assistant') {
          this.bubble(e.role, e.content, e.created_at);
          // Persisted blocks (questionnaires survive reload).
          const raw: any = (e as any).blocks_json ?? (e as any).blocks;
          if (raw) {
            try {
              const parsed = typeof raw === 'string' ? JSON.parse(raw) : raw;
              if (Array.isArray(parsed) && parsed.length) this.renderBlocks(parsed);
            } catch { /* legacy/plain messages */ }
          }
        }
      }
      this.scroll();
    } catch { /* history is best-effort; empty state stays */ }
  }

  async newChat(): Promise<void> {
    try {
      const r = await post('/api/v1/sessions', { title: '', mode: 'auto_hybrid' });
      this.sessionId = Number(r.id) || 0;
      this.msgs.querySelectorAll('.brow').forEach((n) => n.remove());
      this.setEmptyVisible(true);
      this.scroll();
    } catch (e: any) {
      window.alert('Could not start a new chat: ' + (e?.message || e));
    }
  }

  send(): void {
    const text = this.input.value.trim();
    if (!text || this.busy) return;
    this.input.value = '';
    this.autogrow();
    this.bubble('user', text, new Date().toISOString());
    const atts = this.pendingAttachments.map((a) => a.id);
    this.pendingAttachments = [];
    this.renderAttBar();
    const { body } = this.bubble('assistant', '');
    body.innerHTML = '<span class="typingdot">●●●</span>';
    this.busy = true;
    this.sendBtn.textContent = '■';
    let acc = '';
    this.abort = streamChat(
      {
        session_id: this.sessionId || undefined,
        message: text,
        attachment_ids: atts.length ? atts : undefined,
      },
      {
        onDelta: (t) => { acc += t; body.textContent = acc; this.scroll(); },
        onBlocks: (blocks) => { if (blocks?.length) this.renderBlocks(blocks); },
        onTracePartial: (v) => { if (v.session_id) this.sessionId = v.session_id; },
        onDone: (v) => {
          this.busy = false;
          this.sendBtn.textContent = '↑';
          if (v.session_id) this.sessionId = v.session_id;
          if (!acc) body.textContent = '(empty reply)';
          void this.refreshEco();
        },
        onError: (m) => {
          this.busy = false;
          this.sendBtn.textContent = '↑';
          body.textContent = m === '__aborted__' ? '■ stopped' : `⚠ ${m}`;
        },
      },
    );
  }

  // --- eco chip ---

  private async refreshEco(): Promise<void> {
    try {
      const st: any = await get('/api/v1/eco');
      this.ecoMode = st.mode || 'auto';
      const icon = st.state === 'sentinel' ? '🌿 Quiet' : st.state === 'catching_up' ? '🔋 Catching up' : '⚡ Active';
      this.ecoChip.textContent = `${icon} · ${this.ecoMode}`;
      this.ecoChip.className = 'pill ecochip' + (st.state === 'sentinel' ? ' hot' : '');
    } catch {
      this.ecoChip.textContent = '🌿 Eco ?';
    }
  }

  private nextMode(m: string): string {
    return m === 'auto' ? 'quiet' : m === 'quiet' ? 'always_on' : 'auto';
  }

  async cycleEco(): Promise<void> {
    await this.setEco(this.nextMode(this.ecoMode));
  }

  private async setEco(mode: string): Promise<void> {
    try {
      await post('/api/v1/eco', { mode });
      this.ecoMode = mode;
      await this.refreshEco();
    } catch (e: any) {
      window.alert('Eco update failed: ' + (e?.message || e));
    }
  }

  // --- one-sentence tasks ---

  async taskSheet(): Promise<void> {
    // v3.6 presets: one tap picks the time phrase, then the usual prompt.
    let prefix = '';
    if (window.confirm('Pick a time preset? OK = preset, Cancel = free-form sentence.')) {
      const pick = window.prompt('Preset:\n1 = in 10 minutes\n2 = in 1 hour\n3 = tonight 21:00\n4 = tomorrow 9:00\n(enter 1-4)', '1');
      const presets = [
        'in 10 minutes ping me to ',
        'in 1 hours ping me to ',
        'tonight at 21:00 ping me to ',
        'tomorrow at 9 ping me to ',
      ];
      const idx = Number(pick || '0') - 1;
      if (idx >= 0 && idx < presets.length) prefix = presets[idx];
    }
    const text = window.prompt(
      'Give cognos a task in one sentence:\n• "remind me tomorrow at 9 to call Ali"\n• "in 20 minutes ping me to stretch"\n• "when I plug in tonight, back up and re-embed"\n• "ping me if the visa thing changes"',
      prefix,
    );
    if (!text?.trim()) return;
    try {
      const r: any = await post('/api/v1/tasks', { text: text.trim() });
      const t = r.task;
      const msg = t.kind === 'reminder'
        ? `⏰ Reminder set for ${new Date(t.fire_at).toLocaleString()} — "${t.title}"`
        : t.kind === 'charging'
          ? `🔌 Will run when you plug in: ${t.title}`
          : `👀 Watching for: ${t.title}`;
      this.bubble('assistant', msg, new Date().toISOString());
    } catch (e: any) {
      window.alert('That didn\'t parse: ' + (e?.message || e) + '\n\nTry: "remind me tomorrow at 9 to call Ali" or "when I plug in tonight, back up"');
    }
  }

  // --- attachments & voice (same endpoints as Console) ---

  private renderAttBar(): void {
    this.attBar.innerHTML = '';
    for (const a of this.pendingAttachments) {
      const c = el('span', 'chip attchip', `📎 ${a.name} ✕`) as HTMLButtonElement;
      c.addEventListener('click', () => {
        this.pendingAttachments = this.pendingAttachments.filter((x) => x.id !== a.id);
        this.renderAttBar();
      });
      this.attBar.append(c);
    }
  }

  private async uploadAttachment(f: File): Promise<void> {
    try {
      const fd = new FormData();
      fd.append('file', f);
      const headers = new Headers();
      const tok = getToken();
      if (tok) headers.set('Authorization', `Bearer ${tok}`);
      const res = await fetch('/api/v1/attachments', { method: 'POST', body: fd, headers });
      const j = await res.json().catch(() => ({}));
      if (!res.ok) throw new Error(j?.error?.message || `HTTP ${res.status}`);
      this.pendingAttachments.push({ id: j.id, name: f.name });
      this.renderAttBar();
    } catch (e: any) {
      window.alert('Upload failed: ' + (e?.message || e));
    }
  }

  private async toggleRec(): Promise<void> {
    if (this.recorder) { this.recorder.stop(); return; }
    try {
      const stream = await navigator.mediaDevices.getUserMedia({ audio: true });
      const mime = ['audio/mp4', 'audio/webm', 'audio/ogg'].find((m) => MediaRecorder.isTypeSupported(m)) || '';
      this.recorder = new MediaRecorder(stream, mime ? { mimeType: mime } : undefined);
      this.recChunks = [];
      this.micBtn.textContent = '■';
      this.micBtn.classList.add('stopbtn');
      this.recorder.ondataavailable = (e) => { if (e.data.size) this.recChunks.push(e.data); };
      this.recorder.onstop = async () => {
        this.micBtn.textContent = '🎙';
        this.micBtn.classList.remove('stopbtn');
        stream.getTracks().forEach((t) => t.stop());
        const type = this.recorder?.mimeType || 'audio/webm';
        this.recorder = null;
        const blob = new Blob(this.recChunks, { type });
        if (!blob.size) return;
        try {
          const fd = new FormData();
          fd.append('file', blob, 'note.' + (type.includes('mp4') ? 'm4a' : 'webm'));
          const headers = new Headers();
          const tok = getToken();
          if (tok) headers.set('Authorization', `Bearer ${tok}`);
          const res = await fetch('/api/v1/voice/transcribe', { method: 'POST', body: fd, headers });
          const j = await res.json().catch(() => ({}));
          if (!res.ok) throw new Error(j?.error?.message || `HTTP ${res.status}`);
          const text = String(j.text || '').trim();
          if (text) { this.input.value = text; this.autogrow(); }
          else window.alert('No speech recognized (voice pack may be missing).');
        } catch (e: any) {
          window.alert('Transcribe failed: ' + (e?.message || e));
        }
      };
      this.recorder.start();
    } catch {
      window.alert('Microphone unavailable in this browser/context.');
    }
  }
}

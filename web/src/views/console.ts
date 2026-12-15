// Console deck: streaming chat, Context X-Ray per turn, mode/budget/provider
// pickers, stop control, heuristic-mode honesty from the server trace.
import { api, get, getToken, post, streamChat } from '../api';
import { el, fmtBytes } from '../util';

export interface ConsoleState {
  sessionId: number;
  mode: string; // auto_hybrid | local_only | cloud_only
  budget: number;
  providerId: number; // 0 = any
  model: string;
  busy: boolean;
  abort?: () => void;
}

export class ConsoleView {
  root: HTMLElement;
  private msgs: HTMLElement;
  private input: HTMLTextAreaElement;
  private sendBtn: HTMLButtonElement;
  private state: ConsoleState = {
    sessionId: 0, mode: 'auto_hybrid', budget: 4096, providerId: 0, model: '', busy: false,
  };
  private modeSel: HTMLSelectElement;
  private budgetSel: HTMLSelectElement;
  private provSel: HTMLSelectElement;
  private statusLine: HTMLElement;
  private micBtn: HTMLButtonElement;
  private spkBtn: HTMLButtonElement;
  private attFileInput!: HTMLInputElement;
  private attBtnRef!: HTMLButtonElement;
  private attBar!: HTMLElement;
  private pendingAttachments: { id: number; name: string }[] = [];
  private lastUserText = '';
  private lastAssistantEpId = 0;
  private recorder: MediaRecorder | null = null;
  private recChunks: Blob[] = [];
  private speakReplies = false;
  providers: any[] = [];

  constructor() {
    this.root = el('section', 'view');
    const head = el('div');
    head.style.display = 'flex';
    head.style.gap = '8px';
    head.style.alignItems = 'center';
    head.style.marginBottom = '10px';
    const h = el('h2', 'sec', 'Console');
    h.style.margin = '0';
    this.statusLine = el('span', 'pill');
    this.statusLine.textContent = '…';
    head.append(h, this.statusLine);
    this.root.append(head);

    // pickers
    const pickRow = el('div', 'row');
    pickRow.style.marginBottom = '10px';
    this.modeSel = document.createElement('select');
    this.modeSel.className = 'field';
    for (const [v, l] of [['auto_hybrid', 'Auto hybrid'], ['local_only', 'Local only'], ['cloud_only', 'Cloud only']] as const) {
      const o = document.createElement('option'); o.value = v; o.textContent = l; this.modeSel.append(o);
    }
    this.budgetSel = document.createElement('select');
    this.budgetSel.className = 'field';
    for (const b of [2048, 4096, 8192, 16384]) {
      const o = document.createElement('option'); o.value = String(b); o.textContent = `${b} tok`; this.budgetSel.append(o);
    }
    this.budgetSel.value = '4096';
    this.provSel = document.createElement('select');
    this.provSel.className = 'field';
    const anyOpt = document.createElement('option'); anyOpt.value = '0'; anyOpt.textContent = 'Any provider'; this.provSel.append(anyOpt);
    pickRow.append(this.modeSel, this.budgetSel, this.provSel);
    this.root.append(pickRow);

    this.msgs = el('div', 'msgs');
    this.msgs.append(sysMsg('cognos ready. Ask, or tap ✦ Agent below the keyboard for an autonomous run. With no provider configured I answer from memory + device tools honestly (heuristic mode).'));
    this.root.append(this.msgs);

    // composer
    const comp = el('div', 'composer');
    const row = el('div', 'row');
    this.input = document.createElement('textarea');
    this.input.className = 'field';
    this.input.placeholder = 'Message cognos… (Enter sends, Shift+Enter newline)';
    this.input.rows = 1;
    this.input.addEventListener('keydown', (e) => {
      if (e.key === 'Enter' && !e.shiftKey) { e.preventDefault(); this.send(); }
    });
    this.sendBtn = el('button', 'btn primary sendbtn', '↑') as HTMLButtonElement;
    this.sendBtn.addEventListener('click', () => {
      if (this.state.busy) this.state.abort?.();
      else this.send();
    });
    this.micBtn = el('button', 'btn micbtn', '🎙') as HTMLButtonElement;
    this.micBtn.title = 'Voice input (whisper) — tap to record, tap again to send';
    this.micBtn.addEventListener('click', () => void this.toggleRecord());
    // Attachment button (Tier 2): uploads immediately, binds on send.
    const attBtn = el('button', 'btn micbtn', '📎') as HTMLButtonElement;
    attBtn.title = 'Attach a file (image/text/audio ≤25 MB)';
    const attFile = document.createElement('input');
    attFile.type = 'file';
    attFile.style.display = 'none';
    attBtn.addEventListener('click', () => attFile.click());
    attFile.addEventListener('change', () => {
      const f = attFile.files?.[0];
      if (f) void this.uploadAttachment(f);
      attFile.value = '';
    });
    this.attFileInput = attFile;
    this.attBtnRef = attBtn;
    this.spkBtn = el('button', 'btn micbtn', '🔇') as HTMLButtonElement;
    this.spkBtn.title = 'Speak replies (piper TTS)';
    this.spkBtn.addEventListener('click', () => {
      this.speakReplies = !this.speakReplies;
      this.spkBtn.textContent = this.speakReplies ? '🔊' : '🔇';
      this.spkBtn.classList.toggle('primary', this.speakReplies);
    });
    row.append(this.micBtn, attBtn, attFile, this.input, this.spkBtn, this.sendBtn);
    comp.append(row);
    this.attBar = el('div', 'chips');
    this.attBar.style.marginTop = '6px';
    comp.append(this.attBar);
    const quick = el('div', 'chips');
    quick.style.marginTop = '8px';
    for (const q of ['What do you remember?', 'Device status', 'List your facts']) {
      const c = el('button', 'chip', q) as HTMLButtonElement;
      c.addEventListener('click', () => { this.input.value = q; this.send(); });
      quick.append(c);
    }
    const agentBtn = el('button', 'chip', '✦ Agent run…') as HTMLButtonElement;
    agentBtn.addEventListener('click', () => this.agentRun());
    quick.append(agentBtn);
    comp.append(quick);
    this.root.append(comp);

    this.modeSel.addEventListener('change', () => { this.state.mode = this.modeSel.value; });
    this.budgetSel.addEventListener('change', () => { this.state.budget = Number(this.budgetSel.value); });
    this.provSel.addEventListener('change', () => { this.state.providerId = Number(this.provSel.value); });
  }

  mount(): void {
    void this.refreshProviders();
    void this.refreshStatus();
  }

  async refreshProviders(): Promise<void> {
    try {
      this.providers = await get('/api/v1/providers');
    } catch { this.providers = []; }
    const cur = this.provSel.value;
    this.provSel.innerHTML = '';
    const anyOpt = document.createElement('option');
    anyOpt.value = '0'; anyOpt.textContent = 'Any provider';
    this.provSel.append(anyOpt);
    for (const p of this.providers) {
      const o = document.createElement('option');
      o.value = String(p.id);
      o.textContent = `${p.name} (${p.kind})${p.enabled ? '' : ' · off'}`;
      this.provSel.append(o);
    }
    this.provSel.value = cur || '0';
  }

  async refreshStatus(): Promise<void> {
    try {
      const [h, snap] = await Promise.all([
        get('/api/v1/health'),
        get('/api/v1/device/telemetry').catch(() => null),
      ]);
      const on = this.providers.filter((p) => p.enabled).length;
      let txt = h?.db ? `db ok · ${on} provider${on === 1 ? '' : 's'}` : 'db ?';
      this.statusLine.textContent = txt;
      this.statusLine.className = 'pill ' + (on > 0 ? 'ok' : 'hot');
      if (snap?.has_thermal) {
        this.statusLine.textContent += ` · ${Number(snap.thermal_max_c).toFixed(0)}°C`;
        if (snap.thermal_max_c > 70) this.statusLine.className = 'pill bad';
      }
      // v3.2 eco state (best-effort; never breaks the status line)
      try {
        const eco: any = await get('/api/v1/eco');
        if (eco?.state === 'sentinel') {
          this.statusLine.textContent += ' · 🌿 quiet (sentinel)';
          if (this.statusLine.className !== 'pill bad') this.statusLine.className = 'pill hot';
        } else if (eco?.state === 'catching_up') {
          this.statusLine.textContent += ' · 🔋 catching up';
        }
      } catch { /* eco optional */ }
    } catch {
      this.statusLine.textContent = 'daemon unreachable';
      this.statusLine.className = 'pill bad';
    }
  }

  private addUser(text: string): void {
    this.msgs.append(msgEl('user', text));
    this.scroll();
  }

  private addAssistant(): { bubble: HTMLElement; body: HTMLElement } {
    const bubble = msgEl('assistant', '');
    bubble.querySelector('.who')!.textContent = 'cognos';
    const body = el('span');
    bubble.append(body);
    this.msgs.append(bubble);
    this.scroll();
    return { bubble, body };
  }

  private scroll(): void {
    requestAnimationFrame(() => {
      const v = this.root.closest('.view') as HTMLElement | null;
      (v || this.root).scrollTop = (v || this.root).scrollHeight;
    });
  }

  send(textOverride?: string, parentId?: number): void {
    const text = (textOverride ?? this.input.value).trim();
    if (!text || this.state.busy) return;
    this.input.value = '';
    this.lastUserText = text;
    this.addUser(text);
    const atts = this.pendingAttachments.map((a) => a.id);
    this.pendingAttachments = [];
    this.renderAttBar();
    const { bubble, body } = this.addAssistant();
    body.innerHTML = '<span class="typingdot">●●●</span>';
    this.state.busy = true;
    this.sendBtn.textContent = '■';
    this.sendBtn.classList.add('stopbtn');
    let acc = '';
    const stop = streamChat(
      {
        session_id: this.state.sessionId || undefined,
        message: text, mode: this.state.mode,
        budget_tokens: this.state.budget,
        provider_id: this.state.providerId || undefined,
        model: this.state.model || undefined,
        attachment_ids: atts.length ? atts : undefined,
        parent_id: parentId || undefined,
      },
      {
        onDelta: (t) => {
          acc += t;
          body.textContent = acc;
          this.scroll();
        },
        onTracePartial: (v) => {
          if (v.session_id) this.state.sessionId = v.session_id;
        },
        onDone: (v) => {
          this.state.busy = false;
          this.sendBtn.textContent = '↑';
          this.sendBtn.classList.remove('stopbtn');
          if (v.session_id) this.state.sessionId = v.session_id;
          if (v.episode_id) this.lastAssistantEpId = v.episode_id;
          if (!acc) body.textContent = '(empty reply)';
          bubble.append(xrayEl(v.trace, v));
          if (v.heuristic) appendToolChips(bubble, ['heuristic']);
          // Regenerate (parent-linked branch) for the last answer.
          const regen = el('button', 'chip', '↻ Regenerate') as HTMLButtonElement;
          regen.style.marginTop = '6px';
          regen.addEventListener('click', () => {
            if (this.lastUserText && !this.state.busy) {
              this.send(this.lastUserText, this.lastAssistantEpId || undefined);
            }
          });
          bubble.append(regen);
          if (this.speakReplies && acc.trim()) void this.speak(acc);
          void this.refreshStatus();
          this.scroll();
        },
        onError: (m) => {
          this.state.busy = false;
          this.sendBtn.textContent = '↑';
          this.sendBtn.classList.remove('stopbtn');
          if (m === '__aborted__') {
            bubble.append(el('div', 'meta mono dim', '■ stopped by user'));
          } else {
            bubble.append(el('div', 'err', `⚠ ${m}`));
          }
          this.scroll();
        },
      },
    );
    this.state.abort = stop;
  }

  private async agentRun(): Promise<void> {
    const goal = window.prompt('Autonomous goal (bounded run, max 12 steps):');
    if (!goal) return;
    const gated = window.confirm('Require plan approval before executing? (OK = gated plan, Cancel = run immediately)');
    const { bubble, body } = this.addAssistant();
    body.textContent = `✦ Agent run starting: ${goal}`;
    try {
      const run = await post('/api/v1/agent/runs', { goal, require_approve: gated });
      bubble.append(el('div', 'meta mono dim', `run ${run.run_id} · ${run.status}`));
      const actions = el('div', 'chips');
      actions.style.marginTop = '6px';
      bubble.append(actions);
      const poll = window.setInterval(async () => {
        try {
          const r = await get(`/api/v1/agent/runs/${run.run_id}`);
          const steps = (r.steps || []).map((s: any) => `${s.success ? '✓' : '✗'} ${s.tool}${s.err ? ' — ' + s.err : ''}`).join('\n');
          body.textContent = `✦ ${goal}\nstatus: ${r.status}${r.plan ? '\nPLAN:\n' + r.plan : ''}${steps ? '\n' + steps : ''}`;
          actions.innerHTML = '';
          if (r.awaiting_approval) {
            const ok = el('button', 'chip', '✓ Approve plan') as HTMLButtonElement;
            const no = el('button', 'chip', '✗ Reject') as HTMLButtonElement;
            ok.addEventListener('click', async () => { await post(`/api/v1/agent/runs/${run.run_id}/approve`, { approved: true }); });
            no.addEventListener('click', async () => { await post(`/api/v1/agent/runs/${run.run_id}/approve`, { approved: false }); });
            actions.append(ok, no);
          }
          if (['done', 'failed', 'cancelled'].includes(r.status)) window.clearInterval(poll);
        } catch { window.clearInterval(poll); }
      }, 1200);
    } catch (e: any) {
      body.textContent = `✦ Agent failed to start: ${e.message}`;
    }
  }

  newSession(): void {
    this.state.sessionId = 0;
    this.msgs.innerHTML = '';
    this.msgs.append(sysMsg('New session.'));
  }

  // ---- attachments (Tier 2) ----

  private async uploadAttachment(f: File): Promise<void> {
    const fd = new FormData();
    fd.append('file', f);
    if (this.state.sessionId) fd.append('session_id', String(this.state.sessionId));
    try {
      const headers = new Headers();
      const tok = getToken();
      if (tok) headers.set('Authorization', `Bearer ${tok}`);
      const res = await fetch('/api/v1/attachments/upload', { method: 'POST', body: fd, headers });
      const j = await res.json().catch(() => ({}));
      if (!res.ok || !j.id) {
        this.msgs.append(sysMsg(`📎 upload failed: ${j.error?.message || res.status}`));
        return;
      }
      this.pendingAttachments.push({ id: j.id, name: f.name });
      this.renderAttBar();
      if (j.extracted_text) {
        this.msgs.append(sysMsg(`📎 ${f.name} attached (${j.kind}${j.extracted_text ? ' · text extracted' : ''})`));
      }
    } catch (e: any) {
      this.msgs.append(sysMsg('📎 upload error: ' + e.message));
    }
  }

  private renderAttBar(): void {
    if (!this.attBar) return;
    this.attBar.innerHTML = '';
    for (const a of this.pendingAttachments) {
      const c = el('button', 'chip', `📎 ${a.name} ✕`) as HTMLButtonElement;
      c.title = 'Remove attachment';
      c.addEventListener('click', () => {
        this.pendingAttachments = this.pendingAttachments.filter((x) => x.id !== a.id);
        this.renderAttBar();
      });
      this.attBar.append(c);
    }
  }

  // ---- voice (v3): mic → whisper transcribe → send; speaker toggle → piper ----

  private async toggleRecord(): Promise<void> {
    if (this.recorder && this.recorder.state === 'recording') {
      this.recorder.stop();
      return;
    }
    let stream: MediaStream;
    try {
      stream = await navigator.mediaDevices.getUserMedia({ audio: true });
    } catch {
      window.alert('microphone unavailable (permission denied or no mic)');
      return;
    }
    this.recChunks = [];
    try {
      this.recorder = new MediaRecorder(stream);
    } catch {
      window.alert('MediaRecorder unavailable in this browser');
      stream.getTracks().forEach((t) => t.stop());
      return;
    }
    this.recorder.ondataavailable = (e) => { if (e.data.size) this.recChunks.push(e.data); };
    this.recorder.onstop = async () => {
      stream.getTracks().forEach((t) => t.stop());
      this.micBtn.classList.remove('recording');
      this.micBtn.textContent = '🎙';
      const blob = new Blob(this.recChunks, { type: this.recorder?.mimeType || 'audio/webm' });
      await this.transcribeAndSend(blob);
    };
    this.recorder.start();
    this.micBtn.classList.add('recording');
    this.micBtn.textContent = '⏺';
  }

  private async transcribeAndSend(blob: Blob): Promise<void> {
    const { bubble, body } = this.addAssistant();
    body.textContent = '🎙 transcribing…';
    const fd = new FormData();
    fd.append('audio', blob, 'voice.webm');
    try {
      const headers = new Headers();
      const tok = getToken();
      if (tok) headers.set('Authorization', `Bearer ${tok}`);
      const res = await fetch('/api/v1/voice/transcribe', { method: 'POST', body: fd, headers });
      const j = await res.json().catch(() => ({}));
      if (j.capability_unavailable) {
        body.textContent = `🎙 voice not installed: ${j.error} — install whisper.cpp + a model from the Store deck.`;
        return;
      }
      if (!j.ok) {
        body.textContent = `🎙 transcription failed: ${j.error || res.status}`;
        return;
      }
      const text = (j.text || '').trim();
      if (!text) { body.textContent = '🎙 (no speech detected)'; return; }
      this.msgs.removeChild(bubble);
      this.input.value = text;
      this.send();
    } catch (e: any) {
      body.textContent = '🎙 transcription error: ' + e.message;
    }
  }

  private async speak(text: string): Promise<void> {
    try {
      const headers = new Headers({ 'Content-Type': 'application/json' });
      const tok = getToken();
      if (tok) headers.set('Authorization', `Bearer ${tok}`);
      const res = await fetch('/api/v1/voice/synthesize', {
        method: 'POST', headers, body: JSON.stringify({ text: text.slice(0, 2000) }),
      });
      const ct = res.headers.get('Content-Type') || '';
      if (!ct.includes('audio')) {
        const j = await res.json().catch(() => ({}));
        this.msgs.append(sysMsg(`🔊 TTS unavailable: ${j.error || res.status}`));
        return;
      }
      const blob = await res.blob();
      const url = URL.createObjectURL(blob);
      const audio = new Audio(url);
      await audio.play();
      audio.onended = () => URL.revokeObjectURL(url);
    } catch { /* spoken replies are best-effort */ }
  }
}

function sysMsg(text: string): HTMLElement {
  const m = el('div', 'msg system');
  m.append(el('span', '', text));
  return m;
}

function msgEl(role: string, text: string): HTMLElement {
  const m = el('div', `msg ${role}`);
  m.append(el('span', 'who', role === 'user' ? 'you' : 'cognos'));
  if (text) m.append(el('span', '', text));
  return m;
}

function appendToolChips(bubble: HTMLElement, tools: string[]): void {
  if (!tools.length) return;
  const wrap = el('div', 'tools');
  for (const t of tools) wrap.append(el('span', 'toolchip', t));
  bubble.append(wrap);
}

function xrayEl(trace: any, done: any): HTMLElement {
  const wrap = el('div');
  const btn = el('button', 'xray-toggle', 'Context X-Ray ▸') as HTMLButtonElement;
  const panel = el('div', 'xray');
  panel.style.display = 'none';
  btn.addEventListener('click', () => {
    const open = panel.style.display !== 'none';
    panel.style.display = open ? 'none' : 'block';
    btn.textContent = open ? 'Context X-Ray ▸' : 'Context X-Ray ▾';
  });
  panel.textContent = renderTrace(trace, done);
  // tool chips from trace
  if (trace?.tools?.length) appendToolChips(wrap, trace.tools);
  wrap.append(btn, panel);
  return wrap;
}

export function renderTrace(trace: any, done: any): string {
  if (!trace) return 'no trace';
  const lines: string[] = [];
  lines.push(`mode: ${trace.mode || '—'} · provider: ${trace.provider || '(none)'} · model: ${trace.model || '—'}`);
  lines.push(`latency: ${trace.latency_ms ?? done?.latency_ms ?? '—'} ms${trace.tokens_per_sec ? ` · ${Number(trace.tokens_per_sec).toFixed(1)} tok/s` : ''} · budget: ${trace.budget_tokens ?? '—'} tok`);
  if (trace.ttft_ms) lines.push(`ttft: ${trace.ttft_ms} ms (tok/s measured over generation window)`);
  if (trace.heuristic_mode) lines.push('heuristic mode: NO inference provider — answered from memory/device tools.');
  if (trace.routing_notes?.length) lines.push(`routing: ${trace.routing_notes.join(' · ')}`);
  if (trace.sections?.length) {
    lines.push('packer sections:');
    for (const s of trace.sections) lines.push(`  ${s.name}: ${s.tokens} tok ×${s.items}`);
  }
  if (trace.graph_triples?.length) {
    lines.push(`graph (${trace.graph_triples.length}):`);
    for (const t of trace.graph_triples) lines.push(`  ${t}`);
  }
  if (trace.rag_hits?.length) {
    lines.push(`rag (${trace.rag_hits.length}):`);
    for (const h of trace.rag_hits) lines.push(`  #${h.chunk_id} rrf=${Number(h.score || 0).toFixed(4)} bm25=${h.bm25_rank || '—'} vec=${h.dense_rank || '—'} ${String(h.preview || '').slice(0, 90)}`);
  }
  if (trace.dropped_turns?.length) lines.push(`dropped turns: ${trace.dropped_turns.join(', ')}`);
  if (trace.redaction_hits && Object.keys(trace.redaction_hits).length) {
    lines.push(`redacted (cloud-bound): ${Object.entries(trace.redaction_hits).map(([k, v]) => `${k}×${v}`).join(', ')}`);
  }
  if (trace.summary_mode) lines.push(`summary: ${trace.summary_mode}`);
  if (done?.stream_error) lines.push(`stream error: ${done.stream_error}`);
  return lines.join('\n');
}

export { fmtBytes };

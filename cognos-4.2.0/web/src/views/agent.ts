// Agent deck (v4): run tree with nested subagents, inline plan approvals,
// forged-tools registry (approve/revoke/test/delete), and skill proposals.
// Vanilla TS on the shared api helpers; no framework, honest empty states.
import { get, post } from '../api';
import { el } from '../util';

interface RunRow {
  id: string; goal: string; status: string;
  parent_run_id?: string; depth?: number; role?: string;
  started_at?: string; error?: string;
  steps?: { tool: string; success: boolean; err?: string }[];
  awaiting_approval?: boolean;
}

export class AgentView {
  root: HTMLElement;
  private runsBox: HTMLElement;
  private toolsBox: HTMLElement;
  private proposalsBox: HTMLElement;
  private councilBox!: HTMLElement;
  private pollTimer = 0;

  constructor() {
    this.root = el('section', 'view');
    this.root.append(el('h2', 'sec', 'Agent — runs, subagents, tools'));

    const startCard = el('div', 'card');
    startCard.append(el('h3', '', 'Start a run'));
    startCard.append(el('div', 'dim', 'Bounded plan → tool → observe → verify. Subagents (delegate_task) nest below their parent; children never talk to you directly — they return evidence.'));
    const goal = document.createElement('input');
    goal.className = 'field';
    goal.placeholder = 'Goal: e.g. check today\'s calendar and draft my plan';
    goal.style.marginTop = '10px';
    const appr = document.createElement('label');
    appr.className = 'lab';
    appr.innerHTML = `<input type="checkbox" id="agent-require-approve"> Require plan approval before acting`;
    const start = el('button', 'btn primary', 'Start run') as HTMLButtonElement;
    start.style.marginTop = '10px';
    start.addEventListener('click', async () => {
      const g = goal.value.trim();
      if (!g) { window.alert('enter a goal'); return; }
      const checkbox = startCard.querySelector<HTMLInputElement>('#agent-require-approve');
      try {
        const run = await post('/api/v1/agent/runs', { goal: g, require_approve: !!checkbox?.checked });
        start.textContent = `run ${run.run_id} started`;
        void this.refresh();
        this.startPoll();
      } catch (e: any) {
        window.alert('start failed: ' + (e?.message || e) + ' (agent needs a configured provider)');
      }
    });
    startCard.append(goal as any, appr, start);
    this.root.append(startCard);

    // v4.1 council auto-trigger: opt-in only (default off). When on, one
    // council per top-level run fires on verifier disagreement; requires
    // ≥2 distinct provider families or it records an honest skip.
    const councilCard = el('div', 'card');
    councilCard.append(el('h3', '', 'Council auto-trigger'));
    councilCard.append(el('div', 'dim', 'Off by default (auto-spend is never silent). When on: if a verifier subagent disagrees or a verify step fails, cognos runs ONE council (2–3 distinct provider families, dissent shown verbatim) and journals the decision in the run + audit log.'));
    const cLab = document.createElement('label');
    cLab.className = 'lab';
    cLab.innerHTML = `<input type="checkbox" id="council-auto"> On verifier disagreement`;
    const cSave = el('button', 'btn small', 'Save') as HTMLButtonElement;
    cSave.style.marginTop = '8px';
    cSave.addEventListener('click', async () => {
      const box = councilCard.querySelector<HTMLInputElement>('#council-auto');
      try {
        await post('/api/v1/agent/council-settings', { mode: box?.checked ? 'on_disagreement' : 'off' });
        cSave.textContent = 'Saved ✓';
      } catch (e: any) { window.alert('save failed: ' + (e?.message || e)); }
      void this.refreshCouncil();
    });
    councilCard.append(cLab, cSave);
    this.councilBox = el('div', 'mono dim');
    councilCard.append(this.councilBox);
    this.root.append(councilCard);

    this.runsBox = el('div', '');
    const runsHead = el('h2', 'sec', 'Run tree');
    this.root.append(runsHead, this.runsBox);

    this.toolsBox = el('div', '');
    this.root.append(el('h2', 'sec', 'Forged tools — registry'));
    this.root.append(this.toolsBox);

    this.proposalsBox = el('div', '');
    this.root.append(el('h2', 'sec', 'Skill proposals'));
    this.root.append(this.proposalsBox);
  }

  mount(): void {
    void this.refresh();
    this.startPoll();
  }

  private startPoll(): void {
    window.clearInterval(this.pollTimer);
    this.pollTimer = window.setInterval(() => void this.refresh(), 4000);
  }

  async refresh(): Promise<void> {
    await Promise.allSettled([this.refreshRuns(), this.refreshTools(), this.refreshProposals(), this.refreshCouncil()]);
  }

  private async refreshCouncil(): Promise<void> {
    if (!this.councilBox) return;
    try {
      const r: any = await get('/api/v1/agent/council-settings');
      const on = r.settings?.mode === 'on_disagreement';
      const box = this.root.querySelector<HTMLInputElement>('#council-auto');
      if (box) box.checked = on;
      // Recent auto-council outcomes from the audit log (fired/skipped).
      let note = `mode: ${r.settings?.mode || 'off'}`;
      try {
        const a: any = await get('/api/v1/audit?limit=50');
        const rows: any[] = a.entries || a || [];
        const hits = rows.filter((x: any) => String(x.action || '').startsWith('council_auto')).slice(0, 3);
        if (hits.length) {
          note += '\n' + hits.map((h: any) => `${h.created_at || ''} ${h.action} ${typeof h.detail === 'string' ? h.detail.slice(0, 160) : JSON.stringify(h.detail || {}).slice(0, 160)}`).join('\n');
        }
      } catch { /* audit optional */ }
      this.councilBox.textContent = note;
    } catch {
      this.councilBox.textContent = 'council settings unavailable (daemon too old?)';
    }
  }

  private async refreshRuns(): Promise<void> {
    try {
      const r: any = await get('/api/v1/agent/runs?limit=30');
      const runs: RunRow[] = r.runs || r || [];
      this.runsBox.innerHTML = '';
      if (!runs.length) {
        this.runsBox.append(el('div', 'empty', 'No runs yet. Start one above — subagents will nest under their parent here.'));
        return;
      }
      // Tree order: parents first (depth asc), newest within group.
      const sorted = [...runs].sort((a, b) => (a.depth || 0) - (b.depth || 0) || String(b.started_at || '').localeCompare(String(a.started_at || '')));
      for (const run of sorted) {
        const depth = run.depth || 0;
        const row = el('div', `runrow depth${Math.min(depth, 2)}`);
        const head = el('div', '');
        head.innerHTML = `<span class="mono">${run.id}</span> <span class="dim">${escapeHtml(run.goal).slice(0, 90)}</span>`;
        if (run.role) head.append(Object.assign(el('span', 'rolechip', ' ' + run.role + ' '), {}) as any);
        const meta = el('div', 'meta dim', `status: ${run.status}${run.parent_run_id ? ' · parent ' + run.parent_run_id : ''}${run.error ? ' · ' + run.error : ''}`);
        row.append(head, meta);
        if (run.awaiting_approval) {
          const btnRow = el('div', 'row');
          const ok = el('button', 'btn primary small', 'Approve plan') as HTMLButtonElement;
          const no = el('button', 'btn small', 'Reject') as HTMLButtonElement;
          ok.addEventListener('click', async () => { await postId(run.id, 'approve'); void this.refreshRuns(); });
          no.addEventListener('click', async () => { await postId(run.id, 'approve', false); void this.refreshRuns(); });
          btnRow.append(ok, no);
          row.append(btnRow);
        }
        if (run.steps?.length) {
          const steps = el('div', 'mono faint');
          steps.style.fontSize = '12px';
          steps.textContent = run.steps.map((s) => `${s.success ? '✓' : '✗'} ${s.tool}${s.err ? ' — ' + s.err : ''}`).join('\n');
          steps.style.whiteSpace = 'pre-wrap';
          row.append(steps);
        }
        this.runsBox.append(row);
      }
    } catch (e: any) {
      this.runsBox.innerHTML = '';
      this.runsBox.append(el('div', 'empty', 'Runs unavailable: ' + (e?.message || e)));
    }
  }

  private async refreshTools(): Promise<void> {
    try {
      const r: any = await get('/api/v1/tools/registry');
      const tools: any[] = r.custom_tools || [];
      this.toolsBox.innerHTML = '';
      if (!tools.length) {
        this.toolsBox.append(el('div', 'empty', 'No forged tools yet. Ask the agent to forge_tool when a repeated hack deserves a permanent tool — it must pass self-tests first, then waits here for YOUR approval.'));
        return;
      }
      for (const t of tools) {
        const card = el('div', 'card');
        const tierCls = t.approved ? 'tierchip approved' : 'tierchip restricted';
        const tierTxt = t.approved ? 'approved' : 'restricted';
        card.innerHTML = `<h3>${escapeHtml(t.name)} <span class="${tierCls}">${tierTxt}</span></h3>
          <div class="dim">${escapeHtml(t.description || '')}</div>
          <div class="meta mono">runtime ${escapeHtml(t.runtime || '')} · perms ${(t.permissions || []).join(', ')} · hash ${(t.hash || '').slice(0, 12)} · tests ${t.tests ?? 0}</div>`;
        const row = el('div', 'row');
        if (!t.approved) {
          const ap = el('button', 'btn primary small', 'Approve') as HTMLButtonElement;
          ap.addEventListener('click', async () => { await post(`/api/v1/tools/${encodeURIComponent(t.name)}/approve`, {}); void this.refreshTools(); });
          row.append(ap);
        } else {
          const rv = el('button', 'btn small', 'Revoke') as HTMLButtonElement;
          rv.addEventListener('click', async () => { await post(`/api/v1/tools/${encodeURIComponent(t.name)}/revoke`, {}); void this.refreshTools(); });
          row.append(rv);
        }
        const tst = el('button', 'btn small', 'Run tests') as HTMLButtonElement;
        tst.addEventListener('click', async () => {
          try {
            const res: any = await post(`/api/v1/tools/${encodeURIComponent(t.name)}/test`, {});
            window.alert(res.output || 'tests passed');
          } catch (e: any) { window.alert('tests failed: ' + (e?.message || e)); }
        });
        const del = el('button', 'btn danger small', 'Delete') as HTMLButtonElement;
        del.addEventListener('click', async () => {
          if (!window.confirm(`Delete forged tool ${t.name} (files removed)?`)) return;
          const { del: delReq } = await import('../api');
          await delReq(`/api/v1/tools/${encodeURIComponent(t.name)}`);
          void this.refreshTools();
        });
        row.append(tst, del);
        card.append(row);
        this.toolsBox.append(card);
      }
    } catch (e: any) {
      this.toolsBox.innerHTML = '';
      this.toolsBox.append(el('div', 'empty', 'Tools registry unavailable: ' + (e?.message || e)));
    }
  }

  private async refreshProposals(): Promise<void> {
    try {
      const r: any = await get('/api/v1/skills/proposals');
      const props: any[] = r.proposals || [];
      this.proposalsBox.innerHTML = '';
      const pending = props.filter((p) => p.status === 'proposed');
      if (!pending.length) {
        this.proposalsBox.append(el('div', 'empty', 'No pending skill proposals. Successful runs propose routines here ("you did X in N steps — save it?") — nothing becomes a prompt routine without your approval.'));
        return;
      }
      for (const p of pending) {
        const card = el('div', 'card');
        card.innerHTML = `<h3>${escapeHtml(p.name)}</h3><div class="dim">${escapeHtml(p.goal || '')}</div>
          <div class="meta mono">from run ${escapeHtml(p.run_id || '')} · ${escapeHtml(p.created_at || '')}</div>`;
        const row = el('div', 'row');
        const ap = el('button', 'btn primary small', 'Approve skill') as HTMLButtonElement;
        const rj = el('button', 'btn small', 'Reject') as HTMLButtonElement;
        ap.addEventListener('click', async () => { await post(`/api/v1/skills/proposals/${encodeURIComponent(p.name)}/approve`, {}); void this.refreshProposals(); });
        rj.addEventListener('click', async () => { await post(`/api/v1/skills/proposals/${encodeURIComponent(p.name)}/reject`, {}); void this.refreshProposals(); });
        row.append(ap, rj);
        card.append(row);
        this.proposalsBox.append(card);
      }
    } catch (e: any) {
      this.proposalsBox.innerHTML = '';
      this.proposalsBox.append(el('div', 'empty', 'Proposals unavailable: ' + (e?.message || e)));
    }
  }
}

async function postId(id: string, action: string, ok = true): Promise<void> {
  await post(`/api/v1/agent/runs/${encodeURIComponent(id)}/${action}`, { ok });
}

function escapeHtml(s: string): string {
  return s.replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c] as string));
}

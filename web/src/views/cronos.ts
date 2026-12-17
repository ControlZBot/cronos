// Cronos Stage 11 panel: explicit mode, Trust grants, pending decisions,
// snapshots, connectors, skill lifecycle. Mounted from Vault.
import {
  cronosAnswerDecision, cronosConnectors, cronosDecisions, cronosDeleteSnapshot,
  cronosGrant, cronosHighAccess, cronosMode, cronosRestoreSnapshot, cronosRevoke,
  cronosSetMode, cronosSkillsLifecycle, cronosSnapshots, cronosTrust, post,
} from '../api';
import { el, fmtBytes } from '../util';

export function mountCronosPanel(root: HTMLElement): void {
  const wrap = el('div', 'cronos-panel');
  root.append(el('h2', 'sec', 'Cronos — Trust, mode & operator'), wrap);
  void renderMode(wrap);
  void renderTrust(wrap);
  void renderDecisions(wrap);
  void renderSnapshots(wrap);
  void renderConnectors(wrap);
  void renderSkills(wrap);
}

async function renderMode(wrap: HTMLElement): Promise<void> {
  const card = el('div', 'card');
  card.append(el('h3', '', 'Local / API mode'));
  const body = el('div', 'dim', 'Loading mode…');
  card.append(body);
  wrap.append(card);
  try {
    const m: any = await cronosMode();
    body.textContent = '';
    body.append(el('div', '', `Selected: ${m.mode} · effective: ${m.effective}. ` + (m.note || '')));
    const row = el('div', 'chipsrow');
    for (const mode of ['local', 'api', 'auto']) {
      const b = el('button', 'chip' + (m.mode === mode ? ' sel' : ''), mode === 'local' ? '🏠 Local' : mode === 'api' ? '☁ API' : '🔀 Auto') as HTMLButtonElement;
      b.addEventListener('click', async () => {
        try { await cronosSetMode(mode); void renderMode(wrap); }
        catch (e: any) { body.textContent = 'Mode update failed: ' + (e?.message || e); }
      });
      row.append(b);
    }
    body.append(row);
  } catch (e: any) {
    body.textContent = 'Mode unavailable: ' + (e?.message || e);
  }
}

async function renderTrust(wrap: HTMLElement): Promise<void> {
  const card = el('div', 'card');
  card.append(el('h3', '', 'Trust — remembered grants'));
  const body = el('div', 'dim', 'Loading grants…');
  card.append(body);
  wrap.append(card);
  try {
    const t: any = await cronosTrust();
    body.textContent = '';
    const grants: Record<string, boolean> = t.grants || {};
    const scopes = Object.keys(grants).filter((k) => grants[k]).sort();
    if (!scopes.length) body.append(el('div', '', 'No remembered grants yet. Reads and drafts always run; sends/writes ask first.'));
    for (const scope of scopes) {
      const row = el('div', 'kv');
      row.append(el('span', 'k', scope), el('span', 'v', 'granted'));
      const rev = el('button', 'btn small', 'Revoke') as HTMLButtonElement;
      rev.addEventListener('click', async () => {
        try { await cronosRevoke(scope); void renderTrust(wrap); } catch { /* refresh below */ }
      });
      row.append(rev);
      body.append(row);
    }
    const haRow = el('div', 'kv');
    haRow.append(el('span', 'k', 'High-access mode'), el('span', 'v', t.high_access ? 'ON' : 'off'));
    const haBtn = el('button', 'btn small', t.high_access ? 'Turn off' : 'Turn on') as HTMLButtonElement;
    haBtn.addEventListener('click', async () => {
      try { await cronosHighAccess(!t.high_access); void renderTrust(wrap); } catch { /* ignore */ }
    });
    haRow.append(haBtn);
    body.append(haRow, el('div', 'dim', t.note || ''));
  } catch (e: any) {
    body.textContent = 'Trust unavailable: ' + (e?.message || e);
  }
}

async function renderDecisions(wrap: HTMLElement): Promise<void> {
  const card = el('div', 'card');
  card.append(el('h3', '', 'Pending decisions'));
  const body = el('div', 'dim', 'Loading decisions…');
  card.append(body);
  wrap.append(card);
  try {
    const r: any = await cronosDecisions('pending', 20);
    const rows: any[] = r.decisions || [];
    body.textContent = '';
    if (!rows.length) body.append(el('div', '', 'Nothing waiting for you.'));
    for (const d of rows) {
      const row = el('div', 'kv');
      row.append(el('span', 'k', `#${d.id} ${d.kind}${d.scope ? ' · ' + d.scope : ''}`),
        el('span', 'v', d.title || d.created_at || ''));
      const ans = el('button', 'btn small', 'Open in chat') as HTMLButtonElement;
      ans.title = 'Questionnaires appear in Chat; answering there resolves this decision.';
      ans.addEventListener('click', () => { location.hash = '#/chat'; });
      const skip = el('button', 'btn small', 'Skip') as HTMLButtonElement;
      skip.addEventListener('click', async () => {
        try { await cronosAnswerDecision(Number(d.id), 'skipped', { skipped: true }); void renderDecisions(wrap); } catch { /* ignore */ }
      });
      row.append(ans, skip);
      body.append(row);
    }
  } catch (e: any) {
    body.textContent = 'Decisions unavailable: ' + (e?.message || e);
  }
}

async function renderSnapshots(wrap: HTMLElement): Promise<void> {
  const card = el('div', 'card');
  card.append(el('h3', '', 'Snapshots (undo for destructive work)'));
  const body = el('div', 'dim', 'Loading snapshots…');
  card.append(body);
  wrap.append(card);
  try {
    const r: any = await cronosSnapshots();
    const list: any[] = r.snapshots || [];
    body.textContent = '';
    body.append(el('div', '', `${list.length} snapshot(s) · ${fmtBytes(Number(r.total_bytes || 0))}${r.storage_warn ? ' — storage warning (>2 GiB)' : ''}`));
    for (const sn of list.slice(0, 10)) {
      const row = el('div', 'kv');
      row.append(el('span', 'k', String(sn.id)), el('span', 'v', `${sn.reason || ''} · ${fmtBytes(Number(sn.total_bytes || 0))}`));
      const restore = el('button', 'btn small', 'Restore') as HTMLButtonElement;
      restore.addEventListener('click', async () => {
        if (!window.confirm(`Restore snapshot ${sn.id}? Current versions are kept as a safety snapshot first.`)) return;
        try {
          const out: any = await cronosRestoreSnapshot(String(sn.id));
          body.append(el('div', '', String(out.label || 'restored')));
          void renderSnapshots(wrap);
        } catch (e: any) { body.append(el('div', '', 'Restore failed: ' + (e?.message || e))); }
      });
      const delBtn = el('button', 'btn small', 'Delete') as HTMLButtonElement;
      delBtn.addEventListener('click', async () => {
        if (!window.confirm(`Delete snapshot ${sn.id} permanently?`)) return;
        try { await cronosDeleteSnapshot(String(sn.id)); void renderSnapshots(wrap); } catch { /* ignore */ }
      });
      row.append(restore, delBtn);
      body.append(row);
    }
    if (r.note) body.append(el('div', 'dim', String(r.note)));
  } catch (e: any) {
    body.textContent = 'Snapshots unavailable: ' + (e?.message || e);
  }
}

async function renderConnectors(wrap: HTMLElement): Promise<void> {
  const card = el('div', 'card');
  card.append(el('h3', '', 'Connectors (GitHub / Google)'));
  const body = el('div', 'dim', 'Loading connectors…');
  card.append(body);
  wrap.append(card);
  try {
    const r: any = await cronosConnectors();
    const list: any[] = r.connectors || [];
    body.textContent = '';
    for (const c of list) {
      const row = el('div', 'kv');
      const accounts = Object.keys(c.accounts || {});
      row.append(el('span', 'k', `${c.display || c.provider}`),
        el('span', 'v', accounts.length ? `connected: ${accounts.join(', ')}` : (c.oauth_configured ? 'OAuth ready — connect via API key or OAuth callback' : 'not connected')));
      body.append(row);
      body.append(el('div', 'dim', `default scopes: ${(c.default_scopes || []).join(' ')}`));
    }
    body.append(el('div', 'dim', 'Writes (send/push/publish) are gated by Trust. Secrets live in the encrypted vault and are never shown here.'));
  } catch (e: any) {
    body.textContent = 'Connectors unavailable: ' + (e?.message || e);
  }
}

async function renderSkills(wrap: HTMLElement): Promise<void> {
  const card = el('div', 'card');
  card.append(el('h3', '', 'Skills & tool forging'));
  const body = el('div', 'dim', 'Loading skills…');
  card.append(body);
  wrap.append(card);
  try {
    const r: any = await cronosSkillsLifecycle();
    const list: any[] = r.skills || [];
    body.textContent = '';
    if (!list.length) body.append(el('div', '', 'No skills yet — successful repeatable runs can be distilled (Agent → skill_distill).'));
    for (const sk of list) {
      const row = el('div', 'kv');
      row.append(el('span', 'k', `${sk.name} [${sk.state}]`),
        el('span', 'v', `${sk.success_count}/${sk.run_count} ok · ${sk.approved ? 'approved' : 'unapproved'}`));
      if (sk.state === 'sandbox' && sk.success_count >= 1 && !sk.approved) {
        const promote = el('button', 'btn small', 'Promote…') as HTMLButtonElement;
        promote.addEventListener('click', async () => {
          if (!window.confirm(`Promote skill "${sk.name}" to permanent? It has a verified successful run; you are approving its exact current content.`)) return;
          try { await post(`/api/v1/skills/${sk.id}/promote`, { approved: true }); void renderSkills(wrap); }
          catch (e: any) { body.append(el('div', '', 'Promote failed: ' + (e?.message || e))); }
        });
        row.append(promote);
      }
      if (sk.state === 'sandbox') {
        const retire = el('button', 'btn small', 'Retire') as HTMLButtonElement;
        retire.addEventListener('click', async () => {
          try { await post(`/api/v1/skills/${sk.id}/state`, { state: 'retired' }); void renderSkills(wrap); } catch { /* ignore */ }
        });
        row.append(retire);
      }
      body.append(row);
    }
  } catch (e: any) {
    body.textContent = 'Skills unavailable: ' + (e?.message || e);
  }
}

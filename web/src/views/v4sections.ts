// v4 deck sections appended to Memory / Linux / Vault views:
// core-blocks editor + proactive journal (Memory), persistent sessions
// (Linux), hardware tiers + worker profiles (Vault). Each section is
// self-contained with honest empty/error states.
import { get, post } from '../api';
import { el } from '../util';

function esc(s: string): string {
  return s.replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c] as string));
}

// ---------- Memory: core blocks + proactive journal ----------

export function mountMemoryV4(root: HTMLElement): void {
  const head = el('h2', 'sec', 'Core memory — pinned blocks');
  const box = el('div', '');
  root.append(head, box);
  void (async () => {
    try {
      const r: any = await get('/api/v1/memory/core-blocks');
      const blocks: any[] = r.blocks || [];
      box.innerHTML = '';
      box.append(el('div', 'dim', 'Small pinned text (user model, active project, current intent) that always rides first in context — capped, traced in why-recall, never invented. Edit and save per block.'));
      for (const b of blocks) {
        const card = el('div', 'card');
        card.innerHTML = `<h3>${esc(b.title || b.name)}</h3>`;
        const ta = document.createElement('textarea');
        ta.className = 'field';
        ta.value = b.text || '';
        ta.placeholder = `(${esc(b.name)} — empty. Write what cognos should always know here.)`;
        ta.maxLength = r.cap_chars || 2000;
        const save = el('button', 'btn primary small', 'Save') as HTMLButtonElement;
        save.style.marginTop = '8px';
        save.addEventListener('click', async () => {
          try {
            await post('/api/v1/memory/core-blocks', { name: b.name, text: ta.value });
            save.textContent = 'Saved ✓';
            window.setTimeout(() => { save.textContent = 'Save'; }, 1500);
          } catch (e: any) { window.alert('save failed: ' + (e?.message || e)); }
        });
        card.append(ta, save);
        box.append(card);
      }
    } catch (e: any) {
      box.append(el('div', 'empty', 'Core blocks unavailable: ' + (e?.message || e)));
    }
  })();

  const jHead = el('h2', 'sec', 'Proactive journal');
  const jBox = el('div', '');
  root.append(jHead, jBox);
  void (async () => {
    try {
      const r: any = await get('/api/v1/proactive');
      const settings = r.settings || {};
      jBox.innerHTML = '';
      const ctrl = el('div', 'card');
      ctrl.innerHTML = `<h3>Autonomy: ${esc(settings.level || 'digest')}</h3>
        <div class="dim">Interrupts today: ${r.interrupts_today ?? 0} / ${settings.max_interrupt_per_day ?? 3}. Digest-only batches everything; interrupts must be earned (proactive level + budget + unmuted reason).</div>`;
      const row = el('div', 'row');
      const sel = document.createElement('select');
      sel.className = 'field';
      for (const lv of ['silent', 'digest', 'proactive']) {
        const o = document.createElement('option');
        o.value = lv; o.textContent = lv;
        if (lv === settings.level) o.selected = true;
        sel.append(o);
      }
      const save = el('button', 'btn primary small', 'Save level') as HTMLButtonElement;
      save.addEventListener('click', async () => {
        try {
          await post('/api/v1/proactive', { level: sel.value });
          window.alert('Proactive level: ' + sel.value);
        } catch (e: any) { window.alert('save failed: ' + (e?.message || e)); }
      });
      const sweep = el('button', 'btn small', 'Evaluate now') as HTMLButtonElement;
      sweep.addEventListener('click', async () => {
        try {
          const res: any = await post('/api/v1/proactive/evaluate', {});
          window.alert(`Sweep complete: ${res.count} decision(s) journalled.`);
          mountMemoryV4Refresh(jBox);
        } catch (e: any) { window.alert('sweep failed: ' + (e?.message || e)); }
      });
      row.append(sel, save, sweep);
      ctrl.append(row);
      jBox.append(ctrl);
      const journal: any[] = r.journal || [];
      if (!journal.length) {
        jBox.append(el('div', 'empty', 'No proactive decisions yet — the journal records considered-but-silent evaluations too (every sweep).'));
        return;
      }
      for (const d of journal.slice(0, 20)) {
        const rowEl = el('div', 'journalrow');
        rowEl.innerHTML = `<span class="out-${esc(d.outcome || 'silent')}">${esc(d.outcome || '')}</span> · ${esc(d.title || '')}
          <div class="faint mono" style="font-size:11px">${esc(d.evidence || '')} — ${esc(d.detail || '')}</div>`;
        const mute = el('button', 'btn small', 'Mute this reason') as HTMLButtonElement;
        mute.style.marginTop = '4px';
        mute.addEventListener('click', async () => {
          await post('/api/v1/proactive/mute', { reason: d.reason });
          window.alert('Muted: ' + d.reason);
        });
        rowEl.append(mute);
        jBox.append(rowEl);
      }
    } catch (e: any) {
      jBox.append(el('div', 'empty', 'Proactive journal unavailable: ' + (e?.message || e)));
    }
  })();
}

async function mountMemoryV4Refresh(_box: HTMLElement): Promise<void> {
  // Lightweight: full re-mount is handled by deck remount; here we just
  // reload the journal by re-fetching into the same container's parent.
  // (Kept simple to avoid duplicating mount logic.)
  window.location.hash = '#/memory';
}

// ---------- Linux: persistent sessions ----------

export function mountLinuxV4(root: HTMLElement): void {
  const head = el('h2', 'sec', 'Persistent sessions (vars + cwd survive)');
  const box = el('div', 'card');
  box.append(el('div', 'dim', 'Named sessions inside Local Linux: exports and cwd persist across calls via a state file (honest proot semantics — not an interactive PTY). Background jobs started here outlive the session until killed.'));
  const nameIn = document.createElement('input');
  nameIn.className = 'field';
  nameIn.placeholder = 'session name (e.g. build)';
  const cmdIn = document.createElement('input');
  cmdIn.className = 'field';
  cmdIn.placeholder = 'command, e.g. export TOKEN=abc && make -j4';
  const out = el('div', 'mono', '(no session output yet)');
  out.style.whiteSpace = 'pre-wrap';
  out.style.wordBreak = 'break-word';
  const row = el('div', 'row');
  const startBtn = el('button', 'btn small', 'Start') as HTMLButtonElement;
  const execBtn = el('button', 'btn primary small', 'Exec') as HTMLButtonElement;
  const readBtn = el('button', 'btn small', 'Read tail') as HTMLButtonElement;
  const killBtn = el('button', 'btn danger small', 'Kill') as HTMLButtonElement;
  const call = async (action: string) => {
    const name = nameIn.value.trim();
    if (!name && action !== 'list') { window.alert('enter a session name'); return; }
    const cmd = cmdIn.value.trim();
    try {
      const r: any = await post('/api/v1/linux/sessions', { action, name, cmd });
      out.textContent = r.output || JSON.stringify(r.session || r, null, 1).slice(0, 4000) || '(empty)';
      if (r.error) out.textContent = 'error: ' + r.error + '\n' + (r.output || '');
      if (r.session) out.textContent = `session ${r.session.name} (mode=${r.session.mode}, last=${r.session.last_used})\n` + out.textContent;
    } catch (e: any) { out.textContent = 'failed: ' + (e?.message || e); }
  };
  startBtn.addEventListener('click', () => void call('start'));
  execBtn.addEventListener('click', () => void call('exec'));
  readBtn.addEventListener('click', () => void call('read'));
  killBtn.addEventListener('click', () => void call('kill'));
  row.append(nameIn, startBtn, execBtn, readBtn, killBtn);
  box.append(row, cmdIn, out);
  root.append(head, box);
}

// ---------- Vault: hardware tiers + worker profiles ----------

export function mountVaultV4(root: HTMLElement): void {
  const head = el('h2', 'sec', 'Hardware tiers & local workers');
  const box = el('div', '');
  root.append(head, box);
  void (async () => {
    try {
      const r: any = await get('/api/v1/hardware');
      box.innerHTML = '';
      const card = el('div', 'card');
      const cls = r.device_class || 'unknown';
      const ram = r.ram_total_mb ? `${Math.round((r.ram_total_mb as number) / 1024)} GB` : 'unknown';
      card.innerHTML = `<h3>${esc(cls)} · ${ram} RAM</h3>
        <div class="dim">${esc(r.recommendation || '')}</div>
        <div class="meta mono">thermal ${r.has_thermal ? Number(r.thermal_max_c).toFixed(0) + '°C' : 'unknown'} · storage free ${r.storage_free ? Math.round(r.storage_free / 1e9) + ' GB' : 'unknown'} · model RAM budget ≤60%</div>
        <div class="dim" style="margin-top:6px">${esc(r.estimate_disclaimer || '')}</div>
        <div class="faint" style="font-size:12px">NPU status: ${esc(r.npu?.status || 'absent')} (absent | present_unprobed | present_probed)${r.npu?.genie_bin ? ' · ' + esc(r.npu.genie_bin) : ''}${r.npu?.lib_qnn_htp ? ' · libQnnHtp present' : ''} — ${esc(r.npu?.note || '')}</div>
        <div class="faint" style="font-size:12px">GenieX bridge: ${r.geniex?.detected ? `detected · sdk ${esc(r.geniex.sdk_version || '?')} · ${r.geniex.model_loaded ? 'model "' + esc(r.geniex.model || '') + '" loaded' : 'no model loaded'}${r.geniex.runtime ? ' · ' + esc(r.geniex.runtime) : ''}${r.geniex.compute_unit ? ' · ' + esc(r.geniex.compute_unit) : ''}` : 'not detected (open the Android app, place a .gguf, then Probe in Store)'}</div>`;
      box.append(card);
      // v4.1 measured tok/s (this device's own chat traces; medians).
      const measured: any[] = r.measured || [];
      const mcard = el('div', 'card');
      if (measured.length > 0) {
        let rows = measured.slice(0, 6).map((m: any) =>
          `<div class="mono dim">${esc(m.model)}${m.provider ? ' · ' + esc(m.provider) : ''} — ${Number(m.tok_s_median).toFixed(1)} tok/s median (n=${m.samples}, ${Number(m.tok_s_min).toFixed(1)}–${Number(m.tok_s_max).toFixed(1)}) · last ${esc(m.last_measured_at || '')}</div>`).join('');
        mcard.innerHTML = `<h3>Measured on this device</h3>${rows}<div class="faint" style="font-size:12px">Decode rate over generation window (TTFT excluded). Medians from chat traces.</div>`;
      } else {
        mcard.innerHTML = `<h3>Measured on this device</h3><div class="dim">No local runs measured yet — estimates shown below. Chat with a local model and its decode rate appears here.</div>`;
      }
      box.append(mcard);
      const profiles: any[] = r.profiles || [];
      for (const p of profiles) {
        const pc = el('div', 'card');
        const meas = p.measured_tok_s ? `<div class="mono" style="color:var(--green)">measured ${Number(p.measured_tok_s.tok_s_median).toFixed(1)} tok/s median (n=${p.measured_tok_s.samples}) — estimate: ${esc(p.est_tok_s)}</div>` : '';
        pc.innerHTML = `<h3>${esc(p.name)}</h3>
          <div class="mono dim">${p.slots} slot(s) · ${esc(p.model_tier)} · ctx/slot ${p.context_per_slot} (shared KV: total ${p.total_context}) · ${esc(p.est_tok_s)}</div>
          ${meas}
          <div class="dim">${esc(p.recommendation || '')}</div>`;
        box.append(pc);
      }
      const vs = r.vault_scale || {};
      const vcard = el('div', 'card');
      vcard.innerHTML = `<h3>Vault scale</h3>
        <div class="mono dim">vectors ${vs.vectors ?? 0} · chunks ${vs.stats?.chunks ?? 0} · facts ${vs.stats?.relations ?? 0} · episodes ${vs.stats?.episodes ?? 0}</div>
        <div class="dim">${esc(vs.note || '')}</div>`;
      box.append(vcard);
    } catch (e: any) {
      box.append(el('div', 'empty', 'Hardware profile unavailable: ' + (e?.message || e)));
    }
  })();
}

// Linux & Device deck: live telemetry strip (real sysfs//proc values;
// unknowns shown as —), embedded Alpine PTY, process supervisor controls.
import { get, post, TermWidget, wsURL } from '../api';
import { el, fmtBytes, fmtMB, fmtTime } from '../util';
import { mountLinuxV4 } from './v4sections';

export class LinuxView {
  root: HTMLElement;
  private teleBox: HTMLElement;
  private linuxBox: HTMLElement;
  private procBox: HTMLElement;
  private pre: HTMLPreElement;
  private term: TermWidget;
  private timer = 0;
  private eventsWs: WebSocket | null = null;

  constructor() {
    this.root = el('section', 'view no-pad');
    const inner = el('div');
    inner.style.padding = '14px 14px 0';
    inner.append(el('h2', 'sec', 'Linux & device'));
    this.teleBox = el('div', 'card');
    this.teleBox.append(el('div', 'dim', 'Reading telemetry…'));
    inner.append(this.teleBox);
    // Local Linux card (v3)
    this.linuxBox = el('div', 'card');
    this.linuxBox.style.marginTop = '12px';
    this.linuxBox.append(el('h3', '', 'Local Linux (Alpine rootfs)'));
    this.linuxBox.append(el('div', 'dim', 'A real Linux you own, inside the app. The agent runs commands in it via linux_exec.'));
    const linuxStatus = el('div', 'mono', 'checking…');
    linuxStatus.id = 'linux-status';
    this.linuxBox.append(linuxStatus);
    const linuxRow = el('div', 'chips');
    linuxRow.style.marginTop = '8px';
    const installBtn = el('button', 'chip', 'Install from Store') as HTMLButtonElement;
    installBtn.title = 'Opens the Store deck (Local Linux section)';
    installBtn.addEventListener('click', () => {
      const storeBtn = document.querySelector('[data-deck="store"]') as HTMLButtonElement | null;
      storeBtn?.click();
    });
    const devPack = el('button', 'chip', 'apk: dev pack') as HTMLButtonElement;
    devPack.addEventListener('click', () => void this.installPack('dev'));
    const mediaPack = el('button', 'chip', 'apk: media+OCR/PDF pack') as HTMLButtonElement;
    mediaPack.addEventListener('click', () => void this.installPack('media'));
    linuxRow.append(installBtn, devPack, mediaPack);
    this.linuxBox.append(linuxRow);
    const execIn = document.createElement('input');
    execIn.className = 'field';
    execIn.placeholder = 'run inside local Linux, e.g. apk add curl && curl -I https://example.com';
    execIn.style.marginTop = '8px';
    const execBtn = el('button', 'btn primary', 'Run in Linux') as HTMLButtonElement;
    execBtn.style.marginTop = '8px';
    const execOut = el('div', 'mono', '');
    execOut.style.whiteSpace = 'pre-wrap';
    execOut.style.wordBreak = 'break-word';
    execBtn.addEventListener('click', async () => {
      const cmd = execIn.value.trim();
      if (!cmd) return;
      execOut.textContent = 'running…';
      try {
        const r = await post('/api/v1/linux/exec', { cmd });
        execOut.textContent = (r.ok ? '' : 'error: ' + (r.error || '') + '\n') + (r.output || '');
      } catch (e: any) { execOut.textContent = e.message; }
    });
    this.linuxBox.append(execIn, execBtn, execOut);
    inner.append(this.linuxBox);
    this.root.append(inner);

    // terminal
    const tw = el('div', 'termwrap');
    const head = el('div', 'term-head');
    const title = el('span', 'mono faint', 'ALPINE PTY');
    title.style.fontSize = '11px';
    head.style.flex = '1';
    const connBtn = el('button', 'btn small primary', 'Connect') as HTMLButtonElement;
    const disBtn = el('button', 'btn small', 'Disconnect') as HTMLButtonElement;
    connBtn.addEventListener('click', () => this.term.connect());
    disBtn.addEventListener('click', () => this.term.disconnect());
    head.append(title, connBtn, disBtn);
    tw.append(head);
    const termBox = el('div', 'term');
    this.pre = document.createElement('pre');
    this.pre.textContent = 'cognos terminal — tap Connect for a real Alpine /bin/sh over WebSocket PTY.\n';
    const cmd = document.createElement('input');
    cmd.className = 'cmdline';
    cmd.placeholder = 'type command + Enter (e.g. uname -a)';
    cmd.enterKeyHint = 'go';
    this.term = new TermWidget(this.pre, cmd);
    termBox.append(this.pre, cmd);
    tw.append(termBox);
    this.root.append(tw);

    const inner2 = el('div');
    inner2.style.padding = '16px 14px 0';
    inner2.append(el('h2', 'sec', 'Supervised processes'));
    const addRow = el('div', 'row');
    const nameIn = document.createElement('input');
    nameIn.className = 'field'; nameIn.placeholder = 'name (e.g. llama)';
    const cmdIn = document.createElement('input');
    cmdIn.className = 'field'; cmdIn.placeholder = 'command (e.g. llama-server)';
    const argsIn = document.createElement('input');
    argsIn.className = 'field'; argsIn.placeholder = 'args (space separated)';
    const startBtn = el('button', 'btn primary', 'Start') as HTMLButtonElement;
    startBtn.addEventListener('click', async () => {
      const command = cmdIn.value.trim();
      if (!command) { window.alert('command required'); return; }
      const args = argsIn.value.trim() ? argsIn.value.trim().split(/\s+/) : [];
      try {
        await post('/api/v1/processes', {
          name: nameIn.value.trim() || command, command, args, restart_policy: 'never',
        });
        void this.refreshProcs();
      } catch (e: any) { window.alert(e.message); }
    });
    addRow.append(nameIn, cmdIn, argsIn, startBtn);
    inner2.append(addRow);
    this.procBox = el('div', 'card');
    this.procBox.style.marginTop = '12px';
    inner2.append(this.procBox);
    inner2.append(el('h2', 'sec', 'Device actions'));
    const actRow = el('div', 'chips');
    for (const [label, action] of [
      ['Toast notification', 'notify'], ['Copy to clipboard', 'clipboard_write'], ['Read clipboard', 'clipboard_read'],
    ] as const) {
      const b = el('button', 'chip', label) as HTMLButtonElement;
      b.addEventListener('click', () => void this.deviceAction(action));
      actRow.append(b);
    }
    inner2.append(actRow);
    const actOut = el('div', 'card mono', '');
    actOut.id = 'dev-action-out';
    actOut.style.display = 'none';
    actOut.style.whiteSpace = 'pre-wrap';
    actOut.style.wordBreak = 'break-word';
    inner2.append(actOut);
    this.root.append(inner2);
    mountLinuxV4(inner2);
  }

  mount(): void {
    void this.refreshTelemetry();
    void this.refreshProcs();
    void this.refreshLinux();
    this.connectEvents();
    this.timer = window.setInterval(() => { void this.refreshTelemetry(); }, 5000);
  }

  async refreshLinux(): Promise<void> {
    const elx = this.root.querySelector('#linux-status') as HTMLElement | null;
    if (!elx) return;
    try {
      const s = await get('/api/v1/linux/status');
      const packs = (s.packs || []).join(', ') || 'none';
      elx.textContent = s.installed
        ? `mode: ${s.mode} · size: ${fmtBytes(s.size_bytes)} · packs: ${packs}${s.proot ? ' · proot: ' + s.proot : ''}`
        : `not installed — mode would be ${s.mode}. Install from Store → Local Linux.`;
    } catch (e: any) {
      elx.textContent = 'status unavailable: ' + e.message;
    }
  }

  private async installPack(pack: string): Promise<void> {
    try {
      const r = await post(`/api/v1/linux/packs/${pack}`, {});
      window.alert(`pack ${pack} install started (job ${r.job_id}) — watch Store downloads + notifications.`);
    } catch (e: any) { window.alert(e.message); }
  }

  unmount(): void {
    window.clearInterval(this.timer);
    if (this.eventsWs) { try { this.eventsWs.close(); } catch { /* noop */ } this.eventsWs = null; }
  }

  private connectEvents(): void {
    if (this.eventsWs) return;
    try {
      this.eventsWs = new WebSocket(wsURL('/api/v1/ws/events'));
      this.eventsWs.onmessage = (ev) => {
        try {
          const m = JSON.parse(String(ev.data));
          if (m.kind === 'telemetry' && m.snapshot) this.renderTelemetry(m.snapshot);
        } catch { /* noop */ }
      };
      this.eventsWs.onclose = () => { this.eventsWs = null; };
    } catch { /* events are best-effort; polling covers telemetry */ }
  }

  async refreshTelemetry(): Promise<void> {
    try {
      const snap = await get('/api/v1/device/telemetry');
      this.renderTelemetry(snap);
    } catch (e: any) {
      this.teleBox.innerHTML = '';
      this.teleBox.append(el('div', 'err', `telemetry unavailable: ${e.message}`));
    }
  }

  private renderTelemetry(s: any): void {
    this.teleBox.innerHTML = '';
    const kv = (k: string, v: string) => {
      const row = el('div', 'kv');
      row.append(el('span', 'k', k), el('span', 'v', v));
      return row;
    };
    const zones = s.thermal_zones || {};
    const zoneCount = Object.keys(zones).length;
    this.teleBox.append(
      kv('thermal max', s.has_thermal ? `${Number(s.thermal_max_c).toFixed(1)} °C` : 'unknown (proot)'),
      kv('thermal zones', s.has_thermal ? `${zoneCount} plausible` : '—'),
      kv('memory', `${fmtMB(s.mem_avail_mb)} avail / ${fmtMB(s.mem_total_mb)}`),
      kv('storage free', fmtBytes(s.storage_free_bytes)),
      kv('battery', s.battery_known ? `${s.battery_pct}%${s.charging ? ' · charging' : ''}` : 'unknown (no bridge)'),
      kv('uptime', s.uptime_known ? fmtTime(s.uptime_sec) : 'unknown (proot)'),
      kv('cpus', s.cpus ? String(s.cpus) : '—'),
      kv('load avg', s.load_known ? 'readable' : 'hidden by proot'),
    );
    const caps = s.capabilities || {};
    const capLine = el('div', 'meta mono faint', capsText(caps));
    capLine.style.marginTop = '8px';
    this.teleBox.append(capLine);
  }

  async refreshProcs(): Promise<void> {
    this.procBox.innerHTML = '';
    let rows: any[] = [];
    try { rows = await get('/api/v1/processes'); } catch { rows = []; }
    if (!rows.length) {
      this.procBox.append(el('div', 'dim', 'No supervised processes. Start a local LLM server, tunnel, or worker above — logs land in data/logs/.'));
      return;
    }
    for (const p of rows) {
      const row = el('div', 'listrow');
      const grow = el('div', 'grow');
      grow.append(el('div', 't1', `${p.name} `));
      const st = el('span', `mono ${p.status === 'running' ? 'okc' : 'faint'}`, p.status);
      grow.querySelector('.t1')!.append(st);
      grow.append(el('div', 't2', `pid ${p.pid} · ${p.command} · exit ${p.exit_code ?? '—'}`));
      const logs = el('button', 'btn small', 'Logs') as HTMLButtonElement;
      logs.addEventListener('click', async () => {
        try {
          const r = await get(`/api/v1/processes/${p.id}/logs`);
          const out = this.root.querySelector('#dev-action-out') as HTMLElement;
          out.style.display = 'block';
          out.textContent = r.log || '(empty log)';
        } catch (e: any) { window.alert(e.message); }
      });
      const stop = el('button', 'btn small danger', 'Stop') as HTMLButtonElement;
      stop.disabled = p.status !== 'running';
      stop.addEventListener('click', async () => {
        try { await post(`/api/v1/processes/${p.id}/stop`, {}); void this.refreshProcs(); }
        catch (e: any) { window.alert(e.message); }
      });
      row.append(grow, logs, stop);
      this.procBox.append(row);
    }
  }

  private async deviceAction(action: string): Promise<void> {
    let arg = '';
    if (action === 'notify') arg = window.prompt('Notification text:', 'cognos ping') || '';
    if (action === 'clipboard_write') arg = window.prompt('Text to copy:') || '';
    const out = this.root.querySelector('#dev-action-out') as HTMLElement;
    out.style.display = 'block';
    try {
      const r = await post('/api/v1/device/action', { action, arg });
      out.textContent = r.capability_unavailable
        ? `⚠ unavailable on this host: ${r.error}`
        : (r.output || 'done');
    } catch (e: any) {
      out.textContent = e.message;
    }
  }
}

function capsText(caps: Record<string, boolean>): string {
  const on: string[] = [];
  const off: string[] = [];
  for (const [k, v] of Object.entries(caps)) (v ? on : off).push(k);
  return `capabilities ✓ ${on.join(', ') || '—'} · ✗ ${off.join(', ') || '—'}`;
}

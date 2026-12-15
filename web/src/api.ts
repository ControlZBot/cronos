// cognos API client: token from localStorage (prompted once), JSON helpers,
// SSE chat parser, WebSocket helpers. All endpoints are the real Go routes.

const TOKEN_KEY = 'cognos_token';

export function getToken(): string {
  return localStorage.getItem(TOKEN_KEY) || '';
}
export function setToken(t: string): void {
  if (t) localStorage.setItem(TOKEN_KEY, t);
  else localStorage.removeItem(TOKEN_KEY);
}

export async function api<T = any>(path: string, init: RequestInit = {}): Promise<T> {
  const headers = new Headers(init.headers || {});
  const tok = getToken();
  if (tok) headers.set('Authorization', `Bearer ${tok}`);
  if (init.body && typeof init.body === 'string') headers.set('Content-Type', 'application/json');
  const res = await fetch(path, { ...init, headers });
  const text = await res.text();
  let data: any = null;
  try { data = text ? JSON.parse(text) : null; } catch { data = { raw: text }; }
  if (!res.ok) {
    const msg = data?.error?.message || `HTTP ${res.status}`;
    const err: any = new Error(msg);
    err.status = res.status;
    err.body = data;
    throw err;
  }
  return data as T;
}

export const get = <T = any>(path: string) => api<T>(path);
export const post = <T = any>(path: string, body: any) =>
  api<T>(path, { method: 'POST', body: JSON.stringify(body) });
export const patch = <T = any>(path: string, body: any) =>
  api<T>(path, { method: 'PATCH', body: JSON.stringify(body) });
export const del = <T = any>(path: string) => api<T>(path, { method: 'DELETE' });

export interface ChatHandlers {
  onDelta(text: string): void;
  onTracePartial(v: any): void;
  onDone(v: any): void;
  onError(msg: string): void;
}

/** POST /api/v1/chat (SSE). Returns an abort function. */
export function streamChat(payload: any, h: ChatHandlers): () => void {
  const ctrl = new AbortController();
  (async () => {
    try {
      const headers = new Headers({ 'Content-Type': 'application/json' });
      const tok = getToken();
      if (tok) headers.set('Authorization', `Bearer ${tok}`);
      const res = await fetch('/api/v1/chat', {
        method: 'POST',
        body: JSON.stringify(payload),
        headers,
        signal: ctrl.signal,
      });
      if (!res.ok || !res.body) {
        let msg = `HTTP ${res.status}`;
        try {
          const j = await res.clone().json();
          msg = j?.error?.message || msg;
        } catch { /* keep default */ }
        h.onError(msg);
        return;
      }
      const reader = res.body.getReader();
      const dec = new TextDecoder();
      let buf = '';
      for (;;) {
        const { done, value } = await reader.read();
        if (done) break;
        buf += dec.decode(value, { stream: true });
        let idx: number;
        while ((idx = buf.indexOf('\n\n')) >= 0) {
          const block = buf.slice(0, idx);
          buf = buf.slice(idx + 2);
          let ev = 'message';
          let data = '';
          for (const line of block.split('\n')) {
            if (line.startsWith('event:')) ev = line.slice(6).trim();
            else if (line.startsWith('data:')) data += line.slice(5).trim();
          }
          if (!data) continue;
          let parsed: any = null;
          try { parsed = JSON.parse(data); } catch { /* ignore */ }
          if (!parsed) continue;
          if (ev === 'delta') h.onDelta(String(parsed.text ?? ''));
          else if (ev === 'trace_partial') h.onTracePartial(parsed);
          else if (ev === 'done') h.onDone(parsed);
          else if (ev === 'error') h.onError(String(parsed.message ?? 'stream error'));
        }
      }
    } catch (e: any) {
      if (e?.name === 'AbortError') h.onError('__aborted__');
      else h.onError(e?.message || 'stream failed');
    }
  })();
  return () => ctrl.abort();
}

export function wsURL(path: string): string {
  const proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
  const tok = getToken();
  const qs = tok ? `?token=${encodeURIComponent(tok)}` : '';
  return `${proto}//${location.host}${path}${qs}`;
}

/** Minimal real terminal widget over /api/v1/ws/pty (input line + scrollback).
 *  ANSI escapes are stripped for the line editor; the server PTY is real. */
export class TermWidget {
  private pre: HTMLPreElement;
  private input: HTMLInputElement;
  private ws: WebSocket | null = null;
  private buf = '';
  private timer: number | undefined;

  constructor(pre: HTMLPreElement, input: HTMLInputElement) {
    this.pre = pre;
    this.input = input;
    input.addEventListener('keydown', (e) => {
      if (e.key === 'Enter') {
        const v = this.input.value;
        this.send(v + '\n');
        this.input.value = '';
      }
    });
  }

  connect(): void {
    this.disconnect();
    try {
      this.ws = new WebSocket(wsURL('/api/v1/ws/pty'));
    } catch {
      this.append('\r\n[ws unavailable]\r\n');
      return;
    }
    this.ws.binaryType = 'arraybuffer';
    this.ws.onopen = () => {
      this.append('\r\n\x1b[33m● connected — Alpine PTY (/bin/sh)\x1b[0m\r\n');
      this.sendResize();
    };
    this.ws.onmessage = (ev) => {
      if (typeof ev.data === 'string') this.append(ev.data);
      else this.append(new TextDecoder().decode(ev.data as ArrayBuffer));
    };
    this.ws.onclose = () => this.append('\r\n\x1b[31m● pty closed — tap Connect to reopen\x1b[0m\r\n');
    this.ws.onerror = () => this.append('\r\n\x1b[31m● ws error\x1b[0m\r\n');
  }

  disconnect(): void {
    if (this.ws) {
      try { this.ws.close(); } catch { /* noop */ }
      this.ws = null;
    }
  }

  send(data: string): void {
    if (this.ws && this.ws.readyState === WebSocket.OPEN) {
      this.ws.send(data);
    }
  }

  sendResize(): void {
    this.send(JSON.stringify({ cols: 80, rows: 24 }));
  }

  private append(s: string): void {
    this.buf += stripANSI(s);
    if (this.buf.length > 120000) this.buf = this.buf.slice(-120000);
    if (this.timer !== undefined) return;
    this.timer = window.setTimeout(() => {
      this.timer = undefined;
      this.pre.textContent = this.buf;
      this.pre.scrollTop = this.pre.scrollHeight;
    }, 30);
  }
}

const ANSI_RE = /\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07]*(\x07|\x1b\\)|\x1b[@-Z\\-_]/g;
export function stripANSI(s: string): string {
  return s.replace(ANSI_RE, '').replace(/\r\n/g, '\n');
}

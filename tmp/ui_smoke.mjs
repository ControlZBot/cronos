// DOM smoke test for the built cognos UI bundle (no browser available).
import { readFileSync, readdirSync } from 'node:fs';
import { join } from 'node:path';

const dist = 'web/dist';
const html = readFileSync(join(dist, 'index.html'), 'utf8');
const assets = readdirSync(join(dist, 'assets'));
const jsFile = assets.find((f) => f.endsWith('.js'));
const cssFile = assets.find((f) => f.endsWith('.css'));
if (!jsFile || !cssFile) throw new Error(`missing built assets: ${assets.join(',')}`);
const js = readFileSync(join(dist, 'assets', jsFile), 'utf8');
const css = readFileSync(join(dist, 'assets', cssFile), 'utf8');

const checks = [];
const must = (name, ok, detail = '') => checks.push([name, ok, detail]);

// HTML shell
must('html-root', /<div id="app">/.test(html));
must('html-viewport', /name="viewport"/.test(html));
must('html-module-script', new RegExp(jsFile.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')).test(html));

// Bundle references (minified names survive as string literals/classes)
for (const s of ['Console', 'Memory', 'Linux', 'Vault', 'Agent', 'Store', 'Auto', 'Automations',
  'Context X-Ray', 'cognos_token', '/api/v1/chat', '/api/v1/ws/pty', '/api/v1/ws/events',
  'heuristic', 'Supervised processes', 'Inference providers',
  'Install everything', '/api/v1/store/catalog', '/api/v1/store/downloads',
  '/api/v1/onboarding/install', '/api/v1/backup', 'Download backup',
  '/api/v1/automations', '/api/v1/notifications', '/api/v1/tools',
  '/api/v1/linux/status', '/api/v1/linux/exec', '/api/v1/voice/transcribe', '/api/v1/voice/synthesize',
  '/api/v1/update/check', '/api/v1/update/stage', 'linux_exec', 'Local Linux',
  '/api/v1/providers/health', '/api/v1/attachments/upload', '/api/v1/privacy/redact-preview',
  '/api/v1/knowledge/watches', '/api/v1/cartridges/build', 'Regenerate', 'Approve plan',
  '/api/v1/backup?encrypted=1',
  // v3.5 OS shell + trust center + actionable inbox
  '/api/v1/today', 'Today brief', '/api/v1/memory/timeline', '/api/v1/memory/capture',
  '/api/v1/notifications/action', '/api/v1/integrations', 'palette-back', 'Ctrl/⌘K',
  'Capture & retention', '⏰ 15m', 'Integrations',
  // v3.6 time: away briefs, time machine, assist mode, templates, quiet hours
  'away_text', '🌙 away', '/api/v1/memory/activity', '/api/v1/memory/onthisday',
  '/api/v1/memory/asof', 'On this day', 'Time travel', 'mountAssist', 'assist',
  '/api/v1/templates', 'Templates — one tap, done', '/api/v1/eco/quiet-hours', 'Quiet hours',
  // v3.7 signal: prioritized inbox, nudges, privacy receipts, why-recall
  '/api/v1/notifications/signal', 'priority_band', 'Why this was recalled', '/api/v1/memory/context',
  '/api/v1/memory/nudges', '/api/v1/memory/privacy', 'Pause 1h', 'Mute 1h', 'preflight',
  // v3.8 quiet signal: feedback actions, stats, controls, evening digest
  'Not relevant', 'Snooze entity', 'Reset nudge learning', '/api/v1/memory/nudges/stats',
  '/api/v1/memory/nudges/controls', '/api/v1/memory/nudges/reset', 'match_kind', 'confidence',
  'Model summary in digests', 'summaries can be wrong', '🧠 Nudges', 'quiet_held',
  // v3.9 measured: embedder mode, changed facts, signal calibration, search debug
  'embedder_mode', 'changed facts', 'Signal calibration', 'Search debug', 'knowledge_updates',
  // v4.0 companion: subagents, forge registry, core blocks, proactive, tiers, sessions, run tree
  // (kernel tool names live in the daemon catalog — asserted by final_probe; bundle carries the deck copy)
  'delegate_task', 'Run tree', 'linux_exec',
  '/api/v1/tools/registry', '/api/v1/skills/proposals', '/api/v1/memory/core-blocks',
  '/api/v1/proactive', '/api/v1/hardware', '/api/v1/linux/sessions',
  'Run tree', 'Forged tools', 'Skill proposals', 'Core memory', 'Proactive journal',
  'Hardware tiers', 'Persistent sessions', 'More',
  // v4.1 measured tok/s + council auto + QNN manual path + ttft
  'Measured on this device', 'measured_tok_s', 'Council auto-trigger', '/api/v1/agent/council-settings',
  'runtime-qnn-genie', '/api/v1/hardware/qnn-probe', 'source_url', 'ttft_ms',
  'Install from URL', 'present_probed',
  // v4.2 GenieX bridge (APK loopback NPU)
  'Probe GenieX bridge (NPU)', '/api/v1/geniex/probe', 'GenieX bridge:', '18082']) {
  must(`js-contains:${s}`, js.includes(s));
}

// CSS: OLED black + amber + 48dp-ish touch targets + bottom nav (v4 M3)
must('css-true-black', css.includes('--bg:#000') || css.includes('--bg: #000'));
must('css-amber', css.includes('--amber:#ffb000') || css.includes('--amber: #ffb000'));
must('css-bottomnav', css.includes('bottomnav'));
must('css-touch-targets', /min-height:\s*(38|40|44|48|64)px/.test(css));
// v4 design-system markers
must('css-reduced-motion', css.includes('prefers-reduced-motion'));
must('css-focus-visible', css.includes('focus-visible'));
must('css-shape-scale', css.includes('--shape-xl'));
must('css-sheet', css.includes('sheet-back'));

const failed = checks.filter((c) => !c[1]);
for (const [n, ok] of checks) console.log(`${ok ? 'PASS' : 'FAIL'} ${n}`);
console.log(`\n${checks.length - failed.length}/${checks.length} checks passed; bundle=${(js.length / 1024).toFixed(1)}KB css=${(css.length / 1024).toFixed(1)}KB`);
process.exit(failed.length ? 1 : 0);

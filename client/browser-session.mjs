// #281: ONE leased Chrome process per Node run, with an isolated browser context
// (own storage, timers, prototypes, sockets) and a fresh page per measurement.
// Replaces one Chrome launch (+ fixed nav sleeps) per harness call.  Failures of
// the browser, CDP or page stay failures: nothing here skips, and a dead Chrome
// is relaunched on the next use rather than reused.
import { existsSync } from 'node:fs';
import { createServer } from 'node:http';
import { mkdtemp, readFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { dirname, extname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { withBrowserLease, spawnOwnedBrowser, stopOwnedBrowser } from './browser-lease.mjs';

const ROOT = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const FIXTURE_HTML = '<!doctype html><html><head></head><body></body></html>';
const TYPES = { '.mjs': 'text/javascript', '.css': 'text/css', '.json': 'application/json',
  '.svg': 'image/svg+xml', '.png': 'image/png', '.webp': 'image/webp' };
const IDLE_CLOSE_MS = 1500;
export const sleep = (ms) => new Promise((done) => setTimeout(done, ms));

/** Locate a Chrome-family binary: CHROME_BIN, the macOS app, then PATH names. */
export function findChrome() {
  const names = ['chromium', 'chromium-browser', 'google-chrome'];
  return [process.env.CHROME_BIN, '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
    ...(process.env.PATH || '').split(':').flatMap((dir) => names.map((name) => join(dir, name)))]
    .filter(Boolean).find(existsSync) ?? null;
}

/** Minimal CDP client over one WebSocket; every call is bounded. */
async function cdpConnect(url, timeoutMs = 20000) {
  const ws = new WebSocket(url);
  await new Promise((done, reject) => { ws.onopen = done; ws.onerror = () => reject(new Error(`CDP connect failed: ${url}`)); });
  let id = 0;
  const pending = new Map();
  ws.onmessage = ({ data }) => {
    const message = JSON.parse(data);
    const entry = pending.get(message.id);
    if (!entry) return;
    pending.delete(message.id); clearTimeout(entry.timer);
    if (message.error) entry.reject(new Error(JSON.stringify(message.error))); else entry.resolve(message.result);
  };
  let closed = false;
  ws.onclose = () => {
    closed = true;
    for (const entry of pending.values()) { clearTimeout(entry.timer); entry.reject(new Error('CDP connection closed')); }
    pending.clear();
  };
  const send = (method, params = {}) => new Promise((resolveCall, reject) => {
    const key = ++id;
    const timer = setTimeout(() => { pending.delete(key); reject(new Error(`CDP timeout: ${method}`)); }, timeoutMs);
    pending.set(key, { resolve: resolveCall, reject, timer });
    ws.send(JSON.stringify({ id: key, method, params }));
  });
  return { send, isClosed: () => closed, close: () => { try { ws.close(); } catch { /* already closed */ } } };
}

/** Launch the leased Chrome + fixture server.  Returns the session object. */
async function launch() {
  // #260: the one per-host lease is held for the whole session lifetime.
  let releaseLease;
  const held = new Promise((done) => { releaseLease = done; });
  let leaseAcquired;
  const acquired = new Promise((done, reject) => { leaseAcquired = { done, reject }; });
  const leaseRun = withBrowserLease(async () => { leaseAcquired.done(); await held; })
    .catch((error) => { leaseAcquired.reject(error); throw error; });
  leaseRun.catch(() => {});
  await acquired;
  // #416: resolve AFTER the lease so a supervisor-exported CHROME_BIN is honoured.
  const chrome = findChrome();
  if (!chrome) {
    releaseLease(); await leaseRun.catch(() => {});
    throw Object.assign(new Error('browser witness needs Chrome (set CHROME_BIN)'), { code: 'CHROME_MISSING' });
  }
  let server; let proc; let profile; let browser; let version;
  const pages = new Set();
  const closeAll = async () => {
    for (const page of [...pages]) await page.close().catch(() => {});
    browser?.close();
    try {
      // #282: bounded descendant-first teardown by the lease holder, before the profile goes.
      if (proc) await stopOwnedBrowser(proc);
    } finally {
      if (server) { server.closeAllConnections(); await new Promise((done) => server.close(done)); }
      if (profile) await rm(profile, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 });
      releaseLease(); await leaseRun.catch(() => {});
    }
  };
  try {
    server = createServer(async (req, res) => {
      try {
        const path = new URL(req.url, 'http://localhost').pathname;
        const file = resolve(ROOT, `.${path}`);
        if (!file.startsWith(`${ROOT}/`)) throw new Error('Invalid path');
        res.setHeader('Content-Type', TYPES[extname(file)] || 'text/html');
        res.end(path === '/fixture' ? FIXTURE_HTML : await readFile(file));
      } catch { res.writeHead(404).end(); }
    });
    await new Promise((done) => server.listen(0, '127.0.0.1', done));
    profile = await mkdtemp(join(tmpdir(), 'cm-session-'));
    // Keep headless startup away from the operator's real-home preferences.
    const env = { ...process.env, HOME: profile, CFFIXED_USER_HOME: profile, MAC_CHROMIUM_TMPDIR: profile };
    try {
      proc = await spawnOwnedBrowser(chrome, ['--headless=new', '--no-sandbox', '--disable-gpu', '--password-store=basic',
        '--use-mock-keychain', '--remote-debugging-port=0', `--user-data-dir=${profile}`, 'about:blank'], { profile, env });
    } catch (launchError) {
      throw Object.assign(new Error(`Chrome did not start (${chrome}): ${launchError.message}`),
        { code: launchError.code === 'ENOENT' ? 'CHROME_MISSING' : launchError.code });
    }
    let port;
    for (let n = 0; n < 200 && !port; n += 1) {
      try { port = (await readFile(join(profile, 'DevToolsActivePort'), 'utf8')).split('\n')[0]; } catch { /* not yet */ }
      if (!port) await sleep(50);
    }
    if (!port) throw new Error('Chrome did not start');
    version = await (await fetch(`http://127.0.0.1:${port}/json/version`)).json();
    browser = await cdpConnect(version.webSocketDebuggerUrl);
  } catch (error) {
    await closeAll().catch(() => {});
    throw error;
  }
  const origin = `http://127.0.0.1:${server.address().port}`;
  const session = {
    closed: false,
    pid: proc.pid,
    alive: () => !browser.isClosed() && !session.closed,
    /** Fresh isolated context + page, sized/emulated, navigated to the fixture and ready. */
    async page({ width, height, mobile = width < 600, touch } = {}) {
      const { browserContextId } = await browser.send('Target.createBrowserContext', { disposeOnDetach: false });
      let conn; let targetId;
      const page = {
        async close() {
          pages.delete(page); conn?.close();
          if (targetId) await browser.send('Target.closeTarget', { targetId }).catch(() => {});
          await browser.send('Target.disposeBrowserContext', { browserContextId }).catch(() => {});
        },
      };
      pages.add(page);
      try {
        ({ targetId } = await browser.send('Target.createTarget', { url: 'about:blank', browserContextId }));
        conn = await cdpConnect(`ws://127.0.0.1:${new URL(version.webSocketDebuggerUrl).port}/devtools/page/${targetId}`);
        page.send = conn.send;
        page.evaluate = async (expression) => {
          const response = await conn.send('Runtime.evaluate', { expression, awaitPromise: true, returnByValue: true });
          if (response.exceptionDetails) throw new Error(JSON.stringify(response.exceptionDetails));
          return response.result.value;
        };
        if (width) await conn.send('Emulation.setDeviceMetricsOverride', { width, height, deviceScaleFactor: 1, mobile });
        if (touch !== undefined) await conn.send('Emulation.setTouchEmulationEnabled', { enabled: touch, maxTouchPoints: 1 });
        const nav = await conn.send('Page.navigate', { url: `${origin}/fixture` });
        if (nav.errorText) throw new Error(`fixture navigation failed: ${nav.errorText}`);
        // Bounded readiness (document loaded on the fixture URL) instead of a fixed nav sleep.
        const deadline = Date.now() + 10000;
        while (!(await page.evaluate(`document.readyState === 'complete' && location.pathname === '/fixture'`))) {
          if (Date.now() > deadline) throw new Error('fixture page was not ready within 10s');
          await sleep(5);
        }
        return page;
      } catch (error) {
        await page.close().catch(() => {});
        throw error;
      }
    },
    async close() {
      if (session.closed) return;
      session.closed = true;
      await closeAll();
    },
  };
  return session;
}

let shared = null;
let users = 0;
let idleTimer = null;
// No exit hook needed: the #282 lease holder tears owned Chrome trees down if Node dies.

/** Run `fn(session)` on the shared leased Chrome; a dead session is relaunched. */
export async function withBrowserSession(fn) {
  clearTimeout(idleTimer);
  if (shared?.session && !shared.session.alive()) { const stale = shared; shared = null; await stale.session.close().catch(() => {}); }
  if (!shared) {
    const entry = { session: null, opening: null };
    entry.opening = launch().then((session) => { entry.session = session; return session; });
    shared = entry;
    entry.opening.catch(() => { if (shared === entry) shared = null; });
  }
  users += 1;
  try {
    return await fn(await shared.opening);
  } finally {
    users -= 1;
    if (users === 0) idleTimer = setTimeout(() => { closeBrowserSession().catch(() => {}); }, IDLE_CLOSE_MS);
  }
}

/** Tear the shared session down (idempotent); also runs after an idle gap. */
export async function closeBrowserSession() {
  clearTimeout(idleTimer);
  const current = shared;
  if (!current || users > 0) return;
  shared = null;
  const session = await current.opening.catch(() => null);
  await session?.close();
}

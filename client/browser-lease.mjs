// #260/#282: one per-host lease, held by an out-of-process tree supervisor.
// A SIGKILL of Node closes its pipe; Python cleans OWNED descendants before it
// releases the existing safe guard. Never signal historical or arbitrary PIDs.
import { spawn } from 'node:child_process';
import { existsSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const ROOT = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const SUPERVISOR = join(ROOT, 'tests', 'browser_tree.py');
const OWNER_ENV = 'CARDMASTER_BROWSER_LEASE_OWNER';
let shared = null;

function python() {
  if (process.env.CARDMASTER_PYTHON) return process.env.CARDMASTER_PYTHON;
  const venv = join(ROOT, '.venv', 'bin', 'python');
  return existsSync(venv) ? venv : 'python3';
}

function acquire() {
  return new Promise((resolveLease, reject) => {
    const child = spawn(python(), ['-B', SUPERVISOR], {
      detached: true, stdio: ['pipe', 'pipe', 'pipe'],
      env: { CARDMASTER_QA_GUARD_TIMEOUT: '600', ...process.env },
    });
    let out = '', err = '', settled = false, serial = 0;
    const pending = new Map();
    const exited = new Promise((done) => child.once('close', (code) => done(code)));
    const rpc = (request) => new Promise((done, fail) => {
      const id = ++serial;
      pending.set(id, { done, fail });
      child.stdin.write(`${JSON.stringify({ id, ...request })}\n`, (error) => {
        if (error) { pending.delete(id); fail(error); }
      });
    });
    child.stderr.on('data', (chunk) => { err += chunk; });
    child.stdin.on('error', () => {}); // close rejects every pending request below
    child.on('error', (error) => { if (!settled) { settled = true; reject(error); } });
    child.stdout.on('data', (chunk) => {
      out += chunk;
      while (out.includes('\n')) {
        const end = out.indexOf('\n'), line = out.slice(0, end);
        out = out.slice(end + 1);
        if (!settled) {
          settled = true;
          if (!line.startsWith('LOCKED ')) {
            child.stdin.end(); reject(new Error(`unexpected lease holder output: ${line}`)); return;
          }
          const previous = process.env[OWNER_ENV];
          process.env[OWNER_ENV] = line.slice(7);
          resolveLease({ rpc, release: async () => {
            if (previous === undefined) delete process.env[OWNER_ENV]; else process.env[OWNER_ENV] = previous;
            child.stdin.end();
            const code = await exited;
            if (code !== 0) throw new Error(`browser-tree teardown failed: ${err.trim()}`);
          } });
        } else {
          const response = JSON.parse(line), request = pending.get(response.id);
          if (!request) continue;
          pending.delete(response.id);
          if (response.error) request.fail(Object.assign(new Error(response.error), { code: response.code }));
          else request.done(response);
        }
      }
    });
    child.once('close', (code) => {
      const error = new Error(`browser-tree supervisor exited (${code}): ${err.trim()}`);
      if (!settled) { settled = true; reject(error); }
      for (const request of pending.values()) request.fail(error);
      pending.clear();
    });
  });
}

/** Launch inside the surviving lease holder, not as a vulnerable Node child. */
export async function spawnOwnedBrowser(command, args, { profile, env } = {}) {
  if (!shared) throw new Error('spawnOwnedBrowser requires withBrowserLease');
  const hold = await shared.ready;
  return hold.rpc({ op: 'spawn', command, args, profile, env });
}

/** Await bounded descendant-first teardown before deleting the private profile. */
export async function stopOwnedBrowser(proc) {
  if (!proc) return;
  const hold = await shared.ready;
  await hold.rpc({ op: 'stop', pid: proc.pid });
}

/** Run `fn` while this process tree owns the host's browser lease. */
export async function withBrowserLease(fn) {
  if (!shared) shared = { count: 0, ready: acquire() };
  const hold = shared;
  hold.count += 1;
  try {
    await hold.ready;
    return await fn();
  } finally {
    hold.count -= 1;
    if (hold.count === 0) {
      shared = null;
      const lease = await hold.ready.catch(() => null);
      if (lease) await lease.release();
    }
  }
}

// main.mjs — the browser boot for the web client (P2g part 1).
//
// Order matters and is all this file does:
//   1. read the persisted settings (core.SettingsStore, localStorage),
//   2. fetch /locales/{en,pt}.json (i18n I4 — the P2f artifacts),
//   3. pick the locale (I1: browser language, overridden by the `locale` key),
//   4. mount the shell (shell.mjs) with a fresh protocol client.
//
// The WebSocket url is the page origin + /ws (protocol §1); a #CODE hash is the
// web-link join (shell-v0 D2). No colors, no strings, no protocol here.

import { I18n, ProtocolClient, SettingsStore, detectLocale, assetVersionFromDoc, gitShaFromDoc } from './core.mjs';
import { mountShell } from './shell.mjs';
import { PROTOCOL_MAJOR, PROTOCOL_MINOR } from './version.mjs';

/**
 * @param {{localStorage?: Storage}} [env]
 * @returns {Promise<object>} the mounted shell (handy for debugging in a console)
 */
export async function boot(env = globalThis) {
  // Gitea #64 first: the served <meta name="cm-asset-version"> stamps the build
  // id on every url this boot fetches (catalogs below, card art later), so a
  // four-hour edge cache can never mix one build's assets with another's.
  assetVersionFromDoc(env.document || null);
  // Paulo 2026-11-21: the served <meta name="cm-git-sha"> carries the commit
  // this binary was built from; the header pairs it with the protocol digits.
  const sha = gitShaFromDoc(env.document || null);

  const settings = new SettingsStore(env.localStorage || null);
  const i18n = await new I18n().load({ fetch: (url) => env.fetch(url) });
  i18n.setLocale(detectLocale(env.navigator?.language || env.navigator?.languages?.[0], settings.get('locale'),
    new URLSearchParams(typeof env.location === 'string' ? new URL(env.location).search : env.location?.search).get('lang')));

  const doc = env.document;
  doc.getElementById('protocol-version').textContent =
    `${PROTOCOL_MAJOR}.${PROTOCOL_MINOR}${sha ? ` (${sha})` : ''}`;
  const client = new ProtocolClient({
    WebSocket: env.WebSocket,
    // #75: WebKit rejects Window methods called on any other receiver — pass
    // receiver-bound wrappers, never the detached env.setTimeout ref.
    setTimeout: (fn, ms) => env.setTimeout(fn, ms),
    clearTimeout: (id) => env.clearTimeout(id),
  }, {
    // #71: a phone that drops off the network often leaves a half-open socket
    // that never fires onclose. While seated, 20 s of inbound silence sends a
    // req_scoresheet probe; 5 s without an answer declares the socket dead and
    // the normal netstrip + auto-resume path takes over.
    silenceMs: 20000,
    probeMs: 5000,
  });

  const shell = mountShell({
    doc,
    app: doc.getElementById('app'),
    conn: doc.getElementById('conn'),
    gear: doc.getElementById('gear'),
    settings,
    i18n,
    client,
    location: env.location,
  });

  // A room code in the URL is the zero-typing join path (shell-v0 D2, web note).
  return shell;
}

/** Best-effort localized failure notice; the error message remains data.
 * @param {Error|null|undefined} err
 * @param {object} [env]
 * @returns {Promise<void>}
 */
export async function renderBootFailure(err, env = globalThis) {
  const app = env.document.getElementById('app');
  if (!app) return;
  const settings = new SettingsStore(env.localStorage || null);
  const i18n = await new I18n().load({ fetch: (url) => env.fetch(url) });
  i18n.setLocale(detectLocale(env.navigator?.language || env.navigator?.languages?.[0], settings.get('locale'),
    new URLSearchParams(typeof env.location === 'string' ? new URL(env.location).search : env.location?.search).get('lang')));
  app.textContent = `${i18n.t('chrome.boot_failed')}: ${err && err.message}`;
}

if (typeof document !== 'undefined') {
  boot().catch(async (err) => {
    await renderBootFailure(err);
    throw err;
  });
}

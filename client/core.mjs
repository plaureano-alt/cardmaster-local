// core.mjs — the DOM-free heart of the web client (P2g).
//
// Three pieces, none of which touches the document:
//   1. Catalog / I18n — i18n-v0 I4: keyed catalogs fetched at runtime with the
//      fallback chain `locale → en → raw key`, plus `{param}` interpolation.
//   2. Settings — settings-v0 §8: exactly the five persistence keys
//      (locale, textscale, cb_suits, theme, motion) as one JSON object under
//      localStorage['cardmaster.settings']; unknown key/value ⇒ default.
//      2b. Persona — shell-v0 D4 (amended 2026-11-16): the confirmed persona
//      (name/color/glyph) persists under its OWN key, alongside the settings.
//   3. ProtocolClient — docs/protocol-v0.md FSM:
//      disconnected → lobby → seat → playing, with auto-resume + backoff.
//
// Everything that talks to the browser (localStorage, WebSocket, fetch) arrives
// through an injectable `env`, so this module is importable (and testable) from
// plain node: `node client/test.mjs`.

import { EXTRA_RECOGNIZED_TYPES, EXTRA_PENDING_TYPES, handleClientExtraMessage, attachClientExtraMethods } from './local-features.mjs';

/** Default locale when the platform language is undetectable (i18n I4). */
export const FALLBACK_LOCALE = 'en';

/** Locales the v0 catalog ships (i18n I4). */
export const SUPPORTED_LOCALES = ['en', 'pt'];

/** Catalogs the client fetches at runtime (served under /locales/). */
export const CATALOG_PATHS = {
  en: '/locales/en.json',
  pt: '/locales/pt.json',
};

/** localStorage key holding the settings object (settings-v0 S6/§8). */
export const SETTINGS_KEY = 'cardmaster.settings';

/**
 * localStorage key holding the confirmed persona (shell-v0 D4 amended): a
 * SEPARATE key from the settings, so a settings reset never erases the nick
 * and a nick change never touches the settings keys (§8).
 */
export const PERSONA_KEY = 'cardmaster.persona';

/** Text-scale values offered by settings-v0 S2. */
export const TEXT_SCALES = [1, 1.25, 1.5];

/** Motion values offered by settings-v0 §7. */
export const MOTIONS = ['system', 'on', 'off'];

/** Themes offered by settings-v0 S4. */
export const THEMES = ['dark', 'light'];

/**
 * Settings defaults (S6): applied live, never restart, never on the wire (I1).
 * `locale: null` means "not chosen yet" → detect from the platform (I1).
 */
export const SETTINGS_DEFAULTS = Object.freeze({
  locale: null,
  textscale: 1,
  cb_suits: false,
  theme: 'dark',
  motion: 'off',
  sound: true,
});

/**
 * @typedef {Record<string, unknown>} Settings
 * @typedef {(key: string, params?: Record<string, unknown>) => string} Translate
 */

// ---------------------------------------------------------------------------
// 1. i18n — catalog loading, fallback chain, interpolation (I4)
// ---------------------------------------------------------------------------

/**
 * A keyed catalog with the frozen fallback chain `locale → en → raw key`.
 *
 * Catalogs are plain `{key: value}` JSON objects; a miss falls back to `en`,
 * a second miss returns the key itself (never a crash, never a blank).
 */
export class I18n {
  /** @param {Record<string, Record<string, string>>} [catalogs] locale → map */
  constructor(catalogs = {}) {
    /** @type {Record<string, Record<string, string>>} */
    this.catalogs = {};
    for (const [locale, map] of Object.entries(catalogs)) this.setCatalog(locale, map);
    this.locale = FALLBACK_LOCALE;
  }

  /**
   * Install (or replace) one locale's catalog.
   * @param {string} locale
   * @param {unknown} map
   */
  setCatalog(locale, map) {
    const clean = {};
    if (map && typeof map === 'object') {
      for (const [k, v] of Object.entries(map)) {
        if (typeof v === 'string') clean[k] = v;
      }
    }
    this.catalogs[locale] = clean;
  }

  /**
   * @param {string} locale
   * @returns {boolean} true when the locale has a usable catalog
   */
  hasLocale(locale) {
    return Object.prototype.hasOwnProperty.call(this.catalogs, locale);
  }

  /**
   * Switch the active locale (I4: live, no restart). Undetectable/unsupported
   * values degrade to `en`, then to whatever catalog exists.
   * @param {string|null|undefined} locale
   * @returns {string} the locale actually selected
   */
  setLocale(locale) {
    const wanted = typeof locale === 'string' ? locale.toLowerCase() : '';
    const primary = wanted.split('-')[0];
    for (const candidate of [wanted, primary, FALLBACK_LOCALE]) {
      if (candidate && this.hasLocale(candidate)) {
        this.locale = candidate;
        return this.locale;
      }
    }
    const [anyLocale] = Object.keys(this.catalogs);
    this.locale = anyLocale || FALLBACK_LOCALE;
    return this.locale;
  }

  /**
   * Resolve one key through `locale → en → raw key`.
   * @param {string} key
   * @param {Record<string, unknown>=} params placeholders `{a}`, `{b}`, …
   * @returns {string}
   */
  t(key, params) {
    const current = this.catalogs[this.locale];
    const fallback = this.catalogs[FALLBACK_LOCALE];
    const raw = (current && current[key]) ?? (fallback && fallback[key]) ?? null;
    const template = raw === null || raw === undefined ? String(key) : String(raw);
    return interpolate(template, params);
  }

  /**
   * Build a bound translator so callers never hold the object.
   * @returns {Translate}
   */
  translator() {
    return (key, params) => this.t(key, params);
  }

  /**
   * Fetch the catalogs of every supported locale and install them.
   *
   * A locale that fails to load (offline, 404, bad JSON) is installed as an
   * empty map, so the fallback chain still resolves through `en`.
   * @param {{fetch?: (url: string) => Promise<{ok: boolean, status: number, json?: () => Promise<unknown>}>}} env
   * @param {string[]} [locales]
   * @returns {Promise<I18n>} this instance, for chaining
   */
  async load(env = {}, locales = SUPPORTED_LOCALES) {
    for (const locale of locales) {
      const map = await fetchCatalog(env, CATALOG_PATHS[locale] ?? `/locales/${locale}.json`);
      this.setCatalog(locale, map);
    }
    return this;
  }
}

/**
 * Replace `{name}` placeholders with `params.name` (numbers format as-is).
 * Unknown placeholders are left untouched so a missing param is visible, not
 * silently blank.
 * @param {string} template
 * @param {Record<string, unknown>=} params
 * @returns {string}
 */
export function interpolate(template, params) {
  let out = String(template);
  if (!params || typeof params !== 'object') return out;
  for (const [name, value] of Object.entries(params)) {
    if (value === undefined || value === null) continue;
    out = out.split(`{${name}}`).join(String(value));
  }
  return out;
}

/**
 * Fetch one catalog JSON file.
 * @param {{fetch?: (url: string) => Promise<{ok: boolean, status: number, json?: () => Promise<unknown>}>}} env
 * @param {string} url
 * @returns {Promise<Record<string, string>>} empty map when unavailable
 */
/**
 * Build id of the client the server is serving (Gitea #64). The origin answers
 * every static file with `Cache-Control: no-cache`, but Cloudflare rewrites that
 * to max-age=14400 for the types it treats as static (.css, .png, .json), while
 * .html/.mjs stay DYNAMIC — so a browser that opened the app within four hours
 * of a deploy can pair an old stylesheet with new JS (#64 is exactly that page).
 * The served HTML carries the id in a meta tag and rewrites its own asset urls;
 * everything this client fetches by itself goes through assetURL so it names the
 * build it came from too.
 */
let assetBuildId = '';

/** Sets the id ("" clears it, which is the pre-#64 plain-url behaviour). */
export function setAssetVersion(token) {
  assetBuildId = String(token == null ? '' : token).trim();
  return assetBuildId;
}

export function assetVersion() { return assetBuildId; }

/**
 * Reads `<meta name="cm-asset-version">` out of the served document; a document
 * without the tag clears the id, so a page that is not ours never leaks one.
 * @param {{querySelector?: (sel: string) => ({getAttribute?: (n: string) => string}|null)}|null} [doc]
 */
export function assetVersionFromDoc(doc) {
  const meta = doc && typeof doc.querySelector === 'function'
    ? doc.querySelector('meta[name="cm-asset-version"]') : null;
  return setAssetVersion(meta && typeof meta.getAttribute === 'function'
    ? meta.getAttribute('content') : '');
}

/**
 * The git commit the server binary was compiled from, stamped into the served
 * HTML as `<meta name="cm-git-sha">` (server/Dockerfile ARG GIT_SHA → build
 * ldflags; same injection point as the #64 asset token). The header shows it
 * next to the protocol digits so a screenshot names the build a box runs; a
 * document without the tag clears it, so a page that is not ours never leaks
 * one.
 */
let buildGitSha = '';

export function gitSha() { return buildGitSha; }

export function gitShaFromDoc(doc) {
  const meta = doc && typeof doc.querySelector === 'function'
    ? doc.querySelector('meta[name="cm-git-sha"]') : null;
  buildGitSha = String(meta && typeof meta.getAttribute === 'function'
    ? meta.getAttribute('content') : '').trim();
  return buildGitSha;
}

/**
 * `url` with `?v=<build id>` on it, the query placed before any fragment.
 * External (scheme or scheme-relative) urls and urls that already carry a query
 * are returned untouched.
 * @param {string} url
 */
export function assetURL(url) {
  const raw = String(url == null ? '' : url);
  if (!assetBuildId || raw === '' || raw.startsWith('//') || raw.includes('?')
    || /^[a-z][a-z0-9+.-]*:/i.test(raw)) return raw;
  const hash = raw.indexOf('#');
  const base = hash < 0 ? raw : raw.slice(0, hash);
  const frag = hash < 0 ? '' : raw.slice(hash);
  return `${base}?v=${assetBuildId}${frag}`;
}

export async function fetchCatalog(env, url) {
  if (typeof env.fetch !== 'function') return {};
  try {
    const res = await env.fetch(assetURL(url));
    if (!res || res.ok === false || (typeof res.status === 'number' && res.status >= 400)) return {};
    const body = typeof res.json === 'function' ? await res.json() : null;
    return body && typeof body === 'object' ? /** @type {Record<string, string>} */ (body) : {};
  } catch {
    return {};
  }
}

// ---------------------------------------------------------------------------
// 2. settings — the five persistence keys (settings-v0 §8)
// ---------------------------------------------------------------------------

/**
 * @param {unknown} v
 * @returns {string|null} a supported locale code, or null (= auto-detect)
 */
export function normalizeLocale(v) {
  if (v === null || v === undefined || v === '') return null;
  const s = String(v).trim().toLowerCase();
  return SUPPORTED_LOCALES.includes(s) ? s : SETTINGS_DEFAULTS.locale;
}

/**
 * @param {unknown} v
 * @returns {number} 1 | 1.25 | 1.5 (else default)
 */
export function normalizeTextScale(v) {
  const n = typeof v === 'number' ? v : Number(v);
  return TEXT_SCALES.includes(n) ? n : SETTINGS_DEFAULTS.textscale;
}

/**
 * @param {unknown} v
 * @returns {boolean}
 */
export function normalizeBool(v) {
  if (typeof v === 'boolean') return v;
  if (v === 'true') return true;
  if (v === 'false') return false;
  return SETTINGS_DEFAULTS.cb_suits;
}

/**
 * @param {unknown} v
 * @returns {'dark'|'light'}
 */
export function normalizeTheme(v) {
  const s = String(v).toLowerCase();
  return THEMES.includes(s) ? /** @type {'dark'|'light'} */ (s) : SETTINGS_DEFAULTS.theme;
}

/**
 * @param {unknown} v
 * @returns {'system'|'on'|'off'}
 */
export function normalizeMotion(v) {
  const s = String(v).toLowerCase();
  return MOTIONS.includes(s) ? /** @type {'system'|'on'|'off'} */ (s) : SETTINGS_DEFAULTS.motion;
}

/**
 * Decode one raw value for a persistence key; unknown values ⇒ default (§8).
 * @param {string} key
 * @param {unknown} value
 * @returns {unknown}
 */
export function decodeValue(key, value) {
  switch (key) {
    case 'locale':
      return normalizeLocale(value);
    case 'textscale':
      return normalizeTextScale(value);
    case 'cb_suits':
      return normalizeBool(value);
    case 'theme':
      return normalizeTheme(value);
    case 'motion':
      return normalizeMotion(value);
    case 'sound':
      return typeof value === 'boolean' ? value : SETTINGS_DEFAULTS.sound;
    default:
      return undefined; // unknown key ⇒ dropped, the default stands
  }
}

/**
 * Normalize a whole (possibly hostile) object into the five-key settings shape.
 * @param {unknown} raw
 * @returns {Settings} a complete settings object, defaults filled in
 */
export function decodeSettings(raw) {
  const out = { ...SETTINGS_DEFAULTS };
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return out;
  for (const [key, value] of Object.entries(/** @type {Record<string, unknown>} */ (raw))) {
    const decoded = decodeValue(key, value);
    if (decoded === undefined) continue;
    out[key] = decoded;
  }
  return out;
}

/**
 * Serialize settings to the stored JSON form (only the five keys, §8).
 * @param {Settings} settings
 * @returns {string}
 */
export function encodeSettings(settings) {
  const clean = decodeSettings(settings);
  return JSON.stringify({
    locale: clean.locale,
    textscale: clean.textscale,
    cb_suits: clean.cb_suits,
    theme: clean.theme,
    motion: clean.motion,
    sound: clean.sound,
  });
}

/**
 * Settings store: read-once persistence, live updates, change listeners (S6).
 * Never involved in the protocol (I1).
 */
export class SettingsStore {
  /**
   * @param {{getItem?: (k: string) => string|null, setItem?: (k: string, v: string) => void}} [storage]
   *        a localStorage-shaped object; absent (node/tests) ⇒ memory only
   */
  constructor(storage) {
    /** @type {Settings} */
    this.value = { ...SETTINGS_DEFAULTS };
    this.storage = storage || null;
    /** @type {Array<(s: Settings, k: string|null) => void>} */
    this.listeners = [];
    this.load();
  }

  /** Re-read the persisted object; corrupt or partial data ⇒ defaults. */
  load() {
    this.value = decodeSettings(this.readRaw());
    return this;
  }

  /** @returns {unknown} the parsed stored object, or null */
  readRaw() {
    if (!this.storage || typeof this.storage.getItem !== 'function') return null;
    try {
      const text = this.storage.getItem(SETTINGS_KEY);
      return text ? JSON.parse(text) : null;
    } catch {
      return null;
    }
  }

  /** Persist the current settings under SETTINGS_KEY. */
  save() {
    if (!this.storage || typeof this.storage.setItem !== 'function') return false;
    try {
      this.storage.setItem(SETTINGS_KEY, encodeSettings(this.value));
      return true;
    } catch {
      return false;
    }
  }

  /** @param {string} key @returns {unknown} */
  get(key) {
    return this.value[key];
  }

  /** @returns {Settings} a copy of the live settings */
  all() {
    return { ...this.value };
  }

  /**
   * Set one key (normalized), persist and notify listeners.
   * @param {string} key one of the five persistence keys
   * @param {unknown} value
   * @returns {unknown} the stored (normalized) value
   */
  set(key, value) {
    const decoded = key === 'sound' ? Boolean(value) : decodeValue(key, value);
    if (decoded === undefined) return this.value[key]; // unknown key ⇒ ignored
    this.value[key] = decoded;
    this.save();
    this.emit(key);
    return decoded;
  }

  /**
   * @param {Record<string, unknown>} patch
   * @returns {Settings}
   */
  patch(patch) {
    for (const key of Object.keys(patch || {})) this.set(key, patch[key]);
    return this.all();
  }

  /** @returns {Settings} defaults, persisted */
  reset() {
    this.value = { ...SETTINGS_DEFAULTS };
    this.save();
    this.emit(null);
    return this.all();
  }

  /** @param {(s: Settings, key: string|null) => void} fn */
  onChange(fn) {
    this.listeners.push(fn);
    return () => {
      const i = this.listeners.indexOf(fn);
      if (i >= 0) this.listeners.splice(i, 1);
    };
  }

  /** @param {string|null} key */
  emit(key) {
    const snapshot = this.all();
    for (const fn of this.listeners.slice()) fn(snapshot, key);
  }
}

/**
 * Browser language → catalog locale (i18n I1/I4); undetectable ⇒ 'en'.
 * @param {string|null|undefined} navLanguage e.g. 'pt-PT', 'en-GB'
 * @param {string|null|undefined} [override] persisted `locale` key, wins if set
 * @param {string|null|undefined} [urlLang] language requested in the URL
 * @returns {string} 'pt' | 'en'
 */
export function detectLocale(navLanguage, override, urlLang) {
  const chosen = normalizeLocale(override) || normalizeLocale(urlLang);
  if (chosen) return chosen;
  const lang = String(navLanguage || '').toLowerCase();
  return lang.startsWith('pt') ? 'pt' : FALLBACK_LOCALE;
}

/**
 * Resolve the effective motion value (settings-v0 §7): `system` follows
 * `prefers-reduced-motion`.
 * @param {string} motion
 * @param {boolean} prefersReduced
 * @returns {boolean} true ⇒ reduce motion
 */
export function reduceMotion(motion, prefersReduced = false) {
  if (motion === 'on') return true;
  if (motion === 'off') return false;
  return Boolean(prefersReduced);
}

// ---------------------------------------------------------------------------
// 2b. persona — the confirmed D4 persona, its own localStorage key
// ---------------------------------------------------------------------------

/**
 * Decode one stored persona. A persona is `{name, color, glyph}`; a missing or
 * blank name means "no persona yet" (null), and junk values degrade to 0 — the
 * client never invents a name (i18n I1, D4).
 * @param {unknown} raw
 * @returns {{name: string, color: number, glyph: number}|null}
 */
export function decodePersona(raw) {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
  const src = /** @type {Record<string, unknown>} */ (raw);
  const name = typeof src.name === 'string' ? src.name.trim() : '';
  if (!name) return null;
  return { name, color: Math.max(0, intOr(src.color, 0)), glyph: Math.max(0, intOr(src.glyph, 0)) };
}

/**
 * Serialize a persona for storage; an unusable persona stores nothing ('').
 * @param {unknown} persona
 * @returns {string}
 */
export function encodePersona(persona) {
  const clean = decodePersona(persona);
  return clean ? JSON.stringify(clean) : '';
}

/**
 * Persona store (D4 amended): read-once persistence of the confirmed persona
 * under PERSONA_KEY, so a returning user re-meets their own name and that name
 * rides `create`/`join` as `nick` (§3 v0.2). Never involved in the protocol.
 */
export class PersonaStore {
  /** @param {{getItem?: (k: string) => string|null, setItem?: (k: string, v: string) => void,
   *            removeItem?: (k: string) => void}} [storage] localStorage-shaped; absent ⇒ memory only */
  constructor(storage) {
    this.storage = storage || null;
    /** @type {{name: string, color: number, glyph: number}|null} */
    this.value = null;
    /** @type {Array<(p: object|null) => void>} */
    this.listeners = [];
    this.load();
  }

  /** Re-read the stored persona; corrupt or absent data ⇒ no persona. */
  load() {
    this.value = null;
    if (!this.storage || typeof this.storage.getItem !== 'function') return this.value;
    try {
      const text = this.storage.getItem(PERSONA_KEY);
      this.value = decodePersona(text ? JSON.parse(text) : null);
    } catch {
      this.value = null;
    }
    return this.value;
  }

  /** @returns {{name: string, color: number, glyph: number}|null} the live persona */
  get() {
    return this.value;
  }

  /**
   * Confirm (or overwrite) the persona and persist it — reroll and rename both
   * land here, so the stored persona is always the one the seat last confirmed.
   * @param {unknown} persona
   * @returns {{name: string, color: number, glyph: number}|null} what was stored
   */
  set(persona) {
    const clean = decodePersona(persona);
    this.value = clean;
    if (!this.storage || typeof this.storage.setItem !== 'function') return clean;
    try {
      if (clean) this.storage.setItem(PERSONA_KEY, encodePersona(clean));
      else if (typeof this.storage.removeItem === 'function') this.storage.removeItem(PERSONA_KEY);
    } catch {
      /* storage full / disabled: the in-memory persona still stands */
    }
    this.emit();
    return clean;
  }

  /** Forget the persona (leave-to-home keeps the nick; a sign-out clears it). */
  clear() {
    return this.set(null);
  }

  /** @param {(p: object|null) => void} fn @returns {() => void} unregister */
  onChange(fn) {
    this.listeners.push(fn);
    return () => {
      const i = this.listeners.indexOf(fn);
      if (i >= 0) this.listeners.splice(i, 1);
    };
  }

  /** @returns {void} */
  emit() {
    for (const fn of this.listeners.slice()) fn(this.value);
  }
}

/**
 * The §4 v0.2 `names` map (room/state payloads) as the client holds it: keys
 * are DECIMAL seat indices, values non-empty display names. Seats with no nick
 * simply do not appear; junk entries are dropped, never invented.
 * @param {unknown} raw `{"2":"Sardinha"}` or an array in seat order
 * @returns {Record<number, string>|null} null when the payload names nobody
 */
export function normalizeNames(raw) {
  /** @type {Record<number, string>} */
  const out = {};
  if (Array.isArray(raw)) {
    raw.forEach((value, seat) => {
      const name = typeof value === 'string' ? value.trim() : '';
      if (name) out[seat] = name;
    });
    return Object.keys(out).length ? out : null;
  }
  if (!raw || typeof raw !== 'object') return null;
  for (const [key, value] of Object.entries(/** @type {Record<string, unknown>} */ (raw))) {
    const seat = Number(key);
    const name = typeof value === 'string' ? value.trim() : '';
    if (!Number.isInteger(seat) || seat < 0 || !name) continue;
    out[seat] = name;
  }
  return Object.keys(out).length ? out : null;
}

/**
 * A copy of a `names` map without one seat's entry (#304: that seat's occupant is no longer certain).
 * Same shape as normalizeNames: null when nobody stays named. The input map is never mutated.
 * @param {Record<number, string>|null|undefined} names
 * @param {number} seat absolute seat index to forget
 * @returns {Record<number, string>|null}
 */
export function withoutSeatName(names, seat) {
  if (!names) return null;
  const { [seat]: _forgotten, ...rest } = names;
  return Object.keys(rest).length ? rest : null;
}

/**
 * The `nick` field of `create`/`join` (§3 v0.2): the persona name, trimmed.
 * An empty/absent name sends NO field at all — the payload then encodes
 * exactly the pre-v0.2 message.
 * @param {unknown} nick
 * @returns {{nick?: string}}
 */
export function nickField(nick) {
  const name = typeof nick === 'string' ? nick.trim() : '';
  return name ? { nick: name } : {};
}

// ---------------------------------------------------------------------------
// 3. protocol client FSM (docs/protocol-v0.md §1–§6)
// ---------------------------------------------------------------------------

/** FSM states: disconnected → lobby → seat → playing. */
export const STATES = Object.freeze({
  DISCONNECTED: 'disconnected',
  LOBBY: 'lobby',
  SEAT: 'seat',
  PLAYING: 'playing',
});

/** Phases whose `state.phase` marks the seat as in-game (§4). */
const PLAYING_PHASES = ['auction', 'trump_choice', 'playing', 'hand_end', 'match_end'];

/** §4: the phase a game wears once it is over (Law D). */
const PHASE_MATCH_END = 'match_end';

/** §4 / Law D: a King game is this many hands unless a frame says otherwise. */
export const HANDS_PER_GAME = 10;

/** States in which the socket is inside a room (lobby = connected, unseated). */
export const IN_ROOM_STATES = [STATES.LOBBY, STATES.SEAT, STATES.PLAYING];

/** States that hold a seat — the only ones a per-seat frame speaks to. */
const SEATED_STATES = [STATES.SEAT, STATES.PLAYING];

/**
 * Which FSM states may apply each §4 frame (v0.1 endgame). `hand_over` names a
 * seat's running totals, so it needs a seat; `rematch_prompt` and `game_over`
 * are room broadcasts and land in any in-room state — a seat that just left or
 * was rescued still hears the game end. A frame outside its states is inert:
 * handlers still see it, the model does not change.
 */
const FRAME_STATES = {
  hand_over: SEATED_STATES,
  rematch_prompt: IN_ROOM_STATES,
  game_over: IN_ROOM_STATES,
};

/**
 * §4 delta events the client keeps for its model — the stream the table folds
 * on top of the last snapshot (`hand_ended` and, since v0.1, `hand_over`,
 * `rematch_prompt` and `game_over`). A `state` snapshot replaces them.
 */
const EVENT_TYPES = [
  'hand_started',
  'auction_state',
  'bid_placed',
  'bid_passed',
  'auction_curto',
  'auction_ultimatum',
  'auction_closed',
  'trick_played',
  'trick_won',
  'board_revealed',
  'hand_history_append',
  'scoresheet',
  'hand_ended',
  'hand_over',
  'rematch_prompt',
  'game_over',
];

/** Message types that move the FSM or the model on their own (§4). */
const STATEFUL_TYPES = [
  ...EXTRA_RECOGNIZED_TYPES,
  'room',
  'seat_assigned',
  'seat_state',
  'seat_rescued',
  'state',
  'hand_started',
  'hand_over',
  'rematch_prompt',
  'game_over',
  'error',
];

/**
 * @param {unknown} v
 * @param {number} dflt
 * @returns {number} v as an integer, or `dflt`
 */
function intOr(v, dflt) {
  const n = typeof v === 'number' ? v : Number(v);
  return Number.isFinite(n) ? Math.trunc(n) : dflt;
}

/**
 * @param {string} type §4 frame type
 * @returns {boolean} true when this frame is a delta the model folds on top of
 *   the last snapshot (rather than a snapshot-only frame)
 */
export function isDeltaEvent(type) {
  return EVENT_TYPES.includes(String(type));
}

/**
 * @param {string} state FSM state
 * @param {string} type  §4 frame type
 * @returns {boolean} true when this state may apply this frame
 */
export function acceptsFrame(state, type) {
  const allowed = FRAME_STATES[type];
  return allowed ? allowed.includes(state) : true;
}

/**
 * Flatten a §4 totals payload into a per-seat array of numbers. The wire uses
 * three shapes: an array in seat order (`hand_over.scores`, `game_over.scores`),
 * a seat-keyed object (`hand_ended.totals`) or an array of one-element arrays.
 * Anything else is an empty board.
 * @param {unknown} raw
 * @returns {number[]} score per seat index (gaps filled with 0)
 */
export function normalizeTotals(raw) {
  if (Array.isArray(raw)) {
    return raw.map((v) => (Array.isArray(v) ? intOr(v[0], 0) : intOr(v, 0)));
  }
  if (raw && typeof raw === 'object') {
    /** @type {Record<number, number>} */
    const bySeat = {};
    let top = -1;
    for (const [seat, v] of Object.entries(/** @type {Record<string, unknown>} */ (raw))) {
      const i = Number(seat);
      if (!Number.isInteger(i) || i < 0) continue;
      bySeat[i] = intOr(v, 0);
      top = Math.max(top, i);
    }
    return Array.from({ length: top + 1 }, (_, i) => (i in bySeat ? bySeat[i] : 0));
  }
  return [];
}

/**
 * The `hand_over` frame (§4 v0.1, Law D) as the model stores it: which hand
 * closed, how many the game plays, the running totals in seat order and the
 * seat that deals the NEXT hand (`-1` after the last one). The wire names the
 * totals `scores`; `totals` and `hands_per_game` are accepted as aliases, and
 * `hands_per_game` defaults to the law's ten.
 * @param {Record<string, unknown>} [msg]
 * @returns {{hand_no:number, hands_per_game:number, totals:number[], scores:number[], next_dono:number}}
 */
export function handOverView(msg = {}) {
  const totals = normalizeTotals(msg.totals ?? msg.scores);
  return {
    hand_no: intOr(msg.hand_no, 0),
    hands_per_game: intOr(msg.hands_per_game, HANDS_PER_GAME),
    totals,
    scores: totals.slice(),
    next_dono: intOr(msg.next_dono, -1),
  };
}

/**
 * The `game_over` frame (§4 v0.1) as the model stores it: the final table, the
 * seats the law congratulates (every STRICTLY positive score — possibly none)
 * and the always-present thanks flag. `winners` is derived when the frame does
 * not carry one; `reason` defaults to a completed game.
 * @param {Record<string, unknown>} [msg]
 * @returns {{reason:string, totals:number[], scores:number[], winners:number[], congrats:boolean, thanks:boolean}}
 */
export function gameOverView(msg = {}) {
  const totals = normalizeTotals(msg.totals ?? msg.scores);
  const winners = Array.isArray(msg.winners)
    ? msg.winners.map(seatOr).filter((s) => s >= 0)
    : totals.map((v, seat) => (v > 0 ? seat : -1)).filter((s) => s >= 0);
  return {
    reason: typeof msg.reason === 'string' && msg.reason ? msg.reason : 'completed',
    totals,
    scores: totals.slice(),
    winners,
    congrats: msg.congrats === undefined ? winners.length > 0 : Boolean(msg.congrats),
    thanks: msg.thanks === undefined ? true : Boolean(msg.thanks),
  };
}

/**
 * @param {unknown} v
 * @returns {number} v as a seat index, or -1 when it is not one (null, '',
 * junk strings and negatives all read as "no seat")
 */
function seatOr(v) {
  if (typeof v === 'number') return Number.isFinite(v) ? Math.trunc(v) : -1;
  if (typeof v === 'string' && v.trim() !== '') {
    const n = Number(v);
    if (Number.isFinite(n)) return Math.trunc(n);
  }
  return -1;
}

/**
 * The `rematch_prompt` frame (§4 v0.1): the human seats being polled, in seat
 * order (bots are answered server-side and never appear).
 * @param {Record<string, unknown>} [msg]
 * @returns {{seats:number[]}}
 */
export function rematchPromptView(msg = {}) {
  const seats = Array.isArray(msg.seats)
    ? msg.seats.map(seatOr).filter((s) => s >= 0)
    : [];
  return { seats };
}

/**
 * @typedef {object} WireMessage
 * @property {number} v
 * @property {string} t
 * @property {Record<string, unknown>} [rest]
 */

/**
 * Protocol v0 client: one socket, one seat, full-snapshot resync (no seq/ack).
 *
 * Lifecycle: `connect()` → lobby → `create|join|resume` → `seat_assigned`
 * → seat → `state.phase` in-game → playing. A dropped socket reconnects with
 * `resume` (§1) using exponential backoff; `leave` returns to lobby.
 */
export class ProtocolClient {
  /**
   * @param {{WebSocket?: unknown, setTimeout?: Function, clearTimeout?: Function,
   *          now?: () => number}} [env] injectable for tests
   * @param {{backoff?: number[], maxAttempts?: number}} [opts]
   */
  constructor(env = {}, opts = {}) {
    this.env = env;
    // #75 (2026-11-21): WebKit brand-checks Window methods — a DETACHED
    // window.setTimeout throws "Can only call Window.setTimeout on instances
    // of Window" unless the receiver is Window. The browser wiring used to
    // hand us exactly such a detached fn and we called it as `this.x(...)`,
    // so every seated inbound frame threw a TypeError on iPad/Safari and the
    // #71 watchdog, probe deadline and backoff auto-resume silently never
    // armed. Rule: never call injected timers with the client as receiver;
    // and if an injected fn throws when called receiver-free (a poisoned
    // browser ref), heal the pair over to this module's own globals, whose
    // receivers resolve correctly in every engine.
    let st = typeof env.setTimeout === 'function' ? env.setTimeout : null;
    let ct = typeof env.clearTimeout === 'function' ? env.clearTimeout : null;
    const heal = () => { st = null; ct = null; }; // pair heals together: ids must match
    this.setTimeout = (fn, ms) => {
      if (!st) return setTimeout(fn, ms);
      try {
        return st(fn, ms);
      } catch {
        heal();
        return setTimeout(fn, ms);
      }
    };
    this.clearTimeout = (id) => {
      if (!ct) return clearTimeout(id);
      try {
        return ct(id);
      } catch {
        heal();
        return clearTimeout(id);
      }
    };
    this.now = typeof env.now === 'function' ? env.now : () => Date.now();

    /** @type {Array<number>} delays (ms) between auto-resume attempts */
    this.backoff = opts.backoff || [1000, 2000, 4000, 8000, 15000];
    /** @type {number} give up after this many auto-resume attempts (0 = forever) */
    this.maxAttempts = opts.maxAttempts || 0;

    // #71 half-open-socket watchdog. A phone whose network dies mid-game often
    // never fires onclose, so the UI would keep rendering a dead room and an
    // "Online" pill forever. While seated/playing, `silenceMs` with no inbound
    // frame sends a `req_scoresheet` probe; `probeMs` of silence after that
    // declares the socket dead and falls into the normal resume path. 0 ⇒ off.
    /** @type {number} quiet inbound time (ms) that triggers a probe */
    this.silenceMs = Number(opts.silenceMs) || 0;
    /** @type {number} probe answer deadline (ms) */
    this.probeMs = Number(opts.probeMs) || 5000;
    /** @type {unknown} silence watch timer */
    this.silenceTimer = null;
    /** @type {unknown} outstanding probe deadline timer */
    this.probeTimer = null;
    /** @type {boolean} the joined room was destroyed while we were seated */
    this.roomGone = false;

    this.state = STATES.DISCONNECTED;
    /** @type {string|null} ws://… URL of the endpoint (page origin + /ws) */
    this.url = null;
    /** @type {unknown} the live socket, once connected */
    this.sock = null;
    /** @type {boolean} socket open and usable */
    this.open = false;
    /** @type {boolean} a deliberate close (leave/shutdown) suppresses auto-resume */
    this.closing = false;

    /**
     * @type {{code: string|null, game: string|null,
     *          seats: Array<{i:number, conn:string}>,
     *          names: Record<number, string>|null}}
     */
    this.room = { code: null, game: null, seats: [], names: null };
    /** @type {number|null} our seat index */
    this.seat = null;
    /** @type {string|null} the seat credential (§2) */
    this.token = null;
    /** @type {Record<string, unknown>|null} last `state` authority snapshot */
    this.lastState = null;
    /** @type {Record<string, unknown>|null} last `error` message */
    this.lastError = null;
    /** @type {{seat: unknown, reason: unknown}|null} last `seat_rescued` event */
    this.lastRescued = null;

    /** @type {ReturnType<typeof handOverView>|null} last `hand_over` (v0.1 Law D) */
    this.handOver = null;
    /** @type {ReturnType<typeof rematchPromptView>|null} last `rematch_prompt` */
    this.rematchPrompt = null;
    /** @type {ReturnType<typeof gameOverView>|null} last `game_over` outcome */
    this.gameOver = null;
    /** @type {Array<Record<string, unknown>>} §4 deltas since the last snapshot */
    this.events = [];
    attachClientExtraMethods(this);

    /** @type {Record<string, Set<Function>>} */
    this.handlers = {};
    /** @type {Set<Function>} */
    this.stateListeners = new Set();

    /** @type {Record<string, unknown>|null} request held until the socket opens */
    this.pending = null;
    /** @type {unknown} reconnect timer */
    this.timer = null;
    /** @type {number} auto-resume attempts made since the last good seat */
    this.attempts = 0;
  }

  // -- handlers ---------------------------------------------------------------

  /**
   * Register a handler for one message type ('*' = all, 'state:change' = FSM).
   * @param {string} type
   * @param {(msg: any, client: ProtocolClient) => void} fn
   * @returns {() => void} unregister
   */
  on(type, fn) {
    if (!this.handlers[type]) this.handlers[type] = new Set();
    this.handlers[type].add(fn);
    return () => this.off(type, fn);
  }

  /** @param {string} type @param {Function} fn */
  off(type, fn) {
    const set = this.handlers[type];
    if (set) set.delete(fn);
  }

  /**
   * @param {string} type
   * @param {unknown} msg
   */
  emit(type, msg) {
    const set = this.handlers[type];
    if (!set) return;
    for (const fn of Array.from(set)) fn(msg, this);
  }

  /** @param {(state: string, client: ProtocolClient) => void} fn */
  onState(fn) {
    this.stateListeners.add(fn);
    return () => this.stateListeners.delete(fn);
  }

  /** @param {string} next */
  setState(next) {
    if (this.state === next) return;
    this.state = next;
    for (const fn of Array.from(this.stateListeners)) fn(next, this);
    this.emit('state:change', { state: next });
  }

  // -- transport --------------------------------------------------------------

  /**
   * Open the socket. `onmessage` dispatches into the FSM and the handlers.
   * @param {string} wsUrl e.g. origin + '/ws' (ws:// or wss://)
   * @param {{resume?: boolean}} [opts] resume=false ⇒ fresh join path (no auto-resume)
   * @returns {ProtocolClient} this
   */
  connect(wsUrl, opts = {}) {
    if (typeof wsUrl !== 'string' || !wsUrl) throw new Error('connect: wsUrl required');
    const WS = this.env.WebSocket;
    if (!WS) throw new Error('connect: no WebSocket in env');
    this.url = wsUrl;
    this.closing = false;
    if (opts.resume === false) this.token = null;
    this.openSocket();
    return this;
  }

  /** @returns {ProtocolClient} this */
  openSocket() {
    if (!this.url) throw new Error('openSocket: not connected yet');
    const WS = /** @type {new (url: string) => any} */ (this.env.WebSocket);
    const sock = new WS(this.url);
    this.sock = sock;
    this.open = false;
    // A superseded socket must not tear down a newer resume connection.
    sock.onopen = () => { if (this.sock === sock) this.handleOpen(); };
    sock.onmessage = (ev) => { if (this.sock === sock) this.dispatchMessage(ev && ev.data); };
    sock.onerror = () => { if (this.sock === sock) this.failSocket(); };
    sock.onclose = () => { if (this.sock === sock) this.handleClosed(); };
    return this;
  }

  /** Send a queued request once the socket is writable (§1: no retransmit). */
  handleOpen() {
    this.open = true;
    this.emit('open', {});
    if (this.state === STATES.DISCONNECTED) this.setState(STATES.LOBBY);
    if (this.pending) {
      const msg = this.pending;
      this.pending = null;
      this.send(msg);
    }
    this.armWatchdog();
  }

  /** Socket went down: keep the seat, schedule an auto-resume (§1/§2). */
  handleClosed() {
    this.open = false;
    this.sock = null;
    this.clearWatchdog();
    if (this.closing) {
      this.closing = false;
      this.pending = null;
      this.emit('close', {});
      this.setState(STATES.DISCONNECTED);
      return;
    }
    // #71: arm the resume BEFORE announcing the close, so surfaces reading
    // `timer` inside the close event see the honest reconnecting state.
    if (this.token) this.scheduleResume();
    else this.setState(STATES.DISCONNECTED);
    this.emit('close', {});
  }

  /** Mark an unusable transport down immediately, then use normal recovery. */
  failSocket() {
    const sock = this.sock;
    this.open = false;
    this.clearWatchdog();
    this.emit('socket_error', {});
    this.handleClosed();
    if (sock && typeof sock.close === 'function') sock.close();
  }

  // -- #71 half-open-socket watchdog -------------------------------------------

  /** Cancel the silence watch and the outstanding probe deadline. */
  clearWatchdog() {
    if (this.silenceTimer !== null) {
      this.clearTimeout(this.silenceTimer);
      this.silenceTimer = null;
    }
    if (this.probeTimer !== null) {
      this.clearTimeout(this.probeTimer);
      this.probeTimer = null;
    }
  }

  /**
   * Re-arm the silence watch. Only a seated/playing socket is watched: a lobby
   * socket legitimately hears nothing until the user acts.
   */
  armWatchdog() {
    if (this.silenceTimer !== null) {
      this.clearTimeout(this.silenceTimer);
      this.silenceTimer = null;
    }
    if (!this.silenceMs || !this.open) return;
    if (this.state !== STATES.SEAT && this.state !== STATES.PLAYING) return;
    this.silenceTimer = this.setTimeout(() => {
      this.silenceTimer = null;
      this.onSilence();
    }, this.silenceMs);
  }

  /**
   * The quiet got long: ask the room a question it must answer. An answer
   * re-arms through dispatchMessage; a second consecutive silence (or an
   * unanswered probe) means the socket is half-open — fail it so the normal
   * netstrip + backoff resume path takes over.
   */
  onSilence() {
    if (!this.open || this.closing) return;
    if (this.probeTimer !== null) {
      this.failSocket(); // the previous probe never got an answer
      return;
    }
    if (!this.send({ t: 'req_scoresheet' })) return;
    this.probeTimer = this.setTimeout(() => {
      this.probeTimer = null;
      if (this.open) this.failSocket(); // probed into the void: dead socket
    }, this.probeMs);
  }

  /**
   * Send once. Only room handshakes may wait for an opening socket; gameplay
   * must never be silently queued or replayed after a reconnect.
   * @param {Record<string, unknown>} msg
   * @returns {boolean} true when the frame was handed to the socket
   */
  send(msg) {
    const env = { v: 0, ...msg };
    const sock = this.sock;
    if (this.open && sock && typeof sock.readyState === 'number' && sock.readyState !== 1) {
      this.failSocket();
    }
    if (!this.open || !this.sock || typeof this.sock.send !== 'function') {
      if (this.sock && (this.sock.readyState === undefined || this.sock.readyState === 0)
          && ['create', 'room_create', 'join', 'resume', ...EXTRA_PENDING_TYPES].includes(String(env.t))) this.pending = env;
      else this.emit('send_failed', { t: env.t });
      return false;
    }
    try {
      this.sock.send(JSON.stringify(env));
      return true;
    } catch {
      this.failSocket();
      this.emit('send_failed', { t: env.t });
      return false;
    }
  }

  /**
   * Decode one incoming frame and run it through the FSM + handlers.
   * @param {unknown} data raw frame payload
   * @returns {Record<string, unknown>|null} the decoded message
   */
  dispatchMessage(data) {
    let msg;
    try {
      msg = typeof data === 'string' ? JSON.parse(data) : data;
    } catch {
      this.emit('parse_error', { data });
      return null;
    }
    if (!msg || typeof msg !== 'object' || typeof msg.t !== 'string') {
      this.emit('bad_envelope', { msg });
      return null;
    }
    // Any decodable inbound frame is proof the transport still answers: it
    // disarms the probe deadline and re-starts the silence watch (#71).
    if (this.probeTimer !== null) {
      this.clearTimeout(this.probeTimer);
      this.probeTimer = null;
    }
    this.applyMessage(/** @type {Record<string, unknown>} */ (msg));
    this.armWatchdog();
    return /** @type {Record<string, unknown>} */ (msg);
  }

  /**
   * #304: `seat_state connected` is a bare connection fact (seat index + state, NO nickname), yet the felt
   * rebuilds on it while the cached roster can still say `bot` for that seat, and the table names a `bot`
   * row by its tier ("Marvin") before it ever reads the names map. Reconcile the ONE matching absolute-seat
   * row to `human` here, before any listener runs; the next `room`/`state` frame stays authoritative.
   * - `disconnected` -> `human`: the grace window held the seat for its own token (same occupant): only `conn` changes.
   * - `bot` -> `human`: the occupant is uncertain (the rescued human back, or someone who took the seat from the
   *   bot), so the row keeps nothing the bot owned and the seat's cached name is withheld: the shared resolver
   *   falls back to neutral (`seat.me` for me, `#n` otherwise) until a frame's names map names them.
   * Unknown seat, malformed input or any other conn changes nothing; no row is minted; frames are never mutated.
   * @param {unknown} seat absolute seat index carried by the frame
   */
  reconcileConnectedSeat(seat) {
    const rows = Array.isArray(this.room.seats) ? this.room.seats : [];
    const at = Number.isInteger(seat) ? rows.findIndex((row) => row && Number(row.i) === seat) : -1;
    const row = rows[at];
    if (!row || (row.conn !== 'bot' && row.conn !== 'disconnected')) return;
    const handoff = row.conn === 'bot';
    const seats = rows.map((r, k) => (k !== at ? r : { ...(handoff ? { i: row.i } : row), conn: 'human' }));
    this.room = { ...this.room, seats, ...(handoff ? { names: withoutSeatName(this.room.names, seat) } : {}) };
    if (handoff && this.lastState) {
      this.lastState = { ...this.lastState, names: withoutSeatName(this.lastState.names, seat) };
    }
  }

  /**
   * FSM transition for one message, then broadcast it (`<type>` and `*`).
   * @param {Record<string, unknown>} msg
   * @returns {string} the state after the message
   */
  applyMessage(msg) {
    const type = msg.t;
    // A frame outside its states is inert: handlers still see it, the model
    // does not change and no delta is pushed.
    const allowed = acceptsFrame(this.state, type);
    handleClientExtraMessage(this, msg);
    switch (type) {
      case 'room': {
        const seats = Array.isArray(msg.seats) ? msg.seats : [];
        const names = normalizeNames(msg.names);
        // #266: roster and snapshot publications replace the SAME name map.
        // In particular a roster rename must not lose to an older snapshot.
        if (this.lastState) this.lastState = { ...this.lastState, names };
        this.roomGone = false; // a live roster frame means a room context again
        this.room = {
          code: typeof msg.code === 'string' ? msg.code : this.room.code,
          game: typeof msg.game === 'string' ? msg.game : this.room.game,
          // Optional metadata replaces, never inherits a previous room's maturity.
          stage: typeof msg.stage === 'string' ? msg.stage : null,
          seats: /** @type {Array<{i:number, conn:string}>} */ (seats),
          // §4 v0.2: the roster carries the per-seat name map; a roster that
          // names nobody resets it (a released seat starts nameless, §3).
          names,
          name: typeof msg.name === 'string' ? msg.name : '',
          private: msg.private === true,
          host: Number.isInteger(msg.host) ? msg.host : null,
        };
        if (this.state === STATES.DISCONNECTED || this.state === STATES.LOBBY) {
          this.setState(STATES.LOBBY);
        }
        break;
      }
      case 'seat_assigned': {
        // The server answers join *and* resume with our seat + token (§3/§4):
        // that is the confirmation that ends an auto-resume attempt.
        if (typeof msg.seat === 'number') this.seat = msg.seat;
        if (typeof msg.token === 'string') this.token = msg.token;
        this.attempts = 0;
        this.setState(STATES.SEAT);
        break;
      }
      case 'seat_state': {
        if (msg.seat === this.seat && msg.state === 'gone') this.setState(STATES.LOBBY);
        // #304: fold the bare connection fact into the cached roster BEFORE any listener rebuilds the felt.
        if (msg.state === 'connected') this.reconcileConnectedSeat(msg.seat);
        break;
      }
      case 'seat_rescued': {
        this.lastRescued = { seat: msg.seat, reason: msg.reason };
        // §2 v0.4: timeout rescue is temporary; resume displaces the bot.
        if (msg.seat === this.seat) {
          if (msg.reason === 'timeout') {
            if (!this.open) this.scheduleResume();
          } else {
            this.seat = null;
            this.token = null;
            this.attempts = 0;
            this.setState(STATES.LOBBY);
          }
        }
        break;
      }
      case 'state': {
        // #266: every name surface reads this authoritative wire map. Keep
        // the pre-snapshot roster fallback pointing at that very same map,
        // rather than merging stale names independently in each renderer.
        const snapshotNames = normalizeNames(msg.names);
        const names = this.room.names || snapshotNames
          ? { ...this.room.names, ...snapshotNames } : null;
        this.room = { ...this.room, names };
        this.lastState = /** @type {Record<string, unknown>} */ ({
          ...msg, ...(names || msg.names !== undefined ? { names } : {}),
        });
        this.events.length = 0; // a snapshot replaces the delta stream
        const phase = typeof msg.phase === 'string' ? msg.phase : '';
        if (PLAYING_PHASES.includes(phase)) {
          this.setState(STATES.PLAYING);
        } else if (phase === 'lobby' && this.seat !== null) {
          this.setState(STATES.SEAT);
        }
        break;
      }
      case 'hand_started': {
        // A dealt hand means the game runs again (a rematch restarted it):
        // the game-end frames are history from here on.
        this.rematchPrompt = null;
        this.gameOver = null;
        this.setState(STATES.PLAYING);
        break;
      }
      case 'hand_over': {
        // v0.1 Law D: one hand of the game closed. It rides next to
        // `hand_ended` (§4), so it lands in the model AND in the pushed event
        // stream, exactly like hand_ended does.
        if (allowed) this.handOver = handOverView(msg);
        break;
      }
      case 'rematch_prompt': {
        if (allowed) this.rematchPrompt = rematchPromptView(msg);
        break;
      }
      case 'game_over': {
        // §4: the session's phase becomes match_end with the tenth hand.
        if (allowed) this.gameOver = gameOverView(msg);
        break;
      }
      case 'error': {
        this.lastError = /** @type {Record<string, unknown>} */ (msg);
        if (msg.code === 'seat_taken') {
          this.token = null;
          this.attempts = 0;
        }
        // #71: `no_room` while we still hold the seat token means the room we
        // resume into was destroyed (keepAlive teardown). Retrying the dead
        // token is a storm that can never succeed: drop the credential, stop
        // auto-resume and say so — the surfaces show an honest goodbye.
        if (msg.code === 'no_room' && !this.closing && this.token
            && (this.state === STATES.SEAT || this.state === STATES.PLAYING)) {
          const code = this.room.code;
          this.roomGone = true;
          this.token = null;
          this.seat = null;
          this.lastState = null;
          this.lastRescued = null;
          this.events.length = 0;
          this.pending = null;
          this.room.seats = [];
          this.room.names = null;
          this.clearEndgame();
          this.attempts = 0;
          if (this.timer !== null) {
            this.clearTimeout(this.timer);
            this.timer = null;
          }
          this.clearWatchdog();
          this.setState(STATES.DISCONNECTED);
          this.emit('room_gone', { code });
        }
        break;
      }
      default:
        break;
    }
    if (allowed && isDeltaEvent(type)) this.pushEvent(msg);
    this.emit(type, msg);
    this.emit('*', msg);
    return this.state;
  }

  // -- requests (§3) ----------------------------------------------------------

  /**
   * Require an open socket and a bound seat, else raise a client-side refusal.
   * @param {string[]} from states allowed to send
   * @param {string} what
   */
  require(from, what) {
    if (!this.url) throw new Error(`${what}: call connect() first`);
    if (!from.includes(this.state)) {
      throw new Error(`${what}: not allowed in state ${this.state}`);
    }
  }

  /**
   * @param {Record<string, unknown>} msg
   * @param {string[]} from allowed states
   * @param {string} what label for errors
   * @returns {Record<string, unknown>} the sent envelope
   */
  request(msg, from, what) {
    this.require(from, what);
    const env = { v: 0, ...msg };
    if (!this.send(env) && !(['create', 'room_create', 'join', 'resume', ...EXTRA_PENDING_TYPES].includes(what) && this.pending)) {
      throw new Error(`${what}: transport is not open`);
    }
    return env;
  }

  /**
   * `create {game, nick?}` (§3, v0.2) — mints the room, creator takes seat 0
   * and `nick` is that seat's display name. No nick ⇒ no field (the pre-v0.2
   * payload).
   * @param {string} [game]
   * @param {string} [nick] the confirmed persona name (shell-v0 D4)
   */
  roomCreate(game = 'king', nick = null, options = {}) {
    this.pending = null;
    return this.request(
      { ...options, t: 'room_create', game, ...nickField(nick) },
      [STATES.DISCONNECTED, STATES.LOBBY],
      'room_create',
    );
  }

  /** Change the current waiting-room occupation's display identity. */
  setNick(nick) { return this.send({ t: 'set_nick', nick }); }

  create(game = 'king', nick = null) {
    this.pending = null;
    return this.request(
      { t: 'create', game, ...nickField(nick) },
      [STATES.DISCONNECTED, STATES.LOBBY],
      'create',
    );
  }

  /**
   * `join {code, nick?}` (§3, v0.2) — takes a free seat and names it.
   * Rejected before `connect()`.
   * @param {string} code WORD-DD
   * @param {string} [nick] the confirmed persona name (shell-v0 D4)
   */
  join(code, nick = null, options = {}) {
    if (!this.url) throw new Error('join: call connect() first');
    if (this.state === STATES.SEAT || this.state === STATES.PLAYING) {
      throw new Error(`join: already in room as seat ${this.seat}`);
    }
    if (typeof code !== 'string' || !code) throw new Error('join: room code required');
    this.pending = null;
    return this.request(
      { ...options, t: 'join', code, ...nickField(nick) },
      [STATES.DISCONNECTED, STATES.LOBBY],
      'join',
    );
  }

  /**
   * `resume {code, token}` (§3) — the recovery path after a drop. It carries
   * NO nick: the name belongs to the seat/token server-side (§3 v0.2), and the
   * snapshot re-pushes the `names` map.
   * @param {string} [code]
   * @param {string} [token]
   */
  resume(code = this.room.code, token = this.token) {
    if (!this.url) throw new Error('resume: call connect() first');
    if (!code || !token) throw new Error('resume: code and token are required');
    this.pending = null;
    return this.request({ t: 'resume', code, token }, [STATES.LOBBY, STATES.SEAT, STATES.PLAYING], 'resume');
  }

  /**
   * `action {move}` (§3/§6). Rejected before a seat is assigned.
   * @param {Record<string, unknown>} move e.g. `{play:'KC'}` or `{bid:'3+'}`
   */
  action(move) {
    if (!this.url) throw new Error('action: call connect() first');
    if (this.state === STATES.DISCONNECTED) throw new Error('action: not connected');
    if (this.seat === null) throw new Error('action: no seat yet (join/create first)');
    if (!move || typeof move !== 'object') throw new Error('action: move must be an object');
    return this.request({ t: 'action', move }, [STATES.SEAT, STATES.PLAYING], 'action');
  }

  /** `req_scoresheet {}` (§3) — ask the server to push the sheet now (K1). */
  reqScoresheet() {
    return this.request({ t: 'req_scoresheet' }, [STATES.SEAT, STATES.PLAYING], 'req_scoresheet');
  }

  /**
   * `rematch_answer {accept}` (§3, v0.1 Law D) — answer `rematch_prompt`.
   * Legal only while seated or playing: an unseated socket has no vote, and a
   * `false` answer routes that seat to the game main menu (the server closes
   * the game).
   * @param {boolean} accept
   */
  rematchAnswer(accept) {
    if (typeof accept !== 'boolean') throw new Error('rematch_answer: accept must be a boolean');
    return this.request({ t: 'rematch_answer', accept }, SEATED_STATES, 'rematch_answer');
  }

  /** `leave {}` (§3) — release the seat, stop auto-resume, back to lobby. */
  leave() {
    const env = this.request({ t: 'leave' }, [STATES.SEAT, STATES.PLAYING], 'leave');
    this.seat = null;
    this.token = null;
    this.pending = null;
    this.attempts = 0;
    this.lastState = null;
    this.roomGone = false;
    this.room = { ...this.room, names: null }; // §3: a released seat loses its nick
    this.clearEndgame();
    this.setState(STATES.LOBBY);
    return env;
  }

  // -- model ------------------------------------------------------------------

  /**
   * Keep one §4 delta event for the model (the stream the table folds on top
   * of the snapshot). Snapshot-only frames are not deltas.
   * @param {Record<string, unknown>} msg
   * @returns {void}
   */
  pushEvent(msg) {
    if (!EVENT_TYPES.includes(String(msg.t))) return;
    this.events.push(msg);
  }

  /**
   * The client-side game model: the last authority snapshot plus the v0.1
   * endgame frames a snapshot never carries (`hand_over`, `rematch_prompt`,
   * `game_over`) and the deltas pushed since that snapshot. `game_over` forces
   * `phase: 'match_end'` (§4: the session's phase becomes match_end with the
   * tenth hand), so the endgame UI reads one object.
   * @returns {Record<string, unknown>}
   */
  model() {
    const snapshot = this.lastState || {};
    return {
      ...snapshot,
      you: snapshot.you ?? this.seat,
      phase: this.gameOver ? PHASE_MATCH_END : String(snapshot.phase || 'lobby'),
      hand_over: this.handOver,
      rematch_prompt: this.rematchPrompt,
      game_over: this.gameOver,
      events: this.events.slice(),
    };
  }

  /** @returns {string} the phase the model wears right now */
  phase() {
    return String(this.model().phase);
  }

  /** Drop the endgame frames and the delta stream (leave / new room). */
  clearEndgame() {
    this.handOver = null;
    this.rematchPrompt = null;
    this.gameOver = null;
    this.events.length = 0;
  }

  // -- reconnect --------------------------------------------------------------

  /** Exponential-backoff auto-resume (§1: a client that drops reconnects with resume). */
  scheduleResume() {
    if (this.timer !== null) return;
    if (this.maxAttempts && this.attempts >= this.maxAttempts) {
      this.setState(STATES.DISCONNECTED);
      this.emit('resume_gave_up', { attempts: this.attempts });
      return;
    }
    const delay = this.backoffMs(this.attempts);
    this.attempts += 1;
    this.timer = this.setTimeout(() => {
      this.timer = null;
      this.reconnect();
    }, delay);
  }

  /**
   * @param {number} attempt zero-based attempt index
   * @returns {number} delay in ms
   */
  backoffMs(attempt) {
    const i = Math.min(attempt, this.backoff.length - 1);
    return this.backoff[Math.max(0, i)];
  }

  /** Re-open the socket; `handleOpen` flushes the queued resume. */
  reconnect() {
    if (!this.url || !this.token) return;
    this.pending = { t: 'resume', code: this.room.code, token: this.token };
    this.openSocket();
  }

  /** Close the socket deliberately (no auto-resume). */
  close() {
    if (this.timer !== null) {
      this.clearTimeout(this.timer);
      this.timer = null;
    }
    this.pending = null;
    this.closing = true;
    if (this.sock && typeof this.sock.close === 'function') this.sock.close();
    this.open = false;
    this.sock = null;
    this.setState(STATES.DISCONNECTED);
  }

  /**
   * Convenience: the roster count of humans currently connected (§4 `room`).
   * @returns {number}
   */
  humanCount() {
    return this.room.seats.filter((s) => s && s.conn === 'human').length;
  }

  /** @returns {number} */
  seatCount() {
    return this.room.seats.length;
  }
}

/**
 * WS url for a page: origin + '/ws' (protocol §1), http→ws / https→wss.
 * @param {string} href e.g. 'http://192.168.1.20:8787/#KITCHEN-42'
 * @returns {string}
 */
export function wsUrlFromHref(href) {
  const u = new URL(href, 'http://localhost/');
  const scheme = u.protocol === 'https:' ? 'wss:' : 'ws:';
  return `${scheme}//${u.host}/ws`;
}

/**
 * Parse a `?join=CODE`, `#room=CODE` or legacy `#CODE` invite.
 * Accepts a bare code, query string, full URL, or empty input.
 * @param {string|null|undefined} hash
 * @returns {string|null} normalized 'WORD-DD', or null
 */
export function parseRoomCode(hash) {
  if (!hash) return null;
  let raw = String(hash).trim();
  if (!raw) return null;
  const question = raw.indexOf('?');
  const fragment = raw.indexOf('#');
  const hasQuery = question !== -1 && (fragment === -1 || question < fragment);
  const query = hasQuery ? raw.slice(question + 1).split('#')[0] : '';
  const join = new URLSearchParams(query).get('join');
  if (join !== null) raw = join;
  else if (raw.includes('#')) raw = raw.slice(raw.indexOf('#') + 1);
  else if (hasQuery) return null;
  if (/^room=/i.test(raw)) raw = new URLSearchParams(raw).get('room') || '';
  const match = raw.toUpperCase().match(/([A-Z]+[-_ ]?\d{1,3})/);
  if (!match) return null;
  return match[1].replace(/[_ ]/g, '-');
}

/** Types the FSM tracks (exported for tests/tooling). */
export const STATEFUL_MESSAGE_TYPES = STATEFUL_TYPES;

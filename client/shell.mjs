// shell.mjs — the shell-v0 screens + the settings-v0 modal, wired to core.mjs.
//
// Screens (design/shell-v0.md): S1 landing (host/join) · S2 host game hub
// (King playable, two "soon" entries) · S3 join (host address + room code +
// reserved region R) · S3b persona (D4) · S4 room waiting (code + link + seat
// ring) · S5 in-game hub stub (the table itself is table-v0, a later surface).
//
// The settings modal reuses the frozen mockup DOM in index.html (settings-v0
// §1–§3): gear in the header, 56px rows, live preview box, Esc closes and
// returns focus to the gear.
//
// D4 (amended 2026-11-16): the confirmed persona is persisted under its own
// localStorage key (core.PERSONA_KEY, alongside cardmaster.settings), S3b
// prefills from it, reroll/rename overwrite it, and its name rides `create`
// and `join` as `nick` (§3 v0.2). Rosters then show the SERVER `names` map.
//
// No colors here: every visual value is a CSS custom property (styles.css).

import { syncKingStage } from './stage-floor.mjs';
import { observePlayViewport } from './play-viewport.mjs';
import { gameAccess, canCreateGame } from './game-access.mjs';
import { createReturnStatus, canReturnToTable, returnToTableMarkup } from './return-status.mjs';
import { lobbyHelpMarkup } from './game-help.mjs';
import { botPickerMarkup, botSlotMarkup, otherSeatBots, patchRoomSetup } from './bot-picker.mjs';
import { listOverlayKeydown, listOverlayMarkup } from './list-overlay.mjs';
import { leaderboardRows } from './leaderboard.mjs';

import {
  FALLBACK_LOCALE,
  PERSONA_KEY,
  SUPPORTED_LOCALES,
  STATES,
  PersonaStore,
  detectLocale,
  parseRoomCode,
  reduceMotion,
  wsUrlFromHref,
} from './core.mjs';
import { mountTable, serverNames } from './table.mjs';
import { mountSuecaTable } from './sueca-table.mjs';
import { mountBridgeTable } from './bridge-table.mjs';
import { cardArtStyle } from './card-art.mjs';
import { cardSound } from './card-sound.mjs';
import { colorblindSheetURL, preloadCardArt } from './card-art.mjs';
import { slotForSeat } from './layout.mjs';
import { mountKingHud } from './kinghud.mjs';
import {
  HOME_MENU, LOBBY_SETUP_ROWS, errorNotice, leaveReset, needsLeaveConfirmation, validateNick,
} from './lobby-menu.mjs';
import { ROOMS_PAGE_LIMIT, botLevelKey, botNameKey, difficultyLabel, joinFailurePage, mergeRoomsPage } from './table-list.mjs';
import { botDifficulties, buildDefaultSeatPlan, tableName } from './room-setup.mjs';
import { createFeatureBridge, extraPickerBots, leaderboardRowName, seatRatingText, storageBannerMarkup } from './local-features.mjs';
import { qrSVG } from './invite-qr.mjs';
import { seatIdentitySVG } from './seat-icons.mjs';

/** Return a supported quick-play game from a URL search string. */
export function parseQuickPlay(search) {
  if (typeof search !== 'string') return null;
  const game = new URLSearchParams(search).get('play')?.toLowerCase();
  return ['sueca', 'king'].includes(game) ? game : null;
}

/** Frozen client-FSM labels; state codes and room/persona data stay untouched. */
export const CONN_LABELS = Object.freeze({
  disconnected: 'conn.offline',
  lobby: 'conn.online',
  seat: 'conn.online',
  playing: 'conn.online',
});

// #71: the pill must tell the truth about the transport, not just the FSM.
// `reconnecting` = socket down but auto-resume is trying; `lost` = the room
// itself died (room_gone) and there is nothing left to resume into.
export const CONN_LIVE_LABELS = Object.freeze({
  reconnecting: 'conn.reconnecting',
  lost: 'conn.lost',
});

/** shell-v0 S2/P3y: the game hub ships three playable tiles (King + Sueca + Bridge). */
export const GAMES = [
  // Pre-room literal mirror of server/gamestage/stages.json; Node pins equality.
  { id: 'king', name: 'KING', stage: '', seats: 4, soon: false, blurb: 'ctx.trick' },
  { id: 'sueca', name: 'Sueca', stage: 'beta', seats: 4, soon: false, blurb: 'ctx.trick' },
  { id: 'bridge', name: 'Bridge', stage: 'alpha', seats: 4, soon: false, blurb: 'ctx.trick' },
];

/** Translate a wire stage without inferring anything from a game id.
 * @param {unknown} stage optional locale-neutral code
 * @param {(key: string) => string} T catalog translator
 * @returns {string} empty for old servers or unrecognized future codes
 */
export function stageLabel(stage, T) {
  if (typeof stage !== 'string' || !/^[a-z][a-z_]*$/.test(stage)) return '';
  const key = `stage.${stage}`;
  const label = T(key);
  return label === key ? '' : label;
}

/** shell-v0 D4: PT kitchen/portrait lexicon. Persona names are never translated (I4). */
export const PERSONA_NAMES = [
  'Sardinha', 'Alfazema', 'Azulejo', 'Fado', 'Ginja', 'Bacalhau', 'Saramago', 'Azinheira',
];

/** identity-v0 §5: 8-color ring — indices only, the hexes live in styles.css. */
export const PERSONA_COLORS = 8;

/** identity-v0 §5: six deterministic two-shape glyphs (circle, half-disc, arch, diamond, leaf, tile). */
const GLYPHS = [
  '<circle cx="18" cy="18" r="9"/>',
  '<path d="M9 18a9 9 0 0 1 18 0z"/>',
  '<path d="M9 24V14a9 9 0 0 1 18 0v10z"/>',
  '<rect x="11" y="11" width="14" height="14" transform="rotate(45 18 18)"/>',
  '<path d="M18 8c6 4 6 16 0 20-6-4-6-16 0-20z"/>',
  '<rect x="10" y="10" width="16" height="16" rx="4"/>',
];

/**
 * Deterministic persona hash (identity §5: color + glyph from the name).
 * @param {string} name
 * @returns {number}
 */
export function personaHash(name) {
  let h = 0;
  for (const ch of String(name)) h = (h * 31 + ch.charCodeAt(0)) >>> 0;
  return h;
}

/**
 * @param {string} name
 * @returns {{name: string, color: number, glyph: number}}
 */
export function personaFor(name) {
  const h = personaHash(name);
  return { name, color: h % PERSONA_COLORS, glyph: h % GLYPHS.length };
}

/**
 * @param {string} [seed]
 * @returns {{name: string, color: number, glyph: number}} a random PT persona (D4)
 */
export function randomPersona(seed = '') {
  const pool = PERSONA_NAMES.filter((n) => n !== seed);
  const name = pool[Math.floor(Math.random() * pool.length)] || PERSONA_NAMES[0];
  return personaFor(name);
}

/**
 * Shared identity composition; persona colors survive on registered seats.
 * @param {{conn?: string, bot_slot?: boolean, registered?: boolean, api_bot?: boolean}} seat
 * @param {{color?: number|null, glyph?: number}} [persona]
 * @returns {string}
 */
export function seatIdentityMarkup(seat, persona = {}) {
  const kind = seat.conn === 'bot' || seat.bot_slot || seat.api_bot === true ? 'robot'
    : seat.registered === true ? 'star' : 'mask';
  if (kind !== 'star') {
    return `<span class="av seat-identity" data-identity="${kind}">${seatIdentitySVG(kind)}</span>`;
  }
  return avatarSvg(persona).replace('</span>',
    `<span class="identity-star" data-identity="star">${seatIdentitySVG('star')}</span></span>`);
}

/**
 * Avatar markup: two-shape geometric portrait, colors via var(--pN) tokens.
 * @param {{color?: number|null, glyph?: number}} seat
 * @param {boolean} [bot] dashed warn ring (identity §5)
 * @returns {string}
 */
export function avatarSvg(seat, bot = false) {
  const has = typeof seat.color === 'number';
  const bg = has ? `var(--p${seat.color + 1})` : 'var(--line)';
  const fg = has ? GLYPHS[(seat.glyph || 0) % GLYPHS.length] : '';
  return (
    `<span class="av${bot ? ' bot' : ''}"><svg viewBox="0 0 36 36" aria-hidden="true">` +
    `<rect x="2" y="2" width="32" height="32" rx="8" style="fill:${bg}"/>` +
    `<g style="fill:var(--bg)">${fg}</g></svg></span>`
  );
}

/**
 * Escape for HTML text nodes (user-typed persona names / codes reach innerHTML).
 * @param {unknown} value
 * @returns {string}
 */
export function esc(value) {
  return String(value ?? '')
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;');
}

/** Capitalise the first letter of a nonempty public display name.
 * @param {unknown} value
 * @param {string} [placeholder]
 * @returns {string}
 */
export function displayName(value, placeholder = '') {
  const name = String(value ?? '').trim();
  return name ? name.replace(/\p{L}/u, (letter) => letter.toUpperCase()) : placeholder;
}

/**
 * @typedef {object} ShellCtx
 * @property {Document} doc
 * @property {Element} app the <main> screens mount into
 * @property {Element} conn the header connection pill
 * @property {Element} gear the settings gear button
 * @property {import('./core.mjs').SettingsStore} settings
 * @property {import('./core.mjs').I18n} i18n
 * @property {(k: string, p?: Record<string, unknown>) => string} T
 * @property {import('./core.mjs').ProtocolClient} client
 * @property {Location|string} [location]
 * @property {Storage|{getItem: Function, setItem: Function}} [storage]
 *          localStorage stand-in for the persona key (defaults to the browser's)
 */

/** Screens (shell-v0): landing, host hub, join, persona, room, in-game stub. */
const SCREENS = ['home', 'host', 'browse', 'leaderboard', 'join', 'persona', 'room', 'tv-room', 'playing'];
const MAX_HOME_SYNC_RETRIES = 4;

/**
 * Mount the shell: renders screens, wires the client FSM to them, owns the
 * settings modal.
 * @param {Omit<ShellCtx, 'T'> & {T?: Function}} ctx
 * @returns {{render: () => void, go: (s: string) => void, openSettings: () => void,
 *            closeSettings: () => void, applySettings: (s?: object) => void,
 *            state: object}}
 */
export function mountShell(ctx) {
  /** @type {ShellCtx} */
  const C = { T: ctx.i18n.translator(), ...ctx };
  const loc = normalizeLocation(C.location);
  const wsUrl = wsUrlFromHref(loc.href);
  // One return authority for the shell and all three table renderers. The
  // transport remains ProtocolClient's existing resume/ReplayEndgame path.
  let storageDegraded = false;
  const returning = createReturnStatus(C.client, renderReturnBanner);
  C.client.on('storage_status', (msg) => {
    storageDegraded = msg.degraded === true;
    renderReturnBanner();
  });
  const tableReturning = {
    get status() { return returning.status; },
    markup: (T) => returning.status?.state === 'reconnecting' ? '' : returning.markup(T),
    attach: (repaint) => returning.subscribe(repaint), // no second transport subscription
  };
  function renderReturnBanner() {
    let host = C.doc.getElementById('maintenance-return');
    const reconnecting = returning.status?.state === 'reconnecting';
    const offerReturn = S.screen !== 'playing' && S.screen !== 'room'
      && canReturnToTable(C.client, returning.status);
    const storageMarkup = storageBannerMarkup(storageDegraded, C.T);
    const visible = reconnecting || Boolean(storageMarkup) || offerReturn;
    if (!host && !visible) return;
    if (!host) {
      host = C.doc.createElement('aside');
      host.id = 'maintenance-return';
      C.doc.body.appendChild(host);
    }
    host.hidden = !visible;
    const markup = offerReturn ? returnToTableMarkup(C.client, returning.status, C.T)
      : reconnecting ? returning.markup(C.T) : storageMarkup;
    // Repeated close/error events must not re-announce the same live region.
    if (host.innerHTML !== markup) host.innerHTML = markup;
  }
  returning.attach();
  const compactQuery = C.doc.defaultView?.matchMedia?.(
    '(max-width: 520px), (max-height: 500px) and (orientation: landscape)',
  );
  const homeHintKey = 'cardmaster.hint.home_screen';
  let homeHintDismissed = false;
  try { homeHintDismissed = Boolean(resolveStorage(C)?.getItem(homeHintKey)); } catch { /* private storage */ }

  /** Set the shared surface flag BEFORE P4fit measures the clipped hand. */
  function syncCompactTable() {
    const king = (online.extraGame() ?? C.client.room?.game) === 'king';
    // Compact is a device contract, independent of the scrollable stage extent.
    const compact = compactQuery?.matches;
    C.doc.getElementById('table')?.classList[compact ? 'add' : 'remove']('compact-table');
    syncKingStage(C.doc, king && S.screen === 'playing');
  }

  /** Lobby-only, pt-PT/localized installation advice; storage can be unavailable. */
  function homeScreenHint() {
    const win = C.doc.defaultView;
    if (S.screen === 'playing' || !(win?.innerWidth <= 520) || homeHintDismissed
      || win?.matchMedia?.('(display-mode: standalone)')?.matches) return '';
    return `<aside class="home-screen-hint"><span>${esc(C.T('lob.home_screen_hint'))}</span>`
      + `<button type="button" data-act="dismiss-home-hint" aria-label="${esc(C.T('lob.home_screen_dismiss'))}">×</button></aside>`;
  }

  // The settings preview shows the shipped ornate art (the same build-stamped
  // sprite cell table.mjs paints), never the retired pip drawings (#63 follow-up).
  paintPreviewArt(C.doc);

  // D4 amended: the confirmed persona persists under PERSONA_KEY (its own key,
  // alongside cardmaster.settings), so a returning user re-meets their name.
  const personaStore = C.personaStore || new PersonaStore(resolveStorage(C));

  /** UI state (settings live in core.SettingsStore, persona in PersonaStore). */
  const S = {
    screen: 'home',
    persona: personaStore.get(),
    host: '',
    code: parseRoomCode(loc.search) || parseRoomCode(loc.hash) || '',
    arrived: Boolean(parseRoomCode(loc.search) || parseRoomCode(loc.hash)),
    quickPlayPending: null,
    hostGame: '',
    tvSelect: false,
    tvObserving: false,
    tvPending: false,
    tvFailed: false,
    tableNameDraft: null,
    pendingTableName: null,
    playAsDraft: null,
    acceptedPlayAs: null,
    pendingPlayAs: null,
    notice: '',
    nickDraft: null,
    personaReturn: 'home',
    leaving: false,
    lobbyHelpOpen: false,
    botPicker: null,
    tables: { pages: [], rooms: [], next: '' },
    browsePending: false,
    browseAfter: '',
    browseSent: false,
    joinAfter: null,
    staleList: false,
    leaderboard: { game: 'king', origin: 'host', rows: [], window: [], me: '', cachedAt: '', pending: false, sent: false },
    /** the mounted table surface + King HUD (playing screen), with their teardown */
    tableRef: null,
    hudRef: null,
    tableDetach: null,
  };

  const features = (ctx.createFeatureBridge ?? createFeatureBridge)(ctx);
  const accountState = features.accountState;
  const online = features.createShellOnlineController({ C, S, panel, notice, render, createRoom, ensureConnected, go,
    activeGame, loc, accountState, nickForWire, errorNotice, ctx, unmountTable,
    syncCompactTable, openSettings, authClient: features.authClient, personaStore, fetchHome,
    clearHome: () => { homeData = null; } });
  const screens = SCREENS.concat(online.additionalScreens());
  let homeData = null, homeEpoch = 0, homeStatus = 'idle', homeRetryTimer = null, tableNoticeTimer = null, disposed = false, tvEpoch = 0;
  let tvCreateEpoch = 0, tvCreateAbort = null, tvCreateGame = null;
  const TABLE_NOTICE_MS = 4000;
  function clearHomeRetry() {
    if (homeRetryTimer !== null) (C.doc.defaultView?.clearTimeout || clearTimeout)(homeRetryTimer);
    homeRetryTimer = null;
  }
  function clearTableNoticeTimer() {
    if (tableNoticeTimer !== null) (C.doc.defaultView?.clearTimeout || clearTimeout)(tableNoticeTimer);
    tableNoticeTimer = null;
  }
  function clearTableNotice() {
    clearTableNoticeTimer();
    if (!S.notice) return;
    S.notice = '';
    render();
  }
  function scheduleTableNoticeClear() {
    clearTableNoticeTimer();
    if (S.screen !== 'playing' || !S.notice) return;
    tableNoticeTimer = (C.doc.defaultView?.setTimeout || setTimeout)(() => {
      tableNoticeTimer = null;
      if (S.screen === 'playing' && S.notice) {
        S.notice = '';
        render();
      }
    }, TABLE_NOTICE_MS);
    tableNoticeTimer?.unref?.();
  }
  function isLocalMode() { return Boolean(features.localOnly || homeData?.local_mode); }
  function starterPersona() {
    const nick = typeof homeData?.default_nick === 'string' ? homeData.default_nick.trim() : '';
    return nick ? personaFor(nick) : randomPersona();
  }
  function isTVMode() { return isLocalMode() && new URL(loc.href).searchParams.get('tv') === '1'; }
  function renderLocalRoom() {
    const focusedAct = C.doc.activeElement?.dataset?.act;
    render();
    if (!/^[a-z0-9-]+$/i.test(focusedAct ?? '') || !['room', 'tv-room'].includes(S.screen)
      || S.botPicker || S.lobbyHelpOpen || settingsOpen()) return;
    (C.app.querySelector(`[data-act="${focusedAct}"]`) || C.app.querySelector('[data-act="retry-lan"]'))?.focus?.();
  }
  async function fetchHome(retryCount = 0) {
    if (disposed) return;
    clearHomeRetry();
    const fetcher = C.doc.defaultView?.fetch?.bind(C.doc.defaultView);
    const requestedScreen = S.screen;
    const epoch = ++homeEpoch, revision = accountState.revision;
    const current = () => epoch === homeEpoch && revision === accountState.revision;
    homeStatus = 'loading';
    if (['room', 'tv-room'].includes(S.screen) && isLocalMode()) renderLocalRoom();
    try {
      if (!fetcher) throw new Error('home unavailable');
      const response = await fetcher(`/api/home?lang=${encodeURIComponent(C.doc.documentElement.lang || 'en')}`, { credentials: 'same-origin', cache: 'no-store' });
      if (!response.ok) throw new Error('home unavailable');
      const data = await response.json();
      if (!current()) return;
      homeData = data;
      homeStatus = 'loaded';
      if (retryCount < MAX_HOME_SYNC_RETRIES && data?.local_mode && data?.syncing === true && S.screen === requestedScreen) {
        homeRetryTimer = (C.doc.defaultView?.setTimeout || setTimeout)(() => {
          homeRetryTimer = null;
          void fetchHome(retryCount + 1);
        }, 1200);
      }
      if (S.screen === 'home') {
        // A refreshed bulletin replaces its buttons; keep keyboard focus on the rank if still there.
        const focused = C.doc.activeElement;
        const game = focused?.matches?.('.home-rank[data-act="top10"]') ? focused.dataset.game : '';
        render();
        if (['king', 'sueca', 'bridge'].includes(game)) C.app.querySelector(`[data-act="top10"][data-game="${game}"]`)?.focus?.();
      } else if (['room', 'tv-room'].includes(S.screen) && isLocalMode()) renderLocalRoom();
      else if (S.screen === 'leaderboard' && isLocalMode()) {
        const act = C.doc.activeElement?.closest?.('#leaderboard-overlay [data-act]')?.dataset?.act;
        render();
        if (/^[a-z0-9-]+$/i.test(act ?? '')) C.app.querySelector(`#leaderboard-overlay [data-act="${act}"]`)?.focus?.();
      }
    } catch {
      if (!current()) return;
      homeStatus = 'failed';
      if (['room', 'tv-room'].includes(S.screen) && isLocalMode()) renderLocalRoom();
    } finally {
      if (epoch === homeEpoch && revision !== accountState.revision && homeStatus === 'loading') {
        homeStatus = homeData ? 'loaded' : 'idle';
        if (['room', 'tv-room'].includes(S.screen) && isLocalMode()) renderLocalRoom();
      }
    }
  }

  const botWin = C.doc.defaultView;
  const botFetch = ctx.botFetch ?? (botWin?.fetch ? (...args) => botWin.fetch(...args) : undefined);

  // -- deep link (D2): a #CODE arrival pre-fills join and skips the typing path
  if (S.arrived) S.screen = 'join';

  // ---------------------------------------------------------------- screens --

  const views = {
    home() {
      const locale = C.doc.documentElement.lang === 'pt' ? 'pt' : 'en';
      const base = `https://plaureano.com/cardmaster/${locale}/`;
      const games = isLocalMode() ? ['king', 'sueca', 'bridge'] : ['king', 'sueca', 'bridge', 'api'];
      const labels = ['King', 'Sueca', 'Bridge', 'Bots API'];
      const icons = ['♠', '♥', '♦', '⚙'];
      const article = (item, spotlight = false) => {
        if (!item || typeof item.url !== 'string' || !item.url.startsWith(base)) return '';
        const image = /^\/magazine-asset\/[a-f0-9]{64}\.(png|jpg|jpeg|webp|svg)$/.test(item.image || '')
          ? `<span class="home-thumb"><img${/\.(jpg|jpeg|png|webp)$/.test(item.image) ? ' class="home-photo"' : ''} src="${esc(item.image)}" alt="" loading="lazy"></span>` : '';
        const game = games.includes(item.game) ? item.game : 'king';
        return `<article class="home-clip ${game}${spotlight ? ' spotlight' : ''}"><div><a href="${esc(item.url)}">${esc(item.title || '')}</a><p>${esc(item.blurb || '')}</p></div>${image}</article>`;
      };
      const ranks = Array.isArray(homeData?.ranks) ? homeData.ranks : [];
      const profileImage = /^\/magazine-asset\/[a-f0-9]{64}\.(png|jpg|jpeg|webp|svg)$/.test(homeData?.profile_image || '')
        ? `<img src="${esc(homeData.profile_image)}" alt="">` : '';
      const profile = accountState.account ? panel(`<h2 class="home-heading">${esc(C.T('home.profile'))}</h2>`
        + `<div class="home-profile-hero">${profileImage || `<svg viewBox="0 0 64 64" aria-hidden="true"><circle cx="32" cy="32" r="30" fill="var(--home-brass)"/><circle cx="32" cy="32" r="26" fill="var(--home-velvet)"/><circle cx="32" cy="32" r="9" fill="var(--home-brass)"/><circle cx="43" cy="21" r="3" fill="var(--home-paper)" stroke="var(--home-mat-border)"/><circle cx="43" cy="21" r="1.4" fill="var(--home-cta-ink)"/></svg>`}<strong>${esc(accountState.account.nick)}</strong></div>`
        + `<div class="home-ranks">${games.slice(0, 3).map((game, i) => {
          const r = ranks.find((rank) => rank.game === game);
          const ranked = r && !r.unranked;
          const status = ranked && (r.frozen ? C.T('home.frozen')
            : C.T('home.decay', { rate: Number(r.daily_decay).toFixed(2), p: Math.round(Number(r.rate) * 100) }));
          return `<button class="home-rank ${game}" type="button" data-act="top10" data-game="${game}"><b>${labels[i]} ${icons[i]}</b><strong>${ranked && r.rank ? `#${esc(r.rank)}` : esc(C.T('home.unranked'))}</strong>${ranked ? `<span>${esc(Number(r.rating).toFixed(2))}</span><small class="${r.frozen ? 'home-safe' : ''}">${esc(status)}</small>` : ''}</button>`;
        }).join('')}</div><p class="home-recovery">${esc(C.T('home.recovery'))}</p>` + article(homeData?.profile, true)) : '';
      const tvDisabled = S.tvPending || S.quickPlayPending || C.client.pending;
      const tvMenu = isTVMode() ? `<button class="btn big" type="button" data-act="tv-table"${tvDisabled ? ' aria-disabled="true"' : ''}>${esc(C.T('loc.tv_mode_btn'))}</button>`
        + (S.tvSelect ? `<p>${esc(C.T('loc.tv_mode_hint'))}</p><div class="home-quick-play">${['king', 'sueca', 'bridge'].map((game) =>
          `<button class="btn big" type="button" data-act="tv-game" data-game="${game}"${tvDisabled ? ' aria-disabled="true"' : ''}>${esc(game[0].toUpperCase() + game.slice(1))}</button>`).join('')}</div>` : '') : '';
      const menu = panel(`<nav class="home-menu">${tvMenu}${HOME_MENU.map(({ action, key }, i) =>
        `<button class="btn big${i ? ' ghost' : ''}" type="button" data-act="${action}">${esc(C.T(key))}</button>`,
      ).join('')}</nav>` + (!accountState.account ? `<div class="home-quick-play">${['sueca', 'king'].map((game) =>
        `<button class="btn big" type="button" data-act="quick-play" data-game="${game}">${esc(C.T(`home.play_${game}_now`))}</button>`,
      ).join('')}</div>` : '')
        + (isLocalMode() && !isTVMode() ? `<button class="btn ghost big" type="button" data-act="play-online">${esc(C.T('loc.play_online'))}</button>` : '')
        + notice());
      const gameClips = homeData?.clippings_by_game && typeof homeData.clippings_by_game === 'object';
      const press = gameClips ? games.slice(0, 3).map((game) => {
        const items = (Array.isArray(homeData.clippings_by_game[game]) ? homeData.clippings_by_game[game] : [])
          .slice(0, 3).map((item) => article(item)).join('');
        return panel(`<h2 class="home-heading">${esc(C.T('home.press_' + game))}</h2><div class="home-clips">${items}</div>`);
      }).join('') : panel(`<h2 class="home-heading">${esc(C.T('home.press'))}</h2><div class="home-clips">${(Array.isArray(homeData?.clippings) ? homeData.clippings : []).slice(0, 3).map((item) => article(item)).join('')}</div>`);
      const meet = Array.isArray(homeData?.meet_players) && (homeData.meet_players.length > 0 || Boolean(homeData?.clippings_by_game))
        ? panel(`<h2 class="home-heading">${esc(C.T('home.meet_players'))}</h2><div class="home-clips">${homeData.meet_players.slice(0, 3).map((item) => article(item)).join('')}</div>`) : '';
      const manuals = panel(`<h2 class="home-heading">${esc(C.T('home.learn'))}</h2><div class="home-manuals">${games.map((game, i) => {
        const path = game === 'api' ? 'api/' : `manuals/${game}/`;
        return `<a class="home-manual ${game}" href="${base}${path}"><span>${icons[i]}</span><strong>${labels[i]}</strong></a>`;
      }).join('')}</div>`);
      return `<div class="home-bulletin">${profile}${menu}${isLocalMode() ? manuals + press + meet : press + meet + manuals}</div>`;
    },
    host() {
      void online.loadExtras();
      const access = gameAccess(accountState);
      const tiles = GAMES.filter((g) => canCreateGame(accountState, g.id)).map((g) => {
        const disabled = g.soon || !canCreateGame(accountState, g.id);
        const meta = g.soon
          ? `<span class="badge soon">${esc(C.T('shell.soon'))}</span>`
          : `<span class="meta">${esc(C.T('shell.players', { n: g.seats }))}</span>`;
        return (
          `<div class="game-row" data-game="${esc(g.id)}">` +
          `<button class="tile game-tile" type="button" data-act="pick" data-game="${esc(g.id)}"${disabled ? ' disabled' : ''}>` +
          gameGlyph(g.id) +
          `<span><span class="name">${esc(g.name)}</span>${stageBadge(g.stage)}${meta}</span></button>` +
          (access.top10 && !isLocalMode() ? `<button class="btn ghost top10-btn" type="button" data-act="top10" data-game="${esc(g.id)}"${disabled ? ' disabled' : ''}>${esc(C.T('lob.top_10'))}</button>` : '') +
          online.renderHostButton(g.id) +
          `</div>`
        );
      }).join('');
      return panel(
        `<h1 class="title" style="font-size:var(--lg)" data-t="shell.host_title"></h1>` +
          `<div class="hub">${tiles}</div>` +
          online.renderHostExtras() +
          notice() +
          `<div class="rowline menu-actions"><button class="btn ghost" type="button" data-act="home">${esc(C.T('shell.back'))}</button></div>`,
      );
    },
    leaderboard() {
      const game = activeLeaderboardGame();
      const gameLabel = game.name || game.id;
      const me = S.leaderboard.me;
      const line = (row) =>
        `<tr data-row="${esc(row.key)}"${(me && row.key === me) || row.owned === true ? ' class="me"' : ''}${me && row.key === me ? ' aria-current="true" data-me="1"' : ''}${row.owned === true ? ' data-owned="1"' : ''}>` +
        `<td>${row.rank}</td>` +
        `<td>${esc(leaderboardRowName(row, botLabel, C.T))}</td>` +
        // #190 (Paulo, 2026-11-27): the top-10 shows each bot's server-supplied
        // rating (which may be a display seed), formatted like a human rating,
        // and absent/non-finite rows still fall back to the dash. A row
        // explicitly flagged anonymous keeps the dash too (defense in depth:
        // the server today never rates an anonymous guest). Only this
        // leaderboard cell changes; the formatter itself keeps hiding bot Elo
        // in-game (Paulo 2026-11-23).
        // data-label feeds the card layout (CSS ::before); textContent stays data-only.
        `<td data-label="${esc(C.T('lb.rating'))}">${esc(seatRatingText({ rating: row.rating, anonymous: row.anonymous }))}</td>` +
        `<td data-label="${esc(C.T('lb.games_played'))}">${esc(String(row.games_played ?? row.gamesPlayed ?? 0))}</td>` +
        `</tr>`;
      // #347 extends #297: render each merged window once, with a separator
      // only for an actual rank gap (never append unrelated bottom rows).
      let previous = 0;
      const rows = leaderboardRows(S.leaderboard.rows, S.leaderboard.window).map((row) => {
        const gap = previous && row.rank > previous + 1
          ? `<tr class="lb-gap" data-lb-gap="1"><td colspan="4" aria-hidden="true">…</td></tr>` : '';
        previous = row.rank;
        return gap + line(row);
      }).join('');
      return (S.leaderboard.origin === 'home' ? views.home() : views.host()) + listOverlayMarkup({ id: 'leaderboard-overlay',
        titleId: 'leaderboard-title', title: `${C.T('lob.top_10')} · ${gameLabel}`,
        busy: S.leaderboard.pending, closeAct: 'leaderboard-close', closeLabel: C.T('help.close'),
        // One focusable body scrolls vertically only; title, Refresh and Close stay pinned.
        bodyClass: 'leaderboard-scroll',
        footer: `<button class="btn ghost" type="button" data-act="refresh-top10"${S.leaderboard.pending ? ' disabled' : ''}>${esc(C.T('lob.refresh'))}</button>`,
        body: (isLocalMode() && (S.leaderboard.cachedAt || homeData?.cached_at)
          ? `<p class="note">${esc(C.T('loc.cached_at', { time: S.leaderboard.cachedAt || homeData.cached_at }))}</p>` : '') + (rows
          ? `<table class="leaderboard"><thead><tr>` +
            `<th scope="col">${esc(C.T('lb.rank'))}</th><th scope="col">${esc(C.T('lb.name'))}</th><th scope="col">${esc(C.T('lb.rating'))}</th><th scope="col">${esc(C.T('lb.games_played'))}</th>` +
            `</tr></thead><tbody>${rows}</tbody></table>`
          : `<p class="note" role="status">${esc(S.leaderboard.pending ? C.T('shell.waiting') : C.T('lb.empty'))}</p>`) +
        notice(),
      }).replace('<dialog id="leaderboard-overlay"', `<dialog data-game="${esc(game.id)}" id="leaderboard-overlay"`);
    },
    browse() {
      const rows = S.tables.rooms.map((table) =>
        `<li data-game="${esc((table.game || '').toLowerCase())}"><button class="tile" type="button" data-act="join-table" data-code="${esc(table.code)}"${S.browsePending || S.joinAfter !== null ? ' disabled' : ''}>` +
        `<span><span class="name">${esc(displayTableName(table.name, table.host || table.participants?.find((p) => p.i === table.creator || p.i === 0)?.name || '—'))}</span>` +
        `<span class="meta">${esc(table.game || '—')} · ${esc(table.variant || '—')} · ` +
        `${esc(C.T('lob.seats_used', { a: table.players ?? table.used, b: table.capacity ?? table.total }))} · ` +
        `${esc(C.T('seat.bot'))}: ${esc((table.difficulties?.length ? table.difficulties : [table.difficulty]).map((tier) => botLabel(tier, undefined, true)).join(' / '))}</span>` +
        `${stageBadge(table.stage)}<span class="meta">${esc(C.T('lob.hosted_by', { who: table.host || '—' }))}</span>` +
        `<span class="meta">${(table.participants || []).filter((p) => p.conn !== 'gone' || p.bot_slot).map((p) => `#${Number(p.i) + 1} ${seatRatingText(p)}`).join(' · ')}</span></span></button></li>`,
      ).join('');
      return panel(
        `<h1 class="title" style="font-size:var(--lg)" data-t="lob.title"></h1>` +
        `<ul class="public-tables" aria-busy="${S.browsePending}">${rows}</ul>` +
        `<p class="note" role="status">${esc(S.browsePending ? C.T('shell.waiting') : !rows ? C.T('lob.empty') : '')}</p>` +
        (S.staleList ? `<p class="note" role="status" data-t="lob.stale"></p>` : '') +
        `<div class="rowline menu-actions">` +
        `<button class="btn ghost" type="button" data-act="refresh-tables"${S.browsePending || S.joinAfter !== null ? ' disabled' : ''}>${esc(C.T('lob.refresh'))}</button>` +
        (S.tables.next ? `<button class="btn ghost" type="button" data-act="more-tables"${S.browsePending || S.joinAfter !== null ? ' disabled' : ''}>${esc(C.T('lob.more'))}</button>` : '') +
        `<button class="btn" type="button" data-act="join">${esc(C.T('shell.room_code'))}</button>` +
        // Paulo #265 c4828: Back keeps its label; authenticated users return
        // to create-table (games + Top 10), guests to the main menu. Not logout.
        `<button class="btn ghost" type="button" data-act="directory-back">${esc(C.T('shell.back'))}</button></div>` + notice(),
      );
    },
    join() {
      return panel(
        `<h1 class="title" style="font-size:var(--lg)" data-t="shell.join_title"></h1>` +
          `<label class="f" data-t="shell.host_address"></label>` +
          `<input type="text" id="fHost" value="${esc(S.host || loc.host)}" spellcheck="false" autocomplete="off">` +
          `<label class="f" data-t="shell.room_code"></label>` +
          `<input type="text" id="fCode" value="${esc(S.code)}" placeholder="KITCHEN-42" spellcheck="false" autocomplete="off">` +
          `<div class="reserved"><span class="motif">&#9312;&#9313; &#9312;&#9313;</span> ` +
          `<b data-t="shell.discovered"></b> <span data-t="shell.discover_note"></span></div>` +
          `<div class="rowline menu-actions" style="margin-top:var(--s4)">` +
          `<button class="btn" type="button" data-act="do-join">${esc(C.T('shell.join'))}</button>` +
          `<button class="btn ghost" type="button" data-act="home">${esc(C.T('shell.back'))}</button></div>` +
          notice() +
          `<p class="note">${esc(wsUrl)}</p>`,
      );
    },
    persona() {
      // S3b prefills from the persisted persona (D4 amended), never re-rolls it.
      const p = S.persona || personaStore.get() || starterPersona();
      S.persona = p;
      return panel(
        `<h1 class="title" style="font-size:var(--lg)" data-t="shell.you_are"></h1>` +
          `<div class="rowline">${avatarSvg(p)}` +
          `<input type="text" id="fName" value="${esc(S.nickDraft ?? p.name)}" data-al="shell.you_are" style="flex:1;min-width:0" spellcheck="false" autocomplete="nickname"></div>` +
          `<div class="rowline menu-actions" style="margin-top:var(--s3)">` +
          `<button class="btn ghost" type="button" data-act="reroll">${esc(C.T('shell.reroll'))}</button>` +
          `<button class="btn" type="button" data-act="confirm-persona">${esc(C.T('shell.confirm'))}</button>` +
          `<button class="btn ghost" type="button" data-act="cancel-persona">${esc(C.T('shell.back'))}</button></div>` +
          notice(),
      );
    },
    room() {
      const game = activeGame();
      const seats = roomSetupSeats(game.seats);
      const gameName = game.id === 'king' ? 'King' : game.name;
      const host = C.client.room.host === C.client.seat;
      const own = C.client.room.seats.find((row) => row.i === C.client.seat);
      const ranked = own?.registered === true && own.anonymous !== true;
      const playAs = S.playAsDraft ?? S.acceptedPlayAs ?? serverNames(C.client)[C.client.seat] ?? S.persona?.name ?? '';
      return panel(
        `<div class="setup-header"><h1 class="title"><span aria-hidden="true">${game.id === 'sueca' ? '♥' : game.id === 'bridge' ? '♦' : '♠'}</span> ${esc(gameName)} · ${esc(C.T('shell.players', { n: game.seats }))} ${stageBadge(C.client.room.stage)}</h1>` +
          `<div class="linkrow lobby-setup-row" data-row="${LOBBY_SETUP_ROWS[0]}"><input type="text" id="fTableName" aria-label="${esc(C.T('room.name'))}" maxlength="40" value="${esc(S.tableNameDraft ?? defaultTableName())}"${host ? '' : ' disabled'}>` +
          `<button class="btn ghost sm" type="button" data-act="rename-table" aria-label="${esc(C.T('room.rename'))}"${host ? '' : ' disabled'}>✎</button></div></div>` +
          `<p class="room-ranked-banner" data-testid="room-ranked-badge" data-ranked="${roomRanked(playAs)}">${esc(rankedLabel(playAs))}</p>` +
          ((C.client.roomGone || C.client.timer !== null) ? `<p class="note" role="status">${esc(C.T(CONN_LIVE_LABELS[C.client.roomGone ? 'lost' : 'reconnecting']))}</p>` : '') +
          `<label class="f" for="fPlayAs">${esc(C.T(ranked ? 'room.play_as_ranked' : 'room.play_as_anonymous'))}</label>` +
          `<div class="linkrow lobby-setup-row" data-row="${LOBBY_SETUP_ROWS[1]}"><input type="text" id="fPlayAs" maxlength="24" value="${esc(playAs)}" autocomplete="nickname">` +
          `<button class="btn ghost sm" type="button" data-act="rename-play-as">${esc(C.T('room.rename'))}</button></div>` +
          `<section class="invite-panel lobby-setup-row" data-row="${LOBBY_SETUP_ROWS[2]}" id="roomInvite">${inviteMarkup()}</section>` +
          `<div class="ring seat-setup lobby-setup-row" data-row="${LOBBY_SETUP_ROWS[3]}">${seats}</div>` +
          `<div class="rowline lobby-actions lobby-setup-row" data-row="${LOBBY_SETUP_ROWS[4]}" style="margin-top:var(--s3)">` +
          `<button class="btn" type="button" data-act="start">${esc(C.T('shell.start'))}</button>` +
          `<button class="btn ghost danger" type="button" data-act="leave">${esc(C.T('shell.leave'))}</button></div>` +
          (S.lobbyHelpOpen ? lobbyHelpMarkup(game.id, C.T) : '') +
          (S.botPicker && pickerSeatAvailable(S.botPicker.seat) ? botPickerMarkup({ ...S.botPicker,
            bots: [...S.botPicker.bots, ...availablePickerBots(S.botPicker)],
            otherSeats: takenByOthers(S.botPicker.seat) }, C.T) : '') +
          notice(), game.id,
      );
    },
    'tv-room'() {
      const game = activeGame();
      const bySeat = new Map(roster(game.seats).map((seat) => [seat.i, seat]));
      const seats = Array.from({ length: game.seats }, (_, i) =>
        `<div class="seat" data-seat="${i}" data-slot="${slotForSeat(i, 0, game.seats)}"><div class="who">${esc(bySeat.get(i)?.name || C.T('room.seat_open'))}</div></div>`).join('');
      return panel(`<h1 class="title">${esc(game.name)} · ${esc(C.client.room.code || S.code)}</h1>`
        + `<p>${esc(C.T('loc.tv_mode_hint'))}</p><div class="tv-room-grid"><section class="invite-panel">${inviteMarkup()}</section>`
        + `<div class="tv-room-side"><div class="ring">${seats}</div><div class="rowline lobby-actions">`
        + (S.tvFailed ? '' : `<button class="btn" type="button" data-act="tv-start"${S.tvPending ? ' aria-disabled="true"' : ''}>${esc(C.T('loc.tv_start_game'))}</button>`)
        + `<button class="btn ghost danger" type="button" data-act="leave">${esc(C.T('shell.leave'))}</button></div></div></div>${notice()}`, game.id);
    },
    playing() {
      // table-v0 (styles.css): the felt lives full-bleed in <section id="table">,
      // a SIBLING of the 640px main. render() rewrites C.app.innerHTML, so a
      // table mounted inside the app pane is wiped on every repaint — the mount
      // must live outside it (P3y play-verify fix).
      if (!S.tableRef) {
        let host = C.doc.getElementById('table');
        if (!host) {
          host = C.doc.createElement('section');
          host.id = 'table';
          if (C.app.parentNode && typeof C.app.parentNode.insertBefore === 'function') {
            C.app.parentNode.insertBefore(host, C.app.nextSibling);
          } else {
            C.doc.body.appendChild(host);
          }
        }
        watchViewport(host);
        preloadCardArt(C.doc, { colorblind: Boolean(C.settings?.get?.('cb_suits')) });
        if (online.mountExtra(host)) return '';
        const tableCtx = {
          doc: C.doc,
          host,
          client: C.client,
          T: C.T,
          returning: tableReturning,
          openSettings: () => openSettings(),
          beforeFit: syncCompactTable,
          coordinated: Boolean(C.doc.defaultView?.requestAnimationFrame),
          onDeclineRematch: () => leaveRoom({ skipLeave: true, skipConfirm: true }),
        };
        syncCompactTable();
        if (C.client.room.game === 'sueca') {
          const tableRef = mountSuecaTable(tableCtx);
          S.tableDetach = tableRef.attach();
          S.tableRef = tableRef;
          S.hudRef = null;
        } else if (C.client.room.game === 'bridge') {
          const tableRef = mountBridgeTable(tableCtx);
          S.tableDetach = tableRef.attach();
          S.tableRef = tableRef;
          S.hudRef = null;
        } else {
          const tableRef = mountTable(tableCtx);
          const hudCtx = {
            doc: C.doc,
            host,
            T: C.T,
            client: C.client,
            translate: (root, T) => translate(root, T),
            onLeave: () => leaveRoom(),
            onReconfigure: () => {
              if (!leaveRoom()) return;
              S.hostGame = 'king';
              go('host');
              createRoom('king'); // setup room: bots remain editable; never start here
            },
          };
          const hudRef = mountKingHud(hudCtx);
          S.tableDetach = tableRef.attach({ handle: hudRef.handle });
          S.tableRef = tableRef;
          S.hudRef = hudRef;
        }
      }
      // The debug panel stays collapsed outside the footer. The app pane is
      // hidden on the play screen (styles.css body.playing): the table frames
      // carry scoresheet, leave, help and status, while settings stays in the
      // app bar, so this pane consumes no table space.
      return panel(
        `<h1 class="title" style="font-size:var(--lg)"><span data-t="shell.room"></span> ` +
          `${esc(C.client.room.code || '—')}</h1>` +
          `<h2 class="sub">${esc(roomMeta())}${stageBadge(C.client.room.stage)}</h2>` +
          notice(),
      );
    },
  };

  /**
   * @param {string} body
   * @returns {string}
   */
  function panel(body, game) {
    return `<div class="panel"${game ? ` data-game="${esc(game)}"` : ''}>${body}</div>`;
  }

  /** The last client-side refusal / server error, as a locale-neutral note. */
  function notice() {
    if (!S.notice) return '';
    return `<p class="note" style="color:var(--danger)">${esc(S.notice)}</p>`;
  }

  /**
   * @param {string} id
   * @returns {string} the azulejo-ish quarter-arc motif (identity §6), token-colored
   */
  function gameGlyph(id) {
    const shape =
      id === 'king'
        ? '<path d="M6 28h28M6 28l-2-14 8 6 8-12 8 12 8-6-2 14z"/>'
        : id === 'poker'
          ? '<path d="M18 6c8 6 12 10 12 16a12 12 0 0 1-24 0c0-6 4-10 12-16z"/>'
          : '<rect x="8" y="8" width="24" height="24" rx="4" transform="rotate(45 20 20)"/>';
    return `<svg class="tile-glyph glyph" viewBox="0 0 36 36" aria-hidden="true"><g style="fill:currentColor">${shape}</g></svg>`;
  }

  /**
   * Roster rows with display names: the SERVER `names` map wins for every seat
   * (§4 v0.2, D4 amended — rosters show server names); the persona prefill and
   * the `seat.me` / `Seat N` labels are only the fallback when a seat has no
   * server name.
   * @returns {Array<{i: number, conn: string, name: string}>} roster + persona labels
   */
  function roster(count = 4) {
    const names = serverNames(C.client);
    const seats = C.client.room.seats.map((s) => ({ ...s }));
    if (!seats.length) {
      for (let i = 0; i < count; i += 1) seats.push({ i, conn: 'gone' });
    }
    return seats.map((s) => {
      if (s.conn === 'human' || s.conn === 'disconnected') {
        const fallback = s.i === C.client.seat ? C.T('seat.me') : `${C.T('tbl.seat')} ${s.i + 1}`;
        s.name = displayName(names[s.i] || (s.i === C.client.seat ? S.persona?.name : ''), fallback);
      } else if (s.conn === 'bot') {
        // Named bots read as their public name; an unnamed tier keeps the
        // neutral "Bot N" tag until it earns a name in the catalog.
        s.name = botNameKey(s.difficulty, true)
          ? botLabel(s.difficulty, s.level, true)
          : `${C.T('seat.tag_bot')} ${s.i + 1}`;
      } else {
        s.name = ''; // conn 'gone' = the seat is free (§4 roster)
      }
      return s;
    });
  }

  /** Assigned name (or localized fallback), shaded until the user types.
   * @returns {string}
   */
  function displayTableName(name, who) {
    return name && !/^[A-Z]+-\d+$/i.test(name.trim()) ? name : C.T('room.default_name', { who });
  }

  function defaultTableName() {
    const room = C.client.room;
    const who = serverNames(C.client)[room.host] || S.persona?.name || '—';
    return displayTableName(room.name, who);
  }

  /** Calculate the prospective ranking without repainting the nickname field. */
  function roomRanked(playAs) {
    return Boolean(accountState.account && !accountState.seat?.anonymous && playAs === accountState.account.nick
      && !C.client.room.seats.some((s) => s.i !== C.client.seat
        && (s.conn === 'human' || s.conn === 'disconnected') && !(s.registered === true && s.anonymous !== true)));
  }

  function rankedLabel(playAs) {
    return C.T(roomRanked(playAs) ? 'room.ranked_game' : 'room.unranked_game');
  }

  /** Re-renderable invite surface. Names are display-only, never URL data.
   * @returns {string}
   */
  function inviteMarkup() {
    const code = C.client.room.code || S.code || '—';
    if (isLocalMode()) {
      const urls = (Array.isArray(homeData?.lan_urls) ? homeData.lan_urls : []).filter((value) => {
        try {
          const url = new URL(value);
          return ['http:', 'https:'].includes(url.protocol) && !url.username && !url.password;
        } catch { return false; }
      });
      const base = urls.includes(S.lanInterface) ? S.lanInterface : urls[0];
      let link = '', qr = '';
      if (base && parseRoomCode(code)) {
        const url = new URL('/', base);
        url.searchParams.set('join', parseRoomCode(code));
        link = url.href;
        try { qr = qrSVG(link); if (S.screen === 'tv-room') qr = qr.replace('class="invite-qr"', 'class="invite-qr tv-qr"'); } catch { /* Oversized addresses cannot be encoded. */ }
      }
      const retry = `<button class="btn ghost" type="button" data-act="retry-lan"${homeStatus === 'loading' ? ' aria-disabled="true"' : ''}>${esc(C.T('loc.retry_lan'))}</button>`;
      if (!link) {
        const waiting = homeStatus === 'loading' || urls.length > 0
          ? `<p class="note" role="status">${esc(C.T('shell.waiting'))}</p>` : '';
        return `<div class="setup-share-controls"><p>${esc(code)}</p>${waiting}${retry}</div>`;
      }
      const selector = urls.length > 1 ? `<label for="lan-interface">${esc(C.T('loc.lan_interface'))}</label>`
        + `<select id="lan-interface">${urls.map((url) => `<option value="${esc(url)}"${url === base ? ' selected' : ''}>${esc(url)}</option>`).join('')}</select>` : '';
      return `<div class="setup-share-controls">${selector}<p>${esc(C.T('loc.qr_title'))}</p>${qr}`
        + `<div class="linkrow"><input type="text" id="fLink" readonly value="${esc(link)}" aria-label="${esc(C.T('room.invite'))}">`
        + `<button class="btn ghost sm copy-link" type="button" data-act="copy-link">${esc(C.T('room.copy_link'))}</button></div>${retry}</div>`;
    }
    return online.onlineInviteMarkup(code);
  }

  /** Sober badge with a separator only when present; never infer from game id. */
  function stageBadge(stage) {
    const label = stageLabel(stage, C.T);
    return label ? ` <span class="badge game-stage">${esc(label)}</span>` : '';
  }

  /** Localized room metadata, named by the joined room rather than the catalog. */
  function roomMeta() {
    const game = activeGame();
    return C.T('shell.room_meta', {
      game: game.id === 'king' ? 'King' : game.name,
      n: C.client.seatCount() || game.seats,
      h: C.client.humanCount(),
    });
  }

  /**
   * @returns {{id: string, name: string, seats: number}}
   */
  function activeGame() {
    const id = C.client.room.game || S.hostGame || 'king';
    const game = GAMES.find((entry) => entry.id === id);
    return game || GAMES[0];
  }

  /** @returns {{id: string, name: string}} */
  function activeLeaderboardGame() {
    const id = S.leaderboard.game || 'king';
    const game = GAMES.find((entry) => entry.id === id);
    return game || GAMES[0];
  }

  /**
   * Bot display identity (Paulo, 2026-11-23): `(rung) Name` — the rung word is
   * server-computed rank in the game's live bot ladder, the name is a public
   * bot name that is never translated. Full names on the top-10, short names
   * in the lobby/picker. A tier without a name keeps its band label.
   * @param {unknown} tier bot tier id
   * @param {unknown} level ladder rung from the payload (may be absent)
   * @param {boolean} short
   * @returns {string}
   */
  function botLabel(tier, level, short) {
    const nameKey = botNameKey(tier, short);
    if (!nameKey) return C.T(difficultyLabel(tier));
    const levelKey = botLevelKey(level);
    return `${levelKey ? `(${C.T(levelKey)}) ` : ''}${C.T(nameKey)}`;
  }

  /**
   * @param {number} count
   * @returns {string}
   */
  function roomSetupSeats(count) {
    const tiers = botDifficulties(activeGame().id);
    const bySeat = new Map(roster(count).map((seat) => [seat.i, seat]));
    return Array.from({ length: count }, (_, seat) => {
      const slot = bySeat.get(seat) || { i: seat, conn: 'gone' };
      const bot = Boolean(slot.bot_slot);
      const difficulty = slot.difficulty || (activeGame().id === 'bridge' ? tiers[0] : '');
      if (activeGame().id === 'king' && pickerSeatAvailable(seat)) {
        // Keep the primary and the secondary control row independent of state.
        // Empty rows and selected bots reserve exactly the same geometry.
        const selected = slot.conn === 'bot' || bot;
        const mode = C.T(selected ? 'room.seat_bot' : 'room.seat_open');
        const cycle = difficulty ? botLabel(difficulty, slot.level, false) : mode;
        const secondary = slot.conn === 'gone'
          ? `<button class="btn ghost sm" type="button" data-act="seat-mode" data-seat="${seat}" aria-label="${esc(C.T('tbl.seat'))} ${seat + 1}: ${esc(mode)}">${esc(mode)}</button>` +
            `<button class="btn ghost sm" type="button" data-act="seat-difficulty" data-seat="${seat}" aria-label="${esc(cycle)}" title="${esc(cycle)}"${bot ? '' : ' disabled'}>↻</button>`
          : '';
        return `<div class="seat king-bot-slot" data-seat="${seat}" data-slot="${slotForSeat(seat, C.client.seat ?? 0, count)}">` +
          botSlotMarkup({ seat, selected, difficulty, level: slot.level }, C.T) +
          `<div class="bot-slot-controls">${secondary}</div></div>`;
      }
      const controls = slot.conn === 'gone'
        ? `<div class="seat-setup-controls">` +
          `<button class="btn ghost sm" type="button" aria-label="${esc(C.T('tbl.seat'))} ${seat + 1}" data-act="seat-mode" data-seat="${seat}"${seat === 0 ? ' disabled' : ''}>${esc(C.T(bot ? 'room.seat_bot' : 'room.seat_open'))}</button>` +
          (bot ? `<button class="btn ghost sm" type="button" data-act="seat-difficulty" data-seat="${seat}">${esc(difficulty ? botLabel(difficulty, slot.level, true) : C.T('room.seat_bot'))}</button>` : '') +
          `</div>`
        : '';
      const picker = pickerSeatAvailable(seat)
        ? `<button class="btn ghost sm" type="button" data-act="bot-picker-open" data-seat="${seat}" aria-haspopup="dialog" aria-label="${esc(C.T('bot_picker.title', { n: seat + 1 }))}">${esc(slot.conn === 'bot' ? botLabel(difficulty, slot.level, true) : C.T('bot_picker.open'))}</button>`
        : '';
      return seatRow(slot, count, controls + picker, true);
    }).join('');
  }

  /**
   * @param {{i: number, conn: string, name: string}} s
   * @param {number} count
   * @param {string} [controls]
   * @returns {string}
   */
  function seatRow(s, count = 4, controls = '', stateInControls = false) {
    const bot = s.conn === 'bot' || s.api_bot === true;
    const human = !bot && (s.conn === 'human' || s.conn === 'disconnected');
    const p = human && s.i === C.client.seat && S.persona ? S.persona : { color: null, glyph: 0 };
    const tags = [];
    if (s.i === C.client.room.host && human) tags.push(badge('host', C.T('seat.tag_host')));
    if (s.i === C.client.seat) tags.push(badge('you', C.T('badge.you')));
    const rescued = C.client.lastRescued && C.client.lastRescued.seat === s.i;
    if (bot && rescued && s.api_bot !== true) tags.push(badge('left', C.T('chrome.bot_left'))); // D3: left → bot
    else if (bot) tags.push(badge('bot', C.T('seat.tag_bot')));
    // #89: when the row carries its own setup button the button label already
    // states the seat (Open seat / Bot), so the row must not repeat it. The
    // read-only roster (no controls) keeps the note as its only state text.
    const body = stateInControls && controls && s.api_bot !== true
      ? '<div class="who"></div>'
      : s.name
        ? `<div class="who"><span>${esc(s.i === C.client.room.host && human ? C.T('room.seated') : s.name)}</span> <span class="rating">${seatRatingText(s)}</span><br>${tags.join('')}</div>`
        : `<div class="who note">${esc(C.T(s.bot_slot ? 'room.seat_bot' : 'room.seat_open'))}</div>`;
    return (
      `<div class="seat${s.name ? '' : ' empty'}" data-seat="${s.i}" data-slot="${slotForSeat(s.i, C.client.seat ?? 0, count)}">${seatIdentityMarkup(s, p)}${body}${controls}</div>`
    );
  }

  /**
   * @param {string} cls @param {string} text @returns {string}
   */
  function badge(cls, text) {
    return `<span class="badge ${esc(cls)}">${esc(text)}</span>`;
  }

  // ------------------------------------------------------------- rendering --

  /** Re-render the active screen (Zone A: everything here scales, §4). */
  function render() {
    C.doc.body.classList.toggle('tv-mode', isTVMode());
    let tableNotice = C.doc.getElementById('table-notice');
    if (!tableNotice && S.screen === 'playing' && S.notice) {
      tableNotice = C.doc.createElement('aside');
      tableNotice.id = 'table-notice';
      tableNotice.setAttribute('role', 'alert');
      tableNotice.setAttribute('data-act', 'dismiss-table-notice');
      C.doc.body.appendChild(tableNotice);
    }
    if (tableNotice) {
      tableNotice.hidden = S.screen !== 'playing' || !S.notice;
      tableNotice.textContent = S.notice;
    }
    online.prepareAuth();
    online.loadExtras();
    const leaderboardDialog = C.doc.getElementById('leaderboard-overlay');
    const leaderboardScroll = leaderboardDialog?.open
      ? leaderboardDialog.querySelector('.leaderboard-scroll')?.scrollTop : null;
    const pickerFocus = C.doc.activeElement?.closest?.('#bot-picker')
      ? { act: C.doc.activeElement.dataset?.act, difficulty: C.doc.activeElement.dataset?.difficulty,
        region: C.doc.activeElement.classList.contains('cm-list-body'),
        scroll: C.doc.getElementById('bot-picker')?.querySelector('.cm-list-body')?.scrollTop || 0 }
      : null;
    if (S.botPicker && (!pickerSeatAvailable(S.botPicker.seat) ||
      S.botPicker.code !== C.client.room.code || S.botPicker.game !== activeGame().id)) S.botPicker = null;
    const view = online.hasExtraView() ? online.extraScreen
      : online.additionalScreens().includes(S.screen) ? online.competitionView
        : (views[S.screen] || views.home);
    const markup = view() + homeScreenHint();
    online.renderAuth();
    if (S.screen === 'room' && C.app.getAttribute('data-screen') === 'room') {
      patchRoomSetup(C.app, markup);
    } else if (C.app.innerHTML !== markup) C.app.innerHTML = markup;
    if (S.screen === 'playing') syncCompactTable();
    else syncKingStage(C.doc, false);
    // P4fit (Gitea #13): the play screen is a viewport grid (styles.css
    // body.playing) — the header row + the table row inside 100dvh, the root
    // never scrollable. The class is the CSS hook; the table's own frames own
    // the play controls, so the app pane is hidden while it is on.
    C.doc.body.classList.toggle('playing', S.screen === 'playing');
    C.app.setAttribute('data-screen', S.screen);
    translate(C.doc, C.T);
    renderReturnBanner();
    renderConn();
    // The header can change height during this paint (text scale, locale or
    // entering play). Do not wait for ResizeObserver before laying out panels.
    measureAppbar();
    // Native modal semantics keep Tab in the sheet and the room inert. A
    // roster/settings repaint replaces the markup, so restore modal focus too.
    online.syncExtraModal();
    online.syncAuthModal();
    if (S.screen === 'leaderboard') {
      const dialog = C.doc.getElementById('leaderboard-overlay');
      dialog?.showModal?.();
      // Repaints replace the sheet; restore after showModal's focus/scroll steps.
      const region = dialog?.querySelector('.leaderboard-scroll');
      if (region && leaderboardScroll != null) region.scrollTop = leaderboardScroll;
      dialog?.addEventListener('cancel', (event) => { event.preventDefault(); closeLeaderboard(); }, { once: true });
    }
    if (S.botPicker && S.screen === 'room') {
      const dialog = C.doc.getElementById('bot-picker');
      dialog?.showModal?.();
      dialog?.addEventListener('cancel', (event) => { event.preventDefault(); closeBotPicker(); }, { once: true });
      const buttons = [...(dialog?.querySelectorAll('[data-act]') || [])];
      const target = pickerFocus?.region ? dialog?.querySelector('.cm-list-body') :
        pickerFocus && buttons.find((button) => button.dataset.act === pickerFocus.act &&
          button.dataset.difficulty === pickerFocus.difficulty);
      if (!dialog?.contains?.(C.doc.activeElement)) (target || buttons[0])?.focus?.();
      if (pickerFocus && dialog) dialog.querySelector('.cm-list-body').scrollTop = pickerFocus.scroll;
    }
    if (S.lobbyHelpOpen && S.screen === 'room') {
      C.doc.getElementById('lobby-help')?.showModal?.();
      C.app.querySelector('[data-act="lobby-help-close"]')?.focus?.();
    }
  }

  /** Only the host may fill a vacant/bot position, never a human's seat. */
  function pickerSeatAvailable(seat) {
    if (S.screen !== 'room' || C.client.seat !== C.client.room.host) return false;
    const slot = C.client.room.seats.find((entry) => entry.i === seat);
    return Boolean(slot && seat !== C.client.room.host && ['gone', 'bot'].includes(slot.conn));
  }

  /** Bot ids seated at the other positions, read live from the roster (#437). */
  function takenByOthers(seat) {
    return otherSeatBots(C.client.room.seats, seat, C.client.room.game || activeGame().id);
  }

  function availablePickerBots(picker) {
    const rows = S.leaderboard.game === picker.game ? [...S.leaderboard.rows, ...S.leaderboard.window] : [];
    return extraPickerBots(picker.onlineBots, C.client.room.seats, rows, C.T('bot_picker.api_owner'));
  }

  const pickerExtension = features.botDiscovery({ C, S, botFetch, render, closeBotPicker });

  /** Request public game bots and, where supported, willing online bots. */
  function openBotPicker(seat) {
    if (!pickerSeatAvailable(seat)) return;
    S.botPicker = { seat, game: activeGame().id, code: C.client.room.code,
      bots: [], onlineBots: [], pending: true, failed: false };
    const picker = S.botPicker;
    pickerExtension.start(picker);
    if (!features.localOnly && !C.client.send({ t: 'req_bots', game: S.botPicker.game,
      ...(accountState.account && accountState.anonymous ? { anonymous: true } : {}) })) {
      S.botPicker.pending = false;
      S.botPicker.failed = true;
    }
    render();
  }

  /** Close locally and return focus to the same player-position button. */
  function closeBotPicker() {
    const seat = S.botPicker?.seat;
    S.botPicker = null;
    render();
    C.app.querySelector(`[data-act="bot-picker-open"][data-seat="${seat}"]`)?.focus?.();
  }

  /** Close locally, returning to the current (possibly repainted) opener. */
  function closeLobbyHelp() {
    if (!S.lobbyHelpOpen) return;
    S.lobbyHelpOpen = false;
    render();
    C.app.querySelector('[data-act="lobby-help"]')?.focus?.();
  }

  /** @param {string} next @returns {string} */
  function go(next) {
    if (!screens.includes(next)) return S.screen;
    if (next !== 'tv-room') cancelTVCreate();
    if (next !== S.screen) clearHomeRetry();
    const enteringRoom = ['room', 'tv-room'].includes(next) && S.screen !== next;
    if (next !== 'room') {
      S.lobbyHelpOpen = false;
      S.botPicker = null;
    }
    clearTableNoticeTimer();
    S.notice = '';
    if (S.screen === 'browse' && next !== 'browse') {
      S.browsePending = false;
      S.joinAfter = null;
      S.staleList = false;
    }
    if (next !== 'playing') unmountTable();
    S.screen = next;
    if (next === 'home') void fetchHome();
    else if (enteringRoom && isLocalMode() && homeStatus === 'failed') void fetchHome();
    render();
    return next;
  }

  /**
   * Take the table surface + HUD down. They live in <section id="table">,
   * outside the app pane, so no innerHTML rewrite reaches them: leaving the
   * playing screen must remove the node and detach the client listeners.
   * @returns {void}
   */
  function unmountTable() {
    clearTableNoticeTimer();
    const existingNotice = C.doc.getElementById('table-notice');
    if (existingNotice) existingNotice.hidden = true;
    if (S.tableRef) watchViewport(null);
    online.setExtraHeader(false);
    if (!S.tableRef) return;
    try {
      if (S.tableDetach) S.tableDetach();
    } catch { /* teardown is best-effort */ }
    try {
      if (S.hudRef && S.hudRef.destroy) S.hudRef.destroy();
    } catch { /* teardown is best-effort */ }
    const node = C.doc.getElementById('table');
    node?.classList.remove('compact-table');
    if (node && node.parentNode && node.parentNode.removeChild) node.parentNode.removeChild(node);
    S.tableRef = null;
    S.hudRef = null;
    S.tableDetach = null;
  }

  /** Header connection pill: localized FSM label with unchanged room/name data. */
  function renderConn() {
    const live = C.client.roomGone ? 'lost' : (C.client.timer !== null ? 'reconnecting' : null);
    const visual = live || C.client.state;
    C.conn.setAttribute('data-state', visual);
    C.conn.textContent = '';
    const dot = C.doc.createElement('span');
    dot.className = 'dot';
    const label = C.doc.createElement('span');
    label.className = 'conn-text';
    const state = C.doc.createElement('span');
    state.className = 'conn-label';
    const status = C.T(live ? CONN_LIVE_LABELS[live] : CONN_LABELS[C.client.state]);
    const hideOffline = S.screen === 'home' && visual === 'disconnected';
    state.textContent = hideOffline ? '' : status;
    const details = C.doc.createElement('span');
    details.className = 'conn-details';
    const persona = C.doc.createElement('span');
    persona.className = 'conn-nick';
    // Once seated, the wire owns both the name and frozen occupation identity.
    // A later login (or authenticated resume) must not relabel a guest seat.
    const seated = C.client.seat !== null;
    const row = C.client.room.seats.find((s) => s.i === C.client.seat);
    const ranked = seated ? row?.registered === true && row.anonymous !== true
      : accountState.account !== null && !accountState.playingAnonymously;
    const nick = seated ? serverNames(C.client)[C.client.seat] || row?.name || C.T('seat.me')
      : ranked ? accountState.account.nick : (S.persona?.name || C.T('acct.guest'));
    const identity = `${nick} (${C.T(ranked ? 'acct.paren_registered' : 'acct.paren_anon')})`;
    persona.textContent = `${hideOffline ? '' : ' · '}${identity}`;
    details.append(persona);
    label.append(state, details);
    C.conn.append(dot, label);
    C.conn.setAttribute('title', `${status} · ${identity}`);
    C.conn.setAttribute('aria-label', `${status} · ${identity}`);
  }

  // -------------------------------------------------------------- settings --

  let appliedTextScale = null;
  /**
   * Apply the persisted settings to the document (S6: live, never a restart)
   * and re-translate every surface, including the modal.
   * @param {import('./core.mjs').Settings} [snapshot]
   */
  function applySettings(snapshot) {
    const s = snapshot || C.settings.all();
    cardSound.setEnabled(Boolean(s.sound));
    const locale = detectLocale(navigatorLanguage(), s.locale, new URL(loc.href).searchParams.get('lang'));
    const localeChanged = C.doc.documentElement.lang !== locale;
    const textScaleChanged = appliedTextScale !== s.textscale;
    appliedTextScale = s.textscale;
    C.i18n.setLocale(locale);
    C.doc.documentElement.lang = locale;
    const localeToggle = C.doc.getElementById('locale-toggle');
    if (localeToggle) localeToggle.textContent = locale.toUpperCase();
    C.doc.body.classList.toggle('light', s.theme === 'light');
    C.doc.body.classList.toggle('cbsuits', Boolean(s.cb_suits));
    for (const [suit, name] of [['C', 'clubs'], ['D', 'diamonds'], ['H', 'hearts'], ['S', 'spades']]) {
      C.doc.documentElement.style.setProperty(`--colorblind-${name}`, `url("${colorblindSheetURL(suit)}")`);
    }
    applyMotion(s.motion);
    C.doc.documentElement.style.setProperty('--ts', String(s.textscale));
    syncModal(s, locale);
    C.gear.setAttribute('aria-label', C.T('set.gear'));
    C.gear.setAttribute('title', C.T('set.gear'));
    translate(C.doc, C.T);
    render();
    // Mounted tables survive shell renders. Refit while typography actually
    // changes, not on the next game event at the already-changed scale.
    if (localeChanged && S.screen === 'home') void fetchHome();
    if ((localeChanged || textScaleChanged) && S.screen === 'playing') {
      S.tableRef?.render?.();
    }
  }

  // Reuse the table's P4fit writer; no second resize/orientation path.
  const compactChanged = () => {
    syncCompactTable();
    if (S.screen === 'playing') {
      if (!C.doc.defaultView?.requestAnimationFrame) S.tableRef?.refit?.();
    }
    else render();
  };
  if (compactQuery?.addEventListener) compactQuery.addEventListener('change', compactChanged);
  else compactQuery?.addListener?.(compactChanged);

  // One motion query for this shell's lifetime. Re-read on resume too: iOS can
  // change Reduce Motion in Settings while Safari is in the background.
  const motionQuery = C.doc.defaultView?.matchMedia?.('(prefers-reduced-motion: reduce)');
  const reapplyMotion = () => applyMotion(C.settings.all().motion);
  if (motionQuery?.addEventListener) motionQuery.addEventListener('change', reapplyMotion);
  else motionQuery?.addListener?.(reapplyMotion); // Older Safari MediaQueryList.
  C.doc.addEventListener('visibilitychange', () => {
    if (C.doc.visibilityState === 'visible') reapplyMotion();
  });

  /**
   * Resolve motion once (settings §7); explicit choices override the OS.
   * CSS and the table consume these classes, never a second OS decision.
   * @param {string} motion
   */
  function applyMotion(motion) {
    const reduced = reduceMotion(motion, motionQuery?.matches);
    C.doc.body.classList.toggle('motion-on', reduced);
    C.doc.body.classList.toggle('motion-off', !reduced && motion !== 'system');
    C.doc.body.classList.toggle('motion-system', motion === 'system');
  }

  /** @returns {string} browser language, '' off-browser */
  function navigatorLanguage() {
    const nav = C.doc.defaultView?.navigator || globalThis.navigator;
    return nav?.language || nav?.languages?.[0] || FALLBACK_LOCALE;
  }

  /**
   * Reflect the settings into the modal controls (endonyms + numerals are
   * deliberately not translated — settings §9).
   * @param {import('./core.mjs').Settings} s @param {string} locale
   */
  function syncModal(s, locale) {
    const on = (id, active) => {
      const el = C.doc.getElementById(id);
      if (el) el.classList.toggle('on', Boolean(active));
    };
    on('loc-en', locale === 'en');
    on('loc-pt', locale === 'pt');
    on('ts-1', s.textscale === 1);
    on('ts-125', s.textscale === 1.25);
    on('ts-150', s.textscale === 1.5);
    on('th-dark', s.theme === 'dark');
    on('th-light', s.theme === 'light');
    on('mo-system', s.motion === 'system');
    on('mo-on', s.motion === 'on');
    on('mo-off', s.motion === 'off');
    const sw = C.doc.getElementById('cb-sw');
    if (sw) {
      sw.classList.toggle('on', Boolean(s.cb_suits));
      sw.setAttribute('aria-checked', String(Boolean(s.cb_suits)));
    }
    const sound = C.doc.getElementById('snd-sw');
    if (sound) {
      sound.classList.toggle('on', Boolean(s.sound));
      sound.setAttribute('aria-checked', String(Boolean(s.sound)));
    }
    // The preview and mounted table use the same body.cbsuits artwork selectors.
  }

  // ---------------------------------------------------------------- modal --

  let lastFocus = null;

  /** Open the settings modal (S1): focus moves in, the gear loses it. */
  function openSettings() {
    const ov = C.doc.getElementById('ov');
    if (!ov || ov.classList.contains('open')) return;
    lastFocus = C.doc.activeElement || C.gear;
    ov.classList.add('open');
    const first = ov.querySelector('button, input');
    if (first) first.focus();
    else C.gear.blur();
  }

  /** Close on Esc / backdrop: focus returns to the gear (settings §1). */
  function closeSettings() {
    const ov = C.doc.getElementById('ov');
    if (!ov || !ov.classList.contains('open')) return;
    ov.classList.remove('open');
    const target = lastFocus && C.doc.contains(lastFocus) ? lastFocus : C.gear;
    if (target && typeof target.focus === 'function') target.focus();
    lastFocus = null;
  }

  /** @returns {boolean} */
  function settingsOpen() {
    const ov = C.doc.getElementById('ov');
    return Boolean(ov && ov.classList.contains('open'));
  }

  // ------------------------------------------------------------------ wire --

  /**
   * One delegated click handler for the screens and the modal (§7 keyboard:
   * buttons activate on Enter/Space natively).
   * @param {Event} ev
   */
  function onClick(ev) {
    const el = ev.target && ev.target.closest ? ev.target.closest('[data-act]') : null;
    if (!el || el.disabled) return;
    const act = el.dataset.act;
    if (S.lobbyHelpOpen && act !== 'lobby-help-close') return;
    if (S.botPicker && !['bot-picker-close', 'bot-picker-choose'].includes(act)) return;
    if (online.handleOnlineAction(act, el)) return;
    if (online.handleExtraAction(act, el)) return;
    if (online.competitionAction(act, el)) return;
    if (online.shareAction(act)) return;
    const set = (key, value) => C.settings.set(key, value);
    switch (act) {
      case 'dismiss-table-notice':
        clearTableNotice();
        break;
      case 'play-online':
        if (isLocalMode() && !isTVMode() && S.screen === 'home') {
          (C.navigate || ((url) => (C.win || C.doc.defaultView)?.location?.assign?.(url)))('https://cardmaster.plaureano.com/?client=app');
        }
        break;
      case 'retry-lan':
        if (['room', 'tv-room'].includes(S.screen) && isLocalMode() && homeStatus !== 'loading') void fetchHome();
        break;
      case 'tv-table':
        if (isTVMode() && S.screen === 'home' && !S.tvPending) {
          S.tvSelect = true;
          render();
          C.app.querySelector('[data-act="tv-game"]')?.focus?.();
        }
        break;
      case 'tv-game':
        if (isTVMode() && S.screen === 'home' && S.tvSelect) void createTVRoom(el.dataset.game);
        break;
      case 'tv-start':
        if (isTVMode() && S.screen === 'tv-room') void startTVRoom();
        break;
      case 'quick-play':
        quickPlay(el.dataset.game);
        break;
      case 'toggle-locale':
        set('locale', C.doc.documentElement.lang === 'pt' ? 'en' : 'pt');
        break;
      case 'return-to-table':
        if (canReturnToTable(C.client, returning.status)) {
          go(C.client.lastState && C.client.lastState.phase !== 'lobby' ? 'playing' : 'room');
        }
        break;
      case 'bot-picker-open':
        openBotPicker(Number(el.dataset.seat));
        break;
      case 'bot-picker-close':
        closeBotPicker();
        break;
      case 'bot-picker-choose': {
        const picker = S.botPicker;
        const difficulty = el.dataset.difficulty;
        if (!picker || !pickerSeatAvailable(picker.seat) || picker.inviting ||
          Number(el.dataset.seat) !== picker.seat) break;
        if (el.dataset.botId != null) {
          const bot = availablePickerBots(picker).find((entry) => entry.botId === el.dataset.botId);
          if (bot) void pickerExtension.invite(picker, bot);
          break;
        }
        if (picker.pending || !picker.bots.some((bot) => bot.difficulty === difficulty) ||
          takenByOthers(picker.seat).includes(difficulty)) break;
        lobbyCommand({ t: 'seat_mode', seat: picker.seat, mode: 'bot', difficulty });
        closeBotPicker();
        break;
      }
      case 'lobby-help':
        if (S.screen !== 'room') break;
        S.lobbyHelpOpen = true;
        render();
        break;
      case 'lobby-help-close':
        closeLobbyHelp();
        break;
      case 'directory-back':
        go(accountState.account ? 'host' : 'home');
        break;
      case 'dismiss-home-hint':
        homeHintDismissed = true;
        try { resolveStorage(C)?.setItem(homeHintKey, '1'); } catch { /* session dismissal still works */ }
        render();
        break;
      case 'home':
        go('home');
        break;
      case 'host':
        hostTable();
        break;
      case 'join':
        go('join');
        break;
      case 'browse':
        go('browse');
        browseTables();
        break;
      case 'refresh-tables':
        browseTables();
        break;
      case 'more-tables':
        browseTables(S.tables.next);
        break;
      case 'join-table':
        if (S.browsePending || S.joinAfter !== null) break;
        S.code = el.dataset.code;
        // The cursor that produced this row is what a stale join must re-ask;
        // the head page's cursor is the empty string, not null.
        S.joinAfter = S.tables.pages.find((page) => page.rooms.some((room) => room.code === S.code))?.after ?? null;
        joinRoom();
        render();
        break;
      case 'edit-nick':
        S.personaReturn = S.screen;
        S.nickDraft = null;
        go('persona');
        break;
      case 'cancel-persona':
        S.nickDraft = null;
        go(S.personaReturn);
        break;
      case 'pick':
        if (!canCreateGame(accountState, el.dataset.game)) break;
        S.hostGame = el.dataset.game;
        if (!online.competitionPick(S.hostGame, accountState)) createRoom(el.dataset.game);
        break;
      case 'top10':
        openLeaderboard(el.dataset.game);
        break;
      case 'refresh-top10':
        openLeaderboard(S.leaderboard.game || 'king');
        break;
      case 'leaderboard-close':
        closeLeaderboard();
        break;
      case 'rename-table': {
        const input = C.doc.getElementById('fTableName');
        S.tableNameDraft = tableName(input?.value ?? '');
        if (!S.tableNameDraft) {
          S.notice = errorNotice('bad_name', C.T);
          render();
          break;
        }
        S.pendingTableName = S.tableNameDraft;
        lobbyCommand({ t: 'room_rename', name: S.tableNameDraft });
        break;
      }
      case 'rename-play-as': {
        if (S.pendingPlayAs) break;
        const nick = validateNick(C.doc.getElementById('fPlayAs')?.value);
        if (!nick) {
          S.notice = errorNotice('bad_name', C.T);
          render();
          break;
        }
        S.playAsDraft = nick;
        S.pendingPlayAs = { nick };
        if (!C.client.setNick(nick)) S.pendingPlayAs = null;
        break;
      }
      case 'room-visibility':
        lobbyCommand({ t: 'room_visibility', private: !C.client.room.private });
        break;
      case 'seat-mode': {
        const seat = Number(el.dataset.seat);
        const slot = C.client.room.seats.find((s) => s.i === seat);
        // No tier is pre-filled: the server draws distinct random bots at start (#437).
        if (slot) lobbyCommand({ t: 'seat_mode', seat, mode: slot.bot_slot ? 'human' : 'bot' });
        break;
      }
      case 'seat-difficulty': {
        const seat = Number(el.dataset.seat);
        const slot = C.client.room.seats.find((s) => s.i === seat);
        if (!slot || !(slot.bot_slot || slot.conn === 'bot')) break;
        const game = C.client.room.game || S.hostGame || 'king';
        const taken = takenByOthers(seat);
        const tiers = botDifficulties(game).filter((tier) => !taken.includes(tier) || tier === slot.difficulty);
        if (!tiers.length) break;
        const current = tiers.indexOf(slot.difficulty);
        const difficulty = tiers[(current + 1) % tiers.length];
        lobbyCommand({ t: 'seat_mode', seat, mode: 'bot', difficulty });
        break;
      }
      case 'do-join':
        joinRoom();
        break;
      case 'reroll':
        readInputs();
        S.persona = randomPersona(S.persona ? S.persona.name : '');
        S.nickDraft = S.persona.name;
        personaStore.set(S.persona); // D4: a reroll overwrites the stored persona
        go('persona');
        break;
      case 'confirm-persona': {
        readInputs();
        const name = validateNick(S.nickDraft ?? S.persona?.name);
        if (!name) {
          S.notice = C.T('shell.you_are');
          render();
          break;
        }
        S.persona = personaFor(name);
        personaStore.set(S.persona); // D4: a rename overwrites the stored persona
        S.nickDraft = null;
        go(S.personaReturn);
        break;
      }
      case 'copy-link': {
        const input = C.doc.getElementById('fLink');
        if (input) {
          const select = () => {
            if (C.doc.getElementById('fLink') === input) input.select();
          };
          try {
            const clip = C.doc.defaultView?.navigator?.clipboard;
            if (clip?.writeText) void clip.writeText(input.value).catch(select);
            else select();
          } catch { select(); }
        }
        break;
      }
      case 'start':
        lobbyCommand({ t: 'room_start' });
        break;
      case 'leave':
        leaveRoom();
        break;
      case 'sheet': {
        const outcome = S.hudRef?.openSheet?.();
        if (outcome && !outcome.ok) {
          S.notice = errorNotice(outcome.error?.code, C.T);
          render();
        }
        break;
      }
      case 'loc':
        set('locale', el.dataset.value);
        break;
      case 'ts':
        set('textscale', Number(el.dataset.value));
        break;
      case 'theme':
        set('theme', el.dataset.value);
        break;
      case 'motion':
        set('motion', el.dataset.value);
        break;
      case 'sound':
        set('sound', !Boolean(C.settings.get('sound')));
        break;
      case 'cb':
        set('cb_suits', !Boolean(C.settings.get('cb_suits')));
        break;
      default:
        break;
    }
  }

  /** Pull the join/persona fields into UI state before a re-render. */
  function readInputs() {
    const host = C.doc.getElementById('fHost');
    const code = C.doc.getElementById('fCode');
    const name = C.doc.getElementById('fName');
    if (host) S.host = host.value;
    if (code) S.code = code.value.trim();
    if (name) S.nickDraft = name.value;
  }

  /** Open the game picker after the account probe settles. */
  function hostTable() {
    if (accountState.probePending) {
      accountState.afterProbe(hostTable);
      return;
    }
    go('host');
  }

  /** Create a bot-filled table and start it when its room arrives. */
  function quickPlay(game) {
    if (!['sueca', 'king'].includes(game) || C.client.seat !== null || S.arrived || S.quickPlayPending) return;
    cancelTVCreate();
    if (accountState.probePending) {
      accountState.afterProbe(() => quickPlay(game));
      return;
    }
    S.quickPlayPending = game;
    if (!createRoom(game)) S.quickPlayPending = null;
    if (isTVMode() && S.screen === 'home') renderTVCreate(game);
  }

  function createRoom(game = 'king', extra = null) {
    cancelTVCreate();
    if (accountState.probePending) {
      accountState.afterProbe(() => createRoom(game, extra));
      return true;
    }
    if (!canCreateGame(accountState, game)) return false;
    S.hostGame = game;
    try {
      ensureConnected();
      // #39: the seat we are about to take belongs to the account in the
      // cookie, and the box may not move it while it is held.
      accountState.bindSeat();
      C.client.roomCreate(game, nickForWire(), {
        ...(accountState.account ? accountState.joinOptions() : {}),
        ...online.roomCreateExtras(game, extra, buildDefaultSeatPlan(activeGame().seats)),
        // The room screen toggle sends room_visibility; server room state is source of truth.
        private: false,
      });
      S.notice = '';
      return true;
    } catch (err) {
      S.notice = errorNotice(err?.code, C.T) || C.T('shell.waiting');
      render();
      return false;
    }
  }

  /** Host authority stays server-owned: guests get the same localized errors.
   * @param {object} message
   */
  function lobbyCommand(message) {
    S.notice = '';
    try {
      if (!C.client.send(message)) S.notice = C.T('shell.waiting');
    } catch (err) {
      S.notice = errorNotice(err?.code, C.T);
    }
    render();
  }

  /** Fetch one page of the public list. `after` is the server's opaque cursor
   * into creation order; the empty string asks for the head page (§3 `room_list`).
   * @param {string} [after]
   */
  function browseTables(after = '') {
    if (S.browsePending || S.joinAfter !== null) return;
    S.browsePending = true;
    S.browseSent = false;
    S.browseAfter = after;
    try {
      ensureConnected();
      if (C.client.open) sendTableQuery();
    } catch (err) {
      S.browsePending = false;
      S.notice = errorNotice(err?.code, C.T) || C.T('shell.waiting');
    }
    render();
  }

  /**
   * The query goes out as `room_list` and the answer comes back as `rooms`
   * (Gitea #140: this used to SEND `rooms`, the name of the answer, and the
   * server answered `error unknown_type`). The head page omits `after` rather
   * than sending an empty cursor, matching the wire's `omitempty`.
   */
  function sendTableQuery() {
    if (!S.browsePending || S.browseSent || S.screen !== 'browse') return;
    S.browseSent = true;
    const query = { t: 'room_list', limit: ROOMS_PAGE_LIMIT,
      ...(accountState.account ? accountState.joinOptions() : {}) };
    if (S.browseAfter) query.after = S.browseAfter;
    if (!C.client.send(query)) {
      S.browsePending = false;
      S.notice = C.T('shell.waiting');
      render();
    }
  }

  /**
   * @param {string} game
   */
  function openLeaderboard(game) {
    if (isLocalMode() || !gameAccess(accountState).top10 || !canCreateGame(accountState, game)) return;
    S.leaderboard.origin = S.screen === 'leaderboard' ? S.leaderboard.origin : S.screen === 'home' ? 'home' : 'host';
    S.leaderboard.game = game;
    S.leaderboard.pending = true;
    S.leaderboard.sent = false;
    S.leaderboard.rows = [];
    S.leaderboard.window = [];
    S.leaderboard.me = '';
    S.leaderboard.cachedAt = '';
    S.notice = '';
    go('leaderboard');
    try {
      ensureConnected();
      if (C.client.open) sendLeaderboardQuery();
    } catch (err) {
      S.leaderboard.pending = false;
      S.notice = errorNotice(err?.code, C.T) || C.T('shell.waiting');
      render();
    }
  }

  /** Return to the originating game tile after Close or native Escape. */
  function closeLeaderboard() {
    go(S.leaderboard.origin === 'home' ? 'home' : 'host');
    C.app.querySelector(`[data-act="top10"][data-game="${S.leaderboard.game}"]`)?.focus?.();
  }

  /** leaderboard query is request/response only, never a stream */
  function sendLeaderboardQuery() {
    if (S.screen !== 'leaderboard' || !S.leaderboard.pending || S.leaderboard.sent) return;
    S.leaderboard.sent = true;
    if (!C.client.send({ t: 'req_leaderboard', game: S.leaderboard.game,
      ...(accountState.account && accountState.anonymous ? { anonymous: true } : {}) })) {
      S.leaderboard.pending = false;
      S.notice = C.T('shell.waiting');
      render();
    }
  }

  /** Open the socket once, on the page origin (§1: GET /ws). */
  function ensureConnected() {
    if (C.client.url && C.client.open) return;
    C.client.connect(wsUrl);
  }

  function cancelTVCreate() {
    if (!tvCreateAbort) return;
    tvCreateEpoch += 1;
    const controller = tvCreateAbort;
    const game = tvCreateGame;
    const repaint = S.tvPending && S.screen === 'home' && !disposed;
    tvCreateAbort = null;
    tvCreateGame = null;
    S.tvPending = false;
    controller.abort();
    if (repaint) renderTVCreate(game);
  }

  function renderTVCreate(game) {
    const focused = C.doc.activeElement;
    const inside = Boolean(focused && C.app.contains?.(focused));
    const act = inside ? focused.dataset?.act : null;
    const focusGame = inside ? focused.dataset?.game : null;
    const id = inside ? focused.getAttribute?.('id') : null;
    const href = inside && focused.tagName === 'A' ? focused.getAttribute?.('href') : null;
    const fallback = !focused || focused === C.doc.body || (!inside && focused.isConnected === false);
    render();
    if (C.doc.activeElement && C.doc.activeElement !== C.doc.body) return;
    let target = null;
    if (id) target = [...C.app.querySelectorAll('[id]')].find((node) => node.getAttribute('id') === id);
    if (!target && act) target = [...C.app.querySelectorAll('[data-act]')].find((node) =>
      node.dataset?.act === act && (!focusGame || node.dataset?.game === focusGame));
    if (!target && href) target = [...C.app.querySelectorAll('a[href]')].find((node) => node.getAttribute('href') === href);
    if (!target && fallback) target = C.app.querySelector(`[data-act="tv-game"][data-game="${game}"]`);
    target?.focus?.();
  }

  async function createTVRoom(game) {
    if (S.tvPending || S.quickPlayPending || C.client.pending || C.client.room.code
      || C.client.seat !== null || !['king', 'sueca', 'bridge'].includes(game)) return;
    const epoch = ++tvCreateEpoch;
    const controller = new AbortController();
    tvCreateAbort = controller;
    tvCreateGame = game;
    const current = () => epoch === tvCreateEpoch && !disposed;
    S.tvPending = true;
    S.notice = '';
    renderTVCreate(game);
    try {
      const response = await C.doc.defaultView.fetch('/api/local/tv-room', {
        method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ game }), signal: controller.signal,
      });
      if (!current() || S.screen !== 'home') return;
      if (!response.ok) throw new Error('room unavailable');
      const data = await response.json();
      if (!current() || S.screen !== 'home' || S.quickPlayPending || C.client.pending
        || C.client.room.code || C.client.seat !== null) return;
      const code = parseRoomCode(data?.code);
      if (!code) throw new Error('invalid room');
      S.code = code;
      S.hostGame = game;
      S.tvObserving = true;
      ensureConnected();
      C.client.observe(code);
      go('tv-room');
      C.app.querySelector('[data-act="tv-start"]')?.focus?.();
    } catch {
      if (current() && S.screen === 'home') {
        S.tvObserving = false;
        S.notice = C.T('err.generic');
      }
    } finally {
      if (current()) {
        tvCreateAbort = null;
        tvCreateGame = null;
        S.tvPending = false;
        if (S.screen === 'tv-room') renderLocalRoom();
        else if (S.screen === 'home') renderTVCreate(game);
      }
    }
  }

  async function startTVRoom() {
    const code = parseRoomCode(C.client.room.code);
    if (S.tvPending || !S.tvObserving || !code) return;
    const epoch = tvEpoch;
    S.tvPending = true;
    renderLocalRoom();
    try {
      const response = await C.doc.defaultView.fetch(`/api/local/tv-room/${encodeURIComponent(code)}/start`, { method: 'POST' });
      if (!response.ok) throw new Error('start unavailable');
    } catch {
      if (epoch === tvEpoch) S.notice = C.T('err.generic');
    } finally {
      if (epoch === tvEpoch) {
        S.tvPending = false;
        renderLocalRoom();
      }
    }
  }

  /** join {code} (§3) — persona step comes after seat_assigned. */
  function joinRoom() {
    cancelTVCreate();
    if (accountState.probePending) {
      accountState.afterProbe(joinRoom);
      return;
    }
    readInputs();
    const code = parseRoomCode(S.code);
    if (!code) {
      S.joinAfter = null;
      S.notice = C.T('err.bad_code');
      render();
      return;
    }
    try {
      ensureConnected();
      S.notice = '';
      accountState.bindSeat();
      C.client.join(code, nickForWire(), accountState.account ? accountState.joinOptions() : {});
    } catch (err) {
      const stale = joinFailurePage(err?.code, S.joinAfter);
      if (stale !== null) onError(err);
      else {
        S.joinAfter = null;
        S.notice = errorNotice(err?.code, C.T) || C.T('shell.waiting');
        render();
      }
    }
  }

  /**
   * The `nick` for `create`/`join` (§3 v0.2): the persona in hand, else the
   * persisted one, else a fresh persona that is persisted at once — so the seat
   * the server just gave us is named from the first frame. `resume` never
   * re-sends it: the token keeps the name server-side (§3).
   * @returns {string} the display name to send ('' ⇒ no field)
   */
  function nickForWire() {
    const p = S.persona || personaStore.get() || personaForWire();
    S.persona = S.persona || p;
    return (p && p.name) || '';
  }

  /** @returns {{name: string, color: number, glyph: number}} a fresh, stored persona */
  function personaForWire() {
    const fresh = starterPersona();
    personaStore.set(fresh);
    return fresh;
  }

  /** leave {} (§3): release the seat and go home (the nick stays stored, D4). */
  function leaveRoom({ skipLeave = false, skipConfirm = false } = {}) {
    if (!skipConfirm && !S.tvObserving && needsLeaveConfirmation(C.client.room.seats)) {
      const win = C.doc.defaultView;
      if (!win || !win.confirm(`${C.T('shell.leave')} · ${C.T('shell.confirm')}?`)) return false;
    }
    // A response for a match we have left must not open a stale share intent.
    online.cancelShare();
    tvEpoch += 1;
    // Suppress synchronous FSM routing while leave/close release the seat.
    S.leaving = true;
    accountState.leaveSeat(); // #39: the box can move this account again
    try {
      if (!skipLeave && C.client.seat !== null) C.client.leave();
    } catch { /* disconnected seats still need a local teardown */ }
    C.client.close(); // cancel auto-resume and ignore late frames from this game
    C.client.clearEndgame();
    C.client.watching = false;
    const reset = leaveReset();
    Object.assign(C.client, reset.client);
    C.client.room = { code: '', game: '', seats: [], names: null };
    Object.assign(S, reset.shell);
    S.tvObserving = S.tvSelect = S.tvPending = S.tvFailed = false;
    S.tableNameDraft = S.pendingTableName = null;
    S.playAsDraft = S.acceptedPlayAs = S.pendingPlayAs = null;
    S.persona = personaStore.get(); // leaving never erases the confirmed nick
    go('home'); // existing unmountTable owns listeners, HUD and table node
    return true;
  }

  /**
   * FSM → screen mapping (shell-v0 lifecycle).
   * @param {string} next
   */
  function onStateChange(next) {
    if (S.leaving) return;
    // A lost reply must not permanently block a retry after resume. Keep the
    // draft; only a matching authoritative response can clear it.
    if (next === STATES.DISCONNECTED) S.pendingPlayAs = S.pendingTableName = null;
    if (next === STATES.PLAYING) go('playing');
    else if (next === STATES.LOBBY && S.tvObserving && C.client.room.code) go('tv-room');
    else if (next === STATES.SEAT && (['home', 'join', 'host', 'browse'].includes(S.screen)
      || online.additionalScreens().includes(S.screen))) {
      if (!S.persona) S.personaReturn = 'room';
      go(S.persona ? 'room' : 'persona');
    } else if (next === STATES.LOBBY && S.screen === 'room' && C.client.seat === null) {
      go('join');
    } else {
      renderConn();
      if (S.screen === 'room') render();
    }
  }

  /** Server details stay off-screen; notices use only signed catalog copy.
   * @param {{code?: string}} msg
   */
  function onError(msg) {
    S.quickPlayPending = null;
    if (S.tvFailed && msg?.why !== 'bot_driver_failed') return;
    S.pendingPlayAs = null;
    S.pendingTableName = null;
    if (S.botPicker?.pending) {
      S.botPicker.pending = false;
      S.botPicker.failed = true;
    }
    // #71: `no_room` while roomGone is set is not a join typo — the table we
    // played in was destroyed while our socket was down. Say the honest thing
    // and pull the dead table off the screen instead of retry-storming it.
    if (msg?.code === 'no_room' && C.client.roomGone) {
      S.joinAfter = null;
      S.browsePending = false;
      accountState.leaveSeat();
      // A lost waiting room needs the same explicit re-entry as a lost game.
      go('join');
      S.notice = C.T('shell.room_gone');
      render();
      renderConn();
      return;
    }
    clearTableNoticeTimer();
    S.notice = errorNotice(msg?.code, C.T);
    if (msg?.why === 'storage_capacity') S.notice = C.T('storage.capacity');
    if (msg?.why === 'bot_driver_failed') {
      if (S.tvObserving && S.screen === 'playing') {
        S.tvFailed = true;
        go('tv-room');
      }
      S.notice = C.T('err.generic');
    }
    S.notice = features.competitionNotice(msg, S, C.T) ?? S.notice;
    const stale = joinFailurePage(msg?.code, S.joinAfter);
    S.joinAfter = null;
    S.browsePending = false;
    if (stale !== null && S.screen === 'browse') {
      S.staleList = true;
      // Refresh stale data without replacing this wire code's localized notice.
      browseTables(stale);
    } else {
      render();
      if (S.screen === 'playing' && S.notice && msg?.why !== 'bot_driver_failed') scheduleTableNoticeClear();
    }
  }

  // Measure the rendered bar, including safe area and live text scaling.
  const header = C.doc.querySelector?.('header.appbar');
  function measureAppbar() {
    const rect = header?.getBoundingClientRect?.();
    const bottom = rect?.bottom ?? 0;
    C.doc.documentElement.style.setProperty('--appbar-bottom', `${Math.max(0, bottom)}px`);
  }
  let stopViewport;
  function watchViewport(host) {
    stopViewport?.();
    stopViewport = observePlayViewport(C.doc, host, view => {
      measureAppbar();
      const style = C.doc.documentElement.style;
      for (const [side, value] of Object.entries({ top: view.top, left: view.left,
        bottom: view.layoutHeight - view.bottom, right: view.layoutWidth - view.right })) {
        style.setProperty(`--visible-${side}`, `${value}px`);
      }
      if (S.screen !== 'playing' || !host || !view.usableWidth || !view.usableHeight) return;
      syncCompactTable();
      if (S.tableRef?.refit) S.tableRef.refit(view);
      else online.fitExtra?.();
    });
  }
  watchViewport(null);
  // A long room can scroll the non-sticky header partly or fully offscreen.
  C.doc.defaultView?.addEventListener?.('scroll', measureAppbar, { passive: true });
  C.doc.defaultView?.addEventListener?.('online', () => {
    if (['room', 'tv-room'].includes(S.screen) && isLocalMode()) void fetchHome();
  });
  measureAppbar();

  // listeners
  C.gear.addEventListener('click', openSettings);
  online.installAuthListeners();
  C.doc.addEventListener('keydown', (ev) => {
    listOverlayKeydown(ev);
    if (ev.key === 'Tab' && S.botPicker) {
      // Native dialogs can put focus on the document at the wrap boundary.
      // Keep both directions inside the sheet, including its scroll region.
      const dialog = C.doc.getElementById('bot-picker');
      const stops = [...(dialog?.querySelectorAll('button:not([disabled]), [tabindex="0"]') || [])];
      const first = stops[0];
      const last = stops.at(-1);
      if (stops.length && (!dialog.contains(C.doc.activeElement) ||
        (ev.shiftKey ? C.doc.activeElement === first : C.doc.activeElement === last))) {
        ev.preventDefault();
        (ev.shiftKey ? last : first).focus();
      }
    }
    if (online.handleExtraKey(ev)) return;
    if (online.handleOnlineKey(ev)) return;
    if (ev.key === 'Escape' && S.botPicker) {
      ev.preventDefault();
      closeBotPicker();
      return;
    }
    if (ev.key === 'Escape' && S.lobbyHelpOpen) {
      ev.preventDefault();
      closeLobbyHelp();
      return;
    }
    if (ev.key === 'Escape' && settingsOpen()) {
      ev.preventDefault();
      closeSettings();
    }
    // The mounted HUD owns its own Escape listener (one dismissal per key).
  });
  const ov = C.doc.getElementById('ov');
  if (ov) {
    ov.addEventListener('click', (ev) => {
      if (ev.target === ov) closeSettings(); // backdrop click (settings §1)
    });
  }
  C.doc.body.addEventListener('click', onClick);
  online.attachShareEvents();
  C.doc.body.addEventListener('input', (ev) => {
    if (ev.target?.id === 'lan-interface' && isLocalMode()
      && homeData?.lan_urls?.includes(ev.target.value)) {
      S.lanInterface = ev.target.value;
      render();
      return;
    }
    if (online.handleExtraInput(ev)) return;
    if (online.handleOnlineInput(ev)) return;
    if (S.screen !== 'room') return;
    if (ev.target?.id === 'fTableName') S.tableNameDraft = ev.target.value;
    if (ev.target?.id === 'fPlayAs') {
      S.playAsDraft = ev.target.value;
      const banner = C.app.querySelector('.room-ranked-banner');
      if (banner) {
        banner.textContent = rankedLabel(S.playAsDraft);
        banner.setAttribute('data-ranked', String(roomRanked(S.playAsDraft)));
      }
    }
  });
  C.settings.onChange((snapshot) => applySettings(snapshot));
  C.client.onState(onStateChange);
  C.client.on('room', () => {
    if (S.quickPlayPending && C.client.room.game === S.quickPlayPending && C.client.room.code) {
      S.quickPlayPending = null;
      C.client.send({ t: 'room_start' });
    }
    if (S.pendingTableName !== null && C.client.room.name === S.pendingTableName) {
      if (S.tableNameDraft === S.pendingTableName) S.tableNameDraft = null;
      S.pendingTableName = null;
    }
    if (C.client.room.code) S.code = C.client.room.code;
    if (S.screen === 'tv-room') renderLocalRoom();
    else if (S.screen === 'room' || S.screen === 'playing') render();
    else renderConn();
  });
  C.client.on('seat_assigned', (msg) => {
    // S3b prefill: the persisted persona (the nick we just sent), not a re-roll.
    if (!S.persona) S.persona = personaStore.get() || starterPersona();
    if (S.pendingPlayAs && typeof msg.nick === 'string' && msg.nick) {
      S.acceptedPlayAs = msg.nick;
      if (msg.anonymous === true) S.persona = personaStore.set({ ...S.persona, name: msg.nick });
      if (S.playAsDraft === S.pendingPlayAs.nick) S.playAsDraft = null;
      S.pendingPlayAs = null;
    }
    if (S.screen === 'room' || S.screen === 'playing') render();
  });
  features.attachCompetitionEvents({ C, S, render });
  C.client.on('open', () => {
    features.competitionOpen(C, S);
    sendTableQuery();
    sendLeaderboardQuery();
    renderConn(); // #71: a healed socket stops the pill from lying "Reconnecting"
  });
  /**
   * The answer to `room_list` (§4 `rooms`): `{rooms:[…], next?}`. The wire has
   * no offset and no total, so the cursor of OUR pending request is what tells
   * this answer which page it replaces. A frame with no usable row list ends
   * the request instead of leaving the screen frozen "waiting".
   */
  C.client.on('rooms', (msg) => {
    if (S.screen !== 'browse' || !S.browsePending) return;
    if (!Array.isArray(msg.rooms)) {
      S.browsePending = false;
      render();
      return;
    }
    const previousCodes = new Set(S.tables.rooms.map((room) => room.code));
    const appending = !S.tables.pages.some((page) => page.after === S.browseAfter);
    S.tables = mergeRoomsPage(S.tables, { after: S.browseAfter, rooms: msg.rooms, next: msg.next });
    S.browsePending = false;
    render();
    // Replacing innerHTML must not strand keyboard users at the document body.
    const firstNew = appending && S.tables.rooms.find((room) => !previousCodes.has(room.code));
    const target = firstNew
      ? [...C.app.querySelectorAll('[data-act="join-table"]')].find((el) => el.dataset.code === firstNew.code)
      : C.app.querySelector('[data-act="refresh-tables"]');
    target?.focus();
  });
  C.client.on('close', () => {
    if (C.client.seat === null && S.quickPlayPending) {
      S.quickPlayPending = null;
      if (C.client.pending?.t === 'room_create') C.client.pending = null;
      if (S.screen === 'home') renderTVCreate();
    }
    if (S.tvObserving && !S.leaving) {
      leaveRoom({ skipLeave: true, skipConfirm: true });
      S.notice = C.T('err.generic');
      render();
      return;
    }
    if (S.botPicker) {
      S.botPicker.pending = false;
      S.botPicker.failed = true;
      S.botPicker.bots = [];
      render();
    }
    renderConn(); // #71: the pill reflects transport truth, not just the FSM
    if (!S.browsePending && S.joinAfter === null) return;
    S.browsePending = false;
    S.joinAfter = null;
    S.leaderboard.pending = false;
    S.leaderboard.sent = false;
    S.notice = C.T('shell.waiting');
    render();
  });
  C.client.on('bots', (msg) => {
    const picker = S.botPicker;
    if (!picker || !picker.pending || S.screen !== 'room' || msg?.game !== picker.game ||
      C.client.room.code !== picker.code || !pickerSeatAvailable(picker.seat)) return;
    picker.pending = false;
    picker.failed = !Array.isArray(msg.bots);
    picker.bots = Array.isArray(msg.bots)
      ? msg.bots.filter((bot) => bot && botDifficulties(picker.game).includes(bot.difficulty)) : [];
    render();
  });
  C.client.on('leaderboard', (msg) => {
    if (S.screen !== 'leaderboard' || !msg || msg.game !== S.leaderboard.game || !Array.isArray(msg.rows)) return;
    S.leaderboard.pending = false;
    S.leaderboard.rows = msg.rows.slice(0, 10);
    // #347: a viewer can own ranked bots without a personal human rating.
    S.leaderboard.me = typeof msg.me === 'string' ? msg.me : '';
    S.leaderboard.cachedAt = typeof msg.cached_at === 'string' ? msg.cached_at : '';
    S.leaderboard.window = Array.isArray(msg.window) ? msg.window : [];
    render();
  });
  C.client.on('state', (msg) => {
    renderConn();
    if (!S.leaving && C.client.seat !== null && msg?.phase === 'lobby' && S.screen !== 'playing') {
      if (!S.persona) S.personaReturn = 'room';
      go(S.persona ? 'room' : 'persona');
    }
  });
  for (const type of ['hand_started', 'hand_over', 'hand_ended', 'game_over', 'rematch_prompt']) {
    C.client.on(type, () => {
      if (S.screen === 'playing' && S.notice) clearTableNotice();
    });
  }
  for (const type of ['trick_played', 'bid_placed', 'bid_passed', 'auction_curto', 'auction_closed']) {
    C.client.on(type, (msg) => {
      if (S.screen === 'playing' && S.notice && tableNoticeTimer !== null && C.client.seat !== null &&
        [msg?.seat, msg?.owner, msg?.buyer].includes(C.client.seat)) {
        clearTableNotice();
      }
    });
  }
  C.client.on('error', onError);

  online.probeSession();
  applySettings(C.settings.all());
  if (!online.hasPublicExtra()) void fetchHome();
  const callbackURL = new URL(loc.href);
  online.handleAuthCallback(callbackURL);
  if (online.openPublicExtra()) {
    // The optional controller owns its initial screen.
  } else if (S.arrived) go('join');
  else if (!online.handleRoute(callbackURL)) {
    const playGame = parseQuickPlay(loc.search || '');
    if (playGame) {
      callbackURL.searchParams.delete('play');
      const history = (C.win || C.doc.defaultView)?.history;
      history?.replaceState?.(history.state, '', callbackURL.pathname + callbackURL.search + callbackURL.hash);
      void quickPlay(playGame);
    }
  }

  return {
    render,
    go,
    openSettings,
    closeSettings,
    applySettings,
    state: S,
    screens,
    personaStore,
    nickForWire,
    unmount: () => {
      disposed = true; homeEpoch++; clearHomeRetry(); clearTableNoticeTimer(); cancelTVCreate();
      online.dispose();
      stopViewport?.();
      C.doc.defaultView?.removeEventListener?.('scroll', measureAppbar);
      if (compactQuery?.removeEventListener) compactQuery.removeEventListener('change', compactChanged);
      else compactQuery?.removeListener?.(compactChanged);
    },
  };
}

/**
 * The localStorage-shaped object the persona key lives in: an injected one
 * wins (tests, native hosts), else the browser's, else memory-only (node).
 * @param {{storage?: {getItem?: Function, setItem?: Function, removeItem?: Function}}} ctx
 * @returns {{getItem: Function, setItem: Function, removeItem?: Function}|null}
 */
function resolveStorage(ctx) {
  const given = ctx && ctx.storage;
  if (given && typeof given.getItem === 'function' && typeof given.setItem === 'function') return given;
  const g = typeof globalThis === 'object' && globalThis ? globalThis : null;
  const ls = g && g.localStorage;
  if (ls && typeof ls.getItem === 'function' && typeof ls.setItem === 'function') return ls;
  return null;
}

/**
 * Normalize a Location (or an href string) into the pieces the shell needs.
 * @param {Location|string|null|undefined} location
 * @returns {{href: string, origin: string, pathname: string, search: string, hash: string, host: string}}
 */
function normalizeLocation(location) {
  const href = typeof location === 'string' ? location : location && location.href ? location.href : 'http://localhost:8787/';
  const u = new URL(href, 'http://localhost:8787/');
  return { href: u.href, origin: u.origin, pathname: u.pathname, search: u.search, hash: u.hash || '', host: u.host };
}

/**
 * Translate every [data-t] / [data-tt] / [data-al] node in a document
 * (i18n I4 live pass).  [data-al] names the catalog key of an element's
 * accessible name, so the settings sheet keeps no hardcoded aria-label.
 * @param {Document|Element} root
 * @param {(k: string, p?: object) => string} [T]
 */
export function translate(root, T) {
  const doc = root || null;
  if (!doc || typeof doc.querySelectorAll !== 'function') return;
  const t = T || (doc.__T && doc.__T.bind(doc)) || ((k) => k);
  for (const el of doc.querySelectorAll('[data-t]')) {
    // The table publishes these translations on its own reading-time clock.
    // A global locale pass must not replace a sentence before its 1.5s hold.
    if (el.hasAttribute?.('data-state-announcement')) continue;
    let params;
    const raw = el.getAttribute('data-p');
    if (raw) {
      try {
        params = JSON.parse(raw);
      } catch {
        params = undefined;
      }
    }
    el.textContent = t(el.getAttribute('data-t'), params);
  }
  for (const el of doc.querySelectorAll('[data-tt]')) el.setAttribute('title', t(el.getAttribute('data-tt')));
  for (const el of doc.querySelectorAll('[data-al]')) el.setAttribute('aria-label', t(el.getAttribute('data-al')));
}

/**
 * Paint the settings preview's mini-cards with the ornate card art (§3): the
 * static markup carries the card token, the sprite style comes from card-art.mjs
 * so it is build-stamped and identical to a table face.
 * @param {Document|Element} root
 */
export function paintPreviewArt(root) {
  const doc = root || null;
  if (!doc || typeof doc.querySelectorAll !== 'function') return;
  for (const el of doc.querySelectorAll('.pv .mini-card[data-card]')) {
    const style = cardArtStyle(el.getAttribute('data-card'));
    if (style) el.setAttribute('style', style);
  }
}

/** The persona storage key (D4 amended), re-exported for hosts and tests. */
export { PERSONA_KEY };

/** Locales the settings language row offers (endonyms, not translated — §9). */
export const LOCALE_ENDONYMS = SUPPORTED_LOCALES.map((code) => ({
  code,
  label: code === 'pt' ? 'Portugu\u00eas' : 'English',
}));

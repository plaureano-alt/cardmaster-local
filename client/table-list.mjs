// DOM-free public-table paging. Server order is creation order; never sort by code.
//
// Gitea #140 (2026-11-25): this module paged by `{offset,total}` — a shape the
// Go server has never sent. docs/protocol-v0.md §3/§4 and design/lobby-v0.md:45
// agree: `room_list {after?, limit?}` up, `rooms {rooms[], next?}` down. `after`
// is an OPAQUE cursor into the server's creation order and `next` is ABSENT on
// the last page, so the client keeps cursors, never offsets, and never claims a
// total it was not given.

export const ROOMS_PAGE_LIMIT = 50;

/**
 * Fold one `rooms` answer into the paged window (protocol-v0 §4).
 *
 * `page.after` is the cursor WE asked with (`''` = the head page); the wire
 * answer does not echo it, so the caller supplies it. `page.rooms` and
 * `page.next` are the frame verbatim.
 *
 * Rules:
 * - a head answer (`after === ''`) replaces the WHOLE window: the list is live,
 *   a stale cursor into a reordered list would skip or repeat tables;
 * - re-asking a known cursor replaces that page where it stood, so the rendered
 *   list neither jumps nor duplicates;
 * - rows keep server order, dedupe by code, and a `private` row never paints;
 * - `next` is the tail page's cursor, and `''` means the server said stop.
 * @param {{pages?: Array<{after: string, rooms: Array<object>, next: string}>}} state
 * @param {{after?: string, rooms?: unknown, next?: unknown}} page
 * @returns {{pages: Array<object>, rooms: Array<object>, next: string}}
 */
export function mergeRoomsPage(state, page) {
  const after = typeof page.after === 'string' ? page.after : '';
  const rows = (Array.isArray(page.rooms) ? page.rooms : []).filter((room) => room && !room.private);
  const previous = Array.isArray(state.pages) ? state.pages : [];
  const at = previous.findIndex((entry) => entry.after === after);
  const pages = after === '' ? [] : previous.filter((entry) => entry.after !== after);
  pages.splice(at === -1 ? pages.length : at, 0,
    { after, rooms: rows, next: typeof page.next === 'string' ? page.next : '' });
  const seen = new Set();
  const rooms = [];
  for (const entry of pages) {
    for (const room of entry.rooms) {
      if (!seen.has(room.code)) {
        seen.add(room.code);
        rooms.push(room);
      }
    }
  }
  return { pages, rooms, next: pages.at(-1).next };
}

/** Catalog keys only; difficulty bands await orchestrator-authored translations.
 * @param {unknown} difficulty
 * @returns {string}
 */
export function difficultyLabel(difficulty) {
  const keys = new Map([
    ['h0', 'lob.difficulty_easy'], ['h1', 'lob.difficulty_hard'],
    ['bot_gptk', 'bot.gptk_label'], ['bot_gpts', 'bot.gpts_label'],
    ['bot_mestre', 'bot.mestre_label'], ['bot_astrs', 'bot.astrs_label'], ['bot_orla', 'bot.orla_label'],
    ['bot_timoneiro', 'bot.timoneiro_label'], ['bot_almirante', 'bot.almirante_label'],
    ['bot_astrb', 'bot.astrb_label'],
    ['easy', 'lob.difficulty_easy'], ['medium', 'lob.difficulty_medium'],
    ['hard', 'lob.difficulty_hard'],
  ]);
  return keys.get(difficulty) || 'lob.difficulty_unknown';
}

/**
 * Bot identity keys (Paulo 2026-11-23): every bot tier has a public name that
 * is NEVER translated (i18n I4) — h0 is MarvinTheBot, h1 EinsteinTheBot — in
 * full and short forms. Unknown tiers have no name key: callers keep whatever
 * the payload carries.
 * @param {unknown} tier bot tier id, e.g. 'h1' or 'bot_gptk'
 * @param {boolean} [short] strip the Bot/TheBot flourish for in-game chips
 * @returns {string|null} catalog key, or null when the tier is unnamed
 */
export function botNameKey(tier, short = false) {
  const names = new Map([
    ['h0', ['bot.marvin_label', 'bot.marvin_short']],
    ['h1', ['bot.einstein_label', 'bot.einstein_short']],
    ['bot_gptk', ['bot.gptk_label', 'bot.gptk_short']],
    ['bot_gpts', ['bot.gpts_label', 'bot.gpts_short']],
    ['bot_astrs', ['bot.astrs_label', 'bot.astrs_short']],
    ['bot_mestre', ['bot.mestre_label', 'bot.mestre_short']],
    ['bot_astra', ['bot.astra_label', 'bot.astra_short']],
    ['bot_orla', ['bot.orla_label', 'bot.orla_short']],
    ['bot_astrb', ['bot.astrb_label', 'bot.astrb_short']],
    ['bot_timoneiro', ['bot.timoneiro_label', 'bot.timoneiro_short']],
    ['bot_almirante', ['bot.almirante_label', 'bot.almirante_short']],
  ]);
  const pair = names.get(tier);
  return pair ? (short ? pair[1] : pair[0]) : null;
}

/** Scale-based phone name budget: below 0.9, Einstein exceeds the 43px room.
 * Unknown/future tiers keep the shared short-name fallback.
 * @param {unknown} tier seated bot tier
 * @param {number} scale felt's own scale, never a DOM measurement
 * @returns {string|null}
 */
export function chipNameKey(tier, scale) {
  return tier === 'h1' && scale < 0.9 ? 'bot.h1_alias' : botNameKey(tier, true);
}

/** One identity source for chip text, title and the tap detail.
 * @param {Record<string, any>} row roster seat
 * @param {(key: string) => string} T catalog translator
 * @param {number} scale felt scale
 * @param {boolean} compact tight chip rather than desktop
 * @returns {{text: string, title: string}}
 */
export function chipIdentity(row, T, scale = 1, compact = false) {
  if (row.conn !== 'bot') return { text: row.name || '', title: row.name || '' };
  const short = chipNameKey(row.difficulty, scale);
  const full = botNameKey(row.difficulty, false);
  const level = botLevelKey(row.level);
  const rung = level && T ? T(level) : '';
  const name = short && T ? T(short) : row.name || '';
  const publicName = full && T ? T(full) : row.name || '';
  return {
    text: compact || !rung ? name : `(${rung}) ${name}`,
    title: rung ? `${publicName} (${rung})` : publicName,
  };
}

/** The ladder rung word (server-computed rank; 1 = weakest). Translated.
 * @param {unknown} level 1..4 from SeatInfo/LeaderboardEntry
 * @returns {string|null} catalog key, or null for unknown or absent levels
 */
export function botLevelKey(level) {
  const keys = new Map([[1, 'bot.level_dumb'], [2, 'bot.level_easy'], [3, 'bot.level_hard'], [4, 'bot.level_expert']]);
  return keys.get(level) || null;
}

/** Join failures that prove the LIST row was stale (protocol-v0 §5 error codes). */
const STALE_LIST_CODES = ['no_room', 'room_full', 'room_started', 'seat_is_bot', 'seat_taken', 'seat_not_empty'];

/** Only a failed list-originated join can invalidate its source page.
 * The cursor is opaque, so ANY string marks a page the list gave us — including
 * the empty cursor, which is the head page. A non-string means the code was
 * typed by hand and there is no page to re-ask.
 * @param {unknown} code
 * @param {unknown} after
 * @returns {string|null}
 */
export function joinFailurePage(code, after) {
  return typeof after === 'string' && STALE_LIST_CODES.includes(code) ? after : null;
}

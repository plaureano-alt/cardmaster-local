// Public, game-scoped bot selection. Global rank is not the bot ladder rung.
import { seatRatingText } from './local-features.mjs';
import { patchTable } from './table-motion.mjs';
import { botDifficulties } from './room-setup.mjs';

/** Tiers/IDs that a bot seat other than `seat` already holds (#437).
 * Games with fewer than 3 registered bots may repeat, so they exclude nothing.
 * @param {Array<{i: number, conn?: string, bot_slot?: boolean, difficulty?: string}>} seats room roster
 * @param {number} seat the seat being edited (its own pick never excludes itself)
 * @param {string} game
 * @returns {string[]}
 */
export function otherSeatBots(seats, seat, game) {
  if (botDifficulties(game).length < 3) return [];
  return (seats || []).filter((s) => s && s.i !== seat && s.difficulty &&
    (s.bot_slot || s.conn === 'bot')).map((s) => s.difficulty);
}

/** Drop every bot whose difficulty id is already seated elsewhere.
 * @param {Array<{difficulty: string}>} bots
 * @param {ReadonlyArray<string>} [otherSeats]
 */
export function distinctBots(bots, otherSeats = []) {
  const taken = new Set(otherSeats);
  return bots.filter((bot) => bot.botId != null || !taken.has(bot.difficulty));
}

/** Pick `count` random, pairwise-distinct tiers of a game, skipping `taken`.
 * Never returns a repeat; fewer than `count` come back when the pool runs dry.
 * @param {string} game
 * @param {number} count
 * @param {ReadonlyArray<string>} [taken]
 * @param {() => number} [random]
 * @returns {string[]}
 */
export function randomDistinctBots(game, count, taken = [], random = Math.random) {
  const pool = distinctBots(botDifficulties(game).map((difficulty) => ({ difficulty })), taken)
    .map((bot) => bot.difficulty);
  const out = [];
  while (out.length < count && pool.length) out.push(pool.splice(Math.floor(random() * pool.length), 1)[0]);
  return out;
}

/** Reconcile room setup in place, retaining sibling slots, inputs and modal focus. */
export function patchRoomSetup(host, markup) {
  const source = host.cloneNode(false);
  source.innerHTML = markup;
  const liveDialog = host.querySelector('#bot-picker');
  if (liveDialog?.hasAttribute('open')) source.querySelector('#bot-picker')?.setAttribute('open', '');
  patchTable(host, source);
  // The retained panel must be at rest during setup interactions. Otherwise
  // its initial 6px rise keeps moving every slot even though no box resized.
  // Finish only the shell entrance, never animations inside the picker/slots.
  for (const animation of host.querySelector('.panel')?.getAnimations?.() || []) {
    if (animation.animationName === 'rise' || animation.animationName === 'fade') animation.finish();
  }
}

import { listOverlayMarkup } from './list-overlay.mjs';
import { botLevelKey, botNameKey, difficultyLabel } from './table-list.mjs';
import { seatIdentitySVG } from './seat-icons.mjs';

/** Stable King setup primary: only the combined header determines its width.
 * Content rows reserve two lines each, including when the slot is empty.
 * @param {{seat: number, selected: boolean, difficulty: string, level?: number}} model
 * @param {(key: string, params?: object) => string} T
 * @returns {string}
 */
export function botSlotMarkup({ seat, selected, difficulty, level }, T) {
  const name = selected && difficulty ? T(botNameKey(difficulty) || difficultyLabel(difficulty)) : '';
  const subtext = selected && difficulty ? T(botLevelKey(level) || difficultyLabel(difficulty)) : '';
  const title = T('bot_picker.title', { n: seat + 1 });
  const description = esc([title, name, subtext].filter(Boolean).join(' · '));
  return `<button class="btn ghost bot-slot" type="button" data-act="bot-picker-open" data-seat="${seat}" aria-haspopup="dialog" aria-label="${description}" title="${description}">` +
    `<span class="bot-slot-header"><span class="av seat-identity" data-identity="robot" aria-hidden="true">${seatIdentitySVG('robot')}</span><span>${esc(T('room.seat_bot'))}</span></span>` +
    `<span class="bot-slot-name"${selected ? '' : ' aria-hidden="true"'}>${esc(name) || '&nbsp;'}</span>` +
    `<span class="bot-slot-level"${selected ? '' : ' aria-hidden="true"'}>${esc(subtext) || '&nbsp;'}</span></button>`;
}

const esc = (value) => String(value ?? '').replace(/[&<>"']/g,
  (char) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[char]);

/** Copy and sort by global Top Tables rank; unranked bots follow by name/id.
 * @param {Array<{difficulty: string, name?: string, rank?: number}>} bots
 * @returns {Array<object>}
 */
export function sortBots(bots) {
  const rank = (bot) => Number.isInteger(bot.rank) && bot.rank > 0 ? bot.rank : Infinity;
  return [...bots].sort((a, b) => rank(a) - rank(b) ||
    String(a.name || a.difficulty || a.botId).localeCompare(String(b.name || b.difficulty || b.botId), 'en') ||
    String(a.difficulty ?? a.botId ?? '').localeCompare(String(b.difficulty ?? b.botId ?? ''), 'en'));
}

/** Format public leaderboard values without applying in-game bot hiding.
 * @param {{rating?: number, rank?: number}} bot
 * @returns {{rating: string, rank: string}}
 */
export function botPickerValues(bot) {
  return { rating: seatRatingText({ rating: bot.rating }),
    rank: Number.isInteger(bot.rank) && bot.rank > 0 ? `#${bot.rank}` : '—' };
}

/** Render one modal for the chosen zero-based seat; names/owners are text only.
 * @param {{seat: number, bots: Array<object>, otherSeats?: string[], pending?: boolean, failed?: boolean}} model
 * @param {(key: string, params?: object) => string} T
 * @returns {string}
 */
export function botPickerMarkup({ seat, bots, otherSeats = [], pending = false, failed = false }, T) {
  // The wire carries stable difficulty IDs; use the same public names as Top Tables.
  // Bots seated at other positions are not offered again (#437).
  const namedBots = distinctBots(bots, otherSeats).map((bot) => ({ ...bot,
    name: bot.name || (botNameKey(bot.difficulty) ? T(botNameKey(bot.difficulty)) : bot.difficulty) }));
  const rows = sortBots(namedBots).map((bot) => {
    const values = botPickerValues(bot);
    const identity = bot.botId != null ? `data-bot-id="${esc(bot.botId)}"` : `data-difficulty="${esc(bot.difficulty)}"`;
    return `<tr><td><button class="btn ghost" type="button" data-act="bot-picker-choose" data-seat="${seat}" ${identity}>${esc(bot.name)}</button></td>` +
      `<td>${esc(bot.owner)}</td><td>${esc(values.rating)}</td><td>${esc(values.rank)}</td></tr>`;
  }).join('');
  const body = rows ? `<table class="bot-picker-table"><thead><tr>` +
    ['lb.name', 'bot_picker.owner', 'lb.rating', 'lb.rank'].map((key) => `<th scope="col">${esc(T(key))}</th>`).join('') +
    `</tr></thead><tbody>${rows}</tbody></table>` :
    `<p role="status">${esc(T(pending ? 'shell.waiting' : failed ? 'bot_picker.failed' : 'bot_picker.empty'))}</p>`;
  return listOverlayMarkup({ id: 'bot-picker', title: T('bot_picker.title', { n: seat + 1 }),
    body, busy: pending, closeAct: 'bot-picker-close', closeLabel: T('help.close') });
}

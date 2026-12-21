// Pure create/invite models; the host is always the human in seat zero.
import { parseRoomCode } from './core.mjs';

/** Every bot tier any plugin can seat, including ones we do not offer yet.
 * One bot per game: `bot_gptk` is King's BotGPTK, `bot_gpts` is Sueca's BotGPTS,
 * `bot_astra` is King's BotASTRA, `bot_mestre` is Sueca's BotMestre;
 * `bot_timoneiro`/`bot_almirante`/`bot_astrb` are Bridge's.
 * None of these ids is accepted by another game. */
export const BOT_DIFFICULTIES = Object.freeze(['h0', 'h1', 'bot_gptk', 'bot_gpts', 'bot_astra', 'bot_mestre', 'bot_astrs',
  'bot_timoneiro', 'bot_almirante', 'bot_astrb', 'bot_orla']);

/** Heuristic tiers every game's server plugin can seat. */
const HEURISTIC_TIERS = Object.freeze(['h0', 'h1']);

/** Sueca's measured active ladder, weakest first (#502). */
const SUECA_TIERS = Object.freeze(['h1', 'bot_mestre', 'bot_gpts', 'bot_astrs']);

/** King release roster, weakest first; live ratings may reorder the ladder. */
const KING_TIERS = Object.freeze(['h1', 'bot_astra', 'bot_gptk', 'bot_orla']);

/** Bridge's best four measured tiers, weakest first (#158). */
const BRIDGE_TIERS = Object.freeze(['h1', 'bot_timoneiro', 'bot_almirante', 'bot_astrb']);

/** Offered tiers per game.
 *
 * The picker mirrors the server validators (`server/hub/lobby.go`,
 * `cmd/cardmasterd/lobby.go`); both must move together. Difficulty shown to
 * players is the bot's rank in the game's live rating ladder (server-computed),
 * not a static band. Bridge offers its four best measured tiers (#158), while
 * h0 remains available in storage; no BotGPT-family tier is offered.
 *
 * @param {string} game one of 'king' | 'sueca' | 'bridge'
 * @returns {ReadonlyArray<string>}
 */
export function botDifficulties(game) {
  if (game === 'sueca') return SUECA_TIERS;
  if (game === 'king') return KING_TIERS;
  if (game === 'bridge') return BRIDGE_TIERS;
  return HEURISTIC_TIERS;
}

/** Build a default all-human indexed seat plan for a game.
 * @param {number} seats
 * @returns {Array<{seat: number, mode: string}>}
 */
export function buildDefaultSeatPlan(seats) {
  return Array.from({ length: seats }, (_, seat) => ({ seat, mode: 'human' }));
}

/** Clamp table titles to the wire's 40-rune limit before sending.
 * @param {string} name
 * @returns {string} An empty result must display err.bad_name, not be sent.
 */
export function tableName(name) {
  const clean = name.replace(/\p{Cc}/gu, '').trim().replace(/\s+/gu, ' ');
  return Array.from(clean).slice(0, 40).join('').trim();
}

/** The #room=CODE deeplink is both the clipboard and QR payload.
 * @param {string} href
 * @param {string} code
 * @returns {string}
 */
export function inviteURL(href, code) {
  const normalized = parseRoomCode(code);
  if (!normalized) return '';
  const url = new URL(href);
  url.hash = `room=${normalized}`;
  return url.href;
}

/** Build a crawler-visible waiting-room invite. */
export function whatsappInviteURL(href, code, lang) {
  const normalized = parseRoomCode(code);
  if (!normalized) return '';
  const url = new URL('/', href);
  url.searchParams.set('join', normalized);
  url.searchParams.set('lang', lang);
  return url.href;
}

/** WhatsApp share intent with an encoded message. */
export function whatsappShareHref(text) {
  return `https://wa.me/?text=${encodeURIComponent(text)}`;
}

/** Availability depends on connectivity and an interactive navigation API. */
export { whatsappAvailable } from './local-features.mjs';

/** Keep the scanned destination byte-identical to the copied destination.
 * @param {string} href
 * @param {string} code
 * @returns {string}
 */
export function qrPayload(href, code) {
  return inviteURL(href, code);
}

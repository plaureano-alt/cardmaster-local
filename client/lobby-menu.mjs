// DOM-free models shared by the lobby shell and its Node pins.

/** Home entries use native buttons and frozen catalog keys. */
export const HOME_MENU = Object.freeze([
  Object.freeze({ action: 'host', key: 'shell.host_game' }),
  Object.freeze({ action: 'browse', key: 'shell.join_room' }),
]);

/** Lobby-v2: game pick first, setup rows in a fixed top→bottom order. */
export const LOBBY_SETUP_ROWS = Object.freeze(['name', 'identity', 'share', 'seats', 'actions']);

/** Validate a draft without silently retaining the old nick. @param {unknown} value */
export function validateNick(value) {
  if (typeof value !== 'string') return null;
  const name = value.trim();
  return name && !/[\p{Cc}\p{Cf}]/u.test(name) && [...name].length <= 24 ? name : null;
}

/** Bots and disconnected seats never add a second human. @param {Array<{conn: string}>} seats */
export function needsLeaveConfirmation(seats) {
  return seats.filter((seat) => seat.conn === 'human').length > 1;
}

/** Pure reset patches: apply only after the existing leave/disconnect path. */
export function leaveReset() {
  return {
    shell: { code: '', arrived: false, notice: '', leaving: false, quickPlayPending: null },
    client: { seat: null, token: null, pending: null, lastState: null },
  };
}

const ERROR_CODES = new Set([
  'already_in_room', 'bad_name', 'bad_code', 'generic', 'no_room', 'not_host',
  'not_your_turn', 'phase_lobby', 'phase_playing', 'room_full', 'room_started',
  'seat_is_bot', 'seat_not_empty', 'seat_taken', 'seats_not_filled', 'unknown_type', 'version',
  'account_unavailable', 'bad_origin', 'ceremony_expired', 'ceremony_failed',
  'credential_exists', 'credential_not_found', 'invalid_nick', 'last_credential', 'nick_taken', 'unauthenticated',
]);

/** Wire details never reach a notice, even for unknown codes or missing copy.
 * @param {unknown} code
 * @param {(key: string) => string} T
 * @returns {string}
 */
export function errorNotice(code, T) {
  if (!ERROR_CODES.has(code)) return '';
  const key = `err.${code}`;
  const text = T(key);
  return typeof text === 'string' && text !== key && text !== code ? text : '';
}

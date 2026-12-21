// Public identities are resolved from the current frame only; never cache a
// previous room or replay prefix here.

/** Show a public name on demand without changing the reserved seat envelope. */
export function showIdentityDetail(host, doc, seat) {
  let detail = host.querySelector('.seat-identity-popover');
  if (!detail) {
    detail = doc.createElement('div');
    detail.className = 'seat-name-detail seat-identity-popover';
    detail.setAttribute('popover', 'auto');
    host.appendChild(detail);
  }
  detail.textContent = seat.getAttribute('data-identity-name') || seat.getAttribute('aria-label') || '';
  detail.showPopover?.();
}
import { botLevelKey, botNameKey } from './table-list.mjs';

/** Return a valid seat index, or null rather than guessing an unknown seat.
 * @param {unknown} value
 * @param {number} [count]
 * @returns {number|null}
 */
export function seatIndex(value, count = 4) {
  if (typeof value !== 'number' && (typeof value !== 'string' || !value.trim())) return null;
  const seat = Number(value);
  return Number.isInteger(seat) && seat >= 0 && seat < count ? seat : null;
}

/** Resolve absolute seats to public names and localized positional fallbacks.
 * @param {{seats?: Array<Record<string, any>>, names?: Record<string, any>, viewer?: unknown, replay?: boolean, T?: (key: string) => string}} input
 * @returns {Array<{seat: number, full: string, short: string, position: string, known: boolean, source: string, detail: string}>}
 */
export function resolvePlayerIdentities({ seats = [], names = {}, viewer = null, replay = false, T = (key) => key } = {}) {
  const viewingSeat = seatIndex(viewer);
  const text = (value) => value === null || value === undefined ? '' : String(value).trim();
  const translated = (key) => {
    if (!key) return '';
    const value = T(key);
    return value && value !== key ? String(value) : '';
  };
  return Array.from({ length: 4 }, (_, seat) => {
    const row = Array.isArray(seats) ? seats.find((s) => seatIndex(s?.i) === seat) : undefined;
    const hasWire = names && Object.hasOwn(names, seat);
    const wire = hasWire ? text(names[seat]) : '';
    const roster = hasWire ? '' : (text(row?.name) || text(row?.nick));
    const position = viewingSeat !== null
      ? T([(replay ? 'seat.bottom' : 'seat.me'), 'seat.left', 'seat.top', 'seat.right'][(seat - viewingSeat + 4) % 4])
      : T('sueca.player');
    const bot = row?.conn === 'bot' || row?.api_bot === true;
    const key = row?.botNameKey || botNameKey(row?.difficulty);
    const shortKey = row?.botNameKey ? row.botNameKey.replace(/_label$/, '_short') : botNameKey(row?.difficulty, true);
    const tier = bot ? translated(key) : '';
    const full = wire || roster || tier || (bot ? translated('seat.tag_bot') : '') || position;
    const short = wire || roster || !bot ? full : (translated(shortKey) || full);
    const level = bot ? translated(row?.botLevelKey || botLevelKey(row?.level)) : '';
    return { seat, full, short, position, known: Boolean(wire || roster || tier),
      source: wire ? 'names' : roster ? 'roster' : tier ? 'bot' : 'fallback',
      detail: level ? `${full} (${level})` : full };
  });
}

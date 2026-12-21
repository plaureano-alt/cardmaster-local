import { cardLabel } from './table.mjs';

/**
 * Bridge bottom-message presentation (#313, the King/Sueca #305/#324 lifecycle).
 *
 * The temporal state machine (serialized plays, open-ended human prompt, fade,
 * reduced motion, replay dedupe) has ONE owner: `createTurnMessages` in
 * `sueca-turn-message.mjs`.  This module only adds what is Bridge specific:
 *
 *  - who the actor is.  The server's `expected_seat` is the CONTROLLER (the
 *    declarer answers for dummy), so it is the only authority; the auction's
 *    singleton `active_bidders` must agree with it.  A dummy hand's physical
 *    seat is context for the text, never the chooser of the card;
 *  - who a completed move belongs to (`controllerOf`);
 *  - the message markup in the bottom frame, between Leave and Help.
 *
 * Presentation only: no legal state, no timing authority, no private data.
 */

/**
 * @param {unknown} v
 * @returns {boolean} true for a seat number 0-3
 */
function isSeat(v) {
  return Number.isInteger(v) && /** @type {number} */ (v) >= 0 && /** @type {number} */ (v) < 4;
}

/**
 * Seat that physically owes the next card in the play phase, from the public
 * trick only (null when unknown or the trick already holds four cards).
 * @param {Record<string, any>} st protocol.State
 * @returns {number|null}
 */
function physicalSeat(st) {
  const trick = st.trick && typeof st.trick === 'object' ? st.trick : null;
  if (!trick || !Array.isArray(trick.plays) || !isSeat(trick.lead)) return null;
  if (trick.plays.length >= 4) return null;
  return (trick.lead + trick.plays.length) % 4;
}

/**
 * Seat whose controller answers for `seat`: declarer for the dummy hand.
 * @param {Record<string, any>|null|undefined} contract bridge.contract
 * @param {number} seat physical seat
 * @returns {number}
 */
export function controllerOf(contract, seat) {
  const c = contract && typeof contract === 'object' ? contract : null;
  return c && isSeat(c.dummy) && isSeat(c.declarer) && seat === c.dummy ? c.declarer : seat;
}

/**
 * Public actor of a Bridge snapshot, or null when it cannot be proven.
 * Missing, out-of-range, contradictory (auction singleton vs expected seat,
 * dummy hand vs controller) or completed-trick data is unknown, never a guess.
 * Our own legal play is the single honest fallback for the viewer.
 * @param {Record<string, any>|null|undefined} state protocol.State
 * @param {number|null} viewer validated viewer seat, null when unknown
 * @returns {{seat: number, dummy: boolean}|null}
 */
export function bridgeActor(state, viewer) {
  const st = state && typeof state === 'object' ? state : {};
  const expected = isSeat(st.expected_seat) ? st.expected_seat : null;
  if (st.phase === 'auction') {
    const bidders = st.auction && Array.isArray(st.auction.active_bidders) ? st.auction.active_bidders : null;
    const single = bidders && bidders.length === 1 && isSeat(bidders[0]) ? bidders[0] : null;
    if (bidders && bidders.length && single === null) return null;
    if (single !== null && expected !== null && single !== expected) return null;
    const seat = single !== null ? single : expected;
    return seat === null ? null : { seat, dummy: false };
  }
  if (st.phase !== 'playing') return null;
  const bridge = st.bridge && typeof st.bridge === 'object' ? st.bridge : {};
  const contract = bridge.contract && typeof bridge.contract === 'object' ? bridge.contract : null;
  const trick = st.trick && typeof st.trick === 'object' ? st.trick : null;
  if (trick && Array.isArray(trick.plays) && trick.plays.length >= 4) return null;
  const play = st.legal && Array.isArray(st.legal.play) ? st.legal.play : [];
  const seat = expected !== null ? expected : (play.length && isSeat(viewer) ? viewer : null);
  if (seat === null) return null;
  const physical = physicalSeat(st);
  if (physical === null) return { seat, dummy: false };
  if (controllerOf(contract, physical) !== seat) return null;
  return { seat, dummy: physical !== seat };
}

/**
 * Escape text for HTML.
 * @param {unknown} v
 * @returns {string}
 */
function esc(v) {
  return String(v).replace(/[&<>"']/g, (ch) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[ch]));
}

/** Prefix of a lifecycle "card" that carries an auction call instead of a card. */
export const CALL_PREFIX = 'call:';
/** Prefix of a lifecycle "card" played from the dummy hand by its declarer. */
export const DUMMY_PREFIX = 'dummy:';

/**
 * Bottom-frame message region, rendered every time (empty when no message) so
 * the live region exists before the first announcement.
 * @param {{kind: string, seat: number, card?: string, phase: string, id: number,
 *          you?: boolean, dummy?: boolean}|null} msg
 * @param {{T: Function}} C
 * @param {{name: Function, call: Function}} view `name(seat)` public name or '',
 *        `call(token)` display text of an auction call
 * @returns {string}
 */
export function bridgeBottomStatusMarkup(msg, C, view) {
  let text = '';
  if (msg) {
    const who = String(view.name(msg.seat) || '').trim() || C.T('bridge.msg_player');
    const sub = (key, params) => C.T(key).replace(/\{(\w+)\}/g, (_m, k) => String(params[k] ?? ''));
    if (msg.kind === 'played') {
      const token = String(msg.card || '');
      if (token.startsWith(CALL_PREFIX)) {
        // `{b}` is the catalog's documented "bid" slot (status.auction uses it too).
        text = sub('bridge.msg_called', { who, b: view.call(token.split(':').slice(2).join(':')) });
      } else if (token.startsWith(DUMMY_PREFIX)) {
        text = sub('bridge.msg_dummy_played', { who, card: cardLabel(token.slice(DUMMY_PREFIX.length)) });
      } else {
        text = sub('status.notice', { who, card: cardLabel(token) });
      }
    } else if (msg.kind === 'turn') {
      if (msg.you) text = C.T(msg.dummy ? 'bridge.msg_your_turn_dummy' : 'status.your_turn');
      else text = sub(msg.dummy ? 'bridge.msg_turn_of_dummy' : 'sueca.turn_of', { who });
    }
  }
  return `<div class="bridge-bottom-status" data-anchor="bridge-bottom-status" role="status" aria-live="polite">`
    + (msg ? `<span class="bridge-bottom-msg${msg.phase === 'out' ? ' out' : ''}" data-kind="${esc(msg.kind)}"`
      + ` data-seat="${msg.seat}" data-msg="${msg.id}" title="${esc(text)}">${esc(text)}</span>` : '')
    + `</div>`;
}

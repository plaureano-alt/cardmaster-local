// Sueca table text model (Gitea #274): per-seat bot labels and the team
// summary/legend strings. Pure functions, no DOM: the node tests pin them in pt/en.

import { resolvePlayerIdentities, seatIndex } from './player-identity.mjs';

/** Cards each player holds at the start of a hand. */
export const HAND_SIZE = 10;
/** Most diamonds a team strip shows; the exact count lives in the tooltip. */
export const DIAMOND_CAP = 4;
/** Card points a team needs to win a hand (more than half of 120). */
export const POINTS_TO_WIN = 61;

/**
 * @param {unknown} value
 * @param {number} fallback
 * @returns {number}
 */
function num(value, fallback = 0) {
  return Number.isFinite(Number(value)) ? Number(value) : fallback;
}

/** Relative-position catalog keys, indexed by (seat - you) mod 4: clockwise ring. */
const RELATIVE_KEYS = Object.freeze(['seat.me', 'seat.left', 'seat.top', 'seat.right']);

/**
 * Validated viewer seat. Missing, null, blank, fractional or out-of-range values
 * are "unknown" (null): `Number(null) === 0` must never pass for seat 0.
 * @param {unknown} raw
 * @param {number} [count] seats at the table
 * @returns {number|null}
 */
export function viewerSeat(raw, count = 4) {
  return seatIndex(raw, count);
}

/**
 * Localized You/Left/Top/Right of a seat relative to the viewer; '' when the
 * viewer is unknown (never guessed) or the table is not the 4-seat ring.
 * @param {number} seat
 * @param {unknown} you viewer seat
 * @param {(key: string) => string} T catalog translator
 * @param {number} [count]
 * @returns {string}
 */
export function relativeSeatName(seat, you, T, count = 4) {
  const me = viewerSeat(you, count);
  if (me === null || count !== 4) return '';
  return T(RELATIVE_KEYS[(((seat - me) % count) + count) % count]);
}

/**
 * Single Sueca identity resolver. `label` is the visible text: the public name
 * (or approved bot alias + rung); a viewer-relative You/Left/Top/Right only
 * where the name is missing or several seats would read identically; never a
 * seat number. `detail` is the full identity for the accessible name. An
 * unknown viewer gets a neutral "Player" for missing names, never a guess.
 * Label only: the roster/identity data is untouched.
 * @param {Array<Record<string, any>>} seats room roster
 * @param {Record<string, any>} names public names map
 * @param {(key: string) => string} T catalog translator
 * @param {number} [count] seats at the table
 * @param {unknown} [you] viewer seat (unknown when invalid/absent)
 * @returns {Array<{label: string, detail: string, rel: string}>}
 */
export function seatIdentities(seats, names, T, count = 4, you = null) {
  const viewer = viewerSeat(you, count);
  const ids = resolvePlayerIdentities({ seats, names, viewer, T });
  return ids.slice(0, count).map((identity, seat) => {
    const rel = relativeSeatName(seat, viewer, T, count);
    const twins = ids.filter((other) => other.full === identity.full).length > 1;
    return {
      label: rel && twins && identity.known ? `${rel} · ${identity.full}` : identity.full,
      detail: rel && identity.known ? `${rel} · ${identity.detail}` : identity.detail,
      rel,
      known: identity.known,
    };
  });
}

/**
 * Visible display label of every seat (see seatIdentities).
 * @param {Array<Record<string, any>>} seats room roster
 * @param {Record<string, any>} names public names map
 * @param {(key: string) => string} T catalog translator
 * @param {number} [count] seats at the table
 * @param {unknown} [you] viewer seat
 * @returns {string[]}
 */
export function seatLabels(seats, names, T, count = 4, you = null) {
  return seatIdentities(seats, names, T, count, you).map((i) => i.label);
}

/**
 * Cards still held by a seat, from public state only: ten minus finished
 * tricks minus the card it already has on the table. Zero outside play.
 * @param {string} phase
 * @param {number} finishedTricks tricks completed this hand
 * @param {boolean} onTable whether the seat has a card in the current trick
 * @returns {number}
 */
export function cardsLeft(phase, finishedTricks, onTable) {
  if (phase !== 'playing') return 0;
  return Math.max(0, HAND_SIZE - Math.max(0, finishedTricks) - (onTable ? 1 : 0));
}

/**
 * Viewer-relative team label (#216): "Us"/"Them" (Nós/Eles) for a known viewer,
 * the absolute team name only while the viewer is unknown (never guessed).
 * @param {(key: string, params?: Record<string, unknown>) => string} T
 * @param {number} team absolute team 0|1
 * @param {number|null|undefined} viewer viewer seat
 * @returns {string}
 */
export function teamLabel(T, team, viewer) {
  const me = viewerSeat(viewer);
  if (me === null) return T(team === 0 ? 'sueca.team_even' : 'sueca.team_odd');
  return T(team === me % 2 ? 'sueca.us' : 'sueca.them');
}

/**
 * Authoritative cumulative match risks per team (#196/#215); unavailable
 * values remain null, never inferred from tricks.
 * @param {unknown} raw wire `risks_total`
 * @returns {[number|null, number|null]}
 */
export function parseRisks(raw) {
  const n = (v) => v === null || v === undefined || v === '' || !Number.isFinite(Number(v))
    ? null : Math.max(0, Math.floor(Number(v)));
  return Array.isArray(raw) && raw.length === 2 ? [n(raw[0]), n(raw[1])] : [null, null];
}

/**
 * Tooltip / accessible name of one team strip cell.
 * @param {(key: string, params?: Record<string, unknown>) => string} T
 * @param {number} team 0 or 1
 * @param {number} tricks tricks won this hand (uncapped)
 * @param {number|null} points card points won, null when the server did not send them
 * @param {number|null} [viewer] viewer seat (labels turn viewer-relative)
 * @returns {string}
 */
export function teamTitle(T, team, tricks, points, viewer = null) {
  const name = teamLabel(T, team, viewer);
  const tail = points === null || points === undefined
    ? T('sueca.team_tip_tricks', { n: tricks })
    : T('sueca.team_tip', { n: tricks, p: points });
  return `${name}: ${tail}`;
}

/**
 * Visible one-line legend under the strip.
 * @param {(key: string, params?: Record<string, unknown>) => string} T
 * @returns {string}
 */
export function legendText(T) {
  return T('sueca.legend');
}

/** Points at which a team's score turns from default to the warning colour. */
export const POINTS_WARN = POINTS_TO_WIN - 1;

/**
 * Shared score display rule (strip + felt Score box, Paulo 04-12): points only
 * (no "/61"); missing points read 0; 60 is `warn` (yellow); a team at
 * >= POINTS_TO_WIN is `win` (green) and the other `lose` (red) only when exactly
 * one team reached it. If both reached it (impossible with 120 points) nothing
 * is coloured: never guessed, escalated.
 * @param {unknown} points this team's card points (null/undefined => 0)
 * @param {unknown} other the other team's card points
 * @returns {{text: string, value: number, state: ''|'warn'|'win'|'lose', cls: string}}
 */
export function pointsDisplay(points, other) {
  const value = Math.max(0, num(points, 0));
  const rival = Math.max(0, num(other, 0));
  let state = '';
  if (value >= POINTS_TO_WIN) state = rival >= POINTS_TO_WIN ? '' : 'win';
  else if (rival >= POINTS_TO_WIN) state = 'lose';
  else if (value >= POINTS_WARN) state = 'warn';
  return { text: String(value), value, state, cls: state ? ` sueca-pts--${state}` : '' };
}

/**
 * Card points per team from the optional wire field `card_points: [t0, t1]`.
 * @param {unknown} raw
 * @returns {[number, number]|null}
 */
export function parseCardPoints(raw) {
  if (!Array.isArray(raw) || raw.length < 2) return null;
  return [Math.max(0, num(raw[0], 0)), Math.max(0, num(raw[1], 0))];
}

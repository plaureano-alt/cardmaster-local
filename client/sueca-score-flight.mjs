// Sueca earned-points receipts (Gitea #323).
//
// Presentation only. The authoritative team totals stay in the snapshot
// (`card_points`) and are painted by the table straight from it; this module
// only decides, from two SUCCESSIVE valid snapshots, whether one observed
// `trick_won` event earned a known amount, and where that label should fly.
// It never sums card ranks, never invents a zero when points are unavailable
// and never settles match risks (those stay in the inline score furniture).

import { motionTokens } from './table-motion.mjs';

/** Visible flight time of the earned-points label. */
export const SCORE_FLIGHT_MS = 832;
/** How long the target keeps its arrival cue. */
export const SCORE_ARRIVE_MS = 450;

const num = (value) => (typeof value === 'number' && Number.isFinite(value) ? value : null);

/**
 * Finished tricks of a snapshot's `tricks_won` map (null when not a map).
 * @param {unknown} tricksWon
 * @returns {number|null}
 */
export function finishedTricks(tricksWon) {
  if (!tricksWon || typeof tricksWon !== 'object') return null;
  let sum = 0;
  for (const value of Object.values(tricksWon)) {
    const n = num(Number(value));
    if (n === null) return null;
    sum += n;
  }
  return sum;
}

/**
 * Pairs each observed completed trick with the snapshot that follows it.
 * A receipt needs: a watched `trick_won` for team T, then a snapshot of the
 * same hand with exactly one more finished trick whose totals moved only for T
 * (or not at all: a genuine zero). Anything else (first snapshot, reconnect,
 * reset, skipped/coalesced tricks, malformed points, mismatching team) just
 * re-baselines: the display already shows the snapshot, no amount is inferred.
 * @returns {{reset: () => void, won: (seat: number, from?: object|null) => void,
 *   observe: (points: [number, number]|null, hand: unknown, finished: number|null) =>
 *   Array<{id: number, team: number, seat: number, delta: number, from: object|null}>}}
 */
export function createScoreReceipts() {
  let base = null; // {points: [a, b], hand, finished}
  let pending = [];
  let ids = 0;
  const reset = () => { base = null; pending = []; };
  return {
    reset,
    won(seat, from = null) {
      if (!Number.isInteger(seat) || seat < 0 || seat > 3) return;
      pending.push({ id: ++ids, seat, team: seat % 2, from });
    },
    observe(points, hand, finished) {
      const valid = Array.isArray(points) && points.length >= 2 && num(points[0]) !== null && num(points[1]) !== null
        && finished !== null && finished !== undefined;
      if (!valid) { reset(); return []; }
      const next = { points: [points[0], points[1]], hand, finished };
      if (!base || base.hand !== hand || next.points.some((p, i) => p < base.points[i]) || finished < base.finished) {
        base = next;
        pending = [];
        return [];
      }
      if (finished === base.finished) {
        // Repeated snapshot of the same trick count: nothing earned, nothing consumed.
        if (next.points[0] !== base.points[0] || next.points[1] !== base.points[1]) { base = next; pending = []; }
        return [];
      }
      const previous = base;
      base = next;
      const queue = pending;
      pending = [];
      if (finished !== previous.finished + 1 || queue.length !== 1) return []; // coalesced / unmatched
      const [event] = queue;
      const deltas = next.points.map((p, i) => p - previous.points[i]);
      const other = deltas[1 - event.team];
      if (other !== 0 || deltas[event.team] < 0) return [];
      return [{ id: event.id, team: event.team, seat: event.seat, delta: deltas[event.team], from: event.from }];
    },
  };
}

/**
 * Viewer-relative label: "Us"/"Them" when the viewer is known, team names otherwise.
 * @param {number} team absolute team 0|1
 * @param {number|null} viewer
 * @param {Function} T
 * @returns {string}
 */
export function receiptWho(team, viewer, T) {
  if (viewer === null || viewer === undefined || !Number.isInteger(viewer)) {
    return T(team === 0 ? 'sueca.team_even' : 'sueca.team_odd');
  }
  return T(team === viewer % 2 ? 'sueca.us' : 'sueca.them');
}

/**
 * Accessible sentence of one receipt (also the reduced-motion presentation).
 * Zero is a neutral cue, never an earned number.
 * @param {{team: number, delta: number}} receipt
 * @param {number|null} viewer
 * @param {Function} T
 * @returns {string}
 */
export function receiptAnnouncement(receipt, viewer, T) {
  const who = receiptWho(receipt.team, viewer, T);
  return receipt.delta > 0 ? T('sueca.score_earned', { who, n: receipt.delta }) : T('sueca.score_none', { who });
}

const visible = (el) => {
  const r = el?.getBoundingClientRect?.();
  return r && r.width > 0 && r.height > 0 ? r : null;
};

function measuredScoreTarget(host, team) {
  const element = host.querySelector?.(`.sueca-ft-score .sueca-ft-row[data-team="${team}"] .sueca-pts`);
  const rect = visible(element);
  return rect ? { element, rect } : null;
}

/**
 * The visible score element of an absolute team: the in-felt Score row when
 * shown, including the compact score icon. Keyed by team, never by position.
 * @param {Element} host
 * @param {number} team
 * @returns {Element|null}
 */
export function scoreTarget(host, team) {
  return measuredScoreTarget(host, team)?.element ?? null;
}

/**
 * Fly a "+N" label from the won trick to the team's score element.
 * Returns the animation (null when there is nothing honest to animate).
 * @param {{doc: Document, host: Element, later: Function, clearLater: Function, onDone?: Function}} env
 * @param {{team: number, delta: number, from: object|null}} receipt
 * @returns {{cancel: () => void, animation: object}|null}
 */
export function flyReceipt(env, receipt) {
  const { doc, host, later } = env;
  const from = receipt.from;
  if (receipt.delta <= 0 || !from || !doc?.createElement || !doc.body?.append) return null;
  const measured = measuredScoreTarget(host, receipt.team);
  if (!measured) return null;
  const { element: target, rect: to } = measured;
  const el = doc.createElement('div');
  el.className = 'sueca-score-receipt';
  el.setAttribute('data-team', String(receipt.team));
  el.setAttribute('aria-hidden', 'true');
  el.textContent = `+${receipt.delta}`;
  doc.body.append(el);
  const at = (rect) => ({ x: rect.left + rect.width / 2, y: rect.top + rect.height / 2 });
  const a = at(from);
  const b = at(to);
  const pose = (p, scale) => `translate(${p.x}px, ${p.y}px) translate(-50%, -50%) scale(${scale})`;
  const timing = motionTokens(host, SCORE_FLIGHT_MS);
  const animation = el.animate?.([
    { transform: pose(a, 1.15), opacity: 0 },
    { transform: pose(a, 1.15), opacity: 1, offset: .15 },
    { transform: pose(b, 1), opacity: 1, offset: .9 },
    { transform: pose(b, .9), opacity: 0 },
  ], { ...timing, fill: 'forwards' });
  if (!animation) { el.remove(); return null; }
  let done = false;
  let timer = null;
  const finish = () => {
    if (done) return;
    done = true;
    env.clearLater?.(timer);
    el.remove();
    env.onDone?.();
    target.classList?.add('sueca-pts-arrived');
    later(() => target.classList?.remove('sueca-pts-arrived'), SCORE_ARRIVE_MS);
  };
  const cancel = () => {
    if (done) return;
    done = true;
    env.clearLater?.(timer);
    el.remove();
    env.onDone?.();
  };
  animation.onfinish = finish;
  animation.oncancel = cancel;
  // Watchdog: a flight that never reports back must not hang on screen.
  timer = later(finish, timing.duration + 250);
  return { animation, cancel: () => { try { animation.cancel?.(); } catch { /* already gone */ } finally { cancel(); } } };
}

// Sueca in-felt furniture (Gitea #318): Last trick (left) and Score (right) as a
// matched pair. This module only maps already-authoritative data to a
// viewer-relative view and renders markup; it owns no second history or score
// source and no rules. Geometry comes from `furnitureLayout` (sueca-geometry).

import { slotForSeat } from './layout.mjs';
import { pointsDisplay } from './sueca-labels.mjs';
import { scoreNumber } from './sueca-scores.mjs';
import { rectStyle } from './sueca-geometry.mjs';
import { cardFace } from './table.mjs';

/**
 * @param {unknown} value
 * @returns {string}
 */
function esc(value) {
  return String(value ?? '')
    .replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;').replace(/'/g, '&#39;');
}

/**
 * Previous-trick view. `known` plays come from an authoritative wire field
 * (`last_trick`) or from plays this client watched complete; anything else
 * after a finished trick is `unavailable` (never an invented quartet), and
 * before the first trick of a hand it is a known `empty`.
 * `lead` and `points` are authoritative only when the wire sent them; a
 * missing value is `null` (unknown), distinct from a known `0` points.
 * @param {{last?: {plays: Array<{seat: number, card: string}>, winner: number, lead?: number|null, points?: number|null}|null, finished: number, phase?: string}} input
 * @returns {{kind: 'plays'|'empty'|'unavailable', plays: Array<{seat: number, card: string}>, winner: number, lead: number|null, points: number|null}}
 */
export function lastTrickView(input) {
  const last = input.last;
  if (last && Array.isArray(last.plays) && last.plays.length === 4) {
    const lead = last.lead === undefined || last.lead === null ? NaN : Number(last.lead);
    const points = last.points === undefined || last.points === null ? NaN : Number(last.points);
    return {
      kind: 'plays',
      plays: last.plays.map((p) => ({ seat: Number(p.seat), card: String(p.card) })),
      winner: Number(last.winner),
      lead: Number.isInteger(lead) && lead >= 0 && lead <= 3 ? lead : null,
      points: Number.isInteger(points) && points >= 0 ? points : null,
    };
  }
  if (input.phase === 'playing' && input.finished === 0) return { kind: 'empty', plays: [], winner: -1, lead: null, points: null };
  return { kind: 'unavailable', plays: [], winner: -1, lead: null, points: null };
}

/**
 * Observer-relative score rows: "Us" is the viewer's team, "Them" the other.
 * ROUND comes from the latest wire history row; TOTAL from live cardPoints.
 * Missing values stay unknown in the model (the display reads zero).
 * @param {{you: number, cardPoints: [number, number]|null, teamRisk?: [number, number]|null, scoresheetRows?: Array<Record<string, any>>}} model
 * @returns {Array<{who: 'us'|'them', team: number, round: number|null, points: number|null, risk: {won: number|null, total: number}|null}>}
 */
export function scoreRows(model) {
  const mine = ((Number(model.you) % 2) + 2) % 2;
  const rows = Array.isArray(model.scoresheetRows) ? model.scoresheetRows : [];
  const latest = rows.length ? rows[rows.length - 1] : null;
  return [['us', mine], ['them', 1 - mine]].map(([who, team]) => {
    const historyTotal = scoreNumber(latest?.risks_total?.[team]);
    const total = scoreNumber(model.teamRisk?.[team]) ?? historyTotal;
    // A reconnect may have live risks but no matching hand history yet. Never
    // fabricate the latest hand's contribution from tricks or stale history.
    const won = total === historyTotal ? scoreNumber(latest?.risks_won?.[team]) : null;
    const risk = total !== null ? { won, total } : null;
    return { who, team, round: scoreNumber(latest?.team_points?.[team]), points: model.cardPoints ? model.cardPoints[team] : null, risk };
  });
}

/** @param {string} token @returns {string} */
function suitOf(token) {
  return String(token || '').toUpperCase().slice(-1);
}

/**
 * @param {Record<string, any>} view
 * @param {{T: Function}} C
 * @param {string[]} labels seat labels
 * @param {number} you viewer seat
 * @returns {string}
 */
function lastTrickBody(view, C, labels, you) {
  if (view.kind !== 'plays') return ''; // title-only box, like the KING last trick; state lives on the box
  const name = (seat) => String(labels[seat] || '');
  const cells = view.plays.map((p) => {
    const slot = slotForSeat(p.seat, you, 4);
    return `<span class="sueca-ft-card slot-${slot}${p.seat === view.winner ? ' won' : ''}${p.seat === view.lead ? ' led' : ''}" data-seat="${p.seat}" data-card="${esc(p.card)}"`
      + ` data-suit="${esc(suitOf(p.card))}" title="${esc(name(p.seat))}">${cardFace(p.card)}</span>`;
  }).join('');
  const unknown = C.T('sueca.unavailable');
  const leadKnown = view.lead !== null;
  const ptsKnown = view.points !== null;
  const leadText = leadKnown ? C.T('sueca.last_led', { who: name(view.lead) }) : `${C.T('sueca.last_led_label')}: ${unknown}`;
  const winText = C.T('sueca.last_won', { who: name(view.winner) });
  const ptsText = ptsKnown ? C.T('sueca.last_points', { n: view.points }) : `${C.T('sueca.last_points_label')}: ${unknown}`;
  const info = `<button type="button" class="sueca-ft-info" popovertarget="sueca-last-info" aria-label="${esc(`${leadText}. ${winText}. ${ptsText}`)}">`
    + `<span class="sueca-ft-lead" data-lead="${leadKnown ? view.lead : 'unknown'}" title="${esc(leadText)}" aria-label="${esc(leadText)}"><i aria-hidden="true">▶</i><b>${leadKnown ? esc(name(view.lead)) : '—'}</b></span>`
    + `<span class="sueca-ft-win" data-winner="${view.winner}" title="${esc(winText)}" aria-label="${esc(winText)}"><i aria-hidden="true">★</i><b>${esc(name(view.winner))}</b></span>`
    + `<span class="sueca-ft-pts" data-points="${ptsKnown ? view.points : 'unknown'}" title="${esc(ptsText)}" aria-label="${esc(ptsText)}"><b>${ptsKnown ? esc(C.T('sueca.last_points_short', { n: view.points })) : '—'}</b></span>`
    + `</button><span id="sueca-last-info" class="seat-name-detail" popover>${esc(leadText)}<br>${esc(winText)}<br>${esc(ptsText)}</span>`;
  return `<span class="sueca-ft-body"><span class="sueca-ft-cross" data-state="plays">${cells}</span>${info}</span>`;
}

/**
 * @param {Array<ReturnType<typeof scoreRows>[number]>} rows
 * @param {{T: Function}} C
 * @returns {string}
 */
export function scoreBody(rows, C) {
  return `<span class="sueca-ft-rows"><span class="sueca-ft-row sueca-ft-head" aria-hidden="true"><span></span><span>${esc(C.T('sueca.score_last'))}</span><span>${esc(C.T('sueca.score_hand'))} /61+</span></span>${rows.map((r) => {
    const name = C.T(`sueca.${r.who}`);
    const other = rows.find((o) => o !== r);
    const shown = pointsDisplay(r.points, other ? other.points : null);
    const pts = `<b class="sueca-pts${shown.cls}" data-points="${shown.value}" data-state="${shown.state || 'default'}" aria-label="${esc(C.T('sueca.score_hand'))}: ${shown.text} /61+">${shown.text}</b>`;
    const round = `<b data-round="${r.round ?? 0}" aria-label="${esc(C.T('sueca.score_last'))}: ${r.round ?? 0}">${r.round ?? 0}</b>`;
    const total = r.risk?.total ?? '—';
    const risk = `<small data-risk="${total}/4">${esc(C.T('sueca.risk_annotation', { a: total, b: 4 }))}</small>`;
    return `<span class="sueca-ft-row" data-who="${r.who}" data-team="${r.team}"><span>${esc(name)}${risk}</span>${round}${pts}</span>`;
  }).join('')}</span>`;
}

/**
 * One furniture box (title + body), identical outer size for both boxes.
 * @param {'trick'|'score'} kind
 * @param {{x: number, y: number, w: number, h: number}} rect
 * @param {string} body
 * @param {{T: Function}} C
 * @param {{popover?: boolean, state?: string}} [opts]
 * @returns {string}
 */
function boxMarkup(kind, rect, body, C, opts = {}) {
  const title = C.T(kind === 'trick' ? 'table.last_trick' : 'table.score_title');
  const role = opts.popover ? ' role="group"' : '';
  const state = opts.state ? ` data-state="${esc(opts.state)}"` : '';
  return `<div class="sueca-ft sueca-ft-${kind}${opts.popover ? ' sueca-ft-pop' : ''}" data-furniture="${kind}"${state}${role}`
    + ` aria-label="${esc(title)}" style="${rectStyle(rect)}">`
    + `<span class="sueca-ft-content"><b class="sueca-ft-title">${esc(title)}</b>${body}</span></div>`;
}

/**
 * Both furniture surfaces for the given layout: two equal boxes, or two equal
 * keyboard/touch icon buttons plus the single open popover.
 * @param {Record<string, any>} model needs you, cardPoints, scoresheetRows, lastTrick, teamTricks, phase, furnitureOpen
 * @param {ReturnType<import('./sueca-geometry.mjs').furnitureLayout>} layout
 * @param {{T: Function}} C
 * @param {string[]} labels seat labels
 * @returns {string}
 */
export function furnitureMarkup(model, layout, C, labels) {
  const finished = model.teamTricks[0] + model.teamTricks[1];
  const view = lastTrickView({ last: model.lastTrick, finished, phase: model.phase });
  const bodies = { trick: lastTrickBody(view, C, labels, model.you), score: scoreBody(scoreRows(model), C) };
  const wrap = (inner) => `<div class="sueca-furniture" data-mode="${layout.mode}" data-role="sueca-furniture">${inner}</div>`;
  if (layout.mode === 'box') {
    return wrap(boxMarkup('trick', layout.trick, bodies.trick, C, { state: view.kind }) + boxMarkup('score', layout.score, bodies.score, C));
  }
  const open = model.furnitureOpen === 'trick' || model.furnitureOpen === 'score' ? model.furnitureOpen : null;
  const icons = ['trick', 'score'].map((kind) => {
    const title = C.T(kind === 'trick' ? 'table.last_trick' : 'table.score_title');
    const rows = scoreRows(model);
    const summary = kind === 'score' && open !== 'score'
      ? `<span class="sueca-ft-score sueca-ft-compact">${rows.map((row, _, all) => {
        const shown = pointsDisplay(row.points, all.find((other) => other !== row)?.points ?? null);
        return `<span class="sueca-ft-row" data-team="${row.team}"><b class="sueca-pts${shown.cls}" data-points="${shown.value}" data-state="${shown.state || 'default'}">${shown.text}</b></span>`;
      }).join('')}</span>` : `<span aria-hidden="true">${kind === 'trick' ? '▦' : '★'}</span>`;
    const label = kind === 'score' ? `${title}: ${rows.map((row) => `${C.T(`sueca.${row.who}`)} ${row.points ?? 0}`).join(', ')}` : title;
    return `<button type="button" class="sueca-ft-icon" data-act="furniture" data-furniture-icon="${kind}"`
      + ` aria-label="${esc(label)}" aria-expanded="${open === kind}" aria-haspopup="true" style="${rectStyle(layout[kind])}">`
      + `${summary}</button>`;
  }).join('');
  const pop = open ? boxMarkup(open, layout.popover[open], bodies[open], C, { popover: true, state: open === 'trick' ? view.kind : undefined }) : '';
  return wrap(icons + pop);
}

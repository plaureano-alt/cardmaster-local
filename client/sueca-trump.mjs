// Sueca trump surface (Gitea #319): one small labelled panel in a bottom felt
// corner instead of a cell in the top strip. This module only maps the
// authoritative snapshot (`trump`, `trump_card`) to a view and renders markup;
// it owns no cache and no rules. The turned-card lifetime is the server's
// (#149): a card is shown only while the snapshot carries it, afterwards the
// suit alone remains. Real card art is the shared `cardFace` (#214), not a
// second component. Placement math lives in `trumpLayout` (sueca-geometry).

import { cardFace, suitGlyph } from './table.mjs';
import { TURNED_TRUMP } from './sueca-geometry.mjs';

const SUITS = 'CDHS';

/** @param {unknown} value @returns {string} */
function esc(value) {
  return String(value ?? '')
    .replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;').replace(/'/g, '&#39;');
}

/**
 * @param {unknown} raw
 * @returns {string} one of C/D/H/S, or '' when absent or not a suit
 */
function suitOf(raw) {
  const s = String(raw || '').toUpperCase().slice(-1);
  return SUITS.includes(s) ? s : '';
}

/**
 * State -> presentation. `card` only while the snapshot still carries the
 * turned card and its suit agrees with the trump suit; `suit` once only the
 * suit is known; `unknown` when the server sent neither (never a guess).
 * @param {{trump?: string, trumpCard?: string}} model
 * @returns {{kind: 'card'|'suit'|'unknown', suit: string, card: string}}
 */
export function trumpView(model) {
  const trump = suitOf(model?.trump);
  const card = String(model?.trumpCard || '').toUpperCase();
  const cardSuit = suitOf(card);
  if (card && cardSuit && (!trump || trump === cardSuit)) return { kind: 'card', suit: cardSuit, card };
  if (trump) return { kind: 'suit', suit: trump, card: '' };
  return { kind: 'unknown', suit: '', card: '' };
}

/**
 * Outer size of the panel (CSS px) for a view kind: wide enough for the
 * localized label, tall enough for a 40px-class card or a 28px suit glyph.
 * @param {'card'|'suit'|'unknown'} kind
 * @returns {{w: number, h: number}}
 */
export function trumpSize(kind) {
  return kind === 'card' ? TURNED_TRUMP : { w: TURNED_TRUMP.w, h: 52 };
}

/**
 * @param {{kind: 'card'|'suit'|'unknown', suit: string, card: string}} view
 * @param {{T: Function}} C
 * @param {{x: number, y: number, w: number, h: number, side?: string}} at placed rect
 * @param {string} [owner] resolved dealer name while the card is present
 * @returns {string}
 */
export function trumpMarkup(view, C, at, owner = '') {
  const label = C.T('sueca.trump');
  const style = `left:${at.x}px;top:${at.y}px;width:${at.w}px;height:${at.h}px`;
  const attrs = `class="sueca-trump" data-role="sueca-trump" data-state="${view.kind}" data-side="${esc(at.side || 'right')}"`
    + `${view.suit ? ` data-suit="${esc(view.suit)}"` : ''} style="${style}"`;
  const title = view.kind === 'unknown' ? `${label}: ${C.T('sueca.unavailable')}` : label;
  let body;
  if (view.kind === 'card') {
    body = `<span class="sueca-turned-card" data-role="trump-card" data-card="${esc(view.card)}" data-suit="${esc(view.suit)}">`
      + `${cardFace(view.card)}</span>`;
  } else if (view.kind === 'suit') {
    body = `<span class="sueca-trump-suit" data-suit="${esc(view.suit)}">${esc(suitGlyph(view.suit))}</span>`;
  } else {
    body = `<span class="sueca-trump-suit unknown">—</span>`;
  }
  const ownerHtml = view.kind === 'card' && owner
    ? `<span class="sueca-trump-owner" title="${esc(owner)}">${esc(owner)}</span>` : '';
  return `<div ${attrs} title="${esc(title)}"><b class="sueca-trump-label">${esc(label)}</b>${body}${ownerHtml}</div>`;
}

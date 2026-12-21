// Bridge table geometry (Gitea #275): the KING-class seat pattern for the Bridge felt.
//
// Scope note (#263/#264): Bridge-only. `client/king_geometry.mjs` does not exist in this
// base, so the numbers live here and in the `.bridge-stage` / `.bridge-scroll` CSS
// selectors; when the shared floor machinery lands this becomes a thin adapter.
// Doctrine (Paulo 2026-12-01): below the floor the stage keeps its designed size and the
// table scrolls by touch; nothing is ever squeezed. The hand sits OUTSIDE the scroller so a
// 13-card hand is always on screen; felt, auction history and dummy scroll above it.
//
// Every rect is a pure function of the felt width. The same anchor specs emit the inline
// CSS (`calc(50% + Npx)`), so markup and tests cannot drift apart.

/** Felt width floor: narrower than this the felt scrolls horizontally instead of deforming. */
export const FLOOR_W = 304;
export const CARD_W = 44;
export const CARD_H = 62;
/** Clear space between neighbouring cards of the trick cross and between chips and cards. */
export const GAP = 16;
const NEAR = 8;
const PAD = 8;
const SIDE = 4;
export const CHIP_W = 140;
export const CHIP_H = 54;
/** Outward face-down stack (mini cards + real count). */
export const MINI_W = 16;
export const MINI_H = 23;
export const MINI_STEP = 4;
export const STACK_W = MINI_W + 12 * MINI_STEP + 4 + 22;
export const CROSS_W = 3 * CARD_W + 2 * GAP;
export const CROSS_H = 2 * CARD_H + GAP;

// Vertical plan, from the stage top: top stack, top chip, side stack, side chips,
// the trick cross, the self chip. The side chips sit above the cards they label.
const TOP_STACK_Y = PAD;
const TOP_CHIP_Y = TOP_STACK_Y + MINI_H + NEAR / 2;
const SIDE_STACK_Y = TOP_CHIP_Y + CHIP_H + 6;
const SIDE_CHIP_Y = SIDE_STACK_Y + MINI_H + NEAR / 2;
const SIDE_CARD_Y = SIDE_CHIP_Y + CHIP_H + GAP;
/** Top of the trick cross: the side cards are vertically centred in it. */
export const CROSS_Y = SIDE_CARD_Y - (CROSS_H - CARD_H) / 2;
const SELF_CHIP_Y = CROSS_Y + CROSS_H + GAP;
/** Designed stage height (CSS px): a floor, never a target to squeeze below. */
export const STAGE_H = SELF_CHIP_Y + CHIP_H + PAD;
/** Compact dummy block (suit rows of 28px cells): the band it must stay inside (CSS px). */
export const DUMMY_CELL = 28;
export const DUMMY_BAND = Object.freeze({ min: 60, max: 176 });
/**
 * Bridge's own stage ceiling (#306): beyond this the seats would drift apart from the cross, so
 * the felt stops growing and the spare height is plain margin. Not a King number (#264).
 */
export const MAX_STAGE_H = 720;
/** The felt window is the stage plus its two 1px borders. */
export const FELT_BORDER = 2;
/** Auction history strip: one scrolling row below the felt, never over it. */
export const HISTORY_H = 40;

/**
 * @typedef {{x: number, y: number, w: number, h: number}} Rect
 * @typedef {{from: 'l'|'c'|'r', d: number, w: number|{c: number, max: number}, y: number, h: number, k: number}} Anchor
 */

/**
 * `k` is the share of the stage's surplus height (`--bridge-extra`, #306) the box moves down:
 * 0 = pinned to the top, 0.5 = follows the cross centre, 1 = pinned to the bottom.
 * @returns {Anchor}
 */
const anchor = (from, d, w, y, h, k = 0) => ({ from, d, w, y, h, k });

/** Anchor specs by name; `slot-*` are the screen slots (bottom = you). */
export const ANCHORS = Object.freeze({
  chip: Object.freeze({
    top: anchor('c', -CHIP_W / 2, CHIP_W, TOP_CHIP_Y, CHIP_H),
    bottom: anchor('c', -CHIP_W / 2, CHIP_W, SELF_CHIP_Y, CHIP_H, 1),
    left: anchor('l', SIDE, { c: -(CARD_W / 2 + GAP + SIDE), max: CHIP_W }, SIDE_CHIP_Y, CHIP_H, 0.5),
    right: anchor('r', SIDE, { c: -(CARD_W / 2 + GAP + SIDE), max: CHIP_W }, SIDE_CHIP_Y, CHIP_H, 0.5),
  }),
  stack: Object.freeze({
    top: anchor('c', -STACK_W / 2, STACK_W, TOP_STACK_Y, MINI_H),
    left: anchor('l', PAD, STACK_W, SIDE_STACK_Y, MINI_H, 0.5),
    right: anchor('r', PAD, STACK_W, SIDE_STACK_Y, MINI_H, 0.5),
  }),
});

/**
 * Extra stage height for one render (#306): the scroller height left after the non-felt bands
 * and the gaps between all bands, minus the designed felt window. Never negative (below the
 * floor the stage keeps its design size and the scroller pans) and never above the ceiling.
 * @param {number} scrollH visible height of the scroller (clientHeight)
 * @param {number} othersH summed heights of the in-flow non-felt bands (history, dummy)
 * @param {number} gaps summed gaps between all bands
 * @returns {number} whole CSS px added to STAGE_H
 */
export function stageExtra(scrollH, othersH, gaps) {
  const free = Math.floor(scrollH - othersH - gaps - (STAGE_H + FELT_BORDER));
  if (!Number.isFinite(free)) return 0;
  return Math.max(0, Math.min(MAX_STAGE_H - STAGE_H, free));
}

/** Freeze the first mounted band budget per viewport, including across a reveal.
 * The optional first-frame commit corrects the scroller height after attachment,
 * without replacing that budget with a later dummy or history measurement.
 */
export function bridgeStageEnvelope() {
  let entry = null;
  return (key, scrollH, measureBands, commit = false) => {
    if (!entry || entry.key !== key) {
      const { othersH, gaps } = measureBands();
      entry = { key, othersH, gaps, value: stageExtra(scrollH, othersH, gaps), committed: false };
    }
    if (commit && !entry.committed) {
      entry.value = stageExtra(scrollH, entry.othersH, entry.gaps);
      entry.committed = true;
    }
    return { value: entry.value, pending: !entry.committed };
  };
}

/**
 * @param {Anchor} a
 * @param {number} W felt width
 * @param {number} [extra] surplus stage height (see stageExtra)
 * @returns {Rect}
 */
export function resolve(a, W, extra = 0) {
  const w = typeof a.w === 'number' ? a.w : Math.min(a.w.max, W / 2 + a.w.c);
  const x = a.from === 'l' ? a.d : a.from === 'r' ? W - a.d - w : W / 2 + a.d;
  return { x: Math.round(x * 100) / 100, y: a.y + (a.k || 0) * extra, w: Math.round(w * 100) / 100, h: a.h };
}

/**
 * CSS `top` of a box that follows `k` of the surplus stage height.
 * @param {number} y design y
 * @param {number} [k] share of --bridge-extra
 * @returns {string}
 */
function topCss(y, k = 0) {
  return k ? `calc(${y}px + var(--bridge-extra, 0px) * ${k})` : `${y}px`;
}

/**
 * Inline CSS for an anchored box: positions follow the felt width through calc().
 * @param {Anchor} a
 * @returns {string}
 */
export function anchorStyle(a) {
  const w = typeof a.w === 'number' ? `${a.w}px` : `min(${a.w.max}px, calc(50% + ${a.w.c}px))`;
  const x = a.from === 'l' ? `left:${a.d}px` : a.from === 'r' ? `right:${a.d}px`
    : `left:calc(50% + ${a.d}px)`;
  return `${x};top:${topCss(a.y, a.k)};width:${w};height:${a.h}px`;
}

/**
 * Rectangles of the stage in felt coordinates for a felt of width `feltW`.
 * @param {number} feltW
 * @param {number} [extra] surplus stage height (see stageExtra)
 * @returns {{W: number, H: number, chips: Record<string, Rect>, stacks: Record<string, Rect>,
 *   cross: Rect, slots: Record<string, Rect>}}
 */
export function bridgeGeometry(feltW, extra = 0) {
  const W = Math.max(FLOOR_W, Math.round(feltW));
  const chips = {};
  for (const [slot, a] of Object.entries(ANCHORS.chip)) chips[slot] = resolve(a, W, extra);
  const stacks = {};
  for (const [slot, a] of Object.entries(ANCHORS.stack)) stacks[slot] = resolve(a, W, extra);
  const cross = { x: (W - CROSS_W) / 2, y: CROSS_Y + extra / 2, w: CROSS_W, h: CROSS_H };
  const at = (dx, dy) => ({ x: cross.x + dx, y: cross.y + dy, w: CARD_W, h: CARD_H });
  const slots = {
    top: at(CARD_W + GAP, 0),
    bottom: at(CARD_W + GAP, CROSS_H - CARD_H),
    left: at(0, (CROSS_H - CARD_H) / 2),
    right: at(2 * (CARD_W + GAP), (CROSS_H - CARD_H) / 2),
  };
  return { W, H: STAGE_H + extra, chips, stacks, cross, slots };
}

/**
 * Vertical bands of the scrolling content (felt, history, dummy) for one render, in the
 * scroller's own coordinates. The history sits strictly below the felt: it can never
 * intersect a played card, a seat chip or a stack.
 * @param {number} feltW
 * @param {{history?: boolean, dummyH?: number, gap?: number}} [opts]
 * @returns {{felt: Rect, history: Rect|null, dummy: Rect|null, height: number}}
 */
export function bridgeBands(feltW, opts = {}) {
  const gap = opts.gap ?? 8;
  const W = Math.max(FLOOR_W, Math.round(feltW));
  const felt = { x: 0, y: 0, w: W, h: STAGE_H + 2 };
  let y = felt.h;
  let history = null;
  if (opts.history) {
    history = { x: 0, y: y + gap, w: W, h: HISTORY_H };
    y = history.y + history.h;
  }
  let dummy = null;
  if (opts.dummyH) {
    dummy = { x: 0, y: y + gap, w: W, h: opts.dummyH };
    y = dummy.y + dummy.h;
  }
  return { felt, history, dummy, height: y };
}

/**
 * Height of the compact dummy block: suit groups (glyph + 28px cells) flow and wrap as
 * units in one block; a suit longer than the row wraps inside itself.
 * @param {number[]} suitLengths cards in S H D C
 * @param {number} width block width (CSS px)
 * @returns {number}
 */
export function dummyHeight(suitLengths, width) {
  const avail = Math.max(DUMMY_CELL, width - 18);
  const unit = DUMMY_CELL + 2;
  let rows = 1;
  let used = 0;
  for (const len of suitLengths) {
    let w = 20 + Math.max(1, len) * unit;
    if (w > avail) { rows += Math.ceil(w / avail) - 1; w = w % avail || avail; }
    if (used > 0 && used + w + 10 > avail) { rows += 1; used = 0; }
    used += w + 10;
  }
  return 2 + 8 + 20 + 4 + rows * DUMMY_CELL + (rows - 1) * 4;
}

/**
 * Bid panel: 3 special buttons + 5 suit rows x 7 levels, every button >= 40px high.
 * @param {number} width panel width
 * @returns {{height: number, btnW: number, btnH: number}}
 */
export function bidGrid(width) {
  const inner = width - 2 * 8 - 2;
  const btnW = Math.floor((inner - 6 * 3) / 7);
  const btnH = 40;
  const head = 28;
  return { height: 2 + 2 * 8 + head + 4 + btnH + 4 + 5 * btnH + 4 * 3 + 4 * 4, btnW, btnH };
}

/**
 * @param {Rect} a
 * @param {Rect} b
 * @returns {boolean} whether the two rectangles share any area
 */
export function rectsIntersect(a, b) {
  return a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h;
}

/**
 * Real remaining cards of a seat: 13 minus completed tricks minus its card on the table.
 * @param {number} tricksDone
 * @param {boolean} onTable
 * @returns {number}
 */
export function cardsLeft(tricksDone, onTable) {
  return Math.max(0, 13 - Math.max(0, tricksDone) - (onTable ? 1 : 0));
}

/**
 * @returns {string} inline style of the `.bridge-trick` box (centred in the stage)
 */
export function crossStyle() {
  return `top:${topCss(CROSS_Y + CROSS_H / 2, 0.5)};width:${CROSS_W}px;height:${CROSS_H}px`;
}

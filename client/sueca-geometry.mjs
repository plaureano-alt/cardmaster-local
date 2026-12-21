// Sueca table geometry (Gitea #274): one pure function from the felt box to every
// rectangle of the table (seat chips, outward stacks, trick cross, hand fan).
//
// Scope note (#263/#264): this is Sueca-only. `client/king_geometry.mjs` does not
// exist in this base, so the numbers live here and in the `.sueca-*` CSS selectors;
// when the shared floor machinery lands, `suecaGeometry` becomes a thin adapter.
// Doctrine: below the floor the felt keeps its size and the table scrolls (touch);
// the layout is never squeezed.

import { suecaFan } from './sueca-fan.mjs';

export const PAD = 8;
/** Minimum edge clearance; expand to PAD whenever the name budget permits. */
const SIDE = 4;
const CROSS_GAP = 8;
/** Minimum clear space between neighbouring cards of the trick cross and chips. */
export const GAP = 16;
/** Gap between a chip and the cards/stacks it labels. */
const NEAR = 8;
/**
 * Felt box floor: narrower than this the table scrolls instead of deforming.
 * #321: at 356px all four small-tier chips retain equal, readable widths.
 */
export const FLOOR_W = 356;
const HAND_CARDS = 10;
/** Short landscape phones (#274): the strip/chrome move to a side column and the felt takes the rest. */
export const LAND_VIEW_MIN = 667;
/** Width of that side column in CSS px (the `.sueca-table` grid track in styles.css). */
export const LAND_SIDE_COL = 184;
/** Felt width the landscape layout needs: fan + self chip side by side plus margins. */
export const LAND_MIN_W = 456;

/** Card-art tiers, largest first. `small` is the phone tier (44x62, pinned by CL2). */
export const TIERS = Object.freeze([
  Object.freeze({ name: 'large', cardW: 72, cardH: 102, step: 60, chipW: 140, chipH: 54, miniW: 22, miniH: 32, miniStep: 7 }),
  Object.freeze({ name: 'medium', cardW: 56, cardH: 80, step: 38, chipW: 132, chipH: 46, miniW: 18, miniH: 26, miniStep: 6 }),
  Object.freeze({ name: 'small', cardW: 44, cardH: 62, step: 28, chipW: 136, chipH: 42, miniW: 16, miniH: 23, miniStep: 5 }),
]);

/**
 * Same compact definition as the shell (`syncCompactTable`): phones and short landscape.
 * @param {number} width viewport width
 * @param {number} height viewport height
 * @returns {boolean}
 */
export function isCompactViewport(width, height) {
  return width <= 520 || (height <= 500 && width > height);
}

/**
 * Whether the landscape (side column) layout applies: short and wide, and wide
 * enough for the side column plus a felt that holds the fan and the self chip.
 * Mirrors the `@media (max-height: 500px) and (orientation: landscape) and (min-width: 667px)`
 * rule in styles.css.
 * @param {number} viewW
 * @param {number} viewH
 * @returns {boolean}
 */
export function landscapeLayout(viewW, viewH) {
  return viewH <= 500 && viewW > viewH && viewW >= LAND_VIEW_MIN;
}

/**
 * Felt box guessed from the viewport, used until the real box can be measured
 * (first paint, plain node tests): the page chrome around the felt is ~100px
 * including the #317 bottom frame, in both stacked and landscape layouts.
 * @param {number} viewW
 * @param {number} viewH
 * @returns {{w: number, h: number}}
 */
export function estimateFelt(viewW, viewH) {
  if (landscapeLayout(viewW, viewH)) {
    return { w: viewW - 3 * PAD - 2 - LAND_SIDE_COL, h: viewH - 100 };
  }
  return { w: Math.max(FLOOR_W, viewW - 2 * PAD - 2), h: viewH - 100 };
}

/**
 * @typedef {{x: number, y: number, w: number, h: number}} Rect
 */

/** @param {number} x @param {number} y @param {number} w @param {number} h @returns {Rect} */
function rect(x, y, w, h) {
  return { x: Math.round(x * 100) / 100, y: Math.round(y * 100) / 100, w, h };
}

/**
 * Vertical floor of a tier: the felt never gets shorter than this (the table
 * scrolls instead).
 * @param {typeof TIERS[number]} t
 * @returns {number}
 */
export function tierMinHeight(t) {
  const top = t.miniH + NEAR / 2 + t.chipH;
  const crossH = 2 * t.cardH + GAP;
  return PAD + top + GAP + crossH + GAP + t.chipH + NEAR + t.cardH + PAD;
}

/**
 * Vertical floor of the landscape layout (#321): the self chip sits above the
 * centred fan on the stage axis (as on portrait) and only the top stack moves
 * beside the top chip instead of above it, so short screens keep every >=16px
 * gap of the cross.
 * @param {typeof TIERS[number]} t
 * @returns {number}
 */
export function landMinHeight(t) {
  return PAD + t.chipH + GAP + (2 * t.cardH + GAP) + GAP + t.chipH + NEAR + t.cardH + PAD;
}

/**
 * @param {{w: number, h: number}} felt measured (or estimated) felt box
 * @param {{compact?: boolean, viewW?: number, cards?: number, tierCards?: number, landscape?: boolean}} [opts]
 * @returns {Record<string, any>} rectangles in felt coordinates
 */
export function suecaGeometry(felt, opts = {}) {
  const compact = Boolean(opts.compact);
  const cards = Math.max(0, opts.cards ?? HAND_CARDS);
  // A caller may request a larger reserve, but can never make it smaller
  // than either a full hand or the cards actually being rendered.
  const tierCards = Math.max(HAND_CARDS, cards, opts.tierCards ?? 0);
  const land = compact && Boolean(opts.landscape) && felt.w >= LAND_MIN_W;
  const W = Math.max(land ? LAND_MIN_W : FLOOR_W, Math.round(felt.w));
  const fits = (x) => tierMinHeight(x) <= felt.h && x.cardW + (tierCards - 1) * x.step <= W - 2 * PAD;
  const tier = compact ? TIERS[2] : (TIERS.find(fits) || TIERS[2]);
  const t = tier;
  const minH = land ? landMinHeight(t) : tierMinHeight(t);
  const H = Math.max(minH, Math.round(felt.h));
  const fanSpec = t.name === 'small'
    ? suecaFan(W, cards)
    : { cardWidth: t.cardW, cardHeight: t.cardH, step: t.step };
  const crossW = 3 * t.cardW + 2 * CROSS_GAP;
  const crossH = 2 * t.cardH + GAP;
  const stackW = t.miniW + (HAND_CARDS - 1) * t.miniStep + 4 + 22;
  const topBlock = land ? t.chipH : t.miniH + NEAR / 2 + t.chipH;

  const fanW = cards ? t.cardW + (cards - 1) * fanSpec.step : 0;
  // #321: the self chip sits on the stage axis above the centred fan in every
  // orientation (no landscape side-by-side pair, which pushed it off the axis).
  const fan = rect((W - fanW) / 2, H - PAD - t.cardH, fanW, t.cardH);
  const reserveSpec = t.name === 'small' ? suecaFan(W, tierCards) : fanSpec;
  const reserveW = t.cardW + (tierCards - 1) * reserveSpec.step;
  const fanEnvelope = rect((W - reserveW) / 2, fan.y, reserveW, t.cardH);
  const selfY = fan.y - NEAR - t.chipH;
  const lower = selfY;
  const crossTop = PAD + topBlock + (lower - PAD - topBlock - crossH) / 2;
  const crossLeft = (W - crossW) / 2;
  const cross = rect(crossLeft, crossTop, crossW, crossH);
  const colPitch = t.cardW + CROSS_GAP;
  const slots = {
    top: rect(colPitch, 0, t.cardW, t.cardH),
    bottom: rect(colPitch, crossH - t.cardH, t.cardW, t.cardH),
    left: rect(0, (crossH - t.cardH) / 2, t.cardW, t.cardH),
    right: rect(2 * colPitch, (crossH - t.cardH) / 2, t.cardW, t.cardH),
  };
  const abs = (r) => rect(cross.x + r.x, cross.y + r.y, r.w, r.h);
  const slotsAbs = { top: abs(slots.top), bottom: abs(slots.bottom), left: abs(slots.left), right: abs(slots.right) };

  // "wide": chips sit on the felt edges beside the cross. Otherwise (phones) each
  // side chip sits directly above the card it labels, clear of the top slot.
  const wide = W - 2 * PAD >= 2 * t.chipW + crossW + 2 * 24;
  // One size for all four chips (#321): the narrowest the side chips need.
  const chipW = wide ? t.chipW : Math.max(72, Math.min(t.chipW, Math.floor(slotsAbs.top.x - GAP - SIDE)));
  const sideW = chipW;
  const sidePad = wide ? PAD : Math.max(SIDE, Math.min(PAD, Math.floor(slotsAbs.top.x - GAP - chipW)));
  const chipTopY = land ? PAD : PAD + t.miniH + NEAR / 2;
  const seats = {
    top: rect((W - chipW) / 2, chipTopY, chipW, t.chipH),
    bottom: rect((W - chipW) / 2, selfY, chipW, t.chipH),
  };
  const sideY = wide
    ? cross.y + (crossH - t.chipH) / 2
    : slotsAbs.left.y - NEAR - t.chipH;
  seats.left = rect(sidePad, sideY, sideW, t.chipH);
  seats.right = rect(W - sidePad - sideW, sideY, sideW, t.chipH);
  const stackY = (wide || land) ? sideY + t.chipH + NEAR / 2 : sideY - NEAR / 2 - t.miniH;
  const stackX = (seat) => Math.max(0, Math.min(W - stackW, seat.x + (seat.w - stackW) / 2));
  const stacks = {
    top: land
      ? rect(seats.top.x + chipW + NEAR, PAD, stackW, t.miniH)
      : rect(stackX(seats.top), PAD, stackW, t.miniH),
    left: rect(stackX(seats.left), stackY, stackW, t.miniH),
    right: rect(stackX(seats.right), stackY, stackW, t.miniH),
  };
  return {
    tier: t.name, compact, land, wide, felt: { w: W, h: H }, minH, card: { w: t.cardW, h: t.cardH },
    miniVars: `--mw:${t.miniW}px;--mh:${t.miniH}px;--mo:${t.miniStep - t.miniW}px`,
    fanSpec, fan, fanEnvelope, cross, slots, slotsAbs, seats, stacks,
  };
}

/**
 * Matched Last trick / Score furniture (#318): one outer size for both boxes,
 * Last trick in the left top corner and Score in the right top corner of the
 * stage. Both full boxes are shown only when neither touches a seat chip, a
 * card stack, the trick cross or the fan (plus a clearance); otherwise both
 * fall back to equal-sized icon buttons whose popover carries the same data.
 */
export const FURNITURE_BOX = Object.freeze({ w: 190, h: 200, icon: 44, clear: 4 });

/**
 * @param {Rect} a
 * @param {Rect} b
 * @param {number} [pad] clearance added around `b`
 * @returns {boolean} whether the two rectangles share any area
 */
function touches(a, b, pad = 0) {
  return a.x < b.x + b.w + pad && b.x - pad < a.x + a.w && a.y < b.y + b.h + pad && b.y - pad < a.y + a.h;
}

/**
 * @param {{felt: {w: number, h: number}, seats: Record<string, Rect>, stacks: Record<string, Rect>, cross: Rect, fan: Rect}} geo
 * @param {{skipSlots?: string[], width?: number, height?: number}} [opts] shared budget and slots without a stack
 * @returns {{mode: 'box'|'icon', size: {w: number, h: number}, trick: Rect, score: Rect, popover: {trick: Rect, score: Rect}}}
 */
export function furnitureLayout(geo, opts = {}) {
  const { icon, clear } = FURNITURE_BOX;
  const w = Math.max(FURNITURE_BOX.w, opts.width || 0);
  const h = Math.max(FURNITURE_BOX.h, opts.height || 0);
  const skip = new Set(opts.skipSlots || []);
  const obstacles = [
    ...Object.values(geo.seats),
    ...Object.entries(geo.stacks).filter(([slot]) => !skip.has(slot)).map(([, r]) => r),
    geo.cross, geo.fanEnvelope || geo.fan,
  ];
  const W = geo.felt.w;
  const corners = (bw, bh) => ({
    trick: rect(PAD, PAD, bw, bh),
    score: rect(W - PAD - bw, PAD, bw, bh),
  });
  const full = corners(w, h);
  const free = (r) => r.x >= PAD && r.y >= PAD && r.x + r.w <= W - PAD && r.y + r.h <= geo.felt.h - PAD
    && !obstacles.some((o) => touches(r, o, clear));
  const boxFits = free(full.trick) && free(full.score) && full.trick.x + w + clear <= full.score.x;
  if (boxFits) {
    return { mode: 'box', size: { w, h }, ...full, popover: full };
  }
  let small = corners(icon, icon);
  // Move the pair together if a corner is obstructed, retaining mirrored insets.
  const pairFree = (pair) => free(pair.trick) && free(pair.score)
    && pair.trick.x + icon + clear <= pair.score.x;
  if (!pairFree(small)) {
    for (let y = PAD + 1; y + icon <= geo.felt.h - PAD; y += 1) {
      const pair = { trick: rect(PAD, y, icon, icon), score: rect(W - PAD - icon, y, icon, icon) };
      if (pairFree(pair)) { small = pair; break; }
    }
  }
  // Only one popover is open at a time. Prefer a clear position, and when the
  // stage is too tight protect seat identity and the hand ahead of decoration.
  const pw = Math.min(w, W - 2 * PAD), ph = Math.min(h, geo.felt.h - 2 * PAD);
  const protectedRects = [...obstacles, small.trick, small.score];
  const clamp = (n, lo, hi) => Math.max(lo, Math.min(hi, n));
  const xs = [PAD, W - PAD - pw, ...protectedRects.flatMap(r => [r.x - pw - clear, r.x + r.w + clear])]
    .map(x => clamp(x, PAD, W - PAD - pw));
  const ys = [small.trick.y + icon + clear, PAD, ...protectedRects.flatMap(r => [r.y - ph - clear, r.y + r.h + clear])]
    .map(y => clamp(y, PAD, geo.felt.h - PAD - ph));
  const overlap = (a, b) => Math.max(0, Math.min(a.x + a.w, b.x + b.w) - Math.max(a.x, b.x))
    * Math.max(0, Math.min(a.y + a.h, b.y + b.h) - Math.max(a.y, b.y));
  const place = (side) => {
    let best = null, bestCost = Infinity;
    for (const y of ys) for (const x of xs) {
      const r = rect(x, y, pw, ph);
      const cost = protectedRects.reduce((n, o, i) => n + overlap(r, o) * (o === geo.seats.top ? 100000 : i < 4 || o === geo.fanEnvelope || o === geo.fan || i >= obstacles.length ? 100 : 1), 0)
        + Math.abs(x - side) / (W + 1) + Math.abs(y - small.trick.y - icon - clear) / (geo.felt.h + 1);
      if (cost < bestCost) { best = r; bestCost = cost; }
    }
    return best;
  };
  const pop = { trick: place(PAD), score: place(W - PAD - pw) };
  return { mode: 'icon', size: { w: icon, h: icon }, ...small, popover: pop, conflict: !pairFree(small) };
}

/**
 * Trump panel placement (#319): bottom-right of the stage, bottom-left as the
 * collision-resolved alternate. Candidates in order: the true bottom corner,
 * then the row just above the fan (beside the self chip); when every one of
 * them touches a seat, stack, cross, fan or furniture rect the stage grows by
 * a reserved band under the fan (`grow` px) and the panel sits in that band,
 * so nothing is ever overlapped and the extra height scrolls by touch.
 * @param {{felt: {w: number, h: number}, seats: Record<string, Rect>, stacks: Record<string, Rect>, cross: Rect, fan: Rect}} geo
 * @param {{trick?: Rect, score?: Rect}|null} furniture rects from `furnitureLayout`
 * @param {{w: number, h: number}} size panel outer size
 * @param {{skipSlots?: string[]}} [opts] slots without a rendered stack
 * @returns {{x: number, y: number, w: number, h: number, side: 'right'|'left', grow: number, reserved: boolean}}
 */
export function trumpLayout(geo, furniture, size, opts = {}) {
  const { w, h } = size;
  const skip = new Set(opts.skipSlots || []);
  const obstacles = [
    ...Object.values(geo.seats),
    ...Object.entries(geo.stacks).filter(([slot]) => !skip.has(slot)).map(([, r]) => r),
    geo.cross, geo.fanEnvelope || geo.fan,
    ...(furniture ? [furniture.trick, furniture.score].filter(Boolean) : []),
  ];
  const W = geo.felt.w;
  const H = geo.felt.h;
  const free = (r) => r.x >= PAD && r.x + r.w <= W - PAD && r.y >= PAD && r.y + r.h <= H - PAD
    && !obstacles.some((o) => touches(r, o, FURNITURE_BOX.clear));
  const xs = { right: W - PAD - w, left: PAD };
  const ys = [H - PAD - h, geo.fan.y - NEAR - h];
  for (const y of ys) {
    for (const side of /** @type {const} */ (['right', 'left'])) {
      const r = rect(xs[side], y, w, h);
      if (free(r)) return { ...r, side, grow: 0, reserved: false };
    }
  }
  const grow = h + NEAR;
  return { ...rect(xs.right, H + grow - PAD - h, w, h), side: 'right', grow, reserved: true };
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
 * @param {Rect} r
 * @returns {string} absolute-position inline style
 */
export function rectStyle(r) {
  return `left:${r.x}px;top:${r.y}px;width:${r.w}px;height:${r.h}px`;
}

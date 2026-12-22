// layout.mjs — the table-v0 / king-hud-v0 layout math, as pure functions.
//
// Every number here is a FROZEN pin copied out of the signed specs; the client
// renders from these helpers and the tests assert them, so a CSS edit can never
// silently move the geometry:
//
//   table-v0 T1/T2 (vertical zone budget @640px felt, bottom → top):
//     16 margin | 105 fan | 36 gap | 54 your seat box | 36 gap |
//     217 trick cross | 36 gap | 124 top seat group | 16 margin  = 640
//
//   table-v0 oval-clip rule: the felt border-radius is 180/120, a box at
//   left:16,top:16 sits outside the arc (ellipse value 1.581 > 1 ⇒ clipped),
//   the minimum clear inset at top:16 is 90.2 (legacy oval helpers retained).
//   Felt-layout-v2 furniture instead shares FELT_INSET on the full-bleed felt.
//
//   table-v0 T2 tiers: your hand 1× (75×105), center slots 0.75×, opponent
//   minis 0.45× (34×47) — Zone B, never scaled by --ts (settings-v0 §4).
//
//   settings-v0 §4 Zone C fit math: chip fixed 140 wide whatever --ts is; the
//   top seat group fits @1.5 (62 + 8 + 51.5 = 121.5 ≤ 124); the ctx box wraps
//   inside its 105 band (3 lines + padding = 102.5 ≤ 105).
//
// No DOM: importable from plain node (`node client/test.mjs`).

import { compactFan, phoneFan } from './phone-fan.mjs';

/** Inner felt coordinates. Two 44×62 faces plus their borders and a 6px
 * gutter; stagger the middle pair horizontally when the hand needs room. */
export function kingCompactLayout(width, height, landscape) {
  const fan = compactFan(width);
  const w = fan.cardWidth + 2, h = fan.cardHeight + 2, pitch = w + 6;
  // Centre between the actual top and bottom chip edges. Preserve clearance
  // above the lifted hand even when it requires staggering the middle pair.
  const centre = (height + 53 - (landscape ? 62 : 146)) / 2;
  const end = height - (landscape ? 82 : 210);
  const start = Math.max(landscape ? 56 : 120, 2 * centre - end);
  const stagger = end - start < 2 * h + 6;
  const crossW = (stagger ? 4 : 3) * pitch - 6;
  const crossH = stagger ? Math.max(h, end - start) : 2 * h + 6;
  const cross = { x: (width - crossW) / 2, y: Math.max(start, centre - crossH / 2), w: crossW, h: crossH };
  const slot = (x,y) => ({ x,y,w,h });
  const slots = {
    top: slot(pitch, 0), bottom: slot(stagger ? 2*pitch : pitch, crossH-h),
    left: slot(0, (crossH-h)/2), right: slot(crossW-w, (crossH-h)/2),
  };
  return { fan, cross, slots };
}

/** Felt reference size the frozen budget is expressed against (table-v0). */
export const FELT_REF = Object.freeze({ width: 960, height: 640 });

/** Tablet bands fill the available rectangle; Zone B stays at 75×105. */
export const TABLET_REF = Object.freeze({ ...FELT_REF, tier: 'tablet' });

/**
 * P4c phone reference: a portrait phone must fill its viewport, and the
 * landscape 3:2 reference box cannot — letterboxing at --fs 0.39 leaves a
 * 374×250 felt with desktop furniture hanging out of it. The phone
 * geometry is authored against a 3/5 portrait box, the intent the media
 * block already declared (`aspect-ratio: 3/5`), with a phone fan tier so
 * 13 thumb cards fit 390 px.
 */
export const PHONE_REF = Object.freeze({
  width: 390,
  height: 650, // 3/5 portrait box: 390 × 5/3
  /** Thumb tier (Zone B, phone): card 52×~73, 26px step ⇒ 13 cards in 364px. */
  cardWidth: 52,
  cardHeight: 73,
  /** Touch floor: the rendered card never goes below 44px (identity §8). */
  cardMinWidth: 44,
  fanStep: 26,
  /**
   * Vertical bands of the 650px phone box, bottom → top — AUTHORED for the
   * phone, not rebased off the 640 desktop budget, and they TILE the 650 box
   * exactly (8+84+14+54+2+148.5+267.5+62+10 = 650). The cross rides LOW
   * (thumb reach: its band bottom is 162px above the felt edge), the top
   * group anchors at 10, and the tall top gap is the open felt where the
   * ctx/score panels anchor at the phone inset. The cross band is the phone
   * cross box (phoneCrossHeight, 148.5) — the engine reads these bands,
   * nothing restates them.
   */
  bands: Object.freeze({
    margin: 8, fan: 84, gap: 14, yourBox: 54, gapBoxCross: 2,
    cross: 148.5, gapCrossTop: 267.5, topGroup: 62, marginTop: 10,
  }),
  /**
   * P4c: phone panel inset (the oval-clip inset doesn't apply to a phone
   * box) — the phone bands anchor the in-felt panels 12px from the edge, so
   * the fan zone is 390 − 24 = 366 ⇒ the 364px phone fan clears it.
   */
  panelInset: 12,
});

/** Phone in-felt panel inset (PHONE_REF.panelInset) — a named constant. */
export const PHONE_PANEL_INSET = PHONE_REF.panelInset;

/**
 * P4c attempt #10: the phone seat-group column gap (4px, feltVars' --sgap)
 * and the multiplier the top group's conservative wall is measured at. The
 * score row clears the chip (CHIP.height, the same 54px `--ch` the var map
 * scales), gap, minis and legacy count allowance at the felt var scale,
 * not the 62px band label alone. No count badge is rendered.
 */
export const PHONE_GROUP_GAP = 4;

/**
 * P4c attempt #10: conservative BOTTOM bound of the phone top seat group, in
 * felt px — chip + column gap + mini stack + legacy count allowance, at the
 * felt var scale. The compact score row stays below this reserved wall
 * (Gitea #15: no felt panel on a seat group), even without a count badge.
 * @param {number} [scale] the phone var scale (layout.phoneVarScale)
 * @returns {number}
 */
export function phoneTopGroupBottom(scale = 1) {
  const s = Number(scale) > 0 ? Number(scale) : 1;
  return round((PHONE_REF.bands.marginTop + CHIP.height + PHONE_GROUP_GAP
    + MINI.height + MINI.countHeight) * s, 4);
}

/**
 * P4c (#15): the phone score panel's own band top, in reference px — BELOW
 * the reserved top seat group (chip 54 + gap 4 + stack 47 + legacy 15 + the
 * auction badge ~20 = ~140) and ABOVE the side seats (sg 222) and the cross
 * (cb 162): 10 + 140 + 8 clearance = 158. The panel is a compact row (one
 * line per seat, no header) so it fits the 222 − 158 = 64px band.
 */
export const PHONE_SCORE_TOP = 158;

/**
 * P4c attempt #10: the phone score panel's own band top, in px — BELOW the
 * top seat group's reserved band and ABOVE the trick cross. The mini stack
 * extends beyond the chip band; the historical count allowance remains in
 * this conservative budget after badge removal. Use the full column bound,
 * not the chip band label:
 *
 *   top group bound   = marginTop + chipH + gap + mini + legacy allowance
 *                      (10 + 46 + 4 + 47 + 15 = 122 ref px)
 *   cross top          = height − crossBottom − crossH  (339.5 ref px @650)
 *
 * The row is anchored a clearance below that wall and `phoneScoreBandHeight`
 * caps its height, so NO felt panel ever sits on a seat group (Gitea #15,
 * the ifboxVsSeat bar) and none reaches the cross (the ifboxVsTrick bar).
 * @param {number} [feltHeight] the rendered felt height in px
 * @returns {number} the `top:` offset in px for the compact score row
 */
export function phoneScoreTop(feltHeight = PHONE_REF.height, varScale = null) {
  const h = Number(feltHeight) > 0 ? Number(feltHeight) : PHONE_REF.height;
  // The furniture scale is the VAR scale (phoneVarScale, ≥ the 44px card
  // floor), which is what the bands the felt actually renders at — the fit
  // scale alone under-sizes the wall on a narrow phone (360×640: fit 0.85,
  // vars 0.846→ the rendered group ends at 126px of a 439px felt).
  const scale = Number(varScale) > 0 ? Number(varScale) : h / PHONE_REF.height;
  const groupBottom = phoneTopGroupBottom(scale);
  const crossTop = h - phoneCrossBottom() * scale - phoneCrossHeight() * scale;
  return round(Math.min(crossTop - 6, groupBottom + 6), 4);
}

/**
 * P4c attempt #10: the HEIGHT budget of the phone score row's band — the open
 * gap between the rendered seat-group wall and the trick cross, minus the
 * same clearance `phoneScoreTop` spends. `--sh` caps the compact row, so 4
 * seat lines can never push the box onto the cross at a short felt.
 * @param {number} [feltHeight] the rendered felt height in px
 * @returns {number} the max height in px for the compact score row
 */
export function phoneScoreBandHeight(feltHeight = PHONE_REF.height, varScale = null) {
  const h = Number(feltHeight) > 0 ? Number(feltHeight) : PHONE_REF.height;
  const scale = Number(varScale) > 0 ? Number(varScale) : h / PHONE_REF.height;
  const crossTop = h - phoneCrossBottom() * scale - phoneCrossHeight() * scale;
  return round(Math.max(24, crossTop - 6 - phoneScoreTop(h, scale)), 4);
}

/**
 * P4c attempt #9: the WIDTH cap of the phone score row — the clear column
 * between the centred top seat group and the felt's right inset. The top
 * group is `left:50%; translateX(-50%)` and `--cw` wide, so its right edge is
 * feltW/2 + cw/2; the row may occupy (feltW − inset) − (that + clearance).
 * @param {number} [feltWidth] the rendered felt width in px
 * @param {number} [groupWidth] the rendered top seat group width in px
 * @param {number} [inset] the phone panel right inset in px
 * @returns {number} the max width in px for the compact score row
 */
export function phoneScoreWidth(feltWidth = PHONE_REF.width, groupWidth = 96, inset = PHONE_PANEL_INSET) {
  const w = Number(feltWidth) > 0 ? Number(feltWidth) : PHONE_REF.width;
  const clear = (w - inset) - (w / 2 + groupWidth / 2) - 8;
  // Never narrower than the 3-cell row's minimum legible width.
  return round(Math.max(96, Math.min(w - 2 * inset, clear)), 4);
}

/** Card tiers (T2): 1× fan, 0.75× center slots, 0.45× opponent minis. */
export const TIERS = Object.freeze({ hand: 1, slot: 0.75, mini: 0.45 });

/** Card base geometry, identity-v0 §4: 75×105 (5:7). Zone B — never scales. */
export const CARD = Object.freeze({ width: 75, height: 105 });

/** Chip: fixed 140×54 box (settings-v0 §4 Zone B), 8px column gap (T1).
 *  Height 54 = avatar 36 + padding 8×2 + border 1×2 (table-v0 mockup). */
export const CHIP = Object.freeze({
  width: 140, height: 54, gap: 8, avatar: 36, padY: 8, padX: 10, border: 2, text: 13,
  /** §4 Zone C text-only model: 16px above + below the 13px name glyph. */
  textPadY: 16,
});

/** Mini cards: 34×47 at 0.45×, overlapped -24px; countHeight is legacy slack. */
export const MINI = Object.freeze({ width: 34, height: 47, overlap: -24, countHeight: 15 });

/** Shared in-felt furniture inset in 960×640 reference design units. */
export const FELT_INSET = 16;

/** Twin last-trick / score furniture geometry (felt-layout-v2). */
export const FURNITURE = Object.freeze({ w: 190, h: 64, minW: 150, maxW: 0.30, maxH: 0.30, icon: 44 });

/** Equal panel height, retaining the readable last-trick title/cross footprint.
 * @param {number} scale furniture scale
 * @param {number} scoreHeight measured intrinsic score content, including insets
 * @param {number} feltHeight available felt height
 * @returns {number} shared outer border-box height in CSS pixels
 */
export function furniturePanelHeight(scale, scoreHeight, feltHeight) {
  return round(Math.max(156, FURNITURE.h * scale,
    Math.min(scoreHeight, feltHeight * FURNITURE.maxH)));
}

/** Desktop furniture rides PANEL_INSET inside the arc; full-bleed tiers use FELT_INSET. */
export const PANEL_INSET = Object.freeze({ left: 100, right: 100, top: 16 });

/**
 * Whether furniture stays inside the felt and at least 4px from each block.
 * A gap on either axis separates two axis-aligned rectangles.
 * @param {{x: number, y: number, w: number, h: number}} box
 * @param {{x: number, y: number, w: number, h: number}} felt
 * @param {Array<{x: number, y: number, w: number, h: number}>} blocks
 * @returns {boolean}
 */
export function fitFurniture(box, felt, blocks) {
  return box.x >= felt.x && box.y >= felt.y
    && box.x + box.w <= felt.x + felt.w && box.y + box.h <= felt.y + felt.h
    && blocks.every((block) => box.x + box.w + 4 <= block.x
      || block.x + block.w + 4 <= box.x
      || box.y + box.h + 4 <= block.y
      || block.y + block.h + 4 <= box.y);
}

/**
 * Largest centred card scale with the same clearance floor on every side.
 * Each block permits separation along either axis; the first binding block
 * limits growth. An already-obstructed base card never shrinks below 1.
 * @param {number} cx
 * @param {number} cy
 * @param {{w: number, h: number}} base
 * @param {{w: number, h: number}} felt
 * @param {Array<{x: number, y: number, w: number, h: number}>} blocks
 * @returns {number} scale in [1, 1.3], or 1 for invalid geometry
 */
export function centreTrickGrow(cx, cy, base, felt, blocks) {
  if (![cx, cy, base?.w, base?.h, felt?.w, felt?.h].every(Number.isFinite)
    || base.w <= 0 || base.h <= 0 || felt.w <= 0 || felt.h <= 0) return 1;
  const clearance = Math.max(12, 0.04 * felt.w);
  let scale = 1.3;
  for (const block of blocks) {
    if (![block?.x, block?.y, block?.w, block?.h].every(Number.isFinite)
      || block.w < 0 || block.h < 0) return 1;
    const limit = Math.max(
      (cx - block.x - block.w - clearance) / (base.w / 2),
      (block.x - cx - clearance) / (base.w / 2),
      (cy - block.y - block.h - clearance) / (base.h / 2),
      (block.y - cy - clearance) / (base.h / 2),
    );
    scale = Math.min(scale, limit);
  }
  return Math.max(1, scale);
}

/** Band heights of the vertical budget, keyed by name (table-v0 T2). */
export const BANDS = Object.freeze({
  margin: 16,
  fan: 105,
  gap: 36,
  yourBox: 54,
  cross: 217,
  topGroup: 124,
});

/**
 * Fan zone (T2, frozen from the mockup): 13×75 cards overlap by 30px (40% of a
 * card, the T2 maximum) → step 45px, fan width 615px, x172–788 of the felt.
 */
/**
 * Fan zone (T2, frozen from the mockup `.hand .card`): 13 × 75px cards with a
 * 30px overlap (40% of a card, the T2 maximum) ⇒ step 45px, fan 615px wide,
 * spanning x172–788 of the 960px felt — clear of the motif circles.
 */
export const FAN = Object.freeze({
  maxOverlap: 30, step: 45, maxWidth: 615, edgeMargin: 172,
  /** The straight-edge zone itself: 960 − 2×172 = 615. */
  zone: 615,
});

/** Oval corner radii of the felt (table-v0 oval-clip rule): x 180 / y 120. */
export const OVAL = Object.freeze({ rx: 180, ry: 120 });

/** Felt sizing contract: 960×640 reference, capped at 96vw / 92vh (mockup). */
export const FELT_MAX = Object.freeze({ width: 960, height: 640, vw: 0.96, vh: 0.92 });

/** Seat insets from the felt sides: side groups 48, motif circles 110/10. */
export const SIDE_INSET = 48;

/** Side seat groups: frozen mockup `top:222` (band 124 → center 284, the cross axis). */
export const SIDE_GROUP_TOP = 222;
export const MOTIF = Object.freeze({ size: 48, inset: 110, bottom: 10 });

/**
 * The frozen vertical budget, bottom → top, as band objects.
 * @returns {Array<{name: string, height: number, kind: 'margin'|'gap'|'band'}>}
 */
export function verticalBands() {
  return [
    { name: 'marginBottom', kind: 'margin', height: BANDS.margin },
    { name: 'fan', kind: 'band', height: BANDS.fan },
    { name: 'gapFanBox', kind: 'gap', height: BANDS.gap },
    { name: 'yourBox', kind: 'band', height: BANDS.yourBox },
    { name: 'gapBoxCross', kind: 'gap', height: BANDS.gap },
    { name: 'cross', kind: 'band', height: BANDS.cross },
    { name: 'gapCrossTop', kind: 'gap', height: BANDS.gap },
    { name: 'topGroup', kind: 'band', height: BANDS.topGroup },
    { name: 'marginTop', kind: 'margin', height: BANDS.margin },
  ];
}

/**
 * Sum of the vertical budget: must tile the reference felt exactly.
 * @returns {number} 640 at the frozen numbers
 */
export function bandBudgetTotal() {
  return verticalBands().reduce((sum, band) => sum + band.height, 0);
}

export function topGroupBandHeight() {
  return MINI.height + MINI.countHeight; // 47 + 15 = 62 — minis + legacy allowance
}

/**
 * Offsets of every band, measured from the felt TOP (CSS `top:` values), built
 * top-down from the frozen budget: margin 16 | top group 124 | gap 36 |
 * cross 217 | gap 36 | your box 54 | gap 36 | fan 105 | margin 16 = 640.
 *
 * P4c: at the PHONE reference height the bands are the AUTHORED phone budget
 * (PHONE_REF.bands) with the PHONE tiers — the phone cross band is the phone
 * cross box (phoneCrossHeight), the top group is the 62px mini-stack band.
 * @param {number} [height] felt height in px (scales proportionally)
 * @returns {{fanTop: number, fanBottom: number, yourBoxTop: number, yourBoxBottom: number,
 *            crossTop: number, crossBottom: number, crossCenter: number,
 *            topGroupTop: number, topGroupBottom: number, sideGroupTop: number,
 *            sideGroupBottom: number, total: number}}
 */
export function bandOffsets(height = FELT_REF.height) {
  // P4c phone box: the bands are the authored phone budget (bands tile 650).
  const phoneBox = Math.abs(height - PHONE_REF.height) < 1e-9;
  const b = phoneBox ? PHONE_REF.bands : BANDS;
  let y = b.margin;
  const topGroupTop = y;
  y += b.topGroup;
  const topGroupBottom = y;
  y += b.gap;
  const crossTop = y;
  // P4c phone box: the cross band is the PHONE cross box (depth-resolved).
  const crossH = phoneBox ? phoneCrossHeight() : b.cross;
  y += crossH;
  const crossBottom = y;
  y += b.gap;
  const yourBoxTop = y;
  y += b.yourBox;
  const yourBoxBottom = y;
  y += b.gap;
  const fanTop = y;
  y += b.fan;
  const fanBottom = y;
  const scale = height / (phoneBox ? PHONE_REF.height : FELT_REF.height);
  return {
    fanTop: fanTop * scale, // 519 @640
    fanBottom: fanBottom * scale, // 624 — 16px of margin left under the fan
    yourBoxTop: yourBoxTop * scale, // 429
    yourBoxBottom: yourBoxBottom * scale, // 483
    crossTop: crossTop * scale, // 176
    crossBottom: crossBottom * scale, // 393
    crossCenter: (crossTop + crossH / 2) * scale, // 284.5
    phone: phoneBox,
    topGroupTop: topGroupTop * scale, // 16
    topGroupBottom: topGroupBottom * scale, // 140
    sideGroupTop: SIDE_GROUP_TOP * scale, // 222 (centered on the cross axis)
    sideGroupBottom: (SIDE_GROUP_TOP + b.topGroup) * scale, // 346
    total: height,
  };
}

/**
 * P4c: the height of the phone trick cross — the box is authored, not rebased
 * off the desktop 217 (Gitea #15). The phone slot tier is the phone card at
 * 0.75×: 39×55; the cross is two slots tall + the middle slot row:
 * slots occupy top row (55) + middle row (55) + the shared card row (39)…
 * the mockup shape at the phone tier: 2 × 55 + 39 = 149.
 * @returns {number}
 */
export function phoneCrossHeight() {
  return round(PHONE_REF.cardHeight * TIERS.slot * 2 + PHONE_REF.cardWidth * TIERS.slot, 4);
}

/**
 * P4c attempt #10: the phone cross band's bottom-anchored offset (the CSS
 * `bottom:` value of `.trick`), straight from PHONE_REF.bands — the same
 * sum bandGeometry returns as `crossBottom`, named so the panel-band math
 * (phoneScoreTop/phoneScoreBandHeight) can state the cross's top wall
 * without restating the band arithmetic.
 * @returns {number} 162 reference px above the felt's bottom edge
 */
export function phoneCrossBottom() {
  const b = PHONE_REF.bands;
  return round(b.margin + b.fan + b.gap + b.yourBox + b.gapBoxCross, 4);
}

/**
 * P4c: the thumb tier never renders below the 44px touch floor — a 360×640
 * phone fits only 0.78 of the reference box, and 52 × 0.78 = 40px cards are
 * under the floor. The var scale floors at cardMinWidth/cardWidth (0.846):
 * the bands ride the felt (the top gap absorbs the difference), the cards
 * keep their touch size.
 * @param {number} scale the fit scale of the phone reference
 * @returns {number} the scale the phone VARS render at (≥ the card floor)
 */
export function phoneVarScale(scale) {
  return Math.max(Number(scale) || 0, round(PHONE_REF.cardMinWidth / PHONE_REF.cardWidth, 4));
}

/**
 * Choose the complete layout tier from the current viewport, never from the
 * previous felt or a sticky phone flag. Mount and every resize share this.
 * @param {number} width viewport width
 * @param {number} height viewport height
 * @returns {'portrait'|'short'|'tablet'|'desktop'}
 */
export function layoutTier(width, height) {
  const edge = Math.min(Number(width), Number(height));
  const longEdge = Math.max(Number(width), Number(height));
  if (edge >= 768 && edge <= 1024 && longEdge <= 1366) return 'tablet';
  if (Number(height) > Number(width)) return 'portrait';
  return isShortBox(width, height) ? 'short' : 'desktop';
}

/** P4c: landscape-phone (short) threshold — a wide box at or below this height
 * is a phone on its side, not a desktop window (844×390, 640×360). */
export const SHORT_MAX_HEIGHT = 500;

/**
 * True for a SHORT box: wider than tall AND short enough that the 640-tall
 * desktop budget cannot fit (a landscape phone). Desktop windows (1440×900)
 * are wide but not short, so they keep the frozen engine.
 * @param {number} vw viewport width in px
 * @param {number} vh viewport height in px
 * @returns {boolean}
 */
export function isShortBox(vw, vh) {
  const w = Number(vw);
  const h = Number(vh);
  return w > h && h > 0 && h <= SHORT_MAX_HEIGHT;
}

/**
 * P4c: the phone reference for a REAL viewport width. The phone box is
 * authored at scale 1 — the thumb tiers ARE the acceptance floor (44px touch
 * targets), so a narrower phone keeps the card size and closes the fan STEP
 * instead: 12 × step + cardWidth ≤ width − 2 × panelInset
 * (390: 52 + 12×26 = 364 ≤ 366; 360: 52 + 12×23 = 328 ≤ 336). Overlap is the
 * tool, smaller cards are not.
 * @param {number} [vw] real viewport width in px (clamped to the 320..390 band)
 * @returns {{width: number, height: number, cardWidth: number, cardHeight: number,
 *            fanStep: number, panelInset: number, bands: Record<string, number>}}
 */
export function phoneRefFor(vw = PHONE_REF.width) {
  const width = Math.min(PHONE_REF.width, Math.max(320, Math.round(Number(vw) || PHONE_REF.width)));
  const room = width - 2 * PHONE_PANEL_INSET - PHONE_REF.cardWidth;
  const fanStep = Math.max(8, Math.min(PHONE_REF.fanStep, Math.floor(room / 12)));
  return {
    width,
    height: PHONE_REF.height,
    cardWidth: PHONE_REF.cardWidth,
    cardHeight: PHONE_REF.cardHeight,
    fanStep,
    panelInset: PHONE_PANEL_INSET,
    bands: PHONE_REF.bands,
  };
}

/**
 * P4c: CSS vars for a SHORT (landscape-phone) box — the desktop Zone B tiers
 * at scale 1 (75×105 hand cards, with overlap fitted to the width). The
 * compact 100px-tall trick occupies the clear band above the hand, with
 * equal upper/lower gaps; in-felt panels keep the phone inset so the cross
 * stays clear of them in a box too short for the 640-tall desktop budget.
 * Bottom-anchored keys (fb/yb/cb) are px from the felt bottom, top-anchored
 * (tt/sg/cc) from the felt top — the same conventions as bandGeometry.
 * @param {number} feltW felt width in px
 * @param {number} feltH felt height in px (the real available row)
 * @returns {Record<string, number>}
 */
export function shortVars(feltW, feltH) {
  const crossH = shortTrick().height;
  // Centre the cluster in the playable band, NOT in the whole felt where
  // the bottom half is already occupied by the hand. Both gaps are equal.
  const playBottom = feltH - BANDS.fan - 16;
  const crossTop = Math.max(8, (8 + playBottom - crossH) / 2);
  const cc = crossTop + crossH / 2;
  return {
    fs: 1,
    fb: 8,
    yb: 8 + BANDS.fan + 8,
    cb: Math.max(8, feltH - crossTop - crossH),
    cc,
    tt: 8,
    // The upper corners hold panels; compact side groups start below them.
    sg: 64,
    si: SIDE_INSET,
    pl: PHONE_PANEL_INSET,
    pr: PHONE_PANEL_INSET,
    pt: 8,
    st: 8,
    sh: 48,
    // The score panel stays to the right of the centred 140px top group.
    sw: Math.min(240, feltW / 2 - CHIP.width / 2 - PHONE_PANEL_INSET - 8),
    ox: 180,
    oy: 120,
    ml: MOTIF.inset,
    mb: MOTIF.bottom,
    cw: 112,
    ch: 40,
    sgap: 4,
    av: 24,
    cpady: 3,
    cpadx: 6,
    cct: 74,
    cw2: CARD.width,
    ch2: CARD.height,
    mw: 24,
    mh: 33,
    mo: -17,
    mch: MINI.countHeight,
  };
}

/**
 * Cardinal slots with one tier gap and a symmetric 3w+2G × 2h+2G envelope.
 * @param {number} w slot width
 * @param {number} h slot height
 * @param {number} gap tier's existing horizontal gap
 * @returns {{width: number, height: number, slotWidth: number, slotHeight: number,
 *            slots: Record<string, {left: number, top: number}>}}
 */
function oneGapCross(w, h, gap) {
  const height = 2 * h + 2 * gap;
  return {
    width: 3 * w + 2 * gap, height, slotWidth: w, slotHeight: h,
    slots: {
      left: { left: 0, top: (height - h) / 2 },
      top: { left: w + gap, top: gap / 2 },
      right: { left: 2 * (w + gap), top: (height - h) / 2 },
      bottom: { left: w + gap, top: gap / 2 + h + gap },
    },
  };
}

/** Compact landscape cross, retaining its 48px cards and 4px gap. */
export function shortTrick() {
  const h = 48;
  return oneGapCross(round(h * PHONE_REF.cardWidth / PHONE_REF.cardHeight, 4), h, 4);
}

/**
 * Full slot geometry for the current tier; also used to resize live slots
 * without replacing played cards (or disturbing their in-flight animations).
 * @param {'portrait'|'short'|'tablet'|'desktop'} tier
 * @param {Parameters<typeof placeTrick>[1]|null} [bounds] live clear-felt constraints
 * @returns {ReturnType<typeof shortTrick>}
 */
export function trickGeometry(tier = 'desktop', bounds = null) {
  const geometry = tierTrick(tier);
  return bounds ? placeTrick(geometry, bounds) : geometry;
}

/** Unpositioned tier geometry; card sizes and horizontal gaps stay frozen. */
function tierTrick(tier) {
  if (tier === 'tablet') return oneGapCross(CARD.width * .9, CARD.height * .9, 8);
  if (tier === 'short') return shortTrick();
  if (tier === 'desktop') return trickCross();
  return oneGapCross(PHONE_REF.cardWidth * TIERS.slot, PHONE_REF.cardHeight * TIERS.slot, 0);
}

/**
 * Fit the entire cross into clear felt, including the seat-chip bands. Try
 * offsets before reducing ONLY the trick; hand geometry is never an input.
 * Rectangles are felt-local padding-box coordinates, like CSS top/left.
 * @param {ReturnType<typeof shortTrick>} geometry
 * @param {{width:number, height:number, centerX?:number, centerY?:number,
 *   padding?:number, obstacles?:Array<{left:number, top:number, right:number, bottom:number}>}} bounds
 * @returns {ReturnType<typeof shortTrick> & {left:number, top:number}}
 */
function placeTrick(geometry, bounds) {
  const pad = bounds.padding ?? 6;
  const obstacles = (bounds.obstacles || []).filter((r) => r.right > r.left && r.bottom > r.top);
  const cx = bounds.centerX ?? bounds.width / 2;
  const cy = bounds.centerY ?? bounds.height / 2;
  for (let percent = 100; percent >= 1; percent -= 1) {
    const scale = percent / 100;
    const width = geometry.width * scale;
    const height = geometry.height * scale;
    const maxX = bounds.width - pad - width;
    const maxY = bounds.height - pad - height;
    if (maxX < pad || maxY < pad) continue;
    const clampX = (x) => Math.max(pad, Math.min(maxX, x));
    const clampY = (y) => Math.max(pad, Math.min(maxY, y));
    const xs = [...new Set([cx - width / 2, pad, maxX,
      ...obstacles.flatMap((r) => [r.right + pad, r.left - pad - width])].map(clampX))];
    const ys = [...new Set([cy - height / 2, pad, maxY,
      ...obstacles.flatMap((r) => [r.bottom + pad, r.top - pad - height])].map(clampY))];
    let best = null;
    let distance = Infinity;
    for (const left of xs) for (const top of ys) {
      if (obstacles.some((r) => left < r.right + pad && left + width > r.left - pad
        && top < r.bottom + pad && top + height > r.top - pad)) continue;
      const d = (left + width / 2 - cx) ** 2 + (top + height / 2 - cy) ** 2;
      if (d < distance) { best = { left, top }; distance = d; }
    }
    if (best) return {
      ...best, width, height,
      slotWidth: geometry.slotWidth * scale, slotHeight: geometry.slotHeight * scale,
      slots: Object.fromEntries(Object.entries(geometry.slots).map(([name, slot]) =>
        [name, { left: slot.left * scale, top: slot.top * scale }])),
    };
  }
  // An entirely occupied rectangle cannot contain a cross. The live bounds
  // always reserve a playable band; reject invalid callers rather than overlap.
  throw new RangeError('No clear felt rectangle for trick');
}

/**
 * CSS-ready band geometry for the felt: bottom-anchored bands (fan, your seat
 * box, trick cross), top-anchored bands (top group, side groups, panels) and
 * the cross center line — table.mjs writes these as custom properties.
 * @param {number} [height] felt height in px (scales proportionally)
 * @returns {Record<string, number>}
 */
export function bandGeometry(height = FELT_REF.height) {
  // P4c: at the PHONE reference height the felt is authored as a portrait 3/5
  // box, not rebased off the 640 landscape budget — the bands come straight
  // from PHONE_REF.bands so seat group, cross, your box and fan tile 650.
  if (Math.abs(height - PHONE_REF.height) < 1e-9) {
    const o = bandOffsets(PHONE_REF.height);
    const pb = PHONE_REF.bands;
    return {
      scale: 1,
      // bottom-anchored (CSS `bottom:`), from the SAME bands the offsets use
      fanBottom: pb.margin, // 16
      yourBoxBottom: pb.margin + pb.fan + pb.gap, // 136
      crossBottom: pb.margin + pb.fan + pb.gap + pb.yourBox + pb.gapBoxCross, // 226
      topGroupTop: pb.marginTop, // 16
      sideGroupTop: o.sideGroupTop,
      crossCenter: o.crossCenter, // depth-resolved: cross INSIDE the felt
      fanHeight: pb.fan,
      yourBoxHeight: pb.yourBox,
      crossHeight: o.crossBottom - o.crossTop, // the resolved cross band
      topGroupHeight: pb.topGroup,
    };
  }
  const scale = height / FELT_REF.height;
  const o = bandOffsets(height);
  const b = BANDS;
  return {
    scale,
    // bottom-anchored (CSS `bottom:`) — the mockup's exact values @scale=1
    fanBottom: b.margin * scale, // 16
    yourBoxBottom: (b.margin + b.fan + b.gap) * scale, // 157
    crossBottom: (b.margin + b.fan + b.gap + b.yourBox + b.gap) * scale, // 247
    // top-anchored (CSS `top:`)
    topGroupTop: o.topGroupTop, // 16
    sideGroupTop: o.sideGroupTop, // 222
    crossCenter: o.crossCenter, // 284.5 (top-down)
    fanHeight: b.fan * scale,
    yourBoxHeight: b.yourBox * scale,
    crossHeight: b.cross * scale,
    topGroupHeight: b.topGroup * scale,
  };
}

/**
 * Desktop cross: frozen 0.75× cards and horizontal offsets, one 15.75px gap.
 * @returns {ReturnType<typeof shortTrick>}
 */
export function trickCross() {
  const slot = cardAt(TIERS.slot);
  return oneGapCross(slot.width, slot.height, 72 - slot.width);
}

/**
 * Which cross slot a seat plays into: the slot mirrors the seat's position on
 * the ring (T2 — "a seat always plays toward the center along its axis").
 * @param {number} seat
 * @param {number} you
 * @param {number} [seats] total seat count
 * @returns {'bottom'|'top'|'left'|'right'}
 */
export function slotForSeat(seat, you, seats = 4) {
  const rel = (((seat - you) % seats) + seats) % seats;
  if (rel === 0) return 'bottom';
  if (seats === 4) {
    if (rel === 2) return 'top';
    // clockwise ring (T1): seat you+1 sits on the LEFT of the felt
    return rel === 1 ? 'left' : 'right';
  }
  if (rel < seats / 2) return 'left';
  return 'right';
}

/**
 * Ring band of a seat: bottom-center (you), top, or a side column.
 * @param {number} seat
 * @param {number} you
 * @param {number} [seats]
 * @returns {{band: 'bottom'|'top'|'left'|'right', outward: 'up'|'down'|'none'}}
 */
export function seatBand(seat, you, seats = 4) {
  const band = slotForSeat(seat, you, seats);
  return {
    band,
    // stacks hang OUTWARD from the chip (T1): above at the top seat, below elsewhere
    outward: band === 'top' ? 'up' : band === 'bottom' ? 'none' : 'down',
  };
}

/**
 * Card size at a tier (Zone B: card geometry is scale-invariant, §4).
 * @param {number} [tier]
 * @returns {{width: number, height: number, scale: number}}
 */
export function cardAt(tier = TIERS.hand) {
  return { width: CARD.width * tier, height: CARD.height * tier, scale: tier };
}

/**
 * Fan of your hand (T2): a row of 75×105 cards inside the felt's straight-edge
 * zone. Frozen numbers at the reference felt (mockup `.hand .card`): overlap
 * 30px = 40% of a card (the T2 maximum), step 45px, whole fan 615px wide
 * spanning x172–788 of the 960px felt — clear of the motif circles (x110–158).
 * Fewer cards ⇒ the fan closes ranks and re-centers (less overlap, never more).
 * @param {number} count cards held (13 at a King round start)
 * @param {number} [feltWidth] felt width in px (scales the zone)
 * @returns {{count: number, cardWidth: number, cardHeight: number, overlap: number,
 *            step: number, width: number, zone: number, fits: boolean, overlapRatio: number}}
 */
export function fanLayout(count, feltWidth = FELT_REF.width) {
  const n = Math.max(0, Math.floor(count));
  // The phone fan prioritises readable symbols as well as the touch floor.
  // Desktop and landscape keep the frozen full-size card geometry.
  const phoneTier = feltWidth <= PHONE_REF.width + 1e-9;
  const thumb = phoneTier ? phoneFan(feltWidth) : null;
  const cardW = thumb ? thumb.cardWidth : CARD.width;
  const cardH = thumb ? thumb.cardHeight : CARD.height;
  const phoneStep = thumb?.step;
  const zone = thumb ? thumb.zone
    : Math.min(FAN.zone, Math.max(cardW, feltWidth - 2 * FAN.edgeMargin));
  const full = tricksPerHand();
  if (n <= 1) {
    return {
      count: n, cardWidth: cardW, cardHeight: cardH, overlap: 0,
      step: cardW, width: n * cardW, zone, maxCount: full,
      fits: n * cardW <= zone, overlapRatio: 0, phone: phoneTier,
    };
  }
  // The frozen 30px overlap belongs to the FULL 13-card hand (13×75 − 12×30 =
  // 615 = the zone). Fewer cards ⇒ the fan closes ranks (T2), never opens
  // wider than the frozen overlap. On the phone tier the step is the
  // width-derived phone step (26 at 390, 23 at 360): the 13-card fan is the
  // geometry the phone box is authored for, and fewer cards close ranks.
  const overlap = phoneTier
    ? round(cardW - phoneStep, 4)
    : round(FAN.maxOverlap * Math.min(1, n / full), 4);
  const step = round(cardW - overlap, 4);
  const width = round(cardW + step * (n - 1), 4);
  return {
    count: n,
    cardWidth: cardW,
    cardHeight: cardH,
    overlap,
    step,
    width,
    zone,
    maxCount: full,
    fits: width <= zone + 1e-9,
    overlapRatio: round(overlap / cardW, 4),
    phone: phoneTier,
  };
}

/**
 * Opponent stack (T2/T1): n overlapped face-down minis, without a count badge.
 * totalHeight retains the legacy count allowance for conservative band sizing;
 * the stack centres on the chip, or docks beside it on short felt.
 * @param {number} count
 * @returns {{count: number, width: number, height: number, totalHeight: number,
 *            fitsChip: boolean, withinBand: boolean}}
 */
export function stackLayout(count) {
  const n = Math.max(0, Math.floor(count));
  const width = stackWidth(n);
  const totalHeight = n <= 0 ? 0 : MINI.height + MINI.countHeight;
  return {
    count: n,
    width,
    height: MINI.height,
    totalHeight,
    // The column layout centres the stack on the 140px chip and lets it
    // bleed ±7px past both sides (13 minis = 154px); the chip's readouts
    // stay fully visible, which is what the integrity rule guards.
    fitsChip: width <= CHIP.width,
    withinBand: totalHeight <= BANDS.topGroup - CHIP.height - CHIP.gap,
  };
}

/**
 * Width of a face-down stack: one 0.45× mini per held card, −24px overlap
 * (mockup `.minis`) ⇒ 13 minis = 154px, 1 mini = 34px.
 * @param {number} count
 * @returns {number}
 */
export function stackWidth(count) {
  const n = Math.max(0, Math.floor(count));
  if (n === 0) return 0;
  return MINI.width + (n - 1) * (MINI.width + MINI.overlap);
}

/**
 * Top seat group budget (table-v0 T1/T2): the reserved band is still 124 —
 * stack allowance 62 (mini 47 + legacy count allowance 15) + gap 8 +
 * chip 54 (avatar 36 + padding 16 + border 2) = 124. The removed count badge
 * leaves slack; short felt docks the stack beside the chip instead.
 * settings-v0 §4 Zone C also checks the text-only reading of the chip
 * (16 + 13×ts + 16): 45 / 48.25 / 51.5 → group 115 / 118.25 / 121.5, all ≤ 124.
 * @param {number} [ts] --ts ∈ {1, 1.25, 1.5}
 * @returns {{stack: number, gap: number, chip: number, height: number, budget: number,
 *            fits: boolean, slack: number, textChip: number, textHeight: number,
 *            textFits: boolean, textSlack: number, ts: number}}
 */
export function topGroupHeight(ts = 1) {
  const stack = MINI.height + MINI.countHeight; // 47 + 15 = 62 (Zone B, fixed)
  const gap = CHIP.gap; // 8
  const chip = CHIP.height; // 54 (avatar owns the chip height at every ts)
  const height = stack + gap + chip; // 124 — the frozen band, exactly
  const textChip = CHIP.textPadY * 2 + CHIP.text * ts; // §4 text-only variant
  const textHeight = stack + gap + textChip;
  return {
    stack,
    gap,
    chip,
    height,
    budget: BANDS.topGroup,
    fits: height <= BANDS.topGroup,
    slack: round(BANDS.topGroup - height, 4),
    textChip,
    textHeight,
    textFits: textHeight <= BANDS.topGroup,
    textSlack: round(BANDS.topGroup - textHeight, 4),
    ts,
  };
}

/**
 * Chip width is FROZEN at 140 whatever --ts says (Zone B); the name line
 * ellipsis-truncates instead of re-flowing (§4).
 * @param {number} [ts]
 * @returns {{width: number, height: number, contentWidth: number, ts: number}}
 */
export function chipBox(ts = 1) {
  return { width: CHIP.width, height: CHIP.height, contentWidth: CHIP.width - 72, ts };
}

/**
 * Legacy desktop panel insets, keeping furniture inside the oval corner arcs.
 * @returns {{left: number, right: number, top: number}}
 */
export function panelInsets() {
  return { ...PANEL_INSET };
}

/**
 * Ellipse value of a point against the felt's 180/120 corner arcs.
 * The top-left arc's center is (180, 120); a point is inside the oval (never
 * clipped by `overflow:hidden`) when the value is ≤ 1.
 * @param {number} x
 * @param {number} y
 * @param {{rx?: number, ry?: number}} [radii]
 * @returns {number}
 */
export function ovalClipValue(x, y, radii = {}) {
  const rx = radii.rx ?? 180;
  const ry = radii.ry ?? 120;
  const cx = radii.cx ?? rx;
  const cy = radii.cy ?? ry;
  const dx = (x - cx) / rx;
  const dy = (y - cy) / ry;
  return round(dx * dx + dy * dy, 6);
}

/**
 * Smallest left inset that keeps a `top`-anchored panel clear of the oval clip.
 * @param {number} [top]
 * @param {{rx?: number, ry?: number}} [radii]
 * @returns {number} 90.2 at top:16 with the frozen 180/120 radii
 */
export function minClearInset(top = PANEL_INSET.top, radii = {}) {
  const rx = radii.rx ?? 180;
  const ry = radii.ry ?? 120;
  if (top >= ry) return 0;
  const t = (ry - top) / ry;
  const inside = Math.sqrt(Math.max(0, 1 - t * t));
  return Math.max(0, round(rx * (1 - inside), 4));
}

/**
 * Horizontal clearance check for the in-felt corners vs the top seat group,
 * using the legacy oval-tier panel insets.
 * @param {{width?: number, ctxWidth?: number, scoreWidth?: number, groupWidth?: number}} [opts]
 * @returns {{ctxRight: number, groupLeft: number, groupRight: number, scoreLeft: number,
 *            ctxClear: boolean, scoreClear: boolean}}
 */
export function panelCollisions(opts = {}) {
  const width = opts.width ?? FELT_REF.width;
  const ctxWidth = opts.ctxWidth ?? 280; // T3: max width 280
  const scoreWidth = opts.scoreWidth ?? 261; // T3: ≈261 wide
  const groupWidth = opts.groupWidth ?? CHIP.width; // 140
  const ctxRight = PANEL_INSET.left + ctxWidth;
  const groupLeft = (width - groupWidth) / 2; // 410
  const groupRight = (width + groupWidth) / 2; // 550
  const scoreLeft = width - PANEL_INSET.right - scoreWidth;
  return {
    ctxWidth,
    scoreWidth,
    groupWidth,
    ctxRight,
    groupLeft,
    groupRight,
    scoreLeft,
    ctxClear: ctxRight <= groupLeft,
    scoreClear: scoreLeft >= groupRight,
  };
}

/**
 * Round-context box fit (settings-v0 §4 Zone C): 3 wrapped lines at ts inside
 * the 105px band between the two 16px margins.
 * @param {number} [ts]
 * @returns {{height: number, budget: number, fits: boolean}}
 */
export function ctxBoxFit(ts = 1) {
  const line = 14 * ts * 1.5; // 21 → 31.5 @1.5
  // settings-v0 §4: 3 wrapped lines + the panel padding inside the 105 band.
  // The mockup `.ifbox` padding is 10px vertical + a 1px border per side, so
  // @1.5 the natural box is 115.5 — the band wins and the box wraps (never
  // overflows): `capped` is true and `height` is the clamped 105.
  const padY = 10;
  const border = 1;
  const raw = 3 * line + 2 * padY + 2 * border;
  return {
    ts,
    line: round(line, 4),
    lines: 3,
    padY,
    raw: round(raw, 4),
    height: round(Math.min(raw, BANDS.fan), 4),
    budget: BANDS.fan,
    fits: raw <= BANDS.fan,
    capped: raw > BANDS.fan,
  };
}

/**
 * Motion durations (settings-v0 §7): reduced ⇒ 80ms fades and no pulse
 * (win-pulse becomes border emphasis, i.e. duration 0).
 * @param {boolean} reduced
 * @returns {{deal: number, play: number, winPulse: number, fade: number, reduced: boolean}}
 */
export function motionDurations(reduced) {
  if (reduced) return { deal: 80, play: 80, winPulse: 0, fade: 80, reduced: true };
  return { deal: 200, play: 150, winPulse: 300, fade: 0, reduced: false };
}

/**
 * Auction ladder (king-hud-v0 A1 / king/auction.py LADDER, frozen order):
 * `1+ 2+ 3+ 1− 4+ 5+ 6+ 2− 7+ 8+ 3− 9+ 10+ 11+ 12+ 13+`.
 * Points are 25×n up / 75×n down, matching server/king/auction.go.
 * Wire codes are ASCII (`1-`), the display glyph is the minus sign.
 * @returns {Array<{code: string, display: string, tricks: number, direction: 'up'|'down', points: number, pos: number}>}
 */
export function ladder() {
  const rungs = [];
  const push = (tricks, direction) => {
    const points = tricks * (direction === 'up' ? 25 : 75);
    rungs.push({
      code: `${tricks}${direction === 'up' ? '+' : '-'}`,
      display: `${tricks}${direction === 'up' ? '+' : '−'}`,
      tricks,
      direction,
      points,
      pos: rungs.length,
    });
  };
  push(1, 'up');
  push(2, 'up');
  push(3, 'up');
  push(1, 'down');
  push(4, 'up');
  push(5, 'up');
  push(6, 'up');
  push(2, 'down');
  push(7, 'up');
  push(8, 'up');
  push(3, 'down');
  for (let tricks = 9; tricks <= 13; tricks += 1) push(tricks, 'up');
  return rungs;
}

/**
 * Ladder position of a wire bid code; -1 when unknown.
 * @param {string|null|undefined} code e.g. `2-`
 * @returns {number}
 */
export function ladderPos(code) {
  const clean = normalizeBidCode(code);
  return ladder().findIndex((rung) => rung.code === clean);
}

/**
 * Normalize a bid code to the wire/ASCII form (`1−` → `1-`, `8` → `8+`).
 * @param {string|null|undefined} code
 * @returns {string}
 */
export function normalizeBidCode(code) {
  const raw = String(code ?? '').trim().replace(/−/g, '-');
  if (!raw) return '';
  if (/^\d+$/.test(raw)) return `${raw}+`;
  return raw;
}

/**
 * Rung classification for the K3 ladder strip: `cur` (the standing bid),
 * `legal` (strictly higher rungs — the oracle's `outranks`), `pref`
 * (preference-legal: equal points at or below the current rung, the oracle's
 * `can_prefer`) and `dead` (everything else).
 * @param {string|null|undefined} current the current best bid code, or null
 * @returns {Array<{code: string, display: string, points: number, direction: string,
 *                  pos: number, state: 'cur'|'legal'|'pref'|'dead'}>}
 */
export function ladderRungs(current) {
  const rungs = ladder();
  const pos = ladderPos(current);
  const best = pos >= 0 ? rungs[pos] : null;
  return rungs.map((rung) => {
    let state = 'dead';
    if (best) {
      if (rung.pos === best.pos) state = 'cur';
      else if (rung.pos > best.pos) state = 'legal';
      else if (rung.points === best.points && rung.pos <= best.pos) state = 'pref';
    }
    return { ...rung, state };
  });
}

/**
 * Points of a bid code (null when the code is not on the ladder).
 * @param {string|null|undefined} code
 * @returns {number|null}
 */
export function bidPoints(code) {
  const rung = ladder().find((r) => r.code === normalizeBidCode(code));
  return rung ? rung.points : null;
}

/**
 * The 6 negative mão targets, in fixed oracle order (king/scoring.py).
 * @returns {Array<{index: number, key: string, target: number}>}
 */
export function negativeTargets() {
  return [
    { index: 1, key: 'rule.no_tricks', target: -260 },
    { index: 2, key: 'rule.no_hearts', target: -260 },
    { index: 3, key: 'rule.no_queens', target: -200 },
    { index: 4, key: 'rule.no_kings_jacks', target: -240 },
    { index: 5, key: 'rule.no_king_hearts', target: -160 },
    { index: 6, key: 'rule.last_two', target: -180 },
  ];
}

/**
 * Column header labels of the K1 grid: M1..M6 (negativas) + F1..F4 (mãos de leilão).
 * @returns {Array<{label: string, kind: 'neg'|'festa', key: string|null, target: number|null}>}
 */
export function sheetColumns() {
  const neg = negativeTargets();
  return [
    ...neg.map((row) => ({ label: `M${row.index}`, kind: 'neg', key: row.key, target: row.target })),
    ...[7, 8, 9, 10].map((i) => ({ label: `F${i - 6}`, kind: 'festa', key: null, target: null })),
  ];
}

/**
 * Vazas per mão (King deals 13 cards → 13 tricks) — the K2 `n/13` denominator.
 * @returns {number}
 */
export function tricksPerHand() {
  return 13;
}

/**
 * Round a number (tests assert the frozen decimals exactly).
 * @param {number} value
 * @param {number} [digits]
 * @returns {number}
 */
export function round(value, digits = 2) {
  const f = 10 ** digits;
  return Math.round(value * f) / f;
}

/** Suit letters (protocol tokens) → identity glyphs. Data, not prose. */
export const SUIT_GLYPHS = Object.freeze({ C: '\u2663', D: '\u2666', H: '\u2665', S: '\u2660' });

/**
 * Split a card token (`10S`, `KH`, `7♦`) into rank + suit data.
 * @param {string} token
 * @returns {{token: string, rank: string, suit: string, glyph: string, red: boolean, black: boolean}}
 */
export function parseCard(token) {
  const raw = String(token ?? '').trim().toUpperCase();
  const match = raw.match(/^(\d+|[TJQKA])([CDHS])$/);
  const rank = match ? match[1] === 'T' ? '10' : match[1] : raw.replace(/[CDHS♣♦♥♠]/g, '');
  const letter = match
    ? match[2]
    : ({ '\u2663': 'C', '\u2666': 'D', '\u2665': 'H', '\u2660': 'S' })[raw.slice(-1)] || '';
  return {
    token: raw,
    rank,
    suit: letter,
    glyph: SUIT_GLYPHS[letter] || '',
    red: letter === 'H' || letter === 'D',
    black: letter === 'S' || letter === 'C',
  };
}

// KING-owned display hierarchy, not a shared ladder: Bridge owns its own table
// even though its rank strengths currently coincide. Trick resolution is engine-only.
const KING_RANKS = Object.freeze(['A', 'K', 'Q', 'J', '10', '9', '8', '7', '6', '5', '4', '3', '2']);
const KING_SUITS = Object.freeze(['D', 'C', 'H', 'S']);

/**
 * KING fan: optional trump first, then suit groups with descending strength.
 * @param {string} token
 * @param {string|null} [trump]
 * @returns {number}
 */
export function kingCardSortKey(token, trump = null) {
  const { suit, rank } = parseCard(token);
  const suitIndex = KING_SUITS.indexOf(suit);
  const rankIndex = KING_RANKS.indexOf(rank);
  const trumpFirst = suit === String(trump || '').toUpperCase() ? 0 : 1;
  return trumpFirst * 1000 + (suitIndex < 0 ? KING_SUITS.length : suitIndex) * 100
    + (rankIndex < 0 ? KING_RANKS.length : rankIndex);
}

/**
 * Felt scale factor for a viewport: the reference 960×640 felt capped by
 * 96vw/92vh, never enlarged (all frozen bands multiply by this).
 *
 * P4fit (Gitea #13): the live play surface no longer calls this — it uses
 * `fitScale` with the MEASURED chrome, because the 92vh cap of the 640px felt
 * ignores the header/frames the page actually stacks above the felt. Kept as
 * the frozen reference-scale helper (tests pin it).
 * @param {{width?: number, height?: number}} [viewport]
 * @returns {number} 1 at or above the reference size
 */
export function feltScale(viewport = {}) {
  const w = viewport.width ?? FELT_MAX.width;
  const h = viewport.height ?? FELT_MAX.height;
  return round(Math.min(1, (w * FELT_MAX.vw) / FELT_MAX.width, (h * FELT_MAX.vh) / FELT_MAX.height), 6);
}

/**
 * P4fit: the FALLBACK chrome the play screen reserves OUTSIDE the felt, in px,
 * at the base text scale (--ts = 1) — used only when the mount has no DOM to
 * measure (node pins, first paint before layout). The live surface MEASURES
 * the real bands instead (measuredChrome in table.mjs): the frozen numbers
 * under-count the real stack by ~5× at 1512×811 (the Gitea #13 regression),
 * so they are a floor for the budget, never the source of truth.
 *
 *   header   app bar: 56px min-height + 1px border
 *   topFrame  the table's top chrome row (ident + scoresheet + gear)
 *   bottomFrame  the bottom controls row (menu · round status · how-to)
 *   gap        the 12px flex gaps between the three #table children
 *
 * The hand fan is NOT chrome: it lives INSIDE the felt (the frozen 105px fan
 * band, table-v0 T2), so it rides the felt scale and needs no reservation.
 */
export const PLAY_CHROME = Object.freeze({
  header: 57,
  topFrame: 48,
  bottomFrame: 48,
  gap: 24,
});

/**
 * P4fit: the total FALLBACK chrome height the play screen reserves around the
 * felt (see PLAY_CHROME — the live surface measures the real bands).
 * @returns {number} 177 at the frozen numbers
 */
export function playChromeHeight() {
  return PLAY_CHROME.header + PLAY_CHROME.topFrame + PLAY_CHROME.bottomFrame + PLAY_CHROME.gap;
}

/**
 * P4fit: fold the MEASURED chrome bands of the play screen into the numbers
 * fitScale consumes. The mount reads the real bands (getBoundingClientRect of
 * the header, the table's top frame, the bottom controls row) and passes them
 * in; this helper is the pure, DOM-free fold:
 *
 *   chromeH = header + topFrame + bottomFrame + gaps
 *
 * `gaps` is the measured inter-band spacing (the #table flex gaps). Every
 * band defaults to the frozen PLAY_CHROME fallback when missing or
 * non-positive, so a partial measurement (a band not yet laid out) degrades
 * to the frozen budget instead of to zero — the felt can never be sized from
 * an under-counted chrome (the Gitea #13 regression: a fixed 57px header
 * under-counted the real ~270px stack at 1512×811).
 *
 * The hand fan is NOT chrome: it lives INSIDE the felt (the frozen 105px fan
 * band, table-v0 T2) and rides the felt scale, so it is never added to
 * chromeH — the mount still measures it (the `hand` field) so the tests can
 * pin that the fan stays inside the felt, but the budget excludes it.
 * @param {{header?: number, topFrame?: number, bottomFrame?: number,
 *          hand?: number, gaps?: number}} [bands]
 * @returns {{header: number, topFrame: number, bottomFrame: number, hand: number,
 *            gaps: number, chromeH: number}}
 */
export function measuredChrome(bands = {}) {
  const num = (v, fallback) => (Number(v) > 0 ? Number(v) : fallback);
  const header = num(bands.header, PLAY_CHROME.header);
  const topFrame = num(bands.topFrame, PLAY_CHROME.topFrame);
  const bottomFrame = num(bands.bottomFrame, PLAY_CHROME.bottomFrame);
  const hand = num(bands.hand, 0); // the fan lives inside the felt: never chrome
  const gaps = num(bands.gaps, PLAY_CHROME.gap);
  return {
    header,
    topFrame,
    bottomFrame,
    hand,
    gaps,
    chromeH: round(header + topFrame + bottomFrame + gaps, 4),
  };
}

/**
 * P4fit: the felt scale for the REAL available viewport — window size minus
 * the chrome actually on screen, FELT_MAX as the upper bound. Pure: the
 * mount measures the window and passes the numbers in, so the tests pin the
 * whole table of viewports without a DOM.
 *
 * The felt is centred inside #table, so the usable box is the viewport minus
 * the chrome bands; the scale is the largest that keeps the 960×640 reference
 * felt inside that box, capped at 1 (never enlarged — all frozen bands
 * multiply by it) and floored at 0.2 (legible, never clipped).
 *
 * `chromeH` is the MEASURED chrome at the current viewport (the mount reads
 * the real header / top frame / bottom frame / hand bands with
 * getBoundingClientRect and passes the sum in). When it is absent the frozen
 * PLAY_CHROME fallback is used — the node pins and the first paint.
 * `minimum` expands the authored extent without changing the device tier.
 * @param {{viewportW?: number, viewportH?: number, chromeH?: number,
 *          minimum?: {width: number, height: number}}} [opts]
 * @returns {{scale: number, feltW: number, feltH: number, boxW: number, boxH: number,
 *            availW: number, availH: number, fits: boolean, chromeH: number}}
 */
export function fitScale(opts = {}) {
  const deviceW = Number(opts.viewportW) > 0 ? Number(opts.viewportW) : FELT_MAX.width;
  const deviceH = Number(opts.viewportH) > 0 ? Number(opts.viewportH) : FELT_MAX.height;
  const vw = Math.max(deviceW, opts.minimum?.width || 0);
  const vh = Math.max(deviceH, opts.minimum?.height || 0);
  const chromeH = Number(opts.chromeH) > 0 ? Number(opts.chromeH) : playChromeHeight();
  const availW = Math.max(1, vw);
  const availH = Math.max(1, vh - chromeH);
  // P4c: the reference SHAPE follows the available box. A portrait phone
  // available box (h > w — the phone's own aspect, not just 9:16.5) is served
  // by the portrait phone reference, height-driven: the felt fills the
  // height, the width follows the reference pair — not the 0.39 postage
  // stamp the 3:2 reference letterboxed to. The 0.96vw/0.92vh envelope is
  // the desktop tray contract (the letterbox margins); on the phone the box
  // is authored FILL (0.92w / 0.85h are the acceptance MINIMA), so the
  // phone tier is capped only by the box itself and never upscales past…
  // the 650-tall reference is the fill GOAL at the width the box can hold.
  // P4c: a SHORT box (a landscape phone, 844×390) is neither portrait nor a
  // desktop window: the 640-tall desktop budget letterboxes it to a 317×193
  // stamp whose 217px cross hangs out of the felt. The short tier keeps the
  // desktop Zone B card (75×105 — the 615px fan fits the wide box) but fills
  // the WIDTH: the felt is the full available box, the phone cross bands
  // (97.5×148.5) ride centred inside it, and the in-felt panels anchor at
  // the phone inset so they clear the cross (Gitea #15).
  const portraitBox = availH > availW;
  const shortBox = !portraitBox && isShortBox(deviceW, deviceH);
  const portrait = portraitBox ? PHONE_REF : FELT_MAX;
  const tray = portraitBox ? { vw: 1, vh: 1 } : FELT_MAX;
  const raw = shortBox
    ? Math.min(availW / Math.max(1, availH * 1.5), 2.5)
    : Math.min(
      1,
      (availW * tray.vw) / portrait.width,
      (availH * tray.vh) / portrait.height,
    );
  // P4c: rounding half-up can land the box a fraction of a px ABOVE the
  // available box (320×568 @ chrome 181: raw 0.5953848… → feltH 387.0003 vs
  // availH 387) — the fit invariant is exact, so the scale rounds DOWN.
  const scale = round(Math.max(0.2, Math.floor(raw * 1e6) / 1e6), 6);
  const feltW = shortBox ? availW : round(portrait.width * scale, 4);
  const feltH = shortBox ? availH : round(portrait.height * scale, 4);
  // The 0.2 legibility floor is a legibility guarantee, not a fit guarantee:
  // on the DESKTOP reference it can overshoot the raw box (150×300 minus the
  // chrome holds 192×128 at the floor — not fitting), while the phone
  // reference still reports honestly. `fits` answers the raw fit.
  const fits = feltW <= availW + 1e-9 && feltH <= availH + 1e-9;
  // Keep the frozen reference-pair metrics and furniture scale above.
  // Tablet and desktop paint the available box, without enlarging cards.
  const tier = layoutTier(deviceW, deviceH);
  const fillsBox = tier === 'tablet' || tier === 'desktop';
  return {
    scale,
    feltW,
    feltH,
    boxW: fillsBox ? availW : feltW,
    boxH: fillsBox ? availH : feltH,
    availW,
    availH,
    chromeH,
    fits,
  };
}

/**
 * CSS custom properties for the felt, all bands derived from the frozen
 * geometry (table-v0 T1/T2) at the given scale. `--fs:1` reproduces the
 * mockup pixel-for-pixel.
 * @param {number} [scale]
 * @returns {Record<string, number>}
 */
export function feltVars(scale = 1, ref = FELT_REF) {
  if (ref.tier === 'tablet') {
    // Share the compact panel budget, but never its small opponent/hand tier.
    // Insets include the 7px overhang of a full opponent fan on a 140px chip.
    const width = ref.width * scale;
    const height = ref.height * scale;
    return {
      ...feltVars(1), ...shortVars(width, height),
      fs: 1, fb: 16, yb: 16 + CARD.height + 16,
      tt: 16, sg: round(height * .42, 4), si: 32,
      cw: CHIP.width, ch: CHIP.height, sgap: CHIP.gap, av: CHIP.avatar,
      cpady: CHIP.padY, cpadx: CHIP.padX, cct: chipBox().contentWidth,
      cw2: CARD.width, ch2: CARD.height,
      mw: MINI.width, mh: MINI.height, mo: MINI.overlap, mch: MINI.countHeight,
      pl: 24, pr: 24, pt: 16, st: 16, sh: 124,
      sw: Math.min(280, width / 2 - CHIP.width / 2 - 40),
      cb: round((height - trickGeometry('tablet').height) / 2, 4),
      cc: height / 2, ox: 24, oy: 24,
    };
  }
  const g = bandGeometry(ref.height * scale);
  const insets = panelInsets();
  // P4c: on the phone reference the panels anchor at the phone insets and the
  // cards are the phone tier (cw2/ch2 ride the felt), not the desktop 75×105.
  const phone = ref === PHONE_REF;
  const insets2 = phone ? { left: 12, right: 12, top: 8 } : insets;
  const thumb = phone ? phoneFan(ref.width) : null;
  const chipW = phone ? 96 : CHIP.width;
  const chipH = CHIP.height;
  // P4c (#15): the score panel's own band — BELOW the rendered top seat group
  // (chip 54 + gap 4 + stack 47+2+15 = 122 reference px, auction badges may
  // add ~20 more) and ABOVE the side seats (sg 222) and the cross (cb 162):
  // top 10 + group ≤142 + clearance 8 ⇒ 150 reference px, scaled with the
  // felt. The desktop panel keeps the frozen top:16 inset (no --st).
  const vars = {
    fs: scale,
    fb: g.fanBottom,
    yb: g.yourBoxBottom,
    cb: g.crossBottom,
    cc: g.crossCenter,
    tt: g.topGroupTop,
    sg: g.sideGroupTop,
    si: SIDE_INSET * scale * (phone ? 0.25 : 1),
    pl: insets2.left * scale,
    pr: insets2.right * scale,
    pt: insets2.top * scale,
    ox: 180 * scale * (phone ? 0.3 : 1),
    oy: 120 * scale * (phone ? 0.3 : 1),
    ml: (phone ? 16 : MOTIF.inset) * scale,
    mb: (phone ? 6 : MOTIF.bottom) * scale,
    cw: chipW * scale,
    ch: chipH * scale,
    sgap: (phone ? 4 : CHIP.gap) * scale,
    av: (phone ? 28 : CHIP.avatar) * scale,
    cpady: (phone ? 4 : CHIP.padY) * scale,
    cpadx: (phone ? 6 : CHIP.padX) * scale,
    cct: (phone ? chipW - 44 : chipBox().contentWidth) * scale,
    // Hand cards keep their touch floor independently of the furniture scale.
    cw2: thumb ? thumb.cardWidth : CARD.width * scale,
    ch2: thumb ? thumb.cardHeight : CARD.height * scale,
    mw: MINI.width * scale,
    mh: MINI.height * scale,
    mo: MINI.overlap * scale,
    mch: MINI.countHeight * scale,
  };
  // P4c attempt #10 (#15): the score row's own band — top and HEIGHT both
  // derived from the phone bands at the scale the felt RENDERS at
  // (phoneVarScale, ≥ the 44px card floor), not the bare fit scale, so the
  // row sits below the rendered top seat group and above the cross.
  if (phone) {
    vars.st = phoneScoreTop(Number(ref.height) * scale, scale);
    vars.sh = phoneScoreBandHeight(Number(ref.height) * scale, scale);
  }
  // P4c (#15): the side seat groups are the widest in-felt furniture — the
  // compact score row must clear them horizontally too, so the panel's own
  // width is capped to the open centre column (felt − 2×(side inset + chip
  // width + clearance)) and the row is authored to fit inside it.
  if (phone) vars.sw = Math.max(120, PHONE_REF.width - 2 * (vars.si + vars.cw + 8));
  return vars;
}

/**
 * Motif circle clearance (identity-v0 §6 / table-v0): the bottom-left corner
 * point of the 48px circle at left:110, bottom:10 — (110, 630) — against the
 * bottom-left arc (center 180, height−120) → 0.992 ≤ 1, so it sits INSIDE the
 * oval clip and is never cut.
 * @param {{width?: number, height?: number}} [felt]
 * @returns {number}
 */
export function motifClipValue(felt = FELT_REF) {
  return ovalClipValue(MOTIF.inset, felt.height - MOTIF.bottom, {
    rx: 180, ry: 120, cx: 180, cy: felt.height - 120,
  });
}

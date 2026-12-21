/**
 * #307: pure placement of the Bridge bidding dock in the action band.
 *
 * The band runs from the screen top (y = 0) to the rendered top of the player's hand. When the whole
 * panel fits it is centred on the viewport's x axis and on the band's midpoint. When it does not fit
 * it slides to the nearest free spot, and when even that is too small it is bounded to the free band
 * and scrolls natively (the head with Close stays sticky): nothing is squeezed, hidden or pushed under
 * the hand. No engine rules live here.
 */

/** Clear gap kept between the dock, the hand and the status row (CSS px). */
export const DOCK_GAP = 8;
/** Never bound the dock below this height: head + a first row of controls. */
export const MIN_DOCK = 96;
/** Below this viewport width / height the dock starts closed behind a "Bid" button. */
export const COMPACT_W = 420;
export const COMPACT_H = 560;

/**
 * @param {number} viewW viewport width (CSS px)
 * @param {number} viewH viewport height (CSS px)
 * @returns {boolean} true when the dock should start closed behind its opener
 */
export function dockCompact(viewW, viewH) {
  return viewW < COMPACT_W || viewH < COMPACT_H;
}

/**
 * @param {{viewW: number, handTop: number, topLimit: number, boxW: number, boxH: number,
 *   originX?: number, originY?: number}} a viewport-coordinate inputs; `origin*` is the viewport
 *   position of the dock's containing block (0 for a fixed dock).
 * @returns {{left: number, top: number, maxHeight: number|null, fits: boolean, centered: boolean}}
 *   left/top are relative to the containing block; `maxHeight` is set only when the dock must scroll.
 */
export function dockPlacement(a) {
  const originX = a.originX || 0;
  const originY = a.originY || 0;
  const boxW = Math.max(0, Math.min(a.boxW, a.viewW - 2 * DOCK_GAP));
  const left = a.viewW / 2 - boxW / 2 - originX;
  const upper = Math.max(0, a.topLimit) + DOCK_GAP;
  const lower = a.handTop - DOCK_GAP;
  const ideal = a.handTop / 2 - a.boxH / 2;
  if (ideal >= upper && ideal + a.boxH <= lower) {
    return { left, top: ideal - originY, maxHeight: null, fits: true, centered: true };
  }
  if (a.boxH <= lower - upper) {
    const top = Math.min(Math.max(ideal, upper), lower - a.boxH);
    return { left, top: top - originY, maxHeight: null, fits: true, centered: false };
  }
  const maxHeight = Math.max(MIN_DOCK, lower - upper);
  return { left, top: upper - originY, maxHeight, fits: false, centered: false };
}

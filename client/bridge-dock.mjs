/** Live controls use the field's clear lane. dockPlacement retains the #307
 * top-of-screen API for callers with only a hand and strip measurement. */

/** Clear gap kept between the dock, the hand and the status row (CSS px). */
export const DOCK_GAP = 8;
/** The opener uses only the seat-free action rectangle, in viewport coordinates. */
export function bidOpenerPlacement(space, box) {
  return { left: space.x + (space.w-box.width)/2, top: space.y + (space.h-box.height)/2, maxHeight: null };
}

/** Keep the hand exposed. Only a genuinely oversized panel may scroll. */
export function bidPanelPlacement(space, box) {
  const available = Math.max(0, space.h);
  const height = Math.min(available, box.height);
  return { ...bidOpenerPlacement(space, {width:box.width,height}),
    maxHeight: height < box.height ? available : null };
}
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
  const maxHeight = Math.max(0, lower - upper);
  return { left, top: upper - originY, maxHeight, fits: false, centered: false };
}

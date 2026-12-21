// Sueca phone hand fan (Gitea #316): a ten-card fan sized from the authored
// stage width, never from the shared thirteen-card KING `phoneFan`.
//
// A card in the overlapped fan exposes only `step` px of its box to a finger
// (the neighbour above paints over the rest), so the step IS the hit width.
// It never drops below MIN_EXPOSE; when the stage is narrower than the fan the
// stage keeps its authored size and the felt pans by touch (#263 doctrine).

/** Face width/height of the shared phone card art. */
export const FAN_CARD = Object.freeze({ w: 44, h: 62 });
/** Minimum exposed (all-hit) width of every card but the topmost, CSS px (#276 c4244). */
export const MIN_EXPOSE = 28;
/**
 * Browsers hit-test a hair (<1px) past a card's exposed edge in favour of the card on top,
 * measured with a 1px elementFromPoint grid: a pitch of exactly 28 yields 27 all-hit pixels.
 * One spare pixel makes the exposed run a true >=28 CSS px.
 */
export const HIT_SLACK = 1;
/** Largest real Sueca hand. */
export const SUECA_HAND = 10;
/** Smallest pitch (and therefore smallest exposed run) any card may have. */
export const MIN_STEP = MIN_EXPOSE + HIT_SLACK;
/** Largest pitch: wider spreads gain nothing on a phone and push the fan to the edges. */
export const MAX_STEP = 32;
/** Horizontal breathing room kept on both sides of the fan inside the stage. */
export const FAN_PAD = 8;

/**
 * Authored stage width the fan alone needs at the minimum pitch.
 * @param {number} cards cards in the hand
 * @param {number} [reserve] extra width beside the fan (landscape self chip)
 * @returns {number}
 */
export function fanFloorWidth(cards, reserve = 0) {
  return 2 * FAN_PAD + FAN_CARD.w + Math.max(0, cards - 1) * MIN_STEP + reserve;
}

/**
 * Fan spec for the phone card tier.
 * @param {number} stageW authored stage width in CSS px
 * @param {number} cards cards in the hand (1..10)
 * @param {number} [reserve] width the fan must leave free beside it
 * @returns {{cardWidth: number, cardHeight: number, step: number}}
 */
export function suecaFan(stageW, cards, reserve = 0) {
  const gaps = Math.max(0, cards - 1);
  const room = stageW - 2 * FAN_PAD - FAN_CARD.w - reserve;
  // Whole pixels keep every exposed edge on the pixel grid; clamp last so a
  // too-narrow stage yields the minimum (and scrolls) instead of overlapping.
  const fitted = gaps === 0 ? MAX_STEP : Math.floor(room / gaps);
  // A Sueca hand never exceeds 10 cards. The shared KING/#264 stage fixture mounts this
  // table with 13, whose released pitch is the 28px phone-fan pitch: keep it unchanged.
  const oversize = cards > SUECA_HAND;
  const step = oversize ? MIN_EXPOSE : Math.max(MIN_STEP, Math.min(MAX_STEP, fitted));
  return { cardWidth: FAN_CARD.w, cardHeight: FAN_CARD.h, step };
}

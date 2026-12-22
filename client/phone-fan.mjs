// Phone fan geometry: expose at least 60% of every face, including its pip.

/**
 * Fit thirteen thumb-sized cards without hiding their centre symbols.
 * At the 360px support floor the 44px touch and 60% exposure floors need
 * 360.8px; centring spends less than half a pixel at either viewport edge.
 * @param {number} width available felt width in CSS pixels
 * @returns {{cardWidth: number, cardHeight: number, step: number, zone: number}}
 */
export function phoneFan(width) {
  const cardWidth = 44;
  // Quantise down to the precision fanLayout emits, never past the inset.
  const fittedStep = Math.floor(Math.min(28, (width - 8 - cardWidth) / 12) * 1e4) / 1e4;
  const step = Math.max(cardWidth * .6, fittedStep);
  return { cardWidth, cardHeight: 62, step, zone: Math.max(width - 8, cardWidth + 12 * step) };
}

/** The same full-hand pitch is used in CSS and on a partial mid-deal mount. */
export function compactFan(width, count = 13) {
  const spec = phoneFan(width);
  return { ...spec, overlap: spec.cardWidth - spec.step,
    width: count ? spec.cardWidth + (count - 1) * spec.step : 0 };
}

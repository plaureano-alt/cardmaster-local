/** Keep non-modal reading panels entirely above the rendered hand hit region. */

/**
 * The hover lift is included so moving onto a card cannot enter the panel.
 * @param {number} viewportHeight
 * @param {Array<{top: number}>} cards rendered (including rotated) card bounds
 * @returns {number} bottom edge of the overlay's hit region, in viewport pixels
 */
export function overlayHandTop(viewportHeight, cards) {
  return Math.max(0, Math.min(viewportHeight, ...cards.map((r) => r.top - 12)));
}

/**
 * Publish the live fan boundary on the common host of help and scoresheet.
 * Re-measure after layout, rotation, hand changes and viewport changes.
 * @param {HTMLElement} host
 * @returns {() => void} disconnect all observers/listeners
 */
export function watchHandOverlay(host) {
  const win = host.ownerDocument?.defaultView;
  if (!win?.requestAnimationFrame || !host.style || !host.getBoundingClientRect) return () => {};
  let frame = null;
  const measure = () => {
    frame = null;
    const cards = [...host.querySelectorAll('.hand .cardbtn')]
      .map((card) => card.getBoundingClientRect());
    const top = overlayHandTop(win.innerHeight, cards);
    host.style.setProperty('--overlay-hand-top', `${top}px`);
  };
  const schedule = () => {
    if (frame === null) frame = win.requestAnimationFrame(measure);
  };
  const resize = win.ResizeObserver ? new win.ResizeObserver(schedule) : null;
  resize?.observe(host);
  const felt = host.querySelector('.felt');
  if (felt) resize?.observe(felt);
  const mutations = win.MutationObserver ? new win.MutationObserver(schedule) : null;
  mutations?.observe(host, { childList: true, subtree: true, attributes: true, attributeFilter: ['class'] });
  win.addEventListener('resize', schedule);
  win.addEventListener('scroll', schedule, true);
  win.visualViewport?.addEventListener('resize', schedule);
  measure();
  return () => {
    resize?.disconnect();
    mutations?.disconnect();
    win.removeEventListener('resize', schedule);
    win.removeEventListener('scroll', schedule, true);
    win.visualViewport?.removeEventListener('resize', schedule);
    if (frame !== null) win.cancelAnimationFrame(frame);
  };
}

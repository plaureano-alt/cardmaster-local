/** Compact declaration furniture. The auction's two-column tray is unchanged. */

/** The smallest fitted phones need the entire clear lane rather than a
 * symmetric window about the midpoint of the screen top and first card. */
export function fittedDeclarationBand(host, profile, cardTop) {
  const felt = host.querySelector('.felt').getBoundingClientRect();
  const land = profile === 'landscape';
  const top = land ? felt.top + (felt.height < 270 ? 0 : 54) : felt.height < 560 ? felt.top + 114 : 0;
  const bottom = land ? cardTop : Math.min(cardTop, host.querySelector('.band-bottom').getBoundingClientRect().top);
  return { left: felt.left, width: felt.width, top, bottom: top ? bottom : cardTop };
}

/**
 * Widest useful centred shelf, bounded by the visible felt and every seat/card.
 * Prefer a readable width over a tall narrow strip; excess content can scroll.
 * @param {{left:number,top:number,right:number,bottom:number}} felt
 * @param {Array<{left:number,top:number,right:number,bottom:number}>} obstacles
 * @param {number} desiredWidth natural width of the translated control group
 * @param {number} minHeight heading plus one usable control
 * @returns {{left:number,top:number,width:number,height:number}|null}
 */
export function declarationShelf(felt, obstacles, desiredWidth, minHeight) {
  const gap = 4;
  const bounds = { left: felt.left + gap, right: felt.right - gap,
    top: felt.top + gap, bottom: felt.bottom - gap };
  const cx = (bounds.left + bounds.right) / 2;
  const blocks = obstacles.filter(r => r.right > r.left && r.bottom > r.top).map(r => ({
    left: r.left - gap, right: r.right + gap, top: r.top - gap, bottom: r.bottom + gap,
  }));
  const ys = [...new Set([bounds.top, bounds.bottom, ...blocks.flatMap(r => [r.top, r.bottom])])]
    .filter(y => y >= bounds.top && y <= bounds.bottom).sort((a, b) => a - b);
  let best = null;
  let score = 0;
  for (const top of ys) for (const bottom of ys) {
    const height = bottom - top;
    if (height < minHeight) continue;
    let left = bounds.left, right = bounds.right;
    for (const r of blocks) {
      if (r.top >= bottom || r.bottom <= top) continue;
      if (r.right <= cx) left = Math.max(left, r.right);
      else if (r.left >= cx) right = Math.min(right, r.left);
      else { left = right = cx; break; }
    }
    const width = Math.min(desiredWidth, 2 * Math.min(cx - left, right - cx));
    if (width < 128) continue;
    const value = width * Math.min(height, 200);
    if (value > score) { score = value; best = {left: cx - width / 2, top, width, height}; }
  }
  return best;
}

/**
 * Fit natural-sized, centred controls in a safe shelf. On constrained screens
 * the content scrolls, never the hand/seat beneath it. The existing auction
 * chip remains the fallback when only a shallow/off-axis shelf is available.
 * @param {HTMLElement} panel
 * @param {{left:number,top:number,right:number,bottom:number}} felt
 * @param {Array<DOMRect>} obstacles
 * @param {{left:number,top:number,width:number,height:number}} fallback
 * @returns {{bandHeight:number}}
 */
export function positionDeclarationDock(panel, felt, obstacles, fallback) {
  // Measure real translated buttons, not guessed character counts. Start wide
  // so a previous narrow layout cannot feed wrapped widths back into this fit.
  const folded = panel.classList.contains('off');
  const controls = panel.querySelector('.auc-controls');
  const scrollTop = controls?.scrollTop || 0;
  panel.classList.remove('off');
  panel.style.setProperty('--decl-w', '420px');
  panel.style.setProperty('--decl-h', 'none');
  const groups = [...panel.querySelectorAll('.ownctl')];
  const naturalWidth = groups.length ? Math.max(...groups.map(group =>
    [...group.querySelectorAll('button')].reduce((sum, b) => sum + b.getBoundingClientRect().width, 0)
      + Math.max(0, group.querySelectorAll('button').length - 1) * 8)) + 18 : 320;
  const heading = panel.querySelector('h3')?.getBoundingClientRect().height || 18;
  const buttonHeight = panel.querySelector('button')?.getBoundingClientRect().height || 40;
  const minHeight = heading + buttonHeight + 26;
  const doc = panel.ownerDocument;
  const viewport = doc?.getElementById?.('king-stage') ? null : doc?.defaultView?.visualViewport;
  const visible = viewport ? {left: Math.max(felt.left, viewport.offsetLeft), top: Math.max(felt.top, viewport.offsetTop),
    right: Math.min(felt.right, viewport.offsetLeft + viewport.width), bottom: Math.min(felt.bottom, viewport.offsetTop + viewport.height)} : felt;
  const shelf = declarationShelf(visible, obstacles, Math.min(420, naturalWidth), minHeight) || fallback;
  panel.style.setProperty('--decl-w', `${shelf.width}px`);
  panel.style.setProperty('--decl-h', `${shelf.height}px`);
  const height = panel.getBoundingClientRect().height;
  panel.style.setProperty('--decl-x', `${shelf.left}px`);
  panel.style.setProperty('--decl-y', `${shelf.top + Math.max(0, (shelf.height - height) / 2)}px`);
  // Keep keyboard scrolling native, and expose the scroll region only when it
  // actually overflows. Focused buttons are scrolled into this bounded region.
  const overflowing = controls && controls.scrollHeight > controls.clientHeight;
  controls?.setAttribute('tabindex', overflowing ? '0' : '-1');
  const hint = panel.querySelector('.decl-scroll');
  if (hint) hint.hidden = !overflowing;
  panel.classList.remove('narrow');
  panel.classList.remove('compact');
  if (shelf.height < minHeight) panel.classList.add('tight');
  else panel.classList.remove('tight');
  // Unbounded measurement resets native scrolling. Preserve manual position,
  // then keep a focused control fully visible in the newly bounded region.
  if (controls) {
    controls.scrollTop = scrollTop;
    const focused = panel.ownerDocument?.activeElement;
    if (focused && controls.contains(focused)) {
      const target = focused.getBoundingClientRect();
      const region = controls.getBoundingClientRect();
      if (target.bottom > region.bottom) controls.scrollTop += target.bottom - region.bottom;
      else if (target.top < region.top) controls.scrollTop -= region.top - target.top;
    }
  }
  if (folded) panel.classList.add('off');
  return {bandHeight: shelf.height};
}

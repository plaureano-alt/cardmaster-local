/** Pure placement for KING's compact, unpaged right-hand action column. */

/** The fitted layout reserves a side lane, rather than growing the page. */
export function fittedActionRail(felt, landscape) {
  if (landscape) {
    // Share the inactive trick lane rather than evicting East or its speech.
    const width = Math.min(280, felt.width - 344);
    const top = felt.height < 270 ? 6 : 58;
    return { left: felt.left + (felt.width-width)/2, top: felt.top + top, width,
      height: felt.height - top - 78 };
  }
  const width = Math.floor(felt.width / 2) - 8;
  const top = 134;
  return { left: felt.right - width - 4, top: felt.top + top, width,
    height: felt.height - top - 134 };
}

/**
 * Choose a right-anchored clear rectangle, preserving all authored play zones.
 * The caller includes the centre cross, seats, infoboxes and transformed hand.
 * @param {{left:number,top:number,right:number,bottom:number}} felt
 * @param {Array<{left:number,top:number,right:number,bottom:number}>} obstacles
 * @param {number|((width:number) => number)} minimumHeight full snapshot height at each candidate width
 * @returns {{left:number,top:number,width:number,height:number}}
 */
export function compactActionRailBox(felt, obstacles = [], minimumHeight = 40) {
  const gap = 4, right = felt.right - gap;
  const xs = [...new Set([Math.max(felt.left + gap, right - 220),
    ...obstacles.map(r => r.right + gap)])].filter(x => x <= right - 40);
  const ys = [...new Set([felt.top + gap,
    ...obstacles.map(r => r.bottom + gap)])];
  const bottoms = [...new Set([felt.bottom - gap,
    ...obstacles.map(r => r.top - gap)])];
  let best = { left: right - 100, top: felt.top + gap, width: 100, height: 0 };
  let score = 0;
  const heights = new Map();
  const requiredHeight = width => {
    if (!heights.has(width)) heights.set(width,
      typeof minimumHeight === 'function' ? minimumHeight(width) : minimumHeight);
    return heights.get(width);
  };
  for (const left of xs) for (const top of ys) for (const bottom of bottoms) {
    const width = right - left, height = bottom - top;
    if (height < requiredHeight(width) || width > 220) continue;
    if (obstacles.some(r => left < r.right + gap && right > r.left - gap
      && top < r.bottom + gap && bottom > r.top - gap)) continue;
    // A tall column matters more than a wide panel; cap useful label width.
    const value = height * Math.min(width, 120);
    if (value > score) {
      score = value;
      best = { left, top, width, height };
    }
  }
  // Preserve #264 geometry and 40px targets when the page is too small.
  return score ? best : { left: felt.right + gap, top: felt.top, width: 220,
    height: Math.max(requiredHeight(220), felt.bottom - felt.top) };
}

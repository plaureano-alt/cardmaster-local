/** Completed-trick memory, independent of disposable state/event render folds. */

/** @returns {{plays: Array<{seat:number, card:string}>, last: object|null, pending: object|null, number:number}} */
export function emptyTrickMemory() {
  return { plays: [], last: null, pending: null, number: 1 };
}

/**
 * Fold one wire frame without mutating prior memory. Only a completed quartet
 * is published; partial plays never replace the last completed trick.
 * @param {ReturnType<typeof emptyTrickMemory>} memory
 * @param {Record<string, any>} frame
 * @returns {ReturnType<typeof emptyTrickMemory>}
 */
export function foldLastTrick(memory, frame) {
  if (frame.t === 'hand_started') return emptyTrickMemory();
  if (frame.t === 'state') {
    const plays = frame.trick?.plays;
    return { ...memory,
      last: frame.last_trick === undefined ? memory.last : frame.last_trick === null ? null
        : { ...frame.last_trick, plays: (frame.last_trick.plays || []).map((p) => ({ ...p })) },
      number: frame.trick_number || memory.number,
      plays: Array.isArray(plays) ? plays.map((p) => ({ seat: p.seat, card: p.card })) : [],
    };
  }
  if (frame.t === 'trick_played') {
    const plays = memory.plays.filter((p) => p.seat !== frame.seat);
    return { ...memory, pending: null, plays: [...plays, { seat: frame.seat, card: frame.card }] };
  }
  if (frame.t === 'trick_won') {
    const last = memory.plays.length === 4
      ? { plays: memory.plays.map((p) => ({ ...p })), number: memory.number, winner: frame.seat }
      : memory.last;
    return { plays: [], last, pending: memory.plays.length === 4 ? last : memory.pending,
      number: memory.number + 1 };
  }
  return memory;
}

/**
 * Find a compact readout in the upper-left quadrant of exposed felt. Boxes
 * use viewport coordinates (including transformed seat/card bounds).
 * @param {{left:number, top:number, right:number, bottom:number}} felt
 * @param {Array<{left:number, top:number, right:number, bottom:number}>} obstacles
 * @param {{width:number, height:number}} size
 * @param {{width:number, height:number}} corner Top-left rounded clipping region.
 * @returns {{left:number, top:number, width:number, height:number}|null}
 */
export function lastTrickBox(felt, obstacles, size = { width: 132, height: 46 }, corner = { width: 0, height: 0 }) {
  // Conservatively reserve the rounded corner's bounding box, not just the
  // rectangular felt bounds: overflow:hidden otherwise clips the first line.
  obstacles = [...obstacles, { left: felt.left, top: felt.top,
    right: felt.left + corner.width, bottom: felt.top + corner.height }];
  const gap = 4;
  const right = (felt.left + felt.right) / 2;
  const bottom = (felt.top + felt.bottom) / 2;
  const xs = [felt.left + gap, ...obstacles.map((r) => r.right + gap)].sort((a, b) => a - b);
  const ys = [felt.top + gap, ...obstacles.map((r) => r.bottom + gap)].sort((a, b) => a - b);
  for (const top of ys) for (const left of xs) {
    if (left < felt.left + gap || top < felt.top + gap
      || left + size.width > right - gap || top + size.height > bottom - gap) continue;
    if (obstacles.some((r) => left < r.right + gap && left + size.width > r.left - gap
      && top < r.bottom + gap && top + size.height > r.top - gap)) continue;
    return { left, top, ...size };
  }
  return null;
}

/** Measure live furniture after fitting; never cover a playable slot or HUD. */
export function positionLastTrick(host) {
  const felt = host.querySelector('.felt');
  const panel = felt?.querySelector('.last-trick');
  if (!panel) return;
  const bounds = felt.getBoundingClientRect();
  const win = felt.ownerDocument?.defaultView;
  const radius = win?.getComputedStyle?.(felt).borderTopLeftRadius?.split(/\s+/).map(Number.parseFloat) || [0];
  const corner = { width: radius[0] || 0, height: radius[1] ?? radius[0] ?? 0 };
  const obstacles = [...host.querySelectorAll(
    '.seatg, .trick, .hand, .hand .cardbtn, .ifbox, .roundbanner, .movenotice, .auction-dock, .invite-strip, .invite-panel, .frame',
  )].map((el) => el.getBoundingClientRect()).filter((r) => r.width > 0 && r.height > 0);
  const box = lastTrickBox(bounds, obstacles, undefined, corner);
  panel.hidden = !box;
  if (box) panel.setAttribute('style', `left:${box.left - bounds.left - (felt.clientLeft || 0)}px;top:${box.top - bounds.top - (felt.clientTop || 0)}px;width:${box.width}px;height:${box.height}px`);
}

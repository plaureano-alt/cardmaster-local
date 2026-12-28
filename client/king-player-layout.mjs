/** King-only measured seat sizing and symmetric live played-card envelope. */

import { bidGridModel } from './king-auction-grid.mjs';

const BID_GRID_WIDTH = bidGridModel().geometry.width;
const px = value => Number.parseFloat(value) || 0;
const overlap = (a, b, gap = 6) => a.left < b.right + gap && a.right > b.left - gap
  && a.top < b.bottom + gap && a.bottom > b.top - gap;

/** Per-mount resting geometry, reapplied after keyed table patches. */
export function kingLayoutCache() {
  let entry = null;
  const selectors = ['.chip.king-seat', '.trick:not(.trick-mini):not(.trick-exit)',
    '.trick:not(.trick-mini):not(.trick-exit) .slot', '.last-trick', '.ifbox.score',
    '.ifbox-icon', '.last-trick .trick-box', '.seatg.short'];
  // These values are fitted together. Restoring just the card dimensions
  // leaves a resized name box or score panel behind after a keyed patch.
  const feltProperties = ['--cw', '--tw', '--th', '--lt-s', '--fh', '--fi-side',
    '--score-tot', '--score-run'];
  return {
    ownsProperty(name) { return feltProperties.includes(name); },
    clear() { entry = null; },
    save(key, felt) {
      const nodes = selectors.map(s => [...felt.querySelectorAll(s)]);
      if (nodes[0].length !== 4 || nodes[1].length !== 1 || nodes[2].length !== 4) return;
      entry = { key,
        style: feltProperties.map(name => [name, felt.style.getPropertyValue(name),
          felt.style.getPropertyPriority(name)]),
        nodes: nodes.map((group, i) => group.map(node => {
          const css = i === 7 ? node.ownerDocument?.defaultView?.getComputedStyle?.(node) : null;
          return { style: node.getAttribute('style'), wrap: node.classList.contains('king-name-wrap'),
            off: node.classList.contains('off'), hidden: node.getAttribute('aria-hidden'),
            tabindex: node.getAttribute('tabindex'), width: css?.width, direction: css?.flexDirection };
        })) };
    },
    restore(key, felt) {
      if (!entry || entry.key !== key) return false;
      const nodes = selectors.map(s => [...felt.querySelectorAll(s)]);
      // The optional last-trick miniature appears after the first collection;
      // it must not invalidate the live cross or the furniture decision.
      if (nodes.some((group, i) => i !== 6 && group.length !== entry.nodes[i].length)) return false;
      entry.style.forEach(([name, value, priority]) => {
        if (felt.style.getPropertyValue(name) === value && felt.style.getPropertyPriority(name) === priority) return;
        if (value) felt.style.setProperty(name, value, priority);
        else felt.style.removeProperty(name);
      });
      nodes.forEach((group, i) => group.forEach((node, j) => {
        const saved = entry.nodes[i][j];
        if (!saved) return;
        // Reassigning an unchanged CSSOM-serialized value can round a
        // fractional slot position on reparse (notably at the #264 floor).
        if (node.getAttribute('style') !== saved.style) {
          if (saved.style === null) node.removeAttribute('style'); else node.setAttribute('style', saved.style);
        }
        node.classList.toggle('king-name-wrap', saved.wrap);
        if (i === 7) {
          if (saved.width && saved.width !== 'auto') node.style.width = saved.width;
          // Auction and play have different released shelf directions. Keep
          // the one measured at mount through subsequent phase changes.
          if (saved.direction) node.style.flexDirection = saved.direction;
        }
        if (i >= 3 && i <= 5) {
          node.classList.toggle('off', saved.off);
          for (const [name, value] of [['aria-hidden', saved.hidden], ['tabindex', saved.tabindex]]) {
            if (node.getAttribute(name) === value) continue;
            if (value === null) node.removeAttribute(name); else node.setAttribute(name, value);
          }
        }
      }));
      return true;
    },
  };
}

/** Fit badge ink inside the reserved row without changing the seat envelope. */
export function fitKingBadgeRows(felt) {
  const win = felt.ownerDocument?.defaultView;
  if (!win?.getComputedStyle) return;
  const rows = [...felt.querySelectorAll('.chip.king-seat .ctags')].map(row =>
    ({ row, badges: [...(row.children || [])] }));
  for (const { badges } of rows) {
    for (const badge of badges) badge.style.removeProperty('font-size');
  }
  const sizes = [];
  for (const { row, badges } of rows) {
    const width = row.clientWidth;
    if (!badges.length || !width) continue;
    const gap = px(win.getComputedStyle(row).columnGap) * (badges.length - 1);
    // offsetWidth is in layout pixels; bounding rects can be stage-scaled.
    const total = badges.reduce((sum, badge) => sum + badge.offsetWidth, 0);
    if (total + gap + badges.length / 2 <= width) continue;
    const scale = Math.max(0, (width - gap - badges.length) / total);
    for (const badge of badges) sizes.push([badge, px(win.getComputedStyle(badge).fontSize) * scale]);
  }
  for (const [badge, size] of sizes) badge.style.setProperty('font-size', `${size}px`);
}

/** Grow every seat together, leaving room for the tier's cross and side stacks. */
export function fitKingPlayerBoxes(felt, geometry, translate = null) {
  const win = felt.ownerDocument?.defaultView;
  if (!win?.getComputedStyle) return;
  const chips = [...felt.querySelectorAll('.chip.king-seat')];
  if (chips.length !== 4) return;
  for (const chip of chips) {
    chip.style.removeProperty('height');
    chip.classList.remove('king-name-wrap');
  }
  const base = chips[0].getBoundingClientRect().width;
  const bounds = felt.getBoundingClientRect();
  const sides = ['left', 'right'].map(b => felt.querySelector(`.band-${b} .chip`));
  if (sides.some(e => !e)) return;
  const l = sides[0].getBoundingClientRect(), r = sides[1].getBoundingClientRect();
  const available = Math.min(bounds.right - l.left, r.right - bounds.left);
  const compact = Boolean(felt.closest?.('.compact-table'));
  // Reserve both the readable cross and centred bid grid before growing
  // names, so the stable boxes remain tappable during auction as well as play.
  const crossWidth = compact ? Math.max(BID_GRID_WIDTH, geometry.width,
    geometry.width * (44 + 2) / geometry.slotWidth) : geometry.width;
  const cap = Math.max(base, Math.min(240, (available - crossWidth - 24) / 2));
  const tags = chips.map(chip => chip.querySelector('.ctags'));
  const reserve = typeof translate === 'function' && felt.ownerDocument?.createElement
    && tags.every(row => row?.replaceChildren);
  const original = reserve ? chips.map((chip, i) => ({ active: chip.classList.contains('active'),
    children: [...tags[i].childNodes] })) : [];
  // Measure both maximum turn gutters and the longest legal tag rows, not
  // whichever player happens to own/hold the turn when this viewport mounts.
  const variant = state => {
    if (!reserve) return;
    chips.forEach((chip, i) => {
      chip.classList.add('active');
      const mine = Boolean(chip.closest?.('.band-bottom'));
      const badges = state === 'vacant' ? [['conn gone', 'seat.vacant']]
        : [...(mine ? [['you', 'badge.you']] : []),
          ...(state === 'owner' ? [['owner', 'badge.party_owner']]
            : mine ? [] : [['left', 'auc.passed']])];
      tags[i].replaceChildren(...badges.map(([cls, key]) => {
        const badge = felt.ownerDocument.createElement('span');
        badge.className = `badge ${cls}`;
        badge.textContent = translate(key);
        return badge;
      }));
    });
  };
  // A vacant connection badge is hidden on compact seats. Measuring it on a
  // still-human group reserves an impossible extra row and breaks the phone
  // baseline; a real vacant group already suppresses that badge in CSS.
  const variants = reserve ? (compact ? ['passed', 'owner'] : ['passed', 'owner', 'vacant']) : ['passed'];
  try {
    let required = base;
    for (const owner of variants) {
      variant(owner);
      required = Math.max(required, ...chips.map(chip => {
        const box = chip.getBoundingClientRect();
        // Badge ink is fitted inside the row, not allowed to grow --cw.
        return Math.max(box.width, ...['.cname', '.clevel'].flatMap(selector => {
          const row = chip.querySelector(selector);
          if (!row || !row.clientWidth) return [];
          return [box.width + (row.scrollWidth > row.clientWidth ? row.scrollWidth - row.clientWidth + 1 : 0)];
        }));
      }));
    }
    const width = required > base ? Math.max(base, Math.min(cap, Math.ceil(required))) : base;
    felt.style.setProperty('--cw', `${width}px`);
    // Compact names retain their accessible one-line detail; desktop names
    // wrap whenever either reserved state needs it.
    for (const owner of variants) {
      variant(owner);
      for (const chip of chips) {
        const name = chip.querySelector('.cname');
        if (name && !compact && name.scrollWidth > name.clientWidth) chip.classList.add('king-name-wrap');
      }
    }
    let height = 0;
    for (const owner of variants) {
      variant(owner);
      height = Math.max(height, ...chips.map(chip => {
        const css = win.getComputedStyle(chip);
        return Math.max(chip.getBoundingClientRect().height,
          chip.querySelector('.cbody').scrollHeight + px(css.paddingTop) + px(css.paddingBottom) + 2);
      }));
    }
    for (const chip of chips) chip.style.setProperty('height', `${Math.ceil(height)}px`, 'important');
  } finally {
    if (reserve) chips.forEach((chip, i) => {
      chip.classList.toggle('active', original[i].active);
      tags[i].replaceChildren(...original[i].children);
    });
    fitKingBadgeRows(felt);
  }
}

/** Measure a full hand without touching the live cards or their animations. */
export function kingPlayedEnvelope(felt, overlap, count = 13) {
  const hand = felt.querySelector('.hand');
  const doc = felt.ownerDocument;
  if (!hand?.cloneNode || !doc?.createElement || !felt.append) return null;
  const probe = hand.cloneNode(false);
  probe.removeAttribute('data-motion-key');
  probe.setAttribute('aria-hidden', 'true');
  Object.assign(probe.style, { visibility: 'hidden', pointerEvents: 'none' });
  probe.style.setProperty('--fanov', `${overlap}px`);
  for (let i = 0; i < Math.max(13, count); i++) {
    const button = doc.createElement('button');
    const card = doc.createElement('div');
    button.className = 'cardbtn';
    card.className = 'card';
    button.append(card);
    probe.append(button);
  }
  felt.append(probe);
  try {
    const fan = probe.getBoundingClientRect();
    const handWidth = probe.firstElementChild.getBoundingClientRect().width;
    const obstacles = [...felt.querySelectorAll('.stack, .ifbox:not(.off), .ifbox-icon:not(.off)')]
      .map(e => e.getBoundingClientRect()).filter(r => r.width > 0 && r.height > 0);
    if (fan.width > 0 && fan.height > 0) obstacles.push(fan);
    return { obstacles, handWidth };
  } finally {
    probe.remove();
  }
}

/** The popup clones the miniature. Scale its positions from the fitted slots,
 * including the staggered arrangement on particularly short allocations. */
function writeCross(box, width, height, slots, scale) {
  box.style.width = `${width * scale}px`;
  box.style.height = `${height * scale}px`;
  for (const [name, r] of Object.entries(slots)) {
    const slot = box.querySelector(`[data-slot="${name}"]`);
    if (slot) Object.assign(slot.style, { left: `${r.x * scale}px`, top: `${r.y * scale}px`,
      width: `${r.w * scale}px`, height: `${r.h * scale}px` });
  }
}

/** Fit the reserved slot envelope symmetrically between the four seats. */
export function fitKingPlayedCards(felt, trick, geometry, envelope = null) {
  if (geometry.cross) {
    const { cross, slots, fan } = geometry;
    Object.assign(trick.style, { left: `${cross.x}px`, top: `${cross.y}px`, bottom: 'auto', transform: 'none' });
    writeCross(trick, cross.w, cross.h, slots, 1);
    for (const mini of felt.querySelectorAll('.last-trick .trick-box,.furniture-pop .trick-box'))
      writeCross(mini, cross.w, cross.h, slots, 36 / slots.top.w);
    felt.style.setProperty('--tw', `${fan.cardWidth}px`);
    felt.style.setProperty('--th', `${fan.cardHeight}px`);
    return { w: fan.cardWidth, h: fan.cardHeight };
  }
  const chips = Object.fromEntries(['left', 'right', 'top', 'bottom'].map(b =>
    [b, felt.querySelector(`.band-${b} .chip.king-seat`)?.getBoundingClientRect()]));
  if (Object.values(chips).some(r => !r?.width)) return null;
  // Initial mounting can measure the stage before its play/compact classes
  // have settled. Such a reversed band is not a usable resting envelope.
  if (chips.bottom.top <= chips.top.bottom || chips.right.left <= chips.left.right) return null;
  const bounds = felt.getBoundingClientRect();
  const cx = (chips.left.right + chips.right.left) / 2;
  const cy = (chips.top.bottom + chips.bottom.top) / 2;
  const positions = Object.values(geometry.slots);
  const minX = Math.min(...positions.map(p => p.left));
  const minY = Math.min(...positions.map(p => p.top));
  const envelopeW = Math.max(...positions.map(p => p.left)) - minX + geometry.slotWidth;
  const envelopeH = Math.max(...positions.map(p => p.top)) - minY + geometry.slotHeight;
  const obstacles = envelope?.obstacles ?? [...felt.querySelectorAll('.stack, .ifbox:not(.off), .ifbox-icon:not(.off), .hand')]
    .map(e => e.getBoundingClientRect()).filter(r => r.width > 0 && r.height > 0);
  // Released play already used a 1.3x ceiling. Permit visible extra growth
  // here, bounded by the FULL envelope and furniture, not by a single card.
  // Auction geometry continues to use its released ceiling in layout.mjs.
  const handWidth = envelope?.handWidth ?? felt.querySelector('.hand .cardbtn')?.getBoundingClientRect().width ?? 0;
  // Phone faces must be at least as readable as the 44px hand. The stage
  // floor owns small screens; do not buy space by shrinking the centre ink.
  const compact = Boolean(felt.closest?.('.compact-table'));
  const minScale = (compact ? Math.max(44, handWidth) + 2
    : Math.max(30, handWidth * .8) + 2) / geometry.slotWidth;
  let scale = Math.max(minScale, Math.min(1.8, (chips.right.left - chips.left.right - 16) / envelopeW,
    (chips.bottom.top - chips.top.bottom - 16) / envelopeH));
  // Check the whole envelope, not only the card at the centre. Keep its
  // centre fixed. The stage floor, not further shrinking, owns tiny viewports.
  while (scale > minScale) {
    const w = envelopeW * scale, h = envelopeH * scale;
    const box = {left:cx-w/2,right:cx+w/2,top:cy-h/2,bottom:cy+h/2};
    if (!obstacles.some(r => overlap(box, r))) break;
    scale = Math.max(minScale, scale - .01);
  }
  const w = geometry.slotWidth * scale, h = geometry.slotHeight * scale;
  const left = cx - envelopeW * scale / 2;
  const top = cy - envelopeH * scale / 2;
  Object.assign(trick.style, {left:`${left - bounds.left - felt.clientLeft}px`,
    top:`${top - bounds.top - felt.clientTop}px`, bottom:'auto', transform:'none',
    width:`${envelopeW * scale}px`,height:`${envelopeH * scale}px`});
  for (const [name, position] of Object.entries(geometry.slots)) {
    const slot = trick.querySelector(`[data-slot="${name}"]`);
    Object.assign(slot.style, {left:`${(position.left-minX)*scale}px`,top:`${(position.top-minY)*scale}px`,
      width:`${w}px`,height:`${h}px`});
  }
  // Slots use the global border-box rule; faces fit INSIDE their 1px border.
  felt.style.setProperty('--tw', `${w - 2}px`);
  felt.style.setProperty('--th', `${h - 2}px`);
  return {w: w - 2, h: h - 2};
}

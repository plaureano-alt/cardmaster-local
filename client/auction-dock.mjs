/** Auction furniture fits only in exposed felt, never over a seat or card.
 * Paulo 2026-11-22 (#85, symmetry): when the free space allows, the dock is
 * CENTRED on the felt's vertical axis (and on the horizontal one when the
 * space permits) — the bare largest-clear-rectangle scan parked the panel
 * off-centre, which reads as a layout bug at any table. */

import { positionDeclarationDock } from './declaration-dock.mjs';
import { positionActionPanel } from './action-panel.mjs';
import { compactActionRailBox, fittedActionRail } from './compact-action-rail.mjs';
import { syncKingStage } from './stage-floor.mjs';
import { bidGridModel } from './king-auction-grid.mjs';

const initializedBidScrollers = new WeakSet();

/**
 * Start a freshly mounted bid list at its first legal step, not obsolete bids.
 * Only the list scrolls: Pass and history stay fixed. Refits must never undo
 * the player's manual scrolling; a folded/zero-size list is initialized later.
 * @param {Element} panel
 */
export function revealAuctionBid(panel) {
  const scroller = panel.querySelector('.auc-bids');
  const first = panel.querySelector('.rung.legal');
  if (!scroller || !first || initializedBidScrollers.has(scroller)) return;
  const list = scroller.getBoundingClientRect();
  const bid = first.getBoundingClientRect();
  if (bid.height <= 0 || list.height < bid.height) return;
  scroller.scrollTop += bid.top - list.top;
  initializedBidScrollers.add(scroller);
}

/**
 * Largest clear rectangle inside the felt, with a small furniture gutter.
 * All boxes use viewport coordinates so transformed cards are protected too.
 * @param {{left:number, top:number, right:number, bottom:number}} felt
 * @param {Array<{left:number, top:number, right:number, bottom:number}>} obstacles
 * @param {number} minimumHeight full height of non-scrolling controls/content
 * @param {number} minimumWidth narrowest readable surface (legacy docks: 144px)
 * @returns {{left:number, top:number, width:number, height:number}}
 */
export function auctionDockBox(felt, obstacles, minimumHeight = 48, minimumWidth = 144) {
  const gap = 4;
  const bounds = {
    left: felt.left + gap, top: felt.top + gap,
    right: felt.right - gap, bottom: felt.bottom - gap,
  };
  const blocks = obstacles.map((r) => ({
    left: Math.max(bounds.left, r.left - gap),
    top: Math.max(bounds.top, r.top - gap),
    right: Math.min(bounds.right, r.right + gap),
    bottom: Math.min(bounds.bottom, r.bottom + gap),
  })).filter((r) => r.right > r.left && r.bottom > r.top);
  const xs = [...new Set([bounds.left, bounds.right, ...blocks.flatMap((r) => [r.left, r.right])])].sort((a, b) => a - b);
  const ys = [...new Set([bounds.top, bounds.bottom, ...blocks.flatMap((r) => [r.top, r.bottom])])].sort((a, b) => a - b);
  const clear = (b) => !blocks.some((r) => b.left < r.right && b.left + b.width > r.left
    && b.top < r.bottom && b.top + b.height > r.top);
  const cx = (bounds.left + bounds.right) / 2;
  /** Slide a candidate onto the felt's vertical axis, staying inside bounds. */
  const centered = (b) => {
    const left = Math.min(Math.max(cx - b.width / 2, bounds.left), bounds.right - b.width);
    return { ...b, left };
  };
  let best = { left: bounds.left, top: bounds.top, width: 0, height: 0 };
  let score = 0;
  let bestOnAxis = null;
  let scoreOnAxis = 0;
  for (const left of xs) for (const right of xs) {
    const width = Math.min(660, right - left);
    if (width < minimumWidth) continue;
    for (const top of ys) for (const bottom of ys) {
      const height = Math.min(400, bottom - top);
      if (height < minimumHeight) continue;
      const cand = { left, top, width, height };
      if (!clear(cand)) continue;
      // Maximise the usable surface; CSS stacks narrow panels.
      const value = width * height;
      if (value > score) {
        score = value;
        best = cand;
      }
      // #85 (Paulo, symmetry): the panel shares the felt's vertical axis.
      // Every candidate is re-tested in its on-axis slide, and a centred box
      // wins whenever it is not a substantial downgrade on usable surface.
      const slid = centered(cand);
      if (value > scoreOnAxis && clear(slid)) {
        scoreOnAxis = value;
        bestOnAxis = slid;
      }
    }
  }
  if (bestOnAxis && scoreOnAxis * 2 >= score) return bestOnAxis;
  // No comparable centred box: slide the winner onto the axis if the re-test
  // clears, otherwise keep the free-space winner (cards and seats stay safe).
  const slid = centered(best);
  if (best.width >= minimumWidth && clear(slid)) return slid;
  return best;
}

/**
 * How tall a panel can grow from the scanned slot before it reaches the
 * fan: the fan-free band under the slot's top. #85's tight chip triggers
 * when this is below what the dock needs to stay readable.
 * @param {number} handTop top edge of the hand/fan
 * @param {number} boxTop top edge of the scanned slot
 * @param {number} gap furniture gutter
 * @returns {number}
 */
export function auctionBandHeight(handTop, boxTop, gap) {
  return Math.round(Math.max(48, handTop - gap - boxTop) * 100) / 100;
}

/**
 * Publish the fan-free band for the panel: it keeps the SCANNED top (which
 * is already seat-free) and may only grow downward as far as the hand's
 * top. CSS (!important twins at the phone tier, #70) reads --auc-h as its
 * max-height, which is what stops the grown panel hanging over the cards
 * (#85, Paulo).
 * @param {{top:number}} hand topmost edge of the hand and transformed cards
 * @param {{top:number}} box scanned slot
 * @param {HTMLElement} panel
 * @param {number} gap
 * @returns {number} available band height
 */
function publishBand(hand, box, panel, gap) {
  const avail = auctionBandHeight(hand.top, box.top, gap);
  panel.style.setProperty('--auc-h', `${avail}px`);
  return avail;
}

/**
 * Position a non-modal dock in the table's free space.
 * @param {Element} host
 * @param {HTMLElement} panel
 * @returns {{bandHeight:number}|null} how much fan-free band the slot offers
 */
/** Fixed furniture uses stage-local coordinates when the stage scrolls. */
function stageRect(host, element) {
  const r = element.getBoundingClientRect();
  const stage = host.ownerDocument?.getElementById?.('king-stage');
  if (!stage) return r;
  const origin = stage.getBoundingClientRect();
  return { left: r.left - origin.left, right: r.right - origin.left,
    top: r.top - origin.top, bottom: r.bottom - origin.top,
    width: r.width, height: r.height };
}

/** Preserve the legacy geometric API and #267 rail placement. In the live
 * DOM measure panels after translation and server/transport disabling.
 * @param {Element} host
 * @param {HTMLElement} panel
 */
export function positionAuctionDock(host, panel) {
  const felt = host.querySelector('.felt');
  if (!felt) return null;
  panel.classList.add('action-emphasis');
  const profile = host.ownerDocument?.body?.dataset?.kingFit;
  // Fixed bid cells never enter the declaration fitter or owner verb rail.
  if (panel.classList?.contains?.('bid-grid-dock')) {
    syncKingStage(host.ownerDocument, true);
    if (profile) {
      panel.removeAttribute('data-context-overflow');
      const wide = profile === 'landscape' || felt.clientHeight < 480;
      panel.toggleAttribute('data-wide-bids', wide);
      const grid = bidGridModel({}, wide);
      const { columns, rows, width, height } = grid.geometry;
      panel.style.setProperty('--pass-width', `${grid.pass.rect.width}px`);
      panel.style.setProperty('--grid-cols', String(columns));
      panel.style.setProperty('--grid-rows', String(rows));
      panel.style.setProperty('--grid-width', `${width}px`);
      panel.style.setProperty('--grid-height', `${height}px`);
    }
    else panel.removeAttribute('data-wide-bids');
    const grid = panel.querySelector('.bid-grid');
    const cross = felt.querySelector('.trick');
    if (!grid || !cross) return null;
    panel.classList.remove('tight', 'narrow', 'compact', 'off');
    panel.style.setProperty('left', '0px', 'important');
    panel.style.setProperty('top', '0px', 'important');
    const target = stageRect(host, cross);
    const p = stageRect(host, panel), g = stageRect(host, grid);
    const box = {
      left: target.left + (target.width - g.width) / 2 - (g.left - p.left),
      top: target.top + (target.height - g.height) / 2 - (g.top - p.top),
      width: p.width, height: p.height,
    };
    panel.style.setProperty('left', `${box.left}px`, 'important');
    panel.style.setProperty('top', `${box.top}px`, 'important');
    const reading = panel.querySelector('.action-context');
    if (!reading) return { bandHeight: box.height };
    const feltBox = stageRect(host, felt);
    // Card flights expose transient gaps; the stable fan box also protects
    // their resting positions when a snapshot or text-size change refits us.
    const obstacles = [...felt.querySelectorAll('.king-seat, .king-auction-speech, .stack, .ifbox:not(.off), .hand, .hand .cardbtn, .trick')]
      .map(el => stageRect(host, el)).filter(r => r.width && r.height);
    const blocks = [...obstacles,
      { ...box, right: box.left + box.width, bottom: box.top + box.height }];
    const history = reading?.querySelector('.hist');
    const text = reading?.querySelector('.turn-text');
    // Only explanatory prose may scroll inside this surface. Reserve the full
    // history (including its toggle, paging and name-detail dialog) before
    // scanning: a 44px slot is not a usable expanded disclosure rectangle.
    panel.style.setProperty('--context-width', '220px');
    panel.style.setProperty('--context-height', 'auto');
    panel.style.setProperty('--context-text-height', '0px');
    panel.removeAttribute('data-context-narrow');
    const historyHeight = () => (history?.getBoundingClientRect().height || 0)
      + (panel.hasAttribute('data-context-narrow') ? 6 : 14);
    let requiredHeight = historyHeight();
    let context = auctionDockBox(feltBox, blocks, requiredHeight, 104);
    if (context.height) {
      context.width = Math.min(220, context.width);
      panel.style.setProperty('--context-width', `${context.width}px`);
      if (context.width < 160) panel.setAttribute('data-context-narrow', '');
      // The scan used the wide history. At the chosen width labels, rows and
      // name disclosures can wrap: reserve their actual, unshrunk height.
      requiredHeight = historyHeight();
    }
    const overflow = !context.height || context.height < requiredHeight;
    if (overflow) {
      // There is no clear in-felt home on a tight phone. Extend the native
      // stage instead of covering the grid, seats, stacks or hand.
      panel.style.setProperty('--context-width', '220px');
      panel.removeAttribute('data-context-narrow');
      requiredHeight = historyHeight();
      context = {
        left: Math.max(feltBox.right, ...blocks.map(r => r.right)) + 4,
        top: feltBox.top, width: 220,
        height: requiredHeight + (text?.scrollHeight || 0),
      };
    }
    if (overflow) panel.setAttribute('data-context-overflow', '');
    else panel.removeAttribute('data-context-overflow');
    const textHeight = Math.max(0, context.height - requiredHeight);
    panel.style.setProperty('--context-text-height', `${textHeight >= 40 ? textHeight : 0}px`);
    context.left -= box.left;
    context.top -= box.top;
    for (const key of ['left', 'top', 'width', 'height'])
      panel.style.setProperty(`--context-${key}`, `${context[key]}px`);
    syncKingStage(host.ownerDocument, true);
    return { bandHeight: box.height };
  }
  // #267 owns the compact right-hand verb rail, including its native pan.
  // Fit/centring belongs to the bordered panels, not that independent rail.
  const measured = !panel.classList?.contains?.('compact-actions')
    ? positionActionPanel(host, panel) : null;
  if (measured) {
    // History is an independently bordered surface, not hidden height in the
    // action-panel oracle. Keep its existing content and clear-seat contract.
    if (panel.classList?.contains?.('split-action-context')) {
      const feltBox = stageRect(host, felt), p = stageRect(host, panel);
      const obstacles = [...felt.querySelectorAll('.king-seat, .king-auction-speech, .stack, .ifbox:not(.off), .hand .cardbtn, .trick')]
        .map(el => stageRect(host, el)).filter(r => r.width && r.height);
      const context = auctionDockBox(feltBox, [...obstacles, p], 96);
      if (!context.height) Object.assign(context, {
        left: feltBox.right + 4, top: feltBox.top, width: 220, height: 200,
      });
      context.left -= p.left;
      context.top -= p.top;
      for (const key of ['left', 'top', 'width', 'height'])
        panel.style.setProperty(`--context-${key}`, `${context[key]}px`);
    }
    return measured;
  }
  if (panel.classList?.contains?.('compact-actions')) {
    const obstacles = [...felt.querySelectorAll('.king-seat, .king-auction-speech, .stack, .ifbox:not(.off), .hand .cardbtn, .trick')]
      .map(el => stageRect(host, el)).filter(r => r.width && r.height);
    const feltBox = stageRect(host, felt);
    const actions = panel.querySelector('.action-buttons');
    // Measure wrapped labels once per width to avoid oscillating at refit.
    const box = profile ? fittedActionRail(feltBox, profile === 'landscape') : compactActionRailBox(feltBox, obstacles, width => {
      panel.style.setProperty('width', `${width}px`, 'important');
      return (actions?.getBoundingClientRect().height || 0) + 10;
    });
    panel.removeAttribute('data-paired-actions');
    if (profile && actions) {
      panel.style.setProperty('width', `${box.width}px`, 'important');
      panel.toggleAttribute('data-paired-actions', profile === 'landscape' || actions.getBoundingClientRect().height + 10 > box.height);
      const height = actions.getBoundingClientRect().height + 10;
      // The lane is the available space, not a request for an empty full-height panel.
      box.top += Math.max(0, (box.height - height) / 2);
      box.height = height;
    }
    panel.toggleAttribute('data-action-overflow', box.left > feltBox.right);
    syncKingStage(host.ownerDocument, true);
    for (const key of ['left', 'top', 'width', 'height'])
      panel.style.setProperty(key, `${box[key]}px`, 'important');
    panel.classList.remove('tight', 'narrow', 'compact', 'off');
    return { bandHeight: box.height };
  }
  const feltRect = stageRect(host, felt);
  // Optional call, as the other classList probes in this function already do:
  // the Node harness feeds plain stub panels whose classList only implements
  // add/remove (#137 cases), and real DOM elements always have contains.
  if (panel.classList?.contains?.('phone-auction')) {
    // The phone view uses the actual clear rectangle, not the old full-width
    // shelf. The player's hand and all seat information remain obstacles.
    const obstacles = [...felt.querySelectorAll('.seatg, .hand, .hand .cardbtn')]
      .map(el => stageRect(host, el));
    const box = auctionDockBox(feltRect, obstacles);
    for (const key of ['left', 'top', 'width', 'height'])
      panel.style.setProperty(key, `${box[key]}px`, 'important');
    panel.style.setProperty('--auc-h', `${box.height}px`);
    panel.classList.remove('tight', 'narrow', 'compact');
    return { bandHeight: box.height };
  }
  const obstacles = [...felt.querySelectorAll('.seatg, .hand, .hand .cardbtn')]
    .map((el) => stageRect(host, el));
  // Phone CSS spans the felt width: scan that actual footprint, not a
  // narrow slot which becomes seat-overlapping when widened by the media rule.
  const portraitPhone = feltRect.right - feltRect.left <= 520
    && feltRect.bottom - feltRect.top > feltRect.right - feltRect.left;
  const fullWidthBids = portraitPhone && !panel.classList.contains?.('declaration-dock');
  const box = auctionDockBox(feltRect, fullWidthBids ? obstacles.map(r => ({
    left: feltRect.left, right: feltRect.right, top: r.top, bottom: r.bottom,
  })) : obstacles);
  panel.setAttribute('style', ['left', 'top', 'width', 'height']
    .map((key) => `${key}:${box[key]}px`).join(';'));
  if (panel.classList.contains?.('declaration-dock')) {
    return positionDeclarationDock(panel, feltRect, obstacles, box);
  }
  if (box.width < 400 && box.height >= 160) panel.classList.add('narrow');
  else panel.classList.remove('narrow');
  if (box.height < 160) panel.classList.add('compact');
  else panel.classList.remove('compact');
  const hand = felt.querySelector('.hand');
  // #137: .hand is only a layout box: transformed cards can rise above it.
  // CSS can grow the dock beyond the scanned slot, so its bottom must also
  // respect the topmost card. This applies to the declaration panel too.
  const handTop = hand ? stageRect(host, hand).top : undefined;
  const fanTop = hand ? Math.min(handTop,
    ...[...felt.querySelectorAll('.hand .cardbtn')].map((el) => stageRect(host, el).top)) : null;
  const avail = hand
    ? publishBand({ top: fullWidthBids ? Math.min(fanTop, box.top + box.height + 4) : fanTop }, box, panel, 4)
    : box.height;
  // Retain the desktop/landscape chip policy: a transient card flight must
  // not newly fold an auction that previously opened in its measured slot.
  const foldBand = hand && !portraitPhone ? auctionBandHeight(handTop, box.top, 4) : avail;
  // #85 (Paulo): tight displays hide the panel behind a chip; it never
  // crowds the fan or the seats, and it is one tap away when wanted.
  if (foldBand < 160) panel.classList.add('tight');
  else panel.classList.remove('tight');
  revealAuctionBid(panel);
  return { bandHeight: avail };
}

/**
 * Park the show/hide chip for the auction panel — always centred on the felt
 * axis (Paulo's symmetry rule), always ABOVE something, never on top of
 * content. Collapsed: centred just above the fan, the real estate the panel
 * itself keeps. Open: the chip becomes the panel's handle and stays centred
 * on the panel's axis directly ABOVE the panel, in the band's top margin;
 * the measured probe showed a corner pin always covering the "Previous bids"
 * heading of the two-column panel. Only when the band has no room above the
 * panel (a very short felt) does it fall back to the panel's top-right corner.
 * @param {Element} host
 * @param {HTMLElement} chip
 * @returns {void}
 */
export function positionAuctionChip(host, chip) {
  const felt = host.querySelector('.felt');
  const hand = felt?.querySelector('.hand');
  if (!felt || !hand) return;
  const f = stageRect(host, felt);
  const h = stageRect(host, hand);
  const c = stageRect(host, chip);
  const panel = host.querySelector('.auction-dock');
  const open = !!panel && !panel.classList.contains('off');
  if (open) {
    const p = stageRect(host, panel);
    const above = Math.round(p.top - c.height - 4);
    if (above >= f.top + 4) {
      chip.style.left = `${Math.round(p.left + (p.width - c.width) / 2)}px`;
      chip.style.top = `${above}px`;
      return;
    }
    chip.style.left = `${Math.round(p.right - c.width - 4)}px`;
    chip.style.top = `${Math.round(p.top + 4)}px`;
    return;
  }
  chip.style.left = `${Math.round(f.left + (f.width - c.width) / 2)}px`;
  chip.style.top = `${Math.round(Math.max(f.top + 4, h.top - 4 - c.height))}px`;
}

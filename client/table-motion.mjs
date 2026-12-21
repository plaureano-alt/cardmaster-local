/** Keyed table reconciliation and geometry-based, presentation-only motion. */

/** Resolve shared CSS motion tokens for WAAPI; keep DOM-less fallbacks stable. */
export function motionTokens(element, duration = 832) {
  const css = element?.ownerDocument?.defaultView?.getComputedStyle?.(element);
  const raw = css?.getPropertyValue?.('--cm-motion-card')?.trim() || '';
  const match = /^(\d*\.?\d+)(ms|s)$/.exec(raw);
  const milliseconds = match ? Number(match[1]) * (match[2] === 's' ? 1000 : 1) : duration;
  return { duration: milliseconds,
    easing: css?.getPropertyValue?.('--cm-ease-out')?.trim() || 'cubic-bezier(.2,.8,.2,1)' };
}

/** Stable sibling identity, scoped to the containing seat/slot/hand. */
function key(node) {
  if (node.nodeType !== 1) return null;
  for (const attr of ['id', 'data-motion-key', 'data-card', 'data-slot', 'data-seat', 'data-anchor', 'data-act']) {
    if (node.hasAttribute(attr)) return `${node.tagName}:${attr}:${node.getAttribute(attr)}`;
  }
  return `${node.tagName}:${(node.getAttribute('class') || '').split(' ')[0]}`;
}

/** Patch attributes and children without replacing live cards, the felt, or preserved nodes. */
export function patchTable(target, source, preserve = new Set()) {
  if (target.nodeType !== 1) {
    if (target.nodeValue !== source.nodeValue) target.nodeValue = source.nodeValue;
    return;
  }
  for (const attr of [...target.attributes]) {
    if (!source.hasAttribute(attr.name)) target.removeAttribute(attr.name);
  }
  for (const attr of [...source.attributes]) {
    if (target.getAttribute(attr.name) !== attr.value) target.setAttribute(attr.name, attr.value);
  }
  // Ordinary locale leaves are filled by translate(), not the blank template.
  // Published announcements instead carry their reading-time-gated text.
  if (source.hasAttribute('data-t') && !source.hasAttribute('data-state-announcement')) return;
  const old = [...target.childNodes];
  const used = new Set();
  let cursor = target.firstChild;
  for (const next of [...source.childNodes]) {
    while (cursor && preserve.has(cursor)) cursor = cursor.nextSibling;
    const identity = key(next);
    let live = old.find((node) => !used.has(node) && !preserve.has(node) && node.nodeType === next.nodeType
      && (identity ? key(node) === identity : !key(node)));
    if (live) patchTable(live, next, preserve);
    // The source is an off-tree render template. Adopt new subtrees directly
    // rather than cloning a second time after parsing the same markup.
    else live = next;
    used.add(live);
    if (live !== cursor) target.insertBefore(live, cursor);
    cursor = live.nextSibling;
  }
  for (const node of old) if (!used.has(node) && !preserve.has(node)) node.remove();
}

/** FLIP vector in local CSS pixels, including a scaled felt ancestor. */
export function flightVector(card, origin, localSize = null) {
  const end = card.getBoundingClientRect();
  const start = origin.getBoundingClientRect();
  const width = localSize?.width || card.offsetWidth;
  const height = localSize?.height || card.offsetHeight;
  const sx = width ? end.width / width : 1;
  const sy = height ? end.height / height : 1;
  return {
    x: (start.left + start.width / 2 - end.left - end.width / 2) / (sx || 1),
    y: (start.top + start.height / 2 - end.top - end.height / 2) / (sy || 1),
  };
}

/** Translate and scale share one transform, so WAAPI interpolates both. */
function flightTransform({ x, y }, scale) {
  return `translate(${x}px, ${y}px) scale(${scale})`;
}

/** Fly between local CSS-pixel centres, growing from the source's scale. */
export function flyToCentre(el, from, to, { startScale = 1, duration = 640, delay = 0,
  easing = 'cubic-bezier(.2,.8,.2,1)', overshoot = .025 } = {}) {
  if (!el?.animate) return null;
  const offset = .88;
  const beyond = { x: to.x + (to.x - from.x) * overshoot,
    y: to.y + (to.y - from.y) * overshoot };
  return el.animate([
    { transform: flightTransform(from, startScale) },
    { transform: flightTransform(beyond, startScale + (1 - startScale) * offset), offset },
    { transform: flightTransform(to, 1) },
  ], { duration, delay, easing, fill: 'backwards' });
}

/** Collect between local CSS-pixel centres, shrinking to the stack's tier. */
export function collectToPile(el, from, to, { pileScale = 1, startScale = 1, duration = 600, delay = 0,
  easing = 'cubic-bezier(.2,.8,.2,1)' } = {}) {
  if (!el?.animate) return null;
  return el.animate([
    { transform: flightTransform(from, startScale) },
    { transform: flightTransform(to, pileScale) },
  ], { duration, delay, easing, fill: 'forwards' });
}

/** Animate a final-position card from its seat, or collect it to that seat. */
export function flyCard(card, seat, { collect = false, duration = 832, delay = 0,
  easing = 'cubic-bezier(.2,.8,.2,1)', overshoot = .025, startScale = 1, pileScale = 1,
  precise = false } = {}) {
  if (!card?.animate || !seat?.getBoundingClientRect) return null;
  // King #189 has fractional enlarged border-box tiers. Integer offset sizes
  // introduce >1px landing errors over long paths. Other callers keep their API.
  const css = precise ? card.ownerDocument?.defaultView?.getComputedStyle?.(card) : null;
  const localSize = css?.boxSizing === 'border-box'
    ? { width: parseFloat(css.width), height: parseFloat(css.height) } : null;
  const origin = flightVector(card, seat, localSize);
  const centre = { x: 0, y: 0 };
  const options = { duration, delay, easing, overshoot, startScale, pileScale };
  return collect ? collectToPile(card, centre, origin, options)
    : flyToCentre(card, origin, centre, options);
}

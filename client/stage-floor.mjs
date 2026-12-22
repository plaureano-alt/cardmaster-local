import { isExtraViewportOverlay } from './local-features.mjs';

/** KING's documented support envelope (#264); never applied to other games. */
export const KING_STAGE_FLOOR = Object.freeze({
  portrait: Object.freeze({ width: 440, height: 592 }),
  landscape: Object.freeze({ width: 647, height: 626 }),
  widePortrait: Object.freeze({ width: 768, height: 626 }),
});

/** Clamp BOTH fit passes to the authored stage, not the physical screen.
 * @param {number} width CSS viewport width
 * @param {number} height CSS viewport height
 * @returns {{viewportW:number,viewportH:number,width:number,height:number,below:boolean}}
 */
export function kingStageViewport(width, height) {
  // The released phone CSS ends at 520px. Wider portrait stacks clip until
  // the tablet tier starts at 768px; extra height cannot repair that hole.
  const orientation = height > width ? (width <= 520 ? 'portrait' : 'widePortrait') : 'landscape';
  const floor = KING_STAGE_FLOOR[orientation];
  return { viewportW: Math.max(width, floor.width), viewportH: Math.max(height, floor.height),
    ...floor, below: width < floor.width || height < floor.height };
}

/** The short phone is its own renderer, not an undersized desktop. The old
 * floor remains the fallback for tiny windows and the wide portrait gap. */
export function kingPlayViewport(width, height) {
  const portrait = width >= 375 && width < 440 && height >= 592;
  const landscape = width >= 640 && width <= 1024 && height >= 320 && height <= 500;
  if (!portrait && !landscape) return kingStageViewport(width, height);
  return { viewportW: width, viewportH: height, width, height, below: false,
    profile: portrait ? 'portrait' : 'landscape' };
}

/** innerWidth can include mobile overflow; clientWidth is the CSS screen.
 * @param {Document} doc
 * @returns {{width:number,height:number}}
 */
export function kingDeviceViewport(doc) {
  const win = doc?.defaultView;
  return { width: doc?.documentElement?.clientWidth || win?.innerWidth || 0,
    height: doc?.documentElement?.clientHeight || win?.innerHeight || 0 };
}

const sources = new WeakMap();
const mediaStates = new WeakMap();
const initialOverflow = new WeakMap();

/** Below the floor, viewport CSS follows the stage, not the smaller device.
 * Preserve pointer, motion and all other user preferences. Restore byte-for-byte
 * declaration values and queries on exit. No transform/zoom, or new breakpoints.
 * @param {Document} doc
 * @param {{viewportW:number,viewportH:number}|null} stage
 */
function stageMedia(doc, stage, short = false) {
  const key = stage ? `${stage.viewportW}x${stage.viewportH}:${short}` : '';
  const sheets = [...(doc.styleSheets || [])].filter(s => s.href?.split('?')[0].endsWith('/styles.css'));
  const previous = mediaStates.get(doc);
  if (previous?.key === key && previous.sheets.length === sheets.length
    && sheets.every((sheet, i) => sheet === previous.sheets[i])) return;
  mediaStates.set(doc, { key, sheets });
  function visit(rules) {
    for (const rule of rules) {
      if (rule.media) {
        if (!sources.has(rule)) sources.set(rule, rule.media.mediaText);
        const source = sources.get(rule);
        rule.media.mediaText = stage ? source.replace(/\((min|max)-(width|height):\s*([\d.]+)px\)|\(orientation:\s*(portrait|landscape)\)/g,
          (_match, limit, axis, value, orientation) => {
            // Keep the released short-phone renderer, but give its viewport
            // units the full authored height. No tiny-device subtiers.
            const size = axis === 'width' ? stage.viewportW : short ? 500 : stage.viewportH;
            const pass = orientation ? (orientation === 'landscape'
              ? stage.viewportW > stage.viewportH : stage.viewportH >= stage.viewportW)
              : limit === 'min' ? size >= Number(value) : size <= Number(value);
            return pass ? '(min-width: 0px)' : '(max-width: 0px)';
          }) : source;
      }
      // Shell dialogs and settings are viewport overlays, not floor furniture.
      // Their vw/vh constraints must follow the physical screen, even while
      // the King table itself uses the larger authored stage.
      const selector = rule.selectorText || '';
      const viewportOverlay = (selector.includes('.ov') && !selector.includes('.auction-dock'))
        || /#ov\b|#modal\b|#leaderboard-overlay\b|\.modal\b|\.cm-list-overlay\b|\.cm-bots\b|\.lobby-help\b/.test(selector)
        || isExtraViewportOverlay(selector);
      if (rule.style && !viewportOverlay) {
        if (!sources.has(rule)) sources.set(rule, [...rule.style].map(name =>
          [name, rule.style.getPropertyValue(name), rule.style.getPropertyPriority(name)])
          .filter(([, value]) => /[\d.]d?v[wh]\b/.test(value)));
        for (const [name, value, priority] of sources.get(rule)) {
          rule.style.setProperty(name, stage ? value.replace(/([\d.]+)d?v([wh])\b/g,
            (_m, n, axis) => `${Number(n) * (axis === 'w' ? stage.viewportW : stage.viewportH) / 100}px`)
            : value, priority);
        }
      }
      if (rule.cssRules) visit(rule.cssRules);
    }
  }
  for (const sheet of sheets) visit(sheet.cssRules || []);
}

/** Establish a real extent before measuring cards/chrome. A viewport-sized
 * native two-axis touch scrollport holds a grid with the original header
 * and table nodes (and their listeners). Containment prevents mobile browsers
 * enlarging the layout viewport/auto-scaling the entire page to fit overflow.
 * @param {Document} doc
 * @param {boolean} active KING playing screen only
 * @returns {ReturnType<typeof kingPlayViewport>|null}
 */
export function syncKingStage(doc, active) {
  const body = doc?.body, device = kingDeviceViewport(doc);
  if (!body?.style?.setProperty || !device.width || !device.height) return null;
  if (active && !initialOverflow.has(doc)) initialOverflow.set(doc, body.style.overflow);
  const stage = active ? kingPlayViewport(device.width, device.height) : null;
  if (stage?.profile) body.setAttribute('data-king-fit', stage.profile);
  else if (body.hasAttribute?.('data-king-fit')) {
    body.removeAttribute('data-king-fit');
    for (const edge of ['top', 'bottom', 'left', 'right']) body.style.removeProperty(`--king-visible-${edge}`);
  }
  const below = Boolean(stage?.below);
  // Keep one coordinate space across compact legal snapshots, even when the
  // complete action column needs to extend the native right edge.
  const compactActions = Boolean(active && doc.querySelector?.('.compact-actions, .bid-grid-dock[data-context-overflow]'));
  const scrolling = below || (compactActions && !stage?.profile);
  let grid = doc.getElementById?.('king-stage');
  body.classList?.toggle('king-stage-scroll', scrolling);
  if (scrolling) {
    body.style.setProperty('--king-stage-w', `${stage.viewportW}px`);
    body.style.setProperty('--king-stage-h', `${stage.viewportH}px`);
    body.style.setProperty('--king-screen-w', `${device.width}px`);
    // The floor notice remains subfloor-only; supported play pixels stay put.
    if (below) body.setAttribute('data-king-floor',
      `KING: minimum ${stage.width} × ${stage.height} CSS px — scroll to explore`);
    else body.removeAttribute?.('data-king-floor');
    body.style.overflow = 'hidden';
    if (!grid && doc.createElement) {
      const port = doc.createElement('div');
      port.id = 'king-scrollport';
      grid = doc.createElement('div');
      grid.id = 'king-stage';
      const nodes = [...body.children].filter(e => e.matches('header.appbar, #app, #table'));
      body.insertBefore(port, nodes[0] || null);
      port.append(grid);
      grid.append(...nodes);
      // Start with the symmetric game centred in its touch window. Do this
      // only on entry: subsequent renders must not undo the player's pan.
      port.scrollLeft = (stage.viewportW - device.width) / 2;
    }
  } else {
    if (grid) grid.parentElement.replaceWith(...grid.childNodes);
    body.style.removeProperty('--king-stage-w');
    body.style.removeProperty('--king-stage-h');
    body.style.removeProperty('--king-screen-w');
    body.removeAttribute?.('data-king-floor');
    if (active) body.style.overflow = 'hidden';
    else if (initialOverflow.has(doc)) {
      body.style.overflow = initialOverflow.get(doc);
      initialOverflow.delete(doc);
    }
  }
  if (below || mediaStates.get(doc)?.key)
    stageMedia(doc, below ? stage : null, device.width > device.height && device.height <= 500);
  // A rotation entirely below 520px need not fire the shell media listener.
  if (active) doc.getElementById?.('table')?.classList.toggle('compact-table',
    device.width <= 520 || (device.width > device.height && device.height <= 500));
  return stage;
}

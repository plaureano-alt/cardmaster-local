/** #302: intrinsic-content fit and stage-anchored action-panel placement. */
import { fittedDeclarationBand } from './declaration-dock.mjs';

/** Prefer all represented choices, then all active choices, then a pager.
 * Measurements are natural OUTER border heights at permitted widths/layouts.
 * @param {Array<{all:number, active:number, available:number}>} layouts
 * @returns {'all'|'active'|'paged'}
 */
export function actionPanelRegime(layouts) {
  if (layouts.some(m => m.all <= m.available + 0.01)) return 'all';
  if (layouts.some(m => m.active <= m.available + 0.01)) return 'active';
  return 'paged';
}

/** Safe centred dimensions without moving any authored table furniture.
 * @param {{x:number,y:number,width:number,cardTop:number,top:number}} band
 * @param {Array<{left:number,right:number,top:number,bottom:number}>} obstacles
 * @param {number} width
 */
export function actionPanelSpace(band, obstacles, width) {
  const half = width / 2, gap = 4;
  let radius = Math.min(band.y - band.top, band.cardTop - band.y) - gap;
  for (const r of obstacles) {
    if (r.left >= band.x + half + gap || r.right <= band.x - half - gap) continue;
    const distance = r.bottom <= band.y ? band.y - r.bottom
      : r.top >= band.y ? r.top - band.y : 0;
    radius = Math.min(radius, distance - gap);
  }
  return Math.max(0, 2 * radius);
}

/** Convert a final viewport-measured border box into authored-stage placement.
 * A non-fitting page is not fixed by shifting it or overflowing the hand.
 */
export function actionPanelPlacement(origin, cardTop, size) {
  const height = cardTop - origin.top;
  if (size.height > height || size.width > origin.width) return null;
  return {left: (origin.width - size.width) / 2, top: (height - size.height) / 2};
}

/** Fit actual localized content; never infer fit from a clipped scroll box.
 * The outer panel is the sole geometry oracle in every regime (±1 CSS px).
 * @param {Element} host
 * @param {HTMLElement} panel
 * @returns {{bandHeight:number}|null}
 */
export function positionActionPanel(host, panel) {
  const doc = panel.ownerDocument;
  if (!doc?.defaultView || !panel.getBoundingClientRect) return null;
  const focused = panel.contains(doc.activeElement) ? doc.activeElement : null;
  const stage = doc.getElementById('king-stage');
  const profile = doc.body?.dataset?.kingFit;
  const cards = [...host.querySelectorAll('.hand .cardbtn, .hand .card')]
    .filter(e => e.getClientRects().length && doc.defaultView.getComputedStyle(e).visibility !== 'hidden');
  const hand = host.querySelector('.hand');
  if (!cards.length && !hand) return null;
  const firstCard = cards.length ? Math.min(...cards.map(e => e.getBoundingClientRect().top))
    : hand.getBoundingClientRect().top;
  const fitted = profile && panel.classList.contains('declaration-dock')
    ? fittedDeclarationBand(host, profile, firstCard) : null;
  const origin = fitted || stage?.getBoundingClientRect() || {left: 0, top: 0, width: doc.defaultView.innerWidth};
  const cardTop = fitted?.bottom ?? firstCard;
  const band = {x: origin.left + origin.width / 2, y: (origin.top + cardTop) / 2,
    width: origin.width, top: origin.top, cardTop};
  const obstacles = [...doc.querySelectorAll('.seatg, .king-seat, .king-auction-speech, .stack, .ifbox:not(.off), header.appbar')]
    .map(e => e.getBoundingClientRect()).filter(r => r.width && r.height);
  // The opener prompt is the heading of the revealed step, not a second
  // heading row in the natural height. Keep the source markup byte-stable.
  const openerPrompt = panel.querySelector('.auc-controls > p[data-t="auc.first_leader"]');
  const heading = panel.querySelector('.decl-heading h3');
  if (openerPrompt && heading) {
    heading.textContent = openerPrompt.textContent;
    heading.dataset.t = openerPrompt.dataset.t;
    openerPrompt.hidden = true;
  }
  panel.classList.add('measured-actions');
  panel.classList.remove('tight', 'narrow', 'compact', 'off');
  panel.removeAttribute('data-action-overflow');
  delete panel.dataset.fitError;
  const choices = [...panel.querySelectorAll('.rung, .ownctl > button, button.pass')]
    .filter(e => !e.closest('[data-bidding]'));
  // Disabled is derived by the HUD and transport guard, never by a prior fit.
  for (const e of choices) e.hidden = false;
  const inactive = choices.filter(e => e.matches(':disabled') || !e.matches('button'));
  let pager = panel.querySelector('.action-fit-pager');
  if (pager) pager.hidden = true;
  panel.dataset.fitRegime = 'all';
  const layouts = [];
  const maxWidth = panel.classList.contains('declaration-dock') ? 420 : 720;
  const widths = [...new Set([maxWidth, 420, 320, 220,
    ...obstacles.map(r => 2 * Math.max(r.left - band.x, band.x - r.right) - 10)]
    .map(w => Math.min(w, maxWidth, band.width - 16)).filter(w => w >= 160))].sort((a, b) => b - a);
  const declaration = panel.classList.contains('declaration-dock');
  const shapes = declaration ? ['stack', 'strip'] : ['stack'];
  const columnsFor = [1, 2];
  const configure = (width, columns, shape) => {
    panel.style.setProperty('--action-width', `${width}px`);
    panel.style.setProperty('--action-columns', String(columns));
    panel.dataset.fitShape = shape;
    panel.style.removeProperty('min-height');
  };
  const heightOf = () => {
    const p = panel.getBoundingClientRect();
    const controls = panel.querySelector('.auc-controls');
    return controls && controls.scrollWidth > controls.clientWidth + 1 ? Infinity : p.height;
  };
  const measure = (width, columns, active, shape = 'stack') => {
    configure(width, columns, shape);
    for (const e of inactive) e.hidden = active;
    return heightOf();
  };
  for (const shape of shapes) for (const width of widths) for (const columns of columnsFor) {
    const available = actionPanelSpace(band, obstacles, width);
    layouts.push({width, columns, shape, available,
      all: measure(width, columns, false, shape), active: measure(width, columns, true, shape)});
  }
  const regime = actionPanelRegime(layouts);
  panel.dataset.fitRegime = regime;
  panel.dataset.fitMeasurements = JSON.stringify(layouts);
  let layout = layouts.find(m => m[regime === 'all' ? 'all' : 'active'] <= m.available + 0.01)
    || layouts.reduce((a, b) => a.available >= b.available ? a : b);
  measure(layout.width, layout.columns, regime !== 'all', layout.shape);
  const active = choices.filter(e => !inactive.includes(e));
  if (regime === 'paged' && active.length) {
    if (!pager) {
      pager = doc.createElement('nav');
      pager.className = 'action-fit-pager';
      pager.setAttribute('aria-label', doc.documentElement.lang === 'pt' ? 'Opções' : 'Choices');
      pager.innerHTML = '<button type="button" class="btn ghost" data-fit-page="-1">‹</button><span role="status" aria-live="polite"></span><button type="button" class="btn ghost" data-fit-page="1">›</button>';
      panel.querySelector('.auc-controls').append(pager);
      pager.addEventListener('click', event => {
        const button = event.target.closest('[data-fit-page]');
        if (!button || button.disabled) return;
        panel.dataset.fitPageIndex = String(Number(panel.dataset.fitPageIndex || 0) + Number(button.dataset.fitPage));
        positionActionPanel(host, panel);
        // At an end page the pressed arrow becomes disabled. Keep keyboard
        // focus in the pager instead of losing it during natural measurement.
        const nextFocus = button.disabled ? pager.querySelector('button:enabled') : button;
        nextFocus?.focus({preventScroll: true});
      });
    }
    pager.hidden = false;
    const initialPage = Math.max(0, active.findIndex(e => e.dataset.act === 'declare-leader'));
    // Keep panel state distinct from the arrows' data-fit-page selector.
    const page = Math.max(0, Math.min(Number(panel.dataset.fitPageIndex ?? initialPage), active.length - 1));
    panel.dataset.fitPageIndex = String(page);
    const buttons = pager.querySelectorAll('button');
    buttons[0].setAttribute('aria-label', doc.documentElement.lang === 'pt' ? 'Anterior' : 'Previous');
    buttons[1].setAttribute('aria-label', doc.documentElement.lang === 'pt' ? 'Seguinte' : 'Next');
    const showPage = index => {
      active.forEach((e, i) => { e.hidden = i !== index; });
      buttons[0].disabled = index === 0;
      buttons[1].disabled = index === active.length - 1;
      pager.querySelector('[role="status"]').textContent = declaration
        ? `${index + 1}/${active.length}` : `${index + 1} / ${active.length}`;
    };
    // Measure every complete page, including navigation, heading and notes.
    const pages = layouts.map(m => {
      configure(m.width, m.columns, m.shape);
      let height = 0;
      for (let i = 0; i < active.length; ++i) {
        showPage(i);
        height = Math.max(height, heightOf());
      }
      return {...m, pageHeight: height};
    });
    const fit = pages.find(m => m.pageHeight <= m.available + .01);
    panel.dataset.fitPages = JSON.stringify(pages);
    if (fit) layout = fit;
    else panel.dataset.fitError = 'No complete action page fits the centred clear band';
    configure(layout.width, layout.columns, layout.shape);
    showPage(page);
    if (fit) panel.style.setProperty('min-height', `${fit.pageHeight}px`, 'important');
  }
  const size = panel.getBoundingClientRect();
  const position = actionPanelPlacement(origin, cardTop, size);
  if (!position || size.height > layout.available + .01)
    panel.dataset.fitError ||= 'Panel does not fit the centred clear band';
  if (position) {
    panel.style.setProperty('--action-left', `${position.left + (fitted?.left || 0)}px`);
    panel.style.setProperty('--action-top', `${position.top + (fitted?.top || 0)}px`);
  }
  if (focused && !focused.disabled && !focused.closest('[hidden]') && focused.getClientRects().length)
    focused.focus({preventScroll: true});
  return {bandHeight: layout.available, incompatible: Boolean(panel.dataset.fitError)};
}

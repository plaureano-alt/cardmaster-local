/**
 * Sueca dealer deal-choice panel (Gitea #315): DOM-less choice model and
 * placement maths.  Authority stays in the server's legal list; geometry here
 * only decides where the panel sits, never whether an action may be sent.
 */

/** Wire order of the two deal choices (cut from the top / from the bottom). */
export const TRUMP_CHOICES = Object.freeze(['por_cima', 'por_baixo']);

/** Gap kept between the panel and the stage edges when the band is too small. */
const EDGE = 4;

/**
 * Which panel and which buttons the viewer may see.  Buttons exist only for the
 * dealer and only for choices the server listed as legal.
 * @param {{phase?: string, you: number, dealer: number, trumpChoices: Set<string>}} model
 * @returns {{kind: 'none'|'choose'|'wait', choices: string[]}}
 */
export function chooserModel(model) {
  if (model.phase !== 'trump_choice') return { kind: 'none', choices: [] };
  if (model.you !== model.dealer) return { kind: 'wait', choices: [] };
  return { kind: 'choose', choices: TRUMP_CHOICES.filter((c) => model.trumpChoices.has(c)) };
}

/**
 * Whether a tapped choice may be sent now (phase, dealer and legal recheck).
 * @param {{phase?: string, you: number, dealer: number, trumpChoices: Set<string>}} model
 * @param {string} choice
 * @returns {boolean}
 */
export function choiceAllowed(model, choice) {
  return chooserModel(model).choices.includes(choice);
}

/**
 * Whether the dashed play-slot guides of the (empty) trick cross are hidden:
 * while the dealer chooser is up, or while a modal (hand-end note, game over,
 * rematch) covers an empty cross. A live trick (any card played)
 * is never hidden - guides are decoration, the cards are game state.
 * @param {{phase?: string, plays: Record<string, string>}} model
 * @param {boolean} modalOpen a non-chooser modal is currently painted
 * @returns {boolean}
 */
export function guidesHidden(model, modalOpen) {
  if (Object.keys(model.plays || {}).length > 0) return false;
  return model.phase === 'trump_choice' || Boolean(modalOpen);
}

/**
 * Panel centre in stage coordinates: horizontally the viewport centre,
 * vertically the midpoint between the screen top and the (prospective or
 * rendered) fan top.  When the band cannot hold the panel the centre is clamped
 * inside the stage so touch panning reaches the whole panel.
 * @param {{viewW: number, fanTop: number, stageLeft: number, stageTop: number,
 *   stageW: number, stageH: number, panelW: number, panelH: number}} g all
 *   viewport CSS px; fanTop is the fan's top edge in viewport coordinates.
 * @returns {{x: number, y: number, centred: boolean}}
 */
export function chooserPlacement(g) {
  const wantX = g.viewW / 2 - g.stageLeft;
  const wantY = g.fanTop / 2 - g.stageTop;
  const clamp = (v, size, extent) => {
    const lo = Math.min(size / 2 + EDGE, extent / 2);
    const hi = Math.max(extent - size / 2 - EDGE, extent / 2);
    return Math.min(hi, Math.max(lo, v));
  };
  const x = clamp(wantX, g.panelW, g.stageW);
  const y = clamp(wantY, g.panelH, g.stageH);
  return { x, y, centred: Math.abs(x - wantX) < 0.001 && Math.abs(y - wantY) < 0.001 };
}

/**
 * Markup of the chooser (dealer buttons) or waiting line.  `fanTop` is the
 * prospective fan top in stage coordinates (from the geometry), so the panel
 * can be placed before any card exists.
 * @param {{kind: string, choices: string[]}} view result of chooserModel
 * @param {{title: string, wait: string, label: (choice: string) => string,
 *   esc: (v: unknown) => string, fanTop: number}} p
 * @returns {string}
 */
export function chooserMarkup(view, p) {
  if (view.kind === 'none') return '';
  const head = `<div class="sueca-interstitial sueca-choice" data-role="sueca-choice" data-fan-top="${p.fanTop}"`;
  if (view.kind === 'wait') {
    return `${head} data-t="trump-choice-waiting">${p.esc(p.wait)}</div>`;
  }
  const buttons = view.choices
    .map((choice) => `<button class="btn" type="button" data-act="trump-choice" data-choice="${choice}">${p.esc(p.label(choice))}</button>`)
    .join('');
  return `${head}><b>${p.esc(p.title)}</b><div class="sueca-choice-btns">${buttons}</div></div>`;
}

// Shared list sheet for lobby lists: grow to fit, scroll only at the viewport.
/** Keep whole-list keyboard navigation consistent across platforms.
 * @param {KeyboardEvent} event
 * @returns {void}
 */
export function listOverlayKeydown(event) {
  const body = event.target;
  if (event.defaultPrevented || !(event.ctrlKey || event.metaKey) ||
    !['Home', 'End'].includes(event.key) || !body?.classList?.contains('cm-list-body') ||
    !body.closest('.cm-list-overlay')) return;
  event.preventDefault();
  body.scrollTop = event.key === 'End' ? body.scrollHeight : 0;
}

const esc = (value) => String(value ?? '').replace(/[&<>"']/g,
  (char) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[char]);

/** Body is trusted renderer markup; all labels/attributes are escaped here.
 * @param {{id: string, title: string, body: string, closeAct: string, closeLabel: string,
 * titleId?: string, busy?: boolean, bodyClass?: string, bodyDescriptionId?: string,
 * footer?: string}} options `footer` is trusted markup pinned (never scrolled) before Close.
 * @returns {string}
 */
export function listOverlayMarkup({ id, title, body, closeAct, closeLabel, titleId = `${id}-title`, busy = false,
  bodyClass = '', bodyDescriptionId = '', footer = '' }) {
  return `<dialog id="${esc(id)}" class="cm-list-overlay ${esc(id)}" aria-labelledby="${esc(titleId)}" aria-busy="${Boolean(busy)}">` +
    `<h3 id="${esc(titleId)}" class="cm-overlay-head">${esc(title)}</h3>` +
    `<div class="cm-list-body${bodyClass ? ` ${esc(bodyClass)}` : ''}" role="region" tabindex="0" aria-labelledby="${esc(titleId)}"${bodyDescriptionId ? ` aria-describedby="${esc(bodyDescriptionId)}"` : ''}>${body}</div>` +
    `<div class="cm-overlay-actions">${footer}` +
    `<button class="btn ghost cm-overlay-close" type="button" data-act="${esc(closeAct)}">${esc(closeLabel)}</button></div></dialog>`;
}

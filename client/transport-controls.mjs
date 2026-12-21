/** Controls that require a live transport; local navigation stays available. */
const NETWORK_ACTIONS = new Set([
  'play', 'bid', 'pass', 'accept', 'frustrate', 'curto', 'eight_or_nulos', 'retake', 'nulos',
  'declare-suit', 'declare-no-trump', 'declare-leader', 'declare-nulos', 'trump-choice',
  'rematch-yes', 'rematch-no',
]);

/** Guard queued/delegated clicks as well as freshly painted controls. */
export function transportActionBlocked(host, el) {
  return Boolean(host.hasAttribute?.('data-transport-down')
    && (NETWORK_ACTIONS.has(el.dataset?.act || el.getAttribute?.('data-act'))
      || el.dataset?.emote !== undefined || el.hasAttribute?.('data-emote')));
}

/**
 * Apply the existing disabled pattern after table/HUD reconciliation.
 * Fresh authority snapshots repaint legal controls before removing the lock.
 * @param {HTMLElement} host table surface
 * @returns {void}
 */
export function disableTransportControls(host) {
  if (!host.hasAttribute?.('data-transport-down')) return;
  for (const el of host.querySelectorAll('[data-act]')) {
    if (NETWORK_ACTIONS.has(el.getAttribute('data-act'))) el.setAttribute('disabled', '');
  }
  for (const el of host.querySelectorAll('[data-emote]')) el.setAttribute('disabled', '');
  const hand = host.querySelector('.hand');
  if (hand) {
    hand.setAttribute('inert', '');
    hand.setAttribute('aria-disabled', 'true');
  }
}

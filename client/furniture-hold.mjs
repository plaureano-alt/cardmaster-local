/** Press/hold and click parity for the persistent felt furniture fallbacks. */
import { lastTrickMarkup } from './table.mjs';

const HOLD_MS = 450;
const PANELS = { trick: '.last-trick', score: '.ifbox.score' };
const SUITS = { '♠': 'S', '♥': 'H', '♦': 'D', '♣': 'C' };

/**
 * Wire a table once. The returned cleanup also exposes refresh(), called after
 * table reconciliation so open payloads and ARIA reflect the current furniture.
 * @param {HTMLElement} root
 * @returns {(() => void) & {refresh: () => void}}
 */
export function mountFurnitureHold(root) {
  const doc = root.ownerDocument || root;
  const clock = doc.defaultView || globalThis;
  const later = (fn) => (clock.setTimeout || globalThis.setTimeout).call(clock, fn, HOLD_MS);
  const clear = (id) => (clock.clearTimeout || globalThis.clearTimeout).call(clock, id);
  let timer = null;
  let press = null;
  let selected = null;
  let suppressedClick = null;
  let disposed = false;
  const off = [];

  /** @param {EventTarget|null} target @returns {HTMLElement|null} */
  function iconAt(target) {
    for (let node = target; node && node !== root; node = node.parentElement) {
      if (node.classList?.contains('ifbox-icon') && PANELS[node.getAttribute('data-box')]) {
        return node;
      }
    }
    return null;
  }

  function clearTimer() {
    if (timer !== null) clear(timer);
    timer = null;
  }

  /** Clone localized payloads, not their hidden/positioned corner wrappers. */
  function renderPayload(pop) {
    pop.innerHTML = '';
    const source = root.querySelector(PANELS[selected]);
    if (!source) return;
    if (selected === 'score') {
      for (const child of source.childNodes) pop.append(child.cloneNode(true));
      return;
    }
    // Retained text payloads use the same contained row as the corner box.
    const cards = source.querySelector('.last-cards');
    if (cards) {
      const plays = {};
      let winner = -1;
      for (const card of cards.querySelectorAll('[data-seat]')) {
        const label = /^([2-9TJQKA]|10)([♠♥♦♣])$/.exec(card.textContent.trim());
        if (!label) continue;
        const seat = Number(card.getAttribute('data-seat'));
        plays[seat] = { seat, card: (label[1] === 'T' ? '10' : label[1]) + SUITS[label[2]] };
        if (card.classList.contains('winner')) winner = seat;
      }
      const you = Number(root.querySelector('.band-bottom[data-seat]')?.getAttribute('data-seat') || 0);
      pop.innerHTML = lastTrickMarkup({ you, seats: root.querySelectorAll('.seatg').length || 4,
        lastTrick: { plays: Object.values(plays), winner } });
      const content = pop.querySelector('.last-trick-content');
      pop.append(content);
      pop.querySelector('.last-trick').remove();
    }
    const cross = pop.firstChild;
    let beforeCards = true;
    for (const child of source.childNodes) {
      if (child === cards) { beforeCards = false; continue; }
      // Keep the translated title/caption before the cross, winner after it.
      pop.insertBefore(child.cloneNode(true), beforeCards ? cross : null);
    }
  }

  function refresh() {
    if (disposed) return;
    for (const icon of root.querySelectorAll('.ifbox-icon[data-box]')) {
      icon.setAttribute('aria-expanded', String(icon.getAttribute('data-box') === selected));
    }
    const pop = root.querySelector('.furniture-pop');
    if (!pop) return;
    pop.classList.add('panel');
    pop.setAttribute('data-box', selected || '');
    pop.classList.remove('on');
    pop.setAttribute('aria-hidden', String(!selected));
    if (selected) {
      renderPayload(pop);
      pop.classList.add('on');
    } else pop.innerHTML = '';
  }

  function close() {
    clearTimer();
    if (press) suppressedClick = press.icon;
    press = null;
    selected = null;
    refresh();
  }

  /** @param {PointerEvent} event */
  function down(event) {
    if (event.isPrimary === false || (event.button !== undefined && event.button !== 0)) return;
    const icon = iconAt(event.target);
    if (!icon) return;
    clearTimer();
    suppressedClick = null;
    press = { icon, id: event.pointerId, opened: false };
    timer = later(() => {
      timer = null;
      press.opened = true;
      selected = icon.getAttribute('data-box');
      refresh();
    });
  }

  /** @param {PointerEvent} event */
  function terminal(event) {
    if (!press || (event.pointerId !== undefined && event.pointerId !== press.id)) return;
    clearTimer();
    const held = press.opened;
    if (held || event.type !== 'pointerup') suppressedClick = press.icon;
    press = null;
    if (held) { selected = null; refresh(); }
  }

  /** @param {MouseEvent} event Native button clicks also cover Enter/Space. */
  function click(event) {
    const icon = iconAt(event.target);
    if (!icon) return;
    clearTimer();
    press = null;
    if (suppressedClick === icon && event.detail !== 0) {
      suppressedClick = null;
      return;
    }
    suppressedClick = null;
    const box = icon.getAttribute('data-box');
    selected = selected === box ? null : box;
    refresh();
  }

  /** @param {EventTarget} target @param {string} type @param {EventListener} handler */
  function listen(target, type, handler) {
    target.addEventListener?.(type, handler, { passive: true });
    off.push(() => target.removeEventListener?.(type, handler));
  }
  listen(root, 'pointerdown', down);
  listen(root, 'click', click);
  listen(doc, 'pointerup', terminal);
  listen(doc, 'pointercancel', terminal);
  listen(doc, 'lostpointercapture', terminal);
  listen(doc, 'keydown', (event) => { if (event.key === 'Escape') close(); });
  listen(clock, 'blur', close);
  refresh();
  return Object.assign(() => {
    close();
    disposed = true;
    for (const remove of off) remove();
  }, { refresh });
}

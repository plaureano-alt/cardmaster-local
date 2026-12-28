import { patchTable, motionTokens, seatMotion } from './table-motion.mjs';
import { slotForSeat } from './layout.mjs';
import { afterAnimations, reducedTrickMotion, trickPresentation } from './trick-presentation.mjs';
import { cardFlights, FLIGHT_MS } from './card-flight.mjs';

/** Shared Sueca/Bridge CSS collection lifecycle. Model/input stay wire-owned. */
export function collectionTableMotion({ doc, host, game, render, later, clearLater, flight = null, animationClock = null }) {
  const moveSeats = seatMotion(doc, host, `.${game}-seat`);
  const tracked = new WeakSet();
  const track = (animation) => {
    if (animationClock && animation && !tracked.has(animation)) {
      tracked.add(animation); animationClock.track(animation);
    }
  };
  let ghost = null;
  let lastMarkup = null, lastRoot = null;
  let lastTransportDown;
  let stop = () => {};
  let you = 0;
  let sequence = 0;
  let hand = null;
  let disconnected = false;
  let collectingSeat = null;
  const toPlays = (plays) => Object.fromEntries(Object.entries(plays || {})
    .map(([seat, card]) => [seat, { seat: Number(seat), card }]));
  const drop = () => { ghost?.remove(); ghost = null; };
  // Optional incoming-flight stage (#322); games without a spec keep the old path.
  const flights = flight ? cardFlights({ host, spec: flight, reduced: () => reducedTrickMotion(doc) }) : null;
  const queue = trickPresentation({ changed: render, collect(group, done) {
    if (reducedTrickMotion(doc)) { done(); return; }
    const flying = flights?.animations || [];
    // Hold the winner after the last incoming card lands, even without WAAPI.
    const hold = () => {
      const timer = later(() => { stop = () => {}; collectNow(group, done); }, 350);
      stop = () => clearLater(timer);
    };
    if (flying.length) {
      stop = afterAnimations(flying, { later, clearLater, timeout: motionTokens(host, FLIGHT_MS).duration + 300,
        done: hold });
      return;
    }
    hold();
  } });
  function collectNow(group, done) {
    const cross = ghost || host.querySelector(`.${game}-trick`);
    // Shared timing, same direction/opacity. WAAPI survives keyed ghosting.
    const timing = motionTokens(cross || host, FLIGHT_MS);
    const direction = slotForSeat(group.winner.seat, you, 4);
    collectingSeat = group.winner.seat;
    const from = cross?.getBoundingClientRect?.();
    const to = game === 'sueca' ? host.querySelector(`.sueca-seat[data-seat="${collectingSeat}"]`)?.getBoundingClientRect?.() : null;
    const dx = to && from ? to.left + to.width / 2 - from.left - from.width / 2 : (direction === 'left' ? -44 : direction === 'right' ? 44 : 0);
    const dy = to && from ? to.top + to.height / 2 - from.top - from.height / 2 : (direction === 'top' ? -36 : direction === 'bottom' ? 36 : 0);
    const effect = cross?.animate?.([
      { transform: 'translate(-50%, -50%)', opacity: 1 },
      { transform: `translate(calc(-50% + ${dx}px), calc(-50% + ${dy}px))`, opacity: game === 'sueca' ? 0 : .65 },
    ], { ...timing, fill: 'forwards' });
    track(effect);
    const finish = () => {
      stop();
      stop = () => {};
      drop();
      effect?.cancel();
      collectingSeat = null;
      done();
    };
    stop = afterAnimations([effect || {}], { later, clearLater, timeout: timing.duration + 300, done: finish });
    render();
  }
  const reset = (plays = {}) => {
    lastMarkup = lastRoot = null;
    collectingSeat = null;
    queue.reset(toPlays(plays));
    flights?.cancel({ forgetSeen: true });
    flights?.seed(plays);
    stop();
    stop = () => {};
    for (const cross of [ghost, host.querySelector(`.${game}-trick`)]) {
      for (const effect of cross?.getAnimations?.() || []) effect.cancel();
    }
    drop();
  };
  return {
    get settling() { return queue.settling; },
    play(seat, card) {
      flights?.capture(seat, card, you); // source rect, before the keyed patch
      queue.play(seat, card);
    },
    /** Resize: settle running flights at their slots and drop unlaunched ones. */
    cancelFlights() { flights?.cancel(); },
    /** Call after the final patch of a render; starts held flights once not blocked. */
    afterRender() {
      flights?.launch(queue.blocked);
      moveSeats();
      for (const animation of flights?.animations || []) track(animation);
    },
    win(seat, plays) { queue.win({ seat, identity: ++sequence }, toPlays(plays)); },
    sync(plays, handIndex) {
      if (disconnected || (hand !== null && handIndex !== hand)) reset(plays);
      else { queue.sync(toPlays(plays)); flights?.seed(plays); }
      hand = handIndex;
      disconnected = false;
    },
    disconnect() { disconnected = true; reset(); },
    reset,
    project(model) {
      you = model.you;
      if (reducedTrickMotion(doc) && queue.collecting) reset(model.plays);
      return { ...model,
        plays: Object.fromEntries(Object.entries(queue.plays).map(([seat, play]) => [seat, play.card])),
        pulseSeat: game === 'sueca' ? collectingSeat : null };
    },
    patch(html) {
      const cross = !ghost && queue.blocked && host.querySelector(`.${game}-trick`);
      if (cross) {
        ghost = cross;
        // Keep the outgoing collection outside the live cross selector.
        // Its WAAPI effect keeps running on these same nodes.
        if (game !== 'sueca') {
          // Computed inset values resolve calc() without incorporating the
          // running WAAPI transform. They are local to the felt padding box.
          const css = cross.ownerDocument?.defaultView?.getComputedStyle?.(cross);
          Object.assign(cross.style, { position: 'absolute',
            left: css?.left || `${cross.offsetLeft}px`, top: css?.top || `${cross.offsetTop}px`,
            transform: 'translate(-50%, -50%)',
            width: css?.width || `${cross.offsetWidth}px`, height: css?.height || `${cross.offsetHeight}px` });
        }
        cross.classList.remove(`${game}-trick`);
        cross.setAttribute('data-trick-exit', '');
        // The old markup no longer describes the live cross. Recreate it even
        // if the next trick's markup happens to be identical.
        lastMarkup = null;
      }
      // Transport controls gain disabled attributes after patching. Reconcile
      // them on reconnect even when the authority sends identical markup.
      const transportDown = host.hasAttribute?.('data-transport-down');
      if (html !== lastMarkup || !host.firstChild || host.firstChild !== lastRoot || transportDown !== lastTransportDown) {
        if (doc.createElement && host.firstChild) {
          const source = doc.createElement('div');
          const template = doc.createElement('template');
          template.innerHTML = html;
          source.append(template.content);
          for (const attr of host.attributes) source.setAttribute(attr.name, attr.value);
          patchTable(host, source, ghost ? new Set([ghost]) : undefined);
        } else host.innerHTML = html;
        lastMarkup = html;
        lastRoot = host.firstChild;
        lastTransportDown = transportDown;
      }
      if (ghost) {
        const parent = host.querySelector(game === 'sueca' ? '.sueca-stage' : `.${game}-felt`);
        if (parent && ghost.parentElement !== parent) parent.append(ghost);
      }
      const live = host.querySelector(`.${game}-trick`);
      if (live) live.style.visibility = queue.blocked ? 'hidden' : '';
    },
  };
}

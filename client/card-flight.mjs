import { flightVector, flyToCentre, motionTokens } from './table-motion.mjs';

/** Incoming public-card flights (#322): player/stack/fan -> its trick slot.
 *
 * Visual only. The source rectangle is captured BEFORE the keyed DOM patch
 * removes the played card; the destination is the real slot element measured
 * AFTER the patch, so enlarged/compact tiers and a scaled felt need no
 * constants. A flight never owns a snapshot, legality or an action.
 */
export const FLIGHT_MS = 832;

const rectOf = (el) => {
  const r = el?.getBoundingClientRect?.();
  return r && r.width > 0 && r.height > 0
    ? { left: r.left, top: r.top, width: r.width, height: r.height } : null;
};

/** Sueca DOM contract: viewer hand button, opponents' face-down stacks, trick slots. */
export const suecaFlightSpec = {
  origin(host, seat, card, you) {
    const q = (sel) => host.querySelector?.(sel) || null;
    const by = (token) => String(token).replace(/["\\]/g, '');
    if (seat === you) {
      return q(`.sueca-cardbtn[data-card="${by(card)}"]`) || q('.sueca-hand-fan')
        || q(`.sueca-seat[data-seat="${seat}"]`);
    }
    const stack = q(`.sueca-stack[data-seat="${seat}"]`);
    const minis = stack?.querySelectorAll?.('.sueca-mini') || [];
    return (minis.length ? minis[minis.length - 1] : null) || stack
      || q(`.sueca-seat[data-seat="${seat}"]`);
  },
  target(host, seat, card) {
    const by = (token) => String(token).replace(/["\\]/g, '');
    return host.querySelector?.(`.sueca-trick .sueca-trick-slot[data-seat="${seat}"] .sueca-play-card[data-card="${by(card)}"]`) || null;
  },
  trick: (host) => host.querySelector?.('.sueca-trick') || null,
};

/** Bridge DOM contract, including declarer-controlled cards from the exposed dummy. */
export const bridgeFlightSpec = {
  origin(host, seat, card, you) {
    const q = (sel) => host.querySelector?.(sel) || null;
    const token = String(card).replace(/["\\]/g, '');
    return q(`.bridge-dummy[data-seat="${seat}"] .bridge-dummy-card[data-card="${token}"]`)
      || (seat === you ? q(`.bridge-cardbtn[data-card="${token}"]`) || q('.bridge-hand') : null)
      || q(`.bridge-stack[data-seat="${seat}"] .bridge-pile-card:last-child`)
      || q(`.bridge-seat[data-seat="${seat}"]`);
  },
  target(host, seat, card) {
    const token = String(card).replace(/["\\]/g, '');
    return host.querySelector?.(`.bridge-trick .bridge-trick-slot[data-seat="${seat}"] .bridge-play-card[data-card="${token}"]`) || null;
  },
  trick: (host) => host.querySelector?.('.bridge-trick') || null,
};

/** Pending/active flight bookkeeping for one table. */
export function cardFlights({ host, spec, reduced = () => false }) {
  let pending = [];
  let active = [];
  const seen = new Set();
  const key = (seat, card) => `${seat}|${card}`;
  const forget = (animation) => { active = active.filter((a) => a !== animation); };
  return {
    /** Animations still flying; the collection waits for these. */
    get animations() { return active.slice(); },
    /** Remember cards that are already shown statically (never a flight). */
    seed(plays) {
      for (const [seat, play] of Object.entries(plays || {})) seen.add(key(seat, play.card ?? play));
    },
    /** Call from the public play event, BEFORE the DOM patch. */
    capture(seat, card, you) {
      const id = key(seat, card);
    if (seen.has(id)) return; // repeated event / already shown
      seen.add(id);
      if (reduced()) return;
      const from = rectOf(spec.origin(host, seat, card, you));
      if (from) pending.push({ seat, card, from });
    },
    /** Call after every patch. Held while the previous collection is still on screen. */
    launch(blocked) {
      if (blocked || !pending.length) return;
      const batch = pending;
      pending = [];
      if (reduced()) return;
      const ready = [];
      for (const flight of batch) {
        const el = spec.target(host, flight.seat, flight.card);
        const end = rectOf(el);
        if (!el?.animate || !end) continue;
        const startScale = Math.min(4, Math.max(.2, flight.from.width / end.width));
        const dx = flight.from.left + flight.from.width / 2 - end.left - end.width / 2;
        const dy = flight.from.top + flight.from.height / 2 - end.top - end.height / 2;
        // Source already coincides with the slot: nothing to fly, never hold the collection.
        if (Math.abs(dx) < .5 && Math.abs(dy) < .5 && Math.abs(startScale - 1) < .01) continue;
        ready.push({ el, startScale, from: flightVector(el, flight.from, null, end) });
      }
      if (!ready.length) return;
      const timing = motionTokens(ready[0].el, FLIGHT_MS);
      for (const { el, startScale, from } of ready) {
        const animation = flyToCentre(el, from, { x: 0, y: 0 }, { startScale, ...timing, overshoot: 0 });
        if (!animation) continue;
        active.push(animation);
        const settle = () => forget(animation);
        const before = animation.onfinish;
        const beforeCancel = animation.oncancel;
        animation.onfinish = (e) => { before?.call(animation, e); settle(); };
        animation.oncancel = (e) => { beforeCancel?.call(animation, e); settle(); };
      }
    },
    /** Resize/disconnect/hand change/teardown: drop pending, settle running. */
    cancel({ forgetSeen = false } = {}) {
      pending = [];
      const running = active;
      active = [];
      for (const animation of running) animation.cancel?.();
      if (forgetSeen) seen.clear();
    },
  };
}

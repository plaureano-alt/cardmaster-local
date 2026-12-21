/** FIFO of visual tricks only. Never owns a snapshot, legality or an action. */
export function trickPresentation({ changed, collect }) {
  let pending = [];
  let active = null;
  let seed = {};
  let epoch = 0;
  const winners = new Set();
  const pump = () => {
    if (active || !pending[0]?.winner) return;
    const group = pending.shift();
    active = group;
    const generation = epoch;
    collect(group, () => {
      if (generation !== epoch || active !== group) return;
      active = null;
      seed = {};
      changed(); // mount the next cards BEFORE measuring their landing/collection
      pump();
    });
  };
  return {
    get plays() { return pending[0]?.plays || active?.plays || seed; },
    get blocked() { return Boolean(active && pending.length); },
    get collecting() { return Boolean(active); },
    /** Includes queued winners during the changed-before-pump render. */
    get settling() { return Boolean(active || pending.some((group) => group.winner)); },
    play(seat, card) {
      if (!pending.length || pending.at(-1).winner) pending.push({ plays: { ...seed } });
      seed = {};
      pending.at(-1).plays[seat] = { seat, card };
    },
    win(winner, plays) {
      if (winners.has(winner.identity)) return;
      winners.add(winner.identity);
      if (!pending.length || pending.at(-1).winner) pending.push({ plays: { ...plays } });
      pending.at(-1).winner = winner;
      pump();
    },
    sync(plays) {
      if (!active && !pending.length) { seed = { ...plays }; return; }
      const entries = Object.entries(plays || {});
      if (!entries.length) return; // cleared authority must not erase a collection
      const matches = (group) => entries.every(([seat, play]) => group?.plays[seat]?.card === play.card);
      if (matches(active)) return; // a matching old snapshot cannot replay it
      const tail = pending.at(-1);
      if (tail && !tail.winner) {
        const compatible = entries.every(([seat, play]) => !tail.plays[seat]
          || tail.plays[seat].card === play.card);
        if (compatible) tail.plays = { ...tail.plays, ...plays };
        else if (!active) pending = [{ plays: { ...plays } }];
      } else if (!matches(tail)) pending.push({ plays: { ...plays } });
    },
    reset(plays = {}) {
      ++epoch;
      active = null;
      pending = [];
      seed = { ...plays };
      winners.clear();
    },
  };
}

/** Completion (including cancellation), with a bounded missing-event fallback.
 * Existing animation handlers keep their ownership of effects/score flights.
 */
export function afterAnimations(effects, { later, clearLater, timeout, done }) {
  let remaining = effects.filter(Boolean).length;
  let settled = false;
  let timer;
  const handlers = [];
  const finish = () => {
    if (settled) return;
    settled = true;
    clearLater(timer);
    for (const restore of handlers) restore();
    done();
  };
  timer = later(finish, Math.min(5000, Math.max(0, timeout)));
  for (const animation of effects.filter(Boolean)) {
    let ended = false;
    const finishBefore = animation.onfinish;
    const cancelBefore = animation.oncancel;
    const end = () => { if (!ended) { ended = true; if (--remaining === 0) finish(); } };
    const onfinish = (event) => { finishBefore?.call(animation, event); end(); };
    const oncancel = (event) => { cancelBefore?.call(animation, event); end(); };
    animation.onfinish = onfinish;
    animation.oncancel = oncancel;
    handlers.push(() => {
      if (animation.onfinish === onfinish) animation.onfinish = finishBefore;
      if (animation.oncancel === oncancel) animation.oncancel = cancelBefore;
    });
  }
  if (!remaining) finish();
  return () => {
    settled = true;
    clearLater(timer);
    for (const restore of handlers) restore();
  };
}

/** Shared shell-resolved reduced-motion preference (motion-on means reduce). */
export function reducedTrickMotion(doc) {
  return Boolean(doc?.body?.classList?.contains('motion-on'));
}

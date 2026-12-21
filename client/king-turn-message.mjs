/** King turn-message presentation. The server owns the turn and the gate. */
export const KING_TURN_FADE_MS = 300;
export const KING_BOT_HOLD_MS = 700;

/** Serialize turns; ACK only the bot turn whose fade has actually finished. */
export function createKingTurnMessages({ later, clearLater, changed, acknowledge, reduced = () => false }) {
  let current = null;
  let wanted = null;
  let timer = null;
  let serial = 0;
  let disposed = false;
  const completed = new Set();
  const arm = (ms, fn) => { timer = later(() => { timer = null; if (!disposed) fn(); }, ms); };
  const clear = () => { if (timer !== null) clearLater(timer); timer = null; };
  function fade() {
    if (!current || current.phase === 'out') return;
    current = { ...current, phase: 'out' };
    changed();
    arm(reduced() ? 0 : KING_TURN_FADE_MS, () => {
      const finished = current;
      current = null;
      if (finished.bot && finished.token && !completed.has(finished.token)) {
        completed.add(finished.token);
        acknowledge(finished.token);
      }
      changed();
      pump();
    });
  }
  function pump() {
    if (disposed) return;
    if (current) {
      if (!current.bot && current.phase !== 'out' && (!wanted || wanted.token !== current.token)) fade();
      return;
    }
    if (!wanted || completed.has(wanted.token)) return;
    current = { ...wanted, phase: 'show', id: ++serial };
    changed();
    if (current.bot) arm((reduced() ? 0 : KING_TURN_FADE_MS) + KING_BOT_HOLD_MS, fade);
  }
  return {
    get current() { return current; },
    turn(next) { wanted = next; pump(); },
    reset() { clear(); current = null; wanted = null; completed.clear(); },
    dispose() { disposed = true; clear(); current = null; wanted = null; completed.clear(); },
  };
}

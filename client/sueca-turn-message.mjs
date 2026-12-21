import { STATE_ANNOUNCEMENT_MS } from './state-announcement.mjs';

/** Fade-out length of a bottom message (CSS twin: `.sueca-bottom-msg` transition). */
export const TURN_MESSAGE_FADE_MS = 300;

/**
 * Public actor of a Sueca table. Only the server's `expected_seat` is
 * authoritative (Sueca passes to the RIGHT; King's `(lead+count)%4` is the
 * wrong direction, #197). Our own legal play is the single honest fallback;
 * anything else is unknown, and an unknown actor is never named.
 * @param {Record<string, any>|null|undefined} state protocol.State
 * @param {number|null} viewer viewer seat, null when unknown
 * @returns {number|null}
 */
export function suecaActorSeat(state, viewer) {
  const st = state || {};
  if (st.phase !== 'playing') return null;
  const given = st.expected_seat;
  if (Number.isInteger(given) && given >= 0 && given < 4) return given;
  const play = st.legal && Array.isArray(st.legal.play) ? st.legal.play : [];
  return play.length && Number.isInteger(viewer) ? viewer : null;
}

/**
 * Serialized bottom-frame message lifecycle (KING style, Sueca #324).
 *
 *  - `played(seat, card)`: past tense, public play of another seat; held for
 *    the published reading interval, then faded. Plays queue in arrival order
 *    and never replace a message that is still owed its fade.
 *  - `turn(seat)`: upcoming prompt for the (human or viewer) actor; appears
 *    only after the previous message finished fading, stays until the actor
 *    changes (the move was accepted), then fades. A bot actor, an unknown
 *    actor or `null` shows no prompt, and a rejected move changes nothing.
 *
 * Presentation only: it never gates input and never delays a wire action.
 * Reduced motion keeps the same order and reading hold, with a 0 ms fade.
 * @param {{later: Function, clearLater: Function, changed: Function,
 *          reduced?: () => boolean}} options
 * @returns {{played: Function, turn: Function, resetHand: Function,
 *            reset: Function, dispose: Function, readonly current: object|null}}
 */
export function createTurnMessages({ later, clearLater, changed, reduced = () => false }) {
  let current = null; // {kind, seat, card?, phase: 'show'|'out', id}
  let queue = [];
  let wanted = null; // {seat} of the prompt that should be on screen
  let timer = null;
  let disposed = false;
  let serial = 0;
  const announced = new Set();

  const arm = (ms, fn) => {
    timer = later(() => { timer = null; if (!disposed) fn(); }, ms);
  };
  const clear = () => {
    if (timer !== null) clearLater(timer);
    timer = null;
  };
  function fade() {
    if (!current || current.phase === 'out') return;
    current = { ...current, phase: 'out' };
    changed();
    arm(reduced() ? 0 : TURN_MESSAGE_FADE_MS, () => { current = null; changed(); pump(); });
  }
  function pump() {
    if (disposed) return;
    if (current) {
      // A prompt is open-ended: it leaves when the actor moved or a play is owed.
      if (current.kind === 'turn' && current.phase === 'show'
        && (queue.length || !wanted || wanted.seat !== current.seat)) fade();
      return;
    }
    if (queue.length) {
      const next = queue.shift();
      current = { kind: 'played', seat: next.seat, card: next.card, phase: 'show', id: ++serial };
      changed();
      arm(STATE_ANNOUNCEMENT_MS, fade);
    } else if (wanted) {
      current = { kind: 'turn', seat: wanted.seat, phase: 'show', id: ++serial };
      changed();
    }
  }
  return {
    get current() { return current; },
    played(seat, card, hand = null) {
      if (disposed || !Number.isInteger(seat) || seat < 0 || !card) return;
      const key = `${hand}:${seat}:${card}`;
      if (announced.has(key)) return; // replayed event: one announcement only
      announced.add(key);
      queue.push({ seat, card });
      if (queue.length > 4) queue.shift();
      pump();
    },
    turn(seat) {
      if (disposed) return;
      wanted = Number.isInteger(seat) && seat >= 0 && seat < 4 ? { seat } : null;
      pump();
    },
    /** New hand: forget plays of the previous one (a card is played once per hand). */
    resetHand() {
      announced.clear();
    },
    /** Transport loss: drop what is on screen; a fresh snapshot re-derives the prompt. */
    reset() {
      clear();
      current = null;
      queue = [];
      wanted = null;
    },
    dispose() {
      disposed = true;
      clear();
      current = null;
      queue = [];
    },
  };
}

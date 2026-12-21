import { reduceMotionPref, RESCUE_PULSE_MS, RESCUE_STATIC_MS } from './table.mjs';

/** King-equivalent, lifecycle-owned rescue feedback for Sueca/Bridge seat chips. */
export function flashSeatRescue(C, game, seat, later) {
  if (!Number.isInteger(seat) || seat < 0 || seat > 3) return;
  const chip = C.host.querySelector(`.${game}-seat[data-seat="${seat}"]`);
  if (!chip) return;
  const reduced = reduceMotionPref(C);
  const cls = reduced ? 'rescued-static' : 'rescued';
  chip.classList.add(cls);
  later(() => chip.classList.remove(cls), reduced ? RESCUE_STATIC_MS : RESCUE_PULSE_MS);
}

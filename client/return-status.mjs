/** Same-running-client return disclosure. No persistence or new credentials. */
const KEYS = Object.freeze({
  reconnecting: 'return.reconnecting', restored: 'return.restored',
  expired: 'return.expired', left: 'return.left',
});

const escape = (value) => String(value).replace(/[&<>"']/g,
  (char) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[char]);

/** A live bearer belongs to this running client; returning never cold-joins. */
export function canReturnToTable(client, status = null) {
  return Boolean(client?.token && client.room?.code && Number.isInteger(client.seat) && client.seat >= 0
    && !client.closing && !client.roomGone && !['left', 'expired'].includes(status?.state));
}

/** One click reopens the existing seat; protocol resume still owns its authority. */
export function returnToTableMarkup(client, status, T) {
  return canReturnToTable(client, status)
    ? `<div class="return-status return-table-cta"><button type="button" class="btn primary" data-act="return-to-table">${escape(T('return.to_table'))}</button></div>` : '';
}

/** Outcome messages (restored/left/expired) dismiss themselves after this long. */
export const RETURN_DISMISS_MS = 1000;
const DISMISSING = new Set(['restored', 'left', 'expired']);

/** Pure localized markup shared by King, Sueca and Bridge. */
export function returnStatusMarkup(status, T) {
  if (!status || !KEYS[status.state]) return '';
  const hands = (status.botHands || []).map((n) => n + 1).join(', ');
  const accounting = hands ? `<span class="return-bot-hands">${escape(T('return.bot_hands', { h: hands }))}</span>` : '';
  const spinner = status.state === 'reconnecting' ? '<span class="return-spinner" aria-hidden="true"></span>' : '';
  return `<div class="return-status" data-return="${status.state}" role="status">`
    + `${spinner}<span>${escape(T(KEYS[status.state]))}</span>${accounting}</div>`;
}

/**
 * Restore needs BOTH a resume acknowledgement and its private snapshot.
 * Open/roster/connected alone are not authority. Only a server refusal expires
 * a return; a retry limit or the passage of Grace does not prove a loss.
 */
export function createReturnStatus(client, repaint, opts = {}) {
  let seat = client.seat;
  let status = null;
  let waiting = false;
  let assigned = false;
  let botHands = [];
  let timer = null;
  const subscribers = new Set();
  const ttl = Number.isFinite(opts.ttlMs) ? opts.ttlMs : RETURN_DISMISS_MS;
  const schedule = opts.setTimeout || ((fn, ms) => globalThis.setTimeout(fn, ms));
  const cancel = opts.clearTimeout || ((id) => globalThis.clearTimeout(id));
  const notify = () => { repaint(); for (const fn of subscribers) fn(); };
  const stop = () => { if (timer !== null) cancel(timer); timer = null; };
  /** Permanent rule: a state message never blocks play — it dismisses itself. */
  const dismiss = (token) => {
    if (token !== status) return;
    timer = null;
    status = null;
    botHands = [];
    notify();
  };
  const set = (state) => {
    stop();
    status = { state, botHands: [...botHands] };
    if (DISMISSING.has(state)) {
      const mine = status;
      timer = schedule(() => dismiss(mine), ttl);
    }
    notify();
  };
  const drop = () => {
    if (client.closing || status?.state === 'left' || status?.state === 'expired') return;
    if (!client.token && seat == null) return;
    seat = client.seat ?? seat;
    waiting = true;
    assigned = false;
    set('reconnecting');
  };
  return {
    get status() { return status; },
    markup(T) { return returnStatusMarkup(status, T); },
    /** Repaint a mounted table without adding another client subscription. */
    subscribe(fn) { subscribers.add(fn); return () => subscribers.delete(fn); },
    attach() {
      const off = [];
      const on = (type, fn) => off.push(client.on(type, fn));
      for (const type of ['close', 'socket_error', 'send_failed', 'resume_gave_up']) on(type, drop);
      on('seat_assigned', (msg) => {
        seat = msg.seat;
        if (!waiting) {
          if (status?.state === 'expired' || status?.state === 'left') {
            stop();
            status = null;
            botHands = [];
            notify();
          }
          return;
        }
        assigned = true;
        botHands = Array.isArray(msg.bot_hands) ? msg.bot_hands.filter(Number.isInteger) : [];
      });
      on('state', (msg) => {
        if (waiting && assigned && client.open !== false && msg.you === seat) {
          waiting = false;
          set('restored');
        }
      });
      on('seat_rescued', (msg) => {
        if (msg.seat !== seat) return;
        if (msg.reason === 'left') { waiting = false; set('left'); }
        else if (msg.reason === 'timeout') drop();
      });
      on('error', (msg) => {
        if (waiting && ['seat_taken', 'no_room'].includes(msg.code)) {
          waiting = false;
          set('expired');
        }
      });
      return () => { stop(); off.forEach((fn) => fn()); };
    },
  };
}

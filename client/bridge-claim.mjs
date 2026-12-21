// Bridge claim / concession UI (#413, WBF Laws 68-71): pure view-model and markup, DOM-less testable.
// The server owns every decision; this module only reads `legal.can_claim*` and `bridge.claim`, and never
// sees the opponents' hidden hands (the claimer's own hand is shown to the OPPOSING deciders only).
import { cardFace, suitGlyph } from './table.mjs';

const SUITS = ['S', 'H', 'D', 'C'];
const RANKS = ['A', 'K', 'Q', 'J', 'T', '9', '8', '7', '6', '5', '4', '3', '2'];

const int = (v, d = 0) => (Number.isInteger(v) ? v : d);
const esc = (v) => String(v ?? '').replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');

/**
 * The claim controls the server offers this seat (never invented client-side).
 * @param {Record<string, any>} st last state snapshot
 * @returns {{can: boolean, remaining: number, canAnswer: boolean, canCancel: boolean}}
 */
export function claimLegal(st) {
  const legal = st && typeof st.legal === 'object' && st.legal && !Array.isArray(st.legal) ? st.legal : {};
  return {
    can: legal.can_claim === true,
    remaining: int(legal.claim_remaining),
    canAnswer: legal.can_claim_answer === true,
    canCancel: legal.can_claim_cancel === true,
  };
}

/**
 * The pending claim block, normalised; null when none.
 * @param {Record<string, any>} bridge
 */
export function pendingClaim(bridge) {
  const c = bridge && typeof bridge.claim === 'object' ? bridge.claim : null;
  if (!c) return null;
  return {
    seat: int(c.seat, -1), side: c.side === 'ew' ? 'ew' : 'ns', tricks: int(c.tricks), remaining: int(c.remaining),
    totalDecl: int(c.total_decl), hand: Array.isArray(c.hand) ? c.hand.map(String) : [],
    needVotes: Array.isArray(c.need_votes) ? c.need_votes.map(Number) : [],
  };
}

/**
 * Contract outcome if `total` tricks go to the declaring side.
 * @param {{level?: number}|null} contract
 * @param {number} total
 * @returns {{made: boolean, delta: number}|null} delta: overtricks when made, undertricks when down
 */
export function contractOutcome(contract, total) {
  if (!contract || !Number.isInteger(contract.level)) return null;
  const need = contract.level + 6;
  return total >= need ? { made: true, delta: total - need } : { made: false, delta: need - total };
}

/** Declaring side's final tricks if the claimer's side takes `k` of `remaining` more tricks. */
export function declaringTotal(bridge, claimerSeat, k, remaining) {
  const decl = int(bridge?.contract?.declarer, -1);
  const won = (Array.isArray(bridge?.tricks) ? bridge.tricks : [])
    .filter((t) => int(t?.winner, -1) >= 0 && int(t.winner) % 2 === decl % 2).length;
  return won + (claimerSeat % 2 === decl % 2 ? k : remaining - k);
}

/** The picker's value: stays inside 0..remaining and DEFAULTS to `remaining`, never to the 0 concession. */
export function clampPick(pick, remaining) {
  if (!Number.isInteger(pick)) return remaining;
  return Math.max(0, Math.min(remaining, pick));
}

/**
 * Which claim surface this viewer sees.
 * @returns {'proposer'|'answer'|'waiting'|null}
 */
export function claimRole(model) {
  const p = pendingClaim(model.bridge);
  if (!p) return model.claimOpen && model.claimLegal?.can ? 'proposer' : null;
  if (model.claimLegal?.canAnswer) return 'answer';
  return 'waiting';
}

/** The Claim button (never rendered for dummy: the server never offers it there). */
export function claimButtonMarkup(model, T) {
  if (!model.claimLegal?.can || pendingClaim(model.bridge)) return '';
  return `<button class="btn ghost sm bridge-claim-btn" type="button" data-act="claim-open" aria-haspopup="dialog">${esc(T('bridge.claim'))}</button>`;
}

function outcomeText(model, T, k, remaining, seat) {
  const out = contractOutcome(model.bridge?.contract, declaringTotal(model.bridge, seat, k, remaining));
  if (!out) return '';
  return out.made ? T('bridge.claim_making', { n: out.delta }) : T('bridge.claim_down', { n: out.delta });
}

function handMarkup(hand) {
  return SUITS.map((s) => {
    const cards = hand.filter((t) => t.endsWith(s))
      .sort((a, b) => RANKS.indexOf(a.slice(0, -1)) - RANKS.indexOf(b.slice(0, -1)));
    if (!cards.length) return '';
    const art = (t) => (t[0] === 'T' ? `10${t[1]}` : t);
    return `<div class="bridge-claim-suit" data-suit="${s}"><span class="bridge-claim-glyph">${esc(suitGlyph(s))}</span>`
      + cards.map((t) => `<span class="bridge-claim-card" data-card="${esc(t)}">${cardFace(art(t), { cls: 'bridge-face' })}</span>`).join('')
      + '</div>';
  }).join('');
}

/**
 * The claim sheets: proposer picker (with the explicit 0-concession confirmation), the opposing decision
 * dialog (claimer's remaining cards) and the compact waiting bar.
 * @param {Record<string, any>} model
 * @param {{T: Function, nameOf?: (seat: number) => string}} C
 */
export function claimMarkup(model, C) {
  const T = C.T;
  const role = claimRole(model);
  if (!role) return '';
  const p = pendingClaim(model.bridge);
  const who = String(C.nameOf ? C.nameOf(p ? p.seat : model.you) : '');
  if (role === 'proposer') {
    const remaining = model.claimLegal.remaining;
    const pick = clampPick(model.claimPick, remaining);
    const zero = pick === 0;
    const grid = Array.from({ length: remaining + 1 }, (_, k) => `<button class="btn bridge-claim-num${k === pick ? ' selected' : ''}${k === 0 ? ' danger' : ''}" `
      + `type="button" data-act="claim-pick" data-n="${k}" aria-pressed="${k === pick}" style="min-width:40px;min-height:40px">${k}</button>`).join('');
    if (zero && model.claimConfirmZero) {
      return `<section class="bridge-claim bridge-claim-confirm" role="alertdialog" aria-label="${esc(T('bridge.claim_concede_title'))}">`
        + `<h3 class="cm-overlay-head">${esc(T('bridge.claim_concede_title'))}</h3>`
        + `<p>${esc(T('bridge.claim_concede_body', { b: remaining }))}</p>`
        + `<div class="rowline"><button class="btn danger" type="button" data-act="claim-concede-yes" style="min-height:40px">${esc(T('bridge.claim_concede_yes'))}</button>`
        + `<button class="btn ghost" type="button" data-act="claim-concede-no" style="min-height:40px">${esc(T('bridge.claim_back'))}</button></div></section>`;
    }
    const label = zero
      ? T('bridge.claim_concede_all', { b: remaining, s: outcomeText(model, T, 0, remaining, model.you) })
      : T('bridge.claim_confirm', { a: pick, b: remaining, s: outcomeText(model, T, pick, remaining, model.you) });
    return `<section class="bridge-claim bridge-claim-propose" role="dialog" aria-label="${esc(T('bridge.claim'))}">`
      + `<h3 class="cm-overlay-head">${esc(T('bridge.claim'))}</h3>`
      + `<p class="bridge-claim-hint">${esc(T('bridge.claim_hint', { b: remaining }))}</p>`
      + `<div class="bridge-claim-grid">${grid}</div>`
      + `<div class="rowline"><button class="btn${zero ? ' danger' : ''} bridge-claim-send" type="button" data-act="claim-send" style="min-height:40px">${esc(label)}</button>`
      + `<button class="btn ghost" type="button" data-act="claim-close" style="min-height:40px">${esc(T('bridge.claim_cancel_local'))}</button></div></section>`;
  }
  if (role === 'answer') {
    const concede = p.tricks === 0;
    const title = concede ? T('bridge.claim_concedes', { who }) : T('bridge.claim_claims', { who, a: p.tricks, b: p.remaining });
    const outcome = outcomeText(model, T, p.tricks, p.remaining, p.seat);
    return `<section class="bridge-claim bridge-claim-answer" role="alertdialog" aria-label="${esc(title)}" data-claimer="${p.seat}">`
      + `<h3 class="cm-overlay-head">${esc(title)}</h3><p class="bridge-claim-outcome${concede ? ' danger' : ''}">${esc(outcome)}</p>`
      + `<div class="bridge-claim-hand" aria-label="${esc(T('bridge.claim_hand'))}">${handMarkup(p.hand)}</div>`
      + `<div class="rowline"><button class="btn" type="button" data-act="claim-accept" style="min-height:40px">${esc(T('bridge.claim_accept'))}</button>`
      + `<button class="btn ghost danger" type="button" data-act="claim-reject" style="min-height:40px">${esc(T('bridge.claim_reject'))}</button></div></section>`;
  }
  const cancel = model.claimLegal?.canCancel
    ? `<button class="btn ghost sm" type="button" data-act="claim-cancel" style="min-height:40px">${esc(T('bridge.claim_cancel'))}</button>` : '';
  return `<div class="bridge-claim bridge-claim-wait" role="status" data-claimer="${p.seat}">`
    + `<span>${esc(T('bridge.claim_waiting'))}</span>${cancel}</div>`;
}

/** Non-blocking line after a claim that did not end the board. */
export function claimNoticeMarkup(model, T) {
  return model.claimNotice ? `<div class="bridge-claim-notice" role="status">${esc(T(model.claimNotice))}</div>` : '';
}

/** Notice key for a `claim_resolved` frame, or null when the board ended. */
export function noticeKeyFor(msg) {
  if (!msg || msg.accepted) return null;
  return msg.reason === 'cancelled' ? 'bridge.claim_cancelled' : 'bridge.claim_rejected';
}

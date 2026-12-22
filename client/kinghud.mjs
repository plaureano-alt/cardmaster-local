// kinghud.mjs — the King HUD surfaces (design/king-hud-v0.md K1–K4 + A1–A2)
// plugged into the generic table anchors defined by table-v0 T3. It never
// invents chrome: K2 fills the in-felt TR box, K4 fills the in-felt TL box
// (via table.mjs) and frames cards, K1 is the overlay behind the TR scoresheet
// button, K3 is a non-modal auction dock on the table.
//
// Everything is driven by protocol-v0 §4 messages:
//   auction_state / bid_placed / bid_passed / auction_closed → K3
//   scoresheet (and state.tricks_won)                        → K1 + K2
//   hand_started / trump                                     → K4
//
// Seat names on every HUD row come from the §4 v0.2 `names` map (room roster
// and state snapshot), with the `seat.me` / `#N` fallbacks when a seat is
// unnamed (shell-v0 D4 amended).
//
// No display string is invented: labels are locale keys resolved through the
// catalog (`data-t` / `data-tt`), and bid codes, rule ids, seats and cards are
// rendered as the locale-neutral data the wire carries.

import { endgameExtrasMarkup, unavailableSetterMarkup, tableClock } from './local-features.mjs';

import {
  TIERS,
  bidPoints,
  cardAt,
  ladder,
  ladderPos,
  ladderRungs,
  negativeTargets,
  normalizeBidCode,
  sheetColumns,
  slotForSeat,
  trickCross,
  tricksPerHand,
} from './layout.mjs';
import { disableTransportControls, transportActionBlocked } from './transport-controls.mjs';
import { positionAuctionChip, positionAuctionDock } from './auction-dock.mjs';
import { bidGridMarkup } from './king-auction-grid.mjs';
import { patchTable } from './table-motion.mjs';

// Cache source markup, never translated/measured innerHTML (which is mutable).
const furnitureMarkup = new WeakMap();

import { esc } from './shell.mjs';
import { resolvePlayerIdentities } from './player-identity.mjs';
import { isNegativeContract, positionName, serverNames, suitGlyph, suitOf } from './table.mjs';

/** King is 10 mãos: 6 negativas + 4 mãos de leilão (king-hud-v0, oracle). */
export const HANDS_TOTAL = 10;
export const NEGATIVE_TOTAL = 6;
export const PARTIES_TOTAL = 4;

/** The four suits a buyer may name (K3 picker) — data, in identity §4 order. */
export const TRUMP_SUITS = ['S', 'H', 'D', 'C'];

/** Contract enum → shared catalog label; never expose a wire enum as prose. */
export const CONTRACT_LABELS = Object.freeze({
  festa: 'ctx.festa', festa_up: 'ctx.festa',
  festa_no_trump: 'ctx.no_trump', festa_down: 'ctx.down',
  frustrado: 'ctx.frustrated',
  no_hearts: 'rule.no_hearts', no_queens: 'rule.no_queens',
  no_kings_jacks: 'rule.no_kings_jacks', no_king_of_hearts: 'rule.no_king_hearts',
  no_tricks: 'rule.no_tricks', last_two_tricks: 'rule.last_two',
});

/**
 * Persistent public contract identity. Snapshots may carry an enum or the
 * settled {owner,buyer,bid} result; deltas fill the gap between snapshots.
 * @param {Record<string, any>} state
 * @param {Array<Record<string, any>>} events
 * @param {Record<string, any>} previous
 * @returns {Record<string, any>}
 */
export function contractModel(state = {}, events = [], previous = {}) {
  // A reconnect can skip hand_started entirely. Reset before folding this
  // hand's auction events, so its fresh buyer/owner information survives.
  const handIndex = state.hand_index;
  const newHand = Number.isInteger(handIndex) && Number.isInteger(previous.hand_index)
    && handIndex !== previous.hand_index;
  let model = newHand ? {} : { ...previous };
  const read = (src) => {
    const raw = src.phase?.contract ?? src.contract;
    const result = raw && typeof raw === 'object' ? raw : src;
    const trump = Object.hasOwn(src, 'trump') ? src.trump : src.phase?.trump;
    if (trump !== undefined) model.trump = trump || null;
    if (Number.isInteger(src.first_leader) && src.first_leader >= 0 && src.first_leader < 4) {
      model.first_leader = src.first_leader;
    } else if (Object.hasOwn(src, 'first_leader')) {
      // Explicit unknowns clear identity. Omission within the same hand is
      // not a reset: an auction_closed delta can precede its next snapshot.
      delete model.first_leader;
    }
    if (Object.hasOwn(src, 'beneficiado_choice')) model.beneficiado_choice = src.beneficiado_choice;
    else if (Object.hasOwn(src, 'dono_choice')) model.beneficiado_choice = src.dono_choice;
    if (Number.isInteger(src.hand_index)) model.hand_index = src.hand_index;
    for (const key of ['owner', 'buyer']) {
      if (Object.hasOwn(result, key)) model[key] = result[key];
    }
    // A reconnect snapshot omits the result object, but keeps the public
    // final choice and auction seats. The accepted standing bidder owns a
    // sale; the beneficiary owns a retake (auction.go: Settle).
    if (model.beneficiado_choice === 'accept' && model.buyer == null
        && Number.isInteger(src.auction?.current_bidder)) {
      model.buyer = src.auction.current_bidder;
    } else if (['nulos', 'cartear', 'frustrado'].includes(model.beneficiado_choice)
        && model.owner == null && src.auction && Number.isInteger(src.auction.dono)) {
      model.owner = src.auction.dono;
      model.buyer = null;
    }
    if (result.frustrated || model.beneficiado_choice === 'frustrado') { model.kind = 'frustrado'; model.buyer = null; }
    else if (typeof raw === 'string' && Object.hasOwn(CONTRACT_LABELS, raw)) model.kind = raw;
    else if (model.beneficiado_choice === 'nulos') model.kind = 'festa_down';
    else if (result.bid) {
      const bid = normalizeBidCode(result.bid);
      // A positive auction close precedes the trump declaration. Absence of
      // a suit at this point is not evidence of no trump.
      model.kind = bid?.endsWith('-') ? 'festa_down' : 'festa_up';
    }
  };
  let started = null;
  for (const ev of events) {
    if (ev.t === 'hand_started') {
      started = ev;
      model = {};
      read(ev);
      if (Number.isInteger(ev.index)) model.hand_index = ev.index;
    }
    if (ev.t === 'auction_closed') read(ev);
  }
  // The close precedes the declaration. A resumed/latest snapshot is the
  // authority, unless hand_started has already advanced beyond that snapshot.
  if (!started || Number.isInteger(handIndex) && handIndex >= started.index) read(state);
  return model;
}

/** Public auction result, only after a value or retake choice is settled. */
export function contractBoxMarkup(model = {}, nameOf = (s) => `#${s + 1}`) {
  // An unknown hand is not evidence that this is one of the four auctions.
  if (!Number.isInteger(model.hand_index) || model.hand_index < 6 || model.hand_index > 9) return '';
  const kind = model.kind;
  if (!['festa', 'festa_up', 'festa_no_trump', 'festa_down', 'frustrado'].includes(kind)) return '';
  if (['festa', 'festa_up'].includes(kind) && !model.trump) return '';
  // An absent buyer alone does not prove a retake (a snapshot may omit the
  // auction result). Only a known null buyer or retake choice identifies the owner.
  const retaken = model.buyer === null || ['nulos', 'cartear', 'frustrado'].includes(model.beneficiado_choice);
  const seat = Number.isInteger(model.buyer) ? model.buyer : retaken ? model.owner : null;
  const setter = Number.isInteger(seat) && seat >= 0 && seat < 4
    ? `<b>${esc(nameOf(seat))}</b>` : unavailableSetterMarkup();
  const choice = { accept: 'ctx.choice.accept', cartear: 'ctx.choice.cartear',
    frustrado: 'ctx.choice.frustrado', nulos: 'ctx.choice.nulos' }[model.beneficiado_choice];
  const mark = kind === 'festa_down' ? '<b data-t="king.nulls"></b>'
    : kind === 'frustrado' ? '<b data-al="ctx.frustrated">👑</b>'
    : kind === 'festa_no_trump' ? '<b data-t="king.nt"></b>' : `<b>${esc(suitGlyph(model.trump))}</b>`;
  return `<section class="king-contract-box" data-anchor="king-contract" data-contract="${esc(kind)}" data-al="king.contract_box" aria-describedby="king-contract-detail">`
    + `${mark} <span data-t="king.by"></span> <span class="king-contract-setter">${setter}</span></section>`
    + '<span class="king-contract-detail" id="king-contract-detail">'
    + (kind === 'frustrado' ? '<b>4−3−3−3</b>' : '')
    + (choice ? `<span data-t="${choice}"></span>` : '')
    + (['festa', 'festa_up', 'festa_no_trump'].includes(kind) && Number.isInteger(model.first_leader)
      ? `<span data-t="auc.opening_leader" data-p='${esc(JSON.stringify({ who: nameOf(model.first_leader) }))}'></span>` : '')
    + '</span>';
}

/** Persistent badge alongside the round readout, outside playable felt slots. */
export function contractBadgeMarkup(model = {}, you = 0, nameOf = (s) => `#${s + 1}`, replay = false) {
  const choiceKey = { accept: 'ctx.choice.accept', cartear: 'ctx.choice.cartear',
    frustrado: 'ctx.choice.frustrado', nulos: 'ctx.choice.nulos' }[model.beneficiado_choice];
  const choice = choiceKey ? `<span class="beneficiado-choice" data-t="${choiceKey}"></span>` : '';
  if (!Object.hasOwn(CONTRACT_LABELS, model.kind)) return choice;
  const key = CONTRACT_LABELS[model.kind];
  const buyer = Number.isInteger(model.buyer);
  const seat = buyer ? model.buyer : model.owner;
  const who = Number.isInteger(seat)
    ? `<span class="contract-who"><span data-t="${buyer ? 'ctx.buyer' : 'ctx.owner'}"></span> `
      + `<b>${esc(nameOf(seat))}</b></span>` : '';
  const trump = ['festa', 'festa_up'].includes(model.kind) && model.trump
    ? `<span data-t="ctx.trump" data-p='${esc(JSON.stringify({ s: suitGlyph(model.trump) }))}'></span>` : '';
  return `<span class="contract-badge" data-contract="${esc(model.kind)}">`
    + (model.kind === 'frustrado' ? '<b>4\u22123\u22123\u22123</b> ' : '')
    + `<b data-t="${key}"></b>${trump}${who}${choice}`
    // Fixed/negative contracts follow the reference's current-turn indicator;
    // keep the named opening-leader announcement for positive declarations.
    + (['festa', 'festa_up', 'festa_no_trump'].includes(model.kind) && Number.isInteger(model.first_leader)
      ? `<span data-t="auc.opening_leader" data-p='${esc(JSON.stringify({ who: nameOf(model.first_leader) }))}'></span>` : '')
    + '</span>';
}

/**
 * K3 view model: what the auction panel shows, from auction_state + the bid
 * deltas. `your_legal_bids` is the ONLY source of enabled bid buttons (§6:
 * "state.legal lists the codes legal right now — clients only offer those").
 * @param {{auction?: Record<string, unknown>, state?: Record<string, unknown>,
 *          events?: Array<Record<string, unknown>>, you?: number, seats?: number,
 *          beneficiadoName?: string, bidderName?: string, handIndex?: number}} [input]
 * @returns {Record<string, unknown>}
 */
export function auctionModel(input = {}) {
  const you = Number(input.you ?? 0);
  const seats = Number(input.seats ?? 4);
  const src = input.auction || (input.state && input.state.auction) || {};
  const events = Array.isArray(input.events) ? input.events : [];
  const bid = normalizeBidCode(src.current_bid ?? null);
  // §6 names TWO carriers for the same seat-scoped truth: the directed
  // `auction_state.your_legal_bids` delta and the state snapshot's `legal`
  // block ({bid, pass, play}). The Go origin answers with snapshots only,
  // so read the snapshot first and keep the delta as fallback — either way
  // these codes remain the ONLY source of enabled bid buttons.
  const stLegal = (input.state && input.state.legal && typeof input.state.legal === 'object')
    ? /** @type {Record<string, unknown>} */ (input.state.legal)
    : null;
  const legal = (Array.isArray(stLegal && stLegal.bid) ? stLegal.bid
    : Array.isArray(src.your_legal_bids) ? src.your_legal_bids : []).map(normalizeBidCode);
  const mayPass = Boolean(stLegal && stLegal.pass)
    || (Array.isArray(src.your_legal_bids) && Boolean(src.pass));
  const active = (Array.isArray(src.active_bidders) ? src.active_bidders : []).map(Number);
  /** @type {Array<{seat: number, bid: string|null, passed: boolean}>} */
  const log = [];
  const passed = [];
  let current = bid;
  for (const ev of events) {
    if (!ev || typeof ev.t !== 'string') continue;
    if (ev.t === 'bid_placed') {
      current = normalizeBidCode(ev.bid);
      log.push({ seat: Number(ev.seat), bid: current, passed: false });
    } else if (ev.t === 'bid_passed') {
      const s = Number(ev.seat);
      passed.push(s);
      log.push({ seat: s, bid: null, passed: true });
    } else if (ev.t === 'auction_curto' || ev.t === 'auction_ultimatum') {
      current = normalizeBidCode(ev.bid) || current;
      log.push({ seat: Number(ev.seat), bid: current, passed: false, curto: true,
        ultimatum: ev.t === 'auction_ultimatum' });
    } else if (ev.t === 'auction_state') {
      current = normalizeBidCode(ev.current_bid ?? current) || current;
    }
  }
  const rungs = ladderRungs(current || null).map((rung) => {
    const mine = legal.includes(rung.code);
    // §6: `your_legal_bids` is the ONLY source of enabled bid buttons; every
    // other rung is drawn as a state (cur / pref / dead), never as a move.
    return { ...rung, state: mine ? 'legal' : rung.state, enabled: mine };
  });
  const decisions = Array.isArray(stLegal?.auction_decision) ? stLegal.auction_decision : [];
  // Wire key `dono` is frozen for compatibility; pt-PT name: beneficiado.
  const beneficiado = Number(src.dono ?? 0);
  const can = (choice) => beneficiado === you && decisions.includes(choice);
  const canAccept = can('accept') || (beneficiado === you && Boolean(current) && legal.includes(current));
  return {
    phase: String(src.phase || input.state && input.state.phase || 'auction'),
    beneficiado,
    seats,
    you,
    speaking: decisions.length > 0 || legal.length > 0 || (active.includes(you) && mayPass),
    canPass: mayPass,
    currentBid: current || null,
    currentPoints: current ? bidPoints(current) : null,
    best: current ? { code: current, points: bidPoints(current) } : null,
    activeBidders: active.length ? active : Array.from({ length: seats }, (_, i) => i),
    legalBids: legal,
    passed,
    log,
    highSeat: highestBidder(log),
    rungs,
    // Each voice comes directly from this seat's server legal menu. In
    // particular 8+ only removes nulos; it never forces acceptance.
    isBeneficiado: beneficiado === you,
    decisions,
    canAccept,
    canCurto: can('curto'),
    canEightOrNulos: can('eight_or_nulos'),
    canFrustrate: can('frustrado'),
    canRetake: can('cartear'),
    canNulos: can('nulos'),
    handIndex: Number(input.handIndex ?? 0),
    // The wire hand index is 0-based; with 6 fixed negatives the first
    // auction round (index 6) is party 1.
    partyIndex: Math.max(1, Number(input.handIndex ?? 1) - NEGATIVE_TOTAL + 1),
    beneficiadoName: input.beneficiadoName || null,
    bidderName: input.bidderName || null,
  };
}

/**
 * Seat of the last bid actually placed in the log (the K3 "high bid" row);
 * null while nobody has bid. Pure, so the tests can pin it.
 * @param {Array<{bid?: string|null, passed?: boolean}>} log
 * @returns {number|null}
 */
export function highestBidder(log) {
  let seat = null;
  for (const row of log || []) {
    if (row && !row.passed && !row.curto && row.bid) seat = Number(row.seat);
  }
  return seat;
}

/**
 * K3 markup: the ladder strip (hero element, A1), your legal bids as buttons,
 * the pass ghost button and the owner controls (#69: no trump picker — the
 * server names trump at settle). No timers
 * anywhere (table-v0: no clocks in v0).
 * @param {Record<string, unknown>} model auctionModel() output
 * @param {(seat: number) => string} nameOf seat → display name (data)
 * @returns {string}
 */
/** Declaration uses the existing auction dock and only the server's menu. */
export function declarationMarkup(state = {}, noTrump = false, nameOf = (s) => `#${s + 1}`) {
  // #179 (Paulo Laureano): settled results already live in the table readout.
  if (!Number.isInteger(state.declaration_seat) && Number.isInteger(state.first_leader)) return '';
  const owner = Array.isArray(state.legal?.declare) ? state.legal.declare : null;
  const menu = state.legal?.set_trump || [];
  const waiting = `<p data-t="auc.declaration_wait" data-p='${esc(JSON.stringify({ who: nameOf(state.declaration_seat) }))}'></p>`;
  let controls = waiting;
  if (owner && owner.length) {
    // #86 G2: the beneficiado who refused an offer declares from the server's
    // `legal.declare` menu: 4 suits, «sem trunfo» (opener asked next) and nulos.
    // Nulos missing from the menu (8+ was offered) is shown disabled + why.
    const suits = ['H', 'D', 'C', 'S'].filter((suit) => owner.some((d) => d.mode === 'suit' && d.suit === suit))
      .map((suit) => `<button class="btn ghost sm" type="button" data-act="declare-suit" data-suit="${esc(suit)}" aria-label="${esc(suit)}">${suitGlyph(suit)}</button>`).join('');
    const leaders = owner.filter((d) => d.mode === 'no_trump')
      .map((d) => `<button class="btn ghost sm" type="button" data-act="declare-leader" data-leader="${esc(d.opener)}" data-t="auc.leader_${esc(d.opener)}"></button>`).join('');
    const nulosAllowed = owner.some((d) => d.mode === 'nulos');
    const nulos = nulosAllowed
      ? '<button class="btn ghost sm" type="button" data-act="declare-nulos" data-t="dir.nulls"></button>'
      : '<button class="btn ghost sm" type="button" data-act="declare-nulos" data-t="dir.nulls" disabled aria-describedby="decl-nulos-why"></button>';
    controls = `<div class="ownctl declchoices">${suits}`
      + (leaders ? '<button class="btn ghost sm" type="button" data-act="declare-no-trump" data-t="auc.no_trump"></button>' : '')
      + `${nulos}</div>`
      + (nulosAllowed ? '' : '<p class="note" id="decl-nulos-why" data-t="auc.nulos_blocked"></p>')
      + (noTrump && leaders ? `<p data-t="auc.first_leader"></p><div class="ownctl declleaders">${leaders}</div>` : '')
      + (state.declare_error ? '<p class="warn" role="alert" data-t="auc.declare_error"></p>' : '');
  } else if (menu.length) {
    const suits = menu.filter((d) => d.trump).map((d) => `<button class="btn ghost sm" data-act="declare-suit" data-suit="${esc(d.trump)}">${suitGlyph(d.trump)}</button>`).join('');
    const leaders = menu.filter((d) => !d.trump).map((d) => `<button class="btn ghost sm" data-act="declare-leader" data-leader="${d.first_leader}" data-t="auc.leader_${d.first_leader}"></button>`).join('');
    controls = `<div class="ownctl declchoices">${suits}`
      + (leaders ? '<button class="btn ghost sm" data-act="declare-no-trump" data-t="auc.no_trump"></button>' : '') + '</div>'
      + (noTrump ? `<p data-t="auc.first_leader"></p><div class="ownctl declleaders">${leaders}</div>` : '');
  }
  return '<section class="auc auction-dock declaration-dock" id="auc" data-anchor="auction" aria-labelledby="auc-title"><div class="auc-controls" role="group" aria-labelledby="auc-title">'
    + '<div class="decl-heading"><h3 id="auc-title" data-t="auc.declare"></h3>'
    + '<span class="decl-scroll" role="img" data-al="auc.scroll_choices" data-tt="auc.scroll_choices" hidden>↕</span></div>'
    + `${controls}</div></section>`;
}

export function auctionMarkup(model, nameOf = (s) => `#${s + 1}`, opts = {}) {
  const legalRungs = (model.rungs || []).filter((rung) => rung.enabled);
  const page = Math.max(0, Math.min(Number(opts.page) || 0, Math.max(0, legalRungs.length - 1)));
  // #267: compact controls expose the complete legal snapshot, never pages.
  const displayed = opts.compact ? legalRungs
    : opts.paged ? legalRungs.slice(page, page + 1) : (model.rungs || []);
  const rungs = displayed
    .map((rung) => {
      const dirKey = rung.direction === 'up' ? 'dir.up' : 'dir.nulls';
      const inner = `<span class="rungcode">${esc(rung.display)}</span>`
        + `<span class="pts">${rung.points}<span class="ptsunit" data-t="tbl.total"></span></span>`
        + `<span class="rdir" data-t="${dirKey}"></span>`
        + (rung.state === 'pref' ? '<span class="pref" aria-hidden="true">\u2217</span>' : '');
      if (rung.enabled) {
        return `<button class="rung legal" type="button" data-act="bid" data-bid="${esc(rung.code)}">${inner}</button>`;
      }
      return `<div class="rung ${esc(rung.state)}" data-bid="${esc(rung.code)}">${inner}</div>`;
    })
    .join('');
  const ownerActions = [['accept', model.canAccept], ['curto', model.canCurto],
    ['eight_or_nulos', model.canEightOrNulos],
    ['frustrate', model.canFrustrate], ['retake', model.canRetake], ['nulos', model.canNulos]]
    .filter(([, enabled]) => enabled).map(([action]) => action);
  if (model.isBeneficiado && ownerActions.length === 0) return '';
  const ownerPage = Math.max(0, Math.min(Number(opts.ownerPage) || 0, Math.max(0, ownerActions.length - 1)));
  const hiddenOwner = action => opts.compact
    ? !ownerActions.includes(action) ? ' hidden' : ''
    : opts.phoneHistory && ownerActions[ownerPage] !== action ? ' hidden' : '';
  const owner = model.isBeneficiado ? `<div class="ownctl cm-speech-bubble cm-speech-bubble--owner cm-speech-bubble--latest" data-age="0">`
    + `<button class="btn primary sm" type="button" data-act="accept"${hiddenOwner('accept')}${model.canAccept ? '' : ' disabled'}`
    + ` data-t="auc.accept_bid" data-p='${esc(JSON.stringify({ b: model.currentBid || '—', p: model.currentPoints ?? '—' }))}' data-tt="auc.tip_owner_close"></button>`
    + `<button class="btn ghost sm" type="button" data-act="curto"${hiddenOwner('curto')}${model.canCurto ? '' : ' disabled'}`
    + ` data-t="auc.curto" data-tt="auc.tip_curto"></button>`
    + (model.canEightOrNulos ? `<button class="btn ghost sm" type="button" data-act="eight_or_nulos"${hiddenOwner('eight_or_nulos')} data-tt="auc.tip_eight_or_nulos">`
      + '<span class="auc-ultimatum-full" data-t="auc.eight_or_nulos"></span><span class="auc-ultimatum-short" data-t="auc.eight_or_nulos_short"></span></button>' : '')
    + `<button class="btn ghost sm" type="button" data-act="frustrate"${hiddenOwner('frustrate')}${model.canFrustrate ? '' : ' disabled'}`
    + ` data-tt="auc.tip_frustrated">4\u22123\u22123\u22123</button>`
    + `<button class="btn ghost sm" type="button" data-act="retake"${hiddenOwner('retake')}${model.canRetake ? '' : ' disabled'}`
    + ` data-t="auc.retake" data-tt="auc.tip_retake"></button>`
    + (model.canNulos ? `<button class="btn ghost sm" type="button" data-act="nulos"${hiddenOwner('nulos')} data-t="dir.nulls"></button>` : '')
    + '</div>'
    + (opts.phoneHistory && !opts.compact && ownerActions.length > 1
      ? `<div class="history-paging owner-paging"><button type="button" class="btn ghost" data-act="auction-owner-prev" data-al="auc.owner_previous"${ownerPage === 0 ? ' disabled' : ''}>‹</button>`
        + `<span role="status">${ownerPage + 1} / ${ownerActions.length}</span>`
        + `<button type="button" class="btn ghost" data-act="auction-owner-next" data-al="auc.owner_next"${ownerPage >= ownerActions.length - 1 ? ' disabled' : ''}>›</button></div>` : '') : '';
  const params = {
    // The wire hand index is 0-based: the auction frame shows it 1-based.
    a: model.partyIndex, b: PARTIES_TOTAL, h: Number(model.handIndex) + 1, who: model.beneficiadoName || nameOf(Number(model.beneficiado)),
  };
  const pass = opts.compact && !model.canPass ? '' : `<button class="btn ghost sm pass" type="button" data-act="pass" data-tt="auc.pass_warn"`
    + `${model.canPass ? '' : ' disabled'}><span data-t="auc.pass"></span>`
    + ' <span class="warn" data-t="auc.pass_warn"></span></button>';
  const ladder = `<div class="ladder" data-current="${esc(model.currentBid || '')}">${rungs}</div>`;
  const bidChoices = opts.paged && !opts.compact
    ? `<div class="auction-paging"><button type="button" class="btn ghost auction-page-nav" data-act="auction-page-prev"`
      + ` data-al="auc.page_previous" data-tt="auc.page_previous"${page === 0 ? ' disabled' : ''}>‹</button>`
      + ladder
      + `<button type="button" class="btn ghost auction-page-nav" data-act="auction-page-next"`
      + ` data-al="auc.page_next" data-tt="auc.page_next"${page >= legalRungs.length - 1 ? ' disabled' : ''}>›</button></div>`
    : ladder;
  const bidding = model.isBeneficiado ? '' : bidChoices;
  if (opts.compact || opts.bidGrid && !model.isBeneficiado) {
    const compactPass = pass.replace(' <span class="warn" data-t="auc.pass_warn"></span>', '');
    const grid = opts.bidGrid && !model.isBeneficiado;
    return `<section class="auc auction-dock ${grid ? 'bid-grid-dock' : 'compact-actions'}${opts.phoneHistory ? ' phone-auction' : ''}"${opts.phoneHistory ? ` data-history-open="${Boolean(opts.historyOpen)}"` : ''} id="auc" data-anchor="auction" aria-labelledby="auc-title">`
      + `<div class="auc-controls"><div class="action-buttons">${model.isBeneficiado ? owner : grid ? bidGridMarkup(model) : ladder + compactPass}</div></div>`
      + `<h3 id="auc-title" hidden data-t="auc.title" data-p='${esc(JSON.stringify(params))}'></h3></section>`;
  }
  return `<section class="auc auction-dock${opts.phoneHistory ? ' phone-auction' : ''}"${opts.phoneHistory ? ` data-history-open="${Boolean(opts.historyOpen)}"` : ''} id="auc" data-anchor="auction" aria-labelledby="auc-title">`
    + `<h3 id="auc-title" hidden data-t="auc.title" data-p='${esc(JSON.stringify(params))}'></h3>`
    + '<div class="auc-controls">' + (model.isBeneficiado ? '' : pass)
    + '<div class="auc-bids">' + bidding + owner + '</div></div></section>';
}

/**
 * K1 view model from the `scoresheet {rows}` payload (one row per completed
 * mão, king/live scoresRow): grid of 10 mão columns + total, 4 seat rows.
 * @param {{rows?: unknown[], seatNames?: (seat: number) => string, you?: number,
 *          currentHand?: number, phase?: string}} [input]
 * @returns {Record<string, unknown>}
 */
export function sheetModel(input = {}) {
  const seats = 4;
  const rows = Array.isArray(input.rows) ? input.rows : [];
  /** @type {Array<Record<string, unknown>|null>} */
  const hands = [];
  for (const raw of rows) {
    let row = raw;
    if (typeof raw === 'string') {
      try {
        row = JSON.parse(raw);
      } catch {
        row = null;
      }
    }
    if (!row || typeof row !== 'object') continue;
    const src = /** @type {Record<string, unknown>} */ (row);
    const scores = Array.isArray(src.scores) ? src.scores.map(Number) : [];
    const tricks = Array.isArray(src.tricks_won) ? src.tricks_won.map(Number) : [];
    hands.push({
      index: Number(src.hand ?? hands.length),
      contract: String(src.contract || ''),
      bid: String(src.bid || ''),
      trump: String(src.trump || ''),
      owner: Number(src.owner ?? -1),
      buyer: src.buyer === null || src.buyer === undefined ? null : Number(src.buyer),
      scores,
      tricks,
      sum: scores.reduce((a, b) => a + (Number(b) || 0), 0),
    });
  }
  /** @type {number[][]} seat → per-hand score (null cell = not played yet) */
  const grid = Array.from({ length: seats }, () => new Array(HANDS_TOTAL).fill(null));
  const totals = new Array(seats).fill(0);
  for (const hand of hands) {
    const col = Number(hand.index);
    if (col < 0 || col >= HANDS_TOTAL) continue;
    for (let s = 0; s < seats; s += 1) {
      const value = Number((/** @type {number[]} */ (hand.scores))[s] || 0);
      grid[s][col] = value;
      totals[s] += value;
    }
  }
  const current = Number(input.currentHand ?? hands.length);
  return {
    hands,
    grid,
    totals,
    columns: sheetColumns(),
    current,
    you: Number(input.you ?? 0),
    replay: Boolean(input.replay),
    names: input.seatNames || (() => ''),
    participants: input.participants || [],
    perHand: tricksPerHand(),
  };
}

/**
 * K1: round-only headers and four named rows; scores and totals never truncate.
 * Positive-round headers follow the viewer-relative table positions, not the
 * auction owner: on a sale scoresRow.owner is the buyer and may repeat.
 * @param {Record<string, any>} model sheetModel() output
 * @param {string} [_tableCode] retained for callers; no room code in the title
 * @returns {string}
 */
export function sheetMarkup(model, _tableCode = '') {
  const cols = (model.columns || []).map((col, i) => {
    const key = col.kind === 'neg' ? `sheet.round_${i + 1}`
      : [model.replay ? 'seat.bottom' : 'seat.me', 'seat.left', 'seat.top', 'seat.right'][i - 6];
    return `<th scope="col" class="${i === Number(model.current) - 1 ? 'cur' : ''}"`
      + (key ? ` data-t="${key}"></th>` : `>${esc(col.label)}</th>`);
  }).join('');
  const body = model.grid.map((_, offset) => {
    const seat = model.replay ? (Number(model.you || 0) + offset) % 4 : offset;
    const row = model.grid[seat];
    const cells = row.map((value, i) => {
      const cls = [i === Number(model.current) - 1 ? 'cur' : '',
        value === null ? 'empty' : value < 0 ? 'neg' : value > 0 ? 'pos' : 'zero'].filter(Boolean).join(' ');
      return `<td class="${cls}">${value === null ? '\u2014' : esc(signed(value))}</td>`;
    }).join('');
    const slot = slotForSeat(seat, Number(model.you) || 0, 4);
    const positionKey = slot === 'bottom' ? (model.replay ? 'seat.bottom' : 'seat.me') : `seat.${slot}`;
    const name = esc(String(model.names(seat)));
    const label = `<span class="sheet-name" title="${name}">${name}</span>`
      + `<span class="sheet-position" data-t="${positionKey}" hidden></span>`;
    return `<tr data-seat="${seat}"><th scope="row" class="seat${seat === Number(model.you) ? ' me-row' : ''}">${label}</th>`
      + `${cells}<td class="tot"><b>${esc(signed(model.totals[seat]))}</b></td></tr>`;
  }).join('');
  return '<div class="ov sheet-ov" id="sheet" data-anchor="scoresheet" data-hand-region="above-fan">'
    + '<div class="sheet"><h3 class="cm-overlay-head" id="scores-title" data-t="sheet.title"></h3>'
    + '<table aria-labelledby="scores-title"><colgroup><col class="sheet-label-col">'
    + (model.columns || []).map(() => '<col>').join('') + '<col class="sheet-total-col"></colgroup>'
    + `<thead><tr><th scope="col" class="rowlab"></th>${cols}`
    + `<th scope="col" data-t="sheet.total"></th></tr></thead><tbody>${body}</tbody></table>`
    + '<button class="btn ghost cm-overlay-close" type="button" data-act="close-sheet" data-t="help.close"></button>'
    + '</div></div>';
}

/** Fit actual translated text after layout; no character-count/phone threshold.
 * @param {Element} root scoresheet subtree
 */
export function fitSheetNames(root) {
  for (const cell of root.querySelectorAll?.('th.seat') || []) {
    const name = cell.querySelector('.sheet-name');
    const position = cell.querySelector('.sheet-position');
    if (!name || !position || !Number.isFinite(name.clientWidth)
        || !Number.isFinite(name.scrollWidth)) continue;
    name.hidden = false;
    const named = Boolean(name.textContent.trim());
    name.hidden = !named;
    position.hidden = named;
  }
}

/**
 * Law D endgame overlay: the `rematch_prompt` poll (§4 v0.1) asks the seated
 * humans whether another game starts on this table. One ask line, two answers —
 * the buttons are the only way out, since the poll is a question, not chrome.
 * Every label is a catalog key (`king.*`); the polled seats are data (§4).
 * @param {{seats?: Array<number|string>|null}} [prompt] the stored rematch_prompt
 * @returns {string} the `.ov` overlay markup (Zone A frame, styles.css)
 */
export function rematchMarkup(prompt = {}) {
  const seats = (Array.isArray(prompt.seats) ? prompt.seats : [])
    .map(Number)
    .filter((s) => Number.isFinite(s) && s >= 0);
  const polled = seats.length
    ? `<div class="polled">${seats.map((s) => `<span class="pseat">${esc(String(s))}</span>`).join('')}</div>`
    : '';
  return '<div class="ov rematch-ov" id="rematch" data-anchor="rematch">'
    + '<div class="sheet rematch">'
    + '<p class="ask" data-t="king.rematch_ask"></p>'
    + polled
    + '<div class="rowline">'
    + '<button class="btn" type="button" data-act="rematch-yes" data-t="king.accept"></button>'
    + '<button class="btn ghost danger" type="button" data-act="rematch-no" data-t="king.leave"></button>'
    + '</div></div></div>';
}

/**
 * P3g-c2b: the hand-over strip (§4 v0.1, Law D) — the closed hand's progress,
 * the running totals and the seat that deals next (`beneficiado` marks `next_dono`;
 * `-1` marks nobody). Locale-neutral: labels ride existing catalog keys, the
 * numbers and seat names are data.
 * @param {{hand_no?:number, hands_per_game?:number, totals?:number[], next_dono?:number}} [view]
 * @param {(seat: number) => string} [nameOf]
 * @returns {string}
 */
export function stripMarkup(view = {}, nameOf = (s) => `#${s + 1}`) {
  const hand = Number(view.hand_no ?? 0);
  const total = Number(view.hands_per_game ?? HANDS_TOTAL);
  const totals = (Array.isArray(view.totals) ? view.totals : []).map(Number);
  const beneficiado = Number(view.next_dono ?? -1);
  const chips = totals
    .map((v, seat) => Number.isFinite(v) ? `<span class="schip${seat === beneficiado ? ' beneficiado' : ''}" data-seat="${seat}">`
      + `<i>${esc(nameOf(seat))}</i><b>${esc(signed(v))}</b></span>` : '')
    .join('');
  return '<div class="hud-strip" id="handstrip" data-anchor="handstrip">'
    + `<span class="hcount"><span data-t="tbl.hand"></span> <b>${hand}/${total}</b></span>`
    + `<span class="schips">${chips}</span>`
    + '</div>';
}

/**
 * P3g-c2b: the winners surface (§4 v0.1) — the final table with EVERY seat
 * tied at the top score carrying `.win`, and the always-present thanks line.
 * @param {{totals?:number[]}} [view]
 * @param {(seat: number) => string} [nameOf]
 * @param {{buttons: string, note: string}} [actions] additional endgame controls and status
 * @returns {string}
 */
export function winnersMarkup(view = {}, nameOf = (s) => `#${s + 1}`, actions = { buttons: '', note: '' }) {
  const totals = (Array.isArray(view.totals) ? view.totals : [])
    .map(value => typeof value === 'number' || (typeof value === 'string' && value.trim())
      ? Number(value) : Number.NaN);
  const valid = totals.filter(Number.isFinite);
  const best = valid.length ? Math.max(...valid) : Number.NaN;
  const rows = totals
    .map((v, seat) => Number.isFinite(v) ? `<div class="wrow${v === best ? ' win' : ''}" data-seat="${seat}">`
      + `<i>${esc(nameOf(seat))}</i><b>${esc(signed(v))}</b></div>` : '')
    .join('');
  return '<div class="ov winners-ov" id="winners" data-anchor="winners">'
    + '<div class="sheet winners" role="region" aria-labelledby="winners-title">'
    + '<h3 class="cm-overlay-head" id="winners-title" data-t="king.final_scores"></h3>'
    + `<div class="wtable">${rows}</div>`
    + '<p class="thanks" data-t="king.match_thanks"></p>'
    + '<div class="endgame-actions"><button class="btn ghost cm-overlay-close" type="button" data-act="close-winners" data-t="king.main_menu"></button>'
    + actions.buttons + '</div>' + (actions.share || '') + actions.note + '</div></div>';
}

/**
 * K4 trump state: which suit is trump, and the oracle rule that a negative mão
 * never shows one. Pure so the tests can pin it.
 * @param {{kind?: string, contract?: string|null, trump?: string|null, bid?: string|null}} [input]
 * @returns {{trump: string|null, mao: boolean, show: boolean}}
 */
export function trumpState(input = {}) {
  const kind = String(input.kind || 'normal');
  const mao = kind !== 'normal' || String(input.contract || '').match(/^\d/) !== null;
  const trump = input.trump ? suitOf(String(input.trump)) || String(input.trump).toUpperCase() : null;
  return { trump: mao ? trump : null, mao, show: mao && Boolean(trump) };
}

/**
 * K4 emphasis for a card: the terracotta frame/glow on trump cards (identity
 * accent.deep), never colour-only (the ctx box carries the `trump:` line).
 * @param {string} token card token
 * @param {string|null|undefined} trump trump suit letter
 * @returns {boolean}
 */
export function isTrumpCard(token, trump) {
  if (!trump) return false;
  return suitOf(String(token)) === String(trump).toUpperCase();
}

/**
 * K2 rows for the in-felt TR live score table (all seats, never a subset):
 * `name · global · running · tricks n/13`.
 * @param {{tricksWon?: Record<string, number>|number[], globals?: number[]|null,
 *          running?: number[]|null, seats?: number, names?: (s: number) => string}} [input]
 * @returns {Array<{seat: number, global: number|null, running: number|null, tricks: number, total: number}>}
 */
export function liveScoreRows(input = {}) {
  const seats = Number(input.seats ?? 4);
  const total = tricksPerHand();
  const won = input.tricksWon || {};
  const out = [];
  for (let s = 0; s < seats; s += 1) {
    const tricks = Array.isArray(won) ? Number(won[s] || 0) : Number(won[s] ?? won[String(s)] ?? 0);
    out.push({
      seat: s,
      global: Array.isArray(input.globals) ? Number(input.globals[s] ?? 0) : null,
      running: Array.isArray(input.running) ? Number(input.running[s] ?? 0) : null,
      tricks,
      total,
    });
  }
  return out;
}

/**
 * Mount the King HUD: K3 auction overlay, K1 scoresheet overlay (opened by the
 * TR scoresheet button, which asks the server for the sheet first), K2 rows and
 * K4 trump frames. Esc closes the topmost overlay (settings-v0 §7).
 * @param {{doc: Document, host: Element, T: (k: string, p?: object) => string,
 *          client: import('./core.mjs').ProtocolClient,
 *          translate: (root: Element|Document, T?: Function) => void,
 *          onTrickFrame?: (v: Record<string, unknown>) => void,
 *          onLeave?: () => void,
 *          onReconfigure?: () => void}} ctx
 * @returns {{handle: (msg: Record<string, unknown>) => void, openSheet: () => void,
 *            closeOverlays: () => void, sheetHTML: () => string, auctionHTML: () => string,
 *            model: Record<string, unknown>}}
 */
export function mountKingHud(ctx) {
  const C = { ...ctx };
  // History detail belongs to one hand, including across reconnect snapshots.
  let historyDetail = null;
  /** @type {Record<string, unknown>} */
  const M = {
    rows: [],
    events: [],
    phase: 'lobby',
    handIndex: 0,
    kind: 'normal',
    contract: null,
    trump: null,
    auction: null,
    sheetOpen: false,
    aucOpen: false,
    /** #85: on tight displays the dock hides behind a chip until tapped. */
    aucPanel: true,
    /** #85: has the seat opened/closed the tight panel this auction? until then a tight display starts folded */
    aucPanelTouched: false,
    auctionPage: 0,
    get historySeat() { return visibleHistory()?.seat ?? null; },
    get historyIndex() { return visibleHistory()?.index ?? null; },
    historyOpen: false,
    historyPage: 0,
    ownerPage: 0,
    /** @type {Record<string, unknown>|null} last `rematch_prompt` we saw */
    rematch: null,
    /** one vote per poll: a second click never re-sends (§3) */
    rematchAnswered: false,
    /** Last actual snapshot; table repaints also send synthetic resyncs. */
    snapshot: null,
    /** last `hand_over` folded from the wire (model() is the authority) */
    handOver: null,
    /** last `game_over` folded from the wire */
    gameOver: null,
    /** the winners surface only paints after a game_over we saw; a dealt hand clears it */
    gameOverSeen: false,
    winnersClosed: false,
    /** Presentation only: authority and rematch consent stay immediate. */
    trickMotionPending: false,
  };
  let pointerMedia = null;
  try {
    pointerMedia = C.doc.defaultView?.matchMedia?.('(pointer: coarse)') || null;
  } catch {
    // Unknown capabilities retain the candidate presentation.
  }
  let pointerListening = false;

  /** @param {Record<string, unknown>} msg @returns {void} */
  function handle(msg) {
    if (!msg || typeof msg.t !== 'string') return;
    if (msg.t === 'trick_motion') {
      M.trickMotionPending = Boolean(msg.pending);
      // Table reconciliation removes these imperative HUD nodes. Restore
      // only endgame surfaces; auction/sheet lifecycles keep their owners.
      paintRematch();
      paintStrip();
      disableTransportControls(C.host);
      return;
    }
    switch (msg.t) {
      case 'hand_started':
        M.handIndex = Number(msg.index ?? M.handIndex);
        M.kind = String(msg.kind || 'normal');
        M.contract = isNegativeContract(msg.contract) ? String(msg.contract) : null;
        M.trump = null;
        // A fixed negative round (rounds 1-6) opens straight in playing:
        // there is no leilão to wait for, so the K3 overlay stays shut.
        M.phase = M.contract ? 'playing' : 'auction';
        M.events = [];
        M.aucOpen = !M.contract;
        // A new hand re-opens the tight-mode panel: the seat decides from there.
        M.aucPanel = true;
        M.aucPanelTouched = false;
        M.auctionPage = 0;
        historyDetail = null;
        M.historyOpen = false;
        M.historyPage = 0;
        M.ownerPage = 0;
        // A dealt hand means the table rematched: the poll is history.
        M.rematch = null;
        M.rematchAnswered = false;
        // Same for the endgame surface: a dealt hand makes it history.
        M.handOver = null;
        M.gameOverSeen = false;
        M.winnersClosed = false;
        break;
      case 'auction_state':
        M.phase = 'auction';
        M.aucOpen = true;
        M.events.push(msg);
        break;
      case 'bid_placed':
      case 'bid_passed':
      case 'auction_curto':
      case 'auction_ultimatum':
        M.events.push(msg);
        break;
      case 'auction_closed':
        M.aucOpen = false;
        M.phase = 'playing';
        M.contract = msg.contract || (msg.bid ? normalizeBidCode(msg.bid) : null);
        M.kind = msg.frustrated ? 'frustrado' : msg.contract || 'festa_down';
        M.trump = M.kind === 'festa_up' ? trumpFrom(msg) : null;
        break;
      case 'rematch_prompt':
        // A repeated/reconnect prompt does not revoke a vote already sent.
        // Only hand_started re-arms consent, not a changed pending-seat list.
        M.rematch = rematchView(msg);
        break;
      case 'hand_over':
        M.handOver = handOverFold(msg);
        break;
      case 'game_over':
        M.gameOver = gameOverFold(msg);
        M.gameOverSeen = true;
        M.phase = 'match_end';
        M.aucOpen = false;
        break;
      case 'scoresheet':
        M.rows = Array.isArray(msg.rows) ? msg.rows : [];
        if (M.sheetOpen) paintSheet();
        break;
      case 'resync': {
        const state = C.client.lastState || {};
        // rebuild() runs for deltas too: do not overwrite a hand_started
        // index/phase with the stale snapshot on each presentation repaint.
        if (state === M.snapshot) break;
        M.snapshot = state;
        if (state.hand_index !== undefined && Number(state.hand_index) !== M.handIndex) {
          M.events = [];
          M.handIndex = Number(state.hand_index);
          historyDetail = null;
          M.historyOpen = false;
          M.historyPage = 0;
          M.ownerPage = 0;
        }
        if (state.phase) M.phase = currentGameOver() ? 'match_end'
          : Number.isInteger(state.declaration_seat) ? 'declaration' : String(state.phase);
        M.aucOpen = M.phase === 'auction' || M.phase === 'declaration';
        if (M.phase !== 'declaration') { M.declareNoTrump = false; M.declareError = false; }
        break;
      }
      default:
        break;
    }
    render();
  }

  /**
   * @param {Record<string, unknown>} msg
   * @returns {string|null}
   */
  function trumpFrom(msg) {
    const raw = msg.trump ?? (msg.bid && typeof msg.bid === 'object' ? msg.bid.trump : null);
    if (!raw) return null;
    return String(raw).toUpperCase().slice(0, 1);
  }

  /** Re-paint the overlays into the table host. */
  function render() {
    paintAuction();
    if (M.sheetOpen) paintSheet();
    paintRematch();
    paintStrip();
    disableTransportControls(C.host);
    if (C.onTrickFrame) C.onTrickFrame({ trump: M.trump, kind: M.kind, phase: M.phase });
  }

  /** Capability/viewport presentation heuristic, not physical device detection. */
  function phoneHistory() {
    const win = C.doc.defaultView;
    if (!C.host.classList?.contains('compact-table') || !win
        || !(Number(win.innerWidth) > 0 && Number(win.innerWidth) <= 520)
        || !(Number(win.innerHeight) > Number(win.innerWidth))
        || !pointerListening || !dockObserver) return false;
    try {
      return pointerMedia?.matches === true;
    } catch {
      return false;
    }
  }

  /** Never project a prior hand's retained detail in any layout. */
  function visibleHistory() {
    return historyDetail?.hand === M.handIndex ? historyDetail : null;
  }

  /** @returns {string} */
  function auctionHTML() {
    if (M.phase !== 'auction' && M.phase !== 'declaration') return '';
    const st = (C.client.lastState || {});
    if (M.phase === 'declaration') {
      // #267: declaration is not a paged auction snapshot. Keep its semantic
      // no-trump entry, disabled-nulos explanation and leader-choice state on
      // phones too; the dedicated declaration dock measures every branch.
      return declarationMarkup(M.declareError ? { ...st, declare_error: true } : st, M.declareNoTrump, seatName);
    }
    const model = auctionModel({
      auction: st.auction || {},
      state: st,
      events: M.events,
      you: C.client.seat ?? -1,
      seats: C.client.seatCount() || 4,
      handIndex: M.handIndex || Number(st.hand_index || 1),
    });
    M.auction = model;
    const compact = Boolean(C.host.classList?.contains('compact-table'));
    const historyDetails = compact || Number(C.doc.defaultView?.innerWidth || 0) <= 1024;
    const phone = phoneHistory();
    if (phone && M.historySeat !== null) {
      M.historyOpen = true;
      if (M.historyIndex !== null) M.historyPage = Number(M.historyIndex);
    }
    M.auctionPage = Math.max(0, Math.min(Number(M.auctionPage) || 0, Math.max(0, model.legalBids.length - 1)));
    if (phone && model.isBeneficiado) {
      const count = [model.canAccept, model.canCurto, model.canEightOrNulos, model.canFrustrate,
        model.canRetake, model.canNulos].filter(Boolean).length;
      M.ownerPage = Math.max(0, Math.min(Number(M.ownerPage) || 0, Math.max(0, count - 1)));
    }
    return auctionMarkup(model, (seat) => seatName(seat), {
      bidGrid: true,
      compact,
      historyDetails, historySeat: historyDetails ? M.historySeat : null, phoneHistory: phone,
      historyOpen: M.historyOpen,
      historyPage: M.historyPage,
      ownerPage: M.ownerPage,
    });
  }

  /**
   * Seat → display name for every HUD name hook (K3 history rows, K1 sheet
   * rows, the K2 score rows, the hand-over strip and the winners table):
   * the SERVER `names` map first — room roster AND state snapshot, the same
   * map table.mjs `rosterWithNames` reads (§4 v0.2, D4 amended) — then the
   * existing fallbacks: our seat is the `seat.me` key, another seat is `#N`.
   * Persona color/glyph stay client-side; only the name comes from the wire.
   * @param {number} seat
   * @returns {string} persona names are data (§4), never translated (I4)
   */
  function seatName(seat) {
    return resolvePlayerIdentities({ seats: C.client.room?.seats, names: serverNames(C.client),
      viewer: C.client.seat, replay: Boolean(tableClock(C.client)), T: C.T })[seat]?.full || C.T('sueca.player');
  }

  /** @returns {string} */
  function sheetHTML() {
    const model = sheetModel({
      rows: M.rows,
      you: C.client.seat ?? 0,
      replay: Boolean(tableClock(C.client)),
      currentHand: M.handIndex || 1,
      phase: M.phase,
      seatNames: (s) => seatName(s),
      participants: C.client.room?.seats || [],
    });
    return sheetMarkup(model, String((C.client.room && C.client.room.code) || ''));
  }

  /**
   * The poll as the HUD reads it: seats are non-negative ints (§4 data).
   * @param {Record<string, unknown>} msg
   * @returns {{seats: number[]}}
   */
  function rematchView(msg) {
    const seats = (Array.isArray(msg.seats) ? msg.seats : []).map(Number)
      .filter((s) => Number.isFinite(s) && s >= 0);
    return { seats };
  }

  /**
   * `hand_over` (§4 v0.1) folded locally for the no-model()-stand-in fallback;
   * core.mjs handOverView is the authority for a real client.
   * @param {Record<string, unknown>} msg
   * @returns {{hand_no:number, hands_per_game:number, totals:number[], next_dono:number}}
   */
  function handOverFold(msg) {
    const totals = (Array.isArray(msg.totals ?? msg.scores) ? (msg.totals ?? msg.scores) : [])
      .map(Number).filter((v) => Number.isFinite(v));
    return {
      hand_no: Number(msg.hand_no ?? 0),
      hands_per_game: Number(msg.hands_per_game ?? HANDS_TOTAL),
      totals,
      next_dono: Number(msg.next_dono ?? -1),
    };
  }

  /**
   * `game_over` (§4 v0.1) folded locally for the fallback branch.
   * @param {Record<string, unknown>} msg
   * @returns {{totals:number[]}}
   */
  function gameOverFold(msg) {
    const totals = (Array.isArray(msg.totals ?? msg.scores) ? (msg.totals ?? msg.scores) : [])
      .map(Number).filter((v) => Number.isFinite(v));
    return { totals };
  }

  /**
   * The live poll: the client model is the authority (core.mjs clears it when a
   * hand is dealt or the seat leaves); the frame we folded is the fallback for
   * a client stand-in without model().
   * @returns {Record<string, unknown>|null}
   */
  function currentRematch() {
    if (C.client && typeof C.client.model === 'function') {
      const fromModel = C.client.model().rematch_prompt;
      return fromModel || null;
    }
    return M.rematch;
  }

  /** @returns {string} the rematch overlay markup for the poll in hand */
  function rematchHTML() {
    if (currentGameOver()) {
      const actions = endgameActions();
      return '<div class="ov rematch-ov" data-anchor="rematch"><div class="sheet rematch">'
        + '<div class="endgame-actions"><button class="btn ghost" type="button" data-act="show-winners" data-t="king.final_scores"></button>'
        + actions.buttons + '</div>' + (actions.share || '') + actions.note + '</div></div>';
    }
    return rematchMarkup(currentRematch() || {});
  }

  /** The server owns seating and consent; replay is just this seat's vote. */
  function endgameActions() {
    const canVote = currentRematch()?.seats?.includes(C.client.seat) && !M.rematchAnswered;
    return {
      buttons: `<button class="btn" type="button" data-act="replay-game" data-t="king.replay"${canVote ? '' : ' disabled'}></button>`
        + '<button class="btn ghost" type="button" data-act="new-king-table" data-t="king.new_table"></button>',
      share: endgameExtrasMarkup(C, Boolean(tableClock(C.client))),
      note: (M.rematchAnswered ? '<p role="status" data-t="king.replay_wait"></p>' : '')
        + '<p class="note" data-t="king.new_table_note"></p>',
    };
  }

  const Resize = C.doc.defaultView?.ResizeObserver;
  const dockObserver = Resize ? new Resize(() => {
    fitAuction();
    const sheet = C.host.querySelector('.ov.sheet-ov');
    if (sheet) fitSheetNames(sheet);
  }) : null;
  const pointerChanged = () => {
    const panel = C.host.querySelector('.auction-dock');
    if (panel && !panel.classList.contains('declaration-dock')
        && Boolean(panel.querySelector('[data-act="auction-history-toggle"]')) !== phoneHistory()) fitAuction();
  };
  try {
    if (typeof pointerMedia?.addEventListener === 'function'
        && typeof pointerMedia?.removeEventListener === 'function') {
      pointerMedia.addEventListener('change', pointerChanged);
      pointerListening = true;
    } else if (typeof pointerMedia?.addListener === 'function'
        && typeof pointerMedia?.removeListener === 'function') {
      pointerMedia.addListener(pointerChanged);
      pointerListening = true;
    }
  } catch {
    pointerListening = false;
  }

  /** Refit after the table's viewport geometry changes; no auction timing. */
  function fitAuction() {
    const panel = C.host.querySelector('.auction-dock');
    if (panel) positionAuctionDock(C.host, panel);
    // #85: a tight display starts FOLDED behind the chip — the measured band
    // cannot host the whole panel, so opening it by default shows a clipped
    // torso. The seat taps the chip when it wants the panel; once it has
    // decided (aucPanelTouched) no refit ever overrides that choice.
    if (panel && panel.classList.contains('tight') && !M.aucPanelTouched) M.aucPanel = false;
    syncAucChip();
  }

  /**
   * #85 (Paulo): show/hide for tight displays. When the fan-free band cannot
   * host the whole panel (positionAuctionDock flags it .tight), the panel
   * folds behind a centred chip above the fan — the same pattern as the
   * score and last-trick furniture icons. The open panel clamps to the band
   * (styles.css --auc-h), so it never covers the cards.
   * @returns {void}
   */
  function syncAucChip() {
    const panel = C.host.querySelector('.auction-dock');
    if (!panel || !panel.classList.contains('tight')) {
      if (panel) panel.classList.remove('off');
      const chip = C.host.querySelector('.auc-chip');
      if (chip) chip.remove();
      return;
    }
    panel.classList[M.aucPanel ? 'remove' : 'add']('off');
    let chip = C.host.querySelector('.auc-chip');
    if (!chip) {
      const wrap = C.doc.createElement('div');
      wrap.innerHTML = aucChipHTML();
      chip = wrap.firstElementChild;
      if (!chip) return;
      C.host.append(chip);
      C.translate(C.host, C.T);
    }
    chip.setAttribute('aria-expanded', String(M.aucPanel));
    positionAuctionChip(C.host, chip);
  }

  /** @returns {string} the tight-display auction toggle, label + standing bid */
  function aucChipHTML() {
    const bid = String((M.auction && M.auction.currentBid) || '');
    return '<button type="button" class="auc-chip" data-act="auc-toggle"'
      + ' aria-controls="auc" aria-expanded="false">'
      + '<svg viewBox="0 0 24 24" aria-hidden="true">'
      + '<path d="M14 3l7 7-2.5 2.5-7-7zM11 9L4 16l3 3 7-7M3 22h10"/></svg>'
      + '<span data-t="auc.chip"></span>'
      + (bid ? `<b class="auc-chip-bid">${esc(bid)}</b>` : '')
      + '</button>';
  }

  /** Reapply the transport lock whenever local navigation replaces controls. */
  function paintAuction() {
    const old = C.host.querySelector('.auction-dock');
    const markup = M.aucOpen ? auctionHTML() : '';
    // The transport guard mutates disabled attributes after reconciliation.
    // A recovery must reconcile legal controls even when their source is equal.
    const markupKey = `${C.host.hasAttribute?.('data-transport-down') ? 'down' : 'up'}:${markup}`;
    if (old && furnitureMarkup.get(old) === markupKey) {
      disableTransportControls(C.host);
      fitAuction();
      return;
    }
    const active = C.doc.activeElement;
    const activeAction = active?.closest?.('[data-act]');
    const focused = old && M.phase === 'auction' && !old.classList.contains('declaration-dock')
      && (old.querySelector('[data-act="auction-history-toggle"]') || phoneHistory())
      && active && old.contains(active) ? activeAction : null;
    const focusKey = focused ? {
      act: focused.dataset.act, bid: focused.dataset.bid, seat: focused.dataset.seat,
      historyIndex: focused.dataset.historyIndex,
    } : null;
    const history = old?.querySelector('.hist-events');
    const scrollTop = history?.scrollTop || 0;
    const follow = !history || history.scrollTop + history.clientHeight >= history.scrollHeight - 4;
    const oldChip = C.host.querySelector('.auc-chip');
    if (oldChip) oldChip.remove();
    dockObserver?.disconnect();
    const sheet = C.host.querySelector('.ov.sheet-ov .sheet');
    if (sheet) dockObserver?.observe(sheet);
    if (!markup) { old?.remove(); return; }
    const wrap = C.doc.createElement('div');
    wrap.innerHTML = markup;
    let node = wrap.firstElementChild;
    if (node) {
      if (old?.nodeType === 1 && node.nodeType === 1 &&
          old.classList.contains('declaration-dock') === node.classList.contains('declaration-dock') &&
          old.classList.contains('bid-grid-dock') === node.classList.contains('bid-grid-dock')) {
        patchTable(old, node);
        node = old;
      } else { old?.remove(); C.host.append(node); }
      furnitureMarkup.set(node, markupKey);
      C.translate(C.host, C.T);
      disableTransportControls(C.host);
      fitAuction();
      // Font completion need not resize the felt. Refit only this live panel.
      C.doc.fonts?.ready?.then(() => { if (node.isConnected) fitAuction(); });
      const felt = C.host.querySelector('.felt');
      const flights = felt?.getAnimations?.({ subtree: true }) || [];
      if (flights.length) Promise.allSettled(flights.map((flight) => flight.finished))
        .then(() => { if (node.isConnected) fitAuction(); });
      const events = node.querySelector('.hist-events');
      if (events) events.scrollTop = follow ? events.scrollHeight : scrollTop;
      if (focusKey && !node.classList.contains('off')) {
        const available = [...node.querySelectorAll('[data-act]')].filter((el) => {
          if (el.disabled) return false;
          let ancestor = el;
          while (ancestor && ancestor !== node && !ancestor.hasAttribute('hidden')) ancestor = ancestor.parentElement;
          return ancestor === node;
        });
        const match = available.find((el) =>
          el.dataset?.act === focusKey.act && el.dataset?.bid === focusKey.bid
          && el.dataset?.seat === focusKey.seat && el.dataset?.historyIndex === focusKey.historyIndex);
        const disclosure = available.find((el) => el.dataset?.act === 'auction-history-toggle');
        const bid = available.find((el) => el.dataset?.act === 'bid');
        (match || disclosure || bid || available[0])?.focus?.();
      }
      if (felt) {
        dockObserver?.observe(felt);
        // Text-scale changes can resize a seat without resizing the felt.
        const zones = node.classList.contains('compact-actions') ? '.seatg, .trick, .hand' : '.seatg';
        for (const zone of felt.querySelectorAll(zones)) dockObserver?.observe(zone);
      }
    }
  }

  function paintSheet() {
    const old = C.host.querySelector('.ov.sheet-ov');
    const markup = M.sheetOpen ? sheetHTML() : '';
    if (old && furnitureMarkup.get(old) === markup) { fitSheetNames(old); return; }
    const oldSheet = old?.querySelector('.sheet');
    if (oldSheet) dockObserver?.unobserve?.(oldSheet);
    if (!M.sheetOpen) { old?.remove(); return; }
    const wrap = C.doc.createElement('div');
    wrap.innerHTML = markup;
    let node = wrap.firstElementChild;
    if (node) {
      node.classList.add('open');
      if (old?.nodeType === 1 && node.nodeType === 1) { patchTable(old, node); node = old; }
      else { old?.remove(); C.host.append(node); }
      furnitureMarkup.set(node, markup);
      C.translate(C.host, C.T);
      fitSheetNames(node);
      dockObserver?.observe(node.querySelector('.sheet'));
    }
  }

  /** Law D: the rematch poll paints whenever the model holds one. */
  function paintRematch() {
    const old = C.host.querySelector('.ov.rematch-ov');
    if (old) old.remove();
    if (M.trickMotionPending) return;
    if (!currentRematch() && !currentGameOver()) return;
    if (currentGameOver() && !M.winnersClosed) return;
    const wrap = C.doc.createElement('div');
    wrap.innerHTML = rematchHTML();
    const node = wrap.firstElementChild;
    if (node) {
      node.classList.add('open');
      C.host.append(node);
      C.translate(C.host, C.T);
    }
  }

  /**
   * The endgame surface in hand: the client model is the authority for both
   * frames (the fallbacks only stand in for a client without model()). Winners
   * paint after a game_over we saw and until the next hand is dealt; before
   * that, a hand_over of the CURRENT hand paints the strip (a dealt hand
   * moves M.handIndex past it, which is the strip's own expiry).
   * @returns {Record<string, unknown>|null}
   */
  function currentHandOver() {
    if (C.client && typeof C.client.model === 'function') {
      return C.client.model().hand_over || null;
    }
    return M.handOver;
  }

  /** @returns {Record<string, unknown>|null} the game_over outcome, if seen */
  function currentGameOver() {
    if (!M.gameOverSeen) return null;
    if (C.client && typeof C.client.model === 'function') {
      return C.client.model().game_over || null;
    }
    return M.gameOver;
  }

  /** Law D: winners after game_over; until then the hand-over strip. */
  function paintStrip() {
    const oldStrip = C.host.querySelector('.hud-strip');
    const oldOv = C.host.querySelector('.ov.winners-ov');
    const over = currentGameOver();
    const handOver = currentHandOver();
    const markup = over ? (!M.winnersClosed && !M.trickMotionPending
      ? winnersMarkup(over, (seat) => seatName(seat), endgameActions()) : '')
      : handOver && Number(handOver.hand_no) === Number(M.handIndex) + 1
        ? stripMarkup(handOver, (seat) => seatName(seat)) : '';
    if (markup && furnitureMarkup.get(over ? oldOv : oldStrip) === markup) return;
    if (oldStrip) oldStrip.remove();
    if (oldOv) oldOv.remove();
    if (over) {
      if (M.winnersClosed || M.trickMotionPending) return;
      const wrap = C.doc.createElement('div');
      wrap.innerHTML = markup;
      const node = wrap.firstElementChild;
      if (node) {
        furnitureMarkup.set(node, markup);
        node.classList.add('open');
        C.host.append(node);
        C.translate(C.host, C.T);
      }
      return;
    }
    const hand = currentHandOver();
    // #72 wire convention: hand_over.hand_no is 1-based while hand_started.index
    // (M.handIndex) is 0-based — hand index 9 closes hand_no 10.
    if (!hand || Number(hand.hand_no) !== Number(M.handIndex) + 1) return;
    const wrap = C.doc.createElement('div');
    wrap.innerHTML = markup;
    const node = wrap.firstElementChild;
    if (node) {
      furnitureMarkup.set(node, markup);
      C.host.append(node);
      C.translate(C.host, C.T);
    }
  }

  /**
   * K1 open: the sole owner of the scoresheet request (§3). Always paint the
   * cached rows, even without a seat or when the request fails.
   * @returns {{ok: boolean, error?: *}} Request outcome; callers may show an
   *   error notice without sending another request.
   */
  function openSheet() {
    M.sheetOpen = true;
    let outcome = { ok: true };
    try {
      C.client.reqScoresheet();
    } catch (error) {
      outcome = { ok: false, error };
    }
    paintSheet();
    return outcome;
  }

  /**
   * Esc / backdrop / close button: the topmost overlay goes away (§7). The
   * rematch poll is NOT dismissed here — it is a question the seat must answer
   * (or leave), and the model still holds it, so it repaints.
   */
  function closeOverlays() {
    if (historyDetail) {
      const { seat, index } = historyDetail;
      const hiddenOnPhone = phoneHistory() && !visibleHistory();
      historyDetail = null;
      if (hiddenOnPhone) M.historyOpen = false;
      paintAuction();
      if (hiddenOnPhone) {
        if (!M.sheetOpen) C.host.querySelector('[data-act="auction-history-toggle"]')?.focus?.();
      } else if (index !== null && C.host.querySelector('[data-act="auction-history-toggle"]')) {
        const row = [...C.host.querySelectorAll('[data-act="auction-history-details"]')]
          .find((el) => el.dataset.seat === String(seat) && el.dataset.historyIndex === index);
        (row || C.host.querySelector('[data-act="auction-history-toggle"]'))?.focus?.();
      } else {
        C.host.querySelector(`[data-act="auction-history-details"][data-seat="${seat}"]`)?.focus?.();
      }
      return;
    }
    const wasSheet = M.sheetOpen;
    M.sheetOpen = false;
    const sheet = C.host.querySelector('.ov.sheet-ov');
    if (sheet) sheet.remove();
    if (wasSheet) return;
    if (M.historyOpen && C.host.querySelector('[data-act="auction-history-toggle"]')) {
      M.historyOpen = false;
      paintAuction();
      C.host.querySelector('[data-act="auction-history-toggle"]')?.focus?.();
      return;
    }
    if (currentGameOver() && !M.winnersClosed && !M.trickMotionPending) {
      M.winnersClosed = true;
      paintStrip();
      paintRematch();
      C.host.querySelector('[data-act="show-winners"]')?.focus?.();
      return;
    }
    // #85: on a tight display Esc folds the panel back to its chip; the
    // auction itself stays open (the chip is the way back).
    const tight = C.host.querySelector('.auction-dock.tight');
    if (tight && M.aucOpen) {
      M.aucPanel = false;
      M.aucPanelTouched = true;
      syncAucChip();
      return;
    }
    // A live declaration is required game input, not a dismissible result.
    if (M.phase === 'declaration') return;
    // A live phone auction cannot disappear without a remaining reopen chip.
    if (M.phase === 'auction' && (phoneHistory() || C.host.classList?.contains('compact-table'))) return;
    if (!wasSheet && M.aucOpen) M.aucOpen = false;
    if (!M.aucOpen) {
      const auc = C.host.querySelector('.auction-dock');
      if (auc) auc.remove();
      dockObserver?.disconnect();
    }
  }

  /**
   * Delegated HUD clicks: bid / pass / owner controls (#69 wire moves) / sheet.
   * @param {Event} ev
   * @returns {void}
   */
  function onClick(ev) {
    const el = ev.target && ev.target.closest ? ev.target.closest('[data-act]') : null;
    if (!el || el.disabled || transportActionBlocked(C.host, el)) return;
    const act = el.dataset.act;
    if (act === 'auction-owner-prev' || act === 'auction-owner-next') {
      const model = M.auction || {};
      const count = [model.canAccept, model.canCurto, model.canEightOrNulos, model.canFrustrate, model.canRetake, model.canNulos].filter(Boolean).length;
      M.ownerPage = Math.max(0, Math.min(Math.max(0, count - 1), (Number(M.ownerPage) || 0) + (act === 'auction-owner-next' ? 1 : -1)));
      paintAuction();
      const control = C.host.querySelector(`[data-act="${act}"]`);
      (control && !control.disabled ? control : C.host.querySelector('.ownctl button:not([hidden])'))?.focus?.();
      return;
    }
    if (act === 'auction-history-prev' || act === 'auction-history-next') {
      const last = Math.max(0, (M.auction?.log || []).length - 1);
      M.historyPage = Math.max(0, Math.min(last, (Number(M.historyPage) || 0) + (act === 'auction-history-next' ? 1 : -1)));
      paintAuction();
      const control = C.host.querySelector(`[data-act="${act}"]`);
      (control && !control.disabled ? control : C.host.querySelector('[data-act="auction-history-toggle"]'))?.focus?.();
      return;
    }
    if (act === 'auction-page-prev' || act === 'auction-page-next') {
      const last = Math.max(0, ((M.auction && M.auction.legalBids) || []).length - 1);
      M.auctionPage = Math.max(0, Math.min(last, Number(M.auctionPage) + (act === 'auction-page-next' ? 1 : -1)));
      paintAuction();
      const same = C.host.querySelector(`[data-act="${act}"]`);
      (same && !same.disabled ? same : C.host.querySelector('.auction-paging [data-act="bid"]'))?.focus?.();
      return;
    }
    if (act === 'auction-history-toggle') {
      M.historyOpen = !M.historyOpen;
      // Closing the disclosure also closes its nested history detail.
      const closesDetail = !M.historyOpen && Boolean(visibleHistory());
      if (closesDetail) historyDetail = null;
      paintAuction();
      C.host.querySelector('[data-act="auction-history-toggle"]')?.focus?.();
      return;
    }
    if (act === 'auction-history-details') {
      const rows = [...C.host.querySelectorAll('[data-act="auction-history-details"]')];
      const index = rows.indexOf(el);
      historyDetail = {
        seat: Number(el.dataset.seat),
        hand: M.handIndex,
        index: el.dataset.historyIndex ?? (index < 0 ? null : String(index)),
      };
      paintAuction();
      C.host.querySelector('[data-act="auction-history-close"]')?.focus?.();
      // Reveal the name as well as its close button in the native touch window.
      if (C.host.classList?.contains('compact-table'))
        C.host.querySelector('.auction-history-detail p')?.scrollIntoView?.({ block: 'nearest', inline: 'nearest' });
      return;
    }
    if (act === 'auction-history-close') {
      closeOverlays();
      return;
    }
    if (act === 'bid') {
      const code = String(el.dataset.bid || '');
      const legal = (M.auction && M.auction.legalBids) || [];
      if (!code || !legal.includes(code)) return; // only your_legal_bids fire
      C.client.action({ bid: code });
      return;
    }
    if (act === 'pass') {
      C.client.action({ pass: true });
      return;
    }
    const choice = { accept: 'accept', curto: 'curto', eight_or_nulos: 'eight_or_nulos', frustrate: 'frustrado', retake: 'cartear', nulos: 'nulos' }[act];
    if (choice) {
      if (M.auction?.decisions.includes(choice)) {
        C.client.action({ auction_decision: choice });
      } else if (choice === 'accept' && M.auction?.canAccept) {
        // Legacy servers also report acceptance as the legal standing bid.
        C.client.action({ bid: String(M.auction.currentBid) });
      }
      return;
    }
    if (act.startsWith('declare-')) {
      const legalNow = C.client.lastState?.legal || {};
      if (Array.isArray(legalNow.declare)) {
        // #86 G2: wire move {declare: {mode, suit?|opener?}}, only from the server's menu.
        const owner = legalNow.declare;
        if (act === 'declare-no-trump') {
          M.declareNoTrump = true;
          // A cached chooser can still be on a suit page from keyboard/pager
          // navigation. Explicit no-trump entry always reveals the openers.
          const panel = C.host.querySelector('.declaration-dock');
          if (panel?.dataset) delete panel.dataset.fitPageIndex;
          paintAuction();
          C.host.querySelector('.declleaders button')?.focus?.();
          fitAuction();
          return;
        }
        const entry = owner.find((d) => (act === 'declare-suit' && d.mode === 'suit' && d.suit === el.dataset.suit)
          || (act === 'declare-leader' && d.mode === 'no_trump' && d.opener === el.dataset.leader)
          || (act === 'declare-nulos' && d.mode === 'nulos'));
        if (entry) {
          M.declareError = false;
          C.client.action({ declare: entry });
        }
        return;
      }
      const menu = legalNow.set_trump || [];
      if (act === 'declare-no-trump' && menu.some((d) => !d.trump)) {
        M.declareNoTrump = true;
        const panel = C.host.querySelector('.declaration-dock');
        if (panel?.dataset) delete panel.dataset.fitPageIndex;
        paintAuction();
        C.host.querySelector('.declleaders button')?.focus?.();
        fitAuction();
      } else {
        const declaration = menu.find((d) => act === 'declare-suit'
          ? d.trump === el.dataset.suit
          : act === 'declare-leader' && !d.trump && d.first_leader === el.dataset.leader);
        if (declaration) C.client.action({ set_trump: declaration });
      }
      return;
    }
    if (act === 'auc-toggle') {
      // #85: fold/open the panel behind the chip on tight displays.
      M.aucPanel = !M.aucPanel;
      M.aucPanelTouched = true;
      syncAucChip();
      return;
    }
    if (act === 'close-winners') {
      // Main Menu is an intentional exit; shell owns seat/socket teardown.
      C.onLeave?.();
      return;
    }
    if (act === 'show-winners') {
      M.winnersClosed = false;
      render();
      C.host.querySelector('[data-act="close-winners"]')?.focus?.();
      return;
    }
    if (act === 'replay-game') {
      answerRematch(true);
      render();
      return;
    }
    if (act === 'new-king-table') {
      // Shell owns intentional leave, multiplayer confirmation and setup.
      C.onReconfigure?.();
      return;
    }
    if (act === 'close-sheet') {
      M.sheetOpen = false;
      paintSheet();
      return;
    }
    if (act === 'rematch-yes' || act === 'rematch-no') {
      answerRematch(act === 'rematch-yes');
    }
  }

  /**
   * `rematch_answer {accept}` (§3) through core.mjs request()/require(), which
   * is what makes it seated-only. One answer per poll: the buttons stay up
   * until the server's next frame (a rematch deals a hand, a decline closes
   * the game), but a second click never re-votes.
   * @param {boolean} accept
   * @returns {boolean} whether the answer reached the wire
   */
  function answerRematch(accept) {
    if (M.rematchAnswered || !currentRematch()?.seats?.includes(C.client.seat)) return false;
    try {
      C.client.rematchAnswer(accept);
    } catch {
      return false; // no seat / no socket: this poll is not ours to answer
    }
    M.rematchAnswered = true;
    return true;
  }

  /**
   * Esc closes the topmost HUD overlay (settings-v0 §7).
   * @param {{key?: string}} ev
   * @returns {void}
   */
  function onKey(ev) {
    if (ev && ev.key === 'Escape' && !ev.defaultPrevented) closeOverlays();
  }

  C.host.addEventListener('click', onClick);
  C.doc.addEventListener('keydown', onKey);
  // #86 G2: an illegal declaration answered by the server is shown, never swallowed.
  const offError = typeof C.client?.on === 'function'
    ? C.client.on('error', () => {
      if (M.phase !== 'declaration') return;
      M.declareError = true;
      paintAuction();
    })
    : null;

  return {
    handle,
    openSheet,
    closeOverlays,
    sheetHTML,
    auctionHTML,
    rematchHTML,
    answerRematch,
    model: M,
    seatName,
    destroy() {
      dockObserver?.disconnect();
      if (pointerListening) {
        if (typeof pointerMedia?.removeEventListener === 'function') pointerMedia.removeEventListener('change', pointerChanged);
        else pointerMedia?.removeListener?.(pointerChanged);
      }
      if (typeof offError === 'function') offError();
      C.host.removeEventListener('click', onClick);
      C.doc.removeEventListener('keydown', onKey);
    },
  };
}

/**
 * @param {number} value
 * @returns {string} minus sign as data (identity: numerals, never prose)
 */
function neg(value) {
  return `\u2212${Math.abs(Number(value) || 0)}`;
}

/**
 * @param {number} value
 * @returns {string}
 */
function signed(value) {
  const n = Number(value) || 0;
  if (n === 0) return '0';
  return `${n > 0 ? '+' : '\u2212'}${Math.abs(n)}`;
}

/** Frozen HUD geometry re-exported for tests (K1/K3 use the Zone A overlays). */
export const HUD_GEOMETRY = Object.freeze({
  TIERS,
  CARD: cardAt(TIERS.hand),
  CROSS: trickCross(),
  LADDER: ladder(),
  HANDS: HANDS_TOTAL,
});

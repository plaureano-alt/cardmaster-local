// Bridge table (B2 T1): the PLAY side. Composes the shared primitives the way
// sueca-table.mjs does (layout.mjs seat ring, card-art faces, tokens). The wire
// shape is server/protocol/messages.go BridgeInfo + live/bridge_live.go.
// Seats run clockwise from North: 0=N 1=E 2=S 3=W; partner is seat+2.
import { endgameExtrasMarkup, bridgeExtraSheetMarkup, bridgeExtraGameOverMarkup, attachBridgeExtras,
  bridgeExtrasData, bridgeExtrasActive, bridgeExtrasSnapshot, bridgeExtrasInitial,
  bridgeExtrasAction, bridgeExtrasAfterState, createTableClock, tableClock,
  initBridgeTableExtras } from './local-features.mjs';
import { slotForSeat } from './layout.mjs';
import { cardSound } from './card-sound.mjs';
import { resolvePlayerIdentities, showIdentityDetail } from './player-identity.mjs';
import { cardFace, cardLabel, compactSeatIcon, connDimmed, normalizeLegal, seatGlyphs, suitGlyph } from './table.mjs';
import { flashSeatRescue } from './seat-rescue.mjs';
import { bridgeFlightSpec } from './card-flight.mjs';
import { collectionTableMotion } from './collection-table-motion.mjs';
import { disableTransportControls, transportActionBlocked } from './transport-controls.mjs';
import { createReturnStatus } from './return-status.mjs';
import { createTurnMessages } from './sueca-turn-message.mjs';
import { DUMMY_PREFIX, CALL_PREFIX, bridgeActor, bridgeBottomStatusMarkup, controllerOf } from './bridge-turn-message.mjs';
import { GAME_HELP_RULES, gameHelpRulesMarkup } from './game-help.mjs';
import { dockCompact, bidOpenerPlacement, bidPanelPlacement } from './bridge-dock.mjs';
import { measurePlayViewport } from './play-viewport.mjs';
import { claimButtonMarkup, claimLegal, claimMarkup, claimNoticeMarkup, noticeKeyFor, pendingClaim } from './bridge-claim.mjs';
import { ANCHORS, MINI_STEP, anchorStyle, bridgeFan, bridgeStageLayout, cardsLeft, crossStyle } from './bridge-geometry.mjs';

const DIRS = Object.freeze(['n', 'e', 's', 'w']);
const SUIT_ORDER = Object.freeze(['S', 'H', 'D', 'C']); // Dummy rows.
const HAND_SUIT_ORDER = Object.freeze(['D', 'C', 'H', 'S']);
const RANK_ORDER = Object.freeze(['A', 'K', 'Q', 'J', 'T', '9', '8', '7', '6', '5', '4', '3', '2']);
const VUL_KEYS = Object.freeze({ none: 'bridge.vul_none', ns: 'bridge.vul_ns', ew: 'bridge.vul_ew', all: 'bridge.vul_all' });

/**
 * @param {unknown} value
 * @param {number} fallback
 * @returns {number}
 */
function num(value, fallback = 0) {
  return Number.isFinite(Number(value)) ? Number(value) : fallback;
}

/**
 * @param {unknown} value
 * @returns {string}
 */
function esc(value) {
  return String(value ?? '')
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;');
}

/**
 * Pair of a seat: 'ns' for North/South (0,2), 'ew' for East/West (1,3).
 * @param {number} seat
 * @returns {'ns'|'ew'}
 */
export function pairOf(seat) {
  return num(seat, 0) % 2 === 0 ? 'ns' : 'ew';
}

/**
 * Wire token (`TD`) -> card-art token (`10D`).
 * @param {string} token
 * @returns {string}
 */
function artToken(token) {
  const raw = String(token || '').toUpperCase();
  return raw.startsWith('T') ? `10${raw.slice(1)}` : raw;
}

/**
 * Hand sorted suit-by-suit (D C H S), high card first.
 * @param {string[]} hand
 * @returns {string[]}
 */
export function sortHand(hand) {
  const key = (t) => {
    const raw = String(t).toUpperCase();
    return HAND_SUIT_ORDER.indexOf(raw.slice(-1)) * 20 + RANK_ORDER.indexOf(raw.slice(0, -1));
  };
  return [...hand].sort((a, b) => key(a) - key(b));
}

/**
 * @param {unknown} rawRows
 * @returns {Array<Record<string, unknown>>}
 */
function parseRows(rawRows) {
  const list = Array.isArray(rawRows) ? rawRows : [];
  const rows = [];
  for (const raw of list) {
    if (!raw) continue;
    if (typeof raw === 'string') {
      try { rows.push(JSON.parse(raw)); } catch { /* ignore broken rows */ }
    } else if (typeof raw === 'object') rows.push(raw);
  }
  return rows;
}

/** Row fields that make one board result "this exact result" (all set once by the server). */
const ROW_IDENTITY = ['hand', 'board', 'contract', 'declarer', 'tricks', 'ns', 'total_ns', 'passed_out'];

/**
 * Identity of one scoresheet row (a board result) for the seen-set. The server
 * replays history rows byte-for-byte, so a replay has the same key; the same
 * board number with a different result (a rematch the client missed the start
 * of while disconnected) is a different result and so a new key.
 * @param {Record<string, unknown>} row
 * @returns {string}
 */
function rowKey(row) {
  return ROW_IDENTITY.map((field) => String(row?.[field] ?? '')).join(':');
}

/**
 * @param {Record<string, unknown>|null|undefined} map
 * @param {number} seat
 * @returns {number}
 */
function bySeat(map, seat) {
  const m = map && typeof map === 'object' ? map : {};
  return num(m[seat], num(m[String(seat)], 0));
}

/**
 * Seat that acts next in the play phase (null when unknown): the trick leader
 * plus the cards already down, else the last trick's winner, else the seat
 * left of the declarer (opening lead).
 * @param {Record<string, any>} st
 * @param {Record<string, any>} bridge
 * @param {number} you
 * @returns {number|null}
 */
function nextToAct(st, bridge, you) {
  if (String(st.phase || '') !== 'playing') return null;
  const trick = st.trick && typeof st.trick === 'object' ? st.trick : null;
  if (trick && Array.isArray(trick.plays) && trick.plays.length > 0 && trick.lead !== undefined) {
    return (num(trick.lead) + trick.plays.length) % 4;
  }
  if (trick && trick.lead !== undefined && Array.isArray(trick.plays)) return num(trick.lead) % 4;
  const done = Array.isArray(bridge.tricks) ? bridge.tricks : [];
  if (done.length) {
    const last = done[done.length - 1];
    return last && last.winner !== undefined ? num(last.winner) % 4 : null;
  }
  const contract = bridge.contract && typeof bridge.contract === 'object' ? bridge.contract : null;
  return contract ? (num(contract.declarer) + 1) % 4 : null;
}

/**
 * The deal counter of a snapshot, or null when it carries none.
 * @param {unknown} st
 * @returns {number|null}
 */
function handIndexOf(st) {
  const v = st && typeof st === 'object' ? /** @type {Record<string, unknown>} */ (st).hand_index : null;
  return Number.isInteger(v) ? /** @type {number} */ (v) : null;
}

/**
 * @param {import('./core.mjs').ProtocolClient} client
 * @returns {Record<string, unknown>}
 */
function buildModel(client) {
  const st = client.lastState && typeof client.lastState === 'object' ? client.lastState : {};
  const isSeat = (seat) => Number.isInteger(seat) && seat >= 0 && seat < 4;
  const viewer = isSeat(st.you) ? st.you : (isSeat(client.seat) ? client.seat : null);
  const you = viewer ?? 0;
  const legal = normalizeLegal(st.legal);
  const plays = {};
  if (st.trick && Array.isArray(st.trick.plays)) {
    for (const p of st.trick.plays) {
      if (p && p.card !== undefined) plays[num(p.seat, -1)] = String(p.card);
    }
  }
  const bridge = bridgeExtrasData(st.bridge && typeof st.bridge === 'object' ? st.bridge : {}, client);
  const done = Array.isArray(bridge.tricks) ? bridge.tricks.length : 0;
  const phase = String(st.phase || '');
  const canCall = phase === 'auction' && (legal.pass || legal.bid.length > 0);
  const names = st.names || client.room?.names || {};
  return {
    you,
    viewer,
    replay: Boolean(tableClock(client)),
    actor: bridgeActor(st, viewer),
    phase,
    hand: Array.isArray(st.hand) ? st.hand.map(String) : [],
    legal: new Set(legal.play.map(String)),
    claimLegal: claimLegal(st),
    legalBid: new Set(canCall ? legal.bid.map((c) => String(c).toUpperCase()) : []),
    canPass: canCall && legal.pass,
    canCall,
    candidates: candidatesOf(st, bridge),
    stateCalls: Array.isArray(bridge.calls) ? bridge.calls.filter((c) => c && typeof c === 'object') : [],
    nextSeat: nextToAct(st, bridge, you),
    plays,
    tricksWon: st.tricks_won && typeof st.tricks_won === 'object' ? st.tricks_won : {},
    trickNumber: st.trick_number !== undefined ? num(st.trick_number, 1) : Math.min(13, done + 1),
    bridge,
    names,
    seats: Array.isArray(client.room?.seats) ? client.room.seats : [],
  };
}

/**
 * @param {Array<unknown>} seats
 * @param {Record<string, unknown>} names
 * @param {number} seat
 * @param {number|null} viewer validated viewing seat
 * @param {(key: string) => string} T
 * @returns {string}
 */
function seatName(seats, names, seat, viewer, T, replay = false) {
  if (!Number.isInteger(seat) || seat < 0 || seat > 3) return T('bridge.msg_player');
  const identity = resolvePlayerIdentities({ seats, names, viewer, replay, T })[seat];
  return viewer === null && !identity.known ? T('bridge.msg_player') : identity.full;
}

/**
 * One call of the auction, e.g. `3NT` -> `3NT`-ish markup with suit glyphs.
 * @param {string} call
 * @param {Function} T
 * @returns {string}
 */
function callText(call, T) {
  const raw = String(call || '').toUpperCase();
  if (raw === 'P') return T('bridge.call_pass');
  if (raw === 'X' || raw === 'XX') return raw;
  const level = raw.slice(0, 1);
  const suit = raw.slice(1);
  if (suit === 'NT') return `${level}${T('bridge.nt')}`;
  return `${level}${suitGlyph(suit) || suit}`;
}

/**
 * Public, seat-local auction speech. A Bridge pass is not a withdrawal: a later
 * bid replaces the label. Only the latest call animates from Pass to Passed.
 * @param {Record<string, any>} model
 * @param {number} seat
 * @param {Function} T
 * @returns {string}
 */
function auctionSpeechMarkup(model, seat, T) {
  if (model.phase !== 'auction') return '';
  const calls = model.calls || [];
  const row = calls.findLast((c) => Number(c.seat) === seat);
  if (!row) return '';
  const latest = row === calls.at(-1);
  const passed = String(row.call).toUpperCase() === 'P';
  const word = passed ? T('bridge.call_pass') : callText(row.call, T);
  const slot = slotForSeat(seat, model.you, 4);
  // A sibling of the chip: its overflow remains clipped for long player names.
  return `<div class="bridge-auction-speech slot-${slot}" data-speaker="${seat}" role="status" style="${anchorStyle(ANCHORS.chip[slot])}">`
    + `<span class="bridge-auction-word">`
    + (!passed || latest ? `<span class="cm-speech-bubble ${latest ? 'cm-speech-bubble--latest' : 'cm-speech-bubble--dim'}${passed ? ' cm-speech-bubble--pass' : ''}">${esc(word)}</span>` : '')
    + (passed ? `<span class="cm-speech-passed">${esc(T('auc.passed'))}</span>` : '')
    + `</span></div>`;
}

/**
 * Contract as `4♥X`.
 * @param {Record<string, unknown>} c
 * @param {Function} T
 * @returns {string}
 */
function contractText(c, T) {
  const suit = String(c.suit || '').toUpperCase();
  const glyph = suit === 'NT' ? T('bridge.nt') : (suitGlyph(suit) || suit);
  return `${num(c.level)}${glyph}${c.doubled ? ` ${c.doubled}` : ''}`;
}

function cardChip(token, { won = false } = {}) {
  return `<span class="bridge-play-card" data-card="${esc(token)}">${cardFace(artToken(token), { cls: 'bridge-face', won })}</span>`;
}

/**
 * One mirrored row at every width. Both hands are measured again from
 * the safe field once mounted.
 * @param {string[]} hand
 * @param {number} width
 * @returns {{rows: string[][], cardW: number, cardH: number, step: number, bandH: number}}
 */
export function handRows(hand, width, compact = width < 560) {
  const fan = bridgeFan(width - (width < 560 ? 10 : 18), compact);
  return { rows: [hand], ...fan, bandH: fan.cardH };
}

/**
 * @param {Record<string, unknown>} model
 * @param {{doc: Document, T: Function}} C
 * @returns {string}
 */
function markup(model, C) {
  const T = C.T;
  const b = model.bridge || {};
  const contract = b.contract && typeof b.contract === 'object' ? b.contract : null;
  const score = b.score && typeof b.score === 'object' ? b.score : {};
  const dummy = b.dummy && typeof b.dummy === 'object' ? b.dummy : null;
  const width = C.doc?.defaultView?.innerWidth || 390;
  const height = C.doc?.defaultView?.innerHeight || 900;

  const playing = model.phase === 'playing';
  const tricksDone = Array.isArray(b.tricks) ? b.tricks.length : 0;
  const ring = [0, 1, 2, 3].map((seat) => {
    const slot = slotForSeat(seat, model.you, 4);
    const name = seatName(model.seats, model.names, seat, model.viewer, T, model.replay);
    const tricks = bySeat(model.tricksWon, seat);
    const direction = T(`bridge.seat_${DIRS[seat]}`);
    const roleName = contract && seat === num(contract.declarer, -1) ? T('bridge.declarer')
      : contract && seat === num(contract.dummy, -1) ? T('bridge.dummy') : '';
    const role = roleName ? ` <i class="bridge-role">${esc(roleName)}</i>` : '';
    // A button's accessible name replaces its children, so retain the
    // compass, role and trick count alongside the full public identity.
    const spoken = [name, direction, roleName, `${tricks} ${T('tbl.tricks')}`].filter(Boolean).join(' · ');
    // Share the wire-derived nextSeat with dummy play (trick/last winner/opening lead).
    const turn = model.nextSeat === seat ? ' turn' : '';
    const row = model.seats.find((s) => Number(s.i) === seat);
    return `<div class="bridge-seat slot-${slot}${turn}${connDimmed(row?.conn) ? ' dim' : ''}" data-seat="${seat}" data-pair="${pairOf(seat)}" data-act="seat-info" role="button" tabindex="0" data-identity-name="${esc(name)}" aria-label="${esc(spoken)}" style="${anchorStyle(ANCHORS.chip[slot])}">`
      + `<span class="bridge-seat-name" title="${esc(name)}">${esc(name)}</span>`
      + `<span class="bridge-seat-meta">${role}</span>`
      + `<span class="bridge-seat-line">${compactSeatIcon(row)}`
      + `<span class="bridge-seat-tricks" data-tricks="${tricks}"><b>${tricks}</b> ${esc(T('tbl.tricks'))}</span></span>`
      + seatGlyphs(row, model.nextSeat === seat)
      + `</div>` + auctionSpeechMarkup(model, seat, T);
  }).join('');
  // Outward face-down stacks with the REAL count (13 - tricks played - card on the table).
  // The dummy's stack is replaced by its exposed hand once the dummy block is on screen.
  const stacks = [0, 1, 2, 3].filter((seat) => seat !== model.you).map((seat) => {
    const slot = slotForSeat(seat, model.you, 4);
    const isDummy = contract && seat === num(contract.dummy, -1);
    if (isDummy && dummy) return '';
    const count = playing || tricksDone ? cardsLeft(tricksDone, model.plays[seat] !== undefined) : 13;
    const minis = Array.from({ length: count }, () => '<i class="bridge-pile-card"></i>').join('');
    return `<div class="bridge-stack slot-${slot}${isDummy && playing ? ' bridge-dummy-stack' : ''}" data-seat="${seat}" data-count="${count}"`
      + `${isDummy && playing ? ' data-facedown="1"' : ''} style="${anchorStyle(ANCHORS.stack[slot])};--ps:${MINI_STEP}px">`
      + `<span class="bridge-pile">${minis}</span><span class="bridge-stack-count">${count}</span></div>`;
  }).join('');

  const slots = [0, 1, 2, 3].map((seat) => {
    const slot = slotForSeat(seat, model.you, 4);
    const card = model.plays[seat];
    return `<div class="bridge-trick-slot slot-${slot}" data-seat="${seat}">${card ? cardChip(card) : ''}</div>`;
  }).join('');
  const trickClass = model.pulseSeat === null || model.pulseSeat === undefined
    ? 'bridge-trick' : `bridge-trick collect-${slotForSeat(model.pulseSeat, model.you, 4)}`;

  const vul = VUL_KEYS[String(b.vul || 'none')] || VUL_KEYS.none;
  const strip = `<div class="bridge-strip">`
    + `<div class="bridge-contract" data-contract="${esc(contract?.text || '')}"><b>${esc(T('bridge.contract'))}</b> `
    + `<span class="bridge-contract-text">${contract ? esc(contractText(contract, T)) : esc(T('bridge.no_contract'))}</span></div>`
    + `<div class="bridge-declarer"><b>${esc(T('bridge.declarer'))}</b> `
    + `<span${contract ? ` title="${esc(seatName(model.seats, model.names, num(contract.declarer, -1), model.viewer, T, model.replay))}"` : ''}>${contract ? esc(seatName(model.seats, model.names, num(contract.declarer, -1), model.viewer, T, model.replay)) : '—'}</span></div>`
    + `<div class="bridge-vul" data-vul="${esc(b.vul || 'none')}">${esc(T(vul))}</div>`
    + `<div class="bridge-board"><b>${esc(T('bridge.board'))}</b> ${b.board ? num(b.board) : '—'}</div>`
    + `<div class="bridge-boards">${esc(T('bridge.boards_played', { a: num(score.boards), b: num(score.boards_total, 4) }))}</div>`
    + `<div class="bridge-trickno" data-trick="${playing ? model.trickNumber : 0}">${playing ? esc(T('bridge.trick_counter', { n: model.trickNumber })) : '—'}</div>`
    + `</div>`;

  const calls = historyMarkup(model, C);
  const dummyRow = dummyMarkup(model, C);
  const bidUi = bidMarkup(model, C, width, height);

  const fan = handRows(sortHand(model.hand || []), width, width < 560 || height <= 500);
  const rows = `<div class="bridge-hand-row">${fan.rows[0].map(token => {
    const legal = model.legal.has(token);
    return `<button class="bridge-cardbtn${legal ? ' legal' : ' illegal'}" type="button" data-act="play" data-card="${esc(token)}"${legal ? '' : ' disabled'}>`
      + `${cardFace(artToken(token), { legal, cls: 'bridge-face' })}</button>`;
  }).join('')}</div>`;

  const sheet = model.sheetOpen && model.scoresheetRows.length
    ? (bridgeExtrasActive(model) ? bridgeExtraSheetMarkup(model, C) : sheetMarkup(model, C)) : '';
  const gameOver = model.gameOver ? (bridgeExtrasActive(model) ? bridgeExtraGameOverMarkup(model, C) : gameOverMarkup(model, C)) : '';
  const rematch = model.rematchPrompt && !bridgeExtrasActive(model) ? rematchMarkup(model, C) : '';
  const interstitial = model.interstitialKey ? `<div class="bridge-interstitial">${esc(T(model.interstitialKey))}</div>` : '';

  // Reserve the full hand band even when only one row (or no cards) remains.
  const handH = fan.bandH;
  return `<div class="bridge-table" style="--handh:${handH}px" data-phase="${esc(model.phase)}">${C.returnMarkup || ''}`
    + `<div class="bridge-summary">${strip}${calls}</div>${dummyRow}`
    + `<div class="bridge-scroll"><div class="bridge-felt"><div class="bridge-ring">${ring}${stacks}`
    + `<div class="${trickClass}" style="${crossStyle()}">${slots}</div></div>${interstitial}${rematch}</div>`
    + `</div>`
    + `<div class="bridge-hand" style="--cardw:${fan.cardW}px; --cardh:${fan.cardH}px; --step:${fan.step}px; --hand-count:${model.hand.length}">${rows}</div>`
    + `${chromeMarkup(C, model)}${gameOver}${sheet}${claimNoticeMarkup(model, T)}${claimMarkup(model, { T, nameOf: (seat) => seatName(model.seats, model.names, seat, model.viewer, T, model.replay) })}${bidUi}${model.reviewOpen ? reviewMarkup(model, C) : ''}${model.lastOpen ? lastTrickMarkup(model, C) : ''}${model.helpOpen ? helpMarkup(C) : ''}</div>`;
}

/**
 * Authoritative Score readout (#311): the last scoresheet row's cumulative signed `total_ns` as the server
 * delivered it, else the snapshot's `bridge.score.ns` once a board has been scored. No arithmetic, no
 * positive-only folding (#217 owns interpretation); null (not 0) while nothing has been scored.
 * @param {Record<string, unknown>} model
 * @returns {number|null}
 */
export function scoreReadout(model) {
  const rows = model.scoresheetRows || [];
  if (rows.length) {
    const total = Number(rows[rows.length - 1]?.total_ns);
    return Number.isFinite(total) ? total : null;
  }
  const score = model.bridge?.score;
  if (score && num(score.boards) > 0 && Number.isFinite(Number(score.ns))) return Number(score.ns);
  return null;
}

/**
 * The last completed trick's public winner seat (from `bridge.tricks`), or null before the first trick.
 * @param {Record<string, unknown>} model
 * @returns {number|null}
 */
export function lastTrickWinner(model) {
  const tricks = Array.isArray(model.bridge?.tricks) ? model.bridge.tricks : [];
  const last = tricks.at(-1);
  return last && Number.isFinite(Number(last.winner)) && num(last.winner, -1) >= 0 ? num(last.winner) : null;
}

/**
 * Matched Last Trick + Score surfaces (#311). Two identical `.bridge-corner` buttons
 * (same outer box, content centred on both axes) flanking the footer message.
 * Neutral/disabled until there is a completed trick / a scored board; never an invented value.
 * The Last Trick control opens the #236 review popover (public wire trick only).
 * @param {Record<string, unknown>} model
 * @param {{T: Function}} C
 * @returns {string}
 */
function cornersMarkup(model, C) {
  const T = C.T;
  const winner = lastTrickWinner(model);
  const who = winner === null ? '' : seatName(model.seats, model.names, winner, model.viewer, T, model.replay);
  const lastLabel = T('bridge.last_trick');
  const lastAria = winner === null ? T('bridge.last_trick_none') : T('bridge.last_trick_aria', { who });
  const total = scoreReadout(model);
  const scoreLabel = T('bridge.score_label');
  const rows = (model.scoresheetRows || []).length;
  const scoreValue = total === null ? '—' : T('bridge.score_value', { n: total });
  const scoreAria = total === null ? T('bridge.score_none') : T('bridge.score_aria', { n: total });
  const canScore = rows > 0;
  return `<button class="bridge-corner bridge-corner-last" type="button" data-act="bridge-last-trick"`
    + ` data-state="${winner === null ? 'empty' : 'ready'}" aria-label="${esc(lastAria)}" title="${esc(lastAria)}"${winner === null ? ' disabled' : ''}>`
    + `<b>${esc(lastLabel)}</b><span class="bridge-corner-value">${winner === null ? '—' : esc(who)}</span></button>`
    + `<button class="bridge-corner bridge-corner-score" type="button" data-act="bridge-score-open"`
    + ` data-state="${total === null ? 'empty' : 'ready'}" aria-label="${esc(scoreAria)}"${canScore ? '' : ' disabled'}`
    + `${canScore ? ' aria-haspopup="dialog"' : ''}>`
    + `<b>${esc(scoreLabel)}</b><span class="bridge-corner-value">${esc(scoreValue)}</span></button>`;
}

/**
 * Bridge's own Leave + How-to-play row (Gitea #270), the bottom frame below the hand (#310). `data-act="leave"` is not
 * handled here: it bubbles to the shell's single delegated leave handler
 * (confirmation, leave frame, teardown), exactly like KING and Sueca.
 * @param {{T: Function}} C
 * @returns {string}
 */
function chromeMarkup(C, model) {
  const view = {
    name: (seat) => seatName(model.seats, model.names, seat, model.viewer, C.T, model.replay),
    call: (token) => callText(token, C.T),
  };
  return `<div class="bridge-chrome" data-anchor="bridge-bottom-frame">`
    + `<button class="btn ghost sm bridge-leave" type="button" data-act="leave">${esc(C.T(C.modeClock.active ? 'replay.stop' : 'shell.leave'))}</button>`
    + cornersMarkup(model, C)
    + bridgeBottomStatusMarkup(model.bottomMessage || null, C, view)
    + claimButtonMarkup(model, C.T)
    + `<button class="btn ghost sm bridge-help-btn" type="button" data-act="help" aria-haspopup="dialog">${esc(C.T('chrome.help'))}</button>`
    + `</div>`;
}

/** Bridge-specific rules copy keys, in reading order (static text: no card data). */
export const BRIDGE_HELP_RULES = GAME_HELP_RULES.bridge;

/**
 * How-to-play overlay: a backdrop sibling (click closes) under the sheet.
 * Built only from locale copy, so it can never leak a hand or the dummy.
 * @param {{T: Function}} C
 * @returns {string}
 */
function helpMarkup(C) {
  const rules = gameHelpRulesMarkup('bridge', C.T);
  return `<div class="bridge-help-ov" data-anchor="bridge-help">`
    + `<div class="bridge-help-backdrop" data-act="close-help"></div>`
    + `<div class="bridge-help-sheet" role="dialog" aria-modal="true" aria-labelledby="bridge-help-title">`
    + `<h3 class="cm-overlay-head" id="bridge-help-title">${esc(C.T('bridge.help.title'))}</h3><ul>${rules}</ul>`
    + `<button class="btn cm-overlay-close" type="button" data-act="close-help">${esc(C.T('help.close'))}</button>`
    + `</div></div>`;
}

/**
 * #414: localized, truthful partnership meaning of one call. Built only from the server's public
 * `explanation` object ({system, convention, meaning_key, tags}); returns '' (honest no-data) when the
 * object is absent, malformed, or names a convention this catalog has no copy for, so an English wire
 * phrase is never shown raw and a meaning is never invented client-side.
 * @param {unknown} expl
 * @param {Function} T
 * @returns {string}
 */
export function explanationText(expl, T) {
  if (!expl || typeof expl !== 'object') return '';
  const e = /** @type {Record<string, unknown>} */ (expl);
  const id = String(e.convention || '');
  if (!/^[a-z0-9-]+$/.test(id)) return '';
  const key = `bridge.conv.${id.replace(/-/g, '_')}`;
  const name = T(key);
  if (!name || name === key) return '';
  const tags = (Array.isArray(e.tags) ? e.tags : []).map((tag) => {
    const raw = String(tag);
    if (/^[0-9+\-\/ ]+(HCP|points)$/.test(raw)) return raw.replace(/ points$/, ' pts');
    const tk = `bridge.tag.${raw.replace(/[^a-z0-9]+/gi, '_').toLowerCase()}`;
    const loc = T(tk);
    return loc && loc !== tk ? loc : '';
  }).filter(Boolean);
  return tags.length ? `${name} · ${tags.join(' · ')}` : name;
}

/**
 * Candidate explanations of the viewer's turn: `bridge.candidates` (the public block) first, else a
 * `legal.explanations` map if a host ever sends one. Plain object keyed by call code; never anything for a human partner.
 * @param {Record<string, unknown>} st
 * @param {Record<string, unknown>} bridge
 * @returns {Record<string, unknown>}
 */
function candidatesOf(st, bridge) {
  const own = (v) => (v && typeof v === 'object' && !Array.isArray(v) ? v : null);
  const legal = own(st.legal);
  return own(bridge.candidates) || own(legal?.explanations) || {};
}

/**
 * Auction history strip: dealer-first calls (pass as '-'), each tappable to
 * open the review dialog, plus the pass-out note row for a redealt board.
 * @param {Record<string, unknown>} model
 * @param {{T: Function}} C
 * @returns {string}
 */
function historyMarkup(model, C) {
  const T = C.T;
  const calls = model.calls || [];
  const notes = (model.notes || []).filter((n) => n.board === num(model.bridge?.board, -1));
  if (!calls.length && !notes.length) return '';
  const note = notes.map(() => `<span class="bridge-passout" data-passout="1">${esc(T('bridge.passout'))}</span>`).join('');
  const cells = calls.map((c, i) => {
    const raw = String(c.call || '').toUpperCase();
    const text = raw === 'P' ? '-' : callText(raw, T);
    return `<button class="bridge-call" type="button" data-act="review" data-call="${i}" data-seat="${num(c.seat)}"`
      + ` data-pair="${pairOf(num(c.seat))}" data-value="${esc(raw)}"`
      + ` aria-label="${esc(`${seatName(model.seats, model.names, num(c.seat, -1), model.viewer, T, model.replay)}: ${text}`)}"${explanationText(c.explanation, T) ? ` title="${esc(explanationText(c.explanation, T))}"` : ''}>`
      + `<i>${esc(seatName(model.seats, model.names, num(c.seat,-1), model.viewer, T, model.replay))}</i> ${esc(text)}</button>`;
  }).join('');
  return `<div class="bridge-calls" aria-label="${esc(T('bridge.auction'))}">${note}${cells}</div>`;
}

/**
 * Review dialog: every call in order with seat names, contract line when
 * closed. Each row carries data-call and, since #414, the call's truthful partnership meaning (or an honest
 * no-meaning line); no inert info button (#237) and no client-invented convention meaning.
 * @param {Record<string, unknown>} model
 * @param {{T: Function}} C
 * @returns {string}
 */
function reviewMarkup(model, C) {
  const T = C.T;
  const contract = model.bridge?.contract && typeof model.bridge.contract === 'object' ? model.bridge.contract : null;
  const picked = Number.isInteger(model.reviewCall) ? model.reviewCall : -1;
  const rows = (model.calls || []).map((c, i) => {
    const raw = String(c.call || '').toUpperCase();
    const name = seatName(model.seats, model.names, num(c.seat, -1), model.viewer, T, model.replay);
    const said = explanationText(c.explanation, T);
    const note = said
      ? `<span class="bridge-review-expl" data-state="known">${esc(said)}</span>`
      : `<span class="bridge-review-expl" data-state="none">${esc(T('bridge.expl.none'))}</span>`;
    return `<li class="bridge-review-row" data-call="${i}" data-seat="${num(c.seat)}" data-value="${esc(raw)}"`
      + `${picked === i ? ' aria-current="true" data-picked="1"' : ''}>`
      + `<span class="bridge-review-seat" title="${esc(name)}">${esc(name)}</span>`
      + `<span class="bridge-review-call">${esc(callText(raw, T))}</span>${note}</li>`;
  }).join('');
  const sysLine = (model.calls || []).some((c) => explanationText(c.explanation, T))
    ? `<p class="bridge-review-system">${esc(T('bridge.expl.system'))}</p>` : '';
  const line = contract
    ? `<p class="bridge-review-contract">${esc(T('bridge.contract'))}: ${esc(contractText(contract, T))} · ${esc(T('bridge.declarer'))}: ${esc(seatName(model.seats, model.names, num(contract.declarer), model.viewer, T, model.replay))}</p>`
    : '';
  return `<section class="bridge-review" role="dialog" aria-label="${esc(T('bridge.review'))}">`
    + `<div class="bridge-review-head cm-overlay-bar"><h3 class="cm-overlay-head">${esc(T('bridge.review'))}</h3>`
    + `<button class="btn ghost cm-overlay-close" type="button" data-act="review-close">${esc(T('help.close'))}</button></div>`
    + `<ol class="bridge-review-list">${rows}</ol>${sysLine}${line}</section>`;
}

/**
 * Last-trick review state (#236), honest about why there is nothing to show: `none` before any completed trick,
 * `unavailable` when the wire trick lacks four plays or a winner, else `ready` with the cards in play order.
 * @param {Record<string, unknown>} model
 * @returns {{state: string, n: number, lead: number, winner: number, plays: Array<{seat: number, card: string}>}}
 */
export function lastTrickReview(model) {
  const tricks = Array.isArray(model.bridge?.tricks) ? model.bridge.tricks : [];
  if (!tricks.length) return { state: 'none', n: 0, lead: -1, winner: -1, plays: [] };
  const last = tricks[tricks.length - 1] || {};
  const plays = (Array.isArray(last.plays) ? last.plays : [])
    .map((p) => ({ seat: num(p?.seat, -1), card: String(p?.card || '') })).filter((p) => p.seat >= 0 && p.card);
  const winner = lastTrickWinner(model);
  const lead = Number.isFinite(Number(last.lead)) ? num(last.lead, -1) : -1;
  const ok = plays.length === 4 && winner !== null && lead >= 0;
  return { state: ok ? 'ready' : 'unavailable', n: tricks.length, lead, winner: winner ?? -1, plays };
}

/**
 * Last-trick popover (#236): four cards in play order with seat names, leader, winner and the contract / trick
 * context. Public data only (the wire's completed trick); closes with Escape or Close, focus returns to the corner.
 * @param {Record<string, unknown>} model
 * @param {{T: Function}} C
 * @returns {string}
 */
function lastTrickMarkup(model, C) {
  const T = C.T;
  const r = lastTrickReview(model);
  const name = (seat) => seatName(model.seats, model.names, seat, model.viewer, T, model.replay);
  const contract = model.bridge?.contract && typeof model.bridge.contract === 'object' ? model.bridge.contract : null;
  const head = `<div class="bridge-review-head cm-overlay-bar"><h3 class="cm-overlay-head" id="bridge-last-title">${esc(T('bridge.last_trick'))}</h3>`
    + `<button class="btn ghost cm-overlay-close" type="button" data-act="last-trick-close">${esc(T('help.close'))}</button></div>`;
  let body;
  if (r.state === 'ready') {
    const cells = r.plays.map((p) => `<li class="bridge-last-play" data-seat="${p.seat}" data-card="${esc(p.card)}"`
      + `${p.seat === r.winner ? ' data-winner="1"' : ''}><span class="bridge-review-seat">${esc(name(p.seat))}</span>${cardChip(p.card, { won: p.seat === r.winner })}</li>`).join('');
    const ctx = `${contract ? `${esc(T('bridge.contract'))}: ${esc(contractText(contract, T))} · ` : ''}${esc(T('bridge.last_trick_number', { n: r.n }))}`;
    body = `<ol class="bridge-last-list">${cells}</ol>`
      + `<p class="bridge-last-leader">${esc(T('bridge.last_trick_leader', { who: name(r.lead) }))}</p>`
      + `<p class="bridge-last-winner">${esc(T('bridge.last_trick_winner', { who: name(r.winner) }))}</p>`
      + `<p class="bridge-last-context">${ctx}</p>`;
  } else {
    body = `<p class="bridge-last-empty" data-state="${r.state}">${esc(T(r.state === 'none' ? 'bridge.last_trick_none' : 'bridge.last_trick_unavailable'))}</p>`;
  }
  return `<section class="bridge-review bridge-last-review" role="dialog" aria-labelledby="bridge-last-title" data-state="${r.state}">${head}${body}</section>`;
}

/**
 * Dummy block: four suit rows (S H D C), rank-ordered, N/E/S/W chip + name.
 * Cards are tappable only while the dummy is the next seat to act.
 * @param {Record<string, unknown>} model
 * @param {{T: Function}} C
 * @returns {string}
 */
function dummyMarkup(model, C) {
  const T = C.T;
  const dummy = model.bridge?.dummy && typeof model.bridge.dummy === 'object' ? model.bridge.dummy : null;
  if (!dummy || !Array.isArray(dummy.hand) || !dummy.hand.length) return '';
  const seat = num(dummy.seat) % 4;
  const hand = dummy.hand.map(String);
  const tap = dummyTappable(model);
  const rows = SUIT_ORDER.map((suit) => {
    const cards = sortHand(hand.filter((t) => t.toUpperCase().endsWith(suit)));
    const body = cards.map((t) => {
      const on = tap && model.legal.has(t);
      const label = esc(`${T('bridge.dummy')} · ${cardLabel(artToken(t))}`);
      const face = cardFace(artToken(t), { legal: on, trump: model.bridge.contract?.suit, cls: 'bridge-face' });
      return on
        ? `<button class="bridge-dummy-card tappable" type="button" data-act="play" data-dummy="1" data-card="${esc(t)}" aria-label="${label}">${face}</button>`
        : `<span class="bridge-dummy-card" data-dummy="1" data-card="${esc(t)}" role="img" aria-label="${label}">${face}</span>`;
    }).join('');
    return `<div class="bridge-dummy-row" data-suit="${suit}"><span class="bridge-dummy-suit">${esc(suitGlyph(suit))}</span>${body}</div>`;
  }).join('');
  const name = seatName(model.seats, model.names, seat, model.viewer, T, model.replay);
  return `<div class="bridge-dummy" role="group" aria-labelledby="bridge-dummy-label" data-seat="${seat}" data-tappable="${tap ? 1 : 0}">`
    + `<div class="bridge-dummy-head" id="bridge-dummy-label" title="${esc(T(`bridge.seat_${DIRS[seat]}`))}">`
    + `<b>${esc(T('bridge.dummy'))}</b> <span title="${esc(name)}">${esc(name)}</span></div>`
    + `<div class="bridge-dummy-fan">${rows}</div></div>`;
}

/**
 * @param {Record<string, unknown>} model
 * @returns {boolean} the dummy's cards may be tapped right now
 */
function dummyTappable(model) {
  const dummy = model.bridge?.dummy;
  if (!dummy || model.you !== model.bridge?.contract?.declarer || model.legal.size === 0) return false;
  return model.nextSeat !== null && model.nextSeat !== undefined && model.nextSeat === num(dummy.seat) % 4;
}

/**
 * Bidding box: Pass, X / XX (enabled only when legal), then 5 suit rows x 7 levels.
 * Desktop: side panel; phone: bottom sheet behind a 'Leiloar' CTA.
 * @param {Record<string, unknown>} model
 * @param {{T: Function}} C
 * @param {number} width
 * @returns {string}
 */
function bidMarkup(model, C, width, height) {
  const T = C.T;
  if (!model.canCall) return '';
  // An explicit choice wins over the initial viewport default.
  const open = model.bidOpen === null || model.bidOpen === undefined ? !dockCompact(width, height) : model.bidOpen;
  if (!open) {
    return `<button class="btn bridge-bid-cta" type="button" data-act="bid-open" aria-expanded="false">${esc(T('bridge.bid'))}</button>`;
  }
  // #414: a legal candidate the bot partner has a mapped meaning for carries it as data-explain; the
  // dock's status line reveals it on hover/focus. Nothing is attached for a human or unknown partner.
  const explain = (code) => {
    const said = explanationText(model.candidates?.[code], T);
    return said ? ` data-explain="${esc(T('bridge.expl.candidate', { a: callText(code, T), b: said }))}"` : '';
  };
  const btn = (act, attrs, label, on, cls = '', code = '') => `<button class="bridge-bidbtn${cls}${on ? ' legal' : ' illegal'}" type="button" data-act="${act}" ${attrs}${on && code ? explain(code) : ''} data-state="${on ? 'active' : 'inactive'}"${on ? '' : ' disabled aria-disabled="true"'}>${label}</button>`;
  const special = btn('pass', '', esc(T('bridge.pass')), model.canPass, ' bridge-pass', 'P')
    + ['X','XX'].map(code => {
      const title = esc(T(code === 'X' ? 'bridge.double' : 'bridge.redouble'));
      return btn('bid', `data-bid="${code}" aria-label="${title}" title="${title}"`, code,
        model.legalBid.has(code), ` bridge-${code.toLowerCase()}`, code);
    }).join('');
  const grid = ['C', 'D', 'H', 'S', 'NT'].map((suit, strain) => `<div class="bridge-bid-row" data-suit="${suit}">`
    + [1, 2, 3, 4, 5, 6, 7].map((lvl) => {
      const code = `${lvl}${suit}`;
      const label = `${lvl}${suit === 'NT' ? esc(T('bridge.nt')) : esc(suitGlyph(suit))}`;
      // Short displays have two five-strain banks: levels 1–4 and 5–7.
      const order = ((lvl-1)%4)*10 + (lvl>4 ? 5 : 0) + strain;
      return btn('bid', `data-bid="${code}" style="--bid-order:${order}"`, label, model.legalBid.has(code), '', code);
    }).join('') + `</div>`).join('');
  const close = `<button class="btn ghost bridge-bid-close" type="button" data-act="bid-close" aria-expanded="true">${esc(T('help.close'))}</button>`;
  // The three latest calls ride inside the dock so they stay visible whatever the felt shows.
  const recent = (model.calls || []).slice(-3).map((c) => {
    const raw = String(c.call || '').toUpperCase();
    const label = `${seatName(model.seats, model.names, num(c.seat, -1), model.viewer, T, model.replay)}: ${raw === 'P' ? '-' : callText(raw, T)}`;
    return `<span class="bridge-dock-call" data-seat="${num(c.seat)}" data-value="${esc(raw)}" title="${esc(label)}" aria-label="${esc(label)}">`
      + `<i>${esc(seatName(model.seats, model.names, num(c.seat,-1), model.viewer, T, model.replay))}</i> ${esc(raw === 'P' ? '-' : callText(raw, T))}</span>`;
  }).join('');
  const history = recent ? `<div class="bridge-dock-calls" aria-label="${esc(T('bridge.auction'))}">${recent}</div>` : '';
  return `<aside class="bridge-bidbox" role="group" aria-label="${esc(T('bridge.bid'))}">`
    + `<div class="bridge-bid-head"><b>${esc(T('bridge.bid'))}</b>${close}</div>${history}`
    + `<div class="bridge-bid-explain" role="status" aria-live="polite" data-empty="1"></div>`
    + `<div class="bridge-bid-special">${special}</div><div class="bridge-bid-grid">${grid}</div></aside>`;
}

/**
 * Totals for the match panel: the state's running score, else the last row.
 * @param {Record<string, unknown>} model
 * @returns {{ns: number, ew: number}}
 */
function totals(model) {
  const score = model.bridge?.score;
  const rows = model.scoresheetRows || [];
  if (rows.length) {
    const ns = num(rows[rows.length - 1].total_ns);
    return { ns, ew: -ns || 0 }; // #217: exact signed net totals, never clamped
  }
  return { ns: num(score?.ns), ew: num(score?.ew) };
}

/**
 * Compact per-board rowsheet: board, contract, declarer, tricks, made, NS points, total.
 * @param {Record<string, unknown>} model
 * @param {{T: Function}} C
 * @returns {string}
 */
function sheetMarkup(model, C) {
  const T = C.T;
  const body = model.scoresheetRows.map((row) => {
    const out = row.passed_out;
    const contract = out ? T('bridge.passed_out') : esc(String(row.contract || '').replace(/([CDHS])/g, (m) => suitGlyph(m)).replace('NT', T('bridge.nt')));
    const decl = out ? '—' : esc(seatName(model.seats, model.names, num(row.declarer, -1), model.viewer, T, model.replay));
    const result = out ? '—' : esc(T(row.made ? 'bridge.made' : 'bridge.down'));
    return `<tr class="bridge-sheet-row" data-board="${num(row.board)}">`
      + `<td>${num(row.board)}</td><td>${contract}</td><td title="${decl}">${decl}</td>`
      + `<td>${out ? '—' : num(row.tricks)}</td><td>${result}</td>`
      + `<td>${num(row.ns)}</td><td>${num(row.total_ns)}</td></tr>`;
  }).join('');
  return `<section class="bridge-sheet" role="dialog" aria-labelledby="bridge-sheet-title">`
    + `<h3 class="bridge-sheet-head cm-overlay-head" id="bridge-sheet-title">${esc(T('bridge.scoresheet_title'))}</h3>`
    + `<div class="bridge-sheet-scroll" tabindex="0"><table><thead><tr><th>${esc(T('bridge.board'))}</th><th>${esc(T('bridge.contract'))}</th>`
    + `<th>${esc(T('bridge.declarer'))}</th><th>${esc(T('tbl.tricks'))}</th><th>${esc(T('bridge.result'))}</th>`
    + `<th>${esc(T('bridge.ns_short'))}</th><th>${esc(T('tbl.total'))}</th></tr></thead>`
    + `<tbody>${body}</tbody></table></div>`
    + `<button class="btn cm-overlay-close" type="button" data-act="sheet-close">${esc(T('help.close'))}</button></section>`;
}

/**
 * @param {Record<string, unknown>} model
 * @param {{T: Function}} C
 * @returns {string}
 */
function gameOverMarkup(model, C) {
  const T = C.T;
  const { ns, ew } = totals(model);
  const winners = Array.isArray(model.gameOver?.winners) ? model.gameOver.winners.map((w) => num(w, -1)) : [];
  let who = '';
  if (winners.length) who = winners.some((w) => pairOf(w) === 'ns') ? T('bridge.pair_ns') : T('bridge.pair_ew');
  else if (ns !== ew) who = ns > ew ? T('bridge.pair_ns') : T('bridge.pair_ew');
  const identities = resolvePlayerIdentities({ seats: model.seats, names: model.names, viewer: model.viewer, replay: model.replay, T });
  const pair = (key, seats, total) => {
    const names = seats.some((seat) => identities[seat].known)
      ? `<small class="bridge-match-names">${seats.map((seat) => esc(seatName(model.seats, model.names, seat, model.viewer, T, model.replay))).join(' · ')}</small>` : '';
    return `<div><span data-pair="${key}"><b>${esc(T(`bridge.pair_${key}`))}</b> ${total}</span>${names}</div>`;
  };
  return `<div class="bridge-game-over"><div>${esc(who ? T('bridge.game_over_winners', { who }) : T('bridge.game_over'))}</div>`
    + `<div class="bridge-match">${pair('ns', [0, 2], ns)}${pair('ew', [1, 3], ew)}</div>`
    + endgameExtrasMarkup(C, model.replay) + `</div>`;
}

/**
 * @param {Record<string, unknown>} model
 * @param {{client: import('./core.mjs').ProtocolClient, T: Function}} C
 * @returns {string}
 */
function rematchMarkup(model, C) {
  const mine = Array.isArray(model.rematchPrompt?.seats) && model.rematchPrompt.seats.includes(C.client.seat);
  if (!mine || model.rematchAnswered) return `<div class="bridge-rematch-note">${esc(C.T('bridge.rematch_waiting'))}</div>`;
  return `<div class="bridge-rematch"><p>${esc(C.T('king.rematch_ask'))}</p><div class="rowline">`
    + `<button class="btn" type="button" data-act="rematch-yes">${esc(C.T('king.accept'))}</button>`
    + `<button class="btn ghost danger" type="button" data-act="rematch-no">${esc(C.T('king.leave'))}</button>`
    + `</div></div>`;
}

/**
 * @param {{doc: Document, host: Element, client: import('./core.mjs').ProtocolClient, T: Function,
 *   afterRender?: () => void}} ctx
 * @returns {{render: () => void, refit: () => void, attach: () => () => void}}
 */
export function mountBridgeTable(ctx) {
  const C = { ...ctx };
  C.modeClock = createTableClock(C);
  const model = {
    ...buildModel(C.client),
    interstitialKey: null,
    scoresheetRows: [],
    ...bridgeExtrasInitial(C.client),
    sheetOpen: false,
    // #200: hands whose result the player has already been shown (opened by an
    // authoritative frame) or dismissed; a replayed sheet never re-opens for them
    sheetSeen: new Set(),
    gameOver: null,
    rematchPrompt: null,
    rematchAnswered: false,
    pulseSeat: null,
    calls: [],
    notes: [],
    bidOpen: null,
    reviewOpen: false,
    reviewCall: null,
    lastOpen: false,
    helpOpen: false,
  };
  model.calls = [...model.stateCalls];
  // #198: the deal (state.hand_index / hand_started.index) the call list belongs
  // to. A snapshot of another deal never seeds the review of this one.
  let dealIndex = handIndexOf(C.client.lastState);
  initBridgeTableExtras(model, C, rowKey);
  let disposed = false;
  let stageLayout;
  let settledDock;
  let speechPlacement;
  let refitFrame = null;
  let refitGeneration = 0;

  const later = (fn, ms) => C.modeClock.later(() => { if (!disposed) fn(); }, ms);
  const clearLater = (id) => C.modeClock.cancel(id);

  // #313: bottom-frame messages. The temporal machine is the shared `createTurnMessages`
  // (one owner, also Sueca #324); Bridge only supplies the actor/controller truth below.
  const reduced = () => Boolean(C.doc?.body?.classList?.contains('motion-on'));
  const messages = createTurnMessages({
    later, clearLater, reduced,
    changed: () => { syncMessage(); render(); },
  });
  const rowOf = (seat) => (Array.isArray(model.seats) ? model.seats.find((r) => num(r?.i, -1) === seat) : null);
  /** Only the viewer or a connected human is ever prompted; bots and unknown actors never. */
  function promptSeat() {
    const actor = model.actor;
    if (!actor) return null;
    if (actor.seat === model.viewer) return actor.seat;
    const row = rowOf(actor.seat);
    return row && row.conn === 'human' ? actor.seat : null;
  }
  function syncMessage() {
    const cur = messages.current;
    const actor = model.actor;
    model.bottomMessage = cur ? {
      ...cur,
      you: model.viewer !== null && cur.seat === model.viewer,
      dummy: cur.kind === 'turn' && Boolean(actor && actor.seat === cur.seat && actor.dummy),
    } : null;
  }
  /** Completed move of a seat the viewer is not controlling: announce only a known bot controller. */
  function announce(seat, token) {
    if (!(seat >= 0 && seat < 4) || seat === model.viewer) return;
    const row = rowOf(seat);
    if (!row || row.conn !== 'bot') return;
    messages.played(seat, token, dealIndex);
    syncMessage();
  }
  const motion = collectionTableMotion({ ...C, game: 'bridge', render, later, clearLater,
    flight: bridgeFlightSpec, animationClock: tableClock(C.client) });
  motion.sync(model.plays, C.client.lastState?.hand_index);
  const syncState = () => {
    const next = buildModel(C.client);
    const stateDeal = handIndexOf(C.client.lastState);
    if (stateDeal !== null && dealIndex !== null && stateDeal < dealIndex) {
      // stale snapshot of the previous deal (hand_started already announced the
      // next one): its calls must not reach the review
      next.calls = model.calls;
    } else if (stateDeal !== null && dealIndex !== null && stateDeal > dealIndex) {
      // a newer deal than we knew (resume across a board change): snapshot is the truth
      dealIndex = stateDeal;
      next.calls = [...next.stateCalls];
    } else {
      if (dealIndex === null) dealIndex = stateDeal;
      // the state's call list wins unless it lags a frame we already applied
      next.calls = next.stateCalls.length >= model.calls.length ? [...next.stateCalls] : model.calls;
    }
    if (!next.canCall) next.bidOpen = null; else next.bidOpen = model.bidOpen;
    next.reviewOpen = model.reviewOpen;
    next.reviewCall = model.reviewCall;
    next.lastOpen = model.lastOpen;
    next.helpOpen = model.helpOpen;
    // Claim UI is local state: the picker survives snapshots while a claim is still possible.
    next.claimOpen = model.claimOpen && next.claimLegal.can && !pendingClaim(next.bridge);
    next.claimPick = model.claimPick;
    next.claimConfirmZero = next.claimOpen && model.claimConfirmZero;
    next.claimNotice = model.claimNotice;
    if (!next.claimOpen) next.claimPick = undefined;
    Object.assign(model, next);
    messages.turn(promptSeat());
    syncMessage();
    motion.sync(model.plays, C.client.lastState?.hand_index);
  };

  const returning = C.returning || createReturnStatus(C.client, render);

  messages.turn(promptSeat()); // a mount/reconnect prompt is derived, never replayed as a "played" line
  syncMessage();

  function render() {
    C.host.classList.add('table-surface', 'bridge-table-surface');
    if (C.client.open === false) C.host.setAttribute('data-transport-down', '');
    C.returnMarkup = returning.markup(C.T);
    motion.patch(markup(motion.project(model), C));
    disableTransportControls(C.host);
    fitStage();
    placeDock();
    syncTipPosition();
    placeSpeech();
    motion.afterRender();
    C.afterRender?.();
  }

  /** Fixed controls use the visible intersection of the reserved seat-free lane. */
  function placeDock() {
    const box = C.host.querySelector?.('.bridge-bidbox, .bridge-bid-cta');
    const ring = C.host.querySelector?.('.bridge-ring');
    if (!stageLayout || !box || !ring?.getBoundingClientRect) {
      settledDock = undefined;
      return;
    }
    const viewport = measurePlayViewport(C.doc, C.host);
    const r = ring.getBoundingClientRect();
    const lane = stageLayout.action;
    const x = Math.max(viewport.left, r.left + lane.x);
    const y = Math.max(viewport.top, r.top + lane.y);
    const space = {x, y, w: Math.min(viewport.right, r.left+lane.x+lane.w)-x,
      h: Math.min(viewport.bottom, r.top+lane.y+lane.h)-y};
    if (space.w <= 0 || space.h <= 0) {
      settledDock = undefined;
      return;
    }
    const style = box.style;
    const short = stageLayout.short;
    const opener = box.classList.contains('bridge-bid-cta');
    const hasIllegal = !opener && Boolean(box.querySelector('.bridge-bidbtn.illegal'));
    const inputs = [box, x, y, space.w, space.h, short, opener, hasIllegal,
      viewport.layoutWidth, viewport.layoutHeight, C.host.classList.contains('compact-table')];
    // A markup patch strips these placement attributes, even when it reuses the node.
    const attributes = () => [style.cssText, box.getAttribute('class'),
      box.hasAttribute('data-wide'), box.hasAttribute('data-tight')];
    const geometry = (rect) => [rect.left, rect.top, rect.width, rect.height, box.scrollWidth, box.scrollHeight];
    if (settledDock && inputs.every((value, i) => value === settledDock.inputs[i])
      && attributes().every((value, i) => value === settledDock.attributes[i])
      && geometry(box.getBoundingClientRect()).every((value, i) => value === settledDock.geometry[i])) return;

    style.maxHeight = '';
    style.maxWidth = `${space.w}px`;
    box.toggleAttribute('data-wide', short);
    box.toggleAttribute('data-tight', space.h < 350);
    box.classList.remove('fit-active');
    const measure = () => (opener ? bidOpenerPlacement : bidPanelPlacement)(space, box.getBoundingClientRect());
    let place = measure();
    if (place.maxHeight !== null && hasIllegal) {
      box.classList.add('fit-active');
      place = measure();
    }
    if (place.maxHeight !== null) style.maxHeight = `${place.maxHeight}px`;
    style.left = `${place.left}px`;
    style.top = `${place.top}px`;
    box.classList.toggle('scrolls', place.maxHeight !== null);
    // a transformed ancestor would become the containing block: fold any residual offset back in
    const at = box.getBoundingClientRect();
    const dx = place.left - at.left;
    const dy = place.top - at.top;
    const correctX = Math.abs(dx) > 0.25;
    const correctY = Math.abs(dy) > 0.25;
    if (correctX) style.left = `${place.left + dx}px`;
    if (correctY) style.top = `${place.top + dy}px`;
    settledDock = { inputs, attributes: attributes(), geometry: geometry(correctX || correctY ? box.getBoundingClientRect() : at) };
  }

  /** Keep each word near its chip and clear of the reserved dock. The pass
   * animation and the permanent Passed label share one measured footprint. */
  function placeSpeech() {
    const felt = C.host.querySelector('.bridge-felt');
    const words = [...C.host.querySelectorAll('.bridge-auction-word')];
    if (!words.length || !felt?.getBoundingClientRect || !C.doc?.defaultView?.getComputedStyle) return;
    const feltRect = felt.getBoundingClientRect();
    const scrollRect = C.host.querySelector('.bridge-scroll').getBoundingClientRect();
    const visible = measurePlayViewport(C.doc, C.host);
    const bounds = { left: Math.max(visible.left, feltRect.left, scrollRect.left), top: Math.max(visible.top, feltRect.top, scrollRect.top),
      right: Math.min(visible.right, feltRect.right, scrollRect.right), bottom: Math.min(visible.bottom, feltRect.bottom, scrollRect.bottom) };
    const obstacles = [...C.host.querySelectorAll('.bridge-seat, .bridge-stack, .bridge-corner, .bridge-cardbtn, .bridge-play-card, .bridge-dummy, .bridge-calls, .bridge-strip, .bridge-chrome, .bridge-bottom-status, .bridge-bidbox, .bridge-bid-cta')]
      .map((el) => el.getBoundingClientRect()).filter((r) => r.width && r.height);
    const gap = 6;
    const overlaps = (left, top, right, bottom, b) => left < b.right + 2 && right > b.left - 2
      && top < b.bottom + 2 && bottom > b.top - 2;
    // Reset before measuring: opening/closing the dock must not accumulate offsets.
    for (const word of words) {
      word.style.translate = '';
      word.classList.remove('bridge-auction-word--shifted');
    }
    const boxes = words.map((word) => {
      const r = word.getBoundingClientRect();
      const width = Math.max(word.offsetWidth, ...[...word.children].map((el) => el.offsetWidth));
      const height = Math.max(word.offsetHeight, ...[...word.children].map((el) => el.offsetHeight));
      return { left: r.left, top: r.top, right: r.left + width, bottom: r.top + height, width, height };
    });
    const chips = words.map((word) => word.parentElement.getBoundingClientRect());
    const edges = (r) => [r.left, r.top, r.right, r.bottom];
    const key = JSON.stringify([edges(bounds), words.map((word, i) => [word.textContent,
      ...edges(boxes[i]), boxes[i].width, boxes[i].height, ...edges(chips[i])]), obstacles.map(edges)]);
    const apply = (shifts) => words.forEach((word, i) => {
      word.style.translate = shifts[i].translate;
      word.classList.toggle('bridge-auction-word--shifted', shifts[i].shifted);
    });
    if (speechPlacement?.key === key) {
      apply(speechPlacement.shifts);
      return;
    }

    const placed = [];
    let attempts = 0;
    const fit = (i) => {
      if (i === words.length) return true;
      if (++attempts > 5000) return false;
      const base = boxes[i];
      const chip = chips[i];
      const others = [...obstacles, ...placed];
      const xs = new Set([base.left, chip.left, chip.right - base.width, (chip.left + chip.right - base.width) / 2,
        chip.left - base.width - gap, chip.right + gap, bounds.left + gap, bounds.right - base.width - gap,
        ...others.flatMap((r) => [r.left - base.width - gap, r.right + gap])]);
      const ys = new Set([base.top, chip.top - base.height - gap, chip.bottom + gap, bounds.top + gap, bounds.bottom - base.height - gap,
        ...others.flatMap((r) => [r.top - base.height - gap, r.bottom + gap])]);
      // Check the actual edges as before, including fractional viewport coordinates.
      const validXs = [...xs].filter((left) => left >= bounds.left + 2 && left + base.width <= bounds.right - 2);
      const validYs = [...ys].filter((top) => top >= bounds.top + 2 && top + base.height <= bounds.bottom - 2);
      const candidates = [];
      for (const left of validXs) {
        const right = left + base.width;
        for (const top of validYs) {
          const bottom = top + base.height;
          if (others.some((other) => overlaps(left, top, right, bottom, other))) continue;
          candidates.push({ left, top, right, bottom, distance: Math.hypot(left - base.left, top - base.top) });
        }
      }
      candidates.sort((a, b) => a.distance - b.distance);
      for (const candidate of candidates) {
        placed.push(candidate);
        if (fit(i + 1)) return true;
        placed.pop();
      }
      return false;
    };
    if (!fit(0)) return; // Retain the seat-relative CSS anchors.
    const shifts = placed.map((at, i) => {
      const dx = at.left - boxes[i].left;
      const dy = at.top - boxes[i].top;
      return { translate: `${dx}px ${dy}px`, shifted: Math.abs(dx) > 1 || Math.abs(dy) > 1 };
    });
    speechPlacement = { key, shifts };
    apply(shifts);
  }

  /** Focus the first enabled dock control (open) or the opener (closed). */
  function focusDock(open) {
    const target = open ? C.host.querySelector('.bridge-bidbox .bridge-bidbtn.legal:not(:disabled), .bridge-bidbox [data-act="bid-close"]')
      : C.host.querySelector('[data-act="bid-open"]');
    if (target && typeof target.focus === 'function') target.focus({ preventScroll: true });
  }

  /** Header, exposed hand, viewer hand and footer are real grid tracks.
   * Only the remaining inner felt is available for the ring and bidding. */
  function fitStage() {
    const ring = C.host.querySelector?.('.bridge-ring');
    if (!ring?.clientWidth || !C.doc.defaultView?.getComputedStyle) return;
    const fan = bridgeFan(ring.clientWidth, C.host.classList.contains('compact-table') || ring.clientWidth < 560);
    C.host.style.setProperty('--mirror-w', `${fan.cardW}px`);
    C.host.style.setProperty('--mirror-h', `${fan.cardH}px`);
    C.host.style.setProperty('--mirror-overlap', `${fan.cardW-fan.step}px`);
    if (!ring.clientHeight) return;
    const layout = bridgeStageLayout(ring.clientWidth, ring.clientHeight, model.phase === 'auction');
    stageLayout = layout;
    ring.toggleAttribute('data-small', layout.compact);
    ring.toggleAttribute('data-wings', layout.wing);
    const put = (el, r) => {
      if (!el) return;
      Object.assign(el.style, {left:`${r.x}px`,top:`${r.y}px`,width:`${r.w}px`,height:`${r.h}px`,right:'auto',bottom:'auto'});
    };
    const cross = layout.cross;
    const trick = ring.querySelector('.bridge-trick');
    put(trick, {...cross, x:cross.x+cross.w/2, y:cross.y+cross.h/2});
    for (const [slot, chip] of Object.entries(layout.chips)) {
      for (const el of ring.querySelectorAll(`.bridge-seat.slot-${slot},.bridge-auction-speech.slot-${slot}`)) put(el,chip);
      if (layout.stacks[slot]) put(ring.querySelector(`.bridge-stack.slot-${slot}`),layout.stacks[slot]);
      const card = layout.slots[slot];
      const cell = trick?.querySelector(`.bridge-trick-slot.slot-${slot}`);
      put(cell, {...card,x:card.x-cross.x,y:card.y-cross.y});
      if (cell) cell.style.transform = 'none';
    }
    ring.style.setProperty('--bridge-play-w', `${layout.slots.top.w}px`);
    ring.style.setProperty('--bridge-play-h', `${layout.slots.top.h}px`);
  }

  /** @param {Array<Record<string, unknown>>} rows */
  function markSeen(rows) {
    for (const row of rows) model.sheetSeen.add(rowKey(row));
  }

  /** Open/close the local rules overlay (no wire traffic) and manage focus. */
  function setHelp(open) {
    if (model.helpOpen === open) return;
    model.helpOpen = open;
    render();
    const target = open ? C.host.querySelector('.bridge-help-sheet [data-act="close-help"]')
      : C.host.querySelector('[data-act="help"]');
    if (target && typeof target.focus === 'function') target.focus();
  }

  /** Open/close the last-trick review (#236, no wire traffic); focus returns to the corner button on close. */
  function setLast(open) {
    if (model.lastOpen === open) return;
    model.lastOpen = open;
    render();
    const target = open ? C.host.querySelector('.bridge-last-review [data-act="last-trick-close"]')
      : C.host.querySelector('.bridge-corner-last');
    if (target && typeof target.focus === 'function') target.focus();
  }

  function onKey(ev) {
    const seat = ev?.target?.closest?.('[data-act="seat-info"]');
    if (seat && C.host.contains(seat) && (ev.key === 'Enter' || ev.key === ' ')) {
      ev.preventDefault();
      showIdentityDetail(C.host, C.doc, seat);
      return;
    }
    if (!ev || ev.key !== 'Escape') return;
    if (model.helpOpen) setHelp(false);
    else if (model.lastOpen) setLast(false);
    else if (model.sheetOpen && bridgeExtrasActive(model)) {
      model.sheetOpen = false;
      markSeen(model.scoresheetRows);
      render();
      C.host.querySelector('[data-act="bridge-score-open"]')?.focus?.();
    }
    else if (model.canCall && !C.host.querySelector?.('.bridge-bid-cta') && C.host.querySelector?.('.bridge-bidbox')) {
      model.bidOpen = false;
      render();
      focusDock(false);
    }
  }

  function syncTipPosition() {
    const box = C.host.querySelector?.('.bridge-bid-explain');
    if (!box || box.hasAttribute?.('data-empty') || !box.textContent) return;
    const status = C.host.querySelector('.bridge-bottom-status')?.getBoundingClientRect?.();
    if (!status) return;
    // Tight docks use the transient footer message lane, never a bid cell.
    for (const key of ['left', 'top', 'width', 'height']) {
      box.style.setProperty(`--tip-${key}`, `${status[key]}px`);
    }
  }

  // #414: hover/focus on a legal candidate reveals the bot partner's reading in the dock's status
  // line (text only, no re-render, so focus and the keyboard flow are untouched); leaving clears it.
  function showTip(ev) {
    const btn = ev?.target?.closest ? ev.target.closest('.bridge-bidbtn') : null;
    const box = C.host.querySelector?.('.bridge-bid-explain');
    if (!box) return;
    const said = btn && !btn.disabled ? btn.dataset?.explain || '' : '';
    if (box.textContent !== said) settledDock = undefined;
    box.textContent = said;
    if (said) {
      box.removeAttribute?.('data-empty');
      syncTipPosition();
    } else {
      box.setAttribute?.('data-empty', '1');
    }
  }

  function hideTip() { showTip(null); }

  function onClick(ev) {
    const el = ev.target && ev.target.closest ? ev.target.closest('[data-act]') : null;
    if (!el || el.disabled || transportActionBlocked(C.host, el)) return;
    const act = el.dataset.act;
    if (act === 'seat-info') { showIdentityDetail(C.host, C.doc, el); return; }
    if (act === 'help' || act === 'close-help') {
      setHelp(act === 'help');
      return;
    }
    // `leave` is deliberately not handled: the shell's delegated handler owns it.
    // While the rules are open nothing underneath may act (bid/play/vote).
    if (model.helpOpen && act !== 'leave') return;
    if (bridgeExtrasAction(model, C, act)) return;
    if (act === 'play') {
      const card = String(el.dataset.card || '');
      if (!model.legal.has(card)) return;
      const dh = model.bridge?.dummy?.hand;
      if (Array.isArray(dh) && dh.map(String).includes(card) && !model.hand.includes(card) && !dummyTappable(model)) return;
      C.client.action({ play: card });
      return;
    }
    if (act === 'claim-open') {
      if (!model.claimLegal?.can) return;
      model.claimOpen = true; model.claimPick = undefined; model.claimConfirmZero = false; model.claimNotice = null;
      render();
      C.host.querySelector('.bridge-claim-send')?.focus?.();
      return;
    }
    if (act === 'claim-close') {
      model.claimOpen = false; model.claimConfirmZero = false;
      render(); // local only: nothing is sent
      return;
    }
    if (act === 'claim-pick') {
      if (!model.claimOpen) return;
      model.claimPick = Number(el.dataset.n);
      render();
      return;
    }
    if (act === 'claim-send') {
      if (!model.claimOpen || !model.claimLegal?.can) return;
      const n = Math.max(0, Math.min(model.claimLegal.remaining, Number.isInteger(model.claimPick) ? model.claimPick : model.claimLegal.remaining));
      if (n === 0) { model.claimConfirmZero = true; render(); return; } // a concession needs its own confirmation
      model.claimOpen = false; model.claimPick = undefined;
      C.client.action({ claim: { tricks: n } });
      render();
      return;
    }
    if (act === 'claim-concede-no') { model.claimConfirmZero = false; render(); return; }
    if (act === 'claim-concede-yes') {
      if (!model.claimOpen || !model.claimConfirmZero || !model.claimLegal?.can) return;
      model.claimOpen = false; model.claimConfirmZero = false; model.claimPick = undefined;
      C.client.action({ claim: { tricks: 0 } });
      render();
      return;
    }
    if (act === 'claim-accept' || act === 'claim-reject') {
      if (!model.claimLegal?.canAnswer) return;
      C.client.action({ claim_answer: act === 'claim-accept' ? 'accept' : 'reject' });
      return;
    }
    if (act === 'claim-cancel') {
      if (!model.claimLegal?.canCancel) return;
      C.client.action({ claim_cancel: true });
      return;
    }
    if (act === 'pass') {
      if (!model.canPass) return;
      model.bidOpen = null;
      C.client.action({ pass: true });
      return;
    }
    if (act === 'bid') {
      const code = String(el.dataset.bid || '').toUpperCase();
      if (!model.legalBid.has(code)) return;
      model.bidOpen = null;
      C.client.action({ bid: code });
      return;
    }
    if (act === 'bid-open' || act === 'bid-close') {
      model.bidOpen = act === 'bid-open';
      render();
      focusDock(model.bidOpen);
      return;
    }
    if (act === 'review' || act === 'review-close') {
      model.reviewOpen = act === 'review';
      model.reviewCall = act === 'review' && el.dataset.call !== undefined && el.dataset.call !== ''
        && Number.isInteger(Number(el.dataset.call)) ? Number(el.dataset.call) : null;
      render();
      return;
    }
    if (act === 'bridge-score-open') {
      // explicit user action only (#200): opens the existing sheet, never marks/auto-reopens anything
      if (!model.scoresheetRows.length) return;
      model.sheetOpen = true;
      render();
      C.host.querySelector('.bridge-sheet [data-act="sheet-close"]')?.focus?.();
      return;
    }
    if (act === 'bridge-last-trick' || act === 'last-trick-close') {
      setLast(act === 'bridge-last-trick');
      return;
    }
    if (act === 'sheet-close') {
      model.sheetOpen = false;
      markSeen(model.scoresheetRows);
      render();
      C.host.querySelector('[data-act="bridge-score-open"]')?.focus?.();
      return;
    }
    if (act === 'rematch-yes' || act === 'rematch-no') {
      if (model.rematchAnswered) return;
      model.rematchAnswered = true;
      C.client.rematchAnswer(act === 'rematch-yes');
      if (act === 'rematch-no' && typeof C.onDeclineRematch === 'function') C.onDeclineRematch();
      else render();
    }
  }

  function cancelRefitFrame() {
    refitGeneration += 1;
    if (refitFrame !== null) C.doc?.defaultView?.cancelAnimationFrame?.(refitFrame);
    refitFrame = null;
  }

  function refit() {
    if (disposed) return;
    cancelRefitFrame();
    const generation = refitGeneration;
    // A rotation must not turn an implicitly open dock into a closed one.
    if (model.canCall && model.bidOpen == null) model.bidOpen = Boolean(C.host.querySelector('.bridge-bidbox'));
    motion.cancelFlights();
    render();
    if (disposed || generation !== refitGeneration) return;
    // The shell may change compact mode after our synchronous render.
    const view = C.doc?.defaultView;
    if (!view?.requestAnimationFrame) return;
    refitFrame = view.requestAnimationFrame(() => {
      if (disposed || generation !== refitGeneration) return;
      refitFrame = null;
      fitStage();
      placeDock();
      syncTipPosition();
      placeSpeech();
    });
  }

  function attach() {
    const off = [returning.attach(render)];
    const on = (type, fn) => off.push(C.client.on(type, fn));
    const refresh = () => { syncState(); render(); };
    const requestCompleted = attachBridgeExtras(model, C, on, render, refresh);
    on('state', () => {
      if (C.client.open !== false) C.host.removeAttribute?.('data-transport-down');
      const before = bridgeExtrasSnapshot(model);
      refresh();
      bridgeExtrasAfterState(model, C, before, requestCompleted);
    });
    on('room', () => refresh());
    on('seat_state', () => refresh());
    on('seat_rescued', (msg) => {
      refresh();
      flashSeatRescue(C, 'bridge', msg?.seat, later);
    });
    const onCall = (call) => (msg) => {
      const before = model.calls.length;
      syncState();
      if (model.calls.length <= before) {
        const seat = num(msg?.seat, -1);
        if (seat >= 0) model.calls = [...model.calls, { seat, call: call(msg) }];
      }
      const said = call(msg);
      const caller = num(msg?.seat, -1);
      if (said && caller >= 0 && caller < 4) announce(caller, `${CALL_PREFIX}${model.calls.length}:${said}`);
      render();
    };
    on('bid_placed', onCall((msg) => String(msg?.bid || '').toUpperCase()));
    on('bid_passed', onCall(() => 'P'));
    on('auction_closed', () => refresh());
    on('claim_proposed', () => { model.claimNotice = null; refresh(); });
    on('claim_resolved', (msg) => {
      model.claimNotice = noticeKeyFor(msg);
      refresh();
    });
    const disconnect = () => {
      C.host.setAttribute('data-transport-down', '');
      motion.disconnect();
      messages.reset();
      syncMessage();
      render();
    };
    on('close', disconnect);
    on('socket_error', disconnect);
    on('trick_played', (msg) => {
      if (!tableClock(C.client)) cardSound.playCardLand({ delayMs: reduced() ? 0 : 420 });
      model.interstitialKey = null;
      model.claimNotice = null;
      const seat = num(msg?.seat, -1);
      const card = String(msg?.card || '');
      model.plays[seat] = card;
      motion.play(seat, card);
      // The server broadcasts the PHYSICAL seat: dummy's cards are chosen by the declarer.
      if (card && seat >= 0 && seat < 4) {
        const owner = controllerOf(model.bridge?.contract, seat);
        announce(owner, `${owner !== seat ? DUMMY_PREFIX : ''}${card}`);
      }
      render();
    });
    on('trick_won', (msg) => {
      motion.win(num(msg?.seat, -1), model.plays);
      model.plays = {};
      render();
    });
    on('hand_started', (msg) => {
      if (!tableClock(C.client)) cardSound.playCardDeal();
      messages.resetHand();
      motion.reset();
      if (Number.isInteger(msg?.index)) dealIndex = msg.index;
      const prevBoard = num(model.bridge?.board, -1);
      const wasPassout = !model.bridge?.contract && model.calls.length >= 4
        && model.calls.every((c) => String(c.call).toUpperCase() === 'P');
      model.calls = [];
      model.reviewOpen = false;
      model.reviewCall = null;
      model.interstitialKey = null;
      model.sheetOpen = false;
      if (msg?.index === 0) model.sheetSeen.clear(); // a rematch restarts hand/board numbering
      model.gameOver = null;
      model.rematchPrompt = null;
      model.rematchAnswered = false;
      refresh();
      if (wasPassout && num(model.bridge?.board, -1) === prevBoard
        && !model.notes.some((n) => n.board === prevBoard)) {
        model.notes.push({ board: prevBoard });
        render();
      }
    });
    on('hand_history_append', (msg) => {
      const added = parseRows([msg?.row]);
      for (const row of added) {
        const at = model.scoresheetRows.findIndex((r) => num(r.hand, -1) === num(row.hand, -2));
        if (at >= 0) model.scoresheetRows[at] = row; else model.scoresheetRows.push(row);
      }
      if (bridgeExtrasActive(model)) requestCompleted();
      render();
    });
    on('hand_ended', () => {
      model.interstitialKey = 'bridge.hand_ended';
      render();
    });
    on('scoresheet', (msg) => {
      // #200: the server also answers the watchdog probe (req_scoresheet) with
      // this frame, to the whole room. The rows always update; the sheet only
      // opens for a board result the player has not been shown yet, so a sheet
      // closed on purpose stays closed under repeats, probes and reconnects.
      model.scoresheetRows = parseRows(msg?.rows);
      requestCompleted();
      const fresh = model.scoresheetRows.some((row) => !model.sheetSeen.has(rowKey(row)));
      if (fresh) {
        markSeen(model.scoresheetRows);
        model.sheetOpen = true;
      }
      render();
    });
    on('game_over', (msg) => {
      // The final result opens once per match; repeats stay dismissed.
      const repeat = model.gameOver !== null;
      model.gameOver = msg || null;
      if (!repeat) model.sheetOpen = true;
      render();
    });
    on('rematch_prompt', (msg) => {
      model.rematchPrompt = msg || null;
      model.rematchAnswered = false;
      render();
    });

    const view = C.doc?.defaultView;
    if (!C.coordinated) view?.addEventListener?.('resize', refit);
    C.host.addEventListener('click', onClick);
    C.host.addEventListener('scroll', placeSpeech, true);
    for (const type of ['mouseover', 'focusin', 'mouseout', 'focusout']) C.host.addEventListener(type, type.endsWith('out') ? hideTip : showTip);
    C.doc?.addEventListener?.('keydown', onKey);
    fitStage();
    placeDock();
    placeSpeech();
    return () => {
      disposed = true;
      cancelRefitFrame();
      C.modeClock.dispose();
      messages.dispose();
      view?.removeEventListener?.('resize', refit);
      motion.reset();
      C.host.removeEventListener('click', onClick);
      C.host.removeEventListener('scroll', placeSpeech, true);
      for (const type of ['mouseover', 'focusin', 'mouseout', 'focusout']) C.host.removeEventListener(type, type.endsWith('out') ? hideTip : showTip);
      C.doc?.removeEventListener?.('keydown', onKey);
      for (const fn of off) fn();
    };
  }

  render();
  return { render, attach, refit };
}

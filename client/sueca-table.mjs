import { endgameExtrasMarkup, createTableClock, tableClock } from './local-features.mjs';
import { slotForSeat } from './layout.mjs';
import { cardSound } from './card-sound.mjs';
import { showIdentityDetail } from './player-identity.mjs';
import { cardFace, cardLabel, compactSeatIcon, connDimmed, normalizeLegal, seatGlyphs, suitGlyph } from './table.mjs';
import { flashSeatRescue } from './seat-rescue.mjs';
import { estimateFelt, furnitureLayout, isCompactViewport, landscapeLayout, PAD, rectStyle, suecaGeometry, trumpLayout } from './sueca-geometry.mjs';
import { trumpMarkup, trumpSize, trumpView } from './sueca-trump.mjs';
import { furnitureMarkup } from './sueca-furniture.mjs';
import { observeSuecaScores, suecaStats } from './sueca-scores.mjs';
import { cardsLeft, parseCardPoints, parseRisks, teamLabel, seatIdentities, viewerSeat, HAND_SIZE } from './sueca-labels.mjs';
import { collectionTableMotion } from './collection-table-motion.mjs';
import { suecaFlightSpec } from './card-flight.mjs';
import { disableTransportControls, transportActionBlocked } from './transport-controls.mjs';
import { createReturnStatus } from './return-status.mjs';
import { GAME_HELP_RULES, gameHelpRulesMarkup } from './game-help.mjs';
import { createTurnMessages, suecaActorSeat } from './sueca-turn-message.mjs';
import { createScoreReceipts, finishedTricks, flyReceipt, receiptAnnouncement } from './sueca-score-flight.mjs';
import { choiceAllowed, chooserMarkup, chooserModel, chooserPlacement, guidesHidden } from './sueca-chooser.mjs';

const TEAMS = Object.freeze([[0, 2], [1, 3]]);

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
 * @param {string} token
 * @returns {{rank: string, suit: string, glyph: string}}
 */
function cardParts(token) {
  const raw = String(token || '').toUpperCase();
  const suit = raw.slice(-1);
  const rank = raw.slice(0, -1);
  return { rank, suit, glyph: suitGlyph(suit) || suit };
}

/**
 * @param {Record<string, unknown>|null|undefined} tricksWon
 * @param {number} seat
 * @returns {number}
 */
function tricksBySeat(tricksWon, seat) {
  const map = tricksWon && typeof tricksWon === 'object' ? tricksWon : {};
  return num(map[seat], num(map[String(seat)], 0));
}

/**
 * @param {unknown} raw optional wire field `last_trick: {lead, plays: [{seat, card}], winner, points}`
 * @returns {{plays: Array<{seat: number, card: string}>, winner: number, lead: number|null, points: number|null}|null}
 *   `lead`/`points` stay null when the wire omits them (#410: unknown is not 0 and not a guessed seat)
 */
function parseLastTrick(raw) {
  const plays = raw && Array.isArray(raw.plays) ? raw.plays.filter((p) => p && p.card !== undefined) : [];
  if (plays.length !== 4) return null;
  const lead = raw.lead === undefined || raw.lead === null || raw.lead === '' ? NaN : Number(raw.lead);
  const points = raw.points === undefined || raw.points === null || raw.points === '' ? NaN : Number(raw.points);
  return {
    plays: plays.map((p) => ({ seat: num(p.seat, -1), card: String(p.card) })),
    winner: num(raw.winner, -1),
    lead: Number.isInteger(lead) && lead >= 0 && lead <= 3 ? lead : null,
    points: Number.isInteger(points) && points >= 0 ? points : null,
  };
}

/**
 * @param {import('./core.mjs').ProtocolClient} client
 * @returns {Record<string, unknown>}
 */
function buildModel(client) {
  const st = client.lastState && typeof client.lastState === 'object' ? client.lastState : {};
  const viewer = viewerSeat(st.you) ?? viewerSeat(client.seat);
  // Geometry needs a seat to rotate around; identity text uses `viewer`, which
  // stays null (never a guessed You/Left/Top/Right) when the viewer is unknown.
  const you = viewer ?? 0;
  const legal = normalizeLegal(st.legal);
  const hand = Array.isArray(st.hand) ? st.hand.map(String) : [];
  const plays = {};
  if (st.trick && Array.isArray(st.trick.plays)) {
    for (const p of st.trick.plays) {
      if (p && p.card !== undefined) plays[num(p.seat, -1)] = String(p.card);
    }
  }
  const tricksWon = st.tricks_won && typeof st.tricks_won === 'object' ? st.tricks_won : {};
  const names = st.names || client.room?.names || {};
  const seats = client.room?.seats || [];
  const teamTricks = TEAMS.map((team) => team.reduce((sum, seat) => sum + tricksBySeat(tricksWon, seat), 0));
  return {
    you,
    viewer,
    replay: Boolean(tableClock(client)),
    phase: st.phase,
    dealer: viewerSeat(st.dealer),
    // Sueca-only action: keep shared normalizeLegal unchanged.
    trumpChoices: new Set(Array.isArray(st.legal?.trump_choice) ? st.legal.trump_choice : []),
    // Already ordered by server/sueca.SortHand (trump, suit, Sueca strength).
    // Preserve that SUECA hierarchy; never re-sort with KING's suit-grouped key (#355).
    hand,
    legal: new Set(legal.play.map(String)),
    activeSeat: suecaActorSeat(st, viewer),
    plays,
    tricksWon,
    teamTricks,
    // Authoritative cumulative match risks (#196/#215), never derived from tricks.
    teamRisk: Array.isArray(st.risks_total) && st.risks_total.length === 2 ? parseRisks(st.risks_total) : null,
    cardPoints: parseCardPoints(st.card_points),
    finishedTricks: finishedTricks(st.tricks_won),
    // Authoritative previous trick (#232) when the server sends it; never invented.
    wireLastTrick: parseLastTrick(st.last_trick),
    trump: st.trump ? String(st.trump).toUpperCase().slice(0, 1) : '',
    trumpCard: st.trump_card ? String(st.trump_card).toUpperCase() : '',
    handIndex: st.hand_index !== undefined ? num(st.hand_index, 0) : null,
    names,
    seats,
  };
}

/**
 * Paint order of one hand card (#276). In left-to-right row order the fan
 * overlaps neighbours and each later (right) card paints above the earlier
 * (left) one so every top-left corner index stays visible; legal cards
 * additionally sit in a band above every disabled card, so a disabled neighbour
 * can never intercept the centre tap of a legal card in the overlapped region.
 * @param {number} count cards in the hand
 * @param {number} index position of the card in the hand
 * @param {boolean} legal whether the card is playable now
 * @returns {number} CSS z-index
 */
export function handStacking(count, index, legal) {
  return (legal ? count + 1 : 0) + index + 1;
}

/**
 * @param {Record<string, unknown>} model
 * @param {{doc: Document, host: Element, client: import('./core.mjs').ProtocolClient, T: Function}} C
 * @returns {string}
 */
function markup(model, C) {
  const win = C.doc?.defaultView;
  const viewW = win?.innerWidth || 390;
  const viewH = win?.innerHeight || 844;
  const hand = model.hand || [];
  const compact = Boolean(C.host?.classList?.contains?.('compact-table')) || isCompactViewport(viewW, viewH);
  const geo = suecaGeometry(C.feltBox || estimateFelt(viewW, viewH), { compact, viewW,
    cards: hand.length, tierCards: Math.max(HAND_SIZE, hand.length), landscape: landscapeLayout(viewW, viewH) });
  const fan = geo.fanSpec;
  const ids = seatIdentities(model.seats, model.names, (key) => C.T(model.replay && key === 'seat.me' ? 'seat.bottom' : key), 4, model.viewer);
  const labels = ids.map((i) => i.label);
  const tView = trumpView(model);
  const owner = tView.kind === 'card' ? model.dealer : null;
  const finished = model.teamTricks[0] + model.teamTricks[1];
  const slots = [0, 1, 2, 3].map((seat) => {
    const slot = slotForSeat(seat, model.you, 4);
    const card = model.plays[seat];
    const placement = geo.land ? ` style="${rectStyle(geo.slots[slot])};transform:none;right:auto;bottom:auto"` : '';
    return `<div class="sueca-trick-slot slot-${slot}" data-seat="${seat}"${placement}>${card ? cardChip(card) : ''}</div>`;
  }).join('');
  const seats = [0, 1, 2, 3].map((seat) => {
    const slot = slotForSeat(seat, model.you, 4);
    const me = seat === model.viewer && !model.replay && !ids[seat].known ? ' data-t="seat.me"' : '';
    const name = labels[seat];
    const row = model.seats.find((s) => Number(s.i) === seat);
    const active = model.activeSeat === seat;
    const team = teamLabel(C.T, seat % 2, model.viewer);
    const ownsTrump = seat === owner;
    return `<div class="sueca-seat slot-${slot}${active ? ' active' : ''}${connDimmed(row?.conn) ? ' dim' : ''}${ownsTrump ? ' has-trump-card' : ''}" data-seat="${seat}" data-act="seat-info" role="button" tabindex="0" style="${rectStyle(geo.seats[slot])}"`
      + `${me ? '' : ` title="${esc(ids[seat].detail)}"`} aria-label="${esc(ids[seat].detail)}">${compactSeatIcon(row)}`
      + `<span class="sueca-seat-name"${me}>${me ? '' : esc(name)}</span>${seatGlyphs(row, active)}`
      + `<span class="sueca-seat-badge">${esc(team)}</span>`
      + `${ownsTrump ? `<span class="sueca-seat-trump-card" aria-hidden="true">${cardFace(tView.card)}</span>` : ''}</div>`;
  }).join('');
  // Outward face-down stacks (KING pattern): one mini per card still held.
  const stacks = [0, 1, 2, 3].filter((seat) => seat !== model.you).map((seat) => {
    const slot = slotForSeat(seat, model.you, 4);
    const left = cardsLeft(model.phase, finished, model.plays[seat] !== undefined);
    const minis = new Array(left).fill('<span class="sueca-mini"></span>').join('');
    return `<div class="sueca-stack slot-${slot}" data-seat="${seat}" data-count="${left}" style="${rectStyle(geo.stacks[slot])}">`
      + `<span class="sueca-minis">${minis}</span><b class="sueca-stack-count">${left}</b></div>`;
  }).join('');
  const cards = hand.map((token, i) => {
    const legal = model.legal.has(token);
    const part = cardParts(token);
    return `<button class="sueca-cardbtn${legal ? '' : ' illegal'}" type="button" data-act="play" data-card="${esc(token)}" data-suit="${esc(part.suit)}"`
      + ` style="z-index:${handStacking(hand.length, i, legal)}"${legal ? '' : ' disabled'}>`
      + `${cardFace(token, { legal, trump: model.trump })}</button>`;
  }).join('');
  const gameOver = model.gameOver && !model.interstitialKey ? gameOverMarkup(model, C) : '';
  const rematch = model.rematchPrompt && !model.interstitialKey ? rematchMarkup(model, C) : '';
  const interstitial = model.interstitialKey ? `<div class="sueca-interstitial">${esc(C.T(model.interstitialKey))}</div>` : '';
  // Reserve for the longest resolved name even before a trick completes, so
  // furniture does not jump when leader/winner changes during a hand.
  const canvas = C.doc?.createElement?.('canvas');
  const ctx = canvas?.getContext?.('2d');
  if (ctx) ctx.font = '600 14px sans-serif';
  const nameWidth = Math.max(0, ...labels.map((name) => ctx ? ctx.measureText(name).width : String(name).length * 9));
  const lines = Math.max(1, Math.ceil(nameWidth / 160));
  const furniture = furnitureLayout(geo, { height: 200 + 32 * (lines - 1) });
  const furnitureHtml = furnitureMarkup({ ...model, lastTrick: model.wireLastTrick || model.watchedLastTrick || null }, furniture, C, labels);
  const trump = trumpLayout(geo, furniture, trumpSize('card'));
  const visibleTrump = trumpSize(tView.kind);
  const trumpHtml = trumpMarkup(tView, C, { ...trump, y: trump.y + trump.h - visibleTrump.h, h: visibleTrump.h }, owner === null ? '' : labels[owner]);
  const trickBase = guidesHidden(model, Boolean(gameOver || rematch || interstitial))
    ? 'sueca-trick guides-off' : 'sueca-trick';
  const trickClass = model.pulseSeat === null || model.pulseSeat === undefined
    ? trickBase
    : `${trickBase} collect-${slotForSeat(model.pulseSeat, model.you, 4)}`;
  return `<div class="sueca-table">${C.returnMarkup || ''}`
    + `<div class="sueca-score-live" data-role="sueca-score-live" role="status" aria-live="polite">${esc(model.scoreNote || '')}</div>`
    + `<div class="sueca-felt">`
    + `<div class="sueca-stage" style="width:${geo.felt.w}px;height:${geo.felt.h + trump.grow}px;--tcw:${geo.card.w}px;--tch:${geo.card.h}px;${geo.miniVars}" data-tier="${geo.tier}">`
    + `<div class="sueca-ring">${seats}</div>${stacks}${furnitureHtml}${trumpHtml}`
    + `<div class="${trickClass}" style="${trickStyle(geo, model.pulseSeat == null ? null : slotForSeat(model.pulseSeat, model.you, 4))}">${slots}</div>`
    + `<div class="sueca-hand-fan" style="--step:${fan.step}px; --cardw:${fan.cardWidth}px; --cardh:${fan.cardHeight}px${trump.grow ? `;bottom:${PAD + trump.grow}px` : ''}">${cards}</div>`
    + `${trumpChoiceMarkup(model, C, geo)}${interstitial}${gameOver}${rematch}`
    + `</div></div>${chromeMarkup(C, bottomStatusMarkup(model.bottomMessage, C, labels, model))}`
    + (model.statusDetail ? `<div class="sueca-status-detail" role="dialog" aria-label="${esc(model.statusDetail)}"><span>${esc(model.statusDetail)}</span><button type="button" class="btn" data-act="close-status">${esc(C.T('help.close'))}</button></div>` : '')
    + `${model.helpOpen ? helpMarkup(C) : ''}</div>`;
}

/**
 * Bottom-frame status (#324): exactly one bot-past / human-upcoming message,
 * or an empty live region. Names come from the resolved identity labels and
 * are escaped; an unknown actor never reaches here.
 * @param {{kind: string, seat: number, card?: string, phase: string, id: number}|null} msg
 * @param {{T: Function}} C
 * @param {string[]} labels
 * @param {Record<string, any>} model
 * @returns {string}
 */
function bottomStatusMarkup(msg, C, labels, model) {
  const who = msg ? String(labels[msg.seat] || C.T('sueca.player')) : '';
  let text = '';
  if (msg && msg.kind === 'played') {
    text = C.T('status.notice').replace('{who}', () => who).replace('{card}', () => cardLabel(msg.card));
  } else if (msg && msg.kind === 'turn') {
    text = msg.you ? C.T('status.your_turn') : C.T('sueca.turn_of').replace('{who}', () => who);
  }
  const action = msg ? ` data-act="status-detail" data-text="${esc(text)}"` : '';
  return `<div class="sueca-bottom-status" data-anchor="sueca-bottom-status" role="status" aria-live="polite">`
    + (msg ? `<span class="sueca-bottom-msg${msg.phase === 'out' ? ' out' : ''}" data-kind="${esc(msg.kind)}"`
      + ` data-seat="${msg.seat}" data-msg="${msg.id}" role="button" tabindex="0" aria-label="${esc(text)}"${action}>${esc(text)}</span>` : '')
    + `</div>`;
}

/**
 * Inline box of the trick cross, centred where the geometry put it.
 * @param {ReturnType<typeof suecaGeometry>} geo
 * @returns {string}
 */
function trickStyle(geo, slot) {
  const c = geo.cross;
  const seat = slot == null ? null : geo.seats[slot];
  const travel = seat ? `;--collect-x:${seat.x + seat.w / 2 - (c.x + c.w / 2)}px;--collect-y:${seat.y + seat.h / 2 - (c.y + c.h / 2)}px` : '';
  return `left:${c.x + c.w / 2}px;top:${c.y + c.h / 2}px;width:${c.w}px;height:${c.h}px${travel}`;
}

/**
 * Sueca's own Leave + How-to-play row (Gitea #269). `data-act="leave"` is not
 * handled here: it bubbles to the shell's single delegated leave handler
 * (confirmation, leave frame, teardown), exactly like KING.
 * @param {{T: Function}} C
 * @returns {string}
 */
function chromeMarkup(C, statusHtml) {
  return `<div class="sueca-chrome" data-anchor="sueca-bottom-frame">`
    + `<button class="btn ghost sm sueca-leave" type="button" data-act="leave">${esc(C.T('shell.leave'))}</button>`
    + statusHtml
    + `<button class="btn ghost sm sueca-help-btn" type="button" data-act="help" aria-haspopup="dialog">${esc(C.T('chrome.help'))}</button>`
    + `</div>`;
}

/** Sueca-specific rules copy keys, in reading order. */
export const SUECA_HELP_RULES = GAME_HELP_RULES.sueca;

/**
 * How-to-play overlay: a backdrop sibling (click closes) under the sheet.
 * @param {{T: Function}} C
 * @returns {string}
 */
function helpMarkup(C) {
  const rules = gameHelpRulesMarkup('sueca', C.T);
  return `<div class="sueca-help-ov" data-anchor="sueca-help">`
    + `<div class="sueca-help-backdrop" data-act="close-help"></div>`
    + `<div class="sueca-help-sheet" role="dialog" aria-modal="true" aria-labelledby="sueca-help-title">`
    + `<h3 class="cm-overlay-head" id="sueca-help-title">${esc(C.T('sueca.help.title'))}</h3><ul>${rules}</ul>`
    + `<button class="btn cm-overlay-close" type="button" data-act="close-help">${esc(C.T('help.close'))}</button>`
    + `</div></div>`;
}

/** Sueca-only pre-deal controls; authority comes from the raw legal list. */
function trumpChoiceMarkup(model, C, geo) {
  const view = chooserModel(model);
  if (view.kind === 'none') return '';
  const dealt = seatIdentities(model.seats, model.names, (key) => C.T(model.replay && key === 'seat.me' ? 'seat.bottom' : key), 4, model.viewer)[model.dealer];
  // The authoritative public name wins (existing behavior); otherwise the resolver.
  const name = String(model.names[model.dealer] || '') || (dealt ? dealt.label : C.T('sueca.player'));
  return chooserMarkup(view, {
    title: C.T('sueca.trump_choice'),
    wait: C.T('sueca.trump_choice_waiting').replace('{who}', () => name),
    label: (choice) => C.T(`sueca.${choice}`),
    esc,
    fanTop: geo.fan.y,
  });
}

/**
 * Centre the chooser in the band between the screen top and the fan top
 * (rendered fan when it has cards, else the geometry's prospective boundary).
 * Real DOM only; DOM-less hosts have no layout and keep the CSS fallback.
 * @param {Element} host
 */
function placeChooser(host) {
  const panel = host?.querySelector?.('.sueca-choice');
  const stage = host?.querySelector?.('.sueca-stage');
  const win = host?.ownerDocument?.defaultView;
  if (!panel || !stage || !win || typeof stage.getBoundingClientRect !== 'function') return;
  const st = stage.getBoundingClientRect();
  const cards = [...host.querySelectorAll('.sueca-cardbtn')];
  const rendered = cards.length ? Math.min(...cards.map((c) => c.getBoundingClientRect().top)) : null;
  const fanTop = rendered === null ? st.top + Number(panel.dataset.fanTop) : rendered;
  const at = chooserPlacement({
    viewW: win.innerWidth, fanTop, stageLeft: st.left, stageTop: st.top,
    stageW: st.width, stageH: st.height, panelW: panel.offsetWidth, panelH: panel.offsetHeight,
  });
  panel.style.left = `${at.x}px`;
  panel.style.top = `${at.y}px`;
}

function cardChip(token) {
  const part = cardParts(token);
  return `<span class="sueca-play-card" data-card="${esc(token)}" data-suit="${esc(part.suit)}">${cardFace(token)}</span>`;
}

/**
 * @param {Record<string, unknown>} model
 * @param {{T: Function}} C
 * @returns {string}
 */
function gameOverMarkup(model, C) {
  const winners = Array.isArray(model.gameOver?.winners) ? model.gameOver.winners.map((w) => num(w, -1)) : [];
  const labels = [];
  if (winners.some((w) => w === 0 || w === 2)) labels.push(teamLabel(C.T, 0, model.viewer));
  if (winners.some((w) => w === 1 || w === 3)) labels.push(teamLabel(C.T, 1, model.viewer));
  const key = labels.length ? 'sueca.game_over_winners' : 'sueca.game_over';
  const identities = seatIdentities(model.seats, model.names,
    (name) => C.T(model.replay && name === 'seat.me' ? 'seat.bottom' : name), 4, model.viewer);
  const stats = suecaStats(model.scoresheetRows).map((s) => {
    const best = s.best ? C.T('sueca.best_hand_value', { n: s.best.hand, p: s.best.points }) : '—';
    const risks = s.won ?? '—';
    const bots = TEAMS[s.team].filter((seat) => model.seats.some((row) => row?.api_bot === true && Number(row.i) === seat));
    const names = bots.length ? `<br>${bots.map((seat) => esc(identities[seat].label)).join(' · ')}` : '';
    return `<tr data-team="${s.team}"><th scope="row">${esc(teamLabel(C.T, s.team, model.viewer))}${names}</th>`
      + `<td data-stat="best">${esc(best)}</td><td data-stat="tricks">${s.tricks ?? '—'}</td><td data-stat="risks">${risks}</td></tr>`;
  }).join('');
  return `<div class="sueca-game-over"><b>${esc(C.T(key, labels.length ? { who: labels.join(' + ') } : {}))}</b>`
    + `<div class="sueca-stats-scroll" tabindex="0"><table class="sueca-stats"><caption>${esc(C.T('sueca.stats'))}</caption><thead><tr><th></th>`
    + `<th scope="col">${esc(C.T('sueca.best_hand'))}</th><th scope="col">${esc(C.T('tbl.tricks'))}</th><th scope="col">${esc(C.T('sueca.risks_fulfilled'))}</th>`
    + `</tr></thead><tbody>${stats}</tbody></table></div>`
    + endgameExtrasMarkup(C, model.replay) + `</div>`;
}

/**
 * @param {Record<string, unknown>} model
 * @param {{client: import('./core.mjs').ProtocolClient, T: Function}} C
 * @returns {string}
 */
function rematchMarkup(model, C) {
  const mine = Array.isArray(model.rematchPrompt?.seats) && model.rematchPrompt.seats.includes(C.client.seat);
  // #195: the server polls every human seat, so a non-host human votes too.
  if (!mine || model.rematchAnswered) return `<div class="sueca-rematch-note">${esc(C.T('sueca.rematch_waiting'))}</div>`;
  return `<div class="sueca-rematch">`
    + `<p>${esc(C.T('king.rematch_ask'))}</p>`
    + `<div class="rowline">`
    + `<button class="btn" type="button" data-act="rematch-yes">${esc(C.T('king.accept'))}</button>`
    + `<button class="btn ghost danger" type="button" data-act="rematch-no">${esc(C.T('king.leave'))}</button>`
    + `</div></div>`;
}

/**
 * Inner box of the felt element in a real DOM (null in DOM-less tests).
 * @param {Element} host
 * @returns {{w: number, h: number}|null}
 */
function measureFelt(host) {
  const felt = host?.querySelector?.('.sueca-felt');
  const w = Number(felt?.clientWidth);
  const h = Number(felt?.clientHeight);
  return Number.isFinite(w) && Number.isFinite(h) && w > 0 && h > 0 ? { w, h } : null;
}

/**
 * @param {{doc: Document, host: Element, client: import('./core.mjs').ProtocolClient, T: Function}} ctx
 * @returns {{render: () => void, refit: () => void, attach: () => () => void}}
 */
export function mountSuecaTable(ctx) {
  const C = { ...ctx };
  const model = {
    ...buildModel(C.client),
    interstitialKey: null,
    scoresheetRows: [],
    gameOver: null,
    rematchPrompt: null,
    rematchAnswered: false,
    pulseSeat: null,
    helpOpen: false,
    furnitureOpen: null,
    watchedLastTrick: null,
    scoreNote: '',
    bottomMessage: null,
    statusDetail: '',
  };
  const receipts = createScoreReceipts();
  const flying = new Set();
  receipts.observe(model.cardPoints, model.handIndex, model.finishedTricks); // baseline: a mount is never a receipt
  let disposed = false;
  let handNoticeTimer = null;
  let handNoticeReady = false;
  const returning = C.returning || createReturnStatus(C.client, render);

  const clock = createTableClock(C);
  const later = (fn, ms) => clock.later(() => { if (!disposed) fn(); }, ms);
  const clearLater = (id) => clock.cancel(id);

  const reduced = () => Boolean(C.doc?.body?.classList?.contains('motion-on'));
  let syncingPrompt = false;
  const messages = createTurnMessages({
    later, clearLater, reduced,
    changed: () => {
      if (syncingPrompt) return;
      syncMessage();
      render();
    },
  });
  /** Only the viewer or a connected human is ever prompted; bots and unknown actors never. */
  function promptSeat() {
    const seat = model.activeSeat;
    if (!Number.isInteger(seat)) return null;
    if (seat === model.viewer) return seat;
    const row = model.seats.find((r) => Number(r?.i) === seat);
    return row && row.conn === 'human' ? seat : null;
  }
  function syncMessage() {
    const cur = messages.current;
    model.bottomMessage = cur ? { ...cur, you: cur.seat === model.viewer } : null;
  }
  const motion = collectionTableMotion({ ...C, game: 'sueca', render, later, clearLater,
    flight: suecaFlightSpec, animationClock: tableClock(C.client) });
  motion.sync(model.plays, C.client.lastState?.hand_index);
  messages.turn(promptSeat()); // a mount/reconnect prompt is derived, never replayed as a "played" line
  syncMessage();
  const stopReceipts = () => { for (const f of [...flying]) f.cancel(); flying.clear(); };
  const syncState = () => {
    const next = buildModel(C.client);
    if (tableClock(C.client) && next.handIndex !== model.handIndex) {
      stopReceipts();
      receipts.reset();
      model.scoreNote = '';
    }
    Object.assign(model, next);
    if (tableClock(C.client)) {
      model.scoresheetRows = C.client.handHistory || [];
      const totals = model.scoresheetRows.at(-1)?.risks_total;
      const known = Array.isArray(totals) && totals.length === 2 && totals.every(Number.isFinite);
      const winners = known && totals[0] !== totals[1] ? (totals[0] > totals[1] ? [0, 2] : [1, 3]) : [];
      model.gameOver = model.phase === 'match_end' ? { winners } : null;
      model.rematchPrompt = null;
      model.interstitialKey = null;
    }
    // This snapshot's caller renders after both the prompt and score are ready.
    syncingPrompt = true;
    try {
      messages.turn(promptSeat());
    } finally {
      syncingPrompt = false;
    }
    syncMessage();
    motion.sync(model.plays, C.client.lastState?.hand_index);
    // Authoritative totals are already in the model; this only derives visual receipts.
    return receipts.observe(model.cardPoints, model.handIndex, model.finishedTricks);
  };
  /** Start positive receipt flights against the settled DOM (none when reduced). */
  function flyReceipts(list) {
    if (!list.length || reduced()) return;
    for (const receipt of list) {
      let flight;
      flight = flyReceipt({ doc: C.doc, host: C.host, later, clearLater,
        onDone: () => flying.delete(flight) }, receipt);
      if (!flight) continue;
      tableClock(C.client)?.track(flight.animation);
      flying.add(flight);
    }
  }

  function sameFelt(box) {
    // Retain the released portrait rounding tolerance. Short landscape uses
    // every measured pixel so even a one-pixel overshoot must be corrected.
    const win = C.doc?.defaultView;
    const tolerance = landscapeLayout(win?.innerWidth, win?.innerHeight) ? 0 : 1;
    return C.feltBox && Math.abs(box.w - C.feltBox.w) <= tolerance && Math.abs(box.h - C.feltBox.h) <= tolerance;
  }

  function render() {
    if (model.interstitialKey && (model.gameOver || model.rematchPrompt) && handNoticeReady) {
      // Projection can settle an in-flight collection when reduced motion is enabled.
      motion.project(model);
      if (!motion.settling) model.interstitialKey = null;
    }
    C.host.classList.add('table-surface', 'sueca-table-surface');
    if (C.client.open === false) C.host.setAttribute('data-transport-down', '');
    C.returnMarkup = returning.markup(C.T);
    motion.patch(markup(motion.project(model), C));
    // Real felt box (flex-sized by the page) replaces the first-paint estimate;
    // one corrective repaint at most per render, never a loop.
    const box = measureFelt(C.host);
    if (box && !sameFelt(box)) {
      C.feltBox = box;
      motion.patch(markup(motion.project(model), C));
    }
    placeChooser(C.host);
    disableTransportControls(C.host);
    motion.afterRender();
    C.afterRender?.();
  }

  /** Open/close the local rules overlay (no wire traffic) and manage focus. */
  function setHelp(open) {
    if (model.helpOpen === open) return;
    model.helpOpen = open;
    if (open) model.furnitureOpen = null;
    render();
    const target = open ? C.host.querySelector('.sueca-help-sheet [data-act="close-help"]')
      : C.host.querySelector('[data-act="help"]');
    if (target && typeof target.focus === 'function') target.focus();
  }

  function onKey(ev) {
    const status = ev?.target?.closest?.('.sueca-bottom-msg[data-act="status-detail"]');
    if (status && status === C.host.querySelector('.sueca-bottom-msg') && (ev.key === 'Enter' || ev.key === ' ')) {
      ev.preventDefault();
      setStatusDetail(String(status.dataset.text || ''));
      return;
    }
    const seat = ev?.target?.closest?.('[data-act="seat-info"]');
    if (seat && C.host.contains(seat) && (ev.key === 'Enter' || ev.key === ' ')) {
      ev.preventDefault();
      showIdentityDetail(C.host, C.doc, seat);
      return;
    }
    if (ev && ev.key === 'Escape' && model.helpOpen) setHelp(false);
    else if (ev && ev.key === 'Escape' && model.statusDetail) setStatusDetail('');
    else if (ev && ev.key === 'Escape' && model.furnitureOpen) setFurniture(null);
  }

  /** Open/close the small-screen furniture popover (local only) and keep focus on its icon. */
  function setFurniture(kind) {
    const prev = model.furnitureOpen;
    model.furnitureOpen = kind;
    render();
    const which = kind || prev;
    const target = which ? C.host.querySelector(`[data-furniture-icon="${which}"]`) : null;
    if (target && typeof target.focus === 'function') target.focus();
  }

  function setStatusDetail(text) {
    model.statusDetail = text;
    render();
    C.host.querySelector(text ? '[data-act="close-status"]' : '[data-act="status-detail"]')?.focus?.();
  }

  function onClick(ev) {
    const status = ev.target?.closest?.('.sueca-bottom-status');
    if (status && status === C.host.querySelector('.sueca-bottom-status')) {
      const text = status.querySelector('.sueca-bottom-msg')?.dataset.text;
      if (text) setStatusDetail(String(text));
      return;
    }
    const el = ev.target && ev.target.closest ? ev.target.closest('[data-act]') : null;
    if (!el || el.disabled || transportActionBlocked(C.host, el)) return;
    const act = el.dataset.act;
    if (act === 'status-detail' || act === 'close-status') { setStatusDetail(act === 'status-detail' ? String(el.dataset.text || '') : ''); return; }
    if (act === 'seat-info') { showIdentityDetail(C.host, C.doc, el); return; }
    if (act === 'help' || act === 'close-help') {
      setHelp(act === 'help');
      return;
    }
    if (act === 'furniture') {
      const kind = String(el.dataset.furnitureIcon || '');
      if (kind === 'trick' || kind === 'score') setFurniture(model.furnitureOpen === kind ? null : kind);
      return;
    }
    // `leave` is deliberately not handled: the shell's delegated handler owns it.
    if (act === 'trump-choice') {
      const choice = String(el.dataset.choice || '');
      if (!choiceAllowed(model, choice)) return;
      C.client.action({ trump_choice: choice });
      return;
    }
    if (act === 'play') {
      const card = String(el.dataset.card || '');
      if (!model.legal.has(card)) return;
      C.client.action({ play: card });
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

  function refit() {
    if (disposed) return;
    const box = measureFelt(C.host);
    if (box && sameFelt(box)) {
      placeChooser(C.host);
      return;
    }
    motion.cancelFlights();
    stopReceipts();
    C.feltBox = box;
    render();
  }

  function attach() {
    const off = [returning.attach(render)];
    const on = (type, fn) => off.push(C.client.on(type, fn));
    const refresh = () => {
      const list = syncState();
      for (const receipt of list) model.scoreNote = receiptAnnouncement(receipt, model.viewer, C.T);
      render();
      flyReceipts(list);
    };

    on('reset', () => {
      stopReceipts();
      receipts.reset();
      model.scoreNote = '';
    });
    on('state', () => {
      if (C.client.open !== false) C.host.removeAttribute?.('data-transport-down');
      refresh();
    });
    on('room', () => refresh());
    on('seat_state', () => refresh());
    on('seat_rescued', (msg) => {
      refresh();
      flashSeatRescue(C, 'sueca', msg?.seat, later);
    });
    const disconnect = () => {
      C.host.setAttribute('data-transport-down', '');
      motion.disconnect();
      messages.reset();
      syncMessage();
      receipts.reset();
      stopReceipts();
      render();
    };
    on('close', disconnect);
    on('socket_error', disconnect);
    on('trick_played', (msg) => {
      if (!tableClock(C.client)) cardSound.playCardLand({ delayMs: reduced() ? 0 : 420 });
      model.interstitialKey = null;
      const seat = num(msg?.seat, -1);
      const card = String(msg?.card || '');
      model.plays[seat] = card;
      motion.play(seat, card);
      const row = model.seats.find((r) => Number(r?.i) === seat);
      if (row && row.conn === 'bot' && seat !== model.viewer) {
        messages.played(seat, card, model.handIndex);
        syncMessage();
      }
      render();
    });
    on('trick_won', (msg) => {
      const winner = num(msg?.seat, -1);
      const cross = C.host.querySelector?.('.sueca-trick')?.getBoundingClientRect?.();
      receipts.won(winner, cross && cross.width > 0 && cross.height > 0
        ? { left: cross.left, top: cross.top, width: cross.width, height: cross.height } : null);
      motion.win(winner, model.plays);
      // Remember only a trick this client watched complete (four plays).
      const watched = Object.entries(model.plays).map(([seat, card]) => ({ seat: num(seat, -1), card }));
      if (watched.length === 4) model.watchedLastTrick = { plays: watched, winner: num(msg?.seat, -1) };
      model.plays = {};
      render();
    });
    on('hand_started', () => {
      if (!tableClock(C.client)) cardSound.playCardDeal();
      clearLater(handNoticeTimer);
      handNoticeTimer = null;
      handNoticeReady = false;
      messages.resetHand();
      motion.reset();
      receipts.reset();
      stopReceipts();
      model.scoreNote = '';
      model.watchedLastTrick = null;
      model.interstitialKey = null;
      model.gameOver = null;
      model.rematchPrompt = null;
      model.rematchAnswered = false;
      refresh();
    });
    on('hand_ended', () => {
      model.interstitialKey = 'sueca.hand_ended';
      handNoticeReady = false;
      clearLater(handNoticeTimer);
      handNoticeTimer = later(() => { handNoticeTimer = null; handNoticeReady = true; render(); }, 1500);
      render();
    });
    off.push(observeSuecaScores(C.client, (rows) => {
      model.scoresheetRows = rows;
      render();
    }));
    // Only the current prefix is exposed; never request future archive scores.
    if (tableClock(C.client)) {
      syncState();
      render();
    }
    on('game_over', (msg) => {
      model.gameOver = msg || null;
      render();
    });
    on('rematch_prompt', (msg) => {
      model.rematchPrompt = msg || null;
      model.rematchAnswered = false;
      render();
    });

    // Geometry follows the real felt box: re-fit on viewport changes (one repaint, no loop).
    if (!C.coordinated) C.doc?.defaultView?.addEventListener?.('resize', refit);
    C.host.addEventListener('click', onClick);
    C.doc?.addEventListener?.('keydown', onKey);
    return () => {
      disposed = true;
      clearLater(handNoticeTimer);
      messages.dispose();
      clock.dispose();
      stopReceipts();
      C.doc?.defaultView?.removeEventListener?.('resize', refit);
      motion.reset();
      C.host.removeEventListener('click', onClick);
      C.doc?.removeEventListener?.('keydown', onKey);
      for (const fn of off) fn();
    };
  }

  render();
  return { render, attach, refit };
}

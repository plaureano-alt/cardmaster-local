// table.mjs — the generic table surface (design/table-v0.md, T1–T3) driven by
// protocol-v0 §4 `state` snapshots and events.
//
// What lives here:
//   · the oval felt with the frozen vertical budget (16 | fan 105 | 36 | your
//     box 54 | 36 | trick cross 217 | 36 | top seat group 124 | 16 = 640) and
//     the oval-clip panel insets (left/right 100, top 16) — all numbers come
//     from layout.mjs and are written as CSS custom properties, so styles.css
//     owns only colors/tokens;
//   · chrome OUTSIDE the felt: TL game+table+connection dot, TR scoresheet
//     button; settings are opened only from the app-bar gear. The BL menu /
//     bottom-center round status / BR how-to
//     row, and the how-to-play overlay (T3 BR);
//   · in-felt TL round-context box and in-felt TR live score table (ALL seats,
//     never a subset);
//   · seat groups (chip 140 fixed + face-down minis, no count badge), the
//     13-card fan of your hand, the trick cross with mirrored slots;
//   · the legal-move affordance: only codes in `state.legal` are clickable and
//     a card click sends action {"play":"<token>"}.
//
// No display string is ever invented: every visible text is a locale key
// (`data-t` / `data-tt`, resolved by shell.mjs `translate()`), and protocol
// values (cards, seats, bid codes, phases, room codes) are rendered as data.

import { seatRatingText, tableClock } from './local-features.mjs';
import { fitKingBadgeRows, fitKingPlayerBoxes, fitKingPlayedCards, kingLayoutCache, kingPlayedEnvelope } from './king-player-layout.mjs';
import { botLevelKey, botNameKey, chipIdentity } from './table-list.mjs';
import { kingDeviceViewport, kingPlayViewport, syncKingStage } from './stage-floor.mjs';
import { measurePlayViewport } from './play-viewport.mjs';
import { compactFan } from './phone-fan.mjs';
import { contractModel, contractBadgeMarkup, contractBoxMarkup } from './kinghud.mjs';
import { createKingTurnMessages } from './king-turn-message.mjs';
import { emptyTrickMemory, foldLastTrick } from './last-trick.mjs';
import { mountFurnitureHold } from './furniture-hold.mjs';
import { compute as computeTrickPoints, changedScores, scoreRowTargets, scoreValue } from './score-flight.mjs';
import { seatIdentitySVG } from './seat-icons.mjs';
import { cardArtStyle } from './card-art.mjs';
import { cardSound } from './card-sound.mjs';
import { assetVersion, gitSha } from './core.mjs';
import {
  BANDS,
  CARD,
  CHIP,
  FELT_MAX,
  FELT_REF,
  FELT_INSET,
  FURNITURE,
  fitFurniture,
  furniturePanelHeight,
  centreTrickGrow,
  TABLET_REF,
  MINI,
  OVAL,
  SUIT_GLYPHS,
  TIERS,
  bandGeometry,
  bandOffsets,
  cardAt,
  kingCardSortKey,
  parseCard,
  fanLayout,
  feltVars,
  fitScale,
  isShortBox,
  layoutTier,
  measuredChrome,
  PHONE_REF,
  PLAY_CHROME,
  phoneCrossHeight,
  phoneRefFor,
  phoneVarScale,
  playChromeHeight,
  shortVars,
  kingCompactLayout,
  trickGeometry,
  minClearInset,
  negativeTargets,
  panelCollisions,
  panelInsets,
  seatBand,
  slotForSeat,
  PHONE_PANEL_INSET,
  stackLayout,
  chipBox,
  trickCross,
  tricksPerHand,
} from './layout.mjs';
import { displayName, esc, translate } from './shell.mjs';
import { resolvePlayerIdentities, seatIndex } from './player-identity.mjs';
import { patchTable, flyCard, seatMotion } from './table-motion.mjs';
import { trickPresentation, afterAnimations } from './trick-presentation.mjs';
import { stateAnnouncement } from './state-announcement.mjs';
import { disableTransportControls, transportActionBlocked } from './transport-controls.mjs';
import { createReturnStatus } from './return-status.mjs';
import { watchHandOverlay } from './hand-overlay.mjs';
import { emoteKey, foldEmote, emoteBarMarkup, emoteFeedMarkup, scoreCellChanged } from './emotes.mjs';

/** Rule catalog of the King help panel (table-v0 T3 BR, i18n keys only). */
export const HELP_RULES = ['help.r1', 'help.r2', 'help.r3', 'help.r4'];

/**
 * The six fixed negative contracts, in round order (rules-king-v1: rounds
 * 1-6 are dealt with the contract already chosen — no auction).  A snapshot
 * or `hand_started` frame carrying one of these codes means the round opens
 * straight in playing; the wire code is data, its label a `rule.*` locale
 * key from negativeTargets().
 */
export const NEGATIVE_CONTRACTS = Object.freeze([
  'no_tricks', 'no_hearts', 'no_queens',
  'no_kings_jacks', 'no_king_of_hearts', 'last_two_tricks',
]);

/**
 * Current round's frozen catalog keys; the wire hand index is zero-based.
 * @param {Record<string, unknown>} view normalized table view
 * @returns {{label: string, cost: string, params: object|null}|null}
 */
function roundExplanation(view) {
  const index = view.handIndex;
  const scheduled = Number.isInteger(index) && index >= 0 && index < 10;
  const contract = scheduled ? NEGATIVE_CONTRACTS[index] : view.contract;
  const suffix = isNegativeContract(contract) ? {
    no_tricks: 'no_tricks', no_hearts: 'no_hearts', no_queens: 'no_queens',
    no_kings_jacks: 'no_kings_jacks', no_king_of_hearts: 'no_king_hearts',
    last_two_tricks: 'last_two',
  }[contract] : null;
  if (suffix) return { label: `rule.${suffix}`, cost: `ctx.cost.${suffix}`, params: null };
  if (scheduled || view.phase === 'auction' || String(view.kind || '').startsWith('festa') || view.contract) {
    return {
      label: 'ctx.party', cost: 'ctx.cost.festa',
      params: { a: scheduled ? index - 5 : view.partyIndex || 1, b: view.partiesTotal || 4 },
    };
  }
  // Older snapshots may carry only a rule anchor. Resolve it through the
  // same known-rule catalog so an unknown anchor never invents a locale key.
  const rule = ruleKeyFor(view.ruleKey) || ruleKeyFor(view.ruleAnchor);
  return rule ? { label: rule, cost: rule.replace('rule.', 'ctx.cost.'), params: null } : null;
}

/**
 * Render one round's cost and shared play rules without duplicating catalog prose.
 * @param {Record<string, unknown>} view normalized table view
 * @returns {string}
 */
function roundExplainerMarkup(view) {
  const round = roundExplanation(view);
  if (!round) return '';
  const heading = `<b class="round-contract" data-t="${round.label}"`
    + (round.params ? ` data-p='${esc(JSON.stringify(round.params))}'` : '') + '></b>';
  return '<div class="round-explainer">' + heading
    + `<div class="round-cost" data-t="${round.cost}"></div>`
    + '<div data-t="ctx.rule.follow_suit"></div>'
    + '<div data-t="ctx.rule.winner_leads"></div></div>';
}

/** @param {unknown} code @returns {boolean} */
export function isNegativeContract(code) {
  return NEGATIVE_CONTRACTS.includes(String(code || ''));
}

/**
 * P3y browser-verify: the felt vars consumed INSIDE a calc() multiplication
 * (styles.css `calc(960px * var(--fs))`, table.mjs `calc(var(--tt) * 1px)`)
 * must be serialized UNITLESS; every other geometry var is used as a direct
 * length and keeps its px. Mixing them up makes the calc invalid and the
 * declaration falls back — the felt collapsed and the table was unclickable.
 */
export const UNITLESS_VARS = new Set(['fs', 'tt', 'sg', 'si', 'yb']);

/** In-felt panel padding, copied from the frozen mockup `.ifbox` (T3). */
export const CTX_PAD_Y = 10;
export const CTX_PAD_X = 12;

/**
 * fill-ux-v0 F1 (Lane A): the roster conn chip is a locale key, never a
 * hardcoded word (D2/D3). Only `bot` means bot-controlled; `gone` is vacant
 * (#206 ruling A / #240), with its own PT/EN label in `seat.vacant`.
 * `disconnected` gets no chip: the dimmed row is the whole state signal, and
 * the grace countdown is hidden in v1 (D4).
 */
export const CONN_CHIP_KEYS = Object.freeze({
  bot: 'seat.bot',
  gone: 'seat.vacant',
});

/** fill-ux-v0 F1: the rescue flash is 1.5s (2 pulse cycles). */
export const RESCUE_PULSE_MS = 1500;
/** settings-v0 S5 / fill-ux-v0: reduce-motion ⇒ one static outline, 2s. */
export const RESCUE_STATIC_MS = 2000;

/**
 * P4a (idle moments): how long the round-open banner stays up. It is a table
 * line, not a modal, so it is shorter than the suecaria notice (5s) and it
 * NEVER gates an action — the fan and the bid row stay live the whole time.
 */
export const ROUND_BANNER_MS = 2500;

/**
 * Gitea #52/#58 kept the winning card center-stage for ~1s; #78 (Paulo
 * 2026-11-22, D1) shortened the CENTRE lifetime: the centre cross must be
 * gone before the next lead lands, so the hold is now 350ms — collect ends
 * at wait+350+832 (≤2.0s worst case) and the server's trick settle backs
 * that up. The winning card stays readable in the corner 'last played' box,
 * which is the record of the trick (forensics: prod-defects2 timeline).
 */
export const TRICK_HOLD_MS = 350;

/** Gitea #61: the sum's brief emphasis before its D18-paced flight. */
export const SCORE_SUM_PULSE_MS = 500;

/** Timeout rescue keeps the bearer; only leave or a server refusal is terminal. */
export const STRIP_KEYS = Object.freeze({
  disconnected: Object.freeze({ text: 'return.reconnecting', action: 'round.resume' }),
  rescued: Object.freeze({ text: 'return.reconnecting', action: 'round.resume' }),
  restored: Object.freeze({ text: 'return.restored', action: null }),
  expired: Object.freeze({ text: 'return.expired', action: null }),
  left: Object.freeze({ text: 'return.left', action: null }),
});

/**
 * P4a: the banner copy of a dealt round — `round.banner`, numbered 1-based for
 * humans exactly like the ctx.hand line (the wire index is 0-based).
 * @param {Record<string, unknown>} view
 * @returns {{key: string, params: {a: number, b: number}}|null}
 */
export function roundBannerParams(view) {
  const idx = Number(view && view.handIndex);
  if (!Number.isFinite(idx) || idx < 0) return null;
  const total = Number(view && view.handsTotal);
  return { key: 'round.banner', params: { a: idx + 1, b: Number.isFinite(total) ? total : 10 } };
}

/**
 * P4a: the strip's locale payload (HARD COPY RULE: keys, never prose).
 * @param {Record<string, unknown>|null|undefined} drop the folded view.drop
 * @returns {{key: string, action: string|null, terminal: boolean}|null}
 */
export function stripKeys(drop) {
  if (!drop || typeof drop !== 'object') return null;
  const state = drop.state === 'rescued' && drop.reason === 'left' ? 'left' : String(drop.state || '');
  const spec = STRIP_KEYS[state];
  if (!spec) return null;
  return { key: spec.text, action: spec.action, terminal: state === 'expired' || state === 'left' };
}

/**
 * P4a idle-moment zones inside the frozen vertical budget (T1/T2). Both sit
 * in a GAP band, so neither ever covers the hand fan or the trick slots:
 *   · banner — the 36px gap between the top seat group and the trick cross;
 *   · strip  — the 36px gap between your seat box and the fan (the fan's own
 *     band starts exactly where the strip ends).
 * Widths stay inside the oval clip at those heights (table-v0 oval rule).
 * @param {number} [height] felt height in px (scales proportionally)
 * @returns {{banner:{top:number,height:number,bottom:number,maxWidth:number},
 *            strip:{top:number,height:number,bottom:number,maxWidth:number}}}
 */
export function idleZones(height = FELT_REF.height) {
  const o = bandOffsets(height);
  const gap = BANDS.gap * (height / FELT_REF.height);
  return {
    banner: { top: o.topGroupBottom, height: gap, bottom: o.crossTop, maxWidth: maxWidthAt(o.topGroupBottom, height) },
    strip: { top: o.yourBoxBottom, height: gap, bottom: o.fanTop, maxWidth: maxWidthAt(o.yourBoxBottom, height) },
  };
}

/**
 * P4a: the widest centered box that still fits the oval clip at a given depth
 * (the table-v0 oval rule the in-felt panels obey): solving the ellipse for x
 * gives the half-width, and the box never crosses the frozen side inset.
 * @param {number} top distance from the felt's top edge, in ref px
 * @param {number} [height] felt height in px (scales proportionally)
 * @returns {number} max width in px
 */
export function maxWidthAt(top, height = FELT_REF.height) {
  const k = height / FELT_REF.height;
  const H = FELT_REF.height * k;
  const bandTop = top * k;
  const bandBottom = bandTop + BANDS.gap * k;
  // Deepest bite of the four corner arcs across the band's vertical extent:
  // layout's `minClearInset` is exactly that inset for one arc, measured from
  // that arc's own end, so the bottom arcs are read from the felt's bottom up.
  let inset = 0;
  for (const edge of [bandTop, bandBottom]) {
    inset = Math.max(inset, minClearInset(edge, OVAL), minClearInset(H - edge, OVAL));
  }
  return Math.max(0, Math.min(FELT_REF.width * k - 2 * inset, 520 * k));
}

/**
 * @param {string} conn a §4 `room.seats[].conn` value (human|bot|gone)
 * @returns {string|null} the locale key of the row's conn chip, null for none
 */
export function connChipKey(conn) {
  return CONN_CHIP_KEYS[String(conn || '')] || null;
}

/**
 * @param {string} conn a §4 `room.seats[].conn` value
 * @returns {boolean} true ⇒ the row renders dimmed (55% opacity, styles.css)
 */
export function connDimmed(conn) {
  const c = String(conn || '');
  return c === 'disconnected' || c === 'gone';
}

/**
 * Anchor a `state.rule_anchor` protocol code onto the help catalog (table-v0
 * BR: "anchored/focused on the rule relevant to the current round state").
 * Pure data mapping — the wire code is locale-neutral, the label a locale key.
 * @param {string|null|undefined} anchor e.g. 'rule.negative.no_queens'
 * @param {boolean} [leading] true when the viewer leads the current trick
 * @returns {{key: string, params: Record<string, unknown>|null}}
 */
export function helpAnchor(anchor, leading = false) {
  const code = String(anchor || '');
  if (/auction/.test(code)) return { key: 'help.r4', params: null };
  if (/last_two/.test(code)) return { key: 'help.r2', params: null };
  if (leading) return { key: 'help.r1', params: null };
  if (/festa/.test(code)) return { key: 'help.r3', params: null };
  return { key: 'help.r2', params: null };
}

/** Search the bottom-right quadrant for a measured, clear furniture rectangle. */
export function contractBoxPosition(area, size, obstacles, inset = 16) {
  const right = area.w - inset - size.w;
  const bottom = area.h - inset - size.h;
  for (let y = bottom; y >= area.h / 2 - size.h; y -= 2) {
    for (let x = right; x >= area.w / 2; x -= 2) {
      // Include the felt border and fractional CSS measurement rounding.
      if (obstacles.every((r) => x + size.w + 9 <= r.x || x >= r.x + r.w + 9
        || y + size.h + 9 <= r.y || y >= r.y + r.h + 9)) return { x, y };
    }
  }
  return null;
}

/**
 * The round-context lines of the in-felt TL box (table-v0 T3 / king-hud K4),
 * as locale keys + params. Negative mão ⇒ no trump line (oracle rule).
 * @param {Record<string, unknown>} view normalized table view
 * @returns {Array<{key: string, params: Record<string, unknown>|null, emphasis: string}>}
 */
export function ctxLines(view) {
  const lines = [];
  const hands = view.handsTotal || 10;
  // The wire hand index is 0-based; the round line is 1-based for humans.
  if (view.handIndex !== null && view.handIndex !== undefined) {
    lines.push({ key: 'ctx.hand', params: { a: Number(view.handIndex) + 1, b: hands }, emphasis: 'b' });
  }
  if (String(view.kind || '').startsWith('festa') || view.phase === 'auction') {
    if (view.partyIndex) {
      lines.push({
        key: 'ctx.party',
        params: { a: view.partyIndex, b: view.partiesTotal || 4 },
        emphasis: 'accent',
      });
    }
    if (view.phase === 'auction') lines.push({ key: 'ctx.auction', params: null, emphasis: 'b' });
    const hasBox = Boolean(contractBoxMarkup(view.contractBadge, view.seatName));
    if (view.contract && !hasBox) {
      lines.push({ key: 'ctx.contract', params: { b: view.contract }, emphasis: 'b' });
    }
    // K4: the trump line only ever exists in a mão de leilão with a declared trump.
    if (view.trump && !hasBox) {
      lines.push({ key: 'ctx.trump', params: { s: suitGlyph(view.trump) }, emphasis: 'trump' });
    }

  } else {
    const round = roundExplanation(view);
    const rule = round?.label.startsWith('rule.') ? round.label : ruleKeyFor(view.ruleKey);
    if (rule) lines.push({ key: rule, params: null, emphasis: '' });
  }
  if (view.phase === 'playing') {
    lines.push({
      key: 'ctx.trick',
      params: { a: view.trickNumber || 1, b: view.tricksTotal || tricksPerHand() },
      emphasis: '',
    });
  }
  return lines;
}

/**
 * Suit letter → display glyph (data, not prose).
 * @param {string|null|undefined} suit 'S' | 'H' | 'D' | 'C'
 * @returns {string}
 */
export function suitGlyph(suit) {
  return SUIT_GLYPHS[String(suit || '').toUpperCase().slice(0, 1)] || '';
}

/**
 * The bottom-center round-status line (table-v0 T3).
 * @param {Record<string, unknown>} view
 * @returns {{key: string, params: Record<string, unknown>|null, mine: boolean}}
 */
export function statusLine(view) {
  if (view.phase === 'hand_end' && view.nextHand) {
    const next = view.nextHand;
    if (next.auction) return { key: 'status.next_auction', params: null, mine: false };
    const owner = view.roster?.find((row) => Number(row.i) === next.owner);
    const name = owner?.conn !== 'gone' && typeof owner?.name === 'string' ? owner.name.trim() : '';
    return name
      ? { key: 'status.next_hand_owner', params: { who: name }, mine: false }
      : { key: 'status.next_hand', params: null, mine: false };
  }
  if (view.phase === 'auction') {
    // #68: with no standing answer the {who2}/{b} slots degrade to em-dashes
    // and the sentence reads "owns the party — — just answered —". Until the
    // first bid lands there IS no answer to report, so use a dedicated key.
    if (!view.currentBid) {
      return { key: 'status.auction_open', params: { who: view.beneficiadoName || '—' }, mine: view.yourTurn };
    }
    // A directed snapshot mid-auction clears the event fold, and §4 AuctionInfo
    // carries current_bid but no last bidder (witnessed king-fix1 h9): the bid
    // stands, the answerer is simply not knowable from here — say exactly that.
    if (!view.bidderName) {
      return { key: 'status.auction_standing', params: { who: view.beneficiadoName || '—', b: view.currentBid }, mine: view.yourTurn };
    }
    return {
      key: 'status.auction',
      params: { who: view.beneficiadoName || '—', who2: view.bidderName, b: view.currentBid },
      mine: view.yourTurn,
    };
  }
  if (view.phase !== 'playing') return { key: 'status.playing', params: null, mine: false };
  if (view.canPlay) return { key: 'status.your_turn', params: null, mine: true };
  // P4b: the trick that just finished has a winner (the tricks_won diff) and
  // it is not my turn to speak — surface it through the seeded status.won /
  // status.won_trump keys. The concise my-turn message takes priority.
  if (view.wonPop && view.wonPop.seat !== view.you && !view.canPlay) {
    const trumpWin = Boolean(view.trump) && view.lastTrickTrump;
    return {
      key: trumpWin ? 'status.won_trump' : 'status.won',
      params: trumpWin
        ? { who: view.seatName(view.wonPop.seat), i: view.wonPop.trick || view.trickNumber || 1, s: suitGlyph(view.trump) }
        : { who: view.seatName(view.wonPop.seat), i: view.wonPop.trick || view.trickNumber || 1 },
      mine: false,
    };
  }
  if (view.lastTrickWinner !== null && view.lastTrickWinner === view.you) {
    return {
      key: 'status.won_lead',
      params: { a: (view.trickNumber || 1) - 1, b: view.trickNumber || 1 },
      mine: true,
    };
  }
  if (view.lastTrickWinner !== null && view.lastTrickTrump) {
    return {
      key: 'status.won_trump',
      params: {
        who: view.seatName(view.lastTrickWinner),
        i: view.lastTrickNumber || view.trickNumber || 1,
        s: suitGlyph(view.trump),
      },
      mine: false,
    };
  }
  // Pure legacy helper fallback; mounted King play uses the turn lifecycle.
  return { key: 'status.watch', params: null, mine: false };
}

/**
 * P4a: the connection-drop state of MY OWN seat, folded from the §4 seat
 * frames. `null` = nothing to say; `disconnected` = the seat is in its grace
 * window and `resume` still works (§2); `rescued` = a bot took the seat.
 * A timeout preserves the bearer and return path; only explicit leave or an
 * authoritative resume refusal is terminal.
 * @param {Record<string, unknown>} ev a `seat_state` / `seat_rescued` frame
 * @param {number} you my seat index
 * @returns {{seat:number, state:string, reason:string}|null} null when the
 *          frame speaks about another seat
 */
export function dropState(ev, you) {
  if (!ev || typeof ev !== 'object') return null;
  const seat = numberOr(ev.seat, -1);
  if (seat !== you) return null;
  if (String(ev.t) === 'seat_rescued') {
    return { seat, state: 'rescued', reason: String(ev.reason || '') };
  }
  const state = String(ev.state || '');
  if (state === 'disconnected') return { seat, state, reason: '' };
  if (state === 'connected') return { cleared: true };
  return null;
}

/**
 * P4a: a drop the mount observed on its OWN TRANSPORT (the socket went down
 * before the server's `seat_state` frame could arrive — the suecaria lesson is
 * that idle players must see a plain banner, not silence). Same shape as the
 * folded event, so the strip renders from either source; it is the SEED the
 * `seat_state` frames then refine or clear.
 * @param {unknown} raw
 * @returns {{seat:number, state:string, reason:string}|null}
 */
function transportDrop(raw) {
  if (!raw || typeof raw !== 'object') return null;
  const src = /** @type {Record<string, unknown>} */ (raw);
  const state = String(src.state || '');
  if (state !== 'disconnected' && state !== 'rescued') return null;
  return { seat: numberOr(src.seat, -1), state, reason: String(src.reason || '') };
}

/**
 * P4a: the third drop source — the §4 room roster. A snapshot that arrives
 * while MY seat is already `disconnected` (the socket died, the grace window is
 * open, no `seat_state` frame ever reached us) must still speak the strip: the
 * felt never answers with silence. A `gone` row is NOT folded — §2 closed that
 * seat and the shell chrome routes the player out.
 * @param {Array<{i?: number, conn?: string}>|null|undefined} roster
 * @param {number} you my seat index
 * @returns {{seat:number, state:string, reason:string}|null}
 */
function rosterDrop(roster, you) {
  if (!Array.isArray(roster)) return null;
  const row = roster.find((s) => Number(s && s.i) === you);
  if (!row || String(row.conn || '') !== 'disconnected') return null;
  return { seat: you, state: 'disconnected', reason: 'roster' };
}

/**
 * #68 helper: seat name of the most recent real bid in the auction history
 * (pass rows are skipped — they mark exits, not answers).
 * @param {Array<{seat:number, bid?:string, passed?:boolean}>} history
 * @param {unknown[]} roster
 * @param {number} you
 * @returns {string|null}
 */
function lastBidderOf(history, roster, you, T, seats, replay) {
  for (let i = history.length - 1; i >= 0; i -= 1) {
    const row = history[i];
    if (row && !row.passed && row.bid) return nameOf(roster, row.seat, you, T, seats, replay);
  }
  return null;
}

/**
 * Fold the §4 authority snapshot plus the incremental events into one plain
 * view model. Pure (no DOM): the renderers below only turn it into markup, and
 * the tests drive a whole hand through it.
 * @param {{state?: Record<string, unknown>|null, you?: number|null, seats?: number,
 *          roster?: Array<{i?: number, conn?: string, name?: string}>,
 *          events?: Array<Record<string, unknown>>, handsTotal?: number,
 *          names?: Record<number, string>, contract?: string|null, trump?: string|null,
 *          handIndex?: number|null, trickNumber?: number|null, sheet?: Record<string, unknown>|null}} [input]
 * @returns {Record<string, unknown>}
 */
export function buildView(input = {}) {
  const st = input.state || {};
  const seats = input.seats || 4;
  const you = numberOr(st.you, numberOr(input.you, 0));
  const legal = normalizeLegal(st.legal);
  const rawLegal = st.legal && typeof st.legal === 'object' ? /** @type {Record<string, unknown>} */ (st.legal) : {};
  const declaring = Boolean(st.declaration_seat != null
    || (Array.isArray(rawLegal.declare) && rawLegal.declare.length)
    || (Array.isArray(rawLegal.set_trump) && rawLegal.set_trump.length));
  const trick = st.trick && typeof st.trick === 'object' ? /** @type {Record<string, unknown>} */ (st.trick) : null;
  const auction = st.auction && typeof st.auction === 'object'
    ? /** @type {Record<string, unknown>} */ (st.auction)
    : null;
  const events = Array.isArray(input.events) ? input.events : [];
  // next_dono is the next beneficiary, NOT the auction winner/opening leader.
  // Only fixed-contract hands have a decided opener before the next deal.
  const boundary = events.findLast((event) => ['hand_over', 'hand_started'].includes(event?.t));
  const over = boundary?.t === 'hand_over' ? boundary : null;
  const nextHand = over && Number(over.hand_no) > 0 && Number(over.hand_no) < 10 ? {
    // Lei A: a fixed-contract hand opens to the beneficiary's left.
    owner: Number.isInteger(over.next_dono) && over.next_dono >= 0 && over.next_dono < seats
      ? (over.next_dono + 1) % seats : null,
    auction: Number(over.hand_no) >= 6,
  } : null;

  /** @type {Record<number, {seat: number, card: string}>} */
  const plays = {};
  if (trick && Array.isArray(trick.plays)) {
    for (const p of trick.plays) {
      if (p && typeof p.seat === 'number' && p.card) plays[p.seat] = { seat: p.seat, card: String(p.card) };
    }
  }
  // v0.2: the snapshot numbers the trick (trick_number); the event fold may
  // still nudge it between snapshots, and input.trickNumber keeps the test
  // seam. A fold that only watched trick_started deltas froze at 1 — the
  // fold resets on every snapshot, and negatives never saw that delta.
  let trickNumber = numberOr(st.trick_number, numberOr(input.trickNumber, trick ? 1 : 0));
  let lastWinner = null;
  let lastTrump = false;
  let lastTrickNumber = null;
  let trump = input.trump || null;
  let contract = input.contract || null;
  let kind = input.kind || 'normal';
  // §4 v0.2: the snapshot names the hand's contract and trump, so a seat
  // that resumes mid-hand re-learns them without replaying any auction.
  // A fixed negative contract is NOT mão de leilão state: it shows through the
  // rule anchor line, never as a contract/trump line.
  if (!contract && isNegativeContract(st.contract)) contract = String(st.contract);
  else if (!contract && st.contract) contract = String(st.contract);
  if (!trump && st.trump) trump = String(st.trump).toUpperCase().slice(0, 1);
  if (contract && kind === 'normal' && !isNegativeContract(contract)) {
    kind = contract === 'frustrado' ? 'frustrado' : trump ? 'festa_up' : 'festa_down';
  }
  let handIndex = numberOr(input.handIndex, numberOr(st.hand_index, numberOr(st.index, null)));
  let target = input.target ?? null;
  let ruleKey = ruleKeyFor(st.rule_anchor);
  let bid = auction ? bidCode(auction.current_bid) : null;
  // Wire key `dono` is frozen for compatibility; pt-PT name: beneficiado.
  let beneficiado = auction ? numberOr(auction.dono, null) : null;
  let active = auction && Array.isArray(auction.active_bidders) ? auction.active_bidders.map((s) => Number(s)) : [];
  let passed = auction && Array.isArray(auction.active_bidders)
    ? Array.from({ length: seats }, (_, seat) => seat).filter(seat => seat !== beneficiado && !active.includes(seat)) : [];
  /** P4a: my own seat's drop/rescue state (null = no strip). Seeded from the
   *  mount's own transport observation and the roster's conn row; the §4
   *  `seat_state` / `seat_rescued` frames then refine or clear it. */
  let drop = transportDrop(input.drop) || rosterDrop(input.roster, you);
  /** P4b move notice: the freshest `trick_played` (null = nothing to show). */
  let notice = null;
  const hasSpeechSnapshot = Array.isArray(auction?.history);
  /** @type {Array<{seat: number, bid?: string, passed?: boolean, curto?: boolean, ultimatum?: boolean}>} */
  const history = hasSpeechSnapshot
    ? auction.history.map(({ seat, bid, passed, curto, ultimatum }) => ({
      seat, ...(bid ? { bid } : {}), ...(passed ? { passed: true } : {}),
      ...(curto ? { curto: true } : {}), ...(ultimatum ? { ultimatum: true } : {}),
    }))
    : bid && Number.isInteger(auction?.current_bidder) ? [{ seat: auction.current_bidder, bid }] : [];
  // Older snapshots only carry the standing bid and pending ultimatum.
  if (!hasSpeechSnapshot && auction?.eight_or_nulos_pending && Number.isInteger(beneficiado)) {
    history.push({ seat: beneficiado, curto: true, ultimatum: true });
  }
  let firstSpeechDelta = true;
  const addSpeech = (voice) => {
    const tail = history.at(-1);
    const repeated = hasSpeechSnapshot && firstSpeechDelta && tail
      && tail.seat === voice.seat && (tail.bid || '') === (voice.bid || '')
      && !!tail.passed === !!voice.passed && !!tail.curto === !!voice.curto
      && !!tail.ultimatum === !!voice.ultimatum;
    firstSpeechDelta = false;
    if (!repeated) history.push(voice);
  };
  let legalBids = legal.bid.slice();
  let canPass = legal.pass;
  let phase = String(st.phase || input.phase || 'lobby');
  const playedPenalties = new Set((Array.isArray(st.played_penalties) ? st.played_penalties : [])
    .filter((card) => isPlayedPenalty(contract, card)));
  // Current public trick is also useful for older/event-only transports.
  for (const play of Object.values(plays)) {
    if (isPlayedPenalty(contract, play.card)) playedPenalties.add(play.card);
  }

  for (const ev of events) {
    if (!ev || typeof ev.t !== 'string') continue;
    switch (ev.t) {
      case 'hand_over':
        phase = 'hand_end';
        break;
      case 'hand_started':
        handIndex = numberOr(ev.index, handIndex);
        kind = String(ev.kind || kind);
        target = ev.target ?? target;
        // A fixed negative round arrives WITH its contract; an auction
        // round arrives without one (the leilão is still to come).
        contract = isNegativeContract(ev.contract) ? String(ev.contract) : null;
        // Snapshots already carry the authoritative phase. Only infer it for
        // an event-only transition out of the previous hand.
        if (phase === 'hand_end') phase = contract ? 'playing' : 'auction';
        trump = null;
        trickNumber = 0;
        playedPenalties.clear();
        lastWinner = null;
        notice = null;
        break;
      case 'auction_state':
        beneficiado = numberOr(ev.dono, beneficiado);
        bid = bidCode(ev.current_bid) || bid;
        if (Array.isArray(ev.active_bidders)) active = ev.active_bidders.map((s) => Number(s));
        if (Array.isArray(ev.your_legal_bids)) legalBids = ev.your_legal_bids.map(String);
        phase = String(ev.phase || phase);
        break;
      case 'bid_placed':
        bid = String(ev.bid || bid);
        addSpeech({ seat: numberOr(ev.seat, 0), bid: String(ev.bid || '') });
        break;
      case 'bid_passed':
        passed = [...new Set([...passed, numberOr(ev.seat, 0)])];
        addSpeech({ seat: numberOr(ev.seat, 0), passed: true });
        break;
      case 'auction_curto':
      case 'auction_ultimatum':
        addSpeech({ seat: numberOr(ev.seat, 0), curto: true,
          ultimatum: ev.t === 'auction_ultimatum' });
        break;
      case 'auction_closed': {
        const closed = bidCode(ev.bid) || bid || contract;
        if (ev.contract) contract = String(ev.contract);
        else if (ev.buyer !== null && ev.buyer !== undefined) contract = closed || contract;
        kind = ev.frustrated ? 'frustrado' : ev.contract
          || (contract && String(contract).endsWith('-') ? 'festa_down' : 'festa_up');
        phase = 'playing';
        trickNumber = 1;
        break;
      }
      case 'trick_played': {
        const pseat = numberOr(ev.seat, 0);
        plays[pseat] = { seat: pseat, card: String(ev.card || '') };
        if (isPlayedPenalty(contract, ev.card)) playedPenalties.add(String(ev.card));
        trickNumber = Math.max(1, trickNumber);
        // P4b move notice: the FRESHEST play only — each new play replaces
        // the previous one (the felt shows one line, not a log).
        notice = { seat: pseat, card: String(ev.card || '') };
        break;
      }
      case 'trick_won':
        lastWinner = numberOr(ev.seat, null);
        lastTrickNumber = trickNumber;
        lastTrump = Boolean(ev.card && trump && suitOf(String(ev.card)) === String(trump).toUpperCase());
        trickNumber += 1;
        for (const k of Object.keys(plays)) delete plays[k];
        break;
      case 'scoresheet':
        break;
      case 'seat_state':
      case 'seat_rescued': {
        // P4a: only MY OWN seat speaks the strip. A `connected` seat_state (or
        // any fresh snapshot, which resets the delta stream) clears it.
        const folded = dropState(ev, you);
        if (folded && folded.cleared) drop = null;
        else if (folded) drop = folded;
        break;
      }
      default:
        break;
    }
  }

  const hand = Array.isArray(st.hand) ? st.hand.map(String) : [];
  const playable = new Set(legal.play.map(String));
  const tricksWon = st.tricks_won && typeof st.tricks_won === 'object'
    ? /** @type {Record<string, number>} */ (st.tricks_won)
    : {};
  // P4b trick-winner pop: the PREVIOUS snapshot's tricks_won (kept by the
  // createTable closure and passed as input.prevTricksWon) diffed against the
  // new one — the seat whose count increased won the trick that just finished.
  const wonPop = trickWinnerOf(input.prevTricksWon, tricksWon);
  const roster = normalizeRoster(input.roster, seats, you, input.names);
  const scores = st.scores && typeof st.scores === 'object' ? st.scores : null;
  const globals = scores ? Array.from({ length: seats }, (_, seat) => scoreValue(scores[seat]?.total)) : null;
  const running = scores ? Array.from({ length: seats }, (_, seat) => scoreValue(scores[seat]?.hand)) : null;

  return {
    phase,
    replay: Boolean(input.replay),
    declaring,
    playedPenalties: phase === 'playing' && !declaring ? [...playedPenalties] : [],
    nextHand,
    you,
    seats,
    roster,
    hand: hand.sort((a, b) => kingCardSortKey(a, trump) - kingCardSortKey(b, trump)),
    legal,
    playable,
    playableCount: playable.size,
    yourTurn: playable.size > 0 || legalBids.length > 0 || canPass,
    activePlaySeat: activePlaySeat(st, you),
    expectedSeat: expectedKingSeat(st, you),
    canPlay: playable.size > 0,
    led: trick ? numberOr(trick.lead, null) === you : true,
    trickLeader: trick ? numberOr(trick.lead, null) : null,
    trickWinner: trick ? numberOr(trick.winner, -1) : -1,
    plays,
    trickNumber,
    tricksTotal: tricksPerHand(),
    handsTotal: input.handsTotal || 10,
    partiesTotal: input.partiesTotal || 4,
    partyIndex: kind === 'normal' ? 0 : Math.max(1, (handIndex || 1) - 6),
    handIndex,
    kind,
    contract,
    contractBadge: contractModel(st, events, input.contractBadge || {}),
    lastTrick: input.lastTrick || events.reduce(foldLastTrick, emptyTrickMemory()).last,
    pendingLastTrick: input.pendingLastTrick === undefined
      ? events.reduce(foldLastTrick, emptyTrickMemory()).pending : input.pendingLastTrick,
    trump,
    target,
    ruleKey,
    ruleAnchor: String(st.rule_anchor || ''),
    tricksWon,
    globalScores: globals,
    handScores: running,
    completedHands: null,
    auction: { beneficiado, bid, active, legalBids, canPass, history, passed },
    currentBid: bid,
    beneficiado,
    // #68: "just answered" must name the last seat that actually BID — a
    // later pass is an exit, not an answer, and passes alone fake nothing.
    bidderName: lastBidderOf(history, roster, you, input.T, seats, input.replay),
    beneficiadoName: beneficiado !== null ? nameOf(roster, beneficiado, you, input.T, seats, input.replay) : null,
    drop,
    notice,
    wonPop,
    lastTrickWinner: lastWinner,
    lastTrickTrump: lastTrump,
    lastTrickNumber,
    seatCountOf: (seat) => {
      if (seat === you) return hand.length;
      // #73: every seat plays exactly one card per completed trick, whoever
      // wins it — and every completed trick adds exactly one win somewhere in
      // tricksWon. So the tricks already done are the SUM of the per-seat
      // wins; one seat's own wins say nothing about its cards. The old
      // (tricksPerHand - ownWins) arithmetic drew stacks that only emptied
      // for trick winners (prod frames ×8/×8/×12 at a settled thirteenth).
      let done = 0;
      for (const k of Object.keys(tricksWon)) done += Number(tricksWon[k] || 0) || 0;
      const played = plays[seat] ? 1 : 0;
      return Math.max(0, tricksPerHand() - done - played);
    },
    seatName: (seat) => nameOf(roster, seat, you, input.T, seats, input.replay),
  };
}

/**
 * P4b: a card token as DATA, not prose — rank + suit glyph (`'KC'` → `'K♣'`).
 * Delegates to layout.parseCard, so `10S` → `'10♠'` and an already-glyphed
 * token round-trips unchanged. Pure: the node pins call it with no DOM.
 * @param {string} token a wire card token (`KC`, `10S`, …)
 * @returns {string} rank + suit glyph
 */
export function cardLabel(token) {
  const parsed = parseCard(token);
  return `${parsed.rank}${parsed.glyph}`;
}

/**
 * P4b: the trick-winner diff — the snapshot's `tricks_won {seat:n}` map is the
 * authority, and the seat whose count INCREASED against the previous snapshot
 * won the trick that just finished.  Returns `null` when nothing increased
 * (same snapshot re-sent, a fresh hand, or a decrease after a scoresheet
 * correction): no winner, no pop.
 * @param {Record<string, number>|null} prev the previous snapshot's tricks_won
 * @param {Record<string, number>|null} next the new snapshot's tricks_won
 * @returns {{seat: number, trick: number}|null} winner seat + trick number
 *          (1-based: the count the winner reached)
 */
export function trickWinnerOf(prev, next) {
  const p = prev && typeof prev === 'object' ? prev : {};
  const n = next && typeof next === 'object' ? next : {};
  let winner = null;
  let best = 0;
  for (const key of Object.keys(n)) {
    const seat = Number(key);
    if (!Number.isFinite(seat)) continue;
    const now = Number(n[key]) || 0;
    const before = Number(p[key]) || 0;
    if (now > before && now > best) {
      winner = seat;
      best = now;
    }
  }
  return winner === null ? null : { seat: winner, trick: best };
}

/**
 * Normalize the King `state.legal` block (§6: {bid, pass, play}).
 * @param {unknown} raw
 * @returns {{bid: string[], pass: boolean, play: string[], codes: string[]}}
 */
export function normalizeLegal(raw) {
  const out = { bid: [], pass: false, play: [], codes: [] };
  if (Array.isArray(raw)) {
    out.play = raw.map(String);
    out.codes = raw.map(String);
    return out;
  }
  if (!raw || typeof raw !== 'object') return out;
  const src = /** @type {Record<string, unknown>} */ (raw);
  if (Array.isArray(src.bid)) out.bid = src.bid.map(String);
  if (Array.isArray(src.play)) out.play = src.play.map(String);
  out.pass = Boolean(src.pass);
  out.codes = [...out.bid, ...out.play];
  return out;
}

/**
 * @param {unknown} value
 * @param {number|null} [fallback]
 * @returns {number|null}
 */
function numberOr(value, fallback = null) {
  return typeof value === 'number' && Number.isFinite(value) ? value : fallback;
}

/**
 * `current_bid` arrives game-opaque: a code string, null, or an object.
 * @param {unknown} raw
 * @returns {string|null}
 */
export function bidCode(raw) {
  if (raw === null || raw === undefined) return null;
  if (typeof raw === 'string') return raw || null;
  if (typeof raw === 'object') {
    const obj = /** @type {Record<string, unknown>} */ (raw);
    const code = obj.code ?? obj.bid ?? obj.value;
    return code ? String(code) : null;
  }
  return String(raw);
}

/**
 * Suit letter of a card token (`KS` → 'S'); delegates to layout.parseCard.
 * @param {string} token
 * @returns {string}
 */
export function suitOf(token) {
  const raw = String(token || '').toUpperCase();
  const last = raw.slice(-1);
  return SUIT_GLYPHS[last] ? last : raw.replace(/[^CDHS]/g, '').slice(0, 1);
}

/**
 * `rule.*` wire anchor → the help catalog key (never a display string).
 * @param {unknown} anchor
 * @returns {string|null}
 */
export function ruleKeyFor(anchor) {
  const code = String(anchor || '');
  if (!code) return null;
  const known = negativeTargets().map((t) => t.key);
  const hit = known.find((key) => code.includes(key.split('rule.')[1]));
  return hit || null;
}

/**
 * @param {Array<{i?: number, conn?: string, name?: string}>|undefined} roster
 * @param {number} seats
 * @param {number} you
 * @returns {Array<{i: number, conn: string, name: string}>}
 */
function normalizeRoster(roster, seats, you, names = {}) {
  const list = Array.isArray(roster) && roster.length ? roster : null;
  const out = [];
  for (let i = 0; i < seats; i += 1) {
    const found = list ? list.find((s) => seatIndex(s?.i, seats) === i) : null;
    const conn = found ? String(found.conn || 'gone') : 'gone';
    const rosterName = String(found?.name ?? '').trim() ? found.name : found?.nick;
    const given = names && Object.hasOwn(names, i) ? names[i] : rosterName;
    out.push({ i, conn, name: given == null ? '' : String(given), rating: found?.rating, anonymous: found?.anonymous,
      registered: found?.registered, api_bot: found?.api_bot, difficulty: found?.difficulty, level: found?.level,
      ...(found?.botNameKey !== undefined ? { botNameKey: found.botNameKey } : {}),
      ...(found?.botLevelKey !== undefined ? { botLevelKey: found.botLevelKey } : {}) });
  }
  return out;
}

/**
 * @param {Array<{i: number, name: string}>} roster
 * @param {number} seat
 * @param {number} you
 * @returns {string} persona names are data (never translated, i18n I4); an
 *          unnamed seat falls back to its seat number, also data.
 */
function nameOf(roster, seat, you, T = null, seats = 4, replay = false) {
  const row = (roster || []).find((s) => s.i === seat);
  // #286: an unnamed seat is You/Left/Top/Right (translated), never #N.
  const fallback = typeof T === 'function' ? positionName(seat, you, seats, T, replay) : `#${seat + 1}`;
  if (row && String(row.name ?? '').trim()) return String(row.name).trim();
  return fallback;
}

/**
 * #286: ring-position name of a seat from the viewer's chair.
 * @param {number} seat
 * @param {number} you
 * @param {number} seats
 * @param {(key: string) => string} T
 * @returns {string}
 */
export function positionName(seat, you, seats, T, replay = false) {
  const viewer = Number(you);
  const observer = !Number.isInteger(viewer) || viewer < 0 || viewer >= seats;
  const slot = slotForSeat(seat, observer ? 0 : viewer, seats);
  return T(slot === 'bottom' ? (replay || observer ? 'seat.bottom' : 'seat.me')
    : slot === 'left' ? 'seat.left' : slot === 'top' ? 'seat.top' : 'seat.right');
}

// ---------------------------------------------------------------------------
// markup builders (pure: strings in, HTML out — the tests render these)
// ---------------------------------------------------------------------------

/**
 * One card face. Suit colors are CSS classes (styles.css owns the hexes:
 * #B03A34 red, #2E6FA6 CB diamond, #2A2F36 black); K4 trump ⇒ `trump`.
 * @param {string} token card token, e.g. `10S`
 * @param {{legal?: boolean, trump?: string|null, won?: boolean, cls?: string}} [opts]
 * @returns {string}
 */
export function cardFace(token, opts = {}) {
  const suit = suitOf(token);
  const rank = String(token || '').toUpperCase().replace(/[CDHS\u2663\u2666\u2665\u2660]/g, '');
  const red = suit === 'H' || suit === 'D';
  const artStyle = cardArtStyle(token); // Gitea #63: ornate face, corner index stays text
  const classes = ['card', red ? 'red' : 'black', opts.legal ? 'legal' : '',
    opts.trump && suit === String(opts.trump).toUpperCase() ? 'trump' : '',
    opts.won ? 'won' : '', opts.cls || ''].filter(Boolean).join(' ');
  // data-diamond / data-blank are the hooks styles.css needs for the §6 swap
  // (♦ → #2E6FA6) and the ♥ shape-distinct blank; the hexes stay in CSS.
  return `<div class="${classes}" data-card="${esc(token)}"${red ? ' data-red="1"' : ''}`
    + `${suit === 'D' ? ' data-diamond="1"' : ''}${suit === 'H' ? ' data-blank="1"' : ''}`
    + `${artStyle ? ` style="${artStyle}"` : ''}>`
    + `<span class="idx"><span class="rank">${esc(rank)}</span>`
    + `<span class="suit" data-suit="${esc(suit)}">${esc(suitGlyph(suit))}</span></span></div>`;
}

/** True only for a valid, public target token in the three #440 rounds. */
export function isPlayedPenalty(contract, token) {
  if (!/^(?:[2-9]|10|J|Q|K|A)[CDHS]$/.test(String(token || ''))) return false;
  return contract === 'no_hearts' ? token.endsWith('H')
    : contract === 'no_queens' ? token.startsWith('Q')
      : contract === 'no_kings_jacks' && /^[JK]/.test(token);
}

/** Bottom-left public history; native disclosure supports touch and keyboard. */
export function playedPenaltiesMarkup(view) {
  if (view.phase !== 'playing' || view.declaring
    || !['no_hearts', 'no_queens', 'no_kings_jacks'].includes(view.contract)) return '';
  const cards = [...new Set(view.playedPenalties || [])]
    .filter((card) => isPlayedPenalty(view.contract, card));
  return `<details class="played-penalties" data-anchor="played-penalties" data-round="${esc(view.contract)}-${esc(view.handIndex ?? '')}">`
    + '<summary data-al="table.played_penalties" aria-controls="played-penalties-cards">'
    + '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M3 6h12v15H3zM7 3h12v15M11 1h11v14"/></svg>'
    + '</summary><section id="played-penalties-cards" class="penalty-panel" aria-labelledby="played-penalties-title">'
    + '<b id="played-penalties-title" class="furniture-title" data-t="table.played_penalties"></b>'
    + '<div class="penalty-cards">'
    + cards.map((card) => cardFace(card, { cls: 'penalty-card' })).join('')
    + '</div></section></details>';
}

/**
 * Face-down stack: one mini per held card (0.45×), without a visible count.
 * The data-count inventory hook is independent of presentation.
 * @param {number} count
 * @returns {string}
 */
export function stackMarkup(count) {
  const n = Math.max(0, Math.floor(count));
  const layout = stackLayout(n);
  const minis = new Array(n).fill('<span class="mini"></span>').join('');
  return `<div class="stack" data-count="${n}" data-width="${layout.width}">`
    + `<div class="minis">${minis}</div></div>`;
}

/**
 * One seat group: fixed chip + stack. Short felt docks the stack beside the
 * chip; otherwise it hangs outward (above at the top seat, below elsewhere).
 * @param {Record<string, unknown>} view
 * @param {number} seat
 * @param {{king?: boolean, active?: boolean, compact?: boolean, scale?: number, won?: boolean, short?: boolean, tier?: string, T?: (key: string) => string, badges?: Array<{key: string, params?: Record<string, unknown>|null, cls?: string}>}} [opts]
 * @returns {string}
 */
/** Latest seat-local auction word; the conversation is public, never a move menu. */
export function auctionSpeechMarkup(view, seat) {
  if (view.phase !== 'auction' || view.declaring || view.auction?.closed) return '';
  const auction = view.auction || {};
  const history = auction.history || [];
  const row = history.findLast(entry => Number(entry.seat) === seat);
  const passed = (auction.passed || []).includes(seat);
  if (!row && !passed) return '';
  const ownerReply = view.expectedSeat === auction.beneficiado || history.at(-1)?.curto;
  const age = row ? history.length - 1 - history.lastIndexOf(row) : 3;
  const latest = age === 0;
  const activePass = passed && row && row === history.at(-1) && !ownerReply;
  const word = row?.ultimatum
    ? '<span class="auc-ultimatum-full" data-t="auc.eight_or_nulos"></span><span class="auc-ultimatum-short" data-t="auc.eight_or_nulos_short"></span>'
    : row?.curto ? '<span data-t="auc.curto"></span>'
      : passed ? '<span data-t="auc.speech_pass"></span>'
        : esc(String(row?.bid || '').replace(/^(\d+)([+-])$/, '$2$1'));
  return `<span class="king-auction-speech${passed ? ' king-auction-speech--passed' : ''}" data-speaker="${seat}" role="status">`
    + (row && (!passed || activePass) ? `<span class="cm-speech-bubble ${latest ? 'cm-speech-bubble--latest' : 'cm-speech-bubble--dim'}${activePass ? ' cm-speech-bubble--pass' : ''}" data-age="${Math.min(age, 3)}">${word}</span>` : '')
    + (passed && !activePass ? '<span class="cm-speech-passed" data-t="auc.passed"></span>' : '') + '</span>';
}

export function seatGroup(view, seat, opts = {}) {
  const you = Number(view.you);
  const seats = Number(view.seats) || 4;
  const perspective = Number.isInteger(you) && you >= 0 && you < seats ? you : 0;
  const band = seatBand(seat, perspective, seats).band;
  const row = (view.roster || [])[seat] || { i: seat, conn: 'gone', name: '' };
  const mine = seat === you;
  const unnamedSelf = mine && (view.unnamedSelf === true || !String(row.name || '').trim());
  // King reserves the same envelope for both sides. Render the public name,
  // or the canonical tier name when no public name exists, and let that
  // envelope wrap or ellipsize it rather than choosing an alias from scale.
  const tierKey = opts.king && row.conn === 'bot' ? (row.botNameKey || botNameKey(row.difficulty)) : null;
  const translatedTier = tierKey && opts.T?.(tierKey);
  const publicName = row.name || (translatedTier && translatedTier !== tierKey ? translatedTier : '');
  const identityText = (opts.king || opts.replay || view.replay) && publicName
    ? { text: publicName, title: publicName }
    : chipIdentity(row, opts.T, opts.scale, Boolean(opts.king || opts.compact));
  const levelKey = row.conn === 'bot' ? (row.botLevelKey || botLevelKey(row.level)) : null;
  const translatedLevel = levelKey && opts.T?.(levelKey);
  const levelText = translatedLevel && translatedLevel !== levelKey ? translatedLevel : '';
  const levelHTML = opts.king && row.conn === 'bot'
    ? `<div class="clevel">${levelText ? `${esc(levelText)} ` : ''}<span data-t="seat.bot"></span></div>` : '';
  const name = String(identityText.text || '').trim();
  const fullTitle = opts.king && row.conn === 'bot' && identityText.title && levelText
    ? `${identityText.title} (${levelText})` : identityText.title;
  const title = row.conn === 'bot' && botNameKey(row.difficulty)
    ? esc(fullTitle).replace(/^[A-Za-z]/, (c) => `&#${c.charCodeAt(0)};`)
    : esc(fullTitle);
  const badges = [];
  // fill-ux-v0 F1: the conn chip sits in the badge line's FIRST position
  // (where win-badges sit); disconnected is dim-only, gone is dim + vacant.
  const chipKey = row.api_bot === true ? 'seat.tag_bot' : connChipKey(row.conn);
  if (chipKey) badges.push({ key: chipKey, cls: `conn ${String(row.conn)}` });
  if (mine && !unnamedSelf && !(opts.replay || view.replay) && name !== (opts.T?.('badge.you') || '')) {
    badges.push({ key: 'badge.you', cls: 'you' });
  }
  for (const b of opts.badges || []) badges.push(b);
  const selfKey = opts.replay || view.replay ? 'seat.bottom' : 'seat.me';
  const visibleName = unnamedSelf ? opts.T?.(selfKey) : name;
  const badgeHTML = badges
    .filter((b) => !(opts.king && row.conn === 'bot' && b.key === 'seat.bot'))
    .filter((b) => !visibleName || opts.T?.(b.key) !== visibleName)
    .map((b) => `<span class="badge ${esc(b.cls || '')}" data-t="${esc(b.key)}"`
      + (b.params ? ` data-p='${esc(JSON.stringify(b.params))}'` : '') + '></span>')
    .join('');
  // Modern guest rows carry anonymous:true. Legacy rows with no identity
  // signal keep their persona until a current roster establishes the identity.
  const kind = row.conn === 'bot' || row.api_bot === true ? 'robot'
    : row.registered === true ? 'star'
      : row.conn === 'human' && (row.anonymous === true || row.registered === false) ? 'mask' : null;
  const identity = kind && kind !== 'star'
    ? `<span class="av seat-identity" data-identity="${kind}">${seatIdentitySVG(kind)}</span>`
    : `<span class="av" data-color="${seat % 8}">${kind === 'star'
      ? `<span class="identity-star" data-identity="star">${seatIdentitySVG('star')}</span>` : ''}</span>`;
  // #298: named King humans need the same full-name disclosure as bots
  // when a compact seat ellipsizes. Leave unnamed-self and other games alone.
  const chip = `<div class="chip${opts.king ? ' king-seat' : ''}${opts.active ? ' active' : ''}${opts.won ? ' won-chip won-pop' : ''}" data-seat="${seat}"`
    + (row.conn === 'bot' || row.api_bot === true || (opts.king && !unnamedSelf)
      ? ` data-act="seat-info" role="button" tabindex="0" aria-label="${title}" title="${title}"` : '')
    + ` style="width:var(--cw, ${CHIP.width}px); height:${CHIP.height}px">`
    + identity
    + `<div class="cbody"><div class="cmain"><div class="cname"${unnamedSelf ? ` data-t="${selfKey}"` : ` title="${title}"`}>`
    + `${unnamedSelf ? '' : esc(name)}</div><span class="rating">${seatRatingText(row)}</span></div>`
    + levelHTML
    + `<div class="ctags">${badgeHTML}</div></div>${seatGlyphs(row, opts.active)}`
    + (opts.king ? auctionSpeechMarkup(view, seat) : '') + '</div>';
  const stack = band === 'bottom' ? '' : stackMarkup(Number(view.seatCountOf(seat)));
  // T1: the stack hangs outward, i.e. ABOVE the chip only at the top seat.
  const style = groupStyle(band);
  const dim = connDimmed(row.conn) ? ' dim' : '';
  const dock = opts.short || opts.tier === 'short' ? ' short' : '';
  return `<div class="seatg band-${band}${dim}${dock}" data-band="${band}" data-seat="${seat}"`
    + ` data-conn="${esc(String(row.conn || ''))}"${style}>`
    + (band === 'top' ? stack + chip : chip + stack)
    + '</div>';
}

/**
 * Public play-phase indicator for King/Sueca, not an action authority.
 * Legal play identifies our turn; otherwise an in-progress TrickInfo advances
 * clockwise from lead. Empty/completed tricks have no arrow between tricks.
 * @param {Record<string, any>} state protocol.State (there is no turn field)
 * @param {number} you
 * @returns {number|null}
 */
export function activePlaySeat(state, you) {
  if (state.phase !== 'playing') return null;
  if (normalizeLegal(state.legal).play.length) return you;
  const trick = state.trick;
  const count = Array.isArray(trick?.plays) ? trick.plays.length : 0;
  return Number.isInteger(trick?.lead) && trick.lead >= 0 && trick.lead < 4 && count > 0 && count < 4
    ? (trick.lead + count) % 4 : null;
}

/**
 * #286: the seat the KING table waits on (card, bid/pass or declaration).
 * The server's public `expected_seat` (0-3) is authoritative; without it
 * (legacy snapshot) our own legal action, an unclocked `declaration_seat` and
 * the play-phase derivation are the only honest fallbacks. Never a guess for
 * a remote auction turn.
 * @param {Record<string, any>} state protocol.State
 * @param {number} you
 * @returns {number|null}
 */
export function expectedKingSeat(state, you) {
  const st = state || {};
  const given = st.expected_seat;
  if (Number.isInteger(given) && given >= 0 && given < 4) return given;
  if (st.phase === 'playing') return activePlaySeat(st, you);
  if (st.phase !== 'auction') return null;
  const legal = st.legal && typeof st.legal === 'object' ? st.legal : {};
  if (Object.keys(legal).some((k) => Array.isArray(legal[k]) ? legal[k].length : legal[k])) return you;
  const decl = st.declaration_seat;
  return Number.isInteger(decl) && decl >= 0 && decl < 4 ? decl : null;
}

/** Always-visible identity for tables with their own seat markup. */
export function compactSeatIcon(row) {
  const kind = row?.conn === 'bot' || row?.api_bot === true ? 'robot' : row?.registered ? 'star' : 'mask';
  return `<span class="compact-glyph compact-identity" data-identity="${kind}" aria-hidden="true">${seatIdentitySVG(kind)}</span>`;
}

/** Turn arrow and bot glyph; Sueca/Bridge seat rules keep both visible at every size. */
export function seatGlyphs(row, active = false) {
  return (active ? '<span class="compact-glyph turn-glyph" aria-hidden="true">➜</span>' : '')
    + (row?.conn === 'bot' || row?.api_bot === true ? '<span class="compact-glyph bot-glyph" data-tt="seat.tag_bot" aria-hidden="true">🤖</span>' : '');
}

/**
 * CSS placement of a seat band, from the frozen budget (T1/T2).
 * @param {'bottom'|'top'|'left'|'right'} band
 * @returns {string}
 */
export function groupStyle(band) {
  if (band === 'top') return ' style="left:50%; top:calc(var(--tt) * 1px); transform:translateX(-50%)"';
  if (band === 'bottom') return ' style="left:50%; bottom:calc(var(--yb) * 1px); transform:translateX(-50%)"';
  const side = band === 'left' ? 'left' : 'right';
  return ` style="${side}:calc(var(--si) * 1px); top:calc(var(--sg) * 1px)"`;
}

/**
 * The tier's one-gap cross; a card sits in the cardinal slot that mirrors
 * its seat's position on the ring. Card sizes stay at the existing tier,
 * while all slot geometry comes from the shared layout engine.
 * @param {Record<string, unknown>} view
 * @param {{phone?: boolean, short?: boolean, tier?: string}} [opts]
 * @returns {string}
 */
export function trickCrossMarkup(view, opts = {}) {
  const cross = trickGeometry(opts.tier ?? (opts.short ? 'short' : opts.phone ? 'portrait' : 'desktop'));
  const { width, height, slotWidth: slotW, slotHeight: slotH, slots: slotPos } = cross;
  const you = Number(view.you);
  const seats = Number(view.seats) || 4;
  const slotHTML = Object.entries(slotPos).map(([name, pos]) => {
    const seat = seatForSlot(view, name, you, seats);
    const play = seat === null ? null : (view.plays || {})[seat];
    const card = play
      ? cardFace(play.card, {
        trump: view.trump,
        won: Number(view.trickWinner) === seat,
        // P4b: the seat whose tricks_won count increased just WON the trick —
        // its played card pops (won-pop, ~1.4s) on top of the static won ring.
        cls: 'inslot' + (view.wonPop && Number(view.wonPop.seat) === seat ? ' won-pop' : ''),
      })
      : '';
    return `<div class="slot" data-slot="${name}" data-seat="${seat === null ? '' : seat}"`
      + ` style="left:${round2(pos.left)}px; top:${round2(pos.top)}px; width:${round2(slotW)}px;`
      + ` height:${round2(slotH)}px">${card}${scoreNumberMarkup(opts.score?.perSeat[seat], 'score-card')}</div>`;
  }).join('');
  return `<div class="trick${opts.mini ? ' trick-mini' : ''}" style="width:${round2(width)}px; height:${round2(height)}px"`
    + ` data-motion-key="trick:${opts.mini ? 'mini' : 'live'}">${slotHTML}`
    + scoreNumberMarkup(opts.score?.perTrick, 'score-trick') + '</div>';
}

/** Numeric data only; labels live inside existing cross bounds, not new furniture. */
function scoreNumberMarkup(value, cls, showZero = false) {
  return value || (showZero && value === 0) ? `<span class="score-number ${cls} ${value < 0 ? 'neg' : 'pos'}" aria-hidden="true">${signed(value)}</span>` : '';
}

/**
 * Which seat owns a cross slot (the inverse of layout.slotForSeat).
 * @param {Record<string, unknown>} view
 * @param {string} slotName
 * @param {number} you
 * @param {number} seats
 * @returns {number|null}
 */
export function seatForSlot(view, slotName, you = Number(view.you), seats = Number(view.seats) || 4) {
  const perspective = Number.isInteger(you) && you >= 0 && you < seats ? you : 0;
  for (let s = 0; s < seats; s += 1) {
    if (slotForSeat(s, perspective, seats) === slotName) return s;
  }
  return null;
}

/**
 * Your hand: the 13-card fan (75×105, frozen 30px overlap = 40%, T2; the
 * phone reference emits its own thumb tier). Only codes in `state.legal`
 * are clickable (data-act="play").
 * @param {Record<string, unknown>} view
 * @param {{phone?: boolean, short?: boolean, viewportW?: number, fitted?: string}} [opts]
 * @returns {string}
 */
export function fanMarkup(view, opts = {}) {
  const hand = view.hand || [];
  // Before attachment reserve the same compact tier that the measured
  // pass will use. Other tiers retain their released overlap.
  const fan = opts.fitted ? compactFan(Number(opts.viewportW) - 2, hand.length) : fanLayout(hand.length, opts.short
    ? Number(opts.viewportW)
    : opts.phone
      ? phoneRefFor(Number(opts.viewportW) || PHONE_REF.width).width
      : FELT_REF.width);
  const cards = hand.map((token, i) => {
    const legal = !view.transportDown && (view.playable || new Set()).has(token);
    // Left-to-right row order: each card covers only the right edge of its left
    // neighbour so every top-left corner index stays visible.
    return `<button class="cardbtn" type="button" data-act="play" data-card="${esc(token)}"`
      + ` style="z-index:${i + 1}"`
      + `${legal ? '' : ' disabled'} aria-label="${esc(token)}">`
      + cardFace(token, { legal, trump: view.trump })
      + '</button>';
  }).join('');
  // P4c: the fan is CENTERED by the shared base rule (left:50% +
  // translateX(-50%)) at every tier — the phone fan is authored to the box
  // (364px at 390), so no left/right override is needed.
  return `<div class="hand" data-motion-key="hand:${esc(view.handIndex ?? '')}" data-count="${hand.length}" data-overlap="${fan.overlap}"`
    + ` data-step="${fan.step}" data-width="${fan.width}"`
    + ` style="bottom:calc(var(--fb, ${BANDS.margin}px)); --fanov: ${fan.overlap}px">`
    + cards + '</div>';
}

/**
 * In-felt TL round-context box (T3): locale keys only, trump line only in a
 * mão de leilão (K4), max width 280. On the phone reference the box anchors at the
 * phone inset (12px) and caps at the phone panel width (120) — the desktop
 * 280 box would sit ON the trick cross (Gitea #15).
 * @param {Record<string, unknown>} view
 * @param {{phone?: boolean}} [opts]
 * @returns {string}
 */
export function ctxBoxMarkup(view, opts = {}) {
  const phone = Boolean(opts.phone);
  const segs = roundExplainerMarkup(view) + roundReadoutMarkup(view);
  const insets = panelInsets();
  const hit = panelCollisions();
  const left = phone ? PHONE_PANEL_INSET : insets.left;
  const top = phone ? 8 : insets.top;
  const maxWidth = phone ? 120 : hit.ctxWidth;
  const maxHeight = phone ? 56 : BANDS.fan;
  return `<div class="ifbox ctx" data-anchor="ctx" style="left:${left}px; top:${top}px;`
    + ` max-width:${maxWidth}px; padding:${CTX_PAD_Y}px ${CTX_PAD_X}px;`
    + ` max-height:${maxHeight}px">${segs}</div>`;
}

/**
 * Three stacked round/stage/trick lines, shared by the frame and felt.
 * @param {Record<string, unknown>} view normalized authority snapshot
 * @returns {string}
 */
export function roundReadoutMarkup(view) {
  const lines = ctxLines(view);
  const render = (line) => {
    const attrs = `data-t="${esc(line.key)}" data-tt="${esc(line.key)}"`
      + (line.params ? ` data-p='${esc(JSON.stringify(line.params))}'` : '');
    if (line.emphasis === 'trump') {
      // K4: the glyph itself carries the terracotta frame; the label stays a key.
      return `<span class="ctxseg trump-line"><span ${attrs}></span>`
        + `<b class="trump-glyph">${esc((line.params || {}).s || '')}</b></span>`;
    }
    const cls = line.emphasis === 'b' ? ' class="ctxseg b"' : line.emphasis === 'accent' ? ' class="ctxseg accent"' : ' class="ctxseg"';
    return `<span${cls}><span ${attrs}></span></span>`;
  };
  const hand = lines.filter((line) => line.key === 'ctx.hand');
  const trick = lines.filter((line) => line.key === 'ctx.trick');
  const stage = view.phase === 'auction'
    ? [{ key: 'ctx.auction', params: null, emphasis: 'b' }]
    : lines.filter((line) => !['ctx.hand', 'ctx.trick', 'ctx.party', 'ctx.auction'].includes(line.key));
  const kind = String(view.contractBadge?.kind || '');
  const badge = kind.startsWith('festa') || kind === 'frustrado' ? ''
    : contractBadgeMarkup(view.contractBadge, view.you, view.seatName, view.replay);
  return [hand, stage, trick].map((group, index) =>
    `<span class="readout-line" data-readout="${['round', 'stage', 'trick'][index]}">`
      + (index === 1 && badge ? badge : group.map(render).join(' ')) + '</span>').join('');
}

/**
 * In-felt TR live score table (T3 / K2): one row per seat — ALL seats, never a
 * subset — `name · global · running`.
 *
 * Paulo 2026-11-22 (#107): the tricks column is gone from the in-felt board.
 * It squeezed the two score columns until a four-digit total (`−1300`) ellipsed,
 * and the trick count is already said twice over — the round readout
 * (`Trick n/13`) and the table scoresheet. What stays must FIT: the number
 * columns are fixed at what their glyphs need (CSS `.num.tot` 50px for a signed
 * four-digit total, `.num.run` 39px) and the seat column absorbs the slack.
 * @param {Record<string, unknown>} view
 * @param {{phone?: boolean}} [opts]
 * @returns {string}
 */
export function scoreTableMarkup(view, opts = {}) {
  const seats = Number(view.seats) || 4;
  // #79: the header cells carry the SAME classes as the row cells, so the
  // phone flex-row rules align header and body columns identically — the
  // old classless header painted its glyphs over the numbers at the floor.
  const head = [['sname', 'tbl.seat'], ['num tot', 'tbl.total'], ['num run', 'tbl.hand']]
    .map(([cls, k]) => `<th class="${cls}" data-t="${k}"></th>`).join('');
  const rows = [];
  for (let offset = 0; offset < seats; offset += 1) {
    const s = opts.replay || view.replay ? (Number(view.you || 0) + offset) % seats : offset;
    const global = scoreValue(view.globalScores?.[s]);
    const running = scoreValue(view.handScores?.[s]);
    const name = String(view.seatName(s) || `#${s + 1}`);
    const viewer = Number(view.you);
    const label = `<span class="${viewer === s ? 'me' : 'pos'}" data-act="seat-info" role="button" tabindex="0" title="${esc(name)}" aria-label="${esc(name)}">${esc(name)}</span>`;
    const previous = opts.previous;
    const pulse = (before, after) => scoreCellChanged(before, after) ? ' score-cell-changed' : '';
    const globalPulse = pulse(previous?.globalScores?.[s], global);
    const handPulse = pulse(previous?.handScores?.[s], running);
    rows.push('<tr class="srow' + (opts.scoreFlight?.stage === 'arrived'
      && (opts.scoreFlight.targets?.some(target => target.seat === s) || opts.scoreFlight.winner === s)
      ? ' score-flight-arrived' : '') + '" data-seat="' + s + '">'
      + `<td class="sname">${label}</td>`
      + `<td class="num tot${global === null ? ' zero' : global < 0 ? ' neg' : ' pos'}${globalPulse}">`
      + `<b>${global === null ? '\u2014' : signed(global)}</b></td>`
      + `<td class="num run${handPulse}">${running === null ? '\u2014' : signed(running)}</td></tr>`);
  }
  return '<div class="ifbox score" data-anchor="score" data-slot="tr">'
    + '<b class="furniture-title" data-t="table.score_title"></b>'
    + `<table class="score-table"><tr class="shead">${head}</tr>${rows.join('')}</table>`
    + '</div>';
}

/** Paint only live plays or the quartet still being collected, never history. */
export function centreTrickMarkup(view, opts = {}) {
  const plays = { ...(opts.collected || {}), ...view.plays };
  return trickCrossMarkup({ ...view, plays,
    wonPop: opts.pop?.pulsing !== false && opts.collected?.[opts.pop?.seat]
      ? opts.pop : null,
  }, { ...opts, score: Object.keys(plays).length ? opts.score : null });
}

/**
 * The LIVE centre cross only: the D20 mini cross still carries `.trick.trick-mini`
 * (the T8 corner box deliberately does NOT carry `.trick` at all). Every flight,
 * collection, score-label and resize pass must scope to these nodes, or corner
 * and mini cards would fly — and worse, a mounted mini used to mark live cards
 * seen without flying them, so whole tricks teleported onto the table (Paulo's
 * Mac Safari video, 2026-11-21: animations lost from "my turn" until next trick).
 * (No `:not()` here — the test DOM engine only knows descendant selectors.)
 * @param {Element} root
 * @returns {Element[]}
 */
function liveTricks(root) {
  const found = typeof root?.querySelectorAll === 'function'
    ? [...root.querySelectorAll('.trick')] : [];
  return found.filter((t) => !t.classList.contains('trick-mini')
    && !t.classList.contains('trick-exit'));
}

/**
 * Inert, scaled copy of the active tier's cardinal cross. Seat/card identity
 * and the winner ring are independent of play order. positionFurniture fits
 * it via --lt-s, or exposes the accessible popup if 30px cards cannot fit.
 * @param {Record<string, any>} view
 * @param {{always?: boolean, tier?: string}} [opts] Reserve before the first trick.
 * @returns {string}
 */
export function lastTrickMarkup(view, opts = {}) {
  const trick = view.lastTrick;
  const title = '<b class="furniture-title" data-t="table.last_trick"></b>';
  const panel = '<div class="last-trick" data-anchor="last-trick" data-slot="tl">';
  const content = '<div class="last-trick-content">' + title;
  if (!trick) return opts.always ? panel + content + '</div></div>' : '';
  // Use exactly the live table's tier geometry, uniformly reduced to 36px
  // cards. Do not repeat its clockwise ordering or cardinal offsets here.
  const shared = trickGeometry(opts.tier || 'desktop');
  const scale = 36 / shared.slotWidth;
  const geo = { width: shared.width * scale, height: shared.height * scale,
    slotWidth: shared.slotWidth * scale, slotHeight: shared.slotHeight * scale,
    slots: Object.fromEntries(Object.entries(shared.slots).map(([name, pos]) =>
      [name, { left: pos.left * scale, top: pos.top * scale }])) };
  const you = Number(view.you);
  const seats = Number(view.seats) || 4;
  const bySeat = Object.fromEntries((trick.plays || []).map((p) => [p.seat, p]));
  const slots = Object.entries(geo.slots).map(([name, pos]) => {
    const seat = seatForSlot(view, name, you, seats);
    const play = seat === null ? null : bySeat[seat];
    const card = play
      ? cardFace(play.card, {
        trump: view.trump,
        won: Number(trick.winner) === seat,
        cls: 'inslot',
      })
      : '';
    return `<div class="slot" data-slot="${name}" data-seat="${seat === null ? '' : seat}"`
      + ` style="left:${round2(pos.left)}px; top:${round2(pos.top)}px; width:${round2(geo.slotWidth)}px;`
      + ` height:${round2(geo.slotHeight)}px">${card}</div>`;
  }).join('');
  return panel + content
    + `<div class="trick-box" style="width:${round2(geo.width)}px;`
    + ` height:${round2(geo.height)}px" data-motion-key="trick:furniture">${slots}</div></div></div>`;
}

/** Signed numeral (data, not prose). */
export function signed(value) {
  const n = Number(value) || 0;
  if (n === 0) return '0';
  return `${n > 0 ? '+' : '\u2212'}${Math.abs(n)}`;
}

/**
 * The oval felt: motif corners, in-felt anchors, seat groups, trick cross,
 * your seat group and your fan. Geometry arrives as CSS custom properties so
 * styles.css stays color-only.
 * @param {Record<string, unknown>} view
 * @param {{scale?: number, banner?: {a:number,b:number}|null,
 *          viewportW?: number, viewportH?: number,
 *          header?: number, topFrame?: number, bottomFrame?: number,
 *          hand?: number, gaps?: number, furniture?: boolean}} [opts]
 * @returns {string}
 */
export function feltMarkup(view, opts = {}) {
  // The available box comes from the REAL viewport minus measured chrome.
  // Only legacy reference renders use FELT_MAX as a cap; live desktop and
  // tablet furniture fill that box at scale 1 without enlarging the cards.
  // The mount measures the window AND the real chrome bands (header, top
  // frame, bottom frame, hand) and passes them in; the node pins call it with
  // an explicit `scale`, so this path only runs for the live surface. The
  // bands fold through layout.measuredChrome, which falls back to the frozen
  // PLAY_CHROME budget for any band that was not measured.
  const fit = fitScale({
    viewportW: opts.viewportW,
    viewportH: opts.viewportH,
    minimum: opts.minimum,
    chromeH: measuredChrome({
      header: opts.header,
      topFrame: opts.topFrame,
      bottomFrame: opts.bottomFrame,
      hand: opts.hand,
      gaps: opts.gaps,
    }).chromeH,
  });
  const scale = opts.scale ?? fit.scale;
  // P4c: a portrait available box (h > w, a phone held upright) is served by
  // the PHONE reference — the portrait box, the phone bands and the phone
  // fan tier. A SHORT box (a landscape phone) rides the phone cross and the
  // phone panel insets but keeps the desktop Zone B card and fills the
  // WIDTH (layout.shortVars). Tablet and desktop share full-bleed furniture;
  // the 960×640 reference no longer caps the box, but 75×105 cards stay frozen.
  const tier = layoutTier(Number(opts.viewportW) || 0, Number(opts.viewportH) || 0);
  const portraitBox = tier === 'portrait';
  const shortBox = tier === 'short';
  const phone = opts.phone ?? (portraitBox || shortBox);
  const ref = phone && !shortBox ? PHONE_REF : FELT_REF;
  // P4c: the thumb tier never renders below the 44px touch floor
  // (layout.phoneVarScale) — a 360×640 phone fits only 0.78 of the reference
  // box, and 52 × 0.78 = 40px cards are under the floor.
  const fullBleed = tier === 'tablet' || (tier === 'desktop' && Boolean(opts.viewportW));
  const varScale = phone && !shortBox ? phoneVarScale(scale) : fullBleed ? 1 : scale;
  const vars = shortBox ? shortVars(fit.feltW, fit.feltH) : feltVars(varScale, ref);
  if (fullBleed) Object.assign(vars,
    feltVars(1, { ...TABLET_REF, width: fit.boxW, height: fit.boxH }),
    { cb: (fit.boxH - trickGeometry(tier).height) / 2 });
  // P4c: the live render hands the felt its BOX (tableMarkup: the available
  // row on a portrait phone) — the media block flexes the box, so the inline
  // height is the row, not the reference. The node pins pass no feltBox and
  // keep the reference pair.
  const box = opts.feltBox || null;
  // P4c: on the phone reference the vars map is authoritative — the zone-B
  // desktop constants (cw2 75×105, chip 140×54, minis) must NOT win the
  // merge. The phone tier rides the felt so --fs scales its whole geometry.
  const zoneB = phone ? {} : {
    cw: CHIP.width,
    ch: CHIP.height,
    sgap: CHIP.gap,
    av: CHIP.avatar,
    cpady: CHIP.padY,
    cpadx: CHIP.padX,
    cct: chipBox().contentWidth,
    cw2: CARD.width,
    ch2: CARD.height,
    mw: MINI.width,
    mh: MINI.height,
    mo: MINI.overlap,
    mch: MINI.countHeight,
  };
  // Short boxes author furniture at --fs: 1 even when the fit scale is smaller.
  // Use the actual felt vars so both corners retain the shared scaled inset.
  const style = Object.entries({ ...vars, ...zoneB,
    fi: FELT_INSET * vars.fs,
    'fi-top': FELT_INSET * vars.fs,
    'fi-side': FELT_INSET * vars.fs,
    fw: FURNITURE.w * vars.fs,
    fh: furniturePanelHeight(vars.fs, 0, fit.feltH),
    // Retain measured trick sizes across keyed snapshot reconciliation.
    tw: opts.trickSize?.w ?? trickGeometry(tier).slotWidth,
    th: opts.trickSize?.h ?? trickGeometry(tier).slotHeight,
  })
    .map(([k, v]) => {
      if (typeof v !== 'number') return `--${k}: ${v}`;
      // P3y browser-verify: calc() is unforgiving — the vars CONSUMED inside a
      // multiplication must be unitless (width:calc(960px * var(--fs));
      // top:calc(var(--tt) * 1px)), the vars used as direct lengths keep px
      // (bottom:calc(var(--fb, 16px)), styles.css .trick var(--cb)). Blanket
      // px made `960px * 0.92px`, an invalid calc: the felt collapsed to zero
      // height in the real browser and every click hit dead space.
      if (UNITLESS_VARS.has(k)) return `--${k}: ${round2(v)}`;
      return `--${k}: ${round2(v)}px`;
    })
    .join('; ');
  const seats = Number(view.seats) || 4;
  const you = Number(view.you);
  const observer = !Number.isInteger(you) || you < 0 || you >= seats;
  // P4b: the trick winner's chip is highlighted while its card pops.
  const pop = opts.pop === undefined ? view.wonPop : opts.pop;
  const wonSeat = pop ? Number(pop.seat) : -1;
  const groups = [];
  for (let s = 0; s < seats; s += 1) {
    if (!observer && s === you) continue;
    const badges = [];
    if (view.phase === 'auction' && view.auction.beneficiado != null && Number(view.auction.beneficiado) === s) {
      badges.push({ key: 'badge.party_owner', cls: 'owner' });
    }
    if (view.phase !== 'auction' && (view.auction.passed || []).includes(s)) {
      badges.push({ key: 'auc.passed', cls: 'left' });
    }
    groups.push(seatGroup(view, s, {
      king: true, tier, compact: phone, scale: varScale,
      T: opts.T,
      active: isActiveSeat(view, s),
      won: s === wonSeat,
      badges,
    }));
  }
  if (!observer) groups.push(seatGroup(view, you, { king: true, tier, compact: phone, scale: varScale, T: opts.T,
    badges: view.phase === 'auction' && view.auction.beneficiado != null && Number(view.auction.beneficiado) === you
      ? [{ key: 'badge.party_owner', cls: 'owner' }] : [],
    active: view.phase === 'auction' && view.expectedSeat == null
      ? Boolean(view.yourTurn) : isActiveSeat(view, you), won: you === wonSeat }));
  return `<div class="felt" id="felt" data-scale="${round2(varScale)}"`
    + (box
      ? ` style="${style}; width:${round2(box.w)}px; height:${round2(box.h)}px"`
      : shortBox || fullBleed
        ? ` style="${style}; width:${round2(fit.boxW)}px; height:${round2(fit.boxH)}px"`
        : phone
          ? ` style="${style}; width:${round2(PHONE_REF.width * varScale)}px;`
            + ` height:${round2(PHONE_REF.height * varScale)}px"`
          : ` style="${style}; width:calc(${FELT_MAX.width}px * var(--fs, 1));`
            + ` height:calc(${FELT_REF.height}px * var(--fs, 1))">`).replace(/>$/, '')
    + ` data-tier="${tier}">`
    + `<span class="motif motif-l"></span><span class="motif motif-r"></span>`
    + (opts.merged ? '' : ctxBoxMarkup(view, { phone }))
    + scoreTableMarkup(view, { phone, previous: opts.previousScores, scoreFlight: opts.scoreFlight })
    + (opts.furniture ? lastTrickMarkup(view, { always: true, tier })
      + '<button type="button" class="ifbox-icon off" data-anchor="trick-icon" data-box="trick"'
        + ' data-al="table.last_trick" aria-hidden="true" tabindex="-1">'
        + '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4 4h12v16H4zM18 7h3v13h-3"/></svg></button>'
      + '<button type="button" class="ifbox-icon off" data-anchor="score-icon" data-box="score"'
        + ' data-al="table.score_title" aria-hidden="true" tabindex="-1">'
        + '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4 4h16v16H4zM4 9h16M10 4v16M15 9v11"/></svg></button>'
      + '<div class="furniture-pop" aria-hidden="true"></div>' : '')
    + playedPenaltiesMarkup(view)
    + contractBoxMarkup(view.contractBadge, view.seatName)
    + emoteFeedMarkup(opts.emotes || [], view.seatName, opts.T || ((key) => key))
    + emoteBarMarkup()
    + groups.join('')
    // #78 D2: the trick-side score labels are the sum's SOURCE — they drop
    // the instant the sum takes off ('flight'), so no number is ever left
    // behind at the source while the sum is airborne.
    + centreTrickMarkup(view, { phone, short: shortBox, tier, collected: opts.collected, pop,
      score: ['labels', 'sum', 'static'].includes(opts.scoreFlight?.stage) ? opts.scoreFlight : null })
    + dropStripMarkup(view)
    + roundBannerMarkup(view, { params: opts.banner || null })
    + fanMarkup(view, { phone, short: shortBox, viewportW: opts.viewportW, fitted: opts.fitted })
    + '</div>';
}

/**
 * @param {Record<string, unknown>} view
 * @param {number} seat
 * @returns {boolean} amber ring/underline goes on the active chip only (T3)
 */
export function isActiveSeat(view, seat) {
  if (view.phase === 'auction') {
    const a = view.auction || {};
    if ((a.legalBids || []).length || (a.canPass && Number(a.beneficiado) === seat)) return seat === Number(view.you);
    // #286: a remote bidder/declarer is marked from the public expected seat.
    return view.expectedSeat !== undefined && view.expectedSeat !== null && view.expectedSeat === seat;
  }
  if (view.phase !== 'playing') return false;
  const turn = view.expectedSeat === undefined ? view.activePlaySeat : view.expectedSeat;
  return turn === seat;
}

/**
 * Chrome outside the felt: TL game+table+dot, TR scoresheet.
 * Settings lives only in the app bar; the footer keeps the play controls.
 * @param {{code?: string, game?: string, state?: string, phone?: boolean}} [opts]
 * @returns {string}
 */
function scoreReceiptsMarkup(score, view, above = false) {
  return score ? (score.targets || [{seat: score.winner, delta: score.total}]).map(({seat, delta}, index) =>
    `<span class="score-flight-receipt${score.stage === 'arrived' ? ' score-flight-arrived' : ''}" data-seat="${seat}"`
    + ` style="${above ? 'top:auto;bottom' : 'top'}:calc(100% + ${index * 24}px)">`
    + `<span>${esc(view?.seatName(seat) || `#${seat + 1}`)}</span> `
    + `<b class="${delta < 0 ? 'neg' : 'pos'}">${signed(delta)}</b></span>`).join('') : '';
}

export function frameTopMarkup(opts = {}) {
  // Folded phones keep a visible destination beside Scoresheet.
  const receipt = opts.phone ? scoreReceiptsMarkup(opts.scoreFlight, opts.view) : '';
  const sheetBtn = `<button class="btn ghost sm" type="button" data-act="sheet" data-t="chrome.scoresheet"></button>`;
  return `<div class="frame frame-top" data-anchor="frame-top">`
    + `<span class="ident" data-game="${esc(opts.game || 'king')}">`
    + `<span class="round-readout" data-t-code="${esc(opts.code || '')}">${roundReadoutMarkup(opts.view || {})}</span>`
    + `<span class="dot" data-state="${esc(opts.state || 'disconnected')}"></span></span>`
    + `<span class="grp">`
    + receipt + sheetBtn
    + '</span></div>';
}

/**
 * Use the existing short tier or the measured full-column felt budget.
 * Evaluate against the unmerged chrome floor so reclaiming a row cannot
 * toggle the mode back on the next snapshot. The app bar is never changed.
 * @param {Record<string, unknown>} opts viewport and measured chrome bands
 * @returns {boolean}
 */
function mergedHUD(opts) {
  const w = Number(opts.viewportW) || 0;
  const h = Number(opts.viewportH) || 0;
  if (w <= h || h <= 0) return false;
  const chrome = measuredChrome({ ...opts,
    topFrame: Math.max(Number(opts.topFrame) || 0, PLAY_CHROME.topFrame),
    bottomFrame: Math.max(Number(opts.bottomFrame) || 0, PLAY_CHROME.bottomFrame),
    gaps: Math.max(Number(opts.gaps) || 0, PLAY_CHROME.gap),
  });
  return isShortBox(w, h) || fitScale({ viewportW: w, viewportH: h,
    chromeH: chrome.chromeH }).boxH < FELT_REF.height;
}

/**
 * Bottom frame row: Leave, centred status and Help; tight wide boxes also
 * carry the existing round readout and Scoresheet in three fixed clusters.
 * @param {Record<string, unknown>} view
 * @param {{code?: string, state?: string, token?: string}} [opts]
 * @returns {string}
 */
export function frameBottomMarkup(view, opts = {}) {
  const status = view.announcement || statusLine(view);
  const params = status.params ? ` data-p='${esc(JSON.stringify(status.params))}'` : '';
  const merged = Boolean(opts.merged);
  return `<div class="frame frame-bottom${merged ? ' hud-merged' : ''}" data-anchor="frame-bottom">`
    + (merged ? '<span class="hud-left">' : '')
    + `<button class="btn ghost sm" type="button" data-act="leave" data-t="shell.leave"></button>`
    + (merged ? `<span class="round-readout">${roundReadoutMarkup(view)}</span></span>` : '')
    + `<span class="roundstatus${status.mine ? ' mine' : ''}" data-anchor="status">`
    + (view.turnManaged
      ? (view.turnMessage
        ? `<span class="king-bottom-msg${view.turnMessage.phase === 'out' ? ' out' : ''}" data-motion-key="king-turn-${view.turnMessage.id}" data-turn-message="${view.turnMessage.id}" data-seat="${view.turnMessage.seat}" data-t="king.turn_of" data-p='${esc(JSON.stringify({ who: view.seatName(view.turnMessage.seat) }))}'></span>`
        : '') + '</span>'
      : view.announcement
        ? `<span data-t="${esc(status.key)}"${params} data-state-announcement>${esc(status.text)}</span></span>`
        : `<span data-t="${esc(status.key)}"${params}></span></span>`)
    + (merged ? scoreReceiptsMarkup(opts.scoreFlight, view, true) : '')
    + (merged ? '<span class="hud-right">' : '<span>')
    + `<button class="btn ghost sm" type="button" data-act="help" data-t="chrome.help"></button>`
    + (merged ? '<button class="btn ghost sm" type="button" data-act="sheet" data-t="chrome.scoresheet"></button>' : '')
    + `</span>`
    + '</div>';
}

/**
 * Clamps a long build marker to `head…tail` so a debug row never wraps.
 * @param {string} value
 * @param {number} head @param {number} tail
 * @returns {string}
 */
function clampMiddle(value, head, tail) {
  const s = String(value || '');
  return s.length > head + tail + 1 ? `${s.slice(0, head)}…${s.slice(-tail)}` : s;
}

/**
 * P4fit: the `Room / Seat / Token / Build / State` debug panel, collapsed by
 * default.
 * The panel and its toggle stay inside a fixed overlay, outside the footer.
 * Values are data (room code, seat index, token, FSM state).
 * @param {Record<string, unknown>} view
 * @param {{code?: string, state?: string, token?: string}} [opts]
 * @returns {string}
 */
export function debugPanelMarkup(view, opts = {}) {
  const you = Number(view.you);
  const token = String(opts.token || '');
  const shown = token ? `${token.slice(0, 4)}…${token.slice(-4)}` : '—';
  // Paulo wants the running build pinpointable from the device itself: the
  // asset token (#64) plus the git sha stamped by the server (cm-git-sha).
  // Both are clamped — the panel must stay one short line per row.
  const asset = clampMiddle(String(opts.asset || ''), 12, 4);
  const sha = String(opts.sha || '').slice(0, 7);
  const build = [asset, sha].filter(Boolean).join(' · ') || '—';
  // The overlay stays collapsed by default; no debug control is in the footer.
  const toggle = `<button class="btn ghost sm dbg-toggle" type="button" data-act="debug"`
    + ` aria-expanded="false" aria-controls="dbg-sheet" data-t="chrome.debug"></button>`;
  return `<div class="ov dbg" data-anchor="debug" role="status">`
    + `<div class="sheet dbg-sheet" id="dbg-sheet">`
    + `<h3 class="cm-overlay-head" data-t="chrome.debug"></h3>`
    + `<dl>`
    + `<dt data-t="shell.room"></dt><dd>${esc(opts.code || '—')}</dd>`
    + `<dt data-t="tbl.seat"></dt><dd>${Number.isFinite(you) ? you : '—'}</dd>`
    + `<dt data-t="dbg.token"></dt><dd>${esc(shown)}</dd>`
    + `<dt data-t="dbg.build"></dt><dd>${esc(build)}</dd>`
    + `<dt data-t="dbg.state"></dt><dd>${esc(opts.state || '—')}</dd>`
    + `</dl>`
    + `<button class="btn ghost sm cm-overlay-close" type="button" data-act="debug-close" data-t="help.close"></button>`
    + `</div>${toggle}</div>`;
}

/**
 * How-to-play overlay: only the current round's label, cost and shared rules.
 * @param {Record<string, unknown>} view
 * @returns {string}
 */
export function helpMarkup(view) {
  return '<div class="ov help" id="help" data-anchor="help" data-hand-region="above-fan">'
    + '<div class="sheet"><h3 class="cm-overlay-head" data-t="help.title"></h3>'
    + roundExplainerMarkup(view)
    + '<button class="btn cm-overlay-close" type="button" data-act="close-help" data-t="help.close"></button>'
    + '</div></div>';
}

/**
 * P4a (1): the connection-drop strip for MY OWN seat, folded by `dropState`.
 * It sits in a GAP band of the frozen vertical budget (idleZones), so it never
 * covers the hand fan or the trick slots, and it is a table line, not an
 * overlay. A local transport failure separately locks the fan and bid row.
 *
 *   · disconnected ⇒ `net.drop` plus the `round.resume` button, whose only
 *     action is the EXISTING §2 resume handshake with the seat's current token;
 *   · timeout rescue ⇒ reconnecting on the existing bearer, never a loss;
 *   · restored ⇒ resume acknowledgement AND private snapshot received;
 *   · expired / left ⇒ authoritative refusal / deliberate departure.
 * @param {Record<string, unknown>} view
 * @returns {string} '' when there is nothing to say
 */
export function dropStripMarkup(view) {
  if (view?.returnManaged) return '';
  if (view?.returnMarkup) return view.returnMarkup;
  const keys = stripKeys(view && view.drop);
  if (!keys) return '';
  const zone = idleZones();
  const state = String(/** @type {Record<string, unknown>} */ (view.drop).state);
  const button = keys.action && view.resumeAvailable !== false
    ? `<button class="btn sm" type="button" data-act="${esc(keys.action)}"`
      + ` data-t="${esc(keys.action)}" data-al="${esc(keys.action)}"></button>`
    : '';
  return `<div class="netstrip${keys.terminal ? ' terminal' : ''}" data-anchor="netstrip"`
    + ` data-drop="${esc(state)}" role="status"`
    + ` style="top:${round2(zone.strip.top)}px; height:${round2(zone.strip.height)}px;`
    + ` max-width:${round2(zone.strip.maxWidth)}px">`
    + `<span class="drop-line" data-t="${esc(keys.key)}"></span>${button}</div>`;
}

/**
 * P4a (2): the round-open banner — `round.banner` for ROUND_BANNER_MS whenever
 * a round is dealt. The six fixed negative rounds deal straight into play, so
 * with no auction to mark the start, this line is what makes it legible.
 * Pure presentation: `pointer-events:none` in styles.css, never a gate on
 * action sending, and reduce-motion shows the same line with no motion.
 * @param {Record<string, unknown>} view
 * @param {{params?: {a:number, b:number}|null}} [opts] the round that opened
 * @returns {string} '' when no round just opened
 */
export function roundBannerMarkup(view, opts = {}) {
  const params = opts.params || null;
  if (!params) return '';
  const zone = idleZones();
  const p = esc(JSON.stringify(params));
  return `<div class="roundbanner" data-anchor="roundbanner" role="status" aria-hidden="true"`
    + ` data-a="${esc(params.a)}" data-b="${esc(params.b)}"`
    + ` style="top:var(--round-top, ${round2(zone.banner.top)}px); height:${round2(zone.banner.height)}px;`
    + ` max-width:var(--round-width, ${round2(zone.banner.maxWidth)}px)">`
    + `<span data-t="round.banner" data-p='${p}'></span></div>`;
}

/**
 * King no longer overlays played-card notices on the felt.
 * @returns {string}
 */
export function moveNoticeMarkup() {
  return '';
}

/**
 * The whole table surface (what `mountTable` paints).
 * @param {Record<string, unknown>} view
 * @param {{code?: string, game?: string, state?: string, scale?: number,
 *          banner?: {a:number,b:number}|null}} [opts]
 * @returns {string}
 */
export function tableMarkup(view, opts = {}) {
  if (opts.replay && !view.replay) view = { ...view, replay: true };
  // P4c: on a portrait phone the felt BOX is the available row (the media
  // block flexes it), so the inline height is the fit engine's available
  // height — the felt fills the row and the dead band is absorbed. The pure
  // path (node pins) passes no viewport and keeps the reference box.
  const portraitBox = layoutTier(Number(opts.viewportW) || 0, Number(opts.viewportH) || 0) === 'portrait';
  const phone = Boolean(opts.phone ?? portraitBox);
  const box = portraitBox
    ? { w: Math.max(Number(opts.viewportW), opts.minimum?.width || 0),
      h: Math.max(0, Math.max(Number(opts.viewportH), opts.minimum?.height || 0)
      - measuredChrome({
        header: opts.header,
        topFrame: opts.topFrame,
        bottomFrame: opts.bottomFrame,
        hand: opts.hand,
        gaps: opts.gaps,
      }).chromeH) }
    : null;
  const merged = mergedHUD(opts);
  // measuredChrome deliberately rejects zero bands. Split the single 40px
  // bar across its two frame inputs, just as the short-tier measurement does.
  const feltOpts = merged ? { ...opts, topFrame: 20, bottomFrame: 20,
    gaps: Math.min(Number(opts.gaps) || PLAY_CHROME.gap, PLAY_CHROME.gap / 2) } : opts;
  return (merged ? '' : frameTopMarkup({ ...opts, phone, view }))
    // The full table owns furniture lifetime, including before the first hand.
    // Standalone felt/cross consumers retain their HUD-free rendering contract.
    + feltMarkup(view, { ...feltOpts, merged, ...(box ? { feltBox: box } : {}), furniture: true })
    + frameBottomMarkup(view, { ...opts, phone, merged })
    + debugPanelMarkup(view, opts) + helpMarkup(view)
    + (opts.scoreFlight && !opts.scoreFlight.launched && ['sum', 'flight', 'static'].includes(opts.scoreFlight.stage)
      ? scoreNumberMarkup(opts.scoreFlight.total, 'score-flight-sum', true) : '');
}

/**
 * @param {number} value
 * @returns {number}
 */
function round2(value) {
  return Math.round(Number(value) * 100) / 100;
}

// ---------------------------------------------------------------------------
// mounting (browser)
// ---------------------------------------------------------------------------

/**
 * @typedef {object} TableCtx
 * @property {Document} doc
 * @property {Element} host where the table paints (a <main> sized for it)
 * @property {import('./core.mjs').ProtocolClient} client
 * @property {(k: string, p?: Record<string, unknown>) => string} T
 * @property {() => void} openSettings retained mount option; only the app-bar gear opens settings
 * @property {(s: Record<string, unknown>) => void} [onSettings] re-render hook
 */

/**
 * Mount the table: paint the view model, translate the locale keys, and wire
 * the legal-move affordance (only `state.legal` codes are clickable; a click
 * sends action {"play":card}) plus the chrome buttons.
 * @param {TableCtx} ctx
 * @returns {{render: (view?: Record<string, unknown>) => void, view: Record<string, unknown>,
 *            attach: (hud?: {handle: (msg: Record<string, unknown>) => void}) => () => void,
 *            openHelp: () => void, closeHelp: () => void, setSheet: (rows: unknown) => void}}
 */
export function mountTable(ctx) {
  const C = { ...ctx };
  let furnitureHold = null;
  const restingLayout = kingLayoutCache();
  let compactFit = null;
  const moveSeats = seatMotion(C.doc, C.host, '.seatg');
  let contractRest = null;
  let lastContractFit = null;
  let penaltyFit = null;
  let contractFanOverlap = 0;
  /** the King HUD handed over by attach(); it owns the K1/K3 overlays */
  let hudRef = null;
  /** @type {Record<string, unknown>} */
  let view = buildView({ state: C.client.lastState, you: C.client.seat, roster: C.client.room.seats });
  /** @type {unknown} */
  let sheetRows = null;
  /**
   * P4a presentation state — moments, not authority, so it never enters the
   * view model: `banner` holds the params of the round that just opened while
   * the banner is up, `bannerIndex` the round already announced (a snapshot of
   * the SAME round never re-fires it), `timer` the auto-hide, and `resumeSent`
   * guards one Return-to-table handshake per drop.
   */
  /** P4b: the PREVIOUS snapshot's tricks_won, kept in this closure (it is not
   *  part of buildView's input fold) so the diff names the trick winner. */
  let prevTricksWon = /** @type {Record<string, number>|null} */ (view.tricksWon);
  // Presentation moments outlive the event fold and its following snapshot.
  const moments = { notice: null, noticeId: 0, pop: null, popId: 0, collectId: 0, collected: {}, score: null, scoreId: 0 };
  /** Exiting-cross choreography: keeps the collect flight alive across a trick boundary (Paulo 2026-11-21). */
  let choreo = null;
  /** @type {Element|null} the ghosted exit cross, re-appended by every render */
  let exitGhost = null;
  const dropExitGhost = () => { if (exitGhost) { exitGhost.remove(); exitGhost = null; } };
  /** Airborne sums survive scoring takeovers, but not resync/new-hand cleanup.
   * Each flight owns its actual completion and bounded missing-event watchdog.
   * Several promises can overlap at bot cadence (Paulo Laureano's Safari case).
   */
  const scoreFlights = new Set();
  const flightMounted = (el) => {
    for (let node = el; node; node = node.parentElement || node.parentNode) {
      if (node === C.host) return true;
    }
    return false;
  };
  const finishScoreFlight = (flight) => {
    if (!scoreFlights.delete(flight)) return;
    flight.stop?.();
    flight.effect.cancel();
    if (flightMounted(flight.el)) flight.el.remove();
  };
  const scoreAnimations = new Set();
  const rendererTimers = new Set();
  const scoreTimers = new Set();
  const seenScoreLabels = new WeakSet();
  let emotes = [];
  let previousScores = null;
  let scoreSnapshot = C.client.lastState;
  let pendingScore = null;
  let scorePulseId = 0;
  const emotePops = new Map();
  const seenCards = new WeakSet();
  const seenHand = new WeakSet();
  const animations = new Set();
  const trickEffects = new Set();
  let staticTrickSnapshot = false;
  let disposed = false;
  let handBoundaryHeld = false;
  const pendingHud = [];
  const announcements = stateAnnouncement({
    later,
    clearLater,
    changed: () => render(),
  });
  const turnMessages = createKingTurnMessages({
    later,
    clearLater,
    changed: () => render(),
    reduced: () => reduceMotionPref(C),
    acknowledge: (turn) => {
      if (Number.isSafeInteger(turn) && !tableClock(C.client) && C.client.open !== false)
        C.client.send({ t: 'presentation_done', turn });
    },
  });
  function notifyHud(msg) {
    if (handBoundaryHeld) pendingHud.push(msg);
    else hudRef?.handle?.(msg);
  }
  let stopCollection = () => {};
  const presentation = trickPresentation({ changed: () => render(), collect: collectWinner });
  presentation.sync(view.plays);

  /** Invalidate visual work BEFORE cancelling effects (cancel can complete). */
  function resetTrickMotion(plays = {}) {
    presentation.reset(plays);
    stopCollection();
    stopCollection = () => {};
    ++moments.collectId;
    ++moments.popId;
    moments.pop = null;
    moments.collected = {};
    choreo = null;
    dropExitGhost();
    staticTrickSnapshot = true;
    for (const animation of [...trickEffects]) animation.cancel();
  }

  const idle = {
    banner: /** @type {{a:number,b:number}|null} */ (null),
    bannerIndex: numberOr(view.handIndex, null),
    timer: /** @type {unknown} */ (null),
    resumeSent: false,
  };
  /** My seat survives timeout rescue; explicit leave clears the credential. */
  let seatRef = numberOr(C.client.seat, 0);
  /** a drop the transport told us about before any server frame arrived. */
  let localDrop = /** @type {{seat:number, state:string, reason:string}|null} */ (null);
  let transportDown = C.client.open === false;
  const returning = C.returning || createReturnStatus(C.client, () => render());

  /** @returns {Record<string, unknown>} the live view model */
  function current() {
    return view;
  }

  /** Cancel a renderer timer using the same clock that scheduled it. */
  function clearLater(timer) {
    rendererTimers.delete(timer);
    scoreTimers.delete(timer);
    if (tableClock(C.client)) tableClock(C.client).cancel(timer);
    else (C.doc.defaultView?.clearTimeout || clearTimeout)(timer);
  }

  /**
   * Timer seam that works in the browser and in the node pins (the same one
   * flashRescue already uses).
   * @param {Function} fn @param {number} ms
   */
  function later(fn, ms) {
    const win = C.doc && C.doc.defaultView;
    let timer;
    const guarded = () => {
      rendererTimers.delete(timer);
      scoreTimers.delete(timer);
      if (!disposed) fn();
    };
    if (tableClock(C.client)) timer = tableClock(C.client).later(guarded, ms);
    else if (win && typeof win.setTimeout === 'function') timer = win.setTimeout(guarded, ms);
    else if (typeof setTimeout === 'function') timer = setTimeout(guarded, ms);
    if (timer !== undefined) rendererTimers.add(timer);
    return timer;
  }

  /** Score phases belong to the current score, not a later replay snapshot. */
  function scoreLater(fn, ms) {
    const timer = later(fn, ms);
    if (timer !== undefined) scoreTimers.add(timer);
    return timer;
  }

  /**
   * @param {Record<string, unknown>} [next]
   * @returns {void}
   */
  /** Device tier and minimum authored extent are independent inputs. */
  function viewport() {
    const { width: w, height: h } = kingDeviceViewport(C.doc);
    const stage = w && h ? kingPlayViewport(w, h) : null;
    const minimum = { width: stage?.viewportW || w, height: stage?.viewportH || h };
    // The short renderer survives expansion; the wide-portrait gap instead
    // enters the measured tablet floor. Never infer either from compact-table.
    return { viewportW: isShortBox(w, h) ? w : minimum.width,
      viewportH: isShortBox(w, h) ? h : minimum.height, minimum, fitted: stage?.profile };
  }

  /**
   * P4c: is the live surface a PHONE box? Portrait (h > w) or a short
   * landscape phone box — the same tier split the fit engine uses.
   * @returns {boolean}
   */
  function isPhoneBox() {
    const { width: w, height: h } = kingDeviceViewport(C.doc);
    if (!w || !h) return false;
    return h > w || isShortBox(w, h);
  }

  /**
   * P4c: the felt BOX the render should author. On a portrait phone the box
   * is viewport-owned (the media block flexes it to the row), so the inline
   * height is the row the fit engine measured — the felt fills the #table
   * row and the dead band under the bottom frame is the felt's to absorb.
   * Desktop/short keep the fit engine's own box.
   * @param {{feltW: number, feltH: number}} fit layout.fitScale result
   * @returns {{w: number, h: number}}
   */
  function feltBoxFor(fit) {
    const win = C.doc && C.doc.defaultView;
    const portrait = win && typeof win.innerWidth === 'number'
      && win.innerHeight > win.innerWidth;
    if (!portrait) return { w: fit.feltW, h: fit.feltH };
    const bands = measureChromeBands();
    const chrome = measuredChrome(bands).chromeH;
    return { w: fit.feltW, h: Math.max(fit.feltH, Math.round(fit.availH)) };
  }

  let lastTableMarkup = null;
  let lastTransportDown = null;

  function render(next) {
    syncKingStage(C.doc, true);
    if (next) view = next;
    if (reduceMotionPref(C) && (presentation.collecting || presentation.blocked)) {
      resetTrickMotion(view.plays);
    }
    const visualPlays = presentation.plays;
    if (reduceMotionPref(C)) {
      for (const flight of scoreFlights) finishScoreFlight(flight);
      if (moments.score) {
        moments.score.stopArrival?.();
        moments.score.stage = 'static';
        moments.score.launched = false;
        for (const animation of scoreAnimations) animation.cancel();
        scoreAnimations.clear();
      }
    }
    view.transportDown = transportDown;
    view.resumeAvailable = Boolean(C.client.token);
    view.returnManaged = Boolean(C.returning && returning.status?.state === 'reconnecting');
    view.returnMarkup = returning.markup(C.T);
    if (returning.status?.state === 'reconnecting') {
      view.returnMarkup = view.returnMarkup.replace('class="return-status"', 'class="netstrip return-status"');
      if (transportDown) {
        view.returnMarkup = view.returnMarkup.replace('</div>',
          '<span class="drop-line" data-t="net.drop"></span></div>');
      }
    }
    // Historical connected-seat events cannot erase a transport failure.
    if (transportDown) {
      view.drop = localDrop || { seat: seatRef, state: 'disconnected', reason: 'socket' };
      C.host.setAttribute?.('data-transport-down', '');
    } else C.host.removeAttribute?.('data-transport-down');
    C.host.classList.add('table-surface');
    // Keep the protocol/event fold intact while resolving locale-derived self
    // names again for the status line on a presentation-only repaint.
    const lastBid = (view.auction?.history || []).findLast((entry) => !entry.passed && entry.bid);
    const displayView = view.unnamedSelf ? {
      ...view,
      beneficiadoName: view.beneficiado === view.you ? C.T(view.replay ? 'seat.bottom' : 'seat.me') : view.beneficiadoName,
      bidderName: lastBid?.seat === view.you ? C.T(view.replay ? 'seat.bottom' : 'seat.me') : view.bidderName,
    } : view;
    const status = statusLine(displayView);
    const announcement = announcements.offer({ ...status, text: C.T(status.key, status.params || {}) });
    // Do not reveal the next hand/auction (including its HUD) until the
    // published hand-end sentence has had its full reading interval.
    handBoundaryHeld = announcements.locked && announcement.key.startsWith('status.next_')
      && displayView.phase !== 'hand_end';
    if (handBoundaryHeld) return;
    const turnManaged = displayView.phase === 'playing'
      && (turnMessages.current || Number.isInteger(displayView.expectedSeat) || C.client.lastState?.turn_revision)
      && !(announcements.locked && announcement.key.startsWith('status.auction'));
    if (turnManaged) {
      const st = C.client.lastState || {};
      const actor = displayView.expectedSeat;
      const token = Number.isSafeInteger(st.turn_revision) && st.turn_revision > 0
        ? st.turn_revision : `legacy:${st.hand_index}:${st.trick_number}:${JSON.stringify(st.trick || {})}:${actor}`;
      const row = displayView.roster?.find((r) => Number(r.i) === actor);
      const bot = st.turn_bot === true || (st.turn_revision == null && row?.conn === 'bot');
      turnMessages.turn(Number.isInteger(actor) ? { seat: actor, bot, token } : null);
    } else if (displayView.phase !== 'playing') turnMessages.turn(null);
    const html = tableMarkup({ ...displayView, announcement, turnManaged,
      turnMessage: turnMessages.current, plays: visualPlays }, {
      code: String(C.client.room.code || ''),
      game: String(C.client.room.game || 'king'),
      state: C.client.state,
      token: String(C.client.token || ''),
      asset: assetVersion(),
      sha: gitSha(),
      banner: idle.banner,
      notice: moments.notice,
      pop: moments.pop,
      collected: presentation.blocked ? {} : moments.collected,
      scoreFlight: moments.score,
      emotes,
      T: C.T,
      previousScores,
      phone: isPhoneBox(),
      trickSize: trickGrowth?.size,
      ...viewport(),
      ...measureChromeBands(),
    });
    // A post-render transport lock is not part of the source markup; recovery
    // must remove it even when the server's visible model is unchanged.
    const transportLocked = Boolean(C.host.hasAttribute?.('data-transport-down'));
    const unchanged = html === lastTableMarkup && transportLocked === lastTransportDown;
    // Parse off-tree, then reconcile keyed nodes. Never replace a live felt.
    if (!unchanged && C.doc.createElement && C.host.firstChild) {
      const template = C.doc.createElement('template');
      template.innerHTML = html;
      const source = C.doc.createElement('div');
      source.append(template.content);
      // Local presentation timers repaint too, without a HUD resync. Keep
      // reading overlays open (and keyed) until their explicit dismissal.
      const sheet = C.host.querySelector('.ov.sheet-ov');
      if (sheet) source.append(sheet.cloneNode(true));
      // The HUD owns the auction lifecycle. Presentation-only repaints (for
      // example the round banner expiring) must not erase its open bid dock.
      const auction = C.host.querySelector('.auction-dock');
      if (auction) source.append(auction.cloneNode(true));
      // #85: the tight-display auction chip is the SAME kind of HUD-owned
      // imperative furniture (measured position, not table markup), so it is
      // carried through the reconcile next to its panel — without it every
      // presentation repaint erases the only way back to a folded panel.
      const aucChip = C.host.querySelector('.auc-chip');
      if (aucChip) source.append(aucChip.cloneNode(true));
      if (C.host.querySelector('.ov.help')?.classList.contains('open')) {
        source.querySelector('.ov.help')?.classList.add('open');
      }
      // The trick the new lead is about to replace keeps animating: its
      // cross is parked inside the felt as a ghost — the SAME nodes, with
      // any flight in progress — until its collect-to-pile completes
      // (Paulo 2026-11-21: at live cadence the outgoing cards blinked out
      // mid-choreography when the next lead re-rendered the centre).
      if (!exitGhost && choreo && choreo.collectId === moments.collectId) {
        const cross = liveTricks(C.host)[0];
        const token = (p) => (typeof p === 'string' ? p : p?.card);
        const staying = new Set([...Object.values(visualPlays || {}),
          ...Object.values(presentation.blocked ? {} : moments.collected)].map(token));
        if (cross && [...cross.querySelectorAll('.slot .card')]
          .some((card) => !staying.has(card.getAttribute('data-card')))) {
          exitGhost = cross;
          exitGhost.classList.add('trick-exit');
          exitGhost.setAttribute('data-motion-key',
            `trick-exit-${view.handIndex ?? 0}-${moments.collectId}`);
          // Score labels belong to the score sequence (mini cross, flight),
          // not to the exit choreography: they must not freeze inside the ghost.
          for (const sel of ['.score-card', '.score-number']) {
            for (const label of exitGhost.querySelectorAll(sel)) label.remove();
          }
          exitGhost.remove();
        }
      }
      // Keep the host's own attributes; only reconcile its children.
      for (const attr of [...C.host.attributes]) source.setAttribute(attr.name, attr.value);
      // Preserve the native compact disclosure across public snapshots, but
      // never carry its open state into another round.
      const penalties = C.host.querySelector('.played-penalties');
      const nextPenalties = source.querySelector('.played-penalties');
      if (penalties && nextPenalties
        && penalties.getAttribute('data-round') === nextPenalties.getAttribute('data-round')) {
        if (penalties.open) nextPenalties.setAttribute('open', '');
        if (penalties.classList.contains('compact')) nextPenalties.classList.add('compact');
      }
      // Keep fitted cross styles on keyed nodes: round-tripping their CSSOM
      // serialization through the markup loses fractional layout precision.
      const currentCross = liveTricks(C.host)[0], nextCross = liveTricks(source)[0];
      if (currentCross && nextCross) {
        const keepStyle = (current, next) => {
          if (!current || !next) return;
          const style = current.getAttribute('style');
          if (style === null) next.removeAttribute('style'); else next.setAttribute('style', style);
        };
        keepStyle(currentCross, nextCross);
        for (const name of ['left', 'right', 'top', 'bottom']) {
          const selector = `[data-slot="${name}"]`;
          keepStyle(currentCross.querySelector(selector), nextCross.querySelector(selector));
        }
      }
      patchTable(C.host, source, new Set([...scoreFlights].map(flight => flight.el)));
      if (exitGhost) {
        const felt = C.host.querySelector('.felt');
        if (felt) felt.append(exitGhost);
        else dropExitGhost();
      }
    } else if (!unchanged) C.host.innerHTML = html;
    lastTableMarkup = html;
    lastTransportDown = transportLocked;
    disableTransportControls(C.host);
    for (const seat of emotePops.keys()) {
      const chip = C.host.querySelector(`.chip[data-seat="${seat}"]`);
      if (chip) chip.classList.add('emote-pop');
    }
    translate(C.doc, C.T);
    announcements.published();
    for (const msg of pendingHud.splice(0)) hudRef?.handle?.(msg);
    for (const el of C.host.querySelectorAll('[data-al]')) {
      el.setAttribute('aria-label', C.T(el.getAttribute('data-al')));
    }
    const now = C.host.querySelector('[data-now-key]');
    if (now) now.setAttribute('data-now', C.T(now.getAttribute('data-now-key')));
    // Reconciliation writes fresh inline styles on every snapshot, not just
    // resize. Reapply the SAME complete layout before measuring flight ends.
    applyFit();
    animateNewCards();
    moveSeats();
    animateScore();
    if (tableClock(C.client)) {
      for (const cell of C.host.querySelectorAll('.score-cell-changed')) {
        for (const effect of cell.getAnimations?.() || []) trackReplayCSS(effect);
      }
    }
    if (idle.banner) armBannerHide();
    // P4c: the overlays (help, debug, sheet) are position:fixed — they must
    // never contribute to the page scroll height (the no-scroll contract).
    containOverlays();
    furnitureHold?.refresh();
    // HUD nodes are outside tableMarkup and reconciliation removes them.
    // Motion-only renders must restore them too. Collection and the score
    // presentation have independent lifecycles; both must settle at game over.
    // Reduction settles the score as static, even if motion is later restored.
    hudRef?.handle?.({ t: 'trick_motion', pending: presentation.settling
      || Boolean((moments.score && moments.score.stage !== 'static') || scoreFlights.size) });
    C.afterRender?.();
  }

  /** CSS score feedback must pause with replay and be cancelled on detach. */
  function trackReplayCSS(effect) {
    const clock = tableClock(C.client);
    if (!clock || clock.animations.has(effect)) return;
    animations.add(effect);
    effect.finished?.catch(() => {}).finally(() => animations.delete(effect));
    clock.track(effect);
  }

  /** Track only active Web Animations; finished effects never accumulate. */
  function track(animation, trick = false) {
    if (!animation) return;
    animations.add(animation);
    tableClock(C.client)?.track(animation);
    if (trick) trickEffects.add(animation);
    animation.onfinish = () => {
      animations.delete(animation);
      trickEffects.delete(animation);
      // A collected card holds at the pile until its node is removed by the
      // presentation timer; cancelling its fill would flash it back in-slot.
      if (animation.effect?.getTiming().fill !== 'forwards') animation.cancel();
    };
    animation.oncancel = () => { animations.delete(animation); trickEffects.delete(animation); };
  }

  /** Resolve shared motion tokens once per render/collection. */
  function motionOptions() {
    const style = C.doc.defaultView?.getComputedStyle?.(C.host);
    const seconds = parseFloat(style?.getPropertyValue('--cm-motion-card') || '.832');
    return {
      duration: Number.isFinite(seconds) ? seconds * 1000 : 832,
      easing: style?.getPropertyValue('--cm-ease-out').trim() || 'cubic-bezier(.2,.8,.2,1)',
    };
  }

  /** New keyed nodes alone travel. A following snapshot keeps the same node. */
  function animateNewCards() {
    const reduced = reduceMotionPref(C);
    if (reduced) for (const animation of animations) animation.cancel();
    let options;
    const seats = new Map();
    function flightSeat(id) {
      if (!seats.has(id)) {
        const seat = C.host.querySelector(`.seatg[data-seat="${id}"]`);
        seats.set(id, { seat, seatRect: seat?.getBoundingClientRect?.() });
      }
      return seats.get(id);
    }
    const buttons = C.host.querySelectorAll('.hand .cardbtn');
    let viewerCardWidth;
    const miniOn = Boolean(C.host.querySelector('.trick-mini'));
    const feltEl = C.host.querySelector('.felt');
    const startScale = feltEl?.getAttribute('data-tier') === 'portrait'
      ? Number(feltEl.getAttribute('data-scale')) || 1 : 1;
    for (const trickEl of liveTricks(C.host)) {
      // The next cross may be keyed/mounted while the outgoing ghost flies,
      // but must not flash at its destination or start a flight yet.
      trickEl.style.visibility = presentation.blocked ? 'hidden' : '';
      for (const card of trickEl.querySelectorAll('.slot .card')) {
        if (presentation.blocked || seenCards.has(card)) continue;
        const slot = card.parentElement;
        // A card already mid-collection stays put — and crucially nothing is
        // ever added to seenCards before a bail-out: a card marked seen while
        // a skip swallowed its flight can never fly again (Paulo's Safari
        // video 2026-11-21: whole tricks teleporting onto the table).
        if (moments.collected[slot.getAttribute('data-seat')]?.card === card.getAttribute('data-card')) continue;
        if (miniOn) continue;
        seenCards.add(card);
        if (!reduced && !staticTrickSnapshot) {
          const id = slot.getAttribute('data-seat');
          const { seat, seatRect } = flightSeat(id);
          // #189: an enlarged destination must not enlarge the source too.
          // Read the untransformed source tier, not an airborne card's bounds.
          const sourceWidth = Number(id) === view.you
            ? (viewerCardWidth ??= buttons[0]?.offsetWidth) : seat?.querySelector('.mini')?.offsetWidth;
          const destinationWidth = card.offsetWidth;
          const incomingScale = trickGrowth?.key === 'king-playing' && sourceWidth && destinationWidth
            ? sourceWidth / destinationWidth : startScale;
          options ??= motionOptions();
          track(flyCard(card, seat, { ...options, seatRect, startScale: incomingScale, precise: true }), true);
        }
      }
    }
    staticTrickSnapshot = false;
    // A portrait fan reaches both edges at the support floor. Keep its
    // deal flight inside those bounds rather than bouncing past its target.
    const overshoot = feltEl?.getAttribute('data-tier') === 'portrait' ? 0 : .025;
    const deal = [];
    let index = 0;
    for (const button of buttons) {
      if (seenHand.has(button)) continue;
      seenHand.add(button);
      const face = !reduced && button.querySelector('.card');
      if (face?.animate) deal.push({ face, delay: index * 50, endRect: face.getBoundingClientRect(),
        localSize: { width: face.offsetWidth, height: face.offsetHeight } });
      index += 1;
    }
    if (deal.length) {
      const { seat, seatRect } = flightSeat(String(view.you));
      options ??= motionOptions();
      for (const { face, delay, endRect, localSize } of deal)
        track(flyCard(face, seat, { ...options, overshoot, delay, endRect, seatRect, localSize }));
    }
  }

  /** One latest notice, hidden by elapsed presentation time, never a snapshot. */
  function showNotice(msg) {
    const id = ++moments.noticeId;
    moments.notice = { seat: Number(msg.seat), card: String(msg.card || '') };
    later(() => {
      if (id !== moments.noticeId) return;
      moments.notice = null;
      render();
    }, 5000);
  }

  /** Cancel presentation callbacks/effects before a new trick, round or detach. */
  function clearScore(resetFlights = false) {
    ++moments.scoreId;
    for (const timer of scoreTimers) clearLater(timer);
    moments.score?.stopArrival?.();
    moments.score = null;
    for (const animation of scoreAnimations) animation.cancel();
    scoreAnimations.clear();
    if (resetFlights) {
      pendingScore = null;
      for (const flight of scoreFlights) finishScoreFlight(flight);
    }
  }

  /** Only an actual landing (or the existing bounded fallback) earns a receipt. */
  function arriveScore(id) {
    if (id !== moments.scoreId || moments.score?.stage !== 'flight') return false;
    const remaining = [...scoreFlights].filter(flight => flight.id === id);
    if (remaining.some(flight => ['running', 'paused'].includes(flight.effect.playState))) return false;
    for (const flight of remaining) finishScoreFlight(flight);
    moments.score.stage = 'arrived';
    render();
    return true;
  }

  /**
   * Cancel the live sequence before a new score takes over — but points that
   * a trick already promised still reach the board: a sum that has not taken
   * off is fast-forwarded into its flight (its own removal timer then owns
   * the element) instead of being silently cancelled by the takeover. This
   * is the production-cadence half of Paulo's Safari observation (2026-11-21
   * telemetry: every trick_won cleared a live labels/sum sequence).
   */
  function supersedeScore() {
    const score = moments.score;
    if (score && !reduceMotionPref(C)
      && (score.stage === 'labels' || score.stage === 'sum')) {
      score.stage = 'flight';
      render(); // animateScore() draws the sum and launches its flight
    }
    clearScore();
  }

  /** Fold score data locally; snapshots never become a second score authority. */
  function showScore(winner, completed, wait) {
    // Validate BEFORE superseding: a junk or repeated frame must not tear
    // down a live sequence when it has nothing to show.
    const plays = completed?.plays || Object.values(view.plays);
    if (plays.length !== 4 || plays.some((play) => !play.card)) return;
    const points = computeTrickPoints({ contract: view.contract, cards: plays,
      trickIndex: completed?.number || view.trickNumber || 1 });
    if (!points.total) return;
    // Trick cards explain the labels, but only the next supplied score diff
    // can authorize a flight. A trick winner is not a score destination.
    pendingScore = { ...points, wait,
      perSeat: Object.fromEntries(plays.map((play, i) => [play.seat, points.perCard[i]])) };
  }

  /** Start one presentation per authoritative settlement, including batched rows. */
  function settleScore(changes) {
    if (!changes.length || C.client.room.game !== 'king') return;
    // A moving prefix (notably last-two-tricks) can change several rows or
    // disagree with the card labels. Present those as generic score changes.
    const pending = changes.length === 1 && pendingScore?.total === changes[0].delta ? pendingScore : null;
    pendingScore = null;
    supersedeScore();
    const id = moments.scoreId;
    const total = changes.reduce((sum, change) => sum + change.delta, 0);
    moments.score = { perCard: [], perTrick: 0, perSeat: {}, ...pending,
      total, targets: changes, winner: changes[0].seat, stage: pending ? 'labels' : 'sum' };
    const wait = pending?.wait || 0;
    if (reduceMotionPref(C)) { moments.score.stage = 'static'; return; }
    const { duration } = motionOptions();
    // Label fade shares D18's card token; only the specified half-second sum
    // emphasis is fixed. Score work never delays input or the next trick.
    const phase = (stage, delay) => scoreLater(() => {
      if (id !== moments.scoreId || !moments.score || moments.score.stage === 'static') return;
      moments.score.stage = stage;
      render();
    }, delay);
    const sumAt = pending ? wait + duration : 0;
    if (pending) phase('sum', sumAt);
    phase('flight', sumAt + SCORE_SUM_PULSE_MS);
    // Legacy/no-WAAPI hosts retain their nominal phase. A real running or
    // paused flight owns its landing; elapsed travel time is not completion.
    scoreLater(() => {
      if ([...scoreFlights].some((flight) => flight.id === id
        && ['running', 'paused'].includes(flight.effect.playState))) return;
      arriveScore(id);
    }, sumAt + SCORE_SUM_PULSE_MS + duration);
  }

  /** Animate only fresh labels/stages; keyed snapshots cannot restart a flight. */
  function animateScore() {
    const score = moments.score;
    if (!score || reduceMotionPref(C)) return;
    const options = motionOptions();
    const remember = (animation) => {
      if (!animation) return;
      scoreAnimations.add(animation);
      track(animation);
    };
    for (const trickEl of liveTricks(C.host)) {
      for (const label of trickEl.querySelectorAll('.score-number')) {
        if (seenScoreLabels.has(label)) continue;
        seenScoreLabels.add(label);
        if (score.stage === 'labels') remember(label.animate?.([{ opacity: 0 }, { opacity: 1 }], options));
      }
    }
    if (score.animatedStage === score.stage) return;
    score.animatedStage = score.stage;
    const sum = [...C.host.querySelectorAll('.score-flight-sum')]
      .find((el) => !el.hasAttribute('data-score-seat'));
    if (score.stage === 'sum') {
      remember(sum?.animate?.([{ opacity: 0, transform: 'scale(.85)' },
        { opacity: 1, transform: 'scale(1.25)', offset: .5 },
        { opacity: 1, transform: 'none' }], { ...options, duration: SCORE_SUM_PULSE_MS }));
    } else if (score.stage === 'flight') {
      const targets = scoreRowTargets(C.host, score.targets || []);
      // Clone before starting any motion, so all rows share the same measured
      // centre origin (not another flight's in-progress transformed bounds).
      const sources = targets.map((target, index) => {
        const el = index === 0 ? sum : sum?.cloneNode(true);
        if (el && index) C.host.append(el);
        if (el) {
          el.setAttribute('data-score-seat', String(target.seat));
          el.setAttribute('data-motion-key', `score-${moments.scoreId}-${target.seat}`);
          el.textContent = signed(target.delta);
          el.classList.remove('neg', 'pos');
          el.classList.add(target.delta < 0 ? 'neg' : 'pos');
        }
        return { ...target, el };
      });
      score.launched = true;
      for (const {element, el} of sources) {
        const flight = flyCard(el, element, { ...options, collect: true, pileScale: .45, precise: true });
        if (!flight) continue;
        // A takeover cancels pending phases, not an airborne score promise.
        track(flight);
        const airborne = { el, effect: flight, id: moments.scoreId, stop: null };
        scoreFlights.add(airborne);
        airborne.stop = afterAnimations([flight], {
          later, clearLater,
          // WAAPI finishes on a display frame; at replay speed the watchdog's
          // virtual-time margin also shrinks. Allow several frames at 4× so it
          // cannot cancel a healthy flight just before its finish event.
          timeout: options.duration + 600,
          done: () => {
            finishScoreFlight(airborne);
            const rendered = arriveScore(airborne.id);
            // An older flight may be the last outstanding promise after takeover.
            if (!rendered) render();
          },
        });
      }
    } else if (score.stage === 'arrived') {
      // Arrival owns its cleanup from the ACTUAL landing, not the nominal
      // flight schedule: a late landing must not truncate real CSS feedback.
      const effects = [...C.host.querySelectorAll('.score-flight-arrived')]
        .flatMap((el) => el.getAnimations?.() || []);
      const id = moments.scoreId;
      for (const effect of effects) trackReplayCSS(effect);
      const done = () => {
        if (id !== moments.scoreId || moments.score?.stage !== 'arrived') return;
        clearScore();
        render();
      };
      if (effects.length) {
        score.stopArrival = afterAnimations(effects, {
          later, clearLater, timeout: options.duration, done,
        });
      } else {
        // Legacy/no-Animation hosts still terminate, with the same bounded
        // receipt duration, also measured from the actual arrival render.
        const timer = later(done, options.duration);
        score.stopArrival = () => clearLater(timer);
      }
    }
  }

  /** Land, hold the pulsing winner, then collect before showing D20's mini cross. */
  function showWinner(winner, completed = null) {
    if (!winner) return;
    const identity = `${view.handIndex}:${winner.seat}:${winner.trick}`;
    if (moments.pop?.identity === identity) return;
    // Score promises keep their independent lifecycle, including takeover.
    showScore(winner, completed, landingWait());
    presentation.win({ ...winner, identity }, view.plays);
  }

  function landingWait() {
    return Math.ceil(Math.max(0, ...liveTricks(C.host).flatMap((trickEl) =>
      [...trickEl.querySelectorAll('.slot .card')]).flatMap((card) => (card.getAnimations?.() || [])
      .filter((animation) => animation.playState === 'running')
      .map((animation) => Math.max(0, Number(animation.effect?.getTiming().duration || 0)
        - Number(animation.currentTime || 0))))));
  }

  function collectWinner(group, done) {
    const winner = group.winner;
    const identity = winner.identity;
    const id = ++moments.popId;
    const collectId = ++moments.collectId;
    moments.collected = { ...group.plays };
    dropExitGhost();
    const seat = C.host.querySelector(`.seatg[data-seat="${winner.seat}"]`);
    const options = motionOptions();
    const trickEls = liveTricks(C.host);
    const cards = trickEls.flatMap((trickEl) => [...trickEl.querySelectorAll('.slot .card')]);
    // The final play and trick_won can arrive back-to-back. Let that card
    // finish travelling before starting its full winner-pulse hold.
    const wait = landingWait();
    const effects = [];
    const finish = () => {
      if (collectId !== moments.collectId) return;
      stopCollection();
      stopCollection = () => {};
      choreo = null;
      moments.collected = {};
      dropExitGhost();
      // End held fills and stalled effects before releasing the next trick.
      for (const effect of effects) effect.cancel();
      done();
    };
    moments.pop = { ...winner, identity, pulsing: wait === 0 };
    const collectDelay = wait + TRICK_HOLD_MS;
    const removalDelay = collectDelay + options.duration;
    const collect = () => {
      if (collectId !== moments.collectId || reduceMotionPref(C)) return;
      // The card nodes are the ghost's when the cross was replaced: same
      // objects, still mounted, so the flight below lands on the ghost.
      // F5 shrinks into the seat stack's rendered mini tier; an unmeasurable
      // mini (hidden dock, zero rect) keeps D18's .45 pile constant.
      const mini = seat?.querySelector('.mini');
      const miniRect = mini?.getBoundingClientRect();
      const miniW = miniRect?.width || 0;
      const stack = seat?.querySelector('.stack');
      // Compact phones replace the minis with a count circle. Collection
      // still lands on that stack, not halfway between it and the name box.
      const stackRect = !miniW && stack?.getBoundingClientRect();
      const target = miniW ? mini : stackRect?.width ? stack : seat;
      const targetRect = miniW ? miniRect : stackRect?.width ? stackRect : seat?.getBoundingClientRect?.();
      const paintedWidths = cards.map(card => card.getBoundingClientRect().width);
      for (const card of cards) card.classList.remove('won-pop');
      const flights = cards.map((card, i) => {
        const endRect = card.getBoundingClientRect();
        const css = card.ownerDocument?.defaultView?.getComputedStyle?.(card);
        const localSize = css?.boxSizing === 'border-box'
          ? { width: parseFloat(css.width), height: parseFloat(css.height) }
          : { width: card.offsetWidth, height: card.offsetHeight };
        return { card, endRect, localSize, paintedWidth: paintedWidths[i] };
      });
      for (const { card, endRect, localSize, paintedWidth } of flights) {
        const width = endRect.width;
        const startScale = width ? paintedWidth / width : 1;
        const pileScale = miniW && width ? miniW / width : .45;
        const effect = flyCard(card, target, { ...options, collect: true, startScale, pileScale,
          precise: true, endRect, seatRect: targetRect, localSize });
        track(effect, true);
        if (effect) effects.push(effect);
      }
      stopCollection = afterAnimations(effects, {
        later, clearLater,
        timeout: options.duration + 250, done: finish,
      });
    };
    // Reduced motion goes directly to the same final layout, without a fade.
    if (reduceMotionPref(C)) { moments.collected = {}; done(); }
    else {
      choreo = { collectId };
      if (wait > 0) later(() => {
        if (collectId !== moments.collectId || id !== moments.popId) return;
        moments.pop.pulsing = true;
        render();
      }, wait);
      later(collect, collectDelay);
      later(() => {
        // Legacy/no-WAAPI hosts have no completion event. Real running
        // effects must finish (or hit the bounded watchdog), not a guessed clock.
        if (!effects.some((effect) => effect.playState === 'running')) finish();
      }, removalDelay);
    }
    later(() => {
      if (id !== moments.popId) return;
      moments.pop = null;
      render();
    }, Math.max(1400, removalDelay));
    render();
  }

  /**
   * P4a: the banner auto-hides after ROUND_BANNER_MS (~2.5s — a table line,
   * not the 5s suecaria notice). It never blocks anything: the line carries
   * `pointer-events:none`, and the fan and the bid row stay clickable the
   * whole time it is up.
   * @returns {void}
   */
  function armBannerHide() {
    if (idle.timer !== null) return;
    idle.timer = later(() => {
      idle.timer = null;
      idle.banner = null;
      render();
    }, ROUND_BANNER_MS);
  }

  /**
   * P4a: open a round on the felt — the banner trigger. Called when
   * `hand_started` arrives and when a snapshot lands on a hand_index the table
   * has not announced yet, so the start of every round is legible even for the
   * six fixed negative rounds that deal straight into play.
   * @param {number|null|undefined} index wire (0-based) hand index
   * @returns {boolean} true when a banner was raised
   */
  function openRound(index) {
    const n = numberOr(index, null);
    if (n === null || n < 0 || idle.bannerIndex === n) return false;
    idle.bannerIndex = n;
    const total = Number(view.handsTotal);
    idle.banner = { a: n + 1, b: Number.isFinite(total) ? total : 10 };
    return true;
  }

  /**
   * P4a: Return-to-table = the EXISTING §2 resume handshake, re-sent with the
   * seat's CURRENT token. One press per drop; the snapshot the server answers
   * it with clears the drop (a fresh snapshot resets the delta fold).
   * Timeout rescue keeps that token; explicit leave or a refused resume does
   * not offer this button. The return disclosure waits for ack + snapshot.
   * @returns {boolean} true when the handshake went out (or was queued)
   */
  function resumeSeat() {
    if (idle.resumeSent) return false;
    const code = String((C.client.room && C.client.room.code) || '');
    const token = String(C.client.token || '');
    if (!code || !token) return false;
    try {
      C.client.resume(code, token);
    } catch {
      return false;
    }
    idle.resumeSent = true;
    return true;
  }

  /**
   * P4a: the transport dropping is the moment the player feels; the strip must
   * already be on the felt when it happens, not only once the server's
   * `seat_state` frame lands.
   * @param {string} reason bookkeeping only (never displayed)
   * @returns {void}
   */
  function noteDrop(reason) {
    resetTrickMotion();
    clearScore(true);
    transportDown = true;
    localDrop = { seat: seatRef, state: 'disconnected', reason };
  }

  /**
   * P4fit: read the real chrome bands of the play screen (the DOM half of the
   * fit — layout.measuredChrome is the pure fold). Guarded for node: without
   * a window there is nothing to measure and every band falls back to the
   * frozen budget.
   * @returns {{header: number, topFrame: number, bottomFrame: number,
   *            hand: number, gaps: number}}
   */
  function measureChromeBands() {
    const win = C.doc && C.doc.defaultView;
    if (!win || typeof win.innerWidth !== 'number') {
      return { header: 0, topFrame: 0, bottomFrame: 0, hand: 0, gaps: 0 };
    }
    const rect = (el) => {
      if (!el || typeof el.getBoundingClientRect !== 'function') return null;
      const r = el.getBoundingClientRect();
      return r && Number.isFinite(r.height) ? r : null;
    };
    const headerEl = C.doc.querySelector ? C.doc.querySelector('header.appbar') : null;
    const topFrame = rect(C.host.querySelector ? C.host.querySelector('.frame-top') : null);
    const bottomFrame = rect(C.host.querySelector ? C.host.querySelector('.frame-bottom') : null);
    const hand = rect(C.host.querySelector ? C.host.querySelector('.hand') : null);
    const header = rect(headerEl);
    // The #table flex gaps between the three children (12px each at the base
    // scale): read from the computed style when available, else the frozen 24.
    let gap = 12;
    if (C.host && C.host.style && typeof win.getComputedStyle === 'function') {
      const cs = win.getComputedStyle(C.host);
      const g = cs && cs.rowGap ? Number.parseFloat(cs.rowGap) : NaN;
      if (Number.isFinite(g)) gap = g;
    }
    // Short frames share a row; the merged HUD is a single row on any wide
    // tier. Split its measured union so the positive-band fallback cannot
    // reserve a phantom top frame (the app bar remains separate).
    const { viewportW, viewportH } = viewport();
    const sharedRow = layoutTier(viewportW, viewportH) === 'short'
      || Boolean(C.host.querySelector('.hud-merged'));
    const frameHeight = Math.max(topFrame?.height || 0, bottomFrame?.height || 0);
    return {
      header: header ? header.height : 0,
      topFrame: sharedRow ? frameHeight / 2 : topFrame?.height || 0,
      bottomFrame: sharedRow ? frameHeight / 2 : bottomFrame?.height || 0,
      hand: hand ? hand.height : 0,
      gaps: gap * (sharedRow ? 1 : 2),
    };
  }

  /**
   * P4fit: re-scale the felt to the REAL available viewport. The felt size is
   * a pure function of the window (layout.fitScale), so a resize only rewrites
   * the `--fs` custom property and the band vars — no re-deal, no network
   * state touched. Debounced: the browser fires a burst of resize events.
   * @returns {void}
   */
  function applyFit() {
    C.beforeFit?.();
    const deviceWindow = C.doc && C.doc.defaultView;
    if (!deviceWindow || typeof deviceWindow.innerWidth !== 'number') return;
    const stage = syncKingStage(C.doc, true);
    const visible = stage?.profile && measurePlayViewport(C.doc, C.host);
    // The outer grid owns the safe rectangle; its actual inner felt below is
    // the authoritative allocation. Never counteract intentional pinch zoom.
    if (visible && visible.visualScale === 1) {
      const body = C.doc.body.style;
      body.setProperty('--king-visible-top', `${visible.top}px`);
      body.setProperty('--king-visible-bottom', `${visible.layoutHeight - visible.bottom}px`);
      body.setProperty('--king-visible-left', `${visible.left}px`);
      body.setProperty('--king-visible-right', `${visible.layoutWidth - visible.right}px`);
    }
    const size = viewport();
    // Fit the authored viewport, retaining the device's short renderer.
    const win = { innerWidth: size.viewportW, innerHeight: size.viewportH };
    const { minimum } = size;
    const viewportW = minimum.width;
    // P4fit: the chrome is MEASURED, not hard-coded — the real header, the
    // table's top frame, the bottom controls row and the hand band, read with
    // getBoundingClientRect at the current viewport. The pure fold
    // (layout.measuredChrome) falls back to the frozen PLAY_CHROME budget for
    // any band that is not laid out yet.
    const bands = measureChromeBands();
    // P4c attempt #4: a SHORT box (a landscape phone) is neither portrait nor
    // a desktop window — the 640-tall desktop budget letterboxes it to a
    // stamp whose 217px cross hangs out of the felt. The short tier keeps the
    // desktop Zone B card (75×105, the 615px fan fits the wide box) and fills
    // the WIDTH: the felt is the full available box, the phone cross bands
    // ride centred inside it, and the in-felt panels anchor at the phone
    // inset so they clear the cross (Gitea #15).
    const tier = layoutTier(win.innerWidth, win.innerHeight);
    const shortBox = tier === 'short';
    const portraitBox = tier === 'portrait';
    const fit = fitScale({
      viewportW: win.innerWidth,
      viewportH: win.innerHeight,
      chromeH: measuredChrome(bands).chromeH,
      minimum,
    });
    const felt = C.host.querySelector('#felt');
    if (!felt) return;
    const fullBleed = tier === 'tablet' || tier === 'desktop';
    contractFanOverlap = fanLayout(13, portraitBox ? phoneRefFor(viewportW).width
      : shortBox ? fit.feltW : FELT_REF.width).overlap;
    const scale = portraitBox ? phoneVarScale(fit.scale) : fullBleed ? 1 : fit.scale;
    const vars = shortBox ? shortVars(fit.feltW, fit.feltH)
      : feltVars(scale, portraitBox ? PHONE_REF : FELT_REF);
    if (fullBleed) Object.assign(vars,
      feltVars(1, { ...TABLET_REF, width: fit.boxW, height: fit.boxH }),
      { cb: (fit.boxH - trickGeometry(tier).height) / 2 });
    // Zone B is never scaled on desktop. Reset it explicitly: no properties
    // from a previous orientation may leak into the new tier.
    if (tier === 'desktop') Object.assign(vars, {
      cw: CHIP.width, ch: CHIP.height, sgap: CHIP.gap, av: CHIP.avatar,
      cpady: CHIP.padY, cpadx: CHIP.padX, cct: chipBox().contentWidth,
      cw2: CARD.width, ch2: CARD.height,
      mw: MINI.width, mh: MINI.height, mo: MINI.overlap, mch: MINI.countHeight,
    });
    Object.assign(vars, { fi: FELT_INSET * vars.fs,
      'fi-top': FELT_INSET * vars.fs, 'fi-side': FELT_INSET * vars.fs,
      fw: FURNITURE.w * vars.fs, fh: furniturePanelHeight(vars.fs, 0, fit.feltH) });
    for (const k of ['st', 'sh', 'sw']) {
      if (!(k in vars)) felt.style.removeProperty?.(`--${k}`);
    }
    felt.setAttribute('data-tier', tier);
    felt.setAttribute('data-phase', view.phase);
    for (const group of felt.querySelectorAll('.seatg')) {
      group.classList[shortBox ? 'add' : 'remove']('short');
    }
    // P4c: the felt BOX also re-fits on resize — the inline width/height was
    // authored for the reference pair at mount time, so a rotation from a
    // portrait phone to landscape (or a desktop window resize) must rewrite
    // it from the same pure engine, not keep the box of the first paint.
    felt.style.width = `${round2(portraitBox ? viewportW : fit.boxW)}px`;
    felt.style.height = `${round2(portraitBox ? fit.availH : fit.boxH)}px`;
    felt.setAttribute('data-scale', String(round2(scale)));
    const hand = felt.querySelector('.hand');
    const playing = C.doc.body?.classList?.contains('playing');
    const feltWidth = felt.clientWidth, feltHeight = felt.clientHeight;
    const fitted = stage?.profile && playing && feltWidth && feltHeight;
    const rootStyle = deviceWindow.getComputedStyle?.(C.doc.documentElement);
    const hostStyle = deviceWindow.getComputedStyle?.(C.host);
    const layoutKey = JSON.stringify([minimum.width, minimum.height, tier,
      round2(portraitBox ? viewportW : fit.boxW), round2(portraitBox ? fit.availH : fit.boxH),
      round2(fit.feltW), round2(fit.feltH), feltWidth, feltHeight, playing,
      C.host.classList.contains('compact-table'), deviceWindow.visualViewport?.scale,
      C.doc.documentElement?.lang, rootStyle?.fontSize,
      rootStyle?.getPropertyValue('--ts'), hostStyle?.getPropertyValue('--ts'),
      view.you, (view.roster || []).map(r =>
        [r?.name, r?.level, r?.difficulty, r?.registered, r?.anonymous])]);
    const restored = !fitted && restingLayout.restore(layoutKey, felt);
    if (!restored) lastContractFit = null;
    for (const [k, n] of Object.entries(vars)) {
      const name = `--${k}`;
      if (restored && restingLayout.ownsProperty(name)) continue;
      const value = UNITLESS_VARS.has(k) ? String(round2(n)) : `${round2(n)}px`;
      if (felt.style.getPropertyValue?.(name) !== value) felt.style.setProperty(name, value);
    }
    if (fitted) {
      const width = felt.clientWidth;
      const height = felt.clientHeight;
      const count = Number(hand?.getAttribute('data-count'));
      const round = felt.querySelector('.played-penalties')?.getAttribute('data-round');
      const key = JSON.stringify([layoutKey, width, height, shortBox, count, view.phase, round]);
      if (compactFit?.key !== key || compactFit.felt !== felt) {
        if (!compactFit) restingLayout.clear();
        contractRest = null;
        compactFit = { key, felt, compact: kingCompactLayout(width, height, shortBox), fan: compactFan(width, count) };
        for (const group of felt.querySelectorAll('.seatg')) {
          group.style.removeProperty('width');
          group.style.removeProperty('flex-direction');
          const chip = group.querySelector('.chip');
          chip?.classList.remove('king-name-wrap');
          chip?.style.removeProperty('height');
        }
      }
      const { compact, fan } = compactFit;
      felt.style.setProperty('--fit-chip', `${shortBox ? 112 : Math.min(112, Math.floor((width - 150) / 2) - 8)}px`);
      felt.style.setProperty('--full-fan-half', `${compact.fan.width / 2}px`);
      felt.toggleAttribute('data-low-felt', shortBox && height < 268);
      felt.style.setProperty('--compact-fan-step', `${compact.fan.step}px`);
      felt.style.setProperty('--fi-top', '8px');
      felt.style.setProperty('--fi-side', '8px');
      felt.style.setProperty('--fb', '8px');
      if (hand) {
        hand.style.setProperty('--fanov', `${fan.overlap}px`);
        for (const k of ['step','overlap','width']) hand.setAttribute(`data-${k}`, String(fan[k]));
      }
      fitKingBadgeRows(felt);
      const trick = liveTricks(felt)[0];
      if (trick) trickGrowth = { felt, key: 'king-playing', scale: 1,
        size: fitKingPlayedCards(felt, trick, compact) };
      positionFurniture(felt, 1);
      return;
    }
    compactFit = null;
    felt.style.removeProperty?.('--compact-fan-step');
    felt.style.removeProperty?.('--fit-chip');
    felt.style.removeProperty?.('--full-fan-half');
    felt.removeAttribute?.('data-low-felt');
    if (hand) {
      const fan = fanLayout(Number(hand.getAttribute('data-count')), portraitBox
        ? phoneRefFor(viewportW).width : shortBox ? fit.feltW : FELT_REF.width);
      hand.style.setProperty('--fanov', `${fan.overlap}px`);
      hand.setAttribute('data-overlap', String(fan.overlap));
      hand.setAttribute('data-step', String(fan.step));
      hand.setAttribute('data-width', String(fan.width));
    }
    // Subfloor resizes pan the same authored stage; they must not refit it.
    // The shell first renders offscreen, before body.playing establishes the
    // final flex geometry. Treat entering that mounted surface as a new fit.
    if (restored) {
      fitKingBadgeRows(felt);
      const bounds = felt.getBoundingClientRect();
      const toFelt = rect => ({ x: rect.left - bounds.left,
        y: rect.top - bounds.top, w: rect.width, h: rect.height });
      positionPlayedPenalties(felt, bounds, toFelt);
      positionContractBox(felt, bounds, toFelt);
      return;
    }
    // Discard cached shelf dimensions before a genuine viewport/locale fit.
    // During ordinary patches restore() keeps the originally mounted direction.
    for (const group of felt.querySelectorAll('.seatg')) {
      group.style?.removeProperty?.('width');
      group.style?.removeProperty?.('flex-direction');
    }
    fitKingPlayerBoxes(felt, trickGeometry(tier), C.T);
    const trick = liveTricks(felt)[0];
    let geometry = trickGeometry(tier);
    if (trick) {
      trick.style.left = '50%';
      trick.style.bottom = '';
      trick.style.width = `${round2(geometry.width)}px`;
      trick.style.height = `${round2(geometry.height)}px`;
      // Portrait's top group and own box consume unequal heights. Centring
      // in the whole felt leaves unequal gaps; use the actual clear band.
      // Read after writing the tier vars so rotation cannot use stale boxes.
      trick.style.top = '';
      trick.style.transform = portraitBox ? 'translate(-50%, -50%)' : '';
      if (portraitBox) {
        const upper = felt.querySelector('.band-top')?.getBoundingClientRect?.();
        const lower = felt.querySelector('.band-bottom')?.getBoundingClientRect?.();
        if (upper && lower) {
          const origin = felt.getBoundingClientRect().top + felt.clientTop;
          trick.style.top = `${round2((upper.bottom + lower.top) / 2 - origin)}px`;
        }
      }
      // Measure the new tier, not the previous orientation. Seat bands include
      // the opponent fans; the ifboxes and hand are independent obstacles.
      const rect = felt.getBoundingClientRect?.();
      // The real DOM uses the full-hand envelope below. Keep the legacy
      // measured fallback only for layout-less hosts without computed styles.
      if (rect && felt.clientWidth > 0 && felt.clientHeight > 0
        && !felt.ownerDocument?.defaultView?.getComputedStyle) {
        const x = rect.left + felt.clientLeft;
        const y = rect.top + felt.clientTop;
        const current = trick.getBoundingClientRect();
        const obstacles = [...felt.querySelectorAll('.seatg, .chip, .stack, .ifbox, .hand')]
          .map((node) => node.getBoundingClientRect())
          .filter((r) => r.width > 0 && r.height > 0)
          .map((r) => ({ left: r.left - x, right: r.right - x,
            top: r.top - y, bottom: r.bottom - y }));
        const upper = felt.querySelector('.band-top')?.getBoundingClientRect();
        const lower = felt.querySelector('.band-bottom')?.getBoundingClientRect();
        geometry = trickGeometry(tier, {
          width: felt.clientWidth, height: felt.clientHeight, obstacles,
          centerX: felt.clientWidth / 2,
          centerY: fullBleed && upper && lower
            ? (upper.bottom + lower.top) / 2 - y : (current.top + current.bottom) / 2 - y,
        });
        Object.assign(trick.style, {
          left: `${round2(geometry.left)}px`, top: `${round2(geometry.top)}px`,
          bottom: 'auto', transform: 'none',
          width: `${round2(geometry.width)}px`, height: `${round2(geometry.height)}px`,
        });
      }
      for (const [name, position] of Object.entries(geometry.slots)) {
        const slot = trick.querySelector(`[data-slot="${name}"]`);
        if (!slot) continue;
        Object.assign(slot.style, {
          left: `${round2(position.left)}px`, top: `${round2(position.top)}px`,
          width: `${round2(geometry.slotWidth)}px`, height: `${round2(geometry.slotHeight)}px`,
        });
      }
    }
    const furniture = positionFurniture(felt, vars.fs);
    if (trick && furniture) {
      if (felt.ownerDocument?.defaultView?.getComputedStyle) {
        // Auction and play share the reserved full-hand envelope, independently
        // of the current phase, shrinking hand and stacks.
        const count = Math.max(13, Number(hand?.getAttribute('data-count')) || 0);
        const fullFan = fanLayout(count, portraitBox
          ? phoneRefFor(viewportW).width : shortBox ? fit.feltW : FELT_REF.width);
        const envelope = kingPlayedEnvelope(felt, fullFan.overlap, count);
        const size = fitKingPlayedCards(felt, trick, trickGeometry(tier), envelope);
        if (size) {
          trickGrowth = { felt, key: 'king-playing', scale: 1, size };
          positionPlayedPenalties(felt, felt.getBoundingClientRect(), furniture.toFelt);
          positionContractBox(felt, felt.getBoundingClientRect(), furniture.toFelt);
          restingLayout.save(layoutKey, felt);
        }
      } else positionTrickGrowth(felt, trick, geometry, furniture);
    }
  }

  /**
   * Grow the cross about its measured centre, using the furniture seat pass.
   * Cache by felt/base geometry, not game state: shrinking stacks and flying
   * cards must not change the scale in the middle of a trick.
   */
  function positionTrickGrowth(felt, trick, geometry, { area, blocks, toFelt }) {
    const base = { w: geometry.slotWidth, h: geometry.slotHeight };
    const key = [area.w, area.h, base.w, base.h].join(':');
    const rect = toFelt(trick.getBoundingClientRect());
    // placeTrick uses the felt padding box; the shared measured blocks use
    // its border box. Keep both the clearance test and CSS writes in sync.
    const borderX = felt.clientLeft || 0;
    const borderY = felt.clientTop || 0;
    const cx = geometry.left === undefined ? rect.x + rect.w / 2
      : borderX + geometry.left + geometry.width / 2;
    const cy = geometry.top === undefined ? rect.y + rect.h / 2
      : borderY + geometry.top + geometry.height / 2;
    if (!trickGrowth || trickGrowth.felt !== felt || trickGrowth.key !== key) {
      const obstacles = [...blocks];
      // The fixed corner panels/icons and own hand also bound the free area.
      for (const selector of ['.last-trick', '.ifbox.score', '.ifbox-icon', '.hand']) {
        for (const node of felt.querySelectorAll(selector)) {
          if (node.classList.contains('off')) continue;
          const box = toFelt(node.getBoundingClientRect());
          if (box.w > 0 && box.h > 0) obstacles.push(box);
        }
      }
      // F1 sizes a centred card. Also constrain the entire pair envelope so
      // its outside slots cannot grow into furniture (or into one another).
      const scale = Math.min(centreTrickGrow(cx, cy, base, area, obstacles),
        centreTrickGrow(cx, cy, { w: geometry.width, h: geometry.height }, area, obstacles));
      // Round down to half pixels: nearest rounding can exceed the 1.3 cap
      // or the binding clearance. At scale 1 preserve the exact slot tier.
      const size = scale === 1 ? { w: round2(base.w), h: round2(base.h) } : {
        w: Math.max(base.w, Math.floor(base.w * scale * 2) / 2),
        h: Math.max(base.h, Math.floor(base.h * scale * 2) / 2),
      };
      if (!trickGrowth || trickGrowth.felt !== felt
        || trickGrowth.size.w !== size.w || trickGrowth.size.h !== size.h) {
        felt.style.setProperty('--tw', `${size.w}px`);
        felt.style.setProperty('--th', `${size.h}px`);
      }
      trickGrowth = { felt, key, scale, size };
    }
    const scale = trickGrowth.scale;
    if (scale === 1) return;
    // Scale slot boxes as well as cards, retaining mirrored offsets. The
    // centre remains fixed and flight targets use the new slot rectangles.
    Object.assign(trick.style, {
      left: `${round2(cx - borderX - geometry.width * scale / 2)}px`,
      top: `${round2(cy - borderY - geometry.height * scale / 2)}px`,
      bottom: 'auto', transform: 'none',
      width: `${round2(geometry.width * scale)}px`,
      height: `${round2(geometry.height * scale)}px`,
    });
    const positions = Object.values(geometry.slots);
    // The frozen desktop box is 217px high but its cards occupy 216.75px.
    // Centre that painted envelope too, without changing the base-tier path.
    const insetX = (geometry.width - Math.min(...positions.map((p) => p.left))
      - Math.max(...positions.map((p) => p.left)) - base.w) / 2;
    const insetY = (geometry.height - Math.min(...positions.map((p) => p.top))
      - Math.max(...positions.map((p) => p.top)) - base.h) / 2;
    for (const [name, position] of Object.entries(geometry.slots)) {
      const slot = trick.querySelector(`[data-slot="${name}"]`);
      if (!slot) continue;
      Object.assign(slot.style, {
        // Centre the rounded size, rather than leaving the discarded fraction
        // on just the right/bottom edges of the pair envelope.
        left: `${round2((position.left + insetX + base.w / 2) * scale
          - trickGrowth.size.w / 2 - (slot.clientLeft || 0))}px`,
        top: `${round2((position.top + insetY + base.h / 2) * scale
          - trickGrowth.size.h / 2 - (slot.clientTop || 0))}px`,
        width: `${trickGrowth.size.w}px`, height: `${trickGrowth.size.h}px`,
      });
    }
  }

  /** Fit fixed twin corners against live seat rectangles, in felt coordinates. */
  function positionFurniture(felt, scale) {
    const bounds = felt.getBoundingClientRect?.();
    if (!bounds) return;
    const toFelt = (rect) => ({ x: rect.left - bounds.left, y: rect.top - bounds.top,
      w: rect.width, h: rect.height });
    const area = { x: 0, y: 0, w: bounds.width, h: bounds.height };
    const twins = [['.last-trick', 'trick'], ['.ifbox.score', 'score']].map(([selector, box]) => ({
      panel: felt.querySelector(selector), icon: felt.querySelector(`.ifbox-icon[data-box="${box}"]`),
    })).filter(({ panel, icon }) => panel && icon);
    const finish = (fits, blocks) => {
      for (const { panel, icon } of twins) {
        panel.classList[fits ? 'remove' : 'add']('off');
        panel.setAttribute('aria-hidden', String(!fits));
        icon.classList[fits ? 'add' : 'remove']('off');
        icon.setAttribute('aria-hidden', String(fits));
        icon.setAttribute('tabindex', fits ? '-1' : '0');
      }
      positionPlayedPenalties(felt, bounds, toFelt);
      positionContractBox(felt, bounds, toFelt);
      return { area, blocks, toFelt };
    };
    // The fitted profile always uses icons; never unhide the panels to
    // measure a mode we cannot select. Its popup uses the full-size miniature.
    if (C.doc.body?.hasAttribute?.('data-king-fit')) {
      felt.style.setProperty('--fi-side', '8px');
      return finish(false, []);
    }
    const blocks = ['.chip', '.stack', '.seatg .ifbox']
      .flatMap((selector) => [...felt.querySelectorAll(selector)])
      .map((el) => toFelt(el.getBoundingClientRect()))
      .filter((rect) => rect.w > 0 && rect.h > 0);
    // Rectangular bounds alone miss the curved felt clip (#153 at 665×760).
    // Reuse the table's ellipse clearance, reading the actual responsive radii.
    const css = C.doc.defaultView?.getComputedStyle?.(felt);
    if (css) {
      const radius = (value, length) => Number.parseFloat(value)
        * (value.includes('%') ? length / 100 : 1);
      const top = FELT_INSET * scale;
      const insets = [css.borderTopLeftRadius, css.borderTopRightRadius].map((raw) => {
        const [x, y = x] = raw.split(' ');
        return minClearInset(top - 1, { rx: radius(x, bounds.width), ry: radius(y, bounds.height) });
      });
      felt.style.setProperty('--fi-side', `${Math.ceil(Math.max(top, ...insets.map((x) => x + 4)))}px`);
    }
    const score = felt.querySelector('.ifbox.score');
    score?.classList.remove('off');
    // Measure intrinsic score content, not the previous panel height. Give
    // both twins the same height when four rows need more than the minimum.
    const contentHeight = (score?.querySelector('table')?.offsetHeight || 0)
      + (score?.querySelector('.furniture-title')?.offsetHeight || 0) + 20 * scale;
    // Preserve the existing 156px last-trick cross footprint, but give the
    // score the exact same border box (including empty last-trick states).
    felt.style.setProperty('--fh', `${furniturePanelHeight(scale, contentHeight, bounds.height)}px`);
    // Measure full translated headers, not an ellipsised 39px Round cell.
    for (const [cls, floor] of [['tot', 50], ['run', 39]]) {
      const header = score?.querySelector(`.shead .${cls}`);
      if (header) felt.style.setProperty(`--score-${cls}`, `${Math.max(floor, header.scrollWidth || 0)}px`);
    }
    // Fit before choosing panel/icon. Fixed insets and the heading never zoom.
    const ltBox = felt.querySelector('.last-trick .trick-box');
    const panel = felt.querySelector('.last-trick');
    panel?.classList.remove('off');
    let readableCross = true;
    if (panel?.offsetWidth && (ltBox || felt.ownerDocument?.defaultView?.getComputedStyle)) {
      const title = panel.querySelector('.furniture-title');
      const innerW = panel.offsetWidth - 14;
      const innerH = panel.offsetHeight - (title?.offsetHeight || 0) - 18;
      // Reserve the miniature even before the first completed trick.
      const mini = trickGeometry(felt.getAttribute('data-tier') || 'desktop');
      const miniScale = 36 / mini.slotWidth;
      const miniW = ltBox?.offsetWidth || mini.width * miniScale;
      const miniH = ltBox?.offsetHeight || mini.height * miniScale;
      const s = Math.max(0, Math.min(1, innerW / miniW, innerH / miniH));
      const fitted = Math.floor(s * 100) / 100;
      felt.style.setProperty('--lt-s', String(fitted));
      ltBox?.style.setProperty('--lt-s', String(fitted));
      readableCross = 36 * fitted >= 30 && !(title?.scrollWidth > title?.clientWidth);
    }
    // Measure both before committing either mode: a long name or obstacle on
    // one side must never leave the opposite corner in a different mode.
    for (const { panel } of twins) panel.classList.remove('off');
    const fits = readableCross && twins.every(({ panel }) => fitFurniture(toFelt(panel.getBoundingClientRect()), area, blocks));
    return finish(fits, blocks);
  }

  /** Place the contract after the other furniture and the fitted trick cross. */
  function positionContractBox(felt, bounds, toFelt) {
    const box = felt.querySelector('.king-contract-box');
    if (!box) return;
    if (C.doc.body?.hasAttribute?.('data-king-fit')) {
      // Compact profiles reserve the right lane even after cards leave the fan.
      for (const edge of ['left','right','top','bottom']) box.style.removeProperty(edge);
      box.removeAttribute('data-layout-conflict');
      return;
    }
    const obstacles = [...C.host.querySelectorAll('.felt .seatg, .felt .chip, .felt .stack, .felt .ifbox, .felt .hand, .felt .trick .slot, .felt .last-trick, .felt .ifbox-icon, .felt .played-penalties, .felt .furniture-pop.on, .seat-identity-popover:popover-open, .auction-dock:not(.off), .auc-chip, .declaration-dock')]
      .filter(el => el.getClientRects().length && !el.classList.contains('off'))
      .map(el => {
        const rect = toFelt(el.getBoundingClientRect());
        // Cards lift on hover/focus beyond the hand's resting border box.
        if (el.classList.contains('hand')) { rect.y -= 12; rect.h += 12; }
        return rect;
      });
    const inset = Math.max(16, parseFloat(felt.style.getPropertyValue('--fi-side')) || 16);
    const size = { w: box.offsetWidth, h: box.offsetHeight };
    const key = JSON.stringify([view.handIndex, bounds.width, bounds.height, size, inset, box.textContent]);
    // A score or banner can patch away inline coordinates while leaving
    // every obstacle in place. Only rebuild the full-hand probe on a miss.
    const fitKey = JSON.stringify([key, view.phase, contractFanOverlap, obstacles]);
    let at = lastContractFit?.at;
    if (lastContractFit?.key !== fitKey) {
      const envelope = kingPlayedEnvelope(felt, contractFanOverlap, 13);
      for (const rect of envelope?.obstacles || []) {
        const r = toFelt(rect);
        r.y -= 12; r.h += 12;
        obstacles.push(r);
      }
      const saved = contractRest?.key === key ? contractRest.at : null;
      const clear = saved && obstacles.every(r => saved.x + size.w + 9 <= r.x || saved.x >= r.x + r.w + 9
        || saved.y + size.h + 9 <= r.y || saved.y >= r.y + r.h + 9);
      at = clear ? saved : contractBoxPosition({ w: bounds.width, h: bounds.height }, size, obstacles, inset);
      lastContractFit = { key: fitKey, at };
    }
    box.toggleAttribute('data-layout-conflict', !at);
    if (at) {
      contractRest = { key, at };
      Object.assign(box.style, { left: `${at.x}px`, top: `${at.y}px`, right: 'auto', bottom: 'auto' });
    }
  }

  /** Keep the lower-left history/disclosure out of all live card/seat lanes. */
  function positionPlayedPenalties(felt, bounds, toFelt) {
    const details = felt.querySelector('.played-penalties');
    // DOM-less renderers have no layout engine/custom-property reader.
    if (!details || !felt.style?.getPropertyValue) return;
    const panel = details.querySelector('.penalty-panel');
    const summary = details.querySelector('summary');
    const wasCompact = details.classList.contains('compact');
    const wasOpen = details.open;
    details.classList.remove('compact');
    details.open = true;
    const obstacles = [...felt.querySelectorAll('.chip, .stack, .ifbox, .hand, .slot, .auction-dock, .last-trick, .ifbox-icon, .king-contract-box')]
      .filter((el) => el.getClientRects().length && !el.classList.contains('off'))
      .map((el) => toFelt(el.getBoundingClientRect()));
    const inset = C.doc.body?.dataset?.kingFit === 'portrait' ? 4
      : Math.max(16, parseFloat(felt.style.getPropertyValue('--fi-side')) || 16);
    // Reconciliation can remove inline positions without changing the clear
    // space. Reuse the last scan only for the same bounds and live obstacles.
    const obstacleKey = JSON.stringify([bounds.width, bounds.height, inset, obstacles]);
    const previous = penaltyFit?.key === obstacleKey ? penaltyFit.positions : null;
    const positions = new Map();
    penaltyFit = { key: obstacleKey, positions };
    const find = (w, h, extra = []) => {
      const key = JSON.stringify([w, h, extra]);
      if (previous?.has(key)) {
        const at = previous.get(key);
        positions.set(key, at);
        return at;
      }
      const occupied = obstacles.concat(extra);
      // Scan whole pixels: the fixed cross and seat can leave a clearance
      // narrower than the former 4px step for the expanded phone panel.
      for (let y = bounds.height - h - 28; y >= bounds.height / 2; y -= 1) {
        for (let x = inset; x + w <= bounds.width / 2; x += 4) {
          if (occupied.every((r) => x + w + 6 <= r.x || x >= r.x + r.w + 6
            || y + h + 6 <= r.y || y >= r.y + r.h + 6)) {
            const at = { x, y };
            positions.set(key, at);
            return at;
          }
        }
      }
      positions.set(key, null);
      return null;
    };
    const full = find(panel.offsetWidth, panel.offsetHeight);
    const compact = bounds.width < 700 || bounds.height < 500 || !full;
    details.classList.toggle('compact', compact);
    const anchor = compact ? find(44, 44) : full;
    if (anchor) {
      details.style.left = `${anchor.x}px`;
      details.style.top = `${anchor.y}px`;
      details.style.bottom = 'auto';
    }
    if (compact) {
      const expanded = find(panel.offsetWidth, panel.offsetHeight,
        anchor ? [{ ...anchor, w: 44, h: 44 }] : []);
      if (expanded && anchor) {
        panel.style.left = `${expanded.x - anchor.x}px`;
        panel.style.top = `${expanded.y - anchor.y}px`;
        panel.style.bottom = 'auto';
      }
    } else {
      panel.style.removeProperty('left'); panel.style.removeProperty('top');
      panel.style.removeProperty('bottom');
    }
    details.open = compact ? wasCompact && wasOpen : true;
    summary.setAttribute('aria-expanded', String(details.open));
    // Native details supplies keyboard activation and expanded semantics; the
    // explicit attribute is refreshed on each user toggle as well.
    details.ontoggle = () => summary.setAttribute('aria-expanded', String(details.open));
  }

  /**
   * P4c: re-fit WITHOUT the fit engine — the live surface owns the no-scroll
   * contract (the acceptance gate runs the probe against the live tree, and
   * the probe's feltHeightRatio is the viewport, not the box minus chrome):
   * the felt fills the viewport on every axis the CSS media block allows and
   * the phone vars carry the PHONE geometry at scale 1.
   * @returns {void}
   */
  function applyFitPhone() {
    // One writer for every tier: resetting only the phone vars left the
    // landscape fan overlap and inline felt size behind on the return trip.
    applyFit();
  }

  function refit() {
    const merged = mergedHUD({ ...viewport(), ...measureChromeBands() });
    if (Boolean(C.host.querySelector('.hud-merged')) !== merged) render();
    else applyFit();
  }

  /** Standalone mounts retain their own debounced resize/orientation wiring. */
  function wireResize() {
    if (C.coordinated) return applyFit();
    const win = C.doc && C.doc.defaultView;
    if (!win || typeof win.addEventListener !== 'function') return;
    let timer = null;
    const onResize = () => {
      if (timer !== null) {
        if (typeof win.clearTimeout === 'function') win.clearTimeout(timer);
      }
      timer = win.setTimeout(() => {
        timer = null;
        // Reconcile only when crossing the tight-wide budget. Ordinary
        // refits retain the existing no-repaint path; patchTable preserves
        // the live felt, fan and furniture when the controls must move.
        refit();
      }, 80);
    };
    win.addEventListener('resize', onResize);
    win.addEventListener('orientationchange', onResize);
    // P4c: the mobile keyboard and the in-page URL bar both shrink the real
    // visual viewport without firing `resize` — re-fit when it does. Guarded
    // (visualViewport is absent in old Safari and in node).
    const vv = typeof win.visualViewport === 'object' && win.visualViewport ? win.visualViewport : null;
    if (vv && typeof vv.addEventListener === 'function') {
      vv.addEventListener('resize', onResize);
      vv.addEventListener('scroll', onResize);
    }
    resizeCleanup = () => {
      if (timer !== null && typeof win.clearTimeout === 'function') win.clearTimeout(timer);
      win.removeEventListener('resize', onResize);
      win.removeEventListener('orientationchange', onResize);
      if (vv && typeof vv.removeEventListener === 'function') {
        vv.removeEventListener('resize', onResize);
        vv.removeEventListener('scroll', onResize);
      }
    };
    // P4c: the FIRST fit branches the same way — a portrait phone must not
    // get the desktop 3:2 vars (the 0.98-of-960 furniture of the last suite).
    if (win.innerHeight > win.innerWidth) applyFitPhone();
    else applyFit();
  }
  let resizeCleanup = null;
  let trickGrowth = null;

  /** Open the how-to-play overlay anchored on the current rule (T3 BR). */
  function openHelp() {
    const ov = C.host.querySelector('.ov.help');
    if (ov) ov.classList.add('open');
  }

  /** @returns {void} */
  function closeHelp() {
    const ov = C.host.querySelector('.ov.help');
    if (ov) ov.classList.remove('open');
  }

  /**
   * P4c: the help overlay is `position: fixed; inset: 0` — it must never
   * contribute to the page scroll height (the probe's pageScrollPx reads
   * documentElement.scrollHeight). A closed overlay is display:none, so this
   * only matters while it is open; the guard keeps the no-scroll contract
   * under it too.
   * @returns {void}
   */
  function containOverlays() {
    syncKingStage(C.doc, true);
  }

  /**
   * @param {unknown} rows the `scoresheet {rows}` payload (K1 data source)
   * @returns {void}
   */
  function setSheet(rows) {
    sheetRows = rows;
  }

  /** @returns {unknown} */
  function sheet() {
    return sheetRows;
  }

  /**
   * Delegated clicks: chrome, quick chat, and the legal-move affordance.
   * Illegal cards are disabled; emotes send only a frozen code while seated.
   * @param {Event} ev
   */
  function onClick(ev) {
    const el = ev.target && ev.target.closest ? ev.target.closest('[data-act], [data-emote]') : null;
    if (!el || el.disabled || transportActionBlocked(C.host, el)) return;
    if (el.dataset.emote !== undefined) {
      const code = el.dataset.emote;
      if (C.client.seat === null || C.client.seat === undefined || !emoteKey(code)) return;
      C.client.send({ t: 'emote', emote: code });
      return;
    }
    const act = el.dataset.act;
    if (act === 'seat-info') {
      let detail = C.host.querySelector('.seat-name-detail');
      if (!detail) {
        detail = C.doc.createElement('div');
        detail.className = 'seat-name-detail';
        detail.setAttribute('popover', 'auto');
        C.host.appendChild(detail);
      }
      detail.textContent = el.getAttribute('title');
      detail.showPopover?.();
      return;
    }
    if (act === 'help') {
      openHelp();
      return;
    }
    if (act === 'close-help') {
      closeHelp();
      return;
    }
    if (act === 'sheet') {
      if (hudRef && hudRef.openSheet) hudRef.openSheet();
      return;
    }
    if (act === 'close-sheet') {
      if (hudRef && hudRef.closeOverlays) hudRef.closeOverlays();
      return;
    }
    if (act === 'play') {
      const token = el.dataset.card;
      const legal = (view.legal && view.legal.play) || [];
      if (!token || !legal.includes(String(token))) return;
      C.client.action({ play: String(token) });
      return;
    }
    if (act === 'round.resume') {
      // P4a: the strip's only action — the existing resume handshake. The
      // strip itself is cleared by the snapshot the resume is answered with.
      resumeSeat();
      return;
    }
    if (act === 'debug') {
      const ov = C.host.querySelector('.ov.dbg');
      const btn = C.host.querySelector('[data-act="debug"]');
      if (ov) {
        const open = ov.classList.toggle('open');
        if (btn) btn.setAttribute('aria-expanded', String(open));
      }
      return;
    }
    if (act === 'debug-close') {
      const ov = C.host.querySelector('.ov.dbg');
      if (ov) ov.classList.remove('open');
      const btn = C.host.querySelector('[data-act="debug"]');
      if (btn) btn.setAttribute('aria-expanded', 'false');
      return;
    }
  }

  /**
   * Subscribe to the protocol: snapshots rebuild the view, deltas feed it.
   * @param {{handle?: (msg: Record<string, unknown>) => void}} [hud]
   * @returns {() => void} unsubscribe
   */
  function attach(hud = {}) {
    hudRef = hud || null;
    const events = [];
    let trickMemory = foldLastTrick(emptyTrickMemory(), { ...C.client.lastState, t: 'state' });
    let displayHand = C.client.lastState?.hand_index ?? null;
    const rebuild = () => {
      if (C.client.seat !== null && C.client.seat !== undefined) seatRef = Number(C.client.seat);
      const roster = rosterWithNames(C);
      view = buildView({
        state: C.client.lastState,
        replay: Boolean(tableClock(C.client)),
        you: seatRef,
        seats: C.client.seatCount() || 4,
        T: C.T,
        roster,
        // Preserve wire-only seats and the current roster's resolved bot tiers.
        names: { ...serverNames(C.client), ...Object.fromEntries(roster.map(({ i, name }) => [i, name])) },
        events,
        contractBadge: view.contractBadge,
        lastTrick: trickMemory.last,
        pendingLastTrick: trickMemory.pending,
        drop: localDrop,
      });
      // The server-name fallback is translated at rebuild time. Preserve its
      // provenance so a locale-only repaint does not mistake old copy for a nick.
      view.unnamedSelf = Number.isInteger(view.you) && view.you >= 0 && view.you < view.seats
        && !resolvePlayerIdentities({ seats: C.client.room?.seats, names: serverNames(C.client),
          viewer: C.client.seat, replay: Boolean(tableClock(C.client)), T: C.T })[view.you]?.known;
      // Pure markup helpers retain their data seams; live moments are owned
      // only by this mount, not by the disposable event fold.
      view.notice = null;
      view.wonPop = null;
      presentation.sync(view.plays);
      // P4b: the snapshot just folded becomes the PREVIOUS one for the next
      // diff — the closure owns the memory, the fold stays pure.
      prevTricksWon = (C.client.lastState && /** @type {Record<string, unknown>} */ (C.client.lastState).tricks_won && typeof /** @type {Record<string, unknown>} */ (C.client.lastState).tricks_won === 'object')
        ? /** @type {Record<string, number>} */ (/** @type {Record<string, unknown>} */ (C.client.lastState).tricks_won)
        : null;
      // A snapshot (or a `connected` seat_state) that leaves no drop behind
      // re-arms the strip's button for the next drop.
      if (!view.drop) { localDrop = null; idle.resumeSent = false; }
      render();
      notifyHud({ t: 'resync' });
    };
    const off = [returning.attach(render)];
    if (tableClock(C.client)) off.push(C.client.on('reset', () => {
      clearScore(true);
      scoreSnapshot = C.client.lastState;
      prevTricksWon = C.client.lastState?.tricks_won || null;
    }));
    off.push(C.client.on('emote', (msg) => {
      const next = foldEmote(emotes, msg);
      if (next === emotes) return;
      emotes = next;
      const seat = msg.seat;
      const id = (emotePops.get(seat) || 0) + 1;
      emotePops.set(seat, id);
      const chip = C.host.querySelector(`.chip[data-seat="${seat}"]`);
      if (chip) { chip.classList.remove('emote-pop'); void chip.offsetWidth; }
      render();
      later(() => {
        if (emotePops.get(seat) !== id) return;
        emotePops.delete(seat);
        C.host.querySelector(`.chip[data-seat="${seat}"]`)?.classList.remove('emote-pop');
      }, 800);
    }));
    off.push(C.client.on('state', (msg) => {
      previousScores = view;
      const pulseId = ++scorePulseId;
      // Consecutive changed snapshots must restart their CSS pulse.
      for (const cell of C.host.querySelectorAll('.score-cell-changed')) cell.classList.remove('score-cell-changed');
      void C.host.offsetWidth;
      later(() => {
        if (pulseId !== scorePulseId) return;
        previousScores = null;
        for (const cell of C.host.querySelectorAll('.score-cell-changed')) cell.classList.remove('score-cell-changed');
      }, 800);
      events.length = 0;
      // §4 v0.2: the snapshot carries hand_index, so a seat that resumes mid-
      // round, or a round that advanced while the socket was down, still gets
      // its round-open banner.
      const st = /** @type {Record<string, unknown>} */ (C.client.lastState || {});
      const resuming = transportDown;
      if (resuming || (st.hand_index !== undefined && st.hand_index !== displayHand)) {
        resetTrickMotion();
        clearScore(resuming || !tableClock(C.client));
        trickMemory = emptyTrickMemory();
        view.contractBadge = {};
      }
      displayHand = st.hand_index ?? displayHand;
      trickMemory = foldLastTrick(trickMemory, { ...st, t: 'state' });
      // Inspect the old, still-mounted trick BEFORE folding the cleared snapshot.
      // The event and its matching count increase identify the same moment.
      const won = trickWinnerOf(prevTricksWon, st.tricks_won);
      if (won && !resuming && view.handIndex === numberOr(st.hand_index, numberOr(st.index, view.handIndex))) showWinner(won);
      if (!resuming && scoreSnapshot?.hand_index === st.hand_index
          && (!tableClock(C.client) || (st.replay_score_prefix && won) || st.phase === 'hand_end')) {
        settleScore(changedScores(scoreSnapshot, st));
      }
      pendingScore = null;
      scoreSnapshot = st;
      openRound(numberOr(st.hand_index, numberOr(st.index, null)));
      // A snapshot is proof the socket is back and the server still holds our
      // seat: the transport-drop flag is cleared HERE, before the fold, so the
      // strip is gone the moment the table re-renders after Return-to-table
      // (and the button is re-armed for the next drop). A seat the roster
      // still marks `disconnected` re-seeds itself from the roster path.
      if (C.client.open !== false) {
        transportDown = false;
        localDrop = null;
        idle.resumeSent = false;
      }
      rebuild();
      void msg;
    }));
    // P4a: a socket that drops is a drop the player feels immediately, so the
    // strip appears from the transport too — while the §1 auto-resume is
    // already trying the same handshake the button re-sends.
    off.push(C.client.on('close', () => { turnMessages.reset(); noteDrop('socket'); rebuild(); }));
    off.push(C.client.on('socket_error', () => { noteDrop('socket_error'); rebuild(); }));
    off.push(C.client.on('send_failed', () => { noteDrop('send_failed'); rebuild(); }));
    off.push(C.client.on('resume_gave_up', () => { noteDrop('gave_up'); rebuild(); }));
    for (const type of ['hand_started', 'auction_state', 'bid_placed', 'bid_passed',
      'auction_curto', 'auction_ultimatum', 'auction_closed', 'trick_played', 'trick_won', 'scoresheet', 'hand_ended',
      'hand_history_append', 'seat_state', 'room', 'seat_rescued',
      // #72: the §4 endgame frames close the match (strip, winners, poll). They
      // were the gap: without them the tenth hand left the felt stuck on
      // "Playing…" with Law D's surfaces unreachable.
      'hand_over', 'game_over', 'rematch_prompt']) {
      off.push(C.client.on(type, (msg) => {
        if (msg) trickMemory = foldLastTrick(trickMemory, msg);
        if (msg?.t === 'hand_started') {
          if (!tableClock(C.client)) cardSound.playCardDeal();
          scoreSnapshot = null;
          clearScore(true);
          displayHand = msg.index ?? displayHand;
          resetTrickMotion();
        }
        if (msg?.t === 'trick_played') {
          if (!tableClock(C.client)) cardSound.playCardLand({ delayMs: reduceMotionPref(C) ? 0 : 420 });
          presentation.play(Number(msg.seat), String(msg.card || ''));
          // A score sequence already in flight is host-level (fixed sum +
          // receipt), so the next trick must not cancel it — at bot cadence
          // the next lead lands before the sum takes off, and the points
          // would never reach the board. Only a static (reduced-motion)
          // display, which has no lifetime of its own, clears on the boundary.
          if (!moments.score || moments.score.stage === 'static') clearScore();
          // The boundary must not cancel the exiting trick's collect either:
          // the reconciler keeps its cards flying by ghosting the cross.
          moments.collected = {};
        }
        if (msg?.t === 'trick_played') showNotice(msg);
        if (msg?.t === 'trick_won') showWinner({
          seat: Number(msg.seat), trick: Number(view.tricksWon[msg.seat] || 0) + 1,
        }, trickMemory.pending);
        if (msg && msg.t === 'scoresheet') setSheet(msg.rows);
        else if (msg) events.push(msg);
        if (msg && msg.t === 'hand_started') openRound(numberOr(msg.index, null));
        rebuild();
        if (msg && msg.t === 'seat_rescued') flashRescue(msg.seat);
        notifyHud(msg);
      }));
    }
    const onOverlayKey = (ev) => {
      if (ev.key === 'Escape') closeHelp();
    };
    C.doc.addEventListener?.('keydown', onOverlayKey);
    function onChipKey(ev) {
      if (['Enter', ' '].includes(ev.key) && ev.target?.dataset?.act === 'seat-info') {
        ev.preventDefault();
        onClick(ev);
      }
    }

    C.host.addEventListener('keydown', onChipKey);
    C.host.addEventListener('click', onClick);
    wireResize();
    const stopHandOverlay = watchHandOverlay(C.host);
    // A table can mount after its initial snapshot (including on resume).
    rebuild();
    return () => {
      stopHandOverlay();
      furnitureHold?.();
      C.doc.removeEventListener?.('keydown', onOverlayKey);
      disposed = true;
      announcements.dispose();
      turnMessages.dispose();
      pendingHud.length = 0;
      resetTrickMotion();
      clearScore(true);
      for (const timer of rendererTimers) clearLater(timer);
      for (const animation of animations) animation.cancel();
      C.host.removeEventListener('keydown', onChipKey);
      C.host.removeEventListener('click', onClick);
      if (resizeCleanup) resizeCleanup();
      for (const fn of off) fn();
    };
  }

  /**
   * fill-ux-v0 F1 rescue flash: `seat_rescued` puts a 1.5s `--accent` outline
   * pulse (2 cycles) on that seat's chip; settings-v0 S5 reduce-motion swaps
   * it for a single static outline held for 2s. No sound (sound deferred).
   * @param {unknown} seat the seat index from the event payload
   * @returns {void}
   */
  function flashRescue(seat) {
    const chip = C.host.querySelector(`.seatg[data-seat="${Number(seat)}"] .chip`);
    if (!chip) return;
    const reduced = reduceMotionPref(C);
    const cls = reduced ? 'rescued-static' : 'rescued';
    chip.classList.add(cls);
    const ms = reduced ? RESCUE_STATIC_MS : RESCUE_PULSE_MS;
    const later = (fn, delay) => {
      const view = C.doc && C.doc.defaultView;
      if (view && typeof view.setTimeout === 'function') view.setTimeout(fn, delay);
      else if (typeof setTimeout === 'function') setTimeout(fn, delay);
    };
    later(() => chip.classList.remove(cls), ms);
  }

  /** @returns {boolean} is the K1 scoresheet overlay open? */
  function sheetOpen() {
    return Boolean(C.host.querySelector('.ov.sheet-ov'));
  }

  render();
  furnitureHold = mountFurnitureHold(C.host);
  return {
    render, view, attach, fit: applyFit, refit, openHelp, closeHelp, setSheet, sheet, current, sheetOpen,
    // P4a handles: the pins and the shell drive these exactly as the felt does.
    openRound, resumeSeat,
    /** @returns {{banner: {a:number,b:number}|null, bannerIndex: number|null,
    *             resumeSent: boolean}} presentation state, for inspection */
    idle: () => ({ banner: idle.banner, bannerIndex: idle.bannerIndex, resumeSent: idle.resumeSent }),
  };
}

/**
 * fill-ux-v0 F1: reduce-motion is a settings decision (settings-v0 §7) that
 * shell.mjs already resolves onto the body class (`motion-on` ⇒ reduced).
 * @param {TableCtx} C
 * @returns {boolean} true ⇒ no pulse, static outline instead
 */
export function reduceMotionPref(C) {
  const body = C.doc && C.doc.body;
  return Boolean(body && body.classList && body.classList.contains('motion-on'));
}

/**
 * The §4 v0.2 per-seat `names` map, merged per seat from room and snapshot.
 * Explicit snapshot entries, including clears, take precedence over the room.
 * @param {import('./core.mjs').ProtocolClient} client
 * @returns {Record<number, string>} seat index → server display name
 */
export function serverNames(client) {
  return { ...client?.room?.names, ...client?.lastState?.names };
}

/**
 * Roster rows with display names: SERVER names first, for every seat (§4 v0.2
 * `names`, on both the room roster and the state snapshot — D4 amended). Only
 * a seat the server does not name falls back: our own seat to the `seat.me`
 * locale key, another seat to whatever the roster row itself carries.
 * @param {TableCtx} C
 * @returns {Array<{i: number, conn: string, name: string, rating?: number, anonymous?: boolean, registered?: boolean}>}
 */
export function rosterWithNames(C) {
  const seats = Array.isArray(C.client.room?.seats) ? C.client.room.seats : [];
  const names = serverNames(C.client);
  const ids = resolvePlayerIdentities({ seats, names, viewer: C.client.seat,
    replay: Boolean(tableClock(C.client)), T: C.T });
  return seats.filter((s) => seatIndex(s?.i) !== null).map((s) => ({
    i: Number(s.i),
    conn: String(s.conn || 'gone'),
    name: ids[Number(s.i)]?.known ? ids[Number(s.i)].full : '',
    ...(s.difficulty !== undefined ? { difficulty: s.difficulty } : {}),
    ...(s.level !== undefined ? { level: s.level } : {}),
    ...(s.botNameKey !== undefined ? { botNameKey: s.botNameKey } : {}),
    ...(s.botLevelKey !== undefined ? { botLevelKey: s.botLevelKey } : {}),
    ...(s.rating !== undefined ? { rating: s.rating } : {}),
    ...(s.anonymous !== undefined ? { anonymous: s.anonymous } : {}),
    ...(s.registered !== undefined ? { registered: s.registered } : {}),
    ...(s.api_bot !== undefined ? { api_bot: s.api_bot } : {}),
  }));
}

/**
 * Fold the `scoresheet {rows}` payload into the K2 columns (global score from
 * completed hands, running score of the mão in play).
 * @param {TableCtx} C
 * @param {unknown} rows
 * @param {Record<string, unknown>} view
 * @returns {{globals: number[]|null, running: number[]|null, handTotals: number[]|null}}
 */
export function sheetView(C, rows, view) {
  const list = Array.isArray(rows) ? rows : [];
  const seats = Number(view.seats) || 4;
  if (!list.length) return { globals: null, running: null, handTotals: null };
  const globals = new Array(seats).fill(0);
  for (const raw of list) {
    const row = typeof raw === 'string' ? JSON.parse(raw) : raw;
    const scores = (row && row.scores) || [];
    for (let s = 0; s < seats; s += 1) globals[s] += Number(scores[s] || 0);
  }
  const running = new Array(seats).fill(0);
  void C;
  return { globals, running, handTotals: globals.slice() };
}

/** Frozen numbers re-exported for the tests / styles contract. */
export const GEOMETRY = Object.freeze({
  BANDS,
  CARD,
  CHIP,
  MINI,
  TIERS,
  HELP_RULES,
});

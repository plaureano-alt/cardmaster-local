/** Pure King score changes and DOM-owned flight destinations. */

/** A missing/null/non-numeric wire value is not a real zero. */
export function scoreValue(value) {
  return typeof value === 'number' && Number.isFinite(value) ? value : null;
}

/**
 * Compare supplied authoritative columns once per seat (never sum hand + total).
 * Completed-hand totals take precedence over a simultaneous running-hand reset.
 * @param {object} before @param {object} after
 * @returns {Array<{seat: number, delta: number}>}
 */
export function changedScores(before, after) {
  const result = [];
  for (let seat = 0; seat < 4; seat += 1) {
    for (const column of ['total', 'hand']) {
      const a = scoreValue(before?.scores?.[seat]?.[column]);
      const b = scoreValue(after?.scores?.[seat]?.[column]);
      if (a !== null && b !== null && a !== b) {
        result.push({seat, delta: b - a});
        break;
      }
    }
  }
  return result;
}

/**
 * Resolve each changed wire seat to its real, visible row, not a seat position.
 * The open King sheet wins over the in-felt board; folded phones keep receipts.
 * @param {Element} host @param {Array<{seat: number, delta: number}>} changes
 * @returns {Array<{seat: number, delta: number, element: Element}>}
 */
export function scoreRowTargets(host, changes) {
  return changes.flatMap(change => {
    for (const selector of [`.sheet-ov tr[data-seat="${change.seat}"]`,
      `.score .srow[data-seat="${change.seat}"]`,
      `.score-flight-receipt[data-seat="${change.seat}"]`]) {
      const element = host.querySelector(selector);
      const rect = element?.getBoundingClientRect();
      if (rect?.width && rect?.height && (!element.getClientRects || element.getClientRects().length)) {
        return [{...change, element}];
      }
    }
    return [];
  });
}

/**
 * Mirror king.Table.Scores for one completed trick (trickIndex is one-based).
 * @param {{contract: string, cards: Array<{seat: number, card: string}>, trickIndex: number}} points
 * @returns {{perCard: number[], perTrick: number, total: number}}
 */
export function compute({ contract, cards, trickIndex }) {
  const perCard = cards.map(({ card }) => {
    const rank = card?.slice(0, -1);
    const suit = card?.slice(-1);
    switch (contract) {
      case 'no_hearts': return suit === 'H' ? -20 : 0;
      case 'no_queens': return rank === 'Q' ? -50 : 0;
      case 'no_kings_jacks': return rank === 'K' || rank === 'J' ? -30 : 0;
      case 'no_king_of_hearts': return card === 'KH' ? -160 : 0;
      default: return 0;
    }
  });
  let perTrick = 0;
  switch (contract) {
    case 'no_tricks': perTrick = -20; break;
    case 'last_two_tricks': perTrick = trickIndex === 12 || trickIndex === 13 ? -90 : 0; break;
    case 'festa_up':
    case 'festa_no_trump': perTrick = 25; break;
    case 'festa_down': perTrick = -75; break;
  }
  return { perCard, perTrick, total: perCard.reduce((sum, value) => sum + value, perTrick) };
}

/** SUECA display hierarchy, matching the server's sueca.SortHand wire order. */
import { parseCard } from './layout.mjs';

// Never share this ladder with KING/Bridge: seven is a SUECA power card.
const SUECA_RANKS = Object.freeze(['A', '7', 'K', 'J', 'Q', '6', '5', '4', '3', '2']);
const SUECA_SUITS = Object.freeze(['D', 'C', 'H', 'S']);

/**
 * Trump first, then suit groups with Sueca strength descending.
 * @param {string} token
 * @param {string|null} [trump]
 * @returns {number}
 */
export function suecaCardSortKey(token, trump = null) {
  const { suit, rank } = parseCard(token);
  const rankIndex = SUECA_RANKS.indexOf(rank);
  const suitIndex = SUECA_SUITS.indexOf(suit);
  const trumpFirst = suit === String(trump || '').toUpperCase() ? 0 : 1;
  return trumpFirst * 1000 + (suitIndex < 0 ? SUECA_SUITS.length : suitIndex) * 100
    + (rankIndex < 0 ? SUECA_RANKS.length : rankIndex);
}

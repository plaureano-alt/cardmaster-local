// The server extends #297's personal window into a sorted union with absolute ranks.
/** Keep each ranked row once; ownership does not require a ranked human account.
 * @param {Array<object>} top
 * @param {Array<object>} window
 * @returns {Array<object>}
 */
export function leaderboardRows(top, window = []) {
  const ranks = new Set();
  const keys = new Set();
  return [...top.slice(0, 10), ...window.filter((row) => row.rank > 10)]
    .filter((row) => {
      if (!Number.isInteger(row.rank) || row.rank < 1 || ranks.has(row.rank) || keys.has(row.key)) return false;
      ranks.add(row.rank);
      keys.add(row.key);
      return true;
    }).sort((a, b) => a.rank - b.rank);
}

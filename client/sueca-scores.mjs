// Sueca score history is data, never a sheet UI. The server publishes rows
// when hands finish: ROUND uses the latest row, TOTAL uses live card_points.

/** @param {unknown} raw @returns {Array<Record<string, any>>} */
export function suecaScoreRows(raw) {
  if (!Array.isArray(raw)) return [];
  return raw.flatMap((value) => {
    try {
      const row = typeof value === 'string' ? JSON.parse(value) : value;
      return row && typeof row === 'object' && !Array.isArray(row) ? [row] : [];
    } catch { return []; }
  });
}

/**
 * Subscribe to wire history as data, not a sheet-opening UI event. A complete
 * scoresheet replaces the snapshot; repeated reconnect snapshots never add up.
 * @param {{on: Function}} client
 * @param {(rows: Array<Record<string, any>>) => void} update
 * @returns {() => void}
 */
export function observeSuecaScores(client, update) {
  let rows = [];
  const off = [
    client.on('scoresheet', (msg) => { rows = suecaScoreRows(msg?.rows); update(rows); }),
    client.on('hand_history_append', (msg) => {
      for (const row of suecaScoreRows([msg?.row])) {
        const at = rows.findIndex((r) => r.hand === row.hand);
        if (at < 0) rows = [...rows, row];
        else rows = rows.map((r, i) => i === at ? row : r);
      }
      update(rows);
    }),
  ];
  return () => off.forEach((stop) => stop());
}

/** @param {unknown} value @returns {number|null} */
export function scoreNumber(value) {
  return value !== null && value !== undefined && value !== '' && Number.isFinite(Number(value))
    ? Math.max(0, Number(value)) : null;
}

/**
 * Useful final comparisons: best hand (first on ties), total tricks and risks
 * earned. risks_won is per hand; risks_total is cumulative, NOT attempts (see
 * live/sueca_live.go). Missing evidence stays unknown, never a guessed zero.
 * @param {Array<Record<string, any>>} rows wire history
 * @returns {Array<{team: number, best: {hand: number, points: number}|null, tricks: number|null, won: number|null}>}
 */
export function suecaStats(rows) {
  return [0, 1].map((team) => {
    let best = null;
    const sum = (key) => rows.length && rows.every((r) => scoreNumber(r[key]?.[team]) !== null)
      ? rows.reduce((n, r) => n + scoreNumber(r[key][team]), 0) : null;
    for (const row of rows) {
      const points = scoreNumber(row.team_points?.[team]);
      const hand = scoreNumber(row.hand);
      if (points !== null && hand !== null && (!best || points > best.points)) best = { hand: hand + 1, points };
    }
    return { team, best, tricks: sum('tricks_won'), won: sum('risks_won') };
  });
}

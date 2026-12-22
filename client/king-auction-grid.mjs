/** Fixed KING bid cells; only the server's legal menu enables actions. */
export function bidGridModel({ legalBids = [], canPass = false } = {}, wide = false) {
  const legal = new Set(legalBids);
  const codes = '1+ 2+ 3+ 1- 4+ 5+ 6+ 2- 7+ 8+ 3- 9+ 10+ 11+ 12+ 13+'.split(' ');
  const columns = wide ? 6 : 4, rows = Math.ceil((codes.length + 1) / columns), cell = 40, gap = 4;
  const width = columns * cell + (columns - 1) * gap;
  const height = rows * cell + (rows - 1) * gap;
  return {
    cells: codes.map((code, index) => ({ code,
      label: code.endsWith('-') ? `-${code.slice(0, -1)}` : code.slice(0, -1),
      enabled: legal.has(code),
      rect: { x: index % columns * (cell + gap), y: Math.floor(index / columns) * (cell + gap), width: cell, height: cell },
    })),
    pass: { label: 'PASS', enabled: Boolean(canPass),
      rect: { x: (codes.length % columns) * (cell + gap), y: (rows - 1) * (cell + gap),
        width: width - (codes.length % columns) * (cell + gap), height: cell } },
    geometry: { columns, rows, cell, gap, width, height },
  };
}

/** Render text-only cells, retaining wire bid codes independently of labels. */
export function bidGridMarkup(model) {
  const grid = bidGridModel(model);
  return '<div class="bid-grid">' + grid.cells.map(({ code, label, enabled }) =>
    `<button type="button" class="rung${enabled ? ' legal' : ''}" data-act="bid" data-bid="${code}"${enabled ? '' : ' disabled'}>${label}</button>`).join('')
    + `<button type="button" class="pass" data-act="pass"${grid.pass.enabled ? '' : ' disabled'}>PASS</button></div>`;
}

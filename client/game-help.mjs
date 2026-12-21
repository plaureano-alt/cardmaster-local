/** Pure, localized game rules shared by waiting-room and table help surfaces. */
export const GAME_HELP_RULES = Object.freeze({
  king: Object.freeze(['help.r1', 'help.r2', 'help.r3', 'help.r4']),
  sueca: Object.freeze(Array.from({ length: 5 }, (_, i) => `sueca.help.r${i + 1}`)),
  bridge: Object.freeze(Array.from({ length: 6 }, (_, i) => `bridge.help.r${i + 1}`)),
});
const RULES = GAME_HELP_RULES;

/** @param {unknown} value @returns {string} */
function esc(value) {
  return String(value ?? '').replace(/&/g, '&amp;').replace(/</g, '&lt;')
    .replace(/>/g, '&gt;').replace(/"/g, '&quot;').replace(/'/g, '&#39;');
}

/** No state, listeners or wire actions. @param {string} game @param {Function} T */
export function gameHelpRulesMarkup(game, T) {
  return (RULES[game] || []).map((key) => `<li>${esc(T(key))}</li>`).join('');
}

/** Pre-game help never claims that a round is already in progress.
 * @param {string} game @param {Function} T @returns {string}
 */
export function lobbyHelpMarkup(game, T) {
  if (!RULES[game]) return '';
  const title = game === 'king' ? 'help.title' : `${game}.help.title`;
  return `<dialog class="lobby-help" id="lobby-help" aria-labelledby="lobby-help-title" data-game="${game}">`
    + `<h3 class="cm-overlay-head" id="lobby-help-title">${esc(T(title))}</h3>`
    + (game === 'king' ? `<p>${esc(T('help.pregame'))}</p>` : '')
    + `<ul>${gameHelpRulesMarkup(game, T)}</ul>`
    + `<button class="btn cm-overlay-close" type="button" data-act="lobby-help-close" autofocus>${esc(T('help.close'))}</button>`
    + '</dialog>';
}

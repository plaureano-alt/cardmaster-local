/** Lobby affordances mirror server grants; they never authorize wire requests. */
export function gameAccess(state) {
  const anonymous = !state.account || state.anonymous;
  const service = state.account?.service === true;
  return {
    anonymous: anonymous && !service,
    allGames: service || (!anonymous && state.account?.allGames === true),
    top10: true,
  };
}

/** The three known games are public; unknown games remain unavailable. */
export function canCreateGame(state, game) {
  return game === 'king' || game === 'sueca' || game === 'bridge';
}

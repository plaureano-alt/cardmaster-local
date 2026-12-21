/** Parse a query, fragment, URL, or bare room code. */
export function parseRoomCode(hash) {
  if (!hash) return null;
  let raw = String(hash).trim();
  if (!raw) return null;
  const question = raw.indexOf('?');
  const fragment = raw.indexOf('#');
  const hasQuery = question !== -1 && (fragment === -1 || question < fragment);
  const query = hasQuery ? raw.slice(question + 1).split('#')[0] : '';
  const join = new URLSearchParams(query).get('join');
  if (join !== null) raw = join;
  else if (raw.includes('#')) raw = raw.slice(raw.indexOf('#') + 1);
  else if (hasQuery) return null;
  if (/^room=/i.test(raw)) raw = new URLSearchParams(raw).get('room') || '';
  const match = raw.toUpperCase().match(/([A-Z]+[-_ ]?\d{1,3})/);
  if (!match) return null;
  return match[1].replace(/[_ ]/g, '-');
}

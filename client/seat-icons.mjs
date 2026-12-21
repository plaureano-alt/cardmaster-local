/**
 * Text-free seat identities in the top-bar gear's SVG language.
 * @param {'mask'|'robot'|'star'} kind
 * @returns {string} decorative inline SVG; the adjacent seat text is accessible
 */
export function seatIdentitySVG(kind) {
  const drawings = {
    mask: '<path d="M3 8c3 0 5-2 9-2s6 2 9 2l-1 7c-3 3-5 1-8-1-3 2-5 4-8 1Z"/><path d="m6 10 4 1-2 2-2-1Zm12 0-4 1 2 2 2-1Z"/>',
    robot: '<rect x="4" y="6" width="16" height="14" rx="3"/><path d="M12 3v3M2 11v5m20-5v5M8 16h8"/><circle cx="8" cy="11" r="1"/><circle cx="16" cy="11" r="1"/>',
    star: '<path d="m12 3 2.8 5.7 6.2.9-4.5 4.4 1.1 6.2-5.6-3-5.6 3 1.1-6.2L3 9.6l6.2-.9Z"/>',
  };
  if (!Object.hasOwn(drawings, kind)) throw new RangeError(`Unknown seat identity: ${kind}`);
  return `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${drawings[kind]}</svg>`;
}

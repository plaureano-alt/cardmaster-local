// Transient quick-chat presentation only; never part of the snapshot fold.
import { esc } from './shell.mjs';

export const EMOTE_CODES = Object.freeze([
  'palmas', 'boa', 'eh_la', 'a_rir', 'ufa', 'hum', 'toma', 'desculpa',
]);

/** Resolve only frozen wire codes to seeded catalog keys. */
export function emoteKey(code) {
  return EMOTE_CODES.includes(code) ? `emote.${code}` : null;
}

/** Append a valid transient event, retaining at most eight entries. */
export function foldEmote(feed = [], event) {
  if (event?.t !== 'emote' || !emoteKey(event.emote)
      || !Number.isInteger(event.seat) || event.seat < 0) return feed;
  return [...feed, { seat: event.seat, emote: event.emote }].slice(-8);
}

/** One tap sends a code, never localized display text. */
export function emoteBarMarkup() {
  return '<div class="emote-bar" data-al="chat.title">'
    + EMOTE_CODES.map((code) => `<button type="button" data-emote="${code}" data-t="${emoteKey(code)}"></button>`).join('')
    + '</div>';
}

/** Feed text is formatted entirely through the seeded catalog. */
export function emoteFeedMarkup(feed, seatName, T) {
  const rows = feed.map(({ seat, emote }) => '<li>'
    + esc(T('chat.emote', { who: seatName(seat), e: T(emoteKey(emote)) })) + '</li>').join('');
  return '<section class="emote-feed"><h3>' + esc(T('chat.title')) + '</h3>'
    + (rows ? `<ol aria-live="polite">${rows}</ol>` : `<p>${esc(T('chat.empty'))}</p>`)
    + '</section>';
}

/** A pulse requires two known numeric values; initial/unknown cells stay still. */
export function scoreCellChanged(previous, current) {
  return typeof previous === 'number' && Number.isFinite(previous)
    && typeof current === 'number' && Number.isFinite(current) && previous !== current;
}

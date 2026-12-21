import { botLevelKey, botNameKey } from './table-list.mjs';

/**
 * Identity for Sueca/Bridge's dedicated name line. Bots never use seat numbers.
 * Accept the catalog key when supplied, or resolve the existing wire tier.
 * @param {Record<string, any>|undefined} row room roster entry
 * @param {string} humanName resolved nick or human-seat fallback
 * @param {(key: string) => string} T catalog translator
 * @returns {string}
 */
export function compactSeatName(row, humanName, T) {
  if (row?.conn !== 'bot') return humanName;
  const translated = (key) => {
    const value = key && T(key);
    return value && value !== key ? value : '';
  };
  const fullKey = row.botNameKey || botNameKey(row.difficulty);
  const shortKey = row.botNameKey
    ? row.botNameKey.replace(/_label$/, '_short')
    : botNameKey(row.difficulty, true);
  const name = translated(shortKey) || translated(fullKey) || T('seat.tag_bot');
  const rung = translated(botLevelKey(row.level));
  return rung ? `(${rung}) ${name}` : name;
}

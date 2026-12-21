// Quiet, entirely local card sounds. Audio is created lazily after a gesture.
export function createCardSound({ storage, getEnabled, getAudioContext, doc } = {}) {
  let enabled = true;
  try {
    const saved = JSON.parse(storage?.getItem?.('cardmaster.settings') || 'null');
    if (typeof saved?.sound === 'boolean') enabled = saved.sound;
  } catch (_) { /* Storage may be unavailable or corrupt. */ }
  let ctx = null;
  const documentRef = doc ?? (typeof document === 'undefined' ? null : document);
  const isEnabled = () => enabled && (getEnabled ? Boolean(getEnabled()) : true);

  function unlockCardAudio() {
    try {
      if (!isEnabled()) return;
      if (!ctx) {
        if (getAudioContext) ctx = getAudioContext();
        else {
          const Audio = globalThis.AudioContext || globalThis.webkitAudioContext;
          if (Audio) ctx = new Audio();
        }
      }
      if (ctx?.state === 'suspended') ctx.resume()?.catch?.(() => {});
    } catch (_) { /* Audio is optional, including in private/headless contexts. */ }
  }
  for (const event of ['pointerdown', 'keydown']) {
    documentRef?.addEventListener?.(event, unlockCardAudio, { passive: true });
  }

  function tone(time, duration, volume, start, end, lowpass = false) {
    const oscillator = ctx.createOscillator();
    const gain = ctx.createGain();
    oscillator.type = 'sine';
    oscillator.frequency.setValueAtTime(start, time);
    oscillator.frequency.exponentialRampToValueAtTime(end, time + duration);
    gain.gain.setValueAtTime(0.0001, time);
    gain.gain.exponentialRampToValueAtTime(volume, time + 0.001);
    gain.gain.exponentialRampToValueAtTime(0.0001, time + duration);
    if (lowpass) {
      const filter = ctx.createBiquadFilter();
      filter.type = 'lowpass';
      filter.frequency.setValueAtTime(300, time);
      oscillator.connect(filter); filter.connect(gain);
    } else oscillator.connect(gain);
    gain.connect(ctx.destination);
    oscillator.start(time); oscillator.stop(time + duration);
  }

  function brush(time, duration, volume, frequency) {
    const length = Math.max(1, Math.ceil(ctx.sampleRate * duration));
    const buffer = ctx.createBuffer(1, length, ctx.sampleRate);
    const samples = buffer.getChannelData(0);
    for (let i = 0; i < length; i++) samples[i] = Math.random() * 2 - 1;
    const source = ctx.createBufferSource();
    const filter = ctx.createBiquadFilter();
    const gain = ctx.createGain();
    source.buffer = buffer;
    filter.type = 'bandpass';
    filter.frequency.setValueAtTime(frequency, time);
    gain.gain.setValueAtTime(0.0001, time);
    gain.gain.exponentialRampToValueAtTime(volume, time + 0.001);
    gain.gain.exponentialRampToValueAtTime(0.0001, time + duration);
    source.connect(filter); filter.connect(gain); gain.connect(ctx.destination);
    source.start(time); source.stop(time + duration);
  }

  function playCardDeal() {
    try {
      if (!isEnabled() || !ctx || ctx.state !== 'running') return;
      for (let i = 0; i < 5; i++) {
        const time = ctx.currentTime + i * 0.055;
        brush(time, 0.028, 0.045, 1400 + Math.random() * 800);
        tone(time, 0.028, 0.025, 170, 100);
      }
    } catch (_) { /* Sound must never interrupt play. */ }
  }

  function playCardLand({ delayMs = 0 } = {}) {
    try {
      if (!isEnabled() || !ctx || ctx.state !== 'running') return;
      const time = ctx.currentTime + Math.max(0, Number(delayMs) || 0) / 1000;
      tone(time, 0.045, 0.08, 140, 65, true);
      brush(time, 0.022, 0.06, 1800 * (0.95 + Math.random() * 0.1));
    } catch (_) { /* Sound must never interrupt play. */ }
  }

  return { setEnabled(value) { enabled = Boolean(value); }, playCardDeal, playCardLand, unlockCardAudio };
}

export const cardSound = createCardSound();
export const playCardDeal = (...args) => cardSound.playCardDeal(...args);
export const playCardLand = (...args) => cardSound.playCardLand(...args);
export const unlockCardAudio = (...args) => cardSound.unlockCardAudio(...args);

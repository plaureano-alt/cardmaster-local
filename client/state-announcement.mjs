/** Minimum reading time for every published state sentence (Gitea #242). */
export const STATE_ANNOUNCEMENT_MS = 1500;

/**
 * Retain a published sentence for a full reading interval. Unpublished updates
 * coalesce to the latest state, rather than replaying obsolete turns. Timers
 * start at published(), after the DOM has been translated, not at wire receipt.
 * @param {{later: Function, clearLater: Function, changed: Function}} options
 * @returns {{offer: Function, published: Function, dispose: Function,
 *            readonly current: object|null, readonly locked: boolean}}
 */
export function stateAnnouncement({ later, clearLater, changed }) {
  let current = null;
  let identity = null;
  let pending = null;
  let timer = null;
  let locked = false;
  let needsPublication = false;
  let disposed = false;
  const key = (value) => JSON.stringify(value);
  function select(value) {
    current = value;
    identity = key(value);
    pending = null;
    needsPublication = true;
    locked = true;
  }
  return {
    get current() { return current; },
    get locked() { return locked; },
    offer(value) {
      if (disposed) return current;
      if (!current) select(value);
      else if (key(value) === identity) pending = null;
      else if (locked) pending = value;
      else select(value);
      return current;
    },
    published() {
      if (disposed || !needsPublication) return;
      needsPublication = false;
      timer = later(() => {
        timer = null;
        if (disposed) return;
        locked = false;
        if (pending) select(pending);
        changed();
      }, STATE_ANNOUNCEMENT_MS);
    },
    dispose() {
      disposed = true;
      if (timer !== null) clearLater(timer);
      timer = null;
      pending = null;
    },
  };
}

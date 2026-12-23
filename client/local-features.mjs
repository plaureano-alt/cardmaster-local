// The local build has no online account, sharing, or tournament services.
import { botDifficulties } from './room-setup.mjs';

class AnonymousState {
  constructor() {
    this.account = null;
    this.anonymous = true;
    this.seat = null;
    this.busy = false;
    this.error = '';
    this.probePending = null;
    this.revision = 0;
  }

  afterProbe(fn) { return fn(); }
  joinOptions() { return { anonymous: true }; }
  bindSeat() { this.seat = Object.freeze({ anonymous: true, accountID: null }); return this.seat; }
  leaveSeat() { this.seat = null; }
  get playingAnonymously() { return true; }
}

export function createFeatureBridge() {
  return {
    localOnly: true,
    accountState: new AnonymousState(),
    authClient: null,
    botDiscovery: ({ C } = {}) => ({
      start(picker) {
        picker.pending = false;
        if (!C?.client?.open) {
          picker.failed = true;
          return;
        }
        picker.failed = false;
        picker.bots = botDifficulties(picker.game).map((difficulty) => ({
          difficulty,
          owner: 'CardMaster',
        }));
      },
      invite: () => {},
    }),
    attachCompetitionEvents: () => {},
    competitionNotice: () => null,
    competitionOpen: () => {},
    createShellOnlineController,
  };
}

export function createShellOnlineController() {
  return {
    competitionView: () => '',
    onlineInviteMarkup: () => '',
    competitionPick: () => false,
    competitionAction: () => false,
    shareAction: () => false,
    attachShareEvents: () => {},
    cancelShare: () => {},
    handleRoute: () => false,
    setExtraHeader: () => {},
    extraScreen: () => '',
    loadExtras: () => {},
    renderHostButton: () => '',
    renderHostExtras: () => '',
    syncExtraModal: () => {},
    handleExtraAction: () => false,
    handleExtraInput: () => false,
    handleExtraKey: () => false,
    mountExtra: () => false,
    openPublicExtra: () => false,
    hasPublicExtra: () => false,
    hasExtraView: () => false,
    extraGame: () => undefined,
    fitExtra: () => {}, // Live tables use the shared shell coordinator.
    setArchiveOwner: () => {},
    dispose: () => {},
    prepareAuth: () => {},
    renderAuth: () => {},
    syncAuthModal: () => {},
    handleOnlineAction: () => false,
    handleOnlineInput: () => false,
    handleOnlineKey: () => false,
    installAuthListeners: () => {},
    probeSession: () => {},
    handleAuthCallback: () => {},
    additionalScreens: () => [],
    roomCreateExtras: (_game, _extra, seatPlan) => ({ seat_plan: seatPlan }),
  };
}

export const endgameExtrasMarkup = () => '';
export const storageBannerMarkup = () => '';
export const isExtraViewportOverlay = () => false;
export function leaderboardRowName(row, botLabel, T) {
  const key = String(row?.key || '');
  if (key.startsWith('bot:')) {
    const tier = String(row?.difficulty || (key === 'bot:h2' ? 'bot_gpts' : key.slice(4)));
    return `${T('room.seat_bot')} · ${botLabel(tier, row?.level, false)}`;
  }
  const name = typeof row?.display_nick === 'string' && row.display_nick.trim() ? row.display_nick : '';
  return name || T('lb.registered_unknown');
}
export function seatRatingText(participant) {
  if (!participant || participant.anonymous || !Number.isFinite(participant.rating)
    || participant.conn === 'bot' || participant.bot_slot) return '—';
  return participant.rating.toFixed(1);
}
export const extraPickerBots = () => [];
export const bridgeExtraSheetMarkup = () => '';
export const bridgeExtraGameOverMarkup = () => '';
export const attachBridgeExtras = () => () => {};
export const bridgeExtrasData = (bridge) => bridge;
export const bridgeExtrasActive = () => false;
export const bridgeExtrasSnapshot = () => null;
export const bridgeExtrasInitial = () => ({});
export const bridgeExtrasAction = () => false;
export const bridgeExtrasAfterState = () => {};
export const tableClock = () => null;
export const initBridgeTableExtras = () => {};
export function createTableClock(C) {
  const timers = new Set();
  return {
    get active() { return false; },
    later(fn, ms) {
      const timer = C.doc?.defaultView?.setTimeout || setTimeout;
      let id;
      id = timer(() => { timers.delete(id); fn(); }, ms);
      timers.add(id);
      return id;
    },
    cancel(id) {
      timers.delete(id);
      (C.doc?.defaultView?.clearTimeout || clearTimeout)(id);
    },
    track() {},
    dispose() {
      for (const id of timers) (C.doc?.defaultView?.clearTimeout || clearTimeout)(id);
      timers.clear();
    },
  };
}
export const extraRoomCreateOptions = () => null;
export const unavailableSetterMarkup = () => '<span aria-hidden="true">—</span>';
export const EXTRA_RECOGNIZED_TYPES = [];
export const EXTRA_PENDING_TYPES = [];
export const handleClientExtraMessage = () => false;
export const attachClientExtraMethods = () => {};
export const whatsappAvailable = () => false;

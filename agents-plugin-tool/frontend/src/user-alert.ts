// User-directed alert delivery (`call_user` / alarm fires):
// - Zero-asset WebAudio chime ("normal") and repeating alarm cadence ("alarm")
// - Cross-tab claim deduplication (BroadcastChannel + localStorage fallback)
// - 30-minute played-alert_id replay memory so reloads/reconnects render visually
//   without replaying audio or duplicate OS notifications
// - Focus/urgency OS notification policy (never suppressed by viewed-session filter
//   for in-page banner/audio; OS cue only when unfocused or hidden)
// - Accessible borderless tonal alert banner stack (`d-ualert-*` classes)

export type UserAlertUrgency = "normal" | "alarm";

export interface UserAlertPayload {
  alert_id: string;
  reply_id: string;
  title: string;
  message: string;
  urgency: UserAlertUrgency;
  topic?: string;
  alarm_id?: string;
  created_at?: string;
}

export interface UserAlertDismissPayload {
  alert_id: string;
}

export interface NormalizedUserAlert {
  alert_id: string;
  reply_id: string;
  title: string;
  message: string;
  urgency: UserAlertUrgency;
  topic: string;
  alarm_id: string;
  created_at: string;
}

export interface AudioParamLike {
  setValueAtTime(value: number, startTime: number): unknown;
  linearRampToValueAtTime(value: number, endTime: number): unknown;
}

export interface AudioGainNodeLike {
  gain: AudioParamLike;
  connect(destination: unknown): unknown;
  disconnect?(): void;
}

export interface AudioOscillatorNodeLike {
  type: string;
  frequency: AudioParamLike;
  connect(destination: unknown): unknown;
  start(when?: number): void;
  stop(when?: number): void;
  disconnect?(): void;
}

export interface AudioContextLike {
  readonly state: string;
  readonly currentTime: number;
  readonly destination: unknown;
  createOscillator(): AudioOscillatorNodeLike;
  createGain(): AudioGainNodeLike;
  resume(): Promise<void> | void;
  close?(): Promise<void> | void;
}

export interface TimerHost {
  setTimeout(fn: () => void, ms: number): unknown;
  clearTimeout(handle: unknown): void;
  setInterval(fn: () => void, ms: number): unknown;
  clearInterval(handle: unknown): void;
}

export interface BroadcastChannelLike {
  postMessage(message: unknown): void;
  close(): void;
  addEventListener(type: "message", listener: (ev: { data: unknown }) => void): void;
  removeEventListener?(type: "message", listener: (ev: { data: unknown }) => void): void;
}

export interface LockManagerLike {
  request<T>(
    name: string,
    options: { mode?: "exclusive" | "shared" },
    callback: () => Promise<T> | T,
  ): Promise<T>;
}

export interface StorageLike {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
  removeItem?(key: string): void;
}

export interface NativeNotifyOptions {
  urgency?: UserAlertUrgency;
  sessionId?: string;
  topic?: string;
}

export interface NativeNotifyClickPayload {
  tag?: string;
  sessionId?: string;
  topic?: string;
}

export interface NativeNotifyBridge {
  notify?: (
    title: string,
    body: string,
    tag?: string,
    opts?: NativeNotifyOptions,
  ) => boolean | Promise<boolean>;
  onClick?: (cb: (payload: NativeNotifyClickPayload) => void) => (() => void) | void;
  clearAttention?: () => void;
}

export interface BrowserNotificationInstance {
  onclick: (() => void) | null;
  close(): void;
}

export interface BrowserNotificationCtor {
  readonly permission: string;
  new (title: string, opts?: { body?: string; tag?: string }): BrowserNotificationInstance;
}

export type FetchLike = (
  input: string,
  init?: { method?: string; credentials?: "same-origin" | "include" | "omit" },
) => Promise<unknown>;

export const CALL_USER_TAG_PREFIX = "ws-call-user:";
export const TOPIC_HASH_PREFIX = "#ws-topic=";
export const USER_ALERT_CHANNEL = "ws-user-alerts";
export const USER_ALERT_PLAYED_STORAGE_KEY = "ws.userAlerts.played";
export const USER_ALERT_CLAIM_STORAGE_KEY = "ws.userAlerts.claims";
export const USER_ALERT_DISMISS_STORAGE_KEY = "ws.userAlerts.dismiss";
export const ALARM_CADENCE_INTERVAL_MS = 4500;
export const ALARM_AUTO_STOP_MS = 120000;
export const PLAYED_TTL_MS = 1800000;
export const CLAIM_LEASE_MS = 5000;
export const CLAIM_SETTLE_MS = 60;

interface ToneSpec {
  freq: number;
  startOffsetSec: number;
  durationSec: number;
  peakGain: number;
  wave: string;
}

// Soft 2-tone chime (~400ms total duration) for urgency: "normal".
const NORMAL_CHIME_TONES: readonly ToneSpec[] = [
  { freq: 587.33, startOffsetSec: 0.0, durationSec: 0.18, peakGain: 0.14, wave: "sine" },
  { freq: 880.0, startOffsetSec: 0.16, durationSec: 0.24, peakGain: 0.16, wave: "sine" },
];

// Distinct 3-tone cadence (~540ms per burst) repeated every 4.5s for urgency: "alarm".
const ALARM_CADENCE_TONES: readonly ToneSpec[] = [
  { freq: 880.0, startOffsetSec: 0.0, durationSec: 0.15, peakGain: 0.2, wave: "triangle" },
  { freq: 1174.66, startOffsetSec: 0.17, durationSec: 0.15, peakGain: 0.22, wave: "triangle" },
  { freq: 880.0, startOffsetSec: 0.34, durationSec: 0.2, peakGain: 0.22, wave: "triangle" },
];

export function extractCallUserAlertId(tag: string | null | undefined): string | null {
  if (typeof tag !== "string" || !tag.startsWith(CALL_USER_TAG_PREFIX)) return null;
  const id = tag.slice(CALL_USER_TAG_PREFIX.length).trim();
  return id || null;
}

export function formatTopicHash(topic: string): string {
  const trimmed = topic.trim();
  return trimmed ? TOPIC_HASH_PREFIX + encodeURIComponent(trimmed) : "";
}

export function parseTopicHash(hash: string | null | undefined): string | null {
  if (typeof hash !== "string" || !hash.startsWith(TOPIC_HASH_PREFIX)) return null;
  const raw = hash.slice(TOPIC_HASH_PREFIX.length);
  if (!raw) return null;
  try {
    const decoded = decodeURIComponent(raw).trim();
    return decoded || null;
  } catch {
    return null;
  }
}

export function normalizeUserAlert(raw: unknown): NormalizedUserAlert | null {
  if (!raw || typeof raw !== "object") return null;
  const obj = raw as Record<string, unknown>;
  const alertId = typeof obj["alert_id"] === "string" ? obj["alert_id"].trim() : "";
  if (!alertId) return null;
  const replyId = typeof obj["reply_id"] === "string" ? obj["reply_id"].trim() : "";
  const title = typeof obj["title"] === "string" ? obj["title"].trim() : "";
  const message = typeof obj["message"] === "string" ? obj["message"].trim() : "";
  const urgency: UserAlertUrgency = obj["urgency"] === "alarm" ? "alarm" : "normal";
  const topic = typeof obj["topic"] === "string" ? obj["topic"].trim() : "";
  const alarmId = typeof obj["alarm_id"] === "string" ? obj["alarm_id"].trim() : "";
  const createdAt = typeof obj["created_at"] === "string" ? obj["created_at"].trim() : "";
  return {
    alert_id: alertId,
    reply_id: replyId,
    title: title || "Alert",
    message,
    urgency,
    topic,
    alarm_id: alarmId,
    created_at: createdAt,
  };
}

function defaultTimers(): TimerHost {
  return {
    setTimeout: (fn, ms) => globalThis.setTimeout(fn, ms),
    clearTimeout: (handle) => globalThis.clearTimeout(handle as ReturnType<typeof setTimeout>),
    setInterval: (fn, ms) => globalThis.setInterval(fn, ms),
    clearInterval: (handle) => globalThis.clearInterval(handle as ReturnType<typeof setInterval>),
  };
}

function defaultCreateAudioContext(): AudioContextLike | null {
  const win = globalThis as unknown as {
    AudioContext?: new () => AudioContextLike;
    webkitAudioContext?: new () => AudioContextLike;
  };
  const Ctor = win.AudioContext ?? win.webkitAudioContext;
  if (typeof Ctor !== "function") return null;
  try {
    return new Ctor();
  } catch {
    return null;
  }
}

function defaultRegisterGestureUnlock(onGesture: () => void): () => void {
  const doc = typeof document !== "undefined" ? document : null;
  if (!doc) return () => {};
  const events = ["pointerdown", "keydown", "click"] as const;
  let active = true;
  const cleanup = () => {
    if (!active) return;
    active = false;
    for (const ev of events) {
      doc.removeEventListener(ev, handler, true);
    }
  };
  const handler = () => {
    cleanup();
    onGesture();
  };
  for (const ev of events) {
    doc.addEventListener(ev, handler, true);
  }
  return cleanup;
}

export interface AlertSynthesizerOptions {
  createAudioContext?: () => AudioContextLike | null;
  timers?: TimerHost;
  registerGestureUnlock?: (onGesture: () => void) => () => void;
  alarmIntervalMs?: number;
  alarmMaxDurationMs?: number;
}

export interface AlertSynthesizer {
  playNormal(): boolean;
  playAlarm(alertId: string): boolean;
  stop(alertId: string): void;
  stopAll(): void;
  isAlarmPlaying(alertId: string): boolean;
  dispose(): void;
}

export function createAlertSynthesizer(options: AlertSynthesizerOptions = {}): AlertSynthesizer {
  const createCtx = options.createAudioContext ?? defaultCreateAudioContext;
  const timers = options.timers ?? defaultTimers();
  const registerGestureUnlock = options.registerGestureUnlock ?? defaultRegisterGestureUnlock;
  const alarmIntervalMs = options.alarmIntervalMs ?? ALARM_CADENCE_INTERVAL_MS;
  const alarmMaxDurationMs = options.alarmMaxDurationMs ?? ALARM_AUTO_STOP_MS;

  let ctx: AudioContextLike | null = null;
  let ctxFailed = false;
  let unlockCleanup: (() => void) | null = null;
  let disposed = false;

  interface AlarmRun {
    interval: unknown;
    autoStop: unknown;
  }
  const activeAlarms = new Map<string, AlarmRun>();

  function ensureContext(): AudioContextLike | null {
    if (disposed || ctxFailed) return null;
    if (ctx) return ctx;
    try {
      const created = createCtx();
      if (!created) {
        ctxFailed = true;
        return null;
      }
      ctx = created;
      return ctx;
    } catch {
      ctxFailed = true;
      return null;
    }
  }

  function armGestureUnlock(): void {
    if (disposed || unlockCleanup) return;
    unlockCleanup = registerGestureUnlock(() => {
      unlockCleanup = null;
      if (disposed || !ctx) return;
      try {
        const res = ctx.resume();
        void Promise.resolve(res)
          .then(() => {
            if (!disposed && ctx && ctx.state === "running" && activeAlarms.size > 0) {
              scheduleTones(ctx, ALARM_CADENCE_TONES);
            }
          })
          .catch(() => {});
      } catch {
        // Silent visual-only fallback.
      }
    });
  }

  function scheduleTones(audioCtx: AudioContextLike, tones: readonly ToneSpec[]): boolean {
    try {
      const baseTime = audioCtx.currentTime;
      for (const tone of tones) {
        const osc = audioCtx.createOscillator();
        const gain = audioCtx.createGain();
        const start = baseTime + tone.startOffsetSec;
        const attack = Math.min(0.015, tone.durationSec * 0.25);
        const end = start + tone.durationSec;

        osc.type = tone.wave;
        osc.frequency.setValueAtTime(tone.freq, start);

        gain.gain.setValueAtTime(0.0001, start);
        gain.gain.linearRampToValueAtTime(tone.peakGain, start + attack);
        gain.gain.linearRampToValueAtTime(0.0001, end);

        osc.connect(gain);
        gain.connect(audioCtx.destination);
        osc.start(start);
        osc.stop(end + 0.01);
      }
      return true;
    } catch {
      return false;
    }
  }

  function playBurst(tones: readonly ToneSpec[], shouldPlay?: () => boolean): boolean {
    const audioCtx = ensureContext();
    if (!audioCtx) return false;
    if (shouldPlay && !shouldPlay()) return false;
    if (audioCtx.state === "running") {
      return scheduleTones(audioCtx, tones);
    }
    if (audioCtx.state === "suspended") {
      armGestureUnlock();
      try {
        const resumed = audioCtx.resume();
        if (resumed && typeof (resumed as Promise<void>).then === "function") {
          void (resumed as Promise<void>)
            .then(() => {
              if (!disposed && audioCtx.state === "running" && (!shouldPlay || shouldPlay())) {
                scheduleTones(audioCtx, tones);
              }
            })
            .catch(() => {});
          return false;
        }
        if ((audioCtx.state as string) === "running" && (!shouldPlay || shouldPlay())) {
          return scheduleTones(audioCtx, tones);
        }
      } catch {
        // Silent visual-only fallback.
      }
    }
    return false;
  }

  function playNormal(): boolean {
    if (disposed) return false;
    return playBurst(NORMAL_CHIME_TONES);
  }

  function stop(alertId: string): void {
    const run = activeAlarms.get(alertId);
    if (!run) return;
    activeAlarms.delete(alertId);
    timers.clearInterval(run.interval);
    timers.clearTimeout(run.autoStop);
  }

  function stopAll(): void {
    for (const id of Array.from(activeAlarms.keys())) {
      stop(id);
    }
  }

  function playAlarm(alertId: string): boolean {
    if (disposed || !alertId) return false;
    if (activeAlarms.has(alertId)) return true;

    const shouldPlay = () => activeAlarms.has(alertId);
    const interval = timers.setInterval(() => {
      if (disposed || !activeAlarms.has(alertId)) {
        stop(alertId);
        return;
      }
      playBurst(ALARM_CADENCE_TONES, shouldPlay);
    }, alarmIntervalMs);

    const autoStop = timers.setTimeout(() => {
      stop(alertId);
    }, alarmMaxDurationMs);

    activeAlarms.set(alertId, { interval, autoStop });
    const playedImmediately = playBurst(ALARM_CADENCE_TONES, shouldPlay);
    if (ctxFailed) {
      stop(alertId);
      return false;
    }
    return playedImmediately;
  }

  function isAlarmPlaying(alertId: string): boolean {
    return activeAlarms.has(alertId);
  }

  function dispose(): void {
    disposed = true;
    stopAll();
    if (unlockCleanup) {
      unlockCleanup();
      unlockCleanup = null;
    }
    if (ctx && typeof ctx.close === "function") {
      try {
        void Promise.resolve(ctx.close()).catch(() => {});
      } catch {
        // ignore close failure
      }
    }
    ctx = null;
  }

  return {
    playNormal,
    playAlarm,
    stop,
    stopAll,
    isAlarmPlaying,
    dispose,
  };
}

interface CrossTabMessage {
  type: "claim" | "dismiss";
  alertId: string;
  tabId: string;
  expiresAt?: number;
  committed?: boolean;
}

interface StoredClaim {
  tabId: string;
  expiresAt: number;
  committed?: boolean;
}

export interface UserAlertControllerOptions {
  tabId?: string;
  isSecondaryWindow?: () => boolean;
  isDocumentHidden?: () => boolean;
  isDocumentFocused?: () => boolean;
  now?: () => number;
  timers?: TimerHost;
  locks?: LockManagerLike | null;
  storage?: StorageLike | null;
  createChannel?: (name: string) => BroadcastChannelLike | null;
  addStorageListener?: (listener: (ev: { key: string | null; newValue: string | null }) => void) => () => void;
  synthesizer?: AlertSynthesizer;
  nativeNotify?: () => NativeNotifyBridge | null;
  browserNotification?: () => BrowserNotificationCtor | null;
  focusWindow?: () => void;
  fetchImpl?: FetchLike | null;
  navigate?: (sessionId: string, topic: string) => void;
  onChange?: (alerts: readonly NormalizedUserAlert[]) => void;
  playedTtlMs?: number;
  claimLeaseMs?: number;
  claimSettleMs?: number;
}

export interface UserAlertController {
  receiveAlert(raw: unknown): Promise<boolean>;
  handleRemoteDismiss(alertId: string): void;
  dismiss(alertId: string): void;
  handleNotificationClick(payload: NativeNotifyClickPayload): boolean;
  getActiveAlerts(): NormalizedUserAlert[];
  dispose(): void;
}

function defaultTabId(): string {
  try {
    if (typeof crypto !== "undefined" && typeof crypto.getRandomValues === "function") {
      const bytes = new Uint8Array(8);
      crypto.getRandomValues(bytes);
      let hex = "";
      for (const b of bytes) {
        hex += (b < 16 ? "0" : "") + b.toString(16);
      }
      return "tab-" + hex;
    }
  } catch {
    // fallback below
  }
  return "tab-" + Math.random().toString(36).slice(2, 10) + Date.now().toString(36);
}

function defaultLocks(): LockManagerLike | null {
  try {
    const nav = globalThis.navigator as unknown as { locks?: LockManagerLike } | undefined;
    return nav && typeof nav.locks?.request === "function" ? nav.locks : null;
  } catch {
    return null;
  }
}

function defaultStorage(): StorageLike | null {
  try {
    return typeof window !== "undefined" && window.localStorage ? window.localStorage : null;
  } catch {
    return null;
  }
}

function defaultCreateChannel(name: string): BroadcastChannelLike | null {
  try {
    if (typeof BroadcastChannel === "function") {
      return new BroadcastChannel(name);
    }
  } catch {
    // BroadcastChannel unavailable
  }
  return null;
}

function defaultAddStorageListener(
  listener: (ev: { key: string | null; newValue: string | null }) => void,
): () => void {
  if (typeof window === "undefined") return () => {};
  const handler = (ev: StorageEvent) => {
    listener({ key: ev.key, newValue: ev.newValue });
  };
  window.addEventListener("storage", handler);
  return () => window.removeEventListener("storage", handler);
}

function readJsonRecord<T>(storage: StorageLike | null, key: string): Record<string, T> {
  if (!storage) return {};
  try {
    const raw = storage.getItem(key);
    if (!raw) return {};
    const parsed: unknown = JSON.parse(raw);
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return {};
    return parsed as Record<string, T>;
  } catch {
    return {};
  }
}

function writeJsonRecord(storage: StorageLike | null, key: string, value: unknown): boolean {
  if (!storage) return false;
  try {
    storage.setItem(key, JSON.stringify(value));
    return true;
  } catch {
    // Ignore quota or disabled storage errors.
    return false;
  }
}

export function createUserAlertController(options: UserAlertControllerOptions = {}): UserAlertController {
  const tabId = options.tabId ?? defaultTabId();
  const isSecondaryWindow =
    options.isSecondaryWindow ??
    (() => (globalThis as unknown as { werkschaftSecondary?: unknown }).werkschaftSecondary === true);
  const isDocumentHidden =
    options.isDocumentHidden ?? (() => (typeof document !== "undefined" ? Boolean(document.hidden) : false));
  const isDocumentFocused =
    options.isDocumentFocused ??
    (() => {
      if (typeof document === "undefined") return true;
      return typeof document.hasFocus === "function" ? document.hasFocus() : true;
    });
  const now = options.now ?? (() => Date.now());
  const timers = options.timers ?? defaultTimers();
  const locks = options.locks !== undefined ? options.locks : defaultLocks();
  const storage = options.storage !== undefined ? options.storage : defaultStorage();
  const createChannel = options.createChannel ?? defaultCreateChannel;
  const addStorageListener = options.addStorageListener ?? defaultAddStorageListener;
  const synth = options.synthesizer ?? createAlertSynthesizer({ timers });
  const nativeNotify =
    options.nativeNotify ??
    (() => ((globalThis as unknown as { werkschaftNotify?: NativeNotifyBridge }).werkschaftNotify ?? null));
  const browserNotification =
    options.browserNotification ??
    (() => ((globalThis as unknown as { Notification?: BrowserNotificationCtor }).Notification ?? null));
  const focusWindow =
    options.focusWindow ??
    (() => {
      if (typeof window !== "undefined" && typeof window.focus === "function") {
        window.focus();
      }
    });
  const fetchImpl: FetchLike | null =
    options.fetchImpl !== undefined
      ? options.fetchImpl
      : typeof fetch === "function"
        ? (input, init) => fetch(input, init)
        : null;
  const navigate = options.navigate ?? (() => {});
  const onChange = options.onChange ?? (() => {});
  const playedTtlMs = options.playedTtlMs ?? PLAYED_TTL_MS;
  const claimLeaseMs = options.claimLeaseMs ?? CLAIM_LEASE_MS;
  const claimSettleMs = Math.max(0, options.claimSettleMs ?? CLAIM_SETTLE_MS);

  const activeAlerts = new Map<string, NormalizedUserAlert>();
  const remoteClaims = new Map<string, { tabId: string; expiresAt: number; committed: boolean }>();
  const localPlayed = new Map<string, number>();
  const wonAlerts = new Set<string>();
  const pendingElections = new Map<string, { cancel: () => void }>();

  let channel: BroadcastChannelLike | null = null;
  let channelCleanup: (() => void) | null = null;
  let storageCleanup: (() => void) | null = null;
  let disposed = false;

  function emitChange(): void {
    onChange(Array.from(activeAlerts.values()));
  }

  function clearAttentionIfEmpty(): void {
    if (activeAlerts.size !== 0) return;
    const bridge = nativeNotify();
    if (bridge && typeof bridge.clearAttention === "function") {
      try {
        bridge.clearAttention();
      } catch {
        // Ignore bridge errors.
      }
    }
  }

  function pruneAndReadPlayed(): Record<string, number> {
    const ts = now();
    const stored = readJsonRecord<number>(storage, USER_ALERT_PLAYED_STORAGE_KEY);
    const merged: Record<string, number> = {};
    let changed = false;

    for (const [id, playedAt] of Object.entries(stored)) {
      if (typeof playedAt === "number" && Number.isFinite(playedAt) && ts - playedAt < playedTtlMs) {
        merged[id] = playedAt;
      } else {
        changed = true;
      }
    }
    for (const [id, playedAt] of localPlayed.entries()) {
      if (ts - playedAt < playedTtlMs) {
        const existing = merged[id];
        if (existing === undefined || playedAt > existing) {
          merged[id] = playedAt;
        }
      } else {
        localPlayed.delete(id);
      }
    }
    if (changed) {
      writeJsonRecord(storage, USER_ALERT_PLAYED_STORAGE_KEY, merged);
    }
    return merged;
  }

  function isAlreadyPlayed(alertId: string): boolean {
    const played = pruneAndReadPlayed();
    return played[alertId] !== undefined;
  }

  function markPlayed(alertId: string): boolean {
    const ts = now();
    localPlayed.set(alertId, ts);
    const played = pruneAndReadPlayed();
    played[alertId] = ts;
    return writeJsonRecord(storage, USER_ALERT_PLAYED_STORAGE_KEY, played);
  }

  function postCrossTab(msg: CrossTabMessage): void {
    if (channel) {
      try {
        channel.postMessage(msg);
      } catch {
        // Ignore channel errors.
      }
    }
    if (msg.type === "dismiss" && !channel) {
      // Storage write acts as cross-tab fallback when BroadcastChannel is unavailable.
      writeJsonRecord(storage, USER_ALERT_DISMISS_STORAGE_KEY, {
        alertId: msg.alertId,
        tabId: msg.tabId,
        at: now(),
      });
    }
  }

  function pruneRemoteClaims(ts: number): void {
    for (const [id, claim] of remoteClaims.entries()) {
      if (claim.expiresAt <= ts) {
        remoteClaims.delete(id);
      }
    }
  }

  function pruneStoredClaims(ts: number): Record<string, StoredClaim> {
    const storedClaims = readJsonRecord<StoredClaim>(storage, USER_ALERT_CLAIM_STORAGE_KEY);
    const liveClaims: Record<string, StoredClaim> = {};
    for (const [id, claim] of Object.entries(storedClaims)) {
      if (
        claim &&
        typeof claim.tabId === "string" &&
        typeof claim.expiresAt === "number" &&
        claim.expiresAt > ts
      ) {
        liveClaims[id] = claim;
      }
    }
    return liveClaims;
  }

  function cancelPendingElection(alertId: string): void {
    const pending = pendingElections.get(alertId);
    if (!pending) return;
    pendingElections.delete(alertId);
    pending.cancel();
  }

  function recordRemoteClaim(alertId: string, otherTabId: string, expiresAt: number, committed: boolean): void {
    const ts = now();
    if (!alertId || !otherTabId || otherTabId === tabId || expiresAt <= ts) return;

    const cur = remoteClaims.get(alertId);
    const curLive = cur && cur.expiresAt > ts ? cur : undefined;
    if (
      !curLive ||
      (committed && !curLive.committed) ||
      (committed === curLive.committed && (otherTabId < curLive.tabId || otherTabId === curLive.tabId))
    ) {
      remoteClaims.set(alertId, { tabId: otherTabId, expiresAt, committed });
    }

    if (wonAlerts.has(alertId)) {
      if (!committed) {
        // Re-assert our committed win so a newly opened tab yields during its settle window.
        postCrossTab({
          type: "claim",
          alertId,
          tabId,
          expiresAt: ts + claimLeaseMs,
          committed: true,
        });
      } else if (otherTabId < tabId) {
        // Strict total-order tie-break: if extreme timer throttling caused a split-brain commit,
        // only the higher-tabId loser stops its repeating alarm.
        wonAlerts.delete(alertId);
        synth.stop(alertId);
      }
    }

    if (pendingElections.has(alertId)) {
      if (committed || (channel !== null && otherTabId < tabId)) {
        cancelPendingElection(alertId);
      }
    }
  }

  function hasBlockingRemoteClaim(alertId: string, ts: number, includeUncommittedTieBreak: boolean): boolean {
    pruneRemoteClaims(ts);
    const remote = remoteClaims.get(alertId);
    if (!remote || remote.tabId === tabId || remote.expiresAt <= ts) return false;
    return remote.committed || (includeUncommittedTieBreak && remote.tabId < tabId);
  }

  function commitAndPlay(alert: NormalizedUserAlert, persistToStorage = true): boolean {
    const ts = now();
    const expiresAt = ts + claimLeaseMs;
    wonAlerts.add(alert.alert_id);

    if (persistToStorage) {
      const liveClaims = pruneStoredClaims(ts);
      liveClaims[alert.alert_id] = { tabId, expiresAt, committed: true };
      writeJsonRecord(storage, USER_ALERT_CLAIM_STORAGE_KEY, liveClaims);
      markPlayed(alert.alert_id);
    }

    postCrossTab({ type: "claim", alertId: alert.alert_id, tabId, expiresAt, committed: true });

    // Explicit call_user alerts are never suppressed by notifViewed(rid):
    // in-page alert bar and WebAudio always fire for the claiming tab.
    if (alert.urgency === "alarm") {
      synth.playAlarm(alert.alert_id);
    } else {
      synth.playNormal();
    }

    // OS-level attention cues fire only when the page/window is unfocused or hidden.
    const unfocusedOrHidden = isDocumentHidden() || !isDocumentFocused();
    if (unfocusedOrHidden) {
      deliverOSNotification(alert);
    }
    return true;
  }

  function electViaSettleWindow(alert: NormalizedUserAlert): Promise<boolean> {
    if (disposed || isSecondaryWindow() || !activeAlerts.has(alert.alert_id)) {
      return Promise.resolve(false);
    }
    if (isAlreadyPlayed(alert.alert_id)) {
      return Promise.resolve(false);
    }

    const ts = now();
    // Single-tab environment with no cross-tab transport: play immediately.
    if (!channel && !storage) {
      return Promise.resolve(commitAndPlay(alert));
    }

    // BroadcastChannel arbitration (with or without localStorage).
    if (channel) {
      if (hasBlockingRemoteClaim(alert.alert_id, ts, true)) {
        return Promise.resolve(false);
      }
      const storedClaim = pruneStoredClaims(ts)[alert.alert_id];
      if (storedClaim && storedClaim.tabId !== tabId && storedClaim.committed) {
        return Promise.resolve(false);
      }

      const expiresAt = ts + claimLeaseMs;
      postCrossTab({ type: "claim", alertId: alert.alert_id, tabId, expiresAt, committed: false });

      return new Promise<boolean>((resolve) => {
        let finished = false;
        const finish = (won: boolean) => {
          if (finished) return;
          finished = true;
          pendingElections.delete(alert.alert_id);
          resolve(won);
        };
        const handle = timers.setTimeout(() => {
          if (finished) return;
          const settleTs = now();
          if (
            disposed ||
            isSecondaryWindow() ||
            !activeAlerts.has(alert.alert_id) ||
            isAlreadyPlayed(alert.alert_id) ||
            hasBlockingRemoteClaim(alert.alert_id, settleTs, true)
          ) {
            finish(false);
            return;
          }
          const settledStored = pruneStoredClaims(settleTs)[alert.alert_id];
          if (settledStored && settledStored.tabId !== tabId && settledStored.committed) {
            finish(false);
            return;
          }
          finish(commitAndPlay(alert));
        }, claimSettleMs);

        pendingElections.set(alert.alert_id, {
          cancel: () => {
            timers.clearTimeout(handle);
            finish(false);
          },
        });
      });
    }

    // Pure localStorage fallback (no Web Locks and no BroadcastChannel):
    // write a tentative bid, wait claimSettleMs, then win iff our tabId still owns the slot.
    if (hasBlockingRemoteClaim(alert.alert_id, ts, false)) {
      return Promise.resolve(false);
    }
    const liveClaims = pruneStoredClaims(ts);
    const existingStored = liveClaims[alert.alert_id];
    if (existingStored && existingStored.tabId !== tabId) {
      writeJsonRecord(storage, USER_ALERT_CLAIM_STORAGE_KEY, liveClaims);
      return Promise.resolve(false);
    }

    const expiresAt = ts + claimLeaseMs;
    liveClaims[alert.alert_id] = { tabId, expiresAt, committed: false };
    const wroteBid = writeJsonRecord(storage, USER_ALERT_CLAIM_STORAGE_KEY, liveClaims);
    if (!wroteBid) {
      // Storage disabled/quota exceeded and no channel available: play in this tab.
      return Promise.resolve(commitAndPlay(alert));
    }

    return new Promise<boolean>((resolve) => {
      let finished = false;
      const finish = (won: boolean) => {
        if (finished) return;
        finished = true;
        pendingElections.delete(alert.alert_id);
        resolve(won);
      };
      const handle = timers.setTimeout(() => {
        if (finished) return;
        const settleTs = now();
        if (
          disposed ||
          isSecondaryWindow() ||
          !activeAlerts.has(alert.alert_id) ||
          isAlreadyPlayed(alert.alert_id) ||
          hasBlockingRemoteClaim(alert.alert_id, settleTs, false)
        ) {
          finish(false);
          return;
        }
        const settled = pruneStoredClaims(settleTs)[alert.alert_id];
        if (!settled || settled.tabId !== tabId) {
          finish(false);
          return;
        }
        finish(commitAndPlay(alert));
      }, claimSettleMs);

      pendingElections.set(alert.alert_id, {
        cancel: () => {
          timers.clearTimeout(handle);
          finish(false);
        },
      });
    });
  }

  async function electAndDeliver(alert: NormalizedUserAlert): Promise<boolean> {
    if (locks && storage) {
      let outcome: "won" | "lost" | "fallback" = "fallback";
      try {
        outcome = await locks.request<"won" | "lost" | "fallback">(
          "ws-user-alert:" + alert.alert_id,
          { mode: "exclusive" },
          () => {
            if (disposed || isSecondaryWindow() || !activeAlerts.has(alert.alert_id)) {
              return "lost";
            }
            if (isAlreadyPlayed(alert.alert_id)) {
              return "lost";
            }
            const ts = now();
            if (hasBlockingRemoteClaim(alert.alert_id, ts, true)) {
              return "lost";
            }
            const liveClaims = pruneStoredClaims(ts);
            const existingStored = liveClaims[alert.alert_id];
            if (existingStored && existingStored.tabId !== tabId) {
              writeJsonRecord(storage, USER_ALERT_CLAIM_STORAGE_KEY, liveClaims);
              return "lost";
            }
            const expiresAt = ts + claimLeaseMs;
            liveClaims[alert.alert_id] = { tabId, expiresAt, committed: true };
            const wroteClaim = writeJsonRecord(storage, USER_ALERT_CLAIM_STORAGE_KEY, liveClaims);
            const wrotePlayed = markPlayed(alert.alert_id);
            if (!wroteClaim && !wrotePlayed) {
              // Storage writes failed; fall back to BroadcastChannel settle-window arbitration.
              localPlayed.delete(alert.alert_id);
              return "fallback";
            }
            commitAndPlay(alert, false);
            return "won";
          },
        );
      } catch {
        outcome = "fallback";
      }
      if (outcome === "won") return true;
      if (outcome === "lost") return false;
    }
    return electViaSettleWindow(alert);
  }

  function showBrowserNotification(alert: NormalizedUserAlert): void {
    const Notif = browserNotification();
    if (!Notif || Notif.permission !== "granted") return;
    try {
      const instance = new Notif(alert.title, {
        body: alert.message,
        tag: CALL_USER_TAG_PREFIX + alert.alert_id,
      });
      instance.onclick = () => {
        focusWindow();
        try {
          instance.close();
        } catch {
          // ignore
        }
        navigate(alert.reply_id, alert.topic);
        dismiss(alert.alert_id);
      };
    } catch {
      // Browser requires service worker or blocked notifications.
    }
  }

  function deliverOSNotification(alert: NormalizedUserAlert): void {
    const bridge = nativeNotify();
    const tag = CALL_USER_TAG_PREFIX + alert.alert_id;
    if (bridge && typeof bridge.notify === "function") {
      let result: boolean | Promise<boolean>;
      try {
        result = bridge.notify(alert.title, alert.message, tag, {
          urgency: alert.urgency,
          sessionId: alert.reply_id,
          topic: alert.topic,
        });
      } catch {
        showBrowserNotification(alert);
        return;
      }
      void Promise.resolve(result).then(
        (ok) => {
          if (ok !== true) showBrowserNotification(alert);
        },
        () => {
          showBrowserNotification(alert);
        },
      );
      return;
    }
    showBrowserNotification(alert);
  }

  function handleCrossTabMessage(data: unknown): void {
    if (disposed || !data || typeof data !== "object") return;
    const msg = data as Partial<CrossTabMessage>;
    if (msg.tabId === tabId || typeof msg.alertId !== "string" || !msg.alertId) return;
    if (msg.type === "claim") {
      const expiresAt = typeof msg.expiresAt === "number" ? msg.expiresAt : now() + claimLeaseMs;
      recordRemoteClaim(msg.alertId, String(msg.tabId ?? ""), expiresAt, Boolean(msg.committed));
    } else if (msg.type === "dismiss") {
      handleRemoteDismiss(msg.alertId);
    }
  }

  function initCrossTab(): void {
    if (isSecondaryWindow()) return;
    const ch = createChannel(USER_ALERT_CHANNEL);
    if (ch) {
      channel = ch;
      const onMsg = (ev: { data: unknown }) => handleCrossTabMessage(ev.data);
      ch.addEventListener("message", onMsg);
      channelCleanup = () => {
        ch.removeEventListener?.("message", onMsg);
      };
    }
    storageCleanup = addStorageListener((ev) => {
      if (disposed || !ev.newValue) return;
      if (ev.key === USER_ALERT_DISMISS_STORAGE_KEY) {
        try {
          const parsed = JSON.parse(ev.newValue) as { alertId?: unknown; tabId?: unknown };
          if (typeof parsed.alertId === "string" && parsed.alertId && parsed.tabId !== tabId) {
            handleRemoteDismiss(parsed.alertId);
          }
        } catch {
          // ignore malformed storage value
        }
      } else if (ev.key === USER_ALERT_CLAIM_STORAGE_KEY) {
        try {
          const parsed = JSON.parse(ev.newValue) as Record<string, StoredClaim>;
          for (const [id, claim] of Object.entries(parsed)) {
            if (claim && typeof claim.tabId === "string" && claim.tabId !== tabId && typeof claim.expiresAt === "number") {
              recordRemoteClaim(id, claim.tabId, claim.expiresAt, Boolean(claim.committed));
            }
          }
        } catch {
          // ignore
        }
      }
    });
  }

  initCrossTab();

  function receiveAlert(raw: unknown): Promise<boolean> {
    if (disposed || isSecondaryWindow()) return Promise.resolve(false);
    const alert = normalizeUserAlert(raw);
    if (!alert) return Promise.resolve(false);

    const alreadyActive = activeAlerts.has(alert.alert_id);
    activeAlerts.set(alert.alert_id, alert);
    emitChange();

    const alreadyPlayed = isAlreadyPlayed(alert.alert_id);
    if (alreadyPlayed || alreadyActive) {
      // Visual-only replay: never replay WebAudio or OS notifications.
      return Promise.resolve(false);
    }

    return electAndDeliver(alert);
  }

  function handleRemoteDismiss(alertId: string): void {
    if (disposed || isSecondaryWindow()) return;
    const id = typeof alertId === "string" ? alertId.trim() : "";
    if (!id) return;
    cancelPendingElection(id);
    wonAlerts.delete(id);
    synth.stop(id);
    const removed = activeAlerts.delete(id);
    if (removed) {
      emitChange();
      clearAttentionIfEmpty();
    }
  }

  function dismiss(alertId: string): void {
    if (disposed || isSecondaryWindow()) return;
    const id = typeof alertId === "string" ? alertId.trim() : "";
    if (!id) return;

    cancelPendingElection(id);
    wonAlerts.delete(id);
    synth.stop(id);
    const removed = activeAlerts.delete(id);
    if (removed) {
      emitChange();
    }
    clearAttentionIfEmpty();
    postCrossTab({ type: "dismiss", alertId: id, tabId });

    if (fetchImpl) {
      try {
        void Promise.resolve(
          fetchImpl("/api/alerts/" + encodeURIComponent(id) + "/dismiss", {
            method: "POST",
            credentials: "same-origin",
          }),
        ).catch(() => {});
      } catch {
        // Ignore network errors cleanly.
      }
    }
  }

  function handleNotificationClick(payload: NativeNotifyClickPayload): boolean {
    if (disposed || isSecondaryWindow() || !payload) return false;
    const alertId = extractCallUserAlertId(payload.tag);
    if (!alertId) return false;
    const active = activeAlerts.get(alertId);
    const sessionId = (typeof payload.sessionId === "string" && payload.sessionId.trim()) || active?.reply_id || "";
    const topic = (typeof payload.topic === "string" && payload.topic.trim()) || active?.topic || "";
    focusWindow();
    if (sessionId) {
      navigate(sessionId, topic);
    }
    dismiss(alertId);
    return true;
  }

  function getActiveAlerts(): NormalizedUserAlert[] {
    return Array.from(activeAlerts.values());
  }

  function dispose(): void {
    disposed = true;
    for (const id of Array.from(pendingElections.keys())) {
      cancelPendingElection(id);
    }
    wonAlerts.clear();
    remoteClaims.clear();
    synth.dispose();
    if (channelCleanup) {
      channelCleanup();
      channelCleanup = null;
    }
    if (channel) {
      try {
        channel.close();
      } catch {
        // ignore
      }
      channel = null;
    }
    if (storageCleanup) {
      storageCleanup();
      storageCleanup = null;
    }
    activeAlerts.clear();
  }

  return {
    receiveAlert,
    handleRemoteDismiss,
    dismiss,
    handleNotificationClick,
    getActiveAlerts,
    dispose,
  };
}

export interface TranslateFn {
  (key: string, ...args: string[]): string;
}

const ENGLISH_FALLBACKS: Record<string, string> = {
  "js.alert.alarm_label": "Alarm",
  "js.alert.normal_label": "Alert",
  "js.alert.go": "Go to session",
  "js.alert.dismiss": "Dismiss",
  "js.alert.topic": "Topic: {0}",
};

function defaultTranslate(key: string, ...args: string[]): string {
  const win = globalThis as unknown as { wsT?: TranslateFn };
  if (typeof win.wsT === "function") {
    const resolved = win.wsT(key, ...args);
    if (typeof resolved === "string" && resolved && resolved !== key) {
      return resolved;
    }
  }
  let text = ENGLISH_FALLBACKS[key] ?? key;
  for (let i = 0; i < args.length; i++) {
    text = text.replace("{" + i + "}", args[i] ?? "");
  }
  return text;
}

export interface MountUserAlertsOptions {
  doc?: Document;
  container?: HTMLElement | null;
  translate?: TranslateFn;
  navigate: (sessionId: string, topic: string) => void;
  controllerOptions?: Omit<UserAlertControllerOptions, "navigate" | "onChange">;
}

export interface MountedUserAlerts {
  receiveAlert(raw: unknown): Promise<boolean>;
  handleRemoteDismiss(alertId: string): void;
  dismiss(alertId: string): void;
  handleNotificationClick(payload: NativeNotifyClickPayload): boolean;
  getActiveAlerts(): NormalizedUserAlert[];
  dispose(): void;
}

function buildAlertItem(
  doc: Document,
  alert: NormalizedUserAlert,
  t: TranslateFn,
  onGo: (alert: NormalizedUserAlert) => void,
  onDismiss: (alertId: string) => void,
): HTMLElement {
  const item = doc.createElement("section");
  item.className = alert.urgency === "alarm" ? "d-ualert d-ualert-alarm" : "d-ualert";
  item.setAttribute("data-alert-id", alert.alert_id);
  item.setAttribute("data-urgency", alert.urgency);
  item.setAttribute("role", "alert");
  item.setAttribute("aria-live", alert.urgency === "alarm" ? "assertive" : "polite");
  item.setAttribute("aria-atomic", "true");

  const copy = doc.createElement("div");
  copy.className = "d-ualert-copy";

  const head = doc.createElement("div");
  head.className = "d-ualert-head";

  const badge = doc.createElement("span");
  badge.className = "d-ualert-badge";
  badge.textContent = alert.urgency === "alarm" ? t("js.alert.alarm_label") : t("js.alert.normal_label");
  head.appendChild(badge);

  const title = doc.createElement("strong");
  title.className = "d-ualert-title";
  title.textContent = alert.title;
  head.appendChild(title);

  if (alert.topic) {
    const topic = doc.createElement("span");
    topic.className = "d-ualert-topic";
    topic.textContent = t("js.alert.topic", alert.topic);
    head.appendChild(topic);
  }
  copy.appendChild(head);

  if (alert.message) {
    const body = doc.createElement("p");
    body.className = "d-ualert-body";
    body.textContent = alert.message;
    copy.appendChild(body);
  }

  const actions = doc.createElement("div");
  actions.className = "d-ualert-actions";

  if (alert.reply_id) {
    const goBtn = doc.createElement("button");
    goBtn.type = "button";
    goBtn.className = "d-ualert-btn d-ualert-go";
    goBtn.setAttribute("data-alert-action", "go");
    goBtn.textContent = t("js.alert.go");
    goBtn.addEventListener("click", () => onGo(alert));
    actions.appendChild(goBtn);
  }

  const dismissBtn = doc.createElement("button");
  dismissBtn.type = "button";
  dismissBtn.className = "d-ualert-btn d-ualert-dismiss";
  dismissBtn.setAttribute("data-alert-action", "dismiss");
  const dismissLabel = t("js.alert.dismiss");
  dismissBtn.textContent = dismissLabel;
  dismissBtn.setAttribute("aria-label", dismissLabel);
  dismissBtn.addEventListener("click", () => onDismiss(alert.alert_id));
  actions.appendChild(dismissBtn);

  item.appendChild(copy);
  item.appendChild(actions);
  return item;
}

export function mountUserAlerts(options: MountUserAlertsOptions): MountedUserAlerts {
  const doc = options.doc ?? document;
  const host = options.container ?? doc.body;
  const t = options.translate ?? defaultTranslate;

  const stack = doc.createElement("div");
  stack.className = "d-ualert-stack";
  stack.setAttribute("data-user-alert-stack", "");
  stack.hidden = true;
  if (host) {
    host.appendChild(stack);
  }

  const rendered = new Map<string, { el: HTMLElement; sig: string }>();

  function alertSignature(a: NormalizedUserAlert): string {
    return a.urgency + "\0" + a.title + "\0" + a.message + "\0" + a.topic + "\0" + a.reply_id;
  }

  let controller!: UserAlertController;

  function containsElement(root: HTMLElement, target: HTMLElement | null): boolean {
    if (!target) return false;
    if (typeof root.contains === "function") return root.contains(target);
    let current: HTMLElement | null = target;
    while (current) {
      if (current === root) return true;
      current = current.parentNode as HTMLElement | null;
    }
    return false;
  }

  function dismissFromBanner(alertId: string): void {
    const entry = rendered.get(alertId);
    const active = doc.activeElement as HTMLElement | null;
    const hadFocus = Boolean(entry && containsElement(entry.el, active));
    const sibling = hadFocus
      ? ((entry?.el.nextElementSibling as HTMLElement | null) ??
        (entry?.el.previousElementSibling as HTMLElement | null))
      : null;
    controller.dismiss(alertId);
    if (!hadFocus) return;
    const focusTarget = sibling?.querySelector<HTMLElement>("button") ?? stack.querySelector<HTMLElement>("button");
    focusTarget?.focus();
  }

  function render(alerts: readonly NormalizedUserAlert[]): void {
    const keep = new Set<string>();
    for (const alert of alerts) {
      keep.add(alert.alert_id);
      const sig = alertSignature(alert);
      const existing = rendered.get(alert.alert_id);
      if (existing && existing.sig === sig) {
        continue;
      }
      const nextEl = buildAlertItem(
        doc,
        alert,
        t,
        (target) => {
          options.navigate(target.reply_id, target.topic);
          controller.dismiss(target.alert_id);
        },
        dismissFromBanner,
      );
      if (existing) {
        existing.el.replaceWith(nextEl);
      } else {
        stack.appendChild(nextEl);
      }
      rendered.set(alert.alert_id, { el: nextEl, sig });
    }

    for (const [id, entry] of rendered.entries()) {
      if (!keep.has(id)) {
        entry.el.remove();
        rendered.delete(id);
      }
    }

    stack.hidden = alerts.length === 0;
  }

  controller = createUserAlertController({
    ...options.controllerOptions,
    navigate: options.navigate,
    onChange: render,
  });

  const onKeyDown = (event: KeyboardEvent) => {
    if (event.key !== "Escape") return;
    const target = event.target as HTMLElement | null;
    const item = target && typeof target.closest === "function" ? target.closest<HTMLElement>(".d-ualert[data-alert-id]") : null;
    if (!item) return;
    const alertId = item.getAttribute("data-alert-id");
    if (!alertId) return;
    event.preventDefault();
    event.stopPropagation();

    const sibling =
      (item.nextElementSibling as HTMLElement | null) ?? (item.previousElementSibling as HTMLElement | null);
    controller.dismiss(alertId);
    if (sibling) {
      const focusTarget = sibling.querySelector<HTMLElement>("button");
      focusTarget?.focus();
    }
  };
  stack.addEventListener("keydown", onKeyDown);

  return {
    receiveAlert: (raw) => controller.receiveAlert(raw),
    handleRemoteDismiss: (alertId) => controller.handleRemoteDismiss(alertId),
    dismiss: (alertId) => controller.dismiss(alertId),
    handleNotificationClick: (payload) => controller.handleNotificationClick(payload),
    getActiveAlerts: () => controller.getActiveAlerts(),
    dispose: () => {
      stack.removeEventListener("keydown", onKeyDown);
      controller.dispose();
      rendered.clear();
      stack.remove();
    },
  };
}

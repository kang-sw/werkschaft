import { normalizeAlertCommand, attachCommandHold, type AlertCommand } from "./lib/user-alert-command.ts";
import { createAlertSynthesizer, defaultTimers } from "./lib/user-alert-sound.ts";
import type { AlertSynthesizer, AlertSynthesizerOptions, TimerHost } from "./lib/user-alert-sound.ts";
export { createAlertSynthesizer, ALARM_CADENCE_INTERVAL_MS, ALARM_AUTO_STOP_MS, ALARM_MAX_BURSTS } from "./lib/user-alert-sound.ts";
export type { AlertSynthesizer, AlertSynthesizerOptions, AudioParamLike, AudioGainNodeLike, AudioOscillatorNodeLike, AudioContextLike, TimerHost } from "./lib/user-alert-sound.ts";
import { alertLocale, relativeAlertTime, buildAlertItem, alertNotificationBody, normalizeAlertAddress } from "./lib/user-alert-address.ts";
import type { AlertAddress } from "./lib/user-alert-address.ts";
import { readAlertSoundEnabled, subscribeAlertSoundEnabled } from "./lib/user-alert-sound-pref.ts";
export { ALERT_SOUND_PREF_KEY, ALERT_SOUND_PREF_EVENT, readAlertSoundEnabled, writeAlertSoundEnabled, subscribeAlertSoundEnabled } from "./lib/user-alert-sound-pref.ts";

// User-directed alert delivery (`call_user` / alarm fires):
// - Zero-asset WebAudio chime ("normal") and repeating alarm cadence ("alarm")
// - Cross-tab claim deduplication (BroadcastChannel + localStorage fallback)
// - 30-minute played-alert_id replay memory so reloads/reconnects render visually
//   without replaying audio or duplicate OS notifications
// - Focus/urgency OS notification policy (never suppressed by viewed-session filter
//   for in-page banner/audio; OS cue only when unfocused or hidden)
// - Accessible borderless tonal alert banner stack (`d-ualert-*` classes)

export type UserAlertUrgency = "normal" | "alarm";

export interface UserAlertMetadata {
  activeCount: number;
  activeAlarmCount: number;
  urgentActive: boolean;
  lastUrgency: UserAlertUrgency;
  edge?: "fired" | "dismissed";
}

export interface UserAlertPayload extends AlertAddress {
  command?: AlertCommand;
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

export interface NormalizedUserAlert extends AlertAddress {
  command?: AlertCommand;
  alert_id: string;
  reply_id: string;
  title: string;
  message: string;
  urgency: UserAlertUrgency;
  topic: string;
  alarm_id: string;
  created_at: string;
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
export const PLAYED_TTL_MS = 1800000;
export const CLAIM_LEASE_MS = 5000;
export const CLAIM_SETTLE_MS = 60;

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
    ...normalizeAlertAddress(obj),
    ...(normalizeAlertCommand(obj.command) ? { command: normalizeAlertCommand(obj.command)! } : {}),
  };
}

interface CrossTabMessage {
  type: "claim" | "dismiss" | "command";
  command?: AlertCommand;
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
  /** Browser-local sound preference reader; defaults to localStorage (ON when unset). */
  soundEnabled?: () => boolean;
  /** Subscribes to preference changes (same tab and cross-tab); returns an unsubscribe. */
  subscribeSoundEnabled?: (cb: (enabled: boolean) => void) => () => void;
  nativeNotify?: () => NativeNotifyBridge | null;
  browserNotification?: () => BrowserNotificationCtor | null;
  focusWindow?: () => void;
  fetchImpl?: FetchLike | null;
  navigate?: (sessionId: string, topic: string) => void;
  onChange?: (alerts: readonly NormalizedUserAlert[]) => void;
  onMetadata?: (meta: UserAlertMetadata) => void;
  playedTtlMs?: number;
  claimLeaseMs?: number;
  claimSettleMs?: number;
}

export interface UserAlertController {
  receiveAlert(raw: unknown): Promise<boolean>;
  reopenSilent(raw: unknown): boolean;
  handleCommandUpdate(raw: unknown, broadcast?: boolean): void;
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
  const soundEnabled = options.soundEnabled ?? (() => readAlertSoundEnabled(storage));
  const subscribeSoundEnabled =
    options.subscribeSoundEnabled ?? ((cb: (enabled: boolean) => void) => subscribeAlertSoundEnabled(cb, undefined, storage));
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
  const onMetadata = options.onMetadata;
  const playedTtlMs = options.playedTtlMs ?? PLAYED_TTL_MS;
  const claimLeaseMs = options.claimLeaseMs ?? CLAIM_LEASE_MS;
  const claimSettleMs = Math.max(0, options.claimSettleMs ?? CLAIM_SETTLE_MS);

  const activeAlerts = new Map<string, NormalizedUserAlert>();
  const reopenedAlerts = new Map<string, NormalizedUserAlert>();
  const commandStates = new Map<string, AlertCommand>();

  function rememberCommand(id: string, incoming?: AlertCommand): AlertCommand | undefined {
    let prior = commandStates.get(id);
    for (const map of [activeAlerts, reopenedAlerts]) {
      const command = map.get(id)?.command;
      if (command && (!prior || command.revision > prior.revision)) prior = command;
    }
    if (!incoming || (prior && incoming.revision < prior.revision)) return prior;
    commandStates.delete(id);
    commandStates.set(id, incoming);
    // Match durable history's bounded inventory, including updates received
    // before a card opens and history responses racing a terminal SSE event.
    if (commandStates.size > 200) commandStates.delete(commandStates.keys().next().value!);
    return incoming;
  }
  const remoteClaims = new Map<string, { tabId: string; expiresAt: number; committed: boolean }>();
  const localPlayed = new Map<string, number>();
  const wonAlerts = new Set<string>();
  const pendingElections = new Map<string, { cancel: () => void }>();

  let channel: BroadcastChannelLike | null = null;
  let channelCleanup: (() => void) | null = null;
  let storageCleanup: (() => void) | null = null;
  let disposed = false;
  let lastUrgency: UserAlertUrgency = "normal";

  function emitChange(): void {
    onChange(Array.from(new Map([...activeAlerts, ...reopenedAlerts]).values()));
  }

  function emitMetadata(edge?: "fired" | "dismissed"): void {
    if (!onMetadata) return;
    let activeAlarmCount = 0;
    for (const item of activeAlerts.values()) {
      if (item.urgency === "alarm") activeAlarmCount++;
    }
    const meta: UserAlertMetadata = {
      activeCount: activeAlerts.size,
      activeAlarmCount,
      urgentActive: activeAlarmCount > 0,
      lastUrgency,
      ...(edge ? { edge } : {}),
    };
    try {
      onMetadata(meta);
    } catch {
      // Best-effort metadata observer.
    }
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
    // The browser-local mute only gates sound; banner, history, and OS cues stay.
    if (soundEnabled()) {
      if (alert.urgency === "alarm") {
        synth.playAlarm(alert.alert_id);
      } else {
        synth.playNormal();
      }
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
        body: alertNotificationBody(alert),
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
        result = bridge.notify(alert.title, alertNotificationBody(alert), tag, {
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
    } else if (msg.type === "command") {
      handleCommandUpdate({ alert_id: msg.alertId, command: msg.command }, false);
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

  const soundCleanup = subscribeSoundEnabled((enabled) => {
    if (!disposed && !enabled) synth.stopAll();
  });

  function receiveAlert(raw: unknown): Promise<boolean> {
    if (disposed || isSecondaryWindow()) return Promise.resolve(false);
    const alert = normalizeUserAlert(raw);
    if (!alert) return Promise.resolve(false);

    alert.command = rememberCommand(alert.alert_id, alert.command);
    const prevAlert = activeAlerts.get(alert.alert_id);
    const alreadyActive = prevAlert !== undefined;
    activeAlerts.set(alert.alert_id, alert);
    lastUrgency = alert.urgency;
    emitChange();
    if (!alreadyActive) emitMetadata("fired");
    else if (prevAlert.urgency !== alert.urgency) emitMetadata();

    const alreadyPlayed = isAlreadyPlayed(alert.alert_id);
    if (alreadyPlayed || alreadyActive) {
      // Visual-only replay: never replay WebAudio or OS notifications.
      return Promise.resolve(false);
    }

    return electAndDeliver(alert);
  }

  function reopenSilent(raw: unknown): boolean {
    if (disposed || isSecondaryWindow()) return false;
    const alert = normalizeUserAlert(raw);
    if (!alert) return false;
    alert.command = rememberCommand(alert.alert_id, alert.command);
    cancelPendingElection(alert.alert_id);
    wonAlerts.delete(alert.alert_id);
    synth.stop(alert.alert_id);
    reopenedAlerts.set(alert.alert_id, alert);
    emitChange();
    return true;
  }

  function handleCommandUpdate(raw: unknown, broadcast = true): void {
    if (disposed || !raw || typeof raw !== "object") return;
    const o = raw as Record<string, unknown>;
    if (typeof o.alert_id !== "string") return;
    const command = normalizeAlertCommand(o.command);
    if (!command) return;
    if (rememberCommand(o.alert_id, command) !== command) return;
    for (const map of [activeAlerts, reopenedAlerts]) {
      const alert = map.get(o.alert_id);
      if (alert) map.set(o.alert_id, { ...alert, command });
    }
    emitChange();
    if (broadcast) postCrossTab({ type: "command", alertId: o.alert_id, tabId, command });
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
      emitMetadata("dismissed");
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
    const historyRemoved = reopenedAlerts.delete(id);
    const removed = activeAlerts.delete(id);
    if (removed || historyRemoved) {
      emitChange();
      emitMetadata("dismissed");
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
    return Array.from(new Map([...activeAlerts, ...reopenedAlerts]).values());
  }

  function dispose(): void {
    disposed = true;
    for (const id of Array.from(pendingElections.keys())) {
      cancelPendingElection(id);
    }
    wonAlerts.clear();
    remoteClaims.clear();
    synth.dispose();
    soundCleanup();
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
    reopenedAlerts.clear();
    commandStates.clear();
  }

  return {
    receiveAlert,
    reopenSilent,
    handleCommandUpdate,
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
  onMetadata?: (meta: UserAlertMetadata) => void;
  localViewer?: boolean;
  controllerOptions?: Omit<UserAlertControllerOptions, "navigate" | "onChange">;
}

export interface MountedUserAlerts {
  receiveAlert(raw: unknown): Promise<boolean>;
  reopenSilent(raw: unknown): boolean;
  handleCommandUpdate(raw: unknown, broadcast?: boolean): void;
  handleRemoteDismiss(alertId: string): void;
  dismiss(alertId: string): void;
  handleNotificationClick(payload: NativeNotifyClickPayload): boolean;
  getActiveAlerts(): NormalizedUserAlert[];
  dispose(): void;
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

  const rendered = new Map<string, { el: HTMLElement; sig: string; destroyHold?: () => void }>();

  const timers = options.controllerOptions?.timers ?? defaultTimers();
  const now = options.controllerOptions?.now ?? Date.now;
  let timeTicker: unknown = null;

  function refreshTimes(): void {
    const locale = alertLocale(doc);
    const timestamp = now();
    for (const { el } of rendered.values()) {
      const time = el.querySelector<HTMLTimeElement>(".d-ualert-time");
      if (!time) continue;
      const text = relativeAlertTime(time.dateTime, locale, timestamp);
      if (time.textContent !== text) time.textContent = text;
    }
  }

  function onVisibilityChange(): void {
    if (!doc.hidden) refreshTimes();
  }

  function stopTimeTicker(): void {
    if (timeTicker === null) return;
    timers.clearInterval(timeTicker);
    timeTicker = null;
    doc.removeEventListener("visibilitychange", onVisibilityChange);
  }

  function alertSignature(a: NormalizedUserAlert): string {
    return JSON.stringify(a);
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
        options.localViewer === true,
      );
      const destroyHold = attachCommandHold(doc, nextEl, () => { void runCommand(alert); });
      if (existing) {
        existing.destroyHold?.();
        existing.el.replaceWith(nextEl);
      } else {
        stack.appendChild(nextEl);
      }
      rendered.set(alert.alert_id, { el: nextEl, sig, ...(destroyHold ? { destroyHold } : {}) });
    }

    for (const [id, entry] of rendered.entries()) {
      if (!keep.has(id)) {
        entry.destroyHold?.();
        entry.el.remove();
        rendered.delete(id);
      }
    }

    stack.hidden = alerts.length === 0;
    refreshTimes();
    const hasTimes = Array.from(rendered.values()).some(({ el }) => el.querySelector(".d-ualert-time"));
    if (hasTimes && timeTicker === null) {
      timeTicker = timers.setInterval(refreshTimes, 15000);
      doc.addEventListener("visibilitychange", onVisibilityChange);
    } else if (!hasTimes) {
      stopTimeTicker();
    }
  }

  const runningRequests = new Set<string>();
  async function runCommand(alert: NormalizedUserAlert): Promise<void> {
    if (!options.localViewer || runningRequests.has(alert.alert_id)) return;
    runningRequests.add(alert.alert_id);
    const button = rendered.get(alert.alert_id)?.el.querySelector<HTMLButtonElement>(".d-ualert-play");
    if (button) button.disabled = true;
    try {
      const fetchFn = options.controllerOptions?.fetchImpl ?? fetch;
      const res = await fetchFn("/api/alerts/" + encodeURIComponent(alert.alert_id) + "/run", { method: "POST", credentials: "same-origin" });
      const data = await (res as Response).json() as { command?: unknown; error?: string };
      // Composer's 202 is followed by the authoritative SSE update. Conflicts
      // carry current state, which also updates a reopened history instance.
      if (data.command) controller.handleCommandUpdate({ alert_id: alert.alert_id, command: data.command });
      else if (!(res as Response).ok && alert.command) controller.handleCommandUpdate({ alert_id: alert.alert_id,
        command: { ...alert.command, status: (res as Response).status === 410 ? "expired" : "pending", error: data.error || "HTTP " + (res as Response).status } });
    } catch (error) {
      if (alert.command) controller.handleCommandUpdate({ alert_id: alert.alert_id, command: { ...alert.command, error: String(error) } });
    } finally {
      runningRequests.delete(alert.alert_id);
      if (button?.isConnected) button.disabled = false;
    }
  }

  controller = createUserAlertController({
    ...options.controllerOptions,
    navigate: options.navigate,
    onChange: render,
    onMetadata: options.onMetadata ?? options.controllerOptions?.onMetadata,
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
    reopenSilent: (raw) => controller.reopenSilent(raw),
    handleCommandUpdate: (raw, broadcast) => controller.handleCommandUpdate(raw, broadcast),
    handleRemoteDismiss: (alertId) => controller.handleRemoteDismiss(alertId),
    dismiss: (alertId) => controller.dismiss(alertId),
    handleNotificationClick: (payload) => controller.handleNotificationClick(payload),
    getActiveAlerts: () => controller.getActiveAlerts(),
    dispose: () => {
      stopTimeTicker();
      stack.removeEventListener("keydown", onKeyDown);
      controller.dispose();
      for (const item of rendered.values()) item.destroyHold?.();
      rendered.clear();
      stack.remove();
    },
  };
}

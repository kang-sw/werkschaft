import { normalizeAlertCommand, type AlertCommand } from "./user-alert-command.ts";
import { createAlertSynthesizer, defaultTimers } from "./user-alert-sound.ts";
import { alertNotificationBody } from "./user-alert-address.ts";
import { readAlertSoundEnabled, subscribeAlertSoundEnabled } from "./user-alert-sound-pref.ts";
import {
  CALL_USER_TAG_PREFIX,
  CLAIM_LEASE_MS,
  CLAIM_SETTLE_MS,
  PLAYED_TTL_MS,
  USER_ALERT_CHANNEL,
  USER_ALERT_CLAIM_STORAGE_KEY,
  USER_ALERT_DISMISS_STORAGE_KEY,
  USER_ALERT_PLAYED_STORAGE_KEY,
  extractCallUserAlertId,
  normalizeUserAlert,
  type BroadcastChannelLike,
  type BrowserNotificationCtor,
  type FetchLike,
  type LockManagerLike,
  type NativeNotifyBridge,
  type NativeNotifyClickPayload,
  type NormalizedUserAlert,
  type StorageLike,
  type UserAlertController,
  type UserAlertControllerOptions,
  type UserAlertMetadata,
  type UserAlertUrgency,
} from "../user-alert.ts";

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

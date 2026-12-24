import { normalizeAlertCommand, attachCommandHold, type AlertCommand } from "./lib/user-alert-command.ts";
import { defaultTimers } from "./lib/user-alert-sound.ts";
import type { AlertSynthesizer, TimerHost } from "./lib/user-alert-sound.ts";
export { createAlertSynthesizer, ALARM_CADENCE_INTERVAL_MS, ALARM_AUTO_STOP_MS, ALARM_MAX_BURSTS } from "./lib/user-alert-sound.ts";
export type { AlertSynthesizer, AlertSynthesizerOptions, AudioParamLike, AudioGainNodeLike, AudioOscillatorNodeLike, AudioContextLike, TimerHost } from "./lib/user-alert-sound.ts";
import { alertLocale, relativeAlertTime, buildAlertItem, normalizeAlertAddress } from "./lib/user-alert-address.ts";
import type { AlertAddress } from "./lib/user-alert-address.ts";
export { ALERT_SOUND_PREF_KEY, ALERT_SOUND_PREF_EVENT, readAlertSoundEnabled, writeAlertSoundEnabled, subscribeAlertSoundEnabled } from "./lib/user-alert-sound-pref.ts";
import { createUserAlertController } from "./lib/user-alert-controller.ts";
export { createUserAlertController } from "./lib/user-alert-controller.ts";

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

// Browser-local alert sound preference (default ON). Stored in localStorage so
// it follows the browser profile, never the daemon. Same-tab controls sync via a
// window CustomEvent; other tabs via the native `storage` event. The Settings
// page (classic script) mirrors KEY and EVENT; user-alert tests pin the names.

export const ALERT_SOUND_PREF_KEY = "ws.userAlert.soundEnabled";
export const ALERT_SOUND_PREF_EVENT = "ws-user-alert-sound-pref";

interface PrefStorage {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
}

function defaultPrefStorage(): PrefStorage | null {
  try {
    return typeof window !== "undefined" && window.localStorage ? window.localStorage : null;
  } catch {
    return null;
  }
}

/** Sound is ON unless the stored value is exactly "0"; unreadable storage means ON. */
export function readAlertSoundEnabled(storage: PrefStorage | null = defaultPrefStorage()): boolean {
  if (!storage) return true;
  try {
    return storage.getItem(ALERT_SOUND_PREF_KEY) !== "0";
  } catch {
    return true;
  }
}

/** Persists the preference and notifies same-tab listeners. Returns the value now in effect. */
export function writeAlertSoundEnabled(
  enabled: boolean,
  storage: PrefStorage | null = defaultPrefStorage(),
  target: EventTarget | null = typeof window !== "undefined" ? window : null,
): boolean {
  if (storage) {
    try {
      storage.setItem(ALERT_SOUND_PREF_KEY, enabled ? "1" : "0");
    } catch {
      // Quota or disabled storage: the event below still updates this tab.
    }
  }
  if (target) {
    try {
      target.dispatchEvent(new CustomEvent(ALERT_SOUND_PREF_EVENT, { detail: { enabled } }));
    } catch {
      // CustomEvent unavailable.
    }
  }
  return enabled;
}

/** Subscribes to same-tab and cross-tab changes; the callback gets the new enabled value. */
export function subscribeAlertSoundEnabled(
  cb: (enabled: boolean) => void,
  target: EventTarget | null = typeof window !== "undefined" ? window : null,
  storage: PrefStorage | null = defaultPrefStorage(),
): () => void {
  if (!target) return () => {};
  const onCustom = (ev: Event) => {
    const detail = (ev as CustomEvent<{ enabled?: unknown }>).detail;
    cb(detail && typeof detail.enabled === "boolean" ? detail.enabled : readAlertSoundEnabled(storage));
  };
  const onStorage = (ev: Event) => {
    const key = (ev as { key?: string | null }).key;
    if (key === ALERT_SOUND_PREF_KEY || key === null) cb(readAlertSoundEnabled(storage));
  };
  target.addEventListener(ALERT_SOUND_PREF_EVENT, onCustom);
  target.addEventListener("storage", onStorage);
  return () => {
    target.removeEventListener(ALERT_SOUND_PREF_EVENT, onCustom);
    target.removeEventListener("storage", onStorage);
  };
}

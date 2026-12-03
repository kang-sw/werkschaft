import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, it } from "node:test";
import {
  ALARM_AUTO_STOP_MS,
  ALARM_CADENCE_INTERVAL_MS,
  CALL_USER_TAG_PREFIX,
  PLAYED_TTL_MS,
  USER_ALERT_DISMISS_STORAGE_KEY,
  USER_ALERT_PLAYED_STORAGE_KEY,
  createAlertSynthesizer,
  createUserAlertController,
  extractCallUserAlertId,
  formatTopicHash,
  mountUserAlerts,
  parseTopicHash,
  type AudioContextLike,
  type AudioGainNodeLike,
  type AudioOscillatorNodeLike,
  type BroadcastChannelLike,
  type BrowserNotificationCtor,
  type NativeNotifyBridge,
  type NativeNotifyOptions,
  type StorageLike,
  type TimerHost,
  type UserAlertPayload,
} from "./user-alert.ts";

class FakeClock implements TimerHost {
  nowMs = 1_700_000_000_000;
  private nextId = 1;
  private tasks = new Map<
    number,
    { at: number; intervalMs: number | null; fn: () => void }
  >();

  now = (): number => this.nowMs;

  setTimeout = (fn: () => void, ms: number): number => {
    const id = this.nextId++;
    this.tasks.set(id, { at: this.nowMs + ms, intervalMs: null, fn });
    return id;
  };

  clearTimeout = (handle: unknown): void => {
    this.tasks.delete(Number(handle));
  };

  setInterval = (fn: () => void, ms: number): number => {
    const id = this.nextId++;
    this.tasks.set(id, { at: this.nowMs + ms, intervalMs: ms, fn });
    return id;
  };

  clearInterval = (handle: unknown): void => {
    this.tasks.delete(Number(handle));
  };

  advance(ms: number): void {
    const target = this.nowMs + ms;
    while (true) {
      let nextKey: number | null = null;
      let nextAt = Infinity;
      for (const [id, task] of this.tasks.entries()) {
        if (task.at <= target && task.at < nextAt) {
          nextAt = task.at;
          nextKey = id;
        }
      }
      if (nextKey === null) break;
      const task = this.tasks.get(nextKey);
      if (!task) continue;
      this.nowMs = task.at;
      if (task.intervalMs !== null) {
        task.at = this.nowMs + task.intervalMs;
      } else {
        this.tasks.delete(nextKey);
      }
      task.fn();
    }
    this.nowMs = target;
  }

  pendingCount(): number {
    return this.tasks.size;
  }
}

interface RecordedOsc {
  type: string;
  freq: number;
  start: number;
  stop: number;
  gainEvents: Array<{ kind: "set" | "ramp"; value: number; time: number }>;
}

class FakeAudioContext implements AudioContextLike {
  state: string;
  currentTime = 10;
  destination = { kind: "dest" };
  oscillators: RecordedOsc[] = [];
  resumeCalls = 0;
  resumeSucceeds = true;

  constructor(initialState: "running" | "suspended" = "running") {
    this.state = initialState;
  }

  createOscillator(): AudioOscillatorNodeLike {
    const rec: RecordedOsc = { type: "", freq: 0, start: 0, stop: 0, gainEvents: [] };
    this.oscillators.push(rec);
    return {
      get type() {
        return rec.type;
      },
      set type(v: string) {
        rec.type = v;
      },
      frequency: {
        setValueAtTime: (value: number) => {
          rec.freq = value;
        },
        linearRampToValueAtTime: () => {},
      },
      connect: (dest: unknown) => {
        const gainRec = dest as { _attach?: (r: RecordedOsc) => void };
        gainRec._attach?.(rec);
        return dest;
      },
      start: (when = 0) => {
        rec.start = when;
      },
      stop: (when = 0) => {
        rec.stop = when;
      },
    };
  }

  createGain(): AudioGainNodeLike {
    const events: RecordedOsc["gainEvents"] = [];
    const node = {
      gain: {
        setValueAtTime: (value: number, startTime: number) => {
          events.push({ kind: "set", value, time: startTime });
        },
        linearRampToValueAtTime: (value: number, endTime: number) => {
          events.push({ kind: "ramp", value, time: endTime });
        },
      },
      connect: () => {},
      _attach: (rec: RecordedOsc) => {
        rec.gainEvents = events;
      },
    };
    return node;
  }

  resume(): Promise<void> {
    this.resumeCalls++;
    if (this.resumeSucceeds) {
      this.state = "running";
      return Promise.resolve();
    }
    return Promise.reject(new Error("NotAllowedError"));
  }
}

class FakeStorage implements StorageLike {
  private map = new Map<string, string>();
  private listeners = new Set<(ev: { key: string | null; newValue: string | null }) => void>();

  getItem(key: string): string | null {
    return this.map.get(key) ?? null;
  }

  setItem(key: string, value: string): void {
    this.map.set(key, value);
    for (const listener of Array.from(this.listeners)) {
      listener({ key, newValue: value });
    }
  }

  removeItem(key: string): void {
    this.map.delete(key);
  }

  addListener(listener: (ev: { key: string | null; newValue: string | null }) => void): () => void {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  }
}

class FakeChannelHub {
  private peers = new Set<{
    deliver: (data: unknown) => void;
    close: () => void;
  }>();

  create = (): BroadcastChannelLike => {
    const listeners = new Set<(ev: { data: unknown }) => void>();
    const peer = {
      deliver: (data: unknown) => {
        for (const fn of Array.from(listeners)) {
          fn({ data });
        }
      },
      close: () => {
        this.peers.delete(peer);
      },
    };
    this.peers.add(peer);
    return {
      postMessage: (message: unknown) => {
        for (const other of Array.from(this.peers)) {
          if (other !== peer) other.deliver(message);
        }
      },
      addEventListener: (_type, listener) => {
        listeners.add(listener);
      },
      removeEventListener: (_type, listener) => {
        listeners.delete(listener);
      },
      close: () => peer.close(),
    };
  };
}

// Minimal DOM harness for deterministic banner accessibility & interaction tests.
class FakeElement {
  tagName: string;
  className = "";
  textContent = "";
  hidden = false;
  type = "";
  parentNode: FakeElement | null = null;
  children: FakeElement[] = [];
  attrs = new Map<string, string>();
  listeners = new Map<string, Set<(ev: unknown) => void>>();
  focused = false;
  ownerDoc: FakeDocument;

  constructor(tagName: string, ownerDoc: FakeDocument) {
    this.tagName = tagName.toUpperCase();
    this.ownerDoc = ownerDoc;
  }

  setAttribute(name: string, value: string): void {
    this.attrs.set(name, String(value));
  }

  getAttribute(name: string): string | null {
    return this.attrs.get(name) ?? null;
  }

  appendChild(child: FakeElement): FakeElement {
    if (child.parentNode) child.remove();
    child.parentNode = this;
    this.children.push(child);
    return child;
  }

  remove(): void {
    if (!this.parentNode) return;
    const idx = this.parentNode.children.indexOf(this);
    if (idx >= 0) this.parentNode.children.splice(idx, 1);
    this.parentNode = null;
  }

  replaceWith(next: FakeElement): void {
    if (!this.parentNode) return;
    const idx = this.parentNode.children.indexOf(this);
    if (idx >= 0) {
      next.parentNode = this.parentNode;
      this.parentNode.children[idx] = next;
      this.parentNode = null;
    }
  }

  get nextElementSibling(): FakeElement | null {
    if (!this.parentNode) return null;
    const idx = this.parentNode.children.indexOf(this);
    return idx >= 0 && idx + 1 < this.parentNode.children.length
      ? (this.parentNode.children[idx + 1] ?? null)
      : null;
  }

  get previousElementSibling(): FakeElement | null {
    if (!this.parentNode) return null;
    const idx = this.parentNode.children.indexOf(this);
    return idx > 0 ? (this.parentNode.children[idx - 1] ?? null) : null;
  }

  addEventListener(type: string, fn: (ev: unknown) => void): void {
    let set = this.listeners.get(type);
    if (!set) {
      set = new Set();
      this.listeners.set(type, set);
    }
    set.add(fn);
  }

  removeEventListener(type: string, fn: (ev: unknown) => void): void {
    this.listeners.get(type)?.delete(fn);
  }

  dispatchEvent(ev: { type: string; target?: FakeElement; key?: string; preventDefault?: () => void; stopPropagation?: () => void }): void {
    const event = {
      ...ev,
      target: ev.target ?? this,
      preventDefault: ev.preventDefault ?? (() => {}),
      stopPropagation: ev.stopPropagation ?? (() => {}),
    };
    let cur: FakeElement | null = this;
    while (cur) {
      for (const fn of Array.from(cur.listeners.get(event.type) ?? [])) {
        fn(event);
      }
      cur = cur.parentNode;
    }
  }

  click(): void {
    this.dispatchEvent({ type: "click" });
  }

  focus(): void {
    this.focused = true;
    this.ownerDoc.activeElement = this;
  }

  matchesSelector(selector: string): boolean {
    if (selector === "button") return this.tagName === "BUTTON";
    if (selector === ".d-ualert[data-alert-id]") {
      return this.className.split(/\s+/).includes("d-ualert") && this.attrs.has("data-alert-id");
    }
    if (selector.startsWith("[data-alert-action=")) {
      const m = selector.match(/^\[data-alert-action="([^"]+)"\]$/);
      return !!m && this.attrs.get("data-alert-action") === m[1];
    }
    if (selector.startsWith(".")) {
      return this.className.split(/\s+/).includes(selector.slice(1));
    }
    return false;
  }

  closest(selector: string): FakeElement | null {
    let cur: FakeElement | null = this;
    while (cur) {
      if (cur.matchesSelector(selector)) return cur;
      cur = cur.parentNode;
    }
    return null;
  }

  querySelector(selector: string): FakeElement | null {
    for (const child of this.children) {
      if (child.matchesSelector(selector)) return child;
      const deep = child.querySelector(selector);
      if (deep) return deep;
    }
    return null;
  }

  querySelectorAll(selector: string): FakeElement[] {
    const out: FakeElement[] = [];
    for (const child of this.children) {
      if (child.matchesSelector(selector)) out.push(child);
      out.push(...child.querySelectorAll(selector));
    }
    return out;
  }
}

class FakeDocument {
  body: FakeElement;
  activeElement: FakeElement | null = null;

  constructor() {
    this.body = new FakeElement("body", this);
  }

  createElement(tag: string): FakeElement {
    return new FakeElement(tag, this);
  }
}

function sampleAlert(overrides: Partial<UserAlertPayload> = {}): UserAlertPayload {
  return {
    alert_id: "alert-1",
    reply_id: "sess-alpha",
    title: "Build finished",
    message: "Ready for your review",
    urgency: "normal",
    topic: "",
    ...overrides,
  };
}

describe("user-alert helpers", () => {
  it("extracts call_user alert IDs from notification tags", () => {
    assert.equal(extractCallUserAlertId(CALL_USER_TAG_PREFIX + "a-123"), "a-123");
    assert.equal(extractCallUserAlertId("ws-approval:other"), null);
    assert.equal(extractCallUserAlertId(CALL_USER_TAG_PREFIX), null);
    assert.equal(extractCallUserAlertId(undefined), null);
  });

  it("round-trips topic navigation hashes safely", () => {
    const hash = formatTopicHash("Design Review / Q&A #1");
    assert.equal(hash.startsWith("#ws-topic="), true);
    assert.equal(parseTopicHash(hash), "Design Review / Q&A #1");
    assert.equal(parseTopicHash("#entry=e1"), null);
    assert.equal(parseTopicHash("#ws-topic=%E0%A4%A"), null);
  });
});

describe("createAlertSynthesizer", () => {
  it("plays a soft 2-tone ~400ms chime for normal urgency", () => {
    const clock = new FakeClock();
    const audio = new FakeAudioContext("running");
    const synth = createAlertSynthesizer({
      createAudioContext: () => audio,
      timers: clock,
    });

    assert.equal(synth.playNormal(), true);
    assert.equal(audio.oscillators.length, 2);
    assert.equal(audio.oscillators[0]?.type, "sine");
    assert.equal(audio.oscillators[1]?.type, "sine");
    const firstStart = audio.oscillators[0]?.start ?? 0;
    const lastStop = audio.oscillators[1]?.stop ?? 0;
    const totalDuration = lastStop - firstStart;
    assert.ok(totalDuration >= 0.35 && totalDuration <= 0.45, `expected ~0.4s chime, got ${totalDuration}`);
    assert.equal(audio.oscillators[0]?.gainEvents.length, 3);
    assert.equal(clock.pendingCount(), 0);
    synth.dispose();
  });

  it("plays a distinct repeating 3-tone alarm every 4.5s and auto-stops after 120s", () => {
    const clock = new FakeClock();
    const audio = new FakeAudioContext("running");
    const synth = createAlertSynthesizer({
      createAudioContext: () => audio,
      timers: clock,
    });

    assert.equal(synth.playAlarm("alarm-1"), true);
    assert.equal(synth.isAlarmPlaying("alarm-1"), true);
    // Initial 3-tone burst
    assert.equal(audio.oscillators.length, 3);
    assert.equal(audio.oscillators[0]?.type, "triangle");

    // Advance one cadence interval (4500ms) -> second 3-tone burst
    clock.advance(ALARM_CADENCE_INTERVAL_MS);
    assert.equal(audio.oscillators.length, 6);

    // Advance past 120s auto-stop
    clock.advance(ALARM_AUTO_STOP_MS);
    assert.equal(synth.isAlarmPlaying("alarm-1"), false);
    const countAtStop = audio.oscillators.length;

    // Further time produces zero additional bursts
    clock.advance(ALARM_CADENCE_INTERVAL_MS * 5);
    assert.equal(audio.oscillators.length, countAtStop);
    assert.equal(clock.pendingCount(), 0);
    synth.dispose();
  });

  it("stops alarm cadence immediately on stop(alertId)", () => {
    const clock = new FakeClock();
    const audio = new FakeAudioContext("running");
    const synth = createAlertSynthesizer({
      createAudioContext: () => audio,
      timers: clock,
    });

    synth.playAlarm("alarm-stop");
    assert.equal(audio.oscillators.length, 3);
    synth.stop("alarm-stop");
    assert.equal(synth.isAlarmPlaying("alarm-stop"), false);
    clock.advance(ALARM_CADENCE_INTERVAL_MS * 3);
    assert.equal(audio.oscillators.length, 3);
    assert.equal(clock.pendingCount(), 0);
    synth.dispose();
  });

  it("arms one-shot gesture unlock when AudioContext is suspended and replays active alarm on gesture", async () => {
    const clock = new FakeClock();
    const audio = new FakeAudioContext("suspended");
    audio.resumeSucceeds = false;
    let gestureCb: (() => void) | null = null;
    let unregistered = 0;

    const synth = createAlertSynthesizer({
      createAudioContext: () => audio,
      timers: clock,
      registerGestureUnlock: (cb) => {
        gestureCb = cb;
        return () => {
          unregistered++;
        };
      },
    });

    assert.equal(synth.playAlarm("alarm-locked"), false);
    assert.equal(synth.isAlarmPlaying("alarm-locked"), true);
    assert.ok(gestureCb, "expected gesture unlock listener to be registered");
    assert.equal(audio.oscillators.length, 0);

    // User interacts -> AudioContext resume now succeeds and active alarm plays
    audio.resumeSucceeds = true;
    (gestureCb as () => void)();
    await Promise.resolve();
    await Promise.resolve();
    assert.equal(audio.state, "running");
    assert.equal(audio.oscillators.length, 3);

    synth.dispose();
    assert.equal(unregistered, 0); // already triggered once
  });

  it("degrades silently to visual-only when AudioContext is unavailable or throws", () => {
    const clock = new FakeClock();
    const synth = createAlertSynthesizer({
      createAudioContext: () => {
        throw new Error("AudioContext disabled");
      },
      timers: clock,
    });

    assert.equal(synth.playNormal(), false);
    assert.equal(synth.playAlarm("a1"), false);
    assert.equal(synth.isAlarmPlaying("a1"), false);
    assert.equal(clock.pendingCount(), 0);
    synth.dispose();
  });
});

describe("createUserAlertController", () => {
  it("deduplicates audio and OS notifications across tabs via BroadcastChannel while both tabs render visually", () => {
    const clock = new FakeClock();
    const storage = new FakeStorage();
    const hub = new FakeChannelHub();
    const audioA = new FakeAudioContext("running");
    const audioB = new FakeAudioContext("running");
    const nativeCallsA: Array<{ title: string; tag?: string; opts?: NativeNotifyOptions }> = [];
    const nativeCallsB: Array<{ title: string; tag?: string; opts?: NativeNotifyOptions }> = [];
    let clearA = 0;
    let clearB = 0;
    const postsA: string[] = [];
    const postsB: string[] = [];

    const tabA = createUserAlertController({
      tabId: "tab-a",
      now: clock.now,
      storage,
      createChannel: hub.create,
      addStorageListener: (fn) => storage.addListener(fn),
      isDocumentHidden: () => true,
      isDocumentFocused: () => false,
      synthesizer: createAlertSynthesizer({ createAudioContext: () => audioA, timers: clock }),
      nativeNotify: () => ({
        notify: (title, _body, tag, opts) => {
          nativeCallsA.push({ title, tag, opts });
          return true;
        },
        clearAttention: () => {
          clearA++;
        },
      }),
      fetchImpl: (url) => {
        postsA.push(url);
        return Promise.resolve({ ok: true });
      },
    });

    const tabB = createUserAlertController({
      tabId: "tab-b",
      now: clock.now,
      storage,
      createChannel: hub.create,
      addStorageListener: (fn) => storage.addListener(fn),
      isDocumentHidden: () => true,
      isDocumentFocused: () => false,
      synthesizer: createAlertSynthesizer({ createAudioContext: () => audioB, timers: clock }),
      nativeNotify: () => ({
        notify: (title, _body, tag, opts) => {
          nativeCallsB.push({ title, tag, opts });
          return true;
        },
        clearAttention: () => {
          clearB++;
        },
      }),
      fetchImpl: (url) => {
        postsB.push(url);
        return Promise.resolve({ ok: true });
      },
    });

    const payload = sampleAlert({ alert_id: "a-dedupe", urgency: "alarm", topic: "Deploy" });
    assert.equal(tabA.receiveAlert(payload), true);
    assert.equal(tabB.receiveAlert(payload), false);

    // Only Tab A played audio & sent OS notification
    assert.equal(audioA.oscillators.length, 3);
    assert.equal(audioB.oscillators.length, 0);
    assert.equal(nativeCallsA.length, 1);
    assert.equal(nativeCallsA[0]?.tag, "ws-call-user:a-dedupe");
    assert.deepEqual(nativeCallsA[0]?.opts, { urgency: "alarm", sessionId: "sess-alpha", topic: "Deploy" });
    assert.equal(nativeCallsB.length, 0);

    // Both tabs show the visual alert
    assert.equal(tabA.getActiveAlerts().length, 1);
    assert.equal(tabB.getActiveAlerts().length, 1);

    // Dismissing in Tab B broadcasts dismiss to Tab A, stops Tab A's alarm, clears attention,
    // and only Tab B POSTs /api/alerts/a-dedupe/dismiss.
    tabB.dismiss("a-dedupe");
    assert.equal(tabB.getActiveAlerts().length, 0);
    assert.equal(tabA.getActiveAlerts().length, 0);
    assert.equal(clearB, 1);
    assert.equal(clearA, 1);
    assert.deepEqual(postsB, ["/api/alerts/a-dedupe/dismiss"]);
    assert.deepEqual(postsA, []);

    clock.advance(ALARM_CADENCE_INTERVAL_MS * 3);
    assert.equal(audioA.oscillators.length, 3);

    tabA.dispose();
    tabB.dispose();
  });

  it("falls back to localStorage claim lease and storage events when BroadcastChannel is unavailable", () => {
    const clock = new FakeClock();
    const storage = new FakeStorage();
    const audioA = new FakeAudioContext("running");
    const audioB = new FakeAudioContext("running");
    const postsA: string[] = [];
    const postsB: string[] = [];

    const tabA = createUserAlertController({
      tabId: "tab-a",
      now: clock.now,
      storage,
      createChannel: () => null,
      addStorageListener: (fn) => storage.addListener(fn),
      synthesizer: createAlertSynthesizer({ createAudioContext: () => audioA, timers: clock }),
      fetchImpl: (url) => {
        postsA.push(url);
        return Promise.resolve({ ok: true });
      },
    });

    const tabB = createUserAlertController({
      tabId: "tab-b",
      now: clock.now,
      storage,
      createChannel: () => null,
      addStorageListener: (fn) => storage.addListener(fn),
      synthesizer: createAlertSynthesizer({ createAudioContext: () => audioB, timers: clock }),
      fetchImpl: (url) => {
        postsB.push(url);
        return Promise.resolve({ ok: true });
      },
    });

    const payload = sampleAlert({ alert_id: "a-ls", urgency: "alarm" });
    assert.equal(tabA.receiveAlert(payload), true);
    assert.equal(tabB.receiveAlert(payload), false);
    assert.equal(audioA.oscillators.length, 3);
    assert.equal(audioB.oscillators.length, 0);

    tabB.dismiss("a-ls");
    assert.ok(storage.getItem(USER_ALERT_DISMISS_STORAGE_KEY));
    assert.equal(tabA.getActiveAlerts().length, 0);
    assert.deepEqual(postsB, ["/api/alerts/a-ls/dismiss"]);
    assert.deepEqual(postsA, []);

    clock.advance(ALARM_CADENCE_INTERVAL_MS * 2);
    assert.equal(audioA.oscillators.length, 3);

    tabA.dispose();
    tabB.dispose();
  });

  it("remembers played alert_ids across reloads for 30m and renders replay visually without audio or OS notify", () => {
    const clock = new FakeClock();
    const storage = new FakeStorage();
    const audio1 = new FakeAudioContext("running");
    let nativeCount = 0;
    const bridge: NativeNotifyBridge = {
      notify: () => {
        nativeCount++;
        return true;
      },
    };

    const first = createUserAlertController({
      tabId: "tab-1",
      now: clock.now,
      storage,
      createChannel: () => null,
      isDocumentHidden: () => true,
      synthesizer: createAlertSynthesizer({ createAudioContext: () => audio1, timers: clock }),
      nativeNotify: () => bridge,
      fetchImpl: null,
    });

    const alert = sampleAlert({ alert_id: "a-replay", urgency: "normal" });
    assert.equal(first.receiveAlert(alert), true);
    assert.equal(audio1.oscillators.length, 2);
    assert.equal(nativeCount, 1);
    first.dispose();

    // Simulate reload 5 minutes later: server replays undismissed alert
    clock.advance(5 * 60 * 1000);
    const audio2 = new FakeAudioContext("running");
    const second = createUserAlertController({
      tabId: "tab-2",
      now: clock.now,
      storage,
      createChannel: () => null,
      isDocumentHidden: () => true,
      synthesizer: createAlertSynthesizer({ createAudioContext: () => audio2, timers: clock }),
      nativeNotify: () => bridge,
      fetchImpl: null,
    });

    assert.equal(second.receiveAlert(alert), false);
    assert.equal(second.getActiveAlerts().length, 1);
    assert.equal(audio2.oscillators.length, 0);
    assert.equal(nativeCount, 1);
    second.dispose();

    // Advance past 30m TTL -> old entry is pruned
    clock.advance(PLAYED_TTL_MS);
    const audio3 = new FakeAudioContext("running");
    const third = createUserAlertController({
      tabId: "tab-3",
      now: clock.now,
      storage,
      createChannel: () => null,
      isDocumentHidden: () => false,
      isDocumentFocused: () => true,
      synthesizer: createAlertSynthesizer({ createAudioContext: () => audio3, timers: clock }),
      nativeNotify: () => bridge,
      fetchImpl: null,
    });

    assert.equal(third.receiveAlert(sampleAlert({ alert_id: "a-fresh", urgency: "normal" })), true);
    const playedRaw = storage.getItem(USER_ALERT_PLAYED_STORAGE_KEY);
    assert.ok(playedRaw);
    const played = JSON.parse(playedRaw) as Record<string, number>;
    assert.equal(played["a-replay"], undefined);
    assert.equal(typeof played["a-fresh"], "number");
    third.dispose();
  });

  it("skips OS notification when focused and visible while still firing WebAudio and banner", () => {
    const clock = new FakeClock();
    const audio = new FakeAudioContext("running");
    let nativeCount = 0;

    const ctl = createUserAlertController({
      now: clock.now,
      storage: new FakeStorage(),
      createChannel: () => null,
      isDocumentHidden: () => false,
      isDocumentFocused: () => true,
      synthesizer: createAlertSynthesizer({ createAudioContext: () => audio, timers: clock }),
      nativeNotify: () => ({
        notify: () => {
          nativeCount++;
          return true;
        },
      }),
      fetchImpl: null,
    });

    assert.equal(ctl.receiveAlert(sampleAlert({ alert_id: "a-focused", urgency: "normal" })), true);
    assert.equal(ctl.getActiveAlerts().length, 1);
    assert.equal(audio.oscillators.length, 2);
    assert.equal(nativeCount, 0);
    ctl.dispose();
  });

  it("falls back to browser Notification when native bridge returns false and navigates/dismisses on click", async () => {
    const clock = new FakeClock();
    const navigated: Array<{ sessionId: string; topic: string }> = [];
    const posts: string[] = [];
    let focused = 0;
    let lastBrowserNotif: { onclick: (() => void) | null; closed: boolean; title: string; tag?: string } | null = null;

    class FakeNotification {
      static permission = "granted";
      onclick: (() => void) | null = null;
      closed = false;
      title: string;
      tag?: string;
      constructor(title: string, opts?: { body?: string; tag?: string }) {
        this.title = title;
        this.tag = opts?.tag;
        lastBrowserNotif = this;
      }
      close(): void {
        this.closed = true;
      }
    }

    const ctl = createUserAlertController({
      now: clock.now,
      storage: new FakeStorage(),
      createChannel: () => null,
      isDocumentHidden: () => true,
      isDocumentFocused: () => false,
      synthesizer: createAlertSynthesizer({ createAudioContext: () => new FakeAudioContext("running"), timers: clock }),
      nativeNotify: () => ({
        notify: () => Promise.resolve(false),
      }),
      browserNotification: () => FakeNotification as unknown as BrowserNotificationCtor,
      focusWindow: () => {
        focused++;
      },
      navigate: (sessionId, topic) => {
        navigated.push({ sessionId, topic });
      },
      fetchImpl: (url) => {
        posts.push(url);
        return Promise.resolve({ ok: true });
      },
    });

    ctl.receiveAlert(sampleAlert({ alert_id: "a-browser", reply_id: "s-42", topic: "API" }));
    await Promise.resolve();
    await Promise.resolve();

    assert.ok(lastBrowserNotif);
    assert.equal((lastBrowserNotif as FakeNotification).tag, "ws-call-user:a-browser");
    (lastBrowserNotif as FakeNotification).onclick?.();

    assert.equal(focused, 1);
    assert.equal((lastBrowserNotif as FakeNotification).closed, true);
    assert.deepEqual(navigated, [{ sessionId: "s-42", topic: "API" }]);
    assert.deepEqual(posts, ["/api/alerts/a-browser/dismiss"]);
    assert.equal(ctl.getActiveAlerts().length, 0);
    ctl.dispose();
  });

  it("is completely inert when werkschaftSecondary is true", () => {
    const clock = new FakeClock();
    const audio = new FakeAudioContext("running");
    let nativeCount = 0;
    const posts: string[] = [];

    const ctl = createUserAlertController({
      isSecondaryWindow: () => true,
      now: clock.now,
      storage: new FakeStorage(),
      createChannel: () => null,
      isDocumentHidden: () => true,
      synthesizer: createAlertSynthesizer({ createAudioContext: () => audio, timers: clock }),
      nativeNotify: () => ({
        notify: () => {
          nativeCount++;
          return true;
        },
        clearAttention: () => {
          nativeCount++;
        },
      }),
      fetchImpl: (url) => {
        posts.push(url);
        return Promise.resolve({ ok: true });
      },
    });

    assert.equal(ctl.receiveAlert(sampleAlert({ alert_id: "a-sec", urgency: "alarm" })), false);
    assert.equal(ctl.getActiveAlerts().length, 0);
    assert.equal(audio.oscillators.length, 0);
    assert.equal(nativeCount, 0);
    ctl.dismiss("a-sec");
    assert.deepEqual(posts, []);
    ctl.dispose();
  });

  it("calls clearAttention only when active count drops to 0 and does not loop POST on handleRemoteDismiss", () => {
    const clock = new FakeClock();
    let cleared = 0;
    const posts: string[] = [];

    const ctl = createUserAlertController({
      now: clock.now,
      storage: new FakeStorage(),
      createChannel: () => null,
      synthesizer: createAlertSynthesizer({ createAudioContext: () => new FakeAudioContext("running"), timers: clock }),
      nativeNotify: () => ({
        clearAttention: () => {
          cleared++;
        },
      }),
      fetchImpl: (url) => {
        posts.push(url);
        return Promise.resolve({ ok: true });
      },
    });

    ctl.receiveAlert(sampleAlert({ alert_id: "a-1", urgency: "alarm" }));
    ctl.receiveAlert(sampleAlert({ alert_id: "a-2", urgency: "normal" }));

    ctl.handleRemoteDismiss("a-1");
    assert.equal(ctl.getActiveAlerts().length, 1);
    assert.equal(cleared, 0);
    assert.deepEqual(posts, []);

    ctl.handleRemoteDismiss("a-2");
    assert.equal(ctl.getActiveAlerts().length, 0);
    assert.equal(cleared, 1);
    assert.deepEqual(posts, []);
    ctl.dispose();
  });

  it("handles native notification clicks by focusing, navigating with topic, and dismissing", () => {
    const clock = new FakeClock();
    const navigated: Array<{ sessionId: string; topic: string }> = [];
    const posts: string[] = [];
    let focused = 0;

    const ctl = createUserAlertController({
      now: clock.now,
      storage: new FakeStorage(),
      createChannel: () => null,
      synthesizer: createAlertSynthesizer({ createAudioContext: () => new FakeAudioContext("running"), timers: clock }),
      focusWindow: () => {
        focused++;
      },
      navigate: (sessionId, topic) => {
        navigated.push({ sessionId, topic });
      },
      fetchImpl: (url) => {
        posts.push(url);
        return Promise.resolve({ ok: true });
      },
    });

    ctl.receiveAlert(sampleAlert({ alert_id: "a-click", reply_id: "s-99", topic: "Release Gate" }));
    assert.equal(ctl.handleNotificationClick({ tag: "ws-approval:other" }), false);
    assert.equal(
      ctl.handleNotificationClick({ tag: "ws-call-user:a-click", sessionId: "s-99", topic: "Release Gate" }),
      true,
    );
    assert.equal(focused, 1);
    assert.deepEqual(navigated, [{ sessionId: "s-99", topic: "Release Gate" }]);
    assert.deepEqual(posts, ["/api/alerts/a-click/dismiss"]);
    assert.equal(ctl.getActiveAlerts().length, 0);
    ctl.dispose();
  });
});

describe("mountUserAlerts accessibility & banner interactions", () => {
  it("renders accessible alert banner items, supports Go-to-session with topic, and dismisses via Escape", () => {
    const clock = new FakeClock();
    const fakeDoc = new FakeDocument();
    const navigated: Array<{ sessionId: string; topic: string }> = [];
    const posts: string[] = [];

    const mounted = mountUserAlerts({
      doc: fakeDoc as unknown as Document,
      container: fakeDoc.body as unknown as HTMLElement,
      navigate: (sessionId, topic) => navigated.push({ sessionId, topic }),
      controllerOptions: {
        now: clock.now,
        storage: new FakeStorage(),
        createChannel: () => null,
        synthesizer: createAlertSynthesizer({ createAudioContext: () => new FakeAudioContext("running"), timers: clock }),
        fetchImpl: (url) => {
          posts.push(url);
          return Promise.resolve({ ok: true });
        },
      },
    });

    const stack = fakeDoc.body.children[0];
    assert.ok(stack);
    assert.equal(stack.className, "d-ualert-stack");
    assert.equal(stack.hidden, true);

    mounted.receiveAlert(sampleAlert({ alert_id: "a-norm", reply_id: "s-1", title: "Done", message: "Tests green", urgency: "normal" }));
    mounted.receiveAlert(sampleAlert({ alert_id: "a-urg", reply_id: "s-2", title: "Action needed", message: "Review board", urgency: "alarm", topic: "Auth Flow" }));
    mounted.receiveAlert(sampleAlert({ alert_id: "a-last", reply_id: "s-3", title: "Finished", message: "All clear", urgency: "normal" }));

    assert.equal(stack.hidden, false);
    assert.equal(stack.children.length, 3);

    const normalEl = stack.children[0]!;
    const alarmEl = stack.children[1]!;

    assert.equal(normalEl.getAttribute("role"), "alert");
    assert.equal(normalEl.getAttribute("aria-live"), "polite");
    assert.equal(normalEl.getAttribute("aria-atomic"), "true");

    assert.equal(alarmEl.getAttribute("role"), "alert");
    assert.equal(alarmEl.getAttribute("aria-live"), "assertive");
    assert.equal(alarmEl.className.includes("d-ualert-alarm"), true);
    const topicEl = alarmEl.querySelector(".d-ualert-topic");
    assert.ok(topicEl);
    assert.equal(topicEl.textContent, "Topic: Auth Flow");

    // Click Go-to-session on alarm alert -> navigates with topic and dismisses
    const goBtn = alarmEl.querySelector('[data-alert-action="go"]');
    assert.ok(goBtn);
    assert.equal(goBtn.type, "button");
    goBtn.click();
    assert.deepEqual(navigated, [{ sessionId: "s-2", topic: "Auth Flow" }]);
    assert.deepEqual(posts, ["/api/alerts/a-urg/dismiss"]);
    assert.equal(stack.children.length, 2);

    // Clicking a focused dismiss button moves focus to a surviving alert.
    const normalDismiss = normalEl.querySelector('[data-alert-action="dismiss"]');
    assert.ok(normalDismiss);
    normalDismiss.focus();
    normalDismiss.click();
    assert.equal(stack.children.length, 1);
    assert.equal(fakeDoc.activeElement, stack.children[0]!.querySelector("button"));

    // Press Escape while focus is inside the remaining alert -> dismisses and hides stack
    const dismissBtn = stack.children[0]!.querySelector('[data-alert-action="dismiss"]');
    assert.ok(dismissBtn);
    dismissBtn.focus();
    dismissBtn.dispatchEvent({ type: "keydown", key: "Escape" });
    assert.equal(stack.children.length, 0);
    assert.equal(stack.hidden, true);
    assert.deepEqual(posts, [
      "/api/alerts/a-urg/dismiss",
      "/api/alerts/a-norm/dismiss",
      "/api/alerts/a-last/dismiss",
    ]);

    mounted.dispose();
  });
});

describe("user-alert i18n parity", () => {
  const locales = [
    "en",
    "ko",
    "ja",
    "zh-Hans",
    "zh-Hant",
    "de",
    "es",
    "fr",
    "it",
    "pt-BR",
    "ru",
  ];
  const expectedKeys = [
    "js.alert.alarm_label",
    "js.alert.normal_label",
    "js.alert.go",
    "js.alert.dismiss",
    "js.alert.topic",
  ];

  it("defines all js.alert.* keys across all 11 locale tables with matching placeholders", () => {
    const tablesDir = resolve(import.meta.dirname, "../../internal/wsi18n/tables");
    for (const locale of locales) {
      const data = JSON.parse(readFileSync(resolve(tablesDir, `${locale}.json`), "utf8")) as Record<string, unknown>;
      for (const key of expectedKeys) {
        const value = data[key];
        assert.equal(typeof value, "string", `${locale}.json missing string key ${key}`);
        assert.ok((value as string).trim().length > 0, `${locale}.json has empty ${key}`);
        if (key === "js.alert.topic") {
          assert.ok((value as string).includes("{0}"), `${locale}.json ${key} must include {0}`);
        }
      }
    }
  });
});

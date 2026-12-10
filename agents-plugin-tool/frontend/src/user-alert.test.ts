import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, it } from "node:test";
import {
  ALARM_AUTO_STOP_MS,
  ALARM_CADENCE_INTERVAL_MS,
  ALERT_SOUND_PREF_KEY,
  CALL_USER_TAG_PREFIX,
  CLAIM_SETTLE_MS,
  PLAYED_TTL_MS,
  USER_ALERT_DISMISS_STORAGE_KEY,
  USER_ALERT_PLAYED_STORAGE_KEY,
  createAlertSynthesizer,
  createUserAlertController,
  extractCallUserAlertId,
  formatTopicHash,
  mountUserAlerts,
  parseTopicHash,
  readAlertSoundEnabled,
  subscribeAlertSoundEnabled,
  writeAlertSoundEnabled,
  type AudioContextLike,
  type AudioGainNodeLike,
  type AudioOscillatorNodeLike,
  type BroadcastChannelLike,
  type BrowserNotificationCtor,
  type LockManagerLike,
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

class DeferredChannelHub {
  private peers = new Set<{
    deliver: (data: unknown) => void;
    close: () => void;
  }>();
  private queue: Array<{ from: object; data: unknown }> = [];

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
        // Queue asynchronously to match real browser BroadcastChannel delivery.
        this.queue.push({ from: peer, data: message });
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

  pendingCount(): number {
    return this.queue.length;
  }

  flush(): void {
    while (this.queue.length > 0) {
      const batch = this.queue.splice(0, this.queue.length);
      for (const item of batch) {
        for (const other of Array.from(this.peers)) {
          if (other !== item.from) other.deliver(item.data);
        }
      }
    }
  }
}

class FakeLockManager implements LockManagerLike {
  private tails = new Map<string, Promise<void>>();
  requestCount = 0;

  request<T>(
    name: string,
    _options: { mode?: "exclusive" | "shared" },
    callback: () => Promise<T> | T,
  ): Promise<T> {
    this.requestCount++;
    const prev = this.tails.get(name) ?? Promise.resolve();
    let release!: () => void;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    const nextTail = prev.then(() => gate);
    this.tails.set(name, nextTail);

    return prev
      .then(() => callback())
      .finally(() => {
        release();
        if (this.tails.get(name) === nextTail) {
          this.tails.delete(name);
        }
      });
  }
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

  get dateTime(): string { return this.getAttribute("datetime") ?? ""; }
  set dateTime(value: string) { this.setAttribute("datetime", value); }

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
  hidden = false;
  documentElement = { lang: "", getAttribute: (name: string) => name === "data-lang" ? this.locale : null };
  locale = "en";
  events = new EventTarget();
  addEventListener = this.events.addEventListener.bind(this.events);
  removeEventListener = this.events.removeEventListener.bind(this.events);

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

  it("plays exactly 3 alarm bursts (t=0, 4.5s, 9s) then stops with no pending timers", () => {
    const clock = new FakeClock();
    const audio = new FakeAudioContext("running");
    const synth = createAlertSynthesizer({ createAudioContext: () => audio, timers: clock });

    assert.equal(synth.playAlarm("cap"), true);
    assert.equal(audio.oscillators.length, 3);
    clock.advance(ALARM_CADENCE_INTERVAL_MS);
    assert.equal(audio.oscillators.length, 6);
    assert.equal(synth.isAlarmPlaying("cap"), true);
    clock.advance(ALARM_CADENCE_INTERVAL_MS);
    assert.equal(audio.oscillators.length, 9);
    assert.equal(synth.isAlarmPlaying("cap"), false);
    assert.equal(clock.pendingCount(), 0);
    clock.advance(ALARM_CADENCE_INTERVAL_MS * 10);
    assert.equal(audio.oscillators.length, 9);
    synth.dispose();
  });

  it("honors a custom alarmMaxBursts option", () => {
    const clock = new FakeClock();
    const audio = new FakeAudioContext("running");
    const synth = createAlertSynthesizer({ createAudioContext: () => audio, timers: clock, alarmMaxBursts: 1 });
    assert.equal(synth.playAlarm("one"), true);
    assert.equal(audio.oscillators.length, 3);
    assert.equal(synth.isAlarmPlaying("one"), false);
    assert.equal(clock.pendingCount(), 0);

    const audio5 = new FakeAudioContext("running");
    const synth5 = createAlertSynthesizer({ createAudioContext: () => audio5, timers: clock, alarmMaxBursts: 5 });
    synth5.playAlarm("five");
    clock.advance(ALARM_CADENCE_INTERVAL_MS * 10);
    assert.equal(audio5.oscillators.length, 15);
    assert.equal(clock.pendingCount(), 0);
    synth.dispose();
    synth5.dispose();
  });

  it("plays a distinct repeating 3-tone alarm every 4.5s (capped) and keeps the 120s guard", () => {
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
  it("serializes concurrent cross-tab claims via Web Locks so only one tab plays audio or notifies", async () => {
    const clock = new FakeClock();
    const storage = new FakeStorage();
    const hub = new DeferredChannelHub();
    const locks = new FakeLockManager();
    const audioA = new FakeAudioContext("running");
    const audioB = new FakeAudioContext("running");
    const nativeCallsA: Array<{ title: string; tag?: string; opts?: NativeNotifyOptions }> = [];
    const nativeCallsB: Array<{ title: string; tag?: string; opts?: NativeNotifyOptions }> = [];
    let clearA = 0;
    let clearB = 0;
    const postsA: string[] = [];
    const postsB: string[] = [];

    const tabA = createUserAlertController({
      tabId: "tab-z",
      now: clock.now,
      timers: clock,
      locks,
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
      tabId: "tab-a",
      now: clock.now,
      timers: clock,
      locks,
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

    // Both tabs receive the same SSE event concurrently before any channel messages flush.
    const payload = sampleAlert({ alert_id: "a-dedupe", urgency: "alarm", topic: "Deploy" });
    const [wonA, wonB] = await Promise.all([tabA.receiveAlert(payload), tabB.receiveAlert(payload)]);
    assert.equal(locks.requestCount, 2);
    assert.equal(wonA, true);
    assert.equal(wonB, false);

    // Only Tab A played audio & sent OS notification even before deferred BroadcastChannel flush.
    assert.equal(audioA.oscillators.length, 3);
    assert.equal(audioB.oscillators.length, 0);
    assert.equal(nativeCallsA.length, 1);
    assert.equal(nativeCallsA[0]?.tag, "ws-call-user:a-dedupe");
    assert.deepEqual(nativeCallsA[0]?.opts, { urgency: "alarm", sessionId: "sess-alpha", topic: "Deploy" });
    assert.equal(nativeCallsB.length, 0);

    // Both tabs show the visual alert immediately.
    assert.equal(tabA.getActiveAlerts().length, 1);
    assert.equal(tabB.getActiveAlerts().length, 1);

    // Dismissing in Tab B broadcasts dismiss to Tab A, stops Tab A's alarm, clears attention,
    // and only Tab B POSTs /api/alerts/a-dedupe/dismiss.
    tabB.dismiss("a-dedupe");
    hub.flush();
    assert.equal(tabB.getActiveAlerts().length, 0);
    assert.equal(tabA.getActiveAlerts().length, 0);
    assert.equal(clearB, 1);
    assert.equal(clearA, 1);
    assert.deepEqual(postsB, ["/api/alerts/a-dedupe/dismiss"]);
    assert.deepEqual(postsA, []);

    clock.advance(ALARM_CADENCE_INTERVAL_MS * 3);
    assert.equal(audioA.oscillators.length, 3);
    assert.equal(audioB.oscillators.length, 0);

    tabA.dispose();
    tabB.dispose();
  });

  it("arbitrates concurrent BroadcastChannel receives with deferred delivery when Web Locks are unavailable", async () => {
    const clock = new FakeClock();
    const storage = new FakeStorage();
    const hub = new DeferredChannelHub();
    const audioA = new FakeAudioContext("running");
    const audioB = new FakeAudioContext("running");
    let nativeA = 0;
    let nativeB = 0;

    // Higher tabId receives first, lower tabId receives concurrently before channel delivery.
    const tabZ = createUserAlertController({
      tabId: "tab-z",
      now: clock.now,
      timers: clock,
      locks: null,
      storage,
      createChannel: hub.create,
      addStorageListener: (fn) => storage.addListener(fn),
      isDocumentHidden: () => true,
      isDocumentFocused: () => false,
      synthesizer: createAlertSynthesizer({ createAudioContext: () => audioA, timers: clock }),
      nativeNotify: () => ({ notify: () => { nativeA++; return true; } }),
      fetchImpl: null,
    });

    const tabA = createUserAlertController({
      tabId: "tab-a",
      now: clock.now,
      timers: clock,
      locks: null,
      storage,
      createChannel: hub.create,
      addStorageListener: (fn) => storage.addListener(fn),
      isDocumentHidden: () => true,
      isDocumentFocused: () => false,
      synthesizer: createAlertSynthesizer({ createAudioContext: () => audioB, timers: clock }),
      nativeNotify: () => ({ notify: () => { nativeB++; return true; } }),
      fetchImpl: null,
    });

    const payload = sampleAlert({ alert_id: "a-race-bc", urgency: "alarm" });
    const pZ = tabZ.receiveAlert(payload);
    const pA = tabA.receiveAlert(payload);

    // Visual banners render immediately, while neither tab plays audio before election settles.
    assert.equal(tabZ.getActiveAlerts().length, 1);
    assert.equal(tabA.getActiveAlerts().length, 1);
    assert.equal(audioA.oscillators.length, 0);
    assert.equal(audioB.oscillators.length, 0);
    assert.equal(nativeA, 0);
    assert.equal(nativeB, 0);
    assert.equal(hub.pendingCount(), 2);

    // Deliver asynchronous BroadcastChannel bids, then advance past settle window.
    hub.flush();
    clock.advance(CLAIM_SETTLE_MS);
    hub.flush();

    const [wonZ, wonA] = await Promise.all([pZ, pA]);
    assert.equal(wonZ, false);
    assert.equal(wonA, true);
    assert.equal(audioA.oscillators.length, 0);
    assert.equal(audioB.oscillators.length, 3);
    assert.equal(nativeA, 0);
    assert.equal(nativeB, 1);

    // Advancing repeating alarm cadence only fires on the single winning tab.
    clock.advance(ALARM_CADENCE_INTERVAL_MS * 2);
    assert.equal(audioA.oscillators.length, 0);
    assert.equal(audioB.oscillators.length, 9);

    tabZ.dispose();
    tabA.dispose();
  });

  it("arbitrates concurrent BroadcastChannel receives without localStorage and blocks latecomer replay", async () => {
    const clock = new FakeClock();
    const hub = new DeferredChannelHub();
    const locks = new FakeLockManager();
    const audio1 = new FakeAudioContext("running");
    const audio2 = new FakeAudioContext("running");
    const audioLate = new FakeAudioContext("running");

    // Even when Web Locks exist, unavailable localStorage must fall back to deferred channel election.
    const tab1 = createUserAlertController({
      tabId: "tab-2",
      now: clock.now,
      timers: clock,
      locks,
      storage: null,
      createChannel: hub.create,
      synthesizer: createAlertSynthesizer({ createAudioContext: () => audio1, timers: clock }),
      fetchImpl: null,
    });

    const tab2 = createUserAlertController({
      tabId: "tab-1",
      now: clock.now,
      timers: clock,
      locks,
      storage: null,
      createChannel: hub.create,
      synthesizer: createAlertSynthesizer({ createAudioContext: () => audio2, timers: clock }),
      fetchImpl: null,
    });

    const payload = sampleAlert({ alert_id: "a-nostorage", urgency: "alarm" });
    const p1 = tab1.receiveAlert(payload);
    const p2 = tab2.receiveAlert(payload);

    assert.equal(audio1.oscillators.length, 0);
    assert.equal(audio2.oscillators.length, 0);

    hub.flush();
    clock.advance(CLAIM_SETTLE_MS);
    hub.flush();

    const [won1, won2] = await Promise.all([p1, p2]);
    assert.equal(won1, false);
    assert.equal(won2, true);
    assert.equal(audio1.oscillators.length, 0);
    assert.equal(audio2.oscillators.length, 3);

    // A latecomer tab joining without localStorage gets the winner's re-asserted committed claim
    // during its settle window and yields silently.
    const lateTab = createUserAlertController({
      tabId: "tab-0",
      now: clock.now,
      timers: clock,
      locks,
      storage: null,
      createChannel: hub.create,
      synthesizer: createAlertSynthesizer({ createAudioContext: () => audioLate, timers: clock }),
      fetchImpl: null,
    });
    const pLate = lateTab.receiveAlert(payload);
    hub.flush(); // delivers lateTab's bid -> tab2 replies with committed: true -> delivers back to lateTab
    clock.advance(CLAIM_SETTLE_MS);
    assert.equal(await pLate, false);
    assert.equal(audioLate.oscillators.length, 0);
    assert.equal(lateTab.getActiveAlerts().length, 1);

    tab1.dispose();
    tab2.dispose();
    lateTab.dispose();
  });

  it("stops a losing tab's repeating alarm if a winning committed claim arrives after severe timer lag", async () => {
    const clockA = new FakeClock();
    const clockB = new FakeClock();
    const hub = new DeferredChannelHub();
    const audioA = new FakeAudioContext("running");
    const audioB = new FakeAudioContext("running");
    const synthA = createAlertSynthesizer({ createAudioContext: () => audioA, timers: clockA });
    const synthB = createAlertSynthesizer({ createAudioContext: () => audioB, timers: clockB });

    const tabA = createUserAlertController({
      tabId: "tab-a",
      now: clockA.now,
      timers: clockA,
      locks: null,
      storage: null,
      createChannel: hub.create,
      synthesizer: synthA,
      fetchImpl: null,
    });
    const tabB = createUserAlertController({
      tabId: "tab-b",
      now: clockB.now,
      timers: clockB,
      locks: null,
      storage: null,
      createChannel: hub.create,
      synthesizer: synthB,
      fetchImpl: null,
    });

    const payload = sampleAlert({ alert_id: "a-late-yield", urgency: "alarm" });
    const pA = tabA.receiveAlert(payload);
    const pB = tabB.receiveAlert(payload);

    // Simulate extreme message lag: both settle timers fire before channel messages arrive.
    clockA.advance(CLAIM_SETTLE_MS);
    clockB.advance(CLAIM_SETTLE_MS);
    await Promise.all([pA, pB]);
    assert.equal(synthA.isAlarmPlaying("a-late-yield"), true);
    assert.equal(synthB.isAlarmPlaying("a-late-yield"), true);

    // Once delayed committed claims arrive, only the higher-tabId loser yields its repeating alarm.
    hub.flush();
    assert.equal(synthA.isAlarmPlaying("a-late-yield"), true);
    assert.equal(synthB.isAlarmPlaying("a-late-yield"), false);

    const beforeA = audioA.oscillators.length;
    const beforeB = audioB.oscillators.length;
    clockA.advance(ALARM_CADENCE_INTERVAL_MS * 2);
    clockB.advance(ALARM_CADENCE_INTERVAL_MS * 2);
    assert.equal(audioA.oscillators.length, beforeA + 6);
    assert.equal(audioB.oscillators.length, beforeB);

    tabA.dispose();
    tabB.dispose();
  });

  it("falls back to localStorage claim lease (including concurrent read/write races) when BroadcastChannel is unavailable", async () => {
    const clock = new FakeClock();
    const backing = new FakeStorage();
    // Simulate a non-atomic read-before-write race: snapshot reads see empty storage until released.
    let freezeClaimReads = true;
    const racyStorage: StorageLike = {
      getItem: (key) => {
        if (freezeClaimReads) return null;
        return backing.getItem(key);
      },
      setItem: (key, value) => backing.setItem(key, value),
      removeItem: (key) => backing.removeItem(key),
    };
    const audioA = new FakeAudioContext("running");
    const audioB = new FakeAudioContext("running");
    const postsA: string[] = [];
    const postsB: string[] = [];

    const tabA = createUserAlertController({
      tabId: "tab-a",
      now: clock.now,
      timers: clock,
      locks: null,
      storage: racyStorage,
      createChannel: () => null,
      addStorageListener: (fn) => backing.addListener(fn),
      synthesizer: createAlertSynthesizer({ createAudioContext: () => audioA, timers: clock }),
      fetchImpl: (url) => {
        postsA.push(url);
        return Promise.resolve({ ok: true });
      },
    });

    const tabB = createUserAlertController({
      tabId: "tab-b",
      now: clock.now,
      timers: clock,
      locks: null,
      storage: racyStorage,
      createChannel: () => null,
      addStorageListener: (fn) => backing.addListener(fn),
      synthesizer: createAlertSynthesizer({ createAudioContext: () => audioB, timers: clock }),
      fetchImpl: (url) => {
        postsB.push(url);
        return Promise.resolve({ ok: true });
      },
    });

    const payload = sampleAlert({ alert_id: "a-ls", urgency: "alarm" });
    const pA = tabA.receiveAlert(payload);
    const pB = tabB.receiveAlert(payload);

    // Neither tab played yet while tentative bids settle.
    assert.equal(audioA.oscillators.length, 0);
    assert.equal(audioB.oscillators.length, 0);

    // Unfreeze reads so settle re-reads the committed storage state (tab-b wrote last).
    freezeClaimReads = false;
    clock.advance(CLAIM_SETTLE_MS);

    const [wonA, wonB] = await Promise.all([pA, pB]);
    assert.equal(wonA, false);
    assert.equal(wonB, true);
    assert.equal(audioA.oscillators.length, 0);
    assert.equal(audioB.oscillators.length, 3);

    tabA.dismiss("a-ls");
    assert.ok(backing.getItem(USER_ALERT_DISMISS_STORAGE_KEY));
    assert.equal(tabB.getActiveAlerts().length, 0);
    assert.deepEqual(postsA, ["/api/alerts/a-ls/dismiss"]);
    assert.deepEqual(postsB, []);

    clock.advance(ALARM_CADENCE_INTERVAL_MS * 2);
    assert.equal(audioB.oscillators.length, 3);

    tabA.dispose();
    tabB.dispose();
  });

  it("cancels playback when dismissed before cross-tab election settles", async () => {
    const clock = new FakeClock();
    const hub = new DeferredChannelHub();
    const audio = new FakeAudioContext("running");
    let nativeCount = 0;

    const ctl = createUserAlertController({
      tabId: "tab-only",
      now: clock.now,
      timers: clock,
      locks: null,
      storage: null,
      createChannel: hub.create,
      isDocumentHidden: () => true,
      synthesizer: createAlertSynthesizer({ createAudioContext: () => audio, timers: clock }),
      nativeNotify: () => ({ notify: () => { nativeCount++; return true; } }),
      fetchImpl: null,
    });

    const pending = ctl.receiveAlert(sampleAlert({ alert_id: "a-cancel-early", urgency: "alarm" }));
    ctl.handleRemoteDismiss("a-cancel-early");
    clock.advance(CLAIM_SETTLE_MS);
    assert.equal(await pending, false);
    assert.equal(audio.oscillators.length, 0);
    assert.equal(nativeCount, 0);
    ctl.dispose();
  });

  it("remembers played alert_ids across reloads for 30m and renders replay visually without audio or OS notify", async () => {
    const clock = new FakeClock();
    const storage = new FakeStorage();
    const locks = new FakeLockManager();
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
      timers: clock,
      locks,
      storage,
      createChannel: () => null,
      isDocumentHidden: () => true,
      synthesizer: createAlertSynthesizer({ createAudioContext: () => audio1, timers: clock }),
      nativeNotify: () => bridge,
      fetchImpl: null,
    });

    const alert = sampleAlert({ alert_id: "a-replay", urgency: "normal" });
    assert.equal(await first.receiveAlert(alert), true);
    assert.equal(audio1.oscillators.length, 2);
    assert.equal(nativeCount, 1);
    first.dispose();

    // Simulate reload 5 minutes later: server replays undismissed alert
    clock.advance(5 * 60 * 1000);
    const audio2 = new FakeAudioContext("running");
    const second = createUserAlertController({
      tabId: "tab-2",
      now: clock.now,
      timers: clock,
      locks,
      storage,
      createChannel: () => null,
      isDocumentHidden: () => true,
      synthesizer: createAlertSynthesizer({ createAudioContext: () => audio2, timers: clock }),
      nativeNotify: () => bridge,
      fetchImpl: null,
    });

    assert.equal(await second.receiveAlert(alert), false);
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
      timers: clock,
      locks,
      storage,
      createChannel: () => null,
      isDocumentHidden: () => false,
      isDocumentFocused: () => true,
      synthesizer: createAlertSynthesizer({ createAudioContext: () => audio3, timers: clock }),
      nativeNotify: () => bridge,
      fetchImpl: null,
    });

    assert.equal(await third.receiveAlert(sampleAlert({ alert_id: "a-fresh", urgency: "normal" })), true);
    const playedRaw = storage.getItem(USER_ALERT_PLAYED_STORAGE_KEY);
    assert.ok(playedRaw);
    const played = JSON.parse(playedRaw) as Record<string, number>;
    assert.equal(played["a-replay"], undefined);
    assert.equal(typeof played["a-fresh"], "number");
    third.dispose();
  });

  it("skips OS notification when focused and visible while still firing WebAudio and banner", async () => {
    const clock = new FakeClock();
    const audio = new FakeAudioContext("running");
    let nativeCount = 0;

    const ctl = createUserAlertController({
      now: clock.now,
      timers: clock,
      locks: new FakeLockManager(),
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

    assert.equal(await ctl.receiveAlert(sampleAlert({ alert_id: "a-focused", urgency: "normal" })), true);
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
      timers: clock,
      locks: new FakeLockManager(),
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

    await ctl.receiveAlert(sampleAlert({ alert_id: "a-browser", reply_id: "s-42", topic: "API" }));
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

  it("is completely inert when werkschaftSecondary is true", async () => {
    const clock = new FakeClock();
    const audio = new FakeAudioContext("running");
    let nativeCount = 0;
    const posts: string[] = [];

    const ctl = createUserAlertController({
      isSecondaryWindow: () => true,
      now: clock.now,
      timers: clock,
      locks: new FakeLockManager(),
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

    assert.equal(await ctl.receiveAlert(sampleAlert({ alert_id: "a-sec", urgency: "alarm" })), false);
    assert.equal(ctl.getActiveAlerts().length, 0);
    assert.equal(audio.oscillators.length, 0);
    assert.equal(nativeCount, 0);
    ctl.dismiss("a-sec");
    assert.deepEqual(posts, []);
    ctl.dispose();
  });

  it("calls clearAttention only when active count drops to 0 and does not loop POST on handleRemoteDismiss", async () => {
    const clock = new FakeClock();
    let cleared = 0;
    const posts: string[] = [];

    const ctl = createUserAlertController({
      now: clock.now,
      timers: clock,
      locks: new FakeLockManager(),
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

    await ctl.receiveAlert(sampleAlert({ alert_id: "a-1", urgency: "alarm" }));
    await ctl.receiveAlert(sampleAlert({ alert_id: "a-2", urgency: "normal" }));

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

  it("handles native notification clicks by focusing, navigating with topic, and dismissing", async () => {
    const clock = new FakeClock();
    const navigated: Array<{ sessionId: string; topic: string }> = [];
    const posts: string[] = [];
    let focused = 0;

    const ctl = createUserAlertController({
      now: clock.now,
      timers: clock,
      locks: new FakeLockManager(),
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

    await ctl.receiveAlert(sampleAlert({ alert_id: "a-click", reply_id: "s-99", topic: "Release Gate" }));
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
  it("renders accessible alert banner items, supports Go-to-session with topic, and dismisses via Escape", async () => {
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
        timers: clock,
        locks: new FakeLockManager(),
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

    await mounted.receiveAlert(sampleAlert({ alert_id: "a-norm", reply_id: "s-1", title: "Done", message: "Tests green", urgency: "normal" }));
    await mounted.receiveAlert(sampleAlert({ alert_id: "a-urg", reply_id: "s-2", title: "Action needed", message: "Review board", urgency: "alarm", topic: "Auth Flow" }));
    await mounted.receiveAlert(sampleAlert({ alert_id: "a-last", reply_id: "s-3", title: "Finished", message: "All clear", urgency: "normal" }));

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
    ...["pending","running","succeeded","failed","lost","expired","unavailable","play","hold","exit"].map(k=>"js.alert.command."+k),
    "js.alerthist.open",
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

describe("silent history card isolation", () => {
 it("bypasses delivery and played TTL, survives read-dismiss, and syncs command state", () => {
  let plays=0, notices=0, renders=0;
  const c=createUserAlertController({storage:null, locks:null, createChannel:()=>null,
   nativeNotify:()=>({notify:()=>{notices++;return true}}),
   synthesizer:{playNormal:()=>{plays++;return true},playAlarm:()=>{plays++;return true},stop:()=>{},stopAll:()=>{},isAlarmPlaying:()=>false,dispose:()=>{}},
   onChange:()=>{renders++}});
  const alert={alert_id:"old",reply_id:"lead",title:"Full",message:"content",urgency:"normal",created_at:"2000-01-01T00:00:00Z",
    command:{label:"Run",line:"true",cwd:"/repo",available:true,status:"pending"}};
  assert.equal(c.reopenSilent(alert),true);
  c.handleRemoteDismiss("old");
  assert.equal(c.getActiveAlerts().length,1);
  c.handleCommandUpdate({alert_id:"old",command:{...alert.command,status:"running",exec_id:"job"}});
  assert.equal(c.getActiveAlerts()[0]?.command?.exec_id,"job");
  assert.equal(plays,0);assert.equal(notices,0);assert.ok(renders>=2);
  c.dismiss("old");assert.equal(c.getActiveAlerts().length,0);c.dispose();
 });
});

describe("command revision ordering across tabs", () => {
  it("rejects delayed running echoes after terminal SSE and accepts a newer refusal rollback", async () => {
    const hub = new DeferredChannelHub();
    const make = (tabId: string) => createUserAlertController({
      tabId, storage: null, locks: null, createChannel: hub.create,
      synthesizer: { playNormal: () => true, playAlarm: () => true, stop: () => {}, stopAll: () => {}, isAlarmPlaying: () => false, dispose: () => {} },
    });
    const a = make("a"), b = make("b");
    const alert = { alert_id: "revision", reply_id: "lead", title: "Check", message: "Inspect",
      urgency: "normal", created_at: "2000-01-01T00:00:00Z",
      command: { label: "Run", line: "true", cwd: "/repo", available: true, status: "pending", revision: 0 } };
    a.reopenSilent(alert); b.reopenSilent(alert);
    const update = (c: ReturnType<typeof make>, revision: number, status: string, extra = {}) =>
      c.handleCommandUpdate({ alert_id: alert.alert_id, command: { ...alert.command, revision, status, ...extra } });
    // Both SSE streams finish while the other stream's old broadcasts remain
    // queued. Flushing delivers stale running to already-terminal cards.
    update(a, 2, "running");
    update(a, 3, "running", { exec_id: "job" });
    update(a, 4, "succeeded", { exec_id: "job", exit_code: 0 });
    update(b, 2, "running");
    update(b, 4, "succeeded", { exec_id: "job", exit_code: 0 });
    hub.flush();
    for (const c of [a, b]) {
      assert.equal(c.getActiveAlerts()[0]?.command?.status, "succeeded");
      assert.equal(c.getActiveAlerts()[0]?.command?.exit_code, 0);
      c.reopenSilent(alert); // A stale history response cannot replace SSE.
      await c.receiveAlert(alert); // Nor can a delayed live replay.
      assert.equal(c.getActiveAlerts()[0]?.command?.revision, 4);
    }
    const retryAlert = { ...alert, alert_id: "retry" };
    a.reopenSilent(retryAlert); b.reopenSilent(retryAlert);
    const retry = (revision: number, status: string) => a.handleCommandUpdate({
      alert_id: "retry", command: { ...alert.command, revision, status },
    });
    retry(2, "running"); retry(4, "pending");
    hub.flush();
    for (const c of [a, b]) {
      const command = c.getActiveAlerts().find(item => item.alert_id === "retry")?.command;
      assert.equal(command?.status, "pending"); assert.equal(command?.revision, 4);
    }
    a.dispose(); b.dispose();
  });
});

describe("mounted relative alert times", () => {
  for (const locale of ["ko", "en"]) {
    it("ticks, refreshes on visibility, and cleans up for " + locale, () => {
      const clock = new FakeClock();
      const doc = new FakeDocument();
      doc.locale = locale;
      let intervals = 0;
      const timers: TimerHost = {
        setTimeout: clock.setTimeout, clearTimeout: clock.clearTimeout,
        setInterval: (fn, ms) => { intervals++; return clock.setInterval(fn, ms); },
        clearInterval: handle => { intervals--; clock.clearInterval(handle); },
      };
      const mounted = mountUserAlerts({
        doc: doc as unknown as Document, navigate() {},
        controllerOptions: { timers, now: clock.now, storage: null, locks: null,
          createChannel: () => null, addStorageListener: () => () => {},
          synthesizer: createAlertSynthesizer({ createAudioContext: () => null, timers }) },
      });
      const text = () => doc.body.querySelector(".d-ualert-time")!.textContent;
      assert.equal(intervals, 0);
      mounted.reopenSilent(sampleAlert({ created_at: new Date(clock.now()).toISOString() }));
      assert.equal(text(), locale === "ko" ? "지금" : "now");
      assert.equal(intervals, 1);
      clock.advance(60000);
      assert.equal(text(), locale === "ko" ? "1분 전" : "1 minute ago");
      // Simulate a suspended tab without delivering interval callbacks.
      clock.nowMs += 60000;
      doc.hidden = true;
      doc.events.dispatchEvent(new Event("visibilitychange"));
      assert.equal(text(), locale === "ko" ? "1분 전" : "1 minute ago");
      doc.hidden = false;
      doc.events.dispatchEvent(new Event("visibilitychange"));
      assert.equal(text(), locale === "ko" ? "2분 전" : "2 minutes ago");
      mounted.dismiss("alert-1");
      assert.equal(intervals, 0);
      mounted.reopenSilent(sampleAlert({ created_at: new Date(clock.now() - 7200000).toISOString() }));
      assert.equal(text(), locale === "ko" ? "2시간 전" : "2 hours ago");
      assert.equal(intervals, 1);
      mounted.dispose();
      assert.equal(intervals, 0);
      doc.events.dispatchEvent(new Event("visibilitychange"));
    });
  }
});

describe("browser-local alert sound preference", () => {
  function setup(storage = new FakeStorage()) {
    const clock = new FakeClock();
    const audio = new FakeAudioContext("running");
    const target = new EventTarget();
    const ctl = createUserAlertController({
      tabId: "tab-sound",
      now: clock.now,
      timers: clock,
      locks: null,
      storage: null,
      createChannel: () => null,
      addStorageListener: () => () => {},
      isDocumentHidden: () => false,
      isDocumentFocused: () => true,
      synthesizer: createAlertSynthesizer({ createAudioContext: () => audio, timers: clock }),
      soundEnabled: () => readAlertSoundEnabled(storage),
      subscribeSoundEnabled: (cb) => subscribeAlertSoundEnabled(cb, target, storage),
      fetchImpl: null,
    });
    return { clock, audio, target, storage, ctl };
  }

  it("defaults to ON when unset or storage throws", () => {
    assert.equal(readAlertSoundEnabled(new FakeStorage()), true);
    assert.equal(readAlertSoundEnabled(null), true);
    const throwing = { getItem: () => { throw new Error("denied"); }, setItem: () => {} };
    assert.equal(readAlertSoundEnabled(throwing), true);
  });

  it("muted preference suppresses alarm and normal sound but keeps the visual alert", async () => {
    const { audio, storage, target, ctl } = setup();
    writeAlertSoundEnabled(false, storage, target);
    assert.equal(storage.getItem(ALERT_SOUND_PREF_KEY), "0");
    await ctl.receiveAlert(sampleAlert({ alert_id: "m-alarm", urgency: "alarm" }));
    await ctl.receiveAlert(sampleAlert({ alert_id: "m-normal", urgency: "normal" }));
    assert.equal(audio.oscillators.length, 0);
    assert.equal(ctl.getActiveAlerts().length, 2);
    ctl.dispose();
  });

  it("plays both urgencies when sound is ON", async () => {
    const { audio, ctl } = setup();
    await ctl.receiveAlert(sampleAlert({ alert_id: "o-normal", urgency: "normal" }));
    assert.equal(audio.oscillators.length, 2);
    await ctl.receiveAlert(sampleAlert({ alert_id: "o-alarm", urgency: "alarm" }));
    assert.equal(audio.oscillators.length, 5);
    ctl.dispose();
  });

  it("muting mid-alarm stops further bursts immediately (same-tab event)", async () => {
    const { clock, audio, storage, target, ctl } = setup();
    await ctl.receiveAlert(sampleAlert({ alert_id: "mid", urgency: "alarm" }));
    assert.equal(audio.oscillators.length, 3);
    writeAlertSoundEnabled(false, storage, target);
    clock.advance(ALARM_CADENCE_INTERVAL_MS * 3);
    assert.equal(audio.oscillators.length, 3);
    assert.equal(clock.pendingCount(), 0);
    ctl.dispose();
  });

  it("cross-tab storage event syncs subscribers and stops an active alarm", async () => {
    const { clock, audio, storage, target, ctl } = setup();
    const seen: boolean[] = [];
    const unsub = subscribeAlertSoundEnabled((v) => seen.push(v), target, storage);
    await ctl.receiveAlert(sampleAlert({ alert_id: "xtab", urgency: "alarm" }));
    // Another tab wrote the value: only a native `storage` event reaches this tab.
    storage.setItem(ALERT_SOUND_PREF_KEY, "0");
    target.dispatchEvent(Object.assign(new Event("storage"), { key: ALERT_SOUND_PREF_KEY }));
    assert.deepEqual(seen, [false]);
    clock.advance(ALARM_CADENCE_INTERVAL_MS * 3);
    assert.equal(audio.oscillators.length, 3);
    // Unrelated keys are ignored; unsubscribe detaches.
    target.dispatchEvent(Object.assign(new Event("storage"), { key: "other" }));
    assert.deepEqual(seen, [false]);
    unsub();
    writeAlertSoundEnabled(true, storage, target);
    assert.deepEqual(seen, [false]);
    ctl.dispose();
  });
});

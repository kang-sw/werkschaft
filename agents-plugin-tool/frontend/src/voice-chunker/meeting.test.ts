import assert from "node:assert/strict";
import { test } from "node:test";
import { createMeetingSession, MEETING_KEEPALIVE_MS } from "./meeting.ts";
import type { MeetingSessionOptions, MeetingSnapshot, MeetingVisibility } from "./meeting.ts";
import type { PcmCaptureOptions } from "./capture.ts";

const RATE = 16000;
const settle = (): Promise<void> => new Promise((resolve) => setImmediate(resolve));
function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (error: unknown) => void;
  const promise = new Promise<T>((yes, no) => { resolve = yes; reject = no; });
  return { promise, resolve, reject };
}
const json = (body: object, status = 200): Response => new Response(JSON.stringify(body), {
  status, headers: { "Content-Type": "application/json" },
});
const transcript = (utterances = 7, speakers = 2, text = "latest turn"): Response => json({
  text: "whole chunk", diarized: true,
  segments: [{ speaker: "speaker_1", start: 0, end: 1, text: "first" },
    { speaker: "speaker_2", start: 1, end: 2, text }],
  meeting: { utterances, speakers },
});
class Clock {
  time = 0;
  id = 0;
  timers = new Map<number, { ms: number; next: number; callback: () => void }>();
  every = (ms: number, callback: () => void): (() => void) => {
    const id = ++this.id;
    this.timers.set(id, { ms, next: this.time + ms, callback });
    return () => { this.timers.delete(id); };
  };
  advance(ms: number): void {
    const target = this.time + ms;
    for (;;) {
      const entry = [...this.timers.entries()].filter(([, timer]) => timer.next <= target)
        .sort((a, b) => a[1].next - b[1].next)[0];
      if (!entry) break;
      const [, timer] = entry;
      this.time = timer.next;
      timer.next += timer.ms;
      timer.callback();
    }
    this.time = target;
  }
}
class Visibility implements MeetingVisibility {
  hidden = false;
  listeners = new Set<() => void>();
  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => { this.listeners.delete(listener); };
  };
  set(hidden: boolean): void { this.hidden = hidden; for (const fn of this.listeners) fn(); }
}
interface Call { url: string; init: RequestInit }
function harness(tuning: Partial<MeetingSessionOptions> = {}) {
  const clock = new Clock();
  const visibility = new Visibility();
  const calls: Call[] = [];
  const snapshots: MeetingSnapshot[] = [];
  const tracks: { stops: number }[] = [];
  let frames: PcmCaptureOptions["onFrame"] | undefined;
  let captureOptions: PcmCaptureOptions | undefined;
  let heartbeats = 0;
  let reply = (call: Call): Promise<Response> => Promise.resolve(
    call.url.endsWith("/start") ? json({ meeting_id: "meeting-1" }) :
      call.url.endsWith("/transcribe") ? transcript() : json({ ok: true }));
  const opts: MeetingSessionOptions = {
    conversation: "lead-1", workletSource: "test-worklet",
    canCapture: () => true,
    now: () => clock.time, every: clock.every, visibility,
    onChange: (snapshot) => { snapshots.push(snapshot); },
    onHeartbeat: () => { heartbeats++; },
    mediaDevices: {
      async getUserMedia() {
        const track = { stops: 0 };
        tracks.push(track);
        return { getTracks: () => [{ stop() { track.stops++; } }] } as unknown as MediaStream;
      },
    },
    async capture(stream, options) {
      frames = options.onFrame;
      captureOptions = options;
      let stopped = false;
      return {
        mode: "worklet", sampleRate: RATE,
        stop() {
          if (stopped) return;
          stopped = true;
          for (const track of stream.getTracks()) track.stop();
        },
      };
    },
    fetch: (async (url, init) => {
      const call = { url: String(url), init: init! };
      calls.push(call);
      return reply(call);
    }) as typeof fetch,
    ...tuning,
  };
  const session = createMeetingSession(opts);
  function feed(ms: number, amplitude = 0.2): void {
    for (let at = 0; at < ms; at += 100) {
      const duration = Math.min(100, ms - at);
      const samples = new Float32Array(RATE * duration / 1000);
      for (let i = 0; i < samples.length; i++) {
        samples[i] = amplitude * Math.sin(2 * Math.PI * 1000 * i / RATE);
      }
      clock.advance(duration);
      frames?.(samples, RATE);
    }
  }
  return {
    session, clock, visibility, calls, snapshots, tracks, feed,
    heartbeat: () => heartbeats, captureOptions: () => captureOptions!,
    frame: (samples: Float32Array, rate: number) => frames?.(samples, rate),
    respond(fn: typeof reply) { reply = fn; },
    uploads: () => calls.filter((call) => call.url.endsWith("/transcribe")),
  };
}
function field(call: Call, name: string): string { return String((call.init.body as FormData).get(name)); }
async function wav(call: Call): Promise<DataView> {
  const blob = (call.init.body as FormData).get("audio") as Blob;
  assert.equal(blob.type, "audio/wav");
  return new DataView(await blob.arrayBuffer());
}

test("meeting seals at 1000 ms silence and 25 seconds of continuous speech", async () => {
  const h = harness();
  assert.equal(h.clock.timers.size, 0);
  await h.session.start();
  h.feed(500);
  h.feed(900, 0);
  assert.equal(h.uploads().length, 0);
  h.feed(100, 0);
  assert.equal(h.uploads().length, 1);
  assert.equal(field(h.uploads()[0]!, "diarize"), "true");
  assert.equal(field(h.uploads()[0]!, "meeting_id"), "meeting-1");
  assert.equal(field(h.uploads()[0]!, "overlap_ms"), "0");
  assert.equal(field(h.uploads()[0]!, "chunk_start_ms"), "0");
  assert.equal(field(h.uploads()[0]!, "chunk_end_ms"), "1500");
  await settle();
  h.feed(24900);
  assert.equal(h.uploads().length, 1);
  h.feed(100);
  assert.equal(h.uploads().length, 2);
  assert.equal(field(h.uploads()[1]!, "chunk_start_ms"), "1500");
  assert.equal(field(h.uploads()[1]!, "chunk_end_ms"), "26500");
  assert.equal(field(h.uploads()[1]!, "overlap_ms"), "1500");
  await h.session.stop();
  assert.equal(h.clock.timers.size, 0);
});

test("overlap contains exactly the last 4000 ms; timestamps describe only new PCM", async () => {
  const h = harness();
  await h.session.start();
  h.feed(25000, 0.15);
  await settle();
  h.feed(25000, 0.35);
  const [first, second] = h.uploads();
  assert.ok(first && second);
  const a = await wav(first);
  const b = await wav(second);
  assert.equal(a.getUint32(40, true), 25 * RATE * 2);
  assert.equal(b.getUint32(40, true), 29 * RATE * 2);
  assert.equal(field(first, "overlap_ms"), "0");
  assert.equal(field(second, "overlap_ms"), "4000");
  assert.equal(field(second, "chunk_start_ms"), "25000");
  assert.equal(field(second, "chunk_end_ms"), "50000");
  assert.deepEqual(new Uint8Array(b.buffer, 44, 4 * RATE * 2),
    new Uint8Array(a.buffer, a.byteLength - 4 * RATE * 2));
  await h.session.stop();
});

test("uploads stay sequential and overlay data comes from daemon responses", async () => {
  const h = harness();
  const requests: ReturnType<typeof deferred<Response>>[] = [];
  h.respond((call) => {
    if (!call.url.endsWith("/transcribe")) return Promise.resolve(json({ meeting_id: "meeting-1" }));
    const response = deferred<Response>();
    requests.push(response);
    return response.promise;
  });
  await h.session.start();
  h.feed(75000);
  assert.equal(requests.length, 1);
  assert.equal(h.session.snapshot().utterances, 0);
  requests[0]!.resolve(transcript(31, 4, "tail segment"));
  await settle();
  assert.equal(requests.length, 2);
  assert.equal(h.session.snapshot().utterances, 31);
  assert.equal(h.session.snapshot().speakers, 4);
  assert.equal(h.session.snapshot().latestText, "tail segment");
  requests[1]!.resolve(json({ text: "speakerless", diarized: false, meeting: { utterances: 32, speakers: 4 } }));
  await settle();
  assert.equal(h.session.snapshot().speakers, null);
  assert.equal(h.session.snapshot().diarized, false);
  assert.equal(h.session.snapshot().latestText, "speakerless");
  requests[2]!.resolve(json({ text: "old daemon", diarized: true, meeting: { utterances: 33, speakers: 9 } }));
  await settle();
  assert.equal(h.session.snapshot().speakers, null);
  assert.equal(h.session.snapshot().diarized, false);
  await h.session.stop();
});

test("pause seals pending speech, releases tracks, freezes elapsed and clears overlap on resume", async () => {
  const h = harness();
  await h.session.start();
  h.feed(1000);
  h.session.pause();
  assert.equal(h.tracks[0]!.stops, 1);
  assert.equal(h.session.snapshot().state, "paused");
  assert.equal(h.uploads().length, 1);
  assert.equal(h.session.snapshot().elapsedMs, 1000);
  h.clock.advance(9000);
  assert.equal(h.session.snapshot().elapsedMs, 1000);
  await h.session.resume();
  assert.equal(h.tracks.length, 2);
  h.feed(500);
  h.session.pause();
  await settle();
  assert.equal(field(h.uploads()[1]!, "overlap_ms"), "0");
  assert.equal(field(h.uploads()[1]!, "chunk_start_ms"), "1000");
  assert.equal(field(h.uploads()[1]!, "chunk_end_ms"), "1500");
  assert.equal(h.session.snapshot().elapsedMs, 1500);
  await h.session.stop();
  assert.equal(h.tracks[1]!.stops, 1);
});

for (const limit of ["chunks", "bytes"] as const) {
  test(limit + " saturation auto-pauses without losing or automatically resuming audio", async () => {
    const h = harness(limit === "chunks" ? { maxChunks: 2 } : { maxBytes: 25 * RATE * 2 + 100 });
    const pending: ReturnType<typeof deferred<Response>>[] = [];
    h.respond((call) => {
      if (!call.url.endsWith("/transcribe")) return Promise.resolve(json({ meeting_id: "meeting-1" }));
      const response = deferred<Response>();
      pending.push(response);
      return response.promise;
    });
    await h.session.start();
    h.feed(50000);
    assert.equal(h.session.snapshot().state, "saturated");
    assert.equal(h.session.snapshot().error, "queue_saturated");
    assert.equal(h.tracks[0]!.stops, 1);
    h.feed(25000);
    assert.equal(h.uploads().length, 1);
    pending[0]!.resolve(transcript());
    await settle();
    if (limit === "chunks") {
      assert.equal(pending.length, 2);
      pending[1]!.resolve(transcript());
      await settle();
    }
    assert.equal(h.session.snapshot().state, "saturated");
    const resume = h.session.resume();
    await settle();
    if (limit === "bytes") {
      assert.equal(pending.length, 2, "the byte-rejected chunk is uploaded on explicit resume");
      pending[1]!.resolve(transcript());
    }
    await resume;
    assert.equal(h.uploads().length, 2);
    assert.equal(h.session.snapshot().state, "active");
    assert.equal(h.tracks.length, 2);
    h.feed(500);
    const stop = h.session.stop();
    await settle();
    assert.equal(field(h.uploads()[2]!, "overlap_ms"), "0");
    pending[2]!.resolve(transcript());
    await stop;
  });
}

test("normal stop flushes remaining audio before stopping the daemon", async () => {
  const h = harness();
  const upload = deferred<Response>();
  h.respond((call) => call.url.endsWith("/transcribe") ? upload.promise : Promise.resolve(json({ meeting_id: "meeting-1" })));
  await h.session.start();
  h.feed(600);
  const stop = h.session.stop();
  assert.equal(h.tracks[0]!.stops, 1);
  assert.equal(h.uploads().length, 1);
  assert.equal(h.calls.filter((c) => c.url.endsWith("/stop")).length, 0);
  upload.resolve(transcript());
  await stop;
  const final = h.calls.at(-1)!;
  assert.ok(final.url.endsWith("/stop"));
  assert.deepEqual(JSON.parse(String(final.init.body)), { meeting_id: "meeting-1" });
  assert.equal(h.session.snapshot().state, "ended");
  assert.equal(h.clock.timers.size, 0);
  assert.equal(h.visibility.listeners.size, 0);
});

test("pagehide aborts a stalled upload and sends unload stop using keepalive without waiting", async () => {
  const h = harness();
  const upload = deferred<Response>();
  const stop = deferred<Response>();
  h.respond((call) => call.url.endsWith("/transcribe") ? upload.promise :
    call.url.endsWith("/stop") ? stop.promise : Promise.resolve(json({ meeting_id: "meeting-1" })));
  await h.session.start();
  h.feed(25000);
  h.feed(700);
  h.session.pagehide();
  assert.equal(h.tracks[0]!.stops, 1);
  assert.equal(h.uploads()[0]!.init.signal?.aborted, true);
  assert.equal(h.uploads().length, 1);
  assert.equal(h.calls.at(-1)!.init.keepalive, true);
  assert.deepEqual(JSON.parse(String(h.calls.at(-1)!.init.body)), { meeting_id: "meeting-1", reason: "unload" });
  assert.equal(h.session.snapshot().state, "ended");
  assert.equal(h.clock.timers.size, 0);
  assert.equal(h.visibility.listeners.size, 0);
  upload.resolve(transcript(99));
  stop.resolve(json({ ok: true }));
  await settle();
  assert.equal(h.session.snapshot().utterances, 0, "late upload cannot revive an unloaded session");
});

test("keepalive runs every five minutes while paused; timers never generate capture heartbeats", async () => {
  const h = harness();
  await h.session.start();
  h.feed(100);
  h.session.pause();
  const heartbeats = h.heartbeat();
  h.clock.advance(MEETING_KEEPALIVE_MS - 101);
  assert.equal(h.calls.filter((c) => c.url.endsWith("/keepalive")).length, 0);
  h.clock.advance(1);
  await settle();
  assert.equal(h.calls.filter((c) => c.url.endsWith("/keepalive")).length, 1);
  h.clock.advance(MEETING_KEEPALIVE_MS);
  await settle();
  assert.equal(h.calls.filter((c) => c.url.endsWith("/keepalive")).length, 2);
  assert.equal(h.heartbeat(), heartbeats);
  assert.equal(h.session.snapshot().state, "paused");
  await h.session.stop();
  h.clock.advance(MEETING_KEEPALIVE_MS);
  assert.equal(h.calls.filter((c) => c.url.endsWith("/keepalive")).length, 2);
});

for (const route of ["transcribe", "keepalive", "stop"]) {
  test("410 from " + route + " ends the meeting elsewhere and never restarts capture", async () => {
    const h = harness();
    h.respond((call) => Promise.resolve(call.url.endsWith("/" + route) ?
      json({ error: "meeting_ended" }, 410) : call.url.endsWith("/start") ?
        json({ meeting_id: "meeting-1" }) : transcript()));
    await h.session.start();
    if (route === "transcribe") { h.feed(25000); await settle(); }
    if (route === "keepalive") { h.clock.advance(MEETING_KEEPALIVE_MS); await settle(); }
    if (route === "stop") await assert.rejects(h.session.stop(), /ended-elsewhere/);
    assert.equal(h.session.snapshot().state, "ended");
    assert.equal(h.session.snapshot().error, "ended-elsewhere");
    assert.equal(h.tracks[0]!.stops, 1);
    assert.equal(h.clock.timers.size, 0);
    assert.equal(h.visibility.listeners.size, 0);
    await h.session.resume();
    await h.session.start();
    assert.equal(h.tracks.length, 1);
  });
}

test("hide suspends elapsed display ticks while capture and PCM heartbeats continue; show recomputes elapsed", async () => {
  const h = harness();
  await h.session.start();
  h.feed(2000);
  assert.equal(h.session.snapshot().elapsedMs, 2000);
  const before = h.heartbeat();
  h.visibility.set(true);
  assert.equal(h.clock.timers.size, 1, "only the five-minute keepalive remains");
  h.feed(10000);
  assert.equal(h.session.snapshot().elapsedMs, 2000);
  assert.equal(h.tracks[0]!.stops, 0);
  assert.ok(h.heartbeat() > before);
  h.visibility.set(false);
  assert.equal(h.session.snapshot().elapsedMs, 12000);
  assert.equal(h.clock.timers.size, 2);
  h.feed(1000);
  assert.equal(h.session.snapshot().elapsedMs, 13000);
  await h.session.stop();
  const count = h.snapshots.length;
  h.clock.advance(600000);
  h.visibility.set(true);
  assert.equal(h.snapshots.length, count);
});

for (const [status, code] of [[404, "unavailable"], [422, "meeting_target_unavailable"], [409, "meeting_active"]] as const) {
  test("start status " + status + " surfaces " + code + " and releases the microphone", async () => {
    const h = harness();
    h.respond(() => Promise.resolve(json({ error: status === 404 ? "not_found" : code }, status)));
    await assert.rejects(h.session.start(), new RegExp(code));
    assert.equal(h.session.snapshot().state, "error");
    assert.equal(h.session.snapshot().error, code);
    assert.equal(h.tracks[0]!.stops, 1);
    assert.equal(h.clock.timers.size, 0);
  });
}

test("secure-origin gating applies again on resume", async () => {
  let admitted = false;
  const h = harness({ canCapture: () => admitted });
  await assert.rejects(h.session.start(), /mic_unavailable/);
  assert.equal(h.tracks.length, 0);
  const a = harness({ canCapture: () => admitted });
  admitted = true;
  await a.session.start();
  a.session.pause();
  admitted = false;
  await assert.rejects(a.session.resume(), /mic_unavailable/);
  assert.equal(a.tracks.length, 1);
  await a.session.stop();
});

test("an upload failure preserves the chunk and resumes only on explicit retry", async () => {
  const h = harness();
  let attempts = 0;
  h.respond((call) => {
    if (!call.url.endsWith("/transcribe")) return Promise.resolve(json({ meeting_id: "meeting-1" }));
    attempts++;
    return Promise.resolve(attempts === 1 ? json({ error: "upstream_timeout" }, 504) : transcript());
  });
  await h.session.start();
  h.feed(25000);
  await settle();
  assert.equal(h.session.snapshot().state, "error");
  assert.equal(h.session.snapshot().error, "upstream_timeout");
  assert.equal(h.tracks[0]!.stops, 1);
  await h.session.resume();
  assert.equal(attempts, 2);
  assert.equal(field(h.uploads()[0]!, "chunk_start_ms"), field(h.uploads()[1]!, "chunk_start_ms"));
  assert.equal(h.session.snapshot().state, "active");
  await h.session.stop();
});

test("stop during microphone acquisition releases a late stream without starting a meeting", async () => {
  const acquired = deferred<MediaStream>();
  let stops = 0;
  const h = harness({ mediaDevices: { getUserMedia: () => acquired.promise } });
  const start = h.session.start();
  await h.session.stop();
  acquired.resolve({ getTracks: () => [{ stop() { stops++; } }] } as unknown as MediaStream);
  await start;
  assert.equal(stops, 1);
  assert.equal(h.calls.length, 0);
  assert.equal(h.session.snapshot().state, "ended");
});

test("stop during start HTTP cleans the late daemon reservation", async () => {
  const response = deferred<Response>();
  const h = harness();
  h.respond((call) => call.url.endsWith("/start") ? response.promise : Promise.resolve(json({ ok: true })));
  const start = h.session.start();
  await settle();
  await h.session.stop();
  response.resolve(json({ meeting_id: "late-id" }));
  await start;
  assert.equal(h.tracks[0]!.stops, 1);
  assert.deepEqual(JSON.parse(String(h.calls.at(-1)!.init.body)), { meeting_id: "late-id" });
  assert.equal(h.session.snapshot().state, "ended");
  assert.equal(h.clock.timers.size, 0);
});


test("partial 1024-sample worklet frames never overshoot the 25 s cap at common sample rates", async () => {
  for (const rate of [16000, 22050, 44100, 48000]) {
    const h = harness();
    await h.session.start();
    let delivered = 0;
    while (h.uploads().length === 0) {
      const samples = new Float32Array(1024);
      for (let i = 0; i < samples.length; i++) samples[i] = 0.2 * Math.sin(2 * Math.PI * 1000 * (delivered + i) / rate);
      delivered += samples.length;
      h.frame(samples, rate);
    }
    const call = h.uploads()[0]!;
    const audio = await wav(call);
    const seconds = audio.getUint32(40, true) / 2 / rate;
    assert.ok(seconds <= 25, rate + ": " + seconds);
    assert.ok(seconds > 24.98);
    assert.ok(Math.abs(Number(field(call, "chunk_end_ms")) - seconds * 1000) < 1e-8);
    await h.session.stop();
  }
});

test("saturation preserves every sample in a worklet frame straddling a seal", async () => {
  for (const limit of ["chunks", "bytes"] as const) {
    const h = harness(limit === "chunks" ? { maxChunks: 1 } : { maxBytes: 25 * RATE * 2 + 100 });
    const first = deferred<Response>();
    let requests = 0;
    h.respond((call) => {
      if (!call.url.endsWith("/transcribe")) return Promise.resolve(json({ meeting_id: "meeting-1" }));
      return ++requests === 1 ? first.promise : Promise.resolve(transcript());
    });
    await h.session.start();
    let delivered = 0;
    while (h.session.snapshot().state === "active") {
      const samples = new Float32Array(1024);
      for (let i = 0; i < samples.length; i++) samples[i] = 0.2 * Math.sin(2 * Math.PI * 1000 * (delivered + i) / RATE);
      delivered += samples.length;
      h.clock.advance(samples.length * 1000 / RATE);
      h.frame(samples, RATE);
    }
    assert.equal(h.session.snapshot().state, "saturated");
    const resume = h.session.resume();
    first.resolve(transcript());
    await resume;
    let uploaded = 0;
    for (const call of h.uploads()) {
      const audio = await wav(call);
      uploaded += audio.getUint32(40, true) / 2 - Number(field(call, "overlap_ms")) * RATE / 1000;
    }
    assert.equal(uploaded, delivered, limit + " saturation must preserve the final delivered frame");
    await h.session.stop();
  }
});

for (const unload of [false, true]) {
  test("A Stop -> B Start -> A late 410 ignores retired keepalive" + (unload ? " on unload" : ""), async () => {
    const a = harness();
    const response = deferred<Response>();
    a.respond((call) => call.url.endsWith("/keepalive") ? response.promise :
      Promise.resolve(json(call.url.endsWith("/start") ? { meeting_id: "meeting-A" } : { ok: true })));
    await a.session.start();
    a.clock.advance(MEETING_KEEPALIVE_MS);
    const request = a.calls.find((call) => call.url.endsWith("/keepalive"))!;
    assert.equal(request.init.signal?.aborted, false);
    if (unload) a.session.pagehide();
    else await a.session.stop();
    assert.equal(request.init.signal?.aborted, true);
    const b = harness();
    await b.session.start();
    const snapshots = a.snapshots.length;
    response.resolve(json({ error: "meeting_ended" }, 410));
    await settle();
    assert.equal(a.snapshots.length, snapshots, "a retired response must publish no snapshots");
    assert.equal(a.session.snapshot().state, "ended");
    assert.equal(a.session.snapshot().error, null);
    assert.equal(b.session.snapshot().state, "active");
    assert.equal(b.tracks[0]!.stops, 0);
    await b.session.stop();
  });
}

test("failed Stop retains keepalive when the user resumes", async () => {
  const h = harness();
  let refused = true;
  h.respond((call) => Promise.resolve(
    call.url.endsWith("/start") ? json({ meeting_id: "meeting-1" }) :
      call.url.endsWith("/stop") && refused ? json({ error: "upstream_error" }, 502) : json({ ok: true })));
  await h.session.start();
  await assert.rejects(h.session.stop(), /upstream_error/);
  await h.session.resume();
  assert.equal(h.session.snapshot().state, "active");
  h.clock.advance(MEETING_KEEPALIVE_MS);
  await settle();
  assert.equal(h.calls.filter((call) => call.url.endsWith("/keepalive")).length, 1);
  refused = false;
  await h.session.stop();
});

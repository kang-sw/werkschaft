import assert from "node:assert/strict";
import { test } from "node:test";
import type { TestContext } from "node:test";
import encodeQR from "qr";
import { createHash } from "node:crypto";

import { decodeQRFromImageBlob, decodeQRFromRGBA, startCameraQRScanner } from "./qr.ts";

const uri = "ws-pair://v1?relay=https%3A%2F%2Frelay.example&host=host-vector&pk=hSDwCYkwp1R0i33ctD73Wg2_Og0mOBr066SpjqqbTmo&code=pair-vector-code&name=Work+PC";
function qrImage(value = uri, scale = 4, themed = false): { width: number; height: number; data: Uint8ClampedArray } {
  const matrix = encodeQR(value, "raw", { scale, border: 4, ecc: "low" });
  const width = matrix[0]!.length, height = matrix.length;
  const data = new Uint8ClampedArray(width * height * 4);
  for (let y = 0; y < height; y++) for (let x = 0; x < width; x++) {
    const color = matrix[y]![x] ? themed ? [20, 21, 24] : [0, 0, 0] : themed ? [231, 231, 228] : [255, 255, 255];
    data.set([...color, 255], (y * width + x) * 4);
  }
  return { width, height, data };
}

function replaceGlobal(t: TestContext, name: string, value: unknown): void {
  const old = Object.getOwnPropertyDescriptor(globalThis, name);
  Object.defineProperty(globalThis, name, { configurable: true, writable: true, value });
  t.after(() => {
    if (old) Object.defineProperty(globalThis, name, old);
    else Reflect.deleteProperty(globalThis, name);
  });
}

class FakeTrack extends EventTarget {
  stops = 0;
  stop(): void { this.stops++; }
}
class FakeVideo extends EventTarget {
  srcObject: unknown = null;
  readyState = 2;
  videoWidth = 0;
  videoHeight = 0;
  muted = false;
  playsInline = false;
  pauses = 0;
  playError: Error | undefined;
  nextFrame = 0;
  frames = new Map<number, VideoFrameRequestCallback>();
  async play(): Promise<void> { if (this.playError) throw this.playError; }
  pause(): void { this.pauses++; }
  requestVideoFrameCallback(callback: VideoFrameRequestCallback): number {
    const id = ++this.nextFrame;
    this.frames.set(id, callback);
    return id;
  }
  cancelVideoFrameCallback(id: number): void { this.frames.delete(id); }
  emitFrame(): void {
    const next = this.frames.entries().next().value as [number, VideoFrameRequestCallback] | undefined;
    assert.ok(next, "one camera frame is scheduled");
    this.frames.delete(next[0]);
    next[1](0, {} as VideoFrameCallbackMetadata);
  }
}

function browser(t: TestContext, image = qrImage()) {
  const documentMock = Object.assign(new EventTarget(), {
    hidden: false,
    createElement: (_tag: string) => ({ width: 0, height: 0, getContext: () => context }),
  });
  let draws = 0;
  let readError: Error | undefined;
  const canvasOperations: string[] = [];
  const context = {
    fillStyle: "",
    fillRect: (x: number, y: number, width: number, height: number) => { canvasOperations.push(`fill ${context.fillStyle} ${x},${y},${width},${height}`); },
    drawImage: () => { draws++; canvasOperations.push("draw"); },
    getImageData: () => { if (readError) throw readError; return image; },
  };
  const track = new FakeTrack();
  const secondTrack = new FakeTrack();
  const stream = { getTracks: () => [track, secondTrack] };
  const mediaDevices = { getUserMedia: async (_constraints: MediaStreamConstraints) => stream };
  const video = new FakeVideo();
  video.videoWidth = image.width;
  video.videoHeight = image.height;
  replaceGlobal(t, "document", documentMock);
  replaceGlobal(t, "navigator", { mediaDevices });
  return {
    video, element: video as unknown as HTMLVideoElement, track, secondTrack, stream, mediaDevices, documentMock,
    draws: () => draws, canvasOperations,
    failRead: () => { readError = new Error("Canvas read failed"); },
  };
}

test("real generated QR matrices roundtrip through the bundled decoder", () => {
  for (const value of [uri, "Hello 세계", "ws-chat-snapshot-v1:example"]) {
    const image = qrImage(value);
    assert.equal(decodeQRFromRGBA(image.data, image.width, image.height), value);
    assert.equal(decodeQRFromRGBA(new Uint8Array(image.data), image.width, image.height), value);
  }
  assert.equal(decodeQRFromRGBA(new Uint8ClampedArray(100 * 100 * 4).fill(255), 100, 100), null);
  for (const [width, height, length] of [[0, 1, 0], [1.5, 1, 4], [2, 2, 4], [5000, 5000, 0]]) {
    assert.throws(() => decodeQRFromRGBA(new Uint8Array(length!), width!, height!));
  }
});

test("dense pairing symbols with themed Go QR colors decode at integer scales without finder misses", () => {
  // Deterministic dense byte-mode symbols vary data around finder-like patterns.
  // The retired decoder occasionally stopped before the true bottom-left finder.
  for (let index = 0; index < 64; index++) {
    const key = createHash("sha256").update(`dense-key-${index}`).digest("base64url");
    const code = createHash("sha256").update(`dense-code-${index}`).digest("base64url");
    const value = "ws-pair://v1?" + new URLSearchParams({ relay: "https://relay-acceptance.example/remote", host: `host-${code.slice(0, 16)}`,
      pk: key, code, name: `작업 PC ${index}` });
    for (const scale of [5, 8]) {
      const image = qrImage(value, scale, true);
      assert.equal(decodeQRFromRGBA(image.data, image.width, image.height), value, `dense symbol ${index} at scale ${scale}`);
    }
  }
});

test("image bitmap decoding releases the bitmap on success and failure", async (t) => {
  const image = qrImage();
  const env = browser(t, image);
  let closes = 0;
  replaceGlobal(t, "createImageBitmap", async () => ({ width: image.width, height: image.height, close: () => { closes++; } }));
  assert.equal(await decodeQRFromImageBlob(new Blob(["fixture"])), uri);
  assert.equal(closes, 1);
  assert.deepEqual(env.canvasOperations, [`fill #ffffff 0,0,${image.width},${image.height}`, "draw"], "transparent uploads composite onto a white quiet zone before decoding");
  env.failRead();
  await assert.rejects(decodeQRFromImageBlob(new Blob(["fixture"])), /Canvas read failed/);
  assert.equal(closes, 2);
});

test("image element fallback revokes its object URL", async (t) => {
  const image = qrImage();
  browser(t, image);
  replaceGlobal(t, "createImageBitmap", undefined);
  class FakeImage {
    naturalWidth = image.width;
    naturalHeight = image.height;
    onload: (() => void) | null = null;
    onerror: (() => void) | null = null;
    set src(_value: string) { queueMicrotask(() => this.onload?.()); }
  }
  replaceGlobal(t, "Image", FakeImage);
  t.mock.method(URL, "createObjectURL", () => "blob:qr-fixture");
  const revoke = t.mock.method(URL, "revokeObjectURL", () => undefined);
  assert.equal(await decodeQRFromImageBlob(new Blob(["fixture"])), uri);
  assert.equal(revoke.mock.callCount(), 1);
  assert.deepEqual(revoke.mock.calls[0]!.arguments, ["blob:qr-fixture"]);
});

test("camera scan delivers a real decoded QR once and stops every track and pending frame", async (t) => {
  const env = browser(t);
  const results: string[] = [];
  const stop = await startCameraQRScanner(env.element, (value) => results.push(value));
  t.after(stop);
  assert.equal(env.draws(), 0, "idle camera does no decoding before a frame arrives");
  assert.equal(env.video.frames.size, 1);
  assert.equal(env.video.srcObject, env.stream);
  assert.equal(env.video.muted, true);
  assert.equal(env.video.playsInline, true);
  env.video.emitFrame();
  assert.deepEqual(results, [uri]);
  assert.equal(env.draws(), 1);
  assert.equal(env.track.stops, 1);
  assert.equal(env.secondTrack.stops, 1);
  assert.equal(env.video.srcObject, null);
  assert.equal(env.video.frames.size, 0);
  stop();
  env.video.dispatchEvent(new Event("timeupdate"));
  assert.equal(env.draws(), 1);
  assert.equal(env.track.stops, 1);
});

test("camera stop cancels frames without idle polling and is idempotent", async (t) => {
  const env = browser(t);
  const stop = await startCameraQRScanner(env.element, () => assert.fail("stopped scanner cannot deliver"));
  stop();
  stop();
  assert.equal(env.video.frames.size, 0);
  assert.equal(env.track.stops, 1);
  assert.equal(env.video.pauses, 1);
  assert.equal(env.draws(), 0);
});

test("camera legacy fallback scans only timeupdate events and removes the listener on stop", async (t) => {
  const env = browser(t);
  Object.defineProperty(env.video, "requestVideoFrameCallback", { value: undefined });
  const results: string[] = [];
  const stop = await startCameraQRScanner(env.element, (value) => results.push(value));
  t.after(stop);
  assert.equal(env.video.frames.size, 0);
  assert.equal(env.draws(), 0);
  env.video.dispatchEvent(new Event("timeupdate"));
  assert.deepEqual(results, [uri]);
  assert.equal(env.track.stops, 1);
  env.video.dispatchEvent(new Event("timeupdate"));
  assert.equal(env.draws(), 1);
});

test("aborting or hiding a camera scanner releases capture and cancels its callback", async (t) => {
  for (const reason of ["abort", "hidden"] as const) {
    await t.test(reason, async (t) => {
      const env = browser(t);
      const controller = new AbortController();
      const stop = await startCameraQRScanner(env.element, () => assert.fail("stopped scanner cannot deliver"), { signal: controller.signal });
      t.after(stop);
      if (reason === "abort") controller.abort();
      else {
        env.documentMock.hidden = true;
        env.documentMock.dispatchEvent(new Event("visibilitychange"));
      }
      assert.equal(env.track.stops, 1);
      assert.equal(env.secondTrack.stops, 1);
      assert.equal(env.video.frames.size, 0);
      assert.equal(env.video.srcObject, null);
    });
  }
});

test("abort during camera permission request releases the subsequently granted tracks", async (t) => {
  const env = browser(t);
  const controller = new AbortController();
  let grant!: (stream: typeof env.stream) => void;
  env.mediaDevices.getUserMedia = () => new Promise((resolve) => { grant = resolve; });
  const started = startCameraQRScanner(env.element, () => assert.fail("aborted scanner cannot deliver"), { signal: controller.signal });
  controller.abort();
  grant(env.stream);
  const stop = await started;
  stop();
  assert.equal(env.track.stops, 1);
  assert.equal(env.secondTrack.stops, 1);
  assert.equal(env.video.frames.size, 0);
  assert.equal(env.video.srcObject, null);
});

test("camera decode, track end and playback failures release all tracks", async (t) => {
  for (const reason of ["decode", "ended", "play"] as const) {
    await t.test(reason, async (t) => {
      const env = browser(t);
      if (reason === "play") {
        env.video.playError = new Error("Playback denied");
        await assert.rejects(startCameraQRScanner(env.element, () => undefined), /Playback denied/);
      } else {
        const errors: unknown[] = [];
        const stop = await startCameraQRScanner(env.element, () => assert.fail("failed scanner cannot deliver"), { onError: (error) => errors.push(error) });
        t.after(stop);
        if (reason === "decode") { env.failRead(); env.video.emitFrame(); }
        else env.track.dispatchEvent(new Event("ended"));
        assert.equal(errors.length, 1);
      }
      assert.equal(env.track.stops, 1);
      assert.equal(env.secondTrack.stops, 1);
      assert.equal(env.video.srcObject, null);
      assert.equal(env.video.frames.size, 0);
    });
  }
});

import { test } from "node:test";
import assert from "node:assert/strict";
import { studioImageViewer } from "./image-viewer.ts";

test("Studio opens and acknowledges only its current same-origin chat frame", () => {
  const messages: unknown[] = [], images: unknown[] = [];
  const frame = { postMessage: (...args: unknown[]) => messages.push(args) } as unknown as Window;
  const viewer = { open: (image: unknown) => { images.push(image); return true; } };
  const data = { wsImageViewer: "open", requestId: 3, image: { src: "/test.png" } };
  const event = (origin: string, source: Window) => ({ origin, source, data }) as MessageEvent;
  assert.equal(studioImageViewer(event("https://evil.test", frame), frame, "https://studio.test", viewer), false);
  assert.equal(studioImageViewer(event("https://studio.test", {} as Window), frame, "https://studio.test", viewer), false);
  assert.equal(images.length, 0);
  assert.equal(studioImageViewer(event("https://studio.test", frame), frame, "https://studio.test", viewer), true);
  assert.deepEqual(images, [data.image]);
  assert.deepEqual(messages, [[{ wsImageViewer: "ack", requestId: 3 }, "https://studio.test"]]);
  messages.length = 0;
  studioImageViewer(event("https://studio.test", frame), frame, "https://studio.test", undefined);
  assert.equal(messages.length, 0);
});

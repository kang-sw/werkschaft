// Opaque-origin bridge of the companion state-machine sandbox.
//
// The daemon inlines this module (under a CSP nonce) into the page it serves
// at /companion/state-machine-sandbox; the host frames that page with
// sandbox="allow-scripts" and never allow-same-origin, so this document and
// every Worker it starts run at origin "null". Per "init" the bridge starts a
// fresh blob: Worker from the bundled bootstrap text (see
// lib/companion-state-machine/worker-main.ts) and then relays messages
// verbatim: host -> Worker for the active generation, Worker -> host for
// known reply types.
//
// The Worker is classic, not type "module": Chromium refuses to start a
// module Worker from an opaque-origin document (its CORS-mode script fetch
// fails at origin "null"), while a classic Worker's dynamic import() of a
// blob: URL it created itself loads. The bootstrap is therefore bundled as an
// IIFE and imports the pack script with import().
//
// Messages go to the parent with targetOrigin "*". An opaque-origin document
// cannot name the dashboard's origin (and the page sends no referrer), and
// the only window it talks to is its own embedder. What it sends is the
// Worker's replies: allowlisted ctx/event data the host itself posted, and
// script output the host validates. The host, not the bridge, authenticates:
// it accepts a message only when event.source is this frame's window and the
// generation and seq match a call it is waiting for.

import WORKER_SOURCE from "worker-source:./lib/companion-state-machine/worker-main.ts";
import type { BridgeToHost, HostToBridge } from "./lib/companion-state-machine/types.ts";

const REPLY_TYPES = new Set(["booted", "ready", "result", "update-result", "alive", "probe"]);

let worker: Worker | null = null;
let workerUrl = "";
let generationId = 0;

function reply(message: BridgeToHost): void {
  parent.postMessage(message, "*");
}

function stop(): void {
  worker?.terminate();
  worker = null;
  if (workerUrl) URL.revokeObjectURL(workerUrl);
  workerUrl = "";
}

function start(message: Extract<HostToBridge, { type: "init" }>): void {
  stop();
  generationId = message.generationId;
  const generation = generationId;
  let current: Worker;
  try {
    workerUrl = URL.createObjectURL(new Blob([WORKER_SOURCE], { type: "text/javascript" }));
    current = new Worker(workerUrl, { type: "classic", name: "companion-state-machine" });
  } catch (err) {
    reply({ type: "ready", generationId: generation, ok: false, error: "the sandbox Worker could not start: " + String(err), durationMs: 0 });
    return;
  }
  worker = current;
  current.onmessage = event => {
    const data = event.data as BridgeToHost | null;
    if (worker !== current || !data || typeof data !== "object" || !REPLY_TYPES.has(data.type)) return;
    reply(data);
  };
  current.onerror = event => {
    event.preventDefault();
    if (worker !== current) return;
    // An uncaught error outside a handler call (a failed bootstrap load, or a
    // script's deferred throw). During init the host reads it as a failed
    // load; afterwards it drops a second "ready".
    reply({ type: "ready", generationId: generation, ok: false, error: "the sandbox Worker failed: " + (event.message || "error"), durationMs: 0 });
  };
  current.postMessage(message);
}

addEventListener("message", (event: MessageEvent) => {
  if (event.source !== parent) return;
  const message = event.data as HostToBridge | null;
  if (!message || typeof message !== "object" || typeof message.generationId !== "number") return;
  switch (message.type) {
    case "init":
      start(message);
      return;
    case "dispose":
      if (message.generationId === generationId) stop();
      return;
    case "event":
    case "tick":
    case "update":
    case "probe":
      if (worker && message.generationId === generationId) worker.postMessage(message);
      return;
    default:
      return;
  }
});

// Hello: the listener is live, so the host may post "init" now.
reply({ type: "ready", generationId: 0, ok: true, durationMs: 0 });

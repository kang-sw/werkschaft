// Classic-script bridge for the conversation-motion core. build.mjs bundles
// this module as the IIFE global WsConvMotionCore
// (internal/wsdashboard/assets/generated/conv-motion-classic.mjs), which the
// dashboard script loads before dashboard-conv-motion.js. The DOM adapter
// drives the engine only through createPort's message API and re-exports
// the pure helpers under the WsConvMotion names. Without this bridge (a
// no-Node build) the adapter leaves the motion canvas static.
//
// createPort runs the engine in the document's persistent blob: worker
// (worker-main.ts, bundled here as text through `worker-source:`) when the
// canvas can be transferred, and on the main thread otherwise; see
// worker-port.ts for the lifecycle and the fallback ladder.
import WORKER_SOURCE from "worker-source:./worker-main.ts";
import type { ConvMotionOutbound } from "./protocol.ts";
import { createConvMotionPort, type ConvMotionHostPort, type ConvMotionPortHost } from "./worker-port.ts";

export * from "./classic-api.ts";

export function createPort(
  canvas: HTMLCanvasElement | null,
  host: ConvMotionPortHost | null | undefined,
  onMessage: ((msg: ConvMotionOutbound) => void) | null | undefined,
): ConvMotionHostPort {
  const h: ConvMotionPortHost = host || {};
  return createConvMotionPort(canvas, h.workerSource !== undefined ? h : { ...h, workerSource: WORKER_SOURCE }, onMessage);
}

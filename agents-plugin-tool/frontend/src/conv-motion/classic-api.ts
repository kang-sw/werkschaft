// The WsConvMotionCore surface without the bundled worker bootstrap. classic.ts
// (the build entry) re-exports all of it and adds createPort, which needs the
// `worker-source:` text that only the build can resolve; node:test suites
// import this module instead (the adapter then uses createLocalPort).
export { createLocalConvMotionPort as createLocalPort } from "./local-port.ts";
export { shutdownConvMotionWorker as shutdownWorker } from "./worker-port.ts";
export {
  BFLY_FORE, BFLY_HIND, BUTTERFLY_DUR, BUTTERFLY_LAND, BUTTERFLY_MAX, DEFAULT_STALE_MS, MOTION_REGISTRY, PALETTES,
  SPAWN_MOTIONS, SPAWN_RING_MAX, STEP_FPS, butterflyBeat, butterflyFlight, butterflyGap, butterflyPath, butterflyPoint,
  butterflyTime, butterflyWingFlap, classifyTool, evalHermite2D, flutterPoint, isToolInk, shuffleMotionBag,
} from "./core.ts";
export { CONV_MOTION_INBOUND_TYPES, CONV_MOTION_OUTBOUND_TYPES, CONV_MOTION_PROTOCOL_VERSION } from "./protocol.ts";

/** Bridge contract version the classic adapter checks before using the bridge. */
export const version = 1;

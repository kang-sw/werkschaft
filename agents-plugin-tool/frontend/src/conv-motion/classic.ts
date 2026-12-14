// Classic-script bridge for the conversation-motion core. build.mjs bundles
// this module as the IIFE global WsConvMotionCore
// (internal/wsdashboard/assets/generated/conv-motion-classic.mjs), which the
// dashboard script loads before dashboard-conv-motion.js. The DOM adapter
// drives the engine only through createLocalPort's message API and re-exports
// the pure helpers under the WsConvMotion names. Without this bridge (a
// no-Node build) the adapter leaves the motion canvas static.
export { createLocalConvMotionPort as createLocalPort } from "./local-port.ts";
export {
  BFLY_FORE, BFLY_HIND, BUTTERFLY_DUR, BUTTERFLY_LAND, BUTTERFLY_MAX, DEFAULT_STALE_MS, MOTION_REGISTRY, PALETTES,
  SPAWN_MOTIONS, SPAWN_RING_MAX, STEP_FPS, butterflyBeat, butterflyFlight, butterflyGap, butterflyPath, butterflyPoint,
  butterflyTime, butterflyWingFlap, classifyTool, evalHermite2D, flutterPoint, isToolInk, shuffleMotionBag,
} from "./core.ts";
export { CONV_MOTION_INBOUND_TYPES, CONV_MOTION_OUTBOUND_TYPES, CONV_MOTION_PROTOCOL_VERSION } from "./protocol.ts";

/** Bridge contract version the classic adapter checks before using the bridge. */
export const version = 1;

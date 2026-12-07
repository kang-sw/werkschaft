import {
  MINI_FRAME_KINDS,
  MINI_FRAME_PROTOCOL,
  createMiniFrameBridge,
  handleCommandModalEscape,
  isMiniFrameVisible,
  isValidMiniRid,
  miniFrameURL,
  parseMiniFrameMessage,
  validateMiniFrameEvent,
} from "./lib/mini-frame-bridge.ts";

export * from "./lib/mini-frame-bridge.ts";

export type MiniFrameBridgeAPI = {
  MINI_FRAME_PROTOCOL: typeof MINI_FRAME_PROTOCOL;
  MINI_FRAME_KINDS: typeof MINI_FRAME_KINDS;
  isValidMiniRid: typeof isValidMiniRid;
  miniFrameURL: typeof miniFrameURL;
  parseMiniFrameMessage: typeof parseMiniFrameMessage;
  validateMiniFrameEvent: typeof validateMiniFrameEvent;
  handleCommandModalEscape: typeof handleCommandModalEscape;
  isMiniFrameVisible: typeof isMiniFrameVisible;
  createMiniFrameBridge: typeof createMiniFrameBridge;
};

declare global {
  interface Window {
    WsMiniFrameBridge?: MiniFrameBridgeAPI;
  }
}

const api: MiniFrameBridgeAPI = {
  MINI_FRAME_PROTOCOL,
  MINI_FRAME_KINDS,
  isValidMiniRid,
  miniFrameURL,
  parseMiniFrameMessage,
  validateMiniFrameEvent,
  handleCommandModalEscape,
  isMiniFrameVisible,
  createMiniFrameBridge,
};

if (typeof window !== "undefined") {
  window.WsMiniFrameBridge = api;
}

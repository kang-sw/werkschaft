import {
  MINI_FRAME_CM_THEMES,
  MINI_FRAME_CONTROL_KINDS,
  MINI_FRAME_KINDS,
  MINI_FRAME_PROTOCOL,
  MINI_FRAME_THEMES,
  createMiniFrameBridge,
  handleCommandModalEscape,
  isMiniFrameVisible,
  isValidMiniRid,
  miniFrameURL,
  parseMiniFrameControl,
  parseMiniFrameMessage,
  validateMiniFrameControlEvent,
  validateMiniFrameEvent,
} from "./lib/mini-frame-bridge.ts";

export * from "./lib/mini-frame-bridge.ts";

export type MiniFrameBridgeAPI = {
  MINI_FRAME_PROTOCOL: typeof MINI_FRAME_PROTOCOL;
  MINI_FRAME_KINDS: typeof MINI_FRAME_KINDS;
  MINI_FRAME_CONTROL_KINDS: typeof MINI_FRAME_CONTROL_KINDS;
  MINI_FRAME_THEMES: typeof MINI_FRAME_THEMES;
  MINI_FRAME_CM_THEMES: typeof MINI_FRAME_CM_THEMES;
  isValidMiniRid: typeof isValidMiniRid;
  miniFrameURL: typeof miniFrameURL;
  parseMiniFrameMessage: typeof parseMiniFrameMessage;
  validateMiniFrameEvent: typeof validateMiniFrameEvent;
  parseMiniFrameControl: typeof parseMiniFrameControl;
  validateMiniFrameControlEvent: typeof validateMiniFrameControlEvent;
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
  MINI_FRAME_CONTROL_KINDS,
  MINI_FRAME_THEMES,
  MINI_FRAME_CM_THEMES,
  isValidMiniRid,
  miniFrameURL,
  parseMiniFrameMessage,
  validateMiniFrameEvent,
  parseMiniFrameControl,
  validateMiniFrameControlEvent,
  handleCommandModalEscape,
  isMiniFrameVisible,
  createMiniFrameBridge,
};

if (typeof window !== "undefined") {
  window.WsMiniFrameBridge = api;
}

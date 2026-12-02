export * from "./remote-chat/types.ts";
export * from "./remote-chat/crypto.ts";
export * from "./remote-chat/qr.ts";
export * from "./remote-chat/storage.ts";
export * from "./remote-chat/adapters.ts";
export * from "./remote-chat/broker.ts";

import type { MountedRemoteChat, MountOptions } from "./remote-chat/types.ts";

function mount(element: HTMLElement, options: MountOptions, mode: MountedRemoteChat["mode"]): MountedRemoteChat {
  // The mount boundary holds the shared core until the shell view is attached.
  element.dataset.remoteChatMode = mode;
  return { element, broker: options.broker, mode, destroy() { delete element.dataset.remoteChatMode; } };
}

export function mountDesktopDrawer(element: HTMLElement, options: MountOptions): MountedRemoteChat {
  return mount(element, options, "desktop");
}

export function mountMobilePwa(element: HTMLElement, options: MountOptions): MountedRemoteChat {
  return mount(element, options, "mobile");
}

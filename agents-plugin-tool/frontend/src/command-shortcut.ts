import { installCommandShortcut, type CommandOwner } from "./lib/command-shortcut.ts";
export * from "./lib/command-shortcut.ts";
declare global {
  interface Window { WsCommandShortcut?: CommandOwner; WsCommandModalOwner?: CommandOwner }
}
if (typeof window !== "undefined") {
  const owner = window.WsCommandShortcut || installCommandShortcut(window);
  window.WsCommandShortcut = owner;
  window.WsCommandModalOwner = owner;
}

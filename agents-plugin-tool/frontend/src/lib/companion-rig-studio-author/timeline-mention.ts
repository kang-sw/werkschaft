import type { StudioBridge } from "./bridge.ts";
import { studioChatAvailable } from "./capture-controller.ts";
import { studioText } from "./inspector.ts";
import { canUseStudioShortcut } from "./shortcuts.ts";

interface RigStudioRuntime {
  getState(): { playTime?: unknown };
}

function mentionText(): string {
  const win = (globalThis as { window?: { WsRigStudio?: RigStudioRuntime } }).window;
  let playTime: unknown;
  try { playTime = win?.WsRigStudio?.getState().playTime; } catch { playTime = 0; }
  const seconds = typeof playTime === "number" && Number.isFinite(playTime) ? Math.max(0, playTime) : 0;
  return `[t ${seconds.toFixed(2)}s]`;
}

function copyMention(text: string): void {
  try {
    const writeText = globalThis.navigator?.clipboard?.writeText;
    if (typeof writeText === "function") void writeText.call(globalThis.navigator.clipboard, text).catch(() => {});
  } catch { /* Clipboard access is optional in restricted or insecure contexts. */ }
}

/** Handles the viewport-only C shortcut without ever moving focus into chat. */
export function createTimelineMentionHandler(S: StudioBridge, doc: Document = document) {
  return (event: KeyboardEvent): void => {
    if (event.code !== "KeyC" || event.isComposing || !canUseStudioShortcut(event, doc)) return;
    const text = mentionText();
    event.preventDefault();
    const frame = studioChatAvailable(doc, "rig-studio");
    if (frame) {
      frame.contentWindow!.postMessage({ wsCompanionCompact: "studio-insert-text", text, focus: false }, location.origin);
      S.showToast(text);
      return;
    }
    copyMention(text);
    S.showToast(studioText("js.toast.copied", text));
  };
}

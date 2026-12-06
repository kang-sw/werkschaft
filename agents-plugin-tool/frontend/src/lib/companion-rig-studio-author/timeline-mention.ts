import type { StudioBridge } from "./bridge.ts";
import { studioChatAvailable } from "./capture-controller.ts";
import { studioText } from "./inspector.ts";
import { canUseStudioShortcut } from "./shortcuts.ts";

interface RigStudioRuntime {
  getState(): { selectedKey?: unknown; playTime?: unknown };
}

function mentionText(): string | undefined {
  const win = (globalThis as { window?: { WsRigStudio?: RigStudioRuntime } }).window;
  let state: { selectedKey?: unknown; playTime?: unknown };
  try { state = win?.WsRigStudio?.getState() as typeof state; } catch { return; }
  if (typeof state?.selectedKey !== "string" || !state.selectedKey.trim()) return;
  if (typeof state.playTime !== "number" || !Number.isFinite(state.playTime) || state.playTime < 0) return;
  const seconds = state.playTime;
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
    if (!text) return;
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

import { holdConfirm } from "../hold-confirm.ts";
import { clampChatWidth } from "./layout.ts";
import { createStudioAgentControls, requestStudioAgent } from "./agent-controls.ts";
import type { StudioAgentDisplayState } from "./agent-controls.ts";
import { studioText } from "./inspector.ts";

const agentStatusLabels: Record<StudioAgentDisplayState, string> = {
  connecting: "js.companion.rig_studio.author.status_connecting",
  running: "js.companion.rig_studio.author.status_running",
  idle: "js.companion.rig_studio.author.status_idle",
  stopped: "js.companion.rig_studio.author.status_stopped",
  closed: "js.companion.rig_studio.author.status_closed",
  "handed-off": "js.companion.rig_studio.author.status_handed_off",
  fork: "js.companion.rig_studio.author.status_fork",
};

export function mountStudioAgentView(options: {
  editable: () => boolean;
  canHydrate: () => boolean;
  closed: () => void;
  showError: (error: unknown) => void;
}) {
  const byId = <T extends HTMLElement = HTMLElement>(id: string) => document.getElementById(id) as T | null;
  const frame = byId<HTMLIFrameElement>("studioChat");
  const status = byId("studioAgentStatus");
  const interruptButton = byId<HTMLButtonElement>("studioAgentInterrupt");
  const stopButton = byId<HTMLButtonElement>("studioAgentStop");
  const closeButton = byId<HTMLButtonElement>("studioAgentClose");
  const closedPanel = byId("studioAgentClosed");
  const agentControls = createStudioAgentControls({
    editable: options.editable, origin: location.origin, frameWindow: () => frame?.contentWindow ?? null,
    canHydrate: options.canHydrate,
    request: requestStudioAgent,
    schedule(ms, fn) { const timer = window.setTimeout(fn, ms); return () => clearTimeout(timer); },
    failure: studioText("js.companion.rig_studio.author.action_error"),
    timeout: studioText("js.companion.rig_studio.author.interrupt_timeout"),
    error: error => options.showError(studioText("js.companion.rig_studio.author.action_error") + ": " + (error instanceof Error ? error.message : String(error))),
    closed() {
      options.closed();
      frame?.removeAttribute("src");
      if (frame) frame.hidden = true;
      if (closedPanel) closedPanel.hidden = false;
    },
    render(view) {
      if (!view.showInterrupt || view.disabled) interruptHold?.cancel();
      if (status) {
        status.dataset.state = view.display;
        const key = view.legacy && view.display === "running" ? "js.companion.rig_studio.author.status_editing"
          : view.legacy && view.display === "idle" ? "js.companion.rig_studio.author.status_ready" : agentStatusLabels[view.display];
        status.textContent = studioText(key);
        status.title = status.textContent;
      }
      for (const [button, visible] of [[interruptButton, view.showInterrupt], [stopButton, view.showStop], [closeButton, view.showClose]] as const) {
        if (button) { button.hidden = !visible; button.disabled = view.disabled; }
      }
      if (stopButton) {
        stopButton.disabled = view.stopDisabled;
        const label = studioText(view.stopDisabled && !view.disabled ? "js.companion.rig_studio.author.process_stopped_asleep" : "js.companion.rig_studio.author.stop_process");
        stopButton.title = label; stopButton.setAttribute("aria-label", label);
      }
      if (closeButton) {
        closeButton.classList.toggle("is-armed", view.armed);
        const label = studioText(view.armed ? "js.companion.rig_studio.author.close_armed" : "js.companion.rig_studio.author.close_session");
        closeButton.title = label; closeButton.setAttribute("aria-label", label);
      }
      const indicator = byId("studioAgentCloseArmed");
      if (indicator) indicator.hidden = !view.armed;
    },
  });
  const interruptHold = interruptButton && holdConfirm(window)?.attach(interruptButton, {
    duration: 500,
    rejectText: studioText("js.interrupt.hold.reject"),
    canStart: () => options.editable() && !interruptButton.disabled && !byId("studioApp")?.classList.contains("rsa-chat-collapsed"),
    onConfirm: (_, held) => { if (held) void agentControls.action("interrupt"); },
  });
  return { agentControls, frame, interruptButton, interruptHold, stopButton, closeButton };
}

/** The chat starts collapsed below 1100px so the viewport keeps its width; the topbar
 * ✦ toggle restores or collapses it at any width and mirrors the state. */
export const STUDIO_CHAT_AUTO_COLLAPSE_PX = 1100;
export function mountStudioChatPane(
  doc: Document = document,
  width = typeof innerWidth === "number" ? innerWidth : Infinity,
  onCollapse?: () => void,
) {
  const byId = (id: string) => doc.getElementById(id);
  const app = byId("studioApp"), toggle = byId("studioChatToggle");
  const sync = () => {
    const open = !app?.classList.contains("rsa-chat-collapsed");
    if (!open) onCollapse?.();
    toggle?.setAttribute("aria-pressed", String(open)); toggle?.classList.toggle("rs-on", open);
  };
  const toggleChat = () => { app?.classList.toggle("rsa-chat-collapsed"); sync(); };
  if (width < STUDIO_CHAT_AUTO_COLLAPSE_PX) app?.classList.add("rsa-chat-collapsed");
  sync();
  byId("studioChatCollapse")?.addEventListener("click", toggleChat);
  toggle?.addEventListener("click", toggleChat);
  const resize = byId("studioChatResize");
  resize?.addEventListener("pointerdown", event => {
    resize.setPointerCapture?.(event.pointerId);
    const move = (ev: PointerEvent) => byId("studioApp")?.style.setProperty("--chat-w", clampChatWidth(innerWidth - ev.clientX, innerWidth) + "px");
    const done = () => { resize.removeEventListener?.("pointermove", move); resize.removeEventListener?.("pointerup", done); };
    resize.addEventListener("pointermove", move); resize.addEventListener("pointerup", done);
  });
}

import type { StudioBridge } from "./bridge.ts";
import type { StudioAsset } from "./asset.ts";
import { createOnion } from "./onion.ts";
import { captureBusy, watchCaptureBusy } from "./capture-busy.ts";
import { studioText } from "./inspector.ts";
import { getStudioPopoverLayer } from "./popover.ts";

interface OnionContext {
  asset(): StudioAsset | null | undefined;
  duration(): number;
  fps(): number;
  simulatorActive(): boolean;
}
const TEXT = {
  label: "js.companion.rig_studio.onion.label",
  options: "js.companion.rig_studio.onion.options",
  enable: "js.companion.rig_studio.onion.enable",
  count: "js.companion.rig_studio.onion.count",
  stride: "js.companion.rig_studio.onion.stride",
  previous: "js.companion.rig_studio.onion.previous",
  next: "js.companion.rig_studio.onion.next",
  simulator: "js.companion.rig_studio.onion.simulator",
  unavailable: "js.companion.rig_studio.onion.unavailable",
  capture: "js.companion.rig_studio.onion.capture",
  frames: "js.companion.rig_studio.onion.frames",
} as const;

export function mountOnionControl(S: StudioBridge, context: OnionContext, doc: Document = document) {
  const el = (id: string) => doc.getElementById(id);
  const toggle = el("btnOnion") as HTMLButtonElement | null;
  const menu = el("btnOnionMenu"), panel = el("popOnion"), drawer = el("studioDrawer");
  const sw = el("onionSwitch") as HTMLButtonElement | null, legend = el("w2OnionLegend");
  if (!toggle || !menu || !panel || !drawer || !sw || !legend) return null;
  const text = (key: keyof typeof TEXT, ...args: (number | string)[]) => studioText(TEXT[key], ...args);
  const onion = createOnion(S);
  const popover = getStudioPopoverLayer(doc).register({ anchor: menu, panel, align: "end" });
  const listeners: (() => void)[] = [];
  const listen = (node: HTMLElement, fn: () => void) => {
    node.addEventListener("click", fn); listeners.push(() => node.removeEventListener("click", fn));
  };
  const node = (tag: string, value = "", cls = "") => {
    const n = doc.createElement(tag); n.textContent = value; n.className = cls; return n;
  };
  const count = () => drawer.dataset.onionCount === "2" ? 2 as const : 1 as const;
  const stride = () => drawer.dataset.onionStride === "1" ? 1 as const : drawer.dataset.onionStride === "3" ? 3 as const : 6 as const;
  const buttons: { b: HTMLButtonElement; value: number; kind: "count" | "stride" }[] = [];
  for (const kind of ["count", "stride"] as const) {
    const group = el(kind === "count" ? "onionN" : "onionStride");
    if (!group) continue;
    group.setAttribute("aria-label", text(kind));
    group.before(node("div", text(kind), "rs-pop-t"));
    for (const value of kind === "count" ? [1, 2] : [1, 3, 6]) {
      const b = doc.createElement("button"); b.type = "button";
      b.textContent = (kind === "count" ? "±" : "") + text("frames", value);
      b.dataset[kind === "count" ? "n" : "s"] = String(value);
      group.append(b); buttons.push({ b, value, kind });
      listen(b, () => {
        drawer.dataset[kind === "count" ? "onionCount" : "onionStride"] = String(value);
        onion.setEnabled(true); time();
      });
    }
  }
  const previous = node("i", "", "p"), next = node("i", "", "n");
  previous.setAttribute("aria-hidden", "true"); next.setAttribute("aria-hidden", "true");
  legend.append(previous, node("span", text("previous")), next, node("span", text("next")));
  // The template labels the switch; its accessible name also survives label layout changes.
  sw.setAttribute("aria-label", text("enable"));
  let uiKey = "";
  function time() {
    const simulator = context.simulatorActive(), capturing = captureBusy(), asset = context.asset();
    const available = !!asset && !!S.stage?.getOnionHost?.()?.humanoid && !!S.stage?.applyClipV2;
    onion.update({ asset, time: S.state.playTime, duration: context.duration(), count: count(), stride: stride(),
      fps: context.fps(), playing: S.state.playing, simulator, capturing, hidden: doc.hidden });
    const reason = simulator ? text("simulator") : capturing ? text("capture") : !available || onion.failed() ? text("unavailable") : text("label");
    const nextUi = [reason, onion.enabled(), simulator, capturing, available, doc.hidden, count(), stride()].join(":");
    if (nextUi === uiKey) return;
    uiKey = nextUi;
    toggle!.disabled = sw!.disabled = simulator || capturing || !available;
    toggle!.title = reason; toggle!.setAttribute("aria-label", reason);
    sw!.title = reason; sw!.setAttribute("aria-label", reason);
    toggle!.setAttribute("aria-pressed", String(onion.enabled()));
    sw!.setAttribute("aria-checked", String(onion.enabled()));
    legend!.hidden = !onion.enabled() || simulator || capturing || !available || doc.hidden;
    for (const { b, value, kind } of buttons) {
      b.disabled = simulator || capturing || !available;
      b.setAttribute("aria-pressed", String(value === (kind === "count" ? count() : stride())));
    }
    menu!.title = text("options");
  }
  const flip = () => { onion.setEnabled(!onion.enabled()); time(); };
  listen(toggle, flip); listen(sw, flip);
  const unwatch = watchCaptureBusy(time);
  const Observer = doc.defaultView?.MutationObserver;
  const observer = Observer ? new Observer(time) : undefined;
  observer?.observe(drawer, { attributes: true, attributeFilter: ["data-onion-count", "data-onion-stride"] });
  doc.addEventListener("visibilitychange", time);
  // Defaults are deliberately runtime-only; layout.ts owns only count and stride.
  time();
  const hide = () => { onion.setEnabled(false); time(); };
  const dispose = () => {
    onion.dispose(); observer?.disconnect(); unwatch(); popover.dispose();
    for (const remove of listeners) remove();
    doc.removeEventListener("visibilitychange", time);
    doc.defaultView?.removeEventListener("pagehide", hide);
    legend.hidden = true;
  };
  doc.defaultView?.addEventListener("pagehide", hide);
  return { time, dispose };
}

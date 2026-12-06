import type { StudioBridge } from "./bridge.ts";
import type { StudioWave2Deps } from "./wave2.ts";
import type { StudioAsset } from "./asset.ts";
import type { CompiledClip } from "../companion-clip-v2/compile.ts";
import type { ActiveNow, ActiveItem, ActiveFocus, ActiveReason, OwnedHandle } from "./active-now.ts";
import { frameIndex } from "./frame-snap.ts";
import type { SnapFps } from "./frame-snap.ts";
import { studioText } from "./inspector.ts";
import { laneLabel } from "./wave2-timeline.ts";

interface ActiveNowPanelContext extends StudioWave2Deps {
  asset(): StudioAsset | null | undefined;
  compiled(): CompiledClip | undefined;
  active(tS?: number, withLimb?: boolean): ActiveNow | null;
  fps(): SnapFps;
  locks(): string;
  enabled(): boolean;
}
export type FocusAuthored = (atS: number, step: number, focus?: ActiveFocus) => void;

const TEXT = {
  title: "js.companion.rig_studio.active_now.title",
  readonly: "js.companion.rig_studio.active_now.readonly",
  filter: "js.companion.rig_studio.active_now.filter",
  all: "js.companion.rig_studio.active_now.all",
  handles: "js.companion.rig_studio.active_now.handles",
  owners: "js.companion.rig_studio.active_now.owners",
  no_cue: "js.companion.rig_studio.active_now.no_cue",
  empty_list: "js.companion.rig_studio.active_now.empty_list",
  jump: "js.companion.rig_studio.active_now.jump",
  simulator: "js.companion.rig_studio.active_now.simulator",
  off: "js.companion.rig_studio.active_now.off",
  editable: "js.companion.rig_studio.active_now.summary_editable",
  held: "js.companion.rig_studio.active_now.summary_held",
  locked: "js.companion.rig_studio.active_now.summary_locked",
  "read-only": "js.companion.rig_studio.active_now.summary_readonly",
  blocked: "js.companion.rig_studio.active_now.summary_blocked",
  empty: "js.companion.rig_studio.active_now.summary_empty",
} as const;
const HANDLE: Record<OwnedHandle, string> = {
  hand_r: "js.companion.rig_studio.active_now.hand_r",
  hand_l: "js.companion.rig_studio.active_now.hand_l",
  head: "js.companion.rig_studio.active_now.head",
  look: "js.companion.rig_studio.active_now.look",
  hips: "js.companion.rig_studio.active_now.hips",
};
const REASON: Record<ActiveReason, string> = {
  authored: "js.companion.rig_studio.active_now.authored",
  inherited: "js.companion.rig_studio.active_now.inherited",
  interpolating: "js.companion.rig_studio.active_now.interpolating",
  locked: "js.companion.rig_studio.active_now.locked",
  "read-only": "js.companion.rig_studio.active_now.readonly",
  blocked: "js.companion.rig_studio.active_now.blocked",
};
const at = (t: number) => String(Number(t.toFixed(3)));
const cueName = (item: ActiveItem) => item.opcode + (item.detail ? ":" + item.detail : "");

function explanation(item: ActiveItem): string {
  switch (item.reason) {
    case "authored": return studioText("js.companion.rig_studio.active_now.explain_authored");
    case "inherited": return studioText("js.companion.rig_studio.active_now.explain_inherited", at(item.atS));
    case "interpolating": return [
      studioText("js.companion.rig_studio.active_now.explain_interpolating"),
      item.fraction === undefined ? "" : studioText("js.companion.rig_studio.active_now.progress", Math.round(item.fraction * 100)),
      item.dynamic ? studioText("js.companion.rig_studio.active_now.dynamic") : "",
    ].filter(Boolean).join(" · ");
    case "locked": return studioText("js.companion.rig_studio.active_now.explain_locked");
    case "read-only": return studioText("js.companion.rig_studio.active_now.explain_readonly");
    case "blocked": return studioText("js.companion.rig_studio.active_now.explain_blocked",
      studioText(HANDLE[item.blockedBy!.effector]), at(item.blockedBy!.atS));
  }
}

/** Display projection only. The inspector owns Properties and its moved inspection body. */
export function mountActiveNowPanel(S: StudioBridge, context: ActiveNowPanelContext,
  focusAuthored: FocusAuthored, doc: Document = document) {
  const properties = doc.getElementById("studioInspectorProperties");
  const pane = doc.getElementById("studioInspectorPane");
  if (!properties || !pane) return null;
  const text = (key: keyof typeof TEXT, ...args: (string | number)[]) => studioText(TEXT[key], ...args);
  const node = <K extends keyof HTMLElementTagNameMap>(tag: K, cls = "", id = "", value = "") => {
    const n = doc.createElement(tag); n.className = cls; n.id = id; n.textContent = value; return n;
  };
  const button = (value: string, cls = "") => {
    const b = node("button", cls, "", value); b.type = "button"; b.setAttribute("aria-label", value || text("jump", "0")); return b;
  };
  const root = node("section", "rs-insp-sec", "w2ActiveNow");
  root.setAttribute("role", "region"); root.setAttribute("aria-label", text("title") + " · " + text("readonly"));
  const header = node("div", "rs-insp-sec-h");
  header.append(node("span", "rs-sec-t", "", text("title")), node("span", "rs-lock-badge", "", text("readonly")));
  const clock = node("div", "w2-an-time", "w2AnTime");
  const why = node("div", "w2-why", "w2Why");
  const icon = node("span"), message = node("span"), summaryLink = button("", "w2-at");
  icon.setAttribute("aria-hidden", "true");
  why.append(icon, message, summaryLink);
  const own = node("div", "w2-own", "w2Own");
  own.setAttribute("role", "group"); own.setAttribute("aria-label", text("owners"));
  const filter = node("div", "rs-seg rs-seg-full", "w2AnFilter");
  filter.setAttribute("role", "group"); filter.setAttribute("aria-label", text("filter"));
  const all = button(text("all")), handles = button(text("handles"));
  all.dataset.f = "all"; handles.dataset.f = "handles"; filter.append(all, handles);
  const list = node("div", "w2-an-list", "w2AnList");
  const empty = node("div", "rs-insp-empty", "", text("empty_list"));
  root.append(header, clock, why, own, filter, list); properties.insertBefore(root, properties.firstChild);

  let data: ActiveNow | null = null, handlesOnly = false, suspended = false;
  let summaryTarget: { atS: number; step: number; focus?: ActiveFocus } | undefined;
  const navigate = (item: { atS: number; step: number; focus?: ActiveFocus }) => focusAuthored(item.atS, item.step, item.focus);
  summaryLink.addEventListener("click", () => { if (summaryTarget) navigate(summaryTarget); });
  function link(b: HTMLButtonElement, target: { atS: number }, label = "") {
    b.dataset.at = String(target.atS); b.textContent = "@" + at(target.atS) + "s";
    b.setAttribute("aria-label", text("jump", at(target.atS)) + (label ? " · " + label : ""));
  }
  const chips = (["hand_r", "hand_l", "head", "look", "hips"] as const).map(handle => {
    const b = button(studioText(HANDLE[handle]), "w2-chip");
    b.dataset.handle = handle;
    b.addEventListener("click", () => {
      const item = data?.owners.find(owner => owner.handle === handle)?.item;
      if (item?.focus) navigate(item);
    });
    own.append(b); return { handle, b };
  });
  const rows = new Map<string, { row: HTMLElement; item: ActiveItem; badge: HTMLElement;
    reason: HTMLElement; jump: HTMLButtonElement; owner: HTMLButtonElement }>();
  function drawList() {
    all.setAttribute("aria-pressed", String(!handlesOnly)); handles.setAttribute("aria-pressed", String(handlesOnly));
    const items = data?.items.filter(item => !handlesOnly || ["ik", "look", "head", "motion"].includes(item.lane)) ?? [];
    const retained = new Set<string>();
    let position = 0;
    for (const item of items) {
      const key = [item.lane, item.step, item.opcode, item.detail, item.atS].join(":");
      retained.add(key);
      let entry = rows.get(key);
      if (!entry) {
        const row = node("div", "w2-row"), first = node("div", "w2-r1"), second = node("div", "w2-r2");
        row.tabIndex = 0; row.setAttribute("role", "group"); row.dataset.lane = item.lane; row.dataset.step = String(item.step);
        const jump = button("", "w2-at"), owner = button("", "w2-at");
        const badge = node("span", "w2-reason"), reason = node("span");
        first.append(node("span", "w2-dot"), node("span", "w2-ln", "", laneLabel(item.lane)),
          node("span", "w2-detail", "", item.detail || item.opcode), jump);
        second.append(badge, reason, owner); row.append(first, second);
        entry = { row, item, badge, reason, jump, owner }; rows.set(key, entry);
        const current = entry;
        row.addEventListener("click", () => navigate(current.item));
        row.addEventListener("keydown", event => {
          if (event.target === row && (event.key === "Enter" || event.key === " ")) { event.preventDefault(); navigate(current.item); }
        });
        jump.addEventListener("click", event => { event.stopPropagation(); navigate(current.item); });
        owner.addEventListener("click", event => {
          event.stopPropagation();
          const by = current.item.blockedBy;
          if (by) focusAuthored(by.atS, by.step, { kind: "cue", step: by.step, slot: "target" });
        });
      }
      entry.item = item;
      entry.row.className = "w2-row " + item.reason;
      entry.row.setAttribute("aria-label", laneLabel(item.lane) + " · " + cueName(item) + " · " + text("jump", at(item.atS)));
      entry.badge.className = "w2-reason " + item.reason;
      entry.badge.textContent = studioText(REASON[item.reason]);
      entry.reason.textContent = explanation(item);
      link(entry.jump, item, cueName(item));
      entry.owner.hidden = !item.blockedBy;
      if (item.blockedBy) link(entry.owner, item.blockedBy, studioText(HANDLE[item.blockedBy.effector]));
      const next = list.children[position++] ?? null;
      if (next !== entry.row) list.insertBefore(entry.row, next);
    }
    for (const [key, entry] of rows) if (!retained.has(key)) { entry.row.remove(); rows.delete(key); }
    empty.hidden = items.length > 0;
    if (!empty.parentNode) list.append(empty);
  }
  all.addEventListener("click", () => { handlesOnly = false; drawList(); });
  handles.addEventListener("click", () => { handlesOnly = true; drawList(); });

  function draw() {
    const fps = context.fps(), t = S.state.playTime;
    clock.textContent = "@" + at(t) + "s · f" + frameIndex(t, fps) + " · " + (fps ? fps + "fps" : text("off"));
    own.hidden = filter.hidden = list.hidden = suspended;
    const summary = data?.summary ?? { kind: "empty" as const }, item = summary.item;
    const kind = suspended ? "simulator" : summary.kind;
    why.className = "w2-why " + kind;
    icon.textContent = kind === "editable" ? "✓" : ["empty", "held", "simulator"].includes(kind) ? "ⓘ" : "⚠";
    const by = item?.blockedBy;
    message.textContent = text(kind, kind === "blocked" && by ? studioText(HANDLE[by.effector]) : item ? cueName(item) : "");
    summaryTarget = kind === "blocked" && by
      ? { ...by, focus: { kind: "cue", step: by.step, slot: "target" } }
      : ["held", "locked"].includes(kind) ? item : undefined;
    summaryLink.hidden = !summaryTarget;
    if (summaryTarget) link(summaryLink, summaryTarget);
    for (const { handle, b } of chips) {
      const item = data?.owners.find(owner => owner.handle === handle)?.item;
      const label = studioText(HANDLE[handle]);
      b.className = "w2-chip " + (item?.reason ?? "none");
      b.disabled = !item?.focus;
      b.textContent = label + " · " + (item ? studioText(REASON[item.reason]) : text("no_cue"));
      b.title = item ? explanation(item) : text("no_cue");
      b.setAttribute("aria-label", b.textContent);
    }
    if (!suspended) drawList();
  }

  let lastAsset: StudioAsset | null | undefined, lastClip: CompiledClip | undefined, lastKey = "";
  function time(): void {
    const simulator = context.simulatorActive();
    // Properties is hidden in the simulator drawer. Keep its ownership notice
    // visible in the same inspector scroll, then restore the normal card mount.
    const parent = simulator ? properties!.parentNode : properties;
    if (parent && root.parentNode !== parent) parent.insertBefore(root, simulator ? properties : properties!.firstChild);
    root.hidden = !context.enabled() && !simulator;
    if (root.hidden || !simulator && properties!.hidden || pane!.hidden || doc.hidden) { lastKey = ""; return; }
    const asset = context.asset(), clip = context.compiled(), selection = context.getSelection();
    const playing = !!S.state.playing, t = S.state.playTime, fps = context.fps();
    // Hidden inspectors and simulator-owned poses do no projection/sampling. Playback samples
    // limb ownership once per coarse frame bucket (~4 Hz), keeping blocked diagnostics accurate.
    // Stop/seek/scrub refresh immediately; timeline highlights never request limb ownership.
    const frameBucket = Math.floor(frameIndex(t, fps) / Math.ceil((fps || 30) / 4));
    const key = JSON.stringify([playing ? frameBucket : t, context.locks(), !!S.getSelectedItem()?.readOnly,
      context.simulatorActive(), selection.kind === "cue" ? selection.stepIndex : -1, playing, fps]);
    if (asset === lastAsset && clip === lastClip && key === lastKey) return;
    lastAsset = asset; lastClip = clip; lastKey = key;
    suspended = context.simulatorActive();
    data = suspended ? null : context.active(t, true);
    draw();
  }
  const Observer = doc.defaultView?.MutationObserver;
  const observer = Observer ? new Observer(time) : undefined;
  observer?.observe(pane, { attributes: true, attributeFilter: ["hidden", "data-collapsed"] });
  observer?.observe(properties, { attributes: true, attributeFilter: ["hidden"] });
  doc.addEventListener("visibilitychange", time);
  return { time, dispose() {
    observer?.disconnect(); doc.removeEventListener("visibilitychange", time);
    if (root.parentNode !== properties) properties!.insertBefore(root, properties!.firstChild);
    root.remove();
  } };
}

import { studioText } from "./inspector.ts";
import type { ActiveNow } from "./active-now.ts";
import { frameIndex } from "./frame-snap.ts";
import type { SnapFps } from "./frame-snap.ts";
import type { LaneId, LaneRow, LaneDiamond } from "./lanes.ts";
import { activeLaneIds } from "./lanes.ts";

export function laneLabel(lane: LaneId): string {
  switch (lane) {
    case "pose": return studioText("js.companion.rig_studio.lanes.pose");
    case "ik": return studioText("js.companion.rig_studio.lanes.ik");
    case "look": return studioText("js.companion.rig_studio.lanes.look");
    case "head": return studioText("js.companion.rig_studio.lanes.head");
    case "face": return studioText("js.companion.rig_studio.lanes.face");
    case "voice": return studioText("js.companion.rig_studio.lanes.voice");
    case "motion": return studioText("js.companion.rig_studio.lanes.motion");
    case "props": return studioText("js.companion.rig_studio.lanes.props");
  }
}

/** Decorative lane continuity; runtime channel ownership remains the active-at-t projection. */
export function projectLaneDecoration(diamond: LaneDiamond, nextAtS: number | undefined, duration: number) {
  const start = Math.max(0, Math.min(duration, diamond.atS + diamond.durS));
  const end = Math.max(0, Math.min(duration, nextAtS ?? duration));
  const terminal = diamond.opcodes.every(op => op === "mark" || op === "ik_off" || op === "blend_off");
  return { label: diamond.opcodes.join(" / "),
    hold: !terminal && end > start ? { start, end } : null };
}

/** DOM is retained between frames; geometry is measured only after resize or a view change. */
export function mountWave2Timeline(root: HTMLElement, jump: (atS: number, step: number) => void) {
  const doc = root.ownerDocument;
  const node = (tag: string, cls: string, id = "", text = "") => {
    const el = doc.createElement(tag); el.className = cls; el.id = id; el.textContent = text; return el;
  };
  root.classList.add("w2-tl");
  const bar = node("div", "w2-tl-bar"), snap = node("div", "rs-seg", "w2Snap");
  snap.setAttribute("role", "group");
  snap.setAttribute("aria-label", studioText("js.companion.rig_studio.timeline.snap"));
  const snapButtons = ([0, 30, 60] as const).map(fps => {
    const b = doc.createElement("button"); b.type = "button"; b.id = "w2Snap" + fps; b.dataset.fps = String(fps);
    b.textContent = fps === 0 ? studioText("js.companion.rig_studio.timeline.snap_off")
      : fps === 30 ? studioText("js.companion.rig_studio.timeline.snap_30") : studioText("js.companion.rig_studio.timeline.snap_60");
    snap.append(b); return b;
  });
  const legend = node("div", "w2-key", "w2TimelineLegend");
  for (const [kind, key] of [
    ["d", "js.companion.rig_studio.timeline.legend_key"],
    ["b", "js.companion.rig_studio.timeline.legend_dur"],
    ["o", "js.companion.rig_studio.timeline.legend_dynamic"],
    ["l", "js.companion.rig_studio.timeline.legend_locked"],
  ] as const) {
    const token = node("span", ""), icon = node("i", kind);
    icon.setAttribute("aria-hidden", "true"); token.append(icon, node("span", "", "", studioText(key))); legend.append(token);
  }
  bar.append(snap, legend);
  const grid = node("div", "w2-grid", "w2Grid"); grid.tabIndex = 0;
  grid.setAttribute("aria-label", studioText("js.companion.rig_studio.timeline.aria"));
  const labels = node("div", "w2-labels", "w2Labels"), area = node("div", "w2-area", "w2Area");
  const ruler = node("div", "w2-ruler", "w2Ruler"), lanes = node("div", "w2-lanes", "w2Lanes");
  const playhead = node("div", "w2-ph", "w2Playhead"), flag = node("span", "", "w2Flag");
  playhead.setAttribute("aria-hidden", "true"); playhead.append(flag);
  area.append(ruler, lanes, playhead); grid.append(labels, area); root.replaceChildren(bar, grid);
  let entries: { button: HTMLButtonElement; bar?: HTMLElement; lane: LaneId; step: number }[] = [];
  let rows: { label: HTMLElement; row: HTMLElement; lane: LaneId }[] = [];
  let width = 0, fraction = 0, staleMetrics = true;
  const invalidate = () => {
    staleMetrics = true;
    if (!root.hidden) {
      width = Math.max(0, area.clientWidth - 16);
      playhead.style.transform = "translateX(" + fraction * width + "px)";
    }
  };
  const Observer = doc.defaultView?.ResizeObserver;
  const observer = Observer ? new Observer(invalidate) : undefined;
  observer?.observe(area);
  doc.defaultView?.addEventListener("resize", invalidate);
  return {
    grid, area, lanes, snapButtons, invalidate,
    rebuild(projected: readonly LaneRow[], duration: number) {
      labels.replaceChildren(); lanes.replaceChildren(); ruler.replaceChildren(); entries = []; rows = [];
      const pct = (t: number) => Math.max(0, Math.min(100, t / Math.max(.01, duration) * 100)) + "%";
      // Bound tick count even for long clips, while keeping the reference's quarter-second grid on short clips.
      const spacing = Math.max(.25, Math.ceil(duration / 24 * 4) / 4);
      for (let t = 0; t <= duration; t += spacing) {
        const tick = node("span", "", "", t.toFixed(2)); tick.style.left = pct(t); ruler.append(tick);
      }
      for (const lane of projected) {
        const label = node("div", "w2-lab", "", laneLabel(lane.id)), row = node("div", "w2-lane");
        label.dataset.lane = row.dataset.lane = lane.id; labels.append(label); lanes.append(row);
        rows.push({ label, row, lane: lane.id });
        for (let index = 0; index < lane.diamonds.length; index++) {
          const diamond = lane.diamonds[index]!;
          const decoration = projectLaneDecoration(diamond, lane.diamonds[index + 1]?.atS, duration);
          if (decoration.hold) {
            const hold = node("span", "w2-hold");
            hold.style.left = pct(decoration.hold.start); hold.style.width = pct(decoration.hold.end - decoration.hold.start);
            hold.setAttribute("aria-hidden", "true"); row.append(hold);
          }
          let durBar: HTMLElement | undefined;
          if (diamond.durS > 0) {
            durBar = node("span", "w2-span" + (diamond.dynamic ? " osc" : "") + (diamond.locked ? " lock" : ""));
            durBar.style.left = pct(diamond.atS);
            durBar.style.width = pct(Math.min(diamond.durS, Math.max(0, duration - diamond.atS)));
            durBar.setAttribute("aria-hidden", "true");
            durBar.append(node("span", "w2-bar-label", "", decoration.label)); row.append(durBar);
          }
          const button = doc.createElement("button"); button.type = "button";
          button.className = "w2-cue w2-dia" + (diamond.dynamic ? " osc" : "") + (diamond.locked ? " lock" : "");
          button.dataset.at = String(diamond.atS); button.dataset.step = String(diamond.step);
          button.dataset.lane = diamond.lane; button.dataset.locked = String(diamond.locked);
          button.style.left = pct(diamond.atS);
          const text = studioText("js.companion.rig_studio.timeline.cue")
            .replace("{lane}", laneLabel(lane.id)).replace("{opcodes}", diamond.opcodes.join(" / "))
            .replace("{time}", diamond.atS.toFixed(3));
          const detail = [text, diamond.locked ? studioText("js.companion.rig_studio.timeline.locked") : "",
            diamond.dynamic ? studioText("js.companion.rig_studio.timeline.dynamic") : ""].filter(Boolean).join(" · ");
          button.title = detail; button.setAttribute("aria-label", detail);
          button.addEventListener("click", event => { event.stopPropagation(); jump(diamond.atS, diamond.step); });
          row.append(button); entries.push({ button, ...(durBar ? { bar: durBar } : {}), lane: lane.id, step: diamond.step });
        }
      }
      invalidate();
    },
    draw(tS: number, duration: number, fps: SnapFps, active: ActiveNow | null, selectedStep: number, scope: "all" | "active") {
      if (staleMetrics && !root.hidden) { width = Math.max(0, area.clientWidth - 16); staleMetrics = false; }
      fraction = Math.max(0, Math.min(1, tS / Math.max(.01, duration)));
      playhead.style.transform = "translateX(" + fraction * width + "px)";
      flag.textContent = "@" + tS.toFixed(2) + "s · f" + frameIndex(tS, fps);
      flag.classList.toggle("w2-flag-end", fraction > .7);
      const activeKeys = new Set(active?.items.map(item => item.lane + ":" + item.step));
      const laneOn = new Set(active ? activeLaneIds(active) : []);
      for (const entry of entries) {
        const on = activeKeys.has(entry.lane + ":" + entry.step), selected = entry.step === selectedStep;
        entry.button.classList.toggle("act", on); entry.bar?.classList.toggle("act", on);
        entry.button.classList.toggle("sel", selected);
        if (selected) laneOn.add(entry.lane);
      }
      grid.classList.toggle("w2-scope-active", scope === "active");
      for (const row of rows) {
        const hidden = scope === "active" && !laneOn.has(row.lane);
        row.row.classList.toggle("w2-off", hidden); row.label.classList.toggle("w2-off", hidden);
      }
      for (const b of snapButtons) b.setAttribute("aria-pressed", String(Number(b.dataset.fps) === fps));
    },
    dispose() { observer?.disconnect(); doc.defaultView?.removeEventListener("resize", invalidate); },
  };
}

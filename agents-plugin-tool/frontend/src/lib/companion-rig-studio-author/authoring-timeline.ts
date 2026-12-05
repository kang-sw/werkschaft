import type { StudioBridge } from "./bridge.ts";
import { groupTimeline } from "./timeline.ts";
import { studioButton } from "./inspector.ts";

/** Time markers share the full-width classic lane; retime uses the same authoring transaction. */
export function renderAuthoringTimeline(S: StudioBridge, seek: (atS: number) => void,
  retime: (toS: number, fromS: number) => void, locks: readonly { key_id: string; at_s: number }[]) {
  const item = S.getSelectedItem(); if (!item?.clip) return;
  const groups = groupTimeline(item.clip), duration = item.v2Asset?.duration ?? 1;
  S.ui.lane.replaceChildren();
  const ends: number[] = [], width = S.ui.lane.clientWidth || 400;
  for (const group of groups) {
    let moved = false;
    const locked = locks.find(key => key.at_s === group.atS);
    const button = studioButton((locked ? "◆ " : "") + group.atS.toFixed(2) + "s" +
      (group.marks.length ? " · " + group.marks.map(mark => mark.name).join(" · ") : ""),
      () => { if (!moved) seek(group.atS); }, "rs-kfc rsa-marker");
    const x = group.atS / Math.max(.01, duration) * width, half = group.marks.length ? 42 : 26;
    let row = ends.findIndex(end => end + 4 <= x - half);
    if (row < 0) row = ends.length;
    ends[row] = x + half;
    button.style.left = `clamp(${half + 2}px, ${(group.atS / Math.max(.01, duration) * 100).toFixed(2)}%, calc(100% - ${half + 2}px))`;
    button.style.top = row * 21 + "px"; button.style.width = half * 2 + "px";
    button.title = button.textContent || ""; button.dataset.at = String(group.atS);
    button.dataset.locked = String(!!locked);
    let pointer: number | undefined, origin = 0, target = group.atS;
    button.addEventListener("pointerdown", event => {
      if (event.button !== 0 || item.readOnly) return;
      pointer = event.pointerId; origin = event.clientX; moved = false;
      button.setPointerCapture(pointer);
    });
    button.addEventListener("pointermove", event => {
      if (event.pointerId !== pointer) return;
      moved ||= Math.abs(event.clientX - origin) > 3;
      target = Math.round(Math.max(0, Math.min(duration, group.atS + (event.clientX - origin) / width * duration)) * 1000) / 1000;
      if (moved) button.style.left = Math.min(100, target / duration * 100) + "%";
    });
    const finish = (event: PointerEvent, cancel = false) => {
      if (event.pointerId !== pointer) return;
      pointer = undefined;
      if (moved && !cancel) retime(target, group.atS);
      if (moved) S.renderTimeline();
    };
    button.addEventListener("pointerup", event => finish(event));
    button.addEventListener("pointercancel", event => finish(event, true));
    S.ui.lane.append(button);
  }
}

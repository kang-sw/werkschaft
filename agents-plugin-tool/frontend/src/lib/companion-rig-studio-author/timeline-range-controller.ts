import type { StudioBridge } from "./bridge.ts";
import type { StudioRangeCaptureOutcome, StudioRangeCaptureRequest } from "./capture-controller.ts";
import { studioText } from "./inspector.ts";
import { canUseStudioShortcut } from "./shortcuts.ts";
import {
  TIMELINE_RANGE_IDLE, confirmedTimelineRange, formatTimelineRangeMention, markTimelineRange, scopeTimelineRange, timelineRangeScope,
} from "./timeline-range.ts";
import type { TimelineRangeState } from "./timeline-range.ts";

export interface TimelineRangeCapture {
  range(request: StudioRangeCaptureRequest): Promise<StudioRangeCaptureOutcome> | undefined;
}

export interface TimelineRangeController {
  /** Playhead sink: called on every playhead move with the clamped clip duration. */
  sync(durationSec: number): void;
  get(): TimelineRangeState;
  dispose(): void;
}

interface SurfaceSpec {
  readonly kind: "classic" | "wave2";
  readonly host: string;
  /** Overlay goes before this host child so lane markers / the playhead paint above the shaded span. */
  readonly before: string;
}

interface Surface {
  readonly host: HTMLElement;
  readonly root: HTMLElement;
  readonly span: HTMLElement;
  readonly start: HTMLElement;
  readonly end: HTMLElement;
  readonly hint: HTMLElement;
  /** Last written values; writes happen only on change (playback calls sync every frame). */
  readonly last: Map<string, string>;
}

// Both hosts keep stable children; #lane / #ruler / #w2Lanes / #w2Ruler are rebuilt with replaceChildren().
const SURFACES: readonly SurfaceSpec[] = [
  { kind: "classic", host: "track", before: "lane" },
  { kind: "wave2", host: "w2Area", before: "w2Playhead" },
];

const pct = (value: number) => value.toFixed(3) + "%";

/** Timeline `S` range marking: keyboard (`S`, `Escape`, `1`..`9`) plus the shaded overlay on the classic
 * and wave2 timelines. Pointer-transparent; geometry is percent of duration so resizes need no remeasure. */
export function mountTimelineRange(S: StudioBridge, capture: TimelineRangeCapture, doc: Document = document): TimelineRangeController {
  let state: TimelineRangeState = TIMELINE_RANGE_IDLE;
  let duration = 0, shown = false, disposed = false;
  let pending: Promise<StudioRangeCaptureOutcome> | undefined;
  const surfaces: (Surface | undefined)[] = SURFACES.map(() => undefined);

  const currentScope = () => timelineRangeScope(S.state.packInfo?.id, S.state.selectedKey);
  const clampTime = (at: number) => {
    const t = Number.isFinite(at) ? Math.max(0, at) : 0;
    return duration > 0 ? Math.min(duration, t) : t;
  };
  const percent = (at: number) => duration > 0 ? Math.max(0, Math.min(100, at / duration * 100)) : 0;

  const create = (spec: SurfaceSpec, host: HTMLElement): Surface => {
    const part = (cls: string) => { const node = doc.createElement("div"); node.className = cls; return node; };
    const root = part("rsa-range"), span = part("rsa-range-span"), start = part("rsa-range-pin"), end = part("rsa-range-pin");
    const hint = doc.createElement("span"); hint.className = "rsa-range-hint";
    root.setAttribute("aria-hidden", "true");
    root.dataset.surface = spec.kind;
    root.hidden = true;
    start.dataset.pin = "start"; end.dataset.pin = "end";
    root.append(span, start, end, hint);
    return { host, root, span, start, end, hint, last: new Map([["hidden", "1"]]) };
  };
  const attach = (index: number): Surface | undefined => {
    const spec = SURFACES[index]!, host = doc.getElementById(spec.host);
    let surface = surfaces[index];
    if (surface && surface.host !== host) { surface.root.remove(); surface = surfaces[index] = undefined; }
    if (!host) return undefined;
    if (!surface) surface = surfaces[index] = create(spec, host);
    if (surface.root.parentNode !== host) {
      const before = doc.getElementById(spec.before);
      host.insertBefore(surface.root, before?.parentNode === host ? before : null);
    }
    return surface;
  };
  const put = (surface: Surface, key: string, value: string, write: (value: string) => void) => {
    if (surface.last.get(key) === value) return;
    surface.last.set(key, value);
    write(value);
  };

  function render(): void {
    if (state.kind === "idle") {
      if (!shown) return;
      shown = false;
      for (const surface of surfaces) if (surface) put(surface, "hidden", "1", () => { surface.root.hidden = true; });
      return;
    }
    if (disposed) return;
    shown = true;
    const confirmed = state.kind === "range-confirmed";
    const startSec = clampTime(state.startSec);
    const otherSec = clampTime(state.kind === "range-confirmed" ? state.endSec : S.state.playTime);
    const lo = percent(Math.min(startSec, otherSec)), hi = percent(Math.max(startSec, otherSec));
    const busy = pending ? "true" : "false";
    for (let index = 0; index < SURFACES.length; index++) {
      const surface = attach(index);
      if (!surface) continue;
      put(surface, "state", state.kind, value => { surface.root.dataset.state = value; });
      put(surface, "busy", busy, value => { surface.root.dataset.busy = value; });
      put(surface, "spanLeft", pct(lo), value => { surface.span.style.left = value; });
      put(surface, "spanWidth", pct(hi - lo), value => { surface.span.style.width = value; });
      put(surface, "startLeft", pct(percent(startSec)), value => { surface.start.style.left = value; });
      if (confirmed) {
        put(surface, "endLeft", pct(percent(otherSec)), value => { surface.end.style.left = value; });
        put(surface, "hintLeft", pct((lo + hi) / 2), value => { surface.hint.style.left = value; });
        put(surface, "hint", busy, value => {
          surface.hint.textContent = value === "true"
            ? studioText("js.companion.rig_studio.range.capturing")
            : studioText("js.companion.rig_studio.range.hint");
        });
      }
      put(surface, "hidden", "0", () => { surface.root.hidden = false; });
    }
  }

  const requestCapture = (splits: number, event: KeyboardEvent) => {
    const scope = currentScope();
    state = scopeTimelineRange(state, scope);
    const range = confirmedTimelineRange(state, scope, duration);
    if (!range) return;
    event.preventDefault();
    const busyToast = () => S.showToast(studioText("js.companion.rig_studio.range.busy"));
    if (pending) { busyToast(); return; }
    const mention = formatTimelineRangeMention(range.startSec, range.endSec, splits);
    const task = capture.range({ startSec: range.startSec, endSec: range.endSec, splits, mention });
    if (!task) { busyToast(); return; }
    pending = task;
    render();
    S.showToast(studioText("js.companion.rig_studio.range.capture_started", splits));
    const settle = (outcome: StudioRangeCaptureOutcome | undefined) => {
      if (pending !== task) return;
      pending = undefined;
      if (disposed) return;
      render();
      // failed/cancelled: the capture controller already reported the error (or nothing applies).
      if (outcome === "staged") S.showToast(mention);
      else if (outcome === "preview") S.showToast(studioText("js.toast.copied", mention));
    };
    task.then(settle, () => settle(undefined));
  };

  const onKey = (event: KeyboardEvent) => {
    if (event.isComposing || event.shiftKey || !canUseStudioShortcut(event, doc)) return;
    if (event.code === "KeyS") {
      const scope = currentScope();
      if (!scope) return;
      event.preventDefault();
      const marked = markTimelineRange(state, scope, clampTime(S.state.playTime));
      state = marked.state;
      if (marked.outcome === "zero-width") S.showToast(studioText("js.companion.rig_studio.range.zero_width"));
      render();
    } else if (event.code === "Escape") {
      // One Escape clears one layer: the range first, the viewport bone/cue selection on the next press.
      state = scopeTimelineRange(state, currentScope());
      if (state.kind === "idle") { render(); return; }
      state = TIMELINE_RANGE_IDLE;
      event.preventDefault();
      render();
    } else if (/^Digit[1-9]$/.test(event.code)) {
      requestCapture(Number(event.code.slice(5)), event);
    }
  };
  doc.addEventListener?.("keydown", onKey);

  return {
    sync(durationSec: number) {
      if (disposed) return;
      duration = Number.isFinite(durationSec) && durationSec > 0 ? durationSec : 0;
      if (state.kind !== "idle") state = scopeTimelineRange(state, currentScope());
      render();
    },
    get: () => state,
    dispose() {
      if (disposed) return;
      disposed = true;
      doc.removeEventListener?.("keydown", onKey);
      for (const surface of surfaces) surface?.root.remove();
      surfaces.fill(undefined);
      shown = false;
    },
  };
}

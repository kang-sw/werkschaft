import { extractNumericLiterals, formatASTPath } from "./numbers.ts";
import type { NumericLiteral } from "./numbers.ts";
import type { ClipV2Document } from "../companion-clip-v2/validate.ts";
import type { TimelineGroup } from "./timeline.ts";
import type { StudioSelection } from "./selection-controller.ts";
import { cueFieldLabel } from "./cue-field-labels.ts";
import { bindGizmo } from "./gizmo.ts";
/** Page text from the dashboard's i18n table; a host without one sees the key. */
export function studioText(key: string, ...args: (string | number)[]) {
  const wsT = (globalThis as { window?: { wsT?: (key: string, ...args: (string | number)[]) => string } }).window?.wsT;
  return typeof wsT === "function" ? wsT(key, ...args) : key;
}
export function studioNode<K extends keyof HTMLElementTagNameMap>(tag: K, cls = "", text?: string) {
  const node = document.createElement(tag);
  node.className = cls;
  if (text !== undefined) node.textContent = text;
  return node;
}
export function studioButton(text: string, action: (event?: { stopPropagation?: () => void }) => void, cls = "rs-tbtn") {
  const node = studioNode("button", cls, text);
  node.type = "button";
  node.addEventListener("click", event => action(event as { stopPropagation?: () => void }));
  return node;
}
interface CompactInspectorState {
  docKey: string;
  groupAtS: number;
  preserveAtShiftFrom?: number;
  expanded: Set<string>;
}
const compactStates = new WeakMap<HTMLElement, CompactInspectorState>();
function compactValueSummary(value: unknown, depth = 0): string {
  if (typeof value === "number") return Number(value.toFixed(2)).toString();
  if (typeof value === "string" || typeof value === "boolean") return String(value);
  if (Array.isArray(value)) {
    if (depth > 0) return `[${value.length}]`;
    return `[${value.slice(0, 3).map(item => compactValueSummary(item, depth + 1)).join(",")}${value.length > 3 ? ",…" : ""}]`;
  }
  if (value && typeof value === "object") {
    const entries = Object.entries(value as Record<string, unknown>);
    return entries.length ? entries.slice(0, 2).map(([key, item]) => `${key}:${compactValueSummary(item, depth + 1)}`).join(" ") : "{}";
  }
  return "";
}
function summarizeCompactCue(step: unknown[]): string {
  const start = typeof step[1] === "string" ? 2 : 1;
  return step.slice(start).map(value => compactValueSummary(value)).filter(Boolean).join(" ");
}
export interface InspectorActions {
  begin(): void;
  number(chip: NumericLiteral, value: number): void;
  end(): void;
  source(raw: string): Promise<void>;
  cue(index: number, slot?: "target" | "pole"): void;
  bone?(name: string, stepIndex?: number): void;
  metadata(description: string, expose: boolean): void;
  error(error: unknown): void;
}
export const FINE_SCRUB_MULTIPLIER = 0.1;
export const COARSE_SCRUB_MULTIPLIER = 10;
function scrubMultiplier(event?: { shiftKey?: boolean; altKey?: boolean }): number {
  return event?.shiftKey ? FINE_SCRUB_MULTIPLIER : event?.altKey ? COARSE_SCRUB_MULTIPLIER : 1;
}

/** Class-only projection: never rebuilds rows, chips, focus, or accordion state. */
export function syncInspectorSelection(root: HTMLElement, selection: StudioSelection): void {
  for (const cue of root.querySelectorAll<HTMLElement>(".rsa-cue")) {
    const active = selection.kind === "cue" ? Number(cue.dataset.step) === selection.stepIndex
      : selection.kind === "bone" && cue.dataset.bone === selection.bone;
    cue.classList.toggle("rsa-cue-active", active);
    for (const button of cue.querySelectorAll<HTMLElement>(".rsa-cue-title")) {
      const pole = button.classList.contains("rsa-cue-pole");
      button.classList.toggle("rsa-cue-slot-active", active && pole === (selection.slot === "pole"));
    }
  }
}

/** DOM is rebuilt only on document/group changes; pointer frames patch one number. */
export function renderStudioInspector(root: HTMLElement, document: ClipV2Document, group: TimelineGroup | undefined,
  readOnly: boolean, baseline: ClipV2Document, description: string, expose: boolean, actions: InspectorActions,
  options?: { compact?: boolean; selection?(): StudioSelection }) {
  const compact = !!options?.compact;
  const atS = group?.atS ?? 0;
  let state = compact ? compactStates.get(root) : undefined;
  if (compact) {
    if (!state || state.docKey !== document.key) {
      state = { docKey: document.key, groupAtS: atS, expanded: new Set() };
      compactStates.set(root, state);
    } else if (state.preserveAtShiftFrom !== undefined) {
      state.groupAtS = atS;
      state.preserveAtShiftFrom = undefined;
    } else if (Math.abs(atS - state.groupAtS) > 1e-6) {
      state.expanded.clear();
      state.groupAtS = atS;
    }
  }
  const header = studioNode("div", "rsa-inspector-tools");
  let rows = root.classList.contains("rsa-rows");
  const marks = group?.marks.map(mark => mark.name).join(" · ") || studioText("js.companion.rig_studio.author.cues");
  header.append(studioNode("b", "", studioText("js.companion.rig_studio.author.cue_at", (group?.atS ?? 0).toFixed(2), marks)));
  if (!compact) {
    header.append(studioButton(studioText("js.companion.rig_studio.author.rows_chips"), () => {
      rows = !rows; root.classList.toggle("rsa-rows", rows);
      renderStudioInspector(root, document, group, readOnly, baseline, description, expose, actions, options);
    }));
  }
  const body = studioNode("div", "rsa-cues");
  const chips = extractNumericLiterals(document);
  const base = new Map(extractNumericLiterals(baseline).map(chip => [formatASTPath(chip.path), chip.value]));
  const indices = new Set([...(group?.atStepIndices ?? []), ...(group?.cues.map(cue => cue.stepIndex) ?? [])]);
  const counts = new Map<string, number>();
  for (const index of indices) {
    const step = document.steps[index]!;
    const op = String(step[0]);
    const target = typeof step[1] === "string" ? step[1] : "";
    const baseKey = `${op}:${target}`;
    const occ = counts.get(baseKey) ?? 0;
    counts.set(baseKey, occ + 1);
    const cueKey = `${baseKey}:${occ}`;
    const cue = studioNode("section", "rsa-cue");
    cue.dataset.step = String(index);
    cue.dataset.op = op;
    if (op === "bone" && target) cue.dataset.bone = target;
    const hasPole = op === "ik" && step.some(value => value && typeof value === "object" && !Array.isArray(value) && "pole" in value);
    const titleLabel = target ? `${op}  ${target}` : op;
    const selectCue = (slot: "target" | "pole" = "target", event?: { stopPropagation?: () => void }) => {
      event?.stopPropagation?.();
      if (op === "bone" && target) { actions.bone?.(target, index); return; }
      if (slot === "pole") actions.cue(index, "pole");
      else actions.cue(index);
    };
    const titleBtn = studioButton(titleLabel, event => selectCue("target", event), "rsa-cue-title") as HTMLButtonElement;
    titleBtn.title = titleLabel;
    const poleBtn = hasPole
      ? studioButton(studioText("js.companion.rig_studio.author.pole"), event => selectCue("pole", event), "rsa-cue-title rsa-cue-pole") as HTMLButtonElement
      : undefined;
    const content = studioNode("div", "rsa-chip-wrap");
    if (compact) {
      cue.dataset.compact = "true";
      const row = studioNode("div", "rsa-cue-row");
      const summaryText = summarizeCompactCue(step);
      const summary = studioNode("span", "rsa-cue-summary", summaryText);
      const expanded = state!.expanded.has(cueKey);
      const chev = studioNode("button", "rsa-cue-chev");
      chev.type = "button";
      chev.setAttribute("aria-label", `${studioText("js.companion.rig_studio.author.cues")}: ${titleLabel}`);
      chev.setAttribute("aria-expanded", String(expanded));
      const chevGlyph = studioNode("span", "rsa-cue-chev-glyph", expanded ? "▾" : "▸");
      chev.append(chevGlyph);
      const applyExpanded = (open: boolean) => {
        if (open) state!.expanded.add(cueKey);
        else state!.expanded.delete(cueKey);
        chevGlyph.textContent = open ? "▾" : "▸";
        chev.setAttribute("aria-expanded", String(open));
        cue.dataset.expanded = open ? "true" : "false";
        cue.classList.toggle("rsa-cue-expanded", open);
        content.hidden = !open;
      };
      applyExpanded(expanded);
      chev.addEventListener("click", event => {
        (event as { stopPropagation?: () => void })?.stopPropagation?.();
        applyExpanded(!state!.expanded.has(cueKey));
      });
      row.addEventListener("click", event => {
        const eventTarget = (event as { target?: { closest?: (selector: string) => unknown } | null })?.target;
        if (eventTarget?.closest?.(".rsa-cue-chev, .rsa-cue-pole")) return;
        selectCue("target");
      });
      row.append(titleBtn, summary);
      if (poleBtn) row.append(poleBtn);
      row.append(chev);
      cue.append(row);
    } else {
      cue.append(titleBtn);
      if (poleBtn) cue.append(poleBtn);
    }
    if (op === "ik" && bindGizmo(document, index, "target").reason === "Target is driven by an expression") {
      cue.append(studioNode("div", "rsa-cue-hint", studioText("js.companion.rig_studio.author.expr_cue_hint")));
    }
    const numbers = new Map<string, HTMLElement>();
    for (const chip of chips.filter(chip => chip.stepIndex === index)) {
      const key = formatASTPath(chip.path);
      const wrap = studioNode("span", "rsa-number");
      wrap.title = key;
      wrap.dataset.path = key;
      const label = studioNode("span", "rsa-number-label", cueFieldLabel(document, chip,
        direction => direction === "Yaw" ? studioText("js.companion.rig_studio.author.field.yaw")
          : studioText("js.companion.rig_studio.author.field.pitch")));
      const value = studioButton(Number(chip.value.toFixed(4)).toString(), () => {}, "rsa-chip");
      value.setAttribute("aria-label", key);
      value.disabled = readOnly;
      value.classList.toggle("rsa-modified", base.get(key) !== chip.value);
      let current = chip.value, pointer: number | undefined, startX = 0, start = 0, next = 0, raf = 0, moved = false;
      const endEdit = () => {
        try { actions.end(); }
        finally { if (compact && state) state.preserveAtShiftFrom = undefined; }
      };
      const update = () => {
        raf = 0;
        try {
          actions.number(chip, next); current = next;
          value.textContent = Number(current.toFixed(4)).toString();
          value.classList.toggle("rsa-modified", base.get(key) !== current);
          if (compact && state && op === "at") state.preserveAtShiftFrom = state.groupAtS;
        } catch (error) { actions.error(error); }
      };
      const finish = () => {
        if (pointer === undefined) return;
        if (raf) { cancelAnimationFrame(raf); update(); }
        pointer = undefined; endEdit();
      };
      value.addEventListener("pointerdown", event => {
        if (event.button !== 0 || readOnly) return;
        event.preventDefault(); pointer = event.pointerId; startX = event.clientX; start = current; next = current; moved = false;
        value.setPointerCapture(pointer); actions.begin();
      });
      value.addEventListener("pointermove", event => {
        if (event.pointerId !== pointer) return;
        const delta = Math.round((event.clientX - startX) / 4);
        moved ||= delta !== 0;
        next = Number((start + delta * chip.step * scrubMultiplier(event)).toFixed(6));
        if (!raf) raf = requestAnimationFrame(update);
      });
      value.addEventListener("pointerup", finish);
      value.addEventListener("pointercancel", finish);
      value.addEventListener("lostpointercapture", finish);
      value.addEventListener("keydown", event => {
        if (readOnly || !["ArrowLeft", "ArrowRight", "ArrowDown", "ArrowUp"].includes(event.key)) return;
        event.preventDefault(); actions.begin();
        next = current + (["ArrowLeft", "ArrowDown"].includes(event.key) ? -1 : 1) * chip.step * scrubMultiplier(event);
        update(); endEdit();
      });
      value.addEventListener("dblclick", () => {
        if (moved || readOnly) return;
        const input = studioNode("input", "rsa-number-input"); input.type = "number"; input.step = String(chip.step); input.value = String(current);
        value.replaceWith(input); input.focus(); input.select();
        let done = false;
        const accept = (cancel = false) => {
          if (done) return; done = true;
          const raw = input.value.trim(), number = Number(raw);
          if (!cancel && raw !== "" && Number.isFinite(number)) { actions.begin(); next = number; update(); endEdit(); }
          input.replaceWith(value);
        };
        input.addEventListener("blur", () => accept());
        input.addEventListener("keydown", event => { if (event.key === "Enter") accept(); if (event.code === "Escape") { event.preventDefault(); event.stopPropagation(); accept(true); } });
      });
      const adjust = (sign: number, event?: MouseEvent) => {
        actions.begin(); next = current + sign * chip.step * scrubMultiplier(event); update(); endEdit();
      };
      const minus = studioButton("−", event => adjust(-1, event as MouseEvent), "rsa-step");
      const plus = studioButton("+", event => adjust(1, event as MouseEvent), "rsa-step");
      minus.disabled = plus.disabled = readOnly;
      wrap.append(label, minus, value, plus);
      numbers.set(key, wrap);
      if (rows) content.append(wrap);
    }
    if (!rows) {
      const tokens = studioNode("span", "rsa-expression");
      const append = (value: unknown, path: (string | number)[]) => {
        const number = numbers.get(formatASTPath(path));
        if (number) { tokens.append(number); return; }
        if (Array.isArray(value)) {
          tokens.append(studioNode("span", "rsa-punctuation", "["));
          value.forEach((child, index) => { if (index) tokens.append(studioNode("span", "rsa-punctuation", ", ")); append(child, [...path, index]); });
          tokens.append(studioNode("span", "rsa-punctuation", "]"));
        } else if (value && typeof value === "object") {
          tokens.append(studioNode("span", "rsa-punctuation", " { "));
          Object.entries(value).forEach(([key, child], index) => {
            tokens.append(studioNode("span", "rsa-punctuation", (index ? ", " : "") + key + ": ")); append(child, [...path, key]);
          });
          tokens.append(studioNode("span", "rsa-punctuation", " }"));
        } else tokens.append(studioNode("span", typeof value === "string" ? "rsa-string" : "rsa-punctuation", JSON.stringify(value)));
      };
      step.slice(1).forEach((value, at) => { if (at) tokens.append(studioNode("span", "rsa-punctuation", " ")); append(value, ["steps", index, at + 1]); });
      content.append(tokens);
    }
    cue.append(content); body.append(cue);
  }
  if (compact) {
    root.replaceChildren(header, body);
    if (options?.selection) syncInspectorSelection(root, options.selection());
    return;
  }
  const source = studioNode("details", "rsa-source"); source.append(studioNode("summary", "", studioText("js.companion.rig_studio.author.json_source")));
  const raw = studioNode("textarea", "rsa-json"); raw.value = JSON.stringify(document, null, 2); raw.readOnly = readOnly; raw.spellcheck = false;
  source.append(raw);
  if (!readOnly) source.append(studioButton(studioText("js.companion.rig_studio.author.validate_apply"), () => { void actions.source(raw.value).catch(actions.error); }));
  const meta = studioNode("details", "rsa-source"); meta.append(studioNode("summary", "", studioText("js.companion.rig_studio.author.metadata")));
  const desc = studioNode("input", "rs-inp"); desc.value = description; desc.disabled = readOnly; desc.setAttribute("aria-label", studioText("js.companion.rig_studio.author.description"));
  const check = studioNode("input"); check.type = "checkbox"; check.checked = expose; check.disabled = readOnly;
  const label = studioNode("label", "rsa-expose", studioText("js.companion.rig_studio.author.expose") + " "); label.append(check);
  const saveMeta = () => actions.metadata(desc.value, check.checked);
  desc.addEventListener("change", saveMeta); check.addEventListener("change", saveMeta);
  meta.append(desc, label);
  root.replaceChildren(header, body, source, meta);
  if (options?.selection) syncInspectorSelection(root, options.selection());
}

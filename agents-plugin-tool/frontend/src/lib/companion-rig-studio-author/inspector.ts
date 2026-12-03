import { extractNumericLiterals, formatASTPath } from "./numbers.ts";
import type { NumericLiteral } from "./numbers.ts";
import type { ClipV2Document } from "../companion-clip-v2/validate.ts";
import type { TimelineGroup } from "./timeline.ts";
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
export function studioButton(text: string, action: () => void, cls = "rs-tbtn") {
  const node = studioNode("button", cls, text);
  node.type = "button";
  node.addEventListener("click", action);
  return node;
}
export interface InspectorActions {
  begin(): void;
  number(chip: NumericLiteral, value: number): void;
  end(): void;
  source(raw: string): Promise<void>;
  cue(index: number, slot?: "target" | "pole"): void;
  metadata(description: string, expose: boolean): void;
  error(error: unknown): void;
}
/** DOM is rebuilt only on selection/group changes; pointer frames patch one number. */
export function renderStudioInspector(root: HTMLElement, document: ClipV2Document, group: TimelineGroup | undefined,
  readOnly: boolean, baseline: ClipV2Document, description: string, expose: boolean, actions: InspectorActions,
  options?: { compact?: boolean }) {
  const compact = !!options?.compact;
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
  for (const index of indices) {
    const step = document.steps[index]!;
    const cue = studioNode("section", "rsa-cue");
    cue.dataset.step = String(index);
    cue.dataset.op = String(step[0]);
    cue.append(studioButton(String(step[0]) + "  " + (typeof step[1] === "string" ? step[1] : ""), () => actions.cue(index), "rsa-cue-title"));
    if (step[0] === "ik" && step.some(value => value && typeof value === "object" && !Array.isArray(value) && "pole" in value)) {
      cue.append(studioButton(studioText("js.companion.rig_studio.author.pole"), () => actions.cue(index, "pole"), "rsa-cue-title"));
    }
    const content = studioNode("div", "rsa-chip-wrap");
    const numbers = new Map<string, HTMLElement>();
    for (const chip of chips.filter(chip => chip.stepIndex === index)) {
      const key = formatASTPath(chip.path);
      const wrap = studioNode("span", "rsa-number");
      wrap.title = key;
      wrap.dataset.path = key;
      const label = studioNode("span", "rsa-number-label", chip.label || String(step[0]));
      const value = studioButton(Number(chip.value.toFixed(4)).toString(), () => {}, "rsa-chip");
      value.setAttribute("aria-label", key);
      value.disabled = readOnly;
      value.classList.toggle("rsa-modified", base.get(key) !== chip.value);
      let current = chip.value, pointer: number | undefined, startX = 0, start = 0, next = 0, raf = 0, moved = false;
      const update = () => {
        raf = 0;
        try {
          actions.number(chip, next); current = next;
          value.textContent = Number(current.toFixed(4)).toString();
          value.classList.toggle("rsa-modified", base.get(key) !== current);
        } catch (error) { actions.error(error); }
      };
      const finish = () => {
        if (pointer === undefined) return;
        if (raf) { cancelAnimationFrame(raf); update(); }
        pointer = undefined; actions.end();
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
        next = Number((start + delta * chip.step).toFixed(6));
        if (!raf) raf = requestAnimationFrame(update);
      });
      value.addEventListener("pointerup", finish);
      value.addEventListener("pointercancel", finish);
      value.addEventListener("lostpointercapture", finish);
      value.addEventListener("keydown", event => {
        if (!["ArrowLeft", "ArrowRight", "ArrowDown", "ArrowUp"].includes(event.key)) return;
        event.preventDefault(); actions.begin();
        next = current + (["ArrowLeft", "ArrowDown"].includes(event.key) ? -1 : 1) * chip.step;
        update(); actions.end();
      });
      value.addEventListener("dblclick", () => {
        if (moved || readOnly) return;
        const input = studioNode("input", "rsa-number-input"); input.type = "number"; input.step = String(chip.step); input.value = String(current);
        value.replaceWith(input); input.focus(); input.select();
        let done = false;
        const accept = (cancel = false) => {
          if (done) return; done = true;
          const raw = input.value.trim(), number = Number(raw);
          if (!cancel && raw !== "" && Number.isFinite(number)) { actions.begin(); next = number; update(); actions.end(); }
          input.replaceWith(value);
        };
        input.addEventListener("blur", () => accept());
        input.addEventListener("keydown", event => { if (event.key === "Enter") accept(); if (event.key === "Escape") accept(true); });
      });
      const adjust = (sign: number) => { actions.begin(); next = current + sign * chip.step; update(); actions.end(); };
      const minus = studioButton("−", () => adjust(-1), "rsa-step");
      const plus = studioButton("+", () => adjust(1), "rsa-step");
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
}

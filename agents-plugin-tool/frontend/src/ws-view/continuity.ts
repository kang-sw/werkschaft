import type { ViewInstance, ViewState } from "./types.ts";

// Only explicit choices cross a live replacement. Never replay the entire DSL
// state (including defaults), a DOM locator, or an index in source order.
export type Choice = [view: string, kind: string, control: string, name: string, target: string, value: string];
type DiagramChoice = "node" | "scene" | "beat";
type RestoreDiagram = (control: DiagramChoice, value: string) => boolean;
const limit = 32;

function valid(row: unknown): row is Choice {
  if (!Array.isArray(row) || row.length !== 6) return false;
  for (const s of row) if (typeof s !== "string" || s.length > 128) return false;
  return /^(tab|set|toggle|node|scene|beat)$/.test(row[2]);
}

export function createContinuity(root: Element, state: ViewState, sync: () => void) {
  const key = root.getAttribute("key") || root.getAttribute("id") || "";
  const kind = root.getAttribute("kind") || root.getAttribute("type") || "";
  const choices = new Map<string, Choice>();
  const tabs = new Map<string, Map<string, string | null>>();
  const actions = new Set<string>();
  const diagrams = new Map<string, { type: string; apply: RestoreDiagram } | null>();
  let notify: ((reset: boolean) => void) | undefined;
  let detach: (() => void) | undefined;
  let disposed = false;

  function save(control: string, name: string, target: string, value: string) {
    const row: Choice = [key, kind, control, name, target, value];
    const slot = (control === "tab" || control === "toggle" || control === "set" ? "state" : control) + ":" + name;
    choices.delete(slot);
    if (!valid(row)) return;
    if (choices.size === limit) choices.delete(choices.keys().next().value!);
    choices.set(slot, row);
  }

  return {
    key,
    listen(listener: (reset: boolean) => void, remove: () => void) {
      notify = listener;
      detach = remove;
    },
    destroy() {
      disposed = true;
      notify = undefined;
      detach?.();
      detach = undefined;
      choices.clear();
      tabs.clear();
      actions.clear();
      diagrams.clear();
    },
    tab(name: string, target: string, value: string) {
      let values = tabs.get(name);
      if (!values) tabs.set(name, values = new Map());
      if (target) values.set(target, values.has(target) ? null : value);
    },
    action(control: "set" | "toggle", name: string, target: string) {
      actions.add(JSON.stringify([control, name, target]));
    },
    invalidate(control: DiagramChoice, name: string) {
      if (choices.delete(control + ":" + name)) notify?.(true);
    },
    diagram(name: string, type: string, apply: RestoreDiagram) {
      diagrams.set(name, diagrams.has(name) ? null : { type, apply });
      return (control: DiagramChoice, value: string) => {
        if (disposed || !diagrams.get(name)) return;
        save(control, name, type, value);
        notify?.(false);
      };
    },
    choose(control: "tab" | "set" | "toggle", name: string, target: string, publish = true) {
      if (disposed) return;
      // A label-only tab may have a different numeric value after a reorder.
      save(control, name, target, control === "tab" ? "" : state[name]!);
      if (publish) notify?.(false);
    },
    snapshot(): Choice[] {
      return Array.from(choices.values(), row => [...row]);
    },
    restore(rows: unknown): boolean {
      if (disposed || !Array.isArray(rows) || rows.length > limit) return true;
      let reset = false, changed = false;
      for (const row of rows) {
        if (!valid(row) || row[0] !== key || row[1] !== kind) { reset = true; continue; }
        const [, , control, name, target, value] = row;
        if (control === "node" || control === "scene" || control === "beat") {
          const diagram = diagrams.get(name);
          if (!diagram || diagram.type !== target || !diagram.apply(control, value)) { reset = true; continue; }
        } else {
          // A replacement must itself declare this exact assignment. Restoring
          // a choice never dispatches a click or executes any authored action.
          const next = control === "tab" ? tabs.get(name)?.get(target) :
            actions.has(JSON.stringify([control, name, target])) &&
            (value === target || (control === "toggle" && !value)) ? value : null;
          if (next == null || !name || /^(?:__proto__|constructor|prototype)$/.test(name)) { reset = true; continue; }
          state[name] = next;
          changed = true;
        }
        save(control, name, target, value);
      }
      if (changed) sync();
      return reset;
    }
  };
}

export type ViewContinuity = ReturnType<typeof createContinuity>;

export interface ViewBridge {
  restore(rows: unknown): void;
  publish(rows: Choice[], reset: boolean): void;
}

/** One registry per sandbox document. Ambiguous roots never exchange state. */
export function bindContinuity(instances: ViewInstance[], bridge: ViewBridge): void {
  const byKey = new Map<string, ViewContinuity | null>();
  let recent: Choice[] = [];
  for (const { continuity: view } of instances) {
    if (!view.key && instances.length !== 1) continue;
    byKey.set(view.key, byKey.has(view.key) ? null : view);
  }
  function remember(view: ViewContinuity) {
    recent = recent.filter(row => row[0] !== view.key).concat(view.snapshot()).slice(-limit);
  }
  function publish(reset: boolean) {
    bridge.publish(recent, reset);
  }
  let edited = false;
  for (const view of byKey.values()) view?.listen(reset => {
    if (!reset) edited = true;
    remember(view);
    publish(reset);
  }, () => {
    byKey.delete(view.key);
    recent = recent.filter(row => row[0] !== view.key);
  });
  bridge.restore = rows => {
    if (edited) { publish(false); return; }
    if (!Array.isArray(rows) || rows.length > limit || !rows.every(valid)) return;
    const grouped = new Map<string, Choice[]>();
    for (const row of rows) {
      let group = grouped.get(row[0]);
      if (!group) grouped.set(row[0], group = []);
      group.push(row);
    }
    let reset = false;
    for (const [key, group] of grouped) {
      const view = byKey.get(key);
      if (!view) { reset = true; continue; }
      if (view.restore(group)) reset = true;
      remember(view);
    }
    publish(reset);
  };
}

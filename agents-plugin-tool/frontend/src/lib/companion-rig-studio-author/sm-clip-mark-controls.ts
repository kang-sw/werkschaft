import type { StudioAsset } from "./asset.ts";
import type { StudioBridge, StudioClipAPI } from "./bridge.ts";
import { studioButton, studioNode } from "./inspector.ts";
import { SIM_PRESETS } from "./sm-presets.ts";
import type { SimSession } from "./sm-session.ts";

export type StudioClipMarks = {
  keys(): readonly string[];
  selected(): string;
  revision(): string;
  cached(key: string): StudioAsset | null | undefined;
  load(key: string): Promise<StudioAsset | null>;
};

export function studioClipMarks(S: StudioBridge, api: StudioClipAPI): StudioClipMarks {
  return {
    keys: () => [...new Set([...S.state.items.values()].filter(i => i.kind === "clip-v2").map(i => i.key)
      .concat(S.state.boot.stdRefs ?? []))],
    selected: () => S.state.selectedKey,
    revision: () => S.state.rev,
    cached: key => S.state.items.get(key)?.v2Asset,
    async load(key) {
      if (!S.state.packInfo) return null;
      return api.open({ id: S.state.packInfo.id, rev: S.state.rev, manifest: S.state.manifest }, key);
    },
  };
}

/** Manual marks use the compiled millisecond grid, including unsaved drafts. */
export function mountClipMarkControls(session: SimSession, source?: StudioClipMarks) {
  const node = studioNode("div", "rsa-sim-body");
  const clip = studioNode("select") as HTMLSelectElement;
  const mark = studioNode("select") as HTMLSelectElement;
  clip.dataset.simField = "clip"; mark.dataset.simField = "mark";
  clip.setAttribute("aria-label", "Clip"); mark.setAttribute("aria-label", "Mark");
  const heading = studioNode("span", "rsa-sim-group-label", "clip:mark");
  let generation = 0, selected = "", revision = "", signature = "";
  let asset: StudioAsset | null | undefined;
  let marks: readonly { name: string; tick: number }[] = [];
  const preset = SIM_PRESETS.find(p => p.id === "clip_mark")!;
  const fire = () => {
    const entry = marks[Number(mark.value)];
    if (!entry || !clip.value || button.disabled) return;
    void session.preset({ ...preset, event: { kind: "clip:mark", payload: {
      clip: clip.value, mark: entry.name, timeSec: entry.tick / 1000,
    } } });
  };
  const button = studioButton("clip:mark", fire, "rs-tbtn rsa-sim-chip");
  button.dataset.simPreset = "clip_mark";
  button.disabled = true;
  node.append(heading, clip, mark, button);

  async function load(): Promise<void> {
    const mine = ++generation, key = clip.value;
    marks = []; mark.replaceChildren(); button.disabled = true;
    try {
      const loaded = source?.cached(key) ?? await source?.load(key);
      if (mine !== generation || key !== clip.value) return;
      asset = loaded;
      marks = asset?.program.clips.get(asset.program.closure.root)?.marks ?? [];
      mark.replaceChildren(...marks.map((m, i) => {
        const option = studioNode("option", "", m.name + " · " + (m.tick / 1000).toFixed(3) + "s") as HTMLOptionElement;
        option.value = String(i); return option;
      }));
      mark.value = marks.length ? "0" : "";
    } catch { if (mine !== generation) return; }
    button.disabled = !marks.length || !session.view().pack || session.view().busy;
  }
  function sync(): void {
    const keys = source?.keys() ?? [], next = JSON.stringify(keys), rev = source?.revision() ?? "";
    const selection = source?.selected() ?? "";
    if (next !== signature || rev !== revision || selection !== selected) {
      const previous = clip.value;
      signature = next; revision = rev;
      clip.replaceChildren(...keys.map(key => {
        const option = studioNode("option", "", key) as HTMLOptionElement;
        option.value = key; return option;
      }));
      clip.value = selection !== selected && keys.includes(selection) ? selection
        : keys.includes(previous) ? previous : keys.includes(selection) ? selection : keys[0] ?? "";
      selected = selection;
      void load();
    } else if (source?.cached(clip.value) && source.cached(clip.value) !== asset) void load();
    const view = session.view();
    button.disabled = !marks.length || !view.pack || view.busy;
  }
  clip.addEventListener("change", () => void load());
  session.onChange(sync);
  sync();
  return { node, button, fire, sync };
}

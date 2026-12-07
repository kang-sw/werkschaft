import { SIM_PRESETS } from "./sm-presets.ts";
import { SIM_ENUM_FIELDS } from "./sm-update-presets.ts";
import { studioButton, studioNode } from "./inspector.ts";
import type { SimSession } from "./sm-session.ts";

/** Structured metadata controls share the preset defaults and DTO validator. */
export function mountSimEventControls(session: SimSession): HTMLElement {
  const root = studioNode("details", "rsa-sim-details");
  root.append(studioNode("summary", "", "Event fields"));
  const choose = studioNode("select") as HTMLSelectElement;
  choose.setAttribute("aria-label", "Event preset");
  const presets = SIM_PRESETS.filter(p => p.event && p.id !== "clip_mark");
  for (const preset of presets) {
    const option = studioNode("option", "", preset.event!.kind + " · " + preset.id) as HTMLOptionElement;
    option.value = preset.id;
    choose.append(option);
  }
  const fields = studioNode("div", "rsa-sim-body");
  let payload: Record<string, unknown> = {};
  function render(): void {
    const preset = presets.find(p => p.id === choose.value) ?? presets[0]!;
    payload = { ...preset.event!.payload };
    fields.replaceChildren();
    for (const [key, value] of Object.entries(payload)) {
      const label = studioNode("label", "", key + " ");
      const choices = SIM_ENUM_FIELDS[key] ?? (typeof value === "boolean" ? ["true", "false"] : undefined);
      if (key === "knock") {
        // Classified presets keep their structured host-equivalent payload.
        label.append(studioNode("span", "", JSON.stringify(value)));
      } else if (choices) {
        const input = studioNode("select") as HTMLSelectElement;
        input.setAttribute("aria-label", key);
        for (const choice of choices) {
          const option = studioNode("option", "", choice) as HTMLOptionElement;
          option.value = choice;
          input.append(option);
        }
        input.value = String(value);
        input.addEventListener("change", () => { payload[key] = typeof value === "boolean" ? input.value === "true" : input.value; });
        label.append(input);
      } else {
        const input = studioNode("input") as HTMLInputElement;
        input.type = typeof value === "number" ? "number" : "text";
        input.value = String(value);
        input.maxLength = 64;
        if (input.type === "number") { input.min = "0"; input.step = "any"; }
        input.setAttribute("aria-label", key);
        input.addEventListener("input", () => { payload[key] = typeof value === "number" ? Number(input.value) : input.value; });
        label.append(input);
      }
      fields.append(label);
    }
  }
  choose.addEventListener("change", render);
  const dispatch = studioButton("Dispatch event", () => {
    const preset = presets.find(p => p.id === choose.value) ?? presets[0]!;
    void session.custom(JSON.stringify({ kind: preset.event!.kind, payload }));
  });
  dispatch.dataset.simAction = "dispatch-fields";
  choose.value = presets[0]!.id;
  root.append(choose, fields, dispatch);
  render();
  return root;
}

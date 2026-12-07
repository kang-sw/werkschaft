import { button, el } from "./ui-dom.ts";
import type { Translate } from "./ui-strings.ts";

export type HostColors = Record<string, string>;
// Mid-tone accents remain distinguishable as tonal washes in either theme.
export const hostPalette = ["#6989c9", "#b0789f", "#5c9988", "#b58b59", "#8f80bc", "#599aa9", "#bd7d70", "#929b59"] as const;
export function validHostColor(value: unknown): value is string {
  return typeof value === "string" && /^#[0-9a-f]{6}$/i.test(value);
}
export function hostColor(hostId: string, overrides: HostColors = {}): string {
  if (Object.hasOwn(overrides, hostId) && validHostColor(overrides[hostId])) return overrides[hostId]!;
  let hash = 2166136261;
  for (const ch of hostId) hash = Math.imul(hash ^ ch.charCodeAt(0), 16777619);
  return hostPalette[(hash >>> 0) % hostPalette.length]!;
}
export function applyHostColor(node: HTMLElement, hostId: string | undefined, colors: HostColors = {}): void {
  node.style.setProperty("--rc-host-color", hostId ? hostColor(hostId, colors) : "var(--wb-muted-fg)");
  node.dataset.hostColored = String(!!hostId);
}
export function createHostColorPicker(doc: Document, hostId: string, t: Translate, save: (color?: string) => void) {
  const element = el(doc, "details", "rc-host-colors");
  element.append(el(doc, "summary", "", t("PC 색상")));
  const swatches = el(doc, "div", "rc-color-swatches");
  const buttons = hostPalette.map(color => {
    const swatch = button(doc, "", () => save(color), "rc-color-swatch");
    swatch.style.setProperty("--rc-swatch", color);
    swatch.title = `${t("PC 색상")} ${color}`; swatch.setAttribute("aria-label", swatch.title);
    swatches.append(swatch); return swatch;
  });
  const label = el(doc, "label", "rc-color-custom", t("사용자 지정 색상"));
  const input = el(doc, "input"); input.type = "color"; input.setAttribute("aria-label", t("사용자 지정 색상"));
  input.addEventListener("input", () => save(input.value)); label.append(input);
  element.append(swatches, label, button(doc, t("자동 색상 복원"), () => save()));
  return { element, update(colors: HostColors) {
    input.value = hostColor(hostId, colors);
    buttons.forEach((btn, i) => btn.setAttribute("aria-pressed", String(colors[hostId] === hostPalette[i])));
  } };
}

import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import {
  BACKDROP_ORDER,
  backdropLabel,
  mountStudioBackdrop,
  paintBackdrop,
  resolveBackdrop,
  studioBackdrop,
} from "./backdrop.ts";
import type { BackgroundId, BackgroundSpec } from "./backdrop.ts";

class MockElement extends EventTarget {
  id = "";
  title = "";
  dataset: Record<string, string> = {};
  attrs = new Map<string, string>();
  props = new Map<string, string>();
  style = {
    background: "",
    setProperty: (name: string, value: string) => {
      this.props.set(name, value);
    },
    getPropertyValue: (name: string) => this.props.get(name) ?? "",
  };
  onMutate?: () => void;
  setAttribute(name: string, value: string) {
    this.attrs.set(name, value);
    if (name === "data-theme") this.onMutate?.();
  }
  getAttribute(name: string) {
    return this.attrs.get(name) ?? null;
  }
}

class MockObserver {
  private cb: () => void;
  targets: MockElement[] = [];
  constructor(cb: () => void) {
    this.cb = cb;
  }
  observe(target: MockElement) {
    this.targets.push(target);
    const prev = target.onMutate;
    target.onMutate = () => {
      prev?.();
      this.cb();
    };
  }
}

function makeDoc(options: {
  htmlTheme?: string;
  appTheme?: string;
  stageBgDark?: string;
  stageBgLight?: string;
} = {}) {
  const html = new MockElement();
  if (options.htmlTheme) html.attrs.set("data-theme", options.htmlTheme);
  const app = new MockElement();
  app.id = "studioApp";
  if (options.appTheme) app.attrs.set("data-theme", options.appTheme);
  const vp = new MockElement();
  vp.id = "vp";
  const btn = new MockElement();
  btn.id = "btnStudioBackdrop";
  btn.title = "Studio backdrop";
  btn.setAttribute("aria-label", "Studio backdrop");

  const byId = new Map<string, MockElement>([
    ["studioApp", app],
    ["vp", vp],
    ["btnStudioBackdrop", btn],
  ]);

  const doc = {
    documentElement: html,
    getElementById: (id: string) => byId.get(id) ?? null,
    defaultView: {
      MutationObserver: MockObserver,
      getComputedStyle: (el: MockElement) => ({
        getPropertyValue: (prop: string) => {
          if (prop !== "--rs-stage-bg") return "";
          const light = html.getAttribute("data-theme") === "light" || app.getAttribute("data-theme") === "light";
          if (el === vp || el === app || el === html) {
            return light ? (options.stageBgLight ?? "") : (options.stageBgDark ?? "");
          }
          return "";
        },
      }),
    },
  } as unknown as Document;

  return { doc, html, app, vp, btn };
}

test("studioBackdrop is a per-document singleton that cycles viewport -> mid-gray -> light -> dark -> viewport", () => {
  const { doc } = makeDoc();
  const state = studioBackdrop(doc);
  assert.equal(studioBackdrop(doc), state);
  assert.notEqual(studioBackdrop(makeDoc().doc), state);

  const seen: BackgroundId[] = [];
  const unsub = state.subscribe(() => seen.push(state.id()));
  assert.equal(state.id(), "viewport");
  assert.equal(state.get().centerX, 0.5);
  assert.equal(state.get().centerY, 0.42);
  assert.equal(state.get().stops.length, 3);

  state.cycle();
  assert.equal(state.id(), "mid-gray");
  assert.equal(state.get().css, "radial-gradient(ellipse at 50% 42%, #5c6270 0%, #434854 100%)");
  assert.deepEqual(state.get().stops, [[0, "#5c6270"], [1, "#434854"]]);
  assert.equal(state.get().ink, "#e7e7e4");

  state.cycle();
  assert.equal(state.id(), "light");
  assert.equal(state.get().css, "radial-gradient(ellipse at 50% 42%, #f4f4ef 0%, #e4e5e0 68%, #dadbd5 100%)");
  assert.deepEqual(state.get().stops, [[0, "#f4f4ef"], [0.68, "#e4e5e0"], [1, "#dadbd5"]]);
  assert.equal(state.get().ink, "#1b1d22");

  state.cycle();
  assert.equal(state.id(), "dark");
  assert.equal(state.get().css, "radial-gradient(ellipse at 50% 42%, #232732 0%, #16181f 62%, #111216 100%)");
  assert.deepEqual(state.get().stops, [[0, "#232732"], [0.62, "#16181f"], [1, "#111216"]]);
  assert.equal(state.get().ink, "#e7e7e4");

  state.cycle();
  assert.equal(state.id(), "viewport");
  assert.deepEqual(seen, ["mid-gray", "light", "dark", "viewport"]);

  unsub();
  state.cycle();
  assert.deepEqual(seen, ["mid-gray", "light", "dark", "viewport"]);
  assert.deepEqual([...BACKDROP_ORDER], ["viewport", "mid-gray", "light", "dark"]);
});

test("resolveBackdrop resolves minimal no-DOM docs safely and parses live --rs-stage-bg including midpoint stops", () => {
  const bareDoc = { getElementById: () => null } as unknown as Document;
  const fallback = studioBackdrop(bareDoc).get();
  assert.equal(fallback.ink, "#e7e7e4");
  assert.deepEqual(fallback.stops, [[0, "#232732"], [0.62, "#16181f"], [1, "#111216"]]);

  const darkPreset = resolveBackdrop("dark");
  assert.deepEqual(darkPreset, {
    css: "radial-gradient(ellipse at 50% 42%, #232732 0%, #16181f 62%, #111216 100%)",
    stops: [[0, "#232732"], [0.62, "#16181f"], [1, "#111216"]],
    centerX: 0.5,
    centerY: 0.42,
    ink: "#e7e7e4",
  });

  const live = resolveBackdrop("viewport", {
    stageCss: "radial-gradient(ellipse at 50% 42%, rgb(35, 39, 50) 0%, rgb(22, 24, 31) 62%, rgb(17, 18, 22) 100%)",
  });
  assert.equal(live.centerX, 0.5);
  assert.equal(live.centerY, 0.42);
  assert.equal(live.ink, "#e7e7e4");
  assert.deepEqual(live.stops, [
    [0, "rgb(35, 39, 50)"],
    [0.62, "rgb(22, 24, 31)"],
    [1, "rgb(17, 18, 22)"],
  ]);

  const implicitAndHint = resolveBackdrop("viewport", {
    stageCss: "radial-gradient(ellipse at 50% 42%, #000000 0%, 25%, #ffffff 100%)",
  });
  assert.deepEqual(implicitAndHint.stops, [
    [0, "#000000"],
    [0.25, "#808080"],
    [1, "#ffffff"],
  ]);

  const unpositioned = resolveBackdrop("viewport", {
    stageCss: "radial-gradient(ellipse at 50% 42%, #fafafa, #cccccc, #999999)",
  });
  assert.deepEqual(unpositioned.stops, [
    [0, "#fafafa"],
    [0.5, "#cccccc"],
    [1, "#999999"],
  ]);
  assert.equal(unpositioned.ink, "#1b1d22");
});

test("paintBackdrop paints solid fast-path without save/restore and matches CSS ellipse farthest-corner at 50% 42%", () => {
  const solidOps: unknown[] = [];
  const solidCtx = {
    fillStyle: "" as unknown,
    fillRect(this: CanvasRenderingContext2D, x: number, y: number, w: number, h: number) {
      solidOps.push([this.fillStyle, x, y, w, h]);
    },
  } as unknown as CanvasRenderingContext2D;
  paintBackdrop(solidCtx, 1024, 1024, { css: "#16181d", stops: [[0, "#16181d"], [1, "#16181d"]], centerX: 0.5, centerY: 0.42, ink: "#e7e7e4" });
  assert.deepEqual(solidOps, [["#16181d", 0, 0, 1024, 1024]]);

  const ops: unknown[] = [];
  const stops: [number, string][] = [];
  const gradCtx = {
    fillStyle: "" as unknown,
    save() { ops.push(["save"]); },
    restore() { ops.push(["restore"]); },
    translate(x: number, y: number) { ops.push(["translate", x, y]); },
    scale(x: number, y: number) { ops.push(["scale", x, y]); },
    createRadialGradient(x0: number, y0: number, r0: number, x1: number, y1: number, r1: number) {
      ops.push(["radial", x0, y0, r0, x1, y1, r1]);
      return {
        addColorStop(offset: number, color: string) {
          stops.push([offset, color]);
        },
      };
    },
    fillRect(this: CanvasRenderingContext2D, x: number, y: number, w: number, h: number) {
      ops.push(["fillRect", x, y, w, h]);
    },
  } as unknown as CanvasRenderingContext2D;

  const spec: BackgroundSpec = resolveBackdrop("viewport", "dark");
  paintBackdrop(gradCtx, 1024, 1024, spec);

  const cx = 512;
  const cy = 0.42 * 1024;
  const rx = 512 * Math.SQRT2;
  const ry = (1024 - cy) * Math.SQRT2;
  const r = Math.max(rx, ry);
  const sx = rx / r;
  const sy = ry / r;

  assert.deepEqual(ops[0], ["save"]);
  assert.deepEqual(ops[1], ["translate", cx, cy]);
  assert.equal((ops[2] as unknown[])[0], "scale");
  assert.ok(Math.abs(((ops[2] as number[])[1]!) - sx) < 1e-12);
  assert.ok(Math.abs(((ops[2] as number[])[2]!) - sy) < 1e-12);
  assert.deepEqual(ops[3], ["radial", 0, 0, 0, 0, 0, r]);
  assert.deepEqual(stops, [[0, "#232732"], [0.62, "#16181f"], [1, "#111216"]]);
  const fill = ops[4] as [string, number, number, number, number];
  assert.equal(fill[0], "fillRect");
  assert.ok(Math.abs(cx + sx * fill[1]) < 1e-9);
  assert.ok(Math.abs(cy + sy * fill[2]) < 1e-9);
  assert.ok(Math.abs(sx * fill[3] - 1024) < 1e-9);
  assert.ok(Math.abs(sy * fill[4] - 1024) < 1e-9);
  assert.deepEqual(ops[5], ["restore"]);
});

test("mountStudioBackdrop syncs swatch/#vp and follows html & #studioApp data-theme toggles only for viewport", () => {
  const { doc, html, app, vp, btn } = makeDoc({
    stageBgDark: "radial-gradient(ellipse at 50% 42%, #232732 0%, #16181f 62%, #111216 100%)",
    stageBgLight: "radial-gradient(ellipse at 50% 42%, #f4f4ef 0%, #e4e5e0 68%, #dadbd5 100%)",
  });

  const state = mountStudioBackdrop(doc);
  // Idempotent remount should not duplicate handlers.
  assert.equal(mountStudioBackdrop(doc), state);

  assert.equal(vp.dataset.backgroundId, "viewport");
  assert.equal(btn.dataset.backgroundId, "viewport");
  assert.match(vp.style.background, /#232732/);
  assert.equal(btn.style.getPropertyValue("--rsa-backdrop"), vp.style.background);

  // Toggle theme on #studioApp while preset is viewport -> follows live.
  app.setAttribute("data-theme", "light");
  assert.match(vp.style.background, /#f4f4ef/);
  assert.deepEqual(state.get().stops, [[0, "#f4f4ef"], [0.68, "#e4e5e0"], [1, "#dadbd5"]]);

  // Toggle back on html -> follows live.
  app.setAttribute("data-theme", "dark");
  html.setAttribute("data-theme", "light");
  assert.match(vp.style.background, /#f4f4ef/);
  html.setAttribute("data-theme", "dark");
  assert.match(vp.style.background, /#232732/);

  // Click button once -> mid-gray; theme toggles must NOT alter fixed presets.
  btn.dispatchEvent(new Event("click"));
  assert.equal(state.id(), "mid-gray");
  assert.equal(vp.dataset.backgroundId, "mid-gray");
  assert.equal(vp.style.background, "radial-gradient(ellipse at 50% 42%, #5c6270 0%, #434854 100%)");
  assert.equal(btn.style.getPropertyValue("--rsa-backdrop"), "radial-gradient(ellipse at 50% 42%, #5c6270 0%, #434854 100%)");

  let notified = 0;
  state.subscribe(() => notified++);
  html.setAttribute("data-theme", "light");
  app.setAttribute("data-theme", "light");
  assert.equal(notified, 0);
  assert.equal(vp.style.background, "radial-gradient(ellipse at 50% 42%, #5c6270 0%, #434854 100%)");

  // Cycle light -> dark -> viewport picks up current light theme immediately.
  btn.dispatchEvent(new Event("click"));
  assert.equal(state.id(), "light");
  assert.equal(vp.style.background, "radial-gradient(ellipse at 50% 42%, #f4f4ef 0%, #e4e5e0 68%, #dadbd5 100%)");

  btn.dispatchEvent(new Event("click"));
  assert.equal(state.id(), "dark");
  assert.equal(vp.style.background, "radial-gradient(ellipse at 50% 42%, #232732 0%, #16181f 62%, #111216 100%)");

  btn.dispatchEvent(new Event("click"));
  assert.equal(state.id(), "viewport");
  assert.match(vp.style.background, /#f4f4ef/);
});

test("backdropLabel uses wsT when present and falls back cleanly without wsT", () => {
  const { doc } = makeDoc();
  const state = studioBackdrop(doc);
  assert.equal(backdropLabel(state), "js.companion.rig_studio.backdrop.label: js.companion.rig_studio.backdrop.viewport");
  assert.equal(state.label(), backdropLabel(state));

  const g = globalThis as { window?: { wsT?: (key: string, ...args: (string | number)[]) => string } };
  const prevWindow = g.window;
  g.window = {
    wsT(key, ...args) {
      if (key === "js.companion.rig_studio.backdrop.mid_gray") return "Mid-gray";
      if (key === "js.companion.rig_studio.backdrop.tooltip") return `Studio backdrop: ${args[0]}`;
      return key;
    },
  };
  try {
    state.cycle();
    assert.equal(backdropLabel(state), "Studio backdrop: Mid-gray");
  } finally {
    g.window = prevWindow;
  }
});

test("template and markup stylesheet wire #btnStudioBackdrop, .rsa-backdrop, and #studioMarkupBackground under 40960B", () => {
  const tmpl = readFileSync(new URL("../../../../internal/wsdashboard/assets/companion-rig-studio.tmpl", import.meta.url), "utf8");
  const css = readFileSync(new URL("../../../../internal/wsdashboard/assets/dashboard-companion-rig-studio-markup.css", import.meta.url), "utf8");
  const mod = readFileSync(new URL("./backdrop.ts", import.meta.url), "utf8");

  assert.match(tmpl, /id="btnStudioBackdrop"/);
  assert.match(tmpl, /class="rs-btn rsa-backdrop"/);
  assert.match(tmpl, /js\.companion\.rig_studio\.backdrop\.label/);
  assert.match(css, /\.rsa-backdrop::before/);
  assert.match(css, /#studioMarkupBackground/);

  for (const [name, content] of [["companion-rig-studio.tmpl", tmpl], ["dashboard-companion-rig-studio-markup.css", css], ["backdrop.ts", mod]] as const) {
    assert.ok(Buffer.byteLength(content, "utf8") < 40960, `${name} exceeds 40960 bytes`);
  }
});

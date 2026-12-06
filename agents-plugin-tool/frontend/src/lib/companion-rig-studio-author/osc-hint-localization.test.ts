import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { runInNewContext } from "node:vm";
import { validateClipV2 } from "../companion-clip-v2/validate.ts";
import { bindGizmo } from "./gizmo.ts";
import { cueTransformCapability } from "./transform-capability.ts";
import { createSelectionController } from "./selection-controller.ts";
import { mountContextStrip } from "./context-strip.ts";
import { renderStudioInspector } from "./inspector.ts";
import { groupTimeline } from "./timeline.ts";

function docWith(step: unknown[]) {
  return validateClipV2(JSON.stringify({
    schema: "ws-companion-clip/v2",
    key: "osc_hint",
    dur: 1,
    steps: [["at", 0], step],
  })).document;
}

class DomNode {
  children: DomNode[] = [];
  parent?: DomNode;
  hidden = false;
  disabled = false;
  textContent = "";
  className = "";
  title = "";
  value = "";
  type = "";
  dataset: Record<string, string> = {};
  attrs = new Map<string, string>();
  classes = new Set<string>();
  listeners: ((event: { detail: number }) => void)[] = [];
  classList = {
    contains: (name: string) => this.className.split(/\s+/).includes(name) || this.classes.has(name),
    add: (...names: string[]) => names.forEach(n => this.classes.add(n)),
    remove: (...names: string[]) => names.forEach(n => this.classes.delete(n)),
    toggle: (name: string, on?: boolean) => {
      const next = on ?? !this.classes.has(name);
      if (next) this.classes.add(name); else this.classes.delete(name);
      return next;
    },
  };
  constructor(children: DomNode[] = []) { this.children = children; }
  append(...nodes: DomNode[]) { for (const n of nodes) { n.parent = this; this.children.push(n); } }
  replaceChildren(...nodes: DomNode[]) { this.children = []; this.append(...nodes); }
  setAttribute(name: string, value: string) { this.attrs.set(name, value); }
  removeAttribute(name: string) { this.attrs.delete(name); }
  getAttribute(name: string) { return this.attrs.get(name) ?? null; }
  addEventListener(_: string, fn: (event: { detail: number }) => void) { this.listeners.push(fn); }
  blur() {}
  querySelectorAll(selector: string): DomNode[] {
    if (selector.startsWith("[")) {
      const attr = /\[([\w-]+)\]/.exec(selector)![1]!.replace(/^data-/, "").replace(/-(\w)/g, (_, c: string) => c.toUpperCase());
      return this.children.filter(child => attr in child.dataset);
    }
    const cls = selector.slice(1);
    return this.children.flatMap(n => [...(n.classList.contains(cls) ? [n] : []), ...n.querySelectorAll(selector)]);
  }
}

test("osc-driven IK binds with expression reason while anchored osc IK remains offset-editable", () => {
  const oscIk = docWith(["ik", "hand_r", [
    "rel", "shoulder_r",
    ["add", -0.25, ["osc", 0.055, 1.35, 0.35]],
    ["add", 0.054, ["osc", 0.006, 2.7, 0.95]],
    ["add", 0.36, ["osc", 0.025, 1.35, 0.35]],
  ], { rot: [-76, ["add", 90, ["osc", 18, 1.35, 0.22]], -4] }]);
  const binding = bindGizmo(oscIk, 1, "target");
  assert.equal(binding.mode, "readonly");
  assert.equal(binding.reason, "Target is driven by an expression");

  const cap = cueTransformCapability(oscIk, 1, "target", false);
  assert.equal(cap.translate, false);
  assert.equal(cap.rotate, false);
  assert.equal(cap.translateReason, "js.companion.rig_studio.strip.reason.target_expression");
  assert.equal(cap.rotateReason, "js.companion.rig_studio.strip.reason.rot_expression");

  const anchoredOsc = docWith(["ik", "hand_r", ["uv_of", "phone#screen", ["add", 0.5, ["osc", 0.1, 0.8]], 0.58, 0.014]]);
  assert.equal(bindGizmo(anchoredOsc, 1, "target").mode, "offset");
  assert.equal(cueTransformCapability(anchoredOsc, 1, "target", false).translate, true);
});

test("context strip, inspector, and timeline vpHint localize osc-driven IK inline hints across locales", () => {
  const bundle = JSON.parse(readFileSync(new URL("../../../../internal/wsi18n/supplemental/rig_studio_hints.json", import.meta.url), "utf8")) as Record<string, Record<string, string>>;
  const ko: Record<string, string> = { ...(bundle.ko ?? {}), "js.companion.rig_studio.hint.ik": "손 IK 타깃 드래그 · 화면 회전으로 확인 · 스크롤로 확대/축소" };
  const en = bundle.en!;
  const wsT = (key: string, ...args: (string | number)[]) => {
    let out = ko[key] ?? key;
    args.forEach((arg, idx) => { out = out.replace(`{${idx}}`, String(arg)); });
    return out;
  };
  Object.assign(globalThis, {
    window: { wsT },
    document: { createElement: () => new DomNode() },
  });
  try {
    const oscIk = docWith(["ik", "hand_r", ["rel", "shoulder_r", ["add", -0.2, ["osc", 0.05, 1]], 0.1, 0.3], {
      rot: [0, ["osc", 10, 1], 0],
    }]);
    const literalIk = docWith(["ik", "hand_l", ["rel", "hips", -0.2, 1.0, 0.3]]);

    // 1. Context strip inline #stripHint
    const btn = (key: string, value: string) => Object.assign(new DomNode(), { dataset: { [key]: value } });
    const stripHint = new DomNode();
    const stripNodes: Record<string, DomNode> = {
      studioContextStrip: new DomNode(),
      stripIdentity: new DomNode(),
      stripEditTarget: new DomNode(),
      stripHint,
      stripSlot: new DomNode([btn("stripSlot", "target"), btn("stripSlot", "pole")]),
      stripXform: new DomNode([btn("stripMode", "translate"), btn("stripMode", "rotate")]),
    };
    const controller = createSelectionController();
    mountContextStrip(controller, {
      time: () => 0,
      pole: () => ({ available: false }),
      repose() {},
    }, { getElementById: (id: string) => stripNodes[id] ?? null } as unknown as Document);

    controller.selectCue({ atS: 0, opcode: "ik", target: "hand_r", slot: "target" }, 1, "target");
    controller.setCapability(cueTransformCapability(oscIk, 1, "target", false));
    assert.equal(stripHint.hidden, false);
    assert.equal(stripHint.textContent, ko["js.companion.rig_studio.strip.hint.expression"]);
    assert.notEqual(stripHint.textContent, en["js.companion.rig_studio.strip.hint.expression"]);
    assert.equal(stripHint.textContent.includes("js.companion"), false);

    controller.selectCue({ atS: 0, opcode: "ik", target: "hand_l", slot: "target" }, 1, "target");
    controller.setCapability(cueTransformCapability(literalIk, 1, "target", false));
    assert.equal(stripHint.hidden, true);
    assert.equal(stripHint.textContent, "");

    // 2. Inspector inline .rsa-cue-hint
    const oscRoot = new DomNode();
    renderStudioInspector(oscRoot as unknown as HTMLElement, oscIk, groupTimeline(oscIk)[0], false, oscIk, "", false, {
      begin() {}, end() {}, number() {}, async source() {}, cue() {}, metadata() {}, error(err) { throw err; },
    });
    const oscCueHint = oscRoot.querySelectorAll(".rsa-cue-hint")[0];
    assert.ok(oscCueHint, "osc-driven IK cue shows inline inspector hint");
    assert.equal(oscCueHint.textContent, ko["js.companion.rig_studio.author.expr_cue_hint"]);
    assert.notEqual(oscCueHint.textContent, en["js.companion.rig_studio.author.expr_cue_hint"]);

    const litRoot = new DomNode();
    renderStudioInspector(litRoot as unknown as HTMLElement, literalIk, groupTimeline(literalIk)[0], false, literalIk, "", false, {
      begin() {}, end() {}, number() {}, async source() {}, cue() {}, metadata() {}, error(err) { throw err; },
    });
    assert.equal(litRoot.querySelectorAll(".rsa-cue-hint").length, 0);

    // 3. Viewport bottom #vpHint in timeline script
    const vpHint = new DomNode();
    const host: Record<string, unknown> = { rigStudio: { isPackAuthorable: () => ({ ok: true }), SENTINEL_KEYS: [] } };
    const timelineSrc = readFileSync(new URL("../../../../internal/wsdashboard/assets/dashboard-companion-rig-studio-timeline.js", import.meta.url), "utf8");
    runInNewContext(timelineSrc, {
      window: { WsCompanion: host },
      document: { createDocumentFragment: () => new DomNode() },
      AbortController,
    });
    let currentCap = cueTransformCapability(oscIk, 1, "target", false);
    const items = new Map([["wave", { key: "wave", kind: "clip-v2", clip: oscIk, v2Asset: { duration: 1 }, readOnly: false }]]);
    const S = {
      state: { items, selectedKey: "wave", drawerMode: "timeline-v2", mode: "ik", packInfo: { id: "local", origin: { kind: "local" } } },
      ui: { vpHint, btnVpCreateOverride: new DomNode(), vpSentinelBanner: new DomNode(), vpSentinelBannerText: new DomNode() },
      tr: wsT,
      el: () => new DomNode(),
      author: { getSelection: () => ({ kind: "cue", slot: "target", capability: currentCap }) },
      showBanner() {}, showToast() {}, syncTopBar() {}, history: { recordSavedItem() {} },
    };
    const tl = (host._rigStudio as { mountTimeline(bridge: unknown): { updateHint(): void } }).mountTimeline(S);
    tl.updateHint();
    assert.equal(vpHint.textContent, ko["js.companion.rig_studio.hint.ik_expression"]);
    assert.notEqual(vpHint.textContent, ko["js.companion.rig_studio.hint.ik"]);

    currentCap = cueTransformCapability(literalIk, 1, "target", false);
    tl.updateHint();
    assert.equal(vpHint.textContent, ko["js.companion.rig_studio.hint.ik"]);
  } finally {
    delete (globalThis as { window?: unknown }).window;
    delete (globalThis as { document?: unknown }).document;
  }
});

import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { validateClipV2 } from "../companion-clip-v2/validate.ts";
import type { StudioBridge, StudioItem } from "./bridge.ts";
import { renderStudioInspector } from "./inspector.ts";
import { groupTimeline } from "./timeline.ts";
import { mountLimbPanel, formatLimbOwnerLabel } from "./limb-panel.ts";
import { createLimbTransactionController } from "./limb-transaction.ts";
import type { LimbTransactionHost } from "./limb-transaction.ts";
import { skeletonFixture } from "./multi-ik-fixture.ts";
import { compileClip, compileClosure } from "../companion-clip-v2/compile.ts";
import type { CompiledClip } from "../companion-clip-v2/compile.ts";
import { createPlayback } from "../companion-clip-v2/playback.ts";
import type { FrameSource } from "../companion-clip-v2/playback.ts";
import type { ValueInputs } from "../companion-clip-v2/value.ts";
import type { CaptureInputs } from "../companion-clip-v2/track.ts";
import type { CueIdentity } from "./gizmo.ts";

const localeBundle = JSON.parse(
  readFileSync(new URL("../../../../internal/wsi18n/supplemental/rig_studio_limbs.json", import.meta.url), "utf8"),
) as Record<string, Record<string, string>>;

class DomNode {
  children: DomNode[] = [];
  parentNode: DomNode | null = null;
  id = "";
  className = "";
  textContent = "";
  hidden = false;
  disabled = false;
  type = "";
  title = "";
  htmlFor = "";
  value = "";
  spellcheck = false;
  readOnly = false;
  checked = false;
  dataset: Record<string, string> = {};
  attrs = new Map<string, string>();
  classes = new Set<string>();
  listeners = new Map<string, Set<(event: unknown) => void>>();
  blurred = 0;
  classList = {
    contains: (name: string) => this.className.split(/\s+/).includes(name) || this.classes.has(name),
    add: (...names: string[]) => names.forEach(name => this.classes.add(name)),
    remove: (...names: string[]) => names.forEach(name => this.classes.delete(name)),
    toggle: (name: string, force?: boolean) => {
      const next = force ?? !this.classList.contains(name);
      if (next) this.classes.add(name); else this.classes.delete(name);
      return next;
    },
  };
  append(...nodes: DomNode[]) {
    for (const node of nodes) {
      if (node.parentNode) node.parentNode.children = node.parentNode.children.filter(c => c !== node);
      node.parentNode = this;
      this.children.push(node);
    }
  }
  replaceChildren(...nodes: DomNode[]) {
    for (const child of this.children) child.parentNode = null;
    this.children = [];
    this.append(...nodes);
  }
  remove() {
    if (this.parentNode) this.parentNode.children = this.parentNode.children.filter(c => c !== this);
    this.parentNode = null;
  }
  setAttribute(name: string, value: string) {
    this.attrs.set(name, value);
    if (name.startsWith("data-")) {
      this.dataset[name.slice(5).replace(/-(\w)/g, (_, c: string) => c.toUpperCase())] = value;
    }
  }
  removeAttribute(name: string) { this.attrs.delete(name); }
  getAttribute(name: string) { return this.attrs.get(name) ?? null; }
  addEventListener(type: string, fn: (event: unknown) => void) {
    if (!this.listeners.has(type)) this.listeners.set(type, new Set());
    this.listeners.get(type)!.add(fn);
  }
  removeEventListener(type: string, fn: (event: unknown) => void) {
    this.listeners.get(type)?.delete(fn);
  }
  blur() { this.blurred++; }
  click(detail = 1) {
    this.listeners.get("click")?.forEach(fn => fn({ detail, stopPropagation() {} }));
  }
  all(): DomNode[] { return [this, ...this.children.flatMap(c => c.all())]; }
  querySelector(selector: string): DomNode | null { return this.querySelectorAll(selector)[0] ?? null; }
  querySelectorAll(selector: string): DomNode[] {
    if (selector === "[data-bone]") return this.all().filter(n => n !== this && Boolean(n.dataset.bone || n.attrs.get("data-bone")));
    const attrMatch = /^\[([\w-]+)="([^"]+)"\]$/.exec(selector);
    if (attrMatch) {
      const key = attrMatch[1]!.replace(/^data-/, "").replace(/-(\w)/g, (_, c: string) => c.toUpperCase());
      return this.all().filter(n => n !== this && n.dataset[key] === attrMatch[2]);
    }
    if (selector.startsWith(".")) {
      const cls = selector.slice(1);
      return this.all().filter(n => n !== this && n.classList.contains(cls));
    }
    return [];
  }
}

function withLocale<T>(locale: string, run: () => T): T {
  const table = localeBundle[locale] ?? localeBundle.en!;
  const prevWin = (globalThis as { window?: unknown }).window;
  const prevDoc = (globalThis as { document?: unknown }).document;
  (globalThis as { window?: unknown }).window = {
    wsT: (key: string, ...args: (string | number)[]) => {
      let out = table[key] ?? key;
      args.forEach((arg, idx) => { out = out.replace(`{${idx}}`, String(arg)); });
      return out;
    },
  };
  (globalThis as { document?: unknown }).document = { createElement: () => new DomNode() };
  try { return run(); } finally {
    if (prevWin === undefined) delete (globalThis as { window?: unknown }).window;
    else (globalThis as { window?: unknown }).window = prevWin;
    if (prevDoc === undefined) delete (globalThis as { document?: unknown }).document;
    else (globalThis as { document?: unknown }).document = prevDoc;
  }
}

function createHarness(initialRaw: unknown, opts: { withStage?: boolean; selectedItem?: StudioItem | null } = {}) {
  let doc = validateClipV2(JSON.stringify(initialRaw), "limb_test").document;
  let snapshot = doc;
  let activeCue: CueIdentity | null = null;
  let playTime = 0.5;
  let selection: { kind: string; bone: string | null } = { kind: "none", bone: null };
  let stageBone: string | null = null;
  const avatar = skeletonFixture();
  const hostInputs: ValueInputs & CaptureInputs = {
    anchor: (name: string) => ({
      position: name === "hips" ? [0, 1, 0] : [0, 0, 0],
      rotation: [0, 0, 0, 1],
    }),
  };
  const commits: typeof doc[] = [];

  const strip = new DomNode(); strip.id = "studioContextStrip";
  const pane = new DomNode(); pane.id = "studioInspectorPane";
  const props = new DomNode(); props.id = "studioInspectorProperties";
  const inspBody = new DomNode();
  props.append(inspBody);
  pane.append(props);
  const roots: Record<string, DomNode> = {
    studioContextStrip: strip,
    studioInspectorPane: pane,
    studioInspectorProperties: props,
  };
  const mockDoc = {
    getElementById: (id: string) => roots[id] ?? null,
    createElement: () => new DomNode(),
  } as unknown as Document;

  let cachedDoc: typeof doc | null = null;
  let cachedTime = -1;
  let cachedCompiled: CompiledClip | null = null;
  let cachedSource: FrameSource | null = null;
  const getEval = () => {
    if (cachedDoc !== doc || cachedTime !== playTime || !cachedCompiled || !cachedSource) {
      cachedDoc = doc; cachedTime = playTime;
      const program = compileClosure({
        root: doc.key,
        clips: new Map([[doc.key, { source: "v2" as const, document: doc, refs: [] as const }]]),
      });
      cachedCompiled = program.clips.get(doc.key) ?? compileClip(doc, new Map());
      cachedSource = createPlayback(program).eval(playTime, hostInputs, { scrub: true }).sources[0]!;
    }
    return { clip: cachedCompiled, source: cachedSource };
  };
  const host: LimbTransactionHost = {
    context: () => {
      const { clip, source } = getEval();
      return {
        baseline: avatar.source,
        sources: [source],
        own: { source, clip, document: doc },
        host: hostInputs,
      };
    },
    document: () => doc,
    snapshot: () => snapshot,
    activeCue: () => activeCue,
    time: () => playTime,
    scope: () => `pack:${doc.key}`,
    writable: () => true,
    beginEdit() { snapshot = doc; },
    endEdit() {},
    preview(next) { doc = next; commits.push(next); return true; },
    restore(prev) { if (prev) doc = prev; return true; },
    ownerLabel: formatLimbOwnerLabel,
  };

  const limb = createLimbTransactionController(host);
  let selectedItem: StudioItem | null = opts.selectedItem !== undefined ? opts.selectedItem : {
    key: doc.key, kind: "clip-v2", clip: doc, v2Asset: null, readOnly: false,
  };
  const S = {
    state: { drawerMode: "timeline-v2", packInfo: { id: "local" }, playTime } as StudioBridge["state"],
    ui: { inspBody: inspBody as unknown as HTMLElement } as StudioBridge["ui"],
    isPackAuthorable: () => ({ ok: true }),
    getSelectedItem: () => selectedItem,
    author: { getSelection: () => selection } as StudioBridge["author"],
    ...(opts.withStage ? { stage: { getSelectedAuthorBone: () => stageBone } as StudioBridge["stage"] } : {}),
  } as unknown as StudioBridge;

  const panel = mountLimbPanel(S, limb, mockDoc);
  const byId = (id: string) => [...strip.all(), ...pane.all()].find(node => node.id === id)!;
  const renderInspector = () => {
    const group = groupTimeline(doc)[0];
    renderStudioInspector(inspBody as unknown as HTMLElement, doc, group, false, doc, "", false, {
      begin() {}, end() {}, number() {}, async source() {}, cue() {}, metadata() {}, error(err) { throw err; },
    }, { compact: true });
  };
  return {
    S, limb, panel, strip, pane, inspBody, byId, renderInspector, commits,
    get doc() { return doc; },
    setDoc(nextRaw: unknown) { doc = validateClipV2(JSON.stringify(nextRaw), "limb_test").document; cachedDoc = null; },
    setTime(t: number) { playTime = t; S.state.playTime = t; cachedTime = -1; },
    setActiveCue(cue: CueIdentity | null) { activeCue = cue; },
    setSelectedBone(bone: string | null) { selection = bone ? { kind: "bone", bone } : { kind: "none", bone: null }; stageBone = bone; },
    setSelectedItem(item: StudioItem | null) { selectedItem = item; },
  };
}

test("mounts cleanly before stage is ready and tracks drawer/item visibility", () => withLocale("en", () => {
  const f = createHarness({ schema: "ws-companion-clip/v2", key: "limb_test", dur: 2, steps: [["at", 0], ["bone", "hips", 0, 0, 0, { dur: 0 }]] }, {
    withStage: false, selectedItem: null,
  });
  assert.equal(f.S.stage, undefined);
  assert.equal(f.byId("stripLimb").hidden, true);
  assert.equal(f.byId("studioLimbInspector").hidden, true);

  f.setSelectedItem({ key: "limb_test", kind: "clip-v2", clip: f.doc, v2Asset: null, readOnly: false });
  f.panel.sync();
  assert.equal(f.byId("stripLimb").hidden, false);
  assert.equal(f.byId("studioLimbInspector").hidden, false);

  f.S.state.drawerMode = "calibration";
  f.panel.sync();
  assert.equal(f.byId("stripLimb").hidden, true);
  assert.equal(f.byId("studioLimbInspector").hidden, true);
  f.panel.dispose();
}));

test("toggles, Auto-Clavicle not-applicable state, focus/handFocus disclosure, and palm-binding commit", () => withLocale("ko", () => {
  const f = createHarness({
    schema: "ws-companion-clip/v2", key: "limb_test", dur: 2,
    steps: [["at", 0], ["bone", "leftUpperArm", 0, 0, 0, { dur: 0 }]],
  }, { withStage: true });

  // Focus button calls handFocus(side) so fingertip handles disclose once Fingers is enabled
  const leftFocusBtn = f.pane.querySelector('[data-limb-focus="left"]')!;
  leftFocusBtn.click();
  assert.equal(f.limb.state().focus, "left");
  assert.equal(f.limb.state().handFocus, "left");
  assert.equal(leftFocusBtn.getAttribute("aria-pressed"), "true");

  f.byId("stripFingers").click();
  assert.equal(f.limb.state().fingers, true);
  assert.equal(f.byId("studioLimbFingers").getAttribute("aria-checked"), "true");
  assert.equal(f.limb.state().handles.filter(h => h.kind === "fingertip" && h.side === "left").length, 5);

  // Auto-Clavicle toggle syncs between strip and inspector
  f.byId("stripAutoClavicle").click();
  assert.equal(f.limb.state().autoClavicle, true);
  assert.equal(f.byId("stripAutoClavicle").getAttribute("aria-pressed"), "true");
  assert.equal(f.byId("studioLimbAutoClavicle").getAttribute("aria-checked"), "true");

  // Active IK cue makes Auto-Clavicle not applicable (disabled + localized N/A label)
  f.setActiveCue({ atS: 0, opcode: "ik", target: "hand_l", slot: "target" });
  f.panel.sync();
  assert.equal(f.byId("stripAutoClavicle").disabled, true);
  assert.equal(f.byId("stripAutoClavicleNA").hidden, false);
  assert.equal(f.byId("stripAutoClavicleNA").textContent, localeBundle.ko!["js.companion.rig_studio.limb.auto_clavicle_na"]);
  assert.equal(f.byId("studioLimbAutoClavicle").disabled, true);
  assert.equal(f.byId("studioLimbAutoClavicleNA").hidden, false);
  f.setActiveCue(null);
  f.panel.sync();

  // Selecting a Hand or finger bone updates handFocus so tips appear even after clearing explicit focus
  leftFocusBtn.click();
  assert.equal(f.limb.state().handFocus, null);
  f.setSelectedBone("rightIndexProximal");
  f.panel.sync();
  assert.equal(f.limb.state().handFocus, "right");
  assert.equal(f.limb.state().handles.filter(h => h.kind === "fingertip" && h.side === "right").length, 5);

  // Palm-binding toggle + Commit as IK cue writes palm_index & palm_little
  f.byId("stripPalmBinding").click();
  assert.equal(f.byId("studioLimbPalmBinding").getAttribute("aria-checked"), "true");
  f.byId("stripCommitIKCue").click();
  assert.equal(f.commits.length, 1);
  const ikStep = f.doc.steps.find(step => step[0] === "ik");
  assert.ok(ikStep);
  const opts = ikStep.find(v => v && typeof v === "object" && !Array.isArray(v)) as Record<string, unknown>;
  assert.ok("palm_index" in opts && "palm_little" in opts, "palm-binding option must serialize palm_index and palm_little");
  f.panel.dispose();
}));

test("inspector [data-bone] rows show suspended badge and chosen owner label, update in-place, and clear when IK weights clear", () => withLocale("en", () => {
  const f = createHarness({
    schema: "ws-companion-clip/v2", key: "limb_test", dur: 2,
    steps: [
      ["at", 0],
      ["bone", "leftUpperArm", 5, 0, 0, { dur: 0 }],
      ["bone", "hips", 0, 0, 0, { dur: 0 }],
      ["ik", "hand_l", ["rel", "hips", -0.2, 1.0, 0.3], { dur: 0 }],
      ["at", 1],
      ["ik", "hand_l", ["rel", "hips", -0.1, 1.1, 0.2], { dur: 0 }],
    ],
  }, { withStage: true });
  f.setTime(0.2);
  f.renderInspector();
  f.panel.sync();

  const armRow = f.inspBody.querySelector('[data-bone="leftUpperArm"]')!;
  const hipsRow = f.inspBody.querySelector('[data-bone="hips"]')!;
  const badgeWrap = armRow.querySelector('[data-limb-bone-badges="true"]')!;
  const suspBadge = armRow.querySelector('[data-limb-badge="suspended"]')!;
  const ownerBadge = armRow.querySelector('[data-limb-badge="owner"]')!;
  assert.ok(badgeWrap);
  assert.equal(suspBadge.hidden, false);
  assert.equal(suspBadge.textContent, localeBundle.en!["js.companion.rig_studio.limb.suspended_badge"]);
  assert.equal(ownerBadge.hidden, false);
  assert.equal(ownerBadge.textContent, "IK cue: ik:hand_l at 0.00s");
  assert.equal(hipsRow.querySelector('[data-limb-bone-badges="true"]'), null);

  // Switching active owner at time 1.2s updates owner label in-place without rebuilding armRow or badgeWrap
  f.setTime(1.2);
  f.panel.sync();
  assert.equal(f.inspBody.querySelector('[data-bone="leftUpperArm"]'), armRow);
  assert.equal(armRow.querySelector('[data-limb-bone-badges="true"]'), badgeWrap);
  assert.equal(ownerBadge.textContent, "IK cue: ik:hand_l at 1.00s");

  // Clearing IK weight (ik_off) clears suspended badge and owner label in-place
  f.setDoc({
    schema: "ws-companion-clip/v2", key: "limb_test", dur: 2,
    steps: [
      ["at", 0],
      ["bone", "leftUpperArm", 5, 0, 0, { dur: 0 }],
      ["bone", "hips", 0, 0, 0, { dur: 0 }],
    ],
  });
  f.panel.sync();
  assert.equal(f.inspBody.querySelector('[data-bone="leftUpperArm"]'), armRow);
  assert.equal(badgeWrap.hidden, true);
  assert.equal(suspBadge.hidden, true);
  assert.equal(suspBadge.textContent, "");
  assert.equal(ownerBadge.hidden, true);
  assert.equal(ownerBadge.textContent, "");
  f.panel.dispose();
}));

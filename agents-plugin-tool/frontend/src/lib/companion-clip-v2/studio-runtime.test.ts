import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import { createContext, runInContext } from "node:vm";
import test from "node:test";
import * as engine from "../../companion-clip-v2.ts";

const assets = new URL("../../../../internal/wsdashboard/assets/", import.meta.url);
const { readAssetSource } = createRequire(import.meta.url)(
  "../../../../internal/wsdashboard/testdata/asset-source.cjs",
) as { readAssetSource(pkg: string, name: string): string };
// Exercise the shipped classic adapters with real Three math and no C.clamp shim.
async function fixture() {
  const runtime = new URL("companion-vrm-runtime.mjs", assets).href;
  const { THREE } = await import(runtime);
  const C: any = { clipV2: { schema: "ws-companion-clip/v2" } };
  const context = createContext({ window: { WsCompanion: C } });
  for (const name of ["vrm-clip-solvers", "vrm-clip-rig", "rig-studio-preview"])
    runInContext(readAssetSource("wsdashboard", "dashboard-companion-" + name + ".js"), context);
  const scene = new THREE.Scene(), root = new THREE.Group(), nodes: any = {};
  scene.add(root);
  function bone(name: string, parent: any, xyz: number[]) {
    const b = new THREE.Bone(); b.position.fromArray(xyz); parent.add(b); nodes[name] = b; return b;
  }
  const hips = bone("hips", root, [0, 1, 0]);
  const chest = bone("chest", hips, [0, .25, 0]);
  bone("head", chest, [0, .25, 0]);
  for (const side of ["left", "right"]) {
    const upper = bone(side + "UpperArm", chest, [side === "left" ? .18 : -.18, 0, 0]);
    const lower = bone(side + "LowerArm", upper, [0, -.17, .1]);
    const hand = bone(side + "Hand", lower, [0, -.02, .2]);
    bone(side + "IndexDistal", hand, [0, 0, .06]);
  }
  const props = ["laptop", "phone"].map(name => {
    const obj = new THREE.Group(); obj.name = "ws-colead-" + name;
    obj.position.set(.2, .8, .3); obj.visible = name === "laptop"; scene.add(obj); return obj;
  });
  scene.updateMatrixWorld(true);
  const vrm = { scene: root, update() {}, meta: { metaVersion: "1" }, humanoid: {
    humanBones: nodes, getNormalizedBoneNode: (key: string) => nodes[key]
  } };
  const options = { THREE, scene, vrm, getProps: () => props,
    propPoint: () => props[0].getWorldPosition(new THREE.Vector3()) };
  return { C, options, props, nodes };
}
async function asset(doc: { key: string }) {
  const raw = JSON.stringify(doc);
  const closure = await engine.loadClipClosure(doc.key, (source: string, ref: string) =>
    source === "std" ? readFileSync(new URL("companion/clip-std/" + ref.slice(4) + ".clip2.json", assets), "utf8") : raw);
  return { engine, program: engine.compileClosure(closure), document: doc };
}
const clip = (key: string, steps: unknown[]) => ({ schema: "ws-companion-clip/v2", key, dur: 2.4, mask: "touched", fade: [.24, .28], loop: true, steps });

test("dogfood laptop_work evaluates desk_reach with index tips and finite bones", async () => {
  const { C, options, nodes } = await fixture();
  const document = clip("laptop_work", [
    ["at", 0], ["blend", "std:fx/breath-calm", { mode: "add", w: .4 }],
    ["blend", "std:hand/open", { w: .85 }],
    ["pose", { spine: [3.5,0,0], chest: [2.5,0,0],
      leftShoulder: [0,0,["add",-1.5,["osc",.8,2.5,.1]]],
      rightShoulder: [0,0,["add",1.5,["osc",.8,2.5,.6]]],
      neck: [4,0,0], head: [["add",6,["osc",.7,1.25]],["osc",1.8,.625,.2],["osc",.6,1.25,.4]] }],
    ["ik","hand_l",["rel","laptop#keyboard",["add",.075,["osc",.012,2.5]],["add",.032,["osc",.01,5]],["add",.02,["osc",.008,2.5,.25]]],
      { tip:"index",solver:"desk_reach",rot_of:"laptop#keyboard",rot:[-18,8,-6],pole:["rel","shoulder_l",.14,-.22,.12] }],
    ["ik","hand_r",["rel","laptop#keyboard",["add",-.075,["osc",.012,2.5,.4]],["add",.032,["osc",.01,5,.45]],["add",.02,["osc",.008,2.5,.65]]],
      { tip:"index",solver:"desk_reach",rot_of:"laptop#keyboard",rot:[-18,-8,6],pole:["rel","shoulder_r",-.14,-.22,.12] }],
    ["look",["rel","laptop#keyboard",["osc",.03,1.25],["add",.07,["osc",.012,1.25,.25]],.025],{w:.65}],
    ["expr","relaxed",.15],["reflex","blink","auto"],["reflex","saccade","auto"]
  ]);
  const preview = C.rigStudioPreview.createClip(options), loaded = await asset(document);
  for (const t of [0,.1,.5,1.2,2.4,4.9,.3]) {
    preview.sample(loaded,t,0);
    for (const node of Object.values(nodes) as any[]) {
      assert.ok(node.quaternion.toArray().every(Number.isFinite));
      assert.ok(node.position.toArray().every(Number.isFinite));
      assert.ok(Math.abs(node.quaternion.length() - 1) < 1e-6);
    }
  }
  preview.dispose();
});

test("clip switches and release restore visible and hidden prop baselines", async () => {
  const { C, options, props } = await fixture();
  const snapshot = () => props.map((o: any) => [o.position.toArray(),o.quaternion.toArray(),o.scale.toArray(),o.visible]);
  const baseline = snapshot();
  const driven = await asset(clip("driven", [
    ["prop","laptop",["attach","desk#spot"],{show:true}],
    ["prop","phone",["attach","desk#spot"],{show:true}]
  ]));
  const idle = await asset(clip("idle_relaxed", []));
  const hidden = await asset(clip("hidden", [
    ["prop","laptop",["attach","desk#spot"],{show:false}]
  ]));
  const preview = C.rigStudioPreview.createClip(options);
  preview.sample(driven,.5,0);
  assert.notDeepEqual(snapshot(), baseline);
  preview.sample(idle,.5,0);
  assert.deepEqual(snapshot(), baseline);
  preview.sample(hidden,.5,0);
  assert.equal(props[0].visible,false);
  preview.sample(idle,.5,0);
  assert.deepEqual(snapshot(), baseline);
  preview.sample(driven,.5,0);
  preview.dispose();
  assert.deepEqual(snapshot(), baseline);
  const rig = C.createClipRig(engine, options);
  const playback = engine.createPlayback(driven.program);
  rig.frame((inputs: any) => playback.eval(.5,inputs,{scrub:true}).sources,{total:.5,dt:0,scrub:true});
  rig.frame(() => [],{total:.6,dt:0,scrub:true});
  assert.deepEqual(snapshot(),baseline);
  rig.dispose();
});

for (const [removed, remaining] of [["phone", "smartphone"], ["smartphone", "phone"]] as const) {
  test(`releasing ${removed} preserves active ${remaining} until final release`, async () => {
    const { C, options, props } = await fixture();
    const phone = props[1];
    const rounded = (values: number[]) => values.map(value => Number(value.toFixed(12)));
    const snapshot = () => [rounded(phone.position.toArray()), rounded(phone.quaternion.toArray()), rounded(phone.scale.toArray()), phone.visible];
    const baseline = snapshot();
    const make = async (name: string, x: number) => {
      const loaded = await asset(clip(name, [
        ["prop", name, ["attach", "desk#spot"], { show: true, pos: [x, 0, 0] }]
      ]));
      return engine.createPlayback(loaded.program);
    };
    const first = await make(removed, .1);
    const second = await make(remaining, .3);
    const rig = C.createClipRig(engine, options);
    const render = (playbacks: ReturnType<typeof engine.createPlayback>[]) =>
      rig.frame((inputs: any) => playbacks.flatMap(p => p.eval(.5, inputs, { scrub: true }).sources),
        { total: .5, dt: 0, scrub: true });
    render([second]);
    const expected = snapshot();
    render([]);
    assert.deepEqual(snapshot(), baseline);
    render([first, second]);
    assert.equal(phone.visible, true);
    render([second]);
    assert.equal(phone.visible, true);
    assert.deepEqual(snapshot(), expected);
    const active = snapshot();
    render([second]);
    assert.deepEqual(snapshot(), active);
    assert.notDeepEqual(active, baseline);
    render([]);
    assert.deepEqual(snapshot(), baseline);
    rig.dispose();
  });
}

import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import { createContext, runInContext } from "node:vm";
import test from "node:test";
import { sampleTrack } from "./track.ts";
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
  for (const name of ["vrm-pose-beats", "vrm-pose", "vrm-props-models", "vrm-clip-solvers", "vrm-clip-rig", "rig-studio-preview"])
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
    bone(side + "IndexProximal", hand, [.02, 0, .08]);
    bone(side + "MiddleProximal", hand, [0, 0, .085]);
    bone(side + "LittleProximal", hand, [-.025, 0, .07]);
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

test("afterPose sees validated IK ownership before spring; invalid samples fall through", async () => {
  for (const valid of [false, true]) {
    const { C, options } = await fixture();
    const document = clip("probe", [["ik", "hand_r", ["add", ["pos_of", "head"], ["vec", ["mul", ["sig", "speech.amp"], 1e200], 0, 0]]]]);
    const loaded = await asset(document);
    const playback = engine.createPlayback(loaded.program);
    const events: string[] = [];
    const rig = C.createClipRig(engine, { ...options,
      afterPose(pose: any) {
        events.push("afterPose");
        assert.equal(pose.touched.has("rightHand"), valid);
      },
      expressions() { events.push("expressions"); }, spring() { events.push("spring"); }
    });
    rig.frame((host: any) => playback.eval(.5, host).sources,
      { total: .5, dt: .016, signals: { "speech.amp": valid ? 2e-200 : 1e200 } });
    assert.deepEqual(events, ["afterPose", "expressions", "spring"]);
    rig.dispose();
  }
});

test("prop ownership includes hidden channels and aliases and clears on release/dispose", async () => {
  const { C, options, props } = await fixture();
  const rig = C.createClipRig(engine, options);
  const run = async (steps: unknown[]) => {
    const loaded = await asset(clip("probe", steps));
    const playback = engine.createPlayback(loaded.program);
    rig.frame((host: any) => playback.eval(.5, host).sources, { total: .5, dt: .016 });
  };
  await run([["prop", "phone", ["attach", "hand_l"], {show:true}]]);
  assert.equal(props[1].userData.wsClipOwned, true);
  await run([["prop", "smartphone", ["attach", "hand_l"], {show:false}]]);
  assert.equal(props[1].userData.wsClipOwned, true);
  assert.equal(props[1].visible, false);
  await run([]);
  assert.equal(props[1].userData.wsClipOwned, false);
  await run([["prop", "laptop", ["attach", "desk#spot"], {show:true}]]);
  assert.equal(props[0].userData.wsClipOwned, true);
  rig.dispose();
  assert.equal(props[0].userData.wsClipOwned, false);
});


test("authored palm phone transforms reach the rig while grip scale remains proportional", async () => {
  for (const socket of ["palm_l", "palm_r"]) {
    const { C, options, props } = await fixture();
    const phone = props[1];
    const rig = C.createClipRig(engine, options);
    rig.frame(() => [], { total: 0, dt: 0, scrub: true });
    const { host } = rig.authorFrame();
    const anchor = host.anchor(socket);
    const { rotate, add, multiply, eulerXYZ } = await import("./math.ts");
    const expectedPos = add(anchor.position, rotate([.12, .14, .16], anchor.rotation));
    const expectedRot = multiply(host.anchor("head").rotation, eulerXYZ([20, 30, 40]));
    const near = (got: number[], want: readonly number[]) => got.forEach((v, i) =>
      assert.ok(Math.abs(v - want[i]!) < 1e-8, `${got} != ${want}`));
    let legacyScale = 0;
    for (const authored of [false, true, false]) {
      const opts = authored ? { pos: [.1, .1, .1], offset: [.02, .04, .06], rot: [20, 30, 40], rot_of: "head", show: true } : { show: true };
      const loaded = await asset(clip("phone_transform", [["prop", "phone", ["attach", socket], opts]]));
      const playback = engine.createPlayback(loaded.program);
      const sources = playback.eval(.5, host, { scrub: true }).sources;
      const track = sources[0]!.tracks[0]!;
      assert.equal((track.cue as any).authoredTransform, authored);
      assert.equal((sampleTrack(track, host) as any).authoredTransform, authored);
      let mixed: any;
      const mixer = engine.createMixer({ ...host, prop(target: any, weight: number, owners: number) {
        mixed = target; host.prop(target, weight, owners);
      } });
      mixer.frame(sources, { total: .5, dt: 0, scrub: true });
      assert.equal(mixed.authoredTransform, authored);
      if (authored) {
        near(phone.position.toArray(), expectedPos);
        near(phone.quaternion.toArray(), expectedRot);
        assert.equal(phone.scale.x, legacyScale);
      } else {
        assert.notDeepEqual(phone.position.toArray(), anchor.position);
        if (legacyScale) assert.equal(phone.scale.x, legacyScale);
        legacyScale = phone.scale.x;
        assert.notEqual(legacyScale, 1);
      }
    }
    rig.dispose();
  }
});


test("validated desk ownership reaches afterPose per effector and clears on the next frame", async () => {
  const { C, options } = await fixture();
  let desk: any;
  const rig = C.createClipRig(engine, { ...options, afterPose(_pose: any, next: any) { desk = { ...next }; } });
  for (const solver of ["desk_reach", undefined]) {
    const loaded = await asset(clip("desk_probe", [["ik", "hand_r", ["rel", "laptop#keyboard", 0, 0, 0], solver ? { solver } : {}]]));
    const playback = engine.createPlayback(loaded.program);
    rig.frame((host: any) => playback.eval(.5, host).sources, { total: .5, dt: .016 });
    assert.equal(desk.hand_r, solver === "desk_reach");
    assert.equal(desk.hand_l, undefined);
  }
  rig.frame(() => [], { total: .6, dt: .016 });
  assert.equal(desk.hand_r, undefined);
  rig.dispose();
});

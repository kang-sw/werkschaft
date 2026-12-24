import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import { createContext, runInContext } from "node:vm";
import * as engine from "../../companion-clip-v2.ts";
import { fixture as workspaceFixture } from "./workspace-fixture.test.ts";
import { skeletonFixture } from "./multi-ik-fixture.ts";
import { createStudioStageAuthoring } from "./stage.ts";
import { recompileStudioAsset } from "./asset.ts";
import type { StudioAsset } from "./asset.ts";
import type { ClipV2Document } from "../companion-clip-v2/validate.ts";

const assets = new URL("../../../../internal/wsdashboard/assets/", import.meta.url);
const { readAssetSource } = createRequire(import.meta.url)(
  "../../../../internal/wsdashboard/testdata/asset-source.cjs",
) as { readAssetSource(pkg: string, name: string): string };
/** Real workspace/Draft/history and classic runtime, with deterministic rest geometry. */
export async function limbFixture(steps: unknown[][] = [], references: Record<string, unknown[][]> = {}, config: { document?: ClipV2Document; time?: number; laptop?: boolean } = {}) {
  const f = await workspaceFixture();
  const { THREE } = await import(new URL("companion-vrm-runtime.mjs", assets).href);
  const C: any = { clipV2: { schema: "ws-companion-clip/v2" } };
  const context = createContext({ window: { WsCompanion: C } });
  for (const name of ["vrm-pose-beats", "vrm-pose", "vrm-props-models", "vrm-clip-solvers", "vrm-clip-rig", "rig-studio-preview"])
    runInContext(readAssetSource("wsdashboard", "dashboard-companion-" + name + ".js"), context);
  const scene = new THREE.Scene(), root = new THREE.Group(), nodes: Record<string, any> = {};
  scene.add(root);
  for (const [name, node] of Object.entries(skeletonFixture().nodes)) {
    const bone = new THREE.Bone(); bone.position.fromArray(node.position);
    (node.parent ? nodes[node.parent] : root).add(bone); nodes[name] = bone;
  }
  const head = new THREE.Bone(); head.position.set(0, .3, 0); nodes.upperChest.add(head); nodes.head = head;
  const humanoid = { humanBones: nodes, getNormalizedBoneNode: (name: string) => nodes[name] };
  const vrm = { scene: root, update() {}, meta: { metaVersion: "1" }, humanoid };
  const props: any[] = [];
  if (config.laptop) {
    const laptop = new THREE.Group(); laptop.name = "ws-colead-laptop";
    laptop.position.set(.2, .8, .3); scene.add(laptop); props.push(laptop);
  }
  const options = { THREE, scene, vrm, getProps: () => props };
  const preview = C.rigStudioPreview.createClip(options);
  const raw = (key: string, entries: unknown[][]) => JSON.stringify({ schema: "ws-companion-clip/v2", key, dur: 2, steps: entries });
  const closure = await engine.loadClipClosure("limbs", async (source, key) => source === "std"
    ? readFileSync(new URL("companion/clip-std/" + key.slice(4) + ".clip2.json", assets), "utf8")
    : key === "limbs" && config.document ? JSON.stringify({ ...config.document, key: "limbs" })
    : raw(key, key === "limbs" ? steps : references[key]!));
  const loaded: StudioAsset = { engine, document: closure.clips.get("limbs")!.document as ClipV2Document,
    program: engine.compileClosure(closure), duration: Number(config.document?.dur ?? 2), loop: config.document?.loop ?? null };
  const item = { key: "limbs", kind: "clip-v2", clip: loaded.document, v2Asset: loaded, saved: true };
  f.state.items.clear(); f.state.items.set(item.key, item); f.state.selectedKey = item.key;
  f.state.playTime = f.state.v2Total = config.time ?? .5;
  let evaluated: StudioAsset | undefined;
  const restPositions = Object.fromEntries(Object.entries(nodes).map(([name, node]) => [name, node.position.clone()]));
  function reset() {
    // Live applyClipV2 restores rest hips before a replacement rig captures its basis.
    for (const [name, node] of Object.entries(nodes)) {
      node.quaternion.identity(); node.position.copy(restPositions[name]);
    }
    scene.updateMatrixWorld(true);
  }
  f.S.evaluateCurrentPose = () => {
    const asset = f.workspace.getPreviewAsset!(item) ?? item.v2Asset;
    if (evaluated !== asset) reset();
    evaluated = asset; preview.sample(asset, f.state.playTime, 0);
  };
  const mesh = () => ({ visible: false, position: new THREE.Vector3(), quaternion: new THREE.Quaternion() });
  const stage = createStudioStageAuthoring({ mesh: mesh(), poleMesh: mesh(), humanoid: () => humanoid,
    asset: () => evaluated, getFrame: () => preview.authorFrame(), active() {},
    transform: { attach() {}, detach() {}, setMode() {}, setSpace() {} } });
  f.S.stage!.getAuthorLimbContext = stage.limbContext;
  f.S.stage!.getHumanoidPose = stage.humanoidPose;
  let selectedBone: string | null = null;
  f.S.stage!.getSelectedAuthorBone = () => selectedBone;
  f.S.stage!.selectAuthorBone = name => { selectedBone = name; return true; };
  f.S.stage!.getAuthorBoneEdit = () => selectedBone ? stage.boneEdit(selectedBone) : undefined;
  f.S.evaluateCurrentPose(); f.workspace.selection(); f.history.recordSavedItem(item);
  const pose = () => Object.fromEntries(Object.entries(nodes).map(([name, node]) => [name, node.quaternion.toArray()]));
  return { ...f, item, nodes, humanoid, stage, props, limbs: f.workspace.limbs!, pose,
    overlay: () => f.workspace.getPreviewAsset!(item)?.document ?? item.clip,
    evaluated: () => evaluated!,
    playbackPose(document: ClipV2Document) {
      const asset = recompileStudioAsset(loaded, document);
      reset();
      const playback = C.rigStudioPreview.createClip(options); playback.sample(asset, f.state.playTime, 0);
      const result = pose(); playback.dispose(); return result;
    },
  };
}

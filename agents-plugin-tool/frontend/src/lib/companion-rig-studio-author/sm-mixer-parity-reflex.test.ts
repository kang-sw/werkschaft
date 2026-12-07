import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createContext, runInContext } from "node:vm";
import { test } from "node:test";
import * as engine from "../../companion-clip-v2.ts";
import { createLayeredClipMixer } from "../companion-clip-v2/layered-mixer.ts";
import type { MixerState } from "../companion-state-machine/types.ts";
import type { StudioAsset } from "./asset.ts";
import { createStudioMixerDriver } from "./sm-stage-driver.ts";

const inputs = { anchor: () => undefined };
const assets = new URL("../../../../internal/wsdashboard/assets/", import.meta.url);

test("Studio renders clip and MixerState reflex precedence identically to the host", () => {
  const C: any = {};
  const context = createContext({ window: { WsCompanion: C } });
  for (const name of ["packs", "vrm-motion", "vrm-actuators", "vrm-expr", "rig-studio-preview"])
    runInContext(readFileSync(new URL("dashboard-companion-" + name + ".js", assets), "utf8"), context);
  const gates: string[][] = [];
  const createEyes = C.vrmActuators.createEyeActuator;
  C.vrmActuators.createEyeActuator = () => {
    const eyes = createEyes();
    const step = eyes.step;
    eyes.step = (dt: number, blink: string, saccade: string) => {
      gates.push([blink, saccade]);
      return step(dt, blink, saccade);
    };
    return eyes;
  };
  // The rig boundary is the fixture: driver, mixer, preview callback, face
  // controller and actuator are their shipped implementations.
  C.createClipRig = (_engine: unknown, opts: any) => {
    const mixer = engine.createMixer({
      anchor: inputs.anchor, base: () => ({ bones: new Map() }), pose() {},
      expressions: (amounts, reflexes) => opts.expressions(amounts, reflexes, { dt: 0.1 }),
    });
    return { frame: (sample: any, time: any) => mixer.frame(sample(inputs), time), dispose() {} };
  };
  function face() {
    const values = new Map<string, number>();
    return { values, scene: { traverse() {}, updateMatrixWorld() {} },
      expressionManager: {
        expressions: ["neutral", "blink", "relaxed", "angry"].map(expressionName => ({ expressionName })),
        setValue: (key: string, value: number) => values.set(key, value),
      } };
  }
  for (const spec of [
    { clip: undefined, state: { blink: "off", saccade: "off" }, expected: ["off", "off"] },
    { clip: "auto", state: { blink: "off", saccade: "on" }, expected: ["off", "on"] },
    { clip: "on", state: { blink: "off", saccade: "off" }, expected: ["on", "on"] },
    { clip: "off", state: { blink: "on", saccade: "on" }, expected: ["off", "off"] },
    { clip: undefined, state: undefined, expected: ["on", "on"] },
  ] as const) {
    for (const authoredBlink of [undefined, 0, 0.3]) {
      const steps: unknown[][] = [["bone", "head", 0, 0, 0]];
      if (spec.clip) steps.push(["reflex", "blink", spec.clip], ["reflex", "saccade", spec.clip]);
      if (authoredBlink !== undefined) steps.push(["expr", "blink", authoredBlink]);
      const checked = engine.validateClipV2(JSON.stringify({ schema: "ws-companion-clip/v2", key: "eyes", dur: 10, loop: true, fade: [0, 0], steps }), "eyes");
      const program = engine.compileClosure({ root: "eyes", clips: new Map([["eyes", { source: "v2", ...checked }]]) });
      const asset: StudioAsset = { engine, document: checked.document, program, duration: 10, loop: true };
      const studio = face(), host = face();
      const preview = C.rigStudioPreview.createClip({ vrm: studio, THREE: {} });
      const ctrl = new C.VrmExpressionController();
      ctrl.attach(host);
      ctrl.setState("idle_doze");
      ctrl.setMixerReflex(spec.state);
      const hostEyes = createEyes();
      const live = createLayeredClipMixer(() => program);
      const hostMixer = engine.createMixer({
        anchor: inputs.anchor, base: () => ({ bones: new Map() }), pose() {},
        expressions(amounts, reflexes) {
          ctrl.setClipTargets(Object.fromEntries(amounts));
          ctrl.setClipReflexes(reflexes);
          ctrl.setBlinkPulse(hostEyes.step(0.1, ctrl.resolvedReflex("blink"), ctrl.resolvedReflex("saccade")).blink);
          ctrl.update(0.1);
        },
      });
      const driver = createStudioMixerDriver({
        has: () => true, programOf: () => program, loadAsset: async () => asset,
        engine: () => engine, busy: () => false,
        applyPreview: (mixerAsset, total, dt) => preview.sample(mixerAsset, total, dt),
        restorePreview() {},
      }, (_ms, fn) => { fn(); return () => {}; }, { now: () => 0, requestFrame: () => () => {} });
      const state: MixerState = { base: { clip: "eyes", loop: true }, expression: "idle_doze", reflex: spec.state };
      driver.setMixerState(state);
      live.setState(state);
      for (let i = 0; i < 10; i++) {
        driver.step(0.1);
        hostMixer.frame(live.frame(0.1, inputs), { total: i * 0.1, dt: 0.1 });
        assert.deepEqual(gates.at(-1), spec.expected);
        assert.equal(studio.values.get("blink"), host.values.get("blink"));
      }
      assert.equal(studio.values.get("blink"), authoredBlink ?? 1);
      preview.dispose();
      driver.stop();
    }
  }
});

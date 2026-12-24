import { recordingGL } from "./recording-gl.ts";
import type { RecordingOptions } from './recording-gl.ts';

/** The sky saves/restores more shared GL state than the pack-only recorder. */
export function recordingSkyGL(options: RecordingOptions = {}) {
  const recording = recordingGL(options);
  const extraNames = ["DRAW_FRAMEBUFFER_BINDING", "READ_FRAMEBUFFER_BINDING", "VIEWPORT", "SCISSOR_BOX",
    "VERTEX_ARRAY_BINDING", "COLOR_WRITEMASK", "DEPTH_WRITEMASK", "DEPTH_FUNC", "DRAW_FRAMEBUFFER", "READ_FRAMEBUFFER",
    "STENCIL_TEST", "RASTERIZER_DISCARD", "POLYGON_OFFSET_FILL", "SAMPLE_ALPHA_TO_COVERAGE", "SAMPLE_COVERAGE", "DITHER"];
  const constants = Object.fromEntries(extraNames.map((name, index) => [name, index + 1000]));
  const canvas = new EventTarget();
  const gl = new Proxy(recording.gl, { get(target, key) {
    if (key === "canvas") return canvas;
    if (key === "drawingBufferHeight") return 180;
    if (key === "TEXTURE1") return target.TEXTURE0 + 1;
    if (typeof key === "string" && key in constants) return constants[key];
    if (key === "isEnabled") return (cap: number) => { recording.calls.push({ name: "isEnabled", args: [cap] }); return false; };
    if (key === "framebufferTextureLayer" || key === "uniform3i" || key === 'clearDepth') return (...args: unknown[]) => {
      recording.calls.push({ name: key, args });
    };
    if (key === "getParameter") return (p: number) => {
      if (Object.values(constants).includes(p)) {
        recording.calls.push({ name: "getParameter", args: [p] });
        if (p === constants.VIEWPORT || p === constants.SCISSOR_BOX) return [0, 0, 320, 180];
        if (p === constants.COLOR_WRITEMASK) return [true, true, true, true];
        if (p === constants.DEPTH_WRITEMASK) return true;
        if (p === constants.DEPTH_FUNC) return target.LESS;
        return null;
      }
      return target.getParameter(p);
    };
    return Reflect.get(target, key);
  } });
  return { ...recording, gl, canvas,
    get parallelComplete() { return recording.parallelComplete; },
    set parallelComplete(value: boolean) { recording.parallelComplete = value; },
    get contextLost() { return recording.contextLost; },
    set contextLost(value: boolean) { recording.contextLost = value; },
  };
}

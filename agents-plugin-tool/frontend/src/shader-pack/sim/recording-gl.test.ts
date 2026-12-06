import assert from "node:assert/strict";
import test from "node:test";

export interface GLCall { name: string; args: unknown[] }
interface Handle { kind: string; id: number; type?: number; source?: string; shaders?: Handle[]; uniforms?: string[] }
export interface RecordingGL {
  gl: WebGL2RenderingContext;
  calls: GLCall[];
  uploads: Array<{ buffer: unknown; data: number[] }>;
  reset(): void;
}

/** Only lens-water WebGL2 operations are admitted; unexpected calls fail the fixture. */
export function recordingGL(options: { float?: boolean; rejectHalf?: boolean } = {}): RecordingGL {
  const calls: GLCall[] = [], uploads: RecordingGL["uploads"] = [];
  const constants: Record<string, number> = {};
  const names = [
    "VERTEX_SHADER", "FRAGMENT_SHADER", "COMPILE_STATUS", "LINK_STATUS", "ACTIVE_UNIFORMS",
    "TEXTURE_2D", "RGBA16F", "RGBA8", "RGBA", "HALF_FLOAT", "UNSIGNED_BYTE",
    "TEXTURE_MIN_FILTER", "LINEAR", "TEXTURE_MAG_FILTER", "TEXTURE_WRAP_S", "CLAMP_TO_EDGE", "TEXTURE_WRAP_T",
    "FRAMEBUFFER", "COLOR_ATTACHMENT0", "FRAMEBUFFER_COMPLETE", "COLOR_BUFFER_BIT", "ARRAY_BUFFER",
    "DYNAMIC_DRAW", "FLOAT", "DEPTH_TEST", "SCISSOR_TEST", "CULL_FACE", "BLEND", "FUNC_ADD", "ONE",
    "TRIANGLES", "TRIANGLE_STRIP", "MAX", "STREAM_DRAW",
  ];
  names.forEach((name, index) => { constants[name] = index + 1; });
  const voidMethods = new Set([
    "bindTexture", "texImage2D", "texParameteri", "bindFramebuffer", "framebufferTexture2D", "clearColor", "clear",
    "shaderSource", "compileShader", "attachShader", "deleteShader", "linkProgram", "bindVertexArray", "bindBuffer",
    "bufferData", "bufferSubData", "enableVertexAttribArray", "vertexAttribPointer", "vertexAttribDivisor", "disable",
    "viewport", "enable", "blendEquation", "blendFunc", "useProgram", "uniform1f", "uniform2f", "uniform4f",
    "drawArrays", "drawArraysInstanced", "deleteFramebuffer", "deleteTexture", "deleteProgram", "deleteBuffer", "deleteVertexArray",
  ]);
  let serial = 0, boundTexture: unknown = null, boundFbo: unknown = null, boundBuffer: unknown = null;
  const formats = new Map<unknown, unknown>(), attachments = new Map<unknown, unknown>();
  const api = new Proxy(constants, { get(target, name) {
    if (typeof name !== "string") return Reflect.get(target, name);
    if (name in target) return target[name];
    if (!voidMethods.has(name) && !["createTexture", "createFramebuffer", "createProgram", "createShader", "createBuffer",
      "createVertexArray", "getExtension", "checkFramebufferStatus", "getShaderParameter", "getShaderInfoLog",
      "getProgramParameter", "getProgramInfoLog", "getActiveUniform", "getUniformLocation"].includes(name)) {
      throw new Error("unsupported recording GL operation: " + name);
    }
    return (...args: unknown[]) => {
      if (name === "bufferSubData") {
        const data = args[2] as Float32Array, offset = Number(args[3] ?? 0), length = Number(args[4] ?? data.length - offset);
        uploads.push({ buffer: boundBuffer, data: [...data.subarray(offset, offset + length)] });
      } else if (name === "bufferData" && typeof args[1] !== "number") {
        const data = args[1] as Float32Array, offset = Number(args[3] ?? 0), length = Number(args[4] ?? data.length - offset);
        uploads.push({ buffer: boundBuffer, data: [...data.subarray(offset, offset + length)] });
      }
      calls.push({ name, args: args.map(a => ArrayBuffer.isView(a) ? [...a as Float32Array] : a) });
      if (name.startsWith("create")) {
        const handle: Handle = { kind: name.slice(6), id: ++serial };
        if (name === "createShader") handle.type = Number(args[0]);
        if (name === "createProgram") handle.shaders = [];
        return handle;
      }
      if (name === "getExtension") return options.float === false ? null : {};
      if (name === "bindTexture") boundTexture = args[1];
      if (name === "bindFramebuffer") boundFbo = args[1];
      if (name === "bindBuffer") boundBuffer = args[1];
      if (name === "texImage2D") formats.set(boundTexture, args[2]);
      if (name === "framebufferTexture2D") attachments.set(boundFbo, args[3]);
      if (name === "checkFramebufferStatus") {
        return options.rejectHalf && formats.get(attachments.get(boundFbo)) === constants.RGBA16F ? -1 : constants.FRAMEBUFFER_COMPLETE;
      }
      if (name === "shaderSource") (args[0] as Handle).source = String(args[1]);
      if (name === "attachShader") (args[0] as Handle).shaders!.push(args[1] as Handle);
      if (name === "getShaderParameter") return true;
      if (name === "getProgramParameter") {
        if (args[1] === constants.LINK_STATUS) return true;
        const p = args[0] as Handle;
        p.uniforms = [...new Set(p.shaders!.flatMap(s =>
          [...s.source!.matchAll(/uniform\s+\w+\s+(\w+)/g)].map(m => m[1]!)))];
        return p.uniforms.length;
      }
      if (name === "getActiveUniform") return { name: (args[0] as Handle).uniforms![Number(args[1])] };
      if (name === "getUniformLocation") return { program: (args[0] as Handle).id, name: args[1] };
      if (name === "getShaderInfoLog" || name === "getProgramInfoLog") return "";
      return undefined;
    };
  } });
  return { gl: api as unknown as WebGL2RenderingContext, calls, uploads, reset() { calls.length = 0; uploads.length = 0; } };
}

/** Allocation strategy may vary; these calls determine the actual field/trail math. */
export function renderingCalls(recording: RecordingGL): GLCall[] {
  const selected = new Set(["shaderSource", "uniform1f", "uniform2f", "uniform4f", "drawArrays", "drawArraysInstanced",
    "blendEquation", "blendFunc", "viewport", "texImage2D"]);
  return recording.calls.filter(call => selected.has(call.name));
}

test("recording GL refuses unsupported methods rather than silently masking them", () => {
  assert.throws(() => recordingGL().gl.finish(), /unsupported recording GL operation/);
});

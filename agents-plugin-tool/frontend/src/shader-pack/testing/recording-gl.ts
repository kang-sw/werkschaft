/** Test-only recording WebGL2 context. Unknown operations fail immediately. */
export interface GLCall { name: string; args: unknown[] }
interface Handle { kind: string; id: number; type?: number; source?: string; shaders?: Handle[]; uniforms?: string[] }
export interface RecordingOptions {
  float?: boolean; rejectHalf?: boolean; parallel?: boolean; maxTextureImageUnits?: number;
  failCompile?: string; failLink?: string; compileLog?: string; linkLog?: string;
}
export interface RecordingGL {
  gl: WebGL2RenderingContext; calls: GLCall[]; options: RecordingOptions;
  uploads: Array<{ buffer: unknown; data: number[] }>;
  readonly currentProgram: WebGLProgram | null;
  parallelComplete: boolean; contextLost: boolean;
  reset(): void;
}

export function recordingGL(options: RecordingOptions = {}): RecordingGL {
  const calls: GLCall[] = [], uploads: RecordingGL["uploads"] = [];
  const constants: Record<string, number> = {};
  const names = [
    "VERTEX_SHADER", "FRAGMENT_SHADER", "COMPILE_STATUS", "LINK_STATUS", "ACTIVE_UNIFORMS",
    "TEXTURE_2D", "TEXTURE_3D", "RGBA16F", "R16F", "RGBA8", "RGBA", "RED", "R8", "HALF_FLOAT", "UNSIGNED_BYTE",
    "TEXTURE_MIN_FILTER", "NEAREST", "LINEAR", "NEAREST_MIPMAP_NEAREST", "LINEAR_MIPMAP_LINEAR",
    "TEXTURE_MAG_FILTER", "TEXTURE_WRAP_S", "CLAMP_TO_EDGE", "REPEAT", "TEXTURE_WRAP_T", "TEXTURE_WRAP_R",
    "FRAMEBUFFER", "READ_FRAMEBUFFER", "DRAW_FRAMEBUFFER", "COLOR_ATTACHMENT0", "FRAMEBUFFER_COMPLETE", "FRAMEBUFFER_INCOMPLETE_ATTACHMENT",
    "RENDERBUFFER", "DEPTH_COMPONENT24", "DEPTH_ATTACHMENT", "COLOR_BUFFER_BIT", "DEPTH_BUFFER_BIT", "ARRAY_BUFFER",
    "ELEMENT_ARRAY_BUFFER", "STATIC_DRAW", "DYNAMIC_DRAW", "FLOAT", "UNSIGNED_SHORT", "UNSIGNED_INT", "DEPTH_TEST", "SCISSOR_TEST",
    "CULL_FACE", "BLEND", "FUNC_ADD", "ONE", "ZERO", "SRC_ALPHA", "ONE_MINUS_SRC_ALPHA", "LEQUAL", "ALWAYS", "LESS", "FRONT", "BACK", "NO_ERROR",
    "POINTS", "TRIANGLES", "TRIANGLE_STRIP", "MAX", "STREAM_DRAW", "CURRENT_PROGRAM", "COMPLETION_STATUS_KHR",
    "TEXTURE0", "ACTIVE_TEXTURE", "TEXTURE_BINDING_2D", "TEXTURE_BINDING_3D", "MAX_VERTEX_ATTRIBS", "MAX_TEXTURE_IMAGE_UNITS", "MAX_TEXTURE_SIZE", "MAX_VIEWPORT_DIMS", "ARRAY_BUFFER_BINDING",
    "MIRRORED_REPEAT",
  ];
  names.forEach((name, index) => { constants[name] = index + 1; });
  const voidMethods = new Set([
    "bindTexture", "texImage2D", "texImage3D", "texStorage2D", "texStorage3D", "texParameteri", "generateMipmap",
    "bindFramebuffer", "blitFramebuffer", "framebufferTexture2D", "bindRenderbuffer", "renderbufferStorage", "framebufferRenderbuffer",
    "clearColor", "clear", "shaderSource", "compileShader", "attachShader", "detachShader", "deleteShader", "linkProgram",
    "bindVertexArray", "bindBuffer", "bufferData", "bufferSubData", "enableVertexAttribArray", "vertexAttribPointer",
    "vertexAttribDivisor", "disable", "viewport", "scissor", "enable", "blendEquation", "blendFunc", "useProgram",
    "uniform1f", "uniform2f", "uniform3f", "uniform4f", "uniform1i", "uniform1fv", "uniform2fv", "uniform3fv",
    "uniform4fv", "uniformMatrix4fv", "drawArrays", "drawArraysInstanced", "drawElements", "drawElementsInstanced",
    "deleteFramebuffer", "deleteRenderbuffer", "deleteTexture", "deleteProgram", "deleteBuffer", "deleteVertexArray",
    "activeTexture", "depthMask", "depthFunc", "colorMask", "cullFace",
  ]);
  const special = new Set(["createTexture", "createFramebuffer", "createRenderbuffer", "createProgram", "createShader",
    "createBuffer", "createVertexArray", "getExtension", "checkFramebufferStatus", "getShaderParameter", "getShaderInfoLog",
    "getProgramParameter", "getProgramInfoLog", "getActiveUniform", "getUniformLocation", "getParameter", "isContextLost", "isTexture", "getError"]);
  let serial = 0, boundTexture: unknown = null, boundFbo: unknown = null, boundBuffer: unknown = null;
  let arrayBuffer: unknown = null;
  let currentProgram: WebGLProgram | null = null, activeTexture = constants.TEXTURE0;
  const formats = new Map<unknown, unknown>(), attachments = new Map<unknown, unknown>();
  const deleted = new Set<unknown>();
  const fails = (source: string | undefined, token: string | undefined) => !!token && !!source?.includes(token);
  const api = new Proxy(constants, { get(target, name) {
    if (typeof name !== "string") return Reflect.get(target, name);
    if (name in target) return target[name];
    if (!voidMethods.has(name) && !special.has(name)) throw new Error("unsupported recording GL operation: " + name);
    return (...args: unknown[]) => {
      if (name === "bufferSubData" || (name === "bufferData" && typeof args[1] !== "number")) {
        const data = args[name === "bufferSubData" ? 2 : 1] as Float32Array;
        const offset = Number(args[3] ?? 0), length = Number(args[4] ?? data.length - offset);
        uploads.push({ buffer: boundBuffer, data: [...data.subarray(offset, offset + length)] });
      }
      calls.push({ name, args: args.map(a => ArrayBuffer.isView(a) ? [...a as Float32Array] : a) });
      if (name.startsWith("create")) {
        const handle: Handle = { kind: name.slice(6), id: ++serial };
        if (name === "createShader") handle.type = Number(args[0]);
        if (name === "createProgram") handle.shaders = [];
        return handle;
      }
      if (name.startsWith("delete")) deleted.add(args[0]);
      if (name === "getExtension") {
        if (args[0] === "EXT_color_buffer_float" || args[0] === "EXT_color_buffer_half_float") return options.float === false ? null : {};
        if (args[0] === "KHR_parallel_shader_compile") return options.parallel ? { COMPLETION_STATUS_KHR: constants.COMPLETION_STATUS_KHR } : null;
        return null;
      }
      if (name === "isContextLost") return recording.contextLost;
      if (name === "getError") return constants.NO_ERROR;
      if (name === "isTexture") return !recording.contextLost && !!args[0] && !deleted.has(args[0]);
      if (name === "useProgram") currentProgram = args[0] as WebGLProgram | null;
      if (name === "activeTexture") activeTexture = Number(args[0]);
      if (name === "getParameter") {
        if (args[0] === constants.ARRAY_BUFFER_BINDING) return arrayBuffer;
        if (args[0] === constants.CURRENT_PROGRAM) return currentProgram;
        if (args[0] === constants.ACTIVE_TEXTURE) return activeTexture;
        if (args[0] === constants.TEXTURE_BINDING_2D || args[0] === constants.TEXTURE_BINDING_3D) return boundTexture;
        if (args[0] === constants.MAX_VERTEX_ATTRIBS) return 16;
        if (args[0] === constants.MAX_TEXTURE_IMAGE_UNITS) return options.maxTextureImageUnits ?? 16;
        if (args[0] === constants.MAX_TEXTURE_SIZE) return 4096;
        if (args[0] === constants.MAX_VIEWPORT_DIMS) return new Int32Array([4096, 4096]);
        throw new Error("unsupported recording GL parameter: " + args[0]);
      }
      if (name === "bindTexture") boundTexture = args[1];
      if (name === "bindFramebuffer") boundFbo = args[1];
      if (name === "bindBuffer") {
        boundBuffer = args[1];
        if (args[0] === constants.ARRAY_BUFFER) arrayBuffer = boundBuffer;
      }
      if (name === "texImage2D") formats.set(boundTexture, args[2]);
      if (name === "framebufferTexture2D") attachments.set(boundFbo, args[3]);
      if (name === "checkFramebufferStatus") {
        return options.rejectHalf && [constants.RGBA16F, constants.R16F].includes(Number(formats.get(attachments.get(boundFbo))))
          ? constants.FRAMEBUFFER_INCOMPLETE_ATTACHMENT : constants.FRAMEBUFFER_COMPLETE;
      }
      if (name === "shaderSource") (args[0] as Handle).source = String(args[1]);
      if (name === "attachShader") (args[0] as Handle).shaders!.push(args[1] as Handle);
      if (name === "getShaderParameter") return !fails((args[0] as Handle).source, options.failCompile);
      if (name === "getShaderInfoLog") return options.compileLog ?? "ERROR: 0:3: injected compile failure";
      if (name === "getProgramInfoLog") return options.linkLog ?? "injected link failure";
      if (name === "getProgramParameter") {
        const p = args[0] as Handle;
        if (args[1] === constants.COMPLETION_STATUS_KHR) return recording.parallelComplete;
        if (args[1] === constants.LINK_STATUS) return !p.shaders!.some(s => fails(s.source, options.failLink) || fails(s.source, options.failCompile));
        if (args[1] !== constants.ACTIVE_UNIFORMS) throw new Error("unsupported recording GL program parameter");
        p.uniforms = [...new Set(p.shaders!.flatMap(s => [...s.source!.matchAll(/uniform\s+\w+\s+(\w+)/g)].map(m => m[1]!)))];
        return p.uniforms.length;
      }
      if (name === "getActiveUniform") return { name: (args[0] as Handle).uniforms![Number(args[1])] };
      if (name === "getUniformLocation") return { program: (args[0] as Handle).id, name: args[1] };
      return undefined;
    };
  } });
  const recording: RecordingGL = {
    gl: api as unknown as WebGL2RenderingContext, calls, uploads, options,
    parallelComplete: false, contextLost: false, get currentProgram() { return currentProgram; },
    reset() { calls.length = 0; uploads.length = 0; },
  };
  return recording;
}

export function renderingCalls(recording: RecordingGL): GLCall[] {
  const selected = new Set(["shaderSource", "uniform1f", "uniform2f", "uniform4f", "drawArrays", "drawArraysInstanced",
    "blendEquation", "blendFunc", "viewport", "texImage2D"]);
  return recording.calls.filter(call => selected.has(call.name));
}

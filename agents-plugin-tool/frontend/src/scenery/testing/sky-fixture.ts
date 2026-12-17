import { yieldInitTask } from '../init-tasks.ts';

export interface GLCall {
  name: string;
  args: unknown[];
  program: WebGLProgram | null;
  framebuffer: WebGLFramebuffer | null;
  texture: WebGLTexture | null;
}

export function fakeGL(options: { trackTextures?: boolean; halfFloat?: boolean } = {}) {
  // Opt in to binding, lifetime and error tracking across yields and tier changes.
  const track = options.trackTextures === true;
  const enums = new Map<string, number>();
  // WebGL texture-unit constants are contiguous (TEXTURE0..TEXTURE15 = 0x84C0+n).
  // Pre-seed them so unit arithmetic — both production's `gl.TEXTURE0 + unit` and
  // a test's direct `gl.TEXTURE1` — maps to the right unit regardless of the order
  // properties are first accessed. Lazy allocation would otherwise let an intervening
  // enum (e.g. TEXTURE_2D) push TEXTURE1 to TEXTURE0 + 2, collapsing it onto unit 0.
  for (let unit = 0; unit < 16; unit++) enums.set(`TEXTURE${unit}`, 0x84c0 + unit);
  const enumValue = (name: string) => {
    if (!enums.has(name)) enums.set(name, enums.size + 1);
    return enums.get(name)!;
  };
  const listeners = new Map<string, EventListener>();
  const calls: GLCall[] = [];
  const sources = new Map<WebGLShader, string>();
  const uniforms = new Map<WebGLProgram, string[]>();
  const state = new Map<number, unknown>(), enabled = new Set<number>();
  const live = new Set<object>();
  const deletedTextures = new Set<WebGLTexture>();
  const textureBindings: [WebGLTexture | null, WebGLTexture | null][] = [[null, null], [null, null]];
  let activeUnit = 0, glError: number | null = null;
  let program: WebGLProgram | null = null, framebuffer: WebGLFramebuffer | null = null;
  let texture: WebGLTexture | null = null;
  const canvas = {
    addEventListener(name: string, fn: EventListener) { listeners.set(name, fn); },
    removeEventListener(name: string) { listeners.delete(name); },
  };
  const gl = new Proxy({ canvas } as unknown as WebGL2RenderingContext, {
    get(target, key: string) {
      if (key === 'canvas') return target.canvas;
      if (/^[A-Z_0-9]+$/.test(key)) {
        if (!enums.has(key)) enums.set(key, enums.size + 1);
        return enums.get(key);
      }
      return (...args: unknown[]) => {
        if (key.startsWith('uniform') && args[0] == null) return;
        if (key === 'getExtension' && options.halfFloat && args[0] === 'EXT_color_buffer_half_float') return {};
        calls.push({ name: key, args, program, framebuffer, texture });
        if (key === 'isContextLost') return false;
        if (key === 'isEnabled') return enabled.has(args[0] as number);
        if (track) {
          const cap = args[0] as number;
          if (key === 'enable') enabled.add(cap);
          if (key === 'disable') enabled.delete(cap);
          if (key === 'viewport') state.set(gl.VIEWPORT, args);
          if (key === 'scissor') state.set(gl.SCISSOR_BOX, args);
          if (key === 'colorMask') state.set(gl.COLOR_WRITEMASK, args);
          if (key === 'useProgram') state.set(gl.CURRENT_PROGRAM, args[0]);
          if (key === 'bindVertexArray') state.set(gl.VERTEX_ARRAY_BINDING, args[0]);
          if (key === 'bindBuffer' && cap === gl.ARRAY_BUFFER) state.set(gl.ARRAY_BUFFER_BINDING, args[1]);
          if (key === 'bindFramebuffer') {
            if (args[1] && !live.has(args[1] as object)) glError = gl.INVALID_OPERATION;
            if (cap !== gl.READ_FRAMEBUFFER) state.set(gl.DRAW_FRAMEBUFFER_BINDING, args[1]);
            if (cap !== gl.DRAW_FRAMEBUFFER) state.set(gl.READ_FRAMEBUFFER_BINDING, args[1]);
          }
          if (key === 'deleteFramebuffer') {
            for (const binding of [gl.DRAW_FRAMEBUFFER_BINDING, gl.READ_FRAMEBUFFER_BINDING]) {
              if (state.get(binding) === args[0]) state.set(binding, null);
            }
          }
          if (key === 'getParameter' && state.has(cap)) return state.get(cap);
          if (key.startsWith('delete') && args[0] && !live.delete(args[0] as object)) glError = gl.INVALID_OPERATION;
        }
        if (track && key === 'activeTexture') {
          const unit = (args[0] as number) - enumValue('TEXTURE0');
          activeUnit = unit >= 0 && unit < textureBindings.length ? unit : 0;
          return undefined;
        }
        if (key === 'getParameter') {
          if (track) {
            if (args[0] === enumValue('TEXTURE_BINDING_2D')) return textureBindings[activeUnit]![0];
            if (args[0] === enumValue('TEXTURE_BINDING_3D')) return textureBindings[activeUnit]![1];
            if (args[0] === enumValue('ACTIVE_TEXTURE')) return enumValue('TEXTURE0') + activeUnit;
          }
          return args[0] === enums.get('VIEWPORT') || args[0] === enums.get('SCISSOR_BOX') ? [0, 0, 800, 600] :
            args[0] === enums.get('COLOR_WRITEMASK') ? [true, true, true, true] : 0;
        }
        if (key === 'shaderSource') sources.set(args[0] as WebGLShader, args[1] as string);
        if (key === 'attachShader') {
          const p = args[0] as WebGLProgram;
          const names = [...sources.get(args[1] as WebGLShader)!.matchAll(/uniform(?:\s+(?:highp|mediump|lowp))?\s+\w+\s+(\w+)/g)].map(m => m[1]!);
          uniforms.set(p, [...new Set([...(uniforms.get(p) ?? []), ...names])]);
        }
        if (key === 'getProgramParameter') return args[1] === enums.get('ACTIVE_UNIFORMS') ? uniforms.get(args[0] as WebGLProgram)!.length : true;
        if (key === 'getActiveUniform') return { name: uniforms.get(args[0] as WebGLProgram)![args[1] as number] };
        if (key === 'getShaderParameter') return true;
        if (key === 'checkFramebufferStatus') return enums.get('FRAMEBUFFER_COMPLETE');
        if (key.startsWith('create')) {
          const handle = {};
          if (track) live.add(handle);
          return handle;
        }
        if (key === 'getUniformLocation') return { name: args[1] };
        if (key === 'useProgram') program = args[0] as WebGLProgram | null;
        if (key === 'bindFramebuffer') framebuffer = args[1] as WebGLFramebuffer | null;
        if (key === 'bindTexture' && track) {
          const tex = args[1] as WebGLTexture | null;
          if (tex && deletedTextures.has(tex)) glError = enumValue('INVALID_OPERATION');
          if (args[0] === enumValue('TEXTURE_3D')) textureBindings[activeUnit]![1] = tex;
          else textureBindings[activeUnit]![0] = tex;
        }
        if (key === 'bindTexture' && args[0] === enums.get('TEXTURE_2D')) texture = args[1] as WebGLTexture | null;
        if (key === 'deleteTexture' && track) {
          const tex = args[0] as WebGLTexture;
          deletedTextures.add(tex);
          for (const pair of textureBindings) {
            if (pair[0] === tex) pair[0] = null;
            if (pair[1] === tex) pair[1] = null;
          }
        }
        if (key === 'getError' && track) {
          const error = glError ?? enumValue('NO_ERROR');
          glError = null;
          return error;
        }
        return undefined;
      };
    },
  });
  void gl.FRAMEBUFFER_COMPLETE;
  return { gl, listeners, calls, uniforms, live };
}

// Release exactly one builder task, then let all its promise continuations run.
export function controlledTasks() {
  const pending: (() => void)[] = [];
  return {
    yieldTask: () => new Promise<void>(resolve => pending.push(resolve)),
    get pending() { return pending.length; },
    async step() {
      const next = pending.shift();
      if (!next) throw new Error('No pending scenery task');
      next();
      await yieldInitTask();
    },
    async until(done: () => boolean) {
      await yieldInitTask();
      for (let i = 0; !done(); i++) {
        if (i >= 1000) throw new Error('Scenery builder did not settle in 1000 tasks');
        await this.step();
      }
    },
  };
}

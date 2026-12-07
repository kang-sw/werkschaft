export interface GLCall {
  name: string;
  args: unknown[];
  program: WebGLProgram | null;
  framebuffer: WebGLFramebuffer | null;
  texture: WebGLTexture | null;
}

export function fakeGL() {
  const enums = new Map<string, number>();
  const listeners = new Map<string, EventListener>();
  const calls: GLCall[] = [];
  const sources = new Map<WebGLShader, string>();
  const uniforms = new Map<WebGLProgram, string[]>();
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
        calls.push({ name: key, args, program, framebuffer, texture });
        if (key === 'isContextLost' || key === 'isEnabled') return false;
        if (key === 'getParameter') return args[0] === enums.get('VIEWPORT') || args[0] === enums.get('SCISSOR_BOX') ? [0, 0, 800, 600] :
          args[0] === enums.get('COLOR_WRITEMASK') ? [true, true, true, true] : 0;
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
        if (key.startsWith('create')) return {};
        if (key === 'getUniformLocation') return { name: args[1] };
        if (key === 'useProgram') program = args[0] as WebGLProgram | null;
        if (key === 'bindFramebuffer') framebuffer = args[1] as WebGLFramebuffer | null;
        if (key === 'bindTexture' && args[0] === enums.get('TEXTURE_2D')) texture = args[1] as WebGLTexture | null;
        return undefined;
      };
    },
  });
  void gl.FRAMEBUFFER_COMPLETE;
  return { gl, listeners, calls, uniforms };
}

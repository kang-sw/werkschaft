import { recordingGL } from "./recording-gl.ts";

export function timerGL() {
  const recording = recordingGL();
  const extension = { TIME_ELAPSED_EXT: 2001, GPU_DISJOINT_EXT: 2002 };
  const state = { available: false, disjoint: false, milliseconds: 1, allocations: 0 };
  const gl = new Proxy(recording.gl, { get(target, key) {
    if (key === "QUERY_RESULT_AVAILABLE") return 2003;
    if (key === "QUERY_RESULT") return 2004;
    if (key === "getExtension") return (name: string) => {
      if (name === "EXT_disjoint_timer_query_webgl2") {
        recording.calls.push({ name: "getExtension", args: [name] }); return extension;
      }
      return target.getExtension(name);
    };
    if (key === "getParameter") return (p: number) => {
      if (p !== extension.GPU_DISJOINT_EXT) return target.getParameter(p);
      recording.calls.push({ name: "getParameter", args: [p] }); return state.disjoint;
    };
    if (key === "createQuery") return () => {
      const query = { index: ++state.allocations };
      recording.calls.push({ name: "createQuery", args: [] }); return query;
    };
    if (key === "getQueryParameter") return (query: WebGLQuery, p: number) => {
      recording.calls.push({ name: "getQueryParameter", args: [query, p] });
      return p === 2003 ? state.available : state.milliseconds * 1e6;
    };
    if (key === "beginQuery" || key === "endQuery" || key === "deleteQuery") return (...args: unknown[]) => {
      recording.calls.push({ name: key, args });
    };
    return Reflect.get(target, key);
  } });
  return { ...recording, gl, state };
}

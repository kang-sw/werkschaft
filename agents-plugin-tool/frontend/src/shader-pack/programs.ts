import { FS_QUAD_VERT } from "./glsl-stage-compat.ts";
import { mapCompileLog } from "./glsl-include.ts";
import type { ResolvedShader, ShaderIncludeError } from "./glsl-include.ts";

export interface ProgramUnit { key: string; vert?: ResolvedShader | null; frag: ResolvedShader }
export interface ParallelCompile { COMPLETION_STATUS_KHR: number }
export type ProgramTable = ReadonlyMap<string, WebGLProgram>;
export type CompileStatus = "pending" | "ready" | { error: ShaderIncludeError; code?: "compile" | "link" | "context" };
export interface RevisionTransaction {
  poll(): CompileStatus;
  /** Transfers ownership to the caller, which deletes the programs on retirement. */
  commit(): ProgramTable;
  /** Idempotent; after commit ownership has transferred and this does nothing. */
  abort(): void;
}

const DEFAULT_VERTEX: ResolvedShader = {
  source: FS_QUAD_VERT, engineInclude: null, stageCompat: null,
  lineMap: [undefined, ...FS_QUAD_VERT.split("\n").map((_, i) => ({ file: "<ws/fullscreen>", line: i + 1 }))],
};

function diagnostic(shader: ResolvedShader, log: string): ShaderIncludeError {
  const mapped = mapCompileLog(log, shader.lineMap);
  const first = mapped.split("\n").find(line => /:\d+:/.test(line));
  const match = first && /^(.*?):(\d+):\s*(.*)$/.exec(first);
  // A driver can report a line beyond the source. Its raw "ERROR: 0:N"
  // prefix is not a mapped filename; retain the log and fall back to the source.
  const mappedLocation = match && shader.lineMap.some(loc => loc?.file === match[1]);
  const location = shader.lineMap.find(loc => loc && !loc.file.startsWith("<"));
  return { file: mappedLocation ? match[1]! : location?.file ?? "<ws/program>",
    line: mappedLocation ? Number(match[2]) : location?.line ?? 1, message: mapped };
}

/** Compiles an entire revision without binding any program. Status queries are
 * deferred until every link completes when parallel compilation is available.
 * No handle from an active revision is accepted or touched by this transaction.
 */
export function compileRevision(gl: WebGL2RenderingContext, units: readonly ProgramUnit[],
  options: { parallel: ParallelCompile | null } = { parallel: null }): RevisionTransaction {
  const table = new Map<string, WebGLProgram>();
  const programs: Array<{ program: WebGLProgram; unit: ProgramUnit }> = [];
  const shaders: Array<{ shader: WebGLShader; source: ResolvedShader }> = [];
  let status: CompileStatus = "pending", transferred = false, cleaned = false;
  function cleanup() {
    if (cleaned || transferred) return;
    for (const { program } of programs) gl.deleteProgram(program);
    for (const { shader } of shaders) gl.deleteShader(shader);
    table.clear(); cleaned = true;
  }
  function fail(error: ShaderIncludeError, code: "compile" | "link" | "context" = "compile"): CompileStatus {
    status = { error, code }; cleanup(); return status;
  }
  try {
    for (const unit of units) {
      if (table.has(unit.key)) throw new Error("Duplicate program key: " + unit.key);
      const program = gl.createProgram();
      if (!program) throw new Error("Shader program allocation failed");
      table.set(unit.key, program); programs.push({ program, unit });
      for (const [type, source] of [[gl.VERTEX_SHADER, unit.vert ?? DEFAULT_VERTEX], [gl.FRAGMENT_SHADER, unit.frag]] as const) {
        const shader = gl.createShader(type);
        if (!shader) throw new Error("Shader allocation failed");
        shaders.push({ shader, source });
        gl.shaderSource(shader, source.source); gl.compileShader(shader); gl.attachShader(program, shader);
      }
      gl.linkProgram(program);
    }
  } catch (error) {
    fail({ file: "<ws/program>", line: 1, message: String(error) });
  }
  return {
    poll() {
      if (status !== "pending") return status;
      if (gl.isContextLost()) return fail({ file: "<ws/program>", line: 1, message: "WebGL context lost during compilation" }, "context");
      if (options.parallel) {
        // Visit all programs on each poll; avoid a compile/link query that blocks.
        const complete = programs.map(({ program }) => gl.getProgramParameter(program, options.parallel!.COMPLETION_STATUS_KHR));
        if (complete.some(value => !value)) return "pending";
      }
      for (const { shader, source } of shaders) {
        if (!gl.getShaderParameter(shader, gl.COMPILE_STATUS)) {
          return fail(diagnostic(source, gl.getShaderInfoLog(shader) || "Shader compilation failed"));
        }
      }
      for (const { program, unit } of programs) {
        if (!gl.getProgramParameter(program, gl.LINK_STATUS)) {
          return fail(diagnostic(unit.frag, gl.getProgramInfoLog(program) || "Program link failed"), "link");
        }
      }
      status = "ready";
      return status;
    },
    commit() {
      if (status !== "ready" || cleaned || transferred) throw new Error("Revision is not ready to commit");
      for (const { shader } of shaders) gl.deleteShader(shader);
      transferred = true;
      return table;
    },
    abort() {
      if (transferred || cleaned) return;
      fail({ file: "<ws/program>", line: 1, message: "Revision compilation aborted" });
    },
  };
}

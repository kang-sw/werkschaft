import { FILE_NAME_PATTERN } from "./manifest-types.ts";
import { envGlsl } from "./glsl-env.ts";
import { stageCompatGlsl } from "./glsl-stage-compat.ts";
import type { ShaderStage, StageCompatMode } from "./glsl-stage-compat.ts";
import type { UniformLayout } from "./frame-data.ts";

export type EngineInclude = "ws/env.glsl" | "ws/stage-compat.glsl";
export interface SourceLocation { file: string; line: number }
/** One-based generated line -> source location. Slot 0 is unused. No #line
 * directives: drivers consistently report physical generated line numbers.
 */
export type ShaderLineMap = readonly (SourceLocation | undefined)[];
export interface ShaderIncludeError extends SourceLocation { message: string }
/** Share this between vertex and fragment resolutions to enforce the program-wide
 * env/stage exclusion. Each stage still needs its own uniform declarations.
 * Only successful resolutions update this state.
 */
export interface ShaderProgramIncludes { engineInclude?: EngineInclude }
export interface ResolveShaderOptions extends UniformLayout {
  stage?: ShaderStage;
  program?: ShaderProgramIncludes;
}
export interface ResolvedShader {
  source: string;
  lineMap: ShaderLineMap;
  engineInclude: EngineInclude | null;
  /** null when stage-compat is absent; vertices always use common semantics. */
  stageCompat: StageCompatMode | null;
}

export function resolveShader(entryFile: string, files: Record<string, string>, options: ResolveShaderOptions = {}): ResolvedShader | ShaderIncludeError {
  const source = ["#version 300 es"];
  const lineMap: Array<SourceLocation | undefined> = [undefined, { file: "<ws/version>", line: 1 }];
  const seen = new Set<string>();
  let engineInclude = options.program?.engineInclude ?? null;
  let usedEngine: EngineInclude | null = null;
  let mode: StageCompatMode = "terrestrial";
  let stageExpanded = false;
  let stageCompat: StageCompatMode | null = null;
  const stage = options.stage ?? "fragment";
  const emit = (text: string, file: string, line: number) => { source.push(text); lineMap.push({ file, line }); };
  const fail = (file: string, line: number, message: string): ShaderIncludeError => ({ file, line, message });

  function expand(file: string, chain: string[]): ShaderIncludeError | null {
    if (!Object.hasOwn(files, file)) return fail(file, 1, "Shader file is missing: " + file);
    seen.add(file);
    let blockComment = false;
    const lines = files[file]!.replace(/\r\n?/g, "\n").split("\n");
    for (let i = 0; i < lines.length; i++) {
      const raw = lines[i]!;
      // Directives in comments are inert. Spaces retain token boundaries.
      let directive = "";
      for (let j = 0; j < raw.length; j++) {
        if (blockComment) {
          if (raw.slice(j, j + 2) === "*/") { blockComment = false; directive += " "; j++; }
        } else if (raw.slice(j, j + 2) === "//") break;
        else if (raw.slice(j, j + 2) === "/*") { blockComment = true; directive += " "; j++; }
        else directive += raw[j];
      }
      const line = i + 1;
      if (/^\s*#\s*version\b/.test(directive)) return fail(file, line, "Pack GLSL must not declare #version");
      if (/^\s*#\s*pragma\s+ws\b/.test(directive)) {
        const selector = /^\s*#\s*pragma\s+ws\s+stage_compat\((common|terrestrial)\)\s*$/.exec(directive);
        if (!selector) return fail(file, line, "Unknown ws pragma");
        if (stageExpanded) return fail(file, line, "stage_compat selector must precede its include");
        mode = selector[1] as StageCompatMode;
        emit("", file, line); continue;
      }
      if (!/^\s*#\s*include\b/.test(directive)) { emit(directive, file, line); continue; }
      const include = /^\s*#\s*include\s+(?:<([^>]+)>|"([^"]+)")\s*$/.exec(directive);
      if (!include) return fail(file, line, "Malformed #include");
      if (include[1]) {
        const name = include[1];
        if (name !== "ws/env.glsl" && name !== "ws/stage-compat.glsl") return fail(file, line, "Unknown engine include: <" + name + ">");
        if (engineInclude && engineInclude !== name) return fail(file, line, "Engine includes <ws/env.glsl> and <ws/stage-compat.glsl> are mutually exclusive");
        engineInclude = name; usedEngine = name;
        if (seen.has(name)) { emit("", file, line); continue; }
        seen.add(name);
        if (name === "ws/stage-compat.glsl") {
          stageExpanded = true; stageCompat = stage === "vertex" ? "common" : mode;
        }
        const text = name === "ws/env.glsl" ? envGlsl(options, stage) : stageCompatGlsl(options, stage, mode);
        const expanded = text.split("\n");
        for (let n = 0; n < expanded.length; n++) emit(expanded[n]!, "<" + name + ">", n + 1);
      } else {
        const name = include[2]!;
        if (!FILE_NAME_PATTERN.test(name) || !name.endsWith(".glsl")) return fail(file, line, "Invalid pack include file: " + name);
        if (chain.includes(name)) return fail(file, line, "Include cycle: " + [...chain, name].join(" -> "));
        if (seen.has(name)) { emit("", file, line); continue; }
        if (chain.length > 4) return fail(file, line, "Include depth exceeds 4: " + [...chain, name].join(" -> "));
        if (!Object.hasOwn(files, name)) return fail(file, line, "Include file is missing: " + name);
        const error = expand(name, [...chain, name]);
        if (error) return error;
      }
    }
    return null;
  }

  const error = expand(entryFile, [entryFile]);
  if (error) return error;
  if (options.program && engineInclude) options.program.engineInclude = engineInclude;
  return { source: source.join("\n"), lineMap, engineInclude: usedEngine, stageCompat };
}

/** ANGLE/Chrome/Safari: ERROR: 0:42: (optional column); Firefox/Mesa:
 * 0:42(7): error; desktop drivers: 0(42) : error. Unknown lines stay intact.
 */
export function mapCompileLog(log: string, lineMap: ShaderLineMap): string {
  return log.split("\n").map(line => {
    const match = /^(\s*(?:(?:ERROR|WARNING)\s*:\s*)?)\d+\s*:\s*(\d+)(?:\(\d+\)|:\d+(?=:))?\s*:\s*/i.exec(line)
      ?? /^(\s*(?:(?:ERROR|WARNING)\s*:\s*)?)\d+\((\d+)\)\s*:\s*/i.exec(line);
    if (!match) return line;
    const location = lineMap[Number(match[2])];
    return location ? location.file + ":" + location.line + ": " + line.slice(match[0].length) : line;
  }).join("\n");
}

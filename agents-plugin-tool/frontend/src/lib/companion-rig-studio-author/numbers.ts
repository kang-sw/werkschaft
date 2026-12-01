import type { ClipV2Document } from "../companion-clip-v2/validate.ts";
import { isRecord, nodeAt, replaceAt, stepOptions } from "./ast.ts";
import type { ASTPath } from "./ast.ts";

export type NumericUnit = "angle" | "coordinate" | "uv" | "time" | "scalar";
export interface NumericLiteral {
  readonly path: ASTPath;
  readonly value: number;
  readonly stepIndex: number;
  /** Non-at/mark cue ordinal across the document; at has -1. */
  readonly cueIndex: number;
  readonly atS: number;
  readonly opcode: string;
  readonly label: string;
  readonly unit: NumericUnit;
  readonly step: number;
}

const increments: Record<NumericUnit, number> = { angle: 1, coordinate: 0.01, uv: 0.01, time: 0.05, scalar: 0.05 };
const expressionOps = new Set(["add", "sub", "mul", "lerp", "x", "y", "z", "abs", "min", "max", "clamp", "remap", "osc", "pulse", "noise", "sig", "clock"]);

export function formatASTPath(path: ASTPath): string {
  return path.map((part, index) => typeof part === "number" ? "[" + part + "]"
    : /^[a-zA-Z_$][\w$]*$/.test(part) ? (index ? "." : "") + part : "[" + JSON.stringify(part) + "]").join("");
}

/** Input is a validated document. Every number under steps is included, in source order. */
export function extractNumericLiterals(document: ClipV2Document): readonly NumericLiteral[] {
  const result: NumericLiteral[] = [];
  let atS = 0;
  let cueIndex = -1;
  document.steps.forEach((step, stepIndex) => {
    const opcode = step[0] as string;
    if (opcode === "at") atS = step[1] as number;
    else if (opcode !== "mark") cueIndex++;
    const options = stepOptions(step);
    function walk(node: unknown, path: ASTPath, unit: NumericUnit): void {
      if (typeof node === "number") {
        result.push(Object.freeze({ path: Object.freeze([...path]), value: node, stepIndex,
          cueIndex: opcode === "at" ? -1 : cueIndex, atS, opcode,
          label: formatASTPath(path.slice(2)), unit, step: increments[unit] }));
      } else if (Array.isArray(node)) {
        const op = node[0];
        const nextUnit = op === "dir" ? "angle" : op === "uv_of" ? "uv"
          : op === "rel" || op === "local" ? "coordinate"
          : typeof op === "string" && expressionOps.has(op) ? "scalar" : unit;
        node.forEach((child, index) => walk(child, [...path, index], nextUnit));
      } else if (isRecord(node)) {
        for (const [key, child] of Object.entries(node)) {
          walk(child, [...path, key], unit);
        }
      }
    }
    step.forEach((node, index) => {
      let unit: NumericUnit = opcode === "at" ? "time"
        : opcode === "bone" || opcode === "pose" || (opcode === "hips" && index === 2 && !isRecord(node)) ? "angle"
        : opcode === "expr" || opcode === "reflex" || opcode === "blend" || opcode === "blend_off" ? "scalar" : "coordinate";
      const path: ASTPath = ["steps", stepIndex, index];
      if (options?.index === index) {
        for (const [key, child] of Object.entries(options.value)) {
          unit = key === "dur" || key === "loop" ? "time" : key === "rot" ? "angle"
            : ["offset", "pos", "arc", "via", "pole", "aim"].includes(key) ? "coordinate" : "scalar";
          walk(child, [...path, key], unit);
        }
      } else walk(node, path, unit);
    });
  });
  return Object.freeze(result);
}

/** Only existing numeric leaves under steps may change. Validate the whole clip before save. */
export function patchNumericLiteral(document: ClipV2Document, path: ASTPath, value: number): ClipV2Document {
  if (!Number.isFinite(value)) throw new Error("Numeric literal must be finite");
  if (path.length < 3 || path[0] !== "steps" || typeof nodeAt(document, path) !== "number") {
    throw new Error("Expected an existing numeric leaf under steps");
  }
  return replaceAt(document, path, value);
}

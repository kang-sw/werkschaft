import { nodeAt } from "./ast.ts";
import type { ClipV2Document } from "../companion-clip-v2/validate.ts";
import type { NumericLiteral } from "./numbers.ts";

/** Label only recognized operands; scalar expression coefficients retain their AST labels. */
export function cueFieldLabel(document: ClipV2Document, chip: NumericLiteral,
  direction: (label: "Yaw" | "Pitch") => string = label => label): string {
  const path = chip.path, leaf = path.at(-1);
  const fallback = chip.label || chip.opcode;
  if (leaf === "dur") return "dur (s)";
  if (leaf === "w" || leaf === "arc" || leaf === "split") return leaf;
  if (typeof leaf !== "number") return fallback;
  const step = document.steps[chip.stepIndex]!;
  const parent = nodeAt(document, path.slice(0, -1));
  if (!Array.isArray(parent)) return fallback;
  if (chip.opcode === "look" && parent[0] === "dir" && (leaf === 1 || leaf === 2)) {
    return direction(leaf === 1 ? "Yaw" : "Pitch") + " (°)";
  }
  const rotation = (axis: number) => ["Rx", "Ry", "Rz"][axis]! + " (°)";
  if (chip.opcode === "bone" && path.length === 3 && leaf >= 2 && leaf <= 4) return rotation(leaf - 2);
  const pose = chip.opcode === "pose" && path.length === 5 && path[2] === 1;
  const rot = path.length === 5 && path[3] === "rot";
  const hips = chip.opcode === "hips" && path.length === 4 && path[2] === 2;
  if ((pose || rot || hips) && parent.length === 3 && leaf <= 2) return rotation(leaf);
  const coordinate = (axis: number) => ["X", "Y", "Z"][axis]! + " (m)";
  if ((parent[0] === "rel" || parent[0] === "local") && leaf >= 2 && leaf <= 4) return coordinate(leaf - 2);
  const namedPoint = path.some(part => ["pos", "offset", "pole", "via"].includes(String(part)));
  const pointOperand = (chip.opcode === "ik" && path[2] === 2) ||
    (["hips", "look"].includes(chip.opcode) && path[2] === 1) ||
    (chip.opcode === "prop" && Array.isArray(step[2]) && step[2][0] === "world" && path[2] === 2);
  if ((namedPoint || pointOperand) && chip.unit === "coordinate") {
    if (parent.length === 3 && typeof parent[0] !== "string" && leaf <= 2) return coordinate(leaf);
    if (parent[0] === "vec" && leaf >= 1 && leaf <= 3) return coordinate(leaf - 1);
  }
  return fallback;
}

import type { ClipV2Document } from "../companion-clip-v2/validate.ts";

export type ASTPath = readonly (string | number)[];

export function isRecord(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

export function nodeAt(root: unknown, path: ASTPath): unknown {
  let node = root;
  for (const key of path) {
    if (Array.isArray(node)) {
      if (typeof key !== "number" || !Number.isInteger(key) || key < 0 || key >= node.length) throw new Error("Invalid AST path");
      node = node[key];
    } else if (isRecord(node) && typeof key === "string" && Object.hasOwn(node, key)) node = node[key];
    else throw new Error("Invalid AST path");
  }
  return node;
}

// Copies only ancestors, preserving untouched subtrees and null-prototype records.
export function replaceAt<T>(root: T, path: ASTPath, value: unknown): T {
  nodeAt(root, path);
  function replace(node: unknown, depth: number): unknown {
    if (depth === path.length) return value;
    const key = path[depth]!;
    if (Array.isArray(node)) {
      const next = node.slice();
      next[key as number] = replace(node[key as number], depth + 1);
      return next;
    }
    const record = node as Record<string, unknown>;
    const next = Object.assign(Object.create(Object.getPrototypeOf(record)) as Record<string, unknown>, record);
    next[key as string] = replace(record[key as string], depth + 1);
    return next;
  }
  return replace(root, 0) as T;
}

export function stepOptions(step: readonly unknown[]): { index: number; value: Record<string, unknown> } | undefined {
  // Pose's bone map and hips' position are operands, never options.
  const index = step.length - 1;
  const tail = step[index];
  return index > 1 && isRecord(tail) ? { index, value: tail } : undefined;
}

export function replaceStep(document: ClipV2Document, stepIndex: number, step: unknown[]): ClipV2Document {
  return replaceAt(document, ["steps", stepIndex], step);
}

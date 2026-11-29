// Seed module: proves the TypeScript pipeline end to end (tsc --noEmit, node
// --test, esbuild into assets/generated/, go:embed, dev assets). It is a real,
// pure helper; new frontend modules follow its shape: strict ESM, no DOM
// globals at import time, relative imports spelled with their .ts extension.

const UNITS = ["B", "KiB", "MiB", "GiB", "TiB"] as const;

/** Formats a byte count with binary units: 1536 -> "1.5 KiB". */
export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 0) {
    return "-";
  }
  let value = bytes;
  let unit = 0;
  while (value >= 1024 && unit < UNITS.length - 1) {
    value /= 1024;
    unit++;
  }
  const digits = unit === 0 || value >= 10 ? 0 : 1;
  return `${value.toFixed(digits)} ${UNITS[unit]}`;
}

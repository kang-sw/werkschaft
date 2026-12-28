import type { Measurement } from "./contract.ts";

export function percent(value: Measurement): string {
  return value === null ? "—" : value.toFixed(1) + "%";
}

export function bytes(value: Measurement): string {
  if (value === null) return "—";
  return value >= 2 ** 30 ? (value / 2 ** 30).toFixed(1) + " GB" : Math.round(value / 2 ** 20) + " MB";
}

export function rate(value: Measurement): string {
  return value === null ? "—" : (value / 1e6).toFixed(1) + " MB/s";
}

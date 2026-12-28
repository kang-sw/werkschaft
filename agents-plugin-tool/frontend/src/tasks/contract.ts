// Wire fields mirror wstasks/contract.go. Only a process pass supplies a tree.
// Null is an unavailable measurement, distinct from a measured zero.
export type Measurement = number | null;
export type Status = "ok" | "warming" | "failed" | "unsupported";
export type Translator = (key: string, ...args: (string | number)[]) => string;

export interface LivePoint {
  ts: number;
  core_pct: Measurement[];
  net_rx_bps: Measurement;
  net_tx_bps: Measurement;
}

export interface Host extends LivePoint {
  os: string;
  core_count: number;
  daemon_pid: number;
  daemon_threads: Measurement;
  daemon_handles: Measurement;
  uptime_s: Measurement;
  cpu_pct: Measurement;
  mem_pct: Measurement;
  mem_used_bytes: Measurement;
  mem_total_bytes: Measurement;
  swap_used_bytes: Measurement;
  swap_total_bytes: Measurement;
  disk_read_bps: Measurement;
  disk_write_bps: Measurement;
  status: Record<"cpu" | "cores" | "memory" | "swap" | "disk" | "network" | "uptime" | "threads" | "handles", Status>;
}

export interface AggregatePoint {
  ts: number;
  gap_before?: boolean;
  cpu_pct: number;
  mem_pct: number;
  disk_read_bps: number;
  disk_write_bps: number;
}

export interface ProcessRow {
  pid: number;
  ppid: number;
  root?: boolean;
  name: string;
  state: string;
  role: "" | "ws-mcp" | "agent" | "exec";
  summary: boolean;
  child_count: number;
  cpu_pct: Measurement;
  rss_bytes: Measurement;
  io_read_bps: Measurement;
  io_write_bps: Measurement;
  handles: Measurement;
  // Summary values can be partial even when the worst child status is failed.
  status: Record<"cpu" | "rss" | "io" | "handles", Exclude<Status, "unsupported">>;
}

export interface ProcessTree {
  processes: ProcessRow[];
  total_processes: number;
  truncated: boolean;
  attribution: "complete" | "degraded";
  process_status: Exclude<Status, "warming">;
  process_ts: number;
}

export interface Capabilities {
  disk: boolean;
  gpu: boolean;
  vram: boolean;
  handles: "handle" | "fd";
}

export interface Snapshot extends Partial<ProcessTree> {
  capabilities: Capabilities;
  host: Host;
  history?: {
    aggregate: AggregatePoint[];
    aggregate_step_ms: number;
    disk_validity_known: boolean;
    live: LivePoint[];
  };
}

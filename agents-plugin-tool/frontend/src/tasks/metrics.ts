import type { Measurement, ProcessTree, Snapshot, Status, Translator } from "./contract.ts";
import { bytes, percent, rate } from "./format.ts";
import type { TaskHistory } from "./history.ts";

export const metrics = ["cpu", "ram", "disk", "network", "gpu"] as const;
export type Metric = typeof metrics[number];

type Stat = [label: string, value: string, color?: Metric, status?: Status];
type Segment = [label: string, size: number, color?: Metric];

export interface MetricView {
  name: string;
  value: string;
  status: Status;
  stats: Stat[];
  segments?: Segment[];
  caveat?: string;
  notice?: string;
}

function uptime(seconds: Measurement, tr: Translator): string {
  if (seconds === null) return "—";
  const days = Math.floor(seconds / 86400);
  const two = (n: number) => String(Math.floor(n)).padStart(2, "0");
  return tr("js.tasks.perf.days", days) + " " + two(seconds / 3600 % 24) + ":" + two(seconds / 60 % 60);
}

export function sum(a: Measurement, b: Measurement): Measurement {
  return a === null || b === null ? null : a + b;
}

export function megabits(value: Measurement): Measurement {
  return value === null ? null : value * 8 / 1e6;
}

function networkRate(value: Measurement): string {
  return value === null ? "—" : megabits(value)!.toFixed(1) + " Mbps";
}

export function statusText(tr: Translator, status: Status): string {
  switch (status) {
    case "ok": return "";
    case "unsupported": return tr("js.tasks.perf.unsupported");
    case "warming": return tr("js.tasks.process.warming");
    case "failed": return tr("js.tasks.process.unavailable");
  }
}

export function metricViews(tr: Translator, snapshot: Snapshot, history: TaskHistory,
  tree: ProcessTree | undefined): Record<Metric, MetricView> {
  const { host, capabilities } = snapshot;
  const { status } = host;
  const current = history.aggregate.at(-1)!;
  const live = history.live.at(-1)!;
  const daemon = tree?.process_status === "ok" ?
    tree.processes.find(row => !row.summary && row.pid === host.daemon_pid && row.role === "ws-mcp") : undefined;
  const daemonCPU = daemon?.status.cpu === "ok" ? daemon.cpu_pct : null;
  const rss = daemon?.status.rss === "ok" ? daemon.rss_bytes : null;
  const total = status.memory === "ok" ? host.mem_total_bytes : null;
  const used = status.memory === "ok" ? host.mem_used_bytes : null;
  const free = used !== null && total !== null && used <= total ? total - used : null;
  const swap = status.swap === "ok" ? host.swap_used_bytes : null;
  const totalLabel = tr("js.tasks.perf.total");
  const usedLabel = tr("js.tasks.perf.used");
  const freeLabel = tr("js.tasks.perf.free");
  const swapLabel = tr("js.tasks.perf.swap");
  const rssLabel = tr("js.tasks.perf.daemon_rss");
  const segments: Segment[] = [];
  // Swap is disk-backed. Scale it alongside physical RAM only in the combined bar.
  if (free !== null && used !== null) {
    if (rss !== null && rss <= used) {
      segments.push([rssLabel, rss, "cpu"], [tr("js.tasks.perf.other_used"), used - rss, "ram"]);
    } else segments.push([usedLabel, used, "ram"]);
    if (swap !== null) segments.push([swapLabel, swap, "disk"]);
    segments.push([freeLabel, free]);
  }
  const disk = capabilities.disk ? status.disk : "unsupported";
  const off = disk === "unsupported";
  const gpuPlanned = !capabilities.gpu && !capabilities.vram;
  const cpu = percent(current.cpu_pct);
  const daemonLabel = tr("js.tasks.process.daemon");
  const coreLabel = tr("js.tasks.perf.cores");
  const uptimeLabel = tr("js.tasks.perf.uptime");
  return {
    cpu: {
      name: tr("js.tasks.process.cpu"), value: cpu, status: status.cpu,
      caveat: status.cores === "ok" ? "" : coreLabel + " · " + statusText(tr, status.cores),
      stats: [
        [totalLabel, cpu, undefined, status.cpu],
        [coreLabel, host.core_count > 0 ? String(host.core_count) : "—", undefined, status.cores],
        [uptimeLabel, uptime(status.uptime === "ok" ? host.uptime_s : null, tr), undefined, status.uptime],
        [daemonLabel, percent(daemonCPU), "cpu", daemon?.status.cpu],
      ],
    },
    ram: {
      name: tr("js.tasks.perf.ram"), value: percent(current.mem_pct), status: status.memory,
      stats: [
        [totalLabel, bytes(total)], [usedLabel, bytes(used), "ram"],
        [swapLabel, bytes(swap), "disk", status.swap], [freeLabel, bytes(free)], [rssLabel, bytes(rss), "cpu", daemon?.status.rss],
      ],
      segments: segments.filter(([, size]) => size > 0),
    },
    disk: {
      name: tr("js.tasks.process.disk"), status: disk,
      value: off ? tr("js.tasks.perf.per_process") : rate(sum(current.disk_read_bps, current.disk_write_bps)),
      notice: off ? tr("js.tasks.perf.disk_notice") : "",
      caveat: !off && history.aggregate.some(p => p.disk_unverified) ? tr("js.tasks.perf.disk_history") : "",
      stats: off ? [] : [
        [tr("js.tasks.process.read"), rate(current.disk_read_bps), "disk"],
        [tr("js.tasks.process.write"), rate(current.disk_write_bps), "cpu"],
        [tr("js.tasks.perf.peak_read"), rate(history.peak("disk_read_bps"))],
      ],
    },
    network: {
      name: tr("js.tasks.perf.network"), status: status.network,
      value: networkRate(sum(live.net_rx_bps, live.net_tx_bps)),
      stats: [
        [tr("js.tasks.perf.receive"), networkRate(live.net_rx_bps), "network"],
        [tr("js.tasks.perf.send"), networkRate(live.net_tx_bps), "cpu"],
      ],
    },
    // V1 has capability flags but no GPU or VRAM samples.
    gpu: {
      name: tr("js.tasks.perf.gpu"), value: gpuPlanned ? tr("js.tasks.perf.planned") : "—",
      status: gpuPlanned ? "unsupported" : "failed",
      notice: gpuPlanned ? tr("js.tasks.perf.gpu_notice") : tr("js.tasks.process.unavailable"), stats: [],
    },
  };
}

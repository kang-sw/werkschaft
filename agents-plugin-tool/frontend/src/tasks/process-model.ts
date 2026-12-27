import type { Measurement, ProcessRow } from "./contract.ts";

export const PROCESS_LIMIT = 200;
export const columns = ["name", "pid", "cpu", "rss", "disk", "fd"] as const;
export type Column = typeof columns[number];

export function throughput(row: ProcessRow): Measurement {
  return row.io_read_bps === null || row.io_write_bps === null ? null : row.io_read_bps + row.io_write_bps;
}

function field(row: ProcessRow, key: Column) {
  switch (key) {
    case "name": return row.name;
    case "pid": return row.summary ? null : row.pid;
    case "cpu": return row.cpu_pct;
    case "rss": return row.rss_bytes;
    case "disk": return throughput(row);
    case "fd": return row.handles;
  }
}

interface Branch {
  row: ProcessRow;
  children: Branch[];
  open: boolean;
  matches: boolean;
}

export interface VisibleRow {
  row: ProcessRow;
  depth: number;
  count: number;
  open: boolean;
}

/** Only the currently supplied forest carries disclosure state between passes. */
export class ProcessModel {
  private roots: Branch[] = [];
  private branches = new Map<number, Branch>();
  sort: Column = "cpu";
  descending = true;

  update(rows: ProcessRow[]): void {
    const previous = this.branches;
    this.branches = new Map();
    this.roots = [];
    for (const row of rows.slice(0, PROCESS_LIMIT)) {
      this.branches.set(row.pid, { row, children: [], open: false, matches: false });
    }
    for (const branch of this.branches.values()) {
      const { root, ppid } = branch.row;
      // A reused or cycled PPID can still be present in the same pass.
      const parent = !root && ppid > 0 ? this.branches.get(ppid) : undefined;
      (parent?.children ?? this.roots).push(branch);
    }

    // Discover daemon paths bottom-up, without reopening a user's collapsed group.
    function initialize(branch: Branch): boolean {
      const { pid, role, summary } = branch.row;
      let daemon = role === "ws-mcp" && !summary;
      for (const child of branch.children) if (initialize(child)) daemon = true;
      const prior = previous.get(pid);
      branch.open = prior ? prior.open : pid === 1 || daemon;
      return daemon;
    }
    this.roots.forEach(initialize);
    this.order();
  }

  setSort(key: Column): void {
    this.descending = key === this.sort ? !this.descending : key !== "name" && key !== "pid";
    this.sort = key;
    this.order();
  }

  private order(): void {
    const compare = (a: Branch, b: Branch) => {
      const x = field(a.row, this.sort);
      const y = field(b.row, this.sort);
      const tie = a.row.pid - b.row.pid;
      if (x === null) return y === null ? tie : 1;
      if (y === null) return -1;
      const diff = typeof x === "string" ? x.localeCompare(String(y)) : x - Number(y);
      return (this.descending ? -diff : diff) || tie;
    };
    this.roots.sort(compare);
    for (const branch of this.branches.values()) branch.children.sort(compare);
  }

  get groups(): number {
    let count = 0;
    for (const branch of this.branches.values()) if (branch.children.length) count++;
    return count;
  }

  get allOpen(): boolean {
    for (const branch of this.branches.values()) if (branch.children.length && !branch.open) return false;
    return true;
  }

  toggle(pid?: number): void {
    if (pid === undefined) {
      const open = !this.allOpen;
      for (const branch of this.branches.values()) if (branch.children.length) branch.open = open;
    } else {
      const branch = this.branches.get(pid);
      if (branch) branch.open = !branch.open;
    }
  }

  visible(search: string): VisibleRow[] {
    const query = search.trim().toLowerCase();
    const rows: VisibleRow[] = [];
    function match(branch: Branch): boolean {
      const { pid, name, summary } = branch.row;
      let hit = name.toLowerCase().includes(query) || (!summary && String(pid).includes(query));
      for (const child of branch.children) if (match(child)) hit = true;
      branch.matches = hit;
      return hit;
    }
    function visit(branch: Branch, depth: number): void {
      const children = query ? branch.children.filter(child => child.matches) : branch.children;
      const open = !!children.length && (!!query || branch.open);
      rows.push({ row: branch.row, depth, count: children.length, open });
      if (open) for (const child of children) visit(child, depth + 1);
    }
    for (const root of this.roots) if (!query || match(root)) visit(root, 0);
    return rows;
  }
}

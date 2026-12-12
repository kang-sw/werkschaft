import { OrderIndex } from "./exec-hud-order.ts";
import type { Cost } from "./exec-hud-order.ts";

const SECOND = 1000, MINUTE = 60 * SECOND, HOUR = 60 * MINUTE, DAY = 24 * HOUR;
const MONTH = 30 * DAY, YEAR = 365 * DAY;

/** Next label change of dashboard relAgo, including its short twelfth month. */
export function nextRelativeAgeDeadline(since: number, now: number): number {
  const age = Math.max(0, now - since);
  let boundary: number;
  if (age < MINUTE) boundary = MINUTE;
  else if (age < HOUR) boundary = (Math.floor(age / MINUTE) + 1) * MINUTE;
  else if (age < DAY) boundary = (Math.floor(age / HOUR) + 1) * HOUR;
  else if (age < MONTH) boundary = (Math.floor(age / DAY) + 1) * DAY;
  else if (age < YEAR) boundary = Math.min(YEAR, (Math.floor(age / MONTH) + 1) * MONTH);
  else boundary = (Math.floor(age / YEAR) + 1) * YEAR;
  return since + boundary;
}

interface Age { since: number; deadline: number }

/** One indexed deadline per visible relative-age key; never retains DOM nodes. */
export class RelativeAgeSchedule {
  private cost: Cost = { visits: 0, indexVisits: 0, sorts: 0 };
  private ages = new Map<string, Age>();
  private order = new OrderIndex(this.cost);
  get size(): number { return this.ages.size; }
  stats(reset = false): Cost & { size: number; pending: number } {
    const out = { ...this.cost, size: this.size, pending: this.order.size };
    if (reset) this.cost.visits = this.cost.indexVisits = this.cost.sorts = 0;
    return out;
  }
  set(id: string, since: number, now: number): void {
    if (!Number.isFinite(since) || !Number.isFinite(now)) { this.delete(id); return; }
    this.cost.visits++;
    const deadline = nextRelativeAgeDeadline(since, now);
    this.ages.set(id, { since, deadline });
    this.order.set({ id, group: 0, time: deadline, attention: 0, failures: 0, warnings: 0, live: 0, ticking: 0 });
  }
  delete(id: string): void { this.ages.delete(id); this.order.delete(id); }
  clear(): void { this.ages.clear(); this.order.clear(); }
  nextDeadline(): number {
    const id = this.order.first();
    return id === undefined ? 0 : this.ages.get(id)!.deadline;
  }
  /** Missed intervals coalesce to one due ID, rescheduled from the supplied now. */
  advance(now: number): string[] {
    const due: string[] = [];
    for (;;) {
      const id = this.order.first();
      if (id === undefined) break;
      const age = this.ages.get(id)!;
      if (age.deadline > now) break;
      due.push(id);
      this.set(id, age.since, now);
    }
    return due;
  }
}

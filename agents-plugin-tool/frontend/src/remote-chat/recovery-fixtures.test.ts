import assert from "node:assert/strict";
import type { AdapterSocket, AdapterTimers, SocketFactory } from "./adapters.ts";
function deferred<T>() { let resolve!: (v: T) => void; const promise = new Promise<T>((yes) => { resolve = yes; }); return {promise, resolve}; }
export class FakeTimers implements AdapterTimers {
  now = 0;
  private id = 0;
  readonly pending = new Map<number, { at: number; delay: number; callback: () => void }>();
  private watchers: { delay: number; resolve: () => void }[] = [];
  setTimeout(callback: () => void, delay: number): number {
    const id = ++this.id;
    this.pending.set(id, { at: this.now + delay, delay, callback });
    for (const watcher of this.watchers.filter((watcher) => watcher.delay === delay)) watcher.resolve();
    this.watchers = this.watchers.filter((watcher) => watcher.delay !== delay);
    return id;
  }
  clearTimeout(timer: unknown): void { this.pending.delete(timer as number); }
  scheduled(delay: number): Promise<void> {
    if ([...this.pending.values()].some((timer) => timer.delay === delay)) return Promise.resolve();
    return new Promise((resolve) => this.watchers.push({ delay, resolve }));
  }
  advance(ms: number): void {
    const until = this.now + ms;
    for (;;) {
      const next = [...this.pending].filter(([, timer]) => timer.at <= until).sort((a, b) => a[1].at - b[1].at || a[0] - b[0])[0];
      if (!next) break;
      this.now = next[1].at;
      this.pending.delete(next[0]);
      next[1].callback();
    }
    this.now = until;
  }
}

class FakeSocket implements AdapterSocket {
  readyState = 0;
  onopen: AdapterSocket["onopen"] = null;
  onmessage: AdapterSocket["onmessage"] = null;
  onclose: AdapterSocket["onclose"] = null;
  onerror: AdapterSocket["onerror"] = null;
  readonly sent: string[] = [];
  readonly closed = deferred<number>();
  private watchers: { predicate: (raw: string) => boolean; resolve: (raw: string) => void }[] = [];
  send(raw: string): void {
    assert.equal(this.readyState, 1);
    this.sent.push(raw);
    for (const watcher of this.watchers.filter((watcher) => watcher.predicate(raw))) watcher.resolve(raw);
    this.watchers = this.watchers.filter((watcher) => !watcher.predicate(raw));
  }
  open(): void { this.readyState = 1; this.onopen?.(new Event("open")); }
  message(value: unknown): void {
    const data = typeof value === "string" ? value : JSON.stringify(value);
    this.onmessage?.(new MessageEvent("message", { data }));
  }
  close(code = 1000): void { this.readyState = 3; this.closed.resolve(code); }
  serverClose(code: number): void { this.close(code); this.onclose?.({ code } as CloseEvent); }
  waitForSend(predicate: (raw: string) => boolean): Promise<string> {
    const existing = this.sent.find(predicate);
    if (existing !== undefined) return Promise.resolve(existing);
    return new Promise((resolve) => this.watchers.push({ predicate, resolve }));
  }
  json(): Record<string, unknown>[] {
    return this.sent.filter((raw) => raw.startsWith("{")).map((raw: string) => JSON.parse(raw) as Record<string, unknown>);
  }
}
export function sockets(): { factory: SocketFactory; all: FakeSocket[]; urls: string[]; protocols: (string[] | undefined)[] } {
  const all: FakeSocket[] = [];
  const urls: string[] = [];
  const protocols: (string[] | undefined)[] = [];
  return { all, urls, protocols, factory: (url, protocolsArg) => {
    const socket = new FakeSocket();
    all.push(socket); urls.push(url); protocols.push(protocolsArg);
    return socket;
  } };
}

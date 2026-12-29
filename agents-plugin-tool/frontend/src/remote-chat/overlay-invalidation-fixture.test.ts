import assert from "node:assert/strict";
import type { TestContext } from "node:test";
import { mountDesktopDrawer, mountMobilePwa } from "../remote-chat.ts";
import { LocalDaemonHostAdapter } from "./adapters.ts";
import { RemoteChatBroker } from "./broker.ts";
import { MemoryStore } from "./storage.ts";
import { indexedDBFixture } from "./account-idb-fixture.test.ts";
import { contact, room, documentFixture, drain } from "./ui-fixture.test.ts";
import type { MountOptions, ServeStatusView } from "./types.ts";

export function deferred<T = void>() {
  let resolve!: (value: T) => void, reject!: (cause: unknown) => void;
  const promise = new Promise<T>((yes, no) => { resolve = yes; reject = no; });
  return { promise, resolve, reject };
}

/** Traversals enter an ordered task queue. Calling back never dispatches inline. */
export function orderedHistory(win: Window) {
  const entries: unknown[] = [{ rcView: "list" }];
  const pending: number[] = [];
  let index = 0, backs = 0;
  const history = {
    get state() { return entries[index]; },
    get length() { return entries.length; },
    pushState(state: unknown) { entries.splice(index + 1); entries.push(structuredClone(state)); index++; },
    replaceState(state: unknown) { entries[index] = structuredClone(state); },
    back() { backs++; pending.push(-1); },
    forward() { pending.push(1); },
    go(delta: number) { pending.push(delta); },
  };
  Object.assign(win, { history });
  async function step() {
    assert.ok(pending.length, "a browser traversal must be queued");
    await Promise.resolve();
    const target = index + pending.shift()!;
    if (target >= 0 && target < entries.length) {
      index = target;
      win.dispatchEvent(Object.assign(new Event("popstate"), { state: structuredClone(entries[index]) }));
    }
  }
  return { history, entries, get index() { return index; }, get backs() { return backs; },
    get pending() { return pending.length; }, step,
    async settle() {
      let turns = 0;
      while (pending.length) { assert.ok(++turns < 100, "history must converge"); await step(); }
    },
    active() { return entries.slice(0, index + 1); },
  };
}

export function localServe(t: TestContext) {
  const adapter = new LocalDaemonHostAdapter("desk");
  const status: ServeStatusView = {
    transport_kind: "cf_oauth", host_id: "desk", host_name: "Desk",
    relay_url: "https://relay.example", has_host_token: true, connection_state: "connected",
    last_error: "", paired_count: 0, worker_name: "test-worker", has_staged_cf_worker: true, can_verify_only: false,
  };
  t.mock.method(adapter.api, "serveStatus", async () => status);
  t.mock.method(adapter.api, "cfDeployStatus", async () => ({ job_id: "", state: "idle", step: "" }));
  t.mock.method(adapter.api, "listDevices", async () => ({ devices: [] }));
  t.mock.method(adapter.api, "listSessions", async () => ({ entries: [] }));
  // Legacy Serve fixtures expose neither optional account nor mesh APIs.
  Object.assign(adapter.api, { account: undefined, mesh: undefined });
  t.after(() => adapter.disconnect());
  return { adapter, status };
}

export async function mounted(t: TestContext, mode: "mobile" | "desktop" = "mobile", wide = false, extra: Partial<MountOptions> = {}) {
  const dom = documentFixture(wide), history = orderedHistory(dom.doc.defaultView!);
  const store = new MemoryStore();
  await store.putHost({ host_id: "pc", host_name: "PC", relay_url: "https://relay.example",
    is_local: false, status: "paired", last_seq: 0, updated_at: "" });
  await store.putContact(contact);
  await store.putConversation({ ...room, conv_kind: "group", room_title: "Group" });
  await store.putConversation({ ...room, conv_id: "other", room_title: "Other" });
  const broker = new RemoteChatBroker({ store }); await broker.ready;
  const element = dom.raw.createElement("main"); dom.raw.body.append(element);
  const view = (mode === "mobile" ? mountMobilePwa : mountDesktopDrawer)(element as unknown as HTMLElement,
    { broker, locale: "ko", ...extra });
  t.after(() => { view.destroy(); broker.close(); });
  await drain(broker);
  return { ...dom, history, store, broker, element, view };
}


/** Pause open success after upgrade so teardown races need no clock. */
export function gatedDiskOpen(t: TestContext, fixture: ReturnType<typeof indexedDBFixture>) {
  const release = deferred(), entered = deferred(), delivered = deferred();
  const open = fixture.factory.open.bind(fixture.factory);
  let closes = 0;
  t.mock.method(fixture.factory, "open", (name: string, version?: number) => {
    const req = open(name, version);
    if (name !== "ws-remote-blob-cache") return req;
    const close = req.result.close.bind(req.result);
    t.mock.method(req.result, "close", () => { closes++; close(); });
    let success: IDBOpenDBRequest["onsuccess"] = null;
    Object.defineProperty(req, "onsuccess", {
      get: () => () => {
        entered.resolve();
        void release.promise.then(() => { success?.call(req, new Event("success")); delivered.resolve(); });
      },
      set: (value: IDBOpenDBRequest["onsuccess"]) => { success = value; },
    });
    return req;
  });
  return { release, entered, delivered, get closes() { return closes; } };
}

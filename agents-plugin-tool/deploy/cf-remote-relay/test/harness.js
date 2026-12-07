import assert from "node:assert/strict";
import { createHash, createPrivateKey, createPublicKey, sign } from "node:crypto";
import { AccountDirectoryDO } from "../src/account.js";
import { DatabaseSync } from "node:sqlite";
import worker, { RemoteRelayDO } from "../src/worker.js";

// A small row-based SQL subset, independent of the relay's state machine.
// Every statement is also executed on real in-memory SQLite and compared.
export class MockSQL {
  constructor() {
    this.tables = new Map();
    this.db = new DatabaseSync(":memory:");
    this.reads = 0;
    this.writes = 0;
  }
  exec(sql, ...args) {
    let result = [];
    const create = /^CREATE TABLE IF NOT EXISTS (\w+) \((.+)\)$/.exec(sql);
    const select = /^SELECT ([\w,]+) FROM (\w+)$/.exec(sql);
    const insert = /^INSERT INTO (\w+)\(([\w,]+)\) VALUES\(([?,]+)\) ON CONFLICT\(([\w,]+)\) DO UPDATE SET (\w+)=excluded\.(\w+)$/.exec(sql);
    const del = /^DELETE FROM (\w+) WHERE (.+)$/.exec(sql);
    const mutating = Boolean(create || insert || del);
    if (mutating) {
      this.writes++;
      if (this.failAfter !== undefined && this.failAfter-- === 0) {
        this.failAfter = undefined;
        throw new Error("injected SQL failure");
      }
    }
    if (create) {
      const [, name, definition] = create;
      if (!this.tables.has(name)) {
        const primary = /PRIMARY KEY\(([^)]+)\)/.exec(definition)[1].split(",");
        const columns = definition.slice(0, definition.indexOf(", PRIMARY KEY")).split(", ").map(s => s.split(" ")[0]);
        this.tables.set(name, { primary, columns, rows: new Map() });
      }
      this.db.exec(sql);
    } else if (select) {
      this.reads++;
      const [, columns, name] = select;
      result = [...this.tables.get(name).rows.values()].map(row =>
        Object.fromEntries(columns.split(",").map(column => [column, row[column]])));
      const native = this.db.prepare(sql).all().map(row => ({ ...row }));
      assert.deepEqual(result, native, "mock SELECT agrees with SQLite");
    } else if (sql.startsWith("SELECT ")) {
      this.reads++;
      result = this.db.prepare(sql).all(...args).map(row => ({ ...row }));
      this.queries ??= [];
      this.queries.push({ sql, args, count: result.length });
    } else if (insert) {
      const [, name, columns, , keys, target, source] = insert;
      const table = this.tables.get(name);
      assert.deepEqual(keys.split(","), table.primary);
      const row = Object.fromEntries(columns.split(",").map((column, i) => [column, args[i]]));
      const key = JSON.stringify(table.primary.map(column => row[column]));
      const old = table.rows.get(key);
      table.rows.set(key, old ? { ...old, [target]: row[source] } : row);
      this.db.prepare(sql).run(...args);
    } else if (del) {
      const [, name, where] = del;
      const tests = where.split(" AND ").map(clause => {
        const match = /^(\w+)=\?$/.exec(clause);
        assert.ok(match, "supported equality predicate");
        return match[1];
      });
      const table = this.tables.get(name);
      for (const [key, row] of table.rows) {
        if (tests.every((column, i) => row[column] === args[i])) table.rows.delete(key);
      }
      this.db.prepare(sql).run(...args);
    } else {
      throw new Error("Unsupported SQL: " + sql);
    }
    if (mutating) this.compare();
    return {
      toArray: () => structuredClone(result),
      [Symbol.iterator]: () => structuredClone(result)[Symbol.iterator](),
    };
  }
  compare() {
    for (const [name, table] of this.tables) {
      const native = this.db.prepare("SELECT " + table.columns.join(",") + " FROM " + name).all().map(row => ({ ...row }));
      assert.deepEqual([...table.rows.values()], native, "mock mutation agrees with SQLite");
    }
  }
}

export class MockStorage {
  constructor() {
    this.sql = new MockSQL();
    this.alarm = null;
    this.transactions = 0;
    this.syncs = 0;
    this.alarmWrites = 0;
  }
  transactionSync(fn) {
    const before = structuredClone(this.sql.tables);
    this.sql.db.exec("BEGIN");
    try {
      const result = fn();
      assert.ok(!(result instanceof Promise), "transactionSync callback is synchronous");
      this.sql.db.exec("COMMIT");
      this.transactions++;
      return result;
    } catch (e) {
      this.sql.db.exec("ROLLBACK");
      this.sql.tables = before;
      this.sql.compare();
      throw e;
    }
  }
  async sync() {
    this.syncs++;
    if (this.syncGate) await this.syncGate.promise;
    if (this.failSync) { this.failSync = false; throw new Error("injected durability failure"); }
  }
  async getAlarm() { return this.alarm; }
  async setAlarm(at) { this.alarm = Number(at); this.alarmWrites++; }
  async deleteAlarm() { this.alarm = null; this.alarmWrites++; }
}

class Socket {
  constructor() {
    this.readyState = 1;
    this.frames = [];
  }
  serializeAttachment(value) { this.attachment = structuredClone(value); }
  deserializeAttachment() { return structuredClone(this.attachment); }
  send(value) {
    if (this.readyState !== 1) throw new Error("socket closed");
    if (this.ctx) {
      this.peer.frames.push({ text: value });
      return;
    }
    const server = this.peer, ctx = server.ctx;
    if (value === ctx.autoResponse?.request) {
      ctx.timestamps.set(server, new Date(Date.now()));
      ctx.autoResponses++;
      server.send(ctx.autoResponse.response);
      return Promise.resolve();
    }
    ctx.messages++;
    return ctx.runtime().webSocketMessage(server, value);
  }
  close(code = 1000) {
    if (this.readyState !== 1) return Promise.resolve();
    if (this.ctx) {
      this.readyState = 3;
      this.peer.readyState = 3;
      this.peer.frames.push({ code });
      return Promise.resolve();
    }
    this.readyState = 3;
    return this.peer.ctx.runtime().webSocketClose(this.peer, code, "", true);
  }
  take() {
    assert.ok(this.frames.length, "expected the next socket frame");
    return this.frames.shift();
  }
  receive() {
    const frame = this.take();
    assert.ok(!("code" in frame), "expected text, got close " + frame.code);
    return JSON.parse(frame.text);
  }
}
class MockPair {
  constructor() {
    this[0] = new Socket();
    this[1] = new Socket();
    this[0].peer = this[1];
    this[1].peer = this[0];
  }
}
class MockAutoResponse {
  constructor(request, response) { this.request = request; this.response = response; }
}
const NativeResponse = globalThis.Response;
class WorkerResponse extends NativeResponse {
  constructor(body, options) {
    if (options?.status === 101) {
      super(null, { ...options, status: 200 });
      Object.defineProperty(this, "status", { value: 101 });
      this.webSocket = options.webSocket;
    } else super(body, options);
  }
}

class MockContext {
  constructor(env, Runtime = RemoteRelayDO) {
    this.Runtime = Runtime;
    this.env = env;
    this.storage = new MockStorage();
    this.sockets = new Set();
    this.timestamps = new Map();
    this.messages = 0;
    this.autoResponses = 0;
  }
  runtime() { return this.instance ??= new this.Runtime(this, this.env); }
  getWebSockets() { return [...this.sockets].filter(ws => ws.readyState === 1); }
  acceptWebSocket(ws) { ws.ctx = this; this.sockets.add(ws); }
  setWebSocketAutoResponse(pair) { this.autoResponse = pair; }
  getWebSocketAutoResponseTimestamp(ws) { return this.timestamps.get(ws) ?? null; }
}

export class Harness {
  constructor(t, initialTime = "2030-01-01T00:00:00Z", config = {}) {
    this.now = Date.parse(initialTime);
    this.contexts = new Map();
    this.routes = [];
    this.env = {
      HOST_TOKEN: Object.hasOwn(config, "host_token") ? config.host_token : "host-secret",
      ACCOUNT_BOOTSTRAP_TOKEN: config.account_bootstrap_token,
      ACCOUNT_DIR: {
        idFromName: name => "account:" + name,
        get: id => {
          assert.equal(id, "account:account");
          const ctx = this.accountContext();
          return { fetch: (request, init) => ctx.runtime().fetch(new Request(request, init)) };
        },
      },
      RELAY_DO: {
        idFromName: host => { this.routes.push(host); return "id:" + host; },
        get: id => {
          assert.ok(id.startsWith("id:"));
          const host = id.slice(3);
          let ctx = this.contexts.get(host);
          if (!ctx) { ctx = new MockContext(this.env); this.contexts.set(host, ctx); }
          return { fetch: (request, init) => ctx.runtime().fetch(new Request(request, init)) };
        },
      },
    };
    t.mock.method(Date, "now", () => this.now);
    t.mock.method(globalThis, "Response", WorkerResponse);
    globalThis.WebSocketPair = MockPair;
    globalThis.WebSocketRequestResponsePair = MockAutoResponse;
    t.after(() => {
      for (const ctx of this.allContexts()) ctx.storage.sql.db.close();
      delete globalThis.WebSocketPair;
      delete globalThis.WebSocketRequestResponsePair;
    });
  }
  accountContext() { return this.directoryContext ??= new MockContext(this.env, AccountDirectoryDO); }
  allContexts() { return [...this.contexts.values(), ...(this.directoryContext ? [this.directoryContext] : [])]; }
  ctx(host = "hostaaaa") { return this.contexts.get(host); }
  async request(path, { method = "GET", token, body, headers = {} } = {}) {
    if (token !== undefined) headers = { ...headers, Authorization: "Bearer " + token };
    const request = new Request("https://relay.test" + path, {
      method, headers, ...(body === undefined ? {} : { body: typeof body === "string" ? body : JSON.stringify(body) }),
    });
    return worker.fetch(request, this.env);
  }
  async http(path, options = {}) {
    const response = await this.request(path, options);
    const text = await response.text();
    return { status: response.status, body: text ? JSON.parse(text) : undefined, response };
  }
  async connect(path, token = "host-secret", carrier = "bearer") {
    const headers = { Upgrade: "websocket" };
    if (carrier === "bearer") headers.Authorization = "Bearer " + token;
    if (carrier === "protocol") headers["Sec-WebSocket-Protocol"] = "ws-remote-relay.v1, ws-auth." + Buffer.from(token).toString("base64url");
    const response = await this.request(path, { headers });
    if (response.status === 101) {
      assert.equal(response.headers.get("Sec-WebSocket-Protocol") ?? "", carrier === "protocol" ? "ws-remote-relay.v1" : "");
    }
    return { response, socket: response.webSocket };
  }
  async pair(slot = "phone", token = "device-token", host = "hostaaaa") {
    const prefix = "/v1/hosts/" + host;
    const created = await this.http(prefix + "/pair/create", { method: "POST", token: "host-secret" });
    assert.equal(created.status, 201);
    const pairing_code = created.body.pairing_code;
    const redeemed = await this.http(prefix + "/pair/redeem", { method: "POST", body: { pairing_code, client_blob: "sealed" } });
    assert.equal(redeemed.status, 202);
    const tokenHash = Buffer.from(await crypto.subtle.digest("SHA-256", new TextEncoder().encode(token))).toString("hex");
    const approved = await this.http(prefix + "/pair/approve", {
      method: "POST", token: "host-secret", body: { pairing_code, slot_id: slot, slot_token_hash: tokenHash, host_reply_blob: "sealed" },
    });
    assert.equal(approved.status, 200);
    return { pairing_code, ticket: redeemed.body.redeem_ticket };
  }
  async sweep() {
    for (const ctx of this.allContexts()) {
      // Cloudflare consumes a fired alarm before calling the handler.
      ctx.storage.alarm = null;
      await ctx.runtime().alarm();
    }
  }
  async hibernate() {
    for (const ctx of this.allContexts()) {
      await ctx.runtime().meshTail;
      await ctx.runtime().tail;
      ctx.instance = null; // SQL, attachments, and auto-response timestamps remain.
    }
  }
  async reopen() {
    for (const ctx of this.allContexts()) {
      await ctx.runtime().meshTail;
      for (const ws of ctx.getWebSockets()) await ws.peer.close();
      await ctx.runtime().tail;
      ctx.instance = null;
    }
  }
}

export function matchSubset(want, got) {
  if (Array.isArray(want)) {
    assert.ok(Array.isArray(got));
    assert.equal(got.length, want.length);
    want.forEach((value, i) => matchSubset(value, got[i]));
  } else if (want !== null && typeof want === "object") {
    assert.ok(got !== null && typeof got === "object" && !Array.isArray(got));
    for (const [key, value] of Object.entries(want)) {
      assert.ok(Object.hasOwn(got, key), "missing expected field " + key);
      matchSubset(value, got[key]);
    }
  } else assert.deepEqual(got, want);
}

export class VectorRunner {
  constructor(harness, variables, keys = {}) {
    this.h = harness;
    this.vars = { ...variables };
    this.keys = keys;
    this.sockets = new Map();
  }
  expand(value) {
    if (typeof value === "string") {
      const variable = key => {
        assert.ok(Object.hasOwn(this.vars, key), "unknown variable " + key);
        return this.expand(this.vars[key]);
      };
      const exact = /^\$\{([^}]+)\}$/.exec(value);
      if (exact) return variable(exact[1]);
      return value.replace(/\$\{([^}]+)\}/g, (_, key) => String(variable(key)));
    }
    if (Array.isArray(value)) return value.map(item => this.expand(item));
    if (value !== null && typeof value === "object") {
      if (Object.keys(value).length === 1 && "$bytes" in value) return Buffer.alloc(value.$bytes).toString("base64url");
      if (Object.keys(value).length === 1 && "$text" in value) return "x".repeat(value.$text);
      if (Object.keys(value).length === 1) {
        const [constructor, raw] = Object.entries(value)[0];
        const arg = this.expand(raw);
        if (constructor === "$ed25519_pub") return this.publicKey(arg, "ed25519");
        if (constructor === "$x25519_pub") return this.publicKey(arg, "x25519");
        if (constructor === "$account_id") return digest(Buffer.from(this.publicKey(arg, "ed25519"), "base64url")).slice(0, 32);
        if (constructor === "$device_id") return "dev-" + digest(Buffer.from(this.publicKey(arg, "ed25519"), "base64url")).slice(0, 16);
        if (constructor === "$sha256") return digest(arg);
        if (constructor === "$record_id") return digest(canonicalRecord(arg));
        if (constructor === "$sign") return { record: arg.record, sig: this.signature(arg.key, "record", canonicalRecord(arg.record)) };
        if (constructor === "$device_auth") {
          const request = JSON.stringify({ method: arg.method, path: arg.path, body_sha256: digest(""), ts: arg.ts, nonce: arg.nonce });
          return { "X-WS-Device": this.expand({ $device_id: arg.key }), "X-WS-Timestamp": String(arg.ts),
            "X-WS-Nonce": arg.nonce, "X-WS-Signature": this.signature(arg.key, "request", request) };
        }
      }
      return Object.fromEntries(Object.entries(value).map(([key, item]) => [key, this.expand(item)]));
    }
    return value;
  }
  privateKey(name, algorithm) {
    assert.ok(Object.hasOwn(this.keys, name), "unknown key " + name);
    const prefix = algorithm === "ed25519" ? "302e020100300506032b657004220420" : "302e020100300506032b656e04220420";
    return createPrivateKey({ key: Buffer.concat([Buffer.from(prefix, "hex"), Buffer.from(this.keys[name], "hex")]), format: "der", type: "pkcs8" });
  }
  publicKey(name, algorithm) {
    return createPublicKey(this.privateKey(name, algorithm)).export({ format: "der", type: "spki" }).subarray(-32).toString("base64url");
  }
  signature(name, domain, canonical) {
    return sign(null, Buffer.from("ws-remote-account-v1/" + domain + "\n" + canonical), this.privateKey(name, "ed25519")).toString("base64url");
  }
  check(step, got) {
    if ("expect" in step) matchSubset(step.expect, got);
    for (const key of step.absent ?? []) assert.ok(!Object.hasOwn(got, key), "unexpected field " + key);
    for (const [name, path] of Object.entries(step.capture ?? {})) {
      let current = got;
      for (const field of path.split(".")) {
        assert.ok(current !== null && typeof current === "object" && Object.hasOwn(current, field), "missing capture " + path);
        current = current[field];
      }
      this.vars[name] = current;
    }
  }
  async steps(steps) {
    for (const original of steps) {
      if (original.op === "repeat") {
        const repeat = this.expand({ start: original.start, count: original.count });
        const previous = this.vars.i;
        for (let i = repeat.start; i < repeat.start + repeat.count; i++) {
          this.vars.i = i;
          await this.steps(original.steps);
        }
        if (previous === undefined) delete this.vars.i;
        else this.vars.i = previous;
        continue;
      }
      const step = this.expand(original);
      const socket = this.sockets.get(step.name);
      switch (step.op) {
        case "http": {
          const result = await this.h.http(step.path, step);
          assert.equal(result.status, step.status, step.method + " " + step.path);
          for (const [key, value] of Object.entries(step.expect_headers ?? {})) assert.equal(result.response.headers.get(key), value, key);
          for (const key of step.absent_headers ?? []) assert.equal(result.response.headers.has(key), false, key);
          this.check(step, result.body);
          break;
        }
        case "connect": {
          const { response, socket } = await this.h.connect(step.path, step.token, step.carrier);
          assert.equal(response.status, step.status, "upgrade " + step.path);
          if (socket) this.sockets.set(step.name, socket);
          break;
        }
        case "send": await socket.send("text" in step ? step.text : JSON.stringify(step.frame)); break;
        case "receive": {
          const frame = socket.take();
          assert.ok(!("code" in frame), "unexpected close " + frame.code);
          if ("text" in step) assert.equal(frame.text, step.text);
          else this.check(step, JSON.parse(frame.text));
          break;
        }
        case "expect_close":
          assert.deepEqual(socket.take(), { code: step.code });
          this.sockets.delete(step.name);
          break;
        case "disconnect":
          await socket.close();
          this.sockets.delete(step.name);
          break;
        case "advance": this.h.now += step.seconds * 1000; break;
        case "sweep": {
          await this.h.sweep();
          let active = 0;
          for (const ctx of this.h.contexts.values()) {
            const devices = ctx.getWebSockets().filter(ws => ws.deserializeAttachment()?.role === "device");
            active += devices.length;
            assert.equal(ctx.storage.alarm !== null, devices.length > 0 || ctx.runtime().store.nextPairExpiry() !== null ||
              ctx.runtime().store.meshExpiry() !== Infinity, "device, pair or mesh maintenance alarm");
          }
          assert.equal(active, step.active_devices);
          break;
        }
        case "reopen":
          await this.h.reopen();
          this.sockets.clear();
          break;
        default: assert.fail("Unknown vector op " + step.op);
      }
    }
  }
}

const digest = value => createHash("sha256").update(value).digest("hex");
function canonicalRecord(record) {
  const fields = record.type === "cert"
    ? ["v", "type", "account_id", "kind", "subject_id", "label", "x25519_pub", "ed25519_pub", "approver", "token_hash", "issuer"]
    : record.type === "mesh_pause" ? ["v", "type", "account_id", "pause_seq", "paused", "issuer"]
    : ["v", "type", "account_id", "subject_ed25519_pub", "mode", "since_log_seq", "since_hash", "issuer"];
  return JSON.stringify(Object.fromEntries(fields.map(key => [key, record[key]])));
}

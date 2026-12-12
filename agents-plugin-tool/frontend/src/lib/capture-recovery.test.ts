import { test } from "node:test";
import assert from "node:assert/strict";
import { classifyCaptureRecovery, captureKeys, removeCaptureVersions, mergeCaptureDraft, exactCaptureEvidence } from "./capture-recovery.ts";
import type { CaptureHandoff, RecoveryProof, CaptureDraft } from "./capture-recovery.ts";
const proof = (projection: string | null = "old"): RecoveryProof => ({
  stamp: "stamp", projection, hash: projection || "", deliveries: ["delivery"], cancels: ["cancel"], text: "old", at: 10,
});
const row = (handoff: CaptureHandoff["handoff"]): CaptureHandoff => ({
  handoff, supersedes: proof(), transferId: "transfer", transferHash: "exact-with-transfer",
});
test("done restores; pending requires positive complete supersedes proof", () => {
  assert.equal(classifyCaptureRecovery(row("done"), proof(null), null), "restore");
  assert.equal(classifyCaptureRecovery(row("pending"), proof(), null), "finish");
  for (const changed of [proof(null), { ...proof(), stamp: "other" }, { ...proof(), hash: "other" },
    { ...proof(), deliveries: [] }, { ...proof(), cancels: [] }])
    assert.equal(classifyCaptureRecovery(row("pending"), changed, null), "held");
  assert.equal(classifyCaptureRecovery({ ...row("pending"), supersedes: proof(null) }, proof(null), null), "held");
});
test("retiring correlates only exact projection including captureTransfer, even empty", () => {
  assert.equal(classifyCaptureRecovery(row("retiring"), proof("exact-with-transfer"), "transfer"), "retired");
  for (const [projection, transfer] of [[null,"transfer"], ["changed","transfer"], ["exact-with-transfer",null]] as const)
    assert.equal(classifyCaptureRecovery(row("retiring"), proof(projection), transfer), "held");
});
const capture = { start: 4, end: 20, kind: "capture", key: "window-1", payload: {
  capture: { card: "window", image: 1, raster: "ok" }, anchor: "[capture:window]",
} };
test("capsule tombstones remove stale anchors without deleting neighboring text", () => {
  const d = { text: "old [capture:window] after", capsules: [capture] };
  assert.deepEqual(captureKeys(d), ["window-1"]);
  const next = removeCaptureVersions(d, ["window-1"]);
  assert.equal(next.text, "old  after");
  assert.deepEqual(next.capsules, []);
  assert.equal(d.text, "old [capture:window] after");
});
test("a capture-free stale window's independent text edit preserves the capture", () => {
  const base: CaptureDraft = { text: "old " };
  const current = { text: "old [capture:window]", capsules: [capture] };
  const incoming = { text: "new " };
  const merged = mergeCaptureDraft(current, incoming, base);
  assert.equal(merged.conflict, null);
  assert.equal(merged.draft.text, "new [capture:window]");
  assert.deepEqual(captureKeys(merged.draft), ["window-1"]);
});
test("overlapping changes preserve a whole recoverable version, never silently discard it", () => {
  const a = { text: "first", capsules: [] }, b = { text: "second", capsules: [] };
  assert.deepEqual(mergeCaptureDraft(a,b,{text:"old"}), { draft:b,conflict:a });
});
test("evidence requires an exact actual identified later user message", () => {
  assert.equal(exactCaptureEvidence("old", 10, [{ text:"old",at:11,id:"actual" }]), "old");
  for (const item of [{text:"old",at:10,id:"actual"},{text:"old",at:12,id:""},{text:"old plus",at:12,id:"actual"}])
    assert.equal(exactCaptureEvidence("old",10,[item]), "");
});

// These VM checks execute the actual classic storage glue. The fake IDB stages
// all mutations and rolls them back on abort, including admission failures.
import { readFileSync } from "node:fs";
import vm from "node:vm";
const draftSource = readFileSync(new URL("../../../internal/wsdashboard/assets/dashboard-drafts.js", import.meta.url), "utf8");
const journalSource = readFileSync(new URL("../../../internal/wsdashboard/assets/dashboard-cancel-journal.js", import.meta.url), "utf8");
function productionFunction(source: string, name: string): string {
  const start = source.indexOf("  function " + name + "(");
  assert.ok(start >= 0, name);
  const end = source.indexOf("\n  }\n", start);
  assert.ok(end > start, name + " closing brace");
  return source.slice(start,end+4);
}
type Meta = { row: string; at: number; pinned: boolean; hasDraft: boolean; dataPinned: boolean; cancels: string[] };
function indexedFixture(entries: Meta[]) {
  const sessions = new Map<unknown, unknown>(entries.map(e => [e.row,e]));
  const drafts = new Map<unknown, unknown>(entries.map(e => [e.row,{ sentinel:e.row }]));
  const payloadReads: unknown[] = [];
  const db = { transaction() {
    const working = { drafts: new Map(drafts), sessions: new Map(sessions) };
    const requests: (() => void)[] = [];
    let aborted = false, scheduled = false;
    const tx = {
      oncomplete: () => {}, onabort: () => {}, error: null,
      abort() { aborted = true; },
      objectStore(name: "drafts" | "sessions") {
        const table = working[name];
        const request = (read: () => unknown) => {
          const req = { result: undefined as unknown, onsuccess: () => {} };
          requests.push(() => { req.result = structuredClone(read()); req.onsuccess(); });
          return req;
        };
        if (!scheduled) {
          scheduled = true;
          queueMicrotask(() => {
            while (requests.length && !aborted) requests.shift()!();
            if (aborted) { tx.onabort(); return; }
            for (const [live, staged] of [[drafts,working.drafts],[sessions,working.sessions]]) {
              live!.clear();
              staged!.forEach((value,key) => live!.set(key,value));
            }
            tx.oncomplete();
          });
        }
        return {
          get(key: unknown) { if (name === "drafts") payloadReads.push(key); return request(() => table.get(JSON.stringify(key)) ?? table.get(key)); },
          getAll() { assert.equal(name,"sessions","LRU reads metadata only"); return request(() => [...table.values()]); },
          put(value: unknown, key: unknown) { table.set(Array.isArray(key) ? JSON.stringify(key) : key,structuredClone(value)); },
          delete(key: unknown) { table.delete(Array.isArray(key) ? JSON.stringify(key) : key); }
        };
      }
    };
    return tx;
  } };
  const context = {
    draftCaptureDB: db, draftDB: db, rid:"new", CAPTURE_SESSION_CAP:50,
    Promise, Map, Set, Date, Error, Object, Array, JSON,
  };
  const glue = vm.runInNewContext(productionFunction(draftSource,"captureUpdateIndex") +
    productionFunction(draftSource,"draftTransaction") + productionFunction(journalSource,"writeCancelRecords") +
    "\n({draftTransaction,writeCancelRecords})",context) as {
      draftTransaction(write: boolean, update: () => unknown, row: string, db: unknown): Promise<unknown>;
      writeCancelRecords(db: unknown, write: (store: {put(value: unknown,key: unknown): void; delete(key: unknown): void}) => void,
        change: {row: string; add?: string[]; remove?: string[]}): Promise<unknown>;
    };
  return {sessions,drafts,db,glue,payloadReads};
}
const metadata = (row: string, pinned: boolean, at = 1): Meta => ({
  row,pinned,at,hasDraft:true,dataPinned:pinned,cancels:[],
});
test("protected admission aborts atomically when all 50 other sessions are pinned", async () => {
  const f = indexedFixture(Array.from({length:50},(_,i) => metadata("held-"+i,true)));
  await assert.rejects(f.glue.draftTransaction(true,() => ({handoff:"pending",blob:new Blob(["uncommitted sentinel"],{type:"text/plain"})}),"new",f.db));
  assert.equal(f.sessions.size,50);
  assert.equal(f.drafts.has("new"),false);
  assert.deepEqual(f.payloadReads,["new"],"capacity does not hydrate other session bodies");
});
test("protected admission evicts the oldest completed unpinned session only", async () => {
  const entries = Array.from({length:50},(_,i) => metadata("row-"+i,true));
  entries[2] = metadata("row-2",false,1);
  entries[3] = metadata("row-3",false,2);
  const f = indexedFixture(entries);
  await f.glue.draftTransaction(true,() => ({handoff:"pending",deliveries:{}}),"new",f.db);
  assert.equal(f.sessions.size,50);
  assert.equal(f.drafts.has("row-2"),false);
  assert.equal(f.drafts.has("row-3"),true);
  assert.equal((f.sessions.get("new") as Meta).pinned,true);
  assert.deepEqual(f.payloadReads,["new"]);
});
test("cancel-only sessions count, stay pinned, and clear metadata with the last journal", async () => {
  const f = indexedFixture([]);
  const key = ["cancel","new","cancel-1"];
  await f.glue.writeCancelRecords(f.db,s => s.put({id:"cancel-1",payload:{text:"returned"}},key),{row:"new",add:["cancel-1"]});
  assert.deepEqual(JSON.parse(JSON.stringify(f.sessions.get("new"))), {
    row:"new",at:(f.sessions.get("new") as Meta).at,hasDraft:false,dataPinned:false,pinned:true,cancels:["cancel-1"],
  });
  await f.glue.writeCancelRecords(f.db,s => s.delete(key),{row:"new",remove:["cancel-1"]});
  assert.equal(f.sessions.size,0);
  assert.equal(f.drafts.size,0);
  const full = indexedFixture(Array.from({length:50},(_,i) => metadata("pending-"+i,true)));
  let wrote = false;
  await assert.rejects(full.glue.writeCancelRecords(full.db,() => { wrote=true; },{row:"new",add:["cancel-2"]}));
  assert.equal(wrote,false,"no journal payload mutation occurs after refused admission");
  assert.equal(full.sessions.size,50);
});
function bootFixture() {
  let releaseLock!: () => void;
  const lock = new Promise<void>(resolve => {releaseLock=resolve;});
  let legacy = {text:"before waiting",captureTransfer:"before"};
  const classifiers: {proof: RecoveryProof; token: string}[] = [];
  const reads: string[] = [];
  let hash: (text: string) => Promise<string> = async text => text;
  const protectedRecord = {stamp:"protected",handoff:"pending",supersedes:{projection:"old"},active:null,deliveries:{}};
  const context = {
    Promise,Map,Set,Array,Object,JSON,Date,structuredClone,clearTimeout,
    draftStore:{load:() => structuredClone(legacy)},rid:"origin",sessionCurrent:() => () => true,
    draftCaptureDB:{},draftDB:null,draftCaptureReadFailed:false,draftCaptureRow:null,
    draftCancelReceipts:[],draftLegacy:null,grid:null,draftReady:null,draftLoaded:false,draftDetached:false,
    ctext:null,draftRetained:null,draftRetainedImages:[],draftRetainedTextFiles:[],draftCommitted:null,
    draftDeliveryState:new Map(),draftCancelReceipts2:[],draftCaptureBase:null,draftCaptureKnown:new Set(),draftCaptureRefs:new Set(),
    draftProjection:(d: unknown) => d ? JSON.stringify(d) : null,
    captureHash:(text: string) => hash(text),
    draftDatabase:async () => "regular",
    captureDatabase:async () => "protected",
    captureLock:(_row: string,action: () => unknown) => lock.then(action),
    draftTransaction:async (_write: boolean,_update: unknown,_row: string,db: unknown) => {
      reads.push(String(db));
      return db === "regular" ? [{stamp:"regular-new",deliveries:{}},new Map([["regular-cancel",{text:"ordinary"}]])] :
        [protectedRecord,new Map([["protected-cancel",{text:"protected"}]])];
    },
    captureModule:async () => ({
      classifyCaptureRecovery:(_record: unknown,proof: RecoveryProof,token: string) => {
        classifiers.push({proof,token});return "held";
      }
    }),
    readLocalCancels:(_row: string,entries: Map<string,unknown>) => entries,
    captureKeepVersion:() => {},captureShowHeld:() => {},boardDraft:(d: unknown) => d,
    draftContentKey:async () => "",restoreDraft:() => {},restoreDeliveries:() => {},draftRecoveryKey:() => "key",cancelReceipts:() => [],
    wsT:(key: string) => key,noteWarn:() => {},
  };
  vm.createContext(context);
  vm.runInContext(["captureProof","captureReadRegular","startDraftRecovery"].map(n => productionFunction(draftSource,n)).join("\n"),context);
  return {
    start() { vm.runInContext("startDraftRecovery()",context); },
    ready:() => context.draftReady as Promise<void> | null,
    releaseLock,context,classifiers,reads,
    legacy(value: typeof legacy) {legacy=value;},
    hash(fn: typeof hash) {hash=fn;},
  };
}
test("boot snapshots transfer token and regular-only journals after acquiring the row lock", async () => {
  const f=bootFixture();f.start();
  await Promise.resolve();await Promise.resolve();
  assert.deepEqual(f.reads,[],"no old-row IDB read before the lock");
  f.legacy({text:"after waiting",captureTransfer:"after"});f.releaseLock();
  await f.ready();
  assert.equal(f.classifiers.length,1);
  assert.equal(f.classifiers[0]!.token,"after");
  assert.equal(f.classifiers[0]!.proof.projection,JSON.stringify({text:"after waiting",captureTransfer:"after"}));
  assert.deepEqual(Array.from(f.classifiers[0]!.proof.cancels),["regular-cancel"],"protected cancel IDs never participate in regular proof");
  assert.equal(f.context.draftCaptureReadFailed,false);
});
test("a legacy projection changing while its hash waits cannot classify or retire a capture", async () => {
  const f=bootFixture();
  let finishHash!: (hash: string) => void, enteredHash!: () => void;
  const entered=new Promise<void>(resolve => {enteredHash=resolve;});
  f.hash(() => {enteredHash();return new Promise(resolve => {finishHash=resolve;});});
  f.start();f.releaseLock();await entered;
  f.legacy({text:"legacy changed",captureTransfer:"different"});finishHash("old hash");
  await f.ready();
  assert.equal(f.classifiers.length,0);
  assert.equal(f.context.draftCaptureReadFailed,true);
});

test("acknowledged draft cleanup retains cancel-only pinning until journal cleanup", async () => {
  const f=indexedFixture([]);
  await f.glue.draftTransaction(true,() => ({handoff:"done",deliveries:{unknown:{state:"unknown"}}}),"new",f.db);
  assert.equal((f.sessions.get("new") as Meta).dataPinned,true);
  const key=["cancel","new","return"];
  await f.glue.writeCancelRecords(f.db,s => s.put({id:"return"},key),{row:"new",add:["return"]});
  await f.glue.draftTransaction(true,() => null,"new",f.db);
  const remaining=f.sessions.get("new") as Meta;
  assert.equal(remaining.hasDraft,false);
  assert.equal(remaining.pinned,true);
  await f.glue.writeCancelRecords(f.db,s => s.delete(key),{row:"new",remove:["return"]});
  assert.equal(f.sessions.size,0);
});

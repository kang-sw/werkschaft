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
  assert.equal(next.text, "old after", "the editor removes one following separator too");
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

const version = (note: string, key="window-1", image: number | null=1): CaptureDraft => ({
  text:"before [capture:window] after",
  capsules:[{...capture,start:7,end:23,key,id:key,payload:{anchor:"[capture:window]",
    captureImageId:image == null ? null : "png-"+key,
    capture:{card:"window",note,image,raster:image == null ? "image-removed" : "ok",
      context:{v:1,nodes:[{id:1,text:"unchanged context 1"}]}}}}],
});
function captured(d: CaptureDraft) { return d.capsules!.map(r => r.payload!.capture!); }
function validRanges(d: CaptureDraft) {
  for (const r of d.capsules || []) assert.equal(d.text!.slice(r.start,r.end),r.payload!.anchor);
}
test("identical anchor text does not overwrite a changed note with a stale payload", () => {
  const base=version("original"), revised=version("revised");
  assert.deepEqual(mergeCaptureDraft(revised,base,base).draft,revised);
  assert.deepEqual(mergeCaptureDraft(base,revised,base).draft,revised);
});
test("two overlapping note edits retain a complete conflicting payload", () => {
  const base=version("original"), first=version("first"), second=version("second");
  const merged=mergeCaptureDraft(first,second,base);
  assert.deepEqual(merged.draft,second);assert.deepEqual(merged.conflict,first);
  assert.deepEqual(captured(merged.conflict!)[0]!.context,captured(first)[0]!.context);
});
test("independent note changes and surrounding multi-splice text merge with valid offsets", () => {
  const base=version("old note");
  const other={...version("new note"),text:"prefix before [capture:window] after suffix",
    capsules:version("new note").capsules!.map(r => ({...r,start:r.start+7,end:r.end+7}))};
  const local={...base,text:"before [capture:window] local after"};
  const merged=mergeCaptureDraft(other,local,base);
  assert.equal(merged.conflict,null);
  assert.equal(merged.draft.text,"prefix before [capture:window] local after suffix");
  assert.equal(captured(merged.draft)[0]!.note,"new note");validRanges(merged.draft);
  const clean=mergeCaptureDraft(merged.draft,local,local);
  assert.equal(clean.conflict,null);assert.deepEqual(clean.draft,merged.draft);
  const later={...local,text:"before [capture:window] local after!"};
  const next=mergeCaptureDraft(clean.draft,later,local);
  assert.equal(next.draft.text,"prefix before [capture:window] local after! suffix");validRanges(next.draft);
});
test("independent captures inserted at the same offset retain distinct identity and payload", () => {
  const base={text:"before  after",capsules:[]};
  const a=version("alpha","a",1), b=version("beta","b",2);
  const merged=mergeCaptureDraft(a,b,base);
  assert.equal(merged.conflict,null);assert.deepEqual(captureKeys(merged.draft),["a","b"]);
  assert.deepEqual(captured(merged.draft).map(c=>[c.note,c.image]),[["alpha",1],["beta",2]]);
  validRanges(merged.draft);
});
test("image removal wins a stale note edit in either direction without losing note or context", () => {
  const base=version("original"), gone=version("original","window-1",null), edit=version("revised");
  for (const [a,b] of [[gone,edit],[edit,gone]]) {
    const merged=mergeCaptureDraft(a!,b!,base);
    assert.equal(merged.conflict,null);
    assert.equal(captured(merged.draft)[0]!.note,"revised");
    assert.equal(captured(merged.draft)[0]!.image,null);
    assert.equal(captured(merged.draft)[0]!.raster,"image-removed");validRanges(merged.draft);
  }
});
test("removal normalizes baseline too: surviving equal anchor, note and omitted raster stay exact", () => {
  const first=version("alpha","alpha"), second=version("beta","beta",null);
  const base: CaptureDraft={text:"plain seed note [capture:window] [capture:window] ",
    capsules:[{...first.capsules![0]!,start:16,end:32},{...second.capsules![0]!,start:33,end:49}]};
  const after=removeCaptureVersions(base,["alpha"]);
  assert.equal(after.text,"plain seed note [capture:window] ");
  const merged=mergeCaptureDraft(base,after,base);
  assert.equal(merged.conflict,null);assert.equal(merged.draft.text,after.text);
  assert.deepEqual(captureKeys(merged.draft),["beta"]);validRanges(merged.draft);
  assert.equal(captured(merged.draft)[0]!.note,"beta");
  assert.equal(captured(merged.draft)[0]!.image,null);
  assert.equal(captured(merged.draft)[0]!.raster,"image-removed");
  assert.deepEqual(captured(merged.draft)[0]!.context,captured(second)[0]!.context);
  const last=removeCaptureVersions(merged.draft,["beta"]);
  const retired=mergeCaptureDraft(merged.draft,last,after);
  assert.equal(retired.conflict,null);assert.equal(retired.draft.text,"plain seed note ");
  assert.deepEqual(retired.draft.capsules,[]);
});
test("a clean capture-free tab keeps both later text edits when the row became protected", () => {
  const base={text:"plain seed note",capsules:[]};
  const current={...version("capture"),text:"plain seed note [capture:window] ",
    capsules:version("capture").capsules!.map(r=>({...r,start:16,end:32}))};
  const own={text:"plain revised note",capsules:[]};
  const first=mergeCaptureDraft(current,own,base);
  assert.equal(first.conflict,null);assert.equal(first.draft.text,"plain revised note [capture:window] ");
  assert.equal(mergeCaptureDraft(first.draft,own,own).conflict,null);
  const next=mergeCaptureDraft(first.draft,{text:"plain revised note!",capsules:[]},own);
  assert.equal(next.conflict,null);assert.equal(next.draft.text,"plain revised note! [capture:window] ");validRanges(next.draft);
});

test("long ordinary paste around one stable capture merges a bounded splice without argument spreading", () => {
  const prefix="plain ".repeat(30000), suffix=" after".repeat(30000);
  const base: CaptureDraft={...version("original"),text:prefix+"[capture:window]"+suffix,
    capsules:version("original").capsules!.map(r=>({...r,start:prefix.length,end:prefix.length+16}))};
  const current={...base,text:"new "+base.text,
    capsules:base.capsules!.map(r=>({...r,start:r.start+4,end:r.end+4}))};
  const incoming={...base,capsules:base.capsules!.map(r=>({...r,payload:{...r.payload,capture:{...r.payload!.capture,note:"revised"}}}))};
  const merged=mergeCaptureDraft(current,incoming,base);
  assert.equal(merged.conflict,null);assert.equal(merged.draft.text,current.text);
  assert.equal(captured(merged.draft)[0]!.note,"revised");validRanges(merged.draft);
});

// These VM checks execute the actual classic storage glue. The fake IDB stages
// all mutations and rolls them back on abort, including admission failures.
import { readFileSync } from "node:fs";
import vm from "node:vm";
const draftSource = [
  "dashboard-drafts.js",
  "dashboard-drafts-store.js",
  "dashboard-drafts-commit-prep.js",
  "dashboard-drafts-commit.js",
  "dashboard-drafts-recovery.js",
].map(name => readFileSync(new URL("../../../internal/wsdashboard/assets/" + name, import.meta.url), "utf8")).join("");
const journalSource = readFileSync(new URL("../../../internal/wsdashboard/assets/dashboard-cancel-journal.js", import.meta.url), "utf8");
function productionFunction(source: string, name: string): string {
  const start = Math.max(source.indexOf("  function " + name + "("), source.indexOf("  async function " + name + "("));
  assert.ok(start >= 0, name);
  const end = source.indexOf("\n  }\n", start);
  assert.ok(end > start, name + " closing brace");
  return source.slice(start,end+4);
}
function productionDeclaration(source: string, name: string): string {
  const start = source.indexOf("  var " + name + " =");
  assert.ok(start >= 0, name);
  const end = source.indexOf(";\n", start);
  assert.ok(end > start, name + " semicolon");
  return source.slice(start,end+1);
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
      oncomplete: () => {}, onabort: () => {}, error: null as unknown,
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
            try {
              while (requests.length && !aborted) requests.shift()!();
            } catch (error) {
              tx.error = error;
              tx.abort();
            }
            if (aborted) { tx.onabort(); return; }
            for (const [live, staged] of [[drafts,working.drafts],[sessions,working.sessions]]) {
              live!.clear();
              staged!.forEach((value,key) => live!.set(key,value));
            }
            tx.oncomplete();
          });
        }
        return {
          transaction: tx,
          get(key: unknown) { if (name === "drafts") payloadReads.push(key); return request(() => table.get(JSON.stringify(key)) ?? table.get(key)); },
          getAll() { assert.equal(name,"sessions","LRU reads metadata only"); return request(() => [...table.values()]); },
          put(value: unknown, key: unknown) { table.set(Array.isArray(key) ? JSON.stringify(key) : key,structuredClone(value)); },
          delete(key: unknown) {
            if (key instanceof BlobRange) {
              for (const stored of table.keys()) {
                if (typeof stored !== "string" || !stored.startsWith("[")) continue;
                const parts: unknown = JSON.parse(stored);
                if (Array.isArray(parts) && parts[0] === "blob" && parts[1] === key.row) table.delete(stored);
              }
            } else table.delete(Array.isArray(key) ? JSON.stringify(key) : key);
          }
        };
      }
    };
    return tx;
  } };
  // The production blob range covers all attachment keys for exactly one row.
  class BlobRange {
    readonly row: string;
    constructor(row: string) { this.row = row; }
  }
  const blobCache = new Map();
  const context = {
    draftCaptureDB: db, draftDB: db, rid:"new", CAPTURE_SESSION_CAP:50,
    draftCaptureBlobs: blobCache, draftCaptureBlobBytes: 0, draftDigests: new WeakMap(),
    IDBKeyRange: { bound(lower: unknown[], upper: unknown[], lowerOpen: boolean, upperOpen: boolean) {
      assert.deepEqual(Array.from(lower),["blob",lower[1],""]);
      assert.deepEqual(JSON.parse(JSON.stringify(upper)),["blob",lower[1],[]]);
      assert.equal(lowerOpen,false); assert.equal(upperOpen,true);
      return new BlobRange(lower[1] as string);
    } },
    Promise, Map, Set, Date, Error, Object, Array, JSON, Blob,
  };
  const glue = vm.runInNewContext(["captureMapParts","captureCacheBlob","captureHydrateRecord","captureDeleteBlobs",
    "captureStoreRecord","captureUpdateIndex","draftTransaction"].map(n => productionFunction(draftSource,n)).join("\n") +
    productionFunction(journalSource,"writeCancelRecords") +
    "\n({draftTransaction,writeCancelRecords})",context) as {
      draftTransaction(write: boolean, update: (() => unknown) | null, row: string, db: unknown): Promise<unknown>;
      writeCancelRecords(db: unknown, write: (store: {put(value: unknown,key: unknown): void; delete(key: unknown): void}) => void,
        change: {row: string; add?: string[]; remove?: string[]}): Promise<unknown>;
    };
  return {sessions,drafts,db,glue,payloadReads,blobCache};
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
    draftCaptureDB:{},draftDB:null,draftCaptureReadFailed:false,draftCaptureObserved:false,draftCaptureRow:null,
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
    pruneUnloadJournal:() => {},readUnloadJournal:() => [],
    readLocalCancels:(_row: string,entries: Map<string,unknown>) => entries,
    pendingCancelRestores:new Map(),flushCancelRestores:() => {},protectedCancelPayload:() => false,applyCancelRestores:() => {},
    captureKeepVersion:() => {},captureShowHeld:() => {},captureHoldSnapshot:async (record: unknown) => ({record,changed:false}),boardDraft:(d: unknown) => d,
    draftContentKey:async () => "",restoreDraft:() => {},restoreDeliveries:() => {},draftRecoveryKey:() => "key",cancelReceipts:() => [],
    wsT:(key: string) => key,noteWarn:() => {},
  };
  vm.createContext(context);
  vm.runInContext([productionDeclaration(draftSource,"UNLOAD_LISTS"),
    ...["captureProof","captureReadRegular","draftUnloadNormalized","draftUseActive","unloadActiveParts","replayUnloadJournal","startDraftRecovery"].map(n => productionFunction(draftSource,n))].join("\n"),context);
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

test("protected attachment references hydrate from cold storage and retire with their row", async () => {
  const f=indexedFixture([]);
  const image={id:"png",n:1,blob:new Blob(["exact png bytes"],{type:"image/png"})};
  await f.glue.draftTransaction(true,() => ({handoff:"done",active:{draft:version("stored"),images:[image]}}),"new",f.db);
  const stored=f.drafts.get("new") as {active:{images:{blob:null;blobKey:unknown[]}[]}};
  assert.equal(stored.active.images[0]!.blob,null);
  const blobKey=stored.active.images[0]!.blobKey;
  assert.equal(f.drafts.has(JSON.stringify(blobKey)),true);
  f.blobCache.clear();
  const restored=await f.glue.draftTransaction(false,null,"new",f.db) as {active:{images:{blob:Blob}[]}};
  assert.equal(await restored.active.images[0]!.blob.text(),"exact png bytes");
  assert.deepEqual(f.payloadReads,["new","new",blobKey]);
  await f.glue.draftTransaction(true,() => null,"new",f.db);
  assert.equal(f.drafts.size,0);
  assert.equal(f.sessions.size,0);
});

test("held deduplication includes stable IDs and exact Blob bytes, not just equal draft text", async () => {
  let sequence=0;
  const context={window:{crypto:globalThis.crypto},draftDigests:new WeakMap(),CAPTURE_HELD_CAP:64,
    Uint8Array,TextEncoder,Promise,Array,JSON,Error,nextDeliveryID:()=>String(++sequence)};
  const glue=vm.runInNewContext(["draftDigest","captureImageDigest","captureHash","captureDraftIdentity","captureVersionKey","captureKeepVersion"].map(n=>productionFunction(draftSource,n)).join("\n")+
    "\n({captureVersionKey,captureKeepVersion})",context) as {
      captureVersionKey(active: unknown): Promise<unknown>;
      captureKeepVersion(record: unknown,active: unknown): void;
    };
  const active=(id: string,bytes: string)=>({draft:version("same note"),images:[{id,n:1,name:"same.png",blob:new Blob([bytes],{type:"image/png"})}]});
  const record={held:[] as unknown[]};
  for (const item of [active("same-id","one"),active("same-id","two"),active("another-id","one"),active("same-id","one")]) {
    const keyed = await glue.captureVersionKey(item) as { versionKey: string };
    assert.match(keyed.versionKey,/^[a-f0-9]{64}$/,"persist only the digest, not a second copy of note/context");
    glue.captureKeepVersion(record,item);
  }
  assert.equal(record.held.length,3,"exact duplicate dedupes; distinct bytes or IDs stay complete");
});

test("immutable held digests avoid Blob rereads; current edits and raw legacy keys recompute", async () => {
  let reads = 0;
  const context = {window:{crypto:globalThis.crypto},draftDigests:new WeakMap(),Uint8Array,TextEncoder,Promise,Array,JSON,Error};
  const glue = vm.runInNewContext(["draftDigest","captureImageDigest","captureHash","captureDraftIdentity","captureVersionKey","captureHeldVersionKey"].map(n=>productionFunction(draftSource,n)).join("\n")+
    "\n({captureVersionKey,captureHeldVersionKey})",context) as {
      captureVersionKey(active: unknown): Promise<{versionKey: string}>;
      captureHeldVersionKey(active: unknown): Promise<{versionKey: string}>;
    };
  function active(key = "", note = "original") {
    const blob = new Blob(["exact png bytes"],{type:"image/png"});
    const read = blob.arrayBuffer.bind(blob);
    blob.arrayBuffer = () => { reads++; return read(); };
    return {draft:version(note),images:[{id:"stable",n:1,blob}],versionKey:key};
  }
  const first = await glue.captureVersionKey(active());
  assert.equal(reads,1);
  await glue.captureHeldVersionKey(active(first.versionKey));
  assert.equal(reads,1,"a fresh IDB Blob with an immutable verified digest needs no byte read");
  const current = await glue.captureVersionKey(active(first.versionKey,"changed"));
  assert.equal(reads,2);assert.notEqual(current.versionKey,first.versionKey,"mutable current ignores its old digest");
  await glue.captureHeldVersionKey(active(JSON.stringify({text:"old raw identity"})));
  assert.equal(reads,3,"raw advisory identities from the older writer must be verified once");
});

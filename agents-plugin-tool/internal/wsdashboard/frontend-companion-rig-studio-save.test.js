const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const { test } = require("node:test");
const vm = require("node:vm");
const path = require("node:path");
const { readAssetSource } = require("./testdata/asset-source.cjs");

const source = readAssetSource("wsdashboard", "dashboard-companion-rig-studio.js");
const saveSource = source.slice(source.indexOf("async function saveDirtyBatch("), source.indexOf("async function deleteClipFromPack"));
function deferred() { let resolve; const promise = new Promise(done => { resolve = done; }); return { promise, resolve }; }
const tick = () => new Promise(resolve => setImmediate(resolve));
function fixture() {
  const C = {}, state = { packInfo: { id: "one" }, rev: "base", revEpoch: 0, items: new Map(), calibration: {}, calibrationDirty: false };
  vm.runInNewContext(readFileSync(path.join(__dirname, "assets/dashboard-companion-rig-studio-history.js"), "utf8"), { window: { WsCompanion: C }, setTimeout, clearTimeout });
  const history = C.rigStudioHistory.createHistoryManager({ getItems: () => state.items, getCalibration: () => state.calibration, getSelection: () => ({}) });
  const requests = [], pending = [], banners = [], toasts = [];
  const invalid = { key: false, description: false };
  let gesture = false;
  const S = { author: { assertIdle() { if (gesture) throw new Error("active gesture"); }, buildPayload: item => ({ clip: item.clip, entry: item.rawEntry }), saveSettled() {}, saved() {}, time() {} } };
  const context = {
    state, C, S, history, JSON, encodeURIComponent,
    dirtyItems: () => [...state.items.values()].filter(item => item.dirty),
    isReadOnlyClip: item => !!item.readOnly,
    tr: key => key,
    validateActionKey: key => ({ ok: !(invalid.key && key === "second") }), validateDescription: description => ({ ok: !(invalid.description && description === "bad") }),
    buildPutPayload: item => ({ clip: item.clip, entry: item.rawEntry }),
    syncTopBar() {}, notifyBroadcast() {}, renderRail() {}, renderExpoStrip() {}, showBanner: (text, options) => banners.push({ text, options }), showToast: text => toasts.push(text),
    fetch(url, options) { const reply = deferred(); requests.push({ url, options, body: JSON.parse(options.body) }); pending.push(reply); return reply.promise; }
  };
  const save = vm.runInNewContext("(" + saveSource + ")", context);
  const saveAll = vm.runInNewContext(source.slice(source.indexOf("let explicitSave;"), source.indexOf("async function saveDirtyBatch(")) + "saveAllDirty", { ...context, saveDirtyBatch: save });
  function add(key, kind = "clip-v2") {
    const item = { key, kind, clip: { schema: kind === "clip-v2" ? "ws-companion-clip/v2" : "ws-companion-clip/v1", key, value: 0 }, rawEntry: { key, expose: false }, saved: true };
    state.items.set(key, item); history.recordSavedItem(item);
    item.clip.value = 1; history.syncItemDirty(item); return item;
  }
  const ack = (index, rev = "ack") => pending[index].resolve({ ok: true, json: async () => ({ pack: { id: "one", rev } }) });
  const fail = (index, status) => pending[index].resolve({ ok: false, status, json: async () => ({}) });
  return { state, history, requests, banners, toasts, invalid, S, save, saveAll, add, ack, fail, gesture(value) { gesture = value; } };
}

test("real save boundary acknowledges submitted AST, preserves a later edit and a newer SSE ETag", async () => {
  const f = fixture(), item = f.add("phone");
  const saving = f.save(); await tick();
  assert.match(f.requests[0].url, /\/clips-v2\/phone$/);
  assert.equal(f.requests[0].options.headers["If-Match"], '"base"');
  item.clip.value = 2; f.history.syncItemDirty(item);
  f.state.rev = "sse-newer"; f.state.revEpoch++;
  f.ack(0, "put-older"); await saving;
  assert.equal(f.state.rev, "sse-newer");
  assert.equal(item.dirty, true, "ACK must not mark edits made during PUT as saved");
  item.clip.value = 1; f.history.syncItemDirty(item);
  assert.equal(item.dirty, false, "submitted snapshot is the saved baseline");
});

test("real save boundary fences every submission and routes legacy clips and calibration correctly", async () => {
  const f = fixture(); f.add("legacy", "clip"); f.add("phone");
  const saving = f.save(); await tick();
  assert.match(f.requests[0].url, /\/clips\/legacy$/);
  f.gesture(true); f.ack(0); await assert.rejects(saving, /active gesture/);
  assert.equal(f.requests.length, 1, "old ACK cannot submit another clip during a new drag");
  f.gesture(false);
  const retry = f.save(); await tick(); f.ack(1); await retry;
  f.state.calibration = { props: { phone: { scale: 1 } } }; f.state.calibrationDirty = true;
  const calibrating = f.save(); await tick();
  assert.match(f.requests[2].url, /\/calibration$/);
  f.state.calibration = { props: { phone: { scale: 2 } } };
  f.ack(2); await calibrating;
  f.history.syncCalibrationDirty();
  assert.equal(f.history.isCalibrationDirty(f.state.calibration), true, "calibration ACK also uses submitted snapshot");
});

test("late clip and calibration ACKs cannot mutate a switched pack", async () => {
  for (const calibration of [false, true]) {
    const f = fixture();
    if (calibration) { f.state.calibrationDirty = true; f.state.calibration = { props: {} }; }
    else f.add("phone");
    const saving = f.save(); await tick();
    f.state.packInfo = { id: "two" }; f.state.rev = "two-rev";
    f.ack(0, "one-late"); await saving;
    assert.equal(f.state.packInfo.id, "two"); assert.equal(f.state.rev, "two-rev");
  }
});

test("all eligible items validate before the first PUT with distinct translated errors", async () => {
  for (const field of ["key", "description"]) {
    const f = fixture(); f.add("first"); const second = f.add("second", "clip");
    second.description = "bad"; f.invalid[field] = true; f.state.calibrationDirty = true;
    await assert.rejects(f.save(), new RegExp(field === "key" ? "err.bad_key" : "err.bad_desc"));
    assert.equal(f.requests.length, 0, "invalid later action must not partially save the pack");
  }
});

test("clip and calibration conflicts keep reload available and reject explicit save without a Saved toast", async () => {
  for (const status of [409, 412]) for (const calibration of [false, true]) {
    const f = fixture();
    if (calibration) f.state.calibrationDirty = true; else f.add("phone");
    f.S.author.flush = () => f.save();
    const saving = f.saveAll(); await tick(); f.fail(0, status);
    await assert.rejects(saving, /err.conflict/);
    assert.equal(f.banners.at(-1).options.reload, true);
    assert.deepEqual(f.toasts, []);
  }
});

test("explicit Save joins one full drain and shows the canonical Saved toast once after completion", async () => {
  const f = fixture(); f.add("phone");
  const drain = deferred(); let flushes = 0;
  f.S.author.flush = () => { flushes++; return drain.promise; };
  const first = f.saveAll(), joined = f.saveAll();
  assert.equal(joined, first); assert.equal(flushes, 1); assert.deepEqual(f.toasts, []);
  drain.resolve(); await first;
  assert.deepEqual(f.toasts, ["js.companion.rig_studio.toast.saved"]);
  f.S.author.flush = () => Promise.reject(new Error("network failed"));
  await assert.rejects(f.saveAll(), /network failed/);
  assert.equal(f.toasts.length, 1);
});

test("v2 autosave leaves legacy/calibration dirty until an explicit all batch", async () => {
  const f = fixture(); const legacy = f.add("legacy", "clip"); f.add("phone"); f.state.calibrationDirty = true;
  const automatic = f.save("v2"); await tick(); f.ack(0); await automatic;
  assert.equal(f.requests.length, 1); assert.match(f.requests[0].url, /clips-v2/);
  assert.equal(legacy.dirty, true); assert.equal(f.state.calibrationDirty, true);
  const all = f.save(); await tick(); f.ack(1); await tick(); f.ack(2); await all;
  assert.match(f.requests[1].url, /\/clips\/legacy$/); assert.match(f.requests[2].url, /calibration$/);
});

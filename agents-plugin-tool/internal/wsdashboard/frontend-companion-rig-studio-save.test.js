const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const { test } = require("node:test");
const vm = require("node:vm");
const path = require("node:path");

const source = readFileSync(path.join(__dirname, "assets/dashboard-companion-rig-studio.js"), "utf8");
const saveSource = source.slice(source.indexOf("async function saveDirtyBatch()"), source.indexOf("async function deleteClipFromPack"));
function deferred() { let resolve; const promise = new Promise(done => { resolve = done; }); return { promise, resolve }; }
const tick = () => new Promise(resolve => setImmediate(resolve));
function fixture() {
  const C = {}, state = { packInfo: { id: "one" }, rev: "base", revEpoch: 0, items: new Map(), calibration: {}, calibrationDirty: false };
  vm.runInNewContext(readFileSync(path.join(__dirname, "assets/dashboard-companion-rig-studio-history.js"), "utf8"), { window: { WsCompanion: C }, setTimeout, clearTimeout });
  const history = C.rigStudioHistory.createHistoryManager({ getItems: () => state.items, getCalibration: () => state.calibration, getSelection: () => ({}) });
  const requests = [], pending = [], banners = [];
  let gesture = false;
  const S = { author: { assertIdle() { if (gesture) throw new Error("active gesture"); }, buildPayload: item => ({ clip: item.clip, entry: item.rawEntry }), saveSettled() {}, saved() {}, time() {} } };
  const save = vm.runInNewContext("(" + saveSource + ")", {
    state, C, S, history, JSON, encodeURIComponent,
    dirtyItems: () => [...state.items.values()].filter(item => item.dirty),
    isReadOnlyClip: item => !!item.readOnly,
    validateActionKey: () => ({ ok: true }), validateDescription: () => ({ ok: true }),
    buildPutPayload: item => ({ clip: item.clip, entry: item.rawEntry }),
    syncTopBar() {}, notifyBroadcast() {}, renderRail() {}, renderExpoStrip() {}, showBanner: text => banners.push(text),
    fetch(url, options) { const reply = deferred(); requests.push({ url, options, body: JSON.parse(options.body) }); pending.push(reply); return reply.promise; }
  });
  function add(key, kind = "clip-v2") {
    const item = { key, kind, clip: { schema: kind === "clip-v2" ? "ws-companion-clip/v2" : "ws-companion-clip/v1", key, value: 0 }, rawEntry: { key, expose: false }, saved: true };
    state.items.set(key, item); history.recordSavedItem(item);
    item.clip.value = 1; history.syncItemDirty(item); return item;
  }
  const ack = (index, rev = "ack") => pending[index].resolve({ ok: true, json: async () => ({ pack: { id: "one", rev } }) });
  return { state, history, requests, banners, save, add, ack, gesture(value) { gesture = value; } };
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

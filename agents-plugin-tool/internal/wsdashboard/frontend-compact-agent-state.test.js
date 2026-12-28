const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");
const { readAssetSource } = require("./testdata/asset-source.cjs");
const { heldFilesSource } = require("./testdata/composer-files-harness.cjs");

const asset = name => fs.readFileSync(path.join(__dirname, "assets", name), "utf8");
function functionSource(file, name) {
  const src = asset(file), start = src.indexOf("  function " + name + "(");
  assert.ok(start >= 0, name);
  return src.slice(start, src.indexOf("\n  }", start) + 4);
}

function compactHarness({ compact = true, parent = true } = {}) {
  const posted = [], requests = [], leadRequests = [], resets = [], messages = [], notices = [];
  let phase = "thinking", process = "1", compacting = "0", canControl = true, head = true, sessionEpoch = 1;
  const clive = { getAttribute: k => k === "data-phase" ? phase : "turn-1" };
  const doc = {
    querySelector: sel => sel === "#r-convlive .clive" ? clive : sel === "#r-head .tph-id[data-process-running]" && head ? { getAttribute: k => k === "data-compacting" ? compacting : process } : null,
    querySelectorAll: () => [], addEventListener() {}, dispatchEvent() {}
  };
  const win = { fetch: true, addEventListener(type, fn) { if (type === "message") messages.push(fn); } };
  win.parent = parent ? { postMessage(payload, origin) { posted.push({ ...payload, origin }); } } : win;
  const text = { value: "draft", focus() { this.focused = true; } };
  const c = vm.createContext({
    compact, rid: "brain-one", doc, document: doc, window: win, location: { origin: "http://localhost:1234" },
    mode: "live", root: { hasAttribute: () => canControl }, lead: { st: null, gone: false },
    region: name => name === "convlive" ? { querySelector: sel => sel === ".clive" ? clive : null } : null,
    $: () => null, onSessionReset: fn => resets.push(fn), onSessionBoot() {},
    sessionCurrent: () => { const epoch = sessionEpoch; return () => epoch === sessionEpoch; },
    hostedPage: true, handedPage: false, rp: {}, convo: null,
    ctext: text, noteOk: s => notices.push(s), noteWarn: s => notices.push(s), wsT: (s, a) => a ? s + ":" + a : s,
    tkFetch(url, init, done) {
      leadRequests.push({ url, init, answer(status = 200, data = { id: "brain-one", status: "idle", process: true, can_control: true, safe_stop: false }) { done(status, data); } });
    },
    fetch(url, init) { return new Promise(resolve => requests.push({ url, init, answer(ok, data) { resolve({ ok, text: async () => typeof data === "string" ? data : JSON.stringify(data) }); } })); },
    // Real restoreHeld runs against an empty board and a plain-text composer.
    inlineRows: () => [], returnedWindowCaptureSlots: () => [], stagedActions: [], boardIncarnation: null,
    imgs: [], imgSeq: 0, bmentions: [], bselections: [], chips: {}, chipOrder: [], cmdSel: null,
    closeRequests: [], wpicks: [], wconsoles: [], composerVoiceInput: false, voiceInputDismissed: false, voiceInput: false,
    MARKER: "\\[image:(\\d+)\\]", marker: n => "[image:" + n + "]", markerNums: text => Object.fromEntries([...text.matchAll(/\[image:(\d+)\]/g)].map(m => [m[1], true])),
    allNums: () => ({}), cancelOriginals: () => [], trackCancelResponse: fn => fn, cancelRestoreBooted: true,
    hasWindowCapture: () => false, queueCancelRestoreList() {}, attachSrc: name => "/attachment/" + name, inlineEditor: () => null,
    splitSelectionText: text => ({ text, groups: [] }), restoreTopics: () => [],
    setItem() {}, shiftMentions() {}, validCloseRequests: a => a || [], validPicks: a => a || [], validConsoles: a => a || [],
    grow() {}, recomputeVoiceInput() {}, renderChips() {}, syncMarkers() {}, renderImgs() {},
    putChip(chip) { c.chips[chip.id] = chip; c.chipOrder.push(chip.id); },
    setCommand(name, args) { c.cmdSel = { name, args }; }, clearMentions() {}
  });
  vm.runInContext(readAssetSource("wsdashboard", "dashboard-composer-status.js") + "\n" + asset("dashboard-harness-popover.js") + "\n" + readAssetSource("wsdashboard", "dashboard-leads.js"), c);
  vm.runInContext(functionSource("dashboard-composer-input.js", "post"), c);
  vm.runInContext(heldFilesSource(win), c);
  vm.runInContext(functionSource("dashboard-composer.js", "validStagedActions"), c);
  for (const name of ["validMentions", "returnedStagedActions", "restoreHeld", "restoreHeldNow"]) vm.runInContext(functionSource("dashboard-composer-restore.js", name), c);
  Object.assign(c, { composerSync() {}, harnessPopoverDraw() {}, handedDraw() {}, harnessDraw() {}, quotaDraw() {} });
  const send = (extra = {}) => messages.forEach(fn => fn({ origin: "http://localhost:1234", source: win.parent, data: { wsCompanionCompact: "interrupt" }, ...extra }));
  return { c, text, notices, posted, requests, leadRequests, resets, messages, send,
    setPhase: value => { phase = value; }, setProcess: value => { process = value; }, setCompacting: value => { compacting = value; }, setHead: value => { head = value; }, setCan: value => { canControl = value; },
    advanceSession: () => { sessionEpoch++; } };
}

const settle = () => new Promise(resolve => setImmediate(resolve));

test("compact agent relay uses initial head/phase fallbacks, deduplicates, handles terminal states, and resets on session change", () => {
  const h = compactHarness();
  h.setPhase("idle"); h.c.syncBadge();
  assert.deepEqual(h.posted.at(-1), { wsCompanionCompact: "agent-state", rid: "brain-one", status: "idle", process: true, running: false, compacting: false, canControl: true, safeStop: false, origin: "http://localhost:1234" });
  h.c.leadDraw(); h.c.syncBadge(); assert.equal(h.posted.length, 1);
  h.setProcess("0"); h.setCompacting("1"); h.c.leadSwapped("head");
  assert.equal(h.posted.at(-1).process, false);
  assert.equal(h.posted.at(-1).compacting, true);
  h.setCompacting("0"); h.c.leadSwapped("head");
  assert.equal(h.posted.at(-1).compacting, false);
  h.setPhase("tool"); h.c.syncBadge(); assert.equal(h.posted.at(-1).running, true); assert.equal(h.posted.at(-1).status, "running");
  h.setHead(false); h.c.syncBadge(); assert.equal(h.posted.at(-1).process, true, "phase fallback with no header element");
  h.setCan(false); h.c.syncBadge(); assert.equal(h.posted.at(-1).canControl, false);
  h.c.lead.st = { status: "idle", process: false, compacting: true, can_control: true, safe_stop: true }; h.c.leadDraw();
  assert.equal(h.posted.at(-1).running, true, "live convlive remains working before agent fetch catches up");
  assert.equal(h.posted.at(-1).compacting, true);
  assert.equal(h.posted.at(-1).safeStop, true);
  for (const status of ["closed", "handed_off"]) {
    h.c.lead.st.status = status; h.c.lead.st.compacting = true; h.c.leadDraw();
    assert.equal(h.posted.at(-1).running, false); assert.equal(h.posted.at(-1).process, false); assert.equal(h.posted.at(-1).compacting, false);
  }
  h.c.lead.st = null; h.c.lead.gone = true; h.c.leadDraw(); assert.equal(h.posted.at(-1).status, "closed");
  h.c.lead.gone = false; h.c.syncBadge(); const count = h.posted.length;
  h.resets.forEach(fn => fn()); h.c.syncBadge(); assert.equal(h.posted.length, count + 1);
  h.c.rid = "brain-two"; h.c.syncBadge(); assert.equal(h.posted.at(-1).rid, "brain-two");
});

test("compact relay refreshes persistent brain state across turn and process edges", () => {
  const h = compactHarness();
  h.c.lead.st = { id: "brain-one", status: "idle", process: false, can_control: true, safe_stop: false };

  h.setPhase("thinking");
  h.c.leadSwapped("convlive");
  assert.equal(h.leadRequests.length, 1, "turn start refreshes unchanged leadKey state");
  h.leadRequests[0].answer(200, { id: "brain-one", status: "running", process: true, can_control: true, safe_stop: false });
  assert.deepEqual(h.posted.at(-1), {
    wsCompanionCompact: "agent-state", rid: "brain-one", status: "running",
    process: true, running: true, compacting: false, canControl: true, safeStop: false,
    origin: "http://localhost:1234"
  });

  h.setPhase("idle");
  h.c.leadSwapped("convlive");
  assert.equal(h.leadRequests.length, 2, "turn end refreshes persistent process state");
  h.leadRequests[1].answer(200, { id: "brain-one", status: "idle", process: true, can_control: true, safe_stop: false });
  assert.deepEqual(h.posted.at(-1), {
    wsCompanionCompact: "agent-state", rid: "brain-one", status: "idle",
    process: true, running: false, compacting: false, canControl: true, safeStop: false,
    origin: "http://localhost:1234"
  });
  assert.equal(h.c.lead.st.process, true);

  h.setProcess("0");
  h.c.leadSwapped("head");
  assert.equal(h.leadRequests.length, 3, "header process edge refreshes idle to stopped");
  h.leadRequests[2].answer(200, { id: "brain-one", status: "idle", process: false, can_control: true, safe_stop: false });
  assert.equal(h.posted.at(-1).process, false);
  assert.equal(h.posted.at(-1).running, false);
});

test("compact relay coalesces a transition during an in-flight fetch and ignores steady token swaps", () => {
  const h = compactHarness();
  h.c.lead.st = { id: "brain-one", status: "idle", process: false, can_control: true, safe_stop: false };
  h.setPhase("thinking");
  h.c.leadSwapped("convlive");
  assert.equal(h.leadRequests.length, 1);
  h.setPhase("idle");
  h.c.leadSwapped("convlive");
  assert.equal(h.leadRequests.length, 1, "the turn-end edge waits behind the in-flight read");
  h.setPhase("thinking");
  h.c.leadSwapped("convlive");
  h.c.leadSwapped("convlive");
  assert.equal(h.leadRequests.length, 1, "steady streaming swaps do not burst reads");
  h.leadRequests[0].answer(200, { id: "brain-one", status: "running", process: true, can_control: true, safe_stop: false });
  assert.equal(h.leadRequests.length, 2, "one follow-up read is retained for the queued transition");
  h.leadRequests[1].answer(200, { id: "brain-one", status: "running", process: true, can_control: true, safe_stop: false });
  assert.equal(h.leadRequests.length, 2);
});

test("stale compact fetch callbacks cannot clear current-session coordination or its queued refresh", () => {
  const h = compactHarness();
  h.c.lead.st = { id: "brain-one", status: "idle", process: false, can_control: true, safe_stop: false };
  h.setPhase("thinking");
  h.c.leadSwapped("convlive");
  assert.equal(h.leadRequests.length, 1, "session A starts request A");

  h.advanceSession();
  h.resets.forEach(fn => fn());
  h.setPhase("thinking");
  h.c.leadSwapped("convlive");
  assert.equal(h.leadRequests.length, 2, "session B starts request B");
  h.setPhase("idle");
  h.c.leadSwapped("convlive");
  assert.equal(h.c.lead.busy, true);
  assert.equal(h.c.lead.again, true, "session B queues its turn-end refresh");

  h.leadRequests[0].answer(200, { id: "brain-one", status: "running", process: true, can_control: true, safe_stop: false });
  assert.equal(h.c.lead.busy, true, "old request A cannot release request B");
  assert.equal(h.c.lead.again, true, "old request A cannot erase B's queued refresh");
  assert.equal(h.leadRequests.length, 2);

  h.leadRequests[1].answer(200, { id: "brain-one", status: "running", process: false, can_control: true, safe_stop: false });
  assert.equal(h.leadRequests.length, 3, "request B completion runs the queued follow-up");
  h.leadRequests[2].answer(200, { id: "brain-one", status: "idle", process: true, can_control: true, safe_stop: false });
  assert.equal(h.c.lead.busy, false);
  assert.equal(h.c.lead.again, false);
  assert.equal(h.posted.at(-1).process, true);
  assert.equal(h.posted.at(-1).running, false);
});

test("relay and delegated listener activate only in compact child frames", () => {
  for (const options of [{ compact: false }, { parent: false }]) {
    const h = compactHarness(options); h.c.syncBadge(); assert.equal(h.posted.length, 0); assert.equal(h.messages.length, 0);
  }
});

test("delegated Interrupt validates parent and restores raw held text, image, answer chips and mentions through the real composer", async () => {
  const h = compactHarness();
  assert.equal(h.messages.length, 1);
  h.send({ origin: "https://evil" }); h.send({ source: {} }); h.send({ data: null }); assert.equal(h.requests.length, 0);
  h.send(); assert.equal(h.requests.length, 1);
  assert.equal(h.requests[0].url, "/s/brain-one/interrupt"); assert.equal(h.requests[0].init.body, "{}");
  h.send(); assert.equal(h.requests.length, 1);
  assert.equal(h.posted.at(-1).pending, true); assert.equal(h.posted.at(-1).ok, true);
  h.requests[0].answer(true, { held: [{ text: "raw user text [image:1]", images: ["photo.png"], nums: [1], chips: [{ id: "42", answer: "yes" }], mentions: [{ topic: "notes", text: "look here" }] }] });
  await settle();
  assert.equal(h.text.value, "raw user text [image:1]\n\ndraft"); assert.doesNotMatch(h.text.value, /<ws:user>/);
  assert.equal(h.c.imgs[0].ref, "photo.png"); assert.equal(h.c.chips["42"].answer, "yes"); assert.equal(h.c.bmentions[0].topic, "notes");
  assert.equal(h.text.focused, true); assert.ok(h.notices.includes("js.interrupt.restored"));
  assert.equal(h.posted.findLast(m => m.wsCompanionCompact === "interrupt-result").ok, true);
  h.c.interrupting = false; h.send(); h.requests[1].answer(true, { held: [{ command: { name: "test", args: "all" } }] }); await settle();
  assert.equal(h.c.cmdSel.name, "test");
});

test("delegated Interrupt always settles on failure and already-idle/non-live frames", async () => {
  const h = compactHarness(); h.send(); h.requests[0].answer(false, "denied"); await settle();
  const result = h.posted.findLast(m => m.wsCompanionCompact === "interrupt-result");
  assert.equal(result.ok, false); assert.equal(result.error, "denied"); assert.equal(h.c.interrupting, false);
  h.setPhase("idle"); h.send(); assert.equal(h.requests.length, 1); assert.equal(h.posted.findLast(m => m.wsCompanionCompact === "interrupt-result").ok, true);
  h.setPhase("tool"); h.c.liveMode = false; h.send(); assert.equal(h.requests.length, 1);
});

test("existing compact composer continues emitting deduplicated studio-state", () => {
  const src = asset("dashboard-compact-composer.js");
  const start = src.indexOf("    inst.setRunning = function"), end = src.indexOf("    // setSubagents", start);
  const posted = [], win = { location: { origin: "http://localhost:1234", search: "?compact=1&studio=1" }, parent: { postMessage: (payload, origin) => posted.push({ ...payload, origin }) } };
  const context = vm.createContext({ win, o: {}, inst: {}, st: { running: false }, tb: {}, sendLabel: "Send", canHold: () => false, send: { setAttribute() {} }, el: { dataset: {} }, syncBadges() {} });
  vm.runInContext(src.slice(start, end), context);
  context.inst.setRunning(true); context.inst.setRunning(true); context.inst.setRunning(false);
  assert.deepEqual(posted, [
    { wsCompanionCompact: "studio-state", busy: true, origin: "http://localhost:1234" },
    { wsCompanionCompact: "studio-state", busy: false, origin: "http://localhost:1234" }
  ]);
});

test("watched frames suppress relay while hosted and handed frames relay", () => {
  for (const [hosted, handed, expected] of [[false, false, 0], [true, false, 1], [false, true, 1]]) {
    const h = compactHarness(); h.c.hostedPage = hosted; h.c.handedPage = handed;
    h.c.compactRelayAgentState();
    assert.equal(h.posted.length, expected);
  }
});

const { test } = require("node:test");
const assert = require("node:assert/strict");
const vm = require("node:vm");
const { readAssetSource } = require("./asset-source.cjs");

const source = readAssetSource("wsdashboard", "dashboard.js");

function fn(name) {
  const start = source.indexOf("\n  function " + name + "(");
  assert.ok(start >= 0, "missing function " + name);
  const end = source.indexOf("\n  }\n", start);
  assert.ok(end >= 0, "missing closing brace for " + name);
  return source.slice(start, end + 5);
}

function setup(opts = {}) {
  const attrs = new Set(opts.attrs || ["data-hosted", "data-sysopen"]);
  const invoked = [];
  const cleared = [];
  const warns = [];
  const oks = [];
  const outbox = [];

  class El {
    constructor() {
      this.value = "";
      this.focused = false;
    }
    focus() {
      this.focused = true;
    }
  }

  const c = {
    rid: opts.rid !== undefined ? opts.rid : "r1",
    hostedPage: opts.hostedPage !== undefined ? opts.hostedPage : true,
    liveMode: opts.liveMode !== undefined ? opts.liveMode : true,
    root: {
      hasAttribute: (k) => attrs.has(k),
      getAttribute: (k) => (k === "data-alarm-command-module" ? opts.modPath || "" : null),
    },
    lead: {
      st: {
        id: "r1",
        process: opts.leadProcess !== undefined ? opts.leadProcess : true,
        can_control: true,
      },
    },
    ctext: new El(),
    doc: {},
    wsT: (k) => k,
    window: {},
    region: () => null,
    q: () => [],
    cmdSel: null,
    bangMode: () => false,
    clearCommand: () => {
      c.cmdSel = null;
      cleared.push("cmdSel");
    },
    grow: () => cleared.push("grow"),
    clearMentions: () => cleared.push("mentions"),
    resetAutoMultiline: () => cleared.push("multiline"),
    saveDraft: () => cleared.push("draft"),
    noteWarn: (m) => warns.push(m),
    noteOk: (m) => oks.push(m),
    restoring: false,
    draftStore: null,
    cexecSend: () => false,
    sendText: () => c.ctext.value,
    outboxInFlight: () => false,
    bselections: [],
    allNums: () => ({}), inlineRows: () => [], inlineEditor: () => false,
    selectionPrefix: () => "",
    chipList: () => [],
    topicNotes: () => [],
    bmentions: [],
    imgs: [], textFiles: [], binFiles: [],
    mpend: null,
    wpicks: [],
    wconsoles: [],
    voiceInput: false,
    closeRequests: [], stagedActions: [], validStagedActions: x => x || [],
    boardOwn: {},
    closeTopicNotes: () => {},
    clearTrash: () => {},
    renderChips: () => {},
    renderImgs: () => {},
    dropImg: () => {},
    sendCommand: () => {
      outbox.push({ kind: "sendCommand", cmdSel: c.cmdSel, text: c.ctext.value });
    },
    sendInlineCommand: (sel) => {
      outbox.push({ kind: "sendInlineCommand", sel, text: c.ctext.value });
    },
    outboxAdd: (msg) => {
      outbox.push({ kind: "outboxAdd", msg });
    },
    lastUserEntry: () => null,
    hasLiveAttachments: () => false,
    composerEmptyError: () => {},
    markSend: () => {},
    syncDraftState: () => {},
    clearDraft: () => {},
    composerDraftRestoreReady: () => {},
    sendPendingText: () => c.ctext.value,
    getMentions: () => [],
    getChips: () => [],
    getTopics: () => [],
    getPics: () => [],
    getOwn: () => [],
  };
  c.leadCan = () => c.lead.st.can_control;

  Object.assign(c, {
    commitOpenMention() {}, boardPopup: null,
    composerComputerUseIntercept() { return false; },
    composerCanComputerUse() { return false; },
    composerVoiceInput: false, voiceInputDismissed: false,
    recomputeVoiceInput() { c.voiceInput = !c.voiceInputDismissed && !!c.composerVoiceInput; }
  });
  vm.createContext(c);
  vm.runInContext(readAssetSource('wsdashboard', 'dashboard-bundles.js'), c);
  vm.runInContext(require('./composer-note-source.cjs'), c);
  vm.runInContext(
    "var userAlarmApi = null, userAlarmLoading = null, userAlarmQueue = [], userAlarmBridgeGen = 0;" +
      "var composerSleepBusy = false, composerSleepDialog = null;" +
      [
        "hasWindowCapture",
        "composerWindowSendError",
        "hostCommandList",
        "composerCanSleep",
        "composerCanAlarm",
        "commandList",
        "commandRows",
        "slashToken",
        "clearComposerForAlarm",
        "userAlarmsFlush",
        "composerSleepInvoke",
        "composerAlarmInvoke",
        "sendMessageNow",
      ]
        .map(fn)
        .join(""),
    c,
  );
  if (opts.spyInvoke) {
    c.composerAlarmInvoke = (args) => {
      invoked.push(args);
    };
  }
  return { c, attrs, invoked, cleared, warns, oks, outbox };
}

test("composerCanAlarm gates strictly on open hosted top-level live lead session", () => {
  assert.equal(setup().c.composerCanAlarm(), true);
  assert.equal(setup({ attrs: ["data-hosted", "data-sysopen", "data-child"] }).c.composerCanAlarm(), false);
  assert.equal(setup({ attrs: ["data-hosted", "data-sysopen", "data-handed"] }).c.composerCanAlarm(), false);
  assert.equal(setup({ attrs: ["data-hosted"] }).c.composerCanAlarm(), false);
  assert.equal(setup({ hostedPage: false }).c.composerCanAlarm(), false);
  assert.equal(setup({ liveMode: false }).c.composerCanAlarm(), false);
  assert.equal(setup({ rid: "" }).c.composerCanAlarm(), false);
});

test("commandList advertises alarm after sleep when enabled and filters duplicates", () => {
  const { c } = setup({
    q: () => [],
  });
  c.q = () => [
    { dataset: { name: "alarm", desc: "host dup" } },
    { dataset: { name: "sleep", desc: "host sleep dup" } },
    { dataset: { name: "plan", desc: "host plan" } },
  ];
  const cmds = c.commandList();
  assert.equal(cmds[0].name, "sleep", "sleep must remain index 0");
  assert.equal(cmds[1].name, "alarm");
  assert.equal(cmds.filter((x) => x.name === "alarm").length, 1);

  const sleepingOff = setup({ leadProcess: false });
  assert.deepEqual(
    Array.from(sleepingOff.c.commandList(), (x) => x.name),
    ["alarm", "insights"],
  );
});

for (const mode of ["typed", "selected", "selected-fixed", "inline"]) {
  test("sendMessageNow intercepts /alarm in " + mode + " mode before outbox or cexec", () => {
    const { c, invoked, outbox } = setup({ spyInvoke: true });
    c.cexecSend = () => {
      throw new Error("cexecSend must not run for /alarm");
    };
    if (mode === "typed") {
      c.ctext.value = "  /alarm watch deploy status  ";
    } else if (mode === "selected") {
      c.cmdSel = { name: "alarm", args: null };
      c.ctext.value = "watch deploy status";
    } else if (mode === "selected-fixed") {
      c.cmdSel = { name: "alarm", args: "list" };
      c.ctext.value = "";
    } else if (mode === "inline") {
      c.ctext.value = "/alarm cancel alm_9";
      c.window.WsCapsules = { command: () => ({ name: "alarm", end: 6 }) };
    }

    c.sendMessageNow();
    assert.equal(outbox.length, 0, "must never enqueue /alarm to outbox");
    assert.equal(invoked.length, 1);
    if (mode === "selected-fixed") {
      assert.equal(invoked[0], "list");
    } else if (mode === "inline") {
      assert.equal(invoked[0], " cancel alm_9");
    } else {
      assert.match(invoked[0], /watch deploy status/);
    }
  });
}

test("sendMessageNow preserves passthrough for /alarmclock and warns without clearing when unavailable", () => {
  // Non-alarm word boundary passes through to outbox.
  const pass = setup({ spyInvoke: true });
  pass.c.ctext.value = "/alarmclock ring at 7";
  pass.c.sendMessageNow();
  assert.equal(pass.invoked.length, 0);
  assert.equal(pass.outbox.length, 1);

  // Unavailable session still intercepts /alarm, warns user, keeps text intact, and never hits outbox.
  const child = setup({ attrs: ["data-hosted", "data-sysopen", "data-child"] });
  child.c.ctext.value = "/alarm watch CI";
  child.c.sendMessageNow();
  assert.equal(child.outbox.length, 0);
  assert.deepEqual(child.warns, ["js.alarm.unavailable"]);
  assert.equal(child.c.ctext.value, "/alarm watch CI");
});

test("stream and session-reset wire user-alarms SSE wake, reset, and boot hooks", () => {
  assert.match(source, /"user-alarms":\s*onUserAlarms/);
  assert.match(source, /userAlarmsWake\(event\.rev\)/);
  assert.match(source, /if \(typeof userAlarmsReset === "function"\) userAlarmsReset\(\);/);
  assert.match(source, /if \(typeof userAlarmsBoot === "function"\) userAlarmsBoot\(\);/);
});

package wswhiteboard

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestBoardPopupAssetsContract(t *testing.T) {
	assets, err := PageAssets()
	if err != nil {
		t.Fatalf("PageAssets: %v", err)
	}

	css := string(assets.CSS)
	for _, want := range []string{
		".bpc-pop",
		".bpc-flow > [contenteditable]",
		"var(--wb-fail, var(--wb-ck-no))",
		".bpc-pop[data-no-voice=\"1\"]",
		":root[data-animation-paused]",
		"@media (prefers-reduced-motion: reduce)",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("PageAssets CSS missing %q", want)
		}
	}
	if strings.Contains(css, ".wsc-editor") {
		t.Errorf("PageAssets CSS must use [contenteditable] rather than .wsc-editor to avoid cross-module CSS collisions")
	}

	sprite := string(assets.Sprite)
	for _, sym := range []string{`id="i-trash"`, `id="i-mic"`} {
		if !strings.Contains(sprite, sym) {
			t.Errorf("Sprite missing %s", sym)
		}
	}

	script := string(assets.AnswersScript)
	for _, want := range []string{
		"window.wbAnswers",
		"WsBoardNotes",
		"BoardPopupComposer",
		"WsBoardPopup",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("AnswersScript missing %q", want)
		}
	}
}

func TestBoardPopupComposerNodeBehavior(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; BoardPopupComposer unit cases not executed")
	}

	assets, err := PageAssets()
	if err != nil {
		t.Fatalf("PageAssets: %v", err)
	}

	voicePTT := readDashboardVoiceAsset(t, "dashboard-voice-ptt.js") + readDashboardVoiceAsset(t, "dashboard-voice-ptt-actions.js")
	voice := readDashboardVoiceAsset(t, "dashboard-voice.js") + readDashboardVoiceAsset(t, "dashboard-voice-controller.js")
	voiceField := readDashboardVoiceAsset(t, "dashboard-voice-field.js")
	script := boardPopupNodeHarness + "\n" + voicePTT + "\n" + voice + "\n" + voiceField + "\n" + string(assets.AnswersScript) + "\n" + boardPopupNodeCases
	cmd := nodeScript(node, script)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node execution error: %v\noutput:\n%s", err, string(out))
	}
	if s := strings.TrimSpace(string(out)); s != "" {
		t.Fatalf("BoardPopupComposer Node failures:\n%s", s)
	}
}

func readDashboardVoiceAsset(t *testing.T, name string) string {
	t.Helper()
	var path string
	_, file, _, ok := runtime.Caller(0)
	if ok && filepath.IsAbs(file) {
		path = filepath.Join(filepath.Dir(file), "..", "wsdashboard", "assets", name)
	} else {
		// -trimpath reports module-relative paths; fall back to the working tree.
		root := ""
		dir, err := os.Getwd()
		if err != nil {
			t.Fatalf("working directory: %v", err)
		}
		for ; ; dir = filepath.Dir(dir) {
			if info, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil && !info.IsDir() {
				root = dir
				break
			}
			if filepath.Dir(dir) == dir {
				t.Fatalf("no go.mod above working directory; cannot locate wsdashboard assets")
			}
		}
		path = filepath.Join(root, "internal", "wsdashboard", "assets", name)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}

const boardPopupNodeHarness = `
var errors = [];
function assertEq(what, got, want) {
  if (JSON.stringify(got) !== JSON.stringify(want)) {
    errors.push(what + ": got " + JSON.stringify(got) + ", want " + JSON.stringify(want));
  }
}
function assert(what, cond) {
  if (!cond) errors.push(what + ": assertion failed");
}

function makeFakeDom() {
  var rafQueue = [];
  var nextRafId = 1;
  var winListeners = {};
  var docListeners = {};
  var timerQueue = [];
  var timerNow = 0;
  var nextTimerId = 1;

  function fakeSetTimeout(fn, ms) {
    var id = nextTimerId++;
    timerQueue.push({ id: id, fn: fn, due: timerNow + (Number(ms) || 0) });
    return id;
  }
  function fakeClearTimeout(id) {
    timerQueue = timerQueue.filter(function (item) { return item.id !== id; });
  }
  function advanceTimers(ms) {
    timerNow += Number(ms) || 0;
    var ready = timerQueue.filter(function (item) { return item.due <= timerNow; });
    timerQueue = timerQueue.filter(function (item) { return item.due > timerNow; });
    ready.forEach(function (item) { item.fn(); });
  }

  function addL(map, type, fn, opts) {
    if (!map[type]) map[type] = [];
    map[type].push({ fn: fn, opts: opts });
  }
  function remL(map, type, fn) {
    if (!map[type]) return;
    map[type] = map[type].filter(function (x) { return x.fn !== fn; });
  }
  function fireL(map, type, ev) {
    var list = (map[type] || []).slice();
    for (var i = 0; i < list.length; i++) list[i].fn(ev);
  }

  function FakeClassList(el) {
    this._el = el;
    this._set = [];
  }
  FakeClassList.prototype._syncFromAttr = function () {
    var raw = this._el._attrs["class"] || "";
    this._set = raw ? raw.trim().split(/\s+/) : [];
  };
  FakeClassList.prototype._syncToAttr = function () {
    this._el._attrs["class"] = this._set.join(" ");
  };
  FakeClassList.prototype.contains = function (c) {
    this._syncFromAttr();
    return this._set.indexOf(c) >= 0;
  };
  FakeClassList.prototype.add = function (c) {
    this._syncFromAttr();
    if (this._set.indexOf(c) < 0) this._set.push(c);
    this._syncToAttr();
  };
  FakeClassList.prototype.remove = function (c) {
    this._syncFromAttr();
    this._set = this._set.filter(function (x) { return x !== c; });
    this._syncToAttr();
  };

  function FakeNode(tagName, ownerDoc) {
    var self = this;
    this.tagName = String(tagName || "DIV").toUpperCase();
    this.ownerDocument = ownerDoc;
    this.children = [];
    this.parentNode = null;
    this._attrs = {};
    this._text = "";
    this._value = "";
    this.hidden = false;
    this.style = {};
    this.offsetWidth = 370;
    this.offsetHeight = 190;
    this.scrollHeight = 44;
    this._listeners = {};
    this._appendCount = 0;
    this._rect = { left: 40, top: 60, right: 120, bottom: 84, width: 80, height: 24 };
    this.classList = new FakeClassList(this);
    this.selectionStart = 0;
    this.selectionEnd = 0;
    Object.defineProperty(this, "className", {
      get: function () { return self._attrs["class"] || ""; },
      set: function (v) { self._attrs["class"] = String(v || ""); self.classList._syncFromAttr(); }
    });
    Object.defineProperty(this, "textContent", {
      get: function () {
        if (self.children.length === 0) return self._text;
        return self.children.map(function (c) { return c.textContent; }).join("");
      },
      set: function (v) {
        self.children = [];
        self._text = v == null ? "" : String(v);
      }
    });
    Object.defineProperty(this, "value", {
      get: function () { return self._value; },
      set: function (v) { self._value = v == null ? "" : String(v); }
    });
    Object.defineProperty(this, "firstChild", {
      get: function () { return self.children[0] || null; }
    });
    Object.defineProperty(this, "firstElementChild", {
      get: function () { return self.children[0] || null; }
    });
    Object.defineProperty(this, "isConnected", {
      get: function () {
        var cur = self;
        while (cur) {
          if (cur === ownerDoc.body || cur === ownerDoc.documentElement) return true;
          cur = cur.parentNode;
        }
        return false;
      }
    });
  }
  FakeNode.prototype.setAttribute = function (k, v) { this._attrs[k] = String(v); };
  FakeNode.prototype.getAttribute = function (k) { return Object.prototype.hasOwnProperty.call(this._attrs, k) ? this._attrs[k] : null; };
  FakeNode.prototype.hasAttribute = function (k) { return Object.prototype.hasOwnProperty.call(this._attrs, k); };
  FakeNode.prototype.removeAttribute = function (k) { delete this._attrs[k]; };
  FakeNode.prototype.appendChild = function (c) {
    if (c.parentNode) c.parentNode.removeChild(c);
    c.parentNode = this;
    this.children.push(c);
    this._appendCount++;
    return c;
  };
  FakeNode.prototype.removeChild = function (c) {
    var i = this.children.indexOf(c);
    if (i >= 0) { this.children.splice(i, 1); c.parentNode = null; }
    return c;
  };
  FakeNode.prototype.contains = function (other) {
    var cur = other;
    while (cur) {
      if (cur === this) return true;
      cur = cur.parentNode;
    }
    return false;
  };
  FakeNode.prototype.addEventListener = function (t, fn, opts) { addL(this._listeners, t, fn, opts); };
  FakeNode.prototype.removeEventListener = function (t, fn) { remL(this._listeners, t, fn); };
  FakeNode.prototype.listenerCount = function (t) { return (this._listeners[t] || []).length; };
  function captureOf(opts) { return opts === true || !!(opts && opts.capture); }
  function invokeListeners(list, capture, ev) {
    for (var i = 0; i < list.length; i++) {
      if (capture !== null && captureOf(list[i].opts) !== capture) continue;
      list[i].fn(ev);
      if (ev.immediatePropagationStopped) return false;
    }
    return true;
  }
  function invokeMap(map, type, capture, ev) {
    return invokeListeners((map[type] || []).slice(), capture, ev);
  }
  function dispatchNode(node, type, ev) {
    var path = [], cur = node;
    while (cur) { path.push(cur); cur = cur.parentNode; }
    if (!invokeMap(winListeners, type, true, ev) || ev.propagationStopped) return;
    if (!invokeMap(docListeners, type, true, ev) || ev.propagationStopped) return;
    for (var i = path.length - 1; i > 0; i--) {
      if (!invokeListeners((path[i]._listeners[type] || []).slice(), true, ev) || ev.propagationStopped) return;
    }
    if (!invokeListeners((path[0]._listeners[type] || []).slice(), null, ev)) return;
    if (ev.propagationStopped) return;
    for (var j = 1; j < path.length; j++) {
      if (!invokeListeners((path[j]._listeners[type] || []).slice(), false, ev) || ev.propagationStopped) return;
    }
    if (!invokeMap(docListeners, type, false, ev) || ev.propagationStopped) return;
    invokeMap(winListeners, type, false, ev);
  }
  FakeNode.prototype.dispatch = function (t, ev) {
    ev = ev || {};
    ev.type = t;
    if (!ev.target) ev.target = this;
    if (!ev.preventDefault) ev.preventDefault = function () { ev.defaultPrevented = true; };
    if (!ev.stopPropagation) ev.stopPropagation = function () { ev.propagationStopped = true; };
    if (!ev.stopImmediatePropagation) ev.stopImmediatePropagation = function () {
      ev.immediatePropagationStopped = true;
      ev.propagationStopped = true;
    };
    dispatchNode(this, t, ev);
  };
  FakeNode.prototype.focus = function () { this.ownerDocument.activeElement = this; };
  FakeNode.prototype.setSelectionRange = function (a, b) { this.selectionStart = a; this.selectionEnd = b; this._sel = [a, b]; };
  FakeNode.prototype.getBoundingClientRect = function () { return this._rect; };
  FakeNode.prototype.matchesSimple = function (part) {
    part = part.trim();
    if (!part) return false;
    var attrOnly = part.match(/^\[([a-zA-Z0-9_-]+)(?:="([^"]*)")?\]$/);
    if (attrOnly) {
      if (!this.hasAttribute(attrOnly[1])) return false;
      if (attrOnly[2] !== undefined) return this.getAttribute(attrOnly[1]) === attrOnly[2];
      return true;
    }
    var m = part.match(/^\.([a-zA-Z0-9_-]+)((?:\[[a-zA-Z0-9_-]+(?:="[^"]*")?\])*)$/);
    if (m) {
      if (!this.classList.contains(m[1])) return false;
      if (m[2]) {
        var rest = m[2].match(/\[[^\]]+\]/g) || [];
        for (var i = 0; i < rest.length; i++) {
          if (!this.matchesSimple(rest[i])) return false;
        }
      }
      return true;
    }
    if (part === ".wsm-pop:not([hidden])") {
      return this.classList.contains("wsm-pop") && !this.hidden && !this.hasAttribute("hidden");
    }
    return false;
  };
  FakeNode.prototype.matchesSelector = function (sel) {
    var parts = sel.split(",");
    for (var i = 0; i < parts.length; i++) {
      if (this.matchesSimple(parts[i])) return true;
    }
    return false;
  };
  FakeNode.prototype.closest = function (sel) {
    var cur = this;
    while (cur && cur.matchesSelector) {
      if (cur.matchesSelector(sel)) return cur;
      cur = cur.parentNode;
    }
    return null;
  };
  FakeNode.prototype.querySelectorAll = function (sel) {
    var out = [];
    function walk(node) {
      for (var i = 0; i < node.children.length; i++) {
        var c = node.children[i];
        if (c.matchesSelector && c.matchesSelector(sel)) out.push(c);
        walk(c);
      }
    }
    walk(this);
    return out;
  };
  FakeNode.prototype.querySelector = function (sel) {
    var all = this.querySelectorAll(sel);
    return all[0] || null;
  };

  var doc = {
    activeElement: null,
    createElement: function (t) { return new FakeNode(t, doc); },
    createElementNS: function (_ns, t) { return new FakeNode(t, doc); },
    createTextNode: function (txt) {
      var n = new FakeNode("#text", doc);
      n._text = String(txt || "");
      return n;
    },
    addEventListener: function (t, fn, opts) { addL(docListeners, t, fn, opts); },
    removeEventListener: function (t, fn) { remL(docListeners, t, fn); },
    contains: function (node) { return doc.body.contains(node) || doc.documentElement.contains(node); },
    querySelector: function (sel) { return doc.body.querySelector(sel); },
    querySelectorAll: function (sel) { return doc.body.querySelectorAll(sel); },
    dispatchDoc: function (t, ev) {
      ev = ev || {};
      ev.type = t;
      if (!ev.preventDefault) ev.preventDefault = function () { ev.defaultPrevented = true; };
      if (!ev.stopPropagation) ev.stopPropagation = function () { ev.propagationStopped = true; };
      fireL(docListeners, t, ev);
      return ev;
    },
    listenerCount: function (t) { return (docListeners[t] || []).length; }
  };
  doc.documentElement = new FakeNode("HTML", doc);
  doc.documentElement.clientWidth = 1024;
  doc.documentElement.clientHeight = 768;
  doc.body = new FakeNode("BODY", doc);
  doc.documentElement.appendChild(doc.body);

  var win = {
    document: doc,
    innerWidth: 1024,
    innerHeight: 768,
    addEventListener: function (t, fn, opts) { addL(winListeners, t, fn, opts); },
    removeEventListener: function (t, fn) { remL(winListeners, t, fn); },
    dispatchWin: function (t, ev) { ev = ev || {}; ev.type = t; fireL(winListeners, t, ev); },
    listenerCount: function (t) { return (winListeners[t] || []).length; },
    requestAnimationFrame: function (fn) { var id = nextRafId++; rafQueue.push({ id: id, fn: fn }); return id; },
    cancelAnimationFrame: function (id) { rafQueue = rafQueue.filter(function (x) { return x.id !== id; }); },
    flushRaf: function () {
      var q = rafQueue.slice();
      rafQueue = [];
      for (var i = 0; i < q.length; i++) q[i].fn();
    },
    setTimeout: fakeSetTimeout,
    clearTimeout: fakeClearTimeout,
  };
  doc.defaultView = win;
  win.fetch = function () {
    return Promise.resolve({ ok: true, json: function () { return Promise.resolve({}); } });
  };
  win.navigator = { language: "en-US" };
  win.window = win;
  return { doc: doc, win: win, setTimeout: fakeSetTimeout, clearTimeout: fakeClearTimeout, advanceTimers: advanceTimers };
}

var dom = makeFakeDom();
var window = dom.win;
var document = dom.doc;
var setTimeout = dom.setTimeout;
var clearTimeout = dom.clearTimeout;
`

const boardPopupNodeCases = `
(function () {
  var doc = dom.doc;
  var win = dom.win;

  // 1. WsBoardNotes store tests
  var events = [];
  var unsub = window.WsBoardNotes.subscribe(function (e) { events.push(e.type + ":" + (e.key || "")); });
  window.WsBoardNotes.set("topic:API", { text: "Check versioning", voiceInput: true });
  window.WsBoardNotes.set("item:c1", { kind: "reject", text: "Needs timeout guard", capsules: [{ start: 0, end: 4, text: "Need" }] });
  assertEq("notes.has topic", window.WsBoardNotes.has("topic:API"), true);
  assertEq("notes.getText topic", window.WsBoardNotes.getText("topic:API"), "Check versioning");
  assertEq("notes.getVoiceInput topic", window.WsBoardNotes.getVoiceInput("topic:API"), true);
  assertEq("notes.hasAnyVoiceInput true", window.WsBoardNotes.hasAnyVoiceInput(), true);
  assertEq("notes.topics", window.WsBoardNotes.topics(), [{ topic: "API", note: "Check versioning", voiceInput: true }]);
  assertEq("notes.items", window.WsBoardNotes.items(), { c1: { note: "Needs timeout guard", voiceInput: false, capsules: [{ start: 0, end: 4, text: "Need" }] } });

  var snap = window.WsBoardNotes.snapshot();
  snap.notes["topic:API"].text = "mutated";
  assertEq("snapshot isolation", window.WsBoardNotes.getText("topic:API"), "Check versioning");

  window.WsBoardNotes.set("topic:API", { text: "   " });
  assertEq("empty set deletes topic", window.WsBoardNotes.has("topic:API"), false);
  assertEq("hasAnyVoiceInput after delete", window.WsBoardNotes.hasAnyVoiceInput(), false);

  window.WsBoardNotes.set("topic:emptyKeep", { text: "", keepEmpty: true });
  assertEq("keepEmpty creates entry", !!window.WsBoardNotes.get("topic:emptyKeep"), true);
  assertEq("has false for empty kept", window.WsBoardNotes.has("topic:emptyKeep"), false);
  window.WsBoardNotes.delete("topic:emptyKeep");

  window.WsBoardNotes.restore({ notes: { "item:c2": { text: "Restored", voiceInput: true } } }, { merge: true });
  assertEq("restore merge keeps c1", window.WsBoardNotes.getText("item:c1"), "Needs timeout guard");
  assertEq("restore merge adds c2", window.WsBoardNotes.getText("item:c2"), "Restored");
  unsub();
  window.WsBoardNotes.clear();
  window.WsBoardNotes.restore({ notes: { "topic:Deploy": { text: "Wait on CI", voiceInput: true }, "item:p1": { text: "Option B" } } });

  // 2. syncPills batched DOM sync & no-op skip when unchanged
  var board = doc.createElement("div");
  doc.body.appendChild(board);
  var trg1 = doc.createElement("button");
  trg1.className = "tnote-toggle";
  trg1.setAttribute("data-bpc-key", "topic:Deploy");
  var slot1 = doc.createElement("div");
  slot1.className = "bpc-pill-slot";
  slot1.setAttribute("data-bpc-key", "topic:Deploy");
  var trgEmpty = doc.createElement("button");
  trgEmpty.className = "note-toggle";
  trgEmpty.setAttribute("data-bpc-key", "item:none");
  var slotEmpty = doc.createElement("div");
  slotEmpty.className = "bpc-pill-slot";
  slotEmpty.setAttribute("data-bpc-key", "item:none");
  board.appendChild(trg1);
  board.appendChild(slot1);
  board.appendChild(trgEmpty);
  board.appendChild(slotEmpty);

  window.WsBoardNotes.syncPills(board, { document: doc });
  assertEq("trigger active flag", trg1.getAttribute("data-bpc-has-note"), "1");
  assertEq("empty trigger no flag", trgEmpty.getAttribute("data-bpc-has-note"), null);
  assertEq("slot1 renders pill", slot1.children.length, 1);
  assert("pill has vox badge", !!slot1.children[0].querySelector(".bpc-pill-vox"));
  var appendsAfterFirst = slot1._appendCount;
  window.WsBoardNotes.syncPills(board, { document: doc });
  assertEq("syncPills skips unchanged DOM", slot1._appendCount, appendsAfterFirst);
  window.WsBoardNotes.delete("topic:Deploy");
  window.WsBoardNotes.syncPills(board, { document: doc });
  assertEq("syncPills clears deleted pill", slot1.children.length, 0);
  assertEq("syncPills clears trigger attr", trg1.getAttribute("data-bpc-has-note"), null);

  // 3. Shared singleton & Option C & standalone [data-no-voice="1"]
  var a = window.BoardPopupComposer.shared({ document: doc, window: win });
  var b = window.BoardPopupComposer.shared({ document: doc, window: win });
  assert("shared returns same instance", a === b);
  assertEq("mounted on body", a.getElement().parentNode === doc.body, true);

  window.WsBoardNotes.set("topic:Deploy", {text: "pending"});
  a.open({key: "topic:Deploy", anchorEl: trg1, placeholder: "Custom hint"});
  assertEq("open hides the active target pill", slot1.children.length, 0);
  assertEq("open honors the placeholder", a.getTextarea().getAttribute("placeholder"), "Custom hint");
  a.open({key: "item:none", anchorEl: trgEmpty});
  assertEq("switch restores the previous target pill", slot1.children.length, 1);
  a.close();
  window.WsBoardNotes.delete("topic:Deploy");

  trg1._rect = { left: 900, top: 700, right: 940, bottom: 724, width: 40, height: 24 };
  var closedLog = [];
  var appliedLog = [];
  var discardedLog = [];
  a.open({
    key: "topic:API",
    kind: "topic",
    title: "API",
    anchorEl: trg1,
    anchorSelector: ".tnote-toggle[data-bpc-key]",
    onClose: function (st) { closedLog.push(st); },
    onApply: function (st) { appliedLog.push(st); },
    onDiscard: function (st) { discardedLog.push(st); }
  });
  assertEq("standalone no voice mode", a.getElement().getAttribute("data-no-voice"), "1");
  assertEq("empty Option C data-has-text=0", a.getElement().getAttribute("data-has-text"), "0");
  assertEq("flips above when near viewport bottom", a.getElement().getAttribute("data-side"), "top");
  assert("scroll+resize bound while open", win.listenerCount("scroll") === 1 && win.listenerCount("resize") === 1);

  a.setValue("Draft text");
  // Presentation and textarea growth settle on the queued animation frame.
  win.flushRaf();
  assertEq("Option C data-has-text=1", a.getElement().getAttribute("data-has-text"), "1");

  // 4. Outside-click protection & exemptions
  var outsideEl = doc.createElement("div");
  outsideEl.className = "board-bg";
  var outsideClicks = 0;
  outsideEl.addEventListener("click", function () { outsideClicks++; });
  doc.body.appendChild(outsideEl);
  doc.dispatchDoc("pointerdown", { target: outsideEl });
  assertEq("outside click keeps open", a.isOpen(), true);
  assertEq("outside click nudges close button", a.getElement().querySelector(".bpc-close").classList.contains("is-nudge"), true);

  a.getElement().querySelector(".bpc-close").classList.remove("is-nudge");
  var exemptWsm = doc.createElement("div");
  exemptWsm.className = "wsm-pop";
  doc.body.appendChild(exemptWsm);
  doc.dispatchDoc("pointerdown", { target: exemptWsm });
  assertEq("wsm-pop exempt does not nudge", a.getElement().querySelector(".bpc-close").classList.contains("is-nudge"), false);

  var exemptVox = doc.createElement("div");
  exemptVox.className = "cvox-cap";
  exemptVox.setAttribute("data-floating", "1");
  doc.body.appendChild(exemptVox);
  doc.dispatchDoc("pointerdown", { target: exemptVox });
  assertEq("floating cvox-cap exempt does not nudge", a.getElement().querySelector(".bpc-close").classList.contains("is-nudge"), false);

  var exemptChip = doc.createElement("button");
  exemptChip.className = "wbsel-chip";
  doc.body.appendChild(exemptChip);
  doc.dispatchDoc("pointerdown", { target: exemptChip });
  assertEq("wbsel-chip trigger does not nudge", a.getElement().querySelector(".bpc-close").classList.contains("is-nudge"), false);

  // 5. Switch target voice cancellation & Escape ordering & Mod+Enter vs Mod+Shift+Enter
  var voiceEvents = [];
  var mockVoiceState = "idle";
  var mockVoiceEligible = true;
  var voiceCallbacks;
  var steerCalls = [];
  var boardBackend = {
    id: "board-test",
    kind: "native",
    available: function () { return true; },
    start: function () { return Promise.resolve(); },
    stop: function () { return Promise.resolve({ text: "" }); },
    cancel: function () {}
  };
  window.WsVoiceInput.registerBackend(boardBackend);
  a.close("test");
  assertEq("scroll+resize detached on close", win.listenerCount("scroll") === 0 && win.listenerCount("resize") === 0, true);

  a.setHooks({
    attachVoice: function (ta, mic, cb) {
      voiceCallbacks = cb;
      var handle = window.WsVoiceInput.attachField(ta, {
        button: mic,
        onStateChange: function (state, detail) {
          mockVoiceState = state;
          cb.onStateChange(state, detail);
        },
        onEligibilityChange: cb.onEligibilityChange,
        onVoiceCommitted: function (text) { cb.onTranscript({ text: text }); }
      });
      document.__wsVoiceFieldHub.controller.setCapabilities({
        order: ["board-test"],
        backends: [{ id: "board-test", available: true }],
        selected: { backend: "board-test" }
      });
      return {
        isEligible: function () { return mockVoiceEligible && handle.isEligible(); },
        getState: handle.getState,
        isPointerHeld: handle.isPointerHeld,
        consumeClick: handle.consumeClick,
        toggle: handle.toggle,
        cancel: function (opts) {
          voiceEvents.push({ key: cb.target.key, opts: opts });
          handle.cancel(opts);
        },
        destroy: handle.destroy
      };
    },
    onSendAndSteer: function (target, st) { steerCalls.push({ key: target.key, text: st.text, voiceInput: st.voiceInput }); }
  });

  var nextCloseCalls = [];
  a.open({ key: "topic:One", title: "One", anchorEl: trg1, onClose: function (st) { nextCloseCalls.push(st); } });
  assertEq("eligible voice sets data-no-voice=0", a.getElement().getAttribute("data-no-voice"), "0");
  a.getElement().querySelector(".bpc-mic").dispatch("click");
  assertEq("recording alone does not set voiceInput", a.getVoiceInput(), false);
  doc.activeElement = doc.body;
  a.cancelVoice({ discardLast: true });
  assertEq("cancelled recording does not set voiceInput", a.getVoiceInput(), false);
  assertEq("cancel restores editor focus", doc.activeElement === a.getTextarea(), true);

  // A pointer hold must stop on the window even when release lands outside the
  // popup, without letting the away-click handler disturb the draft.
  var pointerMic = a.getElement().querySelector(".bpc-mic");
  pointerMic.dispatch("pointerdown", { button: 0, pointerId: 7, isPrimary: true });
  assertEq("pointer hold starts voice", mockVoiceState, "recording");
  a.setValue("pointer draft");
  a.getElement().querySelector(".bpc-close").classList.remove("is-nudge");
  outsideEl.dispatch("pointerdown");
  assertEq("away pointerdown is ignored while mic is held", a.getElement().querySelector(".bpc-close").classList.contains("is-nudge"), false);
  win.dispatchWin("pointerup", { pointerId: 7 });
  outsideEl.dispatch("click", { detail: 1 });
  assertEq("outside release keeps popup and draft", a.isOpen() && a.currentTarget().key === "topic:One" && a.getValue() === "pointer draft", true);
  assertEq("outside trailing click is swallowed", outsideClicks, 0);
  pointerMic.dispatch("click", { detail: 1 });
  assertEq("pointer trailing click does not toggle", mockVoiceState === "transcribing" || mockVoiceState === "idle", true);
  a.cancelVoice({ discardLast: false });

  // The shared helper also stops on pointercancel and window blur.
  pointerMic.dispatch("pointerdown", { button: 0, pointerId: 8, isPrimary: true });
  assertEq("pointercancel starts a real take", mockVoiceState, "recording");
  win.dispatchWin("pointercancel", { pointerId: 8 });
  assertEq("pointercancel stops the real take", mockVoiceState === "transcribing" || mockVoiceState === "idle", true);
  a.cancelVoice({ discardLast: true });
  dom.advanceTimers(0);
  pointerMic.dispatch("pointerdown", { button: 0, pointerId: 9, isPrimary: true });
  assertEq("blur starts a real take", mockVoiceState, "recording");
  win.dispatchWin("blur");
  assertEq("blur stops the real take", mockVoiceState === "transcribing" || mockVoiceState === "idle", true);
  a.cancelVoice({ discardLast: true });
  dom.advanceTimers(0);

  voiceEvents = [];
  mockVoiceEligible = false;
  voiceCallbacks.onEligibilityChange(false);
  assertEq("late ineligible hides mic", a.getElement().getAttribute("data-no-voice"), "1");
  mockVoiceEligible = true;
  voiceCallbacks.onEligibilityChange(true);
  assertEq("late eligible reveals mic", a.getElement().getAttribute("data-no-voice"), "0");
  mockVoiceEligible = false;
  voiceCallbacks.onStateChange("idle");
  assertEq("state change rechecks eligibility", a.getElement().getAttribute("data-no-voice"), "1");
  mockVoiceEligible = true;
  a.getElement().querySelector(".bpc-mic").dispatch("click");
  voiceCallbacks.onTranscript({ text: "" });
  voiceCallbacks.onTranscript();
  assertEq("empty transcripts do not set voiceInput", a.getVoiceInput(), false);
  voiceCallbacks.onTranscript({ text: "Dictated part" });
  a.setValue("Dictated part");
  assertEq("committed transcript sets voiceInput", a.getVoiceInput(), true);

  // Switch while recording cancels voice with discardLast: true before opening topic:Two
  a.open({ key: "topic:Two", title: "Two", anchorEl: trgEmpty });
  assertEq("switch canceled active voice first", voiceEvents, [{ key: "topic:One", opts: { discardLast: true } }]);
  assertEq("switch preserved draft via onClose", nextCloseCalls[0].text, "Dictated part");
  assertEq("switch preserved voiceInput", nextCloseCalls[0].voiceInput, true);
  assertEq("new target starts clean voiceInput=false", a.getVoiceInput(), false);

  // Escape stops active voice without closing, then second Escape closes
  a.getElement().querySelector(".bpc-mic").dispatch("click");
  a.setValue("Second note");
  doc.dispatchDoc("keydown", { key: "Escape", target: a.getTextarea() });
  assertEq("first Esc cancels voice & stays open", a.isOpen(), true);
  assertEq("first Esc passed discardLast:true", voiceEvents[voiceEvents.length - 1], { key: "topic:Two", opts: { discardLast: true } });

  // IME composing or .wsm-pop open ignores Mod+Enter
  exemptWsm.hidden = false;
  doc.dispatchDoc("keydown", { key: "Enter", metaKey: true, target: a.getTextarea() });
  assertEq("open .wsm-pop blocks Mod+Enter apply", a.isOpen(), true);
  exemptWsm.hidden = true;
  doc.dispatchDoc("keydown", { key: "Enter", metaKey: true, isComposing: true, target: a.getTextarea() });
  assertEq("IME composing blocks Mod+Enter apply", a.isOpen(), true);

  // Mod+Enter while voice active cancels safely without losing text and stays open
  a.getElement().querySelector(".bpc-mic").dispatch("click");
  doc.dispatchDoc("keydown", { key: "Enter", ctrlKey: true, target: a.getTextarea() });
  assertEq("Mod+Enter during voice cancels safely", voiceEvents[voiceEvents.length - 1], { key: "topic:Two", opts: { discardLast: false } });
  assertEq("Mod+Enter during voice retains text & stays open", a.isOpen() && a.getValue() === "Second note", true);

  // Mod+Shift+Enter when idle applies and calls onSendAndSteer
  a.open({ key: "item:steer", kind: "check", title: "Steer", anchorEl: trg1, onApply: function (st) { appliedLog.push(st); } });
  a.setValue("Run checks");
  a.setVoiceInput(true);
  doc.dispatchDoc("keydown", { key: "Enter", metaKey: true, shiftKey: true, target: a.getTextarea() });
  assertEq("Mod+Shift+Enter closes", a.isOpen(), false);
  assertEq("Mod+Shift+Enter calls onSendAndSteer", steerCalls, [{ key: "item:steer", text: "Run checks", voiceInput: true }]);

  // Discard clears text + voiceInput & restores focus
  a.open({ key: "item:del", title: "Del", anchorEl: trg1, onDiscard: function (st) { discardedLog.push(st); } });
  a.setValue("Temp");
  a.setVoiceInput(true);
  a.discard();
  assertEq("discard clears text & voiceInput", discardedLog[discardedLog.length - 1].text === "" && discardedLog[discardedLog.length - 1].voiceInput === false, true);
  assertEq("focus restored to anchorEl", doc.activeElement === trg1, true);

  // reanchor re-queries detached anchor after DOM replacement
  a.open({ key: "item:r1", title: "R1", anchorEl: trg1, anchorSelector: ".tnote-toggle[data-bpc-key]" });
  board.removeChild(trg1);
  var newTrg1 = doc.createElement("button");
  newTrg1.className = "tnote-toggle";
  newTrg1.setAttribute("data-bpc-key", "topic:Deploy");
  newTrg1._rect = { left: 100, top: 120, right: 140, bottom: 144, width: 40, height: 24 };
  board.appendChild(newTrg1);
  a.reanchor(board);
  assertEq("reanchor updates anchorEl", a.currentTarget().anchorEl === newTrg1, true);
  a.reset();
  assertEq("reset closes popup cleanly", a.isOpen(), false);

  var savedMentions;
  var mentionsAtClose;
  a.setHooks({
    attachEditor: function () {
      savedMentions = [{ path: "src/main.go", text: "main" }];
      return {
        getValue: function () { return "memo"; },
        setValue: function () {},
        getMentions: function () { return savedMentions; },
        destroy: function () { savedMentions = []; }
      };
    }
  });
  a.open({ key: "selection:mentions", kind: "selection", onApply: function (st) { mentionsAtClose = st.commentMentions; } });
  a.apply();
  assertEq("mentions survive editor teardown", mentionsAtClose, [{ path: "src/main.go", text: "main" }]);

  var restoredCapsules, restoredMentions, inputState;
  window.WsBoardNotes.set("item:metadata", {
    text: "src/main.go", voiceInput: true,
    capsules: [{path: "src/main.go", text: "src/main.go"}],
    mentions: [{path: "src/main.go", text: "main"}]
  });
  a.setHooks({
    attachEditor: function (ta) {
      return {
        getValue: function () { return ta.value; }, setValue: function (v) { ta.value = v; },
        restoreCapsules: function (v) { restoredCapsules = v; },
        setMentions: function (v) { restoredMentions = v; },
        getMentions: function () { return restoredMentions; }
      };
    }
  });
  a.open({key: "item:metadata", hasAttachments: function () { return true; }, onInput: function (st) { inputState = st; }});
  assertEq("open restores capsules from the store", restoredCapsules, [{path: "src/main.go", text: "src/main.go"}]);
  assertEq("open restores mentions from the store", restoredMentions, [{path: "src/main.go", text: "main"}]);
  assertEq("open restores voice provenance", a.getVoiceInput(), true);
  a.setValue("");
  win.flushRaf();
  assertEq("attachment-only draft keeps trash available", a.getElement().getAttribute("data-has-text"), "1");
  a.setVoiceInput(false);
  voiceCallbacks.onTranscript({text: "dictated"});
  assertEq("committed voice reaches the input callback", inputState.voiceInput, true);
  a.reset();

  // Clearing a dictated draft via normal editing (without attachments) resets
  // voice provenance immediately so a manual replacement sends without it.
  var voiceChanges = [];
  var clearedApply = null;
  var hasAtt = false;
  a.setHooks({
    onVoiceInputChange: function (on, target) { voiceChanges.push({ on: on, key: target && target.key }); }
  });
  a.open({
    key: "topic:ClearEdit",
    kind: "topic",
    title: "ClearEdit",
    hasAttachments: function () { return hasAtt; },
    onInput: function (st) { inputState = st; },
    onApply: function (st) { clearedApply = st; }
  });
  voiceCallbacks.onTranscript({ text: "spoken draft" });
  a.getTextarea().value = "spoken draft";
  a.getTextarea().dispatch("input");
  assertEq("dictated draft carries voice provenance", a.getVoiceInput() && inputState.voiceInput, true);
  a.getTextarea().value = "";
  a.getTextarea().dispatch("input");
  assertEq("clearing text without attachments drops popup provenance", a.getVoiceInput(), false);
  assertEq("clearing text passes voiceInput=false to onInput", inputState.voiceInput, false);
  assertEq("clearing text fires onVoiceInputChange(false)", voiceChanges[voiceChanges.length - 1], { on: false, key: "topic:ClearEdit" });
  a.getTextarea().value = "manual replacement";
  a.getTextarea().dispatch("input");
  a.apply();
  assertEq("manual replacement after clearing applies with voiceInput=false", clearedApply && clearedApply.text === "manual replacement" && clearedApply.voiceInput === false, true);

  // Removing the last attachment when text is already empty also drops provenance.
  hasAtt = true;
  a.open({
    key: "topic:ClearAtt",
    kind: "topic",
    title: "ClearAtt",
    hasAttachments: function () { return hasAtt; },
    onInput: function (st) { inputState = st; }
  });
  voiceCallbacks.onTranscript({ text: "spoken with img" });
  a.getTextarea().value = "spoken with img";
  a.getTextarea().dispatch("input");
  a.getTextarea().value = "";
  a.getTextarea().dispatch("input");
  assertEq("attachment retains provenance until attachment clears", a.getVoiceInput(), true);
  hasAtt = false;
  a.refreshAttachments();
  assertEq("removing final attachment drops provenance", a.getVoiceInput() === false && inputState.voiceInput === false, true);

  var teardownMic = a.getElement().querySelector(".bpc-mic");
  teardownMic.dispatch("pointerdown", { button: 0, pointerId: 10, isPrimary: true });
  assertEq("held take installs the window release listener", win.listenerCount("pointerup") > 0, true);
  a.close("teardown");
  assertEq("popup teardown removes pointer listeners", win.listenerCount("pointerup") === 0 && teardownMic.listenerCount("pointerdown") === 0, true);
  a.reset();

  process.stdout.write(errors.join("\n"));
})();
`

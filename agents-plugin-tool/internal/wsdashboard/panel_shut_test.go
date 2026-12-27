//go:build browser

package wsdashboard

import (
	"regexp"
	"testing"
)

// Exercise the actual panel helpers and capture toggle listener, including the
// storage round trip with fresh page state. frameDOM queues browser-like toggles.
// Only a toggle carrying the reader's _wbPanelIntent mark (the whiteboard fold
// controls set it) reaches storage; programmatic folds never do (8291).
func TestPanelShutPersistence(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	raw, err := dashboardTestAsset("assets/dashboard.js")
	if err != nil {
		t.Fatal(err)
	}
	constants := regexp.MustCompile(`var SHUT_KEY = [^\n]+;`).FindString(string(raw))
	migrate := regexp.MustCompile(`if \(load\(SHUT_OLD\) !== null\)[^\n]+`).FindString(string(raw))
	listener := regexp.MustCompile(`doc\.addEventListener\("toggle", function \(e\) \{\n[\s\S]*?\n  \}, true\);`).FindString(string(raw))
	if constants == "" || migrate == "" || listener == "" {
		t.Fatal("dashboard.js holds no panel shut constants or toggle listener")
	}
	src := dashboardFuncs(t, "isPanel", "isFold", "foldOpen", "setFoldOpen", "wbPanelApi", "shutId", "shutList", "shutHas", "shutPut", "isPeer", "openKey", "restoreOpenOne", "restoreOpen", "draftOpenKeep", "draftOpenIn", "boardDraft", "restoreDraft")
	runNode(t, "panel shut persistence", selectionCodecSource(t)+`var bselections = [], boardIncarnation = ""; function marker(n) { return "[Image #" + n + "]"; }`+frameDOM+constants+src+`
function inlineEditor() { return null; }
function draftSeedRestored() {}
function recomputeVoiceInput() {}
function renderChips() {}
var rid = "session-a", openState = {}, PEER_KEY = "p.", railSets = null;
var storage = { "ws.dashboard.panelshut": JSON.stringify(["session-a/entry:e1"]) };
function load(k) { return Object.prototype.hasOwnProperty.call(storage, k) ? storage[k] : null; }
function save(k, v) { if (v === null) delete storage[k]; else storage[k] = v; }
function panel(key, open, id) {
  var attrs = { "class": "entry-panel", "data-key": key };
  if (id) attrs.id = id;
  if (open) attrs["data-open"] = "";
  return new El("div", attrs);
}
`+migrate+`
`+listener+`
check("the production cap is 200", SHUT_CAP === 200);
check("the v2 key drops the old auto-captured list once", SHUT_KEY !== SHUT_OLD && load(SHUT_OLD) === null && !shutHas("session-a/entry:e1"));
function hand(d, open) { d._wbPanelIntent = { open: open, user: true }; panelDisclosure.setOpen(d, open); tick(); }
function shown(d) { return panelDisclosure.isOpen(d); }
var p = panel("entry:e1", true);
doc.appendChild(p);
check("data-key entry panel is recognized", isPanel(p));
check("a panel without data-key is not persisted", !isPanel(new El("div", { "class": "entry-panel" })));
check("a non-panel keyed fold is not persisted", !isPanel(new El("details", { "data-key": "entry:e1" })));
panelDisclosure.setOpen(p, false); tick();
check("a programmatic (server or morph) fold is not persisted", load(SHUT_KEY) === null && !shutHas(shutId(p)));
panelDisclosure.setOpen(p, true); tick();
hand(p, false);
check("the reader mark is consumed", !p._wbPanelIntent);
check("a hand fold reaches storage through the toggle listener", load(SHUT_KEY) === JSON.stringify(["session-a/entry:e1"]));
check("the entry id is scoped by session", shutId(p) === "session-a/entry:e1");

// Reload: discard both in-memory caches, retaining only serialized storage.
doc.removeChild(p);
openState = {}; shutSet = null;
p = panel("entry:e1", true); doc.appendChild(p);
restoreOpen(doc);
check("a folded data-key panel restores closed with a fresh shutSet", !shown(p) && shutHas(shutId(p)));
tick();
var next = panel("entry:e2", true); doc.appendChild(next);
restoreOpenOne(next);
check("an overwrite's different entry key keeps its server default", shown(next) && !shutHas(shutId(next)));
rid = "session-b"; openState = {};
var other = panel("entry:e1", true);
restoreOpenOne(other);
check("another session does not inherit the collapse", shown(other) && !shutHas(shutId(other)));
rid = "session-a";

panelDisclosure.setOpen(p, true); tick();
check("a programmatic reopen keeps the reader's stored collapse", shutHas(shutId(p)));
panelDisclosure.setOpen(p, false); tick();
hand(p, true);
check("a hand reopen removes the stored collapse", load(SHUT_KEY) === null && !shutHas(shutId(p)));
openState = {}; shutSet = null;
var reopened = panel("entry:e1", true);
restoreOpenOne(reopened);
check("reopening survives another reload", shown(reopened));

// In-memory open state takes precedence over an old stored collapse.
shutPut(shutId(p), true);
openState[openKey(p)] = true;
var preferred = panel("entry:e1", false); doc.appendChild(preferred);
check("the conflicting collapse is present before restore", shutHas(shutId(preferred)));
restoreOpenOne(preferred);
check("stored openState entry wins over the shut list", shown(preferred));
tick();

// Restore a stored draft through the production guard, not just restoreOpenOne.
openState = {}; shutSet = null;
var draftFolded = panel("entry:draft-folded", false); doc.appendChild(draftFolded);
shutPut(shutId(draftFolded), true);
var ctext = null, cchips = null, ccmd = null, live = false, restoring = false;
function region() { return null; }
var draftStore = { load: function (id) {
  check("the draft is loaded for this session", id === rid);
  return { open: { "k:entry:draft-folded": true, "k:entry:draft-control": true, "k:history:obsolete": true } };
} };
var draftControl = panel("entry:draft-control", false); doc.appendChild(draftControl);
restoreDraft(draftStore.load(rid));
check("a stored draft cannot reopen a hand-folded entry panel", !shown(draftFolded) && !openState["k:entry:draft-folded"]);
check("a stored draft opens an entry panel not in the shut list", shown(draftControl) && openState["k:entry:draft-control"]);
check("whole-history state is ignored without dropping descendant keys", !openState["k:history:obsolete"] && openKey(new El("details", { "data-key": "history:obsolete" })) === null);
tick();

// Current panels use stable pN; historical versions keep their entry keys.
var latest = panel("entry:e754", true, "p754"), past = panel("entry:e753:history", false);
check("latest fold identity follows pN", openKey(latest) === "k:panel:p754" && shutId(latest) === "session-a/panel:p754");
check("historical fold identity remains independent", openKey(past) === "k:entry:e753:history");
var restored = 0, accepted = false;
window.wbHistory = {
  restorePanel: function (d) { if (d !== latest) return false; restored++; panelDisclosure.setOpen(d, false); return true; },
  panelToggle: function () { return accepted; }
};
doc.appendChild(latest);restoreOpenOne(latest);
check("host restore delegates current panel identity to shared policy", restored === 1 && !shown(latest));
panelDisclosure.setOpen(latest, true);tick();
check("transient host toggle cannot overwrite shared fold state", !openState["k:panel:p754"]);
accepted = true;latest._wbPanelIntent = { open: false, user: true };panelDisclosure.setOpen(latest, false);tick();
check("accepted reader fold uses stable panel storage", shutHas("session-a/panel:p754") && openState["k:panel:p754"] === false);
window.wbHistory = null;

// LRU: touching an existing id moves it to the newest end without duplicates.
save(SHUT_KEY, null); shutSet = null;
for (var i = 0; i < SHUT_CAP; i++) shutPut("session-a/entry:lru" + i, true);
shutPut("session-a/entry:lru0", true);
shutPut("session-a/entry:lru200", true);
var expected = [];
for (var i = 2; i < SHUT_CAP; i++) expected.push("session-a/entry:lru" + i);
expected.push("session-a/entry:lru0", "session-a/entry:lru200");
check("LRU retains exactly the 200 newest ids in order", shutList().length === SHUT_CAP && JSON.stringify(shutList()) === JSON.stringify(expected));
shutSet = null;
check("the evicted id stays absent after reload", !shutHas("session-a/entry:lru1"));
check("the re-folded oldest id and newest id survive reload", shutHas("session-a/entry:lru0") && shutHas("session-a/entry:lru200"));
if (bad.length) console.log(bad.join("\n"));
`)
}

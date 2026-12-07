package wsdashboard

import (
	"context"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestSessionOverlayLayerScale(t *testing.T) {
	css := mustAsset(t, "dashboard.css")
	for _, rule := range []string{
		"--z-cards: 1; --z-panels: 40; --z-overview: 50; --z-popovers: 60; --z-modal: 70;",
		".doc-body.framed { position: relative; z-index: var(--z-cards); }",
		":root[data-shell][data-fpopover] .frames { z-index: var(--z-popovers); }",
		":root[data-shell][data-fdim] .frames { z-index: var(--z-modal); }",
		// A framed page's canvas is always see-through so a lifted frame never
		// wipes the shell header and rail beneath it (the hover card, harness
		// menu and modal-close regressions).
		".frames > iframe { position: absolute; inset: 0; width: 100%; height: 100%; border: 0; visibility: hidden; background: transparent; }",
		":root[data-frame], :root[data-frame] body, :root[data-frame] .dash { background: transparent; }",
	} {
		if !strings.Contains(css, rule) {
			t.Errorf("missing overlay layer rule: %s", rule)
		}
	}
}

// The mirrored header button must send search to the shown frame even when
// the click lands on its SVG. The frame-side receiver is covered separately.
func TestShellSearchButtonClick(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	js := strings.ReplaceAll(mustAsset(t, "dashboard.js"), "\r\n", "\n")
	search := regexp.MustCompile(`(?s)\n  function shSearch\(\) \{.*?\n  \}\n`).FindString(js)
	click := regexp.MustCompile(`(?s)    if \(shTop\) shTop.addEventListener\("click", function \(e\) \{.*?\n    \}\);`).FindString(js)
	if search == "" || click == "" {
		t.Fatal("dashboard.js holds no shell search click path")
	}
	if !strings.Contains(mustAsset(t, "tracker.js"), "openSearch: function () { window.WsCommandModalOwner?.trigger('tracker', 'open'); }") {
		t.Fatal("tracker API must route openSearch to WsCommandModalOwner")
	}
	runNode(t, "shell search click", `
var bad = [], handler, sent = [], focused = 0;
var shown = { el: { focus: function () { focused++; } } }, shOn = shown, shSettingsEntry = null;
var shTop = { addEventListener: function (kind, fn) { handler = fn; } };
var window = {WsCommandModalOwner:{trigger:function(source,mode){sent.push([source,mode]);}}};
`+search+click+`
function fire(selector) {
  var prevented = false;
  handler({ target: { closest: function (sel) { return sel === selector ? {} : null; } },
    preventDefault: function () { prevented = true; } });
  return prevented;
}
if (!fire("#tkqs") || JSON.stringify(sent) !== '[["search-button","open"]]') bad.push("search icon click did not reach the shown frame");
if (fire(".unrelated") || sent.length !== 1) bad.push("unrelated header click opened search");
shOn = null;
fire("#tkqs");
if (sent.length !== 2) bad.push("search button must delegate readiness to owner");
process.stdout.write(bad.join("\n"));
`)
}

// Session pages under the iframe shell omit standalone #tkqs from #qsslot
// (the shell owns centered #tkqs), while unframed pages keep #tkqs in #qsslot
// and mount WsTracker without the retired top-pulled searchHost or DR_SEARCH.
func TestSessionOmitsDuplicateSearchButtonAndIndexKeepsIt(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	mountFn := dashboardJSBlock(t, "\n  function tkMount() {", "\n  function tkSearch()")
	runTrackerNode(t, "tkMount qsSlot routing", `
var bad = [];
function testMount(isFramed) {
  var mountedOpts = null, headerCls = [];
  var header = { classList: { add: function (c) { headerCls.push(c); } } };
  var slot = { id: 'qsslot' }, wrap = { querySelector: function () { return { id: 'dbody' }; } };
  var framed = isFramed, tkSupport = false, tkAdapter = {}, tkApi = null;
  var doc = { querySelector: function (s) { return s === '.dwrap > .top' ? header : s === '.dwrap' ? wrap : null; }, getElementById: function () { return null; } };
  function $(id) { return id === 'qsslot' ? slot : null; }
  function drMax() { return 500; }
  function tlTracker() {}
  function syncSpinnerPhases() {}
  var window = { WsTracker: { mount: function (ad, opts) { mountedOpts = opts; return { openRegister: function () {}, closeStore: function () {} }; } } };
  `+mountFn+`
  tkMount();
  return { mountedOpts: mountedOpts, headerCls: headerCls };
}
var fr = testMount(true);
if (!fr.mountedOpts) bad.push("framed tkMount skipped WsTracker.mount");
else {
  if (fr.mountedOpts.qsSlot !== null) bad.push("framed tkMount passed qsSlot=" + fr.mountedOpts.qsSlot);
  if (fr.mountedOpts.searchHost) bad.push("framed tkMount unexpectedly set retired searchHost");
}
var standalone = testMount(false);
if (!standalone.mountedOpts) bad.push("standalone tkMount skipped WsTracker.mount");
else {
  if (!standalone.mountedOpts.qsSlot || standalone.mountedOpts.qsSlot.id !== 'qsslot') bad.push("standalone tkMount omitted qsSlot");
  if (standalone.mountedOpts.searchHost) bad.push("standalone tkMount unexpectedly set retired searchHost");
}
process.stdout.write(bad.join("\n"));
`)

	trackerMount := mustAsset(t, "tracker.js")
	if !strings.Contains(trackerMount, `id="tki-search"`) {
		t.Fatal("tracker.js must keep #tki-search symbol definition")
	}
	if strings.Contains(trackerMount, `id: 'tkqpop'`) {
		t.Fatal("tracker.js must retire legacy #tkqpop 5-cell palette")
	}
}

func TestSearchTriggerBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run Chromium acceptance")
	}
	f := startPageFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/search-trigger.browser.cjs", f.base).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("search trigger Chromium acceptance: %v", err)
	}
}

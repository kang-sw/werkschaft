package wsdashboard

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wslive"
)

// TestWorkflowModeBannerModuleDevRoot verifies dev-root asset lookup via
// generatedAssetFrom and readWithWordNav for workflow-mode-banner-classic.mjs:
// missing optional modules degrade cleanly without reaching static asset
// readers, and rebuilt modules on disk become immediately visible.
func TestWorkflowModeBannerModuleDevRoot(t *testing.T) {
	src := t.TempDir()
	for _, dir := range wsdevassets.AssetDirs {
		if err := os.MkdirAll(filepath.Join(src, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	gen := filepath.Join(src, devAssetDir, generatedAssetDir)
	if err := os.MkdirAll(gen, 0o755); err != nil {
		t.Fatal(err)
	}
	root, err := wsdevassets.Open(src)
	if err != nil {
		t.Fatal(err)
	}

	_, missingErr := generatedAssetFrom(root, workflowModeBannerModule)
	assertMissingGeneratedModule(t, workflowModeBannerModule, missingErr)

	wsdevassets.Swap(root)
	t.Cleanup(func() { wsdevassets.Revert() })

	var seen []string
	read := func(name string) ([]byte, error) {
		return readWithWordNav(func(name string) ([]byte, error) {
			seen = append(seen, name)
			return nil, fs.ErrNotExist
		})(name)
	}

	got, readErr := read(workflowModeBannerModule)
	assertMissingOptionalModuleRead(t, workflowModeBannerModule, got, readErr)
	if len(seen) != 0 {
		t.Fatalf("%s reached wrapped static reader when missing: %v", workflowModeBannerModule, seen)
	}

	const v1 = "window.WsWorkflowModeBanner = (() => ({ v: 1 }))();\n"
	if err := writeLiveAsset(t, filepath.Join(gen, workflowModeBannerModule), []byte(v1), 0o644); err != nil {
		t.Fatal(err)
	}
	if raw, err := generatedAssetFrom(root, workflowModeBannerModule); err != nil || string(raw) != v1 {
		t.Fatalf("generatedAssetFrom(root, %s) = %q, %v; want %q", workflowModeBannerModule, raw, err, v1)
	}
	if raw, err := read(workflowModeBannerModule); err != nil || string(raw) != v1 {
		t.Fatalf("readWithWordNav(%s) = %q, %v; want %q", workflowModeBannerModule, raw, err, v1)
	}
	if len(seen) != 0 {
		t.Fatalf("%s reached wrapped static reader when present: %v", workflowModeBannerModule, seen)
	}
}

// TestWorkflowModeBannerDashboardScriptOrderAndAssets pins the fixture contract
// for workflow-mode-banner-classic.mjs: dashboardScriptFiles lists it ahead of
// dashboard-leads.js, embeddedDashboardAsset handles it optionally, CSS defines
// compact tonal .wmcard rules, and any built bundle defines WsWorkflowModeBanner
// ahead of its consumer.
func TestWorkflowModeBannerDashboardScriptOrderAndAssets(t *testing.T) {
	if workflowModeBannerModule != "workflow-mode-banner-classic.mjs" {
		t.Fatalf("workflowModeBannerModule = %q, want workflow-mode-banner-classic.mjs", workflowModeBannerModule)
	}
	bannerIdx := slices.Index(dashboardScriptFiles, "workflow-mode-banner-classic.mjs")
	leadsIdx := slices.Index(dashboardScriptFiles, "dashboard-leads.js")
	if bannerIdx < 0 || leadsIdx < 0 || bannerIdx >= leadsIdx {
		t.Fatalf("dashboardScriptFiles order invalid: banner=%d leads=%d", bannerIdx, leadsIdx)
	}

	if _, err := embeddedDashboardAsset("workflow-mode-banner-classic.mjs"); err != nil {
		t.Fatalf("embeddedDashboardAsset(workflow-mode-banner-classic.mjs) = %v", err)
	}

	css := string(mustAsset(t, "dashboard-bootstrap-prompt.css"))
	for _, want := range []string{".bpcard.wmcard", ".wm-modes", ".wm-err"} {
		if !strings.Contains(css, want) {
			t.Errorf("dashboard-bootstrap-prompt.css missing %q", want)
		}
	}

	wsdevassets.Revert()
	raw, err := generatedAssetFrom(nil, "workflow-mode-banner-classic.mjs")
	if errors.Is(err, fs.ErrNotExist) && os.Getenv("WS_REQUIRE_FRONTEND_BUILD") != "1" {
		t.Skip("frontend build has not run; node frontend/build.mjs emits workflow-mode-banner-classic.mjs")
	}
	if err != nil {
		t.Fatalf("build the frontend before building the daemon: %v", err)
	}
	if !bytes.Contains(raw, []byte("WsWorkflowModeBanner =")) {
		t.Fatal("workflow-mode-banner-classic.mjs missing classic global export WsWorkflowModeBanner")
	}
	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	bundle := string(assets.data.InlineScript)
	defIdx := strings.Index(bundle, "WsWorkflowModeBanner =")
	useIdx := strings.Index(bundle, "window.WsWorkflowModeBanner")
	if defIdx < 0 || useIdx < 0 || defIdx >= useIdx {
		t.Fatalf("InlineScript order invalid: define=%d use=%d", defIdx, useIdx)
	}
}

// TestWorkflowModeBannerHeadTemplate verifies dashboard.tmpl's r-head region
// projects SessionView.WorkflowModeApplied/Effective/Stale/Fallback and
// .Compacting onto .tph-id for hosted leads and omits false/empty flags.
func TestWorkflowModeBannerHeadTemplate(t *testing.T) {
	now := testNow
	s := liveSession("wmhead", "/a", now)
	s.Hosted = true

	renderHead := func(applied, effective string, stale, fallback, compacting bool) string {
		t.Helper()
		v := buildSessionView(pageInputs{
			Session:               s,
			Snapshot:              liveSnap(now, wslive.Lead{}),
			Now:                   now,
			Lookup:                lookupOf(nil, nil),
			Compacting:            compacting,
			WorkflowModeApplied:   applied,
			WorkflowModeEffective: effective,
			WorkflowModeStale:     stale,
			WorkflowModeFallback:  fallback,
		})
		regions, err := renderSessionRegions(v, nil)
		if err != nil {
			t.Fatal(err)
		}
		return string(regions[regionHead].HTML)
	}

	staleHTML := renderHead("wsflow", "vanilla", true, true, true)
	assertContains(t, "stale compacting head", staleHTML,
		[]string{
			`data-workflow-mode-applied="wsflow"`,
			`data-workflow-mode-effective="vanilla"`,
			`data-workflow-mode-stale="1"`,
			`data-workflow-mode-fallback="1"`,
			`data-compacting="1"`,
		},
		nil)

	agreedHTML := renderHead("vanilla", "vanilla", false, false, false)
	assertContains(t, "agreed head", agreedHTML,
		[]string{
			`data-workflow-mode-applied="vanilla"`,
			`data-workflow-mode-effective="vanilla"`,
		},
		[]string{
			`data-workflow-mode-stale`,
			`data-workflow-mode-fallback`,
			`data-compacting`,
		})

	emptyHTML := renderHead("", "", false, false, false)
	assertContains(t, "empty workflow head", emptyHTML,
		nil,
		[]string{
			`data-workflow-mode-applied`,
			`data-workflow-mode-effective`,
			`data-workflow-mode-active`,
			`data-workflow-mode-override`,
			`data-workflow-mode-stale`,
			`data-workflow-mode-fallback`,
			`wm-ov-badge`,
		})

	renderOverrideHead := func(active string, override, stale, fallback bool) string {
		t.Helper()
		v := buildSessionView(pageInputs{
			Session:               s,
			Snapshot:              liveSnap(now, wslive.Lead{}),
			Now:                   now,
			Lookup:                lookupOf(nil, nil),
			WorkflowModeApplied:   active,
			WorkflowModeEffective: active,
			WorkflowModeActive:    active,
			WorkflowModeOverride:  override,
			WorkflowModeStale:     stale,
			WorkflowModeFallback:  fallback,
		})
		regions, err := renderSessionRegions(v, nil)
		if err != nil {
			t.Fatal(err)
		}
		return string(regions[regionHead].HTML)
	}

	assertContains(t, "vanilla override head badge", renderOverrideHead("vanilla", true, false, false),
		[]string{
			`data-workflow-mode-active="vanilla"`,
			`data-workflow-mode-override="1"`,
			`class="chip wm-ov-badge wm-ov-vanilla"`,
			`data-workflow-mode-override-badge="vanilla"`,
			`General purpose`,
		},
		nil)
	assertContains(t, "wsflow override head badge", renderOverrideHead("wsflow", true, false, false),
		[]string{
			`data-workflow-mode-active="wsflow"`,
			`data-workflow-mode-override="1"`,
			`class="chip wm-ov-badge wm-ov-wsflow"`,
			`data-workflow-mode-override-badge="wsflow"`,
			`Full workflow`,
		},
		nil)
	assertContains(t, "stale suppresses head override badge", renderOverrideHead("vanilla", true, true, false),
		[]string{`data-workflow-mode-override="1"`, `data-workflow-mode-stale="1"`},
		[]string{`wm-ov-badge`, `data-workflow-mode-override-badge`})
	assertContains(t, "fallback suppresses head override badge", renderOverrideHead("vanilla", true, false, true),
		[]string{`data-workflow-mode-override="1"`, `data-workflow-mode-fallback="1"`},
		[]string{`wm-ov-badge`, `data-workflow-mode-override-badge`})
	assertContains(t, "non-override suppresses head badge", renderOverrideHead("wsflow", false, false, false),
		[]string{`data-workflow-mode-active="wsflow"`},
		[]string{`data-workflow-mode-override`, `wm-ov-badge`, `data-workflow-mode-override-badge`})
}

// TestWorkflowModeBannerLeadsGlue executes assets/dashboard-leads.js in Goja
// and verifies the WsWorkflowModeBanner host contract, event-driven head sync,
// leadDraw forwarding, POST /agents/<encoded>/apply-workflow-mode routing,
// session-switch callback generation guards, and reset/boot hooks.
func TestWorkflowModeBannerLeadsGlue(t *testing.T) {
	vm := newAuthRefreshGojaVM(t)
	runGojaScript(t, vm, "wm-leads-harness", `
		var rid = "sess/1";
		var hostedPage = true;
		var handedPage = false;
		var shell = false;
		var lead = { st: null, cards: {}, answered: {}, gone: false, busy: false, again: false, key: "", approvalChanged: false };
		var leadActions = new Set();
		var liveFlag = true;
		var sessionCurrent = function () { return function () { return liveFlag; }; };
		var resetCallbacks = [];
		var onSessionReset = function (fn) { resetCallbacks.push(fn); };
		var bootCallbacks = [];
		var onSessionBoot = function (fn) { bootCallbacks.push(fn); };
		var wsT = function (key) {
			var rest = Array.prototype.slice.call(arguments, 1);
			return rest.length ? key + "(" + rest.join(",") + ")" : key;
		};
		var wsTn = function (key, n) { return key + "#" + n; };
		var gIcon = function (name) {
			var el = doc.createElement("span");
			el.setAttribute("data-icon", name);
			return el;
		};
		var posts = [];
		var railPost = function (url, body, cb) {
			posts.push({ url: url, body: body, cb: cb });
		};
		var fetches = 0;
		var tkFetch = function () { fetches++; };
		window.fetch = function () {};
		var toasts = [];
		var toast = function (msg) { toasts.push(msg); };
		var leadErr = function (status, txt) { return "ERR:" + status + ":" + txt; };
		var isPinned = true;
		var pinned = function () { return isPinned; };
		var pinCalls = 0;
		var queuePinConvo = function () { pinCalls++; };
		var composerSync = function () {};
		var fmtTimes = function () {};
		var WsRail = { handedNotice: function () { return null; } };
		var hostedHarnessAdapter = function (x) { return x; };
		var harnessPopoverDraw = function () {};
		var harnessPopoverClose = function () {};
		var harnessPopoverOpen = function () {};
		var harnessPopoverPlace = function () {};
		var harnessSwitchingIds = new Set();
		var harnessPopover = null;
		var railPopClose = function () {};
		var railPopSync = function () {};
		var leadWorking = function () { return false; };
		var rp = {};
		root.setAttribute("data-hosted", "1");
		root.setAttribute("data-can-control", "1");
		var rHead = doc.createElement("div");
		rHead.id = "r-head";
		var tph = doc.createElement("span");
		tph.className = "tph tph-id";
		tph.setAttribute("data-workflow-mode-applied", "wsflow");
		tph.setAttribute("data-workflow-mode-effective", "vanilla");
		tph.setAttribute("data-workflow-mode-stale", "1");
		rHead.appendChild(tph);
		doc.body.appendChild(rHead);
		var convo = doc.createElement("div");
		var qcbox = doc.createElement("div");
		qcbox.id = "qcbox";
		convo.appendChild(qcbox);
		doc.body.appendChild(convo);
		var $ = function (id) {
			if (id === "qcbox") return qcbox;
			if (id === "convo") return convo;
			return null;
		};
		var capturedHost = null;
		var drawCalls = [];
		var drawHeadCalls = [];
		var resetCalls = 0;
		var headCtxSeen = [];
		window.WsWorkflowModeBanner = {
			workflowModeStateFromHead: function (_doc, ctx) {
				headCtxSeen.push(ctx);
				return {
					id: ctx.rid,
					lead: true,
					can_control: ctx.canControl,
					workflow_mode_applied: tph.getAttribute("data-workflow-mode-applied") || "",
					workflow_mode_effective: tph.getAttribute("data-workflow-mode-effective") || "",
					workflow_mode_stale: tph.getAttribute("data-workflow-mode-stale") === "1"
				};
			},
			createWorkflowModeBanner: function (host) {
				capturedHost = host;
				return {
					draw: function (st) { drawCalls.push(st); },
					drawHead: function (st) { drawHeadCalls.push(st); },
					reset: function () { resetCalls++; }
				};
			}
		};
	`)
	runDashboardAssetInGoja(t, vm, "dashboard-leads.js")
	runDashboardAssetInGoja(t, vm, "dashboard-leads-quota.js")

	runGojaScript(t, vm, "wm-leads-assertions", `
		if (!capturedHost) throw new Error("WsWorkflowModeBanner.createWorkflowModeBanner was not called");
		if (drawHeadCalls.length !== 1 || !drawHeadCalls[0].workflow_mode_stale) {
			throw new Error("initial boot must sync head workflow mode state");
		}
		if (capturedHost.anchor() !== qcbox) throw new Error("anchor() must return #qcbox");
		if (capturedHost.pinned() !== true) throw new Error("pinned() did not return true");
		capturedHost.queuePin();
		if (pinCalls !== 1) throw new Error("queuePin() did not invoke queuePinConvo");

		// leadDraw forwards authoritative lead.st.
		var st1 = { id: "sess/1", lead: true, can_control: true, workflow_mode_applied: "wsflow", workflow_mode_effective: "vanilla", workflow_mode_stale: true };
		lead.st = st1;
		leadDraw();
		if (drawCalls.length !== 1 || drawCalls[0] !== st1) {
			throw new Error("leadDraw did not forward state to workflowModeBanner.draw");
		}

		// leadSwapped("head") triggers immediate drawHead without waiting for GET /agents/:id.
		tph.removeAttribute("data-workflow-mode-stale");
		leadSwapped("head");
		if (drawHeadCalls.length !== 2 || drawHeadCalls[1].workflow_mode_stale !== false) {
			throw new Error("leadSwapped(head) did not trigger immediate head sync");
		}

		// Closed/worker lead.st keeps banner suppressed on subsequent head swaps.
		lead.st = { id: "sess/1", lead: true, status: "closed", can_control: true };
		tph.setAttribute("data-workflow-mode-stale", "1");
		leadSwapped("head");
		if (drawCalls.length !== 2 || drawCalls[1].status !== "closed") {
			throw new Error("closed lead must forward closed state rather than head override");
		}
		lead.st = st1;

		// host.post targets /agents/<encoded>/apply-workflow-mode and normalizes reply.
		var replies = [];
		capturedHost.post({ expected_mode: "vanilla" }, function (status, val, txt) {
			replies.push({ status: status, val: val, txt: txt });
		});
		if (posts.length !== 1 || posts[0].url !== "/agents/sess%2F1/apply-workflow-mode") {
			throw new Error("unexpected apply-workflow-mode post: " + JSON.stringify(posts));
		}
		posts[0].cb(200, { ok: true, status: "queued", from_mode: "wsflow", to_mode: "vanilla" }, "");
		if (replies.length !== 1 || replies[0].val.status !== "queued") {
			throw new Error("post callback did not forward queued response");
		}

		// Session reset increments generation guard, resets controller, and drops late POST callbacks.
		var lateCalled = false;
		var guardBeforeReset = capturedHost.current();
		capturedHost.post({ expected_mode: "vanilla" }, function () { lateCalled = true; });
		resetCallbacks.forEach(function (fn) { fn(); });
		if (resetCalls !== 1) throw new Error("onSessionReset did not reset workflowModeBanner");
		if (guardBeforeReset()) throw new Error("current() guard must become false after reset");
		posts[1].cb(200, { ok: true, status: "queued" }, "");
		if (lateCalled) throw new Error("late POST callback must be dropped after session reset");

		// onSessionBoot re-syncs head for the newly swapped session.
		rid = "sess/2";
		var headBeforeBoot = drawHeadCalls.length;
		bootCallbacks.forEach(function (fn) { fn(); });
		if (drawHeadCalls.length !== headBeforeBoot + 1 || drawHeadCalls[drawHeadCalls.length - 1].id !== "sess/2") {
			throw new Error("onSessionBoot did not sync head for swapped session");
		}
	`)
}

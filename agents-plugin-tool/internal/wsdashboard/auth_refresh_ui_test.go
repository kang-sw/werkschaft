package wsdashboard

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dop251/goja"
	"github.com/evanw/esbuild/pkg/api"
	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wslive"
)

// TestAuthRefreshModuleDevRoot verifies dev-root asset lookup via
// generatedAssetFrom and readWithWordNav for auth-refresh-classic.mjs: missing
// optional modules behave cleanly without reaching static asset readers, and
// rebuilt modules on disk become immediately visible.
func TestAuthRefreshModuleDevRoot(t *testing.T) {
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

	_, missingErr := generatedAssetFrom(root, authRefreshModule)
	assertMissingGeneratedModule(t, authRefreshModule, missingErr)

	wsdevassets.Swap(root)
	t.Cleanup(func() { wsdevassets.Revert() })

	var seen []string
	read := func(name string) ([]byte, error) {
		return readWithWordNav(func(name string) ([]byte, error) {
			seen = append(seen, name)
			return nil, fs.ErrNotExist
		})(name)
	}

	got, readErr := read(authRefreshModule)
	assertMissingOptionalModuleRead(t, authRefreshModule, got, readErr)
	if len(seen) != 0 {
		t.Fatalf("%s reached wrapped static reader when missing: %v", authRefreshModule, seen)
	}

	const v1 = "window.WsAuthRefresh = (() => ({ v: 1 }))();\n"
	if err := writeLiveAsset(t, filepath.Join(gen, authRefreshModule), []byte(v1), 0o644); err != nil {
		t.Fatal(err)
	}
	if raw, err := generatedAssetFrom(root, authRefreshModule); err != nil || string(raw) != v1 {
		t.Fatalf("generatedAssetFrom(root, %s) = %q, %v; want %q", authRefreshModule, raw, err, v1)
	}
	if raw, err := read(authRefreshModule); err != nil || string(raw) != v1 {
		t.Fatalf("readWithWordNav(%s) = %q, %v; want %q", authRefreshModule, raw, err, v1)
	}
	if len(seen) != 0 {
		t.Fatalf("%s reached wrapped static reader when present: %v", authRefreshModule, seen)
	}
}

// TestAuthRefreshDashboardScriptOrderAndAssets pins the fixture contract for
// auth-refresh-classic.mjs: dashboardScriptFiles lists the literal module name
// ahead of dashboard-leads.js, embeddedDashboardAsset handles it optionally,
// CSS defines card and badge rules, and any built bundle defines WsAuthRefresh
// ahead of its consumer.
func TestAuthRefreshDashboardScriptOrderAndAssets(t *testing.T) {
	if authRefreshModule != "auth-refresh-classic.mjs" {
		t.Fatalf("authRefreshModule = %q, want auth-refresh-classic.mjs", authRefreshModule)
	}
	authIdx := slices.Index(dashboardScriptFiles, "auth-refresh-classic.mjs")
	leadsIdx := slices.Index(dashboardScriptFiles, "dashboard-leads.js")
	if authIdx < 0 || leadsIdx < 0 || authIdx >= leadsIdx {
		t.Fatalf("dashboardScriptFiles order invalid: auth=%d leads=%d", authIdx, leadsIdx)
	}

	if _, err := embeddedDashboardAsset("auth-refresh-classic.mjs"); err != nil {
		t.Fatalf("embeddedDashboardAsset(auth-refresh-classic.mjs) = %v", err)
	}

	css := string(mustAsset(t, "dashboard-rail-leads.css")) + string(mustAsset(t, "dashboard-rail-leads-compact.css"))
	for _, want := range []string{".arcard", ".chip-auth"} {
		if !strings.Contains(css, want) {
			t.Errorf("dashboard-rail-leads.css missing %q", want)
		}
	}

	wsdevassets.Revert()
	raw, err := generatedAssetFrom(nil, "auth-refresh-classic.mjs")
	if errors.Is(err, fs.ErrNotExist) && os.Getenv("WS_REQUIRE_FRONTEND_BUILD") != "1" {
		t.Skip("frontend build has not run; node frontend/build.mjs emits auth-refresh-classic.mjs")
	}
	if err != nil {
		t.Fatalf("build the frontend before building the daemon: %v", err)
	}
	if !bytes.Contains(raw, []byte("WsAuthRefresh =")) {
		t.Fatal("auth-refresh-classic.mjs missing classic global export WsAuthRefresh")
	}
	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	bundle := string(assets.data.InlineScript)
	defIdx := strings.Index(bundle, "WsAuthRefresh =")
	useIdx := strings.Index(bundle, "window.WsAuthRefresh")
	if defIdx < 0 || useIdx < 0 || defIdx >= useIdx {
		t.Fatalf("InlineScript order invalid: define=%d use=%d", defIdx, useIdx)
	}
}

// TestAuthRefreshHeadBadgeAndTemplate verifies dashboard.tmpl's r-head region
// renders NoticeLogin as a clickable button[data-auth-badge] while keeping
// other failures as non-clickable spans, and reflects credential flags.
func TestAuthRefreshHeadBadgeAndTemplate(t *testing.T) {
	now := testNow
	s := liveSession("authhead", "/a", now)
	s.Hosted = true

	renderHead := func(failure *wslive.Notice, stale, queued bool) string {
		t.Helper()
		snap := liveSnap(now, wslive.Lead{})
		snap.Host = &wslive.Host{Failure: failure}
		v := buildSessionView(pageInputs{
			Session:           s,
			Snapshot:          snap,
			Now:               now,
			Lookup:            lookupOf(nil, nil),
			CredentialStale:   stale,
			AuthRefreshQueued: queued,
		})
		regions, err := renderSessionRegions(v, nil)
		if err != nil {
			t.Fatal(err)
		}
		return string(regions[regionHead].HTML)
	}

	loginHTML := renderHead(&wslive.Notice{Kind: wslive.NoticeLogin, Text: "OAuth expired"}, true, false)
	assertContains(t, "login head badge", loginHTML,
		[]string{
			`<button type="button" class="chip fail chip-auth" data-auth-badge title="OAuth expired">`,
			`data-credential-stale="1"`,
		},
		[]string{`<span class="chip fail"`, `data-auth-refresh-queued`})

	quotaHTML := renderHead(&wslive.Notice{Kind: wslive.NoticeUsageLimit, Text: "Quota hit"}, false, true)
	assertContains(t, "non-login head badge", quotaHTML,
		[]string{`<span class="chip fail" title="Quota hit">`, `data-auth-refresh-queued="1"`},
		[]string{`data-auth-badge`, `chip-auth`, `data-credential-stale`})
}

// TestAuthRefreshLeadsGlue executes assets/dashboard-leads.js in Goja and
// exercises the full WsAuthRefresh host contract, host.wsTn forwarding, badge
// click handling, settings fallback through window.wsOpenSettings, and reset.
func TestAuthRefreshLeadsGlue(t *testing.T) {
	vm := newAuthRefreshGojaVM(t)
	runGojaScript(t, vm, "leads-harness", `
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
		var wsTCalls = [];
		var wsT = function (key) {
			var rest = Array.prototype.slice.call(arguments, 1);
			wsTCalls.push([key].concat(rest));
			return rest.length ? key + "(" + rest.join(",") + ")" : key;
		};
		var wsTnCalls = [];
		var wsTn = function (key, n) {
			wsTnCalls.push([key, n]);
			return key + "#" + n;
		};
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
		var fetchReqs = [];
		var tkFetch = function (url, opts, cb) { fetches++; fetchReqs.push({ url: url, cb: cb }); };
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
		var ctlDrawCalls = [];
		var ctlRevealResult = true;
		var ctlRevealCalls = 0;
		var ctlResetCalls = 0;
		window.WsAuthRefresh = {
			createAuthRefresh: function (host) {
				capturedHost = host;
				return {
					draw: function (st) { ctlDrawCalls.push(st); },
					reveal: function () { ctlRevealCalls++; return ctlRevealResult; },
					reset: function () { ctlResetCalls++; }
				};
			}
		};
		var openedSettings = [];
		window.wsOpenSettings = function (href) { openedSettings.push(href); };
	`)
	runDashboardAssetInGoja(t, vm, "dashboard-leads.js")
	runDashboardAssetInGoja(t, vm, "dashboard-leads-quota.js")

	runGojaScript(t, vm, "leads-assertions", `
		var initialState = { id: "sess/1", lead: true, backend: "codex", credential_stale: true };
		lead.st = initialState;
		leadDraw();
		if (!capturedHost) throw new Error("WsAuthRefresh.createAuthRefresh was not called");
		if (ctlDrawCalls.length !== 1 || ctlDrawCalls[0] !== initialState) {
			throw new Error("expected leadDraw to forward state to authRefresh.draw");
		}
		if (capturedHost.anchor() !== qcbox) throw new Error("anchor() must return #qcbox");
		if (capturedHost.t("k", "a", "b") !== "k(a,b)") throw new Error("t() did not forward args");
		if (capturedHost.wsTn("js.auth.bg_note", 3) !== "js.auth.bg_note#3") {
			throw new Error("host.wsTn did not forward to wsTn");
		}
		if (wsTnCalls.length !== 1 || wsTnCalls[0][0] !== "js.auth.bg_note" || wsTnCalls[0][1] !== 3) {
			throw new Error("unexpected wsTnCalls: " + JSON.stringify(wsTnCalls));
		}
		if (capturedHost.icon("reload").getAttribute("data-icon") !== "reload") {
			throw new Error("host.icon did not delegate to gIcon");
		}
		if (capturedHost.pinned() !== true) throw new Error("host.pinned did not return true");
		capturedHost.queuePin();
		if (pinCalls !== 1) throw new Error("host.queuePin did not call queuePinConvo");

		// host.post posts to /agents/<encoded>/auth-refresh and normalizes replies.
		var postReplies = [];
		capturedHost.post({ mode: "now", confirmed_background_tasks: 0 }, function (st, v, txt) {
			postReplies.push({ st: st, v: v, txt: txt });
		});
		if (posts.length !== 1 || posts[0].url !== "/agents/sess%2F1/auth-refresh") {
			throw new Error("unexpected auth-refresh post: " + JSON.stringify(posts));
		}
		posts[0].cb(200, "not-an-object", undefined);
		if (postReplies[0].v !== null || postReplies[0].txt !== "") {
			throw new Error("expected non-object payload normalized to null and empty txt");
		}
		var nextState = { id: "sess/1", lead: true, backend: "codex", credential_stale: false };
		capturedHost.apply(nextState);
		if (lead.st !== nextState || ctlDrawCalls.length !== 2 || ctlDrawCalls[1] !== nextState) {
			throw new Error("host.apply did not update lead.st and redraw");
		}
		capturedHost.refresh();
		if (fetches !== 1) throw new Error("host.refresh did not call leadFetch");
		capturedHost.error(409, "conflict");
		if (toasts.length !== 1 || toasts[0] !== "ERR:409:conflict") {
			throw new Error("host.error did not toast leadErr");
		}

		// host.current() detects both sessionCurrent() false and rid changes.
		var guard = capturedHost.current();
		if (!guard()) throw new Error("current guard should start true");
		liveFlag = false;
		if (guard()) throw new Error("current guard must fail when sessionCurrent becomes false");
		liveFlag = true;
		var guard2 = capturedHost.current();
		rid = "sess/2";
		if (guard2()) throw new Error("current guard must fail after rid change");
		rid = "sess/1";

		// Badge click in unframed mode: reveal() true suppresses settings open.
		var badge = doc.createElement("button");
		badge.setAttribute("data-auth-badge", "");
		doc.body.appendChild(badge);
		var ev1 = doc.dispatchEvent({ type: "click", target: badge, defaultPrevented: false, preventDefault: function () { this.defaultPrevented = true; } });
		if (!ev1.defaultPrevented || ctlRevealCalls !== 1 || openedSettings.length !== 0) {
			throw new Error("reveal()=true badge click should preventDefault without opening settings");
		}

		// When shell is true, dashboard-leads.js ignores badge clicks (shell handles mirror).
		shell = true;
		var evShell = doc.dispatchEvent({ type: "click", target: badge, defaultPrevented: false, preventDefault: function () { this.defaultPrevented = true; } });
		if (evShell.defaultPrevented || ctlRevealCalls !== 1) {
			throw new Error("shell=true should ignore direct badge clicks in dashboard-leads.js");
		}
		shell = false;

		// When reveal() returns false, falls back to window.wsOpenSettings with encoded provider.
		ctlRevealResult = false;
		lead.st = { id: "sess/1", backend: "pi-rpc" };
		doc.dispatchEvent({ type: "click", target: badge, defaultPrevented: false, preventDefault: function () {} });
		if (openedSettings.length !== 1 || openedSettings[0] !== "/settings?section=account&provider=pi-rpc") {
			throw new Error("unexpected settings fallback URL: " + JSON.stringify(openedSettings));
		}

		// When window.wsOpenSettings is absent, falls back to location.href.
		delete window.wsOpenSettings;
		lead.st = { id: "sess/1", backend: "" };
		doc.dispatchEvent({ type: "click", target: badge, defaultPrevented: false, preventDefault: function () {} });
		if (location.href !== "/settings?section=account") {
			throw new Error("location.href fallback failed: " + location.href);
		}

		// Session reset resets authRefresh controller.
		resetCallbacks.forEach(function (fn) { fn(); });
		if (ctlResetCalls !== 1) throw new Error("onSessionReset did not reset authRefresh");

		// Fresh auth-refresh 200 bumps leadEpoch and invalidates an older in-flight leadFetch GET.
		fetches = 0;
		fetchReqs.length = 0;
		posts.length = 0;
		toasts.length = 0;
		liveFlag = true;
		rid = "sess/1";
		lead.busy = false;
		lead.again = false;
		var cardBase = { id: "sess/1", lead: true, backend: "codex", status: "running", credential_stale: true, model: "gpt-5" };
		lead.st = cardBase;
		leadFetch();
		if (fetchReqs.length !== 1 || !lead.busy) throw new Error("expected in-flight leadFetch GET");
		var cardPending = true;
		capturedHost.post({ mode: "queue", confirmed_background_tasks: 0 }, function (st, v) {
			cardPending = false;
			if (st === 200 && v && v.id) capturedHost.apply(v);
		});
		var authAccepted = { id: "sess/1", lead: true, backend: "codex", status: "running", credential_stale: true, auth_refresh_queued: true, model: "gpt-5" };
		posts[0].cb(200, authAccepted, "");
		if (cardPending || lead.st !== authAccepted) {
			throw new Error("fresh auth-refresh response must clear pending and apply state");
		}
		// Older GET now settles with pre-auth snapshot: leadEpoch mismatch drops it and schedules refetch.
		fetchReqs[0].cb(200, { id: "sess/1", lead: true, backend: "codex", status: "running", credential_stale: true, auth_refresh_queued: false, model: "gpt-5" });
		if (lead.st !== authAccepted || fetchReqs.length !== 2) {
			throw new Error("stale in-flight GET must be invalidated by leadEpoch and refetch");
		}
		fetchReqs[1].cb(200, authAccepted);

		// Delayed /auth-refresh queue 200 after fresh leadFetch settlement must not overwrite newer lead.st or model.
		var queuedStart = { id: "sess/1", lead: true, backend: "codex", status: "running", credential_stale: true, model: "sonnet" };
		lead.st = queuedStart;
		cardPending = true;
		capturedHost.post({ mode: "queue", confirmed_background_tasks: 0 }, function (st, v) {
			cardPending = false;
			if (st === 200 && v && v.id) capturedHost.apply(v);
		});
		leadFetch();
		var newerFetched = { id: "sess/1", lead: true, backend: "codex", status: "idle", credential_stale: false, auth_refresh_queued: false, model: "opus" };
		fetchReqs[fetchReqs.length - 1].cb(200, newerFetched);
		if (lead.st !== newerFetched || lead.busy) {
			throw new Error("expected newer leadFetch state to settle first");
		}
		var fetchCountBeforeLate = fetchReqs.length;
		var lateQueuePayload = { id: "sess/1", lead: true, backend: "codex", status: "running", credential_stale: true, auth_refresh_queued: true, model: "sonnet" };
		posts[1].cb(200, lateQueuePayload, "");
		if (cardPending) throw new Error("delayed auth response must clear pending");
		if (lead.st !== newerFetched || lead.st.model !== "opus") {
			throw new Error("delayed auth response overwrote newer lead.st/model");
		}
		if (fetchReqs.length !== fetchCountBeforeLate + 1) {
			throw new Error("delayed auth response after newer state must refetch authoritative state");
		}
		if (toasts.length !== 0) throw new Error("delayed auth supersession must not toast error");
		fetchReqs[fetchReqs.length - 1].cb(200, newerFetched);

		// Delayed /auth-refresh 200 after leadEpoch change (e.g. model switch) avoids apply and refetches.
		var preModelSt = { id: "sess/1", lead: true, backend: "codex", status: "idle", credential_stale: true, model: "sonnet" };
		lead.st = preModelSt;
		cardPending = true;
		capturedHost.post({ mode: "now", confirmed_background_tasks: 0 }, function (st, v) {
			cardPending = false;
			if (st === 200 && v && v.id) capturedHost.apply(v);
		});
		leadEpoch++;
		fetchCountBeforeLate = fetchReqs.length;
		posts[2].cb(200, { id: "sess/1", lead: true, backend: "codex", status: "idle", credential_stale: false, model: "sonnet" }, "");
		if (cardPending || lead.st !== preModelSt || fetchReqs.length !== fetchCountBeforeLate + 1) {
			throw new Error("leadEpoch change must suppress late auth payload, clear pending, and refetch");
		}
		fetchReqs[fetchReqs.length - 1].cb(200, preModelSt);

		// Session switch/reset prevents late auth response from leaking snapshot or refetching new session.
		lead.st = { id: "sess/1", lead: true, backend: "codex", credential_stale: true };
		var leakedDone = false;
		capturedHost.post({ mode: "queue", confirmed_background_tasks: 0 }, function (st, v) {
			leakedDone = true;
			if (st === 200 && v && v.id) capturedHost.apply(v);
		});
		resetCallbacks.forEach(function (fn) { fn(); });
		rid = "sess/2";
		var otherSessSt = { id: "sess/2", lead: true, backend: "claude", credential_stale: false };
		lead.st = otherSessSt;
		fetchCountBeforeLate = fetchReqs.length;
		posts[3].cb(200, { id: "sess/1", lead: true, backend: "codex", auth_refresh_queued: true }, "");
		if (leakedDone || lead.st !== otherSessSt || fetchReqs.length !== fetchCountBeforeLate) {
			throw new Error("session reset must drop late auth response without leaking or refetching");
		}
	`)
}

// TestAuthRefreshLeadMenu executes assets/dashboard-lead-menu.js in Goja and
// verifies authStale eligibility, mcp_broken precedence, label selection, and
// bgTasks confirmation + async state re-validation.
func TestAuthRefreshLeadMenu(t *testing.T) {
	vm := newAuthRefreshGojaVM(t)
	runGojaScript(t, vm, "lead-menu-harness", `
		var rid = "lead-1";
		var hostedPage = true;
		var handedPage = false;
		var lead = { st: null };
		var leadEpoch = 0;
		var liveFlag = true;
		var sessionCurrent = function () { return function () { return liveFlag; }; };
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
		var rpBtn = function (cls, txt) {
			var b = doc.createElement("button");
			b.className = cls || "";
			if (txt) b.textContent = txt;
			return b;
		};
		var mk = function (tag, cls, txt) {
			var el = doc.createElement(tag);
			if (cls) el.className = cls;
			if (txt !== undefined && txt !== null) el.textContent = String(txt);
			return el;
		};
		var lmenuHide = function () {};
		var rpIds = 0;
		var rpId = function () { return "rpop-" + (++rpIds); };
		var rpPop = function () { return doc.createElement("div"); };
		var railPopBtn = function () { return openerBtn; };
		var railArchiveTarget = function (id, st, inRow) {
			var child = !!(st && st.is_child);
			return { dm: { rid: id, section: st && st.hidden ? "arch" : "active", hosted: !!(st && st.lead), child: child }, name: (st && (st.label || st.id)) || id, child: child, reason: child ? "js.rail.archive.child" : "", busy: false };
		};
		var railPopClose = function () {};
		var railPopPlace = function () {};
		var openerBtn = doc.createElement("button");
		doc.body.appendChild(openerBtn);
		var rp = { P: null, kind: "" };
		var rpLive = function () { return true; };
		var leadGone = function (st) { return !st || st.status === "closed" || st.status === "handed_off"; };
		var leadDraw = function () { if (typeof menu !== "undefined" && menu && menu.draw) menu.draw(); };
		var leadFetchCalls = 0;
		var leadFetch = function () { leadFetchCalls++; };
		var leadChoices = function () {};
		var leadRows = function () {
			return {
				model: {}, effort: {},
				picker: { close: function () {}, dispose: function () {}, refresh: function () {}, open: function () {} },
				set: function () {}, disable: function () {},
				own: function () {}, inline: function () {}
			};
		};
		var permLevels = function () { return []; };
		var permWithAuto = function (_h, l) { return l; };
		var permAutoOK = function () { return true; };
		var permCur = function () { return ""; };
		var permSeg = function () { return { el: doc.createElement("div"), set: function () {} }; };
		var permState = function () {};
		var permMap = function () {};
		var permFullDrop = function () {};
		var permFullAsk = function () {};
		var leadModes = function () { return []; };
		var dashboardControlSupported = function () { return false; };
		var subagentClosing = {};
		var leadErr = function (st, s) { return "ERR:" + st + ":" + s; };
		var archErr = leadErr;
		var toast = function () {};
		var railMarks = function () {};
		var tkFetchReqs = [];
		var tkFetch = function (url, opts, cb) { tkFetchReqs.push({ url: url, cb: cb }); };
		var posts = [];
		var railPost = function (url, body, cb) { posts.push({ url: url, body: body, cb: cb }); };
		var confirmQueue = [];
		var confirmPrompts = [];
		window.wsConfirm = function (msg) {
			confirmPrompts.push(msg);
			return new Promise(function (resolve) {
				confirmQueue.push(resolve);
			});
		};
	`)
	runDashboardAssetInGoja(t, vm, "dashboard-lead-menu.js")

	runGojaScript(t, vm, "lead-menu-assertions", `
		var menu = rpSessMake(false);
		function findRestartBtn() {
			var btns = menu.el.querySelectorAll("button.spact");
			for (var i = 0; i < btns.length; i++) {
				var ic = btns[i].querySelector("[data-icon='reload']");
				if (ic) return btns[i];
			}
			return null;
		}
		var restartBtn = findRestartBtn();
		if (!restartBtn) throw new Error("restart button not found in menu");
		var restartNote = restartBtn.querySelector(".gs");

		// Ineligible sessions hide restart when mcp_broken is empty.
		var ineligible = [
			{ id: "lead-1", lead: true, is_child: false, can_control: true, backend: "werk", credential_stale: true },
			{ id: "lead-1", lead: true, is_child: false, can_control: true, backend: "unknown", credential_stale: true },
			{ id: "lead-1", lead: false, is_child: false, can_control: true, backend: "claude", credential_stale: true },
			{ id: "lead-1", lead: true, is_child: true, can_control: true, backend: "claude", credential_stale: true },
			{ id: "lead-1", lead: true, is_child: false, can_control: true, backend: "claude", credential_stale: false }
		];
		for (var i = 0; i < ineligible.length; i++) {
			lead.st = ineligible[i];
			menu.draw();
			if (!restartBtn.hidden) throw new Error("restart button should be hidden for case " + i);
		}

		// Eligible backends (including whitespace-trimmed) show restart & auth notes,
		// taking precedence over mcp_broken.
		lead.st = { id: "lead-1", lead: true, is_child: false, can_control: true, backend: " codex ", credential_stale: true, mcp_broken: ["git"] };
		menu.draw();
		if (restartBtn.hidden || restartNote.textContent !== "js.lead.restart.auth_note") {
			throw new Error("expected auth_note precedence, got hidden=" + restartBtn.hidden + " note=" + restartNote.textContent);
		}

		lead.st = { id: "lead-1", lead: true, is_child: false, can_control: true, backend: "agy", status: "running", failure: { kind: "login", text: "bad" } };
		menu.draw();
		if (restartBtn.hidden || restartNote.textContent !== "js.lead.restart.auth_busy") {
			throw new Error("expected auth_busy note, got " + restartNote.textContent);
		}

		lead.st = { id: "lead-1", lead: true, is_child: false, can_control: true, backend: "pi-rpc", auth_refresh_queued: true, status: "running" };
		menu.draw();
		if (restartNote.textContent !== "js.lead.restart.auth_queued") {
			throw new Error("expected auth_queued note, got " + restartNote.textContent);
		}

		// Idle + bg=0 posts auth-refresh {mode:"now", confirmed_background_tasks:0} immediately.
		lead.st = { id: "lead-1", lead: true, is_child: false, can_control: true, backend: "claude", credential_stale: true, background_tasks: 0, status: "idle" };
		menu.draw();
		restartBtn.dispatchEvent({ type: "click", target: restartBtn });
		if (confirmPrompts.length !== 0 || posts.length !== 1) {
			throw new Error("idle bg=0 should post directly without confirm");
		}
		if (posts[0].url !== "/agents/lead-1/auth-refresh" || posts[0].body.mode !== "now" || posts[0].body.confirmed_background_tasks !== 0) {
			throw new Error("unexpected immediate post: " + JSON.stringify(posts[0]));
		}
		posts[0].cb(200, lead.st, "");

		// Busy + bg=2 posts auth-refresh {mode:"queue", confirmed_background_tasks:0} without confirm.
		lead.st = { id: "lead-1", lead: true, is_child: false, can_control: true, backend: "claude", credential_stale: true, background_tasks: 2, status: "running" };
		menu.draw();
		restartBtn.dispatchEvent({ type: "click", target: restartBtn });
		if (confirmPrompts.length !== 0 || posts.length !== 2) {
			throw new Error("busy should queue directly without confirm");
		}
		if (posts[1].body.mode !== "queue" || posts[1].body.confirmed_background_tasks !== 0) {
			throw new Error("unexpected queued post: " + JSON.stringify(posts[1]));
		}
		posts[1].cb(200, lead.st, "");

		// Idle + bg=2 prompts wsConfirm; cancel drops POST, confirm posts now/2.
		lead.st = { id: "lead-1", lead: true, is_child: false, can_control: true, backend: "claude", credential_stale: true, background_tasks: 2, status: "idle" };
		menu.draw();
		restartBtn.dispatchEvent({ type: "click", target: restartBtn });
		if (confirmPrompts.length !== 1 || confirmPrompts[0] !== "js.lead.restart.confirm#2" || posts.length !== 2) {
			throw new Error("expected wsConfirm prompt before posting");
		}
		confirmQueue.shift()(false);
	`)

	// Microtasks drain at boundary between RunString calls; verify cancel then confirm + state flip.
	runGojaScript(t, vm, "lead-menu-confirm-followups", `
		if (posts.length !== 2) throw new Error("cancelled confirm must not post");

		// Confirm while still idle: posts mode=now, confirmed_background_tasks=2.
		restartBtn.dispatchEvent({ type: "click", target: restartBtn });
		confirmQueue.shift()(true);
	`)
	runGojaScript(t, vm, "lead-menu-confirm-idle-check", `
		if (posts.length !== 3 || posts[2].body.mode !== "now" || posts[2].body.confirmed_background_tasks !== 2) {
			throw new Error("unexpected confirmed idle post: " + JSON.stringify(posts[2]));
		}
		posts[2].cb(200, lead.st, "");

		// Confirm after session turns busy while prompt was open -> switches to queue/0!
		restartBtn.dispatchEvent({ type: "click", target: restartBtn });
		lead.st = { id: "lead-1", lead: true, is_child: false, can_control: true, backend: "claude", credential_stale: true, background_tasks: 2, status: "running" };
		confirmQueue.shift()(true);
	`)
	runGojaScript(t, vm, "lead-menu-confirm-busy-flip-check", `
		if (posts.length !== 4 || posts[3].body.mode !== "queue" || posts[3].body.confirmed_background_tasks !== 0) {
			throw new Error("expected busy flip to queue: " + JSON.stringify(posts[3]));
		}
		posts[3].cb(200, lead.st, "");

		// Confirm after background_tasks grew above confirmed count -> aborts safely.
		lead.st = { id: "lead-1", lead: true, is_child: false, can_control: true, backend: "claude", credential_stale: true, background_tasks: 2, status: "idle" };
		menu.draw();
		restartBtn.dispatchEvent({ type: "click", target: restartBtn });
		lead.st = { id: "lead-1", lead: true, is_child: false, can_control: true, backend: "claude", credential_stale: true, background_tasks: 3, status: "idle" };
		confirmQueue.shift()(true);
	`)
	runGojaScript(t, vm, "lead-menu-confirm-bggrow-check", `
		if (posts.length !== 4) throw new Error("growing bgTasks must abort auth-refresh post");

		// Non-auth mcp_broken uses /restart rather than /auth-refresh.
		lead.st = { id: "lead-1", lead: true, is_child: false, can_control: true, backend: "claude", credential_stale: false, mcp_broken: ["git"], background_tasks: 0 };
		menu.draw();
		if (restartNote.textContent !== "js.lead.restart.note(git)") {
			throw new Error("expected mcp_broken restart note, got " + restartNote.textContent);
		}
		restartBtn.dispatchEvent({ type: "click", target: restartBtn });
		if (posts.length !== 5 || posts[4].url !== "/agents/lead-1/restart") {
			throw new Error("expected /restart post, got " + JSON.stringify(posts[4]));
		}
		posts[4].cb(200, lead.st, "");

		// Solo menu: fresh accepted auth-refresh bumps leadEpoch and updates lead.st.
		lead.st = { id: "lead-1", lead: true, is_child: false, can_control: true, backend: "claude", credential_stale: true, background_tasks: 0, status: "running", model: "sonnet" };
		menu.draw();
		var epochBefore = leadEpoch;
		restartBtn.dispatchEvent({ type: "click", target: restartBtn });
		if (posts.length !== 6 || posts[5].url !== "/agents/lead-1/auth-refresh" || !menu.busy) {
			throw new Error("expected solo auth-refresh post and busy=true");
		}
		var soloFresh = { id: "lead-1", lead: true, is_child: false, can_control: true, backend: "claude", credential_stale: false, auth_refresh_queued: true, background_tasks: 0, status: "running", model: "sonnet" };
		posts[5].cb(200, soloFresh, "");
		if (menu.busy || lead.st !== soloFresh || leadEpoch !== epochBefore + 1) {
			throw new Error("fresh solo auth-refresh must clear busy, apply state, and bump leadEpoch");
		}

		// Solo menu: delayed /auth-refresh queue 200 after newer lead.st settled first.
		lead.st = { id: "lead-1", lead: true, is_child: false, can_control: true, backend: "claude", credential_stale: true, background_tasks: 0, status: "running", model: "sonnet" };
		menu.draw();
		restartBtn.dispatchEvent({ type: "click", target: restartBtn });
		if (posts.length !== 7 || !menu.busy) throw new Error("expected solo queued auth post");
		var soloNewer = { id: "lead-1", lead: true, is_child: false, can_control: true, backend: "claude", credential_stale: false, auth_refresh_queued: false, background_tasks: 0, status: "idle", model: "opus" };
		lead.st = soloNewer;
		var fetchesBefore = leadFetchCalls;
		var epochAtStale = leadEpoch;
		posts[6].cb(200, { id: "lead-1", lead: true, is_child: false, can_control: true, backend: "claude", credential_stale: true, auth_refresh_queued: true, status: "running", model: "sonnet" }, "");
		if (menu.busy || lead.st !== soloNewer || lead.st.model !== "opus" || leadFetchCalls !== fetchesBefore + 1 || leadEpoch !== epochAtStale) {
			throw new Error("delayed solo auth response must not overwrite newer lead.st/model and must refetch");
		}

		// Solo menu: delayed /auth-refresh 200 after leadEpoch change (model change in flight).
		lead.st = { id: "lead-1", lead: true, is_child: false, can_control: true, backend: "claude", credential_stale: true, background_tasks: 0, status: "running" };
		menu.draw();
		restartBtn.dispatchEvent({ type: "click", target: restartBtn });
		leadEpoch++;
		fetchesBefore = leadFetchCalls;
		posts[7].cb(200, { id: "lead-1", lead: true, is_child: false, can_control: true, backend: "claude", auth_refresh_queued: true, status: "running" }, "");
		if (menu.busy || lead.st.auth_refresh_queued || leadFetchCalls !== fetchesBefore + 1) {
			throw new Error("leadEpoch change in solo menu must suppress late auth payload and refetch");
		}

		// Solo menu: session switch before delayed /auth-refresh 200 never overwrites or refetches new session.
		lead.st = { id: "lead-1", lead: true, is_child: false, can_control: true, backend: "claude", credential_stale: true, background_tasks: 0, status: "running" };
		menu.draw();
		restartBtn.dispatchEvent({ type: "click", target: restartBtn });
		liveFlag = false;
		rid = "lead-2";
		var otherLeadSt = { id: "lead-2", lead: true, is_child: false, can_control: true, backend: "codex", credential_stale: false };
		lead.st = otherLeadSt;
		fetchesBefore = leadFetchCalls;
		posts[8].cb(200, { id: "lead-1", lead: true, is_child: false, can_control: true, backend: "claude", auth_refresh_queued: true }, "");
		if (menu.busy || lead.st !== otherLeadSt || leadFetchCalls !== fetchesBefore) {
			throw new Error("session switch must prevent solo menu late auth response from leaking");
		}
		liveFlag = true;
		rid = "lead-1";

		// inRow menu: delayed auth-refresh 200 after newer P.st (different row) and after newer lead.st (same viewed row).
		var rowMenu = rpSessMake(true);
		var rowRestartBtn = null;
		var rowBtns = rowMenu.life.querySelectorAll("button.spact");
		for (var rb = 0; rb < rowBtns.length; rb++) {
			if (rowBtns[rb].querySelector("[data-icon='reload']")) { rowRestartBtn = rowBtns[rb]; break; }
		}
		if (!rowRestartBtn) throw new Error("inRow restart button not found");

		rowMenu.open("row-other");
		var rowStartSt = { id: "row-other", lead: true, is_child: false, can_control: true, backend: "codex", credential_stale: true, background_tasks: 0, status: "running", model: "sonnet" };
		tkFetchReqs[tkFetchReqs.length - 1].cb(200, rowStartSt);
		rowRestartBtn.dispatchEvent({ type: "click", target: rowRestartBtn });
		if (posts.length !== 10 || posts[9].url !== "/agents/row-other/auth-refresh" || !rowMenu.busy) {
			throw new Error("expected inRow auth-refresh post for row-other");
		}
		var rowNewerSt = { id: "row-other", lead: true, is_child: false, can_control: true, backend: "codex", credential_stale: false, background_tasks: 0, status: "idle", model: "opus" };
		rowMenu.fetch();
		tkFetchReqs[tkFetchReqs.length - 1].cb(200, rowNewerSt);
		var tkBefore = tkFetchReqs.length;
		fetchesBefore = leadFetchCalls;
		posts[9].cb(200, { id: "row-other", lead: true, is_child: false, can_control: true, backend: "codex", auth_refresh_queued: true, status: "running", model: "sonnet" }, "");
		if (rowMenu.busy || rowMenu.st !== rowNewerSt || tkFetchReqs.length !== tkBefore + 1 || leadFetchCalls !== fetchesBefore) {
			throw new Error("delayed inRow auth response must keep newer P.st, clear busy, and call P.fetch");
		}
		tkFetchReqs[tkFetchReqs.length - 1].cb(200, rowNewerSt);

		// inRow targeting currently viewed session (lead-1): newer lead.st first blocks late overwrite and refetches both.
		rowMenu.open("lead-1");
		var rowViewedStart = { id: "lead-1", lead: true, is_child: false, can_control: true, backend: "claude", credential_stale: true, background_tasks: 0, status: "running", model: "sonnet" };
		tkFetchReqs[tkFetchReqs.length - 1].cb(200, rowViewedStart);
		lead.st = { id: "lead-1", lead: true, is_child: false, can_control: true, backend: "claude", credential_stale: true, background_tasks: 0, status: "running", model: "sonnet" };
		rowRestartBtn.dispatchEvent({ type: "click", target: rowRestartBtn });
		if (posts.length !== 11 || posts[10].url !== "/agents/lead-1/auth-refresh") {
			throw new Error("expected inRow auth-refresh post for lead-1");
		}
		var pageNewer = { id: "lead-1", lead: true, is_child: false, can_control: true, backend: "claude", credential_stale: false, background_tasks: 0, status: "idle", model: "opus" };
		lead.st = pageNewer;
		tkBefore = tkFetchReqs.length;
		fetchesBefore = leadFetchCalls;
		posts[10].cb(200, { id: "lead-1", lead: true, is_child: false, can_control: true, backend: "claude", auth_refresh_queued: true, status: "running", model: "sonnet" }, "");
		if (rowMenu.busy || lead.st !== pageNewer || rowMenu.st !== rowViewedStart || tkFetchReqs.length !== tkBefore + 1 || leadFetchCalls !== fetchesBefore + 1) {
			throw new Error("inRow delayed auth response must not overwrite newer lead.st and must refetch P.fetch + leadFetch");
		}
		tkFetchReqs[tkFetchReqs.length - 1].cb(200, pageNewer);

		// inRow targeting viewed session when fresh: updates both P.st and lead.st and bumps leadEpoch.
		lead.st = pageNewer;
		rowMenu.st = { id: "lead-1", lead: true, is_child: false, can_control: true, backend: "claude", credential_stale: true, background_tasks: 0, status: "running" };
		lead.st = { id: "lead-1", lead: true, is_child: false, can_control: true, backend: "claude", credential_stale: true, background_tasks: 0, status: "running" };
		rowMenu.draw();
		epochBefore = leadEpoch;
		rowRestartBtn.dispatchEvent({ type: "click", target: rowRestartBtn });
		var rowFresh = { id: "lead-1", lead: true, is_child: false, can_control: true, backend: "claude", credential_stale: false, auth_refresh_queued: true, status: "running" };
		posts[11].cb(200, rowFresh, "");
		if (rowMenu.busy || rowMenu.st !== rowFresh || lead.st !== rowFresh || leadEpoch !== epochBefore + 1) {
			throw new Error("fresh inRow auth response for viewed session must update P.st, lead.st, and leadEpoch");
		}
	`)
}

// TestAuthRefreshShellMirrorAndSettingsFallback executes assets/shell.js,
// assets/dashboard-shell-host.js, assets/dashboard-shell-shortcuts.js, and
// assets/dashboard-shell-bridge.js in Goja
// to verify shell-mirrored #r-head badge clicks post {wsShell:"menu", auth:true},
// framed message reception calls authRefreshReveal(), and window.wsOpenSettings
// routes through modal dialog, framed nav, or standalone location.href fallback.
func TestAuthRefreshShellMirrorAndSettingsFallback(t *testing.T) {
	t.Run("shell_host_mirror_and_modal_settings", func(t *testing.T) {
		vm := newAuthRefreshGojaVM(t)
		runGojaScript(t, vm, "shell-host-setup", `
			var shell = true;
			var framed = false;
			var compact = false;
			var shHidden = false;
			var wsReadPhase = function () {};
			var getComputedStyle = function () { return { getPropertyValue: function () { return ""; }, paddingRight: "0", marginRight: "0" }; };
			var rid = "lead1";
			var layoutMode = "wide";
			var inputMode = "send";
			var shTop = doc.createElement("header");
			shTop.className = "top";
			var dwrap = doc.createElement("div");
			dwrap.className = "dwrap";
			dwrap.appendChild(shTop);
			var shBody = doc.createElement("div");
			shBody.className = "dbody";
			dwrap.appendChild(shBody);
			doc.body.appendChild(dwrap);

			var framesWrap = doc.createElement("div");
			framesWrap.id = "frames";
			var sentToFrame = [];
			var iframe = doc.createElement("iframe");
			iframe.contentWindow = {
				location: { href: "http://127.0.0.1/s/lead1?frame=1", replace: function () {} },
				postMessage: function (msg, origin) { sentToFrame.push({ msg: msg, origin: origin }); },
				focus: function () {},
				dispatchEvent: function () {}
			};
			iframe.contentDocument = { URL: "http://127.0.0.1/s/lead1?frame=1", readyState: "complete" };
			framesWrap.appendChild(iframe);
			doc.body.appendChild(framesWrap);

			var settingsDlg = doc.createElement("dialog");
			settingsDlg.id = "workflow-settings";
			settingsDlg.setAttribute("aria-label", "Settings");
			settingsDlg.modalOpened = false;
			settingsDlg.showModal = function () { this.modalOpened = true; };
			settingsDlg.close = function () { this.modalOpened = false; };
			doc.body.appendChild(settingsDlg);

			var $ = function (id) {
				if (id === "workflow-settings") return settingsDlg;
				return null;
			};
			var _origQS = doc.querySelector;
			doc.querySelector = function (sel) {
				if (sel === ".dwrap > .top") return shTop;
				if (sel === ".dwrap > .dbody") return shBody;
				if (sel === "#frames > iframe") return iframe;
				return _origQS.call(doc, sel);
			};
			var railBtn = doc.createElement("button");
			var railPopBtn = function () { return railBtn; };
			var railPopClose = function () {};
			var railSettingsMark = function () {};
			var railOpen = function () {};
			var railShown = function () { return false; };
			var rcEscape = function () { return false; };
			var rp = { kind: "" };
			var region = function () { return null; };
			var q = function () { return []; };
			window.WsDesktopTitlebarInset = {
				bindModalCaps: function () { return { syncIfNeeded: function () {}, isLinux: function () { return false; } }; },
				set: function () {}
			};
			var history = { state: {}, pushState: function () {}, replaceState: function () {} };
		`)
		runDashboardAssetInGoja(t, vm, "shell.js")
		runDashboardAssetInGoja(t, vm, "dashboard-shell-host.js")
		runDashboardAssetInGoja(t, vm, "dashboard-shell-shortcuts.js")
		runDashboardAssetInGoja(t, vm, "dashboard-shell-bridge.js")

		runGojaScript(t, vm, "shell-host-assertions", `
			shShellInit();
			sentToFrame.length = 0;

			// Click on mirrored #r-head [data-auth-badge] sends {wsShell:"menu", auth:true}.
			var badge = doc.createElement("button");
			badge.setAttribute("data-auth-badge", "");
			shTop.appendChild(badge);
			var ev = shTop.dispatchEvent({ type: "click", target: badge, defaultPrevented: false, preventDefault: function () { this.defaultPrevented = true; } });
			if (!ev.defaultPrevented) throw new Error("shell mirror badge click must call preventDefault");
			if (sentToFrame.length !== 1 || sentToFrame[0].origin !== "http://127.0.0.1" ||
				sentToFrame[0].msg.wsShell !== "menu" || sentToFrame[0].msg.auth !== true) {
				throw new Error("unexpected shell->frame auth message: " + JSON.stringify(sentToFrame));
			}

			// Clicking badge when shOn is null does not throw.
			var savedOn = shOn;
			shOn = null;
			shTop.dispatchEvent({ type: "click", target: badge, defaultPrevented: false, preventDefault: function () {} });
			shOn = savedOn;

			// window.wsOpenSettings in shell mode opens modal dialog with frame=1&modal=1&provider=claude.
			if (!window.wsOpenSettings("/settings?section=account&provider=claude")) {
				throw new Error("wsOpenSettings returned false");
			}
			if (!settingsDlg.modalOpened) throw new Error("expected workflow-settings modal to open");
			var dlgFrame = settingsDlg.querySelector("iframe");
			if (!dlgFrame || !dlgFrame.src) throw new Error("missing modal settings iframe");
			var dlgURL = new URL(dlgFrame.src, location.origin);
			if (dlgURL.pathname !== "/settings" || dlgURL.searchParams.get("section") !== "account" ||
				dlgURL.searchParams.get("provider") !== "claude" || dlgURL.searchParams.get("frame") !== "1" ||
				dlgURL.searchParams.get("modal") !== "1") {
				throw new Error("unexpected modal settings src: " + dlgFrame.src);
			}
		`)
	})

	t.Run("framed_bridge_reveal_and_nav_fallback", func(t *testing.T) {
		vm := newAuthRefreshGojaVM(t)
		runGojaScript(t, vm, "framed-setup", `
			var shell = false;
			var framed = true;
			var compact = false;
			var shHidden = false;
			var wsReadPhase = function () {};
			var getComputedStyle = function () { return { getPropertyValue: function () { return ""; }, paddingRight: "0", marginRight: "0" }; };
			var rid = "lead-1";
			var revealCalls = 0;
			var authRefreshReveal = function () { revealCalls++; };
			var parentPosts = [];
			window.parent = {
				location: { origin: "http://127.0.0.1" },
				postMessage: function (m, origin) { parentPosts.push({ m: m, origin: origin }); }
			};
			window.top = { location: { href: "http://127.0.0.1/" } };
			var $ = function () { return null; };
			var q = function () { return []; };
			var region = function () { return null; };
			var railPopBtn = function () { return null; };
			var railPopClose = function () {};
			var railSettingsMark = function () {};
			var rp = { kind: "" };
			var history = { state: {}, pushState: function () {}, replaceState: function () {} };
			var scrollY = 0;
			window.scrollY = 0;
		`)
		runDashboardAssetInGoja(t, vm, "shell.js")
		runDashboardAssetInGoja(t, vm, "dashboard-shell-host.js")
		runDashboardAssetInGoja(t, vm, "dashboard-shell-shortcuts.js")
		runDashboardAssetInGoja(t, vm, "dashboard-shell-bridge.js")

		runGojaScript(t, vm, "framed-assertions", `
			shFrameInit();
			parentPosts.length = 0;

			// Valid shell menu {auth:true} message invokes authRefreshReveal().
			window.dispatchEvent({
				type: "message",
				source: window.parent,
				origin: "http://127.0.0.1",
				data: { wsShell: "menu", auth: true }
			});
			if (revealCalls !== 1) throw new Error("expected authRefreshReveal() on menu {auth:true}, got " + revealCalls);

			// auth:false and wrong origin are ignored.
			window.dispatchEvent({
				type: "message",
				source: window.parent,
				origin: "http://127.0.0.1",
				data: { wsShell: "menu", auth: false }
			});
			window.dispatchEvent({
				type: "message",
				source: window.parent,
				origin: "https://evil.example",
				data: { wsShell: "menu", auth: true }
			});
			if (revealCalls !== 1) throw new Error("unexpected revealCalls=" + revealCalls);

			// window.wsOpenSettings in framed mode relays {wsShell:"nav", href:...} to parent shell.
			window.wsOpenSettings("/settings?section=account&provider=codex");
			if (parentPosts.length !== 1 || parentPosts[0].m.wsShell !== "nav" ||
				parentPosts[0].m.href !== "http://127.0.0.1/settings?section=account&provider=codex") {
				throw new Error("unexpected framed settings nav post: " + JSON.stringify(parentPosts));
			}
		`)
	})

	t.Run("standalone_wsOpenSettings_location_fallback", func(t *testing.T) {
		vm := newAuthRefreshGojaVM(t)
		runGojaScript(t, vm, "standalone-setup", `
			var shell = false;
			var framed = false;
			var $ = function () { return null; };
			var q = function () { return []; };
			var region = function () { return null; };
			var rp = { kind: "" };
			var history = { state: {}, pushState: function () {}, replaceState: function () {} };
		`)
		runDashboardAssetInGoja(t, vm, "shell.js")
		runDashboardAssetInGoja(t, vm, "dashboard-shell-host.js")
		runGojaScript(t, vm, "standalone-assertions", `
			window.wsOpenSettings("/settings?section=account&provider=claude");
			if (location.href !== "http://127.0.0.1/settings?section=account&provider=claude") {
				throw new Error("standalone wsOpenSettings location.href = " + location.href);
			}
		`)
	})
}

func runDashboardAssetInGoja(t *testing.T, vm *goja.Runtime, name string) {
	t.Helper()
	raw := mustAsset(t, name)
	res := api.Transform(string(raw), api.TransformOptions{
		Loader:     api.LoaderJS,
		Sourcefile: name,
		Target:     api.ES2019,
		Supported:  map[string]bool{"dynamic-import": false},
		Format:     api.FormatCommonJS,
		LogLevel:   api.LogLevelSilent,
	})
	if len(res.Errors) > 0 {
		t.Fatalf("transform %s: %v", name, res.Errors)
	}
	runGojaScript(t, vm, name, string(res.Code))
}

func runGojaScript(t *testing.T, vm *goja.Runtime, name, code string) {
	t.Helper()
	if _, err := vm.RunScript(name, code); err != nil {
		t.Fatalf("%s failed: %v", name, err)
	}
}

func newAuthRefreshGojaVM(t *testing.T) *goja.Runtime {
	t.Helper()
	vm := goja.New()
	if err := vm.Set("__goParseURL", func(raw string, base string) map[string]any {
		u, err := url.Parse(raw)
		if err != nil {
			panic(vm.NewTypeError("invalid URL: %s", raw))
		}
		if base != "" {
			b, err := url.Parse(base)
			if err != nil {
				panic(vm.NewTypeError("invalid base URL: %s", base))
			}
			u = b.ResolveReference(u)
		}
		origin := ""
		if u.Scheme != "" && u.Host != "" {
			origin = u.Scheme + "://" + u.Host
		}
		search := ""
		if u.RawQuery != "" {
			search = "?" + u.RawQuery
		}
		hash := ""
		if u.Fragment != "" {
			hash = "#" + u.Fragment
		}
		path := u.Path
		if path == "" && origin != "" {
			path = "/"
		}
		return map[string]any{
			"href":     u.String(),
			"origin":   origin,
			"protocol": u.Scheme + ":",
			"host":     u.Host,
			"pathname": path,
			"search":   search,
			"hash":     hash,
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := vm.Set("__goParseQuery", func(raw string) [][]string {
		raw = strings.TrimPrefix(raw, "?")
		vals, _ := url.ParseQuery(raw)
		var out [][]string
		for k, list := range vals {
			for _, v := range list {
				out = append(out, []string{k, v})
			}
		}
		return out
	}); err != nil {
		t.Fatal(err)
	}
	if err := vm.Set("__goFormatQuery", func(pairs [][]string) string {
		vals := url.Values{}
		for _, p := range pairs {
			if len(p) >= 2 {
				vals.Add(p[0], p[1])
			}
		}
		return vals.Encode()
	}); err != nil {
		t.Fatal(err)
	}

	prelude := fmt.Sprintf(`
		var window = this;
		var module = { exports: {} };
		var exports = module.exports;
		function require() { return {}; }
		function setTimeout() { return 0; }
		function clearTimeout() {}
		var location = { href: "http://127.0.0.1/s/lead1", origin: "http://127.0.0.1", pathname: "/s/lead1", search: "", hash: "", assign: function (u) { this.href = u; } };

		function URLSearchParams(init) {
			this._pairs = [];
			if (typeof init === "string") {
				this._pairs = __goParseQuery(init) || [];
			} else if (init && typeof init === "object") {
				var keys = Object.keys(init);
				for (var i = 0; i < keys.length; i++) this._pairs.push([keys[i], String(init[keys[i]])]);
			}
		}
		Object.defineProperty(URLSearchParams.prototype, "size", {
			get: function () { return this._pairs.length; }
		});
		URLSearchParams.prototype.has = function (k) {
			for (var i = 0; i < this._pairs.length; i++) if (this._pairs[i][0] === k) return true;
			return false;
		};
		URLSearchParams.prototype.get = function (k) {
			for (var i = 0; i < this._pairs.length; i++) if (this._pairs[i][0] === k) return this._pairs[i][1];
			return null;
		};
		URLSearchParams.prototype.set = function (k, v) {
			this.delete(k);
			this._pairs.push([k, String(v)]);
			if (this._onChange) this._onChange();
		};
		URLSearchParams.prototype.delete = function (k) {
			this._pairs = this._pairs.filter(function (p) { return p[0] !== k; });
			if (this._onChange) this._onChange();
		};
		URLSearchParams.prototype.toString = function () { return __goFormatQuery(this._pairs); };

		function URL(raw, base) {
			var p = __goParseURL(String(raw), base ? String(base) : "");
			this.origin = p.origin;
			this.protocol = p.protocol;
			this.host = p.host;
			this.pathname = p.pathname;
			this.search = p.search;
			this.hash = p.hash;
			this.href = p.href;
			var self = this;
			this.searchParams = new URLSearchParams(this.search);
			this.searchParams._onChange = function () {
				var s = self.searchParams.toString();
				self.search = s ? "?" + s : "";
				self.href = self.origin + self.pathname + self.search + self.hash;
			};
		}

		function Event(type, opts) {
			this.type = type;
			this.defaultPrevented = false;
			if (opts && typeof opts === "object") {
				var ks = Object.keys(opts);
				for (var i = 0; i < ks.length; i++) this[ks[i]] = opts[ks[i]];
			}
		}
		Event.prototype.preventDefault = function () { this.defaultPrevented = true; };
		var CustomEvent = Event;
		var KeyboardEvent = Event;

		function ClassList(el) { this._el = el; }
		ClassList.prototype._list = function () { return (this._el.className || "").trim().split(/\s+/).filter(Boolean); };
		ClassList.prototype.contains = function (c) { return this._list().indexOf(c) >= 0; };
		ClassList.prototype.add = function (c) {
			var l = this._list();
			if (l.indexOf(c) < 0) { l.push(c); this._el.className = l.join(" "); }
		};
		ClassList.prototype.remove = function (c) {
			this._el.className = this._list().filter(function (x) { return x !== c; }).join(" ");
		};
		ClassList.prototype.toggle = function (c, force) {
			var has = this.contains(c);
			var want = force === undefined ? !has : !!force;
			if (want) this.add(c); else this.remove(c);
			return want;
		};

		function matchSimple(el, sel) {
			sel = sel.trim();
			if (sel.indexOf(">") >= 0) {
				var parts = sel.split(">").map(function (s) { return s.trim(); });
				if (parts.length === 2) return matchSimple(el, parts[1]) && !!el.parentNode && matchSimple(el.parentNode, parts[0]);
			}
			var rest = sel;
			var tag = "";
			var mTag = rest.match(/^[a-zA-Z0-9_-]+/);
			if (mTag) { tag = mTag[0].toUpperCase(); rest = rest.slice(mTag[0].length); }
			if (tag && el.tagName !== tag) return false;
			while (rest.length) {
				if (rest[0] === ".") {
					var mCls = rest.slice(1).match(/^[a-zA-Z0-9_-]+/);
					if (!mCls || !el.classList.contains(mCls[0])) return false;
					rest = rest.slice(1 + mCls[0].length);
				} else if (rest[0] === "#") {
					var mId = rest.slice(1).match(/^[a-zA-Z0-9_-]+/);
					if (!mId || el.id !== mId[0]) return false;
					rest = rest.slice(1 + mId[0].length);
				} else if (rest[0] === "[") {
					var close = rest.indexOf("]");
					if (close < 0) return false;
					var expr = rest.slice(1, close);
					rest = rest.slice(close + 1);
					var eq = expr.indexOf("=");
					if (eq < 0) {
						if (!el.hasAttribute(expr)) return false;
					} else {
						var k = expr.slice(0, eq).trim();
						var v = expr.slice(eq + 1).trim().replace(/^['"]|['"]$/g, "");
						if (el.getAttribute(k) !== v) return false;
					}
				} else {
					return false;
				}
			}
			return true;
		}
		function matchSelector(el, sel) {
			var parts = sel.split(",");
			for (var i = 0; i < parts.length; i++) if (matchSimple(el, parts[i])) return true;
			return false;
		}

		function El(tag) {
			this.tagName = String(tag || "div").toUpperCase();
			this.id = "";
			this.className = "";
			this.classList = new ClassList(this);
			this.hidden = false;
			this.disabled = false;
			this.title = "";
			this.textContent = "";
			this.src = "";
			this.children = [];
			this.childNodes = this.children;
			this.parentNode = null;
			this.attrs = {};
			this.dataset = {};
			this.style = { setProperty: function () {}, removeProperty: function () {} };
			this._listeners = {};
		}
		Object.defineProperty(El.prototype, "firstChild", { get: function () { return this.children[0] || null; } });
		Object.defineProperty(El.prototype, "lastChild", { get: function () { return this.children[this.children.length - 1] || null; } });
		Object.defineProperty(El.prototype, "nextSibling", {
			get: function () {
				if (!this.parentNode) return null;
				var i = this.parentNode.children.indexOf(this);
				return i >= 0 ? (this.parentNode.children[i + 1] || null) : null;
			}
		});
		Object.defineProperty(El.prototype, "isConnected", {
			get: function () {
				var cur = this;
				while (cur) { if (cur === doc.documentElement) return true; cur = cur.parentNode; }
				return false;
			}
		});
		El.prototype.setAttribute = function (k, v) { this.attrs[k] = String(v); if (k === "class") this.className = String(v); };
		El.prototype.getAttribute = function (k) { if (k === "class") return this.className; return Object.prototype.hasOwnProperty.call(this.attrs, k) ? this.attrs[k] : null; };
		El.prototype.hasAttribute = function (k) { return Object.prototype.hasOwnProperty.call(this.attrs, k); };
		El.prototype.removeAttribute = function (k) { delete this.attrs[k]; };
		El.prototype.appendChild = function (ch) { return this.insertBefore(ch, null); };
		El.prototype.replaceChildren = function () {
			while (this.children.length) this.children[0].remove();
			for (var i = 0; i < arguments.length; i++) this.appendChild(arguments[i]);
		};
		El.prototype.insertBefore = function (ch, ref) {
			if (ch.parentNode) ch.remove();
			ch.parentNode = this;
			if (!ref) this.children.push(ch);
			else {
				var i = this.children.indexOf(ref);
				if (i >= 0) this.children.splice(i, 0, ch);
				else this.children.push(ch);
			}
			return ch;
		};
		El.prototype.replaceChild = function (next, old) {
			var i = this.children.indexOf(old);
			if (i < 0) return old;
			if (next.parentNode) next.remove();
			old.parentNode = null;
			next.parentNode = this;
			this.children.splice(i, 1, next);
			return old;
		};
		El.prototype.remove = function () {
			if (!this.parentNode) return;
			var i = this.parentNode.children.indexOf(this);
			if (i >= 0) this.parentNode.children.splice(i, 1);
			this.parentNode = null;
		};
		El.prototype.closest = function (sel) {
			var cur = this;
			while (cur) { if (matchSelector(cur, sel)) return cur; cur = cur.parentNode; }
			return null;
		};
		El.prototype.querySelector = function (sel) {
			return this.querySelectorAll(sel)[0] || null;
		};
		El.prototype.querySelectorAll = function (sel) {
			var out = [];
			function walk(n) {
				for (var i = 0; i < n.children.length; i++) {
					var c = n.children[i];
					if (matchSelector(c, sel)) out.push(c);
					walk(c);
				}
			}
			walk(this);
			return out;
		};
		El.prototype.contains = function (other) {
			var cur = other;
			while (cur) { if (cur === this) return true; cur = cur.parentNode; }
			return false;
		};
		El.prototype.addEventListener = function (type, fn) {
			if (!this._listeners[type]) this._listeners[type] = [];
			this._listeners[type].push(fn);
		};
		El.prototype.dispatchEvent = function (ev) {
			var list = (this._listeners[ev.type] || []).slice();
			for (var i = 0; i < list.length; i++) list[i].call(this, ev);
			return ev;
		};
		El.prototype.focus = function () { doc.activeElement = this; };
		El.prototype.getClientRects = function () { return [{}]; };

		var doc = new El("html");
		doc.documentElement = doc;
		doc.body = doc.appendChild(new El("body"));
		doc.activeElement = null;
		doc.createElement = function (tag) { return new El(tag); };
		doc.getElementById = function (id) { return doc.querySelector("#" + id); };
		var root = doc.documentElement;
		var document = doc;
		window.document = doc;
		window._listeners = {};
		window.addEventListener = function (type, fn) {
			if (!window._listeners[type]) window._listeners[type] = [];
			window._listeners[type].push(fn);
		};
		window.dispatchEvent = function (ev) {
			var list = (window._listeners[ev.type] || []).slice();
			for (var i = 0; i < list.length; i++) list[i].call(window, ev);
			return ev;
		};
	`)
	runGojaScript(t, vm, "prelude", prelude)
	return vm
}

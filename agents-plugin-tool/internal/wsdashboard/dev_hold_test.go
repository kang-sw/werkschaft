package wsdashboard

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Live-source hold wiring (ticket 261225-feat-live-source-git-state-conflict-guard):
// hold status keys, explicit-swap refusal, 503 hold answers, the held chip,
// and last-good serving of the routes that used to read the tree directly.

const holdConflict = "<<<<<<< HEAD\nours\n=======\ntheirs\n>>>>>>> topic\n"

var holdLocal = viewer{peer: "127.0.0.1:55000", host: "localhost:29417", localCookie: true}

// waitHeld waits for the current mount's hold state to become want.
func waitHeld(t *testing.T, want bool) wsdevassets.PublicationStatus {
	t.Helper()
	var status wsdevassets.PublicationStatus
	wstestutil.Wait(t, fmt.Sprintf("live source held=%v", want), func() (bool, string) {
		status = wsdevassets.CurrentStatus()
		return status.Held == want, fmt.Sprintf("held=%v reason=%q", status.Held, status.HoldReason)
	})
	return status
}

// holdTree builds a minimal mountable source root (both asset directories)
// under parent and returns it.
func holdTree(t *testing.T, parent string, files map[string]string) string {
	t.Helper()
	tool := makeSwapTree(t, filepath.Join(parent, "agents-plugin-tool"))
	for rel, body := range files {
		path := filepath.Join(tool, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return tool
}

// copyLiveTree copies both embedded asset directories into a canonical temp
// source root without mounting it, so a test can dirty it first.
func copyLiveTree(t *testing.T) (root string, dash func(string) string) {
	t.Helper()
	if testing.Short() {
		t.Skip("copies the dashboard and whiteboard asset trees")
	}
	root = wstestutil.CanonicalTempDir(t)
	dashDir := filepath.Join(root, "internal", "wsdashboard", "assets")
	wbDir := filepath.Join(root, "internal", "wswhiteboard", "assets")
	for _, c := range []struct{ dst, src string }{{dashDir, "assets"}, {wbDir, filepath.Join("..", "wswhiteboard", "assets")}} {
		if err := os.MkdirAll(filepath.Dir(c.dst), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.CopyFS(c.dst, os.DirFS(c.src)); err != nil {
			t.Fatal(err)
		}
	}
	return root, func(name string) string { return filepath.Join(dashDir, filepath.FromSlash(name)) }
}

func holdRequest(peer, host, target string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "http://"+host+target, nil)
	r.RemoteAddr = peer
	return r
}

// serveHoldInject runs the web card proxy's injected-script route.
func serveHoldInject() *httptest.ResponseRecorder {
	l := &webListener{g: newWebRegistry(29417, "token", io.Discard)}
	w := httptest.NewRecorder()
	l.serveInject(w, holdRequest("127.0.0.1:55001", "localhost:41000", "/__ws_web_inject.js"))
	return w
}

func assertHeldSubresource(t *testing.T, name string, w *httptest.ResponseRecorder) {
	t.Helper()
	if w.Code != http.StatusServiceUnavailable || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/plain; charset=utf-8") || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%s held = %d %v %q", name, w.Code, w.Header(), w.Body.String())
	}
	if strings.Contains(w.Body.String(), "<<<<<<<") {
		t.Fatalf("%s leaked conflict bytes: %q", name, w.Body.String())
	}
}

func assertHeldPage(t *testing.T, name string, w *httptest.ResponseRecorder) {
	t.Helper()
	body := w.Body.String()
	if w.Code != http.StatusServiceUnavailable || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") || w.Header().Get("Cache-Control") != "no-store" ||
		!strings.Contains(body, "Live source held") || !strings.Contains(body, `href="/dev/ems"`) || strings.Contains(body, "<<<<<<<") {
		t.Fatalf("%s held page = %d %v %q", name, w.Code, w.Header(), body)
	}
}

func TestDevLiveSourceStatusHoldKeys(t *testing.T) {
	d := &Daemon{log: io.Discard}
	for _, tc := range []struct {
		status wsdevassets.PublicationStatus
		held   bool
		reason string
	}{
		{wsdevassets.PublicationStatus{Snapshot: &wsdevassets.Snapshot{}}, false, ""},
		{wsdevassets.PublicationStatus{Snapshot: &wsdevassets.Snapshot{}, Held: true, HoldReason: "git merge in progress (MERGE_HEAD)"}, true, "git merge in progress (MERGE_HEAD)"},
	} {
		raw, err := json.Marshal(d.devLiveSourceStatus(tc.status, true, ""))
		if err != nil {
			t.Fatal(err)
		}
		var state map[string]any
		if err := json.Unmarshal(raw, &state); err != nil {
			t.Fatal(err)
		}
		if len(state) != 12 || state["held"] != tc.held || state["hold_reason"] != tc.reason {
			t.Fatalf("status = %s", raw)
		}
	}
}

func TestDevLiveAssetErrorHold(t *testing.T) {
	liveBuilds.mu.Lock()
	previous := liveBuilds.lastError
	liveBuilds.lastError = nil
	liveBuilds.mu.Unlock()
	t.Cleanup(func() { liveBuilds.mu.Lock(); liveBuilds.lastError = previous; liveBuilds.mu.Unlock() })

	root, err := wsdevassets.Open(holdTree(t, t.TempDir(), nil))
	if err != nil {
		t.Fatal(err)
	}
	snap := &wsdevassets.Snapshot{Root: root}
	held := &wsdevassets.HoldError{Reason: `conflict markers in a&b<"x">.js`}

	w := httptest.NewRecorder()
	if !writeLiveAssetError(w, holdRequest("192.168.7.30:55000", "dev.example:29417", "/x.js"), snap, held, false) {
		t.Fatal("hold not handled for LAN")
	}
	if w.Code != 503 || w.Header().Get("Cache-Control") != "no-store" || strings.TrimSpace(w.Body.String()) != "live source held" {
		t.Fatalf("LAN hold = %d %v %q", w.Code, w.Header(), w.Body.String())
	}
	w = httptest.NewRecorder()
	writeLiveAssetError(w, holdRequest("127.0.0.1:55000", "localhost:29417", "/x.js"), snap, held, false)
	assertHeldSubresource(t, "local subresource", w)
	if !strings.Contains(w.Body.String(), held.Reason) {
		t.Fatalf("local subresource lacks reason: %q", w.Body.String())
	}
	w = httptest.NewRecorder()
	writeLiveAssetError(w, holdRequest("127.0.0.1:55000", "localhost:29417", "/insights?frame=1"), snap, fmt.Errorf("wrapped: %w", held), true)
	assertHeldPage(t, "local page", w)
	assertDevHeaders(t, w.Header(), "no-referrer")
	if body := w.Body.String(); !strings.Contains(body, html.EscapeString(held.Reason)) || strings.Contains(body, held.Reason) || !strings.Contains(body, `action="/dev/ems/revert"`) {
		t.Fatalf("local page body = %q", body)
	}
	// Neither central recorder retains a hold met mid-build (a sticky
	// last_error would outlive the hold).
	recordLiveBuildError(snap, fmt.Errorf("render: %w", held))
	liveBuildReporter(snap)(held)
	snap.RecordError(fmt.Errorf("nested: %w", held))
	if last := storedLastLiveBuildError(); last != nil || snap.BuildError() != nil {
		t.Fatalf("hold recorded as build error: %#v / %v", last, snap.BuildError())
	}
	// Non-hold live errors keep their 500 answers.
	w = httptest.NewRecorder()
	writeLiveAssetError(w, holdRequest("127.0.0.1:55000", "localhost:29417", "/x.js"), snap, errors.New("compile failed"), false)
	if w.Code != 500 || w.Header().Get("Cache-Control") != "" {
		t.Fatalf("build error = %d %v", w.Code, w.Header())
	}
}

// TestDevSwapRefusesHeldSource pins (8025): an explicit swap into a worktree
// mid Git operation or with conflict markers answers 409 with the reason and
// leaves the active source as it was.
func TestDevSwapRefusesHeldSource(t *testing.T) {
	f := startPageFixture(t, withWorkspaces(t), func(o *DaemonOptions) { o.Version = "0.55.4-dev" })
	wsdevassets.Revert()
	t.Cleanup(func() { wsdevassets.Revert() })
	clean := holdTree(t, filepath.Join(f.project, "clean"), map[string]string{"internal/wsdashboard/assets/probe.js": "ok\n"})
	if w := serve(f.d, holdLocal, http.MethodPost, devSwapRoute, swapBody(clean)); w.Code != 200 {
		t.Fatalf("clean swap = %d %s", w.Code, w.Body.String())
	}
	conflicted := holdTree(t, filepath.Join(f.project, "conflicted"), map[string]string{"internal/wsdashboard/assets/probe.js": "ok\n" + holdConflict})
	gitop := holdTree(t, filepath.Join(f.project, "gitop"), map[string]string{"internal/wsdashboard/assets/probe.js": "ok\n"})
	if err := os.MkdirAll(filepath.Join(f.project, "gitop", ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.project, "gitop", ".git", "MERGE_HEAD"), []byte("0000000000000000000000000000000000000000\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ path, reason string }{
		{conflicted, "conflict markers in internal/wsdashboard/assets/probe.js"},
		{gitop, "git merge in progress (MERGE_HEAD)"},
	} {
		before := wsdevassets.Current()
		w := serve(f.d, holdLocal, http.MethodPost, devSwapRoute, swapBody(tc.path))
		var body map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("409 body = %q (%v)", w.Body.String(), err)
		}
		if w.Code != http.StatusConflict || w.Header().Get("Cache-Control") != "no-store" || body["held"] != true || body["hold_reason"] != tc.reason || body["error"] != "live source held: "+tc.reason {
			t.Fatalf("dirty swap %s = %d %v %s", tc.path, w.Code, w.Header(), w.Body.String())
		}
		if got := wsdevassets.Current(); got != before {
			t.Fatalf("refused swap changed the active source: gen %d -> %d", before.Gen, got.Gen)
		}
		if status := wsdevassets.CurrentStatus(); status.Held {
			t.Fatalf("refused swap left a hold: %q", status.HoldReason)
		}
	}
}

// TestDevGeneratedModuleHoldLoadsAfterClear pins the lazy module read outside
// a Cache build: a module first requested while held is refused without
// poisoning the revision's module set, and loads once the hold clears.
func TestDevGeneratedModuleHoldLoadsAfterClear(t *testing.T) {
	parent := wstestutil.CanonicalTempDir(t)
	gitDir := filepath.Join(parent, ".git")
	if err := os.MkdirAll(gitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	gen := "internal/wsdashboard/assets/generated/"
	tool := holdTree(t, parent, map[string]string{gen + "hold-warm.mjs": "export const warm = 1;\n", gen + "hold-cold.mjs": "export const cold = 1;\n", gen + "textfile-classic.mjs": "export const textfile = 1;\n"})
	root, err := wsdevassets.Open(tool)
	if err != nil {
		t.Fatal(err)
	}
	wsdevassets.Swap(root)
	t.Cleanup(func() { wsdevassets.Revert() })
	if status := wsdevassets.CurrentStatus(); status.Held {
		t.Fatalf("clean mount held: %q", status.HoldReason)
	}
	// Warm the revision's module set until it is memoized (a load whose
	// build overlapped watcher arming is not retained).
	var reads atomic.Int32
	restore := wsdevassets.ObserveReads(func(rel string) {
		if strings.HasSuffix(rel, "hold-warm.mjs") {
			reads.Add(1)
		}
	})
	t.Cleanup(restore)
	var snap *wsdevassets.Snapshot
	wstestutil.Wait(t, "generated module set memoized", func() (bool, string) {
		snap = wsdevassets.Current()
		if _, err := generatedAssetFor(snap, "hold-warm.mjs"); err != nil {
			return false, err.Error()
		}
		reads.Store(0)
		if _, err := generatedAssetFor(snap, "hold-warm.mjs"); err != nil {
			return false, err.Error()
		}
		return reads.Load() == 0 && wsdevassets.Current() == snap, fmt.Sprintf("reads=%d", reads.Load())
	})
	if err := os.WriteFile(filepath.Join(gitDir, "MERGE_HEAD"), []byte("0000000000000000000000000000000000000000\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	status := waitHeld(t, true)
	if status.HoldReason != "git merge in progress (MERGE_HEAD)" {
		t.Fatalf("hold reason = %q", status.HoldReason)
	}
	if got, err := generatedAssetFor(snap, "hold-warm.mjs"); err != nil || string(got) != "export const warm = 1;\n" {
		t.Fatalf("warmed module while held = %q, %v", got, err)
	}
	_, err = generatedAssetFor(snap, "hold-cold.mjs")
	if !errors.Is(err, wsdevassets.ErrHeld) {
		t.Fatalf("cold module while held = %v, want ErrHeld", err)
	}
	// The real hashed route of a module cold on this revision drops out of
	// its wrapper while held and answers the hold, not a 404.
	d := &Daemon{log: io.Discard}
	coldRoute := "/s/textfile-0123456789ab.mjs"
	w := httptest.NewRecorder()
	d.handleSessionRoutes(w, holdRequest("127.0.0.1:55000", "localhost:29417", coldRoute))
	assertHeldSubresource(t, "cold hashed module route", w)
	if strings.Contains(w.Body.String(), "export const") {
		t.Fatalf("held module route served module bytes: %q", w.Body.String())
	}
	chipped := withLiveSourceChip(holdRequest("127.0.0.1:55000", "localhost:29417", "/"), snap, "<body></body>")
	if !strings.Contains(chipped, `data-live-source-held="true"`) || !strings.Contains(chipped, `title="Live source held: git merge in progress (MERGE_HEAD)"`) || !strings.Contains(chipped, "Live source held · agents-plugin-tool") {
		t.Fatalf("held chip = %q", chipped)
	}
	if err := os.Remove(filepath.Join(gitDir, "MERGE_HEAD")); err != nil {
		t.Fatal(err)
	}
	waitHeld(t, false)
	if got, err := generatedAssetFor(snap, "hold-cold.mjs"); err != nil || string(got) != "export const cold = 1;\n" {
		t.Fatalf("cold module after clear = %q, %v", got, err)
	}
	if name, data := textFileAsset(); name == "" || string(data) == "" {
		t.Fatalf("textfile module after clear = %q (%d bytes)", name, len(data))
	} else {
		w = httptest.NewRecorder()
		d.handleSessionRoutes(w, holdRequest("127.0.0.1:55000", "localhost:29417", "/s/"+name))
		if w.Code != http.StatusOK || w.Body.String() != string(data) {
			t.Fatalf("module route after clear = %d %q", w.Code, w.Body.String())
		}
	}
	if chipped := withLiveSourceChip(holdRequest("127.0.0.1:55000", "localhost:29417", "/"), snap, "<body></body>"); strings.Contains(chipped, "data-live-source-held") {
		t.Fatalf("cleared chip still held: %q", chipped)
	}
}

// holdRouteFiles are the sources the four formerly direct-read routes use.
var holdRouteFiles = []string{"webinject.js", "webframe.js", "insights.tmpl", "dashboard-companion-rig-studio.css", "companion/state-machine/reference.js"}

// TestDevHoldRoutesServeLastGood pins (8024) for warmed routes: a hold that
// arrives after the routes were served keeps serving their last-good output
// (and last-good dashboard HTML carries the held chip with the escaped
// reason) without reading the conflicted tree, then recovers.
func TestDevHoldRoutesServeLastGood(t *testing.T) {
	f := startPageFixture(t)
	dash, _ := devSource(t)
	type answer struct {
		name string
		code int
		body string
	}
	request := func() []answer {
		out := []answer{}
		for _, route := range []string{insightsPageRoute + "?frame=1", companionRigStudioRoute, companionStateMachineReferenceRoute, "/"} {
			w := serve(f.d, holdLocal, http.MethodGet, route, "")
			out = append(out, answer{route, w.Code, w.Body.String()})
		}
		w := serveHoldInject()
		out = append(out, answer{"inject", w.Code, w.Body.String()})
		frame, err := webAssetFor(wsdevassets.Current(), "webframe.js")
		code := 200
		if err != nil {
			code = 500
		}
		return append(out, answer{"webframe", code, string(frame)})
	}
	var reads atomic.Int32
	restore := wsdevassets.ObserveReads(func(rel string) {
		for _, name := range holdRouteFiles {
			if rel == devAssetDir+"/"+name {
				reads.Add(1)
			}
		}
	})
	t.Cleanup(restore)
	var warm []answer
	wstestutil.Wait(t, "routes memoized", func() (bool, string) {
		snap := wsdevassets.Current()
		for _, a := range request() {
			if a.code != 200 {
				return false, fmt.Sprintf("%s=%d %.300s", a.name, a.code, a.body)
			}
		}
		reads.Store(0)
		warm = request()
		return reads.Load() == 0 && wsdevassets.Current() == snap, fmt.Sprintf("reads=%d", reads.Load())
	})
	originals := map[string][]byte{}
	for _, name := range holdRouteFiles {
		raw, err := os.ReadFile(dash(name))
		if err != nil {
			t.Fatal(err)
		}
		originals[name] = raw
		if err := os.WriteFile(dash(name), append(append([]byte(nil), raw...), "\n"+holdConflict...), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// A conflicted file whose name needs escaping sorts first in the reason.
	escapee := dash("a&b-hold.js")
	if err := os.WriteFile(escapee, []byte(holdConflict), 0o644); err != nil {
		t.Fatal(err)
	}
	status := waitHeld(t, true)
	if !strings.Contains(status.HoldReason, "a&b-hold.js") {
		t.Fatalf("hold reason = %q", status.HoldReason)
	}
	reads.Store(0)
	for i, a := range request() {
		if a.code != 200 || strings.Contains(a.body, "<<<<<<<") {
			t.Fatalf("held %s = %d (conflict bytes=%v)", a.name, a.code, strings.Contains(a.body, "<<<<<<<"))
		}
		if a.name == companionStateMachineReferenceRoute || a.name == "inject" || a.name == "webframe" {
			if a.body != warm[i].body {
				t.Fatalf("held %s is not last-good", a.name)
			}
		}
		if a.name == "/" {
			want := `title="` + html.EscapeString("Live source held: "+status.HoldReason) + `"`
			if !strings.Contains(a.body, `data-live-source-held="true"`) || !strings.Contains(a.body, want) || strings.Contains(a.body, "a&b-hold.js") {
				t.Fatalf("held chip missing or unescaped (want %s)", want)
			}
		}
	}
	if n := reads.Load(); n != 0 {
		t.Fatalf("held routes read the tree %d times", n)
	}
	held := serve(f.d, holdLocal, http.MethodGet, "/api/dev/live-source", "")
	var state map[string]any
	if err := json.Unmarshal(held.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if len(state) != 12 || state["held"] != true || state["hold_reason"] != status.HoldReason {
		t.Fatalf("held status = %s", held.Body.String())
	}
	if ems := serve(f.d, holdLocal, http.MethodGet, "/dev/ems", ""); !strings.Contains(ems.Body.String(), "<dt>Held</dt><dd>"+html.EscapeString("held: "+status.HoldReason)+"</dd>") {
		t.Fatalf("EMS lacks hold row: %s", ems.Body.String())
	}
	before := wsdevassets.Current()
	if err := os.Remove(escapee); err != nil {
		t.Fatal(err)
	}
	for name, raw := range originals {
		if err := os.WriteFile(dash(name), raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	waitHeld(t, false)
	wstestutil.Wait(t, "clean revision published and served", func() (bool, string) {
		if wsdevassets.Current() == before {
			return false, "no publication yet"
		}
		for _, a := range request() {
			if a.code != 200 || strings.Contains(a.body, "data-live-source-held") {
				return false, fmt.Sprintf("%s=%d", a.name, a.code)
			}
		}
		return true, ""
	})
}

// TestDevHoldRoutesColdStartup pins (8024)/(8030) for cold routes: an
// env-style startup into a conflicted root mounts held, and every formerly
// direct-read route answers 503 (plain no-store for scripts, the recovery
// page for HTML), never embedded or conflicted bytes, until the tree is clean.
func TestDevHoldRoutesColdStartup(t *testing.T) {
	f := startPageFixture(t)
	root, dash := copyLiveTree(t)
	path := dash("insights.tmpl")
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(append([]byte(nil), good...), "\n"+holdConflict...), 0o644); err != nil {
		t.Fatal(err)
	}
	src, err := EnableDevAssets(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { wsdevassets.Revert() })
	status := wsdevassets.CurrentStatus()
	if !status.Held || status.HoldReason != "conflict markers in internal/wsdashboard/assets/insights.tmpl" || status.Snapshot.Root != src {
		t.Fatalf("dirty startup status = %+v", status)
	}
	var log strings.Builder
	LogDevAssets(&log, src)
	if !strings.Contains(log.String(), "dev assets held: "+status.HoldReason) {
		t.Fatalf("startup log = %q", log.String())
	}
	assertHeldPage(t, "insights", serve(f.d, holdLocal, http.MethodGet, insightsPageRoute+"?frame=1", ""))
	assertHeldPage(t, "rig studio", serve(f.d, holdLocal, http.MethodGet, companionRigStudioRoute, ""))
	assertHeldSubresource(t, "state-machine reference", serve(f.d, holdLocal, http.MethodGet, companionStateMachineReferenceRoute, ""))
	inject := serveHoldInject()
	assertHeldSubresource(t, "web inject", inject)
	if embedded, _ := dashboardFS.ReadFile("assets/webinject.js"); bytes.Contains(inject.Body.Bytes(), embedded[:min(64, len(embedded))]) {
		t.Fatal("held web inject served embedded bytes")
	}
	if _, err := webAssetFor(wsdevassets.Current(), "webframe.js"); !errors.Is(err, wsdevassets.ErrHeld) {
		t.Fatalf("webframe while held = %v", err)
	}
	if _, err := generatedAssetFor(wsdevassets.Current(), insightsPageModule); !errors.Is(err, wsdevassets.ErrHeld) {
		t.Fatalf("generated module while held = %v", err)
	}
	if last := lastLiveBuildError(); last != nil && strings.Contains(last.Message, "held") {
		t.Fatalf("hold recorded as build error: %#v", last)
	}
	if err := os.WriteFile(path, good, 0o644); err != nil {
		t.Fatal(err)
	}
	waitHeld(t, false)
	wstestutil.Wait(t, "routes recover after the hold clears", func() (bool, string) {
		for _, route := range []string{insightsPageRoute + "?frame=1", companionRigStudioRoute, companionStateMachineReferenceRoute} {
			if w := serve(f.d, holdLocal, http.MethodGet, route, ""); w.Code != 200 {
				return false, fmt.Sprintf("%s=%d", route, w.Code)
			}
		}
		if w := serveHoldInject(); w.Code != 200 {
			return false, fmt.Sprintf("inject=%d", w.Code)
		}
		return true, ""
	})
}

// heldCopiedSource mounts a copied live tree, env-style, whose dashboard
// assets named in conflicted carry conflict markers (plus a conflicted file
// whose name needs escaping, which sorts first in the reason), so the mount
// is held and every route is cold. It returns the hold status.
func heldCopiedSource(t *testing.T, conflicted ...string) wsdevassets.PublicationStatus {
	t.Helper()
	root, dash := copyLiveTree(t)
	for _, name := range conflicted {
		raw, err := os.ReadFile(dash(name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dash(name), append(append([]byte(nil), raw...), "\n"+holdConflict...), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(dash("a&b-hold.js"), []byte(holdConflict), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := EnableDevAssets(root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { wsdevassets.Revert() })
	status := wsdevassets.CurrentStatus()
	if !status.Held || !strings.Contains(status.HoldReason, "a&b-hold.js") {
		t.Fatalf("dirty startup status = %+v", status)
	}
	return status
}

// TestDevHoldColdHashedModuleRoute pins (8024) for hashed generated-module
// routes: a module cold on the held revision answers 503 text/plain
// no-store through the /s/ dispatcher, never a 404, the conflicted bytes,
// or the embedded module.
func TestDevHoldColdHashedModuleRoute(t *testing.T) {
	f := startPageFixture(t)
	heldCopiedSource(t, "generated/textfile-classic.mjs")
	embeddedName, embedded := textFileOnce()
	for _, route := range []string{"/s/" + embeddedName, "/s/textfile-0123456789ab.mjs"} {
		w := serve(f.d, holdLocal, http.MethodGet, route, "")
		assertHeldSubresource(t, route, w)
		if bytes.Contains(w.Body.Bytes(), embedded[:min(64, len(embedded))]) {
			t.Fatalf("%s served embedded module bytes", route)
		}
	}
}

// TestDevHoldWebFrameRouteCold pins the held, cold web card wrapper: 503
// in a framable wrapper (SAMEORIGIN, frame-ancestors 'self', no-store) with
// the escaped hold reason and a /dev/ems link, never the conflicted script.
func TestDevHoldWebFrameRouteCold(t *testing.T) {
	u := startWebUpstream(t)
	f := startPageFixture(t)
	reg, _ := webDevProxy(t, f, u)
	status := heldCopiedSource(t, "webframe.js")
	headers := map[string]string{"Host": "127.0.0.1:" + strconv.Itoa(f.d.Endpoint().Port)}
	for k, v := range webFrameHeaders {
		headers[k] = v
	}
	code, h, page := webGet(t, f.base+"/s/livesession/web/"+reg.ID+"?p=/app", headers)
	if code != http.StatusServiceUnavailable || h.Get("Cache-Control") != "no-store" || h.Get("X-Frame-Options") != "SAMEORIGIN" ||
		webCSPDirective(h.Get("Content-Security-Policy"), "frame-ancestors") != "frame-ancestors 'self'" {
		t.Fatalf("held web frame = %d %v %q", code, h, page)
	}
	reason := "dev assets: live source held: " + status.HoldReason
	if !strings.Contains(page, html.EscapeString(reason)) || strings.Contains(page, "a&b-hold.js") || strings.Contains(page, "<<<<<<<") ||
		!strings.Contains(page, `href="/dev/ems" target="_top"`) || strings.Contains(page, "<iframe") {
		t.Fatalf("held web frame body = %q", page)
	}
}

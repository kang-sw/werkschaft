package wsdashboard

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

type companionSMRecord struct {
	name  string
	event companionStudioEvent
}

func companionSMRecords(t *testing.T, f companionClipFixture, after int64) []companionSMRecord {
	t.Helper()
	_, records, _ := f.d.companionStudioHub(companionClipTestPack).since(after)
	var out []companionSMRecord
	for _, record := range records {
		var event companionStudioEvent
		if err := json.Unmarshal(record.data, &event); err != nil {
			t.Fatal(err)
		}
		out = append(out, companionSMRecord{record.name, event})
	}
	return out
}

// requireCompanionSMEvent checks that exactly one state-machine event was
// published after seq, under the given explicit name and source.
func requireCompanionSMEvent(t *testing.T, f companionClipFixture, seq int64, name, source string) companionStudioEvent {
	t.Helper()
	var found []companionSMRecord
	for _, rec := range companionSMRecords(t, f, seq) {
		if rec.event.Key == companionStateMachineKey {
			found = append(found, rec)
		}
	}
	if len(found) != 1 {
		t.Fatalf("state-machine events after %d: %+v", seq, found)
	}
	ev := found[0].event
	if found[0].name != name || ev.Source != source || ev.Path != companionStateMachineFile || ev.PackID != companionClipTestPack ||
		ev.ETag != f.rev(t) || (name == companionStudioSMError) != (ev.Error != "") {
		t.Fatalf("event %s %+v (rev %s), want %s from %s", found[0].name, ev, f.rev(t), name, source)
	}
	return ev
}

func companionSMPut(f companionClipFixture, id, rev, contentType string, body []byte) *httptest.ResponseRecorder {
	r := authRequest("PUT", companionPacksRoute+"/"+id+"/state-machine", string(body))
	r.AddCookie(f.cookie)
	r.Header.Set("Origin", companionTestOrigin)
	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}
	if rev != "" {
		r.Header.Set("If-Match", `"`+rev+`"`)
	}
	return authServe(f.d, r)
}

func companionSMLan(t *testing.T, f companionClipFixture, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	token, err := f.d.lanToken()
	if err != nil {
		t.Fatal(err)
	}
	r := authRequest(method, path, body)
	r.Host, r.RemoteAddr = "192.0.2.1:43210", "192.0.2.2:1234"
	r.AddCookie(&http.Cookie{Name: lanTokenCookie, Value: token})
	r.Header.Set("Origin", "http://"+r.Host)
	r.Header.Set("Content-Type", "text/javascript")
	r.Header.Set("If-Match", `"x"`)
	return authServe(f.d, r)
}

var companionSMNonce = regexp.MustCompile(`<script(?: type="module")? nonce="([0-9a-f]{32})">`)

func TestCompanionStateMachineSandboxBridge(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	if w := companionTestRequest(f.d, nil, "GET", companionStateMachineSandboxRoute, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated sandbox: %d", w.Code)
	}
	_, moduleErr := generatedAsset(companionStateMachineBridge)
	seen := map[string]bool{}
	for range 2 {
		w := companionTestRequest(f.d, f.cookie, "GET", companionStateMachineSandboxRoute, "")
		if w.Code != http.StatusOK {
			t.Fatalf("sandbox: %d %s", w.Code, w.Body)
		}
		m := companionSMNonce.FindStringSubmatch(w.Body.String())
		if m == nil || seen[m[1]] {
			t.Fatalf("body nonce missing or reused:\n%s", w.Body)
		}
		seen[m[1]] = true
		h := w.Header()
		want := "sandbox allow-scripts; default-src 'none'; script-src 'nonce-" + m[1] + "' blob:; worker-src blob:; connect-src 'none'"
		if h.Get("Content-Security-Policy") != want || h.Get("X-Content-Type-Options") != "nosniff" ||
			h.Get("Cache-Control") != "no-store" || h.Get("Content-Type") != "text/html; charset=utf-8" {
			t.Fatalf("sandbox headers %v", h)
		}
		if errors.Is(moduleErr, fs.ErrNotExist) && !strings.Contains(w.Body.String(), `error:"bridge unavailable"`) {
			t.Fatalf("absent bridge module without fallback:\n%s", w.Body)
		}
	}

	script, module := companionStateMachineBridgeScript([]byte("const a = '</SCRIPT><img>'; const b = '</script >';"), nil)
	if !module || strings.Contains(strings.ToLower(script), "</script") || strings.Count(script, `<\/script`) != 2 {
		t.Fatalf("bridge close tags not escaped: %s", script)
	}
	for _, tc := range []struct {
		data []byte
		err  error
	}{{[]byte("a <!-- b"), nil}, {nil, fs.ErrNotExist}} {
		script, module := companionStateMachineBridgeScript(tc.data, tc.err)
		if module || script != `parent.postMessage({type:"ready",generationId:0,ok:false,error:"bridge unavailable",durationMs:0},"*");` {
			t.Fatalf("fallback for %q %v: %s", tc.data, tc.err, script)
		}
	}
}

func TestCompanionStateMachineReferenceRoute(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	w := companionTestRequest(f.d, f.cookie, "GET", companionStateMachineReferenceRoute, "")
	disk, err := os.ReadFile(filepath.Join("assets", "companion", "state-machine", "reference.js"))
	if err != nil {
		t.Fatal(err)
	}
	h := w.Header()
	if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), disk) || h.Get("Content-Type") != companionStateMachineType ||
		h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Content-Security-Policy") != "default-src 'none'; sandbox" {
		t.Fatalf("reference.js: %d %v", w.Code, h)
	}
}

func TestCompanionStateMachineDefaultRoute(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	base := companionBase()
	for _, query := range []string{"", "?rev=" + base.scriptDigest} {
		w := companionTestRequest(f.d, f.cookie, "GET", companionDefaultStateMachineRoute+query, "")
		h := w.Header()
		wantCache := "private, no-cache"
		if query != "" {
			wantCache = "private, max-age=31536000, immutable"
		}
		if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), base.script) ||
			h.Get("ETag") != "\""+base.scriptDigest+"\"" || h.Get(companionScriptDigestHeader) != base.scriptDigest ||
			h.Get("Content-Type") != companionStateMachineType || h.Get("X-Content-Type-Options") != "nosniff" ||
			h.Get("Content-Security-Policy") != companionStateMachineScriptCSP || h.Get("Cache-Control") != wantCache {
			t.Fatalf("default script GET: %d %v", w.Code, h)
		}
	}
	for _, method := range []string{"HEAD", "POST", "PUT", "DELETE"} {
		w := companionTestRequest(f.d, f.cookie, method, companionDefaultStateMachineRoute, "")
		if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != "GET" {
			t.Fatalf("default script %s: %d %v", method, w.Code, w.Header())
		}
	}
	r := authRequest("GET", companionDefaultStateMachineRoute, "")
	r.AddCookie(f.cookie)
	r.Header.Set("If-None-Match", "\""+base.scriptDigest+"\"")
	if w := authServe(f.d, r); w.Code != http.StatusNotModified || w.Body.Len() != 0 {
		t.Fatalf("conditional GET: %d %s", w.Code, w.Body)
	}
	for _, query := range []string{"?rev=stale", "?rev=" + base.scriptDigest + "&rev=" + base.scriptDigest} {
		w := companionTestRequest(f.d, f.cookie, "GET", companionDefaultStateMachineRoute+query, "")
		if w.Code != http.StatusConflict || w.Header().Get("X-Companion-Current-Rev") != base.scriptDigest {
			t.Fatalf("stale default revision: %d %v", w.Code, w.Header())
		}
	}
}

func TestCompanionStateMachineScriptRoute(t *testing.T) {
	f := newCompanionClipFixture(t, companionSMManifestExtra(companionStateMachineFile))
	companionTestWriteFile(t, f.dir, companionStateMachineFile, []byte(companionSMTestScript))
	rev := f.rev(t)
	path := companionPacksRoute + "/studio/state-machine"
	w := companionTestRequest(f.d, f.cookie, "GET", path+"?rev="+rev, "")
	h := w.Header()
	if w.Code != http.StatusOK || w.Body.String() != companionSMTestScript || h.Get("ETag") != `"`+rev+`"` ||
		h.Get("Content-Type") != companionStateMachineType || h.Get("X-Content-Type-Options") != "nosniff" ||
		h.Get("Content-Security-Policy") != "default-src 'none'; sandbox" || !strings.Contains(h.Get("Cache-Control"), "immutable") ||
		h.Get(companionScriptDigestHeader) != companionScriptDigest([]byte(companionSMTestScript)) {
		t.Fatalf("script GET: %d %v %q", w.Code, h, w.Body)
	}
	if w := companionTestRequest(f.d, f.cookie, "GET", path+"?rev=stale", ""); w.Code != http.StatusConflict || w.Header().Get("X-Companion-Current-Rev") != rev {
		t.Fatalf("stale rev: %d", w.Code)
	}
	// The passive asset route still refuses scripts.
	if w := companionTestRequest(f.d, f.cookie, "GET", companionPacksRoute+"/studio/assets/state-machine.js", ""); w.Code != http.StatusNotFound {
		t.Fatalf("passive asset route served a script: %d", w.Code)
	}
	if err := os.Remove(filepath.Join(f.dir, companionStateMachineFile)); err != nil {
		t.Fatal(err)
	}
	f.d.companionPacks.reload(f.opts())
	if sm := f.pack(t, companionClipTestPack).info.StateMachine; sm == nil || !sm.Missing {
		t.Fatalf("missing script info %+v", sm)
	}
	if w := companionTestRequest(f.d, f.cookie, "GET", path, ""); w.Code != http.StatusNotFound {
		t.Fatalf("missing script GET: %d", w.Code)
	}
	plain := newCompanionClipFixture(t, "")
	_ = plain.rev(t)
	if w := companionTestRequest(plain.d, plain.cookie, "GET", path, ""); w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), companionBase().script) {
		t.Fatalf("inherited script GET: %d", w.Code)
	}
}

func TestCompanionStateMachinePutGates(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	rev := f.rev(t)
	before := f.file(t, companionManifestName)
	script := []byte(companionSMTestScript)
	path := companionPacksRoute + "/studio/state-machine"
	if w := companionSMLan(t, f, "PUT", path, companionSMTestScript); w.Code != http.StatusForbidden {
		t.Fatalf("LAN PUT: %d", w.Code)
	}
	r := authRequest("PUT", path, companionSMTestScript)
	r.AddCookie(f.cookie)
	r.Header.Set("Origin", "http://evil.test")
	r.Header.Set("Content-Type", "text/javascript")
	r.Header.Set("If-Match", `"`+rev+`"`)
	if w := authServe(f.d, r); w.Code != http.StatusForbidden {
		t.Fatalf("cross-origin PUT: %d", w.Code)
	}
	checks := []struct {
		name, id, rev, ctype string
		body                 []byte
		want                 int
	}{
		{"wrong type", "studio", rev, "text/plain", script, http.StatusUnsupportedMediaType},
		{"no type", "studio", rev, "", script, http.StatusUnsupportedMediaType},
		{"no If-Match", "studio", "", "text/javascript", script, http.StatusPreconditionRequired},
		{"stale If-Match", "studio", "stale", "text/javascript", script, http.StatusPreconditionFailed},
		{"unknown pack", "nope", rev, "text/javascript", script, http.StatusNotFound},
		{"over 64 KiB", "studio", rev, "text/javascript", bytes.Repeat([]byte("/"), companionStateMachineCap+1), http.StatusRequestEntityTooLarge},
		{"invalid UTF-8", "studio", rev, "text/javascript", []byte("a\xff"), http.StatusBadRequest},
		{"NUL byte", "studio", rev, "application/javascript", []byte("a\x00"), http.StatusBadRequest},
	}
	for _, tc := range checks {
		w := companionSMPut(f, tc.id, tc.rev, tc.ctype, tc.body)
		if w.Code != tc.want {
			t.Errorf("%s: %d %s, want %d", tc.name, w.Code, w.Body, tc.want)
		}
		if tc.want == http.StatusPreconditionFailed && w.Header().Get("X-Companion-Current-Rev") != rev {
			t.Errorf("%s: no current revision header", tc.name)
		}
	}
	f.absent(t, companionStateMachineFile)
	if !bytes.Equal(f.file(t, companionManifestName), before) || f.rev(t) != rev {
		t.Fatal("a refused PUT changed the pack")
	}

	origin, _ := json.Marshal(companionSidecar{Source: "https://example.invalid/packs.zip", Kind: "zip", Version: "1"})
	companionTestWriteFile(t, f.dir, companionSidecarName, origin)
	f.d.companionPacks.reload(f.opts())
	if w := companionSMPut(f, "studio", f.rev(t), "text/javascript", script); w.Code != http.StatusConflict {
		t.Fatalf("upstream pack PUT: %d %s", w.Code, w.Body)
	}
	f.absent(t, companionStateMachineFile)
}

func TestCompanionStateMachinePutWritesScriptAndManifest(t *testing.T) {
	cases := []struct{ name, extra, wantProps string }{
		{"props added when absent", "", `"props": []`},
		{"existing props kept", `,"props":["keep"]`, `"props": ["keep"]`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newCompanionClipFixture(t, `,"future":{"keep":[1, 2]}`+tc.extra)
			companionStudioBind(t, f)
			seq := companionStudioSeq(f)
			w := companionSMPut(f, "studio", f.rev(t), "text/javascript; charset=utf-8", []byte(companionSMTestScript))
			if w.Code != http.StatusOK {
				t.Fatalf("PUT: %d %s", w.Code, w.Body)
			}
			var resp struct {
				OK     bool   `json:"ok"`
				PackID string `json:"packId"`
				ETag   string `json:"etag"`
				Bytes  int    `json:"bytes"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || !resp.OK || resp.PackID != "studio" ||
				resp.ETag != f.rev(t) || resp.Bytes != len(companionSMTestScript) {
				t.Fatalf("PUT response %s", w.Body)
			}
			if string(f.file(t, companionStateMachineFile)) != companionSMTestScript {
				t.Fatal("script not written")
			}
			manifest := string(f.file(t, companionManifestName))
			if !strings.Contains(manifest, `"stateMachine": "state-machine.js"`) || strings.Count(manifest, `"props"`) != 1 ||
				!strings.Contains(manifest, tc.wantProps) || !strings.Contains(manifest, `"future": {"keep":[1, 2]}`) {
				t.Fatalf("manifest:\n%s", manifest)
			}
			requireCompanionSMEvent(t, f, seq, companionStudioSMUpdated, "put")
			if sm := f.pack(t, companionClipTestPack).info.StateMachine; sm == nil || !sm.usable() || sm.Bytes != len(companionSMTestScript) {
				t.Fatalf("pack info %+v", sm)
			}
			if got := companionTestRequest(f.d, f.cookie, "GET", companionPacksRoute+"/studio/state-machine?rev="+resp.ETag, ""); got.Body.String() != companionSMTestScript {
				t.Fatalf("GET after PUT: %d %q", got.Code, got.Body)
			}

			// A second PUT rewrites only the script; pack.json is already in shape.
			seq = companionStudioSeq(f)
			edited := companionSMTestScript + "// v2\n"
			if w := companionSMPut(f, "studio", resp.ETag, "application/javascript", []byte(edited)); w.Code != http.StatusOK {
				t.Fatalf("second PUT: %d %s", w.Code, w.Body)
			}
			if string(f.file(t, companionManifestName)) != manifest || string(f.file(t, companionStateMachineFile)) != edited || f.rev(t) == resp.ETag {
				t.Fatal("second PUT did not replace only the script")
			}
			requireCompanionSMEvent(t, f, seq, companionStudioSMUpdated, "put")
			f.d.companionPacks.reload(f.opts())
			if !bytes.Equal(f.pack(t, companionClipTestPack).assets[companionStateMachineFile], []byte(edited)) {
				t.Fatal("reload does not see the written script")
			}
		})
	}
}

func TestCompanionStateMachineNotify(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	session := companionStudioBind(t, f)
	seq := companionStudioSeq(f)
	companionTestWriteFile(t, f.dir, companionStateMachineFile, []byte(companionSMTestScript))
	if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err != nil {
		t.Fatal(err)
	}
	manifest := string(f.file(t, companionManifestName))
	if !strings.Contains(manifest, `"stateMachine": "state-machine.js"`) || !strings.Contains(manifest, `"props": []`) {
		t.Fatalf("agent script not referenced:\n%s", manifest)
	}
	requireCompanionSMEvent(t, f, seq, companionStudioSMUpdated, "agent")
	if !bytes.Equal(f.pack(t, companionClipTestPack).assets[companionStateMachineFile], []byte(companionSMTestScript)) {
		t.Fatal("snapshot did not adopt the script")
	}

	// Unchanged: no event.
	seq = companionStudioSeq(f)
	if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err != nil {
		t.Fatal(err)
	}
	if recs := companionSMRecords(t, f, seq); len(recs) != 0 {
		t.Fatalf("unchanged script published %+v", recs)
	}

	// A broken edit keeps the last good script and reports the error once.
	seq = companionStudioSeq(f)
	companionTestWriteFile(t, f.dir, companionStateMachineFile, []byte("export const a = 1;\x00"))
	if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err == nil || !strings.Contains(err.Error(), "NUL") {
		t.Fatalf("broken script error: %v", err)
	}
	ev := requireCompanionSMEvent(t, f, seq, companionStudioSMError, "agent")
	if !strings.Contains(ev.Error, "NUL") {
		t.Fatalf("error event %+v", ev)
	}
	if got := companionTestRequest(f.d, f.cookie, "GET", companionPacksRoute+"/studio/state-machine", ""); got.Body.String() != companionSMTestScript {
		t.Fatalf("last good script not served: %q", got.Body)
	}
	if ctx := f.d.CompanionStudioContext(session.ReplyID); !strings.Contains(ctx, "state-machine.js: state-machine.js: the script must not contain NUL bytes") {
		t.Fatalf("context lacks the script error:\n%s", ctx)
	}
	seq = companionStudioSeq(f)
	_ = f.d.NotifyCompanionStudioFiles(session.ReplyID)
	if recs := companionSMRecords(t, f, seq); len(recs) != 0 {
		t.Fatalf("persisting error re-published %+v", recs)
	}

	// Repair clears the validation entry.
	seq = companionStudioSeq(f)
	companionTestWriteFile(t, f.dir, companionStateMachineFile, []byte(companionSMTestScript+"// fixed\n"))
	if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err != nil {
		t.Fatal(err)
	}
	requireCompanionSMEvent(t, f, seq, companionStudioSMUpdated, "agent")
	if ctx := f.d.CompanionStudioContext(session.ReplyID); !strings.Contains(ctx, "last_validation_error: (none)") {
		t.Fatalf("repaired script still reported:\n%s", ctx)
	}
}

func TestCompanionStateMachineNotifyKeepsProps(t *testing.T) {
	f := newCompanionClipFixture(t, `,"props":["keep"]`)
	session := companionStudioBind(t, f)
	companionTestWriteFile(t, f.dir, companionStateMachineFile, []byte(companionSMTestScript))
	if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err != nil {
		t.Fatal(err)
	}
	manifest := string(f.file(t, companionManifestName))
	if strings.Count(manifest, `"props"`) != 1 || !strings.Contains(manifest, `"props": ["keep"]`) || !strings.Contains(manifest, `"stateMachine": "state-machine.js"`) {
		t.Fatalf("manifest:\n%s", manifest)
	}

	// A pack pointing stateMachine at another file is not Studio-authored.
	other := newCompanionClipFixture(t, `,"stateMachine":"brain.js"`)
	companionTestWriteFile(t, other.dir, "brain.js", []byte(companionSMTestScript))
	otherSession := companionStudioBind(t, other)
	seq := companionStudioSeq(other)
	before := other.file(t, companionManifestName)
	companionTestWriteFile(t, other.dir, companionStateMachineFile, []byte("// stray\n"))
	if err := other.d.NotifyCompanionStudioFiles(otherSession.ReplyID); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(other.file(t, companionManifestName), before) || len(companionSMRecords(t, other, seq)) != 0 {
		t.Fatal("non-canonical stateMachine pack was rewritten")
	}
}

func TestCompanionStateMachineValidationReport(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	path := companionStateMachineValidationRoute
	report := func(etag string, ok bool, extra string) []byte {
		raw, _ := json.Marshal(map[string]any{"packId": "studio", "etag": etag, "ok": ok})
		return append(raw[:len(raw)-1], []byte(extra+"}")...)
	}
	rev := f.rev(t)
	failure := report(rev, false, `,"steps":[{"kind":"tick"},{"kind":"event"},{"kind":"tick"}],"errors":["boom",{"message":"tick threw"}]`)
	if w := f.author("POST", path, "", failure); w.Code != http.StatusNotFound {
		t.Fatalf("unbound pack: %d %s", w.Code, w.Body)
	}
	session := companionStudioBind(t, f)
	if w := companionSMLan(t, f, "POST", path, string(failure)); w.Code != http.StatusForbidden {
		t.Fatalf("LAN report: %d", w.Code)
	}
	r := authRequest("POST", path, string(failure))
	r.AddCookie(f.cookie)
	r.Header.Set("Origin", "http://evil.test")
	if w := authServe(f.d, r); w.Code != http.StatusForbidden {
		t.Fatalf("cross-origin report: %d", w.Code)
	}
	if w := f.author("POST", path, "", []byte(`{"packId":"studio"}`)); w.Code != http.StatusBadRequest {
		t.Fatalf("report without ok: %d", w.Code)
	}
	big := report(rev, false, `,"steps":[],"errors":["`+strings.Repeat("x", companionStateMachineReportCap)+`"]`)
	if w := f.author("POST", path, "", big); w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized report: %d", w.Code)
	}
	if w := f.author("GET", path, "", nil); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET report: %d", w.Code)
	}

	if w := f.author("POST", path, "", report("stale", false, `,"steps":[],"errors":["old"]`)); w.Code != http.StatusNoContent {
		t.Fatalf("stale report: %d", w.Code)
	}
	if ctx := f.d.CompanionStudioContext(session.ReplyID); !strings.Contains(ctx, "last_validation_error: (none)") {
		t.Fatalf("stale report recorded:\n%s", ctx)
	}
	if w := f.author("POST", path, "", failure); w.Code != http.StatusNoContent {
		t.Fatalf("failure report: %d %s", w.Code, w.Body)
	}
	if ctx := f.d.CompanionStudioContext(session.ReplyID); !strings.Contains(ctx, "last_validation_error: state-machine.js: sandbox smoke run failed after 3 steps: boom; tick threw") {
		t.Fatalf("failure not in context:\n%s", ctx)
	}
	if w := f.author("POST", path, "", report(rev, true, `,"steps":[],"errors":[]`)); w.Code != http.StatusNoContent {
		t.Fatalf("ok report: %d", w.Code)
	}
	if ctx := f.d.CompanionStudioContext(session.ReplyID); !strings.Contains(ctx, "last_validation_error: (none)") {
		t.Fatalf("ok report did not clear:\n%s", ctx)
	}

	// A pack that is no longer authorable refuses the report outright.
	origin, _ := json.Marshal(companionSidecar{Source: "https://example.invalid/packs.zip", Kind: "zip", Version: "1"})
	companionTestWriteFile(t, f.dir, companionSidecarName, origin)
	f.d.companionPacks.reload(f.opts())
	if w := f.author("POST", path, "", report(f.rev(t), false, `,"steps":[],"errors":["upstream"]`)); w.Code != http.StatusConflict {
		t.Fatalf("upstream pack report: %d %s", w.Code, w.Body)
	}
}

// A clip or pack.json save moves the pack-wide rev while the script is
// unchanged: a report keyed by the served script's digest still lands, and a
// digest of another script is dropped.
func TestCompanionStateMachineValidationDigest(t *testing.T) {
	f := newCompanionClipFixture(t, companionSMManifestExtra(companionStateMachineFile))
	companionTestWriteFile(t, f.dir, companionStateMachineFile, []byte(companionSMTestScript))
	session := companionStudioBind(t, f)
	served := f.rev(t)
	w := companionTestRequest(f.d, f.cookie, "GET", companionPacksRoute+"/studio/state-machine?rev="+served, "")
	digest := w.Header().Get(companionScriptDigestHeader)
	if w.Code != http.StatusOK || digest != companionScriptDigest([]byte(companionSMTestScript)) || len(digest) != 64 {
		t.Fatalf("script GET digest %d %q", w.Code, digest)
	}
	companionTestWriteFile(t, f.dir, companionManifestName, append(f.file(t, companionManifestName), '\n'))
	f.d.companionPacks.reload(f.opts())
	if f.rev(t) == served {
		t.Fatal("the pack.json edit did not move the pack rev")
	}
	report := func(digest, message string) []byte {
		raw, _ := json.Marshal(map[string]any{"packId": "studio", "etag": served, "digest": digest, "ok": false, "steps": []any{}, "errors": []string{message}})
		return raw
	}
	path := companionStateMachineValidationRoute
	if w := f.author("POST", path, "", report(strings.Repeat("0", 64), "other script")); w.Code != http.StatusNoContent {
		t.Fatalf("foreign digest: %d %s", w.Code, w.Body)
	}
	if ctx := f.d.CompanionStudioContext(session.ReplyID); !strings.Contains(ctx, "last_validation_error: (none)") {
		t.Fatalf("a report for another script was recorded:\n%s", ctx)
	}
	legacy, _ := json.Marshal(map[string]any{"packId": "studio", "etag": served, "ok": false, "steps": []any{}, "errors": []string{"legacy"}})
	if w := f.author("POST", path, "", legacy); w.Code != http.StatusNoContent {
		t.Fatalf("legacy stale report: %d", w.Code)
	}
	if ctx := f.d.CompanionStudioContext(session.ReplyID); strings.Contains(ctx, "legacy") {
		t.Fatalf("a digest-less report at an old rev was recorded:\n%s", ctx)
	}
	if w := f.author("POST", path, "", report(digest, "kept after the rev bump")); w.Code != http.StatusNoContent {
		t.Fatalf("digest report: %d %s", w.Code, w.Body)
	}
	if ctx := f.d.CompanionStudioContext(session.ReplyID); !strings.Contains(ctx, "kept after the rev bump") {
		t.Fatalf("the digest-keyed report was dropped by a non-script rev bump:\n%s", ctx)
	}
}

// A PUT whose pack.json write fails restores a state-machine.js that was on
// disk before (unreferenced by the manifest) instead of deleting it.
func TestCompanionStateMachinePutRollbackRestoresPriorScript(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	stray := []byte("// the agent's draft, not referenced yet\n")
	companionTestWriteFile(t, f.dir, companionStateMachineFile, stray)
	before := f.file(t, companionManifestName)
	f.d.companionPacks.fault = func(op, name string) error {
		if op == "rename" && name == companionManifestName {
			return errors.New("injected pack.json failure")
		}
		return nil
	}
	if w := companionSMPut(f, "studio", f.rev(t), "text/javascript", []byte(companionSMTestScript)); w.Code != http.StatusInternalServerError ||
		!strings.Contains(w.Body.String(), "rolled back") {
		t.Fatalf("PUT with a failing pack.json: %d %s", w.Code, w.Body)
	}
	if got := f.file(t, companionStateMachineFile); !bytes.Equal(got, stray) {
		t.Fatalf("prior script not restored: %q", got)
	}
	if !bytes.Equal(f.file(t, companionManifestName), before) {
		t.Fatal("pack.json changed")
	}

	// Without a prior file the new script is removed again.
	clean := newCompanionClipFixture(t, "")
	clean.d.companionPacks.fault = f.d.companionPacks.fault
	if w := companionSMPut(clean, "studio", clean.rev(t), "text/javascript", []byte(companionSMTestScript)); w.Code != http.StatusInternalServerError {
		t.Fatalf("PUT with a failing pack.json: %d %s", w.Code, w.Body)
	}
	clean.absent(t, companionStateMachineFile)
}

func TestCompanionStudioEventNameIsExplicit(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	seq := companionStudioSeq(f)
	// The name is the caller's, never derived from the payload's error field.
	f.d.publishCompanionStudio(companionStudioSMError, companionStudioEvent{PackID: "studio", Key: companionStateMachineKey})
	f.d.publishCompanionStudio(companionStudioClipEventName(companionStudioEvent{Error: "x"}), companionStudioEvent{PackID: "studio", Key: "k", Error: "x"})
	_ = f.d.companionStudioScanFailed("studio", "rev", errors.New("scan"))
	recs := companionSMRecords(t, f, seq)
	if len(recs) != 3 || recs[0].name != companionStudioSMError || recs[1].name != companionStudioClipError || recs[2].name != companionStudioClipError {
		t.Fatalf("event names %+v", recs)
	}
	var raw map[string]any
	_, records, _ := f.d.companionStudioHub("studio").since(seq)
	if err := json.Unmarshal(records[0].data, &raw); err != nil || raw["key"] != companionStateMachineKey {
		t.Fatalf("key field dropped: %s", records[0].data)
	}
}

package wsdashboard

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

const expectedPreTicketVrmRuntimeSHA256 = "5145d8be88c31867819dfba084ccee1308e4bc93f2f69eb3cc84194af5309b75"

const (
	maxRigStudioRuntimeGzipBytes = 360 * 1024
	maxSharedPlaybackBytes       = 24 * 1024
)

func TestCompanionRigStudioBundleIsolationAndCaps(t *testing.T) {
	// 1. Main dashboard VRM runtime must stay byte-identical to pre-ticket SHA-256.
	_, vrmBytes := CompanionVrmAsset()
	sum := sha256.Sum256(vrmBytes)
	gotSHA := hex.EncodeToString(sum[:])
	if gotSHA != expectedPreTicketVrmRuntimeSHA256 {
		t.Fatalf("companion-vrm-runtime.mjs SHA-256 drifted:\ngot:  %s\nwant: %s", gotSHA, expectedPreTicketVrmRuntimeSHA256)
	}

	// 2. Studio runtime bundle exists, has content-hashed name, and stays <= 360 KiB gzip.
	studioName, studioBytes := CompanionRigStudioAsset()
	if !strings.HasPrefix(studioName, "companion-rig-studio-") || !strings.HasSuffix(studioName, ".mjs") {
		t.Fatalf("unexpected studio runtime asset name: %q", studioName)
	}
	var gzBuf bytes.Buffer
	gzw, err := gzip.NewWriterLevel(&gzBuf, gzip.BestCompression)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := gzw.Write(studioBytes); err != nil {
		t.Fatal(err)
	}
	if err := gzw.Close(); err != nil {
		t.Fatal(err)
	}
	if gzBuf.Len() > maxRigStudioRuntimeGzipBytes {
		t.Fatalf("companion-rig-studio-runtime.mjs gzip size %d exceeds %d bytes", gzBuf.Len(), maxRigStudioRuntimeGzipBytes)
	}

	// 3. No rig-studio file may appear in companionScriptFiles or dashboard.tmpl.
	for _, f := range companionScriptFiles {
		if strings.Contains(f, "rig-studio") || strings.Contains(f, "rig_studio") {
			t.Fatalf("studio-only file %q leaked into companionScriptFiles", f)
		}
	}
	dashTmpl, err := embeddedDashboardAsset("dashboard.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(dashTmpl), "rig-studio") || strings.Contains(string(dashTmpl), "rig_studio") {
		t.Fatalf("studio-only reference leaked into dashboard.tmpl")
	}

	// 4. Shared playback modules (vrm-clip + vrm-ik) stay <= 24 KiB combined unminified.
	clipBytes, err := embeddedDashboardAsset("dashboard-companion-vrm-clip.js")
	if err != nil {
		t.Fatal(err)
	}
	ikBytes, err := embeddedDashboardAsset("dashboard-companion-vrm-ik.js")
	if err != nil {
		t.Fatal(err)
	}
	combined := len(clipBytes) + len(ikBytes)
	if combined > maxSharedPlaybackBytes {
		t.Fatalf("vrm-clip.js (%d) + vrm-ik.js (%d) = %d bytes exceeds %d byte cap",
			len(clipBytes), len(ikBytes), combined, maxSharedPlaybackBytes)
	}
	t.Logf("studio runtime gzip=%d bytes (cap %d), shared playback=%d bytes (cap %d)",
		gzBuf.Len(), maxRigStudioRuntimeGzipBytes, combined, maxSharedPlaybackBytes)
}

func TestCompanionRigStudioRouteSecurityAndRendering(t *testing.T) {
	wsdevassets.Revert()

	// 0. companionRigStudioScriptFiles includes pip.js before stage.js and every listed script exists in dashboardFS.
	pipIdx, stageIdx := -1, -1
	for i, name := range companionRigStudioScriptFiles {
		raw, err := dashboardFS.ReadFile("assets/" + name)
		if err != nil || len(raw) == 0 {
			t.Fatalf("companionRigStudioScriptFiles[%d] %q missing or empty in dashboardFS: %v", i, name, err)
		}
		if name == "dashboard-companion-rig-studio-pip.js" {
			pipIdx = i
		} else if name == "dashboard-companion-rig-studio-stage.js" {
			stageIdx = i
		}
	}
	if pipIdx < 0 || stageIdx < 0 || pipIdx >= stageIdx {
		t.Fatalf("expected dashboard-companion-rig-studio-pip.js (%d) before dashboard-companion-rig-studio-stage.js (%d) in companionRigStudioScriptFiles", pipIdx, stageIdx)
	}
	pipScriptBytes, err := dashboardFS.ReadFile("assets/dashboard-companion-rig-studio-pip.js")
	if err != nil {
		t.Fatal(err)
	}

	d := authFixture(t)
	d.lan = true
	cookie := authCookie(t, d)
	token, err := d.lanToken()
	if err != nil {
		t.Fatal(err)
	}

	// 1. Unauthenticated request -> 401.
	if w := authServe(d, authRequest(http.MethodGet, companionRigStudioRoute+"?pack=demo", "")); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want 401", w.Code)
	}

	// 2. Non-local viewer (authenticated via LAN token) -> 404.
	reqRemote := authRequest(http.MethodGet, companionRigStudioRoute+"?pack=demo", "")
	reqRemote.Host, reqRemote.RemoteAddr = "192.0.2.1:43210", "192.0.2.2:51234"
	reqRemote.AddCookie(&http.Cookie{Name: lanTokenCookie, Value: token})
	if w := authServe(d, reqRemote); w.Code != http.StatusNotFound {
		t.Fatalf("non-local viewer status = %d, want 404", w.Code)
	}

	// 3. Local viewer -> 200 (even for unknown pack: renders in-page error state),
	//    CSP has frame-ancestors 'none' and unique per-response nonce.
	nonceRe := regexp.MustCompile(`script-src 'nonce-([0-9a-f]{32})' 'self'`)
	var nonces []string
	studioAssetName, studioAssetData := CompanionRigStudioAsset()
	for i := 0; i < 2; i++ {
		req := authRequest(http.MethodGet, companionRigStudioRoute+"?pack=nonexistent_pack", "")
		req.AddCookie(cookie)
		rec := authServe(d, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("local viewer (unknown pack) status = %d, want 200", rec.Code)
		}
		csp := rec.Header().Get("Content-Security-Policy")
		if !strings.Contains(csp, "frame-src 'self';") {
			t.Fatalf("CSP missing Studio frame-src: %q", csp)
		}
		if !strings.Contains(csp, "frame-ancestors 'none'") {
			t.Fatalf("CSP missing frame-ancestors 'none': %q", csp)
		}
		m := nonceRe.FindStringSubmatch(csp)
		if len(m) != 2 {
			t.Fatalf("CSP missing script-src nonce: %q", csp)
		}
		if !strings.Contains(csp, "style-src 'nonce-"+m[1]+"'") {
			t.Fatalf("CSP missing matching style-src nonce: %q", csp)
		}
		body := rec.Body.String()
		if !strings.Contains(body, "/s/"+studioAssetName) {
			t.Fatalf("studio page missing hashed runtime URL /s/%s", studioAssetName)
		}
		if !strings.Contains(body, `nonce="`+m[1]+`"`) {
			t.Fatalf("studio page scripts/styles missing matching nonce %s", m[1])
		}
		if !strings.Contains(body, `id="pipView"`) {
			t.Fatalf("studio page missing #pipView element")
		}
		if !strings.Contains(body, `id="btnVpCreateOverride"`) {
			t.Fatalf("studio page missing #btnVpCreateOverride element")
		}
		if !strings.Contains(body, string(pipScriptBytes)) {
			t.Fatalf("studio page missing inlined dashboard-companion-rig-studio-pip.js script")
		}
		pipPos := strings.Index(body, "rigStudioPip")
		stagePos := strings.Index(body, "rigStudioStage")
		if pipPos < 0 || stagePos < 0 || pipPos >= stagePos {
			t.Fatalf("studio page expected rigStudioPip (%d) before rigStudioStage (%d)", pipPos, stagePos)
		}
		nonces = append(nonces, m[1])
	}
	if nonces[0] == nonces[1] {
		t.Fatalf("expected unique per-response CSP nonces, got identical %q", nonces[0])
	}

	// 4. Studio runtime served at hashed /s/companion-rig-studio-<hash>.mjs path.
	reqAsset := authRequest(http.MethodGet, "/s/"+studioAssetName, "")
	reqAsset.AddCookie(cookie)
	recAsset := authServe(d, reqAsset)
	if recAsset.Code != http.StatusOK {
		t.Fatalf("studio runtime status = %d, want 200", recAsset.Code)
	}
	if ct := recAsset.Header().Get("Content-Type"); !strings.Contains(ct, "javascript") {
		t.Fatalf("studio runtime Content-Type = %q, want javascript", ct)
	}
	if !bytes.Equal(recAsset.Body.Bytes(), studioAssetData) {
		t.Fatalf("studio runtime body mismatch (%d vs %d bytes)", recAsset.Body.Len(), len(studioAssetData))
	}
}

// The Studio-only boot discovers built-ins from the canonical embedded asset map.
func TestCompanionRigStudioAuthorBoot(t *testing.T) {
	src := rigStudioAuthorDevRoot(t)
	tmpl, err := companionRigStudioTmplFS.ReadFile("assets/companion-rig-studio.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	writeAsset := func(name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(src, devAssetDir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeAsset("companion-rig-studio.tmpl", tmpl)
	writeAsset("dashboard-companion-rig-studio.css", []byte("/* test */"))
	writeAsset("dashboard-titlebar.css", []byte("/* titlebar test */"))
	writeAsset("dashboard-companion-rig-studio-author.css", []byte("/* author test */"))
	writeAsset("dashboard-companion-rig-studio-layout.css", []byte("/* layout test */"))
	writeAsset("dashboard-companion-rig-studio-markup.css", []byte("/* markup test */"))
	for _, name := range companionRigStudioScriptFiles {
		writeAsset(name, []byte("// test script"))
	}
	var expected []string
	groups := map[string]bool{}
	for ref := range companionClipV2Std() {
		expected = append(expected, ref)
		group, _, _ := strings.Cut(strings.TrimPrefix(ref, "std:"), "/")
		groups[group] = true
	}
	sort.Strings(expected)
	for _, group := range []string{"motion", "pose", "hand", "fx"} {
		if !groups[group] {
			t.Fatalf("canonical inventory lacks %s group", group)
		}
	}
	for _, modulePresent := range []bool{false, true} {
		if modulePresent {
			writeRigStudioAuthorModule(t, src, "export const author = true;")
		}
		html, _, err := renderCompanionRigStudioPage(companionRigStudioBoot{Lang: "en", Theme: "dark", PackID: "demo", Version: "test"})
		if _, embeddedErr := generatedFS.ReadFile("assets/generated/" + companionRigStudioAuthorModule); !modulePresent && embeddedErr == nil {
			// A module carried by the binary is required in a live source too.
			if err == nil || !strings.Contains(err.Error(), companionRigStudioAuthorModule) {
				t.Fatalf("missing embedded-carried author module = %v", err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		match := regexp.MustCompile(`(?s)window\.WsRigStudioBoot\s*=\s*(\{.*?\});`).FindStringSubmatch(html)
		if len(match) != 2 {
			t.Fatal("Studio boot JSON missing")
		}
		var boot companionRigStudioBoot
		if err := json.Unmarshal([]byte(match[1]), &boot); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(boot.StdRefs, expected) {
			t.Fatalf("boot inventory = %v, want %v", boot.StdRefs, expected)
		}
		wantURL := ""
		if modulePresent {
			name, _ := companionRigStudioAuthorAsset()
			wantURL = "/s/" + name
		}
		if boot.AuthorURL != wantURL || boot.PackID != "demo" {
			t.Fatalf("Studio boot = %+v, want authorURL %q", boot, wantURL)
		}
	}
}

func TestCompanionRigStudioSentinelScriptFollowsTimeline(t *testing.T) {
	index := func(name string) int {
		for i, file := range companionRigStudioScriptFiles {
			if file == name {
				return i
			}
		}
		return -1
	}
	timeline, sentinel := index("dashboard-companion-rig-studio-timeline.js"), index("dashboard-companion-rig-studio-sentinel.js")
	if timeline < 0 || sentinel < timeline {
		t.Fatalf("sentinel script must load after timeline: timeline=%d sentinel=%d", timeline, sentinel)
	}
}

func TestCompanionRigStudioInitialTabAndActivePack(t *testing.T) {
	wsdevassets.Revert()
	f := newCompanionClipFixture(t, "")
	// Use the same in-memory global config snapshot as the dashboard shell.
	for _, selector := range []string{companionClipTestPack, "auto", "", "missing"} {
		f.d.companion.snapshot.Store(&companionConfigSnapshot{config: CompanionConfig{Pack: selector}, wake: make(chan struct{})})
		for _, tab := range []string{"timeline", "calibration", "sm", "simulator", "unknown", ""} {
			w := companionTestRequest(f.d, f.cookie, "GET", companionRigStudioRoute+"?pack=inspected&tab="+tab, "")
			if w.Code != 200 {
				t.Fatalf("page: %d %s", w.Code, w.Body)
			}
			match := regexp.MustCompile(`(?s)window\.WsRigStudioBoot\s*=\s*(\{.*?\});`).FindStringSubmatch(w.Body.String())
			if len(match) != 2 {
				t.Fatal("missing boot JSON")
			}
			var boot companionRigStudioBoot
			if err := json.Unmarshal([]byte(match[1]), &boot); err != nil {
				t.Fatal(err)
			}
			want := tab
			if tab == "simulator" {
				want = "sm"
			} else if tab == "unknown" {
				want = ""
			}
			active := ""
			if selector == companionClipTestPack || selector == "auto" {
				active = companionClipTestPack
			}
			if boot.InitialTab != want || boot.ActivePackID != active || boot.PackID != "inspected" {
				t.Fatalf("selector=%q tab=%q: %+v want tab=%q active=%q", selector, tab, boot, want, active)
			}
		}
	}
	empty := newCompanionRouteFixture(t)
	empty.d.companion.snapshot.Store(&companionConfigSnapshot{config: CompanionConfig{Pack: "auto"}, wake: make(chan struct{})})
	w := companionTestRequest(empty.d, empty.cookie, "GET", companionRigStudioRoute, "")
	if w.Code != 200 || strings.Contains(w.Body.String(), `"activePackId"`) {
		t.Fatalf("empty auto: %d", w.Code)
	}
}

func TestCompanionRigStudioAudioDuckRelay(t *testing.T) {
	html, _, err := renderCompanionRigStudioPage(companionRigStudioBoot{Lang: "en"})
	if err != nil {
		t.Fatal(err)
	}
	script, err := readCompanionRigStudioAsset("dashboard-voice-native.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, string(script)) {
		t.Fatal("studio must inline the native voice host relay")
	}
}

package wsdashboard

import (
	"bytes"
	"errors"
	"html"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// seedGeneratedModule is the module frontend/src/format-bytes.ts compiles to.
const seedGeneratedModule = "format-bytes.mjs"

// A clean checkout embeds only PLACEHOLDER, so the build-dependent half of this
// smoke test skips there. CI and release set WS_REQUIRE_FRONTEND_BUILD=1 after
// running the frontend build, which turns a missing module into a failure.
func TestGeneratedAssetEmbedSmoke(t *testing.T) {
	if _, err := generatedFS.ReadFile("assets/generated/PLACEHOLDER"); err != nil {
		t.Fatalf("tracked PLACEHOLDER must keep assets/generated embeddable: %v", err)
	}
	if _, err := generatedAssetFrom(nil, "PLACEHOLDER"); !errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("PLACEHOLDER must not be served as a module: %v", err)
	}
	for name, symbol := range map[string]string{remoteChatModule: "bootstrapDesktopRemoteChat", userAlertModule: "mountUserAlerts", alarmCommandModule: "mountUserAlarms", boardAuditModule: "mount", boardJSONModule: "createBoardJson", gallerySceneryModule: "mount", wrefHoverModule: "mount", seedGeneratedModule: "formatBytes", "textfile.mjs": "parseTextFiles", "textfile-classic.mjs": "WsTextFile =", macWordNavModule: "WsMacWordNav =", voiceChunkerModule: "WsVoiceChunker =", hudExecBadgesModule: "WsHudExecBadges =", hudCardModule: "WsHudCard =", cardScrollStoreModule: "WsCardScrollStore =", companionStageModule: "mount", companionClipV2Module: "createMixer", companionStateMachineModule: "createSandboxHost", ephemeralAuditModule: "mount", topbarGitDiffModule: "mount", wbupdateOverflowModule: "mount", contextBarModule: "mount", sessionUsageModalModule: "mount", railFolderDropModule: "mount", railSessionMigrateModule: "mount", railHistoryModule: "mount", claudeImportPickerModule: "mount", settingsProjectNoticeModule: "renderLegacyCopyNotice",
		onboardingIntroModule: "window.WsOnboardingIntro =",
		wsViewModule:          "createView", wsViewClassicModule: "WsView", wsViewVegaLiteClassicModule: "__wbVegaLite",
		"companion-scene-engine.mjs": "mount", "companion-scene-colosseum.mjs": "createScene", "companion-scene-moraine.mjs": "createScene",
	} {
		t.Run(name, func(t *testing.T) {
			got, err := generatedAssetFrom(nil, name)
			if errors.Is(err, fs.ErrNotExist) && os.Getenv("WS_REQUIRE_FRONTEND_BUILD") != "1" {
				t.Skipf("%s not embedded; frontend build has not run", name)
			}
			if err != nil {
				t.Fatalf("build the frontend before building the daemon: %v", err)
			}
			if !bytes.Contains(got, []byte(symbol)) || (!strings.HasSuffix(name, "-classic.mjs") && !bytes.Contains(got, []byte("export {"))) {
				t.Fatalf("%s is missing its compiled export %s", name, symbol)
			}
		})
	}

}

func TestGeneratedAssetDevRoot(t *testing.T) {
	src := t.TempDir()
	for _, dir := range wsdevassets.AssetDirs {
		if err := os.MkdirAll(filepath.Join(src, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	genDir := filepath.Join(src, "internal", "wsdashboard", "assets", "generated")
	if err := os.MkdirAll(genDir, 0o755); err != nil {
		t.Fatal(err)
	}
	root, err := wsdevassets.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{companionStageModule, seedGeneratedModule, onboardingIntroModule} {
		_, liveErr := generatedAssetFrom(root, name)
		_, embeddedErr := generatedAssetFrom(nil, name)
		if liveErr == nil || !strings.Contains(liveErr.Error(), name) {
			t.Fatalf("missing %s: %v", name, liveErr)
		}
		if errors.Is(liveErr, fs.ErrNotExist) != errors.Is(embeddedErr, fs.ErrNotExist) {
			t.Fatalf("missing %s optionality: live=%v embedded=%v", name, liveErr, embeddedErr)
		}
	}
	// A rebuild between requests is visible: dev assets read the disk each time.
	for _, body := range []string{"export const v = 1;\n", "export const v = 2;\n"} {
		if err := writeLiveAsset(t, filepath.Join(genDir, companionStageModule), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := generatedAssetFrom(root, companionStageModule)
		if err != nil || string(got) != body {
			t.Fatalf("dev module = %q, %v; want %q", got, err, body)
		}
	}
	for name, body := range map[string]string{
		"textfile-classic.mjs": "window.WsTextFile = {};\n",
		onboardingIntroModule:  "window.WsOnboardingIntro = {};\n",
	} {
		if err := writeLiveAsset(t, filepath.Join(genDir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if got, err := generatedAssetFrom(root, name); err != nil || string(got) != body {
			t.Fatalf("classic dev asset %s: %q, %v", name, got, err)
		}
	}
	for _, name := range []string{"", "../dashboard.js", "sub/x.mjs", `sub\x.mjs`, "x.mjs:s", "x.js", "PLACEHOLDER", "x.mjs "} {
		if _, err := generatedAssetFrom(root, name); !errors.Is(err, fs.ErrInvalid) {
			t.Errorf("name %q: got %v, want fs.ErrInvalid", name, err)
		}
	}
}

// The voice chunker rides the mention bundle through readWithWordNav: a dev
// root serves the built classic script, and an unbuilt checkout yields an
// empty script instead of failing the page assembly.
func TestReadWithWordNavServesVoiceChunker(t *testing.T) {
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
	wsdevassets.Swap(root)
	t.Cleanup(func() { wsdevassets.Revert() })

	var seen []string
	read := func(name string) ([]byte, error) {
		// A new call captures the source revision published by the save.
		return readWithWordNav(func(name string) ([]byte, error) {
			seen = append(seen, name)
			return nil, fs.ErrNotExist
		})(name)
	}
	got, readErr := read(voiceChunkerModule)
	assertMissingOptionalModuleRead(t, voiceChunkerModule, got, readErr)
	if len(seen) != 0 {
		t.Fatalf("%s reached the wrapped reader: %v", voiceChunkerModule, seen)
	}
	const body = "window.WsVoiceChunker = (() => ({}))();\n"
	if err := writeLiveAsset(t, filepath.Join(gen, voiceChunkerModule), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := read(voiceChunkerModule); err != nil || string(got) != body {
		t.Fatalf("built %s = %q, %v; want %q", voiceChunkerModule, got, err, body)
	}
	if len(seen) != 0 {
		t.Fatalf("%s reached the wrapped reader: %v", voiceChunkerModule, seen)
	}
}

// The built voice chunker must ride the mention bundle after word navigation
// and ahead of the capsule editor, so classic voice fragments find it loaded.
func TestVoiceChunkerShipsInMentionBundle(t *testing.T) {
	wsdevassets.Revert()
	if _, err := generatedAsset(voiceChunkerModule); errors.Is(err, fs.ErrNotExist) && os.Getenv("WS_REQUIRE_FRONTEND_BUILD") != "1" {
		t.Skip("frontend build has not run; node frontend/build.mjs emits " + voiceChunkerModule)
	}
	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	bundle := string(assets.data.MentionScript)
	nav := strings.Index(bundle, "WsMacWordNav =")
	voice := strings.Index(bundle, "WsVoiceChunker =")
	caps := strings.Index(bundle, "window.WsCapsules =")
	if nav < 0 || voice < 0 || caps < 0 || nav > voice || voice > caps {
		t.Fatalf("mention bundle order: WsMacWordNav %d, WsVoiceChunker %d, WsCapsules %d", nav, voice, caps)
	}
	if !strings.Contains(bundle, "ws-voice-pcm-processor") {
		t.Fatal("voice chunker must carry its inline AudioWorklet processor")
	}
}

func TestCompanionStageWindowAssetRoute(t *testing.T) {
	wsdevassets.Revert()
	name, data := companionStageWindowAsset()
	if name == "" {
		t.Skip("frontend build has not run")
	}
	if !regexp.MustCompile(`^companion-stage-window-[0-9a-f]{24}\.mjs$`).MatchString(name) {
		t.Fatalf("expected a content-hashed filename, got %s", name)
	}
	f := startPageFixture(t)
	request := authRequest("GET", "/s/"+name, "")
	request.Header.Set("Sec-Fetch-Mode", "cors")
	if got := authServe(f.d, request); got.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated module request: got %d, want 401", got.Code)
	}
	request.AddCookie(authCookie(t, f.d))
	got := authServe(f.d, request)
	if got.Code != http.StatusOK || !bytes.Equal(got.Body.Bytes(), data) {
		t.Fatalf("authenticated module request: got %d and %d bytes", got.Code, got.Body.Len())
	}
	if got.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" ||
		got.Header().Get("Content-Type") != "text/javascript; charset=utf-8" {
		t.Fatalf("unexpected module headers: %v", got.Header())
	}
}

func TestEphemeralAuditAssetRoute(t *testing.T) {
	wsdevassets.Revert()
	name, data := ephemeralAuditAsset()
	if name == "" {
		t.Skip("frontend build has not run")
	}
	if !regexp.MustCompile(`^ephemeral-audit-[0-9a-f]{24}\.mjs$`).MatchString(name) {
		t.Fatalf("expected a content-hashed filename, got %s", name)
	}
	f := startPageFixture(t)
	request := authRequest("GET", "/s/"+name, "")
	request.Header.Set("Sec-Fetch-Mode", "cors")
	if got := authServe(f.d, request); got.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated module request: got %d, want 401", got.Code)
	}
	request.AddCookie(authCookie(t, f.d))
	got := authServe(f.d, request)
	if got.Code != http.StatusOK || !bytes.Equal(got.Body.Bytes(), data) {
		t.Fatalf("authenticated module request: got %d and %d bytes", got.Code, got.Body.Len())
	}
	if got.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" ||
		got.Header().Get("Content-Type") != "text/javascript; charset=utf-8" {
		t.Fatalf("unexpected module headers: %v", got.Header())
	}
}

func TestTextFileAssetRoute(t *testing.T) {
	wsdevassets.Revert()
	name, data := textFileAsset()
	if name == "" {
		t.Skip("frontend build has not run")
	}
	if !regexp.MustCompile(`^textfile-[0-9a-f]{24}\.mjs$`).MatchString(name) {
		t.Fatalf("expected a content-hashed filename, got %s", name)
	}
	a, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal([]byte(a.data.TextFileScript), data) {
		t.Fatal("pages must inline the generated classic helpers separately from the dashboard bundle")
	}
	f := startPageFixture(t)
	request := authRequest("GET", "/s/"+name, "")
	request.Header.Set("Sec-Fetch-Mode", "cors")
	if got := authServe(f.d, request); got.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated module request: got %d, want 401", got.Code)
	}
	request.AddCookie(authCookie(t, f.d))
	got := authServe(f.d, request)
	if got.Code != http.StatusOK || !bytes.Equal(got.Body.Bytes(), data) {
		t.Fatalf("authenticated module request: got %d and %d bytes", got.Code, got.Body.Len())
	}
	if got.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" ||
		got.Header().Get("Content-Type") != "text/javascript; charset=utf-8" {
		t.Fatalf("unexpected module headers: %v", got.Header())
	}
}

func TestWrefHoverModuleDevRoot(t *testing.T) {
	src := t.TempDir()
	for _, dir := range wsdevassets.AssetDirs {
		if err := os.MkdirAll(filepath.Join(src, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	root, err := wsdevassets.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	gen := filepath.Join(src, devAssetDir, generatedAssetDir)
	if err := os.MkdirAll(gen, 0755); err != nil {
		t.Fatal(err)
	}
	const body = "export function mount() {}"
	if err := writeLiveAsset(t, filepath.Join(gen, wrefHoverModule), []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	if got, err := generatedAssetFrom(root, wrefHoverModule); err != nil || string(got) != body {
		t.Fatalf("%q %v", got, err)
	}
}

func TestWbUpdateOverflowModuleDevRoot(t *testing.T) {
	src := t.TempDir()
	for _, dir := range wsdevassets.AssetDirs {
		if err := os.MkdirAll(filepath.Join(src, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	root, err := wsdevassets.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	gen := filepath.Join(src, devAssetDir, generatedAssetDir)
	if err := os.MkdirAll(gen, 0755); err != nil {
		t.Fatal(err)
	}
	const body = "export function mount() {}"
	if err := writeLiveAsset(t, filepath.Join(gen, wbupdateOverflowModule), []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	if got, err := generatedAssetFrom(root, wbupdateOverflowModule); err != nil || string(got) != body {
		t.Fatalf("%q %v", got, err)
	}
	wsdevassets.Swap(root)
	t.Cleanup(func() { wsdevassets.Revert() })
	name, got, err := wbupdateOverflowAssetFor(wsdevassets.Current())
	if err != nil || !regexp.MustCompile(`^wbupdate-preview-overflow-[0-9a-f]{24}\.mjs$`).MatchString(name) || string(got) != body {
		t.Fatalf("wbupdateOverflowAssetFor = (%q, %q, %v)", name, got, err)
	}
}

func TestRemoteChatAssetRoute(t *testing.T) {
	wsdevassets.Revert()
	name, data := remoteChatAsset()
	if name == "" {
		t.Skip("frontend build has not run")
	}
	if !regexp.MustCompile(`^remote-chat-[0-9a-f]{24}\.mjs$`).MatchString(name) {
		t.Fatalf("expected a content-hashed filename, got %s", name)
	}
	f := startPageFixture(t)
	request := authRequest("GET", "/s/"+name, "")
	request.Header.Set("Sec-Fetch-Mode", "cors")
	if got := authServe(f.d, request); got.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated module request: got %d, want 401", got.Code)
	}
	request.AddCookie(authCookie(t, f.d))
	got := authServe(f.d, request)
	if got.Code != http.StatusOK || !bytes.Equal(got.Body.Bytes(), data) {
		t.Fatalf("authenticated module request: got %d and %d bytes", got.Code, got.Body.Len())
	}
	if got.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" ||
		got.Header().Get("Content-Type") != "text/javascript; charset=utf-8" {
		t.Fatalf("unexpected module headers: %v", got.Header())
	}
}

func TestRemoteChatModuleDevRoot(t *testing.T) {
	src := t.TempDir()
	for _, dir := range wsdevassets.AssetDirs {
		if err := os.MkdirAll(filepath.Join(src, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	root, err := wsdevassets.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	gen := filepath.Join(src, devAssetDir, generatedAssetDir)
	if err := os.MkdirAll(gen, 0755); err != nil {
		t.Fatal(err)
	}
	const body = "export function bootstrapDesktopRemoteChat() {}"
	if err := writeLiveAsset(t, filepath.Join(gen, remoteChatModule), []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	if got, err := generatedAssetFrom(root, remoteChatModule); err != nil || string(got) != body {
		t.Fatalf("%q %v", got, err)
	}
}

func TestExtChatDrawerModuleDevRoot(t *testing.T) {
	src := t.TempDir()
	for _, dir := range wsdevassets.AssetDirs {
		if err := os.MkdirAll(filepath.Join(src, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	root, err := wsdevassets.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	gen := filepath.Join(src, devAssetDir, generatedAssetDir)
	if err := os.MkdirAll(gen, 0755); err != nil {
		t.Fatal(err)
	}
	const body = "export function mount() {}"
	if err := writeLiveAsset(t, filepath.Join(gen, extChatDrawerModule), []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	if got, err := generatedAssetFrom(root, extChatDrawerModule); err != nil || string(got) != body {
		t.Fatalf("%q %v", got, err)
	}
}

func TestExtChatDrawerAssetRoute(t *testing.T) {
	wsdevassets.Revert()
	name, data := extChatDrawerAsset()
	if name == "" {
		t.Skip("frontend build has not run")
	}
	if !regexp.MustCompile(`^ext-chat-drawer-[0-9a-f]{24}\.mjs$`).MatchString(name) {
		t.Fatalf("expected content-hashed filename, got %s", name)
	}
	f := startPageFixture(t)
	request := authRequest("GET", "/s/"+name, "")
	request.Header.Set("Sec-Fetch-Mode", "cors")
	request.Host = "127.0.0.1"
	request.RemoteAddr = "127.0.0.1:12345"
	if got := authServe(f.d, request); got.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated module request: got %d, want 401", got.Code)
	}
	request.AddCookie(authCookie(t, f.d))
	got := authServe(f.d, request)
	if got.Code != http.StatusOK || !bytes.Equal(got.Body.Bytes(), data) {
		t.Fatalf("local module request: got %d and %d bytes", got.Code, got.Body.Len())
	}
	if got.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" ||
		got.Header().Get("Content-Type") != "text/javascript; charset=utf-8" {
		t.Fatalf("unexpected module headers: %v", got.Header())
	}
	request.RemoteAddr = "10.0.0.2:12345"
	if got := authServe(f.d, request); got.Code != http.StatusUnauthorized {
		t.Fatalf("nonlocal localhost cookie: got %d, want 401", got.Code)
	}
	// An authenticated LAN viewer reaches the module's local-only gate.
	f.d.lan = true
	token, err := f.d.lanToken()
	if err != nil {
		t.Fatal(err)
	}
	request.Host = "10.0.0.1:43210"
	request.Header.Del("Cookie")
	request.AddCookie(&http.Cookie{Name: lanTokenCookie, Value: token})
	if got := authServe(f.d, request); got.Code != http.StatusNotFound {
		t.Fatalf("nonlocal module request: got %d, want 404", got.Code)
	}
	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	if assets.data.ExtChatFile != name || !bytes.Contains([]byte(assets.data.TrackerCSS), []byte(".ec-drawer")) {
		t.Fatal("session/frame assets must carry the extension module name and drawer styles")
	}
}

func TestUserAlertModuleDevRoot(t *testing.T) {
	src := t.TempDir()
	for _, dir := range wsdevassets.AssetDirs {
		if err := os.MkdirAll(filepath.Join(src, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	root, err := wsdevassets.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	gen := filepath.Join(src, devAssetDir, generatedAssetDir)
	if err := os.MkdirAll(gen, 0755); err != nil {
		t.Fatal(err)
	}
	const body = "export function mountUserAlerts() {}"
	if err := writeLiveAsset(t, filepath.Join(gen, userAlertModule), []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	if got, err := generatedAssetFrom(root, userAlertModule); err != nil || string(got) != body {
		t.Fatalf("%q %v", got, err)
	}
}

func TestUserAlertAssetRoute(t *testing.T) {
	wsdevassets.Revert()
	name, data := userAlertAsset()
	if name == "" {
		t.Skip("frontend build has not run")
	}
	if !regexp.MustCompile(`^user-alert-[0-9a-f]{24}\.mjs$`).MatchString(name) {
		t.Fatalf("expected content-hashed filename, got %s", name)
	}
	f := startPageFixture(t)
	request := authRequest("GET", "/s/"+name, "")
	request.Header.Set("Sec-Fetch-Mode", "cors")
	if got := authServe(f.d, request); got.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated module request: got %d, want 401", got.Code)
	}
	request.AddCookie(authCookie(t, f.d))
	got := authServe(f.d, request)
	if got.Code != http.StatusOK || !bytes.Equal(got.Body.Bytes(), data) {
		t.Fatalf("authenticated module request: got %d and %d bytes", got.Code, got.Body.Len())
	}
	if got.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" ||
		got.Header().Get("Content-Type") != "text/javascript; charset=utf-8" {
		t.Fatalf("unexpected module headers: %v", got.Header())
	}
	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	if assets.data.UserAlertFile != name || !bytes.Contains([]byte(assets.data.CSS), []byte(".d-ualert-stack")) {
		t.Fatal("dashboard assets must carry user-alert module name and alert banner styles")
	}
}

func TestAlarmCommandModuleDevRoot(t *testing.T) {
	src := t.TempDir()
	for _, dir := range wsdevassets.AssetDirs {
		if err := os.MkdirAll(filepath.Join(src, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	root, err := wsdevassets.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	gen := filepath.Join(src, devAssetDir, generatedAssetDir)
	if err := os.MkdirAll(gen, 0755); err != nil {
		t.Fatal(err)
	}
	const body = "export function mountUserAlarms() {}"
	if err := writeLiveAsset(t, filepath.Join(gen, alarmCommandModule), []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	if got, err := generatedAssetFrom(root, alarmCommandModule); err != nil || string(got) != body {
		t.Fatalf("%q %v", got, err)
	}
}

func TestAlarmCommandAssetRoute(t *testing.T) {
	wsdevassets.Revert()
	name, data := alarmCommandAsset()
	if name == "" {
		t.Skip("frontend build has not run")
	}
	if !regexp.MustCompile(`^alarm-command-[0-9a-f]{24}\.mjs$`).MatchString(name) {
		t.Fatalf("expected content-hashed filename, got %s", name)
	}
	f := startPageFixture(t)
	request := authRequest("GET", "/s/"+name, "")
	request.Header.Set("Sec-Fetch-Mode", "cors")
	if got := authServe(f.d, request); got.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated module request: got %d, want 401", got.Code)
	}
	request.AddCookie(authCookie(t, f.d))
	got := authServe(f.d, request)
	if got.Code != http.StatusOK || !bytes.Equal(got.Body.Bytes(), data) {
		t.Fatalf("authenticated module request: got %d and %d bytes", got.Code, got.Body.Len())
	}
	if got.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" ||
		got.Header().Get("Content-Type") != "text/javascript; charset=utf-8" {
		t.Fatalf("unexpected module headers: %v", got.Header())
	}
	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	if assets.data.AlarmCommandFile != name || !bytes.Contains([]byte(assets.data.CSS), []byte(".d-ualarm-")) {
		t.Fatal("dashboard assets must carry alarm-command module name and alarm styles")
	}
}

func TestWSViewModuleDevRoot(t *testing.T) {
	src := t.TempDir()
	for _, dir := range wsdevassets.AssetDirs {
		if err := os.MkdirAll(filepath.Join(src, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.CopyFS(filepath.Join(src, "internal", "wswhiteboard", "assets"), os.DirFS("../wswhiteboard/assets")); err != nil {
		t.Fatal(err)
	}
	gen := filepath.Join(src, devAssetDir, generatedAssetDir)
	if err := os.MkdirAll(gen, 0o755); err != nil {
		t.Fatal(err)
	}
	root, err := wsdevassets.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, mod := range []string{"ws-overlay-broker-classic.mjs", "command-shortcut-classic.mjs"} {
		raw, err := generatedAssetFrom(nil, mod)
		if err == nil {
			if err := writeLiveAsset(t, filepath.Join(gen, mod), raw, 0o644); err != nil {
				t.Fatal(err)
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
	}
	// When the chart module is absent from both live root and embedded, reading degrades cleanly with fs.ErrNotExist.
	if _, err := readGeneratedAsset(root, wsViewVegaLiteClassicModule, func(string) ([]byte, error) { return nil, fs.ErrNotExist }); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("absent chart from both should return fs.ErrNotExist, got %v", err)
	}
	wsdevassets.Swap(root)
	t.Cleanup(func() { wsdevassets.Revert() })
	var previous, previousChart string
	for _, version := range []string{"first", "rebuilt"} {
		for name, body := range map[string]string{
			wsViewModule:                "export function createView() {} // " + version,
			wsViewClassicModule:         "window.WsView = {}; // " + version,
			wsViewVegaLiteClassicModule: "window.__wbVegaLite = {}; // " + version,
		} {
			if err := writeLiveAsset(t, filepath.Join(gen, name), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
			if got, err := generatedAssetFrom(root, name); err != nil || string(got) != body {
				t.Fatalf("%s = %q, %v; want %q", name, got, err, body)
			}
		}
		rendered := wswhiteboard.RenderText("<ws:view><v:card>live</v:card></ws:view>", wswhiteboard.TextTargets{HTML: true, ViewKey: "reply:test:0"})
		name := regexp.MustCompile(`wb-ws-view-[0-9a-f]{12}\.js`).FindString(string(rendered))
		if name == "" || name == previous {
			t.Fatalf("rebuilt classic bundle must have a fresh frame asset name: %q (previous %q)", name, previous)
		}
		if strings.Contains(string(rendered), "wb-vega-lite-") {
			t.Fatalf("non-chart view must not reference chart bundle: %s", rendered)
		}
		got, kind, ok := wswhiteboard.FrameAsset(name)
		if !ok || kind != "text/javascript; charset=utf-8" || string(got) != "window.WsView = {}; // "+version {
			t.Fatalf("live frame asset = %q, %q, %t", got, kind, ok)
		}
		if previous != "" {
			if _, _, ok := wswhiteboard.FrameAsset(previous); ok {
				t.Fatal("stale classic bundle hash still resolves")
			}
		}
		previous = name

		chartRendered := wswhiteboard.RenderText(`<ws:view><v:chart>{"mark":"bar"}</v:chart></ws:view>`, wswhiteboard.TextTargets{HTML: true, ViewKey: "reply:chart:0"})
		chartName := regexp.MustCompile(`wb-vega-lite-[0-9a-f]{12}\.js`).FindString(string(chartRendered))
		if chartName == "" || chartName == previousChart {
			t.Fatalf("rebuilt chart bundle must have a fresh frame asset name: %q (previous %q)", chartName, previousChart)
		}
		unescapedChart := html.UnescapeString(string(chartRendered))
		if !strings.Contains(unescapedChart, `<script src="`+chartName+`"></script><script src="`+name+`"></script>`) {
			t.Fatalf("chart bundle must precede view bundle in %s", unescapedChart)
		}
		chartGot, chartKind, chartOK := wswhiteboard.FrameAsset(chartName)
		if !chartOK || chartKind != "text/javascript; charset=utf-8" || string(chartGot) != "window.__wbVegaLite = {}; // "+version {
			t.Fatalf("live chart asset = %q, %q, %t", chartGot, chartKind, chartOK)
		}
		if previousChart != "" {
			if _, _, ok := wswhiteboard.FrameAsset(previousChart); ok {
				t.Fatal("stale chart bundle hash still resolves")
			}
		}
		previousChart = chartName
	}
	if err := removeLiveAsset(t, filepath.Join(gen, wsViewVegaLiteClassicModule)); err != nil {
		t.Fatal(err)
	}
	_, err = generatedAssetFrom(root, wsViewVegaLiteClassicModule)
	assertMissingGeneratedModule(t, wsViewVegaLiteClassicModule, err)
	if generatedModuleOptional(wsViewVegaLiteClassicModule) {
		chartRendered := wswhiteboard.RenderText(`<ws:view><v:chart>{"mark":"bar"}</v:chart></ws:view>`, wswhiteboard.TextTargets{HTML: true, ViewKey: "reply:chart-absent:0"})
		if strings.Contains(string(chartRendered), "wb-vega-lite-") || strings.Contains(string(chartRendered), `src=""`) {
			t.Fatalf("absent chart bundle in live root did not degrade cleanly: %s", chartRendered)
		}
	}
}

func TestRailFolderDropModuleDevRoot(t *testing.T) {
	src := t.TempDir()
	for _, dir := range wsdevassets.AssetDirs {
		if err := os.MkdirAll(filepath.Join(src, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	root, err := wsdevassets.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	gen := filepath.Join(src, devAssetDir, generatedAssetDir)
	if err := os.MkdirAll(gen, 0o755); err != nil {
		t.Fatal(err)
	}
	const body = "export function mount() {}"
	if err := writeLiveAsset(t, filepath.Join(gen, railFolderDropModule), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := generatedAssetFrom(root, railFolderDropModule); err != nil || string(got) != body {
		t.Fatalf("%q %v", got, err)
	}
}

func TestRailFolderDropAssetRoute(t *testing.T) {
	wsdevassets.Revert()
	name, data := railFolderDropAsset()
	if name == "" {
		t.Skip("frontend build has not run")
	}
	if !regexp.MustCompile(`^rail-folder-drop-[0-9a-f]{24}\.mjs$`).MatchString(name) {
		t.Fatalf("expected content-hashed filename, got %s", name)
	}
	f := startPageFixture(t)
	request := authRequest("GET", "/s/"+name, "")
	request.Header.Set("Sec-Fetch-Mode", "cors")
	if got := authServe(f.d, request); got.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated module request: got %d, want 401", got.Code)
	}
	request.AddCookie(authCookie(t, f.d))
	got := authServe(f.d, request)
	if got.Code != http.StatusOK || !bytes.Equal(got.Body.Bytes(), data) {
		t.Fatalf("authenticated module request: got %d and %d bytes", got.Code, got.Body.Len())
	}
	if got.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" ||
		got.Header().Get("Content-Type") != "text/javascript; charset=utf-8" {
		t.Fatalf("unexpected module headers: %v", got.Header())
	}
	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	if assets.data.RailFolderDropFile != name || !bytes.Contains([]byte(assets.data.CSS), []byte(".rail-drop-overlay")) {
		t.Fatal("dashboard assets must carry rail-folder-drop module name and overlay styles")
	}
}

func TestRailSessionMigrateAssetRoute(t *testing.T) {
	src := t.TempDir()
	for _, dir := range wsdevassets.AssetDirs {
		if err := os.MkdirAll(filepath.Join(src, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	root, err := wsdevassets.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	gen := filepath.Join(src, devAssetDir, generatedAssetDir)
	if err := os.MkdirAll(gen, 0o755); err != nil {
		t.Fatal(err)
	}
	const body = "export function mount() {}"
	if err := writeLiveAsset(t, filepath.Join(gen, railSessionMigrateModule), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := generatedAssetFrom(root, railSessionMigrateModule); err != nil || string(got) != body {
		t.Fatalf("%q %v", got, err)
	}

	wsdevassets.Revert()
	name, _ := railSessionMigrateAsset()
	if name == "" {
		t.Skip("frontend build has not run")
	}
	if !regexp.MustCompile(`^rail-session-migrate-[0-9a-f]{24}\.mjs$`).MatchString(name) {
		t.Fatalf("expected content-hashed filename, got %s", name)
	}
	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	if assets.data.RailSessionMigrateFile != name {
		t.Fatalf("dashboard assets carry %q, want %q", assets.data.RailSessionMigrateFile, name)
	}
}

func TestRailHistoryModuleDevRoot(t *testing.T) {
	src := t.TempDir()
	for _, dir := range wsdevassets.AssetDirs {
		if err := os.MkdirAll(filepath.Join(src, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	root, err := wsdevassets.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	gen := filepath.Join(src, devAssetDir, generatedAssetDir)
	if err := os.MkdirAll(gen, 0o755); err != nil {
		t.Fatal(err)
	}
	const body = "export function mount() {}"
	if err := writeLiveAsset(t, filepath.Join(gen, railHistoryModule), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := generatedAssetFrom(root, railHistoryModule); err != nil || string(got) != body {
		t.Fatalf("%q %v", got, err)
	}
}

func TestRailHistoryAssetRoute(t *testing.T) {
	wsdevassets.Revert()
	name, data := railHistoryAsset()
	if name == "" {
		t.Skip("frontend build has not run")
	}
	if !regexp.MustCompile(`^rail-history-[0-9a-f]{24}\.mjs$`).MatchString(name) {
		t.Fatalf("expected content-hashed filename, got %s", name)
	}
	f := startPageFixture(t)
	request := authRequest("GET", "/s/"+name, "")
	request.Header.Set("Sec-Fetch-Mode", "cors")
	if got := authServe(f.d, request); got.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated module request: got %d, want 401", got.Code)
	}
	request.AddCookie(authCookie(t, f.d))
	got := authServe(f.d, request)
	if got.Code != http.StatusOK || !bytes.Equal(got.Body.Bytes(), data) {
		t.Fatalf("authenticated module request: got %d and %d bytes", got.Code, got.Body.Len())
	}
	if got.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" ||
		got.Header().Get("Content-Type") != "text/javascript; charset=utf-8" {
		t.Fatalf("unexpected module headers: %v", got.Header())
	}
	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	if assets.data.RailHistoryFile != name || !bytes.Contains([]byte(assets.data.CSS), []byte(".rhist-list")) {
		t.Fatal("dashboard assets must carry rail-history module name and overlay styles")
	}
}

func TestClaudeImportPickerModuleDevRoot(t *testing.T) {
	src := t.TempDir()
	for _, dir := range wsdevassets.AssetDirs {
		if err := os.MkdirAll(filepath.Join(src, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	root, err := wsdevassets.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	gen := filepath.Join(src, devAssetDir, generatedAssetDir)
	if err := os.MkdirAll(gen, 0o755); err != nil {
		t.Fatal(err)
	}
	const body = "export function mount() {}"
	if err := writeLiveAsset(t, filepath.Join(gen, claudeImportPickerModule), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := generatedAssetFrom(root, claudeImportPickerModule); err != nil || string(got) != body {
		t.Fatalf("%q %v", got, err)
	}
}

func TestClaudeImportPickerAssetRoute(t *testing.T) {
	wsdevassets.Revert()
	name, data := claudeImportPickerAsset()
	if name == "" {
		t.Skip("frontend build has not run")
	}
	if !regexp.MustCompile(`^claude-import-picker-[0-9a-f]{24}\.mjs$`).MatchString(name) {
		t.Fatalf("expected content-hashed filename, got %s", name)
	}
	f := startPageFixture(t)
	request := authRequest("GET", "/s/"+name, "")
	request.Header.Set("Sec-Fetch-Mode", "cors")
	if got := authServe(f.d, request); got.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated module request: got %d, want 401", got.Code)
	}
	request.AddCookie(authCookie(t, f.d))
	got := authServe(f.d, request)
	if got.Code != http.StatusOK || !bytes.Equal(got.Body.Bytes(), data) {
		t.Fatalf("authenticated module request: got %d and %d bytes", got.Code, got.Body.Len())
	}
	if got.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" ||
		got.Header().Get("Content-Type") != "text/javascript; charset=utf-8" {
		t.Fatalf("unexpected module headers: %v", got.Header())
	}
	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	if assets.data.ClaudeImportPickerFile != name || !bytes.Contains([]byte(assets.data.CSS), []byte(".ci-modal")) {
		t.Fatal("dashboard assets must carry claude-import-picker module name and picker styles")
	}
}

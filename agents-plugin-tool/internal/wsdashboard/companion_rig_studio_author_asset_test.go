package wsdashboard

import (
	"bytes"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// A minimal dev tree makes these module/boot tests independent of the frontend build.
func rigStudioAuthorDevRoot(t *testing.T) string {
	t.Helper()
	src := t.TempDir()
	for _, dir := range wsdevassets.AssetDirs {
		if err := os.MkdirAll(filepath.Join(src, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	genDir := filepath.Join(src, devAssetDir, generatedAssetDir)
	if err := os.MkdirAll(genDir, 0o755); err != nil {
		t.Fatal(err)
	}
	root, err := wsdevassets.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	previous := wsdevassets.Current().Root
	wsdevassets.Swap(root)
	t.Cleanup(func() { wsdevassets.Swap(previous) })
	return src
}

func writeRigStudioAuthorModule(t *testing.T, src, body string) {
	t.Helper()
	if err := writeLiveAsset(t, filepath.Join(src, devAssetDir, generatedAssetDir, companionRigStudioAuthorModule), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCompanionRigStudioAuthorAssetDevRoot(t *testing.T) {
	src := rigStudioAuthorDevRoot(t)
	_, missingErr := generatedAssetFrom(wsdevassets.Current().Root, companionRigStudioAuthorModule)
	assertMissingGeneratedModule(t, companionRigStudioAuthorModule, missingErr)
	if name, data := companionRigStudioAuthorAsset(); name != "" || data != nil {
		t.Fatalf("missing dev module fell back to embed: %q, %d bytes", name, len(data))
	}
	if name, data := hashCompanionRigStudioAuthor([]byte("stale"), fs.ErrNotExist); name != "" || data != nil {
		t.Fatal("an errored read produced an asset")
	}
	var previous string
	for _, body := range []string{"export const version = 1;\n", "export const version = 2;\n"} {
		writeRigStudioAuthorModule(t, src, body)
		raw, err := generatedAssetFrom(wsdevassets.Current().Root, companionRigStudioAuthorModule)
		if err != nil || !bytes.Equal(raw, []byte(body)) {
			t.Fatalf("dev module = %q, %v", raw, err)
		}
		name, data := companionRigStudioAuthorAsset()
		if !regexp.MustCompile("^companion-rig-studio-author-[0-9a-f]{24}\\.mjs$").MatchString(name) || name == previous || string(data) != body {
			t.Fatalf("module name/data after rebuild = %q, %q", name, data)
		}
		previous = name
	}
}

func TestCompanionRigStudioAuthorModuleRoutes(t *testing.T) {
	src := rigStudioAuthorDevRoot(t)
	writeRigStudioAuthorModule(t, src, "export const author = true;\n")
	name, data := companionRigStudioAuthorAsset()
	d := authFixture(t)
	cookie := authCookie(t, d)
	request := func(method, rest string, authenticated bool) *http.Request {
		r := authRequest(method, "/s/"+rest, "")
		r.Header.Set("Sec-Fetch-Mode", "cors")
		if authenticated {
			r.AddCookie(cookie)
		}
		return r
	}
	for _, rest := range []string{name, companionRigStudioAuthorModule} {
		if got := authServe(d, request(http.MethodGet, rest, false)); got.Code != http.StatusUnauthorized {
			t.Fatalf("unauthenticated %s = %d", rest, got.Code)
		}
	}
	got := authServe(d, request(http.MethodGet, name, true))
	if got.Code != http.StatusOK || !bytes.Equal(got.Body.Bytes(), data) ||
		got.Header().Get("Content-Type") != "text/javascript; charset=utf-8" ||
		got.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" ||
		got.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("hashed module = %d, %v, %q", got.Code, got.Header(), got.Body.String())
	}
	got = authServe(d, request(http.MethodGet, companionRigStudioAuthorModule, true))
	if got.Code != http.StatusTemporaryRedirect || got.Header().Get("Location") != "/s/"+name ||
		got.Header().Get("Cache-Control") != "private, no-cache" {
		t.Fatalf("alias = %d, %v", got.Code, got.Header())
	}
	if got := authServe(d, request(http.MethodPost, name, true)); got.Code != http.StatusMethodNotAllowed {
		t.Fatalf("module POST = %d", got.Code)
	}
	for _, rest := range []string{"companion-rig-studio-author-stale.mjs", "companion-rig-studio-author-" + name} {
		if got := authServe(d, request(http.MethodGet, rest, true)); got.Code != http.StatusNotFound {
			t.Fatalf("invalid hash %s = %d", rest, got.Code)
		}
	}
	writeRigStudioAuthorModule(t, src, "export const author = false;\n")
	rebuilt, _ := companionRigStudioAuthorAsset()
	if got := authServe(d, request(http.MethodGet, name, true)); got.Code != http.StatusNotFound {
		t.Fatalf("stale hash after rebuild = %d", got.Code)
	}
	if got := authServe(d, request(http.MethodGet, companionRigStudioAuthorModule, true)); got.Header().Get("Location") != "/s/"+rebuilt {
		t.Fatalf("alias did not follow rebuild: %v", got.Header())
	}
	if err := removeLiveAsset(t, filepath.Join(src, devAssetDir, generatedAssetDir, companionRigStudioAuthorModule)); err != nil {
		t.Fatal(err)
	}
	for _, rest := range []string{rebuilt, companionRigStudioAuthorModule} {
		if got := authServe(d, request(http.MethodGet, rest, true)); got.Code != http.StatusNotFound {
			t.Fatalf("missing dev module %s = %d", rest, got.Code)
		}
	}
}

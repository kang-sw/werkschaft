package wsdashboard

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsnetguard"
)

func TestParseExtensionSourcesMatchesCompanionRules(t *testing.T) {
	raw := strings.Join([]string{
		"https://git.example.com/org/market",
		"https://git.example.com/org/market", // duplicate
		"https://git.example.com/org/market#v1.2.0",
		"https://files.example.com/pack.zip?dl=1",
		"ssh://git@git.example.com/org/private.git#main",
		"http://insecure.example.com/repo",
		"file:///tmp/local-repo",
		"https://user:pass@git.example.com/org/repo",
		"ssh://git:secret@git.example.com/org/repo",
		"https://files.example.com/pack.zip#badfrag",
		"https://git.example.com/org/repo?badquery=1",
		"ssh://git@git.example.com/org/pack.zip",
		"https://git.example.com/org/repo#--upload-pack=evil",
	}, " \n\t ")

	entries := ParseExtensionSources(raw)
	if len(entries) != 13 {
		t.Fatalf("entries = %d, want 13", len(entries))
	}

	wantValid := map[int]bool{0: true, 2: true, 3: true, 4: true}
	for i, e := range entries {
		if wantValid[i] && e.Error != "" {
			t.Errorf("entry[%d] (%s) unexpected error: %s", i, e.URL, e.Error)
		}
		if !wantValid[i] && e.Error == "" {
			t.Errorf("entry[%d] (%s) expected error, got none", i, e.URL)
		}
	}
	if !strings.Contains(entries[1].Error, "twice") {
		t.Errorf("duplicate error = %q, want duplicate message", entries[1].Error)
	}

	// Verify 16-source cap: 18 distinct valid URLs -> first 16 valid, last 2 errored.
	var many []string
	for i := 0; i < 18; i++ {
		many = append(many, fmt.Sprintf("https://git.example.com/org/repo-%02d", i))
	}
	capped := ParseExtensionSources(strings.Join(many, " "))
	validCount := 0
	for i, e := range capped {
		if i < 16 {
			if e.Error != "" {
				t.Errorf("capped[%d] unexpected error: %s", i, e.Error)
			}
			validCount++
		} else if !strings.Contains(e.Error, "at most 16") {
			t.Errorf("capped[%d] error = %q, want 16-source cap error", i, e.Error)
		}
	}
	if validCount != 16 {
		t.Fatalf("validCount = %d, want 16", validCount)
	}
}

func makeTestZip(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func makeSmartHTTPAdvert(commit, branch string) []byte {
	pkt := func(s string) []byte {
		return []byte(fmt.Sprintf("%04x%s", len(s)+4, s))
	}
	var out bytes.Buffer
	out.Write(pkt("# service=git-upload-pack\n"))
	out.WriteString("0000")
	out.Write(pkt(commit + " HEAD\x00multi_ack\n"))
	if branch != "" {
		out.Write(pkt(commit + " refs/heads/" + branch + "\n"))
	}
	out.WriteString("0000")
	return out.Bytes()
}

func sampleExtensionMarketplaceZip(t *testing.T) []byte {
	t.Helper()
	market := `{
  "schema": "ws-extension-marketplace/v1",
  "name": "Test Extensions",
  "extensions": [
    {
      "id": "demo-py",
      "name": "Demo Python",
      "version": "1.0.0",
      "author": "Test",
      "description": "Demo python extension",
      "path": "exts/demo-py"
    }
  ]
}`
	manifest := `{
  "id": "demo-py",
  "name": "Demo Python",
  "version": "1.0.0",
  "protocol": "ws-ext/v1",
  "runtime": "python",
  "entrypoint": "src/main.py"
}`
	return makeTestZip(t, map[string][]byte{
		"repo-main/marketplace.json":               []byte(market),
		"repo-main/exts/demo-py/ws-extension.json": []byte(manifest),
		"repo-main/exts/demo-py/src/main.py":       []byte("print('ok')\n"),
	})
}

func TestExtensionFetcherUsesArchivePathWithPATAndNeverCallsGit(t *testing.T) {
	const (
		commit = "0123456789abcdef0123456789abcdef01234567"
		token  = "ghp_secret_pat_1234567890"
	)
	archiveBytes := sampleExtensionMarketplaceZip(t)
	wantAuth := extensionBasicAuthHeader(token)
	var seenAuth []string

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth = append(seenAuth, r.Header.Get("Authorization"))
		switch r.URL.Path {
		case "/org/market/info/refs":
			w.Header().Set("Content-Type", companionGitAdvertType)
			_, _ = w.Write(makeSmartHTTPAdvert(commit, "main"))
		case "/org/market/archive/" + commit + ".zip":
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write(archiveBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	gitCalled := false
	fetcher := &extensionFetcher{
		http: &companionFetcher{
			refuse: func(netip.Addr) bool { return false },
			tls:    srv.Client().Transport.(*http.Transport).TLSClientConfig,
		},
		runGit: func(ctx context.Context, env []string, args ...string) ([]byte, error) {
			gitCalled = true
			return nil, errors.New("git must not be called when archive answers")
		},
	}

	bundle, err := fetcher.fetchSource(context.Background(), srv.URL+"/org/market#main", token)
	if err != nil {
		t.Fatalf("fetchSource failed: %v", err)
	}
	defer bundle.Close()

	if gitCalled {
		t.Fatalf("local git fallback was called even though archive answered")
	}
	if bundle.origin.SourceKind != "git" || bundle.origin.Commit != commit {
		t.Fatalf("origin = %+v, want git commit %s", bundle.origin, commit)
	}
	if len(seenAuth) != 2 || seenAuth[0] != wantAuth || seenAuth[1] != wantAuth {
		t.Fatalf("Authorization headers = %#v, want [%q, %q]", seenAuth, wantAuth, wantAuth)
	}
	if bundle.market.Name != "Test Extensions" || len(bundle.market.Extensions) != 1 {
		t.Fatalf("unexpected marketplace: %+v", bundle.market)
	}
}

func TestExtensionFetcherStripsAuthorizationOnCrossOriginRedirect(t *testing.T) {
	const token = "ghp_redirect_secret_99999"
	zipBytes := sampleExtensionMarketplaceZip(t)

	var targetAuth string
	targetSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/zip")
		_, _ = w.Write(zipBytes)
	}))
	defer targetSrv.Close()

	var sourceAuth string
	sourceSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sourceAuth = r.Header.Get("Authorization")
		http.Redirect(w, r, targetSrv.URL+"/actual.zip", http.StatusFound)
	}))
	defer sourceSrv.Close()

	// Combine trust pools from both test TLS servers.
	pool := sourceSrv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs.Clone()
	pool.AddCert(targetSrv.Certificate())
	tlsCfg := sourceSrv.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	tlsCfg.RootCAs = pool

	fetcher := &extensionFetcher{
		http: &companionFetcher{
			refuse: func(netip.Addr) bool { return false },
			tls:    tlsCfg,
		},
	}

	bundle, err := fetcher.fetchSource(context.Background(), sourceSrv.URL+"/pack.zip", token)
	if err != nil {
		t.Fatalf("fetchSource failed: %v", err)
	}
	defer bundle.Close()

	if sourceAuth != extensionBasicAuthHeader(token) {
		t.Fatalf("initial origin auth = %q, want Basic auth", sourceAuth)
	}
	if targetAuth != "" {
		t.Fatalf("cross-origin redirect leaked Authorization header: %q", targetAuth)
	}
}

func TestExtensionFetcherSSRFRefusedWithoutGitFallback(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()

	gitCalled := false
	fetcher := &extensionFetcher{
		http: &companionFetcher{
			// Default wsnetguard.RefuseLocal blocks 127.0.0.1!
			tls: srv.Client().Transport.(*http.Transport).TLSClientConfig,
		},
		runGit: func(ctx context.Context, env []string, args ...string) ([]byte, error) {
			gitCalled = true
			return nil, errors.New("git fallback must not bypass SSRF guard")
		},
	}

	_, err := fetcher.fetchSource(context.Background(), srv.URL+"/org/market", "pat")
	if err == nil {
		t.Fatalf("expected SSRF refusal error")
	}
	var refused *wsnetguard.RefusedError
	if !errors.As(err, &refused) {
		t.Fatalf("expected wsnetguard.RefusedError, got %v", err)
	}
	if gitCalled {
		t.Fatalf("git fallback ran despite SSRF refusal")
	}
}

func TestExtensionFetcherGitFallbackAfterBothArchivePatternsFail(t *testing.T) {
	const (
		commit = "fedcba9876543210fedcba9876543210fedcba98"
		token  = "glpat-super-secret-token-xyz"
	)
	var requestedPaths []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestedPaths = append(requestedPaths, r.URL.Path)
		if r.URL.Path == "/org/private-market/info/refs" {
			w.Header().Set("Content-Type", companionGitAdvertType)
			_, _ = w.Write(makeSmartHTTPAdvert(commit, "release"))
			return
		}
		// Both archive URL patterns return 404.
		http.NotFound(w, r)
	}))
	defer srv.Close()

	var capturedArgs []string
	var capturedEnv []string
	var hooksDirChecked bool

	fetcher := &extensionFetcher{
		http: &companionFetcher{
			refuse: func(netip.Addr) bool { return false },
			tls:    srv.Client().Transport.(*http.Transport).TLSClientConfig,
		},
		lookPath: func(file string) (string, error) { return "/usr/bin/git", nil },
		runGit: func(ctx context.Context, env []string, args ...string) ([]byte, error) {
			capturedArgs = append([]string(nil), args...)
			capturedEnv = append([]string(nil), env...)

			// Verify hooks dir exists and is empty at invocation time.
			for i := 0; i < len(args)-1; i++ {
				if args[i] == "-c" && strings.HasPrefix(args[i+1], "core.hooksPath=") {
					hooksDir := strings.TrimPrefix(args[i+1], "core.hooksPath=")
					entries, err := os.ReadDir(hooksDir)
					if err != nil {
						return nil, fmt.Errorf("hooks dir unreadable: %w", err)
					}
					if len(entries) != 0 {
						return nil, fmt.Errorf("hooks dir not empty: %d entries", len(entries))
					}
					hooksDirChecked = true
				}
			}

			// Simulate git clone creating the repo directory + .git + marketplace + extension.
			dest := args[len(args)-1]
			if err := os.MkdirAll(filepath.Join(dest, ".git", "hooks"), 0o755); err != nil {
				return nil, err
			}
			if err := os.WriteFile(filepath.Join(dest, ".git", "HEAD"), []byte("ref: refs/heads/release\n"), 0o644); err != nil {
				return nil, err
			}
			if err := os.MkdirAll(filepath.Join(dest, "exts", "cloned-ext", "pkg"), 0o755); err != nil {
				return nil, err
			}
			market := `{"schema":"ws-extension-marketplace/v1","name":"Private Market","extensions":[{"id":"cloned-ext","name":"Cloned Ext","version":"1.2.3","path":"exts/cloned-ext"}]}`
			manifest := `{"id":"cloned-ext","name":"Cloned Ext","version":"1.2.3","protocol":"ws-ext/v1","runtime":"python","entrypoint":"pkg/run.py"}`
			_ = os.WriteFile(filepath.Join(dest, "marketplace.json"), []byte(market), 0o644)
			_ = os.WriteFile(filepath.Join(dest, "exts", "cloned-ext", "ws-extension.json"), []byte(manifest), 0o644)
			_ = os.WriteFile(filepath.Join(dest, "exts", "cloned-ext", "pkg", "run.py"), []byte("print('cloned')\n"), 0o644)
			return []byte("Cloning into repo..."), nil
		},
	}

	bundle, err := fetcher.fetchSource(context.Background(), srv.URL+"/org/private-market#release", token)
	if err != nil {
		t.Fatalf("fetchSource with git fallback failed: %v", err)
	}
	defer bundle.Close()

	// Both archive URL patterns must have been tried before local git ran.
	wantPaths := []string{
		"/org/private-market/info/refs",
		"/org/private-market/archive/" + commit + ".zip",
		"/org/private-market/-/archive/" + commit + "/private-market-" + commit + ".zip",
	}
	if !slices.Equal(requestedPaths, wantPaths) {
		t.Fatalf("requestedPaths = %v, want %v", requestedPaths, wantPaths)
	}
	if !hooksDirChecked {
		t.Fatalf("expected -c core.hooksPath=<empty dir> in git args: %v", capturedArgs)
	}

	// Verify hardened git args and that PAT NEVER appears in argv or URL.
	joinedArgs := strings.Join(capturedArgs, " ")
	for _, mustHave := range []string{
		"protocol.file.allow=never",
		"protocol.http.allow=never",
		"submodule.recurse=false",
		"clone --depth 1 --no-recurse-submodules --branch=release -- " + srv.URL + "/org/private-market",
	} {
		if !strings.Contains(joinedArgs, mustHave) {
			t.Errorf("git args missing %q: %v", mustHave, capturedArgs)
		}
	}
	if strings.Contains(joinedArgs, token) || strings.Contains(joinedArgs, extensionBasicAuthHeader(token)) {
		t.Fatalf("PAT leaked into git argv: %v", capturedArgs)
	}

	// Verify env carries GIT_TERMINAL_PROMPT=0 and PAT via GIT_CONFIG_COUNT/http.<origin>/.extraHeader.
	envMap := map[string]string{}
	for _, kv := range capturedEnv {
		if k, v, ok := strings.Cut(kv, "="); ok {
			envMap[k] = v
		}
	}
	if envMap["GIT_TERMINAL_PROMPT"] != "0" {
		t.Errorf("GIT_TERMINAL_PROMPT = %q, want 0", envMap["GIT_TERMINAL_PROMPT"])
	}
	if envMap["GIT_CONFIG_COUNT"] != "1" {
		t.Errorf("GIT_CONFIG_COUNT = %q, want 1", envMap["GIT_CONFIG_COUNT"])
	}
	wantKey := "http." + srv.URL + "/.extraHeader"
	if envMap["GIT_CONFIG_KEY_0"] != wantKey {
		t.Errorf("GIT_CONFIG_KEY_0 = %q, want %q", envMap["GIT_CONFIG_KEY_0"], wantKey)
	}
	wantVal := "Authorization: " + extensionBasicAuthHeader(token)
	if envMap["GIT_CONFIG_VALUE_0"] != wantVal {
		t.Errorf("GIT_CONFIG_VALUE_0 = %q, want %q", envMap["GIT_CONFIG_VALUE_0"], wantVal)
	}

	// .git must be stripped from the cloned directory.
	if _, err := os.Stat(filepath.Join(bundle.cloneDir, ".git")); !os.IsNotExist(err) {
		t.Fatalf(".git directory was not removed from cloned source")
	}
	if bundle.origin.Commit != commit {
		t.Fatalf("commit = %q, want %q", bundle.origin.Commit, commit)
	}
}

func TestExtensionFetcherGitFallbackErrors(t *testing.T) {
	t.Run("missing git returns documented error", func(t *testing.T) {
		fetcher := &extensionFetcher{
			lookPath: func(file string) (string, error) { return "", errors.New("executable file not found") },
		}
		_, err := fetcher.fetchSource(context.Background(), "ssh://git@git.example.com/org/repo.git", "")
		if err == nil {
			t.Fatalf("expected missing git error")
		}
		if !errors.Is(err, errExtensionGitMissing) || !strings.Contains(err.Error(), "install Git or use an archive URL") {
			t.Fatalf("error = %v, want errExtensionGitMissing with documented guidance", err)
		}
	})

	t.Run("non-https non-ssh schemes refused even on direct cloneGitSource", func(t *testing.T) {
		fetcher := &extensionFetcher{
			lookPath: func(file string) (string, error) { return "/usr/bin/git", nil },
			runGit: func(ctx context.Context, env []string, args ...string) ([]byte, error) {
				t.Fatalf("git must never run for refused scheme: %v", args)
				return nil, nil
			},
		}
		for _, bad := range []extensionSource{
			{scheme: "http", url: "http://example.com/org/repo"},
			{scheme: "file", url: "file:///etc/passwd"},
			{scheme: "git", url: "git://example.com/org/repo"},
			{scheme: "https", url: "https://user:pass@example.com/org/repo"},
			{scheme: "https", url: "/local/path/repo"},
		} {
			_, err := fetcher.cloneGitSource(context.Background(), bad, "", "", newCompanionInflate())
			if !errors.Is(err, errExtensionGitSchemeRefused) {
				t.Errorf("cloneGitSource(%+v) error = %v, want errExtensionGitSchemeRefused", bad, err)
			}
		}
	})
}

func TestFetchExternalExtensionZipRefusesSHA256MismatchBeforeOpening(t *testing.T) {
	// Serve garbage (non-zip) bytes: if openCompanionArchive ran before sha256 check,
	// we would get errCompanionNotZip instead of errCompanionPackSHA256!
	body := []byte("NOT A ZIP AT ALL - MUST FAIL SHA256 BEFORE ZIP OPEN")
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(body)
	}))
	defer srv.Close()

	fetcher := &extensionFetcher{
		http: &companionFetcher{
			refuse: func(netip.Addr) bool { return false },
			tls:    srv.Client().Transport.(*http.Transport).TLSClientConfig,
		},
	}

	entry := ExtensionMarketplaceEntry{
		ID:     "ext-a",
		URL:    srv.URL + "/ext-a.zip",
		SHA256: strings.Repeat("a", 64),
	}
	_, err := fetcher.fetchExternalExtensionZip(context.Background(), srv.URL+"/market", entry, "", newCompanionInflate())
	if !errors.Is(err, errCompanionPackSHA256) {
		t.Fatalf("error = %v, want errCompanionPackSHA256 (must reject before opening archive)", err)
	}
	if errors.Is(err, errCompanionNotZip) {
		t.Fatalf("archive was opened despite sha256 mismatch")
	}

	// Now verify matching sha256 DOES open valid zip.
	goodZip := makeTestZip(t, map[string][]byte{
		"ws-extension.json": []byte(`{"id":"ext-a","name":"Ext A","version":"1.0.0","protocol":"ws-ext/v1","runtime":"python","entrypoint":"main.py"}`),
		"main.py":           []byte("pass\n"),
	})
	sum := sha256.Sum256(goodZip)
	body = goodZip
	entry.SHA256 = hex.EncodeToString(sum[:])

	// Re-serve goodZip on a fresh server so there's no data race on body.
	goodSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(goodZip)
	}))
	defer goodSrv.Close()
	fetcher.http = &companionFetcher{
		refuse: func(netip.Addr) bool { return false },
		tls:    goodSrv.Client().Transport.(*http.Transport).TLSClientConfig,
	}
	entry.URL = goodSrv.URL + "/ext-a.zip"
	arch, err := fetcher.fetchExternalExtensionZip(context.Background(), goodSrv.URL+"/market", entry, "", newCompanionInflate())
	if err != nil {
		t.Fatalf("valid sha256 external zip failed: %v", err)
	}
	if _, ok := arch.files["ws-extension.json"]; !ok {
		t.Fatalf("opened external archive missing ws-extension.json")
	}
}

func TestParseExtensionMarketplaceRejectsInvalidSchemaAndEntries(t *testing.T) {
	badSchema := `{"schema":"ws-companion-marketplace/v1","name":"Wrong","extensions":[]}`
	if _, err := parseExtensionMarketplace([]byte(badSchema)); err == nil {
		t.Fatalf("expected wrong schema error")
	}

	// Valid marketplace with one good path entry, one good url entry, and one bad entry (missing sha256).
	doc := map[string]any{
		"schema": "ws-extension-marketplace/v1",
		"name":   "Mixed Market",
		"extensions": []map[string]any{
			{
				"id":          "good-path",
				"name":        "Good Path",
				"version":     "1.0.0",
				"author":      "Author",
				"license":     "MIT",
				"description": "Local path entry",
				"path":        "exts/good-path",
			},
			{
				"id":      "good-url",
				"name":    "Good URL",
				"version": "2.1.0-rc.1",
				"url":     "https://cdn.example.com/good-url.zip",
				"sha256":  strings.Repeat("b", 64),
			},
			{
				"id":      "bad-url",
				"name":    "Bad URL",
				"version": "1.0.0",
				"url":     "https://cdn.example.com/bad-url.zip",
			},
		},
	}
	raw, _ := json.Marshal(doc)
	m, err := parseExtensionMarketplace(raw)
	if err != nil {
		t.Fatalf("parseExtensionMarketplace failed: %v", err)
	}
	if len(m.Extensions) != 3 {
		t.Fatalf("extensions = %d, want 3", len(m.Extensions))
	}
	if m.Extensions[0].Err != nil || m.Extensions[1].Err != nil {
		t.Fatalf("valid entries errored: %v / %v", m.Extensions[0].Err, m.Extensions[1].Err)
	}
	if m.Extensions[2].Err == nil {
		t.Fatalf("expected bad-url entry error for missing sha256")
	}
}

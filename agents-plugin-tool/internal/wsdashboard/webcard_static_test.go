package wsdashboard

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Use a synthetic home without changing XDG: dashboard fixtures own their
// caches, and no real provider credential location belongs in these tests.
func webCardHome(t *testing.T) string {
	t.Helper()
	home := filepath.Join(wstestutil.CanonicalTempDir(t), "home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, key := range []string{"GH_CONFIG_DIR", "GLAB_CONFIG_DIR", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "PI_CODING_AGENT_DIR", "KUBECONFIG", "AWS_SHARED_CREDENTIALS_FILE", "AWS_CONFIG_FILE", "APPDATA", "WS_CACHE_HOME"} {
		t.Setenv(key, "")
	}
	return home
}

func webCardBody(values map[string]string) string {
	body, err := json.Marshal(values)
	if err != nil {
		panic(err)
	}
	return string(body)
}

func webCardMount(t *testing.T, g *webRegistry, root, path string, owner bool) *webEntry {
	t.Helper()
	e, _, err := g.registerDirForOwner(root, path, owner)
	if err != nil {
		t.Fatalf("register %q owner=%v: %v", path, owner, err)
	}
	return e
}

// Dial the actual loopback socket while sending the entry's registered Host;
// *.localhost DNS support is a browser contract, not a Go resolver prerequisite.
func webCardStaticGet(t *testing.T, g *webRegistry, e *webEntry, path string, headers map[string]string) (int, http.Header, string) {
	t.Helper()
	port := webPort(g, e.id)
	h := map[string]string{"Host": net.JoinHostPort(e.originHost("127.0.0.1"), strconv.Itoa(port))}
	for k, v := range headers {
		h[k] = v
	}
	return webGet(t, "http://127.0.0.1:"+strconv.Itoa(port)+path, h)
}

func TestWebCardOwnerOutsideDirectories(t *testing.T) {
	home := webCardHome(t)
	f := startPageFixture(t)
	for _, target := range []struct{ path, rel string }{
		{filepath.Join(home, "direct"), "direct"},
		{"~/Downloads/demo", "Downloads/demo"},
	} {
		t.Run(target.rel, func(t *testing.T) {
			dir := filepath.Join(home, filepath.FromSlash(target.rel))
			webWrite(t, dir, "index.html", "<html><head></head><body>outside-page</body></html>")
			reg := registerWebTarget(t, f, webCardBody(map[string]string{"path": target.path, "card_instance_id": "tab_A-1"}))
			if reg.Kind != "static" || reg.Base != filepath.ToSlash(dir) || reg.Path != "/" || reg.CardInstanceID != "tab_A-1" {
				t.Fatalf("outside registration = %+v", reg)
			}
			if len(reg.ID) != 24 || strings.Trim(reg.ID, "0123456789abcdef") != "" || reg.OriginHost != reg.ID+".localhost" ||
				reg.Origin != "http://"+net.JoinHostPort(reg.OriginHost, strconv.Itoa(webPort(f.d.web, reg.ID))) {
				t.Fatalf("isolated registration = %+v", reg)
			}
			f.d.web.mu.Lock()
			e := f.d.web.byID[reg.ID]
			f.d.web.mu.Unlock()
			code, h, body := webCardStaticGet(t, f.d.web, e, "/", nil)
			if code != 200 || !strings.Contains(body, "outside-page") || !strings.Contains(body, webInjectPath) {
				t.Fatalf("outside GET = %d: %s", code, body)
			}
			if got := webCSPDirective(h.Get("Content-Security-Policy"), "frame-ancestors"); got != f.d.web.webAncestors() {
				t.Errorf("static ancestors = %q", got)
			}
			if webCSPDirective(h.Get("Content-Security-Policy"), "connect-src") != "" {
				t.Error("static CSP restricted external APIs")
			}
			if !f.d.web.activeRegistration(reg.ID, reg.Origin) {
				t.Error("returned origin is not active")
			}
			rec := httptest.NewRecorder()
			req := httptest.NewRequest("GET", f.base+"/health", nil)
			req.Host, req.RemoteAddr = net.JoinHostPort(reg.OriginHost, strconv.Itoa(f.d.Endpoint().Port)), "127.0.0.1:50000"
			localhostTestHandler(t, f.d).ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Errorf("dashboard accepted isolated Host: %d", rec.Code)
			}
		})
	}
}

func TestWebCardOwnerBuildScopesAndRestrictedReuse(t *testing.T) {
	webCardHome(t)
	root := wstestutil.CanonicalTempDir(t)
	g, _ := newTestWebRegistry(t)
	gitRun(t, root, "init", "-q")
	webWrite(t, root, ".gitignore", "dist/\nbuild/\n*.secret\n")
	webWrite(t, root, "site/index.html", "<html>ordinary</html>")
	webWrite(t, root, "site/key.secret", "ignored")
	for _, base := range []string{"dist", "build", "site/dist", "site/build"} {
		webWrite(t, root, base+"/index.html", "<html>build-output</html>")
		e := webCardMount(t, g, root, base, true)
		if code, _, body := webCardStaticGet(t, g, e, "/", nil); code != 200 || !strings.Contains(body, "build-output") {
			t.Errorf("owner %s serving = %d: %s", base, code, body)
		}
		if _, _, err := g.registerDir(root, base); err == nil {
			t.Errorf("restricted caller registered ignored %s", base)
		}
	}
	owner := webCardMount(t, g, root, "site", true)
	restricted := webCardMount(t, g, root, "site", false)
	if owner.id == restricted.id {
		t.Fatal("owner policy reused by restricted caller")
	}
	for _, c := range []struct {
		e    *webEntry
		want int
	}{{owner, 200}, {restricted, 404}} {
		if code, _, _ := webCardStaticGet(t, g, c.e, "/key.secret", nil); code != c.want {
			t.Errorf("owner=%v ignored read=%d", c.e.ownerOnly, code)
		}
	}
	for _, path := range []string{filepath.Join(root, "site"), "site/index.html", "site/../site"} {
		if e := webCardMount(t, g, root, path, true); e.id != owner.id {
			t.Errorf("equivalent %q has new id", path)
		}
	}
	nested := webCardMount(t, g, filepath.Join(root, "site"), "dist", true)
	if nested.id == webCardMount(t, g, root, "site/dist", true).id || nested.base != "dist" {
		t.Error("nested session lost its own registration scope")
	}
	rootFile := webWrite(t, root, "root.html", "<html>root-file</html>")
	webWrite(t, root, "sibling.html", "<html>sibling</html>")
	e := webCardMount(t, g, root, rootFile, true)
	if e.base != "" || e.file != "root.html" {
		t.Fatalf("root file scope = %+v", e)
	}
	for _, path := range []string{"/sibling.html", "/site/index.html", "/"} {
		if code, _, _ := webCardStaticGet(t, g, e, path, nil); code != 404 {
			t.Errorf("root-file GET %s = %d", path, code)
		}
	}
	if code, _, _ := webCardStaticGet(t, g, e, "/root.html", nil); code != 200 {
		t.Errorf("root-file GET = %d", code)
	}
}

func TestWebCardOutsideBuildOutput(t *testing.T) {
	home := webCardHome(t)
	root := wstestutil.CanonicalTempDir(t)
	outside := filepath.Join(home, "demo")
	g, _ := newTestWebRegistry(t)
	webWrite(t, outside, ".gitignore", "dist/\nbuild/\n")
	gitRun(t, outside, "init", "-q")
	for _, base := range []string{"dist", "build"} {
		webWrite(t, outside, base+"/index.html", "<html>outside-build</html>")
		e := webCardMount(t, g, root, filepath.Join(outside, base), true)
		if code, _, body := webCardStaticGet(t, g, e, "/", nil); code != 200 || !strings.Contains(body, "outside-build") {
			t.Errorf("%s GET = %d: %s", base, code, body)
		}
	}
}

func TestWebCardStaticRefusesFilesEscapesAndDotAliases(t *testing.T) {
	home := webCardHome(t)
	root := wstestutil.CanonicalTempDir(t)
	g, _ := newTestWebRegistry(t)
	outside := filepath.Join(home, "outside")
	file := webWrite(t, outside, "index.html", "<html>outside</html>")
	webWrite(t, root, ".hidden/index.html", "<html>hidden</html>")
	webWrite(t, root, "site/.secret.html", "<html>secret</html>")
	for _, pair := range [][2]string{{outside, filepath.Join(root, "escape")}, {filepath.Join(root, ".hidden"), filepath.Join(root, "alias")}} {
		if err := os.Symlink(pair[0], pair[1]); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
	}
	rel, err := filepath.Rel(root, outside)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{file, rel, "escape", "escape/index.html", ".hidden", "alias", "site/.secret.html", root, filepath.Join(home, ".hidden")} {
		var refusal *webRefusal
		if _, _, err := g.registerDirForOwner(root, path, true); !errors.As(err, &refusal) {
			t.Errorf("register %q = %v, want refusal", path, err)
		}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.byID) != 0 || len(g.byKey) != 0 {
		t.Error("refusals retained registrations")
	}
}

func TestWebCardStaticRegisteredPathSwap(t *testing.T) {
	home := webCardHome(t)
	root := wstestutil.CanonicalTempDir(t)
	dir := filepath.Join(home, "site")
	other := filepath.Join(home, "other")
	webWrite(t, dir, "index.html", "<html>original</html>")
	webWrite(t, other, "index.html", "<html>replacement</html>")
	g, _ := newTestWebRegistry(t)
	e := webCardMount(t, g, root, dir, true)
	if code, _, _ := webCardStaticGet(t, g, e, "/", nil); code != 200 {
		t.Fatal(code)
	}
	if err := os.Rename(dir, dir+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, dir); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if code, _, body := webCardStaticGet(t, g, e, "/", nil); code != 404 {
		t.Errorf("swapped mount = %d: %s", code, body)
	}
}

func TestWebCardStaticSensitiveAncestorsAndAliases(t *testing.T) {
	home := webCardHome(t)
	root := wstestutil.CanonicalTempDir(t)
	g, _ := newTestWebRegistry(t)
	// Missing credential tails must still protect these existing ancestors.
	for _, dir := range []string{".config", ".cache", ".ssh", ".aws", ".gnupg", ".codex", ".claude"} {
		if err := os.MkdirAll(filepath.Join(home, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{home, filepath.Dir(home), filepath.VolumeName(home) + string(filepath.Separator), filepath.Join(home, ".config"), filepath.Join(home, ".cache"), filepath.Join(home, ".ssh"), filepath.Join(home, ".aws"), filepath.Join(home, ".gnupg"), filepath.Join(home, ".codex"), filepath.Join(home, ".claude")} {
		if _, _, err := g.registerDirForOwner(root, path, true); err == nil {
			t.Errorf("sensitive ancestor accepted: %s", path)
		}
	}
	// Use an ordinary spelling: dot refusal alone cannot satisfy this test.
	credentials := filepath.Join(home, "credentials")
	if err := os.MkdirAll(credentials, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GH_CONFIG_DIR", filepath.Join(credentials, "missing", "gh"))
	alias := filepath.Join(home, "alias")
	if err := os.Symlink(credentials, alias); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	for _, path := range []string{credentials, alias} {
		if _, _, err := g.registerDirForOwner(root, path, true); err == nil {
			t.Errorf("credential ancestor alias accepted: %s", path)
		}
	}
	// A credential path itself may name an alias with a missing final tail.
	t.Setenv("GH_CONFIG_DIR", filepath.Join(alias, "absent", "gh"))
	if _, _, err := g.registerDirForOwner(root, credentials, true); err == nil {
		t.Error("resolved credential ancestor with missing tail accepted")
	}
	// Exercise home identity independently of equal lexical spellings.
	deny := &denySet{loaded: true, fixed: true, homes: []string{alias}}
	if !webStaticMountDenied(deny, credentials, credentials) {
		t.Error("home alias identity accepted")
	}
}

func TestWebCardStaticDynamicCredentialRootsPerRead(t *testing.T) {
	webCardHome(t)
	root := wstestutil.CanonicalTempDir(t)
	g, _ := newTestWebRegistry(t)
	for _, c := range []struct {
		name, env string
		suffix    string
	}{
		{"dashboard", "WS_CACHE_HOME", "dashboard/endpoint.json"},
		{"auth", "WS_CACHE_HOME", "dashboard/auth/credentials.json"},
		{"provider", "CODEX_HOME", "auth.json"},
		{"github", "GH_CONFIG_DIR", "token.txt"},
		{"slot", "", "auth.json"},
	} {
		t.Run(c.name, func(t *testing.T) {
			base := filepath.Join(root, c.name)
			target := webWrite(t, base, c.suffix, "credential")
			webWrite(t, base, "safe.html", "<html>safe</html>")
			e := webCardMount(t, g, root, c.name, true)
			if code, _, _ := webCardStaticGet(t, g, e, "/"+c.suffix, nil); code != 200 {
				t.Fatalf("before relocation = %d", code)
			}
			if c.env == "" {
				t.Cleanup(wscred.RegisterTempSlotDir(base))
			} else {
				t.Setenv(c.env, base)
			}
			if code, _, body := webCardStaticGet(t, g, e, "/"+c.suffix, nil); code != 404 {
				t.Errorf("relocated credential GET = %d: %s", code, body)
			}
			alias := filepath.Join(base, "alias.txt")
			if err := os.Link(target, alias); err != nil {
				t.Skipf("hardlinks unavailable: %v", err)
			}
			if code, _, body := webCardStaticGet(t, g, e, "/alias.txt", nil); code != 404 {
				t.Errorf("credential hardlink GET = %d: %s", code, body)
			}
		})
	}
}

func TestWebCardStaticPerFileDotSymlinkAndHardlinkRefusal(t *testing.T) {
	home := webCardHome(t)
	root := wstestutil.CanonicalTempDir(t)
	site := filepath.Join(home, "site")
	webWrite(t, site, "index.html", "<html>site</html>")
	webWrite(t, site, ".hidden.txt", "hidden")
	webWrite(t, site, ".private/file.txt", "hidden")
	secret := webWrite(t, home, ".netrc", "SECRET")
	outside := webWrite(t, home, "other/plain.txt", "outside")
	g, _ := newTestWebRegistry(t)
	e := webCardMount(t, g, root, site, true)
	for _, pair := range [][2]string{{outside, "escape.txt"}, {filepath.Join(site, ".private"), "alias"}, {filepath.Join(site, ".hidden.txt"), "visible.txt"}} {
		if err := os.Symlink(pair[0], filepath.Join(site, pair[1])); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
	}
	if err := os.Link(secret, filepath.Join(site, "credential.txt")); err != nil {
		t.Skipf("hardlinks unavailable: %v", err)
	}
	for _, path := range []string{"/.hidden.txt", "/.private/file.txt", "/alias/file.txt", "/visible.txt", "/escape.txt", "/credential.txt"} {
		if code, _, body := webCardStaticGet(t, g, e, path, nil); code != 404 {
			t.Errorf("GET %s = %d: %s", path, code, body)
		}
	}
	if code, _, _ := webCardStaticGet(t, g, e, "/", nil); code != 200 {
		t.Errorf("safe sibling GET = %d", code)
	}
}

func TestWebCardOutsideListenerHostAndFetchBoundary(t *testing.T) {
	home := webCardHome(t)
	root := wstestutil.CanonicalTempDir(t)
	dir := filepath.Join(home, "site")
	webWrite(t, dir, "index.html", "<html>site</html>")
	g, _ := newTestWebRegistry(t)
	e := webCardMount(t, g, root, dir, true)
	port := webPort(g, e.id)
	host := net.JoinHostPort(e.id+".localhost", strconv.Itoa(port))
	for _, bad := range []string{"127.0.0.1:" + strconv.Itoa(port), "localhost:" + strconv.Itoa(port), "[::1]:" + strconv.Itoa(port), host + ".evil", e.id + ".localhost", net.JoinHostPort(e.id+".localhost", strconv.Itoa(port+1)), net.JoinHostPort(strings.Repeat("a", 24)+".localhost", strconv.Itoa(port))} {
		if code, _, _ := webCardStaticGet(t, g, e, "/", map[string]string{"Host": bad}); code != 403 {
			t.Errorf("Host %q = %d", bad, code)
		}
	}
	for _, c := range []struct {
		headers map[string]string
		want    int
	}{
		{map[string]string{"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Dest": "iframe", "Sec-Fetch-Mode": "navigate"}, 200},
		{map[string]string{"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Dest": "empty", "Sec-Fetch-Mode": "cors"}, 403},
		{map[string]string{"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Dest": "iframe", "Sec-Fetch-Mode": "cors"}, 403},
		{map[string]string{"Origin": "http://" + host}, 200},
		{map[string]string{"Origin": "http://localhost:" + strconv.Itoa(port)}, 403},
		{map[string]string{"Origin": "http://evil.example"}, 403},
		{map[string]string{"Origin": "null"}, 403},
		{map[string]string{"Origin": "http://" + host, "Sec-Fetch-Site": "cross-site", "Sec-Fetch-Dest": "iframe", "Sec-Fetch-Mode": "navigate"}, 403},
	} {
		if code, _, _ := webCardStaticGet(t, g, e, "/", c.headers); code != c.want {
			t.Errorf("headers %v = %d, want %d", c.headers, code, c.want)
		}
	}
	g.mu.Lock()
	listener := e.ln
	g.mu.Unlock()
	req := httptest.NewRequest("GET", "http://"+host+"/", nil)
	req.RemoteAddr = "192.168.1.4:50000"
	rec := httptest.NewRecorder()
	listener.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Errorf("LAN peer = %d", rec.Code)
	}
}

func TestWebCardOutsideEquivalentOwnerScopes(t *testing.T) {
	home := webCardHome(t)
	root := wstestutil.CanonicalTempDir(t)
	dir := filepath.Join(home, "site")
	webWrite(t, dir, "index.html", "<html>site</html>")
	webWrite(t, dir, "child/index.html", "<html>child</html>")
	g, _ := newTestWebRegistry(t)
	e := webCardMount(t, g, root, dir, true)
	alias := filepath.Join(home, "alias")
	if err := os.Symlink(dir, alias); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	for _, path := range []string{"~/site", alias, dir + string(filepath.Separator)} {
		if same := webCardMount(t, g, root, path, true); same != e {
			t.Errorf("equivalent outside path %s changed ID", path)
		}
	}
	if narrow := webCardMount(t, g, root, filepath.Join(dir, "child"), true); narrow.id == e.id {
		t.Error("narrow outside scope reused broad ID")
	}
	if _, _, err := g.registerDir(root, dir); err == nil {
		t.Error("restricted caller reused owner outside registration")
	}
}

func TestWebCardStaticRelocatedCredentialAncestors(t *testing.T) {
	for _, key := range []string{"WS_CACHE_HOME", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "PI_CODING_AGENT_DIR", "GH_CONFIG_DIR", "slot"} {
		t.Run(key, func(t *testing.T) {
			home := webCardHome(t)
			root := wstestutil.CanonicalTempDir(t)
			dir := filepath.Join(home, "ordinary")
			webWrite(t, dir, "index.html", "<html>safe-before-relocation</html>")
			g, _ := newTestWebRegistry(t)
			e := webCardMount(t, g, root, dir, true)
			if code, _, _ := webCardStaticGet(t, g, e, "/", nil); code != 200 {
				t.Fatal(code)
			}
			// The credential's final file/directory need not exist to protect
			// its parent, including a preexisting static mount.
			relocated := filepath.Join(dir, "missing", "provider")
			if key == "slot" {
				t.Cleanup(wscred.RegisterTempSlotDir(relocated))
			} else {
				t.Setenv(key, relocated)
			}
			if _, _, err := g.registerDirForOwner(root, dir, true); err == nil {
				t.Error("new credential ancestor registered")
			}
			if code, _, body := webCardStaticGet(t, g, e, "/", nil); code != 404 {
				t.Errorf("existing mount ignored credential relocation: %d %s", code, body)
			}
		})
	}
}

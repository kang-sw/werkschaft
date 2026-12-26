package wsdashboard

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// localDownload asks the route as a browser on this machine, with extra
// request headers and optional request marks (agentCurl).
func localDownload(t *testing.T, f *pageFixture, method, target string, hdr map[string]string, marks ...func(*http.Request) *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	local, _ := fsViewers(t, f)
	req := httptest.NewRequest(method, target, nil)
	req.RemoteAddr, req.Host = local.peer, local.host
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	localhostTestHandler(t, f.d).ServeHTTP(rec, marked(req, marks))
	return rec
}

// TestFSDownloadServesAnAttachment pins the answer: the file's bytes, an
// attachment named for it, nosniff, and a media type from its extension with
// an octet-stream fallback, to a local viewer and a LAN token holder alike.
func TestFSDownloadServesAnAttachment(t *testing.T) {
	f := startPageFixture(t, lanMode)
	local, lan := fsViewers(t, f)
	escapeTree(t, f)
	writeFile(t, filepath.Join(f.project, "docs", "LICENSE_x"), "NO-EXTENSION")
	for _, v := range []viewer{local, lan} {
		for _, c := range []struct{ path, body, ctype, name string }{
			{"notes.txt", "TEXT-INSIDE", "text/plain", "notes.txt"},
			{"docs/page.html", "<h1>HTML-INSIDE</h1>", "text/html", "page.html"},
			{"shot.png", "PNG-INSIDE", "image/png", "shot.png"},
			{"docs/LICENSE_x", "NO-EXTENSION", "application/octet-stream", "LICENSE_x"},
		} {
			rec := serve(f.d, v, http.MethodGet, "/s/livesession/fs/download?path="+url.QueryEscape(c.path), "")
			h := rec.Header()
			wantDisp := `attachment; filename="` + c.name + `"; filename*=UTF-8''` + c.name
			if rec.Code != http.StatusOK || rec.Body.String() != c.body {
				t.Errorf("%s: download %s = %d %q, want 200 %q", v.name, c.path, rec.Code, rec.Body.String(), c.body)
			}
			if !strings.HasPrefix(h.Get("Content-Type"), c.ctype) || h.Get("Content-Disposition") != wantDisp {
				t.Errorf("%s: download %s headers type %q disposition %q, want %q and %q", v.name, c.path, h.Get("Content-Type"), h.Get("Content-Disposition"), c.ctype, wantDisp)
			}
			if h.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(h.Get("Content-Security-Policy"), "sandbox") || h.Get("Cross-Origin-Resource-Policy") != "same-origin" {
				t.Errorf("%s: download %s lacks nosniff, a sandbox CSP, or CORP: %v", v.name, c.path, h)
			}
			assertNoCORS(t, h)
		}
	}
}

// TestFSDownloadRangeAndHead pins streaming from the open file: a Range
// answers 206 with the slice and HEAD answers the headers alone.
func TestFSDownloadRangeAndHead(t *testing.T) {
	f := startPageFixture(t, lanMode)
	escapeTree(t, f)
	rec := localDownload(t, f, http.MethodGet, "/s/livesession/fs/download?path=notes.txt", map[string]string{"Range": "bytes=0-3"})
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "TEXT" || rec.Header().Get("Content-Range") != "bytes 0-3/11" {
		t.Errorf("range = %d %q %q, want 206 TEXT bytes 0-3/11", rec.Code, rec.Body.String(), rec.Header().Get("Content-Range"))
	}
	rec = localDownload(t, f, http.MethodHead, "/s/livesession/fs/download?path=notes.txt", nil)
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 || rec.Header().Get("Content-Length") != "11" || rec.Header().Get("Content-Disposition") == "" {
		t.Errorf("head = %d body %d length %q, want 200, no body, length 11, an attachment", rec.Code, rec.Body.Len(), rec.Header().Get("Content-Length"))
	}
}

// TestFSDownloadRefusals pins the confinement as fs/raw has it: a traversal,
// a NUL, a folder, a missing file, an empty path, an unknown session, and a
// symlink or absolute path out of the root for a LAN viewer all answer 404; a
// cross-site fetch from a local browser too; a POST answers 405.
func TestFSDownloadRefusals(t *testing.T) {
	f := startPageFixture(t, lanMode)
	local, lan := fsViewers(t, f)
	outside, symlinks := escapeTree(t, f)
	refused := []string{"", "docs", "missing.txt", "docs/../../x", "..", "notes.txt%00", "a\x00b"}
	for _, v := range []viewer{local, lan} {
		for _, p := range refused {
			rec := serve(f.d, v, http.MethodGet, "/s/livesession/fs/download?path="+url.QueryEscape(p), "")
			if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "INSIDE") {
				t.Errorf("%s: download %q = %d %q, want 404", v.name, p, rec.Code, rec.Body.String())
			}
		}
		if rec := serve(f.d, v, http.MethodGet, "/s/nosuchsession/fs/download?path=notes.txt", ""); rec.Code != http.StatusNotFound {
			t.Errorf("%s: unknown session = %d, want 404", v.name, rec.Code)
		}
		if rec := serve(f.d, v, http.MethodPost, "/s/livesession/fs/download?path=notes.txt", "{}"); rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s: POST = %d, want 405", v.name, rec.Code)
		}
	}
	if rec := serve(f.d, lan, http.MethodGet, "/s/livesession/fs/download?path="+url.QueryEscape(filepath.Join(outside, "secret.txt")), ""); rec.Code != http.StatusNotFound {
		t.Errorf("lan absolute outside path = %d, want 404", rec.Code)
	}
	if symlinks {
		if rec := serve(f.d, lan, http.MethodGet, "/s/livesession/fs/download?path=escape.txt", ""); rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "OUTSIDE") {
			t.Errorf("lan symlink out of the root = %d %q, want 404", rec.Code, rec.Body.String())
		}
		if rec := serve(f.d, lan, http.MethodGet, "/s/livesession/fs/download?path=outlink/secret.txt", ""); rec.Code != http.StatusNotFound {
			t.Errorf("lan path through a symlinked folder = %d, want 404", rec.Code)
		}
	}
	rec := localDownload(t, f, http.MethodGet, "/s/livesession/fs/download?path=notes.txt", map[string]string{"Sec-Fetch-Site": "cross-site"})
	if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "INSIDE") {
		t.Errorf("cross-site local download = %d %q, want 404", rec.Code, rec.Body.String())
	}
}

// TestFSDownloadRefusesSensitivePaths pins the denylist: a credential
// folder's file is refused to a local browser that names the root holding it,
// as written and through a symlink, while a plain file beside it downloads.
func TestFSDownloadRefusesSensitivePaths(t *testing.T) {
	home := filepath.Join(wstestutil.CanonicalTempDir(t), "home")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, key := range []string{"GH_CONFIG_DIR", "GLAB_CONFIG_DIR", "XDG_CONFIG_HOME", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "KUBECONFIG", "AWS_SHARED_CREDENTIALS_FILE", "AWS_CONFIG_FILE", "APPDATA"} {
		t.Setenv(key, "")
	}
	writeFile(t, filepath.Join(home, ".ssh", "id_rsa"), "PRIVATE-KEY")
	writeFile(t, filepath.Join(home, "plain.txt"), "PLAIN")
	f := startPageFixture(t, lanMode)
	get := func(path string, marks ...func(*http.Request) *http.Request) *httptest.ResponseRecorder {
		return localDownload(t, f, http.MethodGet, "/s/livesession/fs/download?root="+url.QueryEscape(home)+"&path="+url.QueryEscape(path), nil, marks...)
	}
	if rec := get("plain.txt"); rec.Code != http.StatusOK || rec.Body.String() != "PLAIN" {
		t.Fatalf("plain file under home = %d %q, want 200", rec.Code, rec.Body.String())
	}
	// Credential refusals are pinned for an agent's ws/daemon.curl request.
	if rec := get(".ssh/id_rsa", agentCurl); rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "PRIVATE") {
		t.Errorf("credential file = %d %q, want 404", rec.Code, rec.Body.String())
	}
	if runtime.GOOS != "windows" {
		if err := os.Symlink(filepath.Join(home, ".ssh", "id_rsa"), filepath.Join(home, "harmless.txt")); err == nil {
			if rec := get("harmless.txt", agentCurl); rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "PRIVATE") {
				t.Errorf("symlink to a credential file = %d %q, want 404", rec.Code, rec.Body.String())
			}
		}
	}
}

// TestFSDownloadLANRefusesSecrets pins the LAN gate: a token holder gets 404
// for a dotenv file, git metadata, a private key, and a credential folder's
// file when the root holds one (the denylist), and still downloads a plain
// file and a source file beside them. A local browser may take the dotenv.
func TestFSDownloadLANRefusesSecrets(t *testing.T) {
	f := startPageFixture(t, lanMode)
	local, lan := fsViewers(t, f)
	escapeTree(t, f)
	// The session root is the home, so its .ssh is a denied credential folder.
	t.Setenv("HOME", f.project)
	t.Setenv("USERPROFILE", f.project)
	for _, key := range []string{"GH_CONFIG_DIR", "XDG_CONFIG_HOME", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "KUBECONFIG", "AWS_SHARED_CREDENTIALS_FILE", "AWS_CONFIG_FILE", "APPDATA"} {
		t.Setenv(key, "")
	}
	secrets := map[string]string{
		".env":             "DOTENV-SECRET",
		"app/.env.local":   "DOTENV-SECRET",
		".git/config":      "GIT-SECRET",
		"keys/server.pem":  "PEM-SECRET",
		"keys/id_ed25519":  "KEY-SECRET",
		".ssh/known_creds": "SSH-SECRET",
		".ENV":             "DOTENV-SECRET",
		"sub/.git/HEAD":    "GIT-SECRET",
		"deploy/prod.env":  "DOTENV-SECRET",
		"keys/store.p12":   "P12-SECRET",
	}
	// The credential store and its keyring, by name wherever they sit.
	secrets["auth/credentials.json"] = "CREDENTIAL-SECRET"
	secrets["auth/secret-keyring.json"] = "KEYRING-SECRET"
	secrets["auth/http-auth.json"] = "HTTP-AUTH-SECRET"
	secrets["auth/http-auth.json.staged"] = "HTTP-AUTH-SECRET"
	for p, body := range secrets {
		writeFile(t, filepath.Join(f.project, filepath.FromSlash(p)), body)
	}
	writeFile(t, filepath.Join(f.project, "src", "env.go"), "PLAIN-SOURCE")
	get := func(v viewer, p string) *httptest.ResponseRecorder {
		return serve(f.d, v, http.MethodGet, "/s/livesession/fs/download?path="+url.QueryEscape(p), "")
	}
	for p := range secrets {
		if rec := get(lan, p); rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "SECRET") {
			t.Errorf("lan download %q = %d %q, want 404", p, rec.Code, rec.Body.String())
		}
	}
	for p, body := range map[string]string{"notes.txt": "TEXT-INSIDE", "src/env.go": "PLAIN-SOURCE"} {
		if rec := get(lan, p); rec.Code != http.StatusOK || rec.Body.String() != body {
			t.Errorf("lan download %q = %d %q, want 200 %q", p, rec.Code, rec.Body.String(), body)
		}
	}
	if runtime.GOOS != "windows" {
		if err := os.Symlink(filepath.Join(f.project, ".git"), filepath.Join(f.project, "gitlink")); err == nil {
			if rec := get(lan, "gitlink/config"); rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "SECRET") {
				t.Errorf("lan download through a link to .git = %d %q, want 404", rec.Code, rec.Body.String())
			}
		}
	}
	if rec := get(local, ".env"); rec.Code != http.StatusOK || rec.Body.String() != "DOTENV-SECRET" {
		t.Errorf("local download of .env = %d %q, want 200", rec.Code, rec.Body.String())
	}
}

func TestScopedReadSecretNamesKeepLANPolicy(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{".envrc", ".environment", ".ENVRC", "nested/.env-custom"} {
		path := filepath.Join(root, filepath.FromSlash(name))
		if !IsSecretPathName(root, path) {
			t.Errorf("scoped read admitted %q", name)
		}
		if lanSecretName(root, path) {
			t.Errorf("LAN download name policy changed for %q", name)
		}
	}
	if IsSecretPathName(root, filepath.Join(root, "plain.txt")) {
		t.Fatal("plain file denied")
	}
}

// TestFSDownloadNames pins the saved name's escaping: the base name only,
// no control character or separator, an ASCII fallback that cannot break out
// of its quotes, and the exact name as an RFC 5987 value.
func TestFSDownloadNames(t *testing.T) {
	cases := []struct{ in, base, disp string }{
		{"a.txt", "a.txt", `attachment; filename="a.txt"; filename*=UTF-8''a.txt`},
		{`we"ird;na%me é.txt`, `we"ird;na%me é.txt`, `attachment; filename="we_ird_na_me _.txt"; filename*=UTF-8''we%22ird%3Bna%25me%20%C3%A9.txt`},
		{"한글 파일.md", "한글 파일.md", `attachment; filename="__ __.md"; filename*=UTF-8''%ED%95%9C%EA%B8%80%20%ED%8C%8C%EC%9D%BC.md`},
		{"x\r\nSet-Cookie: a=b.txt", "xSet-Cookie: a=b.txt", `attachment; filename="xSet-Cookie: a=b.txt"; filename*=UTF-8''xSet-Cookie%3A%20a%3Db.txt`},
		{`..\..\evil.exe`, `.._.._evil.exe`, `attachment; filename=".._.._evil.exe"; filename*=UTF-8''.._.._evil.exe`},
		{"a/b.txt", "a_b.txt", `attachment; filename="a_b.txt"; filename*=UTF-8''a_b.txt`},
		{"", "download", `attachment; filename="download"; filename*=UTF-8''download`},
		{"..", "download", `attachment; filename="download"; filename*=UTF-8''download`},
		{"\x01\x02", "download", `attachment; filename="download"; filename*=UTF-8''download`},
	}
	for _, c := range cases {
		base := downloadBaseName(c.in)
		if base != c.base {
			t.Errorf("downloadBaseName(%q) = %q, want %q", c.in, base, c.base)
		}
		if got := attachmentDisposition(base); got != c.disp {
			t.Errorf("attachmentDisposition(%q) = %q, want %q", base, got, c.disp)
		}
		if strings.ContainsAny(attachmentDisposition(base), "\r\n") {
			t.Errorf("disposition for %q holds a line break", c.in)
		}
	}
}

// TestFSDownloadOddFileName serves a file whose name needs every escape.
func TestFSDownloadOddFileName(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a quote cannot be part of a Windows file name")
	}
	f := startPageFixture(t, lanMode)
	local, _ := fsViewers(t, f)
	name := `we"ird;na%me é.txt`
	writeFile(t, filepath.Join(f.project, name), "ODD")
	rec := serve(f.d, local, http.MethodGet, "/s/livesession/fs/download?path="+url.QueryEscape(name), "")
	want := `attachment; filename="we_ird_na_me _.txt"; filename*=UTF-8''we%22ird%3Bna%25me%20%C3%A9.txt`
	if rec.Code != http.StatusOK || rec.Body.String() != "ODD" || rec.Header().Get("Content-Disposition") != want {
		t.Errorf("odd name = %d %q %q, want 200 ODD %q", rec.Code, rec.Body.String(), rec.Header().Get("Content-Disposition"), want)
	}
}

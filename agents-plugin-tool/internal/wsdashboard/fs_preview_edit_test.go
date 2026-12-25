package wsdashboard

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func previewEditBody(path, root, content, sha string, force bool) string {
	raw, _ := json.Marshal(fsPreviewEditRequest{Path: path, Root: root, Content: content, ExpectedSHA256: sha, Force: force})
	return string(raw)
}

func previewEditJSON(t *testing.T, rec *httptest.ResponseRecorder, status int) map[string]any {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status %d, want %d: %.1000s", rec.Code, status, rec.Body.String())
	}
	var a map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &a); err != nil {
		t.Fatal(err, rec.Body.String())
	}
	return a
}

func previewEditNoTemps(t *testing.T, root string) {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(root, ".ws-preview-*"))
	if err != nil || len(paths) != 0 {
		t.Fatalf("orphan temporary files: %v %v", paths, err)
	}
}

func TestFSSaveConventionsAndNoop(t *testing.T) {
	f := startPageFixture(t, lanMode)
	local, _ := fsViewers(t, f)
	for _, tc := range []struct {
		name, disk, eol string
		bom             bool
	}{
		{"lf.txt", "a\nb\n", "lf", false},
		{"crlf.txt", "a\r\nb\r\n", "crlf", false},
		{"bom-lf.txt", "\xef\xbb\xbfa\nb\n", "lf", true},
		{"bom-crlf.txt", "\xef\xbb\xbfa\r\nb\r\n", "crlf", true},
		{"empty.txt", "", "lf", false},
		{"empty.md", "", "lf", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(f.project, tc.name)
			writeFile(t, path, tc.disk)
			past := time.Unix(1234567890, 0)
			if err := os.Chtimes(path, past, past); err != nil {
				t.Fatal(err)
			}
			before, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			entries, err := os.ReadDir(f.project)
			if err != nil {
				t.Fatal(err)
			}
			code, preview := fsPreview(t, f, local, "path="+tc.name)
			if code != 200 || !preview.Editable {
				t.Fatalf("preview %d %+v", code, preview)
			}
			source := previewEditJSON(t, serve(f.d, local, "GET", "/s/livesession/fs/source?path="+tc.name, ""), 200)
			if source["raw_text"] != previewRawText([]byte(tc.disk)) || source["eol"] != tc.eol ||
				source["has_bom"] != tc.bom || source["sha256"] != previewSHA([]byte(tc.disk)) || source["editable"] != true {
				t.Fatalf("source %+v", source)
			}
			a := previewEditJSON(t, serve(f.d, local, "POST", "/s/livesession/fs/save",
				previewEditBody(tc.name, "", source["raw_text"].(string), source["sha256"].(string), false)), 200)
			after, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			afterEntries, err := os.ReadDir(f.project)
			if err != nil {
				t.Fatal(err)
			}
			if a["saved"] != false || a["noop"] != true || !before.ModTime().Equal(after.ModTime()) || len(entries) != len(afterEntries) {
				t.Fatalf("no-op changed file/directory: %+v %v %v", a, before.ModTime(), after.ModTime())
			}
			if runtime.GOOS != "windows" {
				if err := os.Chmod(path, 0o640); err != nil {
					t.Fatal(err)
				}
			}
			a = previewEditJSON(t, serve(f.d, local, "POST", "/s/livesession/fs/save",
				previewEditBody(tc.name, "", "new\ntext\n", source["sha256"].(string), false)), 200)
			want := "new\ntext\n"
			if tc.eol == "crlf" {
				want = strings.ReplaceAll(want, "\n", "\r\n")
			}
			if tc.bom {
				want = "\xef\xbb\xbf" + want
			}
			disk, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(disk) != want || a["saved"] != true || a["noop"] != false || a["eol"] != tc.eol || a["has_bom"] != tc.bom {
				t.Fatalf("save %+v disk %q want %q", a, disk, want)
			}
			if runtime.GOOS != "windows" {
				info, err := os.Stat(path)
				if err != nil || info.Mode().Perm() != 0o640 {
					t.Fatalf("mode %v %v", info, err)
				}
			}
			previewEditNoTemps(t, f.project)
		})
	}
}

func TestFSSaveConflictsForceDeletedAndMixed(t *testing.T) {
	f := startPageFixture(t, lanMode)
	local, _ := fsViewers(t, f)
	save := func(path, content, sha string, force bool, status int) map[string]any {
		return previewEditJSON(t, serve(f.d, local, "POST", "/s/livesession/fs/save",
			previewEditBody(path, "", content, sha, force)), status)
	}
	path := filepath.Join(f.project, "a.txt")
	writeFile(t, path, "old\n")
	for _, sha := range []string{"", strings.Repeat("0", 64)} {
		a := save("a.txt", "new\n", sha, false, 409)
		if a["sha256"] != previewSHA([]byte("old\n")) || a["mtime_ns"] == nil || a["size"] != float64(4) || a["current_sha256"] != nil {
			t.Fatalf("conflict fields %+v", a)
		}
	}
	writeFile(t, path, "\xef\xbb\xbfdisk\r\n")
	a := save("a.txt", "force\n", previewSHA([]byte("old\n")), true, 200)
	if a["eol"] != "crlf" || a["has_bom"] != true {
		t.Fatalf("force conventions %+v", a)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	a = save("a.txt", "restore\r\n", "", false, 409)
	if a["missing"] != true || a["sha256"] != "" || a["mtime_ns"] != float64(0) || a["size"] != float64(0) {
		t.Fatalf("missing %+v", a)
	}
	a = save("a.txt", "restore\r\n", "", true, 200)
	disk, err := os.ReadFile(path)
	if err != nil || string(disk) != "restore\n" || a["has_bom"] != false {
		t.Fatalf("recreate %+v %q %v", a, disk, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o644 {
		t.Fatalf("recreated mode %o", info.Mode().Perm())
	}
	save("gone/child.txt", "new", "", false, 409)
	save("gone/child.txt", "new", "", true, 404)
	if _, err := os.Stat(filepath.Join(f.project, "gone")); !os.IsNotExist(err) {
		t.Fatalf("created parent: %v", err)
	}
	for _, tc := range []struct{ disk, eol string }{
		{"a\r\nb\r\nc\n", "crlf"}, {"a\r\nb\nc\n", "lf"}, {"a\r\nb\n", "lf"},
	} {
		writeFile(t, path, tc.disk)
		source := previewEditJSON(t, serve(f.d, local, "GET", "/s/livesession/fs/source?path=a.txt", ""), 200)
		if source["eol"] != "mixed" {
			t.Fatalf("mixed %+v", source)
		}
		a := save("a.txt", "x\ny\n", source["sha256"].(string), false, 200)
		if a["eol"] != tc.eol {
			t.Fatalf("dominant %+v", a)
		}
	}
	// Permission and executable bits survive replacement.
	if runtime.GOOS != "windows" {
		if err := os.Chmod(path, 0o755); err != nil {
			t.Fatal(err)
		}
		save("a.txt", "executable\n", "", true, 200)
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0o755 {
			t.Fatalf("executable mode %v %v", info, err)
		}
	}
	previewEditNoTemps(t, f.project)
}

func TestFSWritePreviewSecurityAndRoots(t *testing.T) {
	f := startPageFixture(t, lanMode)
	local, lan := fsViewers(t, f)
	writeFile(t, filepath.Join(f.project, "a.txt"), "a")
	alternate := t.TempDir()
	writeFile(t, filepath.Join(alternate, "a.txt"), "a")
	for _, tc := range []struct {
		id, root string
		status   int
	}{
		{"livesession", "", 200}, {"livesession", alternate, 200},
		{LocalBrowseAnchor, alternate, 200}, {LocalBrowseAnchor, "", 400},
		{LocalBrowseAnchor, "relative", 400}, {LocalBrowseAnchor, filepath.Join(alternate, "missing"), 400},
	} {
		for _, route := range []string{"source", "save", "preview-markdown"} {
			method, target, body := "POST", "/s/"+tc.id+"/fs/"+route, previewEditBody("a.txt", tc.root, "a", previewSHA([]byte("a")), false)
			if route == "source" {
				method, target, body = "GET", target+"?path=a.txt&root="+url.QueryEscape(tc.root), ""
			}
			status := tc.status
			// Draft rendering never accesses the root on disk; source/save
			// still require a real authorized browse root.
			if route == "preview-markdown" && tc.root == filepath.Join(alternate, "missing") {
				status = 200
			}
			previewEditJSON(t, serve(f.d, local, method, target, body), status)
		}
	}
	// Existing generic explorer writes retain their host0 refusal.
	if rec := serve(f.d, local, "POST", "/s/host0/fs/copy", "{}"); rec.Code != 404 {
		t.Fatalf("generic write: %d", rec.Code)
	}
	for _, route := range []string{"source", "save", "preview-markdown"} {
		method := "POST"
		target := "/s/livesession/fs/" + route
		body := previewEditBody("a.txt", "", "a", "", true)
		if route == "source" {
			method, target, body = "GET", target+"?path=a.txt", ""
		}
		rec := serve(f.d, lan, method, target, body)
		a := previewEditJSON(t, rec, 403)
		if a["readonly_reason"] != "remote_viewer" {
			t.Fatalf("remote: %+v", a)
		}
		for _, origin := range []string{"http://foreign.invalid", ""} {
			if route == "source" && origin == "" {
				continue
			}
			req := httptest.NewRequest(method, target, strings.NewReader(body))
			req.Host, req.RemoteAddr = local.host, local.peer
			req.Header.Set("Origin", origin)
			rec := httptest.NewRecorder()
			localhostTestHandler(t, f.d).ServeHTTP(rec, req)
			previewEditJSON(t, rec, 403)
		}
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		req.Host, req.RemoteAddr = local.host, local.peer
		req.Header.Set("Origin", "http://"+local.host)
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		rec = httptest.NewRecorder()
		localhostTestHandler(t, f.d).ServeHTTP(rec, req)
		previewEditJSON(t, rec, 403)
		wrong := "GET"
		if route == "source" {
			wrong = "POST"
		}
		if rec := serve(f.d, local, wrong, target, body); rec.Code != 405 {
			t.Fatalf("%s wrong method: %d", route, rec.Code)
		}
		if route == "source" {
			if rec := serve(f.d, local, "HEAD", target, ""); rec.Code != 405 {
				t.Fatalf("source HEAD %d", rec.Code)
			}
		}
	}
	_, preview := fsPreview(t, f, lan, "path=a.txt")
	if preview.Editable || preview.ReadonlyReason != "remote_viewer" {
		t.Fatalf("remote preview %+v", preview)
	}
	for _, path := range []string{"", ".", "../a.txt", "sub/../a.txt", "/a.txt", string([]byte{92}) + "a.txt", "C:a.txt", "a\x00.txt", string([]byte{0xff}), strings.Repeat("a", openTargetMax+1)} {
		if _, ok := cleanPreviewPath(path); ok {
			t.Errorf("accepted path %q", path)
		}
		if path == string([]byte{0xff}) {
			continue
		} // Marshal replaces invalid UTF-8; raw body coverage is below.
		previewEditJSON(t, serve(f.d, local, "POST", "/s/livesession/fs/save", previewEditBody(path, "", "x", "", true)), 400)
	}
}

func TestFSPreviewEditPolicyContent(t *testing.T) {
	f := startPageFixture(t, lanMode)
	local, _ := fsViewers(t, f)
	for _, tc := range []struct {
		path, content, reason string
		status                int
	}{
		{"a.bin", "a\x00b", "binary", 403},
		{"bad.txt", string([]byte{0xff}), "binary", 403},
		{"big.txt", strings.Repeat("a", fileViewMax+1), "too_large", 413},
		{"page.html", "<b>source</b>", "unsupported_kind", 403},
		{"image.svg", "<svg></svg>", "unsupported_kind", 403},
		{"patch.diff", "diff --git a/a b/a\n", "unsupported_kind", 403},
		{"shot.png", "png", "unsupported_kind", 403},
		{"doc.pdf", "%PDF", "unsupported_kind", 403},
	} {
		t.Run(tc.path, func(t *testing.T) {
			writeFile(t, filepath.Join(f.project, tc.path), tc.content)
			for _, query := range []string{"path=" + tc.path, "path=" + tc.path + "&text=1"} {
				_, a := fsPreview(t, f, local, query)
				if a.Editable || a.ReadonlyReason != tc.reason {
					t.Fatalf("preview %+v", a)
				}
			}
			for _, route := range []string{"source", "save"} {
				method, target, body := "GET", "/s/livesession/fs/source?path="+tc.path, ""
				if route == "save" {
					method, target, body = "POST", "/s/livesession/fs/save", previewEditBody(tc.path, "", "x", "", true)
				}
				a := previewEditJSON(t, serve(f.d, local, method, target, body), tc.status)
				if a["readonly_reason"] != tc.reason || a["editable"] != false {
					t.Fatalf("%s %+v", route, a)
				}
			}
		})
	}
	alternate := t.TempDir()
	for _, name := range []string{"alt.html", "alt.svg"} {
		writeFile(t, filepath.Join(alternate, name), "source")
		for _, plain := range []string{"", "&text=1"} {
			_, a := fsPreview(t, f, local, "path="+name+"&root="+url.QueryEscape(alternate)+plain)
			if (plain == "" && !a.Source) || a.Editable || a.ReadonlyReason != "unsupported_kind" {
				t.Fatalf("source preview %+v", a)
			}
		}
		source := previewEditJSON(t, serve(f.d, local, "GET", "/s/livesession/fs/source?path="+name+"&root="+url.QueryEscape(alternate), ""), 403)
		if source["readonly_reason"] != "unsupported_kind" {
			t.Fatal(source)
		}
		save := previewEditJSON(t, serve(f.d, local, "POST", "/s/livesession/fs/save", previewEditBody(name, alternate, "changed", "", true)), 403)
		if save["readonly_reason"] != "unsupported_kind" {
			t.Fatal(save)
		}
	}
	writeFile(t, filepath.Join(f.project, "crlf.txt"), "a\r\n")
	a := previewEditJSON(t, serve(f.d, local, "POST", "/s/livesession/fs/save",
		previewEditBody("crlf.txt", "", strings.Repeat("a\n", fileViewMax/2), "", true)), 413)
	if a["readonly_reason"] != "too_large" {
		t.Fatal(a)
	}
	// Wire size may exceed 2 MiB while decoded type-5 content stays bounded.
	content := strings.Repeat("\x01", fileViewMax/2)
	body := previewEditBody("wire.txt", "", content, "", true)
	if len(body) <= fileViewMax {
		t.Fatal("fixture body did not expand")
	}
	previewEditJSON(t, serve(f.d, local, "POST", "/s/livesession/fs/save", body), 200)
	for _, route := range []string{"save", "preview-markdown"} {
		for _, body := range []string{"{", "null", "{} {}", "{} trailing",
			previewEditBody("a.txt", "", "\x00", "", true), "{\"path\":\"a.txt\",\"content\":\"" + string([]byte{0xff}) + "\"}"} {
			previewEditJSON(t, serve(f.d, local, "POST", "/s/livesession/fs/"+route, body), 400)
		}
		body := previewEditBody("a.txt", "", strings.Repeat("a", 16<<20), "", true)
		previewEditJSON(t, serve(f.d, local, "POST", "/s/livesession/fs/"+route, body), 413)
	}
	previewEditNoTemps(t, f.project)
}

func TestFSPreviewEditGuardedPathsAndLinks(t *testing.T) {
	f := startPageFixture(t, lanMode)
	local, _ := fsViewers(t, f)
	home := t.TempDir()
	var err error
	home, err = filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, key := range []string{"GH_CONFIG_DIR", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "KUBECONFIG", "AWS_SHARED_CREDENTIALS_FILE", "AWS_CONFIG_FILE", "APPDATA", "PROGRAMDATA"} {
		t.Setenv(key, "")
	}
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("WS_CACHE_HOME", filepath.Join(home, "cache"))
	dashboard, err := Dir("")
	if err != nil {
		t.Fatal(err)
	}
	attachment, err := filepath.Rel(home, filepath.Join(dashboard, "sessions/livesession/inbox/attachments/0123456789abcdef-1.txt"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ path, reason string }{
		{".git/config.txt", "git_path"}, {".ssh/key.txt", "sensitive_path"},
		{".bashrc", "startup_guard"}, {".config/autostart/app.txt", "startup_guard"},
		{filepath.ToSlash(attachment), "attachment"},
	} {
		path := filepath.Join(home, filepath.FromSlash(tc.path))
		v := local
		if tc.reason == "sensitive_path" {
			v = asAgent(local) // credential denial is pinned for agent curl
		}
		writeFile(t, path, "guarded")
		if tc.reason == "git_path" || tc.reason == "startup_guard" {
			code, a := fsPreview(t, f, local, "root="+url.QueryEscape(home)+"&path="+url.QueryEscape(tc.path))
			if code != 200 || a.Editable || a.ReadonlyReason != tc.reason {
				t.Fatalf("guarded preview %d %+v", code, a)
			}
		}
		for _, missing := range []bool{false, true} {
			if missing {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
			for _, force := range []bool{false, true} {
				a := previewEditJSON(t, serve(f.d, v, "POST", "/s/livesession/fs/save",
					previewEditBody(tc.path, home, "new", "", force)), 403)
				if a["readonly_reason"] != tc.reason {
					t.Fatalf("%s missing=%v %+v", tc.path, missing, a)
				}
			}
			a := previewEditJSON(t, serve(f.d, v, "GET", "/s/livesession/fs/source?root="+url.QueryEscape(home)+"&path="+url.QueryEscape(tc.path), ""), 403)
			if a["readonly_reason"] != tc.reason {
				t.Fatalf("source %s %+v", tc.path, a)
			}
		}
	}
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "file.txt"), "outside")
	writeFile(t, filepath.Join(home, ".git", "config.txt"), "git")
	writeFile(t, filepath.Join(home, ".ssh", "key.txt"), "sensitive")
	for _, tc := range []struct{ alias, target, child, reason string }{
		{"escape.txt", filepath.Join(outside, "file.txt"), "", "symlink_escape"},
		{"escape", outside, "file.txt", "symlink_escape"},
		{"gitalias", filepath.Join(home, ".git"), "config.txt", "git_path"},
		{"secretalias", filepath.Join(home, ".ssh"), "key.txt", "sensitive_path"},
		{"startupalias", filepath.Join(home, ".config", "autostart"), "app.txt", "startup_guard"},
	} {
		t.Run(tc.alias, func(t *testing.T) {
			if err := os.Symlink(tc.target, filepath.Join(home, tc.alias)); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
			v := local
			if tc.reason == "sensitive_path" {
				v = asAgent(local) // credential denial is pinned for agent curl
			}
			rel := filepath.ToSlash(filepath.Join(tc.alias, tc.child))
			if tc.reason == "symlink_escape" {
				code, a := fsPreview(t, f, local, "root="+url.QueryEscape(home)+"&path="+url.QueryEscape(rel))
				if code != 200 || a.Editable || a.ReadonlyReason != tc.reason {
					t.Fatalf("preview %d %+v", code, a)
				}
			}
			for _, name := range []string{rel, filepath.ToSlash(filepath.Join(tc.alias, "missing", "child.txt"))} {
				for _, force := range []bool{false, true} {
					a := previewEditJSON(t, serve(f.d, v, "POST", "/s/livesession/fs/save", previewEditBody(name, home, "new", "", force)), 403)
					if a["readonly_reason"] != tc.reason {
						t.Fatalf("save %s %+v", name, a)
					}
				}
			}
			a := previewEditJSON(t, serve(f.d, v, "GET", "/s/livesession/fs/source?root="+url.QueryEscape(home)+"&path="+url.QueryEscape(rel), ""), 403)
			if a["readonly_reason"] != tc.reason {
				t.Fatalf("source %+v", a)
			}
		})
	}
	t.Run("credential hardlink", func(t *testing.T) {
		// The existing deny set pins individual credential files by identity;
		// directory descendants are protected by their path and ancestors.
		netrc := filepath.Join(home, ".netrc")
		writeFile(t, netrc, "machine example login me password secret")
		if err := os.Link(netrc, filepath.Join(home, "linked.txt")); err != nil {
			t.Skipf("hardlinks unavailable: %v", err)
		}
		a := previewEditJSON(t, serve(f.d, asAgent(local), "POST", "/s/livesession/fs/save", previewEditBody("linked.txt", home, "changed", "", true)), 403)
		if a["readonly_reason"] != "sensitive_path" {
			t.Fatal(a)
		}
	})
	previewEditNoTemps(t, home)
}

func TestFSSaveReadonlyPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permission bits")
	}
	f := startPageFixture(t, lanMode)
	local, _ := fsViewers(t, f)
	path := filepath.Join(f.project, "readonly.txt")
	writeFile(t, path, "read only")
	if err := os.Chmod(path, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(path, 0o644) })
	_, a := fsPreview(t, f, local, "path=readonly.txt")
	if a.Editable || a.ReadonlyReason != "readonly_fs" {
		t.Fatalf("preview %+v", a)
	}
	source := previewEditJSON(t, serve(f.d, local, "GET", "/s/livesession/fs/source?path=readonly.txt", ""), 403)
	if source["readonly_reason"] != "readonly_fs" {
		t.Fatal(source)
	}
	save := previewEditJSON(t, serve(f.d, local, "POST", "/s/livesession/fs/save", previewEditBody("readonly.txt", "", "new", "", true)), 403)
	if save["readonly_reason"] != "readonly_fs" {
		t.Fatal(save)
	}
	previewEditNoTemps(t, f.project)
	t.Run("readonly parent", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root bypasses directory permissions")
		}
		parent := filepath.Join(f.project, "locked")
		writeFile(t, filepath.Join(parent, "a.txt"), "old")
		if err := os.Chmod(parent, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(parent, 0o755) })
		a := previewEditJSON(t, serve(f.d, local, "POST", "/s/livesession/fs/save", previewEditBody("locked/a.txt", "", "new", "", true)), 403)
		if a["readonly_reason"] != "readonly_fs" {
			t.Fatal(a)
		}
		previewEditNoTemps(t, parent)
		// An unchanged save needs no write access to the parent directory.
		a = previewEditJSON(t, serve(f.d, local, "POST", "/s/livesession/fs/save", previewEditBody("locked/a.txt", "", "old", "", true)), 200)
		if a["noop"] != true {
			t.Fatal(a)
		}
	})
}

func TestFSPreviewMarkdownDraftAndSaveRendering(t *testing.T) {
	f := startPageFixture(t, lanMode)
	local, _ := fsViewers(t, f)
	alternate := t.TempDir()
	content := "# draft\n\n<script>alert(1)</script>\n\n[link](other.txt)\n"
	for _, tc := range []struct {
		id, root string
		session  bool
	}{
		{"livesession", "", true}, {"livesession", alternate, false}, {LocalBrowseAnchor, alternate, false},
	} {
		before, err := os.ReadDir(f.project)
		if err != nil {
			t.Fatal(err)
		}
		a := previewEditJSON(t, serve(f.d, local, "POST", "/s/"+tc.id+"/fs/preview-markdown", previewEditBody("missing/draft.md", tc.root, content, "", false)), 200)
		root := f.project
		if tc.root != "" {
			root = tc.root
		}
		targets := wswhiteboard.TextTargets{}
		if tc.session {
			targets = fileViewTargets(root, tc.id, "missing")
		}
		want := string(wswhiteboard.RenderText(content, targets))
		if a["html"] != want || strings.Contains(a["html"].(string), "<script>") {
			t.Fatalf("render %+v want %q", a, want)
		}
		after, err := os.ReadDir(f.project)
		if err != nil || len(before) != len(after) {
			t.Fatalf("draft wrote files: %v", err)
		}
		if _, err := os.Stat(filepath.Join(root, "missing")); !os.IsNotExist(err) {
			t.Fatalf("draft created parent: %v", err)
		}
	}
	path := filepath.Join(f.project, "draft.md")
	writeFile(t, path, "old")
	a := previewEditJSON(t, serve(f.d, local, "POST", "/s/livesession/fs/save", previewEditBody("draft.md", "", content, "", true)), 200)
	project, err := filepath.EvalSymlinks(f.project)
	if err != nil {
		t.Fatal(err)
	}
	want := string(wswhiteboard.RenderText(content, fileViewTargets(project, "livesession", ".")))
	if a["rendered_html"] != want {
		t.Fatalf("save render %+v", a)
	}
	big := strings.Repeat("x", fileViewMax+1)
	previewEditJSON(t, serve(f.d, local, "POST", "/s/livesession/fs/preview-markdown", previewEditBody("a.md", "", big, "", false)), 413)
	// Outside-link previews remain read-only even when their text could edit.
	outside := filepath.Join(alternate, "outside.txt")
	writeFile(t, outside, "outside")
	raw, _ := json.Marshal(fsOutsideRequest{Path: outside})
	rec := serve(f.d, local, "POST", "/s/livesession/fs/outside", string(raw))
	answer := previewEditJSON(t, rec, 200)
	if answer["editable"] != false || answer["readonly_reason"] != "outside_file" {
		t.Fatal(answer)
	}
	previewEditJSON(t, serve(f.d, local, "POST", "/s/livesession/fs/save", previewEditBody(outside, "", "changed", "", true)), 400)
	disk, err := os.ReadFile(outside)
	if err != nil || !bytes.Equal(disk, []byte("outside")) {
		t.Fatalf("outside changed: %q %v", disk, err)
	}
}

// A read-only preview already has its content and stat. None of these
// refusals may build a write guard or consult credential identities.
func TestFSPreviewPolicyCheapRefusals(t *testing.T) {
	path := filepath.Join(t.TempDir(), "readonly.txt")
	writeFile(t, path, "x")
	if err := os.Chmod(path, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(path, 0o644) })
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	local := httptest.NewRequest("GET", "/", nil)
	local.Host, local.RemoteAddr = "127.0.0.1:9000", "127.0.0.1:1234"
	remote := local.Clone(local.Context())
	remote.RemoteAddr = "192.168.1.2:1234"
	for _, tc := range []struct {
		r              *http.Request
		kind           string
		source, binary bool
		info           os.FileInfo
		reason         string
	}{
		{remote, "text", false, false, nil, "remote_viewer"},
		{local, "image", false, false, nil, "unsupported_kind"},
		{local, "text", true, false, nil, "unsupported_kind"},
		{local, "none", false, true, nil, "binary"},
		{local, "text", false, false, info, "readonly_fs"},
	} {
		deny := newDenySet()
		_, reason := previewEditPolicy(tc.r, deny, filepath.Dir(path), "a.txt", tc.kind, tc.source, tc.info, tc.binary)
		if reason != tc.reason || deny.loaded || deny.statted {
			t.Fatalf("policy %q: reason %q loaded=%v statted=%v", tc.reason, reason, deny.loaded, deny.statted)
		}
	}
}

func TestFSSaveHighlightedLines(t *testing.T) {
	f := startPageFixture(t, lanMode)
	local, _ := fsViewers(t, f)
	writeFile(t, filepath.Join(f.project, "a.go"), "package before\n")
	content := "package after\n"
	rec := serve(f.d, local, "POST", "/s/livesession/fs/save", previewEditBody("a.go", "", content, "", true))
	previewEditJSON(t, rec, 200)
	var answer fsPreviewSaveAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(answer.HighlightedLines)
	want, _ := json.Marshal(fsHighlightedLines("a.go", []byte(content)))
	if string(got) != string(want) || len(answer.HighlightedLines) == 0 {
		t.Fatalf("highlighted_lines=%s, want %s", got, want)
	}
}

func TestFSPreviewMarkdownLexicalRoot(t *testing.T) {
	f := startPageFixture(t, lanMode)
	local, _ := fsViewers(t, f)
	missing := filepath.Join(t.TempDir(), "does-not-exist")
	for _, tc := range []struct {
		root   string
		status int
	}{
		{missing, 200}, {"", 400}, {"relative/root", 400}, {missing + "\x00", 400},
	} {
		previewEditJSON(t, serve(f.d, local, "POST", "/s/host0/fs/preview-markdown", previewEditBody("draft.md", tc.root, "# draft", "", false)), tc.status)
	}
	previewEditJSON(t, serve(f.d, local, "POST", "/s/host0/fs/preview-markdown", "{\"path\":\"draft.md\",\"root\":\"/bad\xff\",\"content\":\"draft\"}"), 400)
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("draft accessed root: %v", err)
	}
}

func TestFSPreviewPersistCacheEnvironment(t *testing.T) {
	home := t.TempDir()
	first, second := t.TempDir(), t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", first)
	a := previewPersistGuard([]string{home}, home)
	if !a.blocks(filepath.Join(first, "autostart", "a.txt"), false) {
		t.Fatal("first startup base missing")
	}
	t.Setenv("XDG_CONFIG_HOME", second)
	b := previewPersistGuard([]string{home}, home)
	if !b.blocks(filepath.Join(second, "autostart", "a.txt"), false) || b.blocks(filepath.Join(first, "autostart", "a.txt"), false) {
		t.Fatal("startup environment cache is stale")
	}
}

func TestFSPreviewEditConcurrentSave(t *testing.T) {
	f := startPageFixture(t, lanMode)
	local, _ := fsViewers(t, f)
	path := filepath.Join(f.project, "concurrent.txt")
	writeFile(t, path, "old")
	target, reason := previewEditLocation(newDenySet(), f.project, "concurrent.txt")
	if reason != "" {
		t.Fatal(reason)
	}
	lockKey := filepath.Clean(target)
	if runtime.GOOS == "windows" {
		lockKey = strings.ToLower(lockKey)
	}
	release := lockPreviewSave(target)
	released := false
	defer func() {
		if !released {
			release()
		}
	}()
	results := make(chan *httptest.ResponseRecorder, 2)
	for _, text := range []string{"first", "second"} {
		go func(content string) {
			results <- serve(f.d, local, "POST", "/s/livesession/fs/save", previewEditBody("concurrent.txt", "", content, previewSHA([]byte("old")), false))
		}(text)
	}
	wstestutil.Wait(t, "both saves waiting on target", func() (bool, string) {
		previewSaveLocks.Lock()
		defer previewSaveLocks.Unlock()
		return previewSaveLocks.entries[lockKey].refs == 3, "lock reference count"
	})
	release()
	released = true
	codes := map[int]int{}
	for range 2 {
		rec := <-results
		codes[rec.Code]++
	}
	if codes[200] != 1 || codes[409] != 1 {
		t.Fatalf("statuses: %v", codes)
	}
	disk, err := os.ReadFile(path)
	if err != nil || (string(disk) != "first" && string(disk) != "second") {
		t.Fatalf("disk %q: %v", disk, err)
	}
	previewSaveLocks.Lock()
	remaining := len(previewSaveLocks.entries)
	previewSaveLocks.Unlock()
	if remaining != 0 {
		t.Fatalf("idle locks retained: %d", remaining)
	}
	previewEditNoTemps(t, f.project)
}

func TestFSPreviewEditMidSaveReplacement(t *testing.T) {
	for _, tc := range []struct {
		name         string
		force, churn bool
		status       int
	}{
		{"conflict", false, false, 409}, {"force retry", true, false, 200}, {"bounded churn", true, true, 409},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := startPageFixture(t, lanMode)
			path := filepath.Join(f.project, "replacement.txt")
			writeFile(t, path, "old")
			calls := 0
			hook := func() {
				calls++
				if calls == 1 || tc.churn {
					replacement := filepath.Join(f.project, "external.txt")
					writeFile(t, replacement, "\xef\xbb\xbfexternal\r\n"+strings.Repeat("x", calls))
					if err := os.Rename(replacement, path); err != nil {
						t.Fatal(err)
					}
				}
			}
			rec := httptest.NewRecorder()
			req := httptest.NewRequest("POST", "/", nil)
			req.Host, req.RemoteAddr = "127.0.0.1:9000", "127.0.0.1:1234"
			savePreviewFileAttempt(rec, req, fileViewerPolicy{}, "livesession", f.project, "replacement.txt", true,
				fsPreviewEditRequest{Content: "draft\n", ExpectedSHA256: previewSHA([]byte("old")), Force: tc.force}, true, hook)
			previewEditJSON(t, rec, tc.status)
			disk, err := os.ReadFile(path)
			want := "\xef\xbb\xbfexternal\r\n" + strings.Repeat("x", calls)
			if tc.status == 200 {
				want = "\xef\xbb\xbfdraft\r\n"
			}
			if err != nil || string(disk) != want {
				t.Fatalf("disk %q want %q: %v", disk, want, err)
			}
			expectedCalls := 1
			if tc.force {
				expectedCalls = 2
			}
			if calls != expectedCalls {
				t.Fatalf("attempts %d want %d", calls, expectedCalls)
			}
			previewEditNoTemps(t, f.project)
		})
	}
}

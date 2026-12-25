package wsdashboard

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const testAttachmentName = "0123456789abcdef-1.png"

func attachmentFixture(t *testing.T) (*outsideFixture, string, *hostRecorder) {
	t.Helper()
	o := startOutsideFixture(t)
	t.Setenv("WS_CACHE_HOME", filepath.Join(o.home, "cache"))
	dashboard, err := Dir("")
	if err != nil {
		t.Fatal(err)
	}
	attachment := o.write(t, dashboard, "sessions/livesession/inbox/attachments/"+testAttachmentName, "ATTACHMENT")
	host := &hostRecorder{}
	o.d.hostFiles = host.host("linux", false)
	return o, attachment, host
}

// attachmentAct opens path through fs/act as an agent's ws/daemon.curl
// request, the caller the attachment carve-out and its denials govern.
func attachmentAct(o *outsideFixture, path string) *httptest.ResponseRecorder {
	split := strings.LastIndexAny(path, "/\\")
	return actRequestAs(o.d, http.MethodPost, o.local.peer, o.local.host, "http://"+o.local.host, "",
		actBody(path[split+1:], "open", path[:split]), agentCurl)
}

func TestFSAttachmentRegularFileAndCapability(t *testing.T) {
	o, attachment, host := attachmentFixture(t)
	if r := attachmentAct(o, attachment); r.Code != http.StatusNoContent {
		t.Fatalf("attachment act = %d %s", r.Code, r.Body.String())
	}
	real, err := filepath.EvalSymlinks(attachment)
	if err != nil {
		t.Fatal(err)
	}
	if commands := host.take(); len(commands) != 1 || commands[0][1] != real {
		t.Fatalf("host commands = %q", commands)
	}
	code, a := o.open(t, o.agent, attachment)
	if code != 200 || a.Kind != "image" || a.Src == "" {
		t.Fatalf("attachment preview = %d %+v", code, a)
	}
	if r := o.readAs(o.agent, a.Src); r.Code != 200 || r.Body.String() != "ATTACHMENT" {
		t.Fatalf("attachment capability = %d %s", r.Code, r.Body.String())
	}
	sibling := o.write(t, filepath.Dir(attachment), "fedcba9876543210-2.jpg", "SIBLING")
	if r := o.readAs(o.agent, under(a.Src, filepath.Base(sibling))); r.Code != 404 {
		t.Fatalf("attachment granted a sibling = %d", r.Code)
	}
	for _, viewer := range []viewer{o.lan, o.bare} {
		want := 404
		if viewer == o.bare {
			want = 401
		}
		if code, _ := o.open(t, viewer, attachment); code != want {
			t.Errorf("remote mint = %d", code)
		}
		if r := serve(o.d, viewer, http.MethodGet, a.Src, ""); r.Code != 404 {
			t.Errorf("remote capability = %d", r.Code)
		}
	}
	// Browsing is not granted by the file-scoped exception.
	if _, problem := validateBrowseRoot(newDenySet(), filepath.Dir(attachment)); problem == nil || problem.code != "root_protected" {
		t.Fatalf("attachment directory became a general browse root: %+v", problem)
	}
	if err := os.Remove(attachment); err != nil {
		t.Fatal(err)
	}
	if r := o.readAs(o.agent, a.Src); r.Code != 404 {
		t.Fatalf("deleted attachment capability = %d", r.Code)
	}
	if code, _ := o.open(t, o.agent, attachment); code != 404 {
		t.Fatalf("missing attachment = %d", code)
	}
	if r := attachmentAct(o, attachment); r.Code != 404 {
		t.Errorf("missing attachment act = %d", r.Code)
	}
	if r := statRequestAs(o, o.agent, filepath.Dir(attachment), filepath.Base(attachment)); r.Code != 404 {
		t.Errorf("missing attachment stat = %d", r.Code)
	}
}

func TestFSAttachmentRejectsLinksAndTraversal(t *testing.T) {
	o, attachment, host := attachmentFixture(t)
	check := func(label, path string) {
		t.Helper()
		if code, _ := o.open(t, o.agent, path); code != 403 {
			t.Errorf("%s preview = %d, want 403", label, code)
		}
		if r := attachmentAct(o, path); r.Code != 403 {
			t.Errorf("%s act = %d %s", label, r.Code, r.Body.String())
		}
		if commands := host.take(); len(commands) != 0 {
			t.Fatalf("%s ran host command %q", label, commands)
		}
	}
	check("traversal", filepath.Dir(attachment)+"/../attachments/"+filepath.Base(attachment))
	check("non-attachment filename", o.write(t, filepath.Dir(attachment), "notes.txt", "NO"))
	check("nested file", o.write(t, filepath.Dir(attachment), "nested/"+testAttachmentName, "NO"))
	dir := filepath.Join(filepath.Dir(attachment), "1111111111111111-1.png")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	check("directory", dir)
	// The denied file itself and a denied parent remain protected even when
	// their symlinks lead to otherwise readable attachment bytes.
	dashboard, _ := Dir("")
	secret := o.write(t, dashboard, "auth/credentials.json", "SECRET")
	check("auth", secret)
	slots := o.write(t, dashboard, "slots/account/auth.json", "SECRET")
	check("slots", slots)
	for _, name := range []string{localhostSecretFile, LANTokenFileName, endpointFileName} {
		check("daemon token", o.write(t, dashboard, name, "SECRET"))
	}
	for _, name := range []string{".ssh/key", ".gnupg/key", ".aws/credentials", "Library/Keychains/login.keychain-db"} {
		check(name, o.write(t, o.home, name, "SECRET"))
	}
	linked := filepath.Join(filepath.Dir(attachment), "2222222222222222-1.png")
	if err := os.Symlink(secret, linked); err == nil {
		check("symlink to secret", linked)
		if err := os.Remove(linked); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(attachment, linked); err != nil {
			t.Fatal(err)
		}
		check("symlink to regular attachment", linked)
	}
	if runtime.GOOS != "windows" {
		hard := filepath.Join(filepath.Dir(attachment), "3333333333333333-1.png")
		if err := os.Link(secret, hard); err != nil {
			t.Fatal(err)
		}
		check("hardlink to secret", hard)
		plain := filepath.Join(filepath.Dir(attachment), "4444444444444444-1.png")
		if err := os.Link(attachment, plain); err != nil {
			t.Fatal(err)
		}
		check("ordinary hardlink", plain)
		check("original with hardlink", attachment)
	}
}

func TestFSAttachmentRejectsSymlinkedParentsAndRechecksCapability(t *testing.T) {
	o, attachment, host := attachmentFixture(t)
	code, a := o.open(t, o.agent, attachment)
	if code != 200 {
		t.Fatalf("mint = %d", code)
	}
	secret := o.write(t, o.home, ".ssh/key", "SECRET")
	if err := os.Remove(attachment); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, attachment); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	if r := o.readAs(o.agent, a.Src); r.Code != 404 || strings.Contains(r.Body.String(), "SECRET") {
		t.Fatalf("swapped attachment capability = %d %s", r.Code, r.Body.String())
	}
	if r := attachmentAct(o, attachment); r.Code != 403 || len(host.take()) != 0 {
		t.Fatalf("swapped act = %d", r.Code)
	}
	if err := os.Remove(attachment); err != nil {
		t.Fatal(err)
	}
	writeFile(t, attachment, "RESTORED")
	parent := filepath.Dir(attachment)
	moved := parent + "-moved"
	if err := os.Rename(parent, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, parent); err != nil {
		t.Fatal(err)
	}
	if code, _ := o.open(t, o.agent, attachment); code != 403 {
		t.Errorf("symlink parent preview = %d", code)
	}
	if r := attachmentAct(o, attachment); r.Code != 403 || len(host.take()) != 0 {
		t.Errorf("symlink parent act = %d", r.Code)
	}
	if r := o.readAs(o.agent, a.Src); r.Code != 404 {
		t.Errorf("symlink parent capability = %d", r.Code)
	}
}

func TestFSOutsideProtectedVersusMissing(t *testing.T) {
	o := startOutsideFixture(t)
	for _, path := range []string{o.write(t, o.home, ".ssh/key", "SECRET"), filepath.Join(o.home, ".ssh/missing")} {
		body, _ := json.Marshal(fsOutsideRequest{Path: path})
		r := serve(o.d, o.agent, http.MethodPost, "/s/livesession/fs/outside", string(body))
		if r.Code != 403 || !strings.Contains(r.Body.String(), "root_protected") || strings.Contains(r.Body.String(), "SECRET") {
			t.Errorf("protected = %d %s", r.Code, r.Body.String())
		}
	}
	if code, _ := o.open(t, o.local, filepath.Join(o.away, "missing.txt")); code != 404 {
		t.Errorf("missing = %d", code)
	}
}

func statRequest(o *outsideFixture, root, path string) *httptest.ResponseRecorder {
	return statRequestAs(o, o.local, root, path)
}

func statRequestAs(o *outsideFixture, v viewer, root, path string) *httptest.ResponseRecorder {
	return serve(o.d, v, http.MethodGet, "/s/livesession/fs/stat?"+url.Values{"root": {root}, "path": {path}}.Encode(), "")
}

func TestFSStatFoldersFilesHomeAndProtection(t *testing.T) {
	o, attachment, _ := attachmentFixture(t)
	folder := filepath.Dir(o.write(t, o.home, "docs/a.txt", "TEXT"))
	for _, c := range []struct {
		root, path string
		dir        bool
	}{
		{folder, "", true}, {folder, "a.txt", false}, {"~/docs", "", true}, {"~", "docs/a.txt", false}, {"~/", "", true},
		{filepath.Dir(attachment), filepath.Base(attachment), false},
	} {
		v := o.local
		if c.root == filepath.Dir(attachment) {
			v = o.agent // the attachment carve-out governs the agent's deny set
		}
		r := statRequestAs(o, v, c.root, c.path)
		var answer struct {
			IsDir bool `json:"is_dir"`
		}
		if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &answer) != nil || answer.IsDir != c.dir {
			t.Errorf("stat %q %q = %d %s", c.root, c.path, r.Code, r.Body.String())
		}
	}
	o.write(t, o.home, ".ssh/key", "SECRET")
	for _, c := range [][2]string{{"~/.ssh", "key"}, {"~", ".ssh/key"}, {"~", ".ssh/missing"}, {filepath.Dir(attachment), ""}} {
		r := statRequestAs(o, o.agent, c[0], c[1])
		if r.Code != 403 || !strings.Contains(r.Body.String(), "root_protected") {
			t.Errorf("protected stat = %d %s", r.Code, r.Body.String())
		}
	}
	if r := statRequest(o, folder, "missing"); r.Code != 404 {
		t.Errorf("missing stat = %d", r.Code)
	}
	query := "/s/livesession/fs/stat?root=" + url.QueryEscape(folder)
	for _, v := range []viewer{o.lan, o.bare} {
		want := 404
		if v == o.bare {
			want = 401
		}
		if r := serve(o.d, v, http.MethodGet, query, ""); r.Code != want {
			t.Errorf("remote stat = %d", r.Code)
		}
	}
	req := httptest.NewRequest(http.MethodGet, query, nil)
	req.RemoteAddr, req.Host = o.local.peer, o.local.host
	// The real outer access guard, unlike the authenticated fixture helper.
	if r := authServe(o.d, req); r.Code != http.StatusUnauthorized {
		t.Errorf("unauthenticated stat = %d", r.Code)
	}
	req.AddCookie(authCookie(t, o.d))
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	if r := authServe(o.d, req); r.Code != 404 {
		t.Errorf("cross-site stat = %d", r.Code)
	}
}

func TestFSActHomeResolutionAndDenylist(t *testing.T) {
	o := startOutsideFixture(t)
	host := &hostRecorder{}
	o.d.hostFiles = host.host("linux", false)
	file := o.write(t, o.home, "docs/a.txt", "TEXT")
	real, _ := filepath.EvalSymlinks(file)
	for _, c := range [][2]string{{"~/docs", "a.txt"}, {"~", "docs/a.txt"}, {"~/", "docs/a.txt"}} {
		r := actRequestAs(o.d, http.MethodPost, o.local.peer, o.local.host, "http://"+o.local.host, "", actBody(c[1], "open", c[0]))
		commands := host.take()
		if r.Code != 204 || len(commands) != 1 || commands[0][1] != real {
			t.Errorf("home act = %d %s %q", r.Code, r.Body.String(), commands)
		}
	}
	o.write(t, o.home, ".ssh/key", "SECRET")
	for _, c := range [][2]string{{"~/.ssh", "key"}, {"~", ".ssh/key"}, {"~/", ".ssh/key"}, {"~", ".ssh/missing"}} {
		r := actRequestAs(o.d, http.MethodPost, o.local.peer, o.local.host, "http://"+o.local.host, "", actBody(c[1], "open", c[0]), agentCurl)
		if r.Code != 403 || len(host.take()) != 0 {
			t.Errorf("protected home act = %d %s", r.Code, r.Body.String())
		}
	}
	// Preserve the parent-escape boundary, including public package-manager links.
	parent := filepath.Dir(file)
	away := o.write(t, o.away, "tool", "TOOL")
	if err := os.Symlink(away, filepath.Join(parent, "tool")); err == nil {
		r := actRequestAs(o.d, http.MethodPost, o.local.peer, o.local.host, "http://"+o.local.host, "", actBody("tool", "open", "~/docs"))
		if r.Code != 400 || len(host.take()) != 0 {
			t.Errorf("parent-escaping link = %d", r.Code)
		}
	}
}

func TestFSAttachmentDashboardAliasCannotWaiveSecretRoot(t *testing.T) {
	o := startOutsideFixture(t)
	cache := filepath.Join(o.home, "cache")
	t.Setenv("WS_CACHE_HOME", cache)
	secretRoot := filepath.Join(o.home, ".ssh")
	candidate := o.write(t, secretRoot, "sessions/livesession/inbox/attachments/"+testAttachmentName, "SECRET")
	if err := os.MkdirAll(cache, 0700); err != nil {
		t.Fatal(err)
	}
	dashboard := filepath.Join(cache, "dashboard")
	if err := os.Symlink(secretRoot, dashboard); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	path := filepath.Join(dashboard, "sessions/livesession/inbox/attachments/"+testAttachmentName)
	if _, ok := attachmentDenySet(path); ok {
		t.Fatal("dashboard alias waived secret root")
	}
	if code, _ := o.open(t, o.agent, path); code != 403 {
		t.Errorf("secret dashboard alias preview = %d", code)
	}
	if code, _ := o.open(t, o.agent, candidate); code != 403 {
		t.Errorf("secret source preview = %d", code)
	}
	host := &hostRecorder{}
	o.d.hostFiles = host.host("linux", false)
	if r := attachmentAct(o, path); r.Code != 403 || len(host.take()) != 0 {
		t.Errorf("secret dashboard alias act = %d", r.Code)
	}
}

// The cache resolver canonicalizes parent aliases, while links in shared
// messages may retain HOME's written spelling. Both must read the same file.
func TestFSAttachmentHomeAndCacheParentAliases(t *testing.T) {
	for _, useDefault := range []bool{true, false} {
		t.Run(map[bool]string{true: "default-home", false: "relocated-cache"}[useDefault], func(t *testing.T) {
			o := startOutsideFixture(t)
			realHome := o.home + "-real"
			if err := os.Rename(o.home, realHome); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(realHome, o.home); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
			cache := filepath.Join(o.home, ".cache", "ws@kang-sw-devenv")
			if useDefault {
				t.Setenv("WS_CACHE_HOME", "")
			} else {
				cache = filepath.Join(o.home, "relocated")
				t.Setenv("WS_CACHE_HOME", cache)
			}
			path := o.write(t, cache, "dashboard/sessions/livesession/inbox/attachments/"+testAttachmentName, "ALIAS-ATTACHMENT")
			host := &hostRecorder{}
			o.d.hostFiles = host.host("linux", false)
			if r := attachmentAct(o, path); r.Code != 204 {
				t.Fatalf("alias act = %d %s", r.Code, r.Body.String())
			}
			code, a := o.open(t, o.agent, path)
			if code != 200 {
				t.Fatalf("alias mint = %d", code)
			}
			if r := o.readAs(o.agent, a.Src); r.Code != 200 || r.Body.String() != "ALIAS-ATTACHMENT" {
				t.Errorf("alias capability = %d %s", r.Code, r.Body.String())
			}
		})
	}
}

func TestFSAttachmentRecheckPinsTheResolvedTarget(t *testing.T) {
	o, path, _ := attachmentFixture(t)
	deny, ok := attachmentDenySet(path)
	if !ok {
		t.Fatal("attachment denied")
	}
	if !deny.attachmentTarget(deny.attachment.real, path) {
		t.Fatal("validated target denied")
	}
	other := o.write(t, filepath.Dir(path), "state.sqlite", "STATE")
	if deny.attachmentTarget(other, path) {
		t.Fatal("attachment recheck admitted a different resolved target")
	}
}

func TestFSOutsidePathSyntaxBeforeResolution(t *testing.T) {
	for _, path := range []string{"", "relative.txt", "//server/share/x", `\\server\share\x`, "/tmp/x\x00", strings.Repeat("x", openTargetMax+1)} {
		if _, ok := outsidePath(path); ok {
			t.Errorf("unsafe outside path accepted: %q", path)
		}
	}
	o := startOutsideFixture(t)
	for _, path := range []string{"", "relative.txt", "//server/share/x", `\\server\share\x`} {
		before := deniedBasePathBuilds.Load()
		code, _ := o.open(t, o.local, path)
		if code != 404 {
			t.Errorf("invalid mint = %d", code)
		}
		if got := deniedBasePathBuilds.Load() - before; got != 0 {
			t.Errorf("invalid mint touched deny identities: builds=%d", got)
		}
	}
	if _, ok := containedEntry(o.project, strings.Repeat("x", openTargetMax+1)); ok {
		t.Fatal("oversized entry accepted")
	}
}

func TestFSAttachmentPathComparisonKeepsDistinctUnixDirectories(t *testing.T) {
	if runtime.GOOS != "windows" && sameLocalSpelling("/tmp/Cache/dashboard", "/tmp/cache/dashboard") {
		t.Fatal("case-sensitive roots were collapsed")
	}
}

func TestFSAttachmentFreshCacheDoesNotBlockUnrelatedShape(t *testing.T) {
	o := startOutsideFixture(t)
	t.Setenv("WS_CACHE_HOME", filepath.Join(o.home, "fresh-cache"))
	path := o.write(t, o.project, "sessions/livesession/inbox/attachments/"+testAttachmentName, "ORDINARY")
	host := &hostRecorder{}
	o.d.hostFiles = host.host("linux", false)
	if code, _ := o.open(t, o.agent, path); code != 200 {
		t.Errorf("unrelated preview = %d", code)
	}
	if r := attachmentAct(o, path); r.Code != 204 {
		t.Errorf("unrelated act = %d %s", r.Code, r.Body.String())
	}
	if r := statRequestAs(o, o.agent, filepath.Dir(path), filepath.Base(path)); r.Code != 200 {
		t.Errorf("unrelated stat = %d %s", r.Code, r.Body.String())
	}
}

func TestFSAttachmentResolvedDashboardSymlinkStillRejected(t *testing.T) {
	o := startOutsideFixture(t)
	cache := filepath.Join(o.home, "cache")
	t.Setenv("WS_CACHE_HOME", cache)
	target := filepath.Join(o.away, "target")
	path := o.write(t, target, "sessions/livesession/inbox/attachments/"+testAttachmentName, "NOT-AN-ATTACHMENT")
	if err := os.MkdirAll(cache, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(cache, "dashboard")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, ok := attachmentDenySet(path); ok {
		t.Fatal("resolved spelling waived dashboard symlink")
	}
	if code, _ := o.open(t, o.agent, path); code != 403 {
		t.Errorf("resolved symlink preview = %d", code)
	}
	host := &hostRecorder{}
	o.d.hostFiles = host.host("linux", false)
	if r := attachmentAct(o, path); r.Code != 403 || len(host.take()) != 0 {
		t.Errorf("resolved symlink act = %d", r.Code)
	}
}

func TestFSAttachmentTildeEntrySpelling(t *testing.T) {
	if got := entrySpelling("~", "file"); got != "~/file" {
		t.Errorf("tilde entry = %q", got)
	}
}

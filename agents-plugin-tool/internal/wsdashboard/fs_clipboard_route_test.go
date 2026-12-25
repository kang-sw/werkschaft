package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// clipRecorder stands in for the host clipboard: it records each list the
// route hands the writer and never touches the real clipboard.
type clipRecorder struct {
	mu    sync.Mutex
	calls [][]string
	err   error
}

func (c *clipRecorder) host() *hostFiles {
	h := (&hostRecorder{}).host("linux", false)
	h.clipboard = func(_ context.Context, paths []string) error {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.calls = append(c.calls, append([]string(nil), paths...))
		return c.err
	}
	return h
}

func (c *clipRecorder) take() [][]string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.calls
	c.calls = nil
	return out
}

func clipRequestAs(d *Daemon, method, peer, host, origin, cookie, body string, marks ...func(*http.Request) *http.Request) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/s/livesession/fs/clipboard-copy", strings.NewReader(body))
	req.RemoteAddr = peer
	req.Host = host
	req.Header.Set("Content-Type", "application/json")
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: lanTokenCookie, Value: cookie})
	}
	rec := httptest.NewRecorder()
	localhostTestHandler(nil, d).ServeHTTP(rec, marked(req, marks))
	return rec
}

func clipBody(root string, paths ...string) string {
	raw, _ := json.Marshal(fsClipboardRequest{Paths: paths, Root: root})
	return string(raw)
}

// TestFSClipboardCopyRoute pins the route's gates, as fs/act has them: a
// browser on this machine only (a LAN token holder gets 404), only with the
// daemon's own Origin, only POST, only a served session, and only a body of
// one to 500 distinct entries inside the browsing root. One refused path
// refuses the whole request, so the writer never runs on a partial list.
func TestFSClipboardCopyRoute(t *testing.T) {
	rec := &clipRecorder{}
	f := startPageFixture(t, lanMode, func(o *DaemonOptions) { o.hostFiles = rec.host() })
	token := readLANToken(t, f.dir)
	port := strconv.Itoa(f.d.Endpoint().Port)
	local, lanHost := "127.0.0.1:"+port, "192.168.7.20:"+port
	const peer = "127.0.0.1:50000"
	outside, symlinks := escapeTree(t, f)
	realProject, err := filepath.EvalSymlinks(f.project)
	if err != nil {
		t.Fatal(err)
	}
	post := func(body string) *httptest.ResponseRecorder {
		return clipRequestAs(f.d, http.MethodPost, peer, local, "http://"+local, "", body)
	}

	r := post(clipBody("", "notes.txt", "docs/deep", "shot.png"))
	want := []string{filepath.Join(realProject, "notes.txt"), filepath.Join(realProject, "docs", "deep"), filepath.Join(realProject, "shot.png")}
	if got := rec.take(); r.Code != http.StatusOK || r.Body.String() != `{"copied":3}`+"\n" && r.Body.String() != `{"copied":3}` || len(got) != 1 || !reflect.DeepEqual(got[0], want) {
		t.Errorf("copy = %d %q, wrote %q, want 200 {copied:3} and %q", r.Code, r.Body.String(), got, want)
	}
	assertNoCORS(t, r.Header())
	if symlinks {
		// A link that stays inside the root resolves to its target and is
		// written once.
		r = post(clipBody("", "notes.txt", "alias.txt"))
		if got := rec.take(); r.Code != http.StatusOK || len(got) != 1 || !reflect.DeepEqual(got[0], []string{filepath.Join(realProject, "notes.txt")}) {
			t.Errorf("duplicate by link = %d, wrote %q, want one notes.txt", r.Code, got)
		}
	}
	// A root picked with change root: the entries resolve inside it.
	realOutside, err := filepath.EvalSymlinks(outside)
	if err != nil {
		t.Fatal(err)
	}
	r = post(clipBody(outside, "secret.txt"))
	if got := rec.take(); r.Code != http.StatusOK || len(got) != 1 || !reflect.DeepEqual(got[0], []string{filepath.Join(realOutside, "secret.txt")}) {
		t.Errorf("copy under a picked root = %d %q, wrote %q", r.Code, r.Body.String(), got)
	}

	refused := map[string]string{
		"malformed":       `{`,
		"no body":         ``,
		"no paths":        clipBody("", []string{}...),
		"empty path":      clipBody("", ""),
		"root itself":     clipBody("", "."),
		"missing":         clipBody("", "missing.txt"),
		"traversal":       clipBody("", "../x"),
		"deep traversal":  clipBody("", "docs/../../x"),
		"absolute out":    clipBody("", filepath.Join(outside, "secret.txt")),
		"one bad of many": clipBody("", "notes.txt", "missing.txt"),
		"NUL":             clipBody("", "notes.txt\x00.png"),
		"long path":       clipBody("", strings.Repeat("a", openTargetMax+1)),
		"relative root":   clipBody("not/absolute", "x"),
	}
	if symlinks {
		refused["symlink file out"] = clipBody("", "escape.txt")
		refused["symlink folder out"] = clipBody("", "outlink")
		refused["through symlink"] = clipBody("", "outlink/secret.txt")
	}
	many := make([]string, fsClipboardMax+1)
	for i := range many {
		many[i] = "notes.txt"
	}
	refused["over the cap"] = clipBody("", many...)
	for name, body := range refused {
		if r := post(body); r.Code != http.StatusBadRequest || len(rec.take()) != 0 {
			t.Errorf("%s: copy = %d %q, want 400 and no write", name, r.Code, strings.TrimSpace(r.Body.String()))
		}
	}
	// The cap itself is accepted: 500 listings of one entry are one path.
	if r := post(clipBody("", many[:fsClipboardMax]...)); r.Code != http.StatusOK {
		t.Errorf("500 paths = %d, want 200", r.Code)
	}
	rec.take()

	body := clipBody("", "notes.txt")
	gates := []struct {
		name, method, peer, host, origin, cookie string
		want                                     int
	}{
		{"LAN token holder", http.MethodPost, "192.168.7.30:50000", lanHost, "http://" + lanHost, token, http.StatusNotFound},
		{"LAN peer, no token", http.MethodPost, "192.168.7.31:50000", lanHost, "http://" + lanHost, "", http.StatusUnauthorized},
		{"no Origin", http.MethodPost, peer, local, "", "", http.StatusForbidden},
		{"foreign Origin", http.MethodPost, peer, local, "http://evil.example", "", http.StatusForbidden},
		{"GET", http.MethodGet, peer, local, "http://" + local, "", http.StatusMethodNotAllowed},
	}
	for _, g := range gates {
		r := clipRequestAs(f.d, g.method, g.peer, g.host, g.origin, g.cookie, body)
		if r.Code != g.want || len(rec.take()) != 0 {
			t.Errorf("%s: copy = %d %q, want %d and no write", g.name, r.Code, strings.TrimSpace(r.Body.String()), g.want)
		}
	}
	req := httptest.NewRequest(http.MethodPost, "/s/nosuchsession/fs/clipboard-copy", strings.NewReader(body))
	req.RemoteAddr, req.Host = peer, local
	req.Header.Set("Origin", "http://"+local)
	r = httptest.NewRecorder()
	localhostTestHandler(t, f.d).ServeHTTP(r, req)
	if r.Code != http.StatusNotFound || len(rec.take()) != 0 {
		t.Errorf("unknown session copy = %d, want 404", r.Code)
	}

	rec.err = errors.New("no clipboard")
	if r := post(body); r.Code != http.StatusInternalServerError || strings.Contains(r.Body.String(), "no clipboard") {
		t.Errorf("a failing writer = %d %q, want 500 without its message", r.Code, r.Body.String())
	}
	rec.take()
}

// TestFSClipboardCopyWithoutWriter pins 501 for a host with no file clipboard.
func TestFSClipboardCopyWithoutWriter(t *testing.T) {
	rec := &clipRecorder{}
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.hostFiles = rec.host()
		o.hostFiles.clipboard = nil
	})
	local := "127.0.0.1:" + strconv.Itoa(f.d.Endpoint().Port)
	writeFile(t, filepath.Join(f.project, "a.txt"), "a")
	r := clipRequestAs(f.d, http.MethodPost, "127.0.0.1:50000", local, "http://"+local, "", clipBody("", "a.txt"))
	if r.Code != http.StatusNotImplemented {
		t.Errorf("no writer = %d, want 501", r.Code)
	}
}

// TestFSClipboardCopyRefusesSensitivePaths pins the denylist: a credential
// folder, its files, and a link to one are refused as fs/outside refuses
// them, even for a local browser that names the root holding them.
func TestFSClipboardCopyRefusesSensitivePaths(t *testing.T) {
	home := filepath.Join(wstestutil.CanonicalTempDir(t), "home")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, key := range []string{"GH_CONFIG_DIR", "XDG_CONFIG_HOME", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "KUBECONFIG", "AWS_SHARED_CREDENTIALS_FILE", "AWS_CONFIG_FILE", "APPDATA"} {
		t.Setenv(key, "")
	}
	writeFile(t, filepath.Join(home, ".ssh", "id_rsa"), "PRIVATE-KEY")
	writeFile(t, filepath.Join(home, "plain.txt"), "PLAIN")
	rec := &clipRecorder{}
	f := startPageFixture(t, lanMode, func(o *DaemonOptions) { o.hostFiles = rec.host() })
	local := "127.0.0.1:" + strconv.Itoa(f.d.Endpoint().Port)
	post := func(paths ...string) *httptest.ResponseRecorder {
		return clipRequestAs(f.d, http.MethodPost, "127.0.0.1:50000", local, "http://"+local, "", clipBody(home, paths...))
	}
	// Credential refusals are pinned for an agent's ws/daemon.curl request.
	agentPost := func(paths ...string) *httptest.ResponseRecorder {
		return clipRequestAs(f.d, http.MethodPost, "127.0.0.1:50000", local, "http://"+local, "", clipBody(home, paths...), agentCurl)
	}
	if r := post("plain.txt"); r.Code != http.StatusOK || len(rec.take()) != 1 {
		t.Fatalf("plain file under home = %d, want 200 and one write", r.Code)
	}
	refused := [][]string{{".ssh/id_rsa"}, {".ssh"}, {"plain.txt", ".ssh/id_rsa"}}
	if runtime.GOOS != "windows" && os.Symlink(filepath.Join(home, ".ssh", "id_rsa"), filepath.Join(home, "harmless.txt")) == nil {
		refused = append(refused, []string{"harmless.txt"})
	}
	for _, paths := range refused {
		if r := agentPost(paths...); r.Code != http.StatusBadRequest || len(rec.take()) != 0 {
			t.Errorf("copy %q = %d, want 400 and no write", paths, r.Code)
		}
	}
}

// TestBuildDropFilesUTF16 pins the CF_HDROP payload byte for byte: the
// 20-byte DROPFILES header, UTF-16LE paths (a surrogate pair included), a NUL
// after each, and a final NUL.
func TestBuildDropFilesUTF16(t *testing.T) {
	header := []byte{0x14, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0x01, 0, 0, 0}
	got := buildDropFilesUTF16([]string{`C:\a.txt`, "D:\\\u00e9\U0001F600"})
	want := append([]byte(nil), header...)
	for _, b := range []byte(`C:\a.txt`) {
		want = append(want, b, 0)
	}
	want = append(want, 0, 0)
	for _, b := range []byte(`D:\`) {
		want = append(want, b, 0)
	}
	want = append(want, 0xE9, 0x00, 0x3D, 0xD8, 0x00, 0xDE, 0, 0)
	want = append(want, 0, 0)
	if !bytes.Equal(got, want) {
		t.Errorf("payload\n got %x\nwant %x", got, want)
	}
	// An empty list is the header and the closing NUL; an empty path or one
	// holding a NUL would end the list early and is left out.
	wantEmpty := append(append([]byte(nil), header...), 0, 0)
	for _, in := range [][]string{nil, {""}, {"a\x00b"}} {
		if got := buildDropFilesUTF16(in); !bytes.Equal(got, wantEmpty) {
			t.Errorf("buildDropFilesUTF16(%q) = %x, want %x", in, got, wantEmpty)
		}
	}
	if len(got) < dropFilesHeaderSize || got[0] != dropFilesHeaderSize {
		t.Errorf("pFiles = %d, want %d", got[0], dropFilesHeaderSize)
	}
}

// TestBuildURIList pins the text/uri-list body: percent-encoded file URIs,
// each ended by CRLF.
func TestBuildURIList(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("URI list paths are POSIX paths")
	}
	got := buildURIList([]string{"/tmp/a b.txt", "/tmp/\u00e9#?.txt", "", "/x\x00y"})
	want := "file:///tmp/a%20b.txt\r\nfile:///tmp/%C3%A9%23%3F.txt\r\n"
	if got != want {
		t.Errorf("buildURIList = %q, want %q", got, want)
	}
}

// TestLinuxClipboardTool pins the tool choice: wl-copy first under Wayland,
// xclip first otherwise, the other as the fallback, and a clear error when
// neither is installed.
func TestLinuxClipboardTool(t *testing.T) {
	has := func(names ...string) func(string) (string, error) {
		return func(name string) (string, error) {
			for _, n := range names {
				if n == name {
					return "/usr/bin/" + name, nil
				}
			}
			return "", errors.New("not found")
		}
	}
	wl := []string{"/usr/bin/wl-copy", "--type", "text/uri-list"}
	xc := []string{"/usr/bin/xclip", "-selection", "clipboard", "-t", "text/uri-list", "-i"}
	cases := []struct {
		wayland string
		have    []string
		want    []string
	}{
		{"wayland-0", []string{"wl-copy", "xclip"}, wl},
		{"", []string{"wl-copy", "xclip"}, xc},
		{"wayland-0", []string{"xclip"}, xc},
		{"", []string{"wl-copy"}, wl},
	}
	for _, c := range cases {
		got, err := linuxClipboardTool(c.wayland, has(c.have...))
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("linuxClipboardTool(%q, %q) = %q, %v, want %q", c.wayland, c.have, got, err, c.want)
		}
	}
	if _, err := linuxClipboardTool("wayland-0", has()); err == nil || !strings.Contains(err.Error(), "wl-copy") || !strings.Contains(err.Error(), "xclip") {
		t.Errorf("no tool: err = %v, want one naming wl-copy and xclip", err)
	}
}

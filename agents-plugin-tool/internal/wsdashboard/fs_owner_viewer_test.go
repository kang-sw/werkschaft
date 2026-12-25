package wsdashboard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wssecret"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The owner-viewer regression matrix of
// 261225-feat-dashboard-local-routes-remove-root-protected: the local owner
// (fileViewer) reads, opens and edits formerly protected local paths, while
// the agent-reachable loopback requesters (a real ws/daemon.curl call and a
// real Tier B screenshot render credential) and LAN viewers keep today's
// refusals, and the shared MCP/agent credential guards still deny.

// ownerCurlSession is the agent session whose daemon.curl POSTs a seeded
// grant approves, so no confirmation round trip is needed.
const ownerCurlSession = "ownermatrixagent"

// ownerMatrix is an outside fixture with three folders, each holding a text
// note and an image: an AGY managed slot brain and a home ~/.ssh (both
// formerly denied to every local viewer) and an ordinary control folder.
type ownerMatrix struct {
	*outsideFixture
	root              *testing.T // owns the curl tab, which outlives subtests
	host              *hostRecorder
	ssh, brain, plain string
	tabOpen           bool
	grantedCurlScopes map[string]bool
}

func startOwnerMatrix(t *testing.T) *ownerMatrix {
	t.Helper()
	o := startOutsideFixture(t)
	t.Setenv("WS_CACHE_HOME", filepath.Join(o.home, "cache"))
	slots, err := wscred.DefaultSlotsRoot("")
	if err != nil {
		t.Fatal(err)
	}
	m := &ownerMatrix{outsideFixture: o, root: t, host: &hostRecorder{},
		ssh:               filepath.Join(o.home, ".ssh"),
		brain:             filepath.Join(slots, "agy", "slot-a", ".gemini", "antigravity-cli", "brain", "conv-1"),
		plain:             filepath.Join(o.away, "plain"),
		grantedCurlScopes: map[string]bool{}}
	o.d.hostFiles = m.host.host("linux", false)
	for _, dir := range []string{m.ssh, m.brain, m.plain} {
		o.write(t, dir, "note.txt", "OWNER-NOTE "+filepath.Base(dir))
		o.write(t, dir, "shot.png", "OWNER-IMAGE "+filepath.Base(dir))
	}
	return m
}

// curl sends req through the real ws/daemon.curl entry point. A POST first
// gets a visible tab and a grant for its scope, as an approved agent has.
func (m *ownerMatrix) curl(t *testing.T, req DaemonCurlRequest) DaemonCurlResponse {
	t.Helper()
	if req.Method == http.MethodPost {
		if !m.tabOpen {
			openWS(m.root, m.base, "/rail/events?bridge=1&tab_id=tab-owner-matrix&display=1", m.base, true)
			waitForDaemonTabs(m.root, m.d, func(tabs []DaemonTabInfo) bool { return len(tabs) == 1 })
			m.tabOpen = true
		}
		scope := "daemon.curl:POST:" + req.Path
		if !m.grantedCurlScopes[scope] {
			m.d.daemonBridge.grants.Grant(ownerCurlSession, "Owner matrix agent",
				[]DaemonPermissionScope{{Scope: scope, Kind: "curl", Label: "POST " + req.Path}}, time.Hour, "reactive_5m")
			m.grantedCurlScopes[scope] = true
		}
		req.SessionID = ownerCurlSession
		req.Headers = map[string]string{"Content-Type": "application/json"}
	}
	resp, err := m.d.DaemonCurl(context.Background(), req)
	if err != nil {
		t.Fatalf("daemon.curl %s %s: %v", req.Method, req.Path, err)
	}
	return resp
}

// render GETs target with a freshly minted Tier B screenshot render cookie
// and no localhost credential; header adds the render context's marker.
func (m *ownerMatrix) render(t *testing.T, target string, header bool) *httptest.ResponseRecorder {
	t.Helper()
	return m.renderAs(t, http.MethodGet, target, header)
}

// renderAs is render with any method, such as HEAD.
func (m *ownerMatrix) renderAs(t *testing.T, method, target string, header bool) *httptest.ResponseRecorder {
	t.Helper()
	tok, revoke, err := m.d.screenshotAuth.mint(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer revoke()
	req := httptest.NewRequest(method, target, nil)
	req.RemoteAddr, req.Host = m.local.peer, m.local.host
	req.AddCookie(&http.Cookie{Name: daemonScreenshotCookieName, Value: tok})
	if header {
		req.Header.Set(screenshotRenderHeader, "1")
	}
	rec := httptest.NewRecorder()
	m.d.Handler().ServeHTTP(rec, req)
	return rec
}

// credentialFree GETs target from this machine with no credential at all, as a
// sandboxed capability load; marked adds the Tier B render marker.
func (m *ownerMatrix) credentialFree(target string, marked bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.RemoteAddr, req.Host = m.local.peer, m.local.host
	if marked {
		req.Header.Set(screenshotRenderHeader, "1")
	}
	rec := httptest.NewRecorder()
	m.d.Handler().ServeHTTP(rec, req)
	return rec
}

func outsideJSON(path string) string {
	raw, _ := json.Marshal(fsOutsideRequest{Path: path})
	return string(raw)
}

func realPath(t *testing.T, path string) string {
	t.Helper()
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return real
}

// TestFSOwnerProtectedPathMatrix pins the core routes for the slot brain and
// ~/.ssh: the owner mints, opens and reads them; a real daemon.curl call and
// a real Tier B render keep today's refusals; LAN viewers learn nothing. The
// ordinary folder is the control showing those requesters do reach the
// routes.
func TestFSOwnerProtectedPathMatrix(t *testing.T) {
	m := startOwnerMatrix(t)
	for _, c := range []struct {
		name, dir string
		protected bool
	}{
		{"agy slot brain", m.brain, true},
		{"home ssh", m.ssh, true},
		{"ordinary control", m.plain, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			note, shot := filepath.Join(c.dir, "note.txt"), filepath.Join(c.dir, "shot.png")
			noteText, shotText := "OWNER-NOTE "+filepath.Base(c.dir), "OWNER-IMAGE "+filepath.Base(c.dir)

			// POST fs/outside, and the minted image capability.
			if code, a := m.open(t, m.local, note); code != http.StatusOK || a.Text != noteText {
				t.Errorf("owner mint note = %d %+v", code, a)
			}
			code, a := m.open(t, m.local, shot)
			if code != http.StatusOK || a.Src == "" {
				t.Fatalf("owner mint image = %d %+v", code, a)
			}
			if r := m.read(a.Src); r.Code != http.StatusOK || r.Body.String() != shotText {
				t.Errorf("owner ocap = %d %q", r.Code, r.Body.String())
			}
			agentMint := http.StatusOK
			if c.protected {
				agentMint = http.StatusForbidden
			}
			if r := m.curl(t, DaemonCurlRequest{Method: http.MethodPost, Path: "/s/livesession/fs/outside", Body: outsideJSON(note)}); r.Status != agentMint ||
				(c.protected && strings.Contains(r.Body, noteText)) {
				t.Errorf("agent curl mint = %d %q, want %d", r.Status, r.Body, agentMint)
			}
			if code, _ := m.open(t, m.lan, note); code != http.StatusNotFound {
				t.Errorf("LAN mint = %d, want 404", code)
			}

			// POST fs/act: the host recorder stands in for the OS.
			act := actBody("note.txt", "open", c.dir)
			if r := actRequestAs(m.d, http.MethodPost, m.local.peer, m.local.host, "http://"+m.local.host, "", act); r.Code != http.StatusNoContent {
				t.Errorf("owner act = %d %s", r.Code, r.Body.String())
			}
			if cmds := m.host.take(); len(cmds) != 1 || cmds[0][1] != realPath(t, note) {
				t.Errorf("owner act commands = %q", cmds)
			}
			agentAct, agentCmds := http.StatusNoContent, 1
			if c.protected {
				agentAct, agentCmds = http.StatusForbidden, 0
			}
			if r := m.curl(t, DaemonCurlRequest{Method: http.MethodPost, Path: "/s/livesession/fs/act", Body: act}); r.Status != agentAct {
				t.Errorf("agent curl act = %d %s, want %d", r.Status, r.Body, agentAct)
			}
			if cmds := m.host.take(); len(cmds) != agentCmds {
				t.Errorf("agent curl act commands = %q, want %d", cmds, agentCmds)
			}
			if r := actRequestAs(m.d, http.MethodPost, m.lan.peer, m.lan.host, "http://"+m.lan.host, m.lan.cookie, act); r.Code != http.StatusNotFound || len(m.host.take()) != 0 {
				t.Errorf("LAN act = %d", r.Code)
			}

			// GET reads: the owner's positive reads, then each other requester.
			for _, rd := range []struct {
				route string
				query url.Values
				want  string
				deny  int // the agent's and the render's refusal
			}{
				{"fs/source", url.Values{"root": {c.dir}, "path": {"note.txt"}}, noteText, http.StatusForbidden},
				{"fs/raw", url.Values{"path": {shot}}, shotText, http.StatusNotFound}, // media only
				{"fs/preview", url.Values{"path": {note}}, noteText, http.StatusNotFound},
				{"image", url.Values{"path": {shot}}, shotText, http.StatusNotFound},
				{"fs/download", url.Values{"path": {note}}, noteText, http.StatusNotFound},
				{"fs/list", url.Values{"root": {c.dir}}, "note.txt", http.StatusNotFound},
			} {
				target := "/s/livesession/" + rd.route + "?" + rd.query.Encode()
				if r := serve(m.d, m.local, http.MethodGet, target, ""); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), rd.want) {
					t.Errorf("owner %s = %d %.300s", rd.route, r.Code, r.Body.String())
				}
				want := http.StatusOK
				if c.protected {
					want = rd.deny
				}
				query := map[string]string{}
				for k := range rd.query {
					query[k] = rd.query.Get(k)
				}
				r := m.curl(t, DaemonCurlRequest{Method: http.MethodGet, Path: "/s/livesession/" + rd.route, Query: query})
				if r.Status != want || (c.protected && strings.Contains(r.Body, rd.want)) {
					t.Errorf("agent curl %s = %d %.300s, want %d", rd.route, r.Status, r.Body, want)
				}
				for _, header := range []bool{true, false} {
					if r := m.render(t, target, header); r.Code != want || (c.protected && strings.Contains(r.Body.String(), rd.want)) {
						t.Errorf("Tier B render (header %v) %s = %d %.300s, want %d", header, rd.route, r.Code, r.Body.String(), want)
					}
				}
				lan := http.StatusNotFound
				if rd.route == "fs/source" {
					lan = http.StatusForbidden
				}
				if r := serve(m.d, m.lan, http.MethodGet, target, ""); r.Code != lan || strings.Contains(r.Body.String(), rd.want) {
					t.Errorf("LAN %s = %d, want %d", rd.route, r.Code, lan)
				}
			}
		})
	}
	// LAN keeps its project containment: in-root files still serve.
	m.write(t, m.project, "lan.png", "LAN-IN-ROOT")
	for _, route := range []string{"image", "fs/download"} {
		if r := serve(m.d, m.lan, http.MethodGet, "/s/livesession/"+route+"?path=lan.png", ""); r.Code != http.StatusOK || r.Body.String() != "LAN-IN-ROOT" {
			t.Errorf("LAN in-root %s = %d %q", route, r.Code, r.Body.String())
		}
	}
}

// TestFSOwnerCapabilitiesRedeemOnlyForOwner pins that a capability carries
// no viewer: one the owner minted for ~/.ssh (ocap) or an in-root capability
// whose folder is a credential base by identity (fs/cap) is redeemed under
// the redeeming request's policy. An agent's curl, a real Tier B render and a
// cookie-free Tier B marked load are refused; the same unmarked load is not.
func TestFSOwnerCapabilitiesRedeemOnlyForOwner(t *testing.T) {
	m := startOwnerMatrix(t)
	code, a := m.open(t, m.local, filepath.Join(m.ssh, "shot.png"))
	if code != http.StatusOK || a.Src == "" {
		t.Fatalf("owner mint = %d %+v", code, a)
	}
	inRoot := m.write(t, m.project, "keys/secret.png", "IN-ROOT-CAP")
	if err := os.Symlink(filepath.Dir(inRoot), filepath.Join(m.home, ".gnupg")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	for _, c := range []struct{ name, target, body string }{
		{"ocap", a.Src, "OWNER-IMAGE .ssh"},
		{"in-root cap", m.d.fsCapabilityURL("livesession", m.project, "keys/secret.png"), "IN-ROOT-CAP"},
		{"in-root view", m.d.fsViewURL("livesession", m.project, "keys/secret.png"), "IN-ROOT-CAP"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.target == "" {
				t.Fatal("no capability minted")
			}
			if r := m.read(c.target); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), c.body) {
				t.Errorf("owner = %d %.200q", r.Code, r.Body.String())
			}
			if r := m.credentialFree(c.target, false); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), c.body) {
				t.Errorf("cookie-free unmarked owner load = %d %.200q", r.Code, r.Body.String())
			}
			if r := m.credentialFree(c.target, true); r.Code != http.StatusNotFound || strings.Contains(r.Body.String(), c.body) {
				t.Errorf("cookie-free Tier B marked load = %d, want 404", r.Code)
			}
			if r := m.render(t, c.target, true); r.Code != http.StatusNotFound || strings.Contains(r.Body.String(), c.body) {
				t.Errorf("Tier B render = %d, want 404", r.Code)
			}
			if r := m.curl(t, DaemonCurlRequest{Method: http.MethodGet, Path: c.target}); r.Status != http.StatusNotFound || strings.Contains(r.Body, c.body) {
				t.Errorf("agent curl = %d, want 404", r.Status)
			}
		})
	}
	// The ordinary control: the same agent curl redeems a plain capability.
	if code, a := m.open(t, m.local, filepath.Join(m.plain, "shot.png")); code != http.StatusOK {
		t.Fatalf("control mint = %d", code)
	} else if r := m.curl(t, DaemonCurlRequest{Method: http.MethodGet, Path: a.Src}); r.Status != http.StatusOK || r.Body != "OWNER-IMAGE plain" {
		t.Errorf("agent curl control ocap = %d %q", r.Status, r.Body)
	}
}

// TestFSOwnerManagesProtectedHomeEntries pins the sibling local-only routes
// on ~/.ssh (named through its tilde root) and on the AGY managed slot
// brain: stat, list, reveal, clipboard copy, save with the source's real
// ETag, copy, move, mkdir, upload and the drag handoff succeed for the owner,
// and the same request marked as an agent's daemon.curl keeps today's
// refusal. Host actions go to recorders only.
func TestFSOwnerManagesProtectedHomeEntries(t *testing.T) {
	m := startOwnerMatrix(t)
	clip := &clipRecorder{}
	m.d.hostFiles.clipboard = clip.host().clipboard
	for _, c := range []struct{ name, root, dir, slug string }{
		{"home ssh", "~/.ssh", m.ssh, "ssh"},
		{"agy slot brain", m.brain, m.brain, "brain"},
	} {
		t.Run(c.name, func(t *testing.T) { ownerManagesEntries(t, m, clip, c.root, c.dir, c.slug) })
	}
}

// ownerManagesEntries runs the sibling routes on one protected folder: root
// is how the requests name it, dir its path, and slug keeps its ~/box
// destination apart from the other folder's.
func ownerManagesEntries(t *testing.T, m *ownerMatrix, clip *clipRecorder, root, dir, slug string) {
	local := m.local.host
	post := func(route, body string, marks ...func(*http.Request) *http.Request) *httptest.ResponseRecorder {
		return dragRequestAs(m.d, "livesession/fs/"+route, m.local.peer, local, "http://"+local, "", "", body, marks...)
	}

	// stat and list.
	if r := statRequestAs(m.outsideFixture, m.local, root, "note.txt"); r.Code != http.StatusOK {
		t.Errorf("owner stat = %d %s", r.Code, r.Body.String())
	}
	if r := statRequestAs(m.outsideFixture, m.agent, root, "note.txt"); r.Code != http.StatusForbidden || !strings.Contains(r.Body.String(), "root_protected") {
		t.Errorf("agent stat = %d %s", r.Code, r.Body.String())
	}
	if code, a := fsList(t, m.pageFixture, m.local, "root="+url.QueryEscape(dir)); code != http.StatusOK || !strings.Contains(strings.Join(entryNames(a), " "), "note.txt") {
		t.Errorf("owner list = %d %q", code, entryNames(a))
	}
	if code, _ := fsList(t, m.pageFixture, m.agent, "root="+url.QueryEscape(dir)); code != http.StatusNotFound {
		t.Errorf("agent list = %d", code)
	}

	// reveal through the host recorder.
	reveal := actBody("note.txt", "reveal", root)
	if r := actRequestAs(m.d, http.MethodPost, m.local.peer, local, "http://"+local, "", reveal); r.Code != http.StatusNoContent || len(m.host.take()) != 1 {
		t.Errorf("owner reveal = %d %s", r.Code, r.Body.String())
	}
	if r := actRequestAs(m.d, http.MethodPost, m.local.peer, local, "http://"+local, "", reveal, agentCurl); r.Code != http.StatusForbidden || len(m.host.take()) != 0 {
		t.Errorf("agent reveal = %d", r.Code)
	}

	// clipboard copy through the clipboard recorder.
	clipPost := func(marks ...func(*http.Request) *http.Request) *httptest.ResponseRecorder {
		return clipRequestAs(m.d, http.MethodPost, m.local.peer, local, "http://"+local, "", clipBody(dir, "note.txt"), marks...)
	}
	if r := clipPost(agentCurl); r.Code != http.StatusForbidden || len(clip.take()) != 0 {
		t.Errorf("agent clipboard-copy = %d %s", r.Code, r.Body.String())
	}
	if r := clipPost(); r.Code != http.StatusOK {
		t.Errorf("owner clipboard-copy = %d %s", r.Code, r.Body.String())
	} else if got := clip.take(); len(got) != 1 || len(got[0]) != 1 || got[0][0] != realPath(t, filepath.Join(dir, "note.txt")) {
		t.Errorf("owner clipboard-copy wrote %q", got)
	}

	// edit/save with the source's ETag (sha256), then a stale one.
	source := previewEditJSON(t, serve(m.d, m.local, http.MethodGet, "/s/livesession/fs/source?root="+url.QueryEscape(dir)+"&path=note.txt", ""), 200)
	etag, _ := source["sha256"].(string)
	if etag != previewSHA([]byte("OWNER-NOTE "+filepath.Base(dir))) {
		t.Fatalf("source ETag = %q", etag)
	}
	if a := previewEditJSON(t, serve(m.d, asAgent(m.local), http.MethodPost, "/s/livesession/fs/save", previewEditBody("note.txt", dir, "AGENT", etag, false)), 403); a["readonly_reason"] != "sensitive_path" {
		t.Errorf("agent save = %+v", a)
	}
	previewEditJSON(t, serve(m.d, m.local, http.MethodPost, "/s/livesession/fs/save", previewEditBody("note.txt", dir, "EDITED", etag, false)), 200)
	if raw, err := os.ReadFile(filepath.Join(dir, "note.txt")); err != nil || string(raw) != "EDITED" {
		t.Errorf("saved note = %q %v", raw, err)
	}
	if a := previewEditJSON(t, serve(m.d, m.local, http.MethodPost, "/s/livesession/fs/save", previewEditBody("note.txt", dir, "STALE", etag, false)), 409); a["sha256"] != previewSHA([]byte("EDITED")) {
		t.Errorf("stale ETag save = %+v", a)
	}
	previewEditNoTemps(t, dir)

	// copy and move between the folder and its own ~/box; the agent tries
	// first.
	box, rel := "box-"+slug, strings.TrimPrefix(dir, m.home+string(filepath.Separator))
	m.write(t, m.home, box+"/keep.txt", "BOX")
	m.write(t, dir, "moveme.txt", "MOVE")
	for _, op := range []struct{ route, path string }{{"copy", filepath.Join(rel, "note.txt")}, {"move", filepath.Join(rel, "moveme.txt")}} {
		body := writeBody(m.home, box, op.path)
		if r := post(op.route, body, agentCurl); r.Code != http.StatusBadRequest {
			t.Errorf("agent %s = %d %s", op.route, r.Code, r.Body.String())
		}
		if r := post(op.route, body); r.Code != http.StatusOK {
			t.Errorf("owner %s = %d %s", op.route, r.Code, r.Body.String())
		}
		if _, err := os.Stat(filepath.Join(m.home, box, filepath.Base(op.path))); err != nil {
			t.Errorf("owner %s result: %v", op.route, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "moveme.txt")); !os.IsNotExist(err) {
		t.Errorf("moved source still present: %v", err)
	}

	// mkdir inside the folder.
	mkdir, _ := json.Marshal(fsMkdirRequest{Root: dir, Name: "made"})
	if r := post("mkdir", string(mkdir), agentCurl); r.Code != http.StatusForbidden {
		t.Errorf("agent mkdir = %d %s", r.Code, r.Body.String())
	}
	if r := post("mkdir", string(mkdir)); r.Code >= 300 {
		t.Errorf("owner mkdir = %d %s", r.Code, r.Body.String())
	} else if info, err := os.Stat(filepath.Join(dir, "made")); err != nil || !info.IsDir() {
		t.Errorf("owner mkdir result: %v", err)
	}

	// upload into the folder.
	upload := func(marks ...func(*http.Request) *http.Request) *httptest.ResponseRecorder {
		ct, body := uploadBody(t, []uploadFile{{"up.txt", 2, "UP"}}, nil)
		req := httptest.NewRequest(http.MethodPost, "/s/livesession/fs/upload?root="+url.QueryEscape(dir)+"&dest=", body)
		req.RemoteAddr, req.Host = m.local.peer, local
		req.Header.Set("Origin", "http://"+local)
		req.Header.Set("Content-Type", ct)
		rec := httptest.NewRecorder()
		localhostTestHandler(nil, m.d).ServeHTTP(rec, marked(req, marks))
		return rec
	}
	if r := upload(agentCurl); r.Code != http.StatusForbidden {
		t.Errorf("agent upload = %d %s", r.Code, r.Body.String())
	}
	if r := upload(); r.Code != http.StatusOK {
		t.Errorf("owner upload = %d %s", r.Code, r.Body.String())
	} else if raw, err := os.ReadFile(filepath.Join(dir, "up.txt")); err != nil || string(raw) != "UP" {
		t.Errorf("uploaded = %q %v", raw, err)
	}

	// drag handoff: prepare, then the shell's bearer redeem.
	redeem := func(ticket string, marks ...func(*http.Request) *http.Request) *httptest.ResponseRecorder {
		return dragRequestAs(m.d, "host0/fs/drag-redeem", m.local.peer, local, "http://"+local, "", m.d.endpoint.Token, `{"ticket":"`+ticket+`"}`, marks...)
	}
	drag := clipBody(dir, "note.txt")
	if r := post("drag-prepare", drag, agentCurl); r.Code == http.StatusOK {
		t.Errorf("agent drag-prepare = %d %s", r.Code, r.Body.String())
	}
	r := redeem(dragTicketOf(t, post("drag-prepare", drag)))
	var got struct{ Paths []string }
	if err := json.Unmarshal(r.Body.Bytes(), &got); r.Code != http.StatusOK || err != nil || len(got.Paths) != 1 || got.Paths[0] != realPath(t, filepath.Join(dir, "note.txt")) {
		t.Errorf("owner drag redeem = %d %s", r.Code, r.Body.String())
	}
	if r := redeem(dragTicketOf(t, post("drag-prepare", drag)), agentCurl); r.Code != http.StatusConflict {
		t.Errorf("agent-marked redeem of an owner ticket = %d %s, want 409", r.Code, r.Body.String())
	}
}

// TestFSOwnerWithoutHome is lead decision (7947): when the daemon cannot
// tell its home, the owner still reads a .ssh folder (the owner set disables
// the name-only fallback), while the agent and LAN viewers keep it, an
// outside grant stays file-only (wideFolder) and the startup guard still
// refuses writes.
func TestFSOwnerWithoutHome(t *testing.T) {
	o := startOutsideFixture(t)
	t.Setenv("WS_CACHE_HOME", filepath.Join(o.home, "cache"))
	secret := o.write(t, o.away, ".ssh/note.txt", "NOHOME-SECRET")
	shot := o.write(t, o.away, ".ssh/shot.png", "NOHOME-IMAGE")
	o.write(t, o.away, ".ssh/other.png", "NOHOME-SIBLING")
	o.write(t, o.project, ".ssh/id_note.txt", "NOHOME-PROJECT-KEY")
	o.write(t, o.project, "plain.txt", "NOHOME-PLAIN")
	startup := filepath.Join(o.away, "appdata", "Microsoft", "Windows", "Start Menu", "Programs", "Startup")
	if err := os.MkdirAll(startup, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("APPDATA", filepath.Join(o.away, "appdata"))
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	if homes := homeDirs(); homes != nil {
		t.Fatalf("home still resolves: %q", homes)
	}

	raw := "/s/livesession/fs/raw?path=" + url.QueryEscape(shot)
	if r := o.read(raw); r.Code != http.StatusOK || r.Body.String() != "NOHOME-IMAGE" {
		t.Errorf("owner raw = %d %q", r.Code, r.Body.String())
	}
	if r := o.readAs(o.agent, raw); r.Code != http.StatusNotFound {
		t.Errorf("agent-marked raw = %d", r.Code)
	}
	if resp, err := o.d.DaemonCurl(context.Background(), DaemonCurlRequest{Method: http.MethodGet, Path: "/s/livesession/fs/raw", Query: map[string]string{"path": shot}}); err != nil ||
		resp.Status != http.StatusNotFound || strings.Contains(resp.Body, "NOHOME-IMAGE") {
		t.Errorf("agent curl raw = %+v %v", resp, err)
	}
	if code, a := o.open(t, o.local, secret); code != http.StatusOK || a.Text != "NOHOME-SECRET" {
		t.Errorf("owner mint = %d %+v", code, a)
	}
	if code, _ := o.open(t, o.agent, secret); code != http.StatusForbidden {
		t.Errorf("agent mint = %d", code)
	}

	// wideFolder: with no home every outside grant is file-only.
	code, a := o.open(t, o.local, shot)
	if code != http.StatusOK || a.Src == "" {
		t.Fatalf("owner image mint = %d %+v", code, a)
	}
	if r := o.read(a.Src); r.Code != http.StatusOK || r.Body.String() != "NOHOME-IMAGE" {
		t.Errorf("owner ocap = %d %q", r.Code, r.Body.String())
	}
	if r := o.read(under(a.Src, "other.png")); r.Code != http.StatusNotFound {
		t.Errorf("file-only grant served a sibling: %d", r.Code)
	}

	// LAN download keeps the credential-name refusal; the owner does not.
	if r := serve(o.d, o.lan, http.MethodGet, "/s/livesession/fs/download?path=.ssh%2Fid_note.txt", ""); r.Code != http.StatusNotFound || strings.Contains(r.Body.String(), "NOHOME-PROJECT-KEY") {
		t.Errorf("LAN credential download = %d", r.Code)
	}
	if r := serve(o.d, o.lan, http.MethodGet, "/s/livesession/fs/download?path=plain.txt", ""); r.Code != http.StatusOK {
		t.Errorf("LAN plain download = %d", r.Code)
	}
	if r := localDownload(t, o.pageFixture, http.MethodGet, "/s/livesession/fs/download?path=.ssh%2Fid_note.txt", nil); r.Code != http.StatusOK || r.Body.String() != "NOHOME-PROJECT-KEY" {
		t.Errorf("owner download = %d %q", r.Code, r.Body.String())
	}
	if r := localDownload(t, o.pageFixture, http.MethodGet, "/s/livesession/fs/download?path=.ssh%2Fid_note.txt", nil, agentCurl); r.Code != http.StatusNotFound {
		t.Errorf("agent-marked download = %d", r.Code)
	}

	// The startup guard still refuses the owner's write.
	for _, force := range []bool{false, true} {
		a := previewEditJSON(t, serve(o.d, o.local, http.MethodPost, "/s/livesession/fs/save", previewEditBody("run.txt", startup, "RUN", "", force)), 403)
		if a["readonly_reason"] != "startup_guard" {
			t.Errorf("startup save force=%v = %+v", force, a)
		}
	}
	if _, err := os.Stat(filepath.Join(startup, "run.txt")); !os.IsNotExist(err) {
		t.Errorf("startup write landed: %v", err)
	}
}

// TestFSOwnerSharedCredentialGuardsStillDeny pins the shared MCP/agent
// guards against real protected fixtures (a sealed-store keyring, ~/.ssh and
// an AGY slot brain) with an ordinary regular file as each one's control.
func TestFSOwnerSharedCredentialGuardsStillDeny(t *testing.T) {
	home := wstestutil.CanonicalTempDir(t)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, key := range []string{"GH_CONFIG_DIR", "XDG_CONFIG_HOME", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "PI_CODING_AGENT_DIR", "KUBECONFIG", "AWS_SHARED_CREDENTIALS_FILE", "AWS_CONFIG_FILE", "APPDATA"} {
		t.Setenv(key, "")
	}
	t.Setenv(wsstate.EnvCacheHome, filepath.Join(home, "cache"))
	store, err := wscred.DefaultPath("")
	if err != nil {
		t.Fatal(err)
	}
	slots, err := wscred.DefaultSlotsRoot("")
	if err != nil {
		t.Fatal(err)
	}
	keyring := filepath.Join(filepath.Dir(store), wssecret.KeyringName)
	ssh := filepath.Join(home, ".ssh", "id_test")
	brain := filepath.Join(slots, "agy", "slot-a", ".gemini", "antigravity-cli", "brain", "conv-1", "note.txt")
	plain := filepath.Join(home, "plain.txt")
	for path, body := range map[string]string{keyring: "k", ssh: "KEY\n", brain: "BRAIN\n", plain: "PLAIN\n"} {
		writeFile(t, path, body)
	}

	for name, c := range map[string]struct {
		guard  *ProviderCredentialProtection
		denied []string
	}{
		"provider": {NewProviderCredentialProtection(), []string{keyring}},
		"file":     {NewFileCredentialProtection(), []string{keyring, ssh, brain}},
	} {
		for _, path := range c.denied {
			if err := c.guard.CheckPath(path); err == nil {
				t.Errorf("%s guard allowed %s", name, path)
			}
		}
		if err := c.guard.CheckPath(plain); err != nil {
			t.Errorf("%s guard refused a regular file: %v", name, err)
		}
	}

	if !IsSecretPathName(home, ssh) {
		t.Error("IsSecretPathName admitted ~/.ssh/id_test")
	}
	if IsSecretPathName(home, plain) {
		t.Error("IsSecretPathName refused a regular file")
	}

	relBrain, err := filepath.Rel(home, brain)
	if err != nil {
		t.Fatal(err)
	}
	paths := []string{filepath.ToSlash(filepath.Join(".ssh", "id_test")), filepath.ToSlash(relBrain), "plain.txt"}
	if got := CountWorktreeTextLines(home, paths, 0); len(got) != 1 || got["plain.txt"].Lines != 1 {
		t.Errorf("CountWorktreeTextLines = %+v, want only plain.txt", got)
	}
	if got := ReadWorktreeTextFiles(home, paths, 1<<20); len(got) != 1 || got["plain.txt"] != "PLAIN\n" {
		t.Errorf("ReadWorktreeTextFiles = %q, want only plain.txt", got)
	}
}

// TestFSOwnerAboutAccessMatrix pins /api/about and its notices as ordinary
// authenticated reads, like /api/release-notes: they carry only embedded
// metadata, so every authenticated requester (the owner, a real daemon.curl
// call, an agent-marked local request, a LAN token holder and a minted Tier B
// render cookie) reads them, and a request with no credential gets 401.
// daemon.curl keeps its response cap: the notices outgrow it, so curl answers
// a truncated 200.
func TestFSOwnerAboutAccessMatrix(t *testing.T) {
	m := startOwnerMatrix(t)
	notices := string(aboutRootNotices(t))
	if len(notices) <= daemonCurlMaxRespBytes {
		t.Fatalf("notices are %d bytes, within the daemon.curl cap %d: the truncation case no longer applies", len(notices), daemonCurlMaxRespBytes)
	}
	type reply struct {
		code      int
		body      string
		truncated bool
	}
	got := func(r *httptest.ResponseRecorder) reply { return reply{r.Code, r.Body.String(), false} }
	bare := func(v viewer, renderHeader bool) func(method, path string) reply {
		return func(method, path string) reply {
			req := httptest.NewRequest(method, path, nil)
			req.RemoteAddr, req.Host = v.peer, v.host
			if renderHeader {
				req.Header.Set(screenshotRenderHeader, "1")
			}
			rec := httptest.NewRecorder()
			m.d.Handler().ServeHTTP(rec, req)
			return got(rec)
		}
	}
	as := func(v viewer) func(method, path string) reply {
		return func(method, path string) reply { return got(serve(m.d, v, method, path, "")) }
	}
	requesters := []struct {
		name string
		want int
		send func(method, path string) reply
	}{
		{"owner", http.StatusOK, as(m.local)},
		{"daemon.curl", http.StatusOK, func(method, path string) reply {
			r := m.curl(t, DaemonCurlRequest{Method: method, Path: path})
			return reply{r.Status, r.Body, r.Truncated}
		}},
		{"agent-marked local", http.StatusOK, as(m.agent)},
		{"LAN token", http.StatusOK, as(m.lan)},
		{"Tier B render cookie", http.StatusOK, func(method, path string) reply { return got(m.renderAs(t, method, path, false)) }},
		{"Tier B render cookie and header", http.StatusOK, func(method, path string) reply { return got(m.renderAs(t, method, path, true)) }},
		{"anonymous LAN", http.StatusUnauthorized, bare(m.bare, false)},
		{"anonymous local", http.StatusUnauthorized, bare(m.local, false)},
		{"cookie-free render header", http.StatusUnauthorized, bare(m.local, true)},
	}
	for _, path := range []string{"/api/about", "/api/about/notices"} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			for _, rq := range requesters {
				r, at := rq.send(method, path), method+" "+path+" as "+rq.name
				if r.code != rq.want {
					t.Errorf("%s = %d, want %d", at, r.code, rq.want)
					continue
				}
				switch {
				case r.code != http.StatusOK:
					if strings.Contains(r.body, "Werkschaft") || strings.Contains(r.body, notices[:64]) {
						t.Errorf("%s leaked about content: %.80q", at, r.body)
					}
				case method == http.MethodHead:
					if r.body != "" || r.truncated {
						t.Errorf("%s body = %d bytes truncated=%v, want empty", at, len(r.body), r.truncated)
					}
				case path == "/api/about":
					if !strings.Contains(r.body, `"name":"Werkschaft"`) || r.truncated {
						t.Errorf("%s = %q truncated=%v", at, r.body, r.truncated)
					}
				case rq.name == "daemon.curl":
					if !r.truncated || len(r.body) > daemonCurlMaxRespBytes || !strings.HasPrefix(notices, r.body[:min(len(r.body), 64)]) || len(r.body) == 0 {
						t.Errorf("%s = %d bytes truncated=%v, want a truncated prefix within %d", at, len(r.body), r.truncated, daemonCurlMaxRespBytes)
					}
				default:
					if r.body != notices {
						t.Errorf("%s = %d bytes, want the full %d-byte notices", at, len(r.body), len(notices))
					}
				}
			}
		}
	}
}

// TestFSOwnerCurlMarkerResistsSpoofing pins the daemon.curl marker as a
// private request-context value: no query parameter, header, cookie or
// forwarding header supplies it to an owner request or erases it from an
// agent one, and daemon.curl itself refuses caller headers beyond Accept and
// Content-Type.
func TestFSOwnerCurlMarkerResistsSpoofing(t *testing.T) {
	m := startOwnerMatrix(t)
	cookie, err := m.d.localhostCookieValue()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name  string
		agent bool
		spoof string
		want  int
	}{
		{"owner claiming curl", false, "1", http.StatusOK},
		{"agent disclaiming curl", true, "0", http.StatusForbidden},
	} {
		q := url.Values{"root": {m.ssh}, "path": {"note.txt"}, "daemon_curl": {c.spoof}, "curl": {c.spoof}}
		req := httptest.NewRequest(http.MethodGet, "/s/livesession/fs/source?"+q.Encode(), nil)
		req.RemoteAddr, req.Host = m.local.peer, m.local.host
		req.AddCookie(&http.Cookie{Name: localhostCookieName, Value: cookie})
		req.AddCookie(&http.Cookie{Name: "ws_daemon_curl", Value: c.spoof})
		req.Header.Set("X-Ws-Daemon-Curl", c.spoof)
		req.Header.Set("Forwarded", "for=127.0.0.1;proto=http")
		req.Header.Set("X-Forwarded-For", "127.0.0.1")
		if c.agent {
			req = agentCurl(req)
		}
		rec := httptest.NewRecorder()
		m.d.Handler().ServeHTTP(rec, req)
		if rec.Code != c.want || (c.want != http.StatusOK) == strings.Contains(rec.Body.String(), "OWNER-NOTE") {
			t.Errorf("%s = %d %.80q, want %d", c.name, rec.Code, rec.Body.String(), c.want)
		}
	}
	query := map[string]string{"root": m.ssh, "path": "note.txt", "daemon_curl": "0", "curl": "0"}
	if r := m.curl(t, DaemonCurlRequest{Method: http.MethodGet, Path: "/s/livesession/fs/source", Query: query}); r.Status != http.StatusForbidden || strings.Contains(r.Body, "OWNER-NOTE") {
		t.Errorf("daemon.curl disclaiming by query = %d %.80q, want 403", r.Status, r.Body)
	}
	for _, h := range []string{"Forwarded", "X-Forwarded-For", "X-Ws-Daemon-Curl", "Cookie"} {
		if _, err := m.d.DaemonCurl(context.Background(), DaemonCurlRequest{Method: http.MethodGet, Path: "/s/livesession/fs/source", Query: query, Headers: map[string]string{h: "0"}}); err == nil {
			t.Errorf("daemon.curl accepted caller header %s", h)
		}
	}
}

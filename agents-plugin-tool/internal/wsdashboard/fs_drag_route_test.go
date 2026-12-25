package wsdashboard

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

type dragClock struct{ now time.Time }

func (c *dragClock) read() time.Time { return c.now }

func dragRequestAs(d *Daemon, route, peer, host, origin, cookie, bearer, body string, marks ...func(*http.Request) *http.Request) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/s/"+route, strings.NewReader(body))
	req.RemoteAddr = peer
	req.Host = host
	req.Header.Set("Content-Type", "application/json")
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: lanTokenCookie, Value: cookie})
	}
	rec := httptest.NewRecorder()
	localhostTestHandler(nil, d).ServeHTTP(rec, marked(req, marks))
	return rec
}

func dragTicketOf(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var out struct {
		Ticket string `json:"ticket"`
		Count  int    `json:"count"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &out) != nil || len(out.Ticket) != 32 {
		t.Fatalf("prepare = %d %q, want 200 and a 32 character ticket", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), string(filepath.Separator)) {
		t.Errorf("prepare answered a path: %q", rec.Body.String())
	}
	return out.Ticket
}

// TestFSDragPrepareAndRedeem pins the native drag handoff: prepare gates as
// the clipboard route does and answers a ticket and no path; redeem answers
// the resolved paths once, with the daemon's Origin, from this machine only,
// before the ticket's lifetime ends, and only while the entries still pass.
func TestFSDragPrepareAndRedeem(t *testing.T) {
	f := startPageFixture(t, lanMode)
	clock := &dragClock{now: time.Unix(1_700_000_000, 0)}
	f.d.fsNow = clock.read
	token := readLANToken(t, f.dir)
	port := strconv.Itoa(f.d.Endpoint().Port)
	local, lanHost := "127.0.0.1:"+port, "192.168.7.20:"+port
	const peer = "127.0.0.1:50000"
	outside, symlinks := escapeTree(t, f)
	realProject, err := filepath.EvalSymlinks(f.project)
	if err != nil {
		t.Fatal(err)
	}
	prepare := func(body string) *httptest.ResponseRecorder {
		return dragRequestAs(f.d, "livesession/fs/drag-prepare", peer, local, "http://"+local, "", "", body)
	}
	// The shell's redeem: the daemon's Origin and the endpoint bearer.
	shellToken := f.d.endpoint.Token
	redeem := func(ticket string) *httptest.ResponseRecorder {
		return dragRequestAs(f.d, "host0/fs/drag-redeem", peer, local, "http://"+local, "", shellToken, `{"ticket":"`+ticket+`"}`)
	}

	ticket := dragTicketOf(t, prepare(clipBody("", "notes.txt", "docs/deep", "notes.txt")))
	r := redeem(ticket)
	var got struct{ Paths []string }
	want := []string{filepath.Join(realProject, "notes.txt"), filepath.Join(realProject, "docs", "deep")}
	if err := json.Unmarshal(r.Body.Bytes(), &got); r.Code != http.StatusOK || err != nil || !reflect.DeepEqual(got.Paths, want) {
		t.Errorf("redeem = %d %q, want 200 and %q", r.Code, r.Body.String(), want)
	}
	assertNoCORS(t, r.Header())
	if r := redeem(ticket); r.Code != http.StatusNotFound {
		t.Errorf("second redeem = %d, want 404 (single use)", r.Code)
	}

	// Every refusal the clipboard route has is the prepare route's.
	refused := map[string]string{
		"malformed":     `{`,
		"no paths":      clipBody("", []string{}...),
		"root itself":   clipBody("", "."),
		"missing":       clipBody("", "missing.txt"),
		"traversal":     clipBody("", "../x"),
		"absolute out":  clipBody("", filepath.Join(outside, "secret.txt")),
		"one bad":       clipBody("", "notes.txt", "missing.txt"),
		"relative root": clipBody("not/absolute", "x"),
	}
	if symlinks {
		refused["symlink file out"] = clipBody("", "escape.txt")
		refused["symlink folder out"] = clipBody("", "outlink")
	}
	for name, body := range refused {
		if r := prepare(body); r.Code != http.StatusBadRequest {
			t.Errorf("%s: prepare = %d, want 400", name, r.Code)
		}
	}
	body := clipBody("", "notes.txt")
	gates := []struct {
		name, route, method, peer, host, origin, cookie string
		want                                            int
	}{
		{"prepare LAN token holder", "livesession/fs/drag-prepare", http.MethodPost, "192.168.7.30:50000", lanHost, "http://" + lanHost, token, http.StatusNotFound},
		{"prepare no Origin", "livesession/fs/drag-prepare", http.MethodPost, peer, local, "", "", http.StatusForbidden},
		{"prepare foreign Origin", "livesession/fs/drag-prepare", http.MethodPost, peer, local, "http://evil.example", "", http.StatusForbidden},
		{"prepare GET", "livesession/fs/drag-prepare", http.MethodGet, peer, local, "http://" + local, "", http.StatusMethodNotAllowed},
		{"prepare unknown session", "nosuchsession/fs/drag-prepare", http.MethodPost, peer, local, "http://" + local, "", http.StatusNotFound},
		{"redeem LAN token holder", "host0/fs/drag-redeem", http.MethodPost, "192.168.7.30:50000", lanHost, "http://" + lanHost, token, http.StatusNotFound},
		{"redeem no Origin", "host0/fs/drag-redeem", http.MethodPost, peer, local, "", "", http.StatusForbidden},
		{"redeem foreign Origin", "host0/fs/drag-redeem", http.MethodPost, peer, local, "http://evil.example", "", http.StatusForbidden},
		{"redeem GET", "host0/fs/drag-redeem", http.MethodGet, peer, local, "http://" + local, "", http.StatusMethodNotAllowed},
	}
	for _, g := range gates {
		req := httptest.NewRequest(g.method, "/s/"+g.route, strings.NewReader(body))
		req.RemoteAddr, req.Host = g.peer, g.host
		if g.origin != "" {
			req.Header.Set("Origin", g.origin)
		}
		if g.cookie != "" {
			req.AddCookie(&http.Cookie{Name: lanTokenCookie, Value: g.cookie})
		}
		rec := httptest.NewRecorder()
		localhostTestHandler(t, f.d).ServeHTTP(rec, req)
		if rec.Code != g.want {
			t.Errorf("%s = %d %q, want %d", g.name, rec.Code, strings.TrimSpace(rec.Body.String()), g.want)
		}
	}
	// A ticket is spent only by a request that passes the redeem gates: one
	// refused for its Origin leaves it for the shell.
	ticket = dragTicketOf(t, prepare(body))
	if r := dragRequestAs(f.d, "host0/fs/drag-redeem", peer, local, "http://evil.example", "", shellToken, `{"ticket":"`+ticket+`"}`); r.Code != http.StatusForbidden {
		t.Errorf("redeem with a foreign Origin = %d, want 403", r.Code)
	}
	if r := redeem(ticket); r.Code != http.StatusOK {
		t.Errorf("redeem after a refused one = %d, want 200", r.Code)
	}

	// Shell-only: a page script has the browser's cookie and the daemon's
	// Origin but not the endpoint bearer. Its redeem is refused before the
	// ticket is looked at, so it learns no path and does not spend the ticket
	// the shell is about to redeem.
	ticket = dragTicketOf(t, prepare(body))
	for name, bearer := range map[string]string{
		"no bearer":            "",
		"wrong bearer":         strings.Repeat("0", len(shellToken)),
		"the LAN token":        token,
		"a prefix of the real": shellToken[:len(shellToken)-1],
	} {
		r := dragRequestAs(f.d, "host0/fs/drag-redeem", peer, local, "http://"+local, token, bearer, `{"ticket":"`+ticket+`"}`)
		if r.Code != http.StatusUnauthorized || strings.Contains(r.Body.String(), string(filepath.Separator)) {
			t.Errorf("page redeem (%s) = %d %q, want 401 and no path", name, r.Code, r.Body.String())
		}
	}
	if r := redeem(ticket); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "notes.txt") {
		t.Errorf("the shell's redeem after refused page redeems = %d %q, want 200 and the path", r.Code, r.Body.String())
	}
	for _, bad := range []string{"", "short", strings.Repeat("0", 32), strings.Repeat("z", 33)} {
		if r := redeem(bad); r.Code != http.StatusNotFound && r.Code != http.StatusBadRequest {
			t.Errorf("redeem %q = %d, want 400 or 404", bad, r.Code)
		}
	}

	// A ticket expires.
	ticket = dragTicketOf(t, prepare(body))
	clock.now = clock.now.Add(fsDragTicketTTL)
	if r := redeem(ticket); r.Code != http.StatusNotFound {
		t.Errorf("expired redeem = %d, want 404", r.Code)
	}

	// An entry swapped for a link out of the root after prepare is refused.
	if symlinks {
		writeFile(t, filepath.Join(f.project, "swap.txt"), "x")
		ticket = dragTicketOf(t, prepare(clipBody("", "swap.txt")))
		if err := os.Remove(filepath.Join(f.project, "swap.txt")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(f.project, "swap.txt")); err != nil {
			t.Fatal(err)
		}
		if r := redeem(ticket); r.Code != http.StatusConflict || strings.Contains(r.Body.String(), "secret") {
			t.Errorf("redeem of a swapped entry = %d %q, want 409 and no path", r.Code, r.Body.String())
		}
	}
}

// TestDragTicketsBound pins the store's bound: past fsDragTicketMax the oldest
// ticket goes, and an expired one is dropped on the next issue.
func TestDragTicketsBound(t *testing.T) {
	var s dragTickets
	now := time.Unix(1_700_000_000, 0)
	first, _ := s.issue(now, fileTargets{})
	for i := 1; i <= fsDragTicketMax; i++ {
		if _, ok := s.issue(now.Add(time.Duration(i)*time.Millisecond), fileTargets{}); !ok {
			t.Fatal("issue failed")
		}
	}
	if len(s.pending) > fsDragTicketMax {
		t.Errorf("held %d tickets, want at most %d", len(s.pending), fsDragTicketMax)
	}
	if _, ok := s.take(now.Add(time.Second), first); ok {
		t.Error("the oldest ticket survived a full store")
	}
	s.issue(now.Add(2*fsDragTicketTTL), fileTargets{})
	if len(s.pending) != 1 {
		t.Errorf("held %d tickets after expiry, want 1", len(s.pending))
	}
}

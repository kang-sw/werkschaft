package wsdashboard

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func decodeBrainInfo(t *testing.T, body []byte) CompanionBrainInfo {
	t.Helper()
	var info CompanionBrainInfo
	if err := json.Unmarshal(body, &info); err != nil {
		t.Fatalf("decode brain info %q: %v", body, err)
	}
	return info
}

// TestCompanionBrainRouteLANAuthentication covers (1810)=a: an authenticated
// LAN viewer reaches GET /api/companion/brain through the real handler, and
// every unauthenticated or cross-site LAN shape stays refused.
func TestCompanionBrainRouteLANAuthentication(t *testing.T) {
	d := authFixture(t)
	d.lan = true
	d.SetCompanionBrain(func() (CompanionBrainInfo, error) {
		return CompanionBrainInfo{ReplyID: "brain123", WSKey: "ws-brain-key", PersonaName: "Aria", Ready: true}, nil
	})
	token, err := d.lanToken()
	if err != nil {
		t.Fatal(err)
	}
	lan := "192.0.2.8:8888"
	host := "192.0.2.1:43210"

	// Authenticated by the LAN cookie or the query token: 200, no ws key.
	for name, v := range map[string]viewer{
		"cookie":             {peer: lan, host: host, cookie: token},
		"query":              {peer: lan, host: host, query: token},
		"cookie from a page": {peer: lan, host: host, cookie: token, browser: true},
	} {
		w := serve(d, v, http.MethodGet, companionBrainRoute, "")
		if w.Code != http.StatusOK {
			t.Fatalf("%s: authenticated LAN brain status = %d, want 200 (%s)", name, w.Code, w.Body.String())
		}
		info := decodeBrainInfo(t, w.Body.Bytes())
		if !info.Ready || info.ReplyID != "brain123" || info.PersonaName != "Aria" {
			t.Fatalf("%s: brain info = %+v", name, info)
		}
		if info.WSKey != "" {
			t.Fatalf("%s: a LAN viewer received the hosted lead's ws key", name)
		}
	}

	// Unauthenticated or wrongly authenticated LAN requests are refused by the
	// access guard before the handler runs.
	for name, v := range map[string]viewer{
		"no token":     {peer: lan, host: host},
		"wrong cookie": {peer: lan, host: host, cookie: "not-the-token"},
		"wrong query":  {peer: lan, host: host, query: "not-the-token"},
	} {
		if w := serve(d, v, http.MethodGet, companionBrainRoute, ""); w.Code != http.StatusUnauthorized {
			t.Fatalf("%s: unauthenticated LAN brain status = %d, want 401", name, w.Code)
		}
	}

	// A local viewer keeps the full payload.
	w := serve(d, viewer{peer: "127.0.0.1:12345", host: "127.0.0.1:43210", localCookie: true}, http.MethodGet, companionBrainRoute, "")
	if w.Code != http.StatusOK || decodeBrainInfo(t, w.Body.Bytes()).WSKey != "ws-brain-key" {
		t.Fatalf("local brain = %d %s", w.Code, w.Body.String())
	}
}

// TestCompanionBrainViewerDefenseInDepth drives the handler directly (no
// access guard in front), so its own check refuses what the guard would.
func TestCompanionBrainViewerDefenseInDepth(t *testing.T) {
	d := authFixture(t)
	d.SetCompanionBrain(func() (CompanionBrainInfo, error) { return CompanionBrainInfo{ReplyID: "b", Ready: true}, nil })
	token, err := d.lanToken()
	if err != nil {
		t.Fatal(err)
	}
	call := func(peer, host string, mutate func(*http.Request)) int {
		req := httptest.NewRequest(http.MethodGet, "http://"+host+companionBrainRoute, nil)
		req.RemoteAddr, req.Host = peer, host
		if mutate != nil {
			mutate(req)
		}
		w := httptest.NewRecorder()
		d.handleCompanionBrain(w, req)
		return w.Code
	}
	withToken := func(r *http.Request) { r.AddCookie(&http.Cookie{Name: lanTokenCookie, Value: token}) }

	if got := call("192.0.2.8:1", "192.0.2.1:43210", withToken); got != http.StatusForbidden {
		t.Fatalf("LAN token without LAN mode = %d, want 403", got)
	}
	d.lan = true
	if got := call("192.0.2.8:1", "192.0.2.1:43210", withToken); got != http.StatusOK {
		t.Fatalf("LAN token in LAN mode = %d, want 200", got)
	}
	cases := map[string]struct {
		peer, host string
		mutate     func(*http.Request)
	}{
		"no token":      {"192.0.2.8:1", "192.0.2.1:43210", nil},
		"wrong token":   {"192.0.2.8:1", "192.0.2.1:43210", func(r *http.Request) { r.AddCookie(&http.Cookie{Name: lanTokenCookie, Value: "x"}) }},
		"foreign page":  {"192.0.2.8:1", "192.0.2.1:43210", func(r *http.Request) { withToken(r); r.Header.Set("Origin", "http://evil.example") }},
		"cross-site":    {"192.0.2.8:1", "192.0.2.1:43210", func(r *http.Request) { withToken(r); r.Header.Set("Sec-Fetch-Site", "cross-site") }},
		"local foreign": {"127.0.0.1:1", "127.0.0.1:43210", func(r *http.Request) { r.Header.Set("Origin", "http://evil.example") }},
	}
	for name, c := range cases {
		if got := call(c.peer, c.host, c.mutate); got != http.StatusForbidden {
			t.Fatalf("%s: status = %d, want 403", name, got)
		}
	}
}

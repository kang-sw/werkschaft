package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type routerStreamHost struct {
	stubAgentHost
	mu                                    sync.Mutex
	history                               RouterSnapshot
	snapshots, classified, commits, wakes atomic.Int32
}

func (h *routerStreamHost) RouterRevision(id string) (string, uint64) {
	if id == "boardsession" {
		return "peer", 0
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.history.Generation, h.history.Revision
}

func (h *routerStreamHost) RouterHistory(id string) RouterSnapshot {
	h.snapshots.Add(1)
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.history
	s.Cards = slices.Clone(s.Cards)
	return s
}

func (h *routerStreamHost) SetRouterDismissed(id, gen, card string, dismissed bool) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := &h.history
	if id != "livesession" || gen != s.Generation || len(s.Cards) != 1 || s.Cards[0].ID != card {
		return false
	}
	s.Cards[0].Dismissed = dismissed
	s.Revision++
	return true
}

func (h *routerStreamHost) ClassifyPageInput(context.Context, string, wsinbox.Entry) PageRoute {
	h.classified.Add(1)
	return nil
}

func (h *routerStreamHost) PageInput(_ string, write func() bool) error {
	if write() {
		h.commits.Add(1)
	}
	return nil
}

func (h *routerStreamHost) InboxChanged(string) { h.wakes.Add(1) }

func routerStreamFixture(t *testing.T, host AgentHost, lan bool) *pageFixture {
	t.Helper()
	f := startPageFixture(t, func(o *DaemonOptions) { o.Agents, o.LAN = host, lan })
	for _, id := range []string{"livesession", "boardsession"} {
		reg, err := ReadRegistration(f.dir, id)
		if err != nil {
			t.Fatal(err)
		}
		reg.Hosted = true
		if err := WriteRegistration(f.dir, reg); err != nil {
			t.Fatal(err)
		}
	}
	f.d.Index().Refresh()
	wstestutil.Wait(t, "both hosted registrations", func() (bool, string) {
		a, _ := f.d.Index().Session("livesession")
		b, _ := f.d.Index().Session("boardsession")
		return a.Hosted && b.Hosted, fmt.Sprintf("hosted=%v,%v", a.Hosted, b.Hosted)
	})
	return f
}

// A named later event is a causal barrier for checks that a stream received
// no intervening router event. Never drain on a wall-clock quiet interval.
func routerStreamUntil(t *testing.T, events <-chan sseEvent, name string) string {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	for {
		select {
		case <-ctx.Done():
			t.Fatalf("waiting for %s: %v", name, ctx.Err())
		case ev, ok := <-events:
			if !ok || strings.Contains(ev.data, "private-card") {
				t.Fatalf("stream closed or disclosed private history before %s: %s", name, ev.name)
			}
			if ev.name == "router" {
				var data map[string]string
				if name != "router" || json.Unmarshal([]byte(ev.data), &data) != nil || len(data) != 1 || data["rev"] == "" {
					t.Fatalf("unexpected router payload waiting for %s: %s", name, ev.data)
				}
				return data["rev"]
			}
			if ev.name == name {
				return ev.data
			}
		}
	}
}

func TestRouterHistoryStreams(t *testing.T) {
	h := &routerStreamHost{history: RouterSnapshot{Generation: "first", Revision: 1, Cards: []RouterCard{
		{ID: "20261217T000000.000000000Z-00000001", Query: "private-card query", Answer: "private-card answer", Status: "done"},
	}}}
	f := routerStreamFixture(t, h, true)
	const path = "/s/livesession/events?frame=1&rowresume=entries"
	const history = "/s/livesession/router"
	sse := openSSE(t, f.base+path)
	ws := openWS(t, f.base, path, f.base, true)
	peer := openSSE(t, f.base+"/s/boardsession/events?frame=1")
	token, err := f.d.lanToken()
	if err != nil {
		t.Fatal(err)
	}
	lan := openSSEWith(t, &http.Client{Transport: &http.Transport{}}, f.base+path, func(r *http.Request) {
		r.Host = "192.0.2.20:43210"
		r.AddCookie(&http.Cookie{Name: lanTokenCookie, Value: token})
	})
	routerStreamUntil(t, lan, "resumed")
	rev := routerStreamUntil(t, sse, "router")
	if routerStreamUntil(t, ws.events, "router") != rev || routerStreamUntil(t, peer, "router") == rev || h.snapshots.Load() != 0 {
		t.Fatal("connect needs matching transport revisions, a distinct peer revision and no history copies")
	}

	read := func(wantGen string, wantCount int, dismissed bool) {
		t.Helper()
		res := composerGet(f.d, history)
		var got RouterSnapshot
		if res.Code != http.StatusOK || res.Header().Get("Cache-Control") != "no-store" ||
			json.Unmarshal(res.Body.Bytes(), &got) != nil || got.Generation != wantGen || len(got.Cards) != wantCount ||
			(wantCount != 0 && (got.Cards[0].Dismissed != dismissed || got.Cards[0].Answer != "private-card answer")) {
			t.Fatalf("history: %d %s", res.Code, res.Body)
		}
	}
	read("first", 1, false)
	for _, dismissed := range []bool{true, false} {
		body := fmt.Sprintf(`{"generation":"first","id":"20261217T000000.000000000Z-00000001","dismissed":%t}`, dismissed)
		res := composerHTTP(f.d, http.MethodPost, history, body, "http://127.0.0.1", "127.0.0.1:1234", nil)
		var updated RouterSnapshot
		if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &updated) != nil || len(updated.Cards) != 1 || updated.Cards[0].Dismissed != dismissed {
			t.Fatalf("mutation: %d %s", res.Code, res.Body)
		}
		next := routerStreamUntil(t, sse, "router")
		if next == rev || routerStreamUntil(t, ws.events, "router") != next {
			t.Fatal("mutation did not advance both streams")
		}
		rev = next
		read("first", 1, dismissed)
		if dismissed {
			_ = ws.conn.Close()
			ws = openWS(t, f.base, path, f.base, true)
			if routerStreamUntil(t, ws.events, "router") != rev {
				t.Fatal("reconnect lost dismissed revision")
			}
		}
	}
	// The revision number alone cannot distinguish a replacement Lead.
	h.mu.Lock()
	h.history = RouterSnapshot{Generation: "second", Revision: h.history.Revision, Cards: []RouterCard{}}
	h.mu.Unlock()
	f.d.RouterChanged("livesession")
	next := routerStreamUntil(t, sse, "router")
	if next == rev || routerStreamUntil(t, ws.events, "router") != next {
		t.Fatal("generation change lost at matching revision")
	}
	read("second", 0, false)
	// Another pass observes any router event sent after the first exec
	// revision in the same batch, even if the two changes coalesced.
	for range 2 {
		f.d.ExecJobsChanged()
		routerStreamUntil(t, peer, "execjobs")
		routerStreamUntil(t, lan, "execjobs")
	}
	// Four snapshot GETs and the two POST responses are the only copies.
	if h.snapshots.Load() != 6 || h.wakes.Load() != 0 {
		t.Fatalf("history copies=%d inbox wakes=%d", h.snapshots.Load(), h.wakes.Load())
	}
}

func TestRouterLegacyDelivery(t *testing.T) {
	for _, version := range []string{"legacy page", "unsupported host"} {
		t.Run(version, func(t *testing.T) {
			h := &routerStreamHost{}
			var host AgentHost = h
			var header map[string]string
			if version == "unsupported host" {
				// A host without either router interface ignores the new header.
				host = struct {
					AgentHost
					AgentPageInputHost
				}{h, h}
				header = map[string]string{"X-WS-Router": "1"}
			}
			f := routerStreamFixture(t, host, false)
			body := `{"text":"Where is the index?"}`
			body += strings.Repeat(" ", inboxBodyLimit-len(body))
			res := composerHTTP(f.d, http.MethodPost, "/s/livesession/message", body, "http://127.0.0.1", "127.0.0.1:1234", header)
			var ack map[string]any
			held := f.held(t)
			if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &ack) != nil || ack["routed"] != nil ||
				len(held) != 1 || ack["id"] != held[0].ID() || inboxBody(t, held[0].Entry) != "Where is the index?" ||
				h.classified.Load() != 0 || h.commits.Load() != 1 || h.wakes.Load() != 1 {
				t.Fatalf("legacy delivery: %d %s held=%d classified=%d commits=%d wakes=%d", res.Code, res.Body, len(held), h.classified.Load(), h.commits.Load(), h.wakes.Load())
			}
		})
	}
}

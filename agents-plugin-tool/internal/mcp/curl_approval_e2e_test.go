package mcp

import (
	"encoding/json"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wshttpauth"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// These tests ask for, answer and use approvals of ws/curl requests through
// the real tools and the isolated daemon's owner routes.

// The fixture's slots. Each serves the path /<name>/.
const (
	curlApprovalHeld    = "hold"    // shared, delegated; the server answers on release
	curlApprovalShared  = "shared"  // shared, delegated
	curlApprovalGranted = "granted" // explicit, delegated, granted to the lead
	curlApprovalPlain   = "plain"   // shared, not delegated
	curlApprovalSealed  = "sealed"  // explicit, not delegated
)

type curlApprovalE2E struct {
	*curlE2EFixture
	slotted *curlE2EUpstream
	secret  string
	slots   map[string]wshttpauth.Slot
	lead    *curlE2EConn
	ended   map[*curlE2EConn]int // inputs whose turn was ended
}

func newCurlApprovalE2E(t *testing.T) *curlApprovalE2E {
	t.Helper()
	f := &curlApprovalE2E{slotted: newCurlE2EUpstream(t), secret: curlSyntheticSlot(t, "stored"),
		slots: map[string]wshttpauth.Slot{}, ended: map[*curlE2EConn]int{}}
	f.curlE2EFixture = newCurlE2EFixture(t, func(store *wshttpauth.Store) {
		for name, visibility := range map[string]string{
			curlApprovalHeld: wshttpauth.DefaultShared, curlApprovalShared: wshttpauth.DefaultShared, curlApprovalPlain: wshttpauth.DefaultShared,
			curlApprovalGranted: wshttpauth.ExplicitGrant, curlApprovalSealed: wshttpauth.ExplicitGrant,
		} {
			slot, err := store.Save(wshttpauth.Slot{Name: name, TargetURL: f.slotted.URL + "/" + name + "/", AllowHTTPPlaintext: true,
				Visibility: visibility, Method: wshttpauth.Bearer}, wshttpauth.Material{Value: wscred.NewSecret(f.secret)})
			if err != nil {
				t.Fatal(err)
			}
			f.slots[name] = slot
		}
	})
	f.lead = f.join(f.fullLead(t))
	for _, name := range []string{curlApprovalHeld, curlApprovalShared, curlApprovalGranted} {
		f.delegate(t, f.slots[name].ID, true)
	}
	f.grant(t, f.slots[curlApprovalGranted].ID)
	return f
}

// join registers a connection whose first turn has ended.
func (f *curlApprovalE2E) join(c *curlE2EConn) *curlE2EConn {
	f.ended[c] = 1
	return c
}

func (f *curlApprovalE2E) writer(t *testing.T) *curlE2EConn {
	t.Helper()
	return f.join(f.child(t, f.lead, wsagent.PermissionFull))
}

func (f *curlApprovalE2E) grant(t *testing.T, ids ...string) {
	t.Helper()
	if _, err := f.runner.SetCurlSlotGrants(f.lead.id, ids); err != nil {
		t.Fatal(err)
	}
}

func (f *curlApprovalE2E) delegate(t *testing.T, slotID string, on bool) {
	t.Helper()
	f.owner(t, http.MethodPost, "delegation", map[string]any{"slot_id": slotID, "delegable": on,
		"nonce": f.nonce(t, "delegation-nonce", map[string]any{"slot_id": slotID})}, nil)
}

// queue returns the approvals waiting for the owner, and the raw view.
func (f *curlApprovalE2E) queue(t *testing.T) (map[string]wsdashboard.ApprovalCard, string) {
	t.Helper()
	var view struct{ Approvals []wsdashboard.ApprovalCard }
	text := f.owner(t, http.MethodGet, "requests", nil, &view)
	cards := map[string]wsdashboard.ApprovalCard{}
	for _, card := range view.Approvals {
		cards[card.ID] = card
	}
	return cards, text
}

func (f *curlApprovalE2E) ownerDecides(t *testing.T, c *curlE2EConn, id string, approve bool) {
	t.Helper()
	f.owner(t, http.MethodPost, "decide", map[string]any{"approval_id": id, "approve": approve,
		"nonce": f.nonce(t, "approval-nonce", map[string]any{"approval_id": id})}, nil)
	f.toldState(t, c, id, map[bool]string{true: "approved", false: "denied"}[approve])
}

func (f *curlApprovalE2E) leadDecides(t *testing.T, via string, c *curlE2EConn, id string, approve bool) {
	t.Helper()
	var got agentApprovalResult
	curlE2EDecode(t, f.lead.invoke(via, agentDecideApprovalTool, map[string]any{"approval_id": id, "approve": approve}), &got)
	want := agentApprovalResult{ApprovalID: id, Status: map[bool]string{true: "approved", false: "denied"}[approve]}
	if got != want {
		t.Fatalf("answer: %+v, want %+v", got, want)
	}
	f.toldState(t, c, id, want.Status)
}

// told waits until c received an input with all parts and returns it. It ends
// every turn that an input starts, for all connections: an input queued behind
// another one arrives only then, and an unread one would block its sender.
func (f *curlApprovalE2E) told(t *testing.T, c *curlE2EConn, parts ...string) (got string) {
	t.Helper()
	wstestutil.Wait(t, "input with "+strings.Join(parts, ", "), func() (bool, string) {
		for conn, ended := range f.ended {
			for len(conn.proc.inputSent) > 0 {
				<-conn.proc.inputSent
			}
			if n := len(conn.proc.sent()); n > ended {
				f.ended[conn] = n
				conn.proc.reply("done")
			}
		}
		sent := c.proc.sent()
		i := slices.IndexFunc(sent, func(text string) bool {
			return !slices.ContainsFunc(parts, func(part string) bool { return !strings.Contains(text, part) })
		})
		if i >= 0 {
			got = sent[i]
		}
		return i >= 0, strings.Join(sent, "\n")
	})
	return got
}

func (f *curlApprovalE2E) toldState(t *testing.T, c *curlE2EConn, id, state string) string {
	t.Helper()
	return f.told(t, c, "[ws approval]", id, `"state":"`+state+`"`)
}

// pending sends a request that must wait for an approval, and returns its ID
// once the approver was asked. The answer may hold nothing but that.
func (f *curlApprovalE2E) pending(t *testing.T, c *curlE2EConn, via string, args map[string]any, owner bool) string {
	t.Helper()
	sent := f.slotted.total()
	got := c.ok(t, via, curlTool, args)
	if got.State != wsagent.CurlJobPending || got.ApprovalID == "" || got.JobID != "" || got.Status != 0 || got.Body != "" || got.Error != "" {
		t.Fatalf("%v: %+v", args, got)
	}
	if n := f.slotted.total(); n != sent {
		t.Fatalf("%v: a pending request was sent", args)
	}
	cards, _ := f.queue(t)
	if _, queued := cards[got.ApprovalID]; queued != owner {
		t.Fatalf("%v: waits for the owner = %v, want %v", args, queued, owner)
	}
	if !owner {
		f.told(t, f.lead, "[ws approval request "+got.ApprovalID+"]")
	}
	return got.ApprovalID
}

// injected requires that path was reached n times, the last time with the
// stored credential.
func (f *curlApprovalE2E) injected(t *testing.T, path string, n int) {
	t.Helper()
	f.slotted.mu.Lock()
	hits, auth := f.slotted.hits[path], f.slotted.auth[path]
	f.slotted.mu.Unlock()
	if hits != n || n > 0 && auth != "Bearer "+f.secret {
		t.Fatalf("%s: sent %d times (credential %v), want %d", path, hits, auth == "Bearer "+f.secret, n)
	}
}

func curlApprovalArgs(base map[string]any, more ...map[string]any) map[string]any {
	args := maps.Clone(base)
	for _, m := range more {
		maps.Copy(args, m)
	}
	return args
}

// However the caller waits, an unapproved request has no job, and the approved
// repeat runs as any other request does: it detaches when its window ends.
func TestCurlApprovalWaitModes(t *testing.T) {
	f := newCurlApprovalE2E(t)
	modes := []struct {
		name   string
		args   map[string]any
		window time.Duration // 0: detaches at once
	}{
		{"default", nil, curlDefaultWait},
		{"wait", map[string]any{"wait_sec": 3}, 3 * time.Second},
		{"zero wait", map[string]any{"wait_sec": 0}, 0},
		{"async", map[string]any{"async": true}, 0},
	}
	curlE2EBothPaths(t, func(t *testing.T, via string) {
		child := f.writer(t)
		for i, mode := range modes {
			t.Run(mode.name, func(t *testing.T) {
				path := "/hold/" + via + "-" + string(rune('a'+i))
				args := curlApprovalArgs(map[string]any{"url": f.slotted.URL + path}, mode.args)
				before := len(child.ok(t, via, curlListTool, nil).Jobs)
				id := f.pending(t, child, via, args, false)
				if again := f.pending(t, child, via, args, false); again != id {
					t.Fatalf("the repeat opened %s beside %s", again, id)
				}
				if jobs := child.ok(t, via, curlListTool, nil).Jobs; len(jobs) != before {
					t.Fatalf("a pending request left a job: %+v", jobs)
				}
				f.leadDecides(t, via, child, id, true)

				call := child.begin(via, curlTool, args)
				f.slotted.wait(t, "approved request", f.slotted.arrived, path)
				if mode.window > 0 {
					f.clock.fire(t, mode.window)
				}
				var res curlE2EResult
				curlE2EDecode(t, receiveMCPResearch(t, "detached answer", call), &res)
				job := curlE2ERunning(t, res)
				f.slotted.releases <- struct{}{}
				f.told(t, child, "[ws curl]", job)
				if got := child.ok(t, via, curlResultTool, map[string]any{"curl_job_id": job}); got.State != wsagent.CurlJobCompleted || got.Status != 201 || got.Body != f.slotted.body() {
					t.Fatalf("result: %+v", got)
				}
				f.injected(t, path, 1)
				if _, result := f.audit.pair(t, job); result.Meta["ok"] != true || result.Meta["path"] != path {
					t.Fatalf("audit: %+v", result.Meta)
				}

				next := f.pending(t, child, via, args, false)
				if next == id {
					t.Fatal("an approval was used twice")
				}
				f.leadDecides(t, via, child, next, false)
				f.injected(t, path, 1)
			})
		}
	})
	curlE2ENoLeak(t, "audit", curlE2EJSON(t, f.audit.all()), f.secret)
}

// A slot that is not delegated never reaches the lead, not even one it may use
// itself. The owner's queue shows the facts, and the owner's answer is final.
func TestCurlApprovalOwnerQueue(t *testing.T) {
	f := newCurlApprovalE2E(t)
	f.grant(t, f.slots[curlApprovalGranted].ID, f.slots[curlApprovalSealed].ID)
	query, header, body := curlSyntheticSlot(t, "query"), curlSyntheticSlot(t, "header"), curlSyntheticSlot(t, "body")
	curlE2EBothPaths(t, func(t *testing.T, via string) {
		child := f.writer(t)
		for _, name := range []string{curlApprovalPlain, curlApprovalSealed} {
			t.Run(name, func(t *testing.T) {
				slot, path := f.slots[name], "/"+name+"/"+via
				args := map[string]any{"url": f.slotted.URL + path + "?q=" + query, "method": "POST", "body": body, "headers": map[string]any{"X-Caller": header}}
				id := f.pending(t, child, via, args, true)
				cards, view := f.queue(t)
				curlE2ENoLeak(t, "owner queue", view, query, header, body, f.secret)
				card := cards[id]
				var facts wsdashboard.CurlApprovalFacts
				if err := json.Unmarshal(card.Facts, &facts); err != nil {
					t.Fatal(err)
				}
				if facts.Generation == 0 {
					t.Fatalf("no slot generation: %+v", facts)
				}
				want := wsdashboard.CurlApprovalFacts{SlotID: slot.ID, SlotName: name, Generation: facts.Generation, Method: "POST",
					Target: f.slotted.URL + path, HasQuery: true, HasHeaders: true, BodyBytes: int64(len(body))}
				if facts != want || card.Requester != child.id || card.Kind != "curl" || card.Scope != slot.ID || card.Digest == "" {
					t.Fatalf("card %+v with facts %+v, want %+v", card, facts, want)
				}
				f.lead.refused(t, via, agentDecideApprovalTool, map[string]any{"approval_id": id, "approve": true}, "not open for you")

				f.ownerDecides(t, child, id, true)
				if got := child.ok(t, via, curlTool, args); got.State != wsagent.CurlJobCompleted || got.Status != 200 || got.ApprovalID != "" {
					t.Fatalf("approved repeat: %+v", got)
				}
				f.injected(t, path, 1)

				denied := f.pending(t, child, via, args, true)
				f.ownerDecides(t, child, denied, false)
				fresh := f.pending(t, child, via, args, true)
				if denied == id || fresh == id || fresh == denied {
					t.Fatalf("approval IDs repeat: %s, %s, %s", id, denied, fresh)
				}
				f.injected(t, path, 1)
				for _, text := range f.lead.proc.sent() {
					curlE2ENoLeak(t, "lead input", text, "[ws approval request "+id, "[ws approval request "+denied, "[ws approval request "+fresh)
				}
			})
		}
	})
}

// A linked slot asks for approvals like any explicit one: the lead decides only
// once the owner both delegated the slot and granted it to the lead.
func TestCurlApprovalLinkedProviderSlot(t *testing.T) {
	f := newCurlApprovalE2E(t)
	slot := f.linkOpenRouter(t)
	curlE2EBothPaths(t, func(t *testing.T, via string) {
		f.grant(t)
		f.delegate(t, slot.ID, false)
		child := f.writer(t)
		for _, args := range curlE2EOpenRouterForms() {
			id := f.pending(t, child, via, args, true)
			if cards, _ := f.queue(t); cards[id].Scope != slot.ID {
				t.Fatalf("card: %+v", cards[id])
			}
			f.ownerDecides(t, child, id, false)
		}
		args := curlE2EOpenRouterForms()[0]
		f.delegate(t, slot.ID, true)
		f.ownerDecides(t, child, f.pending(t, child, via, args, true), false)
		f.grant(t, slot.ID)
		f.leadDecides(t, via, child, f.pending(t, child, via, args, false), false)
	})
}

// An approval covers one exact request. A different one asks again and leaves
// the approval usable, also for a multipart body with its new boundary. What
// the request carried is shown to nobody.
func TestCurlApprovalExactRequest(t *testing.T) {
	f := newCurlApprovalE2E(t)
	query, header, field, content := curlSyntheticSlot(t, "query"), curlSyntheticSlot(t, "header"), curlSyntheticSlot(t, "field"), curlSyntheticSlot(t, "content")
	curlE2EBothPaths(t, func(t *testing.T, via string) {
		child := f.writer(t)
		file := filepath.Join(f.root, "upload-"+via+".txt")
		write := func(text string) {
			t.Helper()
			if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		write(content)
		path := "/shared/exact-" + via
		target := f.slotted.URL + path
		args := map[string]any{"url": target + "?q=" + query, "method": "POST", "headers": map[string]any{"X-Caller": header},
			"body": map[string]any{"note": field}, "files": []any{map[string]any{"path": file, "as": "multipart", "field": "upload"}}}
		resp := child.invoke(via, curlTool, args)
		var first curlE2EResult
		curlE2EDecode(t, resp, &first)
		id := f.pending(t, child, via, args, false)
		if id != first.ApprovalID {
			t.Fatalf("the same multipart request opened %s beside %s", id, first.ApprovalID)
		}
		f.leadDecides(t, via, child, id, true)

		ids := map[string]bool{id: true}
		differs := func(name string, change map[string]any) {
			t.Helper()
			got := f.pending(t, child, via, curlApprovalArgs(args, change), false)
			if ids[got] {
				t.Fatalf("a different %s joined approval %s", name, got)
			}
			ids[got] = true
		}
		differs("method", map[string]any{"method": "PUT"})
		differs("path", map[string]any{"url": target + "x?q=" + query})
		differs("query", map[string]any{"url": target + "?q=" + query + "x"})
		differs("header", map[string]any{"headers": map[string]any{"X-Caller": header + "x"}})
		differs("body", map[string]any{"body": map[string]any{"note": field + "x"}})
		write(content + "x")
		differs("file", nil)
		write(content)
		f.injected(t, path, 0)

		if got := child.ok(t, via, curlTool, args); got.State != wsagent.CurlJobCompleted || got.Status != 200 {
			t.Fatalf("approved repeat: %+v", got)
		}
		f.injected(t, path, 1)

		secrets := []string{query, header, field, content, f.secret}
		curlE2ENoLeak(t, "pending answer", doResponseText(resp), secrets...)
		for _, c := range []*curlE2EConn{f.lead, child} {
			curlE2ENoLeak(t, "inputs", strings.Join(c.proc.sent(), "\n"), secrets...)
			curlE2ENoLeak(t, "debug ring", curlE2EJSON(t, c.s.debug.recent(maxDebugEvents)), secrets...)
		}
		curlE2ENoLeak(t, "audit", curlE2EJSON(t, f.audit.all()), secrets...)
	})
}

// An approval of a raw upload covers one range, even when another range holds
// the same bytes. A refused upload asks for nothing, and only sizes are shown.
func TestCurlApprovalRawRanges(t *testing.T) {
	f := newCurlApprovalE2E(t)
	block := curlSyntheticSlot(t, "block")
	n := len(block)
	file := filepath.Join(f.root, "chunks.bin")
	if err := os.WriteFile(file, []byte(block+block), 0o600); err != nil {
		t.Fatal(err)
	}
	curlE2EBothPaths(t, func(t *testing.T, via string) {
		child := f.writer(t)
		path := "/" + curlApprovalPlain + "/raw-" + via
		upload := func(entry map[string]any, more ...map[string]any) map[string]any {
			item := curlApprovalArgs(map[string]any{"path": file, "as": "raw", "mime": "video/mp4"}, entry)
			return curlApprovalArgs(map[string]any{"url": f.slotted.URL + path, "method": "PUT", "files": []any{item}}, more...)
		}
		before, _ := f.queue(t)
		for _, args := range []map[string]any{
			upload(map[string]any{"offset": 2*n + 1}),
			upload(map[string]any{"offset": n, "length": n + 1}),
			upload(map[string]any{"offset": -1}),
			upload(map[string]any{"field": ""}),
			upload(map[string]any{"as": "multipart", "field": "upload", "offset": 0}),
			upload(nil, map[string]any{"body": ""}),
			upload(nil, map[string]any{"headers": map[string]any{"Content-Length": "1"}}),
		} {
			text := child.refused(t, via, curlTool, args, "")
			curlE2ENoLeak(t, "refusal", text, "approval_id", block)
			if cards, _ := f.queue(t); !maps.EqualFunc(cards, before, func(a, b wsdashboard.ApprovalCard) bool { return a.ID == b.ID }) {
				t.Fatalf("%v asked for an approval: %+v", args, cards)
			}
		}
		f.injected(t, path, 0)

		// Only the offset differs: no Content-Range may tell the two apart.
		first, second := upload(map[string]any{"offset": 0, "length": n}), upload(map[string]any{"offset": n, "length": n})
		id := f.pending(t, child, via, first, true)
		other := f.pending(t, child, via, second, true)
		if other == id {
			t.Fatal("two ranges share an approval")
		}
		cards, view := f.queue(t)
		for _, card := range []wsdashboard.ApprovalCard{cards[id], cards[other]} {
			var facts wsdashboard.CurlApprovalFacts
			if err := json.Unmarshal(card.Facts, &facts); err != nil {
				t.Fatal(err)
			}
			if facts.FileBytes != int64(n) || facts.BodyBytes != int64(n) {
				t.Fatalf("facts: %+v, want %d bytes", facts, n)
			}
		}
		if cards[id].Digest == cards[other].Digest {
			t.Fatal("two ranges share a digest")
		}

		f.ownerDecides(t, child, id, true)
		if again := f.pending(t, child, via, second, true); again != other {
			t.Fatalf("the unapproved range became %s, was %s", again, other)
		}
		if got := child.ok(t, via, curlTool, first); got.State != wsagent.CurlJobCompleted || got.Status != 200 {
			t.Fatalf("approved repeat: %+v", got)
		}
		f.injected(t, path, 1)
		if got := f.slotted.received(path); got.method != "PUT" || string(got.body) != block || got.length != int64(n) {
			t.Fatalf("received %s of %d bytes: %q", got.method, got.length, got.body)
		}
		if next := f.pending(t, child, via, first, true); next == id || next == other {
			t.Fatal("the used approval was reopened")
		}
		f.injected(t, path, 1)

		curlE2ENoLeak(t, "owner queue", view, block, f.secret)
		curlE2ENoLeak(t, "inputs", strings.Join(child.proc.sent(), "\n"), block, f.secret)
		curlE2ENoLeak(t, "audit", curlE2EJSON(t, f.audit.all()), block, f.secret)
		sent := 0
		for _, ev := range f.audit.curl() {
			if ev.In != "" || ev.Out != "" {
				t.Fatalf("audit row holds content: %+v", ev)
			}
			if ev.Meta["path"] == path && ev.Meta["status"] == 200 {
				if ev.Meta["req_bytes"] != int64(n) {
					t.Fatalf("audit row: %+v", ev.Meta)
				}
				sent++
			}
		}
		if sent != 2 {
			t.Fatalf("%d audit rows of the one sent request, want its call and result", sent)
		}
	})
}

// Whatever an approval relies on ends it when it changes, asked for or already
// given. A repeat starts over with whoever may answer now.
func TestCurlApprovalEndsWithItsBasis(t *testing.T) {
	f := newCurlApprovalE2E(t)
	shared, granted := f.slots[curlApprovalShared].ID, f.slots[curlApprovalGranted].ID
	aliases := 0
	cases := []struct {
		name, slot string
		change     func(t *testing.T)
		restore    func(t *testing.T)
		approved   bool // only an answered request ends; an open one moves on
		owner      bool // who is asked next
	}{
		{name: "setting off", slot: curlApprovalShared, owner: true,
			change:  func(t *testing.T) { f.delegate(t, shared, false) },
			restore: func(t *testing.T) { f.delegate(t, shared, true) }},
		{name: "setting off and on", slot: curlApprovalShared,
			change: func(t *testing.T) { f.delegate(t, shared, false); f.delegate(t, shared, true) }},
		{name: "slot edited", slot: curlApprovalShared, change: func(t *testing.T) {
			aliases++
			slot := f.slots[curlApprovalShared]
			slot.Alias = "alias" + string(rune('a'+aliases))
			f.owner(t, http.MethodPost, "save", map[string]any{"slot_id": shared, "profile": slot, "keep_secret": true,
				"nonce": f.nonce(t, "registrations", map[string]any{"slot_id": shared})}, nil)
		}},
		{name: "grant withdrawn", slot: curlApprovalGranted, approved: true, owner: true,
			change:  func(t *testing.T) { f.grant(t) },
			restore: func(t *testing.T) { f.grant(t, granted) }},
	}
	curlE2EBothPaths(t, func(t *testing.T, via string) {
		for i, tc := range cases {
			for _, approve := range []bool{false, true} {
				if tc.approved && !approve {
					continue
				}
				t.Run(tc.name+map[bool]string{false: " while open", true: " after approval"}[approve], func(t *testing.T) {
					child := f.writer(t)
					path := "/" + tc.slot + "/" + via + "-" + string(rune('a'+i))
					args := map[string]any{"url": f.slotted.URL + path}
					id := f.pending(t, child, via, args, false)
					if approve {
						f.leadDecides(t, via, child, id, true)
					}
					tc.change(t)
					f.toldState(t, child, id, "denied")
					f.lead.refused(t, via, agentDecideApprovalTool, map[string]any{"approval_id": id, "approve": true}, "not open for you")
					if next := f.pending(t, child, via, args, tc.owner); next == id {
						t.Fatal("the ended approval was reopened")
					}
					f.injected(t, path, 0)
					if tc.restore != nil {
						tc.restore(t)
					}
					delete(f.ended, child)
					if _, err := f.runner.CloseConversation(child.id); err != nil {
						t.Fatal(err)
					}
				})
			}
		}
	})
}

// A lead that loses its grant before it answers can no longer do so: the open
// request moves to the owner under the same ID.
func TestCurlApprovalOpenRequestFollowsLostGrant(t *testing.T) {
	f := newCurlApprovalE2E(t)
	curlE2EBothPaths(t, func(t *testing.T, via string) {
		f.grant(t, f.slots[curlApprovalGranted].ID)
		child := f.writer(t)
		path := "/granted/moved-" + via
		args := map[string]any{"url": f.slotted.URL + path}
		id := f.pending(t, child, via, args, false)
		f.grant(t)
		f.lead.refused(t, via, agentDecideApprovalTool, map[string]any{"approval_id": id, "approve": true}, "not open for you")
		if again := f.pending(t, child, via, args, true); again != id {
			t.Fatalf("the moved request became %s, was %s", again, id)
		}
		f.ownerDecides(t, child, id, true)
		if got := child.ok(t, via, curlTool, args); got.Status != 200 {
			t.Fatalf("approved repeat: %+v", got)
		}
		f.injected(t, path, 1)
	})
}

// Turning delegation off reaches a request that is already on the wire: it is
// ended and its response withheld.
func TestCurlApprovalRevokedInFlight(t *testing.T) {
	f := newCurlApprovalE2E(t)
	held := f.slots[curlApprovalHeld].ID
	curlE2EBothPaths(t, func(t *testing.T, via string) {
		f.delegate(t, held, true)
		child := f.writer(t)
		path := "/hold/revoked-" + via
		args := map[string]any{"url": f.slotted.URL + path, "async": true}
		f.leadDecides(t, via, child, f.pending(t, child, via, args, false), true)
		job := curlE2ERunning(t, child.ok(t, via, curlTool, args))
		f.slotted.wait(t, "approved request", f.slotted.arrived, path)
		f.delegate(t, held, false)
		f.clock.fire(t, curlE2EWatchTick)
		f.slotted.wait(t, "request abandoned", f.slotted.left, path)
		f.told(t, child, "[ws curl]", job)
		if got := child.ok(t, via, curlResultTool, map[string]any{"curl_job_id": job}); got.State != wsagent.CurlJobFailed || got.Status != 0 || got.Body != "" {
			t.Fatalf("result: %+v", got)
		}
		f.pending(t, child, via, args, true)
		f.injected(t, path, 1)
	})
}

// A read-only subagent can neither ask nor use what it was given while it could
// still write, and a deleted slot leaves nothing to ask for.
func TestCurlApprovalNeedsWritableChildAndSlot(t *testing.T) {
	f := newCurlApprovalE2E(t)
	curlE2EBothPaths(t, func(t *testing.T, via string) {
		reader := f.join(f.child(t, f.lead, wsagent.PermissionReadOnly))
		lowered := f.writer(t)
		path := "/shared/lowered-" + via
		args := map[string]any{"url": f.slotted.URL + path}
		text := reader.refused(t, via, curlTool, args, "permission denied")
		curlE2ENoLeak(t, "refusal", text, "approval_id")
		f.leadDecides(t, via, lowered, f.pending(t, lowered, via, args, false), true)
		if _, err := f.runner.SetPermissionLevel(lowered.id, wsagent.PermissionReadOnly); err != nil {
			t.Fatal(err)
		}
		lowered.refused(t, via, curlTool, args, "permission denied")
		f.injected(t, path, 0)
	})
	t.Run("deleted slot", func(t *testing.T) {
		child := f.writer(t)
		slot := f.slots[curlApprovalShared].ID
		args := map[string]any{"url": f.slotted.URL + "/shared/deleted", "slot": slot}
		id := f.pending(t, child, curlE2EDirect, args, false)
		f.leadDecides(t, curlE2EDirect, child, id, true)
		f.owner(t, http.MethodPost, "delete", map[string]any{"slot_id": slot, "nonce": f.nonce(t, "registrations", map[string]any{"slot_id": slot})}, nil)
		f.toldState(t, child, id, "denied")
		for _, via := range []string{curlE2EDirect, curlE2EDo} {
			child.refused(t, via, curlTool, args, "no single stored HTTP auth credential can be chosen")
		}
		f.injected(t, "/shared/deleted", 0)
	})
}

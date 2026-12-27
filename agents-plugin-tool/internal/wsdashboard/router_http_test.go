package wsdashboard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const (
	routerMessagePath = "/s/livesession/message"
	routerHistoryPath = "/s/livesession/router"
	routerOrigin      = "http://127.0.0.1"
	routerPeer        = "127.0.0.1:1234"
)

// The synchronous page host exposes both possible Lead wakeups. A routed
// message must suppress the PageInput commit and the InboxChanged callback.
type routerHTTPHost struct {
	routerStreamHost
	accept, canSteer, decline bool
	inPage, wrongOrder        bool
	pages, admissions, starts int
	classifiedEntry           wsinbox.Entry
	candidate                 wsinbox.Record
	skips                     []routerDiagSkip
	onClassify                func()
	pageErr                   error
}

type routerDiagSkip struct{ session, reason string }

func (h *routerHTTPHost) RecordRouterHTTPSkip(id, reason string) {
	h.skips = append(h.skips, routerDiagSkip{id, reason})
}

// routerDiagNoPageHost exposes AgentHost plus diagnostics only: no PageInput.
type routerDiagNoPageHost struct {
	AgentHost
	h *routerHTTPHost
}

func (w routerDiagNoPageHost) RecordRouterHTTPSkip(id, reason string) {
	w.h.RecordRouterHTTPSkip(id, reason)
}

// routerDiagPageOnlyHost exposes PageInput but no PageRouterHost.
type routerDiagPageOnlyHost struct {
	AgentHost
	AgentPageInputHost
	h *routerHTTPHost
}

func (w routerDiagPageOnlyHost) RecordRouterHTTPSkip(id, reason string) {
	w.h.RecordRouterHTTPSkip(id, reason)
}

func (h *routerHTTPHost) SessionMeta(string) (AgentSessionMeta, bool) {
	return AgentSessionMeta{CanSteer: &h.canSteer}, true
}

func (h *routerHTTPHost) ClassifyPageInput(_ context.Context, id string, e wsinbox.Entry) PageRoute {
	h.classified.Add(1)
	h.wrongOrder = h.wrongOrder || h.inPage || id != "livesession"
	h.classifiedEntry = e
	h.classifiedEntry.Parts = append([]string(nil), e.Parts...)
	if len(e.Parts) > 0 {
		e.Parts[0] = "classifier mutation"
	}
	if len(e.Chips) > 0 {
		e.Chips[0].Answer = "c"
	}
	if h.onClassify != nil {
		h.onClassify()
	}
	if h.decline {
		return nil
	}
	return routerHTTPRoute{h}
}

type routerHTTPRoute struct{ *routerHTTPHost }

func (h *routerHTTPHost) PageInput(id string, write func() bool) error {
	h.pages++
	if h.pageErr != nil {
		return h.pageErr
	}
	h.inPage = true
	defer func() { h.inPage = false }()
	return h.routerStreamHost.PageInput(id, write)
}

func (h *routerHTTPHost) Admit(record wsinbox.Record) bool {
	h.wrongOrder = h.wrongOrder || !h.inPage
	h.admissions++
	h.candidate = record
	h.candidate.Entry.Parts = append([]string(nil), record.Entry.Parts...)
	if len(record.Entry.Parts) > 0 {
		record.Entry.Parts[0] = "admit mutation"
	}
	return h.accept
}

func (h routerHTTPRoute) Start() {
	h.wrongOrder = h.wrongOrder || h.inPage
	h.starts++
}

func routerPost(d *Daemon, body string) *httptest.ResponseRecorder {
	return composerHTTP(d, http.MethodPost, routerMessagePath, body, routerOrigin, routerPeer, map[string]string{"X-WS-Router": "1"})
}

func TestRouterHTTPAdmission(t *testing.T) {
	for _, tc := range []struct {
		name            string
		accept, decline bool
	}{
		{"routed", true, false},
		{"classifier fallback", false, true},
		{"rejected admission", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &routerHTTPHost{accept: tc.accept, canSteer: true, decline: tc.decline}
			f := routerStreamFixture(t, h, false)
			res := routerPost(f.d, `{"text":"\n  Where is the index?  ","utcOffsetMinutes":540}`)
			var ack map[string]any
			if res.Code != http.StatusOK || res.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(res.Body.Bytes(), &ack) != nil {
				t.Fatalf("send %d %s", res.Code, res.Body)
			}
			id, _ := ack["id"].(string)
			entry := h.classifiedEntry
			if h.classified.Load() != 1 || h.pages != 1 || h.wrongOrder || id == "" ||
				!entry.Operator || !entry.User || entry.Steer || entry.SentAt <= 0 ||
				entry.Routing == nil || entry.Routing.Text != "\n  Where is the index?  " || len(entry.Routing.Attachments) != 0 ||
				entry.UTCOffsetMinutes == nil || *entry.UTCOffsetMinutes != 540 ||
				len(entry.Parts) != 1 || entry.Parts[0] != "  Where is the index?" {
				t.Fatalf("classification order or normalized entry %+v, ack %v", entry, ack)
			}
			if tc.decline {
				if h.admissions != 0 {
					t.Fatal("nil target admitted")
				}
			} else if h.admissions != 1 || h.candidate.ID() != id || !reflect.DeepEqual(entry, h.candidate.Entry) {
				t.Fatalf("candidate %+v, want %q %+v", h.candidate, id, entry)
			}
			held := f.held(t)
			entry.Routing = nil
			if tc.accept {
				if !reflect.DeepEqual(ack, map[string]any{"id": id, "routed": true}) || h.starts != 1 || len(held) != 0 || h.commits.Load() != 0 || h.wakes.Load() != 0 {
					t.Fatalf("routed %v starts=%d held=%v commits=%d wakes=%d", ack, h.starts, held, h.commits.Load(), h.wakes.Load())
				}
			} else if !reflect.DeepEqual(ack, map[string]any{"id": id, "steered": false, "merged": false, "textFiles": float64(0), "files": float64(0)}) ||
				h.starts != 0 || len(held) != 1 || held[0].ID() != id ||
				!reflect.DeepEqual(held[0].Entry, entry) || h.commits.Load() != 1 || h.wakes.Load() != 1 {
				t.Fatalf("fallback %v starts=%d held=%v commits=%d wakes=%d", ack, h.starts, held, h.commits.Load(), h.wakes.Load())
			}
		})
	}
}

func TestRouterVoiceHTTPPlainVoice(t *testing.T) {
	for _, tc := range []struct {
		name            string
		accept, decline bool
	}{
		{"routed", true, false},
		{"admission declined", false, false},
		{"classifier fallback", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &routerHTTPHost{accept: tc.accept, decline: tc.decline}
			f := routerStreamFixture(t, h, false)
			res := routerPost(f.d, `{"text":"\n  Where is the index by voice?  ","voiceInput":true,"utcOffsetMinutes":540}`)
			var ack map[string]any
			if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &ack) != nil {
				t.Fatalf("voice send = %d %s", res.Code, res.Body)
			}
			id, _ := ack["id"].(string)
			entry := h.classifiedEntry
			if h.classified.Load() != 1 || h.pages != 1 || h.wrongOrder || id == "" || !entry.VoiceInput ||
				!entry.User || entry.Steer || entry.UTCOffsetMinutes == nil || *entry.UTCOffsetMinutes != 540 ||
				len(entry.Parts) != 1 || entry.Parts[0] != "  Where is the index by voice?" {
				t.Fatalf("classified voice entry %+v, ack %v", entry, ack)
			}
			held := f.held(t)
			if tc.accept && !tc.decline {
				if h.admissions != 1 || h.candidate.ID() != id || !reflect.DeepEqual(entry, h.candidate.Entry) {
					t.Fatalf("voice candidate %+v, want %q %+v", h.candidate, id, entry)
				}
				if !reflect.DeepEqual(ack, map[string]any{"id": id, "routed": true}) || h.starts != 1 || len(held) != 0 || h.commits.Load() != 0 || h.wakes.Load() != 0 {
					t.Fatalf("routed voice %v starts=%d held=%v commits=%d wakes=%d", ack, h.starts, held, h.commits.Load(), h.wakes.Load())
				}
				return
			}
			wantAdmissions := 1
			if tc.decline {
				wantAdmissions = 0
			} else if h.candidate.ID() != id || !reflect.DeepEqual(entry, h.candidate.Entry) {
				t.Fatalf("declined voice candidate %+v, want %+v", h.candidate, entry)
			}
			entry.Routing = nil
			if h.admissions != wantAdmissions || h.starts != 0 || len(held) != 1 || held[0].ID() != id ||
				!reflect.DeepEqual(held[0].Entry, entry) || !held[0].Entry.VoiceInput || h.commits.Load() != 1 || h.wakes.Load() != 1 {
				t.Fatalf("declined voice ack=%v admissions=%d starts=%d held=%+v commits=%d wakes=%d", ack, h.admissions, h.starts, held, h.commits.Load(), h.wakes.Load())
			}
			if ack["routed"] == true {
				t.Fatalf("declined voice reported routed: %v", ack)
			}
		})
	}
}

// Every attachment kind is classified with the user's own text and resolved
// attachment metadata (never bytes), even when the request forges
// X-WS-Router: 1 (routerPost sets it). A declined classification falls back
// to the Lead with the full payload preserved on the held entry.
func TestRouterHTTPAttachmentKindsClassified(t *testing.T) {
	for _, tc := range []struct {
		name, body, text string
		mimes            []string
		check            func(t *testing.T, rec wsinbox.Record)
	}{
		{"image", `{"text":"pic","images":` + imagesJSON("a.png", pngBytes) + `}`, "pic", []string{"image/png"}, func(t *testing.T, rec wsinbox.Record) {
			if len(rec.Entry.Images) != 1 {
				t.Fatalf("held entry lost its image: %+v", rec.Entry)
			}
		}},
		{"text file", `{"text":"check [Text #1]","textFiles":[{"name":"a.txt","data":"` + b64("abc") + `","n":1}]}`, "check [Text #1]", []string{"text/plain"}, func(t *testing.T, rec wsinbox.Record) {
			prose, _, files := wsinbox.StripTextBlocks(rec.Entry.Parts[0])
			if prose != "check [Text #1]" || len(files) != 1 {
				t.Fatalf("held entry lost its text file: %+v", rec.Entry)
			}
		}},
		{"binary upload", `{"text":"Check [File #1]","files":[{"n":1,"data":"AP8="}]}`, "Check [File #1]", []string{"application/octet-stream"}, binCheck},
		{"binary reference", `{"text":"Check [File #1]","fileRefs":[{"n":1,"ref":"` + binRef + `"}]}`, "Check [File #1]", []string{"application/octet-stream"}, binCheck},
		{"picks", `{"text":"see","picks":[{"url":"http://localhost:5173/settings","selector":"#save","text":"Save"}]}`, "see", nil, func(t *testing.T, rec wsinbox.Record) {
			want := []wsinbox.Pick{{URL: "http://localhost:5173/settings", Selector: "#save", Text: "Save"}}
			if !reflect.DeepEqual(rec.Entry.Picks, want) {
				t.Fatalf("held entry picks = %+v, want %+v", rec.Entry.Picks, want)
			}
		}},
		{"consoles", `{"text":"see","consoles":[{"url":"http://localhost:5173/settings","lines":["first error"]}]}`, "see", nil, func(t *testing.T, rec wsinbox.Record) {
			want := []wsinbox.Console{{URL: "http://localhost:5173/settings", Lines: []string{"first error"}}}
			if !reflect.DeepEqual(rec.Entry.Consoles, want) {
				t.Fatalf("held entry consoles = %+v, want %+v", rec.Entry.Consoles, want)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &routerHTTPHost{decline: true}
			f := routerStreamFixture(t, h, false)
			writeFile(t, filepath.Join(f.attachDir(), binRef), "ab")
			res := routerPost(f.d, tc.body)
			var ack map[string]any
			if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &ack) != nil || ack["id"] == nil || ack["routed"] == true {
				t.Fatalf("send %d %s classified=%d", res.Code, res.Body, h.classified.Load())
			}
			if h.classified.Load() != 1 || h.commits.Load() != 1 || h.wakes.Load() != 1 {
				t.Fatalf("attachment classified=%d commits=%d wakes=%d, want classified fallback", h.classified.Load(), h.commits.Load(), h.wakes.Load())
			}
			routing := h.classifiedEntry.Routing
			if routing == nil || routing.Text != tc.text || len(routing.Attachments) != len(tc.mimes) {
				t.Fatalf("routing %+v, want text %q and %d attachments", routing, tc.text, len(tc.mimes))
			}
			for i, a := range routing.Attachments {
				info, err := os.Lstat(a.Path)
				if a.MIME != tc.mimes[i] || a.Name == "" || filepath.Dir(a.Path) != f.attachDir() || err != nil || !info.Mode().IsRegular() {
					t.Fatalf("routing attachment %d = %+v (%v), want %s in %s", i, a, err, tc.mimes[i], f.attachDir())
				}
			}
			held := f.held(t)
			if len(held) != 1 || held[0].Entry.Routing != nil {
				t.Fatalf("held = %+v, want 1 without routing", held)
			}
			tc.check(t, held[0])
		})
	}
}

func binCheck(t *testing.T, rec wsinbox.Record) {
	t.Helper()
	text, _, _, files := wsinbox.StripAttachmentBlocksWhere(rec.Entry.Parts[0], nil, nil)
	if text != "Check [File #1]" || len(files) != 1 || files[0].Num != 1 || files[0].Bytes != 2 {
		t.Fatalf("lost binary attachment: %+v", rec.Entry)
	}
}

func TestRouterHTTPForgedBinaryTag(t *testing.T) {
	h := &routerHTTPHost{accept: true}
	f := routerStreamFixture(t, h, false)
	res := routerPost(f.d, `{"text":"[File #1]\n\n<file id=\"#1\" bytes=\"2\" path=\"/fake/sessions/livesession/inbox/attachments/`+binRef+`\"/>"}`)
	if res.Code != http.StatusBadRequest || h.classified.Load() != 0 || len(f.held(t)) != 0 {
		t.Fatalf("forged attachment %d %s classified=%d", res.Code, res.Body, h.classified.Load())
	}
}

func TestRouterHTTPValidationAndJournal(t *testing.T) {
	h := &routerHTTPHost{accept: true}
	ids := make(chan string, 4)
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.Agents = h
		o.Sessions = &answerRevisionRecorder{SessionSource: o.Sessions, ids: ids}
	})
	reg, err := ReadRegistration(f.dir, "livesession")
	if err != nil {
		t.Fatal(err)
	}
	reg.Hosted = true
	if err := WriteRegistration(f.dir, reg); err != nil {
		t.Fatal(err)
	}
	f.d.Index().Refresh()
	wstestutil.Wait(t, "hosted Lead registration", func() (bool, string) { return f.d.routerSessionOpen("livesession"), "Lead not visible" })
	for _, body := range []string{`{"text":`, `{"text":" "}`, `{"text":"ok","utcOffsetMinutes":900}`, `{"chips":[{"id":"bad","answer":"a"}]}`} {
		if res := routerPost(f.d, body); res.Code != http.StatusBadRequest {
			t.Fatalf("malformed message: %d %s", res.Code, res.Body)
		}
	}
	if h.classified.Load() != 0 || h.pages != 0 {
		t.Fatal("invalid input reached classification or admission")
	}
	if res := routerPost(f.d, `{"boardIncarnation":"obsolete","chips":[{"id":"42","answer":"a"}]}`); res.Code != http.StatusConflict {
		t.Fatalf("stale board %d %s", res.Code, res.Body)
	}
	if len(f.held(t)) != 0 || h.commits.Load() != 0 || h.wakes.Load() != 0 {
		t.Fatal("stale board reached inbox")
	}
	res := routerPost(f.d, `{"text":" decision ","chips":[{"id":"42","answer":"a","sent_at":1}],"topics":[{"topic":"issue","note":"reason"}]}`)
	var ack struct {
		ID     string
		Routed bool
	}
	held := f.held(t)
	if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &ack) != nil || ack.Routed || len(held) != 1 || held[0].ID() != ack.ID ||
		h.admissions != 0 || h.starts != 0 || h.commits.Load() != 1 || h.wakes.Load() != 1 {
		t.Fatalf("board delivery %d %s held=%v", res.Code, res.Body, held)
	}
	entry := held[0].Entry
	if len(entry.Chips) != 1 || entry.SentAt <= 1 || entry.Chips[0].SentAt != entry.SentAt || entry.Chips[0].Answer != "a" ||
		len(entry.Topics) != 1 || entry.Topics[0].Note != "reason" || len(entry.Parts) != 1 || entry.Parts[0] != " decision" {
		t.Fatalf("board entry %+v", entry)
	}
	// Observe replay through the daemon's normal answer source. Its worker
	// owns journal unlinking and clears the pending flag under the inbox lock.
	wstestutil.Wait(t, "answer journal drained", func() (bool, string) {
		f.d.inboxMu.Lock()
		defer f.d.inboxMu.Unlock()
		return !f.d.answerPending["livesession"], "still pending"
	})
	if len(ids) != 1 || <-ids != ack.ID {
		t.Fatal("missing, duplicate or mismatched board answer revision")
	}
}

func TestRouterHTTPHistoryRefusals(t *testing.T) {
	h := &routerStreamHost{history: RouterSnapshot{Generation: "gen", Revision: 7, Cards: []RouterCard{{ID: "card", Answer: "sensitive"}}}}
	f := routerStreamFixture(t, h, true)
	const body = `{"generation":"gen","id":"card","dismissed":true}`
	for _, bad := range []string{
		"", `{}`, `{"generation":"gen","id":"card"}`,
		strings.Replace(body, "true", "null", 1), strings.Replace(body, "true", `"false"`, 1),
		strings.Replace(body, "{", `{"extra":1,`, 1),
		body + "{}", strings.Repeat(" ", 4096) + body,
	} {
		res := composerHTTP(f.d, http.MethodPost, routerHistoryPath, bad, routerOrigin, routerPeer, nil)
		if res.Code != http.StatusBadRequest {
			t.Errorf("invalid update = %d %s", res.Code, res.Body)
		}
	}
	for _, old := range []string{strings.Replace(body, `"gen"`, `"old"`, 1), strings.Replace(body, "card", "gone", 1)} {
		if res := composerHTTP(f.d, http.MethodPost, routerHistoryPath, old, routerOrigin, routerPeer, nil); res.Code != http.StatusConflict {
			t.Errorf("stale update = %d %s", res.Code, res.Body)
		}
	}
	local, lan := fsViewers(t, f)
	local.localCookie = false
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		for _, res := range []*httptest.ResponseRecorder{
			composerHTTP(f.d, method, routerHistoryPath, body, "http://outside.invalid", routerPeer, nil),
			composerHTTP(f.d, method, routerHistoryPath, body, routerOrigin, routerPeer, map[string]string{"Sec-Fetch-Site": "cross-site"}),
		} {
			if res.Code != http.StatusForbidden {
				t.Errorf("cross-origin %s = %d", method, res.Code)
			}
		}
		if res := serve(f.d, lan, method, routerHistoryPath, body); res.Code != http.StatusNotFound {
			t.Errorf("LAN %s = %d", method, res.Code)
		}
		if res := serve(f.d, local, method, routerHistoryPath, body); res.Code != http.StatusUnauthorized {
			t.Errorf("unauthenticated %s = %d", method, res.Code)
		}
	}
	if res := composerHTTP(f.d, http.MethodPost, routerHistoryPath, body, "", routerPeer, nil); res.Code != http.StatusForbidden {
		t.Errorf("missing Origin %d", res.Code)
	}
	if res := composerGet(f.d, "/s/unknownsession/router"); res.Code != http.StatusNotFound {
		t.Errorf("unknown session %d", res.Code)
	}
	if gen, rev := h.RouterRevision("livesession"); gen != "gen" || rev != 7 || h.snapshots.Load() != 0 {
		t.Fatal("refused request read or changed private history")
	}
}

func TestRouterRevisionOptionalHost(t *testing.T) {
	h := &routerStreamHost{history: RouterSnapshot{Generation: "g", Revision: 4}}
	d := &Daemon{agents: struct {
		AgentHost
		RouterHistoryHost
	}{h, h}}
	for _, view := range []*SessionView{nil, {}, {Hosted: true, IsChild: true}} {
		if gen, rev := d.routerRevision("livesession", view); gen != "" || rev != 0 || h.snapshots.Load() != 0 {
			t.Fatal("ineligible page read history")
		}
	}
	for _, host := range []AgentHost{d.agents, h} {
		d.agents = host
		gen, rev := d.routerRevision("livesession", &SessionView{Hosted: true})
		if gen != "g" || rev != 4 || h.snapshots.Load() != 1 {
			t.Fatalf("revision %q %d, history reads %d", gen, rev, h.snapshots.Load())
		}
	}
}

func TestRouterHTTPMessageEligibility(t *testing.T) {
	h := &routerHTTPHost{accept: true}
	f := routerStreamFixture(t, h, true)
	const body = `{"text":"Where is the log?"}`
	for _, origin := range []string{"", "http://other.invalid"} {
		res := composerHTTP(f.d, http.MethodPost, routerMessagePath, body, origin, routerPeer, map[string]string{"X-WS-Router": "1"})
		if res.Code != http.StatusForbidden {
			t.Fatalf("untrusted message %d", res.Code)
		}
	}
	if len(f.held(t)) != 0 || h.pages != 0 || h.classified.Load() != 0 || h.wakes.Load() != 0 {
		t.Fatal("untrusted message reached the Lead or classifier")
	}

	for i, tc := range []struct{ body, header string }{
		{body, "true"},
		{`{"text":"/help"}`, "1"},
		{`{"text":"  !ls"}`, "1"},
		// Explicit steer and Lead handoffs skip classification (7392).
		{`{"text":"Stop and check the log","steer":true}`, "1"},
		{`{"text":"Over to you","direct_lead":true}`, "1"},
		{`{"text":"Follow up","router_card_id":"card"}`, "1"},
	} {
		res := composerHTTP(f.d, http.MethodPost, routerMessagePath, tc.body, routerOrigin, routerPeer, map[string]string{"X-WS-Router": tc.header})
		if res.Code != http.StatusOK || len(f.held(t)) != i+1 || h.classified.Load() != 0 || h.starts != 0 {
			t.Fatalf("bypass %d: %d %s", i, res.Code, res.Body)
		}
	}
	// Markup and confirmation stoplist bypasses are gone (7312): quoted
	// commands, mentions and raw markup in normal text are classified.
	res := routerPost(f.d, `{"text":"<ws:voice-input/>ok \"/lead-review\" \"@lead\" <ws:view> <textfile>","voiceInput":true}`)
	if res.Code != http.StatusOK || h.classified.Load() != 1 || h.starts != 1 || len(f.held(t)) != 6 {
		t.Fatalf("markup send %d %s classified=%d starts=%d", res.Code, res.Body, h.classified.Load(), h.starts)
	}
	_, lan := fsViewers(t, f)
	req := httptest.NewRequest(http.MethodPost, "http://"+lan.host+routerMessagePath, strings.NewReader(body))
	req.RemoteAddr = lan.peer
	req.Header.Set("Origin", "http://"+lan.host)
	req.Header.Set("X-WS-Router", "1")
	req.AddCookie(&http.Cookie{Name: lanTokenCookie, Value: lan.cookie})
	out := httptest.NewRecorder()
	f.d.Handler().ServeHTTP(out, req)
	if out.Code != http.StatusOK || len(f.held(t)) != 7 || h.classified.Load() != 1 || h.commits.Load() != 7 || h.wakes.Load() != 7 {
		t.Fatalf("LAN message delivery %d %s", out.Code, out.Body)
	}
}

func TestRouterSessionEligibility(t *testing.T) {
	for _, reg := range []Registration{
		{}, {Hosted: true, Agent: true}, {Hosted: true, ParentReplyID: "lead"},
		{Hosted: true, Unlisted: true}, {Hosted: true, EndedAt: "2026-12-17T01:02:03Z"},
	} {
		if routerSession(Session{Registration: reg}) {
			t.Fatalf("ineligible registration %+v", reg)
		}
	}
}

func TestRouterHTTPDiagnosticsSkips(t *testing.T) {
	const plain = `{"text":"Where is the log?"}`
	want := func(t *testing.T, h *routerHTTPHost, reasons ...string) {
		t.Helper()
		if len(h.skips) != len(reasons) {
			t.Fatalf("skips = %+v, want %v", h.skips, reasons)
		}
		for i, reason := range reasons {
			if h.skips[i].session != "livesession" || h.skips[i].reason != reason {
				t.Fatalf("skips = %+v, want %v", h.skips, reasons)
			}
		}
	}
	flipParent := func(t *testing.T, f *pageFixture) {
		t.Helper()
		reg, err := ReadRegistration(f.dir, "livesession")
		if err != nil {
			t.Fatal(err)
		}
		reg.ParentReplyID = "lead"
		if err := WriteRegistration(f.dir, reg); err != nil {
			t.Fatal(err)
		}
		f.d.Index().Refresh()
		wstestutil.Wait(t, "session router-ineligible", func() (bool, string) {
			return !f.d.routerSessionOpen("livesession"), "still router-open"
		})
	}
	post := func(t *testing.T, f *pageFixture, body string, code int) {
		t.Helper()
		if res := routerPost(f.d, body); res.Code != code {
			t.Fatalf("post = %d %s, want %d", res.Code, res.Body, code)
		}
	}

	t.Run("input_ineligible", func(t *testing.T) {
		h := &routerHTTPHost{accept: true}
		f := routerStreamFixture(t, h, false)
		post(t, f, `{"text":"/help"}`, http.StatusOK)
		want(t, h, "http_input_ineligible")
		if h.classified.Load() != 0 || len(f.held(t)) != 1 {
			t.Fatal("ineligible input classified or lost")
		}
	})
	t.Run("router_unavailable", func(t *testing.T) {
		h := &routerHTTPHost{accept: true}
		f := routerStreamFixture(t, routerDiagPageOnlyHost{AgentHost: h, AgentPageInputHost: h, h: h}, false)
		post(t, f, plain, http.StatusOK)
		want(t, h, "http_router_unavailable")
		if h.classified.Load() != 0 || len(f.held(t)) != 1 {
			t.Fatal("routerless host classified or lost the send")
		}
	})
	t.Run("page_unavailable", func(t *testing.T) {
		h := &routerHTTPHost{accept: true}
		f := routerStreamFixture(t, routerDiagNoPageHost{AgentHost: h, h: h}, false)
		post(t, f, plain, http.StatusOK)
		want(t, h, "http_page_unavailable")
		if h.classified.Load() != 0 || len(f.held(t)) != 1 {
			t.Fatal("pageless host classified or lost the send")
		}
	})
	t.Run("session_ineligible", func(t *testing.T) {
		h := &routerHTTPHost{accept: true}
		f := routerStreamFixture(t, h, false)
		flipParent(t, f)
		post(t, f, plain, http.StatusOK)
		want(t, h, "http_session_ineligible")
		if h.classified.Load() != 0 || len(f.held(t)) != 1 {
			t.Fatal("ineligible session classified or lost the send")
		}
	})
	t.Run("stage_failed", func(t *testing.T) {
		h := &routerHTTPHost{accept: true}
		f := routerStreamFixture(t, h, false)
		post(t, f, `{"text":"ok","utcOffsetMinutes":900}`, http.StatusBadRequest)
		want(t, h, "http_stage_failed")
		if h.classified.Load() != 0 || len(f.held(t)) != 0 {
			t.Fatal("failed stage classified or delivered")
		}
	})
	t.Run("board_unsupported", func(t *testing.T) {
		h := &routerHTTPHost{accept: true}
		f := routerStreamFixture(t, h, false)
		post(t, f, `{"text":" decision ","chips":[{"id":"42","answer":"a","sent_at":1}],"topics":[{"topic":"issue","note":"reason"}]}`, http.StatusOK)
		want(t, h, "http_board_unsupported")
		if h.classified.Load() != 1 || h.admissions != 0 || len(f.held(t)) != 1 {
			t.Fatalf("board fallthrough classified=%d admissions=%d held=%d", h.classified.Load(), h.admissions, len(f.held(t)))
		}
	})
	t.Run("session_closed_at_commit", func(t *testing.T) {
		h := &routerHTTPHost{accept: true}
		f := routerStreamFixture(t, h, false)
		h.onClassify = func() { flipParent(t, f) }
		post(t, f, plain, http.StatusOK)
		want(t, h, "http_session_closed")
		if h.admissions != 0 || len(f.held(t)) != 1 {
			t.Fatal("closed-at-commit session admitted or lost the send")
		}
	})
	t.Run("commit_failed", func(t *testing.T) {
		h := &routerHTTPHost{}
		f := routerStreamFixture(t, h, false)
		h.onClassify = func() {
			p := sessionInbox(f.dir, "livesession")
			if err := os.RemoveAll(p); err != nil {
				t.Errorf("clear inbox path: %v", err)
				return
			}
			if err := os.WriteFile(p, []byte("blocked"), 0o644); err != nil {
				t.Errorf("block inbox path: %v", err)
			}
		}
		if res := routerPost(f.d, plain); res.Code == http.StatusOK {
			t.Fatalf("commit into a file path = %d %s", res.Code, res.Body)
		}
		want(t, h, "http_commit_failed")
		if h.admissions != 1 {
			t.Fatalf("admissions = %d, want the declined admission before publish", h.admissions)
		}
	})
	t.Run("classifier_decides_no_http_skip", func(t *testing.T) {
		h := &routerHTTPHost{}
		f := routerStreamFixture(t, h, false)
		for _, tc := range []struct {
			name            string
			accept, decline bool
		}{
			{"routed", true, false},
			{"admission declined", false, false},
			{"classifier declined", false, true},
		} {
			h.accept, h.decline, h.skips = tc.accept, tc.decline, nil
			post(t, f, plain, http.StatusOK)
			want(t, h)
		}
	})
	t.Run("opt_in_gating", func(t *testing.T) {
		h := &routerHTTPHost{accept: true}
		f := routerStreamFixture(t, h, false)
		for _, tc := range []struct {
			name   string
			header map[string]string
		}{
			{"no header", nil},
			{"wrong header", map[string]string{"X-WS-Router": "true"}},
			{"cross-site", map[string]string{"X-WS-Router": "1", "Sec-Fetch-Site": "cross-site"}},
		} {
			h.skips = nil
			res := composerHTTP(f.d, http.MethodPost, routerMessagePath, `{"text":"/help"}`, routerOrigin, routerPeer, tc.header)
			if res.Code != http.StatusOK {
				t.Fatalf("%s: send = %d %s", tc.name, res.Code, res.Body)
			}
			want(t, h)
		}
		if h.classified.Load() != 0 {
			t.Fatal("gated-out send reached the classifier")
		}
	})
	t.Run("untrusted_lan", func(t *testing.T) {
		h := &routerHTTPHost{accept: true}
		f := routerStreamFixture(t, h, true)
		_, lan := fsViewers(t, f)
		req := httptest.NewRequest(http.MethodPost, "http://"+lan.host+routerMessagePath, strings.NewReader(`{"text":"/help"}`))
		req.RemoteAddr = lan.peer
		req.Header.Set("Origin", "http://"+lan.host)
		req.Header.Set("X-WS-Router", "1")
		req.AddCookie(&http.Cookie{Name: lanTokenCookie, Value: lan.cookie})
		out := httptest.NewRecorder()
		f.d.Handler().ServeHTTP(out, req)
		// The LAN slash refusal fires in writeMessage; the diag gate runs
		// before it, so an ungated record would already be visible here.
		if out.Code != http.StatusForbidden {
			t.Fatalf("LAN send = %d %s", out.Code, out.Body)
		}
		want(t, h)
		if h.classified.Load() != 0 {
			t.Fatal("LAN send classified")
		}
	})
}

// TestRouterHTTPHistoryEscalationStateJSON pins the additive card key: it is
// emitted only for a live sending, sent or failed state.
func TestRouterHTTPHistoryEscalationStateJSON(t *testing.T) {
	for _, state := range []string{"", "sending", "sent", "failed"} {
		t.Run("state "+state, func(t *testing.T) {
			h := &routerStreamHost{history: RouterSnapshot{
				Generation: "gen", Revision: 3,
				Cards: []RouterCard{{ID: "card", Status: "running", EscalationState: state}},
			}}
			f := routerStreamFixture(t, h, true)
			res := composerGet(f.d, routerHistoryPath)
			if res.Code != http.StatusOK {
				t.Fatalf("history GET = %d %s", res.Code, res.Body)
			}
			var raw struct {
				Cards []map[string]any `json:"cards"`
			}
			if err := json.Unmarshal(res.Body.Bytes(), &raw); err != nil || len(raw.Cards) != 1 {
				t.Fatalf("decode %v body=%s", err, res.Body)
			}
			got, present := raw.Cards[0]["escalation_state"]
			if state == "" {
				if present {
					t.Fatalf("empty state leaked: %s", res.Body)
				}
			} else if !present || got != state {
				t.Fatalf("escalation_state = %v present=%v", got, present)
			}
		})
	}
}

// TestRouterHTTPHistorySubReasonJSON pins the additive wire contract of
// RouterRuntimeFailure.sub_reason on GET /s/<id>/router: a classified
// failure carries the closed-enum code, and an unclassified failure omits
// the key entirely so older clients see the legacy {id, reason} shape.
func TestRouterHTTPHistorySubReasonJSON(t *testing.T) {
	for _, tc := range []struct {
		name string
		sub  string
	}{
		{"classified", "parent_permission_ceiling"},
		{"unclassified omitted", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &routerStreamHost{history: RouterSnapshot{
				Generation: "gen", Revision: 3, Cards: []RouterCard{},
				RuntimeFailure: &RouterRuntimeFailure{ID: "failure-1", Reason: "explore_spec_failed", SubReason: tc.sub},
			}}
			f := routerStreamFixture(t, h, true)
			res := composerGet(f.d, routerHistoryPath)
			if res.Code != http.StatusOK || res.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("history GET = %d %s", res.Code, res.Body)
			}
			var snap RouterSnapshot
			if err := json.Unmarshal(res.Body.Bytes(), &snap); err != nil || snap.RuntimeFailure == nil {
				t.Fatalf("history decode = %+v err=%v body=%s", snap, err, res.Body)
			}
			if snap.RuntimeFailure.ID != "failure-1" || snap.RuntimeFailure.Reason != "explore_spec_failed" || snap.RuntimeFailure.SubReason != tc.sub {
				t.Fatalf("runtime failure = %+v, want sub_reason %q", snap.RuntimeFailure, tc.sub)
			}
			var raw map[string]any
			if err := json.Unmarshal(res.Body.Bytes(), &raw); err != nil {
				t.Fatal(err)
			}
			failure, _ := raw["runtime_failure"].(map[string]any)
			if failure == nil {
				t.Fatalf("runtime_failure missing in %s", res.Body)
			}
			gotSub, present := failure["sub_reason"]
			if tc.sub == "" {
				if present || strings.Contains(res.Body.String(), "sub_reason") {
					t.Fatalf("unclassified failure leaked sub_reason: %s", res.Body)
				}
			} else if !present || gotSub != tc.sub || !strings.Contains(res.Body.String(), `"sub_reason":"parent_permission_ceiling"`) {
				t.Fatalf("classified failure sub_reason = %v present=%v body=%s", gotSub, present, res.Body)
			}
		})
	}
}

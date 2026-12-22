package wsdashboard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
	if h.decline {
		return nil
	}
	return routerHTTPRoute{h}
}

type routerHTTPRoute struct{ *routerHTTPHost }

func (h *routerHTTPHost) PageInput(id string, write func() bool) error {
	h.pages++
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
		name                   string
		accept, steer, decline bool
	}{
		{"routed", true, true, false},
		{"classifier fallback", false, true, true},
		{"rejected admission", false, true, false},
		{"steer refused", false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &routerHTTPHost{accept: tc.accept, canSteer: tc.steer, decline: tc.decline}
			f := routerStreamFixture(t, h, false)
			res := routerPost(f.d, `{"text":"\n  Where is the index?  ","steer":true,"utcOffsetMinutes":540}`)
			var ack map[string]any
			if res.Code != http.StatusOK || res.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(res.Body.Bytes(), &ack) != nil {
				t.Fatalf("send %d %s", res.Code, res.Body)
			}
			id, _ := ack["id"].(string)
			entry := h.classifiedEntry
			if h.classified.Load() != 1 || h.pages != 1 || h.wrongOrder || id == "" ||
				!entry.Operator || !entry.User || !entry.Steer || entry.SentAt <= 0 ||
				entry.UTCOffsetMinutes == nil || *entry.UTCOffsetMinutes != 540 ||
				len(entry.Parts) != 1 || entry.Parts[0] != "  Where is the index?" {
				t.Fatalf("classification order or normalized entry %+v, ack %v", entry, ack)
			}
			entry.Steer = tc.steer
			if tc.decline {
				if h.admissions != 0 {
					t.Fatal("nil target admitted")
				}
			} else if h.admissions != 1 || h.candidate.ID() != id || !reflect.DeepEqual(entry, h.candidate.Entry) {
				t.Fatalf("candidate %+v, want %q %+v", h.candidate, id, entry)
			}
			held := f.held(t)
			if tc.accept {
				if !reflect.DeepEqual(ack, map[string]any{"id": id, "routed": true}) || h.starts != 1 || len(held) != 0 || h.commits.Load() != 0 || h.wakes.Load() != 0 {
					t.Fatalf("routed %v starts=%d held=%v commits=%d wakes=%d", ack, h.starts, held, h.commits.Load(), h.wakes.Load())
				}
			} else if !reflect.DeepEqual(ack, map[string]any{"id": id, "steered": tc.steer, "merged": false, "textFiles": float64(0), "files": float64(0)}) ||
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

func TestRouterHTTPBinaryAttachmentsBypassClassification(t *testing.T) {
	for _, tc := range []struct{ name, body string }{
		{"upload", `{"text":"Check [File #1]","files":[{"n":1,"data":"AP8="}]}`},
		{"reference", `{"text":"Check [File #1]","fileRefs":[{"n":1,"ref":"` + binRef + `"}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &routerHTTPHost{accept: true}
			f := routerStreamFixture(t, h, false)
			writeFile(t, filepath.Join(f.attachDir(), binRef), "ab")
			res := routerPost(f.d, tc.body)
			if res.Code != http.StatusOK || h.classified.Load() != 0 || h.commits.Load() != 1 || h.wakes.Load() != 1 {
				t.Fatalf("send %d %s classified=%d commits=%d wakes=%d", res.Code, res.Body, h.classified.Load(), h.commits.Load(), h.wakes.Load())
			}
			rec := binHeld(t, f, res.Body.String(), 1)
			text, _, _, files := wsinbox.StripAttachmentBlocksWhere(rec.Entry.Parts[0], nil, nil)
			if text != "Check [File #1]" || len(files) != 1 || files[0].Num != 1 || files[0].Bytes != 2 {
				t.Fatalf("lost binary attachment: %+v", rec.Entry)
			}
		})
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
		// VoiceInput alone is now eligible (see TestRouterVoiceHTTPPlainVoice),
		// but raw voice markup already in Text still bypasses classification.
		{`{"text":"<ws:voice-input/>Where is the log?","voiceInput":true}`, "1"},
	} {
		res := composerHTTP(f.d, http.MethodPost, routerMessagePath, tc.body, routerOrigin, routerPeer, map[string]string{"X-WS-Router": tc.header})
		if res.Code != http.StatusOK || len(f.held(t)) != i+1 || h.classified.Load() != 0 || h.starts != 0 {
			t.Fatalf("bypass %d: %d %s", i, res.Code, res.Body)
		}
	}
	_, lan := fsViewers(t, f)
	req := httptest.NewRequest(http.MethodPost, "http://"+lan.host+routerMessagePath, strings.NewReader(body))
	req.RemoteAddr = lan.peer
	req.Header.Set("Origin", "http://"+lan.host)
	req.Header.Set("X-WS-Router", "1")
	req.AddCookie(&http.Cookie{Name: lanTokenCookie, Value: lan.cookie})
	out := httptest.NewRecorder()
	f.d.Handler().ServeHTTP(out, req)
	if out.Code != http.StatusOK || len(f.held(t)) != 4 || h.classified.Load() != 0 || h.commits.Load() != 4 || h.wakes.Load() != 4 {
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

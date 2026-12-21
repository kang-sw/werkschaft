package wsdashboard

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type forwardPageHost struct {
	routerHTTPHost
	dir        string
	boardCalls int
	stageErr   error
}

func (h *forwardPageHost) ClassifyPageInput(ctx context.Context, id string, e wsinbox.Entry) PageRoute {
	route := h.routerHTTPHost.ClassifyPageInput(ctx, id, e)
	return forwardPageRoute{route, h}
}

type forwardPageRoute struct {
	PageRoute
	host *forwardPageHost
}

func (r forwardPageRoute) AdmitBoard(record wsinbox.Record) bool {
	h := r.host
	h.boardCalls++
	h.wrongOrder = h.wrongOrder || !h.inPage
	h.candidate = record
	if !h.accept {
		return false
	}
	h.stageErr = wsinbox.StageRouterForward(h.dir, record)
	return h.stageErr == nil
}

func TestRouterForwardPageAdmission(t *testing.T) {
	const decision = `{"text":"record this","chips":[{"id":"42","answer":"a","sentAt":1}],"topics":[{"topic":"plan","note":"approved"}],"steer":true}`
	const empty = `{"text":"record this","topics":[{"topic":"plan","note":"  "}]}`
	for _, tc := range []struct {
		name, body      string
		legacy, decline bool
		wantCalls       int
		routed          bool
	}{
		{"accepted", decision, false, false, 1, true},
		{"declined", decision, false, true, 1, false},
		{"legacy target", decision, true, false, 0, false},
		{"empty topic", empty, false, false, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &forwardPageHost{}
			h.accept = !tc.decline
			ids := make(chan string, 4)
			f := startPageFixture(t, func(o *DaemonOptions) {
				o.Agents = h
				if tc.legacy {
					o.Agents = &h.routerHTTPHost
				}
				o.Sessions = &answerRevisionRecorder{SessionSource: o.Sessions, ids: ids}
			})
			h.dir = f.inbox("livesession")
			reg, err := ReadRegistration(f.dir, "livesession")
			if err != nil {
				t.Fatal(err)
			}
			reg.Hosted = true
			if err := WriteRegistration(f.dir, reg); err != nil {
				t.Fatal(err)
			}
			f.d.Index().Refresh()
			wstestutil.Wait(t, "hosted Lead registration", func() (bool, string) {
				return f.d.routerSessionOpen("livesession"), "Lead not visible"
			})

			res := routerPost(f.d, tc.body)
			var ack struct {
				ID     string
				Routed bool
			}
			if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &ack) != nil || ack.ID == "" || ack.Routed != tc.routed {
				t.Fatalf("send = %d %s, stage error = %v", res.Code, res.Body, h.stageErr)
			}
			if h.classified.Load() != 1 || h.pages != 1 || h.wrongOrder || h.admissions != 0 ||
				h.boardCalls != tc.wantCalls || h.stageErr != nil {
				t.Fatalf("classification=%d pages=%d wrong order=%v ordinary=%d board=%d stage=%v",
					h.classified.Load(), h.pages, h.wrongOrder, h.admissions, h.boardCalls, h.stageErr)
			}
			want := wsinbox.Entry{SchemaVersion: wsinbox.SchemaVersion, User: true, Operator: true,
				Parts: []string{"record this"}, SentAt: h.classifiedEntry.SentAt}
			if tc.body == decision {
				want.Chips = []wsinbox.Chip{{ID: "42", Answer: "a", SentAt: want.SentAt}}
				want.Topics = []wsinbox.TopicNote{{Topic: "plan", Note: "approved"}}
			}
			if want.SentAt <= 1 || (tc.wantCalls == 1 && (h.candidate.ID() != ack.ID || !reflect.DeepEqual(h.candidate.Entry, want))) {
				t.Fatalf("board candidate = %+v, want %s %+v", h.candidate, ack.ID, want)
			}

			// The worker clears pending under the inbox lock after recording
			// the revision and unlinking the journal. Check both wake paths then.
			wstestutil.Wait(t, "board answer replay", func() (bool, string) {
				f.d.inboxMu.Lock()
				defer f.d.inboxMu.Unlock()
				return !f.d.answerPending["livesession"], "answer still pending"
			})
			if len(ids) != 1 || <-ids != ack.ID {
				t.Fatalf("expected exactly one revision for %s", ack.ID)
			}
			held := f.held(t)
			if tc.routed {
				if h.starts != 1 || len(held) != 0 || h.commits.Load() != 0 || h.wakes.Load() != 0 {
					t.Fatalf("routed starts=%d held=%v commits=%d wakes=%d", h.starts, held, h.commits.Load(), h.wakes.Load())
				}
				if ok, err := wsinbox.PublishRouterForward(h.dir, ack.ID); err != nil || !ok {
					t.Fatalf("missing forward after replay: %v %v", ok, err)
				}
			} else if h.starts != 0 || len(held) != 1 || held[0].ID() != ack.ID ||
				!reflect.DeepEqual(held[0].Entry, want) || h.commits.Load() != 1 || h.wakes.Load() != 1 {
				t.Fatalf("fallback starts=%d held=%+v commits=%d wakes=%d", h.starts, held, h.commits.Load(), h.wakes.Load())
			}
		})
	}
}

func TestRouterForwardBoardReferences(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		board      bool
	}{
		{"close", `{"closeRequests":[{"topic":"plan","reason":"resolved"}]}`, true},
		{"mention", `{"mentions":[{"topic":"plan","entry":"e5","text":"option A"}]}`, true},
		{"bare whiteboard_first", `{"text":"summarize","whiteboard_first":true}`, false},
		{"inline", `{"text":"<wb:answers>42=a</wb:answers>"}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &forwardPageHost{}
			h.accept = true
			f := routerStreamFixture(t, h, false)
			h.dir = f.inbox("livesession")
			res := routerPost(f.d, tc.body)
			wantBoard, wantAdmissions := 0, 1
			if tc.board {
				wantBoard, wantAdmissions = 1, 0
			}
			if res.Code != http.StatusOK || h.boardCalls != wantBoard || h.admissions != wantAdmissions || h.starts != 1 ||
				h.stageErr != nil || h.wrongOrder || h.commits.Load() != 0 || h.wakes.Load() != 0 || len(f.held(t)) != 0 {
				t.Fatalf("board input = %d %s board=%d ordinary=%d starts=%d stage=%v commits=%d wakes=%d",
					res.Code, res.Body, h.boardCalls, h.admissions, h.starts, h.stageErr, h.commits.Load(), h.wakes.Load())
			}
			if err := wsinbox.ReplayAnswerJournal(h.dir, func(string, wsinbox.Entry) error {
				t.Fatal("board reference created an answer journal")
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// Bare whiteboard_first (the composer's sticky mode stamp with no structured
// board fields) must use generic Commit+Admit, while structured payloads and
// journal-only sends whose answers normalized away stay on CommitBoard and
// fall back to the Lead with WhiteboardFirst preserved ((6475)-(6478)).
func TestRouterHTTPWhiteboardFirstBareStructuredAndJournalOnly(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		accept     bool
		wantBoard  int
		wantOrd    int
		routed     bool
	}{
		{"bare accepted", `{"text":"Which items are open?","whiteboard_first":true}`, true, 0, 1, true},
		{"bare declined", `{"text":"Which items are open?","whiteboard_first":true}`, false, 0, 1, false},
		{"structured accepted", `{"text":"record this","whiteboard_first":true,"chips":[{"id":"42","answer":"a","sentAt":1}]}`, true, 1, 0, true},
		{"journal only normalized away", `{"text":"record this","whiteboard_first":true,"topics":[{"topic":"plan","note":"  "}]}`, true, 0, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &forwardPageHost{}
			h.accept = tc.accept
			f := routerStreamFixture(t, h, false)
			h.dir = f.inbox("livesession")
			res := routerPost(f.d, tc.body)
			var ack struct {
				ID     string
				Routed bool
			}
			if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &ack) != nil || ack.ID == "" || ack.Routed != tc.routed {
				t.Fatalf("send = %d %s ack=%+v", res.Code, res.Body, ack)
			}
			if h.classified.Load() != 1 || !h.classifiedEntry.WhiteboardFirst || h.boardCalls != tc.wantBoard ||
				h.admissions != tc.wantOrd || h.wrongOrder || h.stageErr != nil {
				t.Fatalf("classified=%d entry=%+v board=%d ordinary=%d wrongOrder=%v stage=%v",
					h.classified.Load(), h.classifiedEntry, h.boardCalls, h.admissions, h.wrongOrder, h.stageErr)
			}
			held := f.held(t)
			if tc.routed {
				if h.starts != 1 || len(held) != 0 || h.commits.Load() != 0 || h.wakes.Load() != 0 {
					t.Fatalf("routed starts=%d held=%v commits=%d wakes=%d", h.starts, held, h.commits.Load(), h.wakes.Load())
				}
				if !h.candidate.Entry.WhiteboardFirst || h.candidate.ID() != ack.ID {
					t.Fatalf("candidate %+v ack=%s", h.candidate, ack.ID)
				}
			} else {
				if h.starts != 0 || len(held) != 1 || held[0].ID() != ack.ID || !held[0].Entry.WhiteboardFirst ||
					h.commits.Load() != 1 || h.wakes.Load() != 1 {
					t.Fatalf("fallback starts=%d held=%+v commits=%d wakes=%d", h.starts, held, h.commits.Load(), h.wakes.Load())
				}
				if tc.wantBoard == 0 && tc.wantOrd == 0 && len(held[0].Entry.Topics) != 0 {
					t.Fatalf("journal-only held entry retained normalized topics: %+v", held[0].Entry)
				}
			}
		})
	}
}

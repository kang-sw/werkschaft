package wsdashboard

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockview"
)

func TestLockCallReasonAPIActiveQueuedHistory(t *testing.T) {
	d, p, h, root := lockHistoryFixture(t)
	holder, _ := publishDashboardHolder(t, root, "heavy")
	p.Track(holder.Identity().Domain, execjob.LockMeta{ExecID: "exec_local", Owner: "lead", Lane: "heavy", CallReason: "local intent"})
	if err := p.Wake(wslockview.WakeMeta{Domain: holder.Identity().Domain, Lane: "heavy", Notice: "local profile notice"}); err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"running", "queued"} {
		id := uuid.NewString()
		p.Track(id, execjob.LockMeta{ExecID: "exec_" + state, Owner: "lead", Lane: "heavy", Profile: "builder", CallReason: state + " intent"})
		remote, _ := json.Marshal(map[string]any{"state": state, "position": 1})
		if err := p.Wake(wslockview.WakeMeta{Domain: id, Lane: "heavy", Profile: "builder", Event: state, Remote: remote, Notice: state + " notice"}); err != nil {
			t.Fatal(err)
		}
	}
	historyID := uuid.NewString()
	d.RecordLockFinished(execjob.LockFinish{Domain: historyID, Lane: "heavy", CallReason: "history intent", Outcome: wslock.OutcomeFail, FinishedAt: time.Now()})
	// A controller's completion explanation must enrich its own field only.
	w := releaseLockWake(t, d, fmtLockWake(historyID, "released", `,"outcome":"fail","notice":"payload failed"`))
	if w.Code != http.StatusNoContent {
		t.Fatal(w.Code, w.Body.String())
	}
	// Warm the existing observer handles before measuring repeated GETs.
	w = lockRequest(d, http.MethodGet, "/api/locks", "", "127.0.0.1:12", "")
	if w.Code != http.StatusOK {
		t.Fatal(w.Code, w.Body.String())
	}
	ops := h.Ops()
	listings, io := p.CountFileIO()
	for i := 0; i < 2; i++ {
		w = lockRequest(d, http.MethodGet, "/api/locks", "", "127.0.0.1:12", "")
		var body struct {
			Active, Queued, History []map[string]any
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != http.StatusOK {
			t.Fatal(w.Code, w.Body.String(), err)
		}
		if len(body.Active) != 2 || len(body.Queued) != 1 || len(body.History) != 1 {
			t.Fatalf("lists=%s", w.Body.String())
		}
		for _, a := range body.Active {
			wantReason, wantNotice := "local intent", "local profile notice"
			if a["host_id"] == "builder" {
				wantReason, wantNotice = "running intent", "running notice"
			}
			if a["call_reason"] != wantReason || a["notice"] != wantNotice || a["reason"] != nil {
				t.Fatalf("active metadata=%+v", a)
			}
		}
		if q := body.Queued[0]; q["call_reason"] != "queued intent" || q["notice"] != "queued notice" || q["reason"] != nil {
			t.Fatalf("queued metadata=%+v", q)
		}
		if e := body.History[0]; e["call_reason"] != "history intent" || e["reason"] != "payload failed" || e["outcome"] != "fail" || e["notice"] != "" {
			t.Fatalf("history metadata=%+v", e)
		}
	}
	if after, fileIO := p.CountFileIO(); after-listings != 2 || fileIO.Listings-io.Listings != 2 || fileIO.Opens != io.Opens || fileIO.Reads != io.Reads || h.Ops() != ops {
		t.Fatalf("GET exceeded existing read budget: listings %d->%d, ops %+v->%+v, history %d->%d", listings, after, io, fileIO, ops, h.Ops())
	}
}

func TestLockCallReasonEmptyOmitted(t *testing.T) {
	for _, item := range []lockTimelineItem{{}, {LockHistoryFields: &LockHistoryFields{Reason: "outcome explanation"}}} {
		raw, err := json.Marshal(item)
		if err != nil {
			t.Fatal(err)
		}
		var body map[string]any
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Fatal(err)
		}
		if _, ok := body["call_reason"]; ok {
			t.Fatalf("empty reason not omitted: %s", raw)
		}
		if item.LockHistoryFields != nil && body["reason"] != "outcome explanation" {
			t.Fatalf("outcome lost: %s", raw)
		}
	}
}

package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"strings"
	"testing"
)

func TestInsightsReportPrivacyDelimitedPaths(t *testing.T) {
	for _, tc := range []struct{ text, want string }{
		{"Inspect `/srv/company/private/customer.conf`", "Inspect `customer.conf`"},
		{"Inspect [/srv/company/private/customer.conf]", "Inspect [customer.conf]"},
		{"Inspect `C:\\company\\private\\customer.conf`", "Inspect `customer.conf`"},
		{"Inspect [C:\\company\\private\\customer.conf]", "Inspect [customer.conf]"},
		{"Inspect `\\\\server\\private\\customer.conf`", "Inspect `customer.conf`"},
		{"and/or input/output Ctrl/Cmd+C", "and/or input/output Ctrl/Cmd+C"},
	} {
		t.Run(tc.text, func(t *testing.T) {
			if got := (insightsReportPrivacy{}).mask(tc.text); got != tc.want {
				t.Errorf("mask = %q; want %q", got, tc.want)
			}
		})
	}
}

func TestInsightsEditorialShareableDelimitedPaths(t *testing.T) {
	d, _, _ := seedEditorialHost(t)
	d.director.pool = fakeCompanionPool{exec: func(_ context.Context, req CompanionEphemeralRequest) (string, error) {
		var payload struct{ Pack insightsEvidencePack }
		if err := json.Unmarshal([]byte(req.Prompt), &payload); err != nil {
			t.Fatal(err)
		}
		e := editorialFixture(payload.Pack)
		e.Sections[5].Items[0].Code.Text = "Inspect `/srv/company/private/customer.conf` [/srv/company/private/other.conf] `C:\\company\\private\\client.conf` [C:\\company\\private\\last.conf] and/or input/output"
		return editorialJSON(t, e), nil
	}}
	response := reportRequest(t, d, "POST", "/api/insights/jobs", `{"llm":true,"harness":"codex"}`)
	var started map[string]string
	_ = json.Unmarshal(response.Body.Bytes(), &started)
	job := waitReportJob(t, d, started["job_id"])
	if response.Code != 202 || job.Status != "done" {
		t.Fatalf("POST=%d job=%+v", response.Code, job)
	}
	full := reportRequest(t, d, "GET", "/api/insights/reports/"+job.ReportID+"/frame", "")
	if !strings.Contains(full.Body.String(), "/srv/company/private") {
		t.Fatal("full fixture omitted path")
	}
	shared := reportRequest(t, d, "GET", "/api/insights/reports/"+job.ReportID+"/download?variant=shareable", "")
	if shared.Code != 200 {
		t.Fatal(shared.Code)
	}
	for _, secret := range []string{"/srv/company/private", "company", "\\private\\"} {
		if strings.Contains(shared.Body.String(), secret) {
			t.Errorf("shared leaks %q", secret)
		}
	}
	for _, keep := range []string{"customer.conf", "other.conf", "client.conf", "last.conf", "and/or input/output"} {
		if !strings.Contains(shared.Body.String(), keep) {
			t.Errorf("shared lost %q", keep)
		}
	}
}

type insightsPrivacyAgents struct {
	fakeConvAgentHost
	ids []string
}

func (h *insightsPrivacyAgents) AgentPrivateIDs() []string { return append([]string(nil), h.ids...) }

func TestInsightsEditorialPrivacyFreezesLiveIDsAndReopens(t *testing.T) {
	for _, replacement := range []bool{false, true} {
		t.Run(fmt.Sprint(replacement), func(t *testing.T) {
			d, _, _ := seedEditorialHost(t)
			if replacement {
				if _, err := d.meta.Cutover(context.Background(), wsmeta.CutoverOptions{}); err != nil {
					t.Fatal(err)
				}
				if err := d.meta.PutRecord(context.Background(), "livereply", "", []byte("{\"backend_session_id\":\"sess-original\"}")); err != nil {
					t.Fatal(err)
				}
			}
			agents := &insightsPrivacyAgents{ids: []string{"livereply", "sess-alpha"}}
			d.agents = agents
			before := wsstate.FileIOCounters()
			privacy := d.reportPrivacy(d.insightsOverview("7d", "all", "", time.Now()))
			if after := wsstate.FileIOCounters(); !reflect.DeepEqual(before, after) {
				t.Fatalf("privacy freeze touched files: %v -> %v", before, after)
			}
			if privacy.mask("Resume sess-alpha") == "Resume sess-alpha" {
				t.Error("live backend id absent from admission manifest")
			}
			entered, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			t.Cleanup(unblock)
			d.insightsReports.beforeRender = func() { close(entered); <-release }
			d.director.pool = fakeCompanionPool{exec: func(_ context.Context, req CompanionEphemeralRequest) (string, error) {
				var payload struct{ Pack insightsEvidencePack }
				if err := json.Unmarshal([]byte(req.Prompt), &payload); err != nil {
					t.Fatal(err)
				}
				e := editorialFixture(payload.Pack)
				e.Sections[5].Items[0].Code.Text = "Resume sess-alpha"
				return editorialJSON(t, e), nil
			}}
			response := reportRequest(t, d, "POST", "/api/insights/jobs", "{\"llm\":true,\"harness\":\"codex\"}")
			if response.Code != 202 {
				t.Fatalf("POST=%d %s", response.Code, response.Body.String())
			}
			var started map[string]string
			_ = json.Unmarshal(response.Body.Bytes(), &started)
			wstestutil.WaitSignal(t, "job owns admission snapshot", entered)
			agents.ids = []string{"livereply", "sess-later"}
			unblock()
			job := waitReportJob(t, d, started["job_id"])
			if job.Status != "done" {
				t.Fatalf("job=%+v", job)
			}
			full := reportRequest(t, d, "GET", "/api/insights/reports/"+job.ReportID+"/frame", "")
			if !strings.Contains(full.Body.String(), "Resume sess-alpha") {
				t.Fatal("missing full identity fixture")
			}
			for _, reopen := range []bool{false, true} {
				if reopen {
					d.closeInsightsReports()
					d.agents = nil
					d.openInsightsReports()
				}
				shared := reportRequest(t, d, "GET", "/api/insights/reports/"+job.ReportID+"/download?variant=shareable", "")
				if shared.Code != 200 || strings.Contains(shared.Body.String(), "sess-alpha") || !strings.Contains(shared.Body.String(), "Resume [session-") {
					t.Errorf("identity leaked or placeholder missing (reopen=%v status=%d)", reopen, shared.Code)
				}
			}
		})
	}
}

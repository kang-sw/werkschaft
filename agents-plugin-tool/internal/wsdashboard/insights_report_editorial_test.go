package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsinsights"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsredact"
	"github.com/kang-sw/devenv/internal/wsstate"
	"golang.org/x/net/html"
)

func editorialFixture(pack insightsEvidencePack) insightsEditorial {
	passage := func(text string) insightsPassage { return insightsPassage{Text: text, Cites: []string{}} }
	e := insightsEditorial{Sections: []insightsEditorialSection{}}
	for i := 1; i <= 8; i++ {
		section := insightsEditorialSection{ID: fmt.Sprintf("%02d", i), Summary: passage("Grounded observation"), Items: []insightsEditorialItem{{Title: passage("An observation"), Body: passage("Follow the evidence")}}}
		e.Sections = append(e.Sections, section)
	}
	e.Sections[0].Summary = insightsPassage{Text: pack.Metrics["metrics.sessions"] + " sessions", Cites: []string{"metrics.sessions"}}
	e.Sections[0].Items[0].Figures = []insightsReportFigure{{MetricKey: "metrics.sessions", Label: "Sessions"}}
	e.Sections[2].Loop = []insightsPassage{passage("Explore"), passage("Implement"), passage("Review")}
	e.Sections[5].Items[0].Code = &insightsPassage{Text: "Record the acceptance criteria before implementation.", Cites: []string{}}
	e.Sections[5].Underused = []insightsEditorialItem{{Title: passage("Use the evidence"), Body: passage("Review the recorded outcomes")}}
	if len(pack.Evidence) > 0 {
		ev := pack.Evidence[0]
		for _, candidate := range pack.Evidence {
			if candidate.Kind == "friction" {
				ev = candidate
				break
			}
		}
		e.Sections[3].Summary = insightsPassage{Text: "Progress on " + ev.Date + " at " + ev.Time, Cites: []string{ev.ID}}
		e.Sections[4].Items[0].Quote = &insightsEditorialQuote{Text: ev.Quote, EvidenceID: ev.ID}
		e.Sections[7].Items[0].Quote = &insightsEditorialQuote{Text: ev.Quote, EvidenceID: ev.ID}
	}
	return e
}
func seedEditorialHost(t *testing.T) (*Daemon, *atomic.Int64, []string) {
	t.Helper()
	d, commits, roots := reportTestHost(t)
	d.harnesses = HarnessTraitSet{"codex": {}, "claude": {}}
	d.insightsReports.harnesses = []insightsLLMHarness{{ID: "codex", Label: "codex", Model: "chosen-model", Effort: "medium", provider: "chosen-provider"}}
	setCompanionConfig(d, CompanionConfig{Lang: "Korean"})
	at := time.Now()
	rememberInsightsEvidence(d.insights, wsinsights.Session{ID: "private-session", Workspace: roots[0]}, []wslive.RingRecord{
		{Name: "user", At: at, RingEntry: wslive.RingEntry{Kind: wslive.RingUser, Text: "Private raw friction quote sk-ant-secretcredential123"}},
		{Name: "reply", At: at, RingEntry: wslive.RingEntry{Kind: wslive.RingReply, Text: "Completed the requested verification"}},
	})
	return d, commits, roots
}
func editorialJSON(t *testing.T, e insightsEditorial) string {
	t.Helper()
	raw, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
func TestInsightsEditorialJobsRejectBeforeAnyWrite(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		mutate       func(*insightsEditorial)
	}{
		{"unknown_evidence", "unknown evidence", func(e *insightsEditorial) { e.Sections[1].Summary.Cites = []string{"missing-evidence"} }},
		{"invented_number", "unverified number", func(e *insightsEditorial) { e.Sections[1].Summary.Text = "Completed 987654 tasks" }},
		{"unknown_metric", "unknown metric", func(e *insightsEditorial) { e.Sections[0].Items[0].Figures[0].MetricKey = "metrics.invented" }},
		{"bad_quote", "quote is not", func(e *insightsEditorial) { e.Sections[4].Items[0].Quote.Text = "A fabricated quotation" }},
		{"figure_fabricated_quote", "quote in figure label", func(e *insightsEditorial) {
			e.Sections[4].Items[0].Figures = []insightsReportFigure{{MetricKey: "metrics.sessions", Label: "“You broke everything”"}}
		}},
		{"figure_authentic_quote", "quote in figure label", func(e *insightsEditorial) {
			e.Sections[4].Items[0].Figures = []insightsReportFigure{{MetricKey: "metrics.sessions", Label: "'" + e.Sections[4].Items[0].Quote.Text + "'"}}
		}},
		{"ascii_fabricated_quote", "quoted span", func(e *insightsEditorial) {
			e.Sections[1].Summary.Text = "The user said 'private raw complaint'."
		}},
		{"scientific_number", "unverified number", func(e *insightsEditorial) {
			e.Sections[1].Summary = insightsPassage{Text: "3e20 sessions", Cites: []string{"metrics.sessions", "metrics.tool_calls"}}
		}},
		{"signed_number", "unverified number", func(e *insightsEditorial) {
			e.Sections[1].Summary = insightsPassage{Text: "-3 sessions", Cites: []string{"metrics.sessions"}}
		}},
		{"long_field", "character limit", func(e *insightsEditorial) {
			e.Sections[2].Summary.Text = strings.Repeat("x", insightsEditorialTextRunes+1)
		}},
		{"too_many_items", "item limit", func(e *insightsEditorial) {
			e.Sections[2].Items = make([]insightsEditorialItem, insightsEditorialItems+1)
		}},
		{"unknown_key", "unknown field", nil},
		{"oversize", "exceeds", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, commits, _ := seedEditorialHost(t)
			var calls atomic.Int64
			d.director.pool = fakeCompanionPool{exec: func(_ context.Context, req CompanionEphemeralRequest) (string, error) {
				calls.Add(1)
				var payload struct{ Pack insightsEvidencePack }
				if err := json.Unmarshal([]byte(req.Prompt), &payload); err != nil {
					t.Fatal(err)
				}
				e := editorialFixture(payload.Pack)
				if tc.mutate != nil {
					tc.mutate(&e)
				}
				raw := editorialJSON(t, e)
				if tc.name == "unknown_key" {
					raw = strings.Replace(raw, `"summary":`, `"unknown":true,"summary":`, 1)
				}
				if tc.name == "oversize" {
					raw = strings.Repeat(" ", insightsEditorialReplyBytes+1)
				}
				return raw, nil
			}}
			var ops atomic.Int64
			hook := func(string) { ops.Add(1) }
			insightsReportFileHook.Store(&hook)
			defer insightsReportFileHook.Store(nil)
			before := commits.Load()
			response := reportRequest(t, d, "POST", "/api/insights/jobs", `{"llm":true,"harness":"codex"}`)
			if response.Code != 202 {
				t.Fatalf("POST %d %s", response.Code, response.Body.String())
			}
			var started map[string]string
			_ = json.Unmarshal(response.Body.Bytes(), &started)
			job := waitReportJob(t, d, started["job_id"])
			d.closeInsightsReports()
			if job.Status != "failed" || job.ReportID != "" || !strings.Contains(job.Reason, tc.reason) {
				t.Fatalf("job=%+v", job)
			}
			rows, err := d.meta.LoadInsightsReports(context.Background())
			entries, fileErr := os.ReadDir(d.insightsReports.dir)
			if err != nil || fileErr != nil || len(rows) != 0 || len(entries) != 0 || len(d.insightsReports.list()) != 0 || ops.Load() != 0 || commits.Load() != before {
				t.Fatalf("rejected job persisted: rows=%v files=%v ops=%d commits=%d errors=%v/%v", rows, entries, ops.Load(), commits.Load()-before, err, fileErr)
			}
			if calls.Load() != 1 {
				t.Fatalf("automatic retry or no call: %d", calls.Load())
			}
		})
	}
}

type insightsTestCallLog struct{ calls []EphemeralCallSummary }

func (l insightsTestCallLog) List(string) EphemeralCallList { return EphemeralCallList{Calls: l.calls} }
func (l insightsTestCallLog) Get(string) (EphemeralCallDetail, bool) {
	return EphemeralCallDetail{}, false
}
func (l insightsTestCallLog) Status() (uint64, int, int, <-chan struct{}) { return 0, 0, 0, nil }

func TestInsightsEditorialValidReportAndShareable(t *testing.T) {
	d, commits, _ := seedEditorialHost(t)
	var calls atomic.Int64
	var received CompanionEphemeralRequest
	d.director.pool = fakeCompanionPool{exec: func(_ context.Context, req CompanionEphemeralRequest) (string, error) {
		calls.Add(1)
		received = req
		var payload struct {
			Language string
			Pack     insightsEvidencePack
		}
		if err := json.Unmarshal([]byte(req.Prompt), &payload); err != nil {
			t.Fatal(err)
		}
		if payload.Language != "Korean" || strings.Contains(req.Prompt, "sk-ant-secretcredential123") {
			t.Fatal("language or prompt redaction")
		}
		d.ephemeralCalls = insightsTestCallLog{calls: []EphemeralCallSummary{
			{Role: "insights", Session: "unrelated", Harness: "codex", Model: "chosen-model", Usage: &EphemeralCallUsage{Input: 999}},
			{Role: "insights", Session: req.Session, Harness: "codex", Model: "chosen-model", Usage: &EphemeralCallUsage{Input: 123, Output: 45, CacheRead: 67, CacheWrite: 8}},
		}}
		e := editorialFixture(payload.Pack)
		e.Sections[1].Summary = insightsPassage{Text: "The user said 'Private raw friction quote'.", Cites: []string{e.Sections[4].Items[0].Quote.EvidenceID}}
		return editorialJSON(t, e), nil
	}}
	var creates, writes, closes atomic.Int64
	hook := func(op string) {
		switch op {
		case "file-create":
			creates.Add(1)
		case "file-write":
			writes.Add(1)
		case "file-close":
			closes.Add(1)
		}
	}
	insightsReportFileHook.Store(&hook)
	defer insightsReportFileHook.Store(nil)
	before := commits.Load()
	response := reportRequest(t, d, "POST", "/api/insights/jobs", `{"llm":true,"harness":"codex"}`)
	var started map[string]string
	_ = json.Unmarshal(response.Body.Bytes(), &started)
	job := waitReportJob(t, d, started["job_id"])
	if response.Code != 202 || job.Status != "done" {
		t.Fatalf("response %d %s job=%+v", response.Code, response.Body.String(), job)
	}
	if received.Role != "insights" || received.Tier != "medium" || received.Harness != "codex" || received.Model != "chosen-model" || received.Effort != "medium" || received.Provider != "chosen-provider" || received.Mode != CompanionModeOneShot || received.MaxTokens != insightsOutputCapTokens || received.Timeout != insightsReportTimeout || received.SystemPrompt != insightsReportWriter || calls.Load() != 1 {
		t.Fatalf("request=%+v calls=%d", received, calls.Load())
	}
	rows := d.insightsReports.list()
	wantUsage := &wsmeta.InsightsReportTokens{Input: 123, Output: 45, CacheRead: 67, CacheWrite: 8}
	if len(rows) != 1 || !rows[0].LLM || rows[0].Harness != "codex" || rows[0].Model != "chosen-model" || !reflect.DeepEqual(rows[0].Tokens, wantUsage) || rows[0].SchemaVersion != 2 || commits.Load()-before != 1 {
		t.Fatalf("metadata=%+v commits=%d", rows, commits.Load()-before)
	}
	if creates.Load() != 1 || writes.Load() != 1 || closes.Load() != 1 {
		t.Fatalf("LLM file operations create=%d write=%d close=%d", creates.Load(), writes.Load(), closes.Load())
	}
	t.Log("LLM generation: 1 create + 1 write + 1 close, 1 index WAL commit; validation failures: zero report file/index writes")
	full := reportRequest(t, d, "GET", "/api/insights/reports/"+job.ReportID+"/frame", "")
	raw := full.Body.String()
	root, parseErr := html.Parse(strings.NewReader(raw))
	if parseErr != nil {
		t.Fatal(parseErr)
	}
	var sections []string
	var inspectSections func(*html.Node)
	inspectSections = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "section" {
			sections = append(sections, insightsNodeAttr(n, "data-section"))
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			inspectSections(c)
		}
	}
	inspectSections(root)
	if !reflect.DeepEqual(sections, []string{"01", "02", "03", "04", "05", "06", "07", "08"}) {
		t.Fatalf("editorial section order: %v", sections)
	}
	if !strings.Contains(raw, "Private raw friction quote ***") || !strings.Contains(raw, "chosen-model") || !strings.Contains(raw, "123") || !strings.Contains(full.Header().Get("Content-Security-Policy"), "frame-ancestors 'self'") {
		t.Fatal("missing full report content")
	}
	shared := reportRequest(t, d, "GET", "/api/insights/reports/"+job.ReportID+"/download?variant=shareable", "")
	for _, secret := range []string{"Private raw friction quote", "private-session", "sk-ant-secretcredential123"} {
		if strings.Contains(shared.Body.String(), secret) {
			t.Fatalf("shared leaks %q", secret)
		}
	}
	if shared.Code != 200 {
		t.Fatal(shared.Code)
	}
	sharedRoot, _ := html.Parse(strings.NewReader(shared.Body.String()))
	var inspectShared func(*html.Node)
	inspectShared = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "section" && insightsNodeAttr(n, "data-section") == "08" {
			t.Fatal("shared ending section remains")
		}
		if insightsNodeAttr(n, "data-variant") == "full-only" {
			t.Fatal("shared full-only DOM node")
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			inspectShared(c)
		}
	}
	inspectShared(sharedRoot)
	// Reload the real persisted index, including token audit fields.
	d.closeInsightsReports()
	d.openInsightsReports()
	if got := d.insightsReports.list(); len(got) != 1 || !reflect.DeepEqual(got[0].Tokens, wantUsage) {
		t.Fatalf("restart audit lost: %+v", got)
	}
}

func TestInsightsEditorialStaticAndNonUserPathsNeverCallRunner(t *testing.T) {
	d, _, _ := seedEditorialHost(t)
	var calls atomic.Int64
	d.director.pool = fakeCompanionPool{exec: func(context.Context, CompanionEphemeralRequest) (string, error) {
		calls.Add(1)
		return "", fmt.Errorf("unexpected call")
	}}
	if _, err := d.startInsightsReport(insightsReportRequest{LLM: true}, "en", "dark"); err == nil {
		t.Fatal("non-user path accepted LLM")
	}
	id, err := d.startInsightsReport(insightsReportRequest{}, "en", "dark")
	if err != nil {
		t.Fatal(err)
	}
	if job := waitReportJob(t, d, id); job.Status != "done" {
		t.Fatal(job)
	}
	for _, method := range []string{"GET", "PUT", "DELETE"} {
		if w := reportRequest(t, d, method, "/api/insights/jobs", `{"llm":true}`); w.Code != 405 {
			t.Fatal(method, w.Code)
		}
	}
	if calls.Load() != 0 {
		t.Fatal("static or non-POST called runner")
	}
}

func TestInsightsEditorialEvidenceCapsRedactionAndCitationRules(t *testing.T) {
	d, _, roots := seedEditorialHost(t)
	now := time.Now()
	for i := 0; i < 40; i++ {
		rememberInsightsEvidence(d.insights, wsinsights.Session{ID: "session", Workspace: roots[i%2]}, []wslive.RingRecord{{Name: fmt.Sprint(i), At: now, RingEntry: wslive.RingEntry{Kind: wslive.RingUser, Text: strings.Repeat("x", insightsEvidenceQuoteRunes+100)}}})
	}
	snapshot := d.insightsOverview("7d", "all", roots[0], now)
	pack, err := d.insightsEvidencePack(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, ev := range pack.Evidence {
		counts[ev.Kind]++
		if ev.ID == "" || ev.Workspace != filepath.Base(roots[0]) || len([]rune(ev.Quote)) > insightsEvidenceQuoteRunes || ev.Date == "" || ev.Time == "" || ev.SourceRef == "" {
			t.Fatalf("bad evidence %+v", ev)
		}
	}
	if counts["friction"] != insightsEvidencePerKind {
		t.Fatal(counts)
	}
	ev := insightsEvidence{ID: "e001", Quote: "actual  quote with spacing and 99 tasks", Date: "2026-12-05", Time: "13:24"}
	evidence := map[string]insightsEvidence{"e001": ev}
	if err := validateInsightsQuote("actual\nquote", "e001", evidence); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		text  string
		cites []string
		valid bool
	}{
		{"12 sessions", []string{"metrics.sessions"}, true},
		{"2 sessions", []string{"metrics.sessions"}, false},
		{"2026-12-05 at 13:24", []string{"e001"}, true},
		{"2026", []string{"e001"}, false},
		{"“actual quote”", []string{"e001"}, true},
		{"“invented quote”", []string{"e001"}, false},
		{"\"actual\nquote\"", []string{"e001"}, true},
		{"「invented quote」", []string{"e001"}, false},
		{"“99 tasks”", []string{"e001"}, false},
		{"The user said 'actual quote'.", []string{"e001"}, true},
		{"The user said 'invented quote'.", []string{"e001"}, false},
		{"don't repeat the user's words", nil, true},
		{"don't repeat 'invented quote' from the user's words", []string{"e001"}, false},
		{"'actual quote' and 'with spacing'", []string{"e001"}, true},
		{"12e120 sessions", []string{"metrics.sessions", "metrics.tool_calls"}, false},
		{"12E+120 sessions", []string{"metrics.sessions", "metrics.tool_calls"}, false},
		{"12e-120 sessions", []string{"metrics.sessions", "metrics.tool_calls"}, false},
		{"-12 sessions", []string{"metrics.sessions"}, false},
		{"+12 sessions", []string{"metrics.sessions"}, false},
		{"−12 sessions", []string{"metrics.sessions"}, false},
		{".12 sessions", []string{"metrics.sessions"}, false},
		{"12.0 sessions", []string{"metrics.sessions"}, false},
		{"12,120 sessions", []string{"metrics.sessions", "metrics.tool_calls"}, false},
		{"12 / 120", []string{"metrics.sessions", "metrics.tool_calls"}, true},
		{"９９ sessions", []string{"metrics.sessions"}, false},
	} {
		err := validateInsightsPassage(insightsPassage{Text: tc.text, Cites: tc.cites}, insightsEditorialTextRunes, reportTestDocument().Snapshot, evidence)
		if (err == nil) != tc.valid {
			t.Errorf("%q -> %v", tc.text, err)
		}
	}
}

func TestInsightsEditorialOptionsRAMAndModelCache(t *testing.T) {
	d, _, roots := seedEditorialHost(t)
	var calls atomic.Int64
	d.director.pool = fakeCompanionPool{supports: func(h string) bool { return h == "codex" }, exec: func(context.Context, CompanionEphemeralRequest) (string, error) { calls.Add(1); return "", nil }}
	// A poisoned config path must never be consulted by the request.
	d.config = &ConfigBackend{Options: wsconfig.Options{CacheHome: filepath.Join(t.TempDir(), "missing")}}
	before := wsstate.FileIOCounters()
	var ops atomic.Int64
	hook := func(string) { ops.Add(1) }
	insightsReportFileHook.Store(&hook)
	insightsFileHook.Store(&hook)
	defer insightsReportFileHook.Store(nil)
	defer insightsFileHook.Store(nil)
	for _, target := range []string{"/api/insights/llm/options", "/api/insights/llm/options?range=30d&workspace=" + roots[0]} {
		w := reportRequest(t, d, "GET", target, "")
		var options insightsLLMOptions
		if err := json.Unmarshal(w.Body.Bytes(), &options); err != nil {
			t.Fatal(err)
		}
		if w.Code != 200 || len(options.Harnesses) != 1 || options.Default != "codex" || options.Harnesses[0].Model != "chosen-model" || options.Estimate.InputTokens <= 0 || options.Estimate.OutputCapTokens != insightsOutputCapTokens || options.Estimate.Seconds <= 0 {
			t.Fatalf("options=%+v status=%d", options, w.Code)
		}
	}
	after := wsstate.FileIOCounters()
	if !reflect.DeepEqual(before, after) || ops.Load() != 0 || calls.Load() != 0 {
		t.Fatalf("options I/O before=%v after=%v hooks=%d calls=%d", before, after, ops.Load(), calls.Load())
	}
	if w := reportRequest(t, d, "GET", "/api/insights/llm/options?range=bad", ""); w.Code != 400 {
		t.Fatal(w.Code)
	}
	if w := reportRequest(t, d, "GET", "/api/insights/llm/options?workspace=unknown", ""); w.Code != 400 {
		t.Fatal(w.Code)
	}
	w := httptest.NewRecorder()
	d.handleInsightsLLMOptions(w, httptest.NewRequest("POST", "/api/insights/llm/options", nil))
	if w.Code != 405 {
		t.Fatal(w.Code)
	}
	t.Log("2 LLM options requests: 0 file reads/stats/writes/process spawns; 0 runner calls (wrapper and wsstate counters unchanged)")
}

func TestInsightsEditorialPromptDownstreamBoundary(t *testing.T) {
	// Same ticket/commit guard as TestCompanionStudioPromptNavigation, plus the
	// shipped-surface path and vocabulary checks.
	if regexp.MustCompile(`\b26[0-9]{4}-[a-z]|\b[0-9a-f]{7,40}\b`).MatchString(insightsReportWriter) {
		t.Fatal("repository ticket or commit in prompt")
	}
	for _, leak := range []string{"devenv", "Werkschaft", "agents-plugin/", "agents-plugin-tool/", "agents-plugin-wsflow/", "ai-docs/manuals/", "/api/insights", "/insights", "lead-run", "skill-authoring"} {
		if strings.Contains(insightsReportWriter, leak) {
			t.Errorf("prompt leaks %q", leak)
		}
	}
}
func TestInsightsEditorialEscapingAndMetaCSP(t *testing.T) {
	doc := reportTestDocument()
	pack := insightsEvidencePack{Snapshot: doc.Snapshot, Metrics: map[string]string{"metrics.sessions": "12"}}
	doc.SchemaVersion = 2
	editorial := editorialFixture(pack)
	editorial.Sections[0].Summary = insightsPassage{Text: "<img src=x onerror=evil()>", Cites: []string{}}
	doc.Editorial = &editorial
	doc.Generation = &insightsReportGeneration{Harness: "codex", Model: "model"}
	doc.Sections = []string{"01", "02", "03", "04", "05", "06", "07", "08", "snapshot"}
	doc.Snapshot.Friction = append(doc.Snapshot.Friction, InsightsFriction{Kind: "keyword"})
	raw, csp, _, err := renderInsightsReport(doc, insightsReportPrivacy{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("<img src=x")) || !bytes.Contains(raw, []byte("&lt;img")) || bytes.Contains(raw, []byte("{0}")) || bytes.Contains(raw, []byte("2026-12-05T")) {
		t.Fatal("unescaped text, placeholder or raw timestamp")
	}
	root, _ := html.Parse(bytes.NewReader(raw))
	var check func(*html.Node)
	check = func(n *html.Node) {
		if n.Data == "meta" && insightsNodeAttr(n, "http-equiv") == "Content-Security-Policy" {
			if strings.Contains(insightsNodeAttr(n, "content"), "frame-ancestors") {
				t.Fatal("frame ancestors in meta CSP")
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			check(c)
		}
	}
	check(root)
	if !strings.Contains(csp, "frame-ancestors 'self'") {
		t.Fatal("frame header lost ancestor restriction")
	}
}

func TestInsightsEditorialRoutingRefresh(t *testing.T) {
	d, _, _ := seedEditorialHost(t)
	opts := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
	set := func(harness, model string) {
		t.Helper()
		if _, err := wsconfig.SetGlobalAgentsTierForHarness(opts, "medium", "", model, harness, "high"); err != nil {
			t.Fatal(err)
		}
	}
	set("codex", "codex-medium")
	set("claude", "claude-medium")
	d.harnesses["unconfigured"] = HarnessTraits{}
	d.director.pool = fakeCompanionPool{supports: func(h string) bool { return h != "claude" }}
	d.config = &ConfigBackend{Options: opts, LoadCompanion: func() (CompanionConfig, error) { return CompanionConfig{Lang: "Korean"}, nil }}
	if err := d.refreshCompanion(); err != nil {
		t.Fatal(err)
	}
	choices := d.insightsLLMChoices()
	if len(choices.Harnesses) != 1 || choices.Harnesses[0].Model != "codex-medium" || choices.Harnesses[0].Effort != "high" {
		t.Fatalf("intersection/resolution: %+v", choices)
	}
	set("codex", "updated-medium")
	if got := d.insightsLLMChoices().Harnesses[0].Model; got != "codex-medium" {
		t.Fatal("request reread configuration", got)
	}
	if err := d.refreshCompanion(); err != nil {
		t.Fatal(err)
	}
	if got := d.insightsLLMChoices().Harnesses[0].Model; got != "updated-medium" {
		t.Fatal("refresh did not publish routing", got)
	}
}

func TestInsightsEditorialOptionsRegisteredOnDaemonMux(t *testing.T) {
	f := startPageFixture(t)
	request := authRequest("GET", "/api/insights/llm/options", "")
	request.AddCookie(authCookie(t, f.d))
	response := authServe(f.d, request)
	if response.Code != 200 || !strings.Contains(response.Body.String(), `"output_cap_tokens":8000`) {
		t.Fatalf("options route: %d %s", response.Code, response.Body.String())
	}
}

func TestInsightsEditorialDefaultFollowsLatestLead(t *testing.T) {
	d, _, _ := seedEditorialHost(t)
	d.director.pool = fakeCompanionPool{supports: func(string) bool { return true }}
	d.insightsReports.harnesses = append(d.insightsReports.harnesses, insightsLLMHarness{ID: "claude", Label: "claude", Model: "claude-medium"})
	d.index = NewIndex(IndexOptions{})
	now := time.Now()
	d.index.sessions = map[string]*indexEntry{
		"old":    {session: Session{Registration: Registration{ReplyID: "old", Harness: "codex"}, SnapshotUpdatedAt: now.Add(-time.Hour)}},
		"latest": {session: Session{Registration: Registration{ReplyID: "latest", Harness: "claude"}, SnapshotUpdatedAt: now}},
		"worker": {session: Session{Registration: Registration{ReplyID: "worker", ParentReplyID: "latest", Harness: "codex"}, SnapshotUpdatedAt: now.Add(time.Minute)}},
	}
	if got := d.insightsLLMChoices().Default; got != "claude" {
		t.Fatalf("latest lead default=%s", got)
	}
	d.index.sessions["latest"].session.LastCallAt = now.Add(2 * time.Minute).Format(time.RFC3339Nano)
	d.index.sessions["old"].session.SnapshotUpdatedAt = now.Add(3 * time.Minute)
	if got := d.insightsLLMChoices().Default; got != "codex" {
		t.Fatalf("activity change default=%s", got)
	}
}

func TestInsightsEditorialTimeoutCoversEstimate(t *testing.T) {
	pack := insightsEvidencePack{Metrics: map[string]string{"payload": strings.Repeat("x", insightsEvidencePackBytes-1024)}}
	estimate := insightsEstimate(pack)
	if insightsReportTimeout < time.Duration(estimate.Seconds)*time.Second+time.Minute {
		t.Fatalf("timeout %v does not cover %ds estimate plus a minute", insightsReportTimeout, estimate.Seconds)
	}
	jobs, err := os.ReadFile("../../frontend/src/lib/insights/jobs.ts")
	if err != nil {
		t.Fatal(err)
	}
	match := regexp.MustCompile("LLM_POLL_MAX = ([0-9]+)").FindSubmatch(jobs)
	if len(match) != 2 {
		t.Fatal("missing frontend poll bound")
	}
	polls, err := strconv.Atoi(string(match[1]))
	if err != nil || time.Duration(polls-5)*time.Second < insightsReportTimeout+30*time.Second {
		t.Fatalf("poll bound %d cannot cover timeout %v and rendering margin: %v", polls, insightsReportTimeout, err)
	}
}

func TestInsightsEditorialQuotationPrivacyClassification(t *testing.T) {
	for _, tc := range []struct {
		text     string
		fullOnly bool
	}{
		{"don't repeat the user's words", false},
		{"The users' work continues", false},
		{"'private raw complaint'", true},
		{"don't repeat 'the user's words'", true},
		{"“private raw complaint”", true},
	} {
		t.Run(tc.text, func(t *testing.T) {
			if got := insightsPassageView(insightsPassage{Text: tc.text}, nil).FullOnly; got != tc.fullOnly {
				t.Errorf("full-only=%v; want %v", got, tc.fullOnly)
			}
		})
	}
}

func TestInsightsEditorialCallFailurePreservesRedactedCause(t *testing.T) {
	d, _, _ := seedEditorialHost(t)
	var log syncBuffer
	d.log = &log
	const secret = "sk-ant-fixturesecret12345"
	d.director.pool = fakeCompanionPool{exec: func(_ context.Context, _ CompanionEphemeralRequest) (string, error) {
		return "", fmt.Errorf("Authentication required: token=%s", secret)
	}}
	response := reportRequest(t, d, "POST", "/api/insights/jobs", `{"llm":true,"harness":"codex"}`)
	if response.Code != 202 {
		t.Fatalf("POST %d %s", response.Code, response.Body.String())
	}
	var started map[string]string
	if err := json.Unmarshal(response.Body.Bytes(), &started); err != nil {
		t.Fatal(err)
	}
	job := waitReportJob(t, d, started["job_id"])
	getResp := reportRequest(t, d, "GET", "/api/insights/jobs/"+started["job_id"], "")
	if getResp.Code != 200 {
		t.Fatalf("GET %d %s", getResp.Code, getResp.Body.String())
	}
	var returned insightsReportJob
	if err := json.Unmarshal(getResp.Body.Bytes(), &returned); err != nil {
		t.Fatal(err)
	}
	logged := log.String()
	if !strings.Contains(logged, "Authentication required") || strings.Contains(logged, secret) || !strings.Contains(logged, wsredact.Mask) {
		t.Fatalf("log cause missing or not redacted: %q", logged)
	}
	for _, got := range []insightsReportJob{job, returned} {
		if got.Status != "failed" || got.ReportID != "" {
			t.Fatalf("unexpected job status: %+v", got)
		}
		if !strings.Contains(got.Reason, "editorial call failed:") || !strings.Contains(got.Reason, "Authentication required") {
			t.Fatalf("missing wrapped cause in reason: %q", got.Reason)
		}
		if strings.Contains(got.Reason, secret) || !strings.Contains(got.Reason, wsredact.Mask) {
			t.Fatalf("secret not redacted in reason: %q", got.Reason)
		}
	}
}

package wsdashboard

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsinsights"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsredact"
)

//go:embed assets/insights-report-writer.txt
var insightsReportWriter string

const insightsEvidenceCacheItems = 4096 // RAM-only, redacted excerpts; reloaded by ring backfill.
const (
	insightsInputBytesPerToken    = 3
	insightsInputTokensPerSecond  = 1000
	insightsOutputTokensPerSecond = 40
	insightsReportTimeoutMargin   = time.Minute
)

// The call budget covers the largest admitted pack and the full output cap.
var insightsReportTimeout = time.Duration(insightsEstimateSeconds(insightsEstimateInputTokens(insightsEvidencePackBytes)))*time.Second + insightsReportTimeoutMargin

type insightsEvidenceCandidate struct {
	evidence  insightsEvidence
	workspace string
	at        int64
	score     int
	sessionID string
}
type insightsLLMHarness struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Model    string `json:"model"`
	Effort   string `json:"effort"`
	provider string
	language string
}
type insightsLLMEstimate struct {
	InputTokens     int `json:"input_tokens"`
	OutputCapTokens int `json:"output_cap_tokens"`
	Seconds         int `json:"seconds"`
}
type insightsLLMOptions struct {
	Harnesses []insightsLLMHarness `json:"harnesses"`
	Default   string               `json:"default"`
	Estimate  insightsLLMEstimate  `json:"estimate"`
}

// Called at startup and by the existing configuration-change notification,
// never by an options or job HTTP read. HarnessTiers may read configuration.
func (d *Daemon) refreshInsightsLLMTiers() {
	h := d.insightsReports
	if h == nil {
		return
	}
	choices := []insightsLLMHarness{}
	if d.director.pool != nil {
		for harness := range d.harnesses {
			if !d.director.pool.SupportsHarness(harness) {
				continue
			}
			tiers, err := wsconfig.HarnessTiers(d.companionOptions(), harness)
			if err != nil {
				continue
			}
			slot, ok := tiers["medium"]
			if !ok || slot.Model == "" || slot.Backend != "" && slot.Backend != harness {
				continue
			}
			choices = append(choices, insightsLLMHarness{ID: harness, Label: harness, Model: slot.Model, Effort: slot.Effort, provider: slot.Provider})
		}
	}
	sort.Slice(choices, func(i, j int) bool { return choices[i].ID < choices[j].ID })
	h.mu.Lock()
	h.harnesses = choices
	h.mu.Unlock()
}

// Evidence is a bounded RAM projection of the rings already ingested for
// metrics. It is not persisted separately (Type 1 rings remain authoritative).
// Failure signals rank before ordinary user input; successful replies/turns
// are highlight candidates. Recency breaks ties, then source ref.
func rememberInsightsEvidence(h *insightsHost, session wsinsights.Session, records []wslive.RingRecord) {
	h.evidenceMu.Lock()
	defer h.evidenceMu.Unlock()
	if h.evidence == nil {
		h.evidence = map[string]insightsEvidenceCandidate{}
	}
	for _, r := range records {
		kind, score := "", 0
		switch r.Kind {
		case wslive.RingCompact:
			if r.CompactFailed {
				kind, score = "friction", 5
			}
		case wslive.RingTools:
			if r.Tools != nil && r.Tools.Failed > 0 {
				kind, score = "friction", 4
			}
		case wslive.RingWake:
			if r.Cause == "background_exit" && (strings.Contains(r.Text, "exited with code ") && !strings.Contains(r.Text, "exited with code 0") || strings.Contains(r.Text, "failed to start:") || strings.Contains(r.Text, "was ended by signal") || strings.Contains(r.Text, "was lost:")) {
				kind, score = "friction", 4
			}
		case wslive.RingUser:
			kind, score = "friction", 1
		case wslive.RingReply, wslive.RingTurn:
			if r.Failed > 0 {
				kind, score = "friction", 3
			} else {
				kind, score = "highlight", 2
			}
		}
		text := strings.TrimSpace(r.Text)
		if kind == "" || text == "" {
			continue
		}
		// Redact BEFORE capping; truncation must not turn a secret into an
		// unrecognizable credential fragment.
		text = wsredact.Secrets(text)
		runes := []rune(text)
		if len(runes) > insightsEvidenceQuoteRunes {
			text = string(runes[:insightsEvidenceQuoteRunes])
		}
		ref := wsredact.Secrets(session.ID + "/" + r.Name)
		h.evidence[ref] = insightsEvidenceCandidate{evidence: insightsEvidence{Kind: kind, SourceRef: ref, Date: r.At.UTC().Format("2006-01-02"), Time: r.At.UTC().Format("15:04"), Quote: text}, workspace: session.Workspace, at: r.At.UnixMilli(), score: score, sessionID: session.ID}
	}
	if len(h.evidence) > insightsEvidenceCacheItems {
		entries := make([]insightsEvidenceCandidate, 0, len(h.evidence))
		for _, v := range h.evidence {
			entries = append(entries, v)
		}
		sort.Slice(entries, func(i, j int) bool {
			if entries[i].at != entries[j].at {
				return entries[i].at > entries[j].at
			}
			return entries[i].evidence.SourceRef < entries[j].evidence.SourceRef
		})
		keep := map[string]insightsEvidenceCandidate{}
		for _, v := range entries[:insightsEvidenceCacheItems] {
			keep[v.evidence.SourceRef] = v
		}
		for ref, ev := range h.evidence {
			if _, ok := keep[ref]; !ok {
				if h.evidenceEpoch == nil {
					h.evidenceEpoch = map[string]uint64{}
				}
				h.evidenceEpoch[ev.sessionID]++
				delete(h.evidenceHydrated, ev.sessionID)
			}
		}
		h.evidence = keep
	}
}

func (d *Daemon) insightsEvidencePack(snapshot InsightsOverview) (insightsEvidencePack, error) {
	pack := insightsEvidencePack{Snapshot: redactInsightsReportSnapshot(snapshot), Evidence: []insightsEvidence{}, Metrics: map[string]string{}}
	// Expose the exact renderer spelling, including nullable unavailable values.
	var walk func(reflect.Value, string)
	walk = func(v reflect.Value, key string) {
		if !v.IsValid() {
			return
		}
		if value, ok := insightsReportMetric(snapshot, key); ok {
			pack.Metrics[key] = value
			return
		}
		if v.Kind() == reflect.Pointer {
			if v.IsNil() {
				return
			}
			v = v.Elem()
		}
		switch v.Kind() {
		case reflect.Struct:
			typ := v.Type()
			for i := 0; i < v.NumField(); i++ {
				f := typ.Field(i)
				tag := strings.Split(f.Tag.Get("json"), ",")[0]
				if f.Anonymous && tag == "" {
					walk(v.Field(i), key)
					continue
				}
				if tag == "" || tag == "-" {
					continue
				}
				path := tag
				if key != "" {
					path = key + "." + tag
				}
				walk(v.Field(i), path)
			}
		case reflect.Slice, reflect.Array:
			for i := 0; i < v.Len(); i++ {
				walk(v.Index(i), key+"."+strconv.Itoa(i))
			}
		}
	}
	walk(reflect.ValueOf(snapshot), "")
	if d.insights != nil {
		h := d.insights
		labels := map[string]string{}
		for _, w := range snapshot.Workspaces {
			if snapshot.Workspace == "" || snapshot.Workspace == w.Key {
				labels[w.Key] = w.Label
			}
		}
		candidates := []insightsEvidenceCandidate{}
		h.evidenceMu.RLock()
		for _, candidate := range h.evidence {
			if _, ok := labels[candidate.workspace]; !ok {
				continue
			}
			if candidate.at < snapshot.SinceMs || candidate.at > snapshot.UntilMs {
				continue
			}
			candidates = append(candidates, candidate)
		}
		h.evidenceMu.RUnlock()
		sort.Slice(candidates, func(i, j int) bool {
			if candidates[i].score != candidates[j].score {
				return candidates[i].score > candidates[j].score
			}
			if candidates[i].at != candidates[j].at {
				return candidates[i].at > candidates[j].at
			}
			return candidates[i].evidence.SourceRef < candidates[j].evidence.SourceRef
		})
		counts := map[string]int{}
		for _, candidate := range candidates {
			ev := candidate.evidence
			if counts[ev.Kind] >= insightsEvidencePerKind {
				continue
			}
			counts[ev.Kind]++
			ev.ID = fmt.Sprintf("e%03d", len(pack.Evidence)+1)
			ev.Workspace = wsredact.Secrets(labels[candidate.workspace])
			pack.Evidence = append(pack.Evidence, ev)
		}
	}
	raw, err := json.Marshal(pack)
	if err != nil {
		return pack, err
	}
	if len(raw) > insightsEvidencePackBytes {
		return pack, fmt.Errorf("evidence pack exceeds %d bytes; narrow the report scope", insightsEvidencePackBytes)
	}
	return pack, nil
}

func (d *Daemon) insightsLLMChoices() insightsLLMOptions {
	out := insightsLLMOptions{Harnesses: []insightsLLMHarness{}}
	if d.insightsReports == nil {
		return out
	}
	h := d.insightsReports
	h.mu.RLock()
	for _, option := range h.harnesses {
		if d.director.pool != nil && d.director.pool.SupportsHarness(option.ID) {
			out.Harnesses = append(out.Harnesses, option)
		}
	}
	h.mu.RUnlock()
	latest := time.Time{}
	if d.index != nil {
		for _, s := range d.index.Sessions() {
			if s.ParentReplyID != "" {
				continue
			}
			if rec, ok := d.agentRecord(s.ReplyID); ok && !rec.Lead {
				continue
			}
			at := s.SnapshotUpdatedAt
			for _, stamp := range []string{s.LastCallAt, s.RegisteredAt} {
				if t, err := time.Parse(time.RFC3339Nano, stamp); err == nil && t.After(at) {
					at = t
				}
			}
			for _, option := range out.Harnesses {
				if option.ID == s.Harness && at.After(latest) {
					out.Default = option.ID
					latest = at
				}
			}
		}
	}
	if out.Default == "" && len(out.Harnesses) > 0 {
		out.Default = out.Harnesses[0].ID
	}
	return out
}
func insightsEstimate(pack insightsEvidencePack) insightsLLMEstimate {
	raw, _ := json.Marshal(pack)
	// Conservative multilingual estimate: UTF-8 bytes / 3, rounded up.
	// Seconds are a planning estimate at 40 output tokens/s plus input at 1000/s.
	input := insightsEstimateInputTokens(len(raw))
	return insightsLLMEstimate{InputTokens: input, OutputCapTokens: insightsOutputCapTokens, Seconds: insightsEstimateSeconds(input)}
}
func insightsEstimateInputTokens(packBytes int) int {
	return (packBytes + len(insightsReportWriter) + insightsInputBytesPerToken - 1) / insightsInputBytesPerToken
}
func insightsEstimateSeconds(inputTokens int) int {
	return (inputTokens+insightsInputTokensPerSecond-1)/insightsInputTokensPerSecond +
		(insightsOutputCapTokens+insightsOutputTokensPerSecond-1)/insightsOutputTokensPerSecond
}
func (d *Daemon) handleInsightsLLMOptions(w http.ResponseWriter, r *http.Request) {
	if !readMethod(w, r) {
		return
	}
	q := r.URL.Query()
	window := q.Get("range")
	if window == "" {
		window = "7d"
	}
	if window != "7d" && window != "30d" && window != "all" {
		insightsReportError(w, r, 400, "invalid_request", "invalid_request")
		return
	}
	snapshot := d.insightsOverview(window, "all", q.Get("workspace"), time.Now())
	if q.Get("workspace") != "" {
		found := false
		for _, ws := range snapshot.Workspaces {
			if ws.Key == q.Get("workspace") {
				found = true
			}
		}
		if !found {
			insightsReportError(w, r, 400, "invalid_request", "invalid_request")
			return
		}
	}
	pack, err := d.insightsEvidencePack(snapshot)
	if err != nil {
		insightsReportError(w, r, 400, "evidence_limit", "invalid_request")
		return
	}
	options := d.insightsLLMChoices()
	options.Estimate = insightsEstimate(pack)
	insightsReportJSON(w, 200, options)
}

func (d *Daemon) writeInsightsEditorial(doc *insightsReportDocument, pack insightsEvidencePack, choice insightsLLMHarness) error {
	language := choice.language
	if strings.TrimSpace(language) == "" {
		language = "English"
	}
	payload := struct {
		Language string               `json:"language"`
		Pack     insightsEvidencePack `json:"pack"`
	}{Language: language, Pack: pack}
	raw, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal editorial payload: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), insightsReportTimeout)
	defer cancel()
	// Shutdown already joins accepted jobs. Cancellation also releases a call
	// promptly when the daemon stop channel closes.
	go func() {
		select {
		case <-d.stop:
			cancel()
		case <-ctx.Done():
		}
	}()
	reply, err := d.director.pool.Execute(ctx, CompanionEphemeralRequest{
		Harness: choice.ID, Model: choice.Model, Effort: choice.Effort, Provider: choice.provider,
		Mode: CompanionModeOneShot, MaxTokens: insightsOutputCapTokens, MaxTurns: 1,
		SystemPrompt: insightsReportWriter, Prompt: string(raw), Timeout: insightsReportTimeout,
		Role: "insights", Tier: "medium", Session: doc.ID,
	})
	if err != nil {
		return fmt.Errorf("editorial call failed: %w", err)
	}
	editorial, err := decodeInsightsEditorial(reply, pack)
	if err != nil {
		return err
	}
	editorial = redactInsightsEditorial(editorial)
	if err = editorial.validate(pack); err != nil {
		return err
	}
	doc.SchemaVersion = insightsEditorialVersion
	doc.Editorial = editorial
	doc.Evidence = pack.Evidence
	doc.Generation = &insightsReportGeneration{Harness: choice.ID, Model: choice.Model, Effort: choice.Effort, Language: language}
	// The pool finishes its call-log entry synchronously before Execute returns.
	// The unique report id avoids selecting another concurrent call's usage.
	if d.ephemeralCalls != nil {
		for _, call := range d.ephemeralCalls.List(doc.ID).Calls {
			if call.Role == "insights" && call.Session == doc.ID && call.Harness == choice.ID && call.Model == choice.Model && call.Usage != nil {
				u := call.Usage
				doc.Generation.Tokens = &wsmeta.InsightsReportTokens{Input: u.Input, Output: u.Output, CacheRead: u.CacheRead, CacheWrite: u.CacheWrite}
				break
			}
		}
	}
	return nil
}

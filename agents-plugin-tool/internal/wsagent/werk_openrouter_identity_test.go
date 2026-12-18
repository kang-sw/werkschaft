package wsagent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

const (
	werkOpenRouterFixtureKeyA  = "fixture-werk-openrouter-key-alpha"
	werkOpenRouterFixtureKeyB  = "fixture-werk-openrouter-key-beta"
	werkOpenRouterFixtureModel = "deepseek/deepseek-v4.1-flash-1214"
)

func newWerkOpenRouterManualLoop(provider, model, account string, ephemeral bool, onUsage func(wsdashboard.WerkUsageDelta)) *werkLoop {
	p := &werkLoop{
		ctx:         context.Background(),
		events:      make(chan Event, 32),
		mapper:      newWerkMapper("werk-openrouter-session"),
		projectRoot: "/fixture-werk-root",
		provider:    provider,
		ephemeral:   ephemeral,
		onUsage:     onUsage,
	}
	p.mapper.usageProvider = provider
	p.mapper.usageModel = model
	p.mapper.usageEphemeral = ephemeral
	p.setTurnAccount(account)
	return p
}

func emitWerkOpenRouterUsage(t *testing.T, p *werkLoop, line werk.Line) []TokenUsageDelta {
	t.Helper()
	p.emit(line)
	var out []TokenUsageDelta
	for {
		select {
		case ev := <-p.events:
			out = append(out, ev.TokenUsages...)
		default:
			return out
		}
	}
}

func TestWerkOpenRouterFingerprintUsageLineAndAccountKey(t *testing.T) {
	t.Parallel()
	fpA := wscred.OpenRouterFingerprint(werkOpenRouterFixtureKeyA)
	if fpA == "" || len(fpA) != 64 {
		t.Fatalf("fixture fingerprint = %q", fpA)
	}
	p := newWerkOpenRouterManualLoop("openrouter", werkOpenRouterFixtureModel, "slot-openrouter-7", false, nil)
	deltas := emitWerkOpenRouterUsage(t, p, werk.Line{
		T: werk.LineUsage, Turn: 1, Response: "resp-werk-1", Model: werkOpenRouterFixtureModel,
		InputTokens: 100, OutputTokens: 10, At: 1_700_000_000_000,
		OpenRouterFingerprint: fpA,
	})
	if len(deltas) != 1 {
		t.Fatalf("usage deltas = %d, want 1: %+v", len(deltas), deltas)
	}
	d := deltas[0]
	if d.OpenRouterFingerprint != fpA || d.AccountKey != "slot-openrouter-7" ||
		d.Provider != "openrouter" || d.Model != "openrouter/"+werkOpenRouterFixtureModel ||
		d.EventKind != werkUsageEventMessage || d.Werk == nil {
		t.Fatalf("usage delta attribution = %+v", d)
	}
	rawDelta, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	for _, banned := range []string{fpA, werkOpenRouterFixtureKeyA, "OpenRouterFingerprint", "openrouter_fingerprint"} {
		if strings.Contains(string(rawDelta), banned) {
			t.Fatalf("marshaled token delta leaks %q: %s", banned, rawDelta)
		}
	}

	// Legacy lines without a fingerprint stay unattributed but keep their slot.
	legacy := emitWerkOpenRouterUsage(t, p, werk.Line{
		T: werk.LineUsage, Turn: 2, Response: "resp-werk-legacy", Model: werkOpenRouterFixtureModel,
		InputTokens: 50, OutputTokens: 5, At: 1_700_000_001_000,
	})
	if len(legacy) != 1 || legacy[0].OpenRouterFingerprint != "" || legacy[0].AccountKey != "slot-openrouter-7" {
		t.Fatalf("legacy delta = %+v", legacy)
	}

	// A non-OpenRouter provider never carries an OpenRouter fingerprint.
	openAI := newWerkOpenRouterManualLoop("openai", "gpt-5.4", "client-slot", false, nil)
	openAIDeltas := emitWerkOpenRouterUsage(t, openAI, werk.Line{
		T: werk.LineUsage, Turn: 1, Response: "resp-openai", Model: "gpt-5.4",
		InputTokens: 100, OutputTokens: 10, At: 1_700_000_002_000,
		OpenRouterFingerprint: fpA,
	})
	if len(openAIDeltas) != 1 || openAIDeltas[0].OpenRouterFingerprint != "" ||
		openAIDeltas[0].Provider != "openai" || openAIDeltas[0].AccountKey != "client-slot" {
		t.Fatalf("openai delta carried an OpenRouter fingerprint: %+v", openAIDeltas)
	}
}

func TestWerkOpenRouterFingerprintValidation(t *testing.T) {
	t.Parallel()
	invalid := []struct {
		name        string
		fingerprint string
	}{
		{name: "absent"},
		{name: "empty", fingerprint: ""},
		{name: "short", fingerprint: strings.Repeat("a", 63)},
		{name: "long", fingerprint: strings.Repeat("a", 65)},
		{name: "uppercase", fingerprint: strings.Repeat("A", 64)},
		{name: "nonhex", fingerprint: strings.Repeat("g", 64)},
		{name: "leading_space", fingerprint: " " + strings.Repeat("a", 64)},
		{name: "trailing_newline", fingerprint: strings.Repeat("a", 64) + "\n"},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			p := newWerkOpenRouterManualLoop("openrouter", werkOpenRouterFixtureModel, "slot-1", false, nil)
			deltas := emitWerkOpenRouterUsage(t, p, werk.Line{
				T: werk.LineUsage, Response: "resp-invalid-" + tc.name, Model: werkOpenRouterFixtureModel,
				InputTokens: 10, OutputTokens: 2, At: 1_700_000_000_000,
				OpenRouterFingerprint: tc.fingerprint,
			})
			if len(deltas) != 1 || deltas[0].OpenRouterFingerprint != "" {
				t.Fatalf("invalid fingerprint %q accepted: %+v", tc.fingerprint, deltas)
			}
		})
	}
}

func TestWerkOpenRouterFingerprintCompactionReplayAndEphemeral(t *testing.T) {
	t.Parallel()
	fpA := wscred.OpenRouterFingerprint(werkOpenRouterFixtureKeyA)
	fpB := wscred.OpenRouterFingerprint(werkOpenRouterFixtureKeyB)
	base := int64(1_700_000_000_000)
	p := newWerkOpenRouterManualLoop("openrouter", werkOpenRouterFixtureModel, "slot-pinned", false, nil)

	msgLine := werk.Line{
		T: werk.LineUsage, Turn: 1, Response: "resp-same", Model: werkOpenRouterFixtureModel,
		InputTokens: 10, OutputTokens: 5, At: base, OpenRouterFingerprint: fpA,
	}
	msg := emitWerkOpenRouterUsage(t, p, msgLine)
	if len(msg) != 1 || msg[0].OpenRouterFingerprint != fpA || msg[0].EventID == "" ||
		msg[0].EventKind != werkUsageEventMessage || msg[0].AccountKey != "slot-pinned" {
		t.Fatalf("message delta = %+v", msg)
	}
	msgReplayLine := msgLine
	msgReplayLine.Replayed = true
	msgReplay := emitWerkOpenRouterUsage(t, p, msgReplayLine)
	if len(msgReplay) != 1 || msgReplay[0].EventID != msg[0].EventID ||
		msgReplay[0].OpenRouterFingerprint != fpA || msgReplay[0].AccountKey != "slot-pinned" {
		t.Fatalf("replayed message delta = %+v, want id %q fp %q", msgReplay, msg[0].EventID, fpA)
	}

	compLine := werk.Line{
		T: werk.LineUsage, Compaction: true, Response: "resp-same", Model: werkOpenRouterFixtureModel,
		InputTokens: 8, OutputTokens: 2, At: base + 1, OpenRouterFingerprint: fpB,
	}
	comp := emitWerkOpenRouterUsage(t, p, compLine)
	if len(comp) != 1 || comp[0].OpenRouterFingerprint != fpB ||
		comp[0].EventKind != werkUsageEventCompaction || comp[0].EventID == msg[0].EventID ||
		comp[0].AccountKey != "slot-pinned" {
		t.Fatalf("compaction delta = %+v", comp)
	}
	compReplayLine := compLine
	compReplayLine.Replayed = true
	compReplay := emitWerkOpenRouterUsage(t, p, compReplayLine)
	if len(compReplay) != 1 || compReplay[0].EventID != comp[0].EventID ||
		compReplay[0].OpenRouterFingerprint != fpB || compReplay[0].AccountKey != "slot-pinned" {
		t.Fatalf("replayed compaction delta = %+v", compReplay)
	}

	noID := werk.Line{
		T: werk.LineUsage, Turn: 2, Model: werkOpenRouterFixtureModel,
		InputTokens: 6, OutputTokens: 3, At: base + 2, OpenRouterFingerprint: fpA,
	}
	noIDLive := emitWerkOpenRouterUsage(t, p, noID)
	if len(noIDLive) != 1 || noIDLive[0].EventID == "" || noIDLive[0].OpenRouterFingerprint != fpA {
		t.Fatalf("no-id live delta = %+v", noIDLive)
	}
	noIDReplayLine := noID
	noIDReplayLine.Replayed = true
	noIDReplay := emitWerkOpenRouterUsage(t, p, noIDReplayLine)
	if len(noIDReplay) != 1 || noIDReplay[0].EventID != "" || noIDReplay[0].OpenRouterFingerprint != fpA {
		t.Fatalf("no-id replayed delta = %+v", noIDReplay)
	}

	var callbacks atomic.Int32
	ephemeral := newWerkOpenRouterManualLoop("openrouter", werkOpenRouterFixtureModel, "slot-ephemeral", true, func(wsdashboard.WerkUsageDelta) {
		callbacks.Add(1)
	})
	eph := emitWerkOpenRouterUsage(t, ephemeral, msgLine)
	if len(eph) != 1 || eph[0].OpenRouterFingerprint != fpA || eph[0].ProjectRoot != "" ||
		eph[0].AccountKey != "slot-ephemeral" {
		t.Fatalf("ephemeral delta = %+v", eph)
	}
	if callbacks.Load() != 0 {
		t.Fatalf("ephemeral loop invoked %d cost callbacks", callbacks.Load())
	}

	// Fingerprint attribution is transient: serialized lines, audit records,
	// and journaled responses never carry it or the raw key.
	rawLine, err := json.Marshal(msgLine)
	if err != nil {
		t.Fatal(err)
	}
	for _, banned := range []string{fpA, werkOpenRouterFixtureKeyA, "OpenRouterFingerprint", "openrouter_fingerprint"} {
		if strings.Contains(string(rawLine), banned) {
			t.Fatalf("serialized usage line leaks %q: %s", banned, rawLine)
		}
	}
	parsed, err := werk.ParseLine(rawLine)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.OpenRouterFingerprint != "" {
		t.Fatalf("parsed line retained transient fingerprint %q", parsed.OpenRouterFingerprint)
	}
	audit := newWerkAudit("audit-werk-or")
	recognized, _, evs := audit.mapLine(rawLine, time.UnixMilli(base))
	if !recognized || len(evs) == 0 {
		t.Fatalf("audit map line recognized=%v events=%d", recognized, len(evs))
	}
	for _, ev := range evs {
		for _, banned := range []string{fpA, werkOpenRouterFixtureKeyA, "OpenRouterFingerprint", "openrouter_fingerprint"} {
			if strings.Contains(ev.ev.Out, banned) {
				t.Fatalf("audit output leaks %q: %s", banned, ev.ev.Out)
			}
		}
	}
	rawResp, err := json.Marshal(werk.Response{ID: "resp-werk-1", OpenRouterFingerprint: fpA})
	if err != nil {
		t.Fatal(err)
	}
	for _, banned := range []string{fpA, werkOpenRouterFixtureKeyA, "OpenRouterFingerprint", "openrouter_fingerprint"} {
		if strings.Contains(string(rawResp), banned) {
			t.Fatalf("serialized response leaks %q: %s", banned, rawResp)
		}
	}
}

func TestWerkOpenRouterFingerprintActualClientRotation(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var auths []string
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/responses" {
			t.Errorf("unexpected path %q", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		mu.Lock()
		auths = append(auths, r.Header.Get("Authorization"))
		mu.Unlock()
		n := requests.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		item := `{"type":"message","id":"msg_` + fmt.Sprint(n) + `","role":"assistant","content":[{"type":"output_text","text":"done"}]}`
		fmt.Fprintf(w, "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp-werk-%d\",\"model\":%q,\"status\":\"completed\",\"output\":[%s],\"usage\":{\"input_tokens\":20,\"output_tokens\":5}}}\n\n",
			n, werkOpenRouterFixtureModel, item)
	}))
	t.Cleanup(srv.Close)

	keys := []string{werkOpenRouterFixtureKeyA, werkOpenRouterFixtureKeyB}
	var next atomic.Int32
	client := &werk.Client{
		BaseURL: srv.URL, Provider: wscred.ProviderOpenRouter, HTTP: srv.Client(),
		Token: func(context.Context) (string, error) {
			i := int(next.Add(1)) - 1
			return keys[i%len(keys)], nil
		},
	}
	dir := t.TempDir()
	spec := StartSpec{
		Dir: dir, Root: dir, Env: []string{"HOME=" + dir, "USERPROFILE=" + dir},
		Ephemeral: true, Provider: string(wscred.ProviderOpenRouter),
		Model: werkOpenRouterFixtureModel, PermissionLevel: PermissionReadOnly,
	}
	var callbacks atomic.Int32
	loop, err := startWerkLoopWithHooks(
		context.Background(), spec, client,
		func() string { return "slot-bound-ephemeral" },
		func(wsdashboard.WerkUsageDelta) { callbacks.Add(1) },
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = loop.Close() })

	first := werkUsageTurn(t, loop, "first")
	second := werkUsageTurn(t, loop, "second")
	if len(first) != 1 || len(second) != 1 {
		t.Fatalf("actual client usage counts = %d/%d, want 1/1", len(first), len(second))
	}
	fpA := wscred.OpenRouterFingerprint(werkOpenRouterFixtureKeyA)
	fpB := wscred.OpenRouterFingerprint(werkOpenRouterFixtureKeyB)
	if first[0].OpenRouterFingerprint != fpA || second[0].OpenRouterFingerprint != fpB {
		t.Fatalf("actual client fingerprints = %q/%q, want %q/%q", first[0].OpenRouterFingerprint, second[0].OpenRouterFingerprint, fpA, fpB)
	}
	for i, d := range []TokenUsageDelta{first[0], second[0]} {
		if d.AccountKey != "slot-bound-ephemeral" || d.ProjectRoot != "" ||
			d.Provider != "openrouter" || d.Model != "openrouter/"+werkOpenRouterFixtureModel ||
			d.EventKind != werkUsageEventMessage || d.EventID == "" {
			t.Fatalf("actual client delta %d = %+v", i, d)
		}
	}
	if callbacks.Load() != 0 {
		t.Fatalf("ephemeral actual-client loop called cost callback %d times", callbacks.Load())
	}
	mu.Lock()
	gotAuths := append([]string(nil), auths...)
	mu.Unlock()
	if len(gotAuths) != 2 || gotAuths[0] != "Bearer "+werkOpenRouterFixtureKeyA || gotAuths[1] != "Bearer "+werkOpenRouterFixtureKeyB {
		t.Fatalf("actual client sent authorizations = %v", gotAuths)
	}
	raw, err := json.Marshal([]TokenUsageDelta{first[0], second[0]})
	if err != nil {
		t.Fatal(err)
	}
	for _, banned := range []string{
		werkOpenRouterFixtureKeyA, werkOpenRouterFixtureKeyB, fpA, fpB,
		"OpenRouterFingerprint", "openrouter_fingerprint",
	} {
		if strings.Contains(string(raw), banned) {
			t.Fatalf("live delta JSON leaks %q: %s", banned, raw)
		}
	}
}

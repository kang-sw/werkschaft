package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wspricing"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const (
	usageTelemetryPath    = "/rail/usage/telemetry"
	telemetryHourMs       = int64(time.Hour / time.Millisecond)
	telemetryWorkspace    = "acct-private-workspace"
	telemetryClient       = "oaiapp_private_active"
	telemetryFormerClient = "oaiapp_private_former"
	telemetryEmail        = "private-user@example.invalid"
)

func newUsageTelemetryFixture(t *testing.T, opts wsmeta.Options) (*Daemon, int64) {
	t.Helper()
	s, _, clock := sessionUsageFixture(t, opts)
	now := clock.Load()
	s.harnesses = testHarnessTraits()
	s.explicitHome = s.home
	// A present Claude file avoids even the platform keychain fallback.
	usageWrite(t, filepath.Join(s.home, ".claude", ".credentials.json"), "{}")
	writeCodexAuth(t, filepath.Join(s.home, ".codex"), telemetryWorkspace)
	s.gpt.AsOf = now
	s.lastQuery = time.Now()
	s.client.Transport = usageRoundTrip(func(*http.Request) (*http.Response, error) {
		t.Error("unexpected telemetry network probe")
		return nil, errors.New("unexpected probe")
	})
	d := authFixture(t)
	d.planUsage, d.harnesses = s, s.harnesses
	return d, now
}

func recordTelemetryTurn(s *planUsageStore, event, harness, account, model string, at, input int64) {
	s.recordTokenUsage(HarnessTokenUsageDelta{
		ReplyID: "reply", EventID: event, AtMs: at, Harness: harness, AccountKey: account, Model: model, Input: input,
	})
}

func telemetryCustom(start, end int64) string {
	return fmt.Sprintf("startMs=%d&endMs=%d", start, end)
}

func checkTelemetryPrivacy(t *testing.T, body string) {
	t.Helper()
	for _, secret := range []string{telemetryWorkspace, telemetryClient, telemetryFormerClient, telemetryEmail,
		"codex-access-token", wscred.AccountMatchToken(telemetryWorkspace)} {
		if secret != "" && strings.Contains(body, secret) {
			t.Fatalf("private identity %q in usage response", secret)
		}
	}
}

// Decode the new contract independently of the server's JSON tags.
type usageRangeWire struct {
	StartMs   int64                               `json:"startMs"`
	EndMs     int64                               `json:"endMs"`
	Pricing   wspricing.Metadata                  `json:"pricing"`
	Harnesses map[string]tokenMatrixRollingWindow `json:"harnesses"`
}

type usageSlotWire struct {
	ID         string           `json:"id"`
	Harness    string           `json:"harness"`
	Label      string           `json:"label"`
	Historical bool             `json:"historical"`
	Unified    bool             `json:"unified"`
	Resets     map[string]int64 `json:"resets"`
}

func fetchTelemetry(t *testing.T, d *Daemon, query string, status int) usageRangeWire {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, usageTelemetryPath, nil)
	r.URL.RawQuery = query
	w := httptest.NewRecorder()
	d.handlePlanUsageTelemetry(w, r)
	if w.Code != status || w.Header().Get("Cache-Control") != "no-store" || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("GET %q = %d %v %s, want %d no-store JSON", query, w.Code, w.Header(), w.Body, status)
	}
	checkTelemetryPrivacy(t, w.Body.String())
	if status != http.StatusOK {
		var failure map[string]string
		if err := json.Unmarshal(w.Body.Bytes(), &failure); err != nil || len(failure) != 1 || failure["error"] == "" {
			t.Fatalf("expected JSON error for %q, got %s", query, w.Body)
		}
		return usageRangeWire{}
	}
	var result usageRangeWire
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Pricing != wspricing.Builtin().Metadata() || result.Harnesses == nil {
		t.Fatalf("missing harness map or incorrect pricing metadata: %s", w.Body)
	}
	for h, window := range result.Harnesses {
		if window.StartMs != result.StartMs || window.EndMs != result.EndMs || window.Models == nil {
			t.Fatalf("invalid %s window: %s", h, w.Body)
		}
	}
	return result
}

func checkTelemetryWindow(t *testing.T, d *Daemon, query string, start, end int64, inputs map[string]int64) usageRangeWire {
	t.Helper()
	got := fetchTelemetry(t, d, query, http.StatusOK)
	if got.StartMs != start || got.EndMs != end || len(got.Harnesses) != len(inputs) {
		t.Fatalf("%q = %+v, want [%d,%d) with inputs %v", query, got, start, end, inputs)
	}
	for h, want := range inputs {
		if window, ok := got.Harnesses[h]; !ok || window.Totals.Input != want {
			t.Fatalf("%q %s = %+v, want input %d", query, h, window, want)
		}
	}
	return got
}

// Decode hourly tuples as slices. A [6]int64 would silently discard extra fields.
type usageTelemetryHistory struct {
	Slots         []usageSlotWire
	SchemaVersion int
	Harnesses     map[string]struct {
		Hourly  [][]int64
		Rolling map[string]tokenMatrixRollingWindow
	}
}

func readTelemetryHistory(t *testing.T, w *httptest.ResponseRecorder) usageTelemetryHistory {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("usage history status %d: %s", w.Code, w.Body)
	}
	checkTelemetryPrivacy(t, w.Body.String())
	var body struct{ TokenMatrix usageTelemetryHistory }
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	m := body.TokenMatrix
	if m.SchemaVersion != 1 || len(m.Slots) == 0 {
		t.Fatalf("missing history slots or changed schema: %s", w.Body)
	}
	ids := map[string]bool{}
	for _, slot := range m.Slots {
		if slot.ID == "" || ids[slot.ID] || slot.Label == "" || slot.ID == slot.Label || slot.Harness == "" {
			t.Fatalf("invalid or duplicate choice: %+v", slot)
		}
		ids[slot.ID] = true
	}
	return m
}

func telemetryHistory(t *testing.T, d *Daemon) usageTelemetryHistory {
	t.Helper()
	w := httptest.NewRecorder()
	d.handlePlanUsage(w, httptest.NewRequest(http.MethodGet, "/rail/usage?history=1", nil))
	return readTelemetryHistory(t, w)
}

func (m usageTelemetryHistory) choice(t *testing.T, harness, label string, historical bool) usageSlotWire {
	t.Helper()
	var found usageSlotWire
	for _, slot := range m.Slots {
		if slot.Harness == harness && slot.Label == label && slot.Historical == historical {
			if found.ID != "" {
				t.Fatalf("duplicate slot %s/%s", harness, label)
			}
			found = slot
		}
	}
	if found.ID == "" {
		t.Fatalf("missing %s/%s historical=%t in %+v", harness, label, historical, m.Slots)
	}
	return found
}

func telemetrySlotParam(slot usageSlotWire) string {
	return "slot=" + url.QueryEscape(slot.ID)
}

func TestTelemetryHistoryRAMOnlyAndRolling(t *testing.T) {
	// Hold the metadata store lock inside a write. A history implementation
	// that starts a ledger read cannot finish until the write is released.
	entered, release := make(chan struct{}), make(chan struct{})
	var armed atomic.Bool
	d, now := newUsageTelemetryFixture(t, wsmeta.Options{Observe: func(stage string) {
		if stage == "before-commit" && armed.Swap(false) {
			close(entered)
			<-release
		}
	}})
	s := d.planUsage
	registry := wscred.NewAccountSlotRegistry(filepath.Join(s.home, wscred.AccountSlotsFileName))
	t.Cleanup(registry.Close)
	if _, err := registry.AddSlot(wscred.AccountSlot{Harness: "pi-rpc", ID: "pi-work", ConfigDir: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	if err := registry.SetActive("pi-rpc", "pi-work"); err != nil {
		t.Fatal(err)
	}
	s.accountSlots = registry
	s.seedSlots()
	s.recordTokenUsage(HarnessTokenUsageDelta{ReplyID: "reply", EventID: "one", Harness: "pi", AccountKey: "pi-work",
		Model: "first", AtMs: now - 1, Input: 10, Output: 2, CacheRead: 3, CacheWrite: 4})
	recordTelemetryTurn(s, "two", "pi-rpc", "pi-work", "second", now-2, 5)
	recordTelemetryTurn(s, "old", "codex", "retired", "first", now-35*24*telemetryHourMs-1, 88)
	recordTelemetryTurn(s, "edge", "codex", "removed", "first", now-35*24*telemetryHourMs, 7)
	// Warm the existing credential memo before counting added reads.
	s.entries()
	var reads atomic.Int64
	s.readFile = func(string) ([]byte, error) { reads.Add(1); return nil, os.ErrNotExist }
	s.statFile = func(string) (os.FileInfo, error) { reads.Add(1); return nil, os.ErrNotExist }

	armed.Store(true)
	writeDone := make(chan struct{})
	var done chan struct{}
	var writeErr error
	go func() {
		defer close(writeDone)
		writeErr = s.meta.FlushHarnessTokenUsage(context.Background(), wsmeta.HarnessTokenUsageFlush{SessionPruneBeforeMs: 1})
	}()
	defer func() {
		close(release)
		if done != nil {
			wstestutil.WaitSignal(t, "history reader finished", done)
		}
		wstestutil.WaitSignal(t, "metadata writer finished", writeDone)
		if writeErr != nil {
			t.Error(writeErr)
		}
	}()
	wstestutil.WaitSignal(t, "metadata writer holds store", entered)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/rail/usage?history=1", nil)
	done = make(chan struct{})
	go func() {
		defer close(done)
		d.handlePlanUsage(w, req)
	}()
	wstestutil.WaitSignal(t, "history served from RAM while metadata is busy", done)
	m := readTelemetryHistory(t, w)
	// The only hourly payload in history is the legacy sparse grid.
	var wire struct{ TokenMatrix map[string]json.RawMessage }
	if err := json.Unmarshal(w.Body.Bytes(), &wire); err != nil {
		t.Fatal(err)
	}
	var harnesses map[string]map[string]json.RawMessage
	if err := json.Unmarshal(wire.TokenMatrix["harnesses"], &harnesses); err != nil {
		t.Fatal(err)
	}
	for k := range wire.TokenMatrix {
		if strings.Contains(strings.ToLower(k), "hour") && k != "hourlyStart" && k != "hourlyCount" {
			t.Errorf("unexpected hourly data in tokenMatrix.%s", k)
		}
	}
	for h, fields := range harnesses {
		for k := range fields {
			if strings.Contains(strings.ToLower(k), "hour") && k != "hourly" {
				t.Errorf("unexpected hourly data in %s.%s", h, k)
			}
		}
	}
	if reads.Load() != 0 {
		t.Fatalf("history performed %d file reads/stats", reads.Load())
	}
	m.choice(t, "pi-rpc", "pi-work", false)
	m.choice(t, "codex", "removed", true)
	for _, slot := range m.Slots {
		if slot.Label == "retired" {
			t.Fatal("slot older than the exact 35-day cutoff")
		}
	}
	pi := m.Harnesses["pi-rpc"]
	if len(pi.Hourly) != 1 || !slices.Equal(pi.Hourly[0], []int64{839, 15, 2, 3, 4, 2}) {
		t.Fatalf("legacy sparse hourly rows = %v", pi.Hourly)
	}
	for _, period := range []string{"3h", "24h", "7d", "35d"} {
		if w := pi.Rolling[period]; w.Totals.Input != 15 || len(w.Models) != 2 {
			t.Errorf("history rolling %s = %+v", period, w)
		}
	}
}

func TestTelemetryReplayAndPricing(t *testing.T) {
	var commits atomic.Int64
	d, now := newUsageTelemetryFixture(t, wsmeta.Options{Observe: func(stage string) {
		if stage == "before-commit" {
			commits.Add(1)
		}
	}})
	s := d.planUsage
	start, end := now-1234567, now-1234
	const model = "claude-sonnet-4-6"
	s.recordTokenUsage(HarnessTokenUsageDelta{ReplyID: "reply", EventID: "inside", Harness: "claude", Model: model,
		AtMs: start, Input: 1000000, Output: 20, CacheRead: 30, CacheWrite: 40})
	recordTelemetryTurn(s, "outside", "claude", "", model, start-1, 900)
	recordTelemetryTurn(s, "at-end", "claude", "", model, end, 901)
	if err := s.flushTokenUsage(context.Background()); err != nil {
		t.Fatal(err)
	}
	before := commits.Load()
	// Exercise actual eviction without creating thousands of unrelated ledger rows.
	s.mu.Lock()
	for i := 0; i < sessionUsageRecentCap; i++ {
		s.sessionUsage.remember(fmt.Sprint(i))
	}
	s.mu.Unlock()
	recordTelemetryTurn(s, "inside", "claude", "", model, start+1, 902)
	recordTelemetryTurn(s, "outside", "claude", "", model, start+1, 903)
	recordTelemetryTurn(s, "fresh", "claude", "", model, end-1, 5)
	recordTelemetryTurn(s, "pending-end", "claude", "", model, end, 904)
	recordTelemetryTurn(s, "pending-before", "claude", "", model, start-1, 905)
	recordTelemetryTurn(s, "unknown1", "claude", "slot-a", "unlisted", start, 7)
	recordTelemetryTurn(s, "unknown2", "claude", "slot-b", "unlisted", start+1, 11)
	s.mu.Lock()
	inside, outside := s.sessionPending["inside"], s.sessionPending["outside"]
	s.mu.Unlock()
	if inside.InputTokens != 902 || outside.InputTokens != 903 {
		t.Fatalf("replays did not reach pending: %+v %+v", inside, outside)
	}

	query := telemetryCustom(start, end)
	got := checkTelemetryWindow(t, d, query, start, end, map[string]int64{"claude": 1000023})
	window := got.Harnesses["claude"]
	price := wspricing.EstimateBuiltin(model, wspricing.Tokens{Input: 1000005, Output: 20, CacheRead: 30, CacheWrite: 40})
	totals := window.Totals
	if totals.Turns != 4 || totals.Output != 20 || totals.CacheRead != 30 || totals.CacheWrite != 40 ||
		totals.PricedTokens != 1000095 || totals.UnpricedTokens != 18 || totals.UnmatchedModelRows != 1 ||
		price.PricedUSD <= 0 || math.Abs(totals.PricedUSD-price.PricedUSD) > 1e-12 {
		t.Fatalf("range totals = %+v, expected price %+v", totals, price)
	}
	if len(window.Models) != 2 || window.Models[0].Model != model || window.Models[0].Input != 1000005 ||
		window.Models[0].PricedUSD != totals.PricedUSD || window.Models[1].Model != "unlisted" ||
		window.Models[1].UnmatchedModelRows != 1 || window.Models[1].UnpricedTokens != 18 {
		t.Fatalf("priced and unpriced models = %+v", window.Models)
	}
	checkTelemetryWindow(t, d, telemetryCustom(end+1, now), end+1, now, nil)
	if commits.Load() != before {
		t.Fatal("GET committed to the usage store")
	}
	if err := s.flushTokenUsage(context.Background()); err != nil {
		t.Fatal(err)
	}
	after := fetchTelemetry(t, d, query, http.StatusOK).Harnesses["claude"]
	if after.Totals != totals || !slices.Equal(after.Models, window.Models) {
		t.Fatalf("second flush changed telemetry: %+v vs %+v", after, window)
	}
}

func TestTelemetryHealthyResetAndSlotPresets(t *testing.T) {
	d, now := newUsageTelemetryFixture(t, wsmeta.Options{})
	s := d.planUsage
	at := now + 2*telemetryHourMs + 12345
	start := at - 5*telemetryHourMs
	s.gpt.Windows = []planUsageWindow{
		{Kind: "seven_day", Percent: 99, ResetsAt: now + 4*24*telemetryHourMs},
		{Kind: "five_hour", Percent: 12, ResetsAt: at},
	}
	recordTelemetryTurn(s, "start", "codex", "", "gpt-5.4", start, 2)
	recordTelemetryTurn(s, "before", "codex", "default", "gpt-5.4", start-1, 5)
	recordTelemetryTurn(s, "last", "codex", "default", "gpt-5.4", now-1, 3)
	recordTelemetryTurn(s, "end", "codex", "", "gpt-5.4", now, 90)
	recordTelemetryTurn(s, "other", "codex", "deleted", "gpt-5.4", start, 100)
	recordTelemetryTurn(s, "day", "codex", "", "gpt-5.4", now-24*telemetryHourMs, 7)
	recordTelemetryTurn(s, "week", "codex", "", "gpt-5.4", now-7*24*telemetryHourMs, 11)
	recordTelemetryTurn(s, "edge", "codex", "", "gpt-5.4", now-35*24*telemetryHourMs, 13)
	m := telemetryHistory(t, d)
	slot := m.choice(t, "codex", "default", false)
	if !maps.Equal(slot.Resets, map[string]int64{"five_hour": at}) {
		t.Fatalf("wrong healthy five-hour choice: %+v", slot)
	}
	param := telemetrySlotParam(slot)
	checkTelemetryWindow(t, d, param+"&reset=1", start, now, map[string]int64{"codex": 5})
	for _, tc := range []struct {
		key          string
		hours, input int64
	}{{"3h", 3, 10}, {"24h", 24, 17}, {"7d", 7 * 24, 28}, {"35d", 35 * 24, 41}} {
		checkTelemetryWindow(t, d, param+"&preset="+tc.key, now-tc.hours*telemetryHourMs, now, map[string]int64{"codex": tc.input})
	}
	// Resolve the server's current window on each request, including expiry.
	s.gpt.Windows[1].ResetsAt = at + 1
	checkTelemetryWindow(t, d, param+"&reset=1", start+1, now, map[string]int64{"codex": 3})
	s.gpt.Windows[1].ResetsAt = now
	fetchTelemetry(t, d, param+"&reset=1", http.StatusBadRequest)
}

func TestTelemetryAgyGroupResetAliasesAndScope(t *testing.T) {
	d, now := newUsageTelemetryFixture(t, wsmeta.Options{})
	s := d.planUsage
	gemini, claude := now-4*telemetryHourMs+321, now-2*telemetryHourMs+654
	s.agyGroups = []planUsageEntry{
		{Group: "gemini", Windows: []planUsageWindow{
			{Kind: "five_hour", Percent: 8, ResetsAt: gemini + 5*telemetryHourMs},
			{Kind: "seven_day", Percent: 100, ResetsAt: now + 6*24*telemetryHourMs},
		}},
		{Group: "claude_gpt", Windows: []planUsageWindow{
			{Kind: "seven_day", Percent: 90, ResetsAt: now + 3*24*telemetryHourMs},
			{Kind: "five_hour", Percent: 22, ResetsAt: claude + 5*telemetryHourMs},
		}},
	}
	for _, tc := range []struct {
		model, group string
		input        int64
	}{
		{"  Gemini-Pro ", "gemini", 1}, {"other", "gemini", 2},
		{"vendor/CLAUDE-sonnet", "claude_gpt", 4}, {"alias-GpT", "claude_gpt", 8},
		{" O1-preview ", "claude_gpt", 16}, {"o3-mini", "claude_gpt", 32}, {"O4", "claude_gpt", 64},
	} {
		if got := agyModelGroupKey(tc.model); got != tc.group {
			t.Fatalf("quota classification for %q = %s, want %s", tc.model, got, tc.group)
		}
		recordTelemetryTurn(s, tc.model, "agy", "", tc.model, claude, tc.input)
	}
	recordTelemetryTurn(s, "early", "agy", "", "gemini-flash", gemini, 128)
	recordTelemetryTurn(s, "early-other", "agy", "", "gpt-5.4", claude-1, 256)
	recordTelemetryTurn(s, "before", "agy", "", "gemini-flash", gemini-1, 512)
	recordTelemetryTurn(s, "other-account", "agy", "work", "gemini-flash", claude, 1024)
	recordTelemetryTurn(s, "end", "agy", "", "o3-mini", now, 2048)
	slot := telemetryHistory(t, d).choice(t, "agy", "default", false)
	if !maps.Equal(slot.Resets, map[string]int64{"gemini": gemini + 5*telemetryHourMs, "claude_gpt": claude + 5*telemetryHourMs}) {
		t.Fatalf("AgY reset map = %+v", slot.Resets)
	}
	param := telemetrySlotParam(slot) + "&reset=1&group="
	for _, tc := range []struct {
		query        string
		start, input int64
	}{
		{"gemini", gemini, 131}, {"claude_gpt", claude, 124},
		{"gemini&scope=all", gemini, 511}, {"claude_gpt&scope=all", claude, 127},
	} {
		checkTelemetryWindow(t, d, param+tc.query, tc.start, now, map[string]int64{"agy": tc.input})
	}
	s.agyGroups[1].Windows[1].Disabled = true
	fetchTelemetry(t, d, param+"claude_gpt&scope=all", http.StatusBadRequest)
	checkTelemetryWindow(t, d, param+"gemini", gemini, now, map[string]int64{"agy": 131})
}

func TestTelemetryActiveUnionHistoricalAndPrivateSlots(t *testing.T) {
	d, now := newUsageTelemetryFixture(t, wsmeta.Options{})
	s := d.planUsage
	s.gptSlotID = "work"
	at := now + telemetryHourMs + 789
	s.gpt.Windows = []planUsageWindow{{Kind: "five_hour", Percent: 7, ResetsAt: at}}
	identity := &fakeOpenAIUsageStore{identity: wscred.OpenAIUsageIdentity{
		Configured: true, ClientID: telemetryClient, MaskedLabel: "pr***@example.invalid",
		MatchToken: wscred.AccountMatchToken(telemetryWorkspace),
	}}
	s.credentials = identity
	for _, row := range []struct {
		harness, account string
		input            int64
	}{
		{"codex", "work", 1}, {"werk", telemetryClient, 2},
		{"codex", "", 4}, {"codex", "default", 8}, {"codex", "deleted", 16},
		{"werk", telemetryFormerClient, 32}, {"werk", "", 64}, {"codex", telemetryEmail, 128},
	} {
		recordTelemetryTurn(s, fmt.Sprint(row.input), row.harness, row.account, "gpt-5.4", now-1, row.input)
	}
	if err := s.flushTokenUsage(context.Background()); err != nil {
		t.Fatal(err)
	}
	m := telemetryHistory(t, d)
	work := m.choice(t, "codex", "work", false)
	if !work.Unified || work.Resets["five_hour"] != at {
		t.Fatalf("active match = %+v", work)
	}
	query := telemetryCustom(now-2, now)
	checkTelemetryWindow(t, d, query, now-2, now, map[string]int64{"codex": 157, "werk": 98})
	checkTelemetryWindow(t, d, query+"&"+telemetrySlotParam(work), now-2, now, map[string]int64{"codex": 1, "werk": 2})
	checkTelemetryWindow(t, d, "reset=1&"+telemetrySlotParam(work), at-5*telemetryHourMs, now, map[string]int64{"codex": 1, "werk": 2})

	history := map[int64]usageSlotWire{}
	for _, slot := range m.Slots {
		if slot.Harness == "werk" && !slot.Historical && !strings.Contains(slot.Label, "OpenRouter") {
			t.Fatalf("active Werk account listed again outside union: %+v", slot)
		}
		if !slot.Historical {
			continue
		}
		if slot.Unified || len(slot.Resets) != 0 {
			t.Fatalf("historical choice inherited active quota: %+v", slot)
		}
		got := fetchTelemetry(t, d, query+"&"+telemetrySlotParam(slot), http.StatusOK)
		if len(got.Harnesses) != 1 {
			t.Fatalf("historical choice crossed harnesses: %+v", got)
		}
		history[got.Harnesses[slot.Harness].Totals.Input] = slot
	}
	former, private := history[32], history[128]
	if len(history) != 4 || history[12].Harness != "codex" || history[12].Label != "default" ||
		history[16].Harness != "codex" || history[16].Label != "deleted" ||
		former.Harness != "werk" || len(former.Label) > 16 ||
		private.Harness != "codex" || len(private.Label) > 16 {
		t.Fatalf("historical choices by input = %+v", history)
	}

	// The same visible account label with a different workspace must split
	// the previously unified selection, even with the original opaque token.
	identity.mu.Lock()
	identity.identity.MatchToken = wscred.AccountMatchToken("different-workspace")
	identity.mu.Unlock()
	checkTelemetryWindow(t, d, query+"&"+telemetrySlotParam(work), now-2, now, map[string]int64{"codex": 1})
	split := telemetryHistory(t, d)
	if split.choice(t, "codex", "work", false).Unified || split.choice(t, "werk", former.Label, true).ID != former.ID {
		t.Fatalf("split identity or pseudonym changed unexpectedly: %+v", split.Slots)
	}
	var separate usageSlotWire
	for _, slot := range split.Slots {
		if slot.Harness == "werk" && !slot.Historical && !strings.Contains(slot.Label, "OpenRouter") {
			separate = slot
		}
	}
	if split.choice(t, "codex", private.Label, true).ID != private.ID {
		t.Fatal("historical Codex pseudonym changed")
	}
	if separate.ID == "" || separate.Unified || len(separate.Label) > 16 || separate.Label == former.Label {
		t.Fatalf("missing distinct private Werk choice: %+v", split.Slots)
	}
	checkTelemetryWindow(t, d, query+"&"+telemetrySlotParam(separate), now-2, now, map[string]int64{"werk": 2})
	fetchTelemetry(t, d, query+"&slot="+telemetryClient, http.StatusBadRequest)
	if identity.calls.Load() != 0 {
		t.Fatal("telemetry probed a provider")
	}
}

func TestTelemetryValidationAndDisabledChoices(t *testing.T) {
	d, now := newUsageTelemetryFixture(t, wsmeta.Options{})
	s := d.planUsage
	cutoff := now - 35*24*telemetryHourMs
	recordTelemetryTurn(s, "edge", "codex", "", "gpt-5.4", cutoff, 2)
	// Neither the stale cached default nor the seven-day window supplies a reset.
	s.slotSnapshots = map[slotKey]planUsageEntry{
		{harness: "codex", slotID: "default"}: {Windows: []planUsageWindow{{Kind: "five_hour", Percent: 15, ResetsAt: now + telemetryHourMs}}},
	}
	s.gpt.Windows = []planUsageWindow{{Kind: "seven_day", Percent: 95, ResetsAt: now + telemetryHourMs}}
	s.agyGroups = []planUsageEntry{{Group: "gemini", Windows: []planUsageWindow{{Kind: "five_hour", Percent: 10, ResetsAt: now + telemetryHourMs}}}}
	m := telemetryHistory(t, d)
	for _, h := range []string{"codex", "pi-rpc", "claude", "werk"} {
		var choice usageSlotWire
		for _, slot := range m.Slots {
			if slot.Harness == h && !slot.Historical {
				choice = slot
			}
		}
		if choice.ID == "" || len(choice.Resets) != 0 || (h == "werk" && !strings.Contains(choice.Label, "OpenRouter")) {
			t.Fatalf("missing or enabled idle choice for %s: %+v", h, m.Slots)
		}
		fetchTelemetry(t, d, telemetrySlotParam(choice)+"&reset=1", http.StatusBadRequest)
	}
	s.gpt.Windows = append(s.gpt.Windows, planUsageWindow{Kind: "five_hour", Percent: 10, ResetsAt: now + telemetryHourMs})
	valid := telemetryCustom(cutoff, now)
	checkTelemetryWindow(t, d, valid, cutoff, now, map[string]int64{"codex": 2})
	slot := telemetrySlotParam(m.choice(t, "codex", "default", false))
	agy := telemetrySlotParam(m.choice(t, "agy", "default", false))
	reset := agy + "&reset=1"
	for _, q := range []string{
		"", "startMs=1", "endMs=2", "reset=1", "preset=3h", slot, valid + "&slot=", valid + "&slot=default",
		telemetryCustom(0, now), telemetryCustom(-1, now), telemetryCustom(now, now), telemetryCustom(now, cutoff),
		telemetryCustom(cutoff-1, now), telemetryCustom(cutoff, now+1),
		"startMs=1.5&endMs=2", "startMs=x&endMs=2", "startMs=1&endMs=9223372036854775808",
		strings.Replace(valid, "startMs=", "startMs=%2B", 1), strings.Replace(valid, "&", "&&", 1),
		"&" + valid, valid + "&", valid + "&bad=%zz", valid + "&unknown=1", valid + "&startMs=1", valid + "&endMs=1",
		valid + "&group=gemini", valid + "&scope=all", valid + "&" + slot + "&preset=3h",
		valid + "&" + reset + "&group=gemini", slot + "&preset=1h", slot + "&preset=3h&" + slot,
		slot + "&preset=3h&preset=3h", slot + "&preset=3h&scope=all", reset + "&preset=3h&group=gemini",
		agy + "&reset=0&group=gemini", reset, reset + "&group=unknown", reset + "&group=claude_gpt",
		reset + "&group=gemini&group=gemini", reset + "&group=gemini&reset=1", reset + "&group=gemini&scope=some",
		reset + "&group=gemini&scope=all&scope=all", slot + "&reset=1&group=gemini", slot + "&reset=1&scope=all",
	} {
		fetchTelemetry(t, d, q, http.StatusBadRequest)
	}
}

func TestTelemetryAccessMethodAndUnavailable(t *testing.T) {
	d, now := newUsageTelemetryFixture(t, wsmeta.Options{})
	query := telemetryCustom(now-1000, now)
	for _, target := range []string{"/rail/usage", usageTelemetryPath + "?" + query} {
		r := authRequest(http.MethodGet, target, "")
		if w := authServe(d, r); w.Code != http.StatusUnauthorized {
			t.Fatalf("unguarded %s: %d", target, w.Code)
		}
		r.AddCookie(authCookie(t, d))
		if w := authServe(d, r); w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("authenticated %s: %d %v %s", target, w.Code, w.Header(), w.Body)
		}
	}
	for _, method := range []string{http.MethodPost, http.MethodHead, http.MethodDelete} {
		w := httptest.NewRecorder()
		d.handlePlanUsageTelemetry(w, httptest.NewRequest(method, usageTelemetryPath+"?"+query, nil))
		if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != "GET" || w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: %d %v", method, w.Code, w.Header())
		}
	}
	fetchTelemetry(t, &Daemon{}, query, http.StatusServiceUnavailable)
	fetchTelemetry(t, &Daemon{planUsage: &planUsageStore{}}, query, http.StatusServiceUnavailable)
	if err := d.planUsage.meta.Close(); err != nil {
		t.Fatal(err)
	}
	fetchTelemetry(t, d, query, http.StatusServiceUnavailable)
}

type telemetryHistorySwitchStore struct {
	*fakeOpenAIUsageStore
	onSecond func()
	lookups  int
}

// The second lookup is werkHistoryView's callback, after entries capture and
// before tokenMatrixView takes the usage lock. Run the switch synchronously so
// the interleaving has no scheduler, timer, or goroutine lifetime dependency.
func (f *telemetryHistorySwitchStore) ActiveOpenAIUsageIdentity() wscred.OpenAIUsageIdentity {
	f.lookups++
	if f.lookups == 2 && f.onSecond != nil {
		switchAccount := f.onSecond
		f.onSecond = nil
		switchAccount()
	}
	return f.fakeOpenAIUsageStore.ActiveOpenAIUsageIdentity()
}

func TestTelemetryHistoryAccountSwitchSnapshot(t *testing.T) {
	for _, agyOnly := range []bool{false, true} {
		name := "CodexWerk"
		if agyOnly {
			name = "AgyIndependent"
		}
		t.Run(name, func(t *testing.T) {
			d, now := newUsageTelemetryFixture(t, wsmeta.Options{})
			s := d.planUsage
			registry := wscred.NewAccountSlotRegistry(filepath.Join(s.home, wscred.AccountSlotsFileName))
			t.Cleanup(registry.Close)
			dirs := map[string]string{}
			for _, id := range []string{"account-a", "account-b"} {
				dir := t.TempDir()
				dirs[id] = dir
				workspace := telemetryWorkspace
				if id == "account-b" {
					workspace = "unrelated-workspace"
				}
				writeCodexAuth(t, dir, workspace)
				if _, err := registry.AddSlot(wscred.AccountSlot{Harness: "codex", ID: id, ConfigDir: dir}); err != nil {
					t.Fatal(err)
				}
			}
			if err := registry.SetActive("codex", "account-a"); err != nil {
				t.Fatal(err)
			}
			s.accountSlots = registry
			s.seedSlots()
			atA, atB := now+telemetryHourMs, now+2*telemetryHourMs
			s.gpt.Windows = []planUsageWindow{{Kind: "five_hour", Percent: 7, ResetsAt: atA}}
			identity := &telemetryHistorySwitchStore{fakeOpenAIUsageStore: &fakeOpenAIUsageStore{
				identity: wscred.OpenAIUsageIdentity{Configured: true, ClientID: telemetryClient,
					MatchToken: wscred.AccountMatchToken(telemetryWorkspace)},
			}}
			s.credentials = identity
			s.mu.Lock()
			if agyOnly {
				s.syncAgySlotLocked("account-a", dirs["account-a"])
			}
			s.agyGroups = []planUsageEntry{{Group: "gemini", Windows: []planUsageWindow{
				{Kind: "five_hour", Percent: 8, ResetsAt: atA},
			}}}
			s.mu.Unlock()
			recordTelemetryTurn(s, "werk", "werk", telemetryClient, "gpt-5.4", now-1, 2)

			// Compare entries AND all slot identities/reset clocks from a single
			// response against the complete before/after snapshots.
			snapshot := func() (string, usageTelemetryHistory) {
				t.Helper()
				raw, err := json.Marshal(d.buildPlanUsagePayload(true))
				if err != nil {
					t.Fatal(err)
				}
				var body struct {
					Entries     json.RawMessage
					TokenMatrix usageTelemetryHistory
				}
				if err := json.Unmarshal(raw, &body); err != nil {
					t.Fatal(err)
				}
				slots, err := json.Marshal(body.TokenMatrix.Slots)
				if err != nil {
					t.Fatal(err)
				}
				return string(body.Entries) + string(slots), body.TokenMatrix
			}
			before, initial := snapshot()
			if slot := initial.choice(t, "codex", "account-a", false); !slot.Unified || slot.Resets["five_hour"] != atA {
				t.Fatalf("fixture must begin unified with A reset: %+v", slot)
			}
			generation := s.detectGeneration
			identity.lookups = 0
			switched := false
			identity.onSecond = func() {
				switched = true
				if agyOnly {
					s.mu.Lock()
					defer s.mu.Unlock()
					s.syncAgySlotLocked("account-b", dirs["account-b"])
					if s.detectGeneration != generation {
						t.Fatal("independent AgY switch changed detectGeneration")
					}
					return
				}
				if err := registry.SetActive("codex", "account-b"); err != nil {
					t.Fatal(err)
				}
				s.invalidateSlots()
				s.mu.Lock()
				s.gpt.Windows = []planUsageWindow{{Kind: "five_hour", Percent: 17, ResetsAt: atB}}
				s.mu.Unlock()
			}
			t.Cleanup(func() { identity.onSecond = nil })
			during, mixed := snapshot()
			if !switched {
				t.Fatal("history did not reach the controlled second credential lookup")
			}
			after, next := snapshot()
			if agyOnly {
				b := next.choice(t, "agy", "account-b", false)
				if len(b.Resets) != 0 {
					t.Errorf("next AgY B inherited outgoing resets: %+v", b)
				}
				a := next.choice(t, "agy", "account-a", true)
				if a.Resets["gemini"] != atA {
					t.Errorf("outgoing AgY A reset not retained: %+v", a)
				}
			} else {
				b := next.choice(t, "codex", "account-b", false)
				if b.Unified || b.Resets["five_hour"] != atB {
					t.Errorf("next B has wrong union/reset: %+v", b)
				}
				separate := false
				for _, slot := range next.Slots {
					if slot.Harness == "werk" && !slot.Historical && !strings.Contains(slot.Label, "OpenRouter") {
						separate = true
					}
				}
				if !separate {
					t.Errorf("next snapshot hid separate Werk option: %+v", next.Slots)
				}
			}
			if during != before && during != after {
				t.Errorf("history combined outgoing entries with incoming slot projection; slots=%+v", mixed.Slots)
			}
		})
	}
}

func newTelemetrySwitchFixture(t *testing.T, harness string) (*Daemon, *telemetryHistorySwitchStore, int64) {
	t.Helper()
	d, now := newUsageTelemetryFixture(t, wsmeta.Options{})
	s := d.planUsage
	registry := wscred.NewAccountSlotRegistry(filepath.Join(s.home, wscred.AccountSlotsFileName))
	t.Cleanup(registry.Close)
	for _, id := range []string{"alpha", "beta"} {
		dir := t.TempDir()
		if harness == "codex" {
			workspace := "unrelated-workspace"
			if id == "beta" {
				workspace = telemetryWorkspace
			}
			writeCodexAuth(t, dir, workspace)
		} else {
			usageWrite(t, filepath.Join(dir, ".credentials.json"),
				fmt.Sprintf(`{"claudeAiOauth":{"subscriptionType":%q}}`, id))
		}
		if _, err := registry.AddSlot(wscred.AccountSlot{Harness: harness, ID: id, ConfigDir: dir}); err != nil {
			t.Fatal(err)
		}
	}
	if err := registry.SetActive(harness, "alpha"); err != nil {
		t.Fatal(err)
	}
	d.accountSlots, s.accountSlots = registry, registry
	s.seedSlots()

	identity := &telemetryHistorySwitchStore{fakeOpenAIUsageStore: &fakeOpenAIUsageStore{}}
	s.credentials = identity
	entry := &s.claude
	if harness == "codex" {
		entry = &s.gpt
		identity.identity = wscred.OpenAIUsageIdentity{Configured: true, ClientID: telemetryClient,
			MatchToken: wscred.AccountMatchToken(telemetryWorkspace)}
		recordTelemetryTurn(s, "werk", "werk", telemetryClient, "gpt-5.4", now-1, 2)
	}
	entry.Harness = harness
	entry.Windows = []planUsageWindow{{Kind: "five_hour", Percent: 7, ResetsAt: now + telemetryHourMs}}
	recordTelemetryTurn(s, "alpha", harness, "alpha", "first", now-1, 1)
	return d, identity, now
}

// Build the history payload directly so a probe cannot add extra identity lookups.
func activeTelemetryChoice(t *testing.T, d *Daemon, harness, label string) usageSlotWire {
	t.Helper()
	body := d.buildPlanUsagePayload(true)
	matrix, _ := body["tokenMatrix"].(*tokenMatrixPayload)
	if matrix == nil {
		t.Fatalf("missing matrix for stable %s/%s", harness, label)
	}
	for _, slot := range matrix.Slots {
		if slot.Harness == harness && slot.Label == label && !slot.Historical {
			return usageSlotWire(slot)
		}
	}
	t.Fatalf("missing active %s/%s in %+v", harness, label, matrix.Slots)
	return usageSlotWire{}
}

func checkDiscardedTelemetryHistory(t *testing.T, d *Daemon, phase string) {
	t.Helper()
	body := d.buildPlanUsagePayload(true)
	entries, _ := body["entries"].([]planUsageEntry)
	if entries == nil || len(entries) != 0 {
		t.Errorf("%s: want empty entries, got %+v", phase, body["entries"])
	}
	if value, present := body["tokenMatrix"]; present {
		matrix, _ := value.(*tokenMatrixPayload)
		if matrix == nil {
			t.Errorf("%s: unexpected tokenMatrix %T", phase, value)
		} else {
			t.Errorf("%s: want no matrix, got slots %+v", phase, matrix.Slots)
		}
	}
}

func TestTelemetryHistoryAccountChangeCallback(t *testing.T) {
	for _, harness := range []string{"codex", "claude"} {
		t.Run(harness, func(t *testing.T) {
			d, identity, now := newTelemetrySwitchFixture(t, harness)
			alpha := activeTelemetryChoice(t, d, harness, "alpha")
			if alpha.Unified || alpha.Resets["five_hour"] != now+telemetryHourMs {
				t.Fatalf("expected separate Alpha with live reset: %+v", alpha)
			}
			param := telemetrySlotParam(alpha)
			checkTelemetryWindow(t, d, param+"&preset=3h", now-3*telemetryHourMs, now, map[string]int64{harness: 1})
			checkTelemetryWindow(t, d, param+"&reset=1", now-4*telemetryHourMs, now, map[string]int64{harness: 1})

			// SetActive publishes Beta before the daemon retires workers and
			// invalidates Alpha's usage cache. Hold that real callback gap open.
			registry := d.accountSlots
			published, done := make(chan struct{}), make(chan struct{})
			hold, release := wstestutil.WaitContext(t)
			d.accountChangedHook = func() {
				close(published)
				<-hold.Done()
				if hold.Err() != context.Canceled {
					t.Errorf("account change gate expired: %v", hold.Err())
				}
			}
			registry.SetOnChange(d.accountChanged)
			var switchErr error
			go func() {
				defer close(done)
				switchErr = registry.SetActive(harness, "beta")
			}()
			finish := func() {
				release()
				wstestutil.WaitSignal(t, "SetActive returned after invalidation", done)
			}
			t.Cleanup(func() {
				finish()
				if switchErr != nil {
					t.Errorf("activate Beta: %v", switchErr)
				}
			})
			select {
			case <-published:
			case <-done:
				t.Fatalf("SetActive returned before callback: %v", switchErr)
			case <-hold.Done():
				t.Fatal("waiting for Beta publication", hold.Err())
			}
			if id, _ := registry.ActiveSlotState(harness); id != "beta" {
				t.Fatalf("published slot = %q, want beta", id)
			}
			checkDiscardedTelemetryHistory(t, d, "before invalidation")
			// fetchTelemetry fails its own subtest on a linked Werk result.
			// Still run both exact paths and the poll spanning invalidation.
			for _, query := range []string{"preset=3h", "reset=1"} {
				t.Run(query, func(t *testing.T) {
					fetchTelemetry(t, d, param+"&"+query, http.StatusBadRequest)
				})
			}

			identity.lookups = 0
			identity.onSecond = finish
			checkDiscardedTelemetryHistory(t, d, "invalidation during werkHistoryView")
			if identity.onSecond != nil {
				t.Fatal("poll missed the second identity lookup in werkHistoryView")
			}
			beta := activeTelemetryChoice(t, d, harness, "beta")
			if beta.Unified != (harness == "codex") || len(beta.Resets) != 0 {
				t.Errorf("wrong union or inherited Alpha reset: %+v", beta)
			}
			if harness == "codex" {
				checkTelemetryWindow(t, d, telemetrySlotParam(beta)+"&preset=3h", now-3*telemetryHourMs, now, map[string]int64{"werk": 2})
			}
		})
	}
}

func TestTelemetryHistoryRevisionDuringCredentialRead(t *testing.T) {
	for _, harness := range []string{"codex", "claude"} {
		t.Run(harness, func(t *testing.T) {
			d, _, now := newTelemetrySwitchFixture(t, harness)
			s, registry := d.planUsage, d.accountSlots
			file := "auth.json"
			if harness == "claude" {
				file = ".credentials.json"
			}
			_, before := registry.ActiveSlotState(harness)
			generation := s.detectGeneration
			// No listener. Only the registry revision distinguishes the two
			// Alpha selections bracketing this credential read.
			switched := false
			s.readFile = func(name string) ([]byte, error) {
				if filepath.Base(name) == file && !switched {
					switched = true
					for _, id := range []string{"beta", "alpha"} {
						if err := registry.SetActive(harness, id); err != nil {
							t.Fatal(err)
						}
					}
				}
				return os.ReadFile(name)
			}
			checkDiscardedTelemetryHistory(t, d, "slot revision changed during credential read")
			id, after := registry.ActiveSlotState(harness)
			if !switched || id != "alpha" || after <= before || s.detectGeneration != generation {
				t.Fatalf("expected Alpha revision change alone, got %s rev %d -> %d generation %d -> %d",
					id, before, after, generation, s.detectGeneration)
			}
			alpha := activeTelemetryChoice(t, d, harness, "alpha")
			if alpha.Unified || alpha.Resets["five_hour"] != now+telemetryHourMs {
				t.Errorf("stable Alpha failed to recover: %+v", alpha)
			}
		})
	}
}

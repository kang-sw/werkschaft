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

type usageResetWindowWire struct {
	Window   string `json:"window"`
	Group    string `json:"group"`
	ResetsAt int64  `json:"resetsAt"`
}

type usageSlotWire struct {
	ID           string                 `json:"id"`
	Harness      string                 `json:"harness"`
	Label        string                 `json:"label"`
	Historical   bool                   `json:"historical"`
	Unified      bool                   `json:"unified"`
	Resets       map[string]int64       `json:"resets"`
	ResetWindows []usageResetWindowWire `json:"resetWindows"`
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
	wantWindows := []usageResetWindowWire{
		{Window: "five_hour", ResetsAt: at},
		{Window: "seven_day", ResetsAt: now + 4*24*telemetryHourMs},
	}
	if !slices.Equal(slot.ResetWindows, wantWindows) {
		t.Fatalf("wrong healthy reset windows: %+v", slot.ResetWindows)
	}
	param := telemetrySlotParam(slot)
	checkTelemetryWindow(t, d, param+"&reset=1", start, now, map[string]int64{"codex": 5})
	for _, tc := range []struct {
		key          string
		hours, input int64
	}{{"3h", 3, 10}, {"24h", 24, 17}, {"7d", 7 * 24, 28}, {"35d", 35 * 24, 41}} {
		checkTelemetryWindow(t, d, param+"&preset="+tc.key, now-tc.hours*telemetryHourMs, now, map[string]int64{"codex": tc.input})
	}
	// Resolve the server's current window on each request, including the
	// expiry edge: a reset at exactly now sits inside the shared skew
	// tolerance (now-skew < at), so the admitted interval is [at-5h, at).
	s.gpt.Windows[1].ResetsAt = at + 1
	checkTelemetryWindow(t, d, param+"&reset=1", start+1, now, map[string]int64{"codex": 3})
	s.gpt.Windows[1].ResetsAt = now
	checkTelemetryWindow(t, d, param+"&reset=1", now-5*telemetryHourMs, now, map[string]int64{"codex": 10})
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
	wantAgyWindows := []usageResetWindowWire{
		{Window: "five_hour", Group: "gemini", ResetsAt: gemini + 5*telemetryHourMs},
		{Window: "five_hour", Group: "claude_gpt", ResetsAt: claude + 5*telemetryHourMs},
		{Window: "seven_day", Group: "gemini", ResetsAt: now + 6*24*telemetryHourMs},
		{Window: "seven_day", Group: "claude_gpt", ResetsAt: now + 3*24*telemetryHourMs},
	}
	if !slices.Equal(slot.ResetWindows, wantAgyWindows) {
		t.Fatalf("AgY reset windows = %+v", slot.ResetWindows)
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
	checkTelemetryWindow(t, d, param+"gemini&window=seven_day", now-24*telemetryHourMs, now, map[string]int64{"agy": 643})
	checkTelemetryWindow(t, d, param+"gemini&window=seven_day&scope=all", now-24*telemetryHourMs, now, map[string]int64{"agy": 1023})
	checkTelemetryWindow(t, d, param+"claude_gpt&window=seven_day", now-4*24*telemetryHourMs, now, map[string]int64{"agy": 380})
	checkTelemetryWindow(t, d, param+"claude_gpt&window=seven_day&scope=all", now-4*24*telemetryHourMs, now, map[string]int64{"agy": 1023})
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
	// The stale cached default is active-slot history (never supplies a live
	// five-hour reset), and a seven-day-only window supplies no legacy
	// five_hour reset (reset=1 default); it does populate ResetWindows,
	// asserted in TestTelemetryResetWindowsPopulation.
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
		slot + "&preset=7d&window=seven_day", slot + "&reset=1&preset=7d&window=seven_day",
		slot + "&window=seven_day", slot + "&reset=0&window=five_hour", slot + "&reset=1&window=24h",
		slot + "&reset=1&window=", slot + "&reset=1&window=five_hour&window=seven_day",
		valid + "&window=five_hour",
		reset + "&group=gemini&window=seven_day", reset + "&group=gemini&window=bogus",
	} {
		fetchTelemetry(t, d, q, http.StatusBadRequest)
	}
}

// TestTelemetryGroupRankUsesAgyAdapterOrder pins telemetryGroupRank to the
// adapter-owned agyGroupByKey orders (gemini 0, claude_gpt 1) with fallback
// 2 for unknown groups, so common code carries no harness-name literals.
func TestTelemetryGroupRankUsesAgyAdapterOrder(t *testing.T) {
	for _, tc := range []struct {
		group string
		want  int
	}{
		{group: "gemini", want: 0},
		{group: "claude_gpt", want: 1},
		{group: "", want: 2},
		{group: "unknown", want: 2},
	} {
		if got := telemetryGroupRank(tc.group); got != tc.want {
			t.Errorf("telemetryGroupRank(%q) = %d, want %d", tc.group, got, tc.want)
		}
	}
}

func TestTelemetryResetWindowsPopulation(t *testing.T) {
	d, now := newUsageTelemetryFixture(t, wsmeta.Options{})
	s := d.planUsage
	fiveAt, sevenAt := now+2*telemetryHourMs, now+3*24*telemetryHourMs
	// Input order must not matter: five_hour sorts before seven_day.
	s.gpt.Windows = []planUsageWindow{
		{Kind: "seven_day", Percent: 40, ResetsAt: sevenAt},
		{Kind: "five_hour", Percent: 10, ResetsAt: fiveAt},
	}
	s.claude.Windows = []planUsageWindow{{Kind: "five_hour", Percent: 10, ResetsAt: now + telemetryHourMs, Disabled: true}}
	s.slotSnapshots = map[slotKey]planUsageEntry{
		{harness: "codex", slotID: "former"}: {Windows: []planUsageWindow{
			{Kind: "seven_day", Percent: 41, ResetsAt: sevenAt + telemetryHourMs},
			{Kind: "five_hour", Percent: 11, ResetsAt: fiveAt + telemetryHourMs},
		}},
	}
	recordTelemetryTurn(s, "warm", "codex", "", "gpt-5.4", now-1, 1) // matrix needs a bucket
	m := telemetryHistory(t, d)
	codex := m.choice(t, "codex", "default", false)
	want := []usageResetWindowWire{{Window: "five_hour", ResetsAt: fiveAt}, {Window: "seven_day", ResetsAt: sevenAt}}
	if !slices.Equal(codex.ResetWindows, want) || !maps.Equal(codex.Resets, map[string]int64{"five_hour": fiveAt}) {
		t.Fatalf("codex windows = %+v resets = %+v", codex.ResetWindows, codex.Resets)
	}
	former := m.choice(t, "codex", "former", true)
	wantFormer := []usageResetWindowWire{{Window: "five_hour", ResetsAt: fiveAt + telemetryHourMs}, {Window: "seven_day", ResetsAt: sevenAt + telemetryHourMs}}
	if !slices.Equal(former.ResetWindows, wantFormer) {
		t.Fatalf("historical windows = %+v", former.ResetWindows)
	}
	if claude := m.choice(t, "claude", "default", false); len(claude.ResetWindows) != 0 || len(claude.Resets) != 0 {
		t.Fatalf("disabled claude window leaked resets: %+v", claude)
	}
	// Direct admission: seven-day-only (OpenRouter-shaped), first clock wins,
	// and out-of-bound clocks are dropped on both edges.
	werk := &telemetrySlot{Harness: "werk"}
	werk.addReset(planUsageEntry{Windows: []planUsageWindow{{Kind: "seven_day", Percent: 5, ResetsAt: sevenAt}}}, now)
	if len(werk.ResetWindows) != 1 || werk.ResetWindows[0].Window != "seven_day" || len(werk.Resets) != 0 {
		t.Fatalf("werk seven-day-only = %+v", werk)
	}
	werk.addReset(planUsageEntry{Windows: []planUsageWindow{{Kind: "seven_day", Percent: 5, ResetsAt: sevenAt + telemetryHourMs}}}, now)
	if werk.ResetWindows[0].ResetsAt != sevenAt {
		t.Fatalf("second snapshot overwrote first clock: %+v", werk.ResetWindows)
	}
	for _, at := range []int64{now - tokenMatrixResetSkewTolerance, now - tokenMatrixResetSkewTolerance - 1, now + 7*24*telemetryHourMs + tokenMatrixResetSkewTolerance + 1} {
		probe := &telemetrySlot{Harness: "codex"}
		probe.addReset(planUsageEntry{Windows: []planUsageWindow{{Kind: "seven_day", Percent: 5, ResetsAt: at}}}, now)
		if len(probe.ResetWindows) != 0 {
			t.Fatalf("out-of-bound seven-day clock %d admitted: %+v", at, probe.ResetWindows)
		}
	}
	for _, at := range []int64{now - tokenMatrixResetSkewTolerance + 1, now + 7*24*telemetryHourMs + tokenMatrixResetSkewTolerance} {
		probe := &telemetrySlot{Harness: "codex"}
		probe.addReset(planUsageEntry{Windows: []planUsageWindow{{Kind: "seven_day", Percent: 5, ResetsAt: at}}}, now)
		if len(probe.ResetWindows) != 1 {
			t.Fatalf("in-bound seven-day clock %d rejected", at)
		}
	}
}

func TestTelemetryWindowSevenDayQuery(t *testing.T) {
	d, now := newUsageTelemetryFixture(t, wsmeta.Options{})
	s := d.planUsage
	fiveAt, sevenAt := now+2*telemetryHourMs, now+3*24*telemetryHourMs
	s.gpt.Windows = []planUsageWindow{
		{Kind: "five_hour", Percent: 10, ResetsAt: fiveAt},
		{Kind: "seven_day", Percent: 20, ResetsAt: sevenAt},
	}
	fiveStart, sevenStart := fiveAt-5*telemetryHourMs, sevenAt-7*24*telemetryHourMs
	recordTelemetryTurn(s, "seven-start", "codex", "", "gpt-5.4", sevenStart, 10)
	recordTelemetryTurn(s, "five-start", "codex", "", "gpt-5.4", fiveStart, 20)
	recordTelemetryTurn(s, "last", "codex", "", "gpt-5.4", now-1, 30)
	param := telemetrySlotParam(telemetryHistory(t, d).choice(t, "codex", "default", false))
	checkTelemetryWindow(t, d, param+"&reset=1&window=five_hour", fiveStart, now, map[string]int64{"codex": 50})
	checkTelemetryWindow(t, d, param+"&reset=1", fiveStart, now, map[string]int64{"codex": 50})
	checkTelemetryWindow(t, d, param+"&reset=1&window=seven_day", sevenStart, now, map[string]int64{"codex": 60})
	for _, q := range []string{
		param + "&reset=1&window=24h", param + "&window=seven_day", param + "&preset=7d&window=seven_day",
		param + "&reset=1&preset=7d&window=seven_day", param + "&reset=1&window=seven_day&group=gemini",
		param + "&reset=1&window=seven_day&scope=all",
	} {
		fetchTelemetry(t, d, q, http.StatusBadRequest)
	}
}

func TestTelemetryResetSkewBoundaries(t *testing.T) {
	d, now := newUsageTelemetryFixture(t, wsmeta.Options{})
	s := d.planUsage
	recordTelemetryTurn(s, "warm", "codex", "", "gpt-5.4", now-1, 1) // matrix needs a bucket
	param := telemetrySlotParam(telemetryHistory(t, d).choice(t, "codex", "default", false))
	skew := tokenMatrixResetSkewTolerance
	for _, tc := range []struct {
		kind     string
		duration int64
		offset   int64
		query    string
	}{
		{"five_hour", 5 * telemetryHourMs, 5 * telemetryHourMs, "&window=five_hour"},
		{"five_hour", 5 * telemetryHourMs, 5*telemetryHourMs + 4*60*1000, "&window=five_hour"},
		{"five_hour", 5 * telemetryHourMs, 5*telemetryHourMs + skew, "&window=five_hour"},
		{"five_hour", 5 * telemetryHourMs, 5 * telemetryHourMs, ""},
		{"seven_day", 7 * 24 * telemetryHourMs, 7 * 24 * telemetryHourMs, "&window=seven_day"},
		{"seven_day", 7 * 24 * telemetryHourMs, 7*24*telemetryHourMs + 4*60*1000, "&window=seven_day"},
		{"seven_day", 7 * 24 * telemetryHourMs, 7*24*telemetryHourMs + skew, "&window=seven_day"},
	} {
		at := now + tc.offset
		s.gpt.Windows = []planUsageWindow{{Kind: tc.kind, Percent: 10, ResetsAt: at}}
		anchor := at - tc.duration
		got := fetchTelemetry(t, d, param+"&reset=1"+tc.query, http.StatusOK)
		if got.StartMs != anchor || got.EndMs != anchor || len(got.Harnesses) != 0 {
			t.Fatalf("%s offset %d = [%d,%d) %v, want empty [%d,%d)", tc.kind, tc.offset, got.StartMs, got.EndMs, got.Harnesses, anchor, anchor)
		}
	}
	for _, tc := range []struct {
		kind   string
		offset int64
	}{
		{"five_hour", 5*telemetryHourMs + skew + 1},
		{"seven_day", 7*24*telemetryHourMs + skew + 1},
	} {
		s.gpt.Windows = []planUsageWindow{{Kind: tc.kind, Percent: 10, ResetsAt: now + tc.offset}}
		fetchTelemetry(t, d, param+"&reset=1&window="+tc.kind, http.StatusBadRequest)
	}
	// Lower edge also arrives via historical snapshots: now-skew < at is
	// admitted with end=min(now,at); now-skew exactly and beyond are rejected.
	for _, tc := range []struct {
		kind     string
		duration int64
		at       int64
		ok       bool
	}{
		{"five_hour", 5 * telemetryHourMs, now - 4*60*1000, true},
		{"five_hour", 5 * telemetryHourMs, now - skew, false},
		{"five_hour", 5 * telemetryHourMs, now - skew - 60*1000, false},
		{"seven_day", 7 * 24 * telemetryHourMs, now - 4*60*1000, true},
		{"seven_day", 7 * 24 * telemetryHourMs, now - skew, false},
		{"seven_day", 7 * 24 * telemetryHourMs, now - skew - 60*1000, false},
	} {
		s.gpt.Windows = nil
		s.slotSnapshots = map[slotKey]planUsageEntry{
			{harness: "codex", slotID: "former"}: {Windows: []planUsageWindow{{Kind: tc.kind, Percent: 10, ResetsAt: tc.at}}},
		}
		former := telemetryHistory(t, d).choice(t, "codex", "former", true)
		q := telemetrySlotParam(former) + "&reset=1&window=" + tc.kind
		if !tc.ok {
			if len(former.ResetWindows) != 0 {
				t.Fatalf("%s at %d admitted: %+v", tc.kind, tc.at, former.ResetWindows)
			}
			fetchTelemetry(t, d, q, http.StatusBadRequest)
			continue
		}
		got := fetchTelemetry(t, d, q, http.StatusOK)
		if got.StartMs != tc.at-tc.duration || got.EndMs != tc.at {
			t.Fatalf("%s at now-4m = [%d,%d), want [%d,%d)", tc.kind, got.StartMs, got.EndMs, tc.at-tc.duration, tc.at)
		}
	}
}

func TestTelemetryActiveResetSkewLowerEdge(t *testing.T) {
	d, now := newUsageTelemetryFixture(t, wsmeta.Options{})
	s := d.planUsage
	recordTelemetryTurn(s, "warm", "codex", "", "gpt-5.4", now-1, 1) // matrix needs a bucket
	skew := tokenMatrixResetSkewTolerance
	// Active entries drop already-reset windows for live views; telemetry
	// slot choices must still admit now-skew < at (and reject at == now-skew).
	for _, tc := range []struct {
		kind     string
		duration int64
		at       int64
		ok       bool
	}{
		{"five_hour", 5 * telemetryHourMs, now - 4*60*1000, true},
		{"five_hour", 5 * telemetryHourMs, now - skew, false},
		{"five_hour", 5 * telemetryHourMs, now - skew - 60*1000, false},
		{"seven_day", 7 * 24 * telemetryHourMs, now - 4*60*1000, true},
		{"seven_day", 7 * 24 * telemetryHourMs, now - skew, false},
		{"seven_day", 7 * 24 * telemetryHourMs, now - skew - 60*1000, false},
	} {
		s.gpt.Windows = []planUsageWindow{{Kind: tc.kind, Percent: 10, ResetsAt: tc.at}}
		active := telemetryHistory(t, d).choice(t, "codex", "default", false)
		q := telemetrySlotParam(active) + "&reset=1&window=" + tc.kind
		if !tc.ok {
			if len(active.ResetWindows) != 0 {
				t.Fatalf("active %s at %d admitted: %+v", tc.kind, tc.at, active.ResetWindows)
			}
			fetchTelemetry(t, d, q, http.StatusBadRequest)
			continue
		}
		if len(active.ResetWindows) != 1 || active.ResetWindows[0].ResetsAt != tc.at {
			t.Fatalf("active %s at %d not admitted: %+v", tc.kind, tc.at, active.ResetWindows)
		}
		got := fetchTelemetry(t, d, q, http.StatusOK)
		if got.StartMs != tc.at-tc.duration || got.EndMs != tc.at {
			t.Fatalf("active %s at %d = [%d,%d), want [%d,%d)", tc.kind, tc.at, got.StartMs, got.EndMs, tc.at-tc.duration, tc.at)
		}
	}
}

func TestTelemetryEmptyRangeSkipsDBAndPending(t *testing.T) {
	d, now := newUsageTelemetryFixture(t, wsmeta.Options{})
	s := d.planUsage
	anchor := now + tokenMatrixResetSkewTolerance
	recordTelemetryTurn(s, "pending", "codex", "", "gpt-5.4", anchor, 999)
	// Hold both locks telemetryRange would take before any DB read or
	// pending-RAM scan. The empty fast path must return without them; a
	// scan would block and trip the unified wait budget instead.
	s.usageFlushMu.Lock()
	s.mu.Lock()
	type result struct {
		rows int
		err  error
	}
	done := make(chan struct{})
	results := make(chan result, 1)
	go func() {
		rows, err := s.telemetryRange(context.Background(), anchor, anchor)
		results <- result{rows: len(rows), err: err}
		close(done)
	}()
	wstestutil.WaitSignal(t, "empty telemetry range bypasses locks", done)
	s.mu.Unlock()
	s.usageFlushMu.Unlock()
	select {
	case r := <-results:
		if r.err != nil || r.rows != 0 {
			t.Fatalf("empty range = %d rows, %v", r.rows, r.err)
		}
	default:
		t.Fatal("empty range result drained twice")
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
			wire := usageSlotWire{ID: slot.ID, Harness: slot.Harness, Label: slot.Label,
				Historical: slot.Historical, Unified: slot.Unified, Resets: slot.Resets}
			for _, rw := range slot.ResetWindows {
				wire.ResetWindows = append(wire.ResetWindows, usageResetWindowWire(rw))
			}
			return wire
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

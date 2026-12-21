package wsconfig

import (
	"encoding/json"
	"math"
	"os"
	"strconv"
	"testing"
	"time"
)

type compactionSession map[string]string

func (s compactionSession) GetOverride(_, key string) (string, bool) { v, ok := s[key]; return v, ok }

func TestCompactionGrammar(t *testing.T) {
	for _, v := range []string{"50", "50%", "1", "100%", "150k", "1.5m", "0.5k", "1.0004k", "007k", "50%|150k", "150k|50%", "100|1m"} {
		if _, err := ParseThreshold(v); err != nil {
			t.Errorf("%s: %v", v, err)
		}
	}
	for _, v := range []string{"0", "101%", "050", "50.5", "-5", "", "0k", "0.0m", "150K", ".5k", "5.k", "50|60", "1k|2m", "50%|1k|2m"} {
		if _, err := ParseThreshold(v); err == nil {
			t.Errorf("accepted %q", v)
		}
	}
	th, _ := ParseThreshold("50%|150k")
	if th.Point(200000) != 100000 || th.Point(400000) != 150000 {
		t.Fatal(th)
	}
}

func TestCompactionLayerMajorAndLegacyRoundTrip(t *testing.T) {
	opts := Options{CacheHome: t.TempDir(), ConfigHome: t.TempDir(), RepoRoot: t.TempDir()}
	// These are the unchanged old global/project writers: only one map entry
	// is mutated, so new scalar buckets survive an intervening old-key write.
	r := NewResolver(opts, nil, compactionSession{}, nil)
	key := "compaction.lead_advisory"
	legacy := "pi.compaction_advisory_percent"
	set := func(k, v string, scope Scope) {
		t.Helper()
		if err := r.Set(k, v, SetOptions{ExplicitScope: scope}); err != nil {
			t.Fatal(err)
		}
	}
	set(key+".pi", "88%", ScopeGlobal)
	set(legacy, "99%", ScopeGlobal)
	if got, err := r.Get("", key+".pi"); err != nil || got.Value != "88%" {
		t.Fatalf("old global write lost new scalar: %+v %v", got, err)
	}
	set(key, "40%", ScopeProject)
	check := func(want string, scope Scope) {
		t.Helper()
		got, _, err := r.Compaction("session", key, "pi")
		if err != nil || got.Value != want || got.Scope != scope {
			t.Fatalf("got %+v %v, want %s %s", got, err, want, scope)
		}
	}
	check("40%", ScopeProject)
	set(legacy, "35%", ScopeProject)
	check("40%", ScopeProject)
	if err := r.Unset(key, SetOptions{ExplicitScope: ScopeProject}); err != nil {
		t.Fatal(err)
	}
	// Stored legacy values are preserved as ordinary entries but are no
	// longer consulted as compaction fallbacks: the global per-harness
	// scalar wins instead of the project legacy value.
	if got, err := r.Get("", legacy); err != nil || got.Value != "35%" || got.Scope != ScopeProject {
		t.Fatalf("legacy entry not preserved: %+v %v", got, err)
	}
	check("88%", ScopeGlobal)
	set(key+".pi", "30%", ScopeProject)
	check("30%", ScopeProject)
	set(legacy, "25%", ScopeProject)
	check("30%", ScopeProject)
	// Decode/re-encode the old string map, then reopen the new resolver.
	for _, scope := range []Scope{ScopeGlobal, ScopeProject} {
		var path string
		var err error
		if scope == ScopeGlobal {
			path, err = GlobalPath(opts)
		} else {
			path, err = Path(opts)
		}
		if err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var old Config
		if err = json.Unmarshal(raw, &old); err != nil {
			t.Fatal(err)
		}
		raw, err = json.Marshal(old)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	r = NewResolver(opts, nil, compactionSession{}, nil)
	check("30%", ScopeProject)
	if got, err := r.Get("", legacy); err != nil || got.Value != "25%" || got.Scope != ScopeProject {
		t.Fatalf("legacy entry lost in round-trip: %+v %v", got, err)
	}
	if err := r.Unset(key+".pi", SetOptions{ExplicitScope: ScopeProject}); err != nil {
		t.Fatal(err)
	}
	check("88%", ScopeGlobal)
	if err := r.Unset(legacy, SetOptions{ExplicitScope: ScopeProject}); err != nil {
		t.Fatal(err)
	}
	set(legacy, "20%", ScopeRepo)
	check("88%", ScopeGlobal)
	r.sessionR = compactionSession{key: "15%"}
	check("15%", ScopeSession)
	r.sessionR = compactionSession{legacy: "10%"}
	check("88%", ScopeGlobal)
	r.sessionR = compactionSession{key + ".pi": "5%", key: "15%", legacy: "10%"}
	check("5%", ScopeSession)
	for key, def := range CompactionDefaults {
		clean := NewResolver(Options{CacheHome: t.TempDir(), ConfigHome: t.TempDir()}, nil, nil, nil)
		got, _, err := clean.Compaction("", key, "pi")
		if err != nil || got.Value != def || got.Scope != ScopeBuiltin {
			t.Fatalf("default %s: %+v %v", key, got, err)
		}
	}
	// Stored legacy values are not consulted for worker keys either.
	got, _, err := r.Compaction("session", "compaction.worker_advisory", "pi")
	if err != nil || got.Value != "70%|200k" {
		t.Fatalf("worker inherited lead legacy: %+v %v", got, err)
	}
}

func TestCompactionWorkerDefaultThresholdsAcrossWindows(t *testing.T) {
	if CompactionDefaults["compaction.worker_advisory"] != "70%|200k" || CompactionDefaults["compaction.worker_hard"] != "80%|500k" {
		t.Fatalf("worker defaults = (%q, %q), want (70%%|200k, 80%%|500k)", CompactionDefaults["compaction.worker_advisory"], CompactionDefaults["compaction.worker_hard"])
	}
	if CompactionDefaults["compaction.lead_advisory"] != "70%|200k" || CompactionDefaults["compaction.lead_hard"] != "80%|300k" {
		t.Fatalf("lead defaults drifted: (%q, %q)", CompactionDefaults["compaction.lead_advisory"], CompactionDefaults["compaction.lead_hard"])
	}
	adv, err := ParseThreshold(CompactionDefaults["compaction.worker_advisory"])
	if err != nil {
		t.Fatal(err)
	}
	hard, err := ParseThreshold(CompactionDefaults["compaction.worker_hard"])
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		window float64
		soft   float64
		hard   float64
	}{
		{window: 128_000, soft: 89_600, hard: 102_400},
		{window: 200_000, soft: 140_000, hard: 160_000},
		{window: 500_000, soft: 200_000, hard: 400_000},
		{window: 1_000_000, soft: 200_000, hard: 500_000},
	} {
		if gotSoft, gotHard := adv.Point(tc.window), hard.Point(tc.window); gotSoft != tc.soft || gotHard != tc.hard {
			t.Errorf("window %.0f: got (soft=%.0f, hard=%.0f), want (%.0f, %.0f)", tc.window, gotSoft, gotHard, tc.soft, tc.hard)
		}
	}
}

func TestCompactionWorkerModeDefaultAndHarnessResolution(t *testing.T) {
	opts := Options{CacheHome: t.TempDir(), ConfigHome: t.TempDir(), RepoRoot: t.TempDir()}
	r := NewResolver(opts, nil, compactionSession{}, nil)
	if CompactionDefaults[ItemCompactionWorkerMode] != CompactionModeWS {
		t.Fatalf("default = %q, want ws", CompactionDefaults[ItemCompactionWorkerMode])
	}
	got, _, err := r.Compaction("", ItemCompactionWorkerMode, "claude")
	if err != nil || got.Value != CompactionModeWS || got.Scope != ScopeBuiltin {
		t.Fatalf("builtin = %+v %v", got, err)
	}
	set := func(k, v string, scope Scope) {
		t.Helper()
		if err := r.Set(k, v, SetOptions{ExplicitScope: scope}); err != nil {
			t.Fatal(err)
		}
	}
	set(ItemCompactionWorkerMode, CompactionModeNative, ScopeGlobal)
	set(ItemCompactionWorkerMode+".claude", CompactionModeWS, ScopeGlobal)
	for harness, want := range map[string]string{"claude": CompactionModeWS, "codex": CompactionModeNative, "": CompactionModeNative} {
		got, _, err := r.Compaction("", ItemCompactionWorkerMode, harness)
		if err != nil || got.Value != want {
			t.Fatalf("harness %q = %+v %v, want %s", harness, got, err, want)
		}
	}
	// Layer-major: a project wildcard shadows a global per-harness value.
	set(ItemCompactionWorkerMode, CompactionModeNative, ScopeProject)
	got, _, err = r.Compaction("", ItemCompactionWorkerMode, "claude")
	if err != nil || got.Value != CompactionModeNative || got.Scope != ScopeProject {
		t.Fatalf("project wildcard = %+v %v", got, err)
	}
	// Independent of the lead key.
	got, _, err = r.Compaction("", ItemCompactionLeadMode, "claude")
	if err != nil || got.Value != CompactionModeWS {
		t.Fatalf("lead mode leaked = %+v %v", got, err)
	}
}

func TestCompactionSummaryModeLayerMajor(t *testing.T) {
	opts := Options{CacheHome: t.TempDir(), ConfigHome: t.TempDir(), RepoRoot: t.TempDir()}
	r := NewResolver(opts, nil, nil, nil)
	check := func(want string, scope Scope) {
		t.Helper()
		got, _, err := r.Compaction("session", ItemCompactionSummaryMode, "codex")
		if err != nil || got.Value != want || got.Scope != scope {
			t.Fatalf("mode = %+v, %v; want %s %s", got, err, want, scope)
		}
	}
	check(CompactionSummaryPooled, ScopeBuiltin)
	set := func(k, v string, scope Scope) {
		t.Helper()
		if err := r.Set(k, v, SetOptions{ExplicitScope: scope}); err != nil {
			t.Fatal(err)
		}
	}
	set(ItemCompactionSummaryMode+".codex", CompactionSummaryPooled, ScopeGlobal)
	check(CompactionSummaryPooled, ScopeGlobal)
	set(ItemCompactionSummaryMode, CompactionSummarySelf, ScopeRepo)
	check(CompactionSummarySelf, ScopeRepo)
	set(ItemCompactionSummaryMode, CompactionSummaryPooled, ScopeProject)
	check(CompactionSummaryPooled, ScopeProject)
	set(ItemCompactionSummaryMode+".codex", CompactionSummarySelf, ScopeProject)
	check(CompactionSummarySelf, ScopeProject)
	r.sessionR = compactionSession{ItemCompactionSummaryMode: CompactionSummaryPooled}
	check(CompactionSummaryPooled, ScopeSession)
	r.sessionR = compactionSession{ItemCompactionSummaryMode: CompactionSummaryPooled, ItemCompactionSummaryMode + ".codex": CompactionSummarySelf}
	check(CompactionSummarySelf, ScopeSession)
}

func TestNativeFallbackPercent(t *testing.T) {
	for raw, want := range map[string]int{"100": 100, "120": 120, " 150 ": 150} {
		got, err := ParseNativeFallbackPercent(raw)
		if err != nil || got != want {
			t.Fatalf("%q: %d %v", raw, got, err)
		}
	}
	for _, raw := range []string{"", "99", "0", "-5", "120%", "120.5", "abc"} {
		if _, err := ParseNativeFallbackPercent(raw); err == nil {
			t.Fatalf("accepted %q", raw)
		}
	}
	key := ItemCompactionNativeFallbackPercent
	if CompactionDefaults[key] != "120" || DefaultScope(key) != ScopeProject {
		t.Fatal("default or scope drift")
	}
	r := NewResolver(Options{CacheHome: t.TempDir(), ConfigHome: t.TempDir(), RepoRoot: t.TempDir()}, nil, nil, nil)
	for _, tc := range []struct {
		key, value    string
		scope         Scope
		harness, want string
	}{
		{key + ".codex", "135", ScopeGlobal, "codex", "135"},
		{key, "140", ScopeProject, "codex", "140"},
		{key + ".codex", "150", ScopeProject, "codex", "150"},
		{key, "140", ScopeProject, "*", "140"},
	} {
		if err := r.Set(tc.key, tc.value, SetOptions{ExplicitScope: tc.scope}); err != nil {
			t.Fatal(err)
		}
		got, _, err := r.Compaction("", key, tc.harness)
		if err != nil || got.Value != tc.want {
			t.Fatalf("%+v %v", got, err)
		}
	}
}

func TestCompactionLegacyThresholdPoints(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want float64
	}{
		{"60%", 120000}, {"150k", 150000}, {"60%|180k", 120000},
	} {
		th, err := ParseThreshold(tc.raw)
		if err != nil || th.Point(200000) != tc.want {
			t.Fatalf("%s: %+v %v", tc.raw, th, err)
		}
	}
}

func TestIdleNudgeTokens(t *testing.T) {
	for raw, want := range map[string]int{"0": 0, "100000": 100000, " 150 ": 150} {
		got, err := ParseIdleNudgeTokens(raw)
		if err != nil || got != want {
			t.Fatalf("%q: %d %v", raw, got, err)
		}
	}
	for _, raw := range []string{"", "-1", "abc", "1.5"} {
		if _, err := ParseIdleNudgeTokens(raw); err == nil {
			t.Fatalf("accepted %q", raw)
		}
	}
	key := ItemCompactionIdleNudgeTokens
	if CompactionDefaults[key] != "100000" || DefaultScope(key) != ScopeProject {
		t.Fatal("default or scope drift")
	}
	r := NewResolver(Options{CacheHome: t.TempDir(), ConfigHome: t.TempDir(), RepoRoot: t.TempDir()}, nil, nil, nil)
	for _, tc := range []struct {
		key, value    string
		scope         Scope
		harness, want string
	}{
		{key + ".codex", "135", ScopeGlobal, "codex", "135"},
		{key, "140", ScopeProject, "codex", "140"},
		{key + ".codex", "150", ScopeProject, "codex", "150"},
		{key, "140", ScopeProject, "*", "140"},
	} {
		if err := r.Set(tc.key, tc.value, SetOptions{ExplicitScope: tc.scope}); err != nil {
			t.Fatal(err)
		}
		got, _, err := r.Compaction("", key, tc.harness)
		if err != nil || got.Value != tc.want {
			t.Fatalf("%+v %v", got, err)
		}
	}
}

func TestIdleNudgeSeconds(t *testing.T) {
	maxRaw := strconv.FormatInt(MaxCompactionIdleNudgeSeconds, 10)
	overflowRaw := strconv.FormatInt(MaxCompactionIdleNudgeSeconds+1, 10)
	for raw, want := range map[string]int64{"1": 1, "1500": 1500, " 150 ": 150, maxRaw: MaxCompactionIdleNudgeSeconds} {
		got, err := ParseIdleNudgeSeconds(raw)
		if err != nil || got != want {
			t.Fatalf("%q: %d %v", raw, got, err)
		}
		if d := time.Duration(got) * time.Second; d <= 0 {
			t.Fatalf("%q overflowed duration: %v", raw, d)
		}
	}
	for _, raw := range []string{"", "0", "-5", "abc", "1.5", overflowRaw, "9223372036854775807"} {
		if _, err := ParseIdleNudgeSeconds(raw); err == nil {
			t.Fatalf("accepted %q", raw)
		}
	}
	key := ItemCompactionIdleNudgeSeconds
	if CompactionDefaults[key] != "1500" || DefaultScope(key) != ScopeProject {
		t.Fatal("default or scope drift")
	}
	r := NewResolver(Options{CacheHome: t.TempDir(), ConfigHome: t.TempDir(), RepoRoot: t.TempDir()}, nil, nil, nil)
	for _, tc := range []struct {
		key, value    string
		scope         Scope
		harness, want string
	}{
		{key + ".codex", "135", ScopeGlobal, "codex", "135"},
		{key, "140", ScopeProject, "codex", "140"},
		{key + ".codex", "150", ScopeProject, "codex", "150"},
		{key, "140", ScopeProject, "*", "140"},
	} {
		if err := r.Set(tc.key, tc.value, SetOptions{ExplicitScope: tc.scope}); err != nil {
			t.Fatal(err)
		}
		got, _, err := r.Compaction("", key, tc.harness)
		if err != nil || got.Value != tc.want {
			t.Fatalf("%+v %v", got, err)
		}
	}
}

func TestThresholdWindowless(t *testing.T) {
	for _, window := range []float64{0, -1} {
		for raw, want := range map[string]float64{"70%|200k": 200000, "80%|500k": 500000, "70%": math.Inf(1), "200k": 200000} {
			th, err := ParseThreshold(raw)
			if err != nil {
				t.Fatal(err)
			}
			if got := th.Point(window); got != want {
				t.Errorf("%s at %v = %v, want %v", raw, window, got, want)
			}
		}
	}
}

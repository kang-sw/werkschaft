package mcp

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// Real-size scenarios under the shipped 40 KiB soft / 80 KiB hard limits
// (owner decision (1720)=a).
func TestMergeSizeByteGuardDefaults(t *testing.T) {
	t.Parallel()
	if g := defaultMergeSizeGuard(); g.Soft != 40960 || g.Hard != 81920 {
		t.Fatalf("default guard = %d/%d, want 40960/81920", g.Soft, g.Hard)
	}
	root, unit := sizeFixture(t, "",
		map[string]int{"soft.go": 30000, "hard.go": 70000, "below.go": 1000, "already.go": 41000, "limit.go": 100},
		map[string]int{"soft.go": 44236, "hard.go": 83000, "below.go": 40959, "already.go": 45000, "limit.go": 40960})
	// Many short lines stay small in bytes: 1500 lines of 7 bytes is 10.5 KB,
	// and a 1003-line, 34,372-byte file (wsconfig/config.go's shape) is silent.
	writeTaggedLines(t, root, "many.go", "x", 1500)
	writeTaggedBytes(t, root, "config.go", "c", 34372)
	runGit(t, root, "add", "-A")
	runGit(t, root, "commit", "-m", "many lines")
	got := sizeDiagnostics(mergeWithGuard(t, root, unit, defaultMergeSizeGuard()))
	if len(got) != 3 {
		t.Fatalf("diagnostics = %+v, want soft.go, hard.go, limit.go only", got)
	}
	if d := got["soft.go"]; d.Code != "size_soft_limit" ||
		d.Reason != "This change pushed soft.go past the 40 KiB (40,960 B) soft limit (now 43.2 KiB (44,236 B)); splitting it is recommended." {
		t.Fatalf("soft.go = %+v", d)
	}
	if d := got["hard.go"]; d.Code != "size_hard_limit" ||
		d.Reason != "Edited hard.go at 81.1 KiB (83,000 B), at or over the 80 KiB (81,920 B) hard limit; splitting it is recommended." {
		t.Fatalf("hard.go = %+v", d)
	}
	// A file at exactly 40,960 bytes is over: files must stay strictly below it.
	if got["limit.go"].Code != "size_soft_limit" {
		t.Fatalf("limit.go = %+v", got["limit.go"])
	}
	// The suggested per-path limit for soft.go is size+20% in whole KiB.
	if !strings.Contains(got["soft.go"].Resolution, "/soft.go ws-size-guard-bytes=52K") {
		t.Fatalf("resolution = %q", got["soft.go"].Resolution)
	}
}

func TestMergeSizeLegacyLineCountDoesNotFire(t *testing.T) {
	t.Parallel()
	// 2,500 short lines is well past the old 1000/2000-line defaults but small in bytes.
	root, unit := lineSizeFixture(t, "", map[string]int{"long.go": 900}, map[string]int{"long.go": 2500})
	writeTaggedLines(t, root, "long.go", "y", 2500)
	runGit(t, root, "add", "-A")
	runGit(t, root, "commit", "-m", "shorter lines")
	if got := sizeDiagnostics(mergeWithGuard(t, root, unit, defaultMergeSizeGuard())); len(got) != 0 {
		t.Fatalf("line count alone warned: %+v", got)
	}
}

func TestMergeSizeAttributeOverrides(t *testing.T) {
	t.Parallel()
	attributes := strings.Join([]string{
		"k52.go ws-size-guard-bytes=52K",
		"k52under.go ws-size-guard-bytes=52K",
		"exact.go ws-size-guard-bytes=53248",
		"kib48.go ws-size-guard-bytes=48KiB",
		"mib.go ws-size-guard-bytes=1M",
		"off.go ws-size-guard-bytes=off",
		"exempt.go ws-size-guard-bytes=exempt",
		"zero.go ws-size-guard-bytes=0",
		"unset.go -ws-size-guard-bytes",
		"legacyk.go ws-size-guard=52K",
		"legacyoff.go ws-size-guard=off",
		"legacyunset.go -ws-size-guard",
		"prefer.go ws-size-guard-bytes=60K ws-size-guard=1",
		"bare.go ws-size-guard-bytes",
		"junk.go ws-size-guard-bytes=12abc",
	}, "\n") + "\n"
	files := []string{"k52.go", "k52under.go", "exact.go", "kib48.go", "mib.go", "off.go", "exempt.go", "zero.go", "unset.go",
		"legacyk.go", "legacyoff.go", "legacyunset.go", "prefer.go", "bare.go", "junk.go"}
	base, branch := map[string]int{}, map[string]int{}
	for _, f := range files {
		base[f], branch[f] = 30000, 90000 // past the 80 KiB hard limit, unless an override replaces it
	}
	base["k52.go"], branch["k52.go"] = 50000, 54000           // crosses 52K = 53,248 B
	base["k52under.go"], branch["k52under.go"] = 50000, 53247 // one byte under 52K
	base["exact.go"], branch["exact.go"] = 50000, 53248       // exactly the byte limit is over
	base["kib48.go"], branch["kib48.go"] = 40000, 50000       // crosses 48KiB = 49,152 B
	base["mib.go"], branch["mib.go"] = 900000, 1100000        // crosses 1 MiB
	base["legacyk.go"], branch["legacyk.go"] = 50000, 54000
	base["prefer.go"], branch["prefer.go"] = 50000, 55000 // bytes=60K wins over the legacy ws-size-guard=1
	base["bare.go"], branch["bare.go"] = 30000, 45000     // bare attribute: configured limits (soft)
	root, unit := sizeFixture(t, attributes, base, branch)
	got := sizeDiagnostics(mergeWithGuard(t, root, unit, defaultMergeSizeGuard()))
	want := map[string]string{
		"k52.go": "size_soft_limit", "exact.go": "size_soft_limit", "kib48.go": "size_soft_limit",
		"mib.go": "size_soft_limit", "legacyk.go": "size_soft_limit", "bare.go": "size_soft_limit",
	}
	for file, code := range want {
		if got[file].Code != code {
			t.Errorf("%s: want %s, got %+v", file, code, got[file])
		}
	}
	for file := range want {
		delete(got, file)
	}
	if len(got) != 0 {
		t.Fatalf("overrides should have silenced every other file: %+v", got)
	}
}

func TestMergeSizeLegacyLineAttribute(t *testing.T) {
	t.Parallel()
	// A plain ws-size-guard=<N> from an older repository still means N lines,
	// whatever the byte size, and replaces the byte limits for that path.
	attributes := "legacy.go ws-size-guard=30\nlegacy_under.go ws-size-guard=30\nlegacy_big.go ws-size-guard=30\n"
	root, unit := lineSizeFixture(t, attributes,
		map[string]int{"legacy.go": 25, "legacy_under.go": 5, "legacy_big.go": 31},
		map[string]int{"legacy.go": 35, "legacy_under.go": 28, "legacy_big.go": 40})
	got := sizeDiagnostics(mergeWithGuard(t, root, unit, smallGuard()))
	if len(got) != 1 || got["legacy.go"].Code != "size_soft_limit" {
		t.Fatalf("got %+v", got)
	}
	if !strings.Contains(got["legacy.go"].Reason, "past 30 lines, its legacy ws-size-guard line limit (now 35 lines, ") {
		t.Fatalf("reason = %q", got["legacy.go"].Reason)
	}
}

func TestParseSizeGuardValue(t *testing.T) {
	t.Parallel()
	type result struct {
		exempt  bool
		n       int64
		isBytes bool
		ok      bool
	}
	for in, want := range map[string]result{
		"52K":                   {false, 53248, true, true},
		"52k":                   {false, 53248, true, true},
		"48KiB":                 {false, 49152, true, true},
		"48 kib":                {false, 49152, true, true},
		"120K":                  {false, 122880, true, true},
		"1M":                    {false, 1 << 20, true, true},
		"2MiB":                  {false, 2 << 20, true, true},
		"53248":                 {false, 53248, false, true},
		"0":                     {false, 0, false, true},
		"0K":                    {false, 0, true, true},
		"off":                   {true, 0, false, true},
		"EXEMPT":                {true, 0, false, true},
		"":                      {false, 0, false, false},
		"abc":                   {false, 0, false, false},
		"-5":                    {false, 0, false, false},
		"-5K":                   {false, 0, false, false},
		"1.5K":                  {false, 0, false, false},
		"K":                     {false, 0, false, false},
		"12abc":                 {false, 0, false, false},
		"99999999999999999999K": {false, 0, false, false},
	} {
		exempt, n, isBytes, ok := parseSizeGuardValue(in)
		if got := (result{exempt, n, isBytes, ok}); got != want {
			t.Errorf("parseSizeGuardValue(%q) = %+v, want %+v", in, got, want)
		}
	}
}

func TestResolveSizeRule(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		attrs map[string]string
		want  sizeRule
	}{
		"none":              {nil, sizeRule{kind: ruleDefault}},
		"unspecified":       {map[string]string{"ws-size-guard": "unspecified", "ws-size-guard-bytes": "unspecified"}, sizeRule{kind: ruleDefault}},
		"generated":         {map[string]string{"linguist-generated": "set"}, sizeRule{kind: ruleSkip}},
		"vendored-true":     {map[string]string{"linguist-vendored": "true"}, sizeRule{kind: ruleSkip}},
		"bytes-unset":       {map[string]string{"ws-size-guard-bytes": "unset"}, sizeRule{kind: ruleSkip}},
		"legacy-unset":      {map[string]string{"ws-size-guard": "unset"}, sizeRule{kind: ruleSkip}},
		"bytes-set":         {map[string]string{"ws-size-guard-bytes": "set"}, sizeRule{kind: ruleDefault}},
		"bytes-suffix":      {map[string]string{"ws-size-guard-bytes": "52K"}, sizeRule{ruleBytes, 53248, "ws-size-guard-bytes"}},
		"bytes-plain":       {map[string]string{"ws-size-guard-bytes": "53248"}, sizeRule{ruleBytes, 53248, "ws-size-guard-bytes"}},
		"bytes-zero":        {map[string]string{"ws-size-guard-bytes": "0"}, sizeRule{kind: ruleSkip}},
		"bytes-off":         {map[string]string{"ws-size-guard-bytes": "off"}, sizeRule{kind: ruleSkip}},
		"bytes-malformed":   {map[string]string{"ws-size-guard-bytes": "x"}, sizeRule{kind: ruleSkip}},
		"legacy-lines":      {map[string]string{"ws-size-guard": "1300"}, sizeRule{ruleLines, 1300, "ws-size-guard"}},
		"legacy-suffix":     {map[string]string{"ws-size-guard": "52K"}, sizeRule{ruleBytes, 53248, "ws-size-guard"}},
		"legacy-off":        {map[string]string{"ws-size-guard": "exempt"}, sizeRule{kind: ruleSkip}},
		"legacy-malformed":  {map[string]string{"ws-size-guard": "abc"}, sizeRule{kind: ruleSkip}},
		"bytes-beats-lines": {map[string]string{"ws-size-guard-bytes": "60K", "ws-size-guard": "10"}, sizeRule{ruleBytes, 61440, "ws-size-guard-bytes"}},
		"bytes-unset-beats": {map[string]string{"ws-size-guard-bytes": "unset", "ws-size-guard": "10"}, sizeRule{kind: ruleSkip}},
	} {
		if got := resolveSizeRule(tc.attrs); got != tc.want {
			t.Errorf("%s: resolveSizeRule(%v) = %+v, want %+v", name, tc.attrs, got, tc.want)
		}
	}
}

func TestGeneratedBanner(t *testing.T) {
	t.Parallel()
	for name, lines := range map[string][]string{
		"go":            {"// Code generated by tool; DO NOT EDIT."},
		"javascript":    {"// Generated from TypeScript sources. DO NOT EDIT."},
		"css":           {"/* Generated by cssgen. DO NOT EDIT */"},
		"shell":         {"# Code generated by tool. DO NOT EDIT"},
		"html":          {"<!-- Code generated by tool. DO NOT EDIT -->"},
		"block":         {"/*", " * Code generated by tool.", " * DO NOT EDIT.", " */"},
		"prose":         {"// This source explains generated output but is authored."},
		"later-comment": {"package mcp", "// Generated by a tool. DO NOT EDIT."},
	} {
		got := generatedBanner(lines)
		if want := name != "prose" && name != "later-comment"; got != want {
			t.Errorf("generatedBanner(%q) = %t, want %t", name, got, want)
		}
	}
}

func TestGeneratedBannerCandidatesAreChunked(t *testing.T) {
	t.Parallel()
	paths := make([]string, 401)
	for i := range paths {
		paths[i] = fmt.Sprintf("generated-%d.go", i)
	}
	calls := 0
	_, err := mergeSizeGeneratedFiles(func(string, ...string) (string, error) {
		calls++
		return "", nil
	}, "", "HEAD", paths)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("generated-banner git calls = %d, want 2 for 401 candidates", calls)
	}
}

func TestFormatSizeBytes(t *testing.T) {
	t.Parallel()
	for n, want := range map[int64]string{
		44236: "43.2 KiB (44,236 B)", 40960: "40.0 KiB (40,960 B)", 100: "0.1 KiB (100 B)", 1234567: "1205.6 KiB (1,234,567 B)",
	} {
		if got := formatSizeBytes(n); got != want {
			t.Errorf("formatSizeBytes(%d) = %q, want %q", n, got, want)
		}
	}
	for n, want := range map[int64]string{40960: "40 KiB (40,960 B)", 81920: "80 KiB (81,920 B)", 100: "0.1 KiB (100 B)"} {
		if got := formatSizeLimit(n); got != want {
			t.Errorf("formatSizeLimit(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestGitMergeSizeConfigKeys(t *testing.T) {
	t.Parallel()
	configHome := filepath.Join(t.TempDir(), "config")
	root, unit := sizeFixture(t, "", map[string]int{"cross.go": 50, "notes.md": 50, "legacy.go": 50}, map[string]int{"cross.go": 150, "notes.md": 150, "legacy.go": 150})
	root = canonicalRootForTest(t, root)
	env := parallelTestEnv(t, "WS_CONFIG_HOME="+configHome, "WS_CACHE_HOME="+filepath.Join(t.TempDir(), "cache"))
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})
	t.Cleanup(s.Close)
	key, err := s.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	catalog := parseTuningCatalogResponse(t, keyedCall(t, s, 1, key, "config.list", map[string]any{"format": "json"}))
	for id, def := range map[string]string{
		wsconfig.ItemGitMergeSizeSoftBytes:  "40960",
		wsconfig.ItemGitMergeSizeHardBytes:  "81920",
		wsconfig.ItemGitMergeSizeExtensions: defaultMergeSizeExtensions,
		// The deprecated line keys stay declared with their old defaults.
		wsconfig.ItemGitMergeSizeSoftLines: "1000",
		wsconfig.ItemGitMergeSizeHardLines: "2000",
	} {
		knob := requireTuningKnob(t, catalog, id)
		if !strings.Contains(mustMarshalJSON(t, knob.Current), `"value":"`+def+`"`) {
			t.Fatalf("%s current = %s, want default %q", id, mustMarshalJSON(t, knob.Current), def)
		}
	}
	for _, id := range []string{wsconfig.ItemGitMergeSizeSoftLines, wsconfig.ItemGitMergeSizeHardLines} {
		if d := requireTuningKnob(t, catalog, id).Description; !strings.Contains(d, "Deprecated and ignored") {
			t.Fatalf("%s description does not say it is deprecated: %q", id, d)
		}
	}
	for i, bad := range []string{"-1", "abc"} {
		if resp := keyedCall(t, s, 10+i, key, "config.tune", map[string]any{"key": wsconfig.ItemGitMergeSizeSoftBytes, "value": bad}); !toolIsError(t, resp) {
			t.Fatalf("config.tune accepted soft bytes %q: %s", bad, resp)
		}
	}
	// A config written by an older ws stores the line keys: new binaries keep
	// accepting those writes, and their values never produce a warning.
	for i, kv := range [][2]string{{wsconfig.ItemGitMergeSizeSoftLines, "1"}, {wsconfig.ItemGitMergeSizeHardLines, "1"}} {
		if resp := keyedCall(t, s, 15+i, key, "config.tune", map[string]any{"key": kv[0], "value": kv[1]}); toolIsError(t, resp) {
			t.Fatalf("config.tune %s=%s: %s", kv[0], kv[1], resp)
		}
	}
	for i, kv := range [][2]string{{wsconfig.ItemGitMergeSizeSoftBytes, "100"}, {wsconfig.ItemGitMergeSizeHardBytes, "0"}, {wsconfig.ItemGitMergeSizeExtensions, "md"}} {
		if resp := keyedCall(t, s, 20+i, key, "config.tune", map[string]any{"key": kv[0], "value": kv[1]}); toolIsError(t, resp) {
			t.Fatalf("config.tune %s=%s: %s", kv[0], kv[1], resp)
		}
	}
	// The dispatch reads the tuned byte keys: only notes.md (the tuned
	// extension) warns, at the tuned soft limit; the line keys (1) are ignored.
	resp := keyedCall(t, s, 30, key, "git.merge", map[string]any{"branch": unit, "title": "merge(test): size", "ai_context": []string{"Test tuned size keys."}, "format": "json"})
	var r implMergeResult
	if err := json.Unmarshal([]byte(toolText(t, resp)), &r); err != nil {
		t.Fatalf("%v: %s", err, resp)
	}
	d := requireMergeDiagnostic(t, r, "size_soft_limit", "advisory")
	if !strings.Contains(d.Reason, "notes.md past the 0.1 KiB (100 B) soft limit") || len(r.Diagnostics) != 1 {
		t.Fatalf("diagnostics = %+v", r.Diagnostics)
	}
	// A manifest may not claim the git. namespace.
	for _, reserved := range reservedConfigPrefixes {
		if reserved == "git." {
			return
		}
	}
	t.Fatal("git. is not a reserved config prefix")
}

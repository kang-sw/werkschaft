package mcp

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsracegroup"
)

// writeRaceGroupGlobalConfig isolates the global config file and stores the
// given overrides in it (none when overrides is nil).
func writeRaceGroupGlobalConfig(t *testing.T, overrides map[string]string) {
	t.Helper()
	t.Setenv(wsconfig.EnvConfigHome, t.TempDir())
	if overrides == nil {
		return
	}
	path, err := wsconfig.GlobalPath(wsconfig.Options{})
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(map[string]any{"schema_version": 1, "overrides": overrides})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
}

func raceGroupView(row execjob.HostedJobRow, state string) execjob.HostedView {
	v := execjob.HostedView{HostedJobRow: row}
	v.LockState = state
	return v
}

func TestRaceGroupLockedEnvelopeRejections(t *testing.T) {
	writeRaceGroupGlobalConfig(t, nil)
	for _, tc := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"async omitted", map[string]any{"exe": "echo", "race_group": "g1"}, "race_group requires async: true"},
		{"async false", map[string]any{"exe": "echo", "race_group": "g1", "async": false}, "race_group requires async: true"},
		{"async non-bool", map[string]any{"exe": "echo", "race_group": "g1", "async": "true"}, "race_group requires async: true"},
		{"mode hold", map[string]any{"exe": "echo", "race_group": "g1", "async": true, "mode": "hold"}, `race_group is not permitted with mode "hold"`},
		{"mode hold with profile", map[string]any{"exe": "echo", "race_group": "g1", "async": true, "mode": "hold", "profile": "builder"}, `race_group is not permitted with mode "hold"`},
		{"empty token", map[string]any{"exe": "echo", "race_group": "", "async": true}, "race_group must be 1-64 characters"},
		{"too long", map[string]any{"exe": "echo", "race_group": strings.Repeat("a", wsracegroup.MaxTokenLen+1), "async": true}, "race_group must be 1-64 characters"},
		{"slash", map[string]any{"exe": "echo", "race_group": "a/b", "async": true}, "race_group must be 1-64 characters"},
		{"space", map[string]any{"exe": "echo", "race_group": "a b", "async": true}, "race_group must be 1-64 characters"},
		{"non-ascii", map[string]any{"exe": "echo", "race_group": "경주", "async": true}, "race_group must be 1-64 characters"},
		{"non-string", map[string]any{"exe": "echo", "race_group": float64(7), "async": true}, "race_group must be a string"},
		{"null", map[string]any{"exe": "echo", "race_group": nil, "async": true}, "race_group must be a string"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec, err := lockedLaunchSpec(tc.args)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("lockedLaunchSpec(%v) = %+v, %v; want error containing %q", tc.args, spec, err, tc.want)
			}
		})
	}
}

func TestRaceGroupLockedEnvelopeAccepts(t *testing.T) {
	writeRaceGroupGlobalConfig(t, nil)
	longest := strings.Repeat("Z", wsracegroup.MaxTokenLen)
	for _, group := range []string{"g", "build.linux_amd64-2", longest} {
		spec, err := lockedLaunchSpec(map[string]any{"exe": "echo", "race_group": group, "async": true, "mode": "run"})
		if err != nil {
			t.Fatalf("%q: %v", group, err)
		}
		if spec.RaceGroup != group || spec.RaceGroupMax != wsracegroup.DefaultMaxSiblings {
			t.Fatalf("%q: spec race = %q/%d", group, spec.RaceGroup, spec.RaceGroupMax)
		}
	}
	plain, err := lockedLaunchSpec(map[string]any{"exe": "echo"})
	if err != nil {
		t.Fatal(err)
	}
	if plain.RaceGroup != "" || plain.RaceGroupMax != 0 {
		t.Fatalf("omitted race_group changed spec: %q/%d", plain.RaceGroup, plain.RaceGroupMax)
	}
}

func TestRaceGroupLockedCapConfig(t *testing.T) {
	args := func() map[string]any {
		return map[string]any{"exe": "echo", "race_group": "g1", "async": true}
	}
	for _, tc := range []struct {
		name      string
		overrides map[string]string
		want      int
	}{
		{"unset default", nil, wsracegroup.DefaultMaxSiblings},
		{"other keys only", map[string]string{"workflow.lang": "en"}, wsracegroup.DefaultMaxSiblings},
		{"configured 3", map[string]string{wsracegroup.ConfigKey: "3"}, 3},
		{"configured 4", map[string]string{wsracegroup.ConfigKey: "4"}, 4},
		{"configured 2", map[string]string{wsracegroup.ConfigKey: "2"}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeRaceGroupGlobalConfig(t, tc.overrides)
			spec, err := lockedLaunchSpec(args())
			if err != nil {
				t.Fatal(err)
			}
			if spec.RaceGroup != "g1" || spec.RaceGroupMax != tc.want {
				t.Fatalf("spec race = %q/%d, want g1/%d", spec.RaceGroup, spec.RaceGroupMax, tc.want)
			}
		})
	}
	for _, raw := range []string{"1", "5", "0", "-2", "abc", "2.5"} {
		t.Run("invalid "+raw, func(t *testing.T) {
			writeRaceGroupGlobalConfig(t, map[string]string{wsracegroup.ConfigKey: raw})
			spec, err := lockedLaunchSpec(args())
			if err == nil || !strings.Contains(err.Error(), wsracegroup.ConfigKey) || !strings.Contains(err.Error(), "race_group") {
				t.Fatalf("configured %q: spec %+v, err %v; want error naming %s", raw, spec, err, wsracegroup.ConfigKey)
			}
			// Only a race_group launch reads the cap.
			plain, err := lockedLaunchSpec(map[string]any{"exe": "echo"})
			if err != nil || plain.RaceGroupMax != 0 {
				t.Fatalf("plain launch with invalid cap: %+v, %v", plain, err)
			}
		})
	}
}

func TestRaceGroupFormatHostedLock(t *testing.T) {
	t.Parallel()

	row := execjob.HostedJobRow{LockDomain: "domain", EndedAt: 1, LockOutcome: "cancelled", LockNotice: wsracegroup.LostNotice("exec-winner")}
	row.RaceGroup, row.RaceOutcome = "g1", wsracegroup.OutcomeLost
	var b strings.Builder
	formatHostedLock(&b, raceGroupView(row, "done"), false)
	got := b.String()
	want := "race_group: g1\nrace_outcome: race_lost\nlock_notice: race_lost: winner=exec-winner\n"
	if !strings.Contains(got, want) || !strings.Contains(got, "lock_outcome: cancelled\n") {
		t.Fatalf("lost sibling output:\n%s\nwant substring:\n%s", got, want)
	}

	winner := execjob.HostedJobRow{LockDomain: "domain"}
	winner.RaceGroup, winner.RaceOutcome = "g1", wsracegroup.OutcomeWinner
	b.Reset()
	formatHostedLock(&b, raceGroupView(winner, "running"), true)
	if got := b.String(); !strings.Contains(got, "race_group: g1\nrace_outcome: winner\n") {
		t.Fatalf("winner output:\n%s", got)
	}

	undecided := execjob.HostedJobRow{LockDomain: "domain"}
	undecided.RaceGroup = "g1"
	b.Reset()
	formatHostedLock(&b, raceGroupView(undecided, "queued"), true)
	if got := b.String(); !strings.Contains(got, "race_group: g1\n") || strings.Contains(got, "race_outcome:") {
		t.Fatalf("undecided output:\n%s", got)
	}

	b.Reset()
	formatHostedLock(&b, raceGroupView(execjob.HostedJobRow{LockDomain: "domain"}, "running"), true)
	if got := b.String(); strings.Contains(got, "race_") {
		t.Fatalf("unraced output carries race lines:\n%s", got)
	}
}

func TestRaceGroupMaxSiblingsConfigTune(t *testing.T) {
	useLeadProfile(t)
	useResourceFixture(t, buildOverrideTestTree(t))
	t.Setenv("WS_MCP_NO_AGENT", "1")
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	root := t.TempDir()
	initGit(t, root)
	s := NewServer(root, "test")
	key, _ := parseLoginResponse(t, callLogin(t, s, 900811, root, nil))
	const item = wsracegroup.ConfigKey
	entry, ok := resolveConfigEntryForKey(item)
	if !ok || !entry.GlobalOnly() || entry.DefaultScope() != wsconfig.ScopeGlobal || entry.Declared == nil || entry.Declared.Type != declaredTypeInteger || !entry.RequiresLeadAuthority {
		t.Fatalf("registry posture: %+v", entry)
	}
	check := func(value, scope string) {
		t.Helper()
		got := configGetJSON(t, s, 1, map[string]any{"key": item, "session_key": key})
		if got.Value != value || got.Scope != scope {
			t.Fatalf("get = %+v, want %s/%s", got, value, scope)
		}
	}
	check("2", "builtin")
	catalog := parseTuningCatalogResponse(t, keyedCall(t, s, 2, key, "config.list", map[string]any{"format": "json"}))
	if knob := requireTuningKnob(t, catalog, item); knob.Writer.Tool != "config.tune" || knob.Reset == nil {
		t.Fatalf("knob = %+v", knob)
	}
	for _, value := range []string{"1", "5", "abc", "2.5"} {
		if resp := keyedCall(t, s, 3, key, "config.tune", map[string]any{"key": item, "value": value}); !toolIsError(t, resp) {
			t.Fatalf("accepted %q: %s", value, resp)
		}
	}
	for _, scope := range []string{"project", "repo", "session"} {
		if resp := keyedCall(t, s, 4, key, "config.tune", map[string]any{"key": item, "value": "3", "scope": scope}); !toolIsError(t, resp) {
			t.Fatalf("accepted scope %s: %s", scope, resp)
		}
	}
	if resp := keyedCall(t, s, 5, key, "config.tune", map[string]any{"key": item, "value": "3"}); toolIsError(t, resp) {
		t.Fatal(string(resp))
	}
	check("3", "global")
	spec, err := lockedLaunchSpec(map[string]any{"exe": "echo", "race_group": "g1", "async": true})
	if err != nil || spec.RaceGroupMax != 3 {
		t.Fatalf("launch after tune: %+v, %v", spec, err)
	}
	if resp := keyedCall(t, s, 6, key, "config.tune", map[string]any{"key": item, "reset": true}); toolIsError(t, resp) {
		t.Fatal(string(resp))
	}
	check("2", "builtin")
}

package wsreview

import (
	"context"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsgit"
)

func policyValues(values map[string]string) PolicyLookup {
	return func(key string) (string, bool) { v, ok := values[key]; return v, ok }
}

func TestCheckpointPolicyPrecedence(t *testing.T) {
	for _, tc := range []struct {
		name, file    string
		values        map[string]string
		merges, lines int
		legacy        bool
	}{
		{"builtin", "", nil, 10, 5000, false},
		{"file", "merges: 3\nlines: 9\n", nil, 3, 9, false},
		{"config independently wins", "merges: 3\nlines: 9\n", map[string]string{wsconfig.ItemReviewWatermarkMerges: "2"}, 2, 9, false},
		{"config leaves legacy", "staleness: 4 commits\n", map[string]string{wsconfig.ItemReviewWatermarkLines: "7"}, 10, 7, false},
		{"legacy preserved", "staleness: 4 commits\n", nil, 10, 5000, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			checkpointTestWriteFile(t, root, "ai-docs/_review.local.md", []byte("## Checkpoint Nudge\n"+tc.file))
			p := ResolveCheckpointPolicy(root, policyValues(tc.values))
			if p.Mode != WatermarkNudge || p.config.merges != tc.merges || p.config.lines != tc.lines || p.config.legacyOnly != tc.legacy {
				t.Fatalf("policy=%+v config=%+v", p, p.config)
			}
		})
	}
	root := t.TempDir()
	checkpointTestWriteFile(t, root, "ai-docs/_review.local.md", []byte("## Checkpoint Nudge\nmerges: 3\n"))
	p := ResolveCheckpointPolicy(root, func(key string) (string, bool) { return "88", false })
	if p.config.merges != 3 {
		t.Fatalf("builtin lookup overrode file: %+v", p)
	}
}

func TestCheckpointPolicyModesAndLegacy(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		root, head := checkpointStatusSeed(t, "main")
		file := "lines: 1\n"
		if legacy {
			file = "staleness: 1 commits\n"
		}
		checkpointTestWriteFile(t, root, "ai-docs/_review.local.md", []byte("## Checkpoint Nudge\n"+file))
		checkpointTestCommit(t, root, "next")
		for _, mode := range []string{WatermarkOff, WatermarkNudge, WatermarkRequire} {
			p := ResolveCheckpointPolicy(root, policyValues(map[string]string{wsconfig.ItemReviewWatermarkMode: mode}))
			st := CheckpointStatusWithPolicy(context.Background(), wsgit.ExecRunner{}, root, p)
			text := CheckpointNudgeWithPolicy(context.Background(), wsgit.ExecRunner{}, root, p)
			if st.Mode != mode || st.State != CheckpointWarn || st.LegacyMode != legacy || text != st.NudgeText {
				t.Fatalf("status=%+v text=%q", st, text)
			}
			if mode == WatermarkOff {
				if text != "" || st.Nudge {
					t.Fatalf("off nudged: %+v", st)
				}
			} else if mode == WatermarkNudge {
				if !strings.Contains(text, "run an immediate range sweep unless one is already in flight on this track") || strings.Contains(text, "debt-reset") {
					t.Fatalf("nudge=%s", text)
				}
			} else {
				for _, want := range []string{"git.merge", head + "..main", "Commit the ledger stamp on the track", "debt-reset", "unreviewed", "release gate"} {
					if !strings.Contains(text, want) {
						t.Fatalf("require text lacks %q: %s", want, text)
					}
				}
			}
		}
	}
}

func TestDebtResetRoundTripsFrontier(t *testing.T) {
	root, head := checkpointStatusSeed(t, "main")
	next := checkpointTestCommit(t, root, "next")
	if err := Append(root, Entry{Base: head, Head: next, Verdict: VerdictBootstrap, Ref: "debt-reset"}); err != nil {
		t.Fatal(err)
	}
	entry, found, err := Frontier(root)
	if err != nil || !found || entry.Head != next || entry.Verdict != VerdictBootstrap || entry.Ref != "debt-reset" {
		t.Fatalf("frontier=%+v found=%v err=%v", entry, found, err)
	}
}

func TestResolveWatermarkModeFallback(t *testing.T) {
	if got := ResolveWatermarkMode(nil); got != WatermarkNudge {
		t.Fatalf("nil lookup = %s", got)
	}
	for _, value := range []string{"", "unknown", "sweep", WatermarkNudge, WatermarkRequire, WatermarkOff} {
		want := value
		if value == "" || value == "unknown" || value == "sweep" {
			want = WatermarkNudge
		}
		if got := ResolveWatermarkMode(policyValues(map[string]string{wsconfig.ItemReviewWatermarkMode: value})); got != want {
			t.Fatalf("%q = %s, want %s", value, got, want)
		}
	}
}

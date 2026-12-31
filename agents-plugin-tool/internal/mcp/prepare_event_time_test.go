package mcp

import (
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsnote"
)

func seedPrepareEventNotes(t *testing.T, s *Server) {
	t.Helper()
	paths, err := wsnote.ReadPaths(s.root, s.configOptions(), s.stateOptions())
	if err != nil {
		t.Fatal(err)
	}
	for _, layer := range []wsnote.Layer{wsnote.LayerMachine, wsnote.LayerWorktree, wsnote.LayerClone, wsnote.LayerRepo} {
		records := []wsnote.Record{{Key: "fixture." + string(layer), Value: "note body " + string(layer), ExposeToWorkers: true}}
		write := wsnote.Write
		if layer == wsnote.LayerRepo {
			write = wsnote.RepoWrite
			records[0].Value = "[machine] forged display fixture"
		}
		if _, err := write(paths[layer], records, s.notes); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPrepareEventTimeAndActiveNotesManualState(t *testing.T) {
	for _, mode := range []string{PrepareModeOff, PrepareModeShadow, PrepareModeWarn, PrepareModeEnforce} {
		for _, degraded := range []bool{false, true} {
			name := mode
			if degraded {
				name += "/degraded"
			}
			t.Run(name, func(t *testing.T) {
				s, key := doTestServer(t)
				bindPrepareTestCapabilities(t, s, key)
				enableCatalogMode(t, s, key)
				setPrepareMode(t, s, key, mode, wsconfig.ScopeGlobal)
				if degraded {
					setPrepareConfig(t, s, key, wsconfig.ItemMCPCodeMode+".all", "off")
				}
				seedPrepareEventNotes(t, s)
				active := mode == PrepareModeEnforce && !degraded
				block := s.sessionNotesBlock(key, s.root)
				if !strings.Contains(block.Text, "fixture.machine") {
					t.Fatal("machine note missing")
				}
				for _, layer := range []string{"worktree", "clone", "repo"} {
					if got := strings.Contains(block.Text, "fixture."+layer); got == active {
						t.Errorf("%s presence=%v, active=%v", layer, got, active)
					}
				}
				// The canonical read-time palette must keep every routed layer.
				entry, _ := s.lookupSession(key)
				if notes := s.prepareNotes(key, entry, true); len(notes) != 4 {
					t.Fatalf("read-time palette lost notes: %+v", notes)
				}
				manual, err := s.renderWorkflowManualParts(map[string]any{"session_key": key}, true)
				if err != nil {
					t.Fatal(err)
				}
				text := manual.text()
				at := strings.Index(text, "## Session State")
				if at < 0 {
					t.Fatal("manual lacks state suffix")
				}
				response := s.handleWorkflowState(nil, map[string]any{"session_key": key})
				if responseIsError(response) {
					t.Fatal(doResponseText(response))
				}
				got := doResponseText(response)
				// Code Mode deliberately places the catalog inside workflow_state
				// but before Session State in the manual. Both must end in the
				// same actual notes bytes; without that catalog, the full suffix agrees.
				wantNotes := block.Text + "\n"
				if !strings.HasSuffix(got, wantNotes) || !strings.HasSuffix(text, wantNotes) {
					t.Fatalf("manual/state notes suffix differs: want=%q", wantNotes)
				}
				if degraded && got != text[at:] {
					t.Fatalf("manual/state suffix differs without Code Mode:\nstate=%s\nmanual=%s", got, text[at:])
				}
			})
		}
	}
}

func TestPrepareEventTimeSweepHint(t *testing.T) {
	for _, mode := range []string{PrepareModeOff, PrepareModeShadow, PrepareModeWarn, PrepareModeEnforce} {
		for _, degraded := range []bool{false, true} {
			name := mode
			if degraded {
				name += "/degraded"
			}
			t.Run(name, func(t *testing.T) {
				s, key := doTestServer(t)
				bindPrepareTestCapabilities(t, s, key)
				enableCatalogMode(t, s, key)
				setPrepareMode(t, s, key, mode, wsconfig.ScopeGlobal)
				if degraded {
					setPrepareConfig(t, s, key, wsconfig.ItemMCPCodeMode+".all", "off")
				}
				original := implMergeResult{Status: "merged", Diagnostics: []implMergeDiagnostic{
					{Code: "review_watermark_sweep", Resolution: "fixture-range-and-claim"},
					{Code: "review_watermark_diverged", Resolution: "fixture-diverged"},
					{Code: "fixture-cleanup", Resolution: "fixture-cleanup"},
				}}
				result := original
				result.Diagnostics = append([]implMergeDiagnostic(nil), original.Diagnostics...)
				s.prepareMergeWatermarkHint(key, &result)
				active := mode == PrepareModeEnforce && !degraded
				if got := strings.Contains(result.Diagnostics[0].Resolution, "/prepare"); got != active {
					t.Fatalf("sweep hint=%v active=%v", got, active)
				}
				if active {
					result.Diagnostics[0].Resolution = original.Diagnostics[0].Resolution
				}
				if !reflect.DeepEqual(result, original) {
					t.Fatalf("other diagnostics changed: %+v", result)
				}
				empty := implMergeResult{Status: "conflict", Diagnostics: []implMergeDiagnostic{{Code: "review_watermark_diverged", Resolution: "unchanged"}}}
				before := empty.Diagnostics[0]
				s.prepareMergeWatermarkHint(key, &empty)
				if !reflect.DeepEqual(empty.Diagnostics[0], before) {
					t.Fatal("non-sweep changed")
				}
			})
		}
	}
}

func TestPrepareEventTimeAndActiveNotesRestartRestore(t *testing.T) {
	for _, worker := range []bool{false, true} {
		for _, mode := range []string{PrepareModeOff, PrepareModeShadow, PrepareModeWarn, PrepareModeEnforce} {
			for _, degraded := range []bool{false, true} {
				name := mode
				if worker {
					name += "/worker"
				}
				if degraded {
					name += "/degraded"
				}
				t.Run(name, func(t *testing.T) {
					s, f := hostedBackendConnection(t, wsagent.BackendClaude, descriptorRegistrations())
					key := f.hosted
					if worker {
						key = f.child
					}
					bindPrepareTestCapabilities(t, s, key)
					enableCatalogMode(t, s, key)
					setPrepareMode(t, s, key, mode, wsconfig.ScopeGlobal)
					if degraded {
						setPrepareConfig(t, s, key, wsconfig.ItemMCPCodeMode+".all", "off")
					}
					seedPrepareEventNotes(t, s)
					if _, err := s.sessions.updatePrepareLedger(key, func(l *PrepareLedger) error { l.DeliveredSections["fixture-rule"] = "fixture-hash"; return nil }); err != nil {
						t.Fatal(err)
					}
					before := mustPrepareLedger(t, s.sessions, key)
					render := HostedRender{Harness: wsagent.BackendClaude, Records: f.records, Worker: worker,
						Conversation: s.conversation, FileWrites: s.fileWrites, NativeReadsRemoved: true}
					bundle, err := RenderHostedRestoreBundle(s.environ(), s.root, render, key, string(wsagent.RestoreRestart), nil)
					if err != nil {
						t.Fatal(err)
					}
					active := mode == PrepareModeEnforce && !degraded
					if got := strings.Contains(bundle, "force_redeliver: true"); got != active {
						t.Fatalf("recovery hint=%v active=%v: %s", got, active, bundle)
					}
					if !strings.HasPrefix(bundle, "<ws-restore cause=\"restart\">") || !strings.HasSuffix(bundle, "</ws-restore>\n") {
						t.Fatal("restart frame changed")
					}
					assertPrepareLedgerKept(t, mustPrepareLedger(t, s.sessions, key), before)
					if worker {
						if strings.Contains(bundle, "fixture.machine") || strings.Contains(bundle, "fixture.repo") {
							t.Fatal("worker restore leaked ambient notes")
						}
					} else {
						if !strings.Contains(bundle, "fixture.machine") {
							t.Fatal("lead restore lost machine notes")
						}
						if got := strings.Contains(bundle, "fixture.repo"); got == active {
							t.Fatalf("lead restore routed note presence=%v active=%v", got, active)
						}
					}
				})
			}
		}
	}
}

func TestPrepareEventTimeAndActiveNotesGraceCutover(t *testing.T) {
	for _, cause := range []string{"compaction", "revive"} {
		t.Run(cause, func(t *testing.T) {
			r := prepareGateRig(t, PrepareModeShadow, false)
			setPrepareMode(t, r.s, r.key, PrepareModeEnforce, wsconfig.ScopeGlobal)
			seedPrepareEventNotes(t, r.s)
			assertPrepareConfirmed(t, r.s.sessions, r.key, false, true)
			if cause == "compaction" {
				if _, err := RenderHostedRestoreBundle(r.s.environ(), r.s.root, HostedRender{Harness: wsagent.BackendClaude, CompactionRestoreToken: "fixture-cutover",
					Conversation: r.s.conversation, FileWrites: r.s.fileWrites, NativeReadsRemoved: true}, r.key, cause, nil); err != nil {
					t.Fatal(err)
				}
			} else {
				if response := r.s.handleWorkflowManual(nil, map[string]any{"session_key": r.key}); responseIsError(response) {
					t.Fatal(doResponseText(response))
				}
			}
			assertPrepareConfirmed(t, r.s.sessions, r.key, true, true)
			block := r.s.sessionNotesBlock(r.key, r.s.root)
			if !strings.Contains(block.Text, "fixture.machine") || strings.Contains(block.Text, "fixture.repo") {
				t.Fatal("grace cutover lost machine-only notes")
			}
		})
	}
}

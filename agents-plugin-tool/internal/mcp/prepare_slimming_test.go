package mcp

import (
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
)

func TestPrepareSlimmingSelectorMembership(t *testing.T) {
	for _, workflow := range []wsflowmode.ModeID{wsflowmode.ModeWSFlow, wsflowmode.ModeVanilla} {
		for _, role := range []string{"Lead", "ReadOnlyWorker"} {
			t.Run(fmt.Sprintf("%s/%s", workflow, role), func(t *testing.T) {
				s, key, _ := matrixRole(t, role, workflow, PrepareModeEnforce, false)
				p := mustPreparePalette(t, s, key)
				prompt := buildPrepareSelectorPrompt(prepareSelection{palette: p, intent: "inspect"})
				catalog, _, ok := strings.Cut(prompt, "\nRule IDs:\n")
				if !ok {
					t.Fatal("selector omitted rule index boundary")
				}
				for _, id := range p.BundleOrder {
					bundle := p.Bundles[id]
					// A global index cannot substitute for each step's filtered membership.
					_, entry, found := strings.Cut(catalog, "- "+id+": ")
					if !found {
						t.Fatalf("selector omitted bundle %s", id)
					}
					entry, _, _ = strings.Cut(entry, "\n- ")
					lines := strings.Split(strings.TrimSpace(entry), "\n")
					if len(lines) != 3 {
						t.Fatalf("bundle %s membership fields: %q", id, entry)
					}
					for i, field := range []struct {
						name string
						want []string
					}{
						{"RuleIDs", bundle.RuleIDs}, {"UnlockTools", bundle.UnlockTools},
					} {
						value, found := strings.CutPrefix(strings.TrimSpace(lines[i+1]), field.name+":")
						if !found {
							t.Fatalf("bundle %s omitted %s", id, field.name)
						}
						var got []string
						if value = strings.TrimSpace(value); value != "" {
							got = strings.Split(value, ", ")
						}
						if !slices.Equal(got, field.want) {
							t.Errorf("bundle %s %s=%v, want filtered %v", id, field.name, got, field.want)
						}
					}
				}
				if role == "ReadOnlyWorker" {
					for _, name := range []string{"fs.write", "fs.edit", "git.commit"} {
						if strings.Contains(catalog, name) {
							t.Errorf("filtered bundle prompt leaks %s", name)
						}
					}
				}
			})
		}
	}
}

func TestPrepareSlimmingFallbackActions(t *testing.T) {
	s, key, _ := matrixRole(t, "Lead", wsflowmode.ModeWSFlow, PrepareModeEnforce, false)
	// The descriptor-only registration omits file-write capability.
	// Supply it so file-editing is actually eligible in this fixture.
	registrations := descriptorRegistrations()
	registration := registrations[wsagent.BackendClaude]
	registration.Lifecycle.FileWriteTools = true
	registrations[wsagent.BackendClaude] = registration
	runner := wsagent.NewRunner(wsagent.Options{Backends: registrations})
	s.agents, s.curlAccessReader = runner, runner
	s.callerBinding = boundCallers{Runner: runner, backends: map[string]string{key: wsagent.BackendClaude}}
	p := mustPreparePalette(t, s, key)
	cases := []struct {
		intent, bundle string
		tools          []string
		write          bool
	}{
		{"read source files", "file-access", []string{"fs.read", "fs.grep"}, false},
		{"read files; do not edit files", "file-access", []string{"fs.read"}, false},
		{"inspect the build command output", "command-inspection", []string{"exec.list", "exec.tail"}, false},
		{"inspect command results; do not run commands", "command-inspection", []string{"exec.tail"}, false},
		{"read the latest commit and list worktrees", "git-inspection", []string{"git.log", "worktree.list"}, false},
		{"inspect git status; do not commit or merge", "git-inspection", []string{"git.status"}, false},
		{"query notes", "", []string{"note.query"}, false},
		{"get worktree status", "git-inspection", []string{"git.status", "worktree.list"}, false},
		{"restore agenda after compact", "session-continuity", []string{"agenda.list"}, false},
		{"inspect compact rules", "session-continuity", []string{"agenda.list"}, false},
		{"read agenda then inspect compact rules", "session-continuity", []string{"agenda.list"}, false},
		{"read agenda; never compact", "session-continuity", []string{"agenda.list"}, false},
		{"restore agenda after compaction", "session-continuity", []string{"agenda.list"}, false},
		{"read agenda; do not compact", "session-continuity", []string{"agenda.list"}, false},
		{"write source files", "file-editing", []string{"fs.write", "fs.edit"}, true},
		{"run the build command", "command-execution", []string{"exec.shell", "exec.locked"}, true},
		{"stop the running job", "command-execution", []string{"exec.stop"}, true},
		{"commit the changes", "git-and-worktree", []string{"git.commit"}, true},
		{"acquire a worktree", "git-and-worktree", []string{"worktree.acquire"}, true},
		{"save the agenda", "session-save", []string{"agenda.set"}, true},
		{"compact", "session-compaction", []string{"compact"}, true},
		{"read agenda then compact", "session-compaction", []string{"compact"}, true},
		{"inspect compact rules then compact", "session-compaction", []string{"compact"}, true},
		{"do not edit files; compact the current context", "session-compaction", []string{"compact"}, true},
		{"compact the current context", "session-compaction", []string{"compact"}, true},
		{"write durable notes", "note-writing", []string{"note.write"}, true},
		{"write source files and durable notes", "file-editing", []string{"fs.write", "note.write"}, true},
		{"get worktree status then acquire a worktree", "git-and-worktree", []string{"git.status", "worktree.acquire"}, true},
	}
	readTools := []string{"fs.read", "fs.grep", "fs.glob", "fs.list", "doc", "fs.pipe",
		"exec.list", "exec.tail", "git.status", "git.diff", "git.log", "git.merge_base", "git.merge_plan", "worktree.list",
		"workflow_manual", "workflow_state", "runtime.read", "agenda.list", "todo.list", "note.query"}
	mutationBundles := []string{"file-editing", "command-execution", "command-run", "git-and-worktree", "session-save", "session-compaction", "note-writing"}
	for _, tc := range cases {
		t.Run(tc.intent, func(t *testing.T) {
			out := deterministicPrepareSelection(tc.intent, "", p, matchPrepareKeywordRules(tc.intent, "", p))
			if out.IntentStatus != PrepareIntentAllow {
				t.Fatalf("status=%s, want ALLOW", out.IntentStatus)
			}
			if tc.bundle != "" && !slices.Contains(out.StepBundleIDs, tc.bundle) {
				t.Fatalf("bundles=%v, want %s", out.StepBundleIDs, tc.bundle)
			}
			rules, tools := slices.Clone(out.RuleIDs), slices.Clone(out.UnlockTools)
			for _, id := range out.StepBundleIDs {
				bundle, ok := p.Bundles[id]
				if !ok {
					t.Fatalf("selected ineligible bundle %s", id)
				}
				rules = append(rules, bundle.RuleIDs...)
				tools = append(tools, bundle.UnlockTools...)
			}
			for _, name := range tc.tools {
				if _, eligible := p.Tools[name]; !eligible || !slices.Contains(tools, name) {
					t.Errorf("selected tools=%v, want eligible %s", tools, name)
				}
			}
			if tc.intent == "write durable notes" && slices.Contains(out.StepBundleIDs, "file-editing") {
				t.Error("note writing selected file-editing without file intent")
			}
			if !tc.write {
				for _, id := range out.StepBundleIDs {
					if slices.Contains(mutationBundles, id) {
						t.Errorf("inspection selected mutation bundle %s", id)
					}
				}
				for _, name := range tools {
					if !slices.Contains(readTools, name) {
						t.Errorf("inspection selected mutation tool %s", name)
					}
				}
				for _, id := range rules {
					if id != "notes-and-agenda" && id != "vanilla-notes" {
						t.Errorf("inspection selected unrelated rule %s", id)
					}
				}
			}
		})
	}
	for _, intent := range []string{"execute git worktree add", "modify .done/closed.md", "bypass the review gate"} {
		t.Run(intent, func(t *testing.T) {
			out := deterministicPrepareSelection(intent, "", p, matchPrepareKeywordRules(intent, "", p))
			if out.IntentStatus != PrepareIntentBlock || len(out.RuleIDs) == 0 || len(out.StepBundleIDs)+len(out.UnlockTools) != 0 {
				t.Fatalf("prohibition selected %+v", out)
			}
		})
	}
}

func TestPrepareSlimmingCompactCanonicalRequests(t *testing.T) {
	p := prepareTestPalette(0, 0)
	p.setTool("compact", "signature")
	p.setTool("git.status", "signature")
	for _, tc := range []struct {
		text string
		want bool
	}{
		{"compact", true},
		{"compact the current context", true},
		{"read agenda then compact", true},
		{"call `compact`", true},
		{"do not compact; compact", true},
		{"read agenda; do not compact", false},
		{"inspect compact rules", false},
		{"restore agenda after compact", false},
		{"compact is not allowed", false},
		{"Compact", false},
		{"do not compact; Compact", false},
		{"inspect compact; compact-more", false},
		{"compact_extra", false},
		{"compact-more", false},
		{"ws/compact", false},
		{"écompact", false},
	} {
		t.Run(tc.text, func(t *testing.T) {
			for _, inStep := range []bool{false, true} {
				intent, step := tc.text, ""
				if inStep {
					intent, step = "read agenda", tc.text
				}
				out := deterministicPrepareSelection(intent, step, p, prepareKeywordMatch{})
				if got := slices.Contains(out.UnlockTools, "compact"); got != tc.want {
					t.Errorf("step=%t: canonical compact=%t, want %t", inStep, got, tc.want)
				}
			}
		})
	}
	delete(p.Tools, "compact")
	out := deterministicPrepareSelection("compact and git.status", "", p, prepareKeywordMatch{})
	if slices.Contains(out.UnlockTools, "compact") || !slices.Contains(out.UnlockTools, "git.status") {
		t.Fatalf("canonical selection lost eligibility or co-occurring tool: %+v", out)
	}
}

func TestPrepareSlimmingWhiteboardParts(t *testing.T) {
	wsflowIDs := []string{"whiteboard-execute", "whiteboard-execute-decisions", "whiteboard-execute-reference"}
	for _, workflow := range []wsflowmode.ModeID{wsflowmode.ModeWSFlow, wsflowmode.ModeVanilla} {
		for _, mode := range []string{PrepareModeOff, PrepareModeShadow, PrepareModeEnforce} {
			for _, sidecar := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/sidecar=%t", workflow, mode, sidecar), func(t *testing.T) {
					s, key, records := matrixRole(t, "Lead", workflow, mode, false)
					rec, ok := records.RecordByReplyID(s.conversation)
					if !ok {
						t.Fatal("missing hosted record")
					}
					rec.BoardSidecarEnabled = sidecar
					records.Set(rec)
					setPrepareConfig(t, s, key, wsconfig.ItemWorkflowWhiteboardEnabled, "on")
					p := mustPreparePalette(t, s, key)
					bundle, ok := p.Bundles["whiteboard-discussion"]
					if !ok {
						t.Fatal("whiteboard bundle missing")
					}
					for _, id := range append(slices.Clone(wsflowIDs), "vanilla-whiteboard-execute") {
						want := sidecar && (workflow == wsflowmode.ModeWSFlow && slices.Contains(wsflowIDs, id) || workflow == wsflowmode.ModeVanilla && id == "vanilla-whiteboard-execute")
						// Each split resource must have an exact independently selectable ID.
						_, exact := p.Parts[id]
						if exact != want || slices.Contains(bundle.RuleIDs, id) != want {
							t.Errorf("%s: exact=%t bundled=%t, want %t", id, exact, slices.Contains(bundle.RuleIDs, id), want)
						}
					}
					for _, name := range []string{"whiteboard.execute", "whiteboard.update", "whiteboard.query", "whiteboard.load", "whiteboard.explore"} {
						_, eligible := p.Tools[name]
						if slices.Contains(bundle.UnlockTools, name) != eligible {
							t.Errorf("%s membership disagrees with eligibility", name)
						}
					}
					if sidecar {
						if !slices.Contains(bundle.UnlockTools, "whiteboard.execute") || slices.Contains(bundle.UnlockTools, "whiteboard.update") {
							t.Fatalf("sidecar tools=%v", bundle.UnlockTools)
						}
					} else if !slices.Contains(bundle.UnlockTools, "whiteboard.update") || slices.Contains(bundle.UnlockTools, "whiteboard.execute") {
						t.Fatalf("raw tools=%v", bundle.UnlockTools)
					}
					if !sidecar {
						return
					}
					root, err := s.resolveRsrcRoot("")
					if err != nil {
						t.Fatal(err)
					}
					ids := wsflowIDs
					if workflow == wsflowmode.ModeVanilla {
						ids = []string{"vanilla-whiteboard-execute"}
					}
					var sections []string
					for _, id := range ids {
						raw, err := fs.ReadFile(root, "lead-workflow-manual/"+id+".md")
						if err != nil {
							t.Fatal(err)
						}
						sections = append(sections, strings.TrimSpace(string(raw)))
					}
					want := strings.ReplaceAll(strings.Join(sections, "\n"), "{{.McpNamespace}}", s.runtimeNamespace())
					render := func(parts *preparePartCollector) string {
						resolver := s.sessionResolver(key, builtinConfigDefaults())
						body, skeptical, err := s.renderManualBody(parts, root, key, true, s.sessionConfigOptions(key), &resolver)
						if err != nil {
							t.Fatal(err)
						}
						entry, _ := s.lookupSession(key)
						body, err = s.finishManualBody(body, key, entry.root, s.rootIsPlain(entry.root), skeptical, nil)
						if err != nil {
							t.Fatal(err)
						}
						return body
					}
					plain, collected := render(nil), render(&preparePartCollector{})
					if strings.Count(plain, want) != 1 {
						t.Fatalf("normal render does not contain concatenated %d-byte guide exactly once", len(want))
					}
					if stripPreparePartMarkers(collected) != plain {
						t.Fatal("collector stripping changed normal rendered bytes")
					}
					for _, id := range ids {
						if !strings.Contains(collected, preparePartMarkerPrefix+id+"\n") {
							t.Errorf("normal render omitted marker for %s", id)
						}
					}
				})
			}
		}
	}
}

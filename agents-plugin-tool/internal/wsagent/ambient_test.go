package wsagent

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

func agyPromptTexts(h *leadHarness, holder string) []string {
	var out []string
	for _, raw := range h.holders.acpInputs(holder, "session/prompt") {
		var params struct {
			Prompt []struct{ Type, Text string } `json:"prompt"`
		}
		_ = json.Unmarshal(raw, &params)
		if len(params.Prompt) == 1 && params.Prompt[0].Type == "text" {
			out = append(out, params.Prompt[0].Text)
		}
	}
	return out
}

// ambientKeyStore answers every key with value, except the delegation posture,
// which stays on. reads and postureReads count the two apart.
type ambientKeyStore struct {
	value        string
	reads        atomic.Int32
	postureReads atomic.Int32
}

func (s *ambientKeyStore) Mint(string) (string, error) { return "key", nil }
func (s *ambientKeyStore) Ensure(string, string) error { return nil }
func (s *ambientKeyStore) Root(string) (string, bool)  { return "", false }
func (s *ambientKeyStore) GetOverride(_, item string) (string, bool) {
	if item == wsconfig.ItemWorkflowPreferSubagent {
		s.postureReads.Add(1)
		return delegationPostureOn, true
	}
	s.reads.Add(1)
	return s.value, s.value != ""
}

func TestWorkflowLanguageInstruction(t *testing.T) {
	t.Parallel()
	if got := WorkflowLanguageInstruction("  Korean  "); got != "Respond to the user in Korean. Write ticket frontmatter titles and user-facing agent labels in that language. Keep all internal reasoning, subagent prompts, code comments, and other AI-authored artifacts in English." {
		t.Fatalf("instruction = %q", got)
	}
	if got := WorkflowLanguageInstruction("  "); got != "" {
		t.Fatalf("empty instruction = %q", got)
	}
}

func TestTurnInputAmbientOrderingAndRoles(t *testing.T) {
	t.Parallel()
	wantBlock := ambientBlock(WorkflowLanguageInstruction("Korean"))
	for _, backend := range []string{BackendClaude, BackendCodex, BackendAgy, BackendPi} {
		t.Run(backend+" lead", func(t *testing.T) {
			c := &conv{rec: Record{Lead: true, Backend: backend}, ambient: wantBlock, compactNote: "restore once"}
			got := c.turnInput("ordinary")
			if got != "restore once\n\nordinary\n\n"+wantBlock {
				t.Fatalf("turn input = %q", got)
			}
			if got := c.turnInput("playbook body"); got != "restore once\n\nplaybook body\n\n"+wantBlock {
				t.Fatalf("composition must not consume the note itself: %q", got)
			}
		})
	}
	worker := &conv{rec: Record{Backend: BackendCodex}, compactNote: "restore once"}
	if got := worker.turnInput("ordinary"); got != "restore once\n\nordinary" {
		t.Fatalf("worker input = %q", got)
	}
}

func TestHostedLeadAmbientReachesEveryBackendSend(t *testing.T) {
	t.Parallel()
	type backendCase struct {
		name   string
		new    func(*testing.T) (*leadHarness, func(string))
		start  func(*leadHarness)
		inputs func(*leadHarness, string) []string
	}
	cases := []backendCase{
		{
			name: BackendClaude,
			new: func(t *testing.T) (*leadHarness, func(string)) {
				return newLeadHarness(t), func(string) {}
			},
			start:  func(h *leadHarness) { h.start() },
			inputs: (*leadHarness).userInputs,
		},
		{
			name: BackendCodex,
			new: func(t *testing.T) (*leadHarness, func(string)) {
				h, fake := newCodexLeadHarness(t)
				return h, func(id string) { fake.replyID = id }
			},
			start:  func(h *leadHarness) { h.startAt(codexSyntheticEndpoint) },
			inputs: codexUserInputs,
		},
		{
			name: BackendAgy,
			new: func(t *testing.T) (*leadHarness, func(string)) {
				h, fake := newAgyLeadHarness(t)
				return h, func(id string) { fake.replyID = id }
			},
			start:  func(h *leadHarness) { h.startAt("http://127.0.0.1:1") },
			inputs: agyPromptTexts,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, bind := tc.new(t)
			resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
			if err := resolver.Set(wsconfig.ItemWorkflowLang, "Korean", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
				t.Fatal(err)
			}
			tc.start(h)
			id := h.lead(tc.name, LeadOptions{}).ID
			bind(id)
			h.send(id, "hello")
			holder := h.holder(id)
			want := h.envelope("hello") + "\n\n" + ambientBlock(WorkflowLanguageInstruction("Korean"))
			eventually(t, tc.name+" ambient input", func() bool {
				return slices.Equal(tc.inputs(h, holder), []string{want})
			})
		})
	}
}

func TestAmbientCacheReadsOnlyOnRefresh(t *testing.T) {
	t.Parallel()
	store := &ambientKeyStore{value: "Korean"}
	r := &Runner{opts: Options{Keys: store, Config: wsconfig.Options{}}, convs: map[string]*conv{}}
	c := &conv{r: r, rec: Record{Lead: true, WSKey: "lead-key", Root: t.TempDir(), ReplyID: "lead"}}
	checkReads := func(when string, want int32) {
		t.Helper()
		if lang, posture := store.reads.Load(), store.postureReads.Load(); lang != want || posture != want {
			t.Fatalf("%s config reads = %d language, %d posture, want %d each", when, lang, posture, want)
		}
	}
	c.refreshAmbient()
	checkReads("initial", 1)
	for range 5 {
		got := c.turnInput("hello")
		if strings.Count(got, "<"+ambientBlockName+">") != 1 {
			t.Fatalf("ambient count = %d in %q", strings.Count(got, "<"+ambientBlockName+">"), got)
		}
	}
	checkReads("steady-state", 1)
	store.value = "Japanese"
	c.refreshAmbient()
	checkReads("refresh", 2)
	if got := c.turnInput("hello"); !strings.Contains(got, "Respond to the user in Japanese.") || strings.Count(got, "<"+ambientBlockName+">") != 1 {
		t.Fatalf("refreshed input = %q", got)
	}
}

func TestHostedLeadAmbientSendRefreshRetryAndHistory(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	reg := h.opts.Backends[BackendClaude]
	reg.PlaybookCommands = true
	h.opts.Backends[BackendClaude] = reg
	h.opts.PlaybookCommands = func() ([]wslive.SlashCommand, error) {
		return []wslive.SlashCommand{{Name: "lead-run", Description: "Run a ticket"}}, nil
	}
	h.opts.ExpandCommand = func(_, _, _, _ string) (string, error) {
		return "# Lead Run\nbody", nil
	}
	resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemWorkflowLang, "Korean", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	h.start()

	id := h.lead(BackendClaude, LeadOptions{}).ID
	h.send(id, "one")
	holder := h.holder(id)
	korean := ambientBlock(WorkflowLanguageInstruction("Korean"))
	eventually(t, "ordinary turn ambient", func() bool {
		return slices.Equal(h.userInputs(holder), []string{h.envelope("one") + "\n\n" + korean})
	})
	h.holders.out(holder, turnLines("sess-1", "u1", "first")...)
	h.idle(id)

	if err := resolver.Set(wsconfig.ItemWorkflowLang, "Japanese", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	h.runner.RefreshAmbient()
	h.sendCommand(id, "lead-run", "ticket-x")
	playbook := playbookCommandTurn(wsinbox.Command{Name: "lead-run", Args: "ticket-x"}, "# Lead Run\nbody")
	japanese := ambientBlock(WorkflowLanguageInstruction("Japanese"))
	eventually(t, "expanded playbook turn ambient", func() bool {
		return slices.Equal(h.userInputs(holder), []string{
			h.envelope("one") + "\n\n" + korean,
			playbook + "\n\n" + japanese,
		})
	})
	h.holders.out(holder, turnLines("sess-1", "u2", "ran")...)
	h.idle(id)

	// A failed send keeps the original input and retries it on a fresh process;
	// composition is repeated from the unwrapped queue value, so ambient appears
	// exactly once rather than nesting around the prior attempt.
	h.holders.failInputs("user", 1)
	h.send(id, "retry")
	var retryHolder string
	eventually(t, "retried turn ambient", func() bool {
		retryHolder = h.record(id).HolderID
		if retryHolder == "" || retryHolder == holder {
			return false
		}
		got := h.userInputs(retryHolder)
		return slices.Equal(got, []string{h.envelope("retry") + "\n\n" + japanese}) &&
			strings.Count(got[0], "<"+ambientBlockName+">") == 1
	})
	h.holders.out(retryHolder, turnLines("sess-2", "u3", "retried")...)
	h.idle(id)

	// The dashboard/history projection retains only the original user text and
	// typed command; model-only ambient never becomes a visible user message.
	if got, want := ringTexts(h.ring(id), wslive.RingUser), []string{h.envelope("one"), "/lead-run ticket-x", h.envelope("retry")}; !slices.Equal(got, want) {
		t.Fatalf("visible user history = %q, want %q", got, want)
	}
}

// Ordinary turns, mail wakes and nudges share turnInput; steers share the
// epoch tracker so neither path repeats a structural instruction.
func TestParallelAmbientEpochAndDeltas(t *testing.T) {
	t.Parallel()
	c := &conv{rec: Record{Lead: true, WhiteboardOnly: true}, parallelWorktree: true,
		ambient: ambientBlock(WorkflowLanguageInstruction("Korean"))}
	check := func(text, want string) {
		t.Helper()
		c.compactionAmbientSettled(true)
		if want != "" && !strings.Contains(text, want) {
			t.Fatalf("missing %q in %q", want, text)
		}
		if want == "" && (strings.Contains(text, ParallelWorktreeDirective) ||
			strings.Contains(text, parallelWorktreeInactiveDirective)) {
			t.Fatalf("unexpected epoch directive: %q", text)
		}
	}
	check(c.turnInput("first"), ParallelWorktreeDirective)
	for _, body := range []string{"ordinary", "mail wake", "nudge"} {
		got := c.turnInput(body)
		check(got, "")
		if !strings.Contains(got, "Korean") || !strings.Contains(got, whiteboardFirstDirective) {
			t.Fatalf("lost per-turn instructions: %q", got)
		}
	}
	check(c.steerWithDirective("mail"), "")
	c.parallelWorktree = false
	check(c.turnInput("off"), parallelWorktreeInactiveDirective)
	check(c.turnInput("off again"), "")
	c.parallelWorktree = true
	check(c.turnInput("on"), ParallelWorktreeDirective)
	check(c.turnInput("on again"), "")
	c.cmpCount++
	check(c.appendAmbient("compaction continuation", false), ParallelWorktreeDirective)
	check(c.turnInput("after continuation"), "")
	// A restored conversation has fresh RAM even when the count is unchanged.
	c.compactionAmbient = compactionAmbientState{}
	check(c.turnInput("resume"), ParallelWorktreeDirective)
}

func TestInactiveEpochHasNoAmbientBlock(t *testing.T) {
	t.Parallel()
	c := &conv{rec: Record{Lead: true}}
	if got := c.turnInput("first"); got != "first" {
		t.Fatalf("inactive initial input: %q", got)
	}
	c.compactionAmbientSettled(true)
	c.parallelWorktree = true
	if got := c.turnInput("enabled"); !strings.Contains(got, ParallelWorktreeDirective) {
		t.Fatalf("activation: %q", got)
	}
	c.compactionAmbientSettled(true)
	if got := c.turnInput("unchanged"); got != "unchanged" {
		t.Fatalf("unchanged input: %q", got)
	}
}

func TestParallelAmbientFailedDelivery(t *testing.T) {
	t.Parallel()
	c := &conv{rec: Record{Lead: true}, parallelWorktree: true}
	for _, active := range []bool{true, false} {
		c.parallelWorktree = active
		want := ParallelWorktreeDirective
		if !active {
			want = parallelWorktreeInactiveDirective
		}
		first := c.steerWithDirective("mail")
		c.compactionAmbientSettled(false)
		retry := c.turnInput("queued mail")
		if !strings.Contains(first, want) || !strings.Contains(retry, want) {
			t.Fatalf("failed steer consumed delta: first=%q retry=%q", first, retry)
		}
		c.compactionAmbientSettled(true)
		if got := c.turnInput("next"); got != "next" {
			t.Fatalf("accepted input repeated delta: %q", got)
		}
		c.compactionAmbientSettled(true)
	}
}

func TestParallelAmbientDurableSteerReceipt(t *testing.T) {
	t.Parallel()
	c := &conv{rec: Record{Lead: true}, parallelWorktree: true}
	c.steerWithDirective("mail")
	c.compactionAmbientSteerQueued("rejected")
	if got := c.turnInput("fallback"); !strings.Contains(got, ParallelWorktreeDirective) {
		t.Fatalf("unaccepted steer consumed delta: %q", got)
	}
	c.compactionAmbientSettled(false)
	c.steerWithDirective("retry")
	c.compactionAmbientSteerQueued("accepted")
	c.compactionAmbientSteerAccepted("accepted")
	if got := c.turnInput("after receipt"); got != "after receipt" {
		t.Fatalf("accepted steer repeated delta: %q", got)
	}
}

// requireAmbientPosture checks the delegation posture a turn states: "on",
// "off", or "" for none. It reads the setting token, not the wording.
func requireAmbientPosture(t *testing.T, input, want string) {
	t.Helper()
	for _, posture := range []string{delegationPostureOn, delegationPostureOff} {
		if got := strings.Count(input, wsconfig.ItemWorkflowPreferSubagent+"="+posture); got > 1 || (got == 1) != (posture == want) {
			t.Fatalf("posture %q stated %d times, want %q alone, in %q", posture, got, want, input)
		}
	}
	if n := strings.Count(input, "<"+ambientBlockName+">"); n > 1 {
		t.Fatalf("%d ambient blocks in %q", n, input)
	}
}

// TestAmbientPostureFollowsTheLeadProcess: a lead is told of a posture its
// running instructions do not carry, on every turn, and once more when the
// posture returns to the one they do carry; a rejoined process, whose
// instructions are unknown, is told once; a new process composes the current
// posture and is told nothing. It holds for an embedded manual and for one
// the prompt leaves to the workflow_manual tool.
func TestAmbientPostureFollowsTheLeadProcess(t *testing.T) {
	t.Parallel()
	for _, embedded := range []bool{true, false} {
		name := "tool-loaded manual"
		if embedded {
			name = "embedded manual"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newLeadHarness(t)
			var renders atomic.Int32
			if embedded {
				h.opts.LeadManual = func(string, string, string) (string, error) {
					renders.Add(1)
					return "MANUAL-MARKER", nil
				}
			}
			h.start()
			id := h.lead(BackendClaude, LeadOptions{}).ID
			seen := map[string]int{}
			turn := func(text, want string) string {
				t.Helper()
				h.send(id, text)
				holder := h.holder(id)
				eventually(t, "turn "+text, func() bool { return len(h.userInputs(holder)) == seen[holder]+1 })
				input := h.userInputs(holder)[seen[holder]]
				seen[holder]++
				if !strings.Contains(input, text) {
					t.Fatalf("turn %s delivered %q", text, input)
				}
				requireAmbientPosture(t, input, want)
				h.holders.out(holder, turnLines("sess-1", "u-"+text, "ok")...)
				h.idle(id)
				return holder
			}
			flip := func(value string) {
				t.Helper()
				setPreferSubagentGlobal(t, h, value)
				h.runner.RefreshAmbient()
			}

			first := turn("match", "")
			flip("off")
			flip("on")
			turn("reverted-unseen", "")
			flip("off")
			turn("flip", "off")
			turn("flip-repeats", "off")
			flip("on")
			turn("flip-back", "on")
			turn("flip-back-silent", "")
			flip("off")

			h.restart()
			turn("rejoin", "off")
			turn("rejoin-silent", "")
			flip("on")
			turn("rejoin-flip", "on")
			turn("rejoin-flip-repeats", "on")
			flip("off")
			turn("rejoin-flip-back", "off")
			turn("rejoin-flip-back-silent", "")
			flip("on")
			if holder := turn("rejoin-flip-again", "on"); holder != first {
				t.Fatalf("the rejoin changed the process: %s, then %s", first, holder)
			}

			if _, err := h.runner.Stop(id); err != nil {
				t.Fatal(err)
			}
			if holder := turn("relaunch", ""); holder == first {
				t.Fatal("the stop kept the process")
			}
			turn("relaunch-silent", "")
			if embedded != (renders.Load() > 0) {
				t.Fatalf("manual renders = %d, embedded = %v", renders.Load(), embedded)
			}
		})
	}
}

// TestAmbientPostureFailedSendRetry: the retry of a rejected send runs on a
// fresh process, whose launch composed the posture the lost turn stated.
func TestAmbientPostureFailedSendRetry(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	h.start()
	id, holder := h.runLead("one")
	h.holders.out(holder, turnLines("sess-1", "u1", "ok")...)
	h.idle(id)
	setPreferSubagentGlobal(t, h, "off")
	h.runner.RefreshAmbient()
	h.holders.failInputs("user", 1)
	h.send(id, "retry")
	var retry string
	eventually(t, "the retried turn", func() bool {
		retry = h.record(id).HolderID
		return retry != "" && retry != holder && len(h.userInputs(retry)) == 1
	})
	requireAmbientPosture(t, h.userInputs(retry)[0], "")
}

// TestAmbientPostureStampLifecycle drives one conversation's stamp through
// the delivery outcomes a harness cannot order exactly.
func TestAmbientPostureStampLifecycle(t *testing.T) {
	t.Parallel()
	c := &conv{rec: Record{Lead: true}, delegationPosture: delegationPostureOff}
	turn := func(when, want string, accepted bool) {
		t.Helper()
		input := c.turnInput(when)
		requireAmbientPosture(t, input, want)
		c.compactionAmbientSettled(accepted)
	}
	turn("unknown, refused", "off", false)
	turn("unknown, refused again", "off", false)
	// An accepted steer is not a receipt for the turn left unsent before it.
	c.turnInput("composed, never settled")
	requireAmbientPosture(t, c.steerWithDirective("steer"), "")
	c.compactionAmbientSettled(true)
	turn("unknown, accepted", "off", true)
	turn("known", "", true)
	c.cmpCount++
	turn("known across a compaction", "", true)

	c.delegationPosture = delegationPostureOn
	turn("mismatch", "on", true)
	c.cmpCount++
	turn("mismatch across a compaction", "on", true)
	c.stampLaunchPosture(delegationPostureOn, true)
	turn("launched with it", "", true)
	// A launch whose posture could not be read is unknown again.
	c.stampLaunchPosture("", true)
	turn("launched unknown", "on", true)
	turn("known again", "", true)
}

// TestAmbientPostureFlipBack: a posture that returns to the one the harness
// was composed with is restated only when an accepted turn stated the other,
// and until one accepted turn states it.
func TestAmbientPostureFlipBack(t *testing.T) {
	t.Parallel()
	c := &conv{rec: Record{Lead: true}, delegationPosture: delegationPostureOn, delegationPostureStamp: delegationPostureOn}
	turn := func(when, want string, accepted bool) {
		t.Helper()
		input := c.turnInput(when)
		requireAmbientPosture(t, input, want)
		c.compactionAmbientSettled(accepted)
	}
	steer := func() {
		t.Helper()
		requireAmbientPosture(t, c.steerWithDirective("steer"), "")
		c.compactionAmbientSettled(true)
	}

	c.delegationPosture = delegationPostureOff
	turn("flip, refused", "off", false)
	c.turnInput("flip, never settled")
	steer()
	c.delegationPosture = delegationPostureOn
	turn("reverted before any accepted turn", "", true)

	c.delegationPosture = delegationPostureOff
	turn("flip, accepted", "off", true)
	c.delegationPosture = delegationPostureOn
	turn("flip back, refused", "on", false)
	steer()
	c.cmpCount++
	turn("flip back, refused after a compaction", "on", false)
	turn("flip back, accepted", "on", true)
	turn("flip back, known", "", true)

	// Newly installed instructions replace what an accepted turn stated.
	c.delegationPosture = delegationPostureOff
	turn("flip again", "off", true)
	c.stampLaunchPosture(delegationPostureOn, true)
	turn("installed", "", true)

	// A resume that may have kept its instructions is told once.
	c.stampLaunchPosture(delegationPostureOff, false)
	turn("resumed, refused", "off", false)
	turn("resumed, accepted", "off", true)
	turn("resumed, known", "", true)
}

// TestAmbientPostureOnResume: a stopped lead resumes its native session. A
// backend that re-applies the composed instructions is told nothing; one that
// may keep the earlier ones is told the current posture on one turn, whether
// or not it changed while the process was down.
func TestAmbientPostureOnResume(t *testing.T) {
	t.Parallel()
	type fixture struct {
		h      *leadHarness
		start  func()
		opened func(id string)
		// inputs are the turns the process received; end completes the latest.
		inputs  func(holder string) []string
		end     func(id, holder string)
		resumed func(holder string) bool
	}
	codex := func(t *testing.T) fixture {
		h, f := newCodexLeadHarness(t)
		turns := 0
		return fixture{h: h,
			start:  func() { h.startAt(codexSyntheticEndpoint) },
			opened: func(id string) { f.replyID = id },
			inputs: func(holder string) []string { return codexUserInputs(h, holder) },
			end: func(id, holder string) {
				turns++
				codexApplied(t, h, id, holder)
				h.holders.out(holder, codexSyntheticEnd(fmt.Sprintf("t%d", turns), "ok", "completed"))
			},
			resumed: func(holder string) bool { return len(h.holders.acpInputs(holder, "thread/resume")) == 1 },
		}
	}
	agy := func(t *testing.T) fixture {
		h, f := newAgyLeadHarness(t)
		return fixture{h: h,
			start:  func() { h.startAt("http://127.0.0.1:1") },
			opened: func(id string) { f.replyID = id },
			inputs: func(holder string) []string { return agyPromptTexts(h, holder) },
			end: func(_, holder string) {
				ids := agyPromptIDs(h, holder)
				h.holders.out(holder, `{"jsonrpc":"2.0","result":{"stopReason":"end_turn"},"id":"`+ids[len(ids)-1]+`"}`)
			},
			resumed: func(holder string) bool { return len(h.holders.acpInputs(holder, "session/resume")) == 1 },
		}
	}
	claude := func(t *testing.T) fixture {
		h := newLeadHarness(t)
		turns := 0
		return fixture{h: h,
			start:  func() { h.start() },
			opened: func(string) {},
			inputs: h.userInputs,
			end: func(_, holder string) {
				turns++
				h.holders.out(holder, turnLines("sess-1", fmt.Sprintf("u%d", turns), "ok")...)
			},
			resumed: func(holder string) bool { return slices.Contains(h.holders.spawned(holder).Argv, "--resume") },
		}
	}
	for _, tc := range []struct {
		backend string
		build   func(*testing.T) fixture
		told    bool
	}{{BackendCodex, codex, true}, {BackendAgy, agy, true}, {BackendClaude, claude, false}} {
		t.Run(tc.backend, func(t *testing.T) {
			t.Parallel()
			fx := tc.build(t)
			h := fx.h
			fx.start()
			id := h.lead(tc.backend, LeadOptions{}).ID
			fx.opened(id)
			turn := func(text string, nth int, want string) string {
				t.Helper()
				h.send(id, text)
				holder := h.holder(id)
				eventually(t, "turn "+text, func() bool { return len(fx.inputs(holder)) == nth })
				input := fx.inputs(holder)[nth-1]
				if !strings.Contains(input, text) {
					t.Fatalf("turn %s delivered %q", text, input)
				}
				requireAmbientPosture(t, input, want)
				fx.end(id, holder)
				h.idle(id)
				return holder
			}
			resume := func(name, posture string) {
				t.Helper()
				previous := h.record(id).HolderID
				if _, err := h.runner.Stop(id); err != nil {
					t.Fatal(err)
				}
				// Not announced: the launch itself reads the current posture.
				setPreferSubagentGlobal(t, h, posture)
				want, lines := "", 0
				if tc.told {
					want, lines = posture, 1
				}
				holder := turn(name+"-first", 1, want)
				if holder == previous || !fx.resumed(holder) {
					t.Fatalf("%s: %s did not resume the session of %s", name, holder, previous)
				}
				turn(name+"-second", 2, "")
				turn(name+"-third", 3, "")
				all := strings.Join(fx.inputs(holder), "\n")
				if got := strings.Count(all, wsconfig.ItemWorkflowPreferSubagent+"="); got != lines {
					t.Fatalf("%s: %d posture lines, want %d, in %q", name, got, lines, all)
				}
			}
			turn("fresh", 1, "")
			resume("unchanged", "on")
			resume("changed", "off")
		})
	}
}

// TestAmbientPostureComposesWithOtherDirectives: the posture joins the one
// ambient block of the turn and displaces nothing in it.
func TestAmbientPostureComposesWithOtherDirectives(t *testing.T) {
	t.Parallel()
	c := &conv{rec: Record{Lead: true, WhiteboardOnly: true}, parallelWorktree: true,
		ambient:           ambientBlock(WorkflowLanguageInstruction("Korean")),
		delegationPosture: delegationPostureOff, delegationPostureStamp: delegationPostureOn}
	input := c.turnInput("hello")
	requireAmbientPosture(t, input, "off")
	for _, part := range []string{"hello", "Korean", ParallelWorktreeDirective, whiteboardFirstDirective} {
		if strings.Count(input, part) != 1 {
			t.Fatalf("%q is not in the turn once: %q", part, input)
		}
	}
}

// TestAmbientPostureOnlyForWorkflowLeads: a session without a workflow manual
// has no posture to correct.
func TestAmbientPostureOnlyForWorkflowLeads(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		rec  Record
		want string
	}{
		"lead":           {Record{Lead: true}, "on"},
		"companion work": {Record{Lead: true, CompanionRole: companionRoleWork}, "on"},
		"companion body": {Record{Lead: true, CompanionRole: "companion-body"}, ""},
		"web research":   {Record{Lead: true, WebResearchOnly: true}, ""},
		"worker":         {Record{}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rec := tc.rec
			rec.Root, rec.Backend = t.TempDir(), BackendClaude
			c := &conv{r: &Runner{opts: Options{Config: testConfig(t)}, convs: map[string]*conv{}}, rec: rec}
			c.refreshAmbient()
			if c.delegationPosture != tc.want {
				t.Fatalf("cached posture = %q, want %q", c.delegationPosture, tc.want)
			}
			requireAmbientPosture(t, c.delegationPostureAmbient(), tc.want)
		})
	}
}

package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type wsCompactBackend struct {
	mu           sync.Mutex
	starts       []StartSpec
	procs        []*wsCompactProc
	failStartAt  int
	failAuditErr error
	logOrder     []string
	// onStart, when set, runs at the start of each Start, on the caller's
	// goroutine and without the backend lock.
	onStart func()
}

func (b *wsCompactBackend) setOnStart(fn func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.onStart = fn
}

func (b *wsCompactBackend) Start(_ context.Context, spec StartSpec) (Process, error) {
	b.mu.Lock()
	hook := b.onStart
	b.mu.Unlock()
	if hook != nil {
		hook()
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	idx := len(b.starts) + 1
	if b.failStartAt > 0 && idx == b.failStartAt {
		return nil, errors.New("simulated start failure")
	}
	b.starts = append(b.starts, spec)
	b.logOrder = append(b.logOrder, fmt.Sprintf("start:%d:sid=%s", idx, spec.SessionID))
	p := &wsCompactProc{
		backend:  b,
		idx:      idx,
		holderID: fmt.Sprintf("holder-%d", idx),
		events:   make(chan Event, 64),
	}
	b.procs = append(b.procs, p)
	return p, nil
}

func (b *wsCompactBackend) latest() *wsCompactProc {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.procs) == 0 {
		return nil
	}
	return b.procs[len(b.procs)-1]
}

func (b *wsCompactBackend) snapshot() (starts []StartSpec, order []string, procs []*wsCompactProc) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]StartSpec(nil), b.starts...), append([]string(nil), b.logOrder...), append([]*wsCompactProc(nil), b.procs...)
}

type wsCompactProc struct {
	backend  *wsCompactBackend
	idx      int
	holderID string
	events   chan Event

	mu           sync.Mutex
	sends        []string
	commands     []wsinbox.Command
	auditEvents  []wsaudit.Envelope
	auditIDs     []wsaudit.SourceID
	closed       bool
	failSend     bool
	failCommand  bool
	mcpReconnect func()
	// onClose, when set, runs on the first Close, on the caller's goroutine
	// and before the process is marked closed.
	onClose func()
	// stopErr, when set, is the holder stop failure StopError reports, so the
	// conversation keeps HolderID and retires it through Holders.Stop.
	stopErr error
}

func (p *wsCompactProc) setStopErr(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stopErr = err
}

func (p *wsCompactProc) setOnClose(fn func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.onClose = fn
}

func (p *wsCompactProc) Events() <-chan Event { return p.events }
func (p *wsCompactProc) Send(text string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.failSend {
		p.failSend = false
		return errors.New("simulated send failure")
	}
	p.sends = append(p.sends, text)
	return nil
}
func (p *wsCompactProc) RunCommand(cmd wsinbox.Command) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.commands = append(p.commands, cmd)
	if p.failCommand {
		return errors.New("simulated command failure")
	}
	return nil
}
func (p *wsCompactProc) MCPStatus() ([]MCPServer, error) {
	return []MCPServer{{Name: "ws", Status: MCPConnected}}, nil
}

func (p *wsCompactProc) ReconnectMCP(string) error {
	p.mu.Lock()
	reconnect := p.mcpReconnect
	p.mu.Unlock()
	if reconnect != nil {
		reconnect()
	}
	return nil
}

func (p *wsCompactProc) Interrupt() error       { return nil }
func (p *wsCompactProc) SetModel(string) error  { return nil }
func (p *wsCompactProc) SetEffort(string) error { return nil }
func (p *wsCompactProc) Close() error {
	p.mu.Lock()
	hook := p.onClose
	p.onClose = nil
	p.mu.Unlock()
	if hook != nil {
		hook()
	}
	p.mu.Lock()
	already := p.closed
	p.closed = true
	p.mu.Unlock()
	if !already {
		p.backend.mu.Lock()
		p.backend.logOrder = append(p.backend.logOrder, fmt.Sprintf("close:%d", p.idx))
		p.backend.mu.Unlock()
		close(p.events)
	}
	return nil
}
func (p *wsCompactProc) HolderInfo() (string, int, bool) { return p.holderID, 1000 + p.idx, true }
func (p *wsCompactProc) HolderKilled() bool              { return false }
func (p *wsCompactProc) ReplayUntil(uint64, uint64)      {}
func (p *wsCompactProc) StopError() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stopErr
}
func (p *wsCompactProc) Detach() bool { return false }
func (p *wsCompactProc) commitAuditCheckpoint(_ context.Context, id wsaudit.SourceID, ev wsaudit.Envelope) error {
	p.backend.mu.Lock()
	failErr := p.backend.failAuditErr
	p.backend.logOrder = append(p.backend.logOrder, fmt.Sprintf("audit:%d", p.idx))
	p.backend.mu.Unlock()
	if failErr != nil {
		return failErr
	}
	p.mu.Lock()
	p.auditIDs = append(p.auditIDs, id)
	p.auditEvents = append(p.auditEvents, ev)
	p.mu.Unlock()
	return nil
}

func (p *wsCompactProc) sent() ([]string, []wsinbox.Command) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.sends...), append([]wsinbox.Command(nil), p.commands...)
}

func (p *wsCompactProc) audits() ([]wsaudit.SourceID, []wsaudit.Envelope) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]wsaudit.SourceID(nil), p.auditIDs...), append([]wsaudit.Envelope(nil), p.auditEvents...)
}

func newWSCompactTestRunner(t *testing.T, root, backendName, leadMode string, restoreBundle func(string, string, string, RestoreCause, []AgentChild) (string, error)) (*Runner, *wsCompactBackend, string) {
	t.Helper()
	return newWSCompactTestRunnerWith(t, root, backendName, leadMode, restoreBundle, nil, nil)
}

// newWSCompactTestRunnerWith is newWSCompactTestRunner with the runner
// options adjusted by configure (when set) and notify passed to Start.
func newWSCompactTestRunnerWith(t *testing.T, root, backendName, leadMode string, restoreBundle func(string, string, string, RestoreCause, []AgentChild) (string, error), configure func(*Options), notify func(replyID, project string)) (*Runner, *wsCompactBackend, string) {
	t.Helper()
	cfgOpts := wsconfig.Options{RepoRoot: root, CacheHome: t.TempDir(), ConfigHome: t.TempDir()}
	if leadMode != "" {
		r := wsconfig.NewResolver(cfgOpts, nil, nil, nil)
		if err := r.Set(wsconfig.ItemCompactionLeadMode+"."+backendName, leadMode, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
		if err := r.Set("compaction.lead_advisory."+backendName, "60%", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
		if err := r.Set("compaction.lead_hard."+backendName, "80%", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
	}
	NotifyCompactionConfigChanged()

	keys := &fakeLeadKeys{}
	b := &wsCompactBackend{}
	builtin := BuiltinBackendRegistrations()[backendName]
	reg := BackendRegistration{
		Backend:          b,
		Permission:       builtin.Permission,
		Lifecycle:        builtin.Lifecycle,
		Catalog:          builtin.Catalog,
		NativeCompaction: builtin.NativeCompaction,
		LeadProfile:      builtin.LeadProfile,
		PermissionModes:  builtin.PermissionModes,
		Profiles:         builtin.Profiles,
	}
	opts := Options{
		Dir:           t.TempDir(),
		Config:        cfgOpts,
		Keys:          &fakeKeys{},
		LeadKeys:      keys,
		Holders:       newFakeHolders(t),
		Log:           os.Stderr,
		RestoreBundle: restoreBundle,
		Backends:      map[string]BackendRegistration{backendName: reg},
	}
	if configure != nil {
		configure(&opts)
	}
	runner := NewRunner(opts)
	runner.Start(notify)
	t.Cleanup(runner.Close)

	st, err := runner.CreateLead(backendName, root, LeadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return runner, b, st.ID
}

func waitWSCompact(t *testing.T, desc string, cond func() bool) {
	t.Helper()
	wstestutil.Wait(t, desc, func() (bool, string) {
		return cond(), "condition not yet met"
	})
}

func testLeadSummary(paths ...string) *wscompact.LeadDraft {
	return wscompact.DraftFromSummary(&wscompact.LeadSummary{
		Prose: []string{"concise", "tdd", "T0 only", "implementing phase 1", "run tests", "calm", "none"},
		Paths: paths,
	})
}

// A lead's own multi-KB Korean prose must reach the replacement session whole:
// the checkpoint builder must not re-truncate it to the old 2 KiB field cap.
func TestCompactLargeKoreanLeadSummaryCarriedWhole(t *testing.T) {
	root := t.TempDir()
	restoreFn := func(_, _, wsKey string, cause RestoreCause, _ []AgentChild) (string, error) {
		return fmt.Sprintf("## Hosted Session Restore\nkey=%s cause=%s\n", wsKey, cause), nil
	}
	runner, b, id := newWSCompactTestRunner(t, root, BackendClaude, wsconfig.CompactionModeWS, restoreFn)
	if _, err := runner.Send(id, "hello"); err != nil {
		t.Fatal(err)
	}
	waitWSCompact(t, "initial turn sent", func() bool {
		p := b.latest()
		if p == nil {
			return false
		}
		sends, _ := p.sent()
		return len(sends) == 1
	})
	p1 := b.latest()
	p1.events <- Event{SessionID: "native-sid-1"}
	p1.events <- Event{TurnEnd: true}
	waitWSCompact(t, "idle", func() bool {
		st, err := runner.Get(id)
		return err == nil && st.Status == StatusIdle
	})

	big := strings.Repeat("긴 한국어 요약입니다. ", 700) // ~12 KiB, 6x the old per-field cap
	lead := testLeadSummary()
	lead.Prose[3] = big
	lead.Prose[2] = big + "끝"
	rec, _ := runner.recordOf(id)
	if res := runner.CompactWithSummary(rec.WSKey, "", nil, lead); res.Status != "queued" {
		t.Fatalf("CompactWithSummary = %+v", res)
	}
	waitWSCompact(t, "rotated session continued", func() bool {
		_, _, procs := b.snapshot()
		if len(procs) != 2 {
			return false
		}
		sends, _ := procs[1].sent()
		return len(sends) >= 1
	})
	_, _, procs := b.snapshot()
	sends, _ := procs[1].sent()
	prompt := sends[0]
	if !strings.Contains(prompt, "### Current work\n"+strings.TrimSpace(big)+"\n") || !strings.Contains(prompt, big+"끝") {
		t.Fatalf("lead prose truncated in the continuation prompt (%d bytes)", len(prompt))
	}
}

func TestWSManagedLeadRotationAuditOrderAndChildDedup(t *testing.T) {
	for _, backendName := range []string{BackendClaude, BackendCodex, BackendAgy} {
		t.Run(backendName, func(t *testing.T) {
			root := t.TempDir()
			if err := os.WriteFile(filepath.Join(root, "notes.txt"), []byte("carry me forward\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			restoreFn := func(_, _, wsKey string, cause RestoreCause, _ []AgentChild) (string, error) {
				return fmt.Sprintf("## Hosted Session Restore\nkey=%s cause=%s\n\n## Direct Children\nnone\n", wsKey, cause), nil
			}
			runner, b, id := newWSCompactTestRunner(t, root, backendName, wsconfig.CompactionModeWS, restoreFn)

			if _, err := runner.Send(id, "hello world"); err != nil {
				t.Fatal(err)
			}
			waitWSCompact(t, "initial turn sent", func() bool {
				p := b.latest()
				if p == nil {
					return false
				}
				sends, _ := p.sent()
				return len(sends) == 1
			})
			p1 := b.latest()
			p1.events <- Event{SessionID: "native-sid-1"}
			p1.events <- Event{Live: &wslive.Event{Kind: wslive.KindReply, Final: true, Text: "initial reply"}}
			p1.events <- Event{TurnEnd: true}
			waitWSCompact(t, "idle with SessionID recorded", func() bool {
				rec, ok := runner.recordOf(id)
				st, err := runner.Get(id)
				return ok && rec.SessionID == "native-sid-1" && err == nil && st.Status == StatusIdle
			})

			recBefore, _ := runner.recordOf(id)
			res := runner.CompactWithSummary(recBefore.WSKey, "", nil, testLeadSummary("notes.txt"))
			if res.Status != "queued" {
				t.Fatalf("CompactWithSummary = %+v, want queued", res)
			}

			waitWSCompact(t, "rotated session started and continued", func() bool {
				starts, _, procs := b.snapshot()
				if len(starts) != 2 || len(procs) != 2 {
					return false
				}
				sends, _ := procs[1].sent()
				return len(sends) >= 1
			})

			starts, order, procs := b.snapshot()
			if starts[1].SessionID != "" {
				t.Fatalf("rotated StartSpec.SessionID = %q, want empty (fresh native session)", starts[1].SessionID)
			}
			// Only a successfully started replacement can establish the cut.
			auditIdx, closeIdx, start2Idx := -1, -1, -1
			for i, step := range order {
				switch {
				case step == "audit:2":
					auditIdx = i
				case step == "close:1":
					closeIdx = i
				case strings.HasPrefix(step, "start:2:"):
					start2Idx = i
				}
			}
			if !(closeIdx >= 0 && start2Idx > closeIdx && auditIdx > start2Idx) {
				t.Fatalf("unexpected rotation ordering %v (want close:1 < start:2 < audit:2)", order)
			}
			if retained, err := ReadRecord(runner.opts.Dir, id); err != nil || retained.SessionID != "" || retained.SessionFile != "" {
				t.Fatalf("durable native binding after committed rotation = (%q, %q), err=%v; want cleared until replacement reports ID", retained.SessionID, retained.SessionFile, err)
			}
			procs[1].events <- Event{SessionID: "native-sid-2"}
			waitWSCompact(t, "replacement's persisted native ID", func() bool {
				retained, err := ReadRecord(runner.opts.Dir, id)
				return err == nil && retained.SessionID == "native-sid-2" && retained.WSKey == recBefore.WSKey
			})

			ids, evs := procs[1].audits()
			if len(evs) != 1 || evs[0].Kind != wsaudit.KindCompaction {
				t.Fatalf("audit events on replacement = %+v, want 1 KindCompaction", evs)
			}
			if _, est := evs[0].Meta[wsaudit.MetaEstimated]; est {
				t.Fatalf("ws-managed compaction audit must not be marked estimated: %+v", evs[0].Meta)
			}
			if ids[0].Source == "" || ids[0].Seq == 0 {
				t.Fatalf("invalid audit SourceID: %+v", ids[0])
			}

			// Verify continuation prompt carries RestoreBundle + XML-framed checkpoint + reread index,
			// continuation stays outside the checkpoint, with mechanical replay omitted.
			sends2, _ := procs[1].sent()
			prompt := sends2[0]
			for _, want := range []string{
				"## Hosted Session Restore",
				`<compaction-checkpoint role="lead">`,
				"<lead-summary>\n## Carried forward by the lead",
				"### Current work\nimplementing phase 1",
				"</lead-summary>",
				"<rereads>\n## Files to re-read yourself (contents not inlined)",
				"- notes.txt (1 line)",
				"</rereads>\n</compaction-checkpoint>\n\nContinue the work that was pending.",
			} {
				if !strings.Contains(prompt, want) {
					t.Fatalf("continuation prompt missing %q:\n%s", want, prompt)
				}
			}
			for _, forbid := range []string{
				"<exec-jobs>",
				"<file path=",
				"carry me forward",
				"<dialog>",
				"<failed-tools>",
				"<children>",
				"## Child agents in flight",
				"## Child agents finished",
			} {
				if strings.Contains(prompt, forbid) {
					t.Fatalf("continuation prompt unexpectedly contained %q:\n%s", forbid, prompt)
				}
			}

			// Verify identity preserved and compaction counter incremented.
			recAfter, _ := runner.recordOf(id)
			if recAfter.ReplyID != recBefore.ReplyID || recAfter.WSKey != recBefore.WSKey {
				t.Fatalf("session identity drifted: before=(%s,%s) after=(%s,%s)", recBefore.ReplyID, recBefore.WSKey, recAfter.ReplyID, recAfter.WSKey)
			}
			st, err := runner.Get(id)
			if err != nil || st.Compactions != 1 || st.CompactOrigin != wslive.TriggerManual {
				t.Fatalf("post-rotation state = (compactions=%d, origin=%q, err=%v), want (1, manual, nil)", st.Compactions, st.CompactOrigin, err)
			}
		})
	}
}

func TestWSManagedRotationRestampsAuditCheckpointAfterSlowRetireAndRespawn(t *testing.T) {
	root := t.TempDir()
	var clockMu sync.Mutex
	preTime := time.Date(2026, 12, 14, 10, 0, 0, 0, time.FixedZone("KST", 9*3600))
	now := preTime
	clockNow := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	advanceClock := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	runner, b, id := newWSCompactTestRunnerWith(t, root, BackendClaude, wsconfig.CompactionModeWS, nil, func(o *Options) {
		o.Now = clockNow
	}, nil)

	if _, err := runner.Send(id, "hello world"); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "initial turn sent", func() (bool, string) {
		p := b.latest()
		if p == nil {
			return false, "no process yet"
		}
		sends, _ := p.sent()
		return len(sends) == 1, fmt.Sprintf("sends=%d", len(sends))
	})
	p1 := b.latest()
	p1.events <- Event{SessionID: "native-sid-1"}
	p1.events <- Event{Live: &wslive.Event{Kind: wslive.KindReply, Final: true, Text: "initial reply"}}
	p1.events <- Event{TurnEnd: true}
	wstestutil.Wait(t, "idle with SessionID recorded", func() (bool, string) {
		rec, ok := runner.recordOf(id)
		st, err := runner.Get(id)
		return ok && rec.SessionID == "native-sid-1" && err == nil && st.Status == StatusIdle, fmt.Sprintf("ok=%v sid=%q status=%q err=%v", ok, rec.SessionID, st.Status, err)
	})

	// Advance the injectable clock past the 10s dashboard pairing skew across
	// both process retirement (+10s) and replacement respawn (+15s) so cut.At
	// constructed before retire differs from the completion-time clock by 25s.
	p1.setOnClose(func() {
		advanceClock(10 * time.Second)
	})
	var respawnOnce sync.Once
	b.setOnStart(func() {
		respawnOnce.Do(func() {
			advanceClock(15 * time.Second)
		})
	})
	t.Cleanup(func() { b.setOnStart(nil) })

	recBefore, _ := runner.recordOf(id)
	if res := runner.CompactWithSummary(recBefore.WSKey, "", nil, testLeadSummary()); res.Status != "queued" {
		t.Fatalf("CompactWithSummary = %+v, want queued", res)
	}

	wstestutil.Wait(t, "rotated session started and continued", func() (bool, string) {
		starts, _, procs := b.snapshot()
		if len(starts) != 2 || len(procs) != 2 {
			return false, fmt.Sprintf("starts=%d procs=%d", len(starts), len(procs))
		}
		sends, _ := procs[1].sent()
		return len(sends) >= 1, fmt.Sprintf("sends=%d", len(sends))
	})

	_, _, procs := b.snapshot()
	_, evs := procs[1].audits()
	if len(evs) != 1 || evs[0].Kind != wsaudit.KindCompaction {
		t.Fatalf("audit events on replacement = %+v, want 1 KindCompaction", evs)
	}
	wantAt := preTime.Add(25 * time.Second).UTC()
	if evs[0].At.Location() != time.UTC || !evs[0].At.Equal(wantAt) {
		t.Fatalf("committed compaction audit At = %s (loc=%s), want post-start UTC %s (pre-retire was %s)", evs[0].At, evs[0].At.Location(), wantAt, preTime.UTC())
	}

	page, err := wslive.ReadRingPage(wslive.RingDir(wsdashboard.SessionDir(runner.opts.Dir, id)), "", wslive.RingHistoryCap)
	if err != nil {
		t.Fatalf("ReadRingPage: %v", err)
	}
	var ringCompacts int
	for _, entry := range page.Records {
		if entry.Kind == wslive.RingCompact && !entry.CompactFailed && entry.Trigger == wslive.TriggerManual {
			ringCompacts++
		}
	}
	if ringCompacts != 1 {
		t.Fatalf("manual RingCompact count = %d, want 1", ringCompacts)
	}
}

func TestWSManagedRotationFailurePreservesSessionIdentity(t *testing.T) {
	root := t.TempDir()
	runner, b, id := newWSCompactTestRunner(t, root, BackendClaude, wsconfig.CompactionModeWS, nil)
	if _, err := runner.Send(id, "hi"); err != nil {
		t.Fatal(err)
	}
	waitWSCompact(t, "turn 1 sent", func() bool {
		p := b.latest()
		if p == nil {
			return false
		}
		sends, _ := p.sent()
		return len(sends) == 1
	})
	p1 := b.latest()
	p1.events <- Event{SessionID: "keep-sid"}
	p1.events <- Event{TurnEnd: true}
	waitWSCompact(t, "idle with sid", func() bool {
		rec, ok := runner.recordOf(id)
		st, err := runner.Get(id)
		return ok && rec.SessionID == "keep-sid" && err == nil && st.Status == StatusIdle
	})

	b.mu.Lock()
	b.failStartAt = 2
	b.mu.Unlock()
	rec, _ := runner.recordOf(id)
	res := runner.CompactWithSummary(rec.WSKey, "", nil, testLeadSummary())
	if res.Status != "error" || !strings.Contains(res.Reason, "start fresh session") {
		t.Fatalf("expected error on startLead failure, got %+v", res)
	}
	if _, events := p1.audits(); wsaudit.FindModelSeenCut(events).HasCompaction {
		t.Fatalf("failed launch left an audit cut: %+v", events)
	}
	recAfter, err := ReadRecord(runner.opts.Dir, id)
	st, _ := runner.Get(id)
	if err != nil || recAfter.SessionID != "keep-sid" || st.Compactions != 0 {
		t.Fatalf("startLead failure corrupted state: sid=%q compactions=%d err=%v", recAfter.SessionID, st.Compactions, err)
	}

	b.mu.Lock()
	b.failStartAt = 0
	b.failAuditErr = errors.New("audit disk full")
	b.mu.Unlock()
	if _, err := runner.Send(id, "wake after failed rotation"); err != nil {
		t.Fatal(err)
	}
	waitWSCompact(t, "prompt sent on the resumed native session", func() bool {
		starts, _, procs := b.snapshot()
		if len(starts) != 2 || starts[1].SessionID != "keep-sid" {
			return false
		}
		sends, _ := procs[1].sent()
		return len(sends) == 1
	})
	b.latest().events <- Event{TurnEnd: true}
	waitWSCompact(t, "idle on previous native session", func() bool {
		st, err := runner.Get(id)
		return err == nil && st.Status == StatusIdle
	})
	res = runner.CompactWithSummary(rec.WSKey, "", nil, testLeadSummary())
	if res.Status != "error" || !strings.Contains(res.Reason, "audit disk full") {
		t.Fatalf("expected error on audit commit failure, got %+v", res)
	}
	recAfter, err = ReadRecord(runner.opts.Dir, id)
	st, _ = runner.Get(id)
	if err != nil || recAfter.SessionID != "keep-sid" || st.Compactions != 0 {
		t.Fatalf("audit failure corrupted state: sid=%q compactions=%d err=%v", recAfter.SessionID, st.Compactions, err)
	}
}

func TestWSManualLeadSummarylessCompactRotates(t *testing.T) {
	root := t.TempDir()
	runner, b, id := newWSCompactTestRunner(t, root, BackendClaude, wsconfig.CompactionModeWS, nil)
	if _, err := runner.Send(id, "work"); err != nil {
		t.Fatal(err)
	}
	waitWSCompact(t, "turn 1 sent", func() bool {
		p := b.latest()
		if p == nil {
			return false
		}
		sends, _ := p.sent()
		return len(sends) == 1
	})
	p1 := b.latest()
	p1.events <- Event{SessionID: "native-sid-1"}
	p1.events <- Event{Live: &wslive.Event{Kind: wslive.KindReply, Final: true, Text: "initial reply"}}
	p1.events <- Event{TurnEnd: true}
	waitWSCompact(t, "idle", func() bool {
		rec, ok := runner.recordOf(id)
		st, err := runner.Get(id)
		return ok && rec.SessionID == "native-sid-1" && err == nil && st.Status == StatusIdle
	})

	rec, _ := runner.recordOf(id)
	res := runner.Compact(rec.WSKey, "", nil)
	if res.Status != "queued" {
		t.Fatalf("Compact() = %+v, want queued", res)
	}
	waitWSCompact(t, "rotated replacement session continued", func() bool {
		starts, _, procs := b.snapshot()
		if len(starts) != 2 || len(procs) != 2 {
			return false
		}
		sends, _ := procs[1].sent()
		return len(sends) >= 1
	})
	starts, _, procs := b.snapshot()
	if starts[1].SessionID != "" {
		t.Fatalf("rotated StartSpec.SessionID = %q, want empty (fresh native session)", starts[1].SessionID)
	}
	sends1, cmds1 := p1.sent()
	if len(sends1) != 1 || len(cmds1) != 0 {
		t.Fatalf("unexpected self-summary prompt or native /compact on old process: sends=%d cmds=%+v", len(sends1), cmds1)
	}
	_, evs := procs[1].audits()
	if len(evs) != 1 || evs[0].Kind != wsaudit.KindCompaction {
		t.Fatalf("audit events on replacement = %+v, want 1 KindCompaction", evs)
	}
	sends2, _ := procs[1].sent()
	if !strings.Contains(sends2[0], `<compaction-checkpoint role="lead">`) || !strings.Contains(sends2[0], "work") {
		t.Fatalf("continuation prompt missing fallback checkpoint:\n%s", sends2[0])
	}
	st, err := runner.Get(id)
	if err != nil || st.Compactions != 1 || st.CompactOrigin != wslive.TriggerManual {
		t.Fatalf("unexpected compaction state: st=%+v err=%v", st, err)
	}
}

func TestDashboardCompactFailureDeliversQueuedPrompt(t *testing.T) {
	runner, b, id := newWSCompactTestRunner(t, t.TempDir(), BackendClaude, wsconfig.CompactionModeWS, nil)
	if _, err := runner.Send(id, "work"); err != nil {
		t.Fatal(err)
	}
	waitWSCompact(t, "first prompt", func() bool {
		p := b.latest()
		if p == nil {
			return false
		}
		sends, _ := p.sent()
		return len(sends) == 1
	})
	p := b.latest()
	p.mu.Lock()
	p.failSend = true
	p.mu.Unlock()
	b.mu.Lock()
	b.failAuditErr = errors.New("simulated audit failure")
	b.mu.Unlock()

	// Queue both inputs during the first turn so one idle drain sees both.
	c := runner.conv(id)
	if _, _, err := wsinbox.Send(c.inbox, wsinbox.Entry{Command: &wsinbox.Command{Name: "compact"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := runner.Send(id, "continue after failed compact"); err != nil {
		t.Fatal(err)
	}
	p.events <- Event{TurnEnd: true}

	waitWSCompact(t, "queued prompt after synchronous failures", func() bool {
		starts, _, procs := b.snapshot()
		if len(starts) != 3 || len(procs) != 3 {
			return false
		}
		sends, _ := procs[2].sent()
		return len(sends) == 1 && strings.Contains(sends[0], "continue after failed compact")
	})
}

func TestHostedLeadModeCacheAndRotationAfterToggle(t *testing.T) {
	runner, b, id := newWSCompactTestRunner(t, t.TempDir(), BackendClaude, wsconfig.CompactionModeNative, nil)
	setPooledSummaryMode(t, runner)
	if mode := runner.LeadCompactionMode(id); mode != wsconfig.CompactionModeNative {
		t.Fatalf("initial mode = %q", mode)
	}

	resolver := wsconfig.NewResolver(runner.opts.Config, nil, nil, nil)
	change := func(mode string) {
		t.Helper()
		if err := resolver.Set(wsconfig.ItemCompactionLeadMode+"."+BackendClaude, mode, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := runner.Send(id, "work started in native mode"); err != nil {
		t.Fatal(err)
	}
	waitWSCompact(t, "first prompt", func() bool {
		p := b.latest()
		if p == nil {
			return false
		}
		sends, _ := p.sent()
		return len(sends) == 1
	})
	p := b.latest()

	change(wsconfig.CompactionModeWS)
	if mode := runner.LeadCompactionMode(id); mode != wsconfig.CompactionModeNative {
		t.Fatalf("read bypassed cached native mode: %q", mode)
	}
	NotifyCompactionConfigChanged()
	if mode := runner.LeadCompactionMode(id); mode != wsconfig.CompactionModeWS {
		t.Fatalf("native-to-ws toggle: %q", mode)
	}
	c := runner.conv(id)
	if _, _, err := wsinbox.Send(c.inbox, wsinbox.Entry{Command: &wsinbox.Command{Name: "compact"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	c.signalInbox()
	p.events <- Event{TurnEnd: true}
	waitWSCompact(t, "ws-managed rotation after toggle", func() bool {
		st, err := runner.Get(id)
		return err == nil && st.Compactions == 1 && b.latest() != p
	})
	if sends, cmds := p.sent(); len(sends) != 1 || len(cmds) != 0 {
		t.Fatalf("toggled lead received a self-summary prompt or native /compact: sends=%q cmds=%+v", sends, cmds)
	}

	change(wsconfig.CompactionModeNative)
	if mode := runner.LeadCompactionMode(id); mode != wsconfig.CompactionModeWS {
		t.Fatalf("read bypassed cached ws mode: %q", mode)
	}
	NotifyCompactionConfigChanged()
	if mode := runner.LeadCompactionMode(id); mode != wsconfig.CompactionModeNative {
		t.Fatalf("ws-to-native toggle: %q", mode)
	}
}

func TestRotationResetsInFlightMCPCheck(t *testing.T) {
	runner, b, id := newWSCompactTestRunner(t, t.TempDir(), BackendClaude, wsconfig.CompactionModeWS, nil)
	if _, err := runner.Send(id, "work"); err != nil {
		t.Fatal(err)
	}
	waitWSCompact(t, "first prompt", func() bool {
		p := b.latest()
		if p == nil {
			return false
		}
		sends, _ := p.sent()
		return len(sends) == 1
	})
	old := b.latest()
	old.events <- Event{TurnEnd: true}
	waitWSCompact(t, "idle", func() bool {
		st, err := runner.Get(id)
		return err == nil && st.Status == StatusIdle
	})

	started, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	old.mu.Lock()
	old.mcpReconnect = func() {
		close(started)
		<-release
	}
	old.mu.Unlock()
	c := runner.conv(id)
	c.do(func() { c.checkMCP([]string{"ws"}) })
	wstestutil.WaitSignal(t, "old process to start its MCP check", started)

	resume := false
	if result := runner.CompactWithSummary(c.record().WSKey, "", &resume, testLeadSummary()); result.Status != "queued" {
		t.Fatalf("rotation: %+v", result)
	}
	replacement := b.latest()
	if replacement == old {
		t.Fatal("replacement process did not start")
	}
	newStarted := make(chan struct{})
	replacement.mu.Lock()
	replacement.mcpReconnect = func() { close(newStarted) }
	replacement.mu.Unlock()
	c.do(func() {
		c.mcpChecked(old, nil, map[string]bool{"ws": false}, nil)
		c.checkMCP([]string{"ws"})
	})
	wstestutil.WaitSignal(t, "replacement MCP check without waiting behind retired process", newStarted)
}

func TestMCPRecoveryWaitsForAcceptedCompaction(t *testing.T) {
	runner, b, id := newWSCompactTestRunner(t, t.TempDir(), BackendClaude, wsconfig.CompactionModeWS, nil)
	setPooledSummaryMode(t, runner)
	if _, err := runner.Send(id, "work"); err != nil {
		t.Fatal(err)
	}
	waitWSCompact(t, "first prompt", func() bool {
		p := b.latest()
		if p == nil {
			return false
		}
		sends, _ := p.sent()
		return len(sends) == 1
	})
	p := b.latest()
	c := runner.conv(id)
	if _, _, err := wsinbox.Send(c.inbox, wsinbox.Entry{Command: &wsinbox.Command{Name: "compact"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	c.signalInbox()
	// A broken ws MCP server observed before the idle boundary must not
	// preempt the queued compaction with an MCP recovery restart.
	c.do(func() { c.mcpChecked(p, nil, map[string]bool{"ws": false}, nil) })
	p.events <- Event{TurnEnd: true}
	waitWSCompact(t, "compaction rotation", func() bool {
		state, err := runner.Get(id)
		return err == nil && state.Compactions == 1 && b.latest() != p
	})
	if sends, commands := p.sent(); len(sends) != 1 || len(commands) != 0 {
		t.Fatalf("unexpected prompt or native /compact before rotation: sends=%q commands=%+v", sends, commands)
	}
}

func TestDashboardSlashCompactRotatesLeadDirectly(t *testing.T) {
	root := t.TempDir()
	runner, b, id := newWSCompactTestRunner(t, root, BackendClaude, wsconfig.CompactionModeWS, nil)
	if _, err := runner.Send(id, "work"); err != nil {
		t.Fatal(err)
	}
	waitWSCompact(t, "turn 1", func() bool {
		p := b.latest()
		if p == nil {
			return false
		}
		sends, _ := p.sent()
		return len(sends) == 1
	})
	p1 := b.latest()
	p1.events <- Event{TurnEnd: true}
	waitWSCompact(t, "idle", func() bool {
		st, err := runner.Get(id)
		return err == nil && st.Status == StatusIdle
	})

	// Dashboard /compact is intercepted in kickInput() and rotates the lead
	// through the separate summarizer (no self-summary prompt, no RunCommand).
	c := runner.conv(id)
	if _, _, err := wsinbox.Send(c.inbox, wsinbox.Entry{Command: &wsinbox.Command{Name: "compact"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	c.signalInbox()
	waitWSCompact(t, "rotation after dashboard /compact", func() bool {
		starts, _, _ := b.snapshot()
		st, err := runner.Get(id)
		return len(starts) == 2 && err == nil && st.Compactions == 1
	})
	if sends, cmds := p1.sent(); len(sends) != 1 || len(cmds) != 0 {
		t.Fatalf("dashboard /compact sent a prompt or native /compact to the old lead: sends=%q cmds=%+v", sends, cmds)
	}
}

func TestPendingCompactionT0RecordUnknownFieldRoundTrip(t *testing.T) {
	t.Parallel()
	zeroSends := uint64(0)
	rec := Record{
		ReplyID: "lead-pending-compact",
		WSKey:   "ws-key-pending-compact",
		Lead:    true,
		Backend: BackendClaude,
		Model:   "sonnet",
		PendingCompaction: &PendingCompaction{
			Note:              "## Checkpoint\nimplementing phase 1\n",
			RestoreBundle:     true,
			Resume:            true,
			ResumeInternal:    true,
			Origin:            wslive.TriggerManual,
			RotatedAfterSends: &zeroSends,
		},
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}

	// Simulate an older daemon reading into a Record-shaped unknown-field map
	// (record.go:236-289), mutating an unrelated field, and rewriting the JSON.
	var oldMap map[string]json.RawMessage
	if err := json.Unmarshal(raw, &oldMap); err != nil {
		t.Fatal(err)
	}
	if _, ok := oldMap["pending_compaction"]; !ok {
		t.Fatalf("marshaled record missing pending_compaction: %s", raw)
	}
	oldMap["model"] = json.RawMessage(`"opus"`)
	rewritten, err := json.Marshal(oldMap)
	if err != nil {
		t.Fatal(err)
	}

	var reopened Record
	if err := json.Unmarshal(rewritten, &reopened); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(reopened.PendingCompaction, rec.PendingCompaction) {
		t.Fatalf("reopened PendingCompaction = %+v, want %+v", reopened.PendingCompaction, rec.PendingCompaction)
	}
	if reopened.PendingCompaction.RotatedAfterSends == nil || *reopened.PendingCompaction.RotatedAfterSends != 0 {
		t.Fatalf("reopened RotatedAfterSends = %v, want pointer to 0", reopened.PendingCompaction.RotatedAfterSends)
	}
	if reopened.Model != "opus" {
		t.Fatalf("reopened Model = %q, want opus", reopened.Model)
	}
}

func TestWSManagedLeadRotationRealProtocolRestartAndAuditStore(t *testing.T) {
	newFixture := func(t *testing.T) (*leadHarness, *wsauditstore.Store) {
		t.Helper()
		h := newLeadHarness(t)
		builtin := BuiltinBackendRegistrations()[BackendClaude]
		reg := h.opts.Backends[BackendClaude]
		reg.Catalog = builtin.Catalog
		reg.NativeCompaction = builtin.NativeCompaction
		reg.Profiles = builtin.Profiles
		h.opts.Backends[BackendClaude] = reg
		auditRoot := filepath.Join(t.TempDir(), "audit")
		store, err := wsauditstore.Open(wsauditstore.Options{Root: auditRoot, SweepInterval: -1})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.Close() })
		h.opts.AuditSink = store
		h.opts.RestoreBundle = func(_, _, _ string, cause RestoreCause, _ []AgentChild) (string, error) {
			return "## Hosted Session Restore\n\n(cause=" + string(cause) + ")\n\n## Direct Children\n\n- worker-1\n", nil
		}
		resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
		if err := resolver.Set(wsconfig.ItemCompactionLeadMode+"."+BackendClaude, wsconfig.CompactionModeWS, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
		NotifyCompactionConfigChanged()
		h.start()
		return h, store
	}

	t.Run("resume_false_restart_before_first_prompt", func(t *testing.T) {
		h, store := newFixture(t)
		if err := os.WriteFile(filepath.Join(h.root, "notes.txt"), []byte("carry me forward\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		id, h1 := h.runLead("initial work")
		h.holders.out(h1,
			stateLine(HarnessRunning),
			initLine("claude-sid-1", "auto"),
			toolUseLine("u1-tool", "tu-pre-1"),
			toolResultLine("tu-pre-1"),
			replyLine("u1", "initial reply"),
			resultLine(),
			stateLine(HarnessIdle),
		)
		h.idle(id)

		recBefore := h.record(id)
		if recBefore.SessionID != "claude-sid-1" {
			t.Fatalf("SessionID before rotation = %q, want claude-sid-1", recBefore.SessionID)
		}

		resume := false
		res := h.runner.CompactWithSummary(recBefore.WSKey, "", &resume, testLeadSummary("notes.txt"))
		if res.Status != "queued" {
			t.Fatalf("CompactWithSummary = %+v, want queued", res)
		}

		var h2 string
		eventually(t, "replacement holder started", func() bool {
			rec := h.record(id)
			h2 = rec.HolderID
			return h2 != "" && h2 != h1
		})
		h.quiesce(id)

		h.holders.mu.Lock()
		spec := h.holders.holders[h2].spec
		h.holders.mu.Unlock()
		if spec == nil || slices.Contains(spec.Argv, "--resume") {
			t.Fatalf("replacement holder args unexpectedly resumed old session: %+v", spec)
		}
		recRotated := h.record(id)
		if recRotated.PendingCompaction == nil {
			t.Fatal("expected PendingCompaction persisted after rotation with resume=false")
		}
		if recRotated.PendingCompaction.Resume || !recRotated.PendingCompaction.RestoreBundle || recRotated.PendingCompaction.Origin != wslive.TriggerManual {
			t.Fatalf("unexpected PendingCompaction after rotation: %+v", recRotated.PendingCompaction)
		}
		if !strings.Contains(recRotated.PendingCompaction.Note, "implementing phase 1") {
			t.Fatalf("PendingCompaction.Note missing checkpoint prose: %q", recRotated.PendingCompaction.Note)
		}
		if got := h.userInputs(h2); len(got) != 0 {
			t.Fatalf("unexpected prompt delivered before user follow-up with resume=false: %v", got)
		}

		// Restart daemon BEFORE the first prompt reaches the replacement session.
		// Real Claude stream-json emits init only after the first prompt arrives.
		h.restart()
		wait(t, "rejoin after restart", h.runner.rejoined)
		h.idle(id)

		recAfterRestart := h.record(id)
		if recAfterRestart.PendingCompaction == nil {
			t.Fatal("PendingCompaction lost across daemon restart")
		}
		if got := h.userInputs(h2); len(got) != 0 {
			t.Fatalf("resume=false sent a prompt automatically on restart: %v", got)
		}

		h.send(id, "follow up after restart")
		eventually(t, "first prompt delivered to replacement after restart", func() bool {
			return len(h.userInputs(h2)) == 1
		})
		prompt := h.userInputs(h2)[0]
		for _, want := range []string{
			"## Hosted Session Restore",
			"cause=compaction",
			"implementing phase 1",
			"- notes.txt (1 line)",
			"follow up after restart",
		} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("post-restart prompt missing %q:\n%s", want, prompt)
			}
		}
		if strings.Contains(prompt, "cause=restart") {
			t.Fatalf("generic restart restore overwrote compaction handoff:\n%s", prompt)
		}
		if strings.Contains(prompt, "## Child agents in flight") || strings.Contains(prompt, "## Child agents finished") {
			t.Fatalf("duplicate child sections present with RestoreBundle:\n%s", prompt)
		}
		for _, forbid := range []string{"<dialog>", "<failed-tools>", "<file path=", "<exec-jobs>"} {
			if strings.Contains(prompt, forbid) {
				t.Fatalf("post-restart prompt unexpectedly contained %q:\n%s", forbid, prompt)
			}
		}

		eventually(t, "PendingCompaction cleared after delivery", func() bool {
			return h.record(id).PendingCompaction == nil
		})

		h.holders.out(h2,
			stateLine(HarnessRunning),
			initLine("claude-sid-2", "auto"),
			toolUseLine("u2-tool", "tu-post-2"),
			toolResultLine("tu-post-2"),
			replyLine("u2", "post-restart reply"),
			resultLine(),
			stateLine(HarnessIdle),
		)
		h.idle(id)
		if got := h.record(id).SessionID; got != "claude-sid-2" {
			t.Fatalf("SessionID after replacement turn = %q, want claude-sid-2", got)
		}

		if err := store.Flush(context.Background()); err != nil {
			t.Fatal(err)
		}
		events, err := store.Events(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		cut := wsaudit.FindModelSeenCut(events)
		if !cut.HasCompaction {
			t.Fatalf("audit store missing compaction cut: %+v", events)
		}
		var prevSeq uint64
		preIdx, compactIdx, postIdx := -1, -1, -1
		for i, ev := range events {
			if ev.Seq <= prevSeq {
				t.Fatalf("non-monotonic audit seq at %d: %d <= %d", i, ev.Seq, prevSeq)
			}
			prevSeq = ev.Seq
			if ev.Kind == wsaudit.KindCompaction {
				if _, est := ev.Meta[wsaudit.MetaEstimated]; est {
					t.Fatalf("ws-managed compaction audit must not be estimated: %+v", ev.Meta)
				}
				if ev.Meta["mode"] != "ws" {
					t.Fatalf("compaction audit mode = %q, want ws", ev.Meta["mode"])
				}
				compactIdx = i
			}
			if ev.CallID == "tu-pre-1" && preIdx < 0 {
				preIdx = i
			}
			if ev.CallID == "tu-post-2" && postIdx < 0 {
				postIdx = i
			}
		}
		if !(preIdx >= 0 && compactIdx > preIdx && postIdx > compactIdx) {
			t.Fatalf("unexpected audit ordering across rotation+restart: pre=%d compact=%d post=%d (len=%d)", preIdx, compactIdx, postIdx, len(events))
		}
	})

	t.Run("resume_true_restart_before_continuation_delivery", func(t *testing.T) {
		h, _ := newFixture(t)
		id, h1 := h.runLead("initial work")
		h.holders.out(h1, turnLines("claude-sid-1", "u1", "initial reply")...)
		h.idle(id)

		recBefore := h.record(id)
		resume := false
		if res := h.runner.CompactWithSummary(recBefore.WSKey, "", &resume, testLeadSummary("notes.txt")); res.Status != "queued" {
			t.Fatalf("CompactWithSummary = %+v, want queued", res)
		}
		var h2 string
		eventually(t, "replacement holder started", func() bool {
			rec := h.record(id)
			h2 = rec.HolderID
			return h2 != "" && h2 != h1
		})
		h.quiesce(id)

		// Simulate a crash right after rotateExternalSession persisted
		// PendingCompaction{Resume: true} and before compactIdle dispatched the
		// standalone continuation.
		h.runner.Close()
		h.holders.restart()
		rec := h.record(id)
		if rec.PendingCompaction == nil {
			t.Fatal("expected PendingCompaction on disk before restart")
		}
		rec.PendingCompaction.Resume = true
		if err := writeRecord(wsdashboard.SessionDir(h.dir, id), rec); err != nil {
			t.Fatal(err)
		}
		h.start()
		wait(t, "rejoin after restart", h.runner.rejoined)

		eventually(t, "standalone continuation delivered after restart", func() bool {
			return len(h.userInputs(h2)) == 1
		})
		prompt := h.userInputs(h2)[0]
		for _, want := range []string{
			"## Hosted Session Restore",
			"cause=compaction",
			"implementing phase 1",
			"Continue the work that was pending.",
		} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("post-restart continuation prompt missing %q:\n%s", want, prompt)
			}
		}
		if strings.Contains(prompt, "cause=restart") {
			t.Fatalf("generic restart restore overwrote compaction continuation:\n%s", prompt)
		}
		if strings.Contains(prompt, "## Child agents in flight") || strings.Contains(prompt, "## Child agents finished") {
			t.Fatalf("duplicate child sections present with RestoreBundle:\n%s", prompt)
		}
		eventually(t, "PendingCompaction cleared after continuation send", func() bool {
			return h.record(id).PendingCompaction == nil
		})
	})
}

func TestWSManagedLeadRotationReplacementHolderDiesBeforeFirstPrompt(t *testing.T) {
	newFixture := func(t *testing.T) *leadHarness {
		t.Helper()
		h := newLeadHarness(t)
		builtin := BuiltinBackendRegistrations()[BackendClaude]
		reg := h.opts.Backends[BackendClaude]
		reg.Catalog = builtin.Catalog
		reg.NativeCompaction = builtin.NativeCompaction
		reg.Profiles = builtin.Profiles
		h.opts.Backends[BackendClaude] = reg
		h.opts.RestoreBundle = func(_, _, _ string, cause RestoreCause, _ []AgentChild) (string, error) {
			return "## Hosted Session Restore\n\n(cause=" + string(cause) + ")\n", nil
		}
		resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
		if err := resolver.Set(wsconfig.ItemCompactionLeadMode+"."+BackendClaude, wsconfig.CompactionModeWS, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
		NotifyCompactionConfigChanged()
		h.start()
		return h
	}

	t.Run("resume_false_dead_replacement_holder_starts_fresh_session", func(t *testing.T) {
		h := newFixture(t)
		id, h1 := h.runLead("initial work")
		h.holders.out(h1, turnLines("claude-sid-1", "u1", "initial reply")...)
		h.idle(id)

		recBefore := h.record(id)
		resume := false
		if res := h.runner.CompactWithSummary(recBefore.WSKey, "", &resume, testLeadSummary("notes.txt")); res.Status != "queued" {
			t.Fatalf("CompactWithSummary = %+v, want queued", res)
		}
		var h2 string
		eventually(t, "replacement holder started", func() bool {
			rec := h.record(id)
			h2 = rec.HolderID
			return h2 != "" && h2 != h1
		})
		h.quiesce(id)

		recAfterRotate := h.record(id)
		if recAfterRotate.SessionID != "" || recAfterRotate.SessionFile != "" {
			t.Fatalf("after committed rotation SessionID=%q SessionFile=%q, want both cleared", recAfterRotate.SessionID, recAfterRotate.SessionFile)
		}

		// Replacement holder dies before any prompt or KindSession arrives.
		h.runner.Close()
		h.holders.restart()
		h.holders.vanish(h2)
		h.start()
		wait(t, "rejoin after dead replacement holder", h.runner.rejoined)

		h.send(id, "next prompt after dead holder")
		var h3 string
		eventually(t, "third holder started on next prompt", func() bool {
			rec := h.record(id)
			h3 = rec.HolderID
			return h3 != "" && h3 != h1 && h3 != h2 && len(h.userInputs(h3)) == 1
		})
		spec := h.holders.spawned(h3)
		if slices.Contains(spec.Argv, "--resume") || slices.Contains(spec.Argv, "claude-sid-1") {
			t.Fatalf("relaunch after dead replacement holder resumed old session: argv=%v", spec.Argv)
		}
		prompt := h.userInputs(h3)[0]
		for _, want := range []string{"## Hosted Session Restore", "cause=compaction", "implementing phase 1", "next prompt after dead holder"} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("prompt missing %q:\n%s", want, prompt)
			}
		}
		if strings.Contains(prompt, "cause=restart") {
			t.Fatalf("prompt unexpectedly used cause=restart:\n%s", prompt)
		}
		eventually(t, "PendingCompaction cleared after delivery", func() bool {
			return h.record(id).PendingCompaction == nil
		})
	})

	t.Run("resume_true_dead_replacement_holder_starts_fresh_session", func(t *testing.T) {
		h := newFixture(t)
		id, h1 := h.runLead("initial work")
		h.holders.out(h1, turnLines("claude-sid-1", "u1", "initial reply")...)
		h.idle(id)

		recBefore := h.record(id)
		resume := false
		if res := h.runner.CompactWithSummary(recBefore.WSKey, "", &resume, testLeadSummary("notes.txt")); res.Status != "queued" {
			t.Fatalf("CompactWithSummary = %+v, want queued", res)
		}
		var h2 string
		eventually(t, "replacement holder started", func() bool {
			rec := h.record(id)
			h2 = rec.HolderID
			return h2 != "" && h2 != h1
		})
		h.quiesce(id)

		// Crash right after rotation with Resume=true and replacement holder dead.
		h.runner.Close()
		h.holders.restart()
		h.holders.vanish(h2)
		rec := h.record(id)
		if rec.PendingCompaction == nil {
			t.Fatal("expected PendingCompaction on disk")
		}
		rec.PendingCompaction.Resume = true
		if err := writeRecord(wsdashboard.SessionDir(h.dir, id), rec); err != nil {
			t.Fatal(err)
		}
		h.start()
		wait(t, "rejoin after dead replacement holder", h.runner.rejoined)

		var h3 string
		eventually(t, "third holder launched for standalone continuation", func() bool {
			r := h.record(id)
			h3 = r.HolderID
			return h3 != "" && h3 != h1 && h3 != h2 && len(h.userInputs(h3)) == 1
		})
		spec := h.holders.spawned(h3)
		if slices.Contains(spec.Argv, "--resume") || slices.Contains(spec.Argv, "claude-sid-1") {
			t.Fatalf("resume relaunch after dead replacement holder resumed old session: argv=%v", spec.Argv)
		}
		prompt := h.userInputs(h3)[0]
		for _, want := range []string{"## Hosted Session Restore", "cause=compaction", "implementing phase 1", "Continue the work that was pending."} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("continuation prompt missing %q:\n%s", want, prompt)
			}
		}
		eventually(t, "PendingCompaction cleared after continuation send", func() bool {
			return h.record(id).PendingCompaction == nil
		})
	})

	t.Run("resume_true_dead_replacement_holder_enforces_start_process_guards", func(t *testing.T) {
		h := newFixture(t)
		id, h1 := h.runLead("initial work")
		h.holders.out(h1, turnLines("claude-sid-1", "u1", "initial reply")...)
		h.idle(id)

		recBefore := h.record(id)
		resume := false
		if res := h.runner.CompactWithSummary(recBefore.WSKey, "", &resume, testLeadSummary("notes.txt")); res.Status != "queued" {
			t.Fatalf("CompactWithSummary = %+v, want queued", res)
		}
		var h2 string
		eventually(t, "replacement holder started", func() bool {
			rec := h.record(id)
			h2 = rec.HolderID
			return h2 != "" && h2 != h1
		})
		h.quiesce(id)

		// Dead replacement holder + profile now selects a different backend:
		// compactIdle must route through startProcess() and refuse to launch.
		h.runner.Close()
		h.holders.restart()
		h.holders.vanish(h2)
		rec := h.record(id)
		rec.Profile = "codex-lead"
		rec.PendingCompaction.Resume = true
		if err := writeRecord(wsdashboard.SessionDir(h.dir, id), rec); err != nil {
			t.Fatal(err)
		}
		spawnsBefore := h.holders.opCount("spawn:")
		h.start()
		wait(t, "rejoin after dead replacement holder with mismatched profile", h.runner.rejoined)

		eventually(t, "startProcess guard cleared PendingCompaction.Resume and recorded error", func() bool {
			r := h.record(id)
			st := h.state(id)
			return r.PendingCompaction != nil && !r.PendingCompaction.Resume && strings.Contains(st.Error, "resume after compaction:")
		})
		if got := h.holders.opCount("spawn:"); got != spawnsBefore {
			t.Fatalf("spawn count = %d, want %d (startProcess must refuse backend mismatch)", got, spawnsBefore)
		}
	})
}

func TestPendingCompactionDowngradeReopenDropsStaleHandoff(t *testing.T) {
	newFixture := func(t *testing.T) *leadHarness {
		t.Helper()
		h := newLeadHarness(t)
		builtin := BuiltinBackendRegistrations()[BackendClaude]
		reg := h.opts.Backends[BackendClaude]
		reg.Catalog = builtin.Catalog
		reg.NativeCompaction = builtin.NativeCompaction
		reg.Profiles = builtin.Profiles
		h.opts.Backends[BackendClaude] = reg
		h.opts.RestoreBundle = func(_, _, _ string, cause RestoreCause, _ []AgentChild) (string, error) {
			return "## Hosted Session Restore\n\n(cause=" + string(cause) + ")\n", nil
		}
		resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
		if err := resolver.Set(wsconfig.ItemCompactionLeadMode+"."+BackendClaude, wsconfig.CompactionModeWS, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
		NotifyCompactionConfigChanged()
		h.start()
		return h
	}

	for _, tc := range []struct {
		name          string
		resume        bool
		zeroWaterMark bool
		vanishHolder  bool
	}{
		{name: "resume_false_live_holder", resume: false},
		{name: "resume_true_live_holder", resume: true},
		{name: "resume_true_dead_holder", resume: true, vanishHolder: true},
		{name: "zero_sends_watermark", resume: true, zeroWaterMark: true, vanishHolder: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newFixture(t)
			id, h1 := h.runLead("initial work")
			h.holders.out(h1, turnLines("claude-sid-1", "u1", "initial reply")...)
			h.idle(id)

			recBefore := h.record(id)
			resume := false
			if res := h.runner.CompactWithSummary(recBefore.WSKey, "", &resume, testLeadSummary("notes.txt")); res.Status != "queued" {
				t.Fatalf("CompactWithSummary = %+v, want queued", res)
			}
			var h2 string
			eventually(t, "replacement holder started", func() bool {
				rec := h.record(id)
				h2 = rec.HolderID
				return h2 != "" && h2 != h1
			})
			h.quiesce(id)

			// Simulate 0.52.2 -> 0.52.0 -> 0.52.2: the older daemon preserved
			// unknown pending_compaction as T0, ran a newer turn (advancing
			// Sends), and persisted the record without clearing PendingCompaction.
			h.runner.Close()
			h.holders.restart()
			if tc.vanishHolder {
				h.holders.vanish(h2)
			}
			rec := h.record(id)
			if rec.PendingCompaction == nil || rec.PendingCompaction.RotatedAfterSends == nil {
				t.Fatalf("expected PendingCompaction with RotatedAfterSends, got %+v", rec.PendingCompaction)
			}
			if tc.zeroWaterMark {
				zero := uint64(0)
				rec.PendingCompaction.RotatedAfterSends = &zero
				rec.Sends = 1
			} else {
				if *rec.PendingCompaction.RotatedAfterSends != rec.Sends {
					t.Fatalf("RotatedAfterSends = %d, want %d", *rec.PendingCompaction.RotatedAfterSends, rec.Sends)
				}
				rec.Sends++
			}
			rec.PendingCompaction.Resume = tc.resume
			rec.SessionID = "claude-sid-2"
			if err := writeRecord(wsdashboard.SessionDir(h.dir, id), rec); err != nil {
				t.Fatal(err)
			}

			spawnsBefore := h.holders.opCount("spawn:")
			h.start()
			wait(t, "rejoin after downgrade-reopen", h.runner.rejoined)
			h.quiesce(id)

			if after := h.record(id); after.PendingCompaction != nil {
				t.Fatalf("stale PendingCompaction was not cleared on startup: %+v", after.PendingCompaction)
			}

			var prompt string
			if tc.vanishHolder {
				// With no live holder and stale PendingCompaction dropped,
				// Resume=true must NOT spawn a holder or fire a continuation.
				if got := h.holders.opCount("spawn:"); got != spawnsBefore {
					t.Fatalf("stale Resume=%v spawned holder on startup: spawns=%d want %d", tc.resume, got, spawnsBefore)
				}
				h.send(id, "fresh prompt on 0.52.2")
				var h3 string
				eventually(t, "fresh prompt delivered on new holder with restart restore", func() bool {
					r := h.record(id)
					h3 = r.HolderID
					return h3 != "" && h3 != h1 && h3 != h2 && len(h.userInputs(h3)) == 1
				})
				prompt = h.userInputs(h3)[0]
				if !strings.Contains(prompt, "fresh prompt on 0.52.2") {
					t.Fatalf("prompt missing user input:\n%s", prompt)
				}
			} else {
				// A stale handoff is not resumable work. A live holder waits
				// for real input, with restart restore prepended lazily.
				c := h.runner.conv(id)
				eventually(t, "idle holder rejoined", func() bool {
					ready := false
					c.do(func() { ready = !c.replaying && !c.turn })
					return ready
				})
				if inputs := h.userInputs(h2); len(inputs) != 0 {
					t.Fatalf("stale handoff opened an unsolicited restore turn: %q", inputs)
				}
				h.send(id, "fresh prompt on 0.52.2")
				eventually(t, "fresh prompt delivered with restart restore", func() bool {
					return len(h.userInputs(h2)) == 1
				})
				prompt = h.userInputs(h2)[0]
				if !strings.Contains(prompt, "fresh prompt on 0.52.2") {
					t.Fatalf("prompt missing user input:\n%s", prompt)
				}
			}
			if !strings.Contains(prompt, "## Hosted Session Restore") || !strings.Contains(prompt, "cause=restart") {
				t.Fatalf("expected normal restart restore after dropping stale PendingCompaction:\n%s", prompt)
			}
			for _, forbidden := range []string{"cause=compaction", "implementing phase 1", "Continue the work that was pending."} {
				if strings.Contains(prompt, forbidden) {
					t.Fatalf("stale compaction content %q leaked into post-downgrade prompt:\n%s", forbidden, prompt)
				}
			}
		})
	}

	t.Run("restore_bundle_false_is_honored", func(t *testing.T) {
		h := newFixture(t)
		id, h1 := h.runLead("initial work")
		h.holders.out(h1, turnLines("claude-sid-1", "u1", "initial reply")...)
		h.idle(id)

		h.runner.Close()
		h.holders.restart()
		rec := h.record(id)
		sends := rec.Sends
		rec.PendingCompaction = &PendingCompaction{
			Note:              "plain compaction checkpoint without bundle",
			RestoreBundle:     false,
			Resume:            false,
			Origin:            wslive.TriggerManual,
			RotatedAfterSends: &sends,
		}
		if err := writeRecord(wsdashboard.SessionDir(h.dir, id), rec); err != nil {
			t.Fatal(err)
		}

		h.start()
		wait(t, "rejoin with RestoreBundle=false", h.runner.rejoined)
		h.send(id, "user follow-up")
		eventually(t, "follow-up prompt delivered", func() bool {
			return len(h.userInputs(h1)) == 2
		})
		prompt := h.userInputs(h1)[1]
		if !strings.Contains(prompt, "plain compaction checkpoint without bundle") || !strings.Contains(prompt, "user follow-up") {
			t.Fatalf("prompt missing expected handoff/user text:\n%s", prompt)
		}
		if strings.Contains(prompt, "## Hosted Session Restore") || strings.Contains(prompt, "cause=compaction") {
			t.Fatalf("RestoreBundle=false still injected restore bundle:\n%s", prompt)
		}
	})
}

type summaryPoolResult struct {
	raw string
	err error
}
type controlledSummaryPool struct {
	mu                 sync.Mutex
	requests           []EphemeralRequest
	results            []summaryPoolResult
	unsupportedHarness map[string]bool
	called             chan EphemeralRequest
	release            chan struct{}
	canceled           chan struct{}
	raw                string
	err                error
	unsupported        bool
	restart            bool
	once               sync.Once
}

func newControlledSummaryPool() *controlledSummaryPool {
	return &controlledSummaryPool{called: make(chan EphemeralRequest, 32), release: make(chan struct{}), canceled: make(chan struct{}), raw: `{"current_work":"pooled unique checkpoint","next_step":"continue"}`}
}

// newRestartSummaryPool returns a controlledSummaryPool that verifies the
// bounded retired_summary_restart per-attempt budgets and wall-clock deadline.
func newRestartSummaryPool() *controlledSummaryPool {
	p := newControlledSummaryPool()
	p.restart = true
	return p
}
func (p *controlledSummaryPool) SupportsHarness(h string) bool {
	return !p.unsupported && !p.unsupportedHarness[h]
}
func (p *controlledSummaryPool) checkBudgets(ctx context.Context, req EphemeralRequest) error {
	if !p.restart {
		// The caller applies only the ladder-wide budget; it must always admit a
		// full per-attempt response-start + inference window.
		if dl, ok := ctx.Deadline(); ok && time.Until(dl) < pooledSummaryResponseStartBudget+pooledSummaryInferenceBudget || req.Timeout != 0 || req.ResponseStartTimeout != pooledSummaryResponseStartBudget || req.InferenceTimeout != pooledSummaryInferenceBudget {
			return errors.New("summary must use per-attempt budgets under a ladder-wide deadline")
		}
		return nil
	}
	if req.Timeout != 0 || req.ResponseStartTimeout != retiredSummaryRestartResponseStartBudget || req.InferenceTimeout != retiredSummaryRestartInferenceBudget {
		return errors.New("restart summary must use retiredSummaryRestart per-attempt budgets")
	}
	dl, ok := ctx.Deadline()
	if !ok {
		return errors.New("restart summary must set a wall-clock deadline")
	}
	passBudget := summaryLadderBudget(retiredSummaryRestartResponseStartBudget, retiredSummaryRestartInferenceBudget)
	if retiredSummaryRestartMaxPasses > 0 {
		passBudget = summaryLadderBudgetForPasses(retiredSummaryRestartMaxPasses, retiredSummaryRestartResponseStartBudget, retiredSummaryRestartInferenceBudget)
	}
	expectedWall := min(passBudget, retiredSummaryRestartWallClockBudget)
	remaining := time.Until(dl)
	if remaining > expectedWall || (expectedWall >= 5*time.Second && remaining < expectedWall/2) {
		return errors.New("restart summary must use retiredSummaryRestart wall-clock deadline")
	}
	return nil
}
func (p *controlledSummaryPool) Execute(ctx context.Context, req EphemeralRequest) (string, error) {
	if err := p.checkBudgets(ctx, req); err != nil {
		return "", err
	}
	p.mu.Lock()
	index := len(p.requests)
	p.requests = append(p.requests, req)
	result := summaryPoolResult{p.raw, p.err}
	if index < len(p.results) {
		result = p.results[index]
	}
	p.mu.Unlock()
	p.called <- req
	select {
	case <-ctx.Done():
		p.once.Do(func() { close(p.canceled) })
		return "", ctx.Err()
	case <-p.release:
		return result.raw, result.err
	}
}

func setPooledSummaryMode(t *testing.T, r *Runner) {
	t.Helper()
	cfg := wsconfig.NewResolver(r.opts.Config, nil, nil, nil)
	if err := cfg.Set(wsconfig.ItemCompactionSummaryMode, wsconfig.CompactionSummaryPooled, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	NotifyCompactionConfigChanged()
}

func installPooledSummary(t *testing.T, r *Runner, p *controlledSummaryPool) {
	t.Helper()
	r.opts.TierRoles = func() ([]wsconfig.TierRole, error) {
		return []wsconfig.TierRole{{Name: CompactionSummaryRole, Size: "medium"}}, nil
	}
	r.SetCompactionSummary(CompactionSummaryWiring{Pool: p, Stage: SupervisorStage{Role: CompactionSummaryRole, Size: "medium", SystemPrompt: "Historical data only", Schema: json.RawMessage(`{"type":"object"}`)}, State: func(string) string { return `{"agenda":{"next":"loaded agenda"},"todos":[{"title":"loaded todo"}]}` }})
	cfg := wsconfig.NewResolver(r.opts.Config, nil, nil, nil)
	if err := cfg.Set(wsconfig.ItemCompactionSummaryMode, wsconfig.CompactionSummaryPooled, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	NotifyCompactionConfigChanged()
}

func pooledTestRunner(t *testing.T, p *controlledSummaryPool) (*Runner, *wsCompactBackend, string, *conv) {
	t.Helper()
	return pooledTestRunnerWith(t, p, nil, nil)
}

// pooledTestRunnerWith is pooledTestRunner over newWSCompactTestRunnerWith.
func pooledTestRunnerWith(t *testing.T, p *controlledSummaryPool, configure func(*Options), notify func(replyID, project string)) (*Runner, *wsCompactBackend, string, *conv) {
	t.Helper()
	r, b, id := newWSCompactTestRunnerWith(t, t.TempDir(), BackendClaude, wsconfig.CompactionModeWS, nil, configure, notify)
	installPooledSummary(t, r, p)
	if _, err := r.Send(id, "original task"); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "initial send", func() (bool, string) {
		q := b.latest()
		if q == nil {
			return false, "no proc started"
		}
		s, _ := q.sent()
		return len(s) == 1, fmt.Sprintf("sent=%d", len(s))
	})
	b.latest().events <- Event{TurnEnd: true}
	wstestutil.Wait(t, "initial idle", func() (bool, string) {
		s, err := r.Get(id)
		if err != nil {
			return false, fmt.Sprintf("Get err=%v", err)
		}
		return s.Status == StatusIdle, fmt.Sprintf("status=%v", s.Status)
	})
	c, err := r.open(id)
	if err != nil {
		t.Fatal(err)
	}
	return r, b, id, c
}

func awaitSummaryRequest(t *testing.T, p *controlledSummaryPool) EphemeralRequest {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer timer.Stop()
	select {
	case req := <-p.called:
		return req
	case <-timer.C:
		t.Fatal("pool was not invoked")
		return EphemeralRequest{}
	}
}

func TestPooledSummaryRotationFallbackAndHold(t *testing.T) {
	for _, kind := range []string{"success", "malformed", "failure", "timeout"} {
		t.Run(kind, func(t *testing.T) {
			pool := newControlledSummaryPool()
			switch kind {
			case "malformed":
				pool.raw = "{"
			case "failure":
				pool.err = errors.New("acquisition failed")
			case "timeout":
				pool.err = context.DeadlineExceeded
			}
			r, b, id, c := pooledTestRunner(t, pool)
			before := b.latest()
			result := r.Compact(c.record().WSKey, "", nil)
			if result.Status != "queued" {
				t.Fatalf("%+v", result)
			}
			req := awaitSummaryRequest(t, pool)
			if req.Acquire.Mode != PureOneShot || !strings.Contains(req.Prompt, "loaded agenda") || !strings.Contains(req.Prompt, "loaded todo") {
				t.Fatalf("request=%+v", req)
			}
			if _, cmds := before.sent(); len(cmds) != 0 {
				t.Fatalf("native compact before rotation: %+v", cmds)
			}
			done := make(chan struct{})
			go func() { c.do(func() {}); close(done) }()
			wstestutil.WaitSignal(t, "summary does not block conv loop", done)
			if _, err := r.Send(id, "queued during summary"); err != nil {
				t.Fatal(err)
			}
			c.doT(t, func(failf func(string, ...any)) {
				if c.summaryPending == nil || !c.compactCommand || !c.cmpActive || c.holding {
					failf("pending=%v compactCommand=%v cmpActive=%v holding=%v", c.summaryPending != nil, c.compactCommand, c.cmpActive, c.holding)
				}
			})
			if st, err := r.Get(id); err != nil || !st.Compacting || st.Holding {
				t.Fatalf("status during pooled summary: %+v err=%v", st, err)
			}
			starts, _, _ := b.snapshot()
			sends, _ := before.sent()
			if len(starts) != 1 || len(sends) != 1 {
				t.Fatalf("old holder received input: starts=%d sends=%d", len(starts), len(sends))
			}
			// Retire-first: the old holder closed before the summarizer ran, so no
			// late event from it can lift the pooled hold.
			before.mu.Lock()
			retired := before.closed
			before.mu.Unlock()
			if !retired {
				t.Fatal("old holder still running during the pooled summary")
			}
			close(pool.release)
			wstestutil.Wait(t, "one replacement", func() (bool, string) {
				starts, _, _ := b.snapshot()
				return len(starts) == 2, fmt.Sprintf("starts=%d", len(starts))
			})
			replacement := b.latest()
			wstestutil.Wait(t, "replacement continuation", func() (bool, string) {
				s, _ := replacement.sent()
				return len(s) > 0, fmt.Sprintf("sends=%d", len(s))
			})
			_, audits := replacement.audits()
			if len(audits) != 1 {
				t.Fatalf("audits=%d", len(audits))
			}
			has := strings.Contains(audits[0].Out, "pooled unique checkpoint")
			if has != (kind == "success") {
				t.Fatalf("kind=%s pooled prose=%v", kind, has)
			}
			// The ladder never touches the session self tuple: success stops at
			// pass 1, failures walk every resolved pass (3 primary + 2 large when
			// the large tier resolves), and rejected output adds one repair per pass.
			pool.mu.Lock()
			calls := len(pool.requests)
			pool.mu.Unlock()
			want := map[string][]int{"success": {1}, "malformed": {6, 10}, "failure": {3, 5}, "timeout": {3, 5}}[kind]
			if !slices.Contains(want, calls) {
				t.Fatalf("kind=%s summary calls=%d want one of %v", kind, calls, want)
			}
			replacement.events <- Event{TurnEnd: true}
			wstestutil.Wait(t, "queued input reconciled", func() (bool, string) {
				s, _ := replacement.sent()
				joined := strings.Join(s, "\n")
				return strings.Contains(joined, "queued during summary"), joined
			})
		})
	}
}

func TestPooledSummaryCancellationAndInvalidation(t *testing.T) {
	for _, kind := range []string{"stop", "close", "quit", "turn", "superseded"} {
		t.Run(kind, func(t *testing.T) {
			pool := newControlledSummaryPool()
			r, b, id, c := pooledTestRunner(t, pool)
			log := pooledSummaryLogs(t, c)
			if result := r.Compact(c.record().WSKey, "", nil); result.Status != "queued" {
				t.Fatal(result)
			}
			awaitSummaryRequest(t, pool)
			var future *pendingRotation
			c.do(func() { future = c.summaryPending })
			switch kind {
			case "stop":
				if _, err := r.Stop(id); err != nil {
					t.Fatal(err)
				}
			case "close":
				if _, err := r.CloseConversation(id); err != nil {
					t.Fatal(err)
				}
			case "quit":
				r.Close()
			case "turn":
				c.do(func() { c.apply(wslive.Event{Kind: wslive.KindTurnStart}) })
				close(pool.release)
			case "superseded":
				c.do(func() { c.cancelSummaryRotation(errSummarySuperseded) })
			}
			wstestutil.WaitSignal(t, "rotation waiter", future.done)
			if kind == "stop" || kind == "turn" {
				// Retire-first: the holder is already gone, so a stop or a stray turn
				// epoch cannot resume it; the rotation respawns (deterministic after a
				// stop, the accepted summary after a turn) instead of aborting.
				if err := awaitRotation(future); err != nil {
					t.Fatalf("retired rotation aborted: %v", err)
				}
				waitWSCompact(t, "retired rotation respawn", func() bool { starts, _, _ := b.snapshot(); return len(starts) == 2 })
				if kind == "stop" {
					assertSummaryLog(t, log, id, "outcome", "deterministic_after_retire")
				}
				if strings.Contains(log.String(), "outcome: aborted") {
					t.Fatal(log.String())
				}
				return
			}
			if !errors.Is(awaitRotation(future), context.Canceled) {
				t.Fatalf("future=%v", future.err)
			}
			starts, _, _ := b.snapshot()
			if len(starts) != 1 {
				t.Fatalf("invalidated rotation replaced holder: %d", len(starts))
			}
			assertSummaryLog(t, log, id, "outcome", "aborted")
			if strings.Contains(log.String(), "outcome: mechanical") {
				t.Fatal(log.String())
			}
			pool.mu.Lock()
			calls := len(pool.requests)
			pool.mu.Unlock()
			if calls != 1 {
				t.Fatalf("canceled summary calls=%d", calls)
			}
			if kind == "superseded" {
				assertSummaryLog(t, log, id, "pass2", "stopped:superseded")
			}
		})
	}
}

func TestPooledSummaryExplicitAndUnsupported(t *testing.T) {
	for _, kind := range []string{"explicit", "unsupported"} {
		t.Run(kind, func(t *testing.T) {
			pool := newControlledSummaryPool()
			pool.unsupported = kind == "unsupported"
			_, b, _, c := pooledTestRunner(t, pool)
			req := &compactRequest{rotate: true}
			if kind == "explicit" {
				req.lead = testLeadSummary()
			}
			var rotated bool
			var err error
			c.do(func() { rotated, err = c.rotateExternalSession(req, wslive.TriggerManual) })
			if !rotated || err != nil {
				t.Fatalf("rotated=%v err=%v", rotated, err)
			}
			starts, _, _ := b.snapshot()
			if len(starts) != 2 {
				t.Fatal(len(starts))
			}
			select {
			case <-pool.called:
				t.Fatal("pool ran despite precedence/default/support")
			default:
			}
		})
	}
}

func TestPooledSummaryDeprecatedSelfModeUsesPooledLadder(t *testing.T) {
	pool := newControlledSummaryPool()
	r, b, id, c := pooledTestRunner(t, pool)
	cfg := wsconfig.NewResolver(r.opts.Config, nil, nil, nil)
	if err := cfg.Set(wsconfig.ItemCompactionSummaryMode+"."+BackendClaude, wsconfig.CompactionSummarySelf, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	NotifyCompactionConfigChanged()
	var modeEnabled bool
	c.do(func() {
		c.refreshCompaction()
		modeEnabled = c.summaryCache.mode[BackendClaude]
	})
	if !modeEnabled {
		t.Fatalf("summaryCache.mode[%s] = false for summary_mode=self, want true", BackendClaude)
	}
	if res := r.Compact(c.record().WSKey, "", nil); res.Status != "queued" {
		t.Fatal(res)
	}
	awaitSummaryRequest(t, pool)
	close(pool.release)
	waitWSCompact(t, "pooled cut under deprecated self mode", func() bool { starts, _, _ := b.snapshot(); return len(starts) == 2 })
	_ = id
}

func TestPooledSummarySkipsSelfPromptAndNativeFirst(t *testing.T) {
	for _, auto := range []bool{false, true} {
		t.Run(fmt.Sprintf("auto=%v", auto), func(t *testing.T) {
			pool := newControlledSummaryPool()
			_, b, _, c := pooledTestRunner(t, pool)
			old := b.latest()
			c.do(func() { c.compactPending = &compactRequest{auto: auto, resume: true}; c.kick() })
			awaitSummaryRequest(t, pool)
			sends, commands := old.sent()
			if len(sends) != 1 || len(commands) != 0 {
				t.Fatalf("self-summary/native steer before pool: %q %+v", sends, commands)
			}
			close(pool.release)
			waitWSCompact(t, "pooled cut", func() bool { starts, _, _ := b.snapshot(); return len(starts) == 2 })
		})
	}
}

func TestPooledSummaryNoResumeHoldsNewInput(t *testing.T) {
	pool := newControlledSummaryPool()
	r, b, id, c := pooledTestRunner(t, pool)
	resume := false
	if res := r.Compact(c.record().WSKey, "", &resume); res.Status != "queued" {
		t.Fatal(res)
	}
	awaitSummaryRequest(t, pool)
	if _, err := r.Send(id, "fresh after no-resume cut"); err != nil {
		t.Fatal(err)
	}
	c.doT(t, func(failf func(string, ...any)) {
		if c.summaryPending == nil || !c.compactCommand || !c.cmpActive || c.holding {
			failf("resume=false lifted compaction state: summaryPending=%v compactCommand=%v cmpActive=%v holding=%v", c.summaryPending != nil, c.compactCommand, c.cmpActive, c.holding)
		}
	})
	if st, err := r.Get(id); err != nil || !st.Compacting || st.Holding {
		t.Fatalf("status during no-resume summary: %+v err=%v", st, err)
	}
	if starts, _, _ := b.snapshot(); len(starts) != 1 {
		t.Fatalf("no-resume summary started replacement early: starts=%d", len(starts))
	}
	if sent, _ := b.latest().sent(); len(sent) != 1 {
		t.Fatal(sent)
	}
	close(pool.release)
	wstestutil.Wait(t, "fresh input on replacement", func() (bool, string) {
		starts, _, _ := b.snapshot()
		if len(starts) != 2 {
			return false, fmt.Sprintf("starts=%d", len(starts))
		}
		sent, _ := b.latest().sent()
		joined := strings.Join(sent, "\n")
		return strings.Contains(joined, "fresh after no-resume cut"), joined
	})
}

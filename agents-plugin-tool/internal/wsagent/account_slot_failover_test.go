package wsagent

import (
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func waitSlotFailover(t *testing.T, desc string, cond func() bool) {
	t.Helper()
	wstestutil.Wait(t, desc, func() (bool, string) {
		return cond(), desc + " not yet observed"
	})
}

func TestReportableCompactionContinuationQuotaFailoverDeliversReport(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"2a-claude", "2b-agy"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			home := t.TempDir()
			now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)

			backendName := BackendClaude
			if mode == "2b-agy" {
				backendName = BackendAgy
			}
			slotBDir := filepath.Join(t.TempDir(), mode+"-slot-b")
			if backendName == BackendAgy {
				writeTestAgyAuth(t, slotBDir, "ya29.tok-b")
			}

			reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
			t.Cleanup(reg.Close)
			if _, err := reg.AddSlot(wscred.AccountSlot{
				ID:        "slot-b",
				Harness:   backendName,
				Label:     "B",
				ConfigDir: slotBDir,
				Managed:   true,
			}); err != nil {
				t.Fatal(err)
			}

			base := &wsCompactBackend{}
			var b Backend = base
			if backendName == BackendClaude {
				b = &idleNudgeSlot2aBackend{wsCompactBackend: base}
			}
			var mu sync.Mutex
			var reports []TurnReport
			runner, _ := newMultiHarnessSlotRunner(t, root, reg, home, map[string]Backend{backendName: b}, func(opts *Options) {
				opts.Now = func() time.Time { return now }
				opts.Report = func(rep TurnReport) {
					mu.Lock()
					defer mu.Unlock()
					reports = append(reports, rep)
				}
			})

			lead, err := runner.CreateLead(backendName, root, LeadOptions{Model: "fixture-model"})
			if err != nil {
				t.Fatal(err)
			}
			worker, err := runner.Spawn(SpawnSpec{
				Profile:            AgentWorkerProfile(backendName),
				Root:               root,
				Prompt:             "worker task",
				Parent:             &ParentRef{Kind: ParentLead, ReplyID: lead.ID},
				spawnerBackend:     backendName,
				PermissionLevel:    PermissionReadOnly,
				delegatedAuthority: true,
			})
			if err != nil {
				t.Fatal(err)
			}

			waitSlotFailover(t, "worker initial prompt", func() bool {
				p := base.latest()
				if p == nil {
					return false
				}
				sends, _ := p.sent()
				return len(sends) == 1
			})
			p1 := base.latest()
			p1.events <- Event{SessionID: "sess-worker-1", TurnStart: true}
			p1.events <- Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: "partial progress", Final: true}}

			c := runner.conv(worker.ID)
			// Queue a self-initiated reportable compaction (resume=true, internal=false),
			// then end the initial worker turn so the compaction command runs.
			if res := runner.Compact(c.record().WSKey, "", nil); res.Status != "queued" {
				t.Fatalf("Compact = %+v, want queued", res)
			}
			p1.events <- Event{TurnEnd: true}
			waitSlotFailover(t, "native compact command sent", func() bool {
				_, cmds := p1.sent()
				return len(cmds) == 1 && cmds[0].Name == "compact"
			})

			mu.Lock()
			premature := len(reports)
			mu.Unlock()
			if premature != 0 {
				t.Fatalf("premature reports while compacting=%d", premature)
			}

			if backendName == BackendClaude {
				p1.events <- Event{Live: &wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactStart}}
				p1.events <- Event{Live: &wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd}}
			}
			p1.events <- Event{TurnEnd: true}

			waitSlotFailover(t, "reportable compaction continuation sent", func() bool {
				sends, _ := p1.sent()
				return len(sends) == 2 && strings.Contains(sends[1], "Continue the work that was pending.")
			})

			var preCompactInternal, preCont, preLastNonReportable, preLastInternal, preTurnOpen bool
			c.do(func() {
				preCompactInternal = c.compactInternalTurn
				preCont = c.idleNudge.continuationTurn
				preLastNonReportable = c.idleNudge.lastTurnNonReportable
				preLastInternal = c.idleNudge.lastTurnInternal
				preTurnOpen = c.rec.TurnOpen
			})
			if preCompactInternal || !preCont || preLastNonReportable || !preLastInternal || !preTurnOpen {
				t.Fatalf("unexpected continuation state before 429: compactInternal=%v cont=%v lastNonReportable=%v lastInternal=%v turnOpen=%v",
					preCompactInternal, preCont, preLastNonReportable, preLastInternal, preTurnOpen)
			}

			// Hit 429 during the reportable compaction continuation turn -> failover to slot-b.
			p1.events <- Event{TurnStart: true}
			p1.events <- Event{Alert: &wslive.Notice{
				Kind:     wslive.NoticeUsageLimit,
				Text:     "HTTP 429 rate limit exceeded",
				ResetsAt: now.Add(2 * time.Hour).UnixMilli(),
			}}
			p1.events <- Event{TurnEnd: true, TurnError: "HTTP 429 rate limit exceeded"}

			waitSlotFailover(t, "failover successor started on slot-b", func() bool {
				starts, _, _ := base.snapshot()
				if len(starts) < 2 {
					return false
				}
				sends, _ := base.latest().sent()
				return len(sends) == 1
			})

			starts, _, _ := base.snapshot()
			if starts[1].AccountSlotID != "slot-b" {
				t.Fatalf("failover slot = %q, want slot-b", starts[1].AccountSlotID)
			}
			mu.Lock()
			premature = len(reports)
			mu.Unlock()
			if premature != 0 {
				t.Fatalf("premature reports after failover continuation=%d", premature)
			}

			var postCompactInternal, postCont, postLastNonReportable, postTurnOpen bool
			c.do(func() {
				postCompactInternal = c.compactInternalTurn
				postCont = c.idleNudge.continuationTurn
				postLastNonReportable = c.idleNudge.lastTurnNonReportable
				postTurnOpen = c.rec.TurnOpen
			})
			if postCompactInternal || !postCont || postLastNonReportable || !postTurnOpen {
				t.Fatalf("failover successor turned non-reportable or lost continuation state: compactInternal=%v cont=%v lastNonReportable=%v turnOpen=%v",
					postCompactInternal, postCont, postLastNonReportable, postTurnOpen)
			}

			// Complete the failover successor turn -> must settle and deliver the worker report.
			p2 := base.latest()
			p2.events <- Event{TurnStart: true}
			p2.events <- Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: "completed after failover", Final: true}}
			p2.events <- Event{TurnEnd: true}

			waitSlotFailover(t, "one worker completion report", func() bool {
				mu.Lock()
				defer mu.Unlock()
				return len(reports) == 1
			})
			mu.Lock()
			rep := reports[0]
			mu.Unlock()
			if rep.Result.Status != TurnDone || rep.Result.Message != "completed after failover" {
				t.Fatalf("worker report = %+v, want TurnDone with completed after failover", rep.Result)
			}
			var settledTurnOpen, settledCont, settledLastNonReportable, settledLastInternal bool
			c.do(func() {
				settledTurnOpen = c.rec.TurnOpen
				settledCont = c.idleNudge.continuationTurn
				settledLastNonReportable = c.idleNudge.lastTurnNonReportable
				settledLastInternal = c.idleNudge.lastTurnInternal
			})
			if settledTurnOpen || settledCont || settledLastNonReportable || !settledLastInternal {
				t.Fatalf("unexpected settled state: turnOpen=%v cont=%v lastNonReportable=%v lastInternal=%v",
					settledTurnOpen, settledCont, settledLastNonReportable, settledLastInternal)
			}
		})
	}
}

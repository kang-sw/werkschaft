package wsdashboard

import (
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// sweepRegistrationFixture keeps external live rows on the full-read path,
// while owned and ended rows exercise the existing cached-skip decisions.
func sweepRegistrationFixture(t *testing.T) (*Index, *fakeSource, map[string]Registration) {
	t.Helper()
	dir, project := t.TempDir(), t.TempDir()
	now := testNow
	oldListedNow := registrationListedNow
	registrationListedNow = func() time.Time { return now }
	t.Cleanup(func() { registrationListedNow = oldListedNow })
	source := newFakeSource()
	rows := map[string]Registration{}
	for _, id := range []string{"externalone", "externaltwo", "owned", "ended"} {
		reg := register(t, dir, id, project, now)
		if id == "ended" {
			reg.EndedAt = stampFor(now)
			if err := WriteRegistration(dir, reg); err != nil {
				t.Fatal(err)
			}
		}
		rows[id] = reg
		ageRegistration(t, dir, id)
	}
	x := NewIndex(IndexOptions{
		Dir: dir, Source: source, Now: func() time.Time { return now },
		OwnedLive: func(id string) bool { return id == "owned" },
	})
	t.Cleanup(x.Close)
	x.Refresh()
	x.Settle()
	x.Refresh() // Attach stable directory-listing stamps after initial hydration.
	x.Settle()
	return x, source, rows
}

func TestRefreshListedRegistrationStatDedup(t *testing.T) {
	x, source, _ := sweepRegistrationFixture(t)
	laneReads := map[string]int{}
	x.registrationRead = func(dir, id string) (Registration, error) {
		laneReads[id]++
		return ReadRegistrationFresh(dir, id)
	}
	beforeReads := source.readCounts()
	before := wsstate.FileIOCounters()
	x.Refresh()
	after := wsstate.FileIOCounters()
	stats := ioDelta(before, after, "registry.go", "stat")
	reads := ioDelta(before, after, "registry.go", "read_file")
	t.Logf("unchanged four-row sweep: registration stat=%d read_file=%d; external full-read rows=2, stat/row=%.1f", stats, reads, float64(stats)/2)
	if stats != 0 || reads != 0 {
		t.Fatalf("registration stat=%d read_file=%d, want 0 and 0", stats, reads)
	}
	for _, id := range []string{"externalone", "externaltwo", "owned", "ended"} {
		wantReads := 0
		if id == "externalone" || id == "externaltwo" {
			wantReads = 1
		}
		if got := source.readCounts()[id] - beforeReads[id]; got != wantReads {
			t.Fatalf("%s source reads=%d, want %d", id, got, wantReads)
		}
		if laneReads[id] != 0 {
			t.Fatalf("%s lane registration reads=%d, want 0", id, laneReads[id])
		}
	}
}

func TestRefreshListedRegistrationKeepsFreshPaths(t *testing.T) {
	for _, action := range []string{"changed", "revalidated", "nudge", "explicit", "fresh", "prune"} {
		t.Run(action, func(t *testing.T) {
			x, _, rows := sweepRegistrationFixture(t)
			reg := rows["externalone"]
			laneReads := map[string]int{}
			x.registrationRead = func(dir, id string) (Registration, error) {
				laneReads[id]++
				return ReadRegistrationFresh(dir, id)
			}
			if action == "changed" {
				reg.Harness = "codex"
				externalRegistrationReplacement(t, x.opts.Dir, reg)()
				ageRegistration(t, x.opts.Dir, reg.ReplyID)
			}
			if action == "revalidated" {
				// Advance only the listing deadline; all directory stamps stay aged.
				registrationListedNow = func() time.Time {
					return x.opts.Now().Add(registrationListedRevalidate)
				}
			}
			before := wsstate.FileIOCounters()
			switch action {
			case "changed", "revalidated":
				x.Refresh()
			case "nudge":
				if !x.Nudge(reg.ReplyID, reg.Project) {
					t.Fatal("nudge rejected registered session")
				}
				x.Settle()
			case "explicit":
				x.RefreshSession(reg.ReplyID)
			case "fresh":
				if _, err := ReadRegistrationFresh(x.opts.Dir, reg.ReplyID); err != nil {
					t.Fatal(err)
				}
			case "prune":
				if n := PruneRegistrations(x.opts.Dir, x.opts.Now(), RegistryRetention); n != 0 {
					t.Fatalf("pruned %d recent sessions", n)
				}
			}
			after := wsstate.FileIOCounters()
			stats := ioDelta(before, after, "registry.go", "stat")
			reads := ioDelta(before, after, "registry.go", "read_file")
			t.Logf("%s: registration stat=%d registry read_file=%d (includes prune agent-record probes)", action, stats, reads)
			if stats < 1 {
				t.Fatal("authoritative path skipped registration stat")
			}
			if action == "changed" {
				if stats != 2 || reads != 1 {
					t.Fatalf("changed row stat=%d read_file=%d, want 2 and 1 (listing + fresh lane)", stats, reads)
				}
				if got, _ := x.Registration(reg.ReplyID); !got.equal(reg) {
					t.Fatalf("changed row not applied: %+v", got)
				}
			}
			if action == "changed" || action == "revalidated" || action == "nudge" || action == "explicit" {
				if laneReads[reg.ReplyID] != 1 {
					t.Fatalf("fresh lane reads=%d, want 1", laneReads[reg.ReplyID])
				}
			}
		})
	}
}

// The list seam orders each publication after every row was listed and before
// any sweep lane runs. RefreshSession executes the same synchronous full lane
// read that Nudge schedules, without timers or goroutine scheduling assumptions.
func TestRefreshListedRegistrationStalenessFence(t *testing.T) {
	for _, action := range []string{"in-process", "in-process-same", "external-nudge", "heartbeat-nudge"} {
		t.Run(action, func(t *testing.T) {
			x, _, rows := sweepRegistrationFixture(t)
			id := "externalone"
			listed := rows[id]
			newer := listed.clone()
			switch action {
			case "in-process", "external-nudge":
				newer.Harness = "codex"
			case "heartbeat-nudge":
				newer.HeartbeatAt = stampFor(x.opts.Now().Add(time.Minute))
			}
			// Exercise WriteRegistration -> notifyRegistration -> registrationChanged,
			// but complete its trailing read synchronously at the list boundary.
			x.registrationReread = func(string) {}
			x.listenRegistrations()
			t.Cleanup(x.unlistenRegistrations)
			laneReads := map[string]int{}
			x.registrationRead = func(dir, id string) (Registration, error) {
				laneReads[id]++
				return ReadRegistrationFresh(dir, id)
			}
			var beforeLanes map[string]int64
			listCalls := 0
			x.registrationList = func(dir string, failed func(string, error), row func(Registration, wsstate.DirStamp, bool, bool)) ([]Registration, error) {
				regs, err := readRegistrationsDetailed(dir, failed, row)
				if err != nil {
					return regs, err
				}
				listCalls++
				seq := x.registrationSequence(id)
				if action == "in-process" || action == "in-process-same" {
					if err := WriteRegistration(dir, newer); err != nil {
						t.Fatal(err)
					}
					if x.registrationSequence(id) == seq {
						t.Fatal("in-process notification did not advance sequence")
					}
				} else {
					externalRegistrationReplacement(t, dir, newer)()
				}
				x.RefreshSession(id)
				if action == "external-nudge" || action == "heartbeat-nudge" {
					if x.registrationSequence(id) != seq {
						t.Fatal("nudge lane unexpectedly advanced sequence")
					}
				}
				if got, ok := x.Registration(id); !ok || !got.equal(newer) {
					t.Fatalf("intervening lane did not apply newer row: %+v, %v", got, ok)
				}
				x.mu.Lock()
				retry := x.sessions[id].retry
				x.mu.Unlock()
				if retry {
					t.Fatal("fixture left retry set, obscuring sequence/raw fence")
				}
				clear(laneReads)
				beforeLanes = wsstate.FileIOCounters()
				return regs, nil
			}
			x.Refresh()
			if listCalls != 1 {
				t.Fatalf("listing calls=%d, want 1", listCalls)
			}
			if laneReads[id] != 1 || laneReads["externaltwo"] != 0 {
				t.Fatalf("sweep fresh lane reads=%v, want only %s:1", laneReads, id)
			}
			if stats := ioDelta(beforeLanes, wsstate.FileIOCounters(), "registry.go", "stat"); stats != 1 {
				t.Fatalf("sweep registration stats after intervening lane=%d, want 1", stats)
			}
			if got, ok := x.Registration(id); !ok || !got.equal(newer) {
				t.Fatalf("sweep rolled registration back: %+v, want %+v", got, newer)
			}
			if got, ok := x.Session(id); !ok || got.Harness != newer.Harness || got.HeartbeatAt != newer.HeartbeatAt {
				t.Fatalf("sweep rolled session back: %+v, want %+v", got, newer)
			}
		})
	}
}

func TestRefreshListedRegistrationRequiresAppliedEntry(t *testing.T) {
	for _, action := range []string{"missing", "retry"} {
		t.Run(action, func(t *testing.T) {
			x, _, _ := sweepRegistrationFixture(t)
			id := "externalone"
			laneReads := 0
			x.registrationRead = func(dir, replyID string) (Registration, error) {
				if replyID == id {
					laneReads++
				}
				return ReadRegistrationFresh(dir, replyID)
			}
			x.registrationList = func(dir string, failed func(string, error), row func(Registration, wsstate.DirStamp, bool, bool)) ([]Registration, error) {
				regs, err := readRegistrationsDetailed(dir, failed, row)
				x.mu.Lock()
				if action == "missing" {
					delete(x.sessions, id)
				} else {
					x.sessions[id].retry = true
				}
				x.mu.Unlock()
				return regs, err
			}
			before := wsstate.FileIOCounters()
			x.Refresh()
			if stats := ioDelta(before, wsstate.FileIOCounters(), "registry.go", "stat"); stats != 1 || laneReads != 1 {
				t.Fatalf("registration stats=%d fresh lane reads=%d, want 1 and 1", stats, laneReads)
			}
		})
	}
}

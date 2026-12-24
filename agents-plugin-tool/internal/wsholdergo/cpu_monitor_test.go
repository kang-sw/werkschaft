package wsholdergo

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/cpubudget"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type cpuTestClock struct {
	*fakeClock
	arms atomic.Int32
}

func (c *cpuTestClock) AfterFunc(d time.Duration, f func()) Timer {
	timer := c.fakeClock.AfterFunc(d, f)
	if d == time.Second {
		c.arms.Add(1)
	}
	return timer
}

type cpuTestProcess struct {
	*fakeProcess
	cpuMu                                 sync.Mutex
	cpu, final                            time.Duration
	err                                   error
	nilSampler, demoted                   bool
	resources, samples, demotions, finals int
}

func (p *cpuTestProcess) CPUResources() (cpubudget.Sampler, func() bool) {
	p.cpuMu.Lock()
	defer p.cpuMu.Unlock()
	p.resources++
	if p.nilSampler {
		return nil, nil
	}
	return p, func() bool {
		p.cpuMu.Lock()
		defer p.cpuMu.Unlock()
		p.demotions++
		return p.demoted
	}
}
func (p *cpuTestProcess) CPUTime() (time.Duration, error) {
	p.cpuMu.Lock()
	defer p.cpuMu.Unlock()
	p.samples++
	return p.cpu, p.err
}
func (p *cpuTestProcess) CPUTimeAfterWait() time.Duration {
	p.cpuMu.Lock()
	defer p.cpuMu.Unlock()
	p.finals++
	return p.final
}
func (p *cpuTestProcess) setCPU(cpu, final time.Duration, err error) {
	p.cpuMu.Lock()
	defer p.cpuMu.Unlock()
	p.cpu, p.final, p.err = cpu, final, err
}

func cpuFixture(t *testing.T, enabled bool) (*Service, *Client, *cpuTestProcess, *cpuTestClock, SpawnSpec, *eventLog) {
	t.Helper()
	p := &cpuTestProcess{fakeProcess: newProcess(), demoted: true}
	clock := &cpuTestClock{fakeClock: newClock()}
	s := testService(t, Options{Clock: clock, Starter: StartFunc(func(context.Context, SpawnSpec) (Process, error) { return p, nil })})
	t.Cleanup(p.finish)
	c := testClient(t, s)
	log := collect(t, c)
	spec := reserveSpec(t, s)
	spec.MonitorCPU = enabled
	if _, err := c.Spawn(testContext(t), spec); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "process waiter entered after monitor armed", p.waitEntered)
	return s, c, p, clock, spec, log
}

func cpuTick(t *testing.T, s *Service, id string, clock *cpuTestClock, d time.Duration) {
	t.Helper()
	before := clock.arms.Load()
	clock.Advance(d)
	wstestutil.Wait(t, "CPU sample completed and rearmed or latched", func() (bool, string) {
		st, err := s.status(id)
		return err == nil && (clock.arms.Load() > before || st.CPUAdvisory != nil), fmt.Sprintf("arms=%d status=%+v err=%v", clock.arms.Load(), st, err)
	})
}

func cpuAssertReplay(t *testing.T, s *Service, id string, want cpubudget.Advisory) {
	t.Helper()
	fresh := testClient(t, s)
	log := collect(t, fresh)
	attached, err := fresh.Attach(testContext(t), id, 1)
	if err != nil || attached.Status.CPUAdvisory == nil || *attached.Status.CPUAdvisory != want {
		t.Fatalf("attach=%+v err=%v", attached, err)
	}
	for round := 0; round < 2; round++ {
		var events []Event
		wstestutil.Wait(t, "terminal replay and replay_done delivered", func() (bool, string) {
			events = log.snapshot(id)
			exit, done := false, false
			for _, e := range events {
				exit = exit || e.Op == "exit"
				done = done || e.Op == "replay_done"
			}
			return exit && done, fmt.Sprint(events)
		})
		advisory, output, replayDone, exit := -1, -1, -1, -1
		count := 0
		for i, e := range events {
			switch e.Op {
			case "cpu_advisory":
				advisory = i
				count++
				if e.CPUAdvisory == nil || *e.CPUAdvisory != want {
					t.Fatalf("replayed advisory=%+v", e)
				}
			case "output":
				if output < 0 {
					output = i
				}
			case "replay_done":
				replayDone = i
			case "exit":
				exit = i
				if e.CPUAdvisory == nil || *e.CPUAdvisory != want {
					t.Fatalf("exit lost advisory: %+v", e)
				}
			}
		}
		if count != 1 || advisory < 0 || (output >= 0 && (advisory > output || output > exit)) || exit < advisory || replayDone < exit {
			t.Fatalf("replay order: %+v", events)
		}
		if round == 0 {
			// Exit is a causal boundary: the completed stream cannot add more output.
			log.mu.Lock()
			log.events[id] = nil
			log.mu.Unlock()
			if _, err := fresh.Replay(testContext(t), id, attached.Status.AttachmentEpoch, 1); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestCPUMonitorServiceLiveStatusAndReplay(t *testing.T) {
	for _, demoted := range []bool{true, false} {
		t.Run(fmt.Sprint("demoted=", demoted), func(t *testing.T) {
			s, c, p, clock, spec, log := cpuFixture(t, true)
			p.demoted = demoted // No CPU resource access is possible before the first fake tick.
			if _, err := p.outWriter.Write([]byte("before-trip\n")); err != nil {
				t.Fatal(err)
			}
			p.setCPU(20*time.Second, 30*time.Second, nil)
			cpuTick(t, s, spec.ChildID, clock, time.Second)
			want := cpubudget.Advisory{CPUTime: 20 * time.Second, Demoted: demoted}
			wstestutil.Wait(t, "live CPU event", func() (bool, string) {
				for _, ev := range log.snapshot(spec.ChildID) {
					if ev.Op == "cpu_advisory" {
						return ev.CPUAdvisory != nil && *ev.CPUAdvisory == want, fmt.Sprint(ev)
					}
				}
				return false, "awaiting advisory"
			})
			st, err := c.Status(testContext(t), spec.ChildID)
			if err != nil || st.State != "running" || st.CPUAdvisory == nil || *st.CPUAdvisory != want {
				t.Fatalf("live status=%+v err=%v", st, err)
			}
			// Mutating a status copy must not mutate the immutable holder latch.
			st.CPUAdvisory.CPUTime = 0
			clock.Advance(time.Hour)
			p.finish()
			terminal := waitState(t, s, spec.ChildID, "exited")
			if terminal.CPUAdvisory == nil || *terminal.CPUAdvisory != want {
				t.Fatalf("terminal=%+v", terminal)
			}
			events := log.waitExit(t, spec.ChildID)
			count := 0
			for _, ev := range events {
				if ev.Op == "cpu_advisory" {
					count++
				}
				if ev.Op == "exit" && (ev.CPUAdvisory == nil || *ev.CPUAdvisory != want) {
					t.Fatalf("exit=%+v", ev)
				}
			}
			p.cpuMu.Lock()
			resources, samples, demotions := p.resources, p.samples, p.demotions
			p.cpuMu.Unlock()
			if count != 1 || resources != 1 || samples != 1 || demotions != 1 {
				t.Fatalf("events=%d resources=%d samples=%d demotions=%d", count, resources, samples, demotions)
			}
			cpuAssertReplay(t, s, spec.ChildID, want)
		})
	}
}

func TestCPUMonitorServiceFinalAccounting(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		tick                     bool
		wall, group, final, want time.Duration
		trip                     bool
	}{
		{"short burst", false, 0, 0, 20 * time.Second, 20 * time.Second, true},
		{"short below", false, 0, 0, 20*time.Second - time.Nanosecond, 0, false},
		{"final rolling", true, 10 * time.Second, 14 * time.Second, 15 * time.Second, 15 * time.Second, true},
		{"final rolling below", true, 10 * time.Second, 14 * time.Second, 15*time.Second - time.Nanosecond, 0, false},
		{"absolute overlap", true, time.Second, 12 * time.Second, 12 * time.Second, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, p, clock, spec, log := cpuFixture(t, true)
			p.setCPU(tc.group, tc.final, nil)
			if tc.tick {
				cpuTick(t, s, spec.ChildID, clock, tc.wall)
			}
			p.finish()
			st := waitState(t, s, spec.ChildID, "exited")
			if (st.CPUAdvisory != nil) != tc.trip {
				t.Fatalf("advisory=%+v", st.CPUAdvisory)
			}
			if tc.trip && (st.CPUAdvisory.Demoted || st.CPUAdvisory.CPUTime != tc.want) {
				t.Fatalf("final=%+v", st.CPUAdvisory)
			}
			for _, ev := range log.waitExit(t, spec.ChildID) {
				if ev.Op == "exit" && ((ev.CPUAdvisory != nil) != tc.trip || tc.trip && *ev.CPUAdvisory != *st.CPUAdvisory) {
					t.Fatalf("atomic exit=%+v", ev)
				}
			}
			p.cpuMu.Lock()
			demotions, resources, finals := p.demotions, p.resources, p.finals
			p.cpuMu.Unlock()
			if demotions != 0 || finals != 1 || !tc.tick && resources != 0 {
				t.Fatalf("demotions=%d resources=%d finals=%d", demotions, resources, finals)
			}
			if tc.trip {
				cpuAssertReplay(t, s, spec.ChildID, *st.CPUAdvisory)
			}
		})
	}
}

func TestCPUMonitorServiceSamplingFailures(t *testing.T) {
	s, _, p, clock, spec, _ := cpuFixture(t, true)
	for i, err := range []error{cpubudget.ErrAccountingUnavailable, nil, cpubudget.ErrTreeGone, cpubudget.ErrAccountingUnavailable, cpubudget.ErrAccountingUnavailable} {
		p.setCPU(time.Duration(i)*time.Second, 20*time.Second, err)
		if i < 4 {
			cpuTick(t, s, spec.ChildID, clock, time.Second)
		} else {
			clock.Advance(time.Second)
		}
	}
	wstestutil.Wait(t, "third consecutive sampling failure consumed", func() (bool, string) {
		p.cpuMu.Lock()
		defer p.cpuMu.Unlock()
		return p.samples == 5, fmt.Sprint(p.samples)
	})
	clock.Advance(time.Hour)
	p.finish()
	st := waitState(t, s, spec.ChildID, "exited")
	p.cpuMu.Lock()
	samples, demotions := p.samples, p.demotions
	p.cpuMu.Unlock()
	if samples != 6 || demotions != 0 || st.CPUAdvisory == nil || st.CPUAdvisory.Demoted || st.CPUAdvisory.CPUTime != 20*time.Second {
		t.Fatalf("samples=%d demotions=%d status=%+v", samples, demotions, st)
	}
}

func TestCPUMonitorVirtualProcessExcluded(t *testing.T) {
	s := testService(t, Options{Clock: newClock()})
	p := newProcess()
	defer p.finish()
	if m := s.startCPUMonitor(&child{}, p, true); m != nil {
		m.finish()
		t.Fatal("process without private CPU resources was monitored")
	}
}

func TestCPUMonitorServiceDisabledAndUnavailable(t *testing.T) {
	for _, tc := range []struct {
		name    string
		enabled bool
		final   time.Duration
		trip    bool
	}{{"disabled", false, 40 * time.Second, false}, {"unavailable", true, 0, false}, {"unavailable final fallback", true, 20 * time.Second, true}} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, p, clock, spec, _ := cpuFixture(t, tc.enabled)
			p.nilSampler = true
			p.setCPU(40*time.Second, tc.final, nil)
			clock.Advance(time.Second)
			if tc.enabled {
				wstestutil.Wait(t, "unavailable resources attempted", func() (bool, string) {
					p.cpuMu.Lock()
					defer p.cpuMu.Unlock()
					return p.resources == 1, fmt.Sprint(p.resources)
				})
			}
			p.finish()
			st := waitState(t, s, spec.ChildID, "exited")
			p.cpuMu.Lock()
			demotions, samples, finals := p.demotions, p.samples, p.finals
			p.cpuMu.Unlock()
			if (st.CPUAdvisory != nil) != tc.trip || demotions != 0 || samples != 0 || !tc.enabled && finals != 0 {
				t.Fatalf("status=%+v demotions=%d samples=%d finals=%d", st, demotions, samples, finals)
			}
			if tc.trip && (st.CPUAdvisory.CPUTime != tc.final || st.CPUAdvisory.Demoted) {
				t.Fatalf("fallback=%+v", st.CPUAdvisory)
			}
		})
	}
}

func TestCPUMonitorServiceRollingThreshold(t *testing.T) {
	for _, trip := range []bool{false, true} {
		t.Run(fmt.Sprint(trip), func(t *testing.T) {
			s, _, p, clock, spec, _ := cpuFixture(t, true)
			cpu := 15 * time.Second
			if !trip {
				cpu--
			}
			p.setCPU(cpu, cpu, nil)
			cpuTick(t, s, spec.ChildID, clock, 10*time.Second)
			st, err := s.status(spec.ChildID)
			if err != nil || (st.CPUAdvisory != nil) != trip {
				t.Fatalf("rolling status=%+v err=%v", st, err)
			}
			if trip && (!st.CPUAdvisory.Demoted || st.CPUAdvisory.CPUTime != cpu) {
				t.Fatalf("rolling=%+v", st.CPUAdvisory)
			}
			p.finish()
			waitState(t, s, spec.ChildID, "exited")
		})
	}
}

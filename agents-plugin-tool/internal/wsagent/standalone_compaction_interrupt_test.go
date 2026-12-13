package wsagent

import "testing"

func TestStandaloneCompactionCancellation(t *testing.T) {
	for _, control := range []string{"interrupt", "cancelTurn"} {
		for _, phase := range []string{"command", "running"} {
			t.Run(control+"/"+phase, func(t *testing.T) {
				h := newHarness(t, map[string]string{"chat": chatProfile})
				id := h.create("chat").ID
				if _, err := h.runner.Send(id, "one"); err != nil {
					t.Fatal(err)
				}
				p := h.backend.waitProc(t, 0)
				p.nextSent(t)
				p.reply("done")
				eventually(t, "idle before standalone compaction", func() bool { return h.state(id).Status == StatusIdle })
				c := h.runner.conv(id)
				c.do(func() {
					c.compactCommand = phase == "command"
					c.compacting = phase == "running"
					c.compactResume = true
					c.compactResumeInternal = true
					c.compactTurnRotations = 2
					c.compactUsageFresh = true
					c.compactTokens = 1e9
					c.publishCompaction(false)
				})
				if st := h.state(id); !st.Compacting || AgentStatus(st) != AgentRunning {
					t.Fatalf("standalone compaction must project running: %+v", st)
				}
				if meta, ok := h.runner.SessionMeta(id); !ok || !meta.Active {
					t.Fatalf("standalone compaction must project active: %+v, %v", meta, ok)
				}
				if control == "interrupt" {
					if _, _, err := h.runner.Interrupt(id); err != nil {
						t.Fatal(err)
					}
				} else {
					c.do(func() {
						cancelled, err := c.cancelTurn()
						if !cancelled || err != nil {
							t.Errorf("cancelTurn = %v, %v", cancelled, err)
						}
					})
				}
				c.do(func() {
					if c.proc != nil || c.turn || c.compacting || c.compactCommand || c.compactResume || c.compactResumeInternal || c.compactPending != nil || c.cmpActive {
						t.Errorf("standalone compaction or continuation survived cancellation")
					}
					if c.compactUsageFresh || c.aboveCompactHard() || c.compactIdle() {
						t.Error("cancelled compaction can restage at idle")
					}
					if c.compactTurnRotations != 2 {
						t.Errorf("cancellation reset rotation budget: %d", c.compactTurnRotations)
					}
				})
				p.mu.Lock()
				closed := p.closed
				p.mu.Unlock()
				if !closed {
					t.Fatal("standalone compaction process survived cancellation")
				}
				if st := h.state(id); st.Compacting || AgentStatus(st) == AgentRunning {
					t.Fatalf("cancelled compaction remains active: %+v", st)
				}
			})
		}
	}
}

func TestAgentStatusCompactionProjection(t *testing.T) {
	for _, status := range []string{StatusIdle, StatusRunning, ""} {
		if got := AgentStatus(State{Status: status, Compacting: true}); got != AgentRunning {
			t.Errorf("status %s with compaction = %s", status, got)
		}
	}
	for _, status := range []string{StatusClosed, StatusHandedOff} {
		if got := AgentStatus(State{Status: status, Compacting: true}); got != AgentClosed {
			t.Errorf("ended status %s with compaction = %s", status, got)
		}
	}
}

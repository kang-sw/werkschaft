package wsagent

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsinbox"
)

func TestCompactionAnswersNextTurn(t *testing.T) {
	t.Parallel()
	for _, resume := range []bool{false, true} {
		for _, when := range []string{"before-idle", "during-compact", "before-dispatch", "requeued"} {
			for _, structured := range []bool{false, true} {
				t.Run(fmt.Sprintf("%t/%s/%t", resume, when, structured), func(t *testing.T) {
					h := compactionHarness(t)
					resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
					if err := resolver.Set(wsconfig.ItemCompactionLeadMode+"."+BackendClaude, wsconfig.CompactionModeNative, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
						t.Fatal(err)
					}
					NotifyCompactionConfigChanged()
					id, holder := h.runLead("one")
					c := h.runner.conv(id)
					answer := "<wb:answers>literal answer</wb:answers>"
					entry := wsinbox.Entry{Parts: []string{answer}}
					if structured {
						entry = wsinbox.Entry{Chips: []wsinbox.Chip{{ID: "01", Answer: "chosen"}}}
						answer = "<wb:answers>\n01=chosen\n</wb:answers>"
					}
					send := func() {
						c.do(func() {
							if when == "requeued" {
								c.update(func(r *Record) { r.Queued = append(r.Queued, QueuedInput{Text: answer}) })
							} else {
								sendEntry := wsinbox.Send
								if structured {
									sendEntry = wsinbox.SendJournaled
								}
								if _, _, err := sendEntry(c.inbox, entry, h.opts.Now()); err != nil {
									t.Error(err)
								}
							}
						})
					}
					out := h.runner.Compact(h.record(id).WSKey, "", &resume)
					if out.Status != "queued" {
						t.Fatal(out)
					}
					if when == "before-idle" || when == "requeued" {
						send()
					}
					h.holders.out(holder, turnLines("sess-1", "u1", "first")...)
					eventually(t, "compact started", func() bool { v := h.userInputs(holder); return len(v) == 2 && v[1] == "/compact" })
					if when == "before-dispatch" {
						h.holders.out(holder, `{"type":"system","subtype":"status","status":"compacting"}`)
						h.sync(id, holder)
					}
					if when == "during-compact" || when == "before-dispatch" {
						send()
					}
					compactBoundary(h, id, holder)
					eventually(t, "restore dispatched", func() bool { return len(h.userInputs(holder)) >= 3 })
					v := h.userInputs(holder)
					if resume {
						if strings.Contains(v[2], answer) {
							t.Fatal("answer consumed by restore")
						}
						h.holders.out(holder, turnLines("sess-1", "u2", "restored")...)
						eventually(t, "answer next turn", func() bool { return len(h.userInputs(holder)) >= 4 })
					}
					v = h.userInputs(holder)
					count := 0
					for _, text := range v {
						count += strings.Count(text, answer)
					}
					if count != 1 {
						t.Fatalf("answer count %d: %q", count, v)
					}
				})
			}
		}
	}
}

type refusedAnswerSteer struct{ Process }

func (p refusedAnswerSteer) Steer(string) error { return errors.New("answer steer refused") }

func TestFailedAnswerSteerRemainsQueued(t *testing.T) {
	t.Parallel()
	h := compactionHarness(t)
	id, _ := h.runLead("one")
	c := h.runner.conv(id)
	c.do(func() {
		c.proc = refusedAnswerSteer{c.proc}
		entry := wsinbox.Entry{Steer: true, Parts: []string{"<wb:answers>retained</wb:answers>"}}
		if _, _, err := wsinbox.Send(c.inbox, entry, h.opts.Now()); err != nil {
			t.Error(err)
			return
		}
		c.steer()
		state := h.runner.QueuedInboxState(id)
		if !state.HasQueued || len(state.IDs) != 1 {
			t.Errorf("failed steer queue: %+v", state)
		}
	})
}

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// seedStaleTopics writes five open topics s1..s5 that changed long enough ago
// for a write to raise the stale-topic nudge.
func seedStaleTopics(t *testing.T, s *Server, root, key string) {
	t.Helper()
	var commands strings.Builder
	for _, name := range []string{"s1", "s2", "s3", "s4", "s5"} {
		commands.WriteString(`<wb:topic name="` + name + `"><wb:log>old</wb:log></wb:topic>`)
	}
	seedBoardAt(t, s, root, key, commands.String(), time.Now().Add(-3*time.Hour))
}

func seedBoardAt(t *testing.T, s *Server, root, key, commands string, now time.Time) {
	t.Helper()
	err := s.sessions.boards.use(root, key, &wswhiteboard.State{}, true, func(slot *whiteboardSlot) error {
		return slot.board.Update(func(state *wswhiteboard.State) error {
			if _, problems := wswhiteboard.Apply(state, commands, wswhiteboard.Env{Now: now}); len(problems) > 0 {
				return errors.New(strings.Join(problems, "; "))
			}
			return nil
		})
	})
	if err != nil {
		t.Fatal(err)
	}
}

func staleNudgeRevision(t *testing.T, s *Server, key string) string {
	t.Helper()
	rec, err := s.sessions.readWhiteboard(key)
	if err != nil {
		t.Fatal(err)
	}
	return rec.Whiteboard.StaleNudgeRevision
}

// infoLineNaming returns the first info: line of a text result naming every
// one of names, or "".
func infoLineNaming(text string, names ...string) string {
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "info: ") && !slices.ContainsFunc(names, func(name string) bool { return !strings.Contains(line, name) }) {
			return line
		}
	}
	return ""
}

func TestWhiteboardExecuteCompletionCarriesStaleNudge(t *testing.T) {
	f := newExecuteFixture(t)
	seedStaleTopics(t, f.server, f.root, f.key)
	call := f.execute(t, context.Background(), executeArgs())
	w := f.worker(t, call)
	// Two writes move the board revision twice and raise the same line twice.
	for _, text := range []string{"first", "second"} {
		got := mcpResearchText(t, w.update("plan", `<wb:topic name="s1"><wb:log>`+text+`</wb:log></wb:topic>`), false)
		if line := infoLineNaming(got, "s2, s3"); line != "" {
			t.Fatalf("executor result carries the lead nudge: %q", line)
		}
	}
	// The restart checkpoint recorded with the commit already carries it.
	rec, ok := f.owner.RecordByReplyID(w.id)
	if !ok {
		t.Fatal("no executor record")
	}
	var checkpoint boardExecuteResult
	if err := json.Unmarshal([]byte(rec.BoardSidecarInterruption), &checkpoint); err != nil {
		t.Fatalf("checkpoint %q: %v", rec.BoardSidecarInterruption, err)
	}
	w.proc.reply("done")
	res := executeResult(t, call.await(t), false)
	if len(res.Info) != 1 || !strings.Contains(res.Info[0], "s2, s3, s4, s5") {
		t.Fatalf("completion info = %q, want the stale line once", res.Info)
	}
	if !slices.Equal(checkpoint.Info, res.Info) {
		t.Fatalf("checkpoint info = %q, want %q", checkpoint.Info, res.Info)
	}
	f.checkDelivery(t, w, 0)
}

func TestWhiteboardExecuteCompletionCarriesTransitionNudge(t *testing.T) {
	f := newExecuteFixture(t)
	seedBoardAt(t, f.server, f.root, f.key, `<wb:topic name="ship"><wb:log>x</wb:log><wb:state value="implementing" owner="executor" eta_minutes="1"/></wb:topic>`, time.Now())
	args := executeArgs()
	args["format"] = "text"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	call := f.execute(t, ctx, args)
	w := f.worker(t, call)
	got := mcpResearchText(t, w.update("plan", `<wb:topic name="ship"><wb:state value="awaiting-confirmation"/></wb:topic>`), false)
	if line := infoLineNaming(got, "ship", "awaiting-confirmation"); line != "" {
		t.Fatalf("executor result carries the lead nudge: %q", line)
	}
	// A cancelled wait reports through the same completion builder.
	cancel()
	report := mcpResearchText(t, call.await(t), true)
	if infoLineNaming(report, "ship", "awaiting-confirmation") == "" {
		t.Fatalf("cancelled report lacks the transition nudge:\n%s", report)
	}
	wstestutil.WaitSignal(t, "runner interrupts cancelled turn", w.proc.interrupted)
	w.interrupt()
	f.checkDelivery(t, w, 0)
}

// lateFailHost reports a spawn as failed after its executor was admitted and
// started, once the test allows it.
type lateFailHost struct {
	*executeHost
	fail <-chan struct{}
}

func (h lateFailHost) AgentSpawnPlaybook(c wsagent.AgentCaller, req wsagent.AgentPlaybookSpawnRequest, render wsagent.AgentPlaybookRenderer) (wsagent.AgentSpawnResult, error) {
	if res, err := h.executeHost.AgentSpawnPlaybook(c, req, render); err != nil {
		return res, err
	}
	<-h.fail
	return wsagent.AgentSpawnResult{}, errors.New("fixture creation failed after admission")
}

// An executor whose dispatch fails can already have committed, and no
// completion follows: the failure report is the lead's only copy of the notice.
func TestWhiteboardExecuteFailedAdmissionCarriesStaleNudge(t *testing.T) {
	f := newExecuteFixture(t)
	seedStaleTopics(t, f.server, f.root, f.key)
	fail := make(chan struct{})
	release := sync.OnceFunc(func() { close(fail) })
	t.Cleanup(release)
	f.server.agents = lateFailHost{f.owner, fail}
	call := f.execute(t, context.Background(), executeArgs())
	w := f.worker(t, call)
	mcpResearchText(t, w.update("plan", `<wb:topic name="s1"><wb:log>early</wb:log></wb:topic>`), false)
	release()
	got := executeResult(t, call.await(t), true)
	if got.Status != "failed" || !strings.Contains(got.Error, "after admission") {
		t.Fatalf("dispatch did not fail after admission: %+v", got)
	}
	if len(got.Info) != 1 || !strings.Contains(got.Info[0], "s2, s3, s4, s5") {
		t.Fatalf("failure info = %q, want the stale line once", got.Info)
	}
}

func TestWhiteboardSubleadWriteKeepsStaleNudgeForLead(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	seedStaleTopics(t, f.s, f.root, f.key)
	sub := mintSublead(t, f.s, f.root, f.key, "ticket-runner")
	resp := f.call(t, "whiteboard.update", map[string]any{"session_key": sub, "commands": `<wb:topic name="s1"><wb:log>status</wb:log></wb:topic>`})
	if isToolError(resp) {
		t.Fatalf("sub-lead write: %s", toolText(t, resp))
	}
	if revision := staleNudgeRevision(t, f.s, f.key); revision != "" {
		t.Fatalf("sub-lead write consumed the stale nudge at %q", revision)
	}
	out := f.update(t, `<wb:topic name="s2"><wb:log>lead</wb:log></wb:topic>`)
	if infoLineNaming(out, "s3, s4, s5") == "" {
		t.Fatalf("lead write lost the stale nudge:\n%s", out)
	}
	if staleNudgeRevision(t, f.s, f.key) == "" {
		t.Fatal("delivered stale nudge left no receipt")
	}
}

func TestWhiteboardRoutedExecutionConsumesNoNudge(t *testing.T) {
	f := newBoardRouteFixture(t, "sidecar-pre")
	seedStaleTopics(t, f.server, f.root, f.key)
	w, _ := f.route(t, wsinbox.Entry{Parts: []string{"Record the decision."}, WhiteboardFirst: true})
	mcpResearchText(t, w.apply(`<wb:topic name="s1"><wb:log>routed</wb:log></wb:topic>`), false)
	if revision := staleNudgeRevision(t, f.server, f.key); revision != "" {
		t.Fatalf("routed execution consumed the stale nudge at %q", revision)
	}
	w.proc.reply("done")
	f.settledCard(t, w)
}

// No direct lead write can fail after its commit through the public path, so
// the result builder is exercised itself.
func TestWhiteboardCommittedErrorResultInfo(t *testing.T) {
	out := wswhiteboard.Outcome{Accepted: 1, Info: "notice-marker"}
	if got := whiteboardCommittedErrorResult(out, true); infoLineNaming(got, "notice-marker") == "" {
		t.Fatalf("direct lead result lacks the info line: %q", got)
	}
	if got := whiteboardCommittedErrorResult(out, false); strings.Contains(got, "notice-marker") {
		t.Fatalf("sub-lead result carries info: %q", got)
	}
}

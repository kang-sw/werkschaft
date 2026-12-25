package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
)

const whiteboardExploreAsyncNote = "The report arrives as a message. Do not call sleep or poll; end your turn immediately so the daemon puts this session to sleep and wakes it when the report arrives."

// Hosted workers receive the shared runner as a record reader. Use this
// narrow extension only for a verified executor, never for agent.* calls.
type boardExplorerSpawner interface {
	AgentSpawnPlaybook(wsagent.AgentCaller, wsagent.AgentPlaybookSpawnRequest, wsagent.AgentPlaybookRenderer) (wsagent.AgentSpawnResult, error)
}

type boardSidecarExplorerRunner interface {
	boardExplorerSpawner
	BoardSidecarExplorerCaller(boardKey, childKey string) (wsagent.AgentCaller, error)
}

func (s *Server) sidecarExplorerRunner() boardSidecarExplorerRunner {
	runner, _ := s.agentRecordReader().(boardSidecarExplorerRunner)
	return runner
}

type whiteboardExploreResult struct {
	Status  string `json:"status"`
	AgentID string `json:"agent_id"`
	Report  string `json:"report,omitempty"`
	Note    string `json:"note,omitempty"`
	Error   string `json:"error,omitempty"`
}

func (s *Server) handleWhiteboardExplore(ctx context.Context, id json.RawMessage, args map[string]any) response {
	fail := func(err error) response {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", whiteboardExploreTool, err))
	}
	key, err := s.requireLeadSessionKey(whiteboardExploreTool, args)
	if err != nil {
		return fail(err)
	}
	entry, found := s.lookupSession(key)
	var runner boardExplorerSpawner
	var caller wsagent.AgentCaller
	boardKey := key
	switch {
	case found && entry.isTopLevelLead():
		if s.agents == nil || s.workerForwards() {
			return fail(fmt.Errorf("requires the daemon's in-process agent runner"))
		}
		runner = s.agents
		caller = wsagent.LeadCaller(s.mailboxReplyID(key), entry.root, s.playbookHarness(), s.sessionConfigOptions(key))
		caller.VerifiedBackend = s.agentAdmissionBackend()
		caller.PolicyKey = key
		caller = s.withParentWorkflowMode(caller)
	default:
		sidecar, ok := s.boardSidecarFor(key, entry)
		host := s.sidecarExplorerRunner()
		if !ok || !s.boardSidecarCaller(key) || host == nil {
			return fail(fmt.Errorf("requires a top-level lead or its whiteboard executor"))
		}
		boardKey = sidecar.boardKey
		runner = host
		// A nested explore is a board read observed on the executor's
		// behalf, so an explore-then-no-change turn stays a legitimate noop.
		s.noteBoardExecutorCall(sidecar, boardExecutorRead)
		caller, err = host.BoardSidecarExplorerCaller(boardKey, key)
		if err != nil {
			return fail(err)
		}
	}
	prompt, err := stringArg(whiteboardExploreTool, "prompt", args)
	if err != nil {
		return fail(err)
	}
	if strings.TrimSpace(prompt) == "" {
		return fail(fmt.Errorf("prompt must not be blank"))
	}
	topic := ""
	if raw, ok := args["topic"]; ok {
		var valid bool
		topic, valid = raw.(string)
		if !valid {
			return fail(fmt.Errorf("topic must be a string"))
		}
	}
	waitSec, err := exactIntegerArgument(args, "wait_sec", 30)
	if err != nil {
		return fail(err)
	}
	if waitSec < 0 || waitSec > 60 {
		return fail(fmt.Errorf("wait_sec must be an integer in 0..60"))
	}
	async := waitSec == 0
	if raw, ok := args["async"]; ok {
		value, valid := raw.(bool)
		if !valid {
			return fail(fmt.Errorf("async must be a boolean"))
		}
		async = async || value
	}
	if raw, ok := args["format"]; ok {
		value, valid := raw.(string)
		if !valid || value != "" && value != "json" {
			return fail(fmt.Errorf("format must be empty or json"))
		}
	}
	if strings.TrimSpace(topic) != "" {
		prompt += "\n\nTopic hint: " + topic
	}
	waitCtx, cancel := mergeDone(ctx, s.drainContext())
	defer cancel()
	if err := waitCtx.Err(); err != nil {
		return fail(err)
	}
	owned := wsagent.NewOwnedTurn(async)
	// Bind is synchronous with admission, before the child key is handed out.
	// Latch cancellation there on a marker failure, including before the runner
	// binds its close hook, so even an immediate settle cannot send a report.
	var bindErr error
	render := func(caller wsagent.AgentCaller, ref wsagent.AgentPlaybookRef, resolve func(string) (string, error)) (wsagent.AgentPlaybook, error) {
		inner, err := s.renderInlinePlaybook(caller, ref, resolve, whiteboardExplorePlaybook)
		if err != nil {
			return wsagent.AgentPlaybook{}, err
		}
		bind := inner.Bind
		inner.Bind = func(childKey string) string {
			if err := s.sessions.writeBoardExplorerMarker(childKey, boardKey); err != nil {
				bindErr = err
				owned.Cancel()
				return ""
			}
			return wsagent.PlaybookBoardExplorerMarker + "\n" + bind(childKey)
		}
		return inner, nil
	}
	spawn, err := runner.AgentSpawnPlaybook(caller, wsagent.AgentPlaybookSpawnRequest{
		Playbook: whiteboardExplorePlaybook, Prompt: prompt, Authority: "read-only",
		Label: whiteboardExplorePlaybook, Owned: owned,
	}, render)
	if bindErr != nil {
		owned.Cancel()
		return fail(fmt.Errorf("write board explorer marker: %w", bindErr))
	}
	if err != nil {
		owned.Cancel()
		return fail(err)
	}
	cancelled := func() response {
		owned.Cancel()
		return fail(waitCtx.Err())
	}
	if waitCtx.Err() != nil {
		return cancelled()
	}
	result := whiteboardExploreResult{Status: "async", AgentID: spawn.Address, Note: whiteboardExploreAsyncNote}
	completed := func(turn wsagent.TurnResult) response {
		if waitCtx.Err() != nil {
			return cancelled()
		}
		result.Status, result.Note = "completed", ""
		result.Report = turn.Message
		if turn.Status == wsagent.TurnFailed || turn.Status == wsagent.TurnInterrupted {
			result.Status, result.Report, result.Error = "failed", "", turn.Error
			if result.Error == "" {
				result.Error = turn.Status
			}
		}
		return whiteboardExploreResponse(id, args, result)
	}
	if async {
		return whiteboardExploreResponse(id, args, result)
	}
	timer := s.whiteboardExploreTimer
	if timer == nil {
		timer = func(d time.Duration) (<-chan time.Time, func()) {
			t := time.NewTimer(d)
			return t.C, func() { t.Stop() }
		}
	}
	expired, stop := timer(time.Duration(waitSec) * time.Second)
	defer stop()
	select {
	case turn := <-owned.Done():
		return completed(turn)
	case <-expired:
		if waitCtx.Err() != nil {
			return cancelled()
		}
		if !owned.Detach() {
			return completed(<-owned.Done())
		}
		return whiteboardExploreResponse(id, args, result)
	case <-waitCtx.Done():
		return cancelled()
	}
}

func whiteboardExploreResponse(id json.RawMessage, args map[string]any, result whiteboardExploreResult) response {
	if wantsJSON(args) {
		// The report/error member is required even when the settled text is empty.
		out := map[string]any{"status": result.Status, "agent_id": result.AgentID}
		switch result.Status {
		case "completed":
			out["report"] = result.Report
		case "failed":
			out["error"] = result.Error
		default:
			out["note"] = result.Note
		}
		return toolJSONResponse(id, out, nil)
	}
	text := fmt.Sprintf("status: %s\nagent_id: %s", result.Status, result.AgentID)
	switch result.Status {
	case "completed":
		text += "\n\n" + result.Report
	case "failed":
		text += "\nerror: " + result.Error
	default:
		text += "\n" + result.Note
	}
	return toolTextResponse(id, text, nil)
}

package werk

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
)

// runCalls runs one response's tool calls and appends each result as it
// finishes. Consecutive read-only calls run together; any other call runs
// alone. A call the interrupt cut off is answered as interrupted.
func (a *Agent) runCalls(ctx, host context.Context, turn int, response string, calls []functionCall) bool {
	a.mu.Lock()
	tools := a.tools
	a.mu.Unlock()
	answered := map[string]bool{}
	var panicked atomic.Bool
	i := 0
	for i < len(calls) && ctx.Err() == nil && !panicked.Load() {
		j := i
		if a.readOnlyCall(tools, calls[i]) {
			for j < len(calls) && a.readOnlyCall(tools, calls[j]) {
				j++
			}
		} else {
			j = i + 1
		}
		var wg sync.WaitGroup
		for _, c := range calls[i:j] {
			wg.Add(1)
			go func(c functionCall) {
				defer wg.Done()
				if a.runCall(ctx, host, turn, response, tools, c) {
					panicked.Store(true)
				}
			}(c)
			answered[c.CallID] = true
		}
		wg.Wait()
		i = j
	}
	if host != nil && host.Err() != nil {
		return panicked.Load()
	}
	// Whatever did not run (the turn was interrupted) is answered, so the
	// transcript has a result for every call.
	for _, c := range calls {
		if !answered[c.CallID] {
			a.out.line(Line{T: LineToolStart, Turn: turn, Response: response, Call: c.CallID, Name: c.Name, Args: clip(c.Arguments, ToolArgsLineBytes)})
			a.append(functionOutputItem(c.CallID, interruptedOutput))
			a.out.line(Line{T: LineToolEnd, Turn: turn, Call: c.CallID, Name: c.Name, Output: interruptedOutput, Failed: true})
		}
	}
	return panicked.Load()
}

func (a *Agent) readOnlyCall(tools map[string]toolEntry, c functionCall) bool {
	e, ok := tools[c.Name]
	return ok && e.readOnly
}

func clip(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}

// runCall runs one call: start line, the tool, the result into the
// transcript, end line.
func (a *Agent) runCall(ctx, host context.Context, turn int, response string, tools map[string]toolEntry, c functionCall) bool {
	a.out.line(Line{T: LineToolStart, Turn: turn, Response: response, Call: c.CallID, Name: c.Name, Args: clip(c.Arguments, ToolArgsLineBytes), Truncated: len(c.Arguments) > ToolArgsLineBytes})
	output, failed, panicked := a.invokeSafely(ctx, tools, c)
	if host != nil && host.Err() != nil {
		return panicked
	}
	shown, cut := TruncateOutput(output.Text, ToolOutputBytes)
	shown = a.appendToolResult(c.CallID, shown, output.Images)
	a.out.line(Line{T: LineToolEnd, Turn: turn, Call: c.CallID, Name: c.Name, Output: shown, Truncated: cut, Failed: failed})
	return panicked
}

func (a *Agent) invokeSafely(ctx context.Context, tools map[string]toolEntry, c functionCall) (output CallResult, failed, panicked bool) {
	defer func() {
		if recover() != nil {
			output, failed, panicked = CallResult{Text: "Error: the tool failed unexpectedly; its outcome may be unknown."}, true, true
		}
	}()
	if a.readOnlyCall(tools, c) {
		output, failed = a.invoke(ctx, tools, c)
	} else {
		output, failed = a.invokeMutating(ctx, tools, c)
	}
	return output, failed, false
}

// invokeMutating runs a call that may change something, after the log holds
// its function_call line (and everything before it): a worker killed mid-call
// then resumes with the call on record and answers it as interrupted, never
// running it again. It fails closed: when the log has failed, the intent
// cannot be made durable and the call is not run; when the turn was
// interrupted while the call waited for the log, it is not run either.
func (a *Agent) invokeMutating(ctx context.Context, tools map[string]toolEntry, c functionCall) (CallResult, bool) {
	if err := a.log.Flush(); err != nil {
		return CallResult{Text: "Error: this call was not run: the conversation log could not be written (" + err.Error() + "), so the call could not be recorded before it ran. Nothing was changed. Tell the user the session's log is failing."}, true
	}
	if ctx.Err() != nil {
		return CallResult{Text: interruptedOutput}, true
	}
	return a.invoke(ctx, tools, c)
}

// invoke runs the tool a call names and returns its text and transient images.
func (a *Agent) invoke(ctx context.Context, tools map[string]toolEntry, c functionCall) (CallResult, bool) {
	if a.Authority() == AuthorityReadOnly && ((a.cfg.Lead && launchesProcess(c.Name)) || (!a.cfg.Lead && c.Name == ModelToolName("exec.spawn"))) {
		return CallResult{Text: execLaunchRefusal}, true
	}
	e, ok := tools[c.Name]
	if !ok {
		return CallResult{Text: unknownToolError(tools, c)}, true
	}
	args := json.RawMessage(c.Arguments)
	if strings.TrimSpace(c.Arguments) == "" {
		args = json.RawMessage("{}")
	}
	if !json.Valid(args) {
		return CallResult{Text: "Error: the tool arguments are not valid JSON"}, true
	}
	if c.Name == loadSkillTool && e.ws == "" {
		text, failed := a.loadSkill(args)
		return CallResult{Text: text}, failed
	}
	correlated, hasCorrelation := a.cfg.WS.(correlatedWSTools)
	// The hosted launch resolves the program and working directory before
	// asking the loop for approval. Other effects are gated before dispatch.
	var explicit bool
	var err error
	if !hasCorrelation || canonicalExecLaunch(e.ws) == "" {
		explicit, err = a.permitMutation(ctx, c, approvalTool(e.ws), args, false)
		if err != nil {
			if ctx.Err() != nil {
				return CallResult{Text: interruptedOutput}, true
			}
			return CallResult{Text: "Error: " + err.Error()}, true
		}
	}
	var res CallResult
	if hasCorrelation {
		tool := canonicalFileTool(e.ws)
		if tool == "" {
			tool = canonicalExecLaunch(e.ws)
		}
		if e.ws == "do" {
			tool = "do"
		}
		if tool != "" {
			end, err := a.beginMutationCall(ctx, c.CallID, tool, args, c.reask, explicit)
			if err != nil {
				return CallResult{Text: "Error: " + err.Error()}, true
			}
			defer end()
		}
		res, err = correlated.CallCorrelated(ctx, e.ws, args, c.CallID)
	} else {
		res, err = a.cfg.WS.Call(ctx, e.ws, args)
	}
	switch {
	case err == nil:
		return res, res.IsError
	case ctx.Err() != nil:
		return CallResult{Text: interruptedOutput}, true
	case errors.Is(err, ErrDeliveryUnknown):
		return CallResult{Text: "Error: the connection to ws failed while this call ran, so it may or may not have taken effect. It was not run again; check the current state before repeating it."}, true
	}
	return CallResult{Text: "Error: " + err.Error()}, true
}

// unknownToolError answers a native call to a tool that is not registered.
// When the call is a dotted ws.<name> and a do tool is registered, that name
// is catalog script syntax rather than a native tool, so the error names the
// do tool and steers the model to its code parameter. Any other miss keeps
// the bare error unchanged.
func unknownToolError(tools map[string]toolEntry, c functionCall) string {
	base := "Error: unknown tool " + c.Name
	if !strings.HasPrefix(c.Name, "ws.") {
		return base
	}
	if name, ok := doToolKey(tools); ok {
		return base + " — dotted ws.<name> names are catalog script syntax, not native tools; call them inside the " + name + " tool's code parameter instead."
	}
	return base
}

// doToolKey returns the model-facing key of the session's registered do tool.
// Hosts spell the do tool several ways (do, ws.do, ws/do, ws_do, mcp__ws__do),
// so both the key and the daemon-side name are recognized. Keys are scanned in
// sorted order so the answer never depends on Go map iteration order.
func doToolKey(tools map[string]toolEntry) (string, bool) {
	names := make([]string, 0, len(tools))
	for name := range tools {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		if isDoTool(name) || isDoTool(tools[name].ws) {
			return name, true
		}
	}
	return "", false
}

// isDoTool reports whether a ws-side or model-facing tool name spells the do
// tool. Separators are normalized and a leading namespace is stripped before
// the tool's own name is compared, so do, ws.do, ws/do, ws_do and mcp__ws__do
// all match.
func isDoTool(name string) bool {
	n := strings.NewReplacer(".", "_", "/", "_").Replace(name)
	for _, prefix := range []string{"mcp__ws__", "mcp_ws_", "ws__", "ws_"} {
		if rest, ok := strings.CutPrefix(n, prefix); ok {
			n = rest
			break
		}
	}
	return n == "do"
}

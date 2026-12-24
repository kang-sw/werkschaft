package werk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
)

type interactiveTurnKey struct{}

// InteractiveTurn reports whether a request is part of an operator-originated turn.
func InteractiveTurn(ctx context.Context) bool {
	interactive, _ := ctx.Value(interactiveTurnKey{}).(bool)
	return interactive
}

func (a *Agent) dropSteers() {
	a.mu.Lock()
	a.steers = nil
	a.mu.Unlock()
}

// takeSteers moves pending messages into the transcript before the request
// runs. A durable steer's receipt and user item share one committed record.
func (a *Agent) takeSteers(turnID string) error {
	a.mu.Lock()
	steers := a.steers
	a.steers = nil
	a.mu.Unlock()
	for _, steer := range steers {
		if turnID != "" {
			if err := a.commitSteer(turnID, steer); err != nil {
				return err
			}
			continue
		}
		a.append(userItem(steer.Text))
		a.mu.Lock()
		a.taken = append(a.taken, steer.Text)
		a.mu.Unlock()
		a.out.line(Line{T: LineUserTaken, Text: steer.Text})
	}
	return nil
}

func (a *Agent) hasSteers() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.steers) > 0
}

// runTurn runs one user turn to its end and reports it.
func (a *Agent) runTurn(ctx, host context.Context, text string) {
	a.mu.Lock()
	a.turn++
	turn := a.turn
	a.running, a.lastReply, a.lastReason, a.lastError, a.taken = true, "", "", "", nil
	a.mu.Unlock()
	var result durableEnd
	defer func() {
		if recover() != nil {
			result = durableEnd{Reason: ReasonError, Error: "the werk turn failed unexpectedly"}
		}
		a.endTurn(host, turn, result)
	}()
	a.out.line(Line{T: LineTurnStart, Turn: turn})
	a.out.line(Line{T: LineUser, Turn: turn, Text: text})
	a.append(userItem(text))
	result, _ = a.loop(ctx, nil, turn, "", a.newTurnSearchBudget(0))
}

func (a *Agent) endTurn(host context.Context, turn int, result durableEnd) {
	// Complete the log before publishing the turn end, including after an
	// interrupt. On a log failure the existing notice reports the cause.
	flushErr := a.log.Flush()
	a.mu.Lock()
	a.running, a.lastReason, a.lastError = false, result.Reason, result.Error
	a.mu.Unlock()
	a.out.line(Line{
		T:          LineTurnEnd,
		Turn:       turn,
		Reason:     result.Reason,
		Error:      result.Error,
		ErrorCode:  result.ErrorCode,
		ResetsAt:   result.ResetsAt,
		UsageLimit: result.UsageLimit,
		PlanPaused: result.PlanPaused,
	})
	if flushErr == nil {
		a.afterTurn(host, turn, "", result)
	}
}

// A hook cannot change the outcome of an already committed turn.
func (a *Agent) afterTurn(host context.Context, turn int, turnID string, result durableEnd) {
	if a.cfg.AfterTurn == nil {
		return
	}
	if host == nil {
		host = context.Background()
	}
	a.mu.Lock()
	n := len(a.transcript)
	a.mu.Unlock()
	defer func() { _ = recover() }()
	a.cfg.AfterTurn(host, TurnResult{Turn: turn, TurnID: turnID, Reason: result.Reason, Error: result.Error, TranscriptLen: n})
}

func classifyTurnError(err error) durableEnd {
	end := durableEnd{Reason: ReasonError, Error: err.Error()}
	var h *HTTPError
	var f *FailedError
	hasHTTP := errors.As(err, &h)
	hasFailed := errors.As(err, &f)
	if hasHTTP && h.Code != "" {
		end.ErrorCode = h.Code
	} else if hasFailed && f.Code != "" {
		end.ErrorCode = f.Code
	}
	if errors.Is(err, wscred.ErrOpenAIPlanPaused) || planLimitExceeded(err) {
		end.UsageLimit = true
		end.PlanPaused = true
		if end.ErrorCode == "" {
			end.ErrorCode = openAIPlanLimitCode
		}
		if hasHTTP && h.ResetsAt > 0 {
			end.ResetsAt = h.ResetsAt
		}
		return end
	}
	if hasHTTP && (h.Status == http.StatusTooManyRequests || h.Code == "rate_limit_exceeded") {
		end.UsageLimit = true
		end.ResetsAt = h.ResetsAt
		return end
	}
	if hasFailed && f.Code == "rate_limit_exceeded" {
		end.UsageLimit = true
		return end
	}
	return end
}

func (a *Agent) effectiveProvider() (wscred.ProviderID, string) {
	if c, ok := a.cfg.Endpoint.(*Client); ok && c.Provider != "" {
		return c.Provider, c.Dialect
	}
	return a.cfg.Provider, a.cfg.Dialect
}

func (a *Agent) newTurnSearchBudget(priorUsed int) *turnSearchBudget {
	provider, dialect := a.effectiveProvider()
	policy := DefaultWebSearchPolicy()
	if a.cfg.WebSearch != nil {
		policy = a.cfg.WebSearch()
	}
	return newTurnSearchBudget(provider, dialect, policy, priorUsed)
}

// loop runs model requests and tool calls until the model asks for no more.
func (a *Agent) loop(ctx, host context.Context, turn int, turnID string, budget *turnSearchBudget) (durableEnd, error) {
	defer a.dropToolImages()
	// Discovery is fresh for each turn, including live policy changes at the same authority.
	a.mu.Lock()
	a.toolsDone = false
	a.mu.Unlock()
	for {
		if ctx.Err() != nil {
			return durableEnd{Reason: ReasonAborted}, nil
		}
		if err := a.loadTools(ctx); err != nil {
			a.out.line(Line{T: LineNotice, Text: "the ws tools are not available: " + err.Error()})
		}
		if err := a.takeSteers(turnID); err != nil {
			return durableEnd{}, err
		}
		resp, err := a.request(ctx, turn, budget)
		if err != nil {
			if ctx.Err() != nil {
				return durableEnd{Reason: ReasonAborted}, nil
			}
			return classifyTurnError(err), nil
		}
		a.appendResponse(resp)
		a.report(turn, resp)
		calls := functionCalls(resp.Output)
		if len(calls) == 0 {
			if a.hasSteers() && ctx.Err() == nil {
				continue
			}
			return durableEnd{Reason: ReasonDone}, nil
		}
		if a.runCalls(ctx, host, turn, resp.ID, calls) {
			return durableEnd{Reason: ReasonError, Error: "a werk tool failed unexpectedly"}, nil
		}
		if ctx.Err() == nil && a.cfg.AfterToolBatch != nil && a.cfg.AfterToolBatch(ctx) {
			return durableEnd{Reason: ReasonAborted}, nil
		}
		if ctx.Err() != nil {
			return durableEnd{Reason: ReasonAborted}, nil
		}
	}
}

type functionCall struct {
	reask                       bool
	ID, CallID, Name, Arguments string
}

func functionCalls(items []json.RawMessage) []functionCall {
	var out []functionCall
	for _, raw := range items {
		var it struct {
			Type      string `json:"type"`
			ID        string `json:"id"`
			CallID    string `json:"call_id"`
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		}
		if json.Unmarshal(raw, &it) != nil || it.Type != "function_call" {
			continue
		}
		id := it.CallID
		if id == "" {
			id = it.ID
		}
		out = append(out, functionCall{ID: it.ID, CallID: id, Name: it.Name, Arguments: it.Arguments})
	}
	return out
}

// report emits a completed response's lines: its usage first (the figures
// and the response id every later line of the response shares), then its
// reasoning summaries and assistant messages.
func (a *Agent) report(turn int, resp *Response) {
	u := resp.Usage
	a.out.line(Line{
		T: LineUsage, Turn: turn, Response: resp.ID, Model: resp.Model,
		InputTokens: u.InputTokens, OutputTokens: u.OutputTokens, CachedTokens: u.CachedTokens, ReasoningTokens: u.ReasoningTokens,
		CostUSD: u.CostUSD, CacheWriteTokens: u.CacheWriteTokens, Context: u.InputTokens + u.OutputTokens, Window: resp.window,
		OpenRouterFingerprint: resp.OpenRouterFingerprint,
	})
	for _, raw := range resp.Output {
		var it responseItem
		if json.Unmarshal(raw, &it) != nil {
			continue
		}
		switch it.Type {
		case "reasoning":
			var parts []string
			for _, s := range it.Summary {
				if s.Text != "" {
					parts = append(parts, s.Text)
				}
			}
			text := Scrub(strings.Join(parts, "\n"), a.cfg.SummarySecrets...)
			a.out.line(Line{T: LineReasoning, Turn: turn, Response: resp.ID, Item: it.ID, Model: resp.Model, Text: text, Encrypted: text == "" && it.Encrypted != ""})
		case "message":
			if text := it.reply(); text != "" {
				a.reportReply(Line{T: LineReply, Turn: turn, Response: resp.ID, Item: it.ID, Text: text, Final: true})
			}
		}
	}
}

type responseItem struct {
	Type    string `json:"type"`
	ID      string `json:"id"`
	Summary []struct {
		Text string `json:"text"`
	} `json:"summary"`
	Encrypted string `json:"encrypted_content"`
	Content   []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
}

func (it responseItem) reply() string {
	var parts []string
	for _, c := range it.Content {
		if c.Type == "output_text" || c.Type == "text" {
			parts = append(parts, c.Text)
		}
	}
	text := strings.Join(parts, "")
	if strings.TrimSpace(text) == "" {
		return ""
	}
	return text
}

func (a *Agent) reportReply(line Line) {
	a.mu.Lock()
	a.lastReply = line.Text
	a.mu.Unlock()
	a.out.line(line)
}

// request sends one model request, retrying the failures that are worth it.
func (a *Agent) request(ctx context.Context, turn int, budget *turnSearchBudget) (*Response, error) {
	defer a.dropToolImages()
	limit := a.cfg.MaxRetries
	if limit <= 0 {
		limit = DefaultMaxRetries
	}
	effortRetried := false
	imageRetried := false
	for attempt := 0; ; attempt++ {
		a.mu.Lock()
		if a.cfg.NormalizeEffort != nil {
			effort, omit := a.cfg.NormalizeEffort(a.model, a.requestedEffort)
			a.effort = effort
			a.omitReasoning = a.omitReasoning || omit
		}
		req := Request{
			Model: a.model, Effort: a.effort, OmitReasoning: a.omitReasoning, Instructions: a.instructions(),
			Input: append([]json.RawMessage(nil), a.transcript...), Tools: a.defs,
		}
		a.mu.Unlock()
		if a.cfg.TransformInput != nil {
			projected, err := a.cfg.TransformInput(ctx, RequestProjection{Turn: turn, Model: req.Model, Instructions: req.Instructions, Input: req.Input})
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			switch {
			case err != nil:
				a.out.line(Line{T: LineNotice, Turn: turn, Text: "Input projection fell back to the transcript: " + Scrub(err.Error(), a.cfg.SummarySecrets...)})
			case len(projected) == 0 && len(req.Input) > 0:
				a.out.line(Line{T: LineNotice, Turn: turn, Text: "Input projection was empty; using the transcript"})
			case len(projected) > 0:
				req.Input = projected
			}
		}
		sentImages := a.projectToolImages(&req)
		wsReq, reserved := budget.reserve()
		req.WebSearch = wsReq
		resp, err := a.cfg.Endpoint.Respond(ctx, req, a.streamHandler(turn))
		if err == nil {
			if resp != nil {
				budget.settle(reserved, resp)
				if resp.Model == "" {
					resp.Model = req.Model
				}
				if a.cfg.ContextWindow != nil {
					resp.window = a.cfg.ContextWindow(req.Model)
				}
			}
			return resp, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if sentImages && !imageRetried && a.rejectToolImages(err) {
			imageRetried = true
			if budget != nil {
				budget.remaining += reserved
			}
			attempt--
			continue
		}
		var effortErr *EffortUnsupportedError
		if errors.As(err, &effortErr) {
			requested := req.Effort
			if a.cfg.OnEffortUnsupported != nil {
				a.cfg.OnEffortUnsupported(req.Model, requested, append([]string(nil), effortErr.Supported...))
			}
			fallback, changed := SelectFallbackEffort(requested, effortErr.Supported)
			changed = changed || (fallback == "" && !req.OmitReasoning)
			if changed {
				a.mu.Lock()
				a.effort = fallback
				a.omitReasoning = fallback == ""
				a.mu.Unlock()
			}
			if !effortRetried && changed {
				effortRetried = true
				// A 400 refusal ran no search; preserve its reservation.
				if budget != nil {
					budget.remaining += reserved
				}
				attempt--
				continue
			}
		}
		delay, ok := Retryable(err)
		if !ok || attempt >= limit {
			return nil, err
		}
		if delay > MaxRetryAfter {
			// The provider asked for a longer wait than a session holds a turn
			// open for. Retrying early would only be refused again, so the turn
			// ends and says how long to wait.
			return nil, fmt.Errorf("the model endpoint asked to wait %s before the next request, longer than the %s this session waits; send the message again after that wait (%w)",
				delay.Round(time.Second), MaxRetryAfter, err)
		}
		if delay <= 0 {
			delay = a.backoff(attempt + 1)
		}
		line := Line{T: LineRetry, Turn: turn, Attempt: attempt + 1, MaxRetries: limit, DelayMS: delay.Milliseconds(), Error: err.Error()}
		var h *HTTPError
		if errors.As(err, &h) {
			line.Status = h.Status
		}
		a.out.line(line)
		if err := a.sleep(ctx, delay); err != nil {
			return nil, err
		}
	}
}

func (a *Agent) backoff(attempt int) time.Duration {
	if a.cfg.Backoff != nil {
		return a.cfg.Backoff(attempt)
	}
	d := time.Second << min(attempt-1, 5)
	return d/2 + time.Duration(rand.Int63n(int64(d/2)+1))
}

func (a *Agent) sleep(ctx context.Context, d time.Duration) error {
	if a.cfg.Sleep != nil {
		return a.cfg.Sleep(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// streamHandler turns streamed text into throttled reply lines; the final
// text of a message is reported from the completed response.
func (a *Agent) streamHandler(turn int) StreamHandler {
	var mu sync.Mutex
	texts := map[string]*strings.Builder{}
	last := map[string]time.Time{}
	return StreamHandler{TextDelta: func(item, delta string) {
		mu.Lock()
		defer mu.Unlock()
		b := texts[item]
		if b == nil {
			b = &strings.Builder{}
			texts[item] = b
		}
		b.WriteString(delta)
		now := a.now()
		if now.Sub(last[item]) < replyThrottle {
			return
		}
		last[item] = now
		a.out.line(Line{T: LineReply, Turn: turn, Item: item, Text: b.String()})
	}}
}

// InjectedPromptBytes returns the exact byte length of the composed system
// prompt passed to model requests.
func (a *Agent) InjectedPromptBytes() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.instructions())
}

// instructions is the harness's own preamble followed by the composed
// instruction text. The caller holds a.mu.
func (a *Agent) instructions() string {
	if a.cfg.Ephemeral {
		return strings.TrimSpace(a.cfg.Instructions)
	}
	var b strings.Builder
	if a.cfg.Lead {
		b.WriteString("You are a ws lead running on ws's builtin agent harness. ")
	} else {
		b.WriteString("You are a ws worker running on ws's builtin agent harness. ")
	}
	if a.cfg.Cwd != "" {
		fmt.Fprintf(&b, "Your working directory is %s. ", a.cfg.Cwd)
	}
	authority := a.Authority()
	switch authority {
	case AuthorityReadOnly:
		b.WriteString("Your authority is read-only: read and search files; use ws file writes only in a writable scratch folder identified in your session instructions. ")
	case AuthorityWorkdirWrite:
		b.WriteString("Your authority is workdir-write: you may edit and write files inside your worktree and the shared scratchpad identified in your session instructions. ")
	case AuthorityFull:
		b.WriteString("Your authority is full. ")
	}
	if authority == AuthorityReadOnly {
		if a.cfg.Lead {
			b.WriteString("You have no shell: read and search files with the file tools.")
		} else {
			b.WriteString("Run allowlisted read-only shell commands with the ws exec tools (exec_shell, exec_run); use exec_locked only with allowlisted read-only payloads; read and search files with the file tools.")
		}
	} else if a.cfg.RigStudio {
		b.WriteString("Shell and non-Studio tools are unavailable: use fs_read, fs_list, fs_grep, fs_edit, fs_write, and the studio_* tools inside this pack.")
	} else {
		b.WriteString("Run shell commands with the ws exec tools (exec_shell, exec_run), including thin clients waiting on another host (ssh, curl); use exec_locked only for CPU/RAM/disk-heavy builds, tests, and installs, optionally setting profile from configured exec.lock_profiles for remote offload; read and change files with the file tools.")
	}
	if t := strings.TrimSpace(a.cfg.Instructions); t != "" {
		b.WriteString("\n\n")
		b.WriteString(t)
	}
	b.WriteString(a.skillPrompt)
	return b.String()
}

// loadTools lists the daemon's ws tools. A failed listing is tried again
// on the next iteration. Successful listings are cached until turn entry or an
// authority change.
func (a *Agent) loadTools(ctx context.Context) error {
	a.mu.Lock()
	authority := a.Authority()
	done := a.toolsDone && a.toolsAuthority == authority
	a.mu.Unlock()
	if done {
		return nil
	}
	tools := map[string]toolEntry{}
	var defs []ToolDef
	var listErr error
	if len(a.skills) > 0 {
		tools[loadSkillTool] = toolEntry{readOnly: true}
		defs = append(defs, skillToolDefinition)
	}
	if a.cfg.WS != nil {
		listed, err := a.cfg.WS.ListTools(ctx)
		if err != nil {
			listErr = err
		}
		for _, mt := range listed {
			name := ModelToolName(mt.Name)
			if _, dup := tools[name]; dup || name == "" {
				continue
			}
			if authority == AuthorityReadOnly {
				if a.cfg.Lead && launchesProcess(name) {
					continue
				}
				if !a.cfg.Lead && name == ModelToolName("exec.spawn") {
					continue
				}
				if a.cfg.Approve != nil && approvalTool(mt.Name) != "" {
					continue
				}
			}
			tools[name] = toolEntry{ws: mt.Name, readOnly: parallelMCP[name]}
			defs = append(defs, ToolDef{Name: name, Description: mt.Description, Parameters: mt.InputSchema})
		}
	}
	a.mu.Lock()
	a.tools, a.defs = tools, defs
	a.toolsDone = listErr == nil
	a.toolsAuthority = authority
	a.mu.Unlock()
	return listErr
}

// ModelToolName is the spelling of a ws tool name the model is offered: a
// provider's function names admit letters, digits, underscore and hyphen, so
// ws's dotted names ("exec.shell") are written with underscores.
func ModelToolName(wsName string) string {
	var b strings.Builder
	for _, r := range wsName {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	name := b.String()
	if len(name) > 64 {
		name = name[:64]
	}
	return name
}

// TruncateOutput keeps at most max bytes of s: its head and its tail, with a
// note between them. cut reports whether anything was dropped.
func TruncateOutput(s string, max int) (out string, cut bool) {
	if len(s) <= max {
		return s, false
	}
	head := max * 2 / 3
	tail := max - head
	// Keep whole UTF-8 sequences at the cut points.
	for head > 0 && !startsRune(s[head]) {
		head--
	}
	start := len(s) - tail
	for start < len(s) && !startsRune(s[start]) {
		start++
	}
	return fmt.Sprintf("%s\n[... %d bytes of output omitted ...]\n%s", s[:head], start-head, s[start:]), true
}

func startsRune(b byte) bool { return b&0xC0 != 0x80 }

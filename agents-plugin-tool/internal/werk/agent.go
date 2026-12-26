package werk

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsredact"
)

// agent.go is the model loop: request, tool calls, tool results, repeat,
// until a response asks for no tool. One Agent serves one session over the
// line protocol (protocol.go).
//
// What the loop guarantees:
//   - A response is acted on only once it completed. Its tool calls run after
//     the stream's terminal event, so a stream cut or a retried request never
//     finds a call that already ran.
//   - A completed tool call is never run again: its result joins the
//     transcript when it finishes, and a recovered conversation answers a call
//     with no result as interrupted instead of running it.
//   - Read-only calls of one response run in parallel; the others run alone,
//     one after the other, in the order the model wrote them.
//   - Output items go back to the provider as received, in order (reasoning
//     included); the harness adds nothing between them.

// Provider is the model provider used by this harness during worker operation.
const Provider = wscred.ProviderOpenRouter

// Responder is the model endpoint (*Client).
type Responder interface {
	Respond(ctx context.Context, req Request, h StreamHandler) (*Response, error)
}

// WSTools is the daemon's ws tool surface (*MCP).
type WSTools interface {
	ListTools(ctx context.Context) ([]MCPTool, error)
	Call(ctx context.Context, name string, args json.RawMessage) (CallResult, error)
}

type correlatedWSTools interface {
	CallCorrelated(context.Context, string, json.RawMessage, string) (CallResult, error)
}

// RequestProjection is a request snapshot. Input's slice header is cloned;
// its element byte slices are read-only and must not be mutated.
type RequestProjection struct {
	Turn         int
	Model        string
	Instructions string
	Input        []json.RawMessage
}

// TurnResult describes a completed, flushed turn.
type TurnResult struct {
	Turn          int
	TurnID        string
	Reason        string
	Error         string
	TranscriptLen int
}

// Config is what an Agent runs with.
type Config struct {
	// Dir is the session directory the conversation file lives under.
	// Ignored when Ephemeral is true.
	Dir string
	// Ephemeral runs the conversation purely in memory with zero disk I/O:
	// OpenStore and file locks are skipped, and WS tools are forbidden.
	Ephemeral bool
	// Root and Cwd are the worktree root and the working directory;
	// Authority is the worker's permission level.
	Root, Cwd     string
	Authority     Authority
	Model         string
	Effort        string
	OmitReasoning bool
	// OnEffortUnsupported learns endpoint capabilities on every effort rejection.
	OnEffortUnsupported func(model, requested string, supported []string)
	// NormalizeEffort consults the host's memory-only learned capabilities before each request.
	NormalizeEffort func(model, effort string) (string, bool)
	// Provider and Dialect identify the active model endpoint when Endpoint is
	// not a *Client (e.g. a test double). When Endpoint is a *Client with a
	// non-empty Provider, the client's Provider and Dialect take precedence.
	Provider wscred.ProviderID
	Dialect  string
	// WebSearch resolves the per-turn server-side web search policy before each
	// turn. Nil falls back to DefaultWebSearchPolicy().
	WebSearch func() WebSearchPolicy
	// Session resumes that session's conversation; empty starts a new one.
	Session string
	// ClosedTurnID marks a turn the host intentionally abandoned on close.
	ClosedTurnID string
	// Instructions is the instruction text composed for the session, added to
	// the harness's own preamble.
	Instructions string
	Skills       []Skill
	Approve      func(context.Context, string, json.RawMessage) error
	Endpoint     Responder
	WS           WSTools
	RecoverExec  func(context.Context, string) (string, error)
	// CompactionState snapshots the current child and exec records. A zero
	// time asks for all finished children.
	CompactionState func(since time.Time) CompactionState
	// RereadLineCounts counts referenced worktree text files for the compaction
	// <rereads> index; a path absent from the result is unreadable, denied, or
	// not text and is dropped. Nil renders no index.
	RereadLineCounts func(paths []string) map[string]wscompact.LineCount
	// SummarySecrets adds session-specific credentials to the usual summary
	// redaction.
	SummarySecrets []string
	// LiveTokens masks the host's live credentials by exact value in every
	// checkpoint. Nil masks nothing.
	LiveTokens    wsredact.LiveLookup
	ContextWindow func(model string) int64
	Lead          bool
	RigStudio     bool
	Out           io.Writer
	// Emit receives typed events for a daemon host. When provided it replaces
	// the legacy writer; calls are serialized even during parallel tool reads.
	Emit func(Line)
	// AfterToolBatch observes all results of one model response. A true result
	// ends the turn at that boundary before any further model or tool work.
	AfterToolBatch func(context.Context) bool
	// SummarizeCompaction optionally supplies seven prose fields off the primary
	// model. The session's own model never summarizes: a missing hook, an error,
	// a cancelled context or invalid prose lands on the deterministic fallback.
	SummarizeCompaction func(context.Context, CompactionSummaryRequest) (CompactionSummaryResult, error)
	// PriorSummary optionally supplies a prior structured summary (for example
	// from wsauditstore) when no prior checkpoint exists in the werk segment.
	PriorSummary func(context.Context) *wscompact.LeadSummary
	// TransformInput projects each outgoing request outside the agent lock.
	// Its result never replaces the transcript or changes the recovery log.
	TransformInput func(context.Context, RequestProjection) ([]json.RawMessage, error)
	// AfterTurn observes a flushed turn after LineTurnEnd, outside the lock and
	// before the next command. Its context follows the host, even after abort.
	AfterTurn func(context.Context, TurnResult)

	// Now is the clock (nil is time.Now). Sleep waits for d or the context
	// (nil is a timer). Backoff is the delay before retry n, one-based (nil is
	// bounded exponential with jitter); MaxRetries bounds the retries of one
	// request (0 is DefaultMaxRetries).
	Now        func() time.Time
	Sleep      func(ctx context.Context, d time.Duration) error
	Backoff    func(attempt int) time.Duration
	MaxRetries int

	// BeforeAppend, when set, runs in the background writer ahead of each log
	// append (a seam for tests that delay the write).
	BeforeAppend func(json.RawMessage) error
	// WrapTurnContext, when set, decorates each turn's context at turn start
	// (used to pin a turn-bound OpenAI account across all requests of a turn).
	WrapTurnContext func(context.Context) context.Context
}

// Limits of the loop.
const (
	// ToolOutputBytes bounds a tool result the model sees (and the line
	// that reports it): the head and the tail are kept.
	ToolOutputBytes = 48 << 10
	// ToolArgsLineBytes bounds the arguments a tool_start line carries.
	ToolArgsLineBytes = 256 << 10
	// DefaultMaxRetries is how many times a failed request is sent again.
	DefaultMaxRetries = 5
	// MaxRetryAfter caps a server-requested wait: a longer one ends the turn
	// with an error that names it.
	MaxRetryAfter = 5 * time.Minute
	// replyThrottle spaces the streamed reply lines of one message.
	replyThrottle = 300 * time.Millisecond
)

// parallelMCP holds the model spellings of the ws tools that only read, which a response's calls may
// run side by side; every other ws tool runs alone.
var parallelMCP = map[string]bool{
	"tickets_query": true, "tickets_template": true, "tickets_checklist": true, "tickets_verify": true,
	"config_resolve_agent": true, "infra_read": true, "convention_read": true, "playbook_read": true,
	"note_query": true, "rationale_query": true, "git_status": true, "git_diff": true, "git_log": true,
	"git_merge_base": true, "git_merge_plan": true, "api_list": true, "project_tree": true, "runtime_read": true,
	"todo_list": true, "todo_read": true, "mailbox_recipients": true,
	"fs_read": true, "fs_grep": true, "fs_list": true, "fs_glob": true, "code_symbols": true, "web_fetch": true, "web_research": true,
	"exec_list": true, "exec_tail": true, "exec_status": true, "exec_result": true,
	"exec_raw_tail": true, "exec_raw_read": true, "exec_raw_grep": true,
}

// execLaunchTools are the ws tools that start or feed a process. A read-only
// lead is not offered them and a call to one is refused (fail-closed no-exec);
// an immutable read-only worker may call allowlisted read-only exec_shell,
// exec_run and exec_locked payloads through the daemon's read-only allowlist gate (exec_spawn stays
// blocked).
var execLaunchTools = []string{"exec.locked", "exec.shell", "exec.run", "exec.spawn", "exec.write"}

// execLaunchRefusal answers a read-only lead's call to an exec launch tool
// (or a read-only worker's call to exec_spawn).
const execLaunchRefusal = "Error: this session is read-only: it may not run commands. Read files with the file tools instead."

// launchesProcess reports whether a model-side tool name is an exec launch
// tool.
func launchesProcess(modelName string) bool {
	for _, n := range execLaunchTools {
		if ModelToolName(n) == modelName {
			return true
		}
	}
	return false
}

type toolEntry struct {
	// ws is the daemon-side name of a ws tool.
	ws       string
	readOnly bool
}

// Agent is one session's loop.
type Agent struct {
	cfg           Config
	store         conversationStore
	log           *writer
	out           *emitter
	now           func() time.Time
	skills        map[string]Skill
	skillPrompt   string
	leadAuthority atomic.Pointer[Authority]

	mutationMu   sync.Mutex
	mutationCall *activeMutationCall

	mu     sync.Mutex
	model  string
	effort string
	// requestedEffort survives model-specific normalization and refusals.
	requestedEffort string
	omitReasoning   bool
	session         string
	transcript      []json.RawMessage
	toolImages      map[string]json.RawMessage // RAM-only, for the immediate request and its retries.
	toolImageBytes  int
	toolImageCount  int
	steers          []Steer
	turn            int
	journal         turnJournal
	tools           map[string]toolEntry
	defs            []ToolDef
	toolsDone       bool
	toolsAuthority  Authority
	resumed         int
	repaired        int

	// The last turn's account, for a status ask: whether a turn runs, the
	// final reply and end of the last one, and the steers it took.
	running    bool
	lastReply  string
	lastReason string
	lastError  string
	taken      []string
}

type emitter struct {
	mu   sync.Mutex
	out  io.Writer
	emit func(Line)
	now  func() time.Time
}

func (e *emitter) line(l Line) {
	if l.At == 0 {
		l.At = e.now().UnixMilli()
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.emit != nil {
		e.emit(l)
		return
	}
	if e.out != nil {
		raw, err := json.Marshal(l)
		if err == nil {
			_, _ = e.out.Write(append(raw, '\n'))
		}
	}
}

// New opens the session's conversation and builds the agent. It starts no
// request and sends no line.
func New(cfg Config) (*Agent, error) {
	if cfg.Endpoint == nil {
		return nil, errors.New("werk: no model endpoint")
	}
	if !cfg.Authority.Valid() {
		return nil, fmt.Errorf("werk: a worker needs an authority (read-only, workdir-write or full); got %q", string(cfg.Authority))
	}
	if cfg.Ephemeral && cfg.WS != nil {
		return nil, errors.New("werk: ephemeral sessions cannot attach ws tools")
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	session := cfg.Session
	if session == "" {
		session = NewSessionID()
	}
	var (
		store conversationStore
		items []json.RawMessage
		err   error
	)
	if cfg.Ephemeral {
		store = newMemoryStore(session)
	} else {
		store, items, err = OpenStore(cfg.Dir, session, func() int64 { return now().UnixMilli() })
		if err != nil {
			return nil, fmt.Errorf("werk: open the conversation: %w", err)
		}
	}
	initial := store.initialJournal()
	a := &Agent{
		cfg:   cfg,
		store: store,
		out:   &emitter{out: cfg.Out, emit: cfg.Emit, now: now},
		now:   now,
		model: cfg.Model, effort: cfg.Effort, requestedEffort: cfg.Effort, omitReasoning: cfg.OmitReasoning, session: session,
		transcript: items, resumed: len(items),
		journal: initial, turn: initial.number,
	}
	if cfg.NormalizeEffort != nil {
		a.effort, a.omitReasoning = cfg.NormalizeEffort(a.model, a.requestedEffort)
		a.omitReasoning = a.omitReasoning || cfg.OmitReasoning
	}
	if !cfg.Ephemeral {
		a.skills = make(map[string]Skill, len(cfg.Skills))
		for _, skill := range cfg.Skills {
			a.skills[skill.Name] = skill
		}
		a.skillPrompt = skillInstructions(cfg.Skills)
	}
	a.log = newWriter(store, cfg.BeforeAppend, func(err error) {
		a.out.line(Line{T: LineNotice, Text: "the conversation could not be saved: " + err.Error()})
	})
	if cfg.ClosedTurnID != "" && a.journal.id == cfg.ClosedTurnID && a.journal.end == nil {
		if err := a.reconcileClosedTurn(); err != nil {
			_ = a.Close()
			return nil, err
		}
	} else if a.journal.id == "" {
		a.repaired = a.repairPending()
	}
	return a, nil
}

// Session is the session id.
func (a *Agent) Session() string { return a.session }

// Transcript is a copy of the conversation's items.
func (a *Agent) Transcript() []json.RawMessage {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]json.RawMessage(nil), a.transcript...)
}

// Reset clears the in-memory transcript and turn journal between turns so an
// ephemeral agent can start a clean conversation without restarting.
func (a *Agent) Reset() error {
	_ = a.log.Flush()
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.running {
		return errors.New("werk: cannot reset while a turn is running")
	}
	a.transcript = nil
	a.effort = a.cfg.Effort
	a.requestedEffort = a.cfg.Effort
	a.omitReasoning = a.cfg.OmitReasoning
	a.steers = nil
	a.turn = 0
	a.journal = turnJournal{}
	a.resumed = 0
	a.repaired = 0
	a.lastReply = ""
	a.lastReason = ""
	a.lastError = ""
	a.taken = nil
	a.store.reset()
	return nil
}

// interruptedOutput answers a tool call a restart or an interrupt cut short.
const interruptedOutput = "Error: this tool call did not finish: the session was interrupted or restarted while it ran. It was not run again. Check the current state before repeating it."

// repairPending answers every function call that has no result with an
// interruption result, so the transcript is one a provider accepts and no
// call is ever re-run. It returns how many it answered.
func (a *Agent) repairPending() int {
	pending := pendingCalls(a.transcript)
	for _, id := range pending {
		item := functionOutputItem(id, interruptedOutput)
		a.transcript = append(a.transcript, item)
		a.log.Add(item)
	}
	return len(pending)
}

func pendingCalls(items []json.RawMessage) []string {
	var order []string
	open := map[string]bool{}
	for _, raw := range items {
		var it struct {
			Type   string `json:"type"`
			ID     string `json:"id"`
			CallID string `json:"call_id"`
		}
		if json.Unmarshal(raw, &it) != nil {
			continue
		}
		switch it.Type {
		case "function_call":
			if it.CallID == "" {
				it.CallID = it.ID
			}
			if it.CallID != "" && !open[it.CallID] {
				open[it.CallID] = true
				order = append(order, it.CallID)
			}
		case "function_call_output":
			delete(open, it.CallID)
		}
	}
	var out []string
	for _, id := range order {
		if open[id] {
			out = append(out, id)
		}
	}
	return out
}

func functionOutputItem(callID, output string) json.RawMessage {
	raw, _ := json.Marshal(map[string]any{"type": "function_call_output", "call_id": callID, "output": output})
	return raw
}

func userItem(text string) json.RawMessage {
	raw, _ := json.Marshal(map[string]any{
		"type": "message", "role": "user",
		"content": []map[string]string{{"type": "input_text", "text": text}},
	})
	return raw
}

// append adds an item to the transcript and queues it for the log: memory
// first, the disk behind it in the same order (writer.go).
func (a *Agent) append(item json.RawMessage) {
	a.mu.Lock()
	a.transcript = append(a.transcript, item)
	// Queued under the same lock as the memory append, so parallel tool
	// results land in the log in the order the transcript holds them.
	a.log.Add(item)
	a.mu.Unlock()
}

func (a *Agent) appendResponse(response *Response) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.transcript = append(a.transcript, response.Output...)
	a.log.AddResponse(response)
}

// Close writes what is queued and releases the conversation file.
func (a *Agent) Close() error {
	a.log.Close()
	return a.store.Close()
}

// Serve adapts the holder's command stream to the typed command loop.
func (a *Agent) Serve(ctx context.Context, in io.Reader) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmds := make(chan Command)
	go func() {
		defer close(cmds)
		sc := bufio.NewScanner(in)
		sc.Buffer(make([]byte, 64<<10), 64<<20)
		for sc.Scan() {
			var c Command
			if json.Unmarshal(sc.Bytes(), &c) != nil || c.Type == "" {
				continue
			}
			select {
			case cmds <- c:
			case <-ctx.Done():
				return
			}
		}
	}()
	return a.ServeCommands(ctx, cmds)
}

// ServeCommands runs the session's commands to channel closure or host context
// cancellation. It returns after cancelling and joining any running turn.
func (a *Agent) ServeCommands(ctx context.Context, cmds <-chan Command) error {
	defer a.log.Flush()
	a.mu.Lock()
	init := Line{T: LineInit, Session: a.session, Version: ProtocolVersion, Model: a.model, Effort: a.effort, Resumed: a.resumed}
	a.mu.Unlock()
	if checkpoint := a.store.checkpointLine(); checkpoint != nil {
		a.out.line(checkpoint.event(true))
	}
	a.out.line(init)
	if a.repaired > 0 {
		a.out.line(Line{T: LineNotice, Text: fmt.Sprintf("%d tool call(s) of the earlier process had no result; they were answered as interrupted and not run again", a.repaired)})
	}

	var (
		cancel  context.CancelFunc
		done    chan error
		queued  []Command
		running bool
		turnID  string
	)
	start := func(cmd Command) {
		tctx, c := context.WithCancel(ctx)
		if cmd.Interactive {
			tctx = context.WithValue(tctx, interactiveTurnKey{}, true)
		}
		if a.cfg.WrapTurnContext != nil {
			tctx = a.cfg.WrapTurnContext(tctx)
		}
		cancel, done, running = c, make(chan error, 1), true
		turnID = cmd.TurnID
		a.mu.Lock()
		a.steers = append(a.steers, cmd.Steers...)
		a.mu.Unlock()
		go func(result chan<- error) {
			var err error
			defer func() {
				if recover() != nil {
					err = errors.New("the werk turn failed unexpectedly")
				}
				result <- err
			}()
			if cmd.Type == CmdCompact {
				a.reportHintedCompaction(tctx, cmd.LeadDraft, cmd.Hint)
				return
			}
			if cmd.TurnID != "" {
				err = a.runDurableTurn(tctx, ctx, cmd)
				return
			}
			a.runTurn(tctx, ctx, cmd.Text)
		}(done)
	}
	defer func() {
		if running {
			cancel()
			<-done
		}
	}()
	applyReset := func(cmd Command) {
		err := a.Reset()
		if cmd.Ack != nil {
			cmd.Ack <- err
		}
	}
	finish := func() {
		cancel()
		running = false
		a.dropSteers()
		for len(queued) > 0 {
			next := queued[0]
			queued = queued[1:]
			if next.Type == CmdReset {
				applyReset(next)
				continue
			}
			start(next)
			break
		}
	}
	for {
		var doneC <-chan error
		if running {
			doneC = done
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-doneC:
			if err != nil {
				cancel()
				running = false
				return err
			}
			finish()
		case c, ok := <-cmds:
			if !ok {
				return nil
			}
			switch c.Type {
			case CmdUser, CmdCompact:
				if running {
					queued = append(queued, c)
				} else {
					start(c)
				}
			case CmdReset:
				if running {
					queued = append(queued, c)
				} else {
					applyReset(c)
				}
			case CmdSteer:
				if c.TurnID != "" {
					// A command arriving after settlement still belongs to
					// its original turn. The runner keeps it for later.
					if running && c.TurnID == turnID {
						a.mu.Lock()
						a.steers = append(a.steers, Steer{ID: c.ID, Text: c.Text})
						a.mu.Unlock()
					}
					continue
				}
				switch {
				case !running:
					a.out.line(Line{T: LineSteerAck, ID: c.ID, Refusal: "no turn is running"})
				case turnID != "":
					a.out.line(Line{T: LineSteerAck, ID: c.ID, Refusal: "a durable steer requires its turn identity"})
				default:
					a.mu.Lock()
					a.steers = append(a.steers, Steer{Text: c.Text})
					a.mu.Unlock()
					a.out.line(Line{T: LineSteerAck, ID: c.ID})
				}
			case CmdClearSteered:
				a.dropSteers()
			case CmdStatus:
				a.mu.Lock()
				l := Line{T: LineStatus, ID: c.ID, Turn: a.turn, Running: a.running, Text: a.lastReply, Reason: a.lastReason, Error: a.lastError, Taken: append([]string(nil), a.taken...)}
				a.mu.Unlock()
				a.out.line(l)
			case CmdInterrupt:
				if running {
					cancel()
				}
			case CmdSet:
				a.mu.Lock()
				if c.Model != "" || c.Effort != nil {
					a.omitReasoning = false
				}
				if c.Model != "" {
					a.model = c.Model
					a.effort = a.requestedEffort
				}
				if c.Effort != nil {
					a.effort = *c.Effort
					a.requestedEffort = *c.Effort
				}
				a.mu.Unlock()
			}
		}
	}
}

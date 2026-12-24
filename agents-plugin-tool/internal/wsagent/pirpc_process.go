package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsharnessenv"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wspiruntime"
)

// pirpcRequestTimeout bounds Pi RPC control responses.
var pirpcRequestTimeout = 30 * time.Second

// Drop inherited session identities case-insensitively on every platform.
// A dedicated lead's explicit overrides are distinct from inherited values.
// RuntimeStatus.Env applies the selected host's loader policy last.
func pirpcEnv(spec StartSpec) []string {
	env := wsharnessenv.DropDurableForOS("windows", spec.Env)
	if spec.Lead != nil {
		for name, value := range spec.Lead.Env {
			key := strings.ToUpper(name)
			switch key {
			case "", "PI_CODING_AGENT_DIR", "PI_SKIP_VERSION_CHECK", "PI_TELEMETRY", "PI_OFFLINE",
				"PI_PROVIDER", "PI_MODEL", "PI_REASONING_LEVEL":
				continue
			}
			if strings.Contains(name, "=") || strings.HasPrefix(key, "PI_SESSION_") || strings.HasPrefix(key, "WS_PI_LOGIN") {
				continue
			}
			env = append(env, name+"="+value)
		}
		env = wsharnessenv.DropForOS("windows", env)
	}
	home := spec.AccountConfigDir
	if home == "" {
		home = pirpcHomeFromEnv(spec.Env)
	}
	env = append(env, "PI_CODING_AGENT_DIR="+home, "PI_SKIP_VERSION_CHECK=1", "PI_TELEMETRY=0")
	// Collapse duplicates before the holder converts env to an unordered map.
	// Otherwise different effective overrides could hash to the same profile.
	seen := make(map[string]bool, len(env))
	out := make([]string, 0, len(env))
	for i := len(env) - 1; i >= 0; i-- {
		key, _, ok := strings.Cut(env[i], "=")
		if runtime.GOOS == "windows" {
			key = strings.ToUpper(key)
		}
		if !ok || key == "" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, env[i])
	}
	return out
}

func pirpcHomeFromEnv(env []string) string {
	for i := len(env) - 1; i >= 0; i-- {
		name, val, _ := strings.Cut(env[i], "=")
		if name == pirpcOneShotEnvHome || runtime.GOOS == "windows" && strings.EqualFold(name, pirpcOneShotEnvHome) {
			if home := strings.TrimSpace(val); home != "" {
				return home
			}
			break
		}
	}
	return normalizePiRPCHomeKey("")
}

func pirpcAbsoluteHome(home string) (string, error) {
	if home == "" {
		return "", errors.New("pi-rpc backend: cannot resolve the Pi account directory")
	}
	return filepath.Abs(home)
}

const pirpcMaxLine = 16 << 20

var errPiRPCOpenWrite = errors.New("pi-rpc backend: could not send private session setup")

func pirpcOpenLine(spec StartSpec, cwd string, fallback ...wscred.Secret) ([]byte, error) {
	return pirpcOpenLineWithMetadata(spec, cwd, nil, fallback...)
}

// This line is delivered once on stdin, outside launch metadata, replay,
// audit and request tracking. Inventory probes need no selected model.
func pirpcOpenLineWithMetadata(spec StartSpec, cwd string, metadata *piModelMetadata, fallback ...wscred.Secret) ([]byte, error) {
	frame := map[string]any{
		"type": "open", "cwd": cwd, "agentDir": spec.AccountConfigDir,
		"args":                pirpcArgs(spec, "builtin:ws-bridge"),
		"wsManagedCompaction": spec.wsManagedCompaction,
	}
	if len(fallback) > 0 && !fallback[0].IsZero() {
		frame["openRouterFallbackKey"] = fallback[0].Reveal()
	}
	if metadata != nil {
		if !validPiModelMetadata(metadata) || metadata.ID != openRouterModelID(spec.Provider, spec.Model) {
			return nil, errors.New("pi-rpc backend: invalid launch model metadata")
		}
		frame["modelMetadata"] = metadata
	}
	if !spec.Ephemeral {
		session := spec.MCPSession
		if session == nil || session.URL == "" || session.Token == "" {
			return nil, errors.New("pi-rpc backend: the daemon's authenticated HTTP MCP route is required")
		}
		frame["mcp"] = map[string]string{"url": session.URL, "token": session.Token}
	}
	raw, err := json.Marshal(frame)
	if err != nil || len(raw) > pirpcMaxLine {
		return nil, errors.New("pi-rpc backend: invalid or oversized session setup")
	}
	return append(raw, '\n'), nil
}

// pirpcNativeFSTools include the optional search tools, which --exclude-tools
// also removes when user settings explicitly enable them.
var pirpcNativeFSTools = []string{"read", "edit", "write", "grep", "find", "ls"}

func pirpcArgs(spec StartSpec, bridgePath string) []string {
	args := []string{"--mode", "rpc", "-ne"}
	if !spec.Ephemeral && bridgePath != "" {
		args = append(args, "-e", "builtin:mcp", "-e", bridgePath)
	}
	args = append(args, "-ns", "-np", "--no-themes", "-na", "-nc")
	if readOnlyLaunch(spec) {
		args = append(args, "-nbt")
	} else {
		var removed []string
		if spec.ExecCutover {
			removed = append(removed, "bash")
		}
		if spec.FSCutover {
			removed = append(removed, pirpcNativeFSTools...)
		}
		if len(removed) > 0 {
			args = append(args, "--exclude-tools", strings.Join(removed, ","))
		}
	}
	if model := piModelTarget(spec.Provider, spec.Model); model != "" {
		args = append(args, "--model", model)
	}
	if effort := strings.TrimSpace(spec.Effort); effort != "" {
		args = append(args, "--thinking", effort)
	}
	if spec.Instructions != "" {
		args = append(args, "--append-system-prompt", spec.Instructions)
	}
	if sp := strings.TrimSpace(spec.SystemPrompt); sp != "" {
		args = append(args, "--append-system-prompt", sp)
	}
	if spec.Ephemeral || spec.silentReport {
		args = append(args, "--no-session")
	} else {
		if spec.Dir != "" {
			args = append(args, "--session-dir", filepath.Join(spec.Dir, "pi-sessions"))
		}
		if spec.SessionFile != "" {
			args = append(args, "--session", spec.SessionFile)
		} else if spec.SessionID != "" {
			args = append(args, "--session", spec.SessionID)
		}
	}
	return args
}

// resolvedAccountConfigDir returns the PI_CODING_AGENT_DIR to pass to a Pi RPC
// process. Only launches without an explicit conversation slot (e.g., ephemeral
// one-shot runs) fall back to the harness's active-slot home resolver; a
// conversation bound to "default" must keep the default Pi home rather than
// re-entering an active named slot.
func (b PiRPCBackend) resolvedAccountConfigDir(spec StartSpec) string {
	if dir := strings.TrimSpace(spec.AccountConfigDir); dir != "" {
		return dir
	}
	if strings.TrimSpace(spec.AccountSlotID) == "" && b.ResolveHome != nil {
		return strings.TrimSpace(b.ResolveHome())
	}
	return ""
}

// Start opens a bundled SDK session or reattaches to its existing pipe.
func (b PiRPCBackend) Start(ctx context.Context, spec StartSpec) (process Process, startErr error) {
	fallback := b.openRouterFallbackSecret(ctx)
	defer func() {
		if startErr != nil && !fallback.IsZero() {
			if clean := pirpcRedact(startErr.Error(), fallback.Reveal()); clean != startErr.Error() {
				startErr = errors.New(clean)
			}
		}
	}()
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if spec.Ephemeral {
		spec.PermissionLevel = PermissionReadOnly
		spec.Lead = nil
		spec.Holder = nil
		spec.MCPSession = nil
		spec.audit = nil
	}
	if spec.Lead != nil && spec.Holder == nil {
		return nil, errors.New("pi-rpc backend: a hosted lead requires a session holder")
	}
	attach := spec.Holder != nil && spec.Holder.id != ""
	if !spec.Ephemeral && !spec.silentReport && spec.DaemonVersion != "" && spec.Holder == nil {
		return nil, errors.New("pi-rpc backend: a hosted worker requires a session holder")
	}

	// An existing holder owns its runtime, session file and authenticated
	// connection. Rebuild only the filtered hello environment for recovery.
	var metadata *piModelMetadata
	var open []byte
	var cmd *exec.Cmd
	if attach {
		cmd = &exec.Cmd{Path: BackendPiRPC, Env: (wspiruntime.RuntimeStatus{}).Env(pirpcEnv(spec))}
	} else {
		if !spec.Ephemeral && spec.SessionFile != "" {
			if err := checkPiResumeFile(spec.SessionFile); err != nil {
				return nil, err
			}
		}
		cwd, err := filepath.Abs(spec.workDir())
		if err != nil {
			return nil, err
		}
		home := b.resolvedAccountConfigDir(spec)
		if home == "" {
			home = pirpcHomeFromEnv(spec.Env)
		}
		spec.AccountConfigDir, err = pirpcAbsoluteHome(home)
		if err != nil {
			return nil, err
		}
		metadata = b.modelMetadata(ctx, spec.AccountConfigDir, spec.Provider, spec.Model)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		open, err = pirpcOpenLineWithMetadata(spec, cwd, metadata, fallback)
		if err != nil {
			return nil, err
		}
		cmd, err = b.launchCommand(ctx, spec, cwd)
		if err != nil {
			return nil, fmt.Errorf("pi-rpc backend: %w", err)
		}
	}
	piHome := pirpcHomeFromEnv(cmd.Env)
	mapper := newPiRPCMapper(spec.SessionID, piHome, spec.Lead == nil)
	mapper.fallbackKey = fallback.Reveal()
	mapper.reattachedCut = spec.reattachedPiCut
	mapper.startSelection(spec, metadata, attach)
	if spec.MCPSession != nil {
		mapper.sessionToken = spec.MCPSession.Token
	}
	if attach && spec.Dir != "" {
		// The holder may have dropped replies the earlier daemon already wrote.
		// Seed persisted reply identities and sequence watermarks once at
		// reattach; steady-state mapping stays strictly in memory.
		page, err := wslive.ReadRingPage(wslive.RingDir(spec.Dir), "", wslive.RingHistoryCap)
		if err != nil {
			return nil, fmt.Errorf("pi-rpc backend: read persisted reply identities: %w", err)
		}
		mapper.seedPersistedReplies(page.Records)
	}
	stream, err := startChild(spec, cmd, mapper, pirpcProtocol{})
	if err != nil {
		return nil, err
	}
	var promptBytes int
	if !attach {
		promptBytes = pirpcInjectedPromptBytes(spec)
	}
	p := &pirpcProcess{
		streamProcess: stream,
		m:             mapper,
		backend:       b,
		epoch:         newMCPToken(),
		worker:        spec.Lead == nil,
		piHome:        piHome,
		promptBytes:   promptBytes,
	}
	if effort := strings.TrimSpace(spec.Effort); effort != "" {
		p.noteRequestedEffort(effort)
	}

	holder, pid, _ := stream.HolderInfo()
	if pid == 0 && cmd.Process != nil {
		pid = cmd.Process.Pid
	}
	if session := spec.MCPSession; session != nil && session.Started != nil {
		session.Started(cmd.Env, pid)
	}
	if attach {
		return p, nil
	}
	if spec.Lead != nil && spec.Lead.Spawned != nil {
		spec.Lead.Spawned(holder, pid)
	}
	// The host serializes get_state behind open and sends no open reply.
	// Never surface a transport error that could quote the private line.
	p.writeMu.Lock()
	err = p.child.write(open)
	p.writeMu.Unlock()
	if err != nil {
		_ = p.Close()
		return nil, errPiRPCOpenWrite
	}
	if err := p.open(ctx, spec); err != nil {
		_ = p.Close()
		return nil, fmt.Errorf("pi-rpc backend: %w", err)
	}
	reportInjectedPrompt(spec, promptBytes)
	return p, nil
}

func pirpcInjectedPromptBytes(spec StartSpec) int {
	n := 0
	if spec.Instructions != "" {
		if spec.instructionsBytes > 0 {
			n += spec.instructionsBytes
		} else if info, err := os.Stat(spec.Instructions); err == nil && !info.IsDir() {
			n += int(info.Size())
		}
	}
	if sp := strings.TrimSpace(spec.SystemPrompt); sp != "" {
		n += len(sp)
	}
	return n
}

type pirpcProtocol struct{}

func (pirpcProtocol) userLine(text string) any {
	return map[string]any{"type": "prompt", "message": text}
}

func (pirpcProtocol) requestLine(id string, request map[string]any) any {
	out := make(map[string]any, len(request)+1)
	for k, v := range request {
		out[k] = v
	}
	out["id"] = id
	return out
}

type pirpcProcess struct {
	*streamProcess
	m       *pirpcMapper
	backend PiRPCBackend
	policy  piCompactionPolicy
	// The runner loop owns the settings to restore on an explicit rejection.
	beforeSwitch *piPreviousSettings
	epoch        string
	seq          atomic.Uint64
	worker       bool
	piHome       string
	promptBytes  int

	promptMu      sync.Mutex
	promptCapture piPromptCapture
	// Saved requested effort intent, distinct from the live SDK level:
	// seeded from an explicit StartSpec.Effort, updated only by a
	// positively acknowledged user SetEffort, and never overwritten by
	// live clamping or learned-constraint normalization.
	effortMu           sync.Mutex
	requestedEffort    string
	hasRequestedEffort bool
	degenerationHold   atomic.Bool
	sessionFile        string
}

func (p *pirpcProcess) injectedPromptBytes() int { return p.promptBytes }

var (
	_ workerRecoverer      = (*pirpcProcess)(nil)
	_ conversationResetter = (*pirpcProcess)(nil)
)

func (p *pirpcProcess) processControls() processControls {
	controls := processControls{
		Process:      p,
		steer:        p,
		queuedSteers: p,
		commands:     p,
		turns:        p,
		reset:        p,
		// mode is intentionally nil: lead permission switches restart the
		// process via LifecyclePolicy.RestartLeadOnPermissionChange.
	}
	if p.degenerationHold.Load() {
		controls.steer, controls.queuedSteers, controls.commands, controls.turns = nil, nil, nil, nil
		return controls
	}
	if p.worker {
		controls.reports = p
		controls.recovery = p
	}
	return controls
}

func (p *pirpcProcess) nextKindID(kind string) string {
	return "wspi/" + kind + "/" + p.epoch + "/" + strconv.FormatUint(p.seq.Add(1), 10)
}

func (p *pirpcProcess) call(kind string, req map[string]any) (json.RawMessage, error) {
	return p.callContext(context.Background(), kind, req)
}

func (p *pirpcProcess) callContext(ctx context.Context, kind string, req map[string]any) (json.RawMessage, error) {
	id := p.nextKindID(kind)
	name, _ := req["type"].(string)
	if name == "" {
		name = kind
	}
	return p.requestBodyIDContext(ctx, id, name, req, pirpcRequestTimeout)
}

func (p *pirpcProcess) open(ctx context.Context, spec StartSpec) error {
	raw, err := p.callContext(ctx, "getState", map[string]any{"type": "get_state"})
	if err != nil {
		if (spec.SessionID != "" || spec.SessionFile != "") && (missingNativeSessionMessage(err.Error()) || missingNativeSessionMessage(p.stderr.String())) {
			err = &missingNativeSessionError{cause: fmt.Errorf("%w: %s", err, strings.TrimSpace(pirpcRedact(p.stderr.String(), p.m.fallbackKey)))}
		}
		return fmt.Errorf("get_state: %w", err)
	}
	var state pirpcStateData
	if json.Unmarshal(raw, &state) == nil {
		p.sessionFile = state.SessionFile
	}
	if err := p.policy.open(raw, spec.wsManagedCompaction); err != nil {
		return err
	}
	if !spec.Ephemeral {
		// Best-effort warm of model and thinking-level choices for this slot.
		_, _ = p.callContext(ctx, "models", map[string]any{"type": "get_available_models"})
		_, _ = p.callContext(ctx, "thinking", map[string]any{"type": "get_available_thinking_levels"})
	}
	return nil
}

// Send submits a user turn via `prompt`, or `follow_up` when a turn is already
// active on the Pi RPC stream.
func (p *pirpcProcess) Send(text string) error {
	return p.sendPrompt(context.Background(), text, false)
}

func (p *pirpcProcess) sendPrompt(ctx context.Context, text string, retry bool) error {
	// No closing pre-check here: the embedded streamProcess write path
	// (writeLineContext, reached via callContext) already proves
	// non-acceptance before any write when closing.
	revision := p.invalidatePrompt()
	cmdType := "prompt"
	if !retry && p.m.running() {
		cmdType = "follow_up"
	}
	if cmdType == "prompt" && !retry {
		// Fresh prompts only: follow_up queues onto the running turn and
		// degeneration retries re-send an already-normalized prompt, so
		// neither re-normalizes here.
		if err := p.normalizeEffortBeforePrompt(ctx); err != nil {
			// Normalization runs before the prompt RPC is issued, so its
			// failure proves this prompt was not accepted; the wrapper
			// preserves the original error's message and Is/As chain.
			return sendNotAccepted(err)
		}
	}
	raw, err := p.callContext(ctx, cmdType, map[string]any{"type": cmdType, "message": text})
	if err != nil {
		return err
	}
	if cmdType == "prompt" {
		p.capturePromptResponse(revision, text, raw)
	}
	return nil
}

// sendPromptClaimed re-sends an already-normalized prompt for one effort
// fallback attempt: it claims expectedRevision atomically (a conditional
// invalidatePrompt) instead of advancing the revision unconditionally,
// skips pre-prompt normalization, and re-checks owns plus the claimed
// revision at the stream write lock via the admission context.
func (p *pirpcProcess) sendPromptClaimed(ctx context.Context, text string, expectedRevision uint64, owns func() bool) error {
	revision, ok := p.claimPromptRevision(expectedRevision)
	if !ok {
		return errPiPromptRevisionStale
	}
	if owns != nil {
		actx, cancel := context.WithCancel(ctx)
		defer cancel()
		ctx = piPromptAdmissionContext{Context: actx, cancel: cancel, owns: func() bool {
			return p.promptSnapshot().revision == revision && owns()
		}}
	}
	raw, err := p.callContext(ctx, "prompt", map[string]any{"type": "prompt", "message": text})
	if err != nil {
		return err
	}
	p.capturePromptResponse(revision, text, raw)
	return nil
}

// Reset clears the conversation in-stream with Pi's `new_session` RPC so an
// ephemeral pool slot can serve the next call warm. Under --no-session Pi keeps
// the fresh session in memory, so no session file is written. Any failure (a
// `success:false` response, `cancelled:true` from an extension veto, a dead
// process, ctx end) is returned; the pool then restarts the slot cold.
func (p *pirpcProcess) Reset(ctx context.Context) error {
	p.invalidatePrompt()
	raw, err := p.callContext(ctx, "newSession", map[string]any{"type": "new_session"})
	if err != nil {
		return fmt.Errorf("new_session: %w", err)
	}
	var data struct {
		Cancelled bool `json:"cancelled"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &data); err != nil {
			return fmt.Errorf("parse new_session: %w", err)
		}
	}
	if data.Cancelled {
		return errors.New("new_session was cancelled")
	}
	return nil
}

func (p *pirpcProcess) Steer(text string) error {
	p.invalidatePrompt()
	if p.degenerationHold.Load() {
		return errors.New("pi-rpc backend: degeneration recovery in progress")
	}
	if !p.worker {
		_, err := p.call("steer", map[string]any{"type": "steer", "message": text})
		return err
	}
	id := p.nextKindID("workerSteer")
	return p.writeLine(map[string]any{"id": id, "type": "steer", "message": text})
}

func (p *pirpcProcess) ClearSteered() error {
	_, err := p.call("clearQueue", map[string]any{"type": "clear_queue"})
	return err
}

func (p *pirpcProcess) Interrupt() error {
	// Pi may settle the turn before it answers abort. Register before writing,
	// and roll back only this dispatch if the RPC fails across a turn change.
	id := p.nextKindID("abort")
	p.m.mu.Lock()
	if p.m.abortIDs == nil {
		p.m.abortIDs = make(map[string]struct{})
	}
	p.m.abortIDs[id] = struct{}{}
	p.m.mu.Unlock()
	_, err := p.requestBodyID(id, "abort", map[string]any{"type": "abort"}, pirpcRequestTimeout)
	if err != nil {
		p.m.mu.Lock()
		delete(p.m.abortIDs, id)
		p.m.mu.Unlock()
	}
	return err
}

// SetModel parses `<provider>/<modelId>` on the first `/` via strings.Cut so
// nested provider model IDs (e.g. `openrouter/anthropic/claude-3.7-sonnet`)
// pass provider and modelId losslessly to Pi's `set_model` RPC.
func (p *pirpcProcess) SetModel(model string) error {
	provider, modelID, ok := parsePiRPCModelSpec(model)
	if !ok {
		return ErrUnsupported
	}
	if provider == "openrouter" && !validOpenRouterID(modelID) {
		return errPiModelRejected
	}
	metadata := p.backend.modelMetadata(context.Background(), p.piHome, provider, modelID)
	req := map[string]any{"type": "set_model", "provider": provider, "modelId": modelID}
	if metadata != nil {
		if !validPiModelMetadata(metadata) || metadata.ID != modelID {
			return errors.New("pi-rpc backend: invalid selection metadata")
		}
		req["modelMetadata"] = metadata
	}
	// The reader must commit the acknowledged selection before the next
	// message can be mapped. Never hold its lock during discovery or I/O.
	id := p.nextKindID("setModel")
	p.m.mu.Lock()
	if p.m.pendingModel != nil {
		p.m.mu.Unlock()
		return errors.New("pi-rpc backend: model selection in progress")
	}
	p.m.pendingModel = &piModelRequest{id, provider, modelID, metadata}
	p.m.mu.Unlock()
	_, err := p.requestBodyID(id, "set_model", req, pirpcRequestTimeout)
	p.m.mu.Lock()
	p.m.pendingModel = nil
	p.m.mu.Unlock()
	return err
}

func parsePiRPCModelSpec(model string) (provider, modelID string, ok bool) {
	model = strings.TrimSpace(model)
	provider, modelID, found := strings.Cut(model, "/")
	if !found || strings.TrimSpace(provider) == "" || strings.TrimSpace(modelID) == "" {
		return "", "", false
	}
	return strings.TrimSpace(provider), strings.TrimSpace(modelID), true
}

// SetEffort records the user's requested intent only on a positive
// acknowledgement: the live level follows the SDK's clamped result,
// while the intent stays exactly what the user asked for.
func (p *pirpcProcess) SetEffort(effort string) error {
	if strings.TrimSpace(effort) == "" {
		return ErrUnsupported
	}
	if err := p.setLiveEffort(context.Background(), effort); err != nil {
		return err
	}
	p.noteRequestedEffort(effort)
	return nil
}

func (p *pirpcProcess) RunCommand(cmd wsinbox.Command) error {
	p.invalidatePrompt()
	if cmd.Name != "compact" {
		return ErrUnsupported
	}
	req := map[string]any{"type": "compact"}
	if args := strings.TrimSpace(cmd.Args); args != "" {
		req["customInstructions"] = args
	}
	_, err := p.call("compact", req)
	return err
}

func (p *pirpcProcess) TurnRunning() (bool, error) {
	raw, err := p.call("getState", map[string]any{"type": "get_state"})
	if err != nil {
		return false, err
	}
	var st pirpcStateData
	if err := json.Unmarshal(raw, &st); err != nil {
		return false, fmt.Errorf("parse get_state: %w", err)
	}
	// Align with pirpcMapper.inTurn: standalone compaction emits KindCompact, not
	// TurnEnd, so reporting IsCompacting here would wedge wrapHold after replay.
	return st.IsStreaming, nil
}

// recoveryReply reads Pi's saved RPC messages only after get_state says idle.
// The final message must be an assistant result, not an unfinished tool call.
func (p *pirpcProcess) recoveryReply(startedAt int64) (string, string, []string, error) {
	message, end, taken, err := p.recoveryTurn(startedAt)
	return message, end.TurnError, taken, err
}

// Keep a native, diagnostic-free abort distinct from a successful reply.
// Only the runner can validate a restored cut after the RPC returns.
func (p *pirpcProcess) recoveryTurn(startedAt int64) (string, Event, []string, error) {
	body, err := p.call("getMessages", map[string]any{"type": "get_messages"})
	if err != nil {
		return "", Event{}, nil, err
	}
	var data struct {
		Messages []pirpcMessage `json:"messages"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		return "", Event{}, nil, err
	}
	if len(data.Messages) == 0 {
		return "", Event{}, nil, fmt.Errorf("no saved final assistant message after a replay gap")
	}
	last := data.Messages[len(data.Messages)-1]
	if startedAt == 0 || last.Timestamp < startedAt || last.Role != "assistant" ||
		(last.StopReason != "stop" && last.StopReason != "error" && last.StopReason != "aborted") {
		return "", Event{}, nil, fmt.Errorf("saved messages do not identify a final assistant result after a replay gap")
	}
	var taken []string
	var failure string
	var supersededAt int64
	for _, message := range data.Messages {
		if message.Timestamp < startedAt {
			continue
		}
		switch message.Role {
		case "user":
			if text := extractPiRPCContentText(message.Content); text != "" {
				taken = append(taken, text)
			}
			failure, supersededAt = "", message.Timestamp
		case "assistant":
			if message.successfulStep() {
				failure, supersededAt = "", message.Timestamp
				continue
			}
			diagnostic := strings.TrimSpace(message.ErrorMessage)
			if failure == "" && diagnostic != "" && piAbortAttribution(diagnostic, false, true) == "" {
				failure = diagnostic
			}
		}
	}
	end := Event{TurnError: strings.TrimSpace(last.ErrorMessage)}
	if end.TurnError == "" {
		switch last.StopReason {
		case "error":
			end.TurnError = "turn failed"
		case "aborted":
			end.TurnReason = wslive.TurnAborted
		}
	}
	// An abort may be the last saved message even when the provider
	// already failed. The ring may also end before agent_settled can
	// transfer the mapper's pending diagnostic to the runner.
	if end.TurnReason == wslive.TurnAborted || piAbortAttribution(end.TurnError, false, true) != "" {
		if failure == "" {
			failure = p.m.pendingCutFailure(startedAt, supersededAt)
		}
		if failure != "" {
			end.TurnError, end.TurnReason = failure, ""
		}
	}
	return extractPiRPCContentText(last.Content), end, taken, nil
}

// SessionStats queries Pi's `get_session_stats` RPC directly.
func (p *pirpcProcess) SessionStats(ctx context.Context) (json.RawMessage, error) {
	return p.callContext(ctx, "stats", map[string]any{"type": "get_session_stats"})
}

// AvailableModels queries Pi's `get_available_models` RPC directly.
// Returned choices are fresh copies projected through the learned
// constraints for their own endpoints; the raw levels they carry stay
// immutable for later re-derivation.
func (p *pirpcProcess) AvailableModels(ctx context.Context) ([]ModelChoice, error) {
	raw, err := p.callContext(ctx, "models", map[string]any{"type": "get_available_models"})
	if err != nil {
		return nil, err
	}
	models, providerDefault := parsePiRPCModelsEx(raw)
	stampPiOpenRouterDefault(models, providerDefault)
	return p.backend.refreshModelEfforts(models), nil
}

// AvailableThinkingLevels queries Pi's `get_available_thinking_levels` RPC directly.
// Only the returned live list is filtered by the selected model's
// learned constraints; the raw SDK levels recorded for the inventory
// cache by the mapper stay unfiltered.
func (p *pirpcProcess) AvailableThinkingLevels(ctx context.Context) ([]string, error) {
	raw, err := p.callContext(ctx, "thinking", map[string]any{"type": "get_available_thinking_levels"})
	if err != nil {
		return nil, err
	}
	levels := parsePiRPCThinkingLevels(raw)
	key, _, _ := p.effortSnapshot()
	return p.backend.efforts.filter(key, levels), nil
}

func checkPiResumeFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return &missingNativeSessionError{cause: fmt.Errorf("read Pi session file: %w", err)}
	}
	defer f.Close()
	// A session header proves that this is a readable persisted transcript.
	var header struct {
		Type string `json:"type"`
	}
	if err := json.NewDecoder(f).Decode(&header); err != nil {
		return &missingNativeSessionError{cause: fmt.Errorf("read Pi session header: %w", err)}
	}
	if header.Type != "session" {
		return &missingNativeSessionError{cause: errors.New("Pi session header missing")}
	}
	return nil
}

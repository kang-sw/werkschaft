package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsharnessenv"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

// pirpcRequestTimeout bounds Pi RPC control responses.
var pirpcRequestTimeout = 30 * time.Second

// pirpcEnv scrubs parent harness identities, disables telemetry and version
// checks, binds PI_CODING_AGENT_DIR to the active account slot when supplied,
// and injects the daemon's HTTP MCP URL and bearer token strictly via env
// (never argv or disk). PI_OFFLINE is intentionally never set.
func pirpcEnv(spec StartSpec) []string {
	set := map[string]string{
		"PI_SKIP_VERSION_CHECK": "1",
		"PI_TELEMETRY":          "0",
	}
	if spec.Lead != nil {
		for name, value := range spec.Lead.Env {
			set[name] = value
		}
	}
	keep := map[string]bool{}
	if dir := strings.TrimSpace(spec.AccountConfigDir); dir != "" {
		set["PI_CODING_AGENT_DIR"] = filepath.Clean(dir)
	} else {
		keep["PI_CODING_AGENT_DIR"] = true
	}
	if spec.MCPSession != nil {
		if spec.MCPSession.URL != "" {
			set[EnvMCPSessionURL] = spec.MCPSession.URL
		}
		if spec.MCPSession.Token != "" {
			set[EnvMCPSessionToken] = spec.MCPSession.Token
		}
	}
	drop := []string{"CLAUDE", "CODEX_", "PI_", "ORCA_", "WS_PI_"}
	return harnessEnv(wsharnessenv.Drop(spec.Env), drop, keep, set)
}

func pirpcHomeFromEnv(env []string) string {
	for _, kv := range env {
		if val, ok := strings.CutPrefix(kv, "PI_CODING_AGENT_DIR="); ok && strings.TrimSpace(val) != "" {
			return filepath.Clean(strings.TrimSpace(val))
		}
	}
	return normalizePiRPCHomeKey("")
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
	if model := strings.TrimSpace(spec.Model); model != "" {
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
	if spec.Ephemeral {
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

// Start launches a managed Pi RPC process or reattaches to an existing holder.
// When b.Command is unset and the managed runtime is missing, Start fails
// closed without triggering any automatic download.
func (b PiRPCBackend) Start(ctx context.Context, spec StartSpec) (Process, error) {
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
	if !attach && !spec.Ephemeral && spec.MCPSession == nil {
		return nil, errors.New("pi-rpc backend: the daemon's HTTP MCP route is required; no session was started without ws tools")
	}

	// Validate only cold resumes; an existing holder already owns its session.
	if !attach && !spec.Ephemeral && spec.SessionFile != "" {
		if err := checkPiResumeFile(spec.SessionFile); err != nil {
			return nil, err
		}
	}
	mgr := b.runtimeManager()
	var (
		command string
		pre     []string
		err     error
	)
	if b.Command != "" {
		command, pre, err = harnessCommandFor(b.Command, "pi", spec.lookPath, spec.binaryResolver)
		if err != nil {
			return nil, fmt.Errorf("pi-rpc backend: %w", err)
		}
	} else {
		st := mgr.Status()
		if !st.Installed || st.BinaryPath == "" {
			return nil, errors.New("pi-rpc backend: managed Pi runtime is not installed")
		}
		if _, statErr := os.Stat(st.BinaryPath); statErr != nil {
			return nil, fmt.Errorf("pi-rpc backend: managed Pi runtime is not installed: %w", statErr)
		}
		command = st.BinaryPath
	}

	var bridgePath string
	if !spec.Ephemeral {
		bridgePath, err = mgr.BridgePath()
		if err != nil {
			return nil, fmt.Errorf("pi-rpc backend: extract bridge extension: %w", err)
		}
	}

	spec.AccountConfigDir = b.resolvedAccountConfigDir(spec)
	env := pirpcEnv(spec)
	piHome := pirpcHomeFromEnv(env)
	args := append(pre, pirpcArgs(spec, bridgePath)...)
	cmd := exec.Command(command, args...)
	cmd.Dir = spec.workDir()
	cmd.Env = env

	mapper := newPiRPCMapper(spec.SessionID, piHome, spec.Lead == nil)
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
		epoch:         newMCPToken(),
		worker:        spec.Lead == nil,
		piHome:        piHome,
		promptBytes:   promptBytes,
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
	m           *pirpcMapper
	epoch       string
	seq         atomic.Uint64
	worker      bool
	piHome      string
	promptBytes int
}

func (p *pirpcProcess) injectedPromptBytes() int { return p.promptBytes }

var (
	_ workerRecoverer      = (*pirpcProcess)(nil)
	_ conversationResetter = (*pirpcProcess)(nil)
)

func (p *pirpcProcess) processControls() processControls {
	controls := processControls{
		Process:  p,
		steer:    p,
		commands: p,
		turns:    p,
		reset:    p,
		// mode is intentionally nil: lead permission switches restart the
		// process via LifecyclePolicy.RestartLeadOnPermissionChange.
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
	if _, err := p.callContext(ctx, "getState", map[string]any{"type": "get_state"}); err != nil {
		if (spec.SessionID != "" || spec.SessionFile != "") && (missingNativeSessionMessage(err.Error()) || missingNativeSessionMessage(p.stderr.String())) {
			err = &missingNativeSessionError{cause: fmt.Errorf("%w: %s", err, strings.TrimSpace(p.stderr.String()))}
		}
		return fmt.Errorf("get_state: %w", err)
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
	cmdType := "prompt"
	if p.m.running() {
		cmdType = "follow_up"
	}
	_, err := p.call(cmdType, map[string]any{"type": cmdType, "message": text})
	return err
}

// Reset clears the conversation in-stream with Pi's `new_session` RPC so an
// ephemeral pool slot can serve the next call warm. Under --no-session Pi keeps
// the fresh session in memory, so no session file is written. Any failure (a
// `success:false` response, `cancelled:true` from an extension veto, a dead
// process, ctx end) is returned; the pool then restarts the slot cold.
func (p *pirpcProcess) Reset(ctx context.Context) error {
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
	_, err := p.call("abort", map[string]any{"type": "abort"})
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
	_, err := p.call("setModel", map[string]any{
		"type":     "set_model",
		"provider": provider,
		"modelId":  modelID,
	})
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

func (p *pirpcProcess) SetEffort(effort string) error {
	effort = strings.TrimSpace(effort)
	if effort == "" {
		return ErrUnsupported
	}
	_, err := p.call("setThinking", map[string]any{
		"type":  "set_thinking_level",
		"level": effort,
	})
	return err
}

func (p *pirpcProcess) RunCommand(cmd wsinbox.Command) error {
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
	body, err := p.call("getMessages", map[string]any{"type": "get_messages"})
	if err != nil {
		return "", "", nil, err
	}
	var data struct {
		Messages []pirpcMessage `json:"messages"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		return "", "", nil, err
	}
	if len(data.Messages) == 0 {
		return "", "", nil, fmt.Errorf("no saved final assistant message after a replay gap")
	}
	last := data.Messages[len(data.Messages)-1]
	if startedAt == 0 || last.Timestamp < startedAt || last.Role != "assistant" ||
		(last.StopReason != "stop" && last.StopReason != "error" && last.StopReason != "aborted") {
		return "", "", nil, fmt.Errorf("saved messages do not identify a final assistant result after a replay gap")
	}
	var taken []string
	for _, message := range data.Messages {
		if message.Role == "user" && message.Timestamp >= startedAt {
			if text := extractPiRPCContentText(message.Content); text != "" {
				taken = append(taken, text)
			}
		}
	}
	turnErr := ""
	switch last.StopReason {
	case "error":
		turnErr = strings.TrimSpace(last.ErrorMessage)
		if turnErr == "" {
			turnErr = "turn failed"
		}
	case "aborted":
		turnErr = strings.TrimSpace(last.ErrorMessage)
	}
	return extractPiRPCContentText(last.Content), turnErr, taken, nil
}

// SessionStats queries Pi's `get_session_stats` RPC directly.
func (p *pirpcProcess) SessionStats(ctx context.Context) (json.RawMessage, error) {
	return p.callContext(ctx, "stats", map[string]any{"type": "get_session_stats"})
}

// AvailableModels queries Pi's `get_available_models` RPC directly.
func (p *pirpcProcess) AvailableModels(ctx context.Context) ([]ModelChoice, error) {
	raw, err := p.callContext(ctx, "models", map[string]any{"type": "get_available_models"})
	if err != nil {
		return nil, err
	}
	return parsePiRPCModels(raw), nil
}

// AvailableThinkingLevels queries Pi's `get_available_thinking_levels` RPC directly.
func (p *pirpcProcess) AvailableThinkingLevels(ctx context.Context) ([]string, error) {
	raw, err := p.callContext(ctx, "thinking", map[string]any{"type": "get_available_thinking_levels"})
	if err != nil {
		return nil, err
	}
	return parsePiRPCThinkingLevels(raw), nil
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

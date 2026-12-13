package wsagent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsexec"
)

// codexModelProbeTimeout bounds a single pre-chat codex app-server
// initialize + model/list probe. Package tests may override it and
// codexProbeNow for deterministic timing.
var (
	codexModelProbeTimeout = 9 * time.Second
	codexProbeNow          = time.Now
)

const (
	codexProbeInitID   = "wsc/init/probe/1"
	codexProbeModelsID = "wsc/models/probe/2"
)

type codexProbeKey struct {
	home       string
	binary     string
	generation uint64
}

type codexProbeEntry struct {
	models  []ModelChoice
	efforts []string
	err     error
	at      time.Time
}

type codexProbeFlight struct {
	done        chan struct{}
	cancel      context.CancelFunc
	waiters     int
	clearSeq    uint64
	aborted     bool
	invalidated bool

	models  []ModelChoice
	efforts []string
	err     error
}

var codexProbeCache struct {
	mu          sync.Mutex
	entries     map[codexProbeKey]codexProbeEntry
	inflight    map[codexProbeKey]*codexProbeFlight
	clearSeq    uint64
	clearAllSeq uint64
	homeClear   map[string]uint64
}

func codexProbeClearSeqLocked(home string) uint64 {
	if seq, ok := codexProbeCache.homeClear[home]; ok && seq > codexProbeCache.clearAllSeq {
		return seq
	}
	return codexProbeCache.clearAllSeq
}

func clearCodexProbeCache(homeKey string, clearAll bool) {
	codexProbeCache.mu.Lock()
	defer codexProbeCache.mu.Unlock()
	codexProbeCache.clearSeq++
	seq := codexProbeCache.clearSeq
	if clearAll {
		codexProbeCache.clearAllSeq = seq
		clear(codexProbeCache.entries)
		clear(codexProbeCache.homeClear)
		for k, f := range codexProbeCache.inflight {
			f.invalidated = true
			f.aborted = true
			f.cancel()
			delete(codexProbeCache.inflight, k)
		}
		return
	}
	if codexProbeCache.homeClear == nil {
		codexProbeCache.homeClear = map[string]uint64{}
	}
	codexProbeCache.homeClear[homeKey] = seq
	for k := range codexProbeCache.entries {
		if k.home == homeKey {
			delete(codexProbeCache.entries, k)
		}
	}
	for k, f := range codexProbeCache.inflight {
		if k.home == homeKey {
			f.invalidated = true
			f.aborted = true
			f.cancel()
			delete(codexProbeCache.inflight, k)
		}
	}
}

func codexResolvedBinaryExists(command string, resolved wsexec.ResolveResult) bool {
	command = strings.TrimSpace(command)
	if command == "" {
		return false
	}
	// Full/relative paths (including Windows unwrapped node.exe or native binaries
	// returned by cmdShimArgv / harnessBinaryResolver) are verified on disk.
	if filepath.Base(command) != command {
		return fileExists(command)
	}
	// Search using the resolved child environment PATH (not only the daemon's
	// startup PATH) so fresh-install binary directories stay discoverable.
	childEnv := harnessBinaryEnvironment(environ(), resolved)
	if findCommandInEnvPATH(command, childEnv, hostWindows) != "" {
		return true
	}
	_, err := lookPath(command)
	return err == nil
}

func findCommandInEnvPATH(command string, env []string, windows bool) string {
	var pathVal, pathExt string
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if strings.EqualFold(k, "PATH") {
			pathVal = v
		} else if windows && strings.EqualFold(k, "PATHEXT") {
			pathExt = v
		}
	}
	if pathVal == "" {
		return ""
	}
	exts := []string{""}
	if windows && filepath.Ext(command) == "" {
		if pathExt == "" {
			pathExt = ".COM;.EXE;.BAT;.CMD"
		}
		for _, ext := range strings.Split(pathExt, ";") {
			ext = strings.TrimSpace(ext)
			if ext != "" {
				exts = append(exts, ext)
			}
		}
	}
	for _, dir := range filepath.SplitList(pathVal) {
		if dir == "" {
			continue
		}
		for _, ext := range exts {
			candidate := filepath.Join(dir, command+ext)
			if fileExists(candidate) {
				return candidate
			}
		}
	}
	return ""
}

func codexProbeBinaryKey(command string, pre []string, resolved wsexec.ResolveResult) string {
	var b strings.Builder
	b.WriteString(command)
	for _, arg := range pre {
		b.WriteByte(0)
		b.WriteString(arg)
	}
	b.WriteByte(0)
	b.WriteString(resolved.Path)
	return b.String()
}

// probeCodexChoicesContext runs or reuses a bounded single-flight one-shot
// codex app-server handshake (initialize -> initialized -> model/list) when
// home has valid credentials and a resolved Codex binary exists.
// The boolean result reports whether preconditions held and probing was eligible.
func (b CodexBackend) probeCodexChoicesContext(ctx context.Context, home string) ([]ModelChoice, []string, bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	for {
		if home == "" || codexSlotAuthPreflight(home) != nil {
			return nil, nil, false, nil
		}
		command, pre, resolvedBinary, err := registeredHarnessCommand(b.Command, BackendCodex)
		if err != nil || !codexResolvedBinaryExists(command, resolvedBinary) {
			return nil, nil, false, nil
		}
		if err := ctx.Err(); err != nil {
			return nil, nil, true, err
		}

		key := codexProbeKey{
			home:       home,
			binary:     codexProbeBinaryKey(command, pre, resolvedBinary),
			generation: binaryGeneration.Load(),
		}

		now := codexProbeNow()
		codexProbeCache.mu.Lock()
		if entry, ok := codexProbeCache.entries[key]; ok {
			ttl := choicesTTL
			if entry.err != nil {
				ttl = choicesFailTTL
			}
			if now.Sub(entry.at) < ttl {
				codexProbeCache.mu.Unlock()
				return slices.Clone(entry.models), slices.Clone(entry.efforts), true, entry.err
			}
			delete(codexProbeCache.entries, key)
		}

		f := codexProbeCache.inflight[key]
		if f != nil {
			f.waiters++
		} else {
			probeCtx, cancel := context.WithTimeout(context.Background(), codexModelProbeTimeout)
			f = &codexProbeFlight{
				done:     make(chan struct{}),
				cancel:   cancel,
				waiters:  1,
				clearSeq: codexProbeClearSeqLocked(home),
			}
			if codexProbeCache.inflight == nil {
				codexProbeCache.inflight = map[codexProbeKey]*codexProbeFlight{}
			}
			codexProbeCache.inflight[key] = f
			go runCodexProbeFlight(key, f, probeCtx, cancel, command, pre, resolvedBinary, home)
		}
		codexProbeCache.mu.Unlock()

		select {
		case <-f.done:
			codexProbeCache.mu.Lock()
			invalidated := f.invalidated
			codexProbeCache.mu.Unlock()
			if invalidated && ctx.Err() == nil {
				// Retry against the current cache/generation rather than
				// surfacing a transient cancellation from Refresh invalidation.
				continue
			}
			return slices.Clone(f.models), slices.Clone(f.efforts), true, f.err
		case <-ctx.Done():
			codexProbeCache.mu.Lock()
			f.waiters--
			lastWaiter := f.waiters == 0
			if lastWaiter {
				f.aborted = true
				if codexProbeCache.inflight[key] == f {
					delete(codexProbeCache.inflight, key)
				}
				f.cancel()
			}
			codexProbeCache.mu.Unlock()
			if lastWaiter {
				<-f.done
			}
			return nil, nil, true, ctx.Err()
		}
	}
}

func runCodexProbeFlight(
	key codexProbeKey,
	f *codexProbeFlight,
	probeCtx context.Context,
	cancel context.CancelFunc,
	command string,
	pre []string,
	resolvedBinary wsexec.ResolveResult,
	home string,
) {
	defer cancel()

	models, efforts, err := runCodexModelProbe(probeCtx, command, pre, resolvedBinary, home)
	f.models = models
	f.efforts = efforts
	f.err = err

	codexProbeCache.mu.Lock()
	if codexProbeCache.inflight[key] == f {
		delete(codexProbeCache.inflight, key)
	}
	if !f.aborted && codexProbeClearSeqLocked(key.home) == f.clearSeq {
		if codexProbeCache.entries == nil {
			codexProbeCache.entries = map[codexProbeKey]codexProbeEntry{}
		}
		codexProbeCache.entries[key] = codexProbeEntry{
			models:  slices.Clone(models),
			efforts: slices.Clone(efforts),
			err:     err,
			at:      codexProbeNow(),
		}
	}
	codexProbeCache.mu.Unlock()
	close(f.done)
}

func runCodexModelProbe(
	ctx context.Context,
	command string,
	pre []string,
	resolvedBinary wsexec.ResolveResult,
	home string,
) ([]ModelChoice, []string, error) {
	env := codexEnv(StartSpec{Env: environ(), AccountConfigDir: home})
	args := append(slices.Clone(pre), "app-server", "-c", "features.apps=false", "-c", "features.plugins=false")
	for _, name := range codexUserMCPServerNames(env) {
		if isCodexBareTOMLKey(name) {
			args = append(args, "-c", "mcp_servers."+name+".enabled=false")
		}
	}

	cmd := wsexec.HideWindow(exec.CommandContext(ctx, command, args...))
	cmd.Dir = os.TempDir()
	cmd.Env = harnessBinaryEnvironment(env, resolvedBinary)
	configureOneShotCmd(cmd)
	cmd.Cancel = func() error {
		if cmd.Process != nil {
			return execjob.KillTree(cmd.Process.Pid)
		}
		return nil
	}
	cmd.WaitDelay = oneShotWaitDelay

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, nil, err
	}

	cleanShutdown := false
	defer func() {
		_ = stdin.Close()
		if cleanShutdown {
			waitDone := make(chan error, 1)
			go func() {
				waitDone <- cmd.Wait()
			}()
			timer := time.NewTimer(oneShotWaitDelay)
			select {
			case <-waitDone:
				timer.Stop()
			case <-timer.C:
				if cmd.Process != nil {
					_ = execjob.KillTree(cmd.Process.Pid)
				}
				<-waitDone
			}
			return
		}
		if cmd.Process != nil {
			_ = execjob.KillTree(cmd.Process.Pid)
		}
		_ = cmd.Wait()
	}()

	if err := writeCodexProbeLine(stdin, map[string]any{
		"id":     codexProbeInitID,
		"method": "initialize",
		"params": map[string]any{
			"clientInfo":   map[string]any{"name": "ws", "version": codexWorkerClientVersion},
			"capabilities": map[string]any{"experimentalApi": true},
		},
	}); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, nil, ctxErr
		}
		return nil, nil, fmt.Errorf("codex initialize write: %w", err)
	}

	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64<<10), 16<<20)

	initMsg, err := readCodexProbeResponse(ctx, sc, stdin, codexProbeInitID, "initialize")
	if err != nil {
		return nil, nil, err
	}
	if initMsg.Error != nil {
		return nil, nil, fmt.Errorf("codex initialize: %w", codexErrorToRPC(initMsg.Error))
	}

	if err := writeCodexProbeLine(stdin, map[string]any{"method": "initialized"}); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, nil, ctxErr
		}
		return nil, nil, fmt.Errorf("codex initialized write: %w", err)
	}
	if err := writeCodexProbeLine(stdin, map[string]any{
		"id":     codexProbeModelsID,
		"method": "model/list",
		"params": map[string]any{},
	}); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, nil, ctxErr
		}
		return nil, nil, fmt.Errorf("codex model/list write: %w", err)
	}

	listMsg, err := readCodexProbeResponse(ctx, sc, stdin, codexProbeModelsID, "model/list")
	if err != nil {
		return nil, nil, err
	}
	if listMsg.Error != nil {
		return nil, nil, fmt.Errorf("codex model/list: %w", codexErrorToRPC(listMsg.Error))
	}

	models, efforts, ok := parseCodexProbeModels(listMsg.Result)
	if !ok {
		return nil, nil, errors.New("codex model/list returned malformed result")
	}
	cleanShutdown = true
	if len(models) == 0 {
		return nil, nil, errors.New("codex model/list returned no visible models")
	}
	return models, efforts, nil
}

func writeCodexProbeLine(w io.Writer, msg any) error {
	line, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	line = append(line, '\n')
	_, err = w.Write(line)
	return err
}

func readCodexProbeResponse(ctx context.Context, sc *bufio.Scanner, stdin io.Writer, targetID, stage string) (codexWire, error) {
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var msg codexWire
		if json.Unmarshal([]byte(line), &msg) != nil {
			continue
		}
		if msg.Method != "" {
			// Decline unexpected server requests rather than leaving the server waiting.
			if len(compactRaw(msg.ID)) > 0 {
				_ = writeCodexProbeLine(stdin, map[string]any{
					"id": msg.ID,
					"error": map[string]any{
						"code":    -32601,
						"message": "method not found",
					},
				})
			}
			continue
		}
		if rawString(msg.ID) == targetID {
			return msg, nil
		}
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return codexWire{}, ctxErr
	}
	if err := sc.Err(); err != nil {
		return codexWire{}, fmt.Errorf("codex %s read: %w", stage, err)
	}
	return codexWire{}, fmt.Errorf("codex app-server exited before completing %s", stage)
}

func parseCodexProbeModels(raw json.RawMessage) ([]ModelChoice, []string, bool) {
	var r struct {
		Data []struct {
			Model   string `json:"model"`
			Hidden  bool   `json:"hidden"`
			Efforts []struct {
				Effort string `json:"reasoningEffort"`
			} `json:"supportedReasoningEfforts"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &r) != nil || r.Data == nil {
		return nil, nil, false
	}
	var models []ModelChoice
	var efforts []string
	for _, model := range r.Data {
		if model.Hidden || !modelPattern.MatchString(model.Model) {
			continue
		}
		thinking := len(model.Efforts) > 0
		if idx := slices.IndexFunc(models, func(m ModelChoice) bool { return m.ID == model.Model }); idx >= 0 {
			if thinking && (models[idx].Thinking == nil || !*models[idx].Thinking) {
				models[idx].Thinking = &thinking
			}
		} else {
			models = append(models, ModelChoice{ID: model.Model, Thinking: &thinking})
		}
		for _, effort := range model.Efforts {
			if effort.Effort != "" && !slices.Contains(efforts, effort.Effort) {
				efforts = append(efforts, effort.Effort)
			}
		}
	}
	sortCodexEfforts(efforts)
	return models, efforts, true
}

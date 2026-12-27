package wsagent

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsexec"
	"github.com/kang-sw/devenv/internal/wspiruntime"
)

const (
	// BackendPiRPC is the bundled Pi SDK backend.
	BackendPiRPC = "pi-rpc"
	// LeadProfilePiRPC names the builtin hosted Pi RPC lead profile.
	LeadProfilePiRPC = "lead-pi-rpc"
	// pirpcBridgeClientName is the exact MCP clientInfo.name advertised by the
	// bundled SDK bridge.
	pirpcBridgeClientName = "ws-pi-rpc-bridge"
)

//go:embed instructions/agent-worker-pi-rpc.md
var pirpcWorkerText string

func init() {
	builtinInstructionTexts[AgentWorkerProfile(BackendPiRPC)] = pirpcWorkerText
}

var (
	_ registrationBackend       = PiRPCBackend{}
	_ compactCutAttributor      = PiRPCBackend{}
	_ ChoiceLister              = PiRPCBackend{}
	_ slotHomeBinder            = PiRPCBackend{}
	_ workerSetup               = PiRPCBackend{}
	_ piRuntimeBinder           = PiRPCBackend{}
	_ credentialAware           = PiRPCBackend{}
	_ openRouterFallbackBackend = PiRPCBackend{}
)

// PiRPCBackend drives one Pi SDK session over a virtual or dedicated pipe.
// Hosted leads and workers run under a holder, matching Claude, Codex, and Agy.
type PiRPCBackend struct {
	// Runtime is bound by the daemon. An unbound registration performs no
	// system discovery until an explicit standalone request.
	Runtime *wspiruntime.Manager
	// Command overrides the executable path in tests.
	Command string
	// ResolveHome returns the active slot's resolved PI_CODING_AGENT_DIR for
	// model/thinking-level cache lookups. Nil falls back to the D10 resolver.
	ResolveHome func() string
	// Tests can inject an isolated catalog. Command stand-ins stay offline by default.
	catalog *openRouterCatalog
	// efforts holds learned per-endpoint thinking-level constraints. It is
	// created by registration (and preserved by every backend copy, including
	// WithPiRuntime) and bound to the metadata store by Runner.SetMeta. A nil
	// cache (a directly constructed backend) makes every effort read a no-op.
	efforts *piEffortCache
	// credentials and credentialStatus are bound by WithProviderCredentials to
	// supply the shared OpenRouter fallback key in memory without touching
	// auth.json or child process environments.
	credentials      wscred.Source
	credentialStatus func(provider string) (bool, error)
}

func (PiRPCBackend) ownsCompactAbort(diagnostic string, observed, replay bool) bool {
	return piAbortAttribution(diagnostic, observed, replay) != ""
}

func (p *pirpcProcess) matchesCompactCut(req *compactRequest, afterSeq uint64) bool {
	p.m.mu.Lock()
	defer p.m.mu.Unlock()
	return p.m.reattachedCut == (piReattachedCut{request: req, afterSeq: afterSeq})
}

// WithPiRuntime binds a shared managed Pi runtime manager to registered
// backends that accept one (piRuntimeBinder).
func WithPiRuntime(registrations map[string]BackendRegistration, mgr *wspiruntime.Manager) map[string]BackendRegistration {
	if mgr == nil {
		return registrations
	}
	for name, reg := range registrations {
		if binder, ok := reg.Backend.(piRuntimeBinder); ok {
			reg.Backend = binder.withPiRuntime(mgr)
			registrations[name] = reg
		}
	}
	return registrations
}

func (b PiRPCBackend) withPiRuntime(mgr *wspiruntime.Manager) Backend {
	if mgr == nil {
		return b
	}
	b.Runtime = mgr
	if b.efforts == nil {
		b.efforts = newPiEffortCache()
	}
	return b
}

func (b PiRPCBackend) withSlotHomeResolver(resolve func() string) Backend {
	if b.ResolveHome != nil || resolve == nil {
		return b
	}
	b.ResolveHome = resolve
	return b
}

func (b PiRPCBackend) withProviderCredentials(source wscred.Source, status func(provider string) (bool, error)) Backend {
	b.credentials = source
	b.credentialStatus = status
	return b
}

// openRouterFallbackSecret reads the shared OpenRouter API key from the
// in-memory credential store. Returns a zero Secret when unconfigured or
// unavailable; never logs or mutates on-disk auth files.
func (b PiRPCBackend) openRouterFallbackSecret(ctx context.Context) wscred.Secret {
	if b.credentials == nil {
		return wscred.Secret{}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cred, err := b.credentials.Credential(ctx, wscred.Request{Provider: wscred.ProviderOpenRouter})
	if err != nil {
		return wscred.Secret{}
	}
	key := strings.TrimSpace(cred.Secret.Reveal())
	if key == "" {
		return wscred.Secret{}
	}
	return wscred.NewSecret(key)
}

func (b PiRPCBackend) hasSharedOpenRouterKey() bool {
	if b.credentials != nil {
		return !b.openRouterFallbackSecret(context.Background()).IsZero()
	}
	if b.credentialStatus != nil {
		ok, err := b.credentialStatus(string(wscred.ProviderOpenRouter))
		return err == nil && ok
	}
	return false
}

func (b PiRPCBackend) openRouterKeyGeneration() uint64 {
	type keyGenSource interface{ OpenRouterKeyGeneration() uint64 }
	if src, ok := b.credentials.(keyGenSource); ok && src != nil {
		return src.OpenRouterKeyGeneration()
	}
	return 0
}

func (PiRPCBackend) clearOpenRouterChoices() {
	ClearPiRPCChoices("")
}

// bundledRuntime is the same cached readiness used by account status.
// Unbound registration scans must neither probe a host nor extract the SDK.
func (b PiRPCBackend) bundledRuntime() (host, entry, reason string) {
	if b.Command != "" {
		return b.Command, "", ""
	}
	mgr := b.Runtime
	if mgr == nil {
		mgr = wspiruntime.NewManager(wspiruntime.Options{})
	}
	st := mgr.Status()
	return st.BinaryPath, st.EntryPath, st.Error
}

// resolveRuntime revalidates both components before launching. A standalone
// caller (including the package-level RunOneShot) has no daemon manager.
func (b PiRPCBackend) resolveRuntime() (wspiruntime.RuntimeStatus, error) {
	if b.Command != "" {
		return wspiruntime.RuntimeStatus{BinaryPath: b.Command}, nil
	}
	mgr := b.Runtime
	if mgr == nil {
		mgr = wspiruntime.NewManager(wspiruntime.SystemOptions())
	}
	return mgr.Resolve()
}

func (b PiRPCBackend) registration() (string, BackendRegistration) {
	if b.efforts == nil {
		b.efforts = newPiEffortCache()
	}
	return BackendPiRPC, BackendRegistration{
		Backend:           b,
		ProcessKind:       ProcessExternal,
		LeadProfile:       LeadProfilePiRPC,
		PermissionLevels:  LeadPermissionLevels(),
		PermissionModes:   nil,
		Permission:        PermissionPolicy{LegacyDefault: PermissionWorkdirWrite},
		Catalog:           PiRPCCatalog(),
		WorkerCapable:     true,
		WorkerProfile:     AgentWorkerProfile(BackendPiRPC),
		WorkerHTTPMCP:     true,
		WorkerAutoApprove: true,
		ManualHarness:     BackendPiRPC,
		PlaybookCommands:  true,
		ToolNameScheme:    ToolNameSchemeSanitize,
		// Pi negotiates ws/native compaction ownership at open and shares
		// the public OpenRouter catalogue for summary windows.
		LaunchCompactionPolicy: true,
		SharedSummaryCatalog:   true,
		Lifecycle: LifecyclePolicy{
			FileWriteTools:                true,
			AsyncResumeErrors:             true,
			ResumeReappliesInstructions:   true, // --append-system-prompt is sent to every new process.
			ComposedLeadInstructions:      true,
			LeadHTTPMCP:                   true,
			ExecReadTools:                 true,
			ReadOnlyRemovesNativeReads:    true,
			RestartLeadOnPermissionChange: true,
			// Ephemeral Pi runs in-memory (--no-session, read-only, no
			// extensions), so it needs no scratch cwd (os.TempDir is the
			// neutral one) and writes no state worth isolating.
			EphemeralNoScratchCwd:     true,
			EphemeralIsolatedStateDir: false,
			SourceEventTokenUsage:     true,
			SharedOpenRouterFallback:  true,
			// pirpc_bridge.mjs: the ws server's timeout: 600 plus 605s undici
			// headers/body timeouts.
			MaxMCPToolTimeout: 600 * time.Second,
		},
		// One-shot probe, 2026-11-29, pi 1.5.2: `pi -p --no-session -ne
		// --no-mcp -nt -ns -np --no-themes -na -nc [--provider P --model M]
		// [--thinking L]`, prompt on stdin, last assistant text on stdout
		// (exit 1 on a model error or abort). Every flag is listed by
		// `pi --help`; --no-mcp is redundant with -ne and kept explicit.
		// Verified from the 1.5.2 sources (cli/args.js, main.js,
		// modes/print-mode.js), not by a paid call.
		OneShot:     &OneShotSupport{Args: pirpcOneShotArgs, Env: pirpcOneShotEnv},
		ExecCutover: &ExecCutoverSupport{},
		// Live active-tool probe: testdata/pi-1.5.2-native-fs-tools.jsonl.
		FSCutover:  &FSCutoverSupport{Since: "1.5.2", Tools: pirpcNativeFSTools},
		Connection: ConnectionPolicy{BridgeClientName: pirpcBridgeClientName, ImageMaxBytes: AnthropicImageMaxBytes},
		Dashboard:  wsdashboard.HarnessTraits{ReplayClientName: pirpcBridgeClientName, Tier: &wsdashboard.HUDTierPolicy{Name: "pi", Lookup: "pi-rpc", Aliases: []string{"pi"}}},
		Profiles: []BuiltinProfileRegistration{
			agentWorkerBuiltinProfile(BackendPiRPC, nil),
			leadBuiltinProfile(LeadProfilePiRPC, BackendPiRPC, ""),
		},
	}
}

// PiRPCCatalog is the capability profile of the managed Pi RPC backend at its
// pinned runtime version.
func PiRPCCatalog() *HarnessProfile {
	p := &HarnessProfile{
		Compaction: CompactionProtocol{
			LeadCommand:    true,
			WorkerCommand:  true,
			Lifecycle:      true,
			PromptPersists: true,
		},
		Oldest: wspiruntime.PinnedVersion,
		Newest: wspiruntime.PinnedVersion,
		Entries: []CapabilityEntry{
			{Item: ItemSkillList, Role: RoleLead, Grade: GradeUnsupported,
				Source: "native skills are disabled with -ns; ws playbooks are offered through PlaybookCommands"},
			{Item: ItemSkillInjection, Role: RoleLead, Grade: GradeUnsupported,
				Source: "native skills are disabled with -ns; ws playbooks expand through PlaybookCommands"},
			{Item: ItemCompaction, Role: RoleLead, Grade: GradeNative,
				Source: "RPC compact command with compaction_start/compaction_end lifecycle events"},
			{Item: ItemRewind, Role: RoleLead, Grade: GradeUnsupported, Source: "no ws wiring"},
			{Item: ItemToolRemoval, Role: RoleLead, Grade: GradeNative, Values: []string{"bash"},
				Source: "-nbt (ephemeral/read-only) or --exclude-tools bash (workspace-write/full under exec cutover)"},
			{Item: ItemSubagentRemoval, Role: RoleLead, Grade: GradeNative,
				Source: "Pi launches with -ne and has no native subagent tool; delegation uses ws agent.spawn"},
			{Item: ItemModelEffort, Role: RoleLead, Grade: GradeNative,
				Source: "set_model and set_thinking_level RPCs; choices from get_available_models and get_available_thinking_levels"},
			{Item: ItemApproval, Role: RoleLead, Grade: GradeUnsupported,
				Source: "Pi RPC exposes no native tool approval prompt; lead permission switches restart the process"},
			{Item: ItemSteer, Role: RoleLead, Grade: GradeNative,
				Source: "steer RPC delivers mid-turn guidance into the active turn"},
			{Item: ItemInterrupt, Role: RoleLead, Grade: GradeNative,
				Source: "abort RPC cancels the running turn and settles via agent_settled"},
			{Item: ItemFollowUp, Role: RoleLead, Grade: GradeNative,
				Source: "follow_up RPC queues input for the next turn"},
			{Item: ItemResume, Role: RoleLead, Grade: GradeNative,
				Source: "--session-dir with --session resumes the recorded Pi session"},
			{Item: ItemReasoningStream, Role: RoleLead, Grade: GradeUnsupported,
				Source: "thinking deltas are suppressed; no reasoning summary projection yet"},
			{Item: ItemUsageQuery, Role: RoleLead, Grade: GradeNative,
				Source: "get_session_stats and assistant message_end usage report context tokens and cost"},
		},
	}
	for _, entry := range slices.Clone(p.Entries) {
		entry.Role = RoleWorker
		if entry.Item == ItemSteer {
			entry.Source = "steer and clear_queue RPCs deliver and reconcile worker reports"
		}
		p.Entries = append(p.Entries, entry)
	}
	return p
}

// Executable returns the host path only when the bundled SDK is ready.
func (b PiRPCBackend) Executable() string {
	host, _, _ := b.bundledRuntime()
	return host
}

func (b PiRPCBackend) workerCredentialGap() string { return "" }

func (b PiRPCBackend) workerProviderGap(string) string { return "" }

func (b PiRPCBackend) workerTierGap(tiers map[string]wsconfig.AgentTier) string {
	if len(tiers) > 0 {
		return ""
	}
	return fmt.Sprintf(werkNoModelFmt, BackendPiRPC, BackendPiRPC)
}

type pirpcChoiceEntry struct {
	models  []ModelChoice
	efforts []string
	at      time.Time
}

// pirpcChoices holds models and thinking levels cached per resolved
// PI_CODING_AGENT_DIR from the last opened session or on-demand RPC probe.
var pirpcChoices struct {
	sync.Mutex
	byHome map[string]pirpcChoiceEntry
}

func normalizePiRPCHomeKey(home string) string {
	home = strings.TrimSpace(home)
	if home == "" {
		home = wscred.ResolveHarnessHome(wscred.HarnessHomeOptions{Harness: BackendPiRPC})
	}
	if home == "" {
		return ""
	}
	return filepath.Clean(home)
}

func (b PiRPCBackend) resolvedPiHome() string {
	if b.ResolveHome != nil {
		if home := strings.TrimSpace(b.ResolveHome()); home != "" {
			return filepath.Clean(home)
		}
	}
	return normalizePiRPCHomeKey("")
}

func recordPiRPCChoices(home string, models []ModelChoice, efforts []string) {
	recordPiRPCChoicesContext(nil, binaryGeneration.Load(), home, models, efforts)
}

// recordPiRPCChoicesContext publishes only while ctx is active and the policy
// generation is unchanged under the same lock ClearPiRPCChoices uses, so a
// cancel+clear or scalar policy invalidation cannot be undone by a listing
// that completes afterward.
func recordPiRPCChoicesContext(ctx context.Context, generation uint64, home string, models []ModelChoice, efforts []string) {
	if len(models) == 0 && len(efforts) == 0 {
		return
	}
	key := normalizePiRPCHomeKey(home)
	pirpcChoices.Lock()
	defer pirpcChoices.Unlock()
	if ctx != nil && ctx.Err() != nil {
		return
	}
	if binaryGeneration.Load() != generation {
		return
	}
	if pirpcChoices.byHome == nil {
		pirpcChoices.byHome = map[string]pirpcChoiceEntry{}
	}
	entry := pirpcChoices.byHome[key]
	if len(models) > 0 {
		// Deep copies only: the home/slot cache holds the raw inventory,
		// and no handed-out projection may rewrite its levels.
		entry.models = make([]ModelChoice, len(models))
		for i, m := range models {
			entry.models[i] = clonePiModelChoice(m)
		}
	}
	if len(efforts) > 0 {
		entry.efforts = slices.Clone(efforts)
	}
	entry.at = time.Now()
	pirpcChoices.byHome[key] = entry
}

func cachedPiRPCChoices(home string) ([]ModelChoice, []string, bool) {
	key := normalizePiRPCHomeKey(home)
	pirpcChoices.Lock()
	defer pirpcChoices.Unlock()
	entry, ok := pirpcChoices.byHome[key]
	if !ok || time.Since(entry.at) >= choicesTTL {
		return nil, nil, false
	}
	if len(entry.models) == 0 {
		return nil, nil, false
	}
	models := make([]ModelChoice, len(entry.models))
	for i, m := range entry.models {
		models[i] = clonePiModelChoice(m)
	}
	return models, slices.Clone(entry.efforts), true
}

// Only get_available_models populates this inventory. Injected entries live
// in the session and never acquire bundled trust through a catalog lookup.
func bundledPiRPCModel(home, id string) (ModelChoice, bool) {
	key := normalizePiRPCHomeKey(home)
	pirpcChoices.Lock()
	defer pirpcChoices.Unlock()
	entry, ok := pirpcChoices.byHome[key]
	if ok && time.Since(entry.at) < choicesTTL {
		for _, model := range entry.models {
			if model.ID == id {
				return model, true
			}
		}
	}
	return ModelChoice{}, false
}

// ClearPiRPCChoices clears cached Pi RPC model and thinking-level choices.
// An empty home clears every cached home; a non-empty home clears only that
// normalized PI_CODING_AGENT_DIR entry.
func ClearPiRPCChoices(home string) {
	pirpcChoices.Lock()
	defer pirpcChoices.Unlock()
	if strings.TrimSpace(home) == "" {
		clear(pirpcChoices.byHome)
		return
	}
	delete(pirpcChoices.byHome, normalizePiRPCHomeKey(home))
}

// InvalidatePiRPCEphemeral drops the pool's warm Pi processes after an account
// slot, login, or managed-runtime change: a warm process keeps the credential
// home and binary it started with. A nil pool is a no-op. It returns the
// number of idle slots closed; busy slots finish their call and are not reused.
func InvalidatePiRPCEphemeral(pool *EphemeralPool) int {
	return pool.InvalidateHarness(BackendPiRPC)
}

var pirpcProbeTimeout = 10 * time.Second

// Choices checks runtime readiness even for a warm per-account listing.
func (b PiRPCBackend) Choices(ctx context.Context) ([]ModelChoice, []string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	// A policy invalidation clears Pi choices without canceling this listing;
	// remember the generation so a delayed probe cannot republish it.
	generation := binaryGeneration.Load()
	st, err := b.resolveRuntime()
	if err != nil {
		return nil, nil, err
	}
	home, err := pirpcAbsoluteHome(b.resolvedPiHome())
	if err != nil {
		return nil, nil, err
	}
	catalog := b.openRouterCatalog()
	if models, efforts, ok := cachedPiRPCChoices(home); ok {
		var snap openRouterSnapshot
		if catalog != nil {
			snap, _ = catalog.load(ctx)
		}
		return b.refreshModelEfforts(mergePiRPCOpenRouterChoices(models, snap)), efforts, nil
	}
	type probeResult struct {
		models  []ModelChoice
		efforts []string
		err     error
	}
	probeCh := make(chan probeResult, 1)
	go func() {
		models, efforts, err := probePiRPCChoices(ctx, st, home, b.openRouterFallbackSecret(ctx))
		probeCh <- probeResult{models: models, efforts: efforts, err: err}
	}()
	var catalogCh chan openRouterSnapshot
	if catalog != nil {
		catalogCh = make(chan openRouterSnapshot, 1)
		go func() {
			snap, _ := catalog.load(ctx)
			catalogCh <- snap
		}()
	}
	probe := <-probeCh
	if probe.err == nil {
		// Keep only the original bundled inventory trusted by bundledPiRPCModel.
		// Publish it as soon as the probe succeeds so a slow or timed-out HTTP
		// fetch neither delays nor loses the bundled partial result.
		recordPiRPCChoicesContext(ctx, generation, home, probe.models, probe.efforts)
	}
	var snap openRouterSnapshot
	if catalogCh != nil {
		snap = <-catalogCh
	}
	merged := mergePiRPCOpenRouterChoices(probe.models, snap)
	if probe.err != nil {
		return b.refreshModelEfforts(merged), probe.efforts, probe.err
	}
	return b.refreshModelEfforts(merged), probe.efforts, nil
}

// mergePiRPCOpenRouterChoices returns a fresh listing with the bundled entries
// first and newly discovered OpenRouter tool-capable entries appended. Only
// explicit tool support is admitted for Pi; Werk keeps its permissive list.
func mergePiRPCOpenRouterChoices(bundled []ModelChoice, snap openRouterSnapshot) []ModelChoice {
	out := make([]ModelChoice, 0, len(bundled)+len(snap.piChoices))
	seen := make(map[string]int, len(bundled)+len(snap.piChoices))
	// One base index and one provider-default derivation per merge;
	// dynamic entries consume both, bundled entries never fall back.
	baseIndex := piBundledBaseIndex(bundled)
	providerDefault := piOpenRouterDefaultFrom(bundled)
	for _, model := range bundled {
		model = clonePiModelChoice(model)
		if idx, dup := seen[model.ID]; dup {
			if piChoiceDuplicateConflict(out[idx], model) {
				out[idx].effortDuplicateConflict = true
			}
			continue
		}
		seen[model.ID] = len(out)
		out = append(out, model)
	}
	for _, model := range snap.piChoices {
		id := "openrouter/" + model.ID
		model = clonePiModelChoice(model)
		model.ID = id
		model.effortDynamicOpenRouter = true
		if providerDefault != "" {
			model.effortProviderDefault = providerDefault
		}
		// Dynamic entries carry no endpoint of their own; their raw
		// levels inherit from a bundled base or default like the host.
		applyDynamicPiEffortsIndexed(&model, baseIndex)
		if idx, dup := seen[id]; dup {
			// Bundled precedence is intentional for catalog rediscovery
			// of a bundled model: the catalog entry carries no host
			// endpoint assertion, so only an explicit endpoint on the
			// dynamic side can conflict. Duplicates within the dynamic
			// list conflict on derived raw levels or endpoint state.
			if out[idx].effortDynamicOpenRouter {
				if piChoiceDuplicateConflict(out[idx], model) {
					out[idx].effortDuplicateConflict = true
				}
			} else if strings.TrimSpace(model.effortEndpoint) != "" && piChoiceDuplicateConflict(out[idx], model) {
				out[idx].effortDuplicateConflict = true
			}
			continue
		}
		seen[id] = len(out)
		out = append(out, model)
	}
	return out
}

func probePiRPCChoices(ctx context.Context, st wspiruntime.RuntimeStatus, home string, fallback ...wscred.Secret) (out []ModelChoice, levels []string, probeErr error) {
	defer func() {
		if probeErr != nil && len(fallback) > 0 && !fallback[0].IsZero() {
			if clean := pirpcRedact(probeErr.Error(), fallback[0].Reveal()); clean != probeErr.Error() {
				probeErr = errors.New(clean)
			}
		}
	}()
	if ctx == nil {
		ctx = context.Background()
	}
	probeCtx, cancel := context.WithTimeout(ctx, pirpcProbeTimeout)
	defer cancel()

	cwd, err := filepath.Abs(os.TempDir())
	if err != nil {
		return nil, nil, err
	}
	spec := StartSpec{Ephemeral: true, Env: environ(), AccountConfigDir: home}
	open, err := pirpcOpenLine(spec, cwd, fallback...)
	if err != nil {
		return nil, nil, err
	}
	cmd := wsexec.HideWindow(exec.CommandContext(probeCtx, st.BinaryPath, pirpcHostArgs(st, "--stdio")...))
	cmd.Dir = cwd
	cmd.Env = st.Env(pirpcEnv(spec))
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
	defer func() {
		_ = stdin.Close()
		if cmd.Process != nil {
			_ = execjob.KillTree(cmd.Process.Pid)
		}
		_ = cmd.Wait()
	}()

	if _, err := stdin.Write(open); err != nil {
		return nil, nil, errPiRPCOpenWrite
	}
	reqs := []string{
		`{"id":"probe-models","type":"get_available_models"}` + "\n",
		`{"id":"probe-thinking","type":"get_available_thinking_levels"}` + "\n",
	}
	for _, line := range reqs {
		if _, err := stdin.Write([]byte(line)); err != nil {
			return nil, nil, err
		}
	}
	_ = stdin.Close()

	var models []ModelChoice
	var efforts []string
	var modelsErr string
	gotModels, gotEfforts := false, false
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64<<10), pirpcMaxLine+1)
	for sc.Scan() {
		var resp pirpcResponseEnvelope
		if json.Unmarshal(sc.Bytes(), &resp) != nil || resp.Type != "response" {
			continue
		}
		switch resp.ID {
		case "probe-models":
			gotModels = true
			if resp.Success {
				var providerDefault string
				models, providerDefault = parsePiRPCModelsEx(resp.Data)
				stampPiOpenRouterDefault(models, providerDefault)
			} else {
				modelsErr = strings.TrimSpace(resp.Error)
				if modelsErr == "" {
					modelsErr = "pi rpc get_available_models failed"
				}
			}
		case "probe-thinking":
			gotEfforts = true
			if resp.Success {
				efforts = parsePiRPCThinkingLevels(resp.Data)
			}
		}
		if gotModels && gotEfforts {
			break
		}
	}
	if err := sc.Err(); err != nil && (!gotModels || !gotEfforts) {
		return nil, efforts, err
	}
	if err := probeCtx.Err(); err != nil && (!gotModels || !gotEfforts) {
		return nil, efforts, err
	}
	if modelsErr != "" {
		return nil, efforts, errors.New(modelsErr)
	}
	if !gotModels {
		return nil, efforts, errors.New("pi rpc get_available_models failed")
	}
	return models, efforts, nil
}

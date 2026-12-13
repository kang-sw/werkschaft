package wsagent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsexec"
)

// HarnessBinaryRegistration keeps executable policy in the backend declaration.
type HarnessBinaryRegistration struct {
	ConfigKey   string
	Directories []string
}

var harnessBinaryResolver = wsexec.NewHarnessResolver(wsexec.HarnessResolverConfig{
	Lookup: func(command string, _ []string) (string, error) { return lookPath(command) },
})

var binaryGeneration atomic.Uint64
var binaryOverrides = struct {
	sync.Mutex
	values map[string]binaryOverride
}{values: map[string]binaryOverride{}}

type binaryOverride struct {
	value string
	at    time.Time
}

func init() {
	for _, named := range builtinRegistrations() {
		if named.reg.Binary == nil {
			continue
		}
		key := named.reg.Binary.ConfigKey
		wsconfig.RegisterGlobalOnly(key)
		wsconfig.RegisterSetCheck([]string{key}, func(values map[string]string) error {
			return validateHarnessBinaryOverride(values[key])
		})
		wsconfig.RegisterScalarWriteHook([]string{key}, InvalidateHarnessBinaries)
	}
}

// HarnessBinaryConfigKeys is backend-owned data for config declaration readers.
func HarnessBinaryConfigKeys() []string {
	var keys []string
	for _, named := range builtinRegistrations() {
		if named.reg.Binary != nil {
			keys = append(keys, named.reg.Binary.ConfigKey)
		}
	}
	return keys
}

// InvalidateHarnessBinaries expires discovery, global values and choices as one
// generation. Config writers call it after releasing the config file lock.
func InvalidateHarnessBinaries() {
	harnessBinaryResolver.Invalidate()
	binaryOverrides.Lock()
	clear(binaryOverrides.values)
	binaryOverrides.Unlock()
	clearAgySessionChoices()
	binaryGeneration.Add(1)
}

func configuredHarnessBinary(cfg wsconfig.Options, key string) string {
	path, err := wsconfig.GlobalPath(cfg)
	if err != nil {
		return ""
	}
	cacheKey := path + "\x00" + key
	binaryOverrides.Lock()
	defer binaryOverrides.Unlock()
	if v, ok := binaryOverrides.values[cacheKey]; ok && time.Since(v.at) < wsexec.DefaultHarnessCacheTTL {
		return v.value
	}
	value, _ := wsconfig.GlobalOverride(cfg, key)
	if previous, ok := binaryOverrides.values[cacheKey]; ok && previous.value != value {
		// External edits have no write hook. Expiry must refresh choices too,
		// rather than retaining the previous binary's model listing.
		clearAgySessionChoices()
		binaryGeneration.Add(1)
	}
	if len(binaryOverrides.values) >= 64 {
		clear(binaryOverrides.values)
	}
	binaryOverrides.values[cacheKey] = binaryOverride{value: value, at: time.Now()}
	return value
}

func validateHarnessBinaryOverride(path string) error {
	return validateHarnessBinaryOverrideFor(path, nil, nil)
}

func validateHarnessBinaryOverrideFor(path string, lookup func(string) (string, error), resolver *wsexec.HarnessResolver) error {
	if err := harnessResolverFor(resolver).ValidateOverride(path); err != nil {
		return err
	}
	if path == "" {
		return nil
	}
	_, _, err := harnessCommandFor(path, filepath.Base(path), lookup, resolver)
	// Node can be installed later. A structurally refused shim never can run.
	if errors.Is(err, errShimRefused) {
		return err
	}
	return nil
}

func resolveRegisteredBinary(command, name string, cfg wsconfig.Options) (wsexec.ResolveResult, error) {
	return resolveRegisteredBinaryFor(command, name, cfg, nil, nil)
}

func resolveRegisteredBinaryFor(command, name string, cfg wsconfig.Options, lookup func(string) (string, error), resolver *wsexec.HarnessResolver) (wsexec.ResolveResult, error) {
	meta := builtinRegistration(name).Binary
	if meta == nil {
		return wsexec.ResolveResult{Path: command, Source: wsexec.BinarySourcePath}, nil
	}
	// Backend.Command is the existing embedding/test override. The persisted
	// override is always strict and global-only; it never uses a caller layer.
	if command != "" && command != name {
		return wsexec.ResolveResult{Path: command, Source: wsexec.BinarySourceExplicit}, nil
	}
	opts := wsexec.HarnessOptions{Command: name, Override: configuredHarnessBinary(cfg, meta.ConfigKey), Directories: meta.Directories}
	res, err := harnessResolverFor(resolver).Resolve(opts)
	if err == nil && opts.Override != "" {
		if why := validateHarnessBinaryOverrideFor(opts.Override, lookup, resolver); why != nil {
			return wsexec.ResolveResult{ConfiguredOverride: opts.Override, Source: wsexec.BinarySourceMissingOverride}, fmt.Errorf("%w: %v", wsexec.ErrMissingOverride, why)
		}
	}
	return res, err
}

// registeredHarnessCommand preserves the cmd-shim parsing contract while every
// built-in CLI launch resolves the same machine-wide binary selection.
func registeredHarnessCommand(command, name string) (string, []string, wsexec.ResolveResult, error) {
	return registeredHarnessCommandFor(command, name, nil, nil)
}

func registeredHarnessCommandFor(command, name string, lookup func(string) (string, error), resolver *wsexec.HarnessResolver) (string, []string, wsexec.ResolveResult, error) {
	if builtinRegistration(name).Binary == nil {
		prog, pre, err := harnessCommandFor(command, name, lookup, resolver)
		return prog, pre, wsexec.ResolveResult{Source: wsexec.BinarySourcePath}, err
	}
	res, err := resolveRegisteredBinaryFor(command, name, wsconfig.Options{}, lookup, resolver)
	if err != nil {
		return "", nil, res, err
	}
	prog, pre, err := harnessCommandFor(res.Path, name, lookup, resolver)
	return prog, pre, res, err
}

func harnessBinaryEnvironment(env []string, res wsexec.ResolveResult) []string {
	return harnessBinaryEnvironmentFor(env, res, nil)
}

func harnessResolverFor(resolver *wsexec.HarnessResolver) *wsexec.HarnessResolver {
	if resolver != nil {
		return resolver
	}
	return harnessBinaryResolver
}

func harnessBinaryEnvironmentFor(env []string, res wsexec.ResolveResult, resolver *wsexec.HarnessResolver) []string {
	return harnessResolverFor(resolver).ChildEnv(env, res)
}

func dashboardBinaryTraits(name string, reg BackendRegistration, cfg wsconfig.Options, versions *harnessVersions) *wsdashboard.HarnessBinaryTraits {
	if reg.Binary == nil {
		return nil
	}
	meta := reg.Binary
	exe := name
	if cl, ok := reg.Backend.(ChoiceLister); ok {
		exe = cl.Executable()
	}
	resolve := func() (wsexec.ResolveResult, error) { return resolveRegisteredBinary(exe, name, cfg) }
	return &wsdashboard.HarnessBinaryTraits{
		Command: name, ConfigKey: meta.ConfigKey, Directories: slices.Clone(meta.Directories),
		Status: func() wsdashboard.HarnessBinaryStatus { return harnessBinaryStatus(name, reg, cfg, versions) },
		Launch: func() (string, []string, error) {
			res, err := resolve()
			if err != nil {
				return "", nil, err
			}
			return harnessCommand(res.Path, name)
		},
		Environment: func(env []string) []string {
			res, err := resolve()
			if err != nil {
				return env
			}
			return harnessBinaryEnvironment(env, res)
		},
		Validate: validateHarnessBinaryOverride,
		Select: func(path string) error {
			resolver := wsconfig.NewResolver(cfg, nil, nil, nil)
			return resolver.Set(meta.ConfigKey, path, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal})
		},
		Rescan: func(ctx context.Context) {
			InvalidateHarnessBinaries()
			status := harnessBinaryStatus(name, reg, cfg, versions)
			for _, c := range status.DiscoveredBinaries {
				probeHarnessBinaryVersion(ctx, name, c.Path)
			}
			if status.BinaryPath != "" {
				probeHarnessBinaryVersion(ctx, name, status.BinaryPath)
			}
		},
	}
}

var binaryVersions = struct {
	sync.Mutex
	values   map[string]string
	inflight map[string]bool
}{values: map[string]string{}, inflight: map[string]bool{}}

func candidateBinaryIdentity(name, path string) string {
	prog, pre, err := harnessCommand(path, name)
	if err != nil {
		return ""
	}
	return harnessBinaryFingerprint(prog, pre)
}

func harnessBinaryStatus(name string, reg BackendRegistration, cfg wsconfig.Options, versions *harnessVersions) wsdashboard.HarnessBinaryStatus {
	override := configuredHarnessBinary(cfg, reg.Binary.ConfigKey)
	discovery := harnessBinaryResolver.Discover(wsexec.HarnessOptions{Command: name, Override: override, Directories: reg.Binary.Directories})
	res := discovery.Resolved
	if override != "" && validateHarnessBinaryOverride(override) != nil {
		res.Path, res.Source = "", wsexec.BinarySourceMissingOverride
	}
	status := wsdashboard.HarnessBinaryStatus{ConfiguredOverride: override, BinaryPath: res.Path, BinarySource: string(res.Source), DiscoveredBinaries: []wsdashboard.HarnessBinaryCandidate{}}
	if res.Path != "" {
		if _, _, err := harnessCommand(res.Path, name); err != nil {
			status.BinaryError = err.Error()
		}
	}
	seen := versions.get(name)
	for _, candidate := range discovery.Candidates {
		identity := candidateBinaryIdentity(name, candidate.Path)
		version := ""
		if identity != "" && seen.Binary == identity {
			version = seen.Version
		}
		if version == "" {
			binaryVersions.Lock()
			version = binaryVersions.values[identity]
			binaryVersions.Unlock()
		}
		status.DiscoveredBinaries = append(status.DiscoveredBinaries, wsdashboard.HarnessBinaryCandidate{
			Path: candidate.Path, Source: string(candidate.Source), Recommended: candidate.Recommended, Version: version,
		})
		if candidate.Path == res.Path {
			status.Version = version
		}
	}
	if res.Path != "" && status.Version == "" {
		identity := candidateBinaryIdentity(name, res.Path)
		if identity != "" && seen.Binary == identity {
			status.Version = seen.Version
		}
		if status.Version == "" {
			binaryVersions.Lock()
			status.Version = binaryVersions.values[identity]
			binaryVersions.Unlock()
		}
	}
	return status
}

func probeHarnessBinaryVersion(ctx context.Context, name, path string) {
	identity := candidateBinaryIdentity(name, path)
	if identity == "" || strings.HasPrefix(identity, harnessUnresolved) {
		return
	}
	binaryVersions.Lock()
	_, cached := binaryVersions.values[identity]
	if cached || binaryVersions.inflight[identity] {
		binaryVersions.Unlock()
		return
	}
	binaryVersions.inflight[identity] = true
	binaryVersions.Unlock()
	defer func() {
		binaryVersions.Lock()
		delete(binaryVersions.inflight, identity)
		binaryVersions.Unlock()
	}()
	res, err := harnessBinaryResolver.Resolve(wsexec.HarnessOptions{Command: name, Override: path})
	if err != nil {
		return
	}
	prog, pre, err := harnessCommand(path, name)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := wsexec.HideWindow(exec.CommandContext(ctx, prog, append(pre, "--version")...))
	cmd.Env = harnessBinaryEnvironment(os.Environ(), res)
	cmd.WaitDelay = time.Second
	// A version probe is explicit user work, never an interactive status read.
	out := &oneShotBuffer{remaining: 4096, onOverflow: cancel}
	cmd.Stdout, cmd.Stderr = out, out
	err = cmd.Run()
	versionBytes, overflow := out.snapshot()
	version := string(versionBytes)
	if err != nil || overflow {
		version = ""
	}
	binaryVersions.Lock()
	defer binaryVersions.Unlock()
	if len(binaryVersions.values) >= 192 {
		clear(binaryVersions.values)
	}
	binaryVersions.values[identity] = strings.TrimSpace(version)
}

package wsagent

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsexec"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// stageStandinBinary places a copy/link of the current test binary at
// filepath.Join(dir, name) (adding .exe on Windows) so Start and RunOneShot
// launch a real cross-platform stand-in executable.
func stageStandinBinary(t *testing.T, dir, name string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" && filepath.Ext(name) == "" {
		name += ".exe"
	}
	dst := filepath.Join(dir, name)
	// A Windows hard link shares the running parent image mapping, so it
	// remains undeletable even after every child has exited.
	if runtime.GOOS != "windows" {
		if err := os.Link(exe, dst); err == nil {
			return dst
		}
	}
	src, err := os.Open(exe)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, src); err != nil {
		_ = out.Close()
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	return dst
}

func waitStandinEnv(t *testing.T, outDir string) []string {
	t.Helper()
	ready := filepath.Join(outDir, "ready")
	wstestutil.Wait(t, "stand-in child writes ready marker", func() (bool, string) {
		if _, err := os.Stat(ready); err != nil {
			return false, err.Error()
		}
		return true, ""
	})
	raw, err := os.ReadFile(filepath.Join(outDir, "env"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(raw)), "\n")
}

func envPathValue(env []string) string {
	var val string
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if runtime.GOOS == "windows" {
			if strings.EqualFold(k, "PATH") {
				val = v
			}
		} else if k == "PATH" {
			val = v
		}
	}
	return val
}

func pathEntriesEqual(a, b string) bool {
	ca, cb := filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

func assertPathPrefixAndNoDuplicates(t *testing.T, label, pathVal string, wantPrefix []string) {
	t.Helper()
	entries := filepath.SplitList(pathVal)
	if len(entries) < len(wantPrefix) {
		t.Fatalf("%s: PATH %q has %d entries, want prefix %q", label, pathVal, len(entries), wantPrefix)
	}
	for i, want := range wantPrefix {
		if !pathEntriesEqual(entries[i], want) {
			t.Fatalf("%s: PATH[%d] = %q, want %q (full PATH=%q)", label, i, entries[i], want, pathVal)
		}
	}
	seen := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		key := filepath.Clean(entry)
		if runtime.GOOS == "windows" {
			key = strings.ToLower(key)
		}
		if _, dup := seen[key]; dup {
			t.Fatalf("%s: duplicate PATH entry %q in %q", label, entry, pathVal)
		}
		seen[key] = struct{}{}
	}
}

func setupIsolatedBinaryResolver(t *testing.T, root string, regDirs *[]string) {
	t.Cleanup(wsexec.DisableWindowsFallbackForTest())
	t.Helper()
	t.Setenv(wsconfig.EnvConfigHome, filepath.Join(root, "ws-config"))
	oldResolver := harnessBinaryResolver
	oldLookPath := lookPath
	cleanRoot := filepath.Clean(root) + string(filepath.Separator)
	harnessBinaryResolver = wsexec.NewHarnessResolver(wsexec.HarnessResolverConfig{
		Lookup: func(command string, env []string) (string, error) {
			return wsexec.LookPath(command, env)
		},
		Stat: func(path string) (os.FileInfo, error) {
			cleaned := filepath.Clean(path)
			if cleaned == filepath.Clean(root) || strings.HasPrefix(cleaned, cleanRoot) {
				return os.Stat(cleaned)
			}
			return nil, os.ErrNotExist
		},
		ReadRegistryPath: func() ([]string, error) {
			if regDirs == nil {
				return nil, nil
			}
			return append([]string(nil), (*regDirs)...), nil
		},
	})
	lookPath = func(command string) (string, error) {
		if filepath.IsAbs(command) {
			return command, nil
		}
		return exec.LookPath(command)
	}
	InvalidateHarnessBinaries()
	t.Cleanup(func() {
		harnessBinaryResolver = oldResolver
		lookPath = oldLookPath
		InvalidateHarnessBinaries()
	})
}

func setGlobalBinaryOverride(t *testing.T, harness, value string) {
	t.Helper()
	key := builtinRegistration(harness).Binary.ConfigKey
	resolver := wsconfig.NewResolver(wsconfig.Options{}, nil, nil, nil)
	if err := resolver.Set(key, value, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatalf("set global override %s=%q: %v", key, value, err)
	}
}

func TestBuiltInStartSurfacesChildPathD6(t *testing.T) {
	type surfaceCase struct {
		name  string
		start func(t *testing.T, outDir, basePath string) (startedEnv, childEnv []string)
	}

	surfaces := []surfaceCase{
		{
			name: BackendClaude,
			start: func(t *testing.T, outDir, basePath string) ([]string, []string) {
				var startedEnv []string
				spec := claudeSpec(t, `{"backend":"claude","tools":["Read"],"ws_tools":["tickets.query"]}`)
				spec.Root = t.TempDir()
				spec.Dir = t.TempDir()
				spec.MCPSession = &MCPSession{
					URL:   "http://127.0.0.1:1/mcp",
					Token: "tok",
					Started: func(env []string, _ int) {
						startedEnv = append([]string(nil), env...)
					},
				}
				spec.Env = []string{
					"PATH=" + basePath,
					"HOME=" + t.TempDir(),
					standinOutEnv + "=" + outDir,
				}
				proc, err := (ClaudeBackend{}).Start(context.Background(), spec)
				if err != nil {
					t.Fatalf("ClaudeBackend.Start: %v", err)
				}
				t.Cleanup(func() { _ = proc.Close() })
				childEnv := waitStandinEnv(t, outDir)
				_ = proc.Close()
				return startedEnv, childEnv
			},
		},
		{
			name: BackendCodex,
			start: func(t *testing.T, outDir, basePath string) ([]string, []string) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				var startedEnv, childEnv []string
				spec := StartSpec{
					Root:            t.TempDir(),
					Dir:             t.TempDir(),
					PermissionLevel: PermissionReadOnly,
					MCPSession: &MCPSession{
						URL:   "http://127.0.0.1:1/mcp",
						Token: "tok",
						Started: func(env []string, _ int) {
							startedEnv = append([]string(nil), env...)
							childEnv = waitStandinEnv(t, outDir)
							// Stop before JSON-RPC handshake; the child has already recorded its env.
							cancel()
						},
					},
					Env: []string{
						"PATH=" + basePath,
						"HOME=" + t.TempDir(),
						standinOutEnv + "=" + outDir,
						standinVersionEnv + "=" + codexWorkerSupportedVersion,
					},
				}
				proc, err := (CodexBackend{}).Start(ctx, spec)
				if proc != nil {
					_ = proc.Close()
				}
				if len(startedEnv) == 0 || len(childEnv) == 0 {
					t.Fatalf("CodexBackend.Start did not start stand-in child: %v", err)
				}
				return startedEnv, childEnv
			},
		},
		{
			name: BackendAgy,
			start: func(t *testing.T, outDir, basePath string) ([]string, []string) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				var startedEnv, childEnv []string
				spec := StartSpec{
					Root: t.TempDir(),
					Dir:  t.TempDir(),
					MCPSession: &MCPSession{
						URL:   "http://127.0.0.1:1/mcp",
						Token: "tok",
						Started: func(env []string, _ int) {
							startedEnv = append([]string(nil), env...)
							childEnv = waitStandinEnv(t, outDir)
							// Stop before ACP initialize handshake; the child has already recorded its env.
							cancel()
						},
					},
					Env: []string{
						"PATH=" + basePath,
						"HOME=" + t.TempDir(),
						standinOutEnv + "=" + outDir,
					},
				}
				proc, err := (AgyBackend{}).Start(ctx, spec)
				if proc != nil {
					_ = proc.Close()
				}
				if len(startedEnv) == 0 || len(childEnv) == 0 {
					t.Fatalf("AgyBackend.Start did not start stand-in child: %v", err)
				}
				return startedEnv, childEnv
			},
		},
	}

	for _, surf := range surfaces {
		t.Run(surf.name, func(t *testing.T) {
			root := t.TempDir()
			onPathDir := filepath.Join(root, "on-path")
			emptyPathDir := filepath.Join(root, "empty-path")
			explicitDir := filepath.Join(root, "explicit-bin")
			regBinDir := filepath.Join(root, "reg-bin")
			regExtraDir := filepath.Join(root, "reg-extra")
			for _, d := range []string{onPathDir, emptyPathDir, explicitDir, regBinDir, regExtraDir} {
				if err := os.MkdirAll(d, 0o755); err != nil {
					t.Fatal(err)
				}
			}

			pathBin := stageStandinBinary(t, onPathDir, surf.name)
			explicitBin := stageStandinBinary(t, explicitDir, surf.name)
			regBin := stageStandinBinary(t, regBinDir, surf.name)
			_ = pathBin

			regDirs := []string{regBinDir, regExtraDir}
			setupIsolatedBinaryResolver(t, root, &regDirs)

			// 1. Registered explicit global override: prepends explicitDir + Registry Path
			//    deduplicated against existing base PATH.
			t.Run("explicit_override", func(t *testing.T) {
				setGlobalBinaryOverride(t, surf.name, explicitBin)
				basePath := emptyPathDir + string(os.PathListSeparator) + regExtraDir
				t.Setenv("PATH", emptyPathDir)
				outDir := t.TempDir()

				startedEnv, childEnv := surf.start(t, outDir, basePath)
				wantPrefix := []string{explicitDir, regBinDir, regExtraDir, emptyPathDir}
				assertPathPrefixAndNoDuplicates(t, "Started cmd.Env", envPathValue(startedEnv), wantPrefix)
				assertPathPrefixAndNoDuplicates(t, "child os.Environ", envPathValue(childEnv), wantPrefix)
			})

			// 2. Off-PATH discovery (registry_path): prepends resolved dir + Registry Path.
			t.Run("off_path_registry_discovery", func(t *testing.T) {
				setGlobalBinaryOverride(t, surf.name, "")
				basePath := emptyPathDir
				t.Setenv("PATH", emptyPathDir)
				resolved, err := resolveRegisteredBinary(surf.name, surf.name, wsconfig.Options{})
				if err != nil || resolved.Path != regBin {
					t.Fatalf("registry executable = %q, want %q: %v", resolved.Path, regBin, err)
				}
				outDir := t.TempDir()

				startedEnv, childEnv := surf.start(t, outDir, basePath)
				wantPrefix := []string{regBinDir, regExtraDir, emptyPathDir}
				assertPathPrefixAndNoDuplicates(t, "Started cmd.Env", envPathValue(startedEnv), wantPrefix)
				assertPathPrefixAndNoDuplicates(t, "child os.Environ", envPathValue(childEnv), wantPrefix)
			})

			// 3. PATH-resolved binary (source=path): child PATH stays unchanged.
			t.Run("path_source_unchanged", func(t *testing.T) {
				setGlobalBinaryOverride(t, surf.name, "")
				basePath := onPathDir + string(os.PathListSeparator) + emptyPathDir
				t.Setenv("PATH", basePath)
				outDir := t.TempDir()

				startedEnv, childEnv := surf.start(t, outDir, basePath)
				if got := envPathValue(startedEnv); got != basePath {
					t.Fatalf("path-source Started PATH = %q, want unchanged %q", got, basePath)
				}
				if got := envPathValue(childEnv); got != basePath {
					t.Fatalf("path-source child PATH = %q, want unchanged %q", got, basePath)
				}
			})
		})
	}
}

func TestOneShotLaunchSurfaceChildPathD6(t *testing.T) {
	root := t.TempDir()
	onPathDir := filepath.Join(root, "on-path")
	emptyPathDir := filepath.Join(root, "empty-path")
	explicitDir := filepath.Join(root, "explicit-bin")
	regBinDir := filepath.Join(root, "reg-bin")
	regExtraDir := filepath.Join(root, "reg-extra")
	for _, d := range []string{onPathDir, emptyPathDir, explicitDir, regBinDir, regExtraDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	_ = stageStandinBinary(t, onPathDir, BackendClaude)
	explicitBin := stageStandinBinary(t, explicitDir, BackendClaude)
	regBin := stageStandinBinary(t, regBinDir, BackendClaude)

	regDirs := []string{regBinDir, regExtraDir}
	setupIsolatedBinaryResolver(t, root, &regDirs)

	// 1. Explicit override via RunOneShot prepends explicitDir + Registry Path without duplicates.
	t.Run("explicit_override", func(t *testing.T) {
		setGlobalBinaryOverride(t, BackendClaude, explicitBin)
		basePath := emptyPathDir + string(os.PathListSeparator) + regExtraDir
		t.Setenv("PATH", basePath)
		outDir := t.TempDir()
		t.Setenv(standinOutEnv, outDir)

		if _, err := RunOneShot(context.Background(), BackendClaude, "", "", "ping"); err != nil {
			t.Fatalf("RunOneShot explicit: %v", err)
		}
		childEnv := waitStandinEnv(t, outDir)
		assertPathPrefixAndNoDuplicates(t, "one-shot explicit child PATH", envPathValue(childEnv), []string{
			explicitDir, regBinDir, regExtraDir, emptyPathDir,
		})
	})

	// 2. Off-PATH discovery via RunOneShot prepends resolved dir + Registry Path.
	t.Run("off_path_registry_discovery", func(t *testing.T) {
		setGlobalBinaryOverride(t, BackendClaude, "")
		t.Setenv("PATH", emptyPathDir)
		resolved, err := resolveRegisteredBinary(BackendClaude, BackendClaude, wsconfig.Options{})
		if err != nil || resolved.Path != regBin {
			t.Fatalf("registry executable = %q, want %q: %v", resolved.Path, regBin, err)
		}
		outDir := t.TempDir()
		t.Setenv(standinOutEnv, outDir)

		if _, err := RunOneShot(context.Background(), BackendClaude, "", "", "ping"); err != nil {
			t.Fatalf("RunOneShot registry_path: %v", err)
		}
		childEnv := waitStandinEnv(t, outDir)
		assertPathPrefixAndNoDuplicates(t, "one-shot off-PATH child PATH", envPathValue(childEnv), []string{
			regBinDir, regExtraDir, emptyPathDir,
		})
	})

	// 3. PATH source via RunOneShot leaves child PATH unchanged.
	t.Run("path_source_unchanged", func(t *testing.T) {
		setGlobalBinaryOverride(t, BackendClaude, "")
		basePath := onPathDir + string(os.PathListSeparator) + emptyPathDir
		t.Setenv("PATH", basePath)
		outDir := t.TempDir()
		t.Setenv(standinOutEnv, outDir)

		if _, err := RunOneShot(context.Background(), BackendClaude, "", "", "ping"); err != nil {
			t.Fatalf("RunOneShot path source: %v", err)
		}
		childEnv := waitStandinEnv(t, outDir)
		if got := envPathValue(childEnv); got != basePath {
			t.Fatalf("one-shot path-source child PATH = %q, want unchanged %q", got, basePath)
		}
	})
}

func TestAgyHostedChoicesLaunchSurfaceChildPathD6(t *testing.T) {
	root := t.TempDir()
	onPathDir := filepath.Join(root, "on-path")
	emptyPathDir := filepath.Join(root, "empty-path")
	explicitDir := filepath.Join(root, "explicit-bin")
	regExtraDir := filepath.Join(root, "reg-extra")
	for _, d := range []string{onPathDir, emptyPathDir, explicitDir, regExtraDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	pathBin := stageStandinBinary(t, onPathDir, BackendAgy)
	explicitBin := stageStandinBinary(t, explicitDir, BackendAgy)

	regDirs := []string{regExtraDir}
	setupIsolatedBinaryResolver(t, root, &regDirs)

	// Clear cached agyChoices and intercept runListing + environ.
	agyChoices.mu.Lock()
	savedModels, savedEfforts := agyChoices.models, agyChoices.efforts
	agyChoices.models, agyChoices.efforts = nil, nil
	agyChoices.mu.Unlock()
	oldRunListing := runListing
	oldEnviron := environ
	t.Cleanup(func() {
		agyChoices.mu.Lock()
		agyChoices.models, agyChoices.efforts = savedModels, savedEfforts
		agyChoices.mu.Unlock()
		runListing = oldRunListing
		environ = oldEnviron
	})

	var capturedCmd string
	var capturedEnv []string
	runListing = func(_ context.Context, command string, _ []string, env []string) ([]byte, error) {
		capturedCmd = command
		capturedEnv = append([]string(nil), env...)
		return []byte("demo-model\tDemo\n"), nil
	}

	// Explicit override -> prepends explicitDir + regExtraDir.
	setGlobalBinaryOverride(t, BackendAgy, explicitBin)
	environ = func() []string { return []string{"PATH=" + emptyPathDir} }
	t.Setenv("PATH", emptyPathDir)
	if _, _, err := (AgyBackend{}).hostedChoices(context.Background()); err != nil {
		t.Fatalf("hostedChoices explicit: %v", err)
	}
	if capturedCmd != explicitBin {
		t.Fatalf("hostedChoices command = %q, want %q", capturedCmd, explicitBin)
	}
	assertPathPrefixAndNoDuplicates(t, "agy hostedChoices explicit PATH", envPathValue(capturedEnv), []string{
		explicitDir, regExtraDir, emptyPathDir,
	})

	// PATH source -> leaves PATH unchanged.
	setGlobalBinaryOverride(t, BackendAgy, "")
	basePath := onPathDir + string(os.PathListSeparator) + emptyPathDir
	environ = func() []string { return []string{"PATH=" + basePath} }
	t.Setenv("PATH", basePath)
	if _, _, err := (AgyBackend{}).hostedChoices(context.Background()); err != nil {
		t.Fatalf("hostedChoices path source: %v", err)
	}
	if capturedCmd != pathBin {
		t.Fatalf("hostedChoices path command = %q, want %q", capturedCmd, pathBin)
	}
	if got := envPathValue(capturedEnv); got != basePath {
		t.Fatalf("agy hostedChoices path-source PATH = %q, want unchanged %q", got, basePath)
	}
}

type simWinFileInfo struct {
	name string
	dir  bool
}

func (f simWinFileInfo) Name() string       { return f.name }
func (f simWinFileInfo) Size() int64        { return 64 }
func (f simWinFileInfo) Mode() fs.FileMode  { return 0o755 }
func (f simWinFileInfo) ModTime() time.Time { return time.Unix(1700000000, 0) }
func (f simWinFileInfo) IsDir() bool        { return f.dir }
func (f simWinFileInfo) Sys() any           { return nil }

func TestCmdShimArgvNodeFoundViaLiveWindowsRegistryPath(t *testing.T) {
	setHostWindows(t, true)
	oldResolver := harnessBinaryResolver
	oldLookPath := lookPath
	t.Cleanup(func() {
		harnessBinaryResolver = oldResolver
		lookPath = oldLookPath
		InvalidateHarnessBinaries()
	})

	const regNodeDir = `C:\Program Files\nodejs`
	const regNodeExe = `C:\Program Files\nodejs\node.exe`

	var regDirs []string
	var lookupErr error = exec.ErrNotFound
	harnessBinaryResolver = wsexec.NewHarnessResolver(wsexec.HarnessResolverConfig{
		GOOS: "windows",
		Lookup: func(name string, _ []string) (string, error) {
			return "", &exec.Error{Name: name, Err: lookupErr}
		},
		Stat: func(path string) (os.FileInfo, error) {
			norm := strings.ToLower(strings.ReplaceAll(path, "/", `\`))
			switch norm {
			case strings.ToLower(regNodeDir):
				return simWinFileInfo{name: "nodejs", dir: true}, nil
			case strings.ToLower(regNodeExe):
				return simWinFileInfo{name: "node.exe", dir: false}, nil
			default:
				return nil, os.ErrNotExist
			}
		},
		EvalSymlinks: func(path string) (string, error) { return path, nil },
		ReadRegistryPath: func() ([]string, error) {
			return append([]string(nil), regDirs...), nil
		},
		Environ: func() []string {
			return []string{
				`Path=C:\Windows\System32`,
				`PATHEXT=.COM;.EXE;.BAT;.CMD`,
				`USERPROFILE=C:\Users\Tester`,
			}
		},
	})
	lookPath = func(name string) (string, error) {
		if filepath.IsAbs(name) {
			return name, nil
		}
		return "", &exec.Error{Name: name, Err: lookupErr}
	}

	dir := t.TempDir()
	shim := filepath.Join(dir, "codex.cmd")
	shimText := readPiShim(t)
	if err := os.WriteFile(shim, []byte(shimText), 0o644); err != nil {
		t.Fatal(err)
	}
	wantScript := filepath.Join(dir, piShimScript)
	neverBeside := func(string) bool { return false }

	// 1. Before Node is installed (not beside shim, not on PATH, not in Registry Path): fails.
	InvalidateHarnessBinaries()
	if _, _, err := cmdShimArgv(shim, shimText, neverBeside); err == nil || !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("missing node everywhere = %v, want ErrNotFound", err)
	}

	// 2. Node installer updates live Windows Registry Path (process PATH unchanged);
	//    after invalidation, cmdShimArgv and harnessCommand unwrap via Registry node.exe.
	regDirs = []string{regNodeDir}
	InvalidateHarnessBinaries()
	prog, args, err := cmdShimArgv(shim, shimText, neverBeside)
	if err != nil {
		t.Fatalf("cmdShimArgv via live Registry Path failed: %v", err)
	}
	if prog != regNodeExe || !reflect.DeepEqual(args, []string{wantScript}) {
		t.Fatalf("cmdShimArgv = (%q, %q), want (%q, [%q])", prog, args, regNodeExe, wantScript)
	}

	// Through harnessCommand with a real shim file on disk (no node.exe beside it).
	prog2, pre2, err := harnessCommand(shim, BackendCodex)
	if err != nil || prog2 != regNodeExe || !reflect.DeepEqual(pre2, []string{wantScript}) {
		t.Fatalf("harnessCommand via live Registry Path = (%q, %q, %v), want (%q, [%q])", prog2, pre2, err, regNodeExe, wantScript)
	}

	// 3. node.exe beside the shim still takes priority over Registry Path (D6).
	besideNode := filepath.Join(dir, "node.exe")
	progBeside, argsBeside, err := cmdShimArgv(shim, shimText, func(p string) bool { return p == besideNode })
	if err != nil || progBeside != besideNode || !reflect.DeepEqual(argsBeside, []string{wantScript}) {
		t.Fatalf("beside node.exe priority = (%q, %q, %v), want (%q, [%q])", progBeside, argsBeside, err, besideNode, wantScript)
	}

	// 4. exec.ErrDot from node PATH lookup is preserved and never falls back to Registry Path.
	lookupErr = exec.ErrDot
	InvalidateHarnessBinaries()
	if _, _, err := cmdShimArgv(shim, shimText, neverBeside); !errors.Is(err, exec.ErrDot) {
		t.Fatalf("node ErrDot = %v, want exec.ErrDot without Registry fallback", err)
	}
}

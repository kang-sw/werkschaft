package execjob

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsharnessenv"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

// workerExecSecret marks every synthetic credential, so a check can look for
// one anywhere without printing an environment.
const workerExecSecret = "synthetic-live-"

const workerExecSession = "synthetic-session"

func workerExecIssued() []string {
	return []string{
		wsharnessenv.WorkerToken + "=" + workerExecSecret + "token",
		wsharnessenv.WorkerEndpoint + "=http://127.0.0.1:1/" + workerExecSecret + "endpoint",
		wsharnessenv.WorkerSessionKey + "=" + workerExecSession,
		wsharnessenv.WorkerMarker + "=1",
	}
}

// workerExecSources are the identities a worker's MCP environment may hold.
func workerExecSources() map[string][]string {
	issued := workerExecIssued()
	return map[string][]string{"issued": issued, "token only": issued[:1], "session key only": issued[2:3], "marker only": issued[3:]}
}

// workerExecBlanks is an overlay that blanks every scrubbed name at once.
func workerExecBlanks() map[string]string {
	return map[string]string{wsharnessenv.WorkerToken: "", wsharnessenv.WorkerEndpoint: "", wsharnessenv.WorkerMarker: ""}
}

// v0562GrantsLead is the v0.56.2 runner grant (hosted_cli.go, proxy.go): any
// ws-mcp without a token got the lead's runner.
func v0562GrantsLead(env map[string]string) bool {
	return strings.TrimSpace(env[wsharnessenv.WorkerToken]) == ""
}

// checkWorkerExecEnv checks a worker's exec environment. Failures name
// variables, never values.
func checkWorkerExecEnv(t *testing.T, env map[string]string) {
	t.Helper()
	for name, want := range map[string]string{wsharnessenv.WorkerToken: wsharnessenv.WorkerTokenSentinel, wsharnessenv.WorkerEndpoint: "", wsharnessenv.WorkerMarker: "1"} {
		if got, set := env[name]; !set || got != want {
			t.Errorf("%s: set=%v, not the scrubbed value", name, set)
		}
	}
	for name, value := range env {
		if strings.Contains(value, workerExecSecret) {
			t.Errorf("%s holds a credential", name)
		}
	}
	if v0562GrantsLead(env) {
		t.Error("a v0.56.2 daemon would grant the lead runner")
	}
}

func TestWorkerExecOverlayEnv(t *testing.T) {
	for source, identity := range workerExecSources() {
		base := append([]string{"KEEP=1"}, identity...)
		for name, overlay := range map[string]map[string]string{"none": nil, "blanks": workerExecBlanks(), "reissued": {wsharnessenv.WorkerToken: workerExecSecret + "overlay"}} {
			t.Run(source+"/"+name, func(t *testing.T) {
				original := slices.Clone(base)
				env := environMap(OverlayEnv(base, overlay))
				checkWorkerExecEnv(t, env)
				if env["KEEP"] != "1" {
					t.Error("an unrelated variable was lost")
				}
				if !slices.Equal(base, original) {
					t.Error("the caller's environment changed")
				}
			})
		}
	}
	t.Run("identity from the overlay", func(t *testing.T) {
		checkWorkerExecEnv(t, environMap(OverlayEnv([]string{"KEEP=1"}, map[string]string{wsharnessenv.WorkerToken: workerExecSecret + "overlay"})))
	})
	t.Run("process environment", func(t *testing.T) {
		for _, kv := range workerExecIssued() {
			name, value, _ := strings.Cut(kv, "=")
			t.Setenv(name, value)
		}
		checkWorkerExecEnv(t, environMap(OverlayEnv(nil, workerExecBlanks())))
	})
	t.Run("lead", func(t *testing.T) {
		got := environMap(OverlayEnv([]string{"KEEP=1", "OVER=old"}, map[string]string{"OVER": "new"}))
		want := map[string]string{"KEEP": "1", "OVER": "new"}
		if runtime.GOOS == "windows" {
			want["PYTHONUTF8"], want["PYTHONIOENCODING"] = "1", "utf-8"
		}
		if !maps.Equal(got, want) {
			t.Error("a lead's exec environment changed")
		}
	})
}

// TestWorkerExecHostedLaunch hands raw environments to the hosted launch, the
// last seam before a holder starts the job or its remote controller.
func TestWorkerExecHostedLaunch(t *testing.T) {
	writeRemoteProfilesConfig(t, `{"builder":{"host":"build-host","remote_root":"/build"}}`)
	fx := newHostedFixture(t, time.Hour)
	defer fx.h.Close()
	fx.h.opts.LockBinary = "/native/ws-mcp"
	const jobTemp = "/synthetic/job-tmp"
	explicit := map[string]string{"FOO": "bar"}
	noisy := maps.Clone(explicit)
	maps.Copy(noisy, workerExecBlanks())
	noisy["ws_mcp_pi_token"] = workerExecSecret + "folded"

	for _, launch := range []struct {
		name   string
		remote bool
		req    func() HostedLaunch
	}{
		{"run", false, func() HostedLaunch { return HostedLaunch{Tool: "exec.run"} }},
		{"legacy", false, func() HostedLaunch { return HostedLaunch{Tool: "exec.spawn", Legacy: true} }},
		{"local locked", false, func() HostedLaunch { return HostedLaunch{Tool: "exec.locked", Lock: &LockSpec{Lane: "build"}} }},
		{"remote locked", true, func() HostedLaunch {
			return HostedLaunch{Tool: "exec.locked", Env: noisy, Lock: &LockSpec{Lane: "build", Profile: "builder", Project: "project"}}
		}},
		{"remote hold", true, func() HostedLaunch {
			return HostedLaunch{Tool: "exec.locked", Env: noisy, Lock: &LockSpec{Lane: "build", Profile: "builder", Project: "project", Mode: wslockremote.ModeHold}}
		}},
		{"remote probe", false, func() HostedLaunch {
			return HostedLaunch{Tool: "exec.run", Probe: &ProbeSpec{Profile: "builder", Project: "project"}}
		}},
	} {
		sources := workerExecSources()
		sources["lead"] = nil
		for source, identity := range sources {
			t.Run(launch.name+"/"+source, func(t *testing.T) {
				req := launch.req()
				req.Async = true
				req.Environ = append([]string{"KEEP=1", "GOTMPDIR=" + jobTemp}, identity...)
				v, err := fx.launch(context.Background(), nil, req)
				if err != nil {
					t.Fatal(err)
				}
				defer fx.holders.exit(v.HolderID, 0)
				spawn := fx.holders.spawnOf(v.HolderID)
				if spawn.Env["KEEP"] != "1" || spawn.Env["GOTMPDIR"] != jobTemp {
					t.Error("an unrelated variable or the job's GOTMPDIR was lost")
				}
				if identity == nil {
					for _, name := range []string{wsharnessenv.WorkerToken, wsharnessenv.WorkerEndpoint, wsharnessenv.WorkerMarker} {
						if _, set := spawn.Env[name]; set {
							t.Errorf("a lead's job holds %s", name)
						}
					}
					return
				}
				checkWorkerExecEnv(t, spawn.Env)
				if _, had := environMap(identity)[wsharnessenv.WorkerSessionKey]; had && spawn.Env[wsharnessenv.WorkerSessionKey] != workerExecSession {
					t.Errorf("%s was lost", wsharnessenv.WorkerSessionKey)
				}
				if strings.Contains(strings.Join(spawn.Argv, "\n"), workerExecSecret) {
					t.Error("the holder's arguments hold a credential")
				}
				if !launch.remote {
					return
				}
				// Only the caller's own overrides cross to the target.
				raw, _ := flagValue(spawn.Argv, "--env-json")
				var sent map[string]string
				if err := json.Unmarshal([]byte(raw), &sent); err != nil {
					t.Fatal("--env-json is not a string map")
				}
				if !reflect.DeepEqual(sent, explicit) {
					t.Error("--env-json is not exactly the explicit overrides")
				}
				if req.Lock.Env != nil {
					t.Error("the caller's lock spec changed")
				}
			})
		}
	}
}

// TestWorkerExecReadOnlyLaunch covers the allowlisted environment, which
// drops the identity before it is added back.
func TestWorkerExecReadOnlyLaunch(t *testing.T) {
	root := t.TempDir()
	path := "PATH=" + os.Getenv("PATH")
	launches := map[string]func([]string) (HostedLaunch, error){
		"argv": func(env []string) (HostedLaunch, error) {
			return ReadOnlyArgvLaunch("w", "exec.run", root, root, []string{"git", "log"}, env, nil)
		},
		"shell": func(env []string) (HostedLaunch, error) {
			return ReadOnlyShellLaunch("w", "exec.shell", root, "", "git log", env, nil)
		},
	}
	for name, launch := range launches {
		for source, identity := range workerExecSources() {
			t.Run(name+"/"+source, func(t *testing.T) {
				req, err := launch(append([]string{path, "DROPPED=1"}, identity...))
				if err != nil {
					t.Fatal(err)
				}
				env := environMap(req.Environ)
				checkWorkerExecEnv(t, env)
				if _, kept := env["DROPPED"]; kept {
					t.Error("the allowlist was widened")
				}
			})
		}
		t.Run(name+"/no identity", func(t *testing.T) {
			req, err := launch([]string{path})
			if err != nil {
				t.Fatal(err)
			}
			if wsharnessenv.IsWorker(req.Environ) {
				t.Error("a launch without a worker identity gained one")
			}
		})
	}
}

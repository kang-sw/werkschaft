package mcp

import (
	"errors"
	"fmt"
	"maps"
	"strings"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func probeLaunchSpec(args map[string]any) (*execjob.ProbeSpec, error) {
	allowed := map[string]bool{"session_key": true, "profile": true, "cmd": true, "exe": true, "args": true, "cwd": true, "env": true, "lane": true, "timeout_sec": true, "async": true, "max_bytes": true}
	for field := range args {
		if !allowed[field] {
			return nil, fmt.Errorf("exec.probe: %s is not permitted", field)
		}
	}
	for _, field := range []string{"lane", "cwd"} {
		if raw, present := args[field]; present {
			if _, ok := raw.(string); !ok {
				return nil, fmt.Errorf("exec.probe: %s must be a string", field)
			}
		}
	}
	if raw, present := args["args"]; present {
		switch values := raw.(type) {
		case []string:
		case []any:
			for _, value := range values {
				if _, ok := value.(string); !ok {
					return nil, errors.New("exec.probe: args must be a string array")
				}
			}
		default:
			return nil, errors.New("exec.probe: args must be a string array")
		}
	}
	if raw, present := args["async"]; present {
		if _, ok := raw.(bool); !ok {
			return nil, errors.New("exec.probe: async must be boolean")
		}
	}
	if raw, present := args["env"]; present {
		switch values := raw.(type) {
		case map[string]string:
		case map[string]any:
			for _, value := range values {
				if _, ok := value.(string); !ok {
					return nil, errors.New("exec.probe: env values must be strings")
				}
			}
		default:
			return nil, errors.New("exec.probe: env must be an object")
		}
	}
	profile, ok := args["profile"].(string)
	if !ok || profile == "" {
		return nil, errors.New("exec.probe: profile is required")
	}
	if err := wslockremote.ValidateProfileName(profile); err != nil {
		return nil, err
	}
	raw, _ := wsconfig.GlobalOverride(wsconfig.Options{}, wslockremote.ProfilesConfigKey)
	profiles, err := wslockremote.ParseProfiles(raw)
	if err != nil {
		return nil, err
	}
	if _, ok := profiles[profile]; !ok {
		return nil, fmt.Errorf("exec.probe: unknown remote profile %q", profile)
	}
	_, cmd := args["cmd"]
	_, exe := args["exe"]
	if cmd == exe {
		return nil, errors.New("exec.probe: exactly one of cmd or exe is required")
	}
	field := "exe"
	if cmd {
		field = "cmd"
	}
	value, ok := args[field].(string)
	if !ok || strings.TrimSpace(value) == "" {
		return nil, errors.New("exec.probe: payload must not be empty")
	}
	if _, ok := args["args"]; ok && !exe {
		return nil, errors.New("exec.probe: args requires exe")
	}
	timeout, err := exactIntegerArgument(args, "timeout_sec", 0)
	if err != nil {
		return nil, err
	}
	if err := wslockremote.ValidateProbeTimeoutSec(int64(timeout)); err != nil {
		return nil, err
	}
	lane, _ := args["lane"].(string)
	lane, err = wslock.NormalizeLane(lane)
	if err != nil {
		return nil, err
	}
	return &execjob.ProbeSpec{Profile: profile, Lane: lane, TimeoutSec: timeout}, nil
}
func formatHostedProbe(b *strings.Builder, v execjob.HostedView) {
	if v.ProbeID == "" {
		return
	}
	fmt.Fprintf(b, "profile: %s\nlane: %s\n", v.ProbeProfile, v.ProbeLane)
	if v.ProbeResult != "" {
		fmt.Fprintf(b, "probe_result: %s\n", v.ProbeResult)
	}
}
func (s *Server) remoteProbeLaunch(owner, name, root, cwdArg string, args map[string]any, overlay map[string]string, probe *execjob.ProbeSpec, readOnly bool, reach execjob.Reach) (execjob.HostedLaunch, error) {
	spec := *probe

	cwd, err := execjob.ResolveWorkingDir(root, cwdArg)
	if err != nil {
		return execjob.HostedLaunch{}, err
	}
	_, project, _, err := wsstate.NewManager(wsstate.Options{Env: s.environ()}).Resolve(root)
	if err != nil {
		return execjob.HostedLaunch{}, err
	}
	spec.Project = project.RepoBasename
	if len(overlay) > 0 {
		spec.Env = maps.Clone(overlay)
	} else {
		spec.Env = nil
	}
	req := execjob.HostedLaunch{Owner: owner, Tool: name, Root: root, Cwd: cwd, Environ: execjob.OverlayEnv(s.environ(), overlay), Env: overlay, Probe: &spec}
	if exe, ok := args["exe"].(string); ok {
		req.Argv = append([]string{exe}, stringList(args["args"])...)
		req.Display = displayArgv(req.Argv)
	} else {
		line, _ := args["cmd"].(string)
		spec.Shell = true
		req.Argv = []string{line}
		req.Command, req.Display = line, line
	}
	if readOnly {
		if err := execjob.CheckRemoteReadOnly(&req, reach); err != nil {
			return req, err
		}
	}
	*probe = spec
	return req, nil
}

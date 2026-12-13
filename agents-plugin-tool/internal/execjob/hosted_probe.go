package execjob

import (
	"encoding/json"
	"errors"
	"strconv"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

// ProbeSpec describes an unlocked remote payload. It has no admission state.
type ProbeSpec struct {
	Profile, Lane, Project, Worktree, RemoteCwd string
	Env                                         map[string]string
	Shell                                       bool
	TimeoutSec                                  int
}

func (h *Hosted) prepareProbe(req *HostedLaunch) error {
	if req.Probe == nil {
		return nil
	}
	if req.Lock != nil || req.Legacy {
		return errors.New("remote exec cannot use a lock or legacy launch")
	}
	if req.ReadOnly {
		return CheckRemoteReadOnly(req, Reach{})
	}
	if h.opts.LockBinary == "" {
		return errors.New("remote exec: no controller binary configured")
	}
	spec := *req.Probe
	if spec.Profile == "" {
		return errors.New("remote exec: profile is required")
	}
	if err := wslockremote.ValidateProfileName(spec.Profile); err != nil {
		return err
	}
	if err := wslockremote.ValidateProbeTimeoutSec(int64(spec.TimeoutSec)); err != nil {
		return err
	}
	lane, err := wslock.NormalizeLane(spec.Lane)
	if err != nil {
		return err
	}
	spec.Lane = lane
	// Share remote cwd/environment validation while retaining an independent spec.
	remote := LockSpec{Profile: spec.Profile, TimeoutSet: true, TimeoutSec: spec.TimeoutSec, Env: spec.Env}
	if err := prepareRemoteLock(req, &remote); err != nil {
		return err
	}
	spec.Worktree, spec.RemoteCwd, spec.Env = remote.Worktree, remote.RemoteCwd, remote.Env
	req.Probe = &spec
	return nil
}

func (h *Hosted) probeArgv(row HostedJobRow, payload []string, spec *ProbeSpec, address, token string) []string {
	argv := []string{h.opts.LockBinary, "lock", "probe", "--domain", row.ProbeID, "--profile", spec.Profile, "--project", spec.Project, "--worktree", spec.Worktree, "--lane", spec.Lane, "--cwd", spec.RemoteCwd, "--timeout-sec", strconv.Itoa(spec.TimeoutSec)}
	if len(spec.Env) > 0 {
		raw, _ := json.Marshal(spec.Env)
		argv = append(argv, "--env-json", string(raw))
	}
	if spec.Shell {
		argv = append(argv, "--shell")
	}
	if h.opts.LockSSHProgram != "" {
		argv = append(argv, "--ssh-program", h.opts.LockSSHProgram)
	}
	argv = append(argv, "--cancel-address", address, "--cancel-token", token, "--")
	return append(argv, payload...)
}

func newProbeID() string { return uuid.NewString() }

func (h *Hosted) settleProbeLocked(j *hostedJob) {
	if j.row.ProbeID == "" || j.row.ExitCode == nil {
		return
	}
	result, ok := wslockremote.ParseProbeResult(j.out.TailResident(StreamStderr, int(h.opts.JobBytes)).Data, j.row.ProbeID, *j.row.ExitCode)
	if ok {
		raw, _ := json.Marshal(result)
		j.row.ProbeResult = string(raw)
	}
}

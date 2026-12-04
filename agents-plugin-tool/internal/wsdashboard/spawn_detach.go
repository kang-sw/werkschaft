package wsdashboard

import (
	"errors"
	"fmt"
	"os/exec"
)

type detachMode int

const (
	detachCold detachMode = iota
	detachReplace
	detachStrict
)

const breakawayWarning = "breakaway denied; daemon starts inside caller's job"

// detachedStarter keeps the non-strict lifetime decision testable on every OS.
// Strict Electron starts use their existing marker/retry contract instead.
type detachedStarter struct {
	startBreakaway func() (*exec.Cmd, error)
	startInJob     func() (*exec.Cmd, error)
	denied         func(error) bool
	inJob          func(*exec.Cmd) (bool, error)
	terminate      func(*exec.Cmd)
	warn           func(string)
	jobLifetime    bool
}

func breakawayDeniedError(cause error) error {
	return fmt.Errorf("breakaway denied; refusing daemon replacement inside caller's job (set WS_MCP_DAEMON_JOB_LIFETIME=1 to opt in): %w", cause)
}

func (s detachedStarter) start(mode detachMode) (*exec.Cmd, error) {
	cmd, err := s.startBreakaway()
	if err != nil {
		if !s.denied(err) {
			return cmd, err
		}
		if mode == detachReplace && !s.jobLifetime {
			return nil, breakawayDeniedError(err)
		}
		s.warn(breakawayWarning)
		return s.startInJob()
	}
	contained, probeErr := s.inJob(cmd)
	if !contained && probeErr == nil {
		return cmd, nil
	}
	if mode == detachReplace && !s.jobLifetime {
		if probeErr == nil {
			probeErr = errors.New("successor is still in a job after breakaway")
		}
		// No admission byte has been sent. Kill and reap before returning;
		// PrepareDetachedSuccessor then closes the admission pipe on error.
		s.terminate(cmd)
		return nil, breakawayDeniedError(probeErr)
	}
	s.warn(breakawayWarning)
	return cmd, nil
}

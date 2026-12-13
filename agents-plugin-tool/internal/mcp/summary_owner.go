package mcp

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
)

var errLiveAdmissionRetired = errors.New("live attachment admission retired")

// lockAdmission serializes disk effects with registration and local revocation.
func (ls *liveSession) lockAdmission() (func(), error) {
	if ls.admissionFence != nil {
		ls.admissionFence.Lock()
	}
	release := func() {
		if ls.admissionFence != nil {
			ls.admissionFence.Unlock()
		}
	}
	if !ls.canWriteAdmission() {
		release()
		return nil, errLiveAdmissionRetired
	}
	return release, nil
}

func (s *Server) terminalRowOwned(dir, replyID string) bool {
	row, err := wsdashboard.ReadRegistration(dir, replyID)
	return err == nil && !row.Hosted && !row.Agent && row.EndedAt == "" && row.HarnessPID == s.harnessPID() && row.MCPOwnerPID == s.ownerPID
}

// EndedAt retires registration renewal, not the already admitted generation.
// The RAM admission horizon is checked before reading this ownership evidence.
func (s *Server) terminalRowGenerationOwned(dir, replyID string) bool {
	row, err := wsdashboard.ReadRegistration(dir, replyID)
	return err == nil && !row.Hosted && !row.Agent && row.HarnessPID == s.harnessPID() && row.MCPOwnerPID == s.ownerPID
}

func (s *Server) summaryCapable(ls *liveSession) bool {
	_, owned := ls.slot.(wsdashboard.LiveSlotOwner)
	o := s.intakeOrder()
	return o != nil && owned && s.ownerPID > 0 && s.harnessPID() > 0 && s.hostedSessionKey() == "" && s.lifecycleOf(s.currentHarness()).TerminalSummaries
}

// lockSummaryOwner fences both the actual daemon slot generation and the
// terminal/hosted registration handoff, under the same lock takeover uses.
func (s *Server) lockSummaryOwner(ls *liveSession) (func(), error) {
	releaseAdmission, err := ls.lockAdmission()
	if err != nil {
		return nil, err
	}
	success := false
	defer func() {
		if !success {
			releaseAdmission()
		}
	}()
	owner, ok := ls.slot.(wsdashboard.LiveSlotOwner)
	if !ok {
		return nil, fmt.Errorf("reasoning summary receiver has no daemon ownership")
	}
	dir := filepath.Dir(filepath.Dir(ls.dir))
	unlock, err := wsdashboard.LockRegistration(dir, ls.replyID)
	if err != nil {
		return nil, err
	}
	if !s.terminalRowGenerationOwned(dir, ls.replyID) {
		unlock()
		return nil, fmt.Errorf("reasoning summary terminal ownership changed")
	}
	release, ok := owner.LockOwner()
	if !ok {
		unlock()
		return nil, fmt.Errorf("reasoning summary connection generation retired")
	}
	success = true
	return func() { release(); unlock(); releaseAdmission() }, nil
}

func (s *Server) publishSummaryOwned(ls *liveSession, snap wslive.Snapshot) {
	releaseAdmission, err := ls.lockAdmission()
	if err != nil {
		return
	}
	retired := false
	defer func() {
		releaseAdmission()
		if retired {
			ls.stop()
		}
	}()
	dir := filepath.Dir(filepath.Dir(ls.dir))
	unlock, err := wsdashboard.LockRegistration(dir, ls.replyID)
	if err != nil {
		return
	}
	if !s.terminalRowGenerationOwned(dir, ls.replyID) {
		retired = true
		unlock()
		return
	}
	// Publish checks its actual slot generation itself; keep the registration
	// lock through that check, without recursively taking the slot mutex.
	ls.slot.Publish(snap)
	unlock()
}

func (ls *liveSession) withSlotOwner(write func() error) error {
	if ls.owner != nil {
		release, err := ls.owner()
		if err != nil {
			return err
		}
		defer release()
		return write()
	}
	releaseAdmission, err := ls.lockAdmission()
	if err != nil {
		return err
	}
	defer releaseAdmission()
	if owner, ok := ls.slot.(wsdashboard.LiveSlotOwner); ok {
		release, owned := owner.LockOwner()
		if !owned {
			return fmt.Errorf("live connection generation retired")
		}
		defer release()
	}
	return write()
}

func (ls *liveSession) summaryStore() *wslive.SummaryCommits {
	return wslive.SummaryStore(wslive.RingDir(ls.dir))
}

// retrySummaryCommits is receiver-owned recovery: callbacks run at the existing
// heartbeat cadence and never replay an intake batch. Accepted pending candidates
// survive connection/slot changes because the store is session-scoped RAM.
func (ls *liveSession) recoverSummaryCommits() (int, error) {
	var n int
	err := ls.withSlotOwner(func() error {
		var err error
		n, err = ls.summaryStore().Retry(wslive.RingDir(ls.dir))
		return err
	})
	return n, err
}

func (ls *liveSession) retrySummaryCommits() {
	if ls.slot == nil || !ls.summaryStore().Pending() {
		return
	}
	var n int
	err := ls.withSlotOwner(func() error {
		var err error
		n, err = ls.summaryStore().Try(wslive.RingDir(ls.dir))
		return err
	})
	if err != nil && !errors.Is(err, errLiveAdmissionRetired) {
		ls.debug("dashboard.summary_write_error", map[string]any{"error": err.Error()})
	}
	if n > 0 {
		ls.slot.RingAppended()
	}
}

package mcp

import (
	"context"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
)

// Runtime readers query bounded, in-memory admission domains. Nil readers mean
// unknown, rather than claiming that the worktree has no occupants or jobs.
type worktreeListRuntime struct {
	Occupancy  func(context.Context, string) (worktreeOccupancy, error)
	ActiveJobs func(string) int
}

type worktreeRuntimeSnapshot struct {
	ObservedAt           string                       `json:"observed_at"`
	Occupants            []wsagent.BoundWorktreeChild `json:"occupants"`
	ActiveJobs           *int                         `json:"active_jobs"`
	ProvisioningReserved bool                         `json:"provisioning_reserved"`
	Provisioning         *worktreeProvisionState      `json:"provisioning,omitempty"`
	Warnings             []string                     `json:"warnings,omitempty"`
}

func describeWorktreeRuntime(ctx context.Context, e worktreeEntry, adminDir string, adminErr error, readers worktreeListRuntime) *worktreeRuntimeSnapshot {
	snap := &worktreeRuntimeSnapshot{ObservedAt: formatFactTime(time.Now())}
	if readers.Occupancy != nil {
		occ, err := readers.Occupancy(ctx, e.Path)
		if err != nil {
			snap.Warnings = append(snap.Warnings, "cannot read runtime occupancy: "+err.Error())
		} else {
			snap.Occupants = append([]wsagent.BoundWorktreeChild{}, occupyingChildren(occ.Children)...)
		}
	}
	if readers.ActiveJobs != nil {
		n := readers.ActiveJobs(e.Path)
		snap.ActiveJobs = &n
	}
	// Git's existing porcelain inventory already carries the native lock
	// reason. Ordinary and user-locked entries need no additional file reads.
	snap.ProvisioningReserved = e.Locked && strings.HasPrefix(e.LockReason, worktreeProvisionLockPrefix)
	if snap.ProvisioningReserved {
		if adminErr != nil {
			snap.Warnings = append(snap.Warnings, "cannot read provisioning reservation: "+adminErr.Error())
		} else if st, _, err := readWorktreeProvisionState(adminDir); err != nil {
			snap.Warnings = append(snap.Warnings, "cannot read provisioning reservation: "+err.Error())
		} else {
			snap.Provisioning = st
		}
	}
	return snap
}

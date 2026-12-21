package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsholder"
)

// holderCutoverIntentFile is the private bounded crash-recovery marker
// written beside daemon-minor-floor (storage type 5: a small owner-only
// file replaced atomically). It is part of the floor commit: written after
// the read-only consented stage and before the atomic floor advance, and
// honored only on a later start whose committed floor already reaches the
// cutover floor. A marker found before that floor commits is a pre-floor
// crash remnant — it is cleaned without being honored, so it can never
// authorize a later unconsented crossing.
const holderCutoverIntentFile = "daemon-cutover-intent"

const (
	holderCutoverIntentSchemaVersion = 1
	holderCutoverIntentMaxBytes      = 1 << 20
	holderCutoverIntentMaxIDs        = 4096
	holderCutoverIntentMaxJobIDLen   = 128
)

// errHolderCutoverIntentCorrupt marks a malformed, oversized, future-schema
// or otherwise uninterpretable cutover intent marker. Startup fails closed
// and retains the marker for inspection; it is never silently dropped.
var errHolderCutoverIntentCorrupt = errors.New("holder cutover intent is corrupt or unreadable")

// holderCutoverIntent is the persisted pending-recovery set. AgentIDs are
// the original consented candidates: after a partial repair or a partially
// settled crash they may no longer recompute as candidates (registration
// stopped, binding cleared, turn settled), so a restart unions them with
// the recomputed plan to keep their lifecycle settlement protected.
type holderCutoverIntent struct {
	SchemaVersion int      `json:"schema_version"`
	Candidate     string   `json:"candidate"`
	Floor         string   `json:"floor"`
	AgentIDs      []string `json:"agent_ids,omitempty"`
	RepairIDs     []string `json:"repair_ids,omitempty"`
	ExecJobIDs    []string `json:"exec_job_ids,omitempty"`
}

// holderCutoverStage is the read-only staged cutover plan: record
// candidates/repairs from planHolderCutoverRecords(consent=true) and the
// hosted-exec running rows from execjob.PlanHostedCutover. Staging performs
// no persistent writes; application happens only after the floor commits.
type holderCutoverStage struct {
	records holderRecordPlan
	hosted  execjob.HostedCutoverPlan
}

func (s holderCutoverStage) agentIDs() []string {
	return append([]string(nil), s.records.agentIDs...)
}

func (s holderCutoverStage) hasWork() bool {
	return len(s.records.agentIDs) > 0 || len(s.records.repairs) > 0 || len(s.hosted.RunningIDs()) > 0
}

func (s holderCutoverStage) repairIDs() []string {
	ids := make([]string, 0, len(s.records.repairs))
	for _, rep := range s.records.repairs {
		ids = append(ids, rep.id)
	}
	sort.Strings(ids)
	return ids
}

// stageHolderCutover builds the consented read-only plan under
// dashboard.lock. Legacy holder descriptors still refuse (the opt-in stop
// runs before staging on a fresh crossing and refuses them there; on a
// pending-floor restart they refuse settlement instead of being
// reconciled). Recoverable dead-record candidates stage a plan; corruption
// and future schemas refuse. It never writes.
func stageHolderCutover(ctx context.Context, dir string) (holderCutoverStage, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return holderCutoverStage{}, err
	}
	if dir == "" {
		return holderCutoverStage{}, errors.New("holder cutover stage: empty dashboard directory")
	}
	if err := wsholder.PreflightLegacyHolders(ctx, dir); err != nil {
		return holderCutoverStage{}, fmt.Errorf("holder cutover stage: legacy holders: %w", classifyCutoverError(err))
	}
	if err := ctx.Err(); err != nil {
		return holderCutoverStage{}, err
	}
	records, err := planHolderCutoverRecords(ctx, dir, true)
	if err != nil {
		return holderCutoverStage{}, fmt.Errorf("holder cutover stage: records: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return holderCutoverStage{}, err
	}
	hosted, err := execjob.PlanHostedCutover(ctx, dir)
	if err != nil {
		return holderCutoverStage{}, fmt.Errorf("holder cutover stage: hosted exec: %w", err)
	}
	return holderCutoverStage{records: records, hosted: hosted}, nil
}

// holderCutoverIntentFromStage snapshots a stage into the persisted intent.
func holderCutoverIntentFromStage(candidate string, stage holderCutoverStage) holderCutoverIntent {
	candidateMinor, _ := parseMinorFromVersion(candidate)
	return holderCutoverIntent{
		SchemaVersion: holderCutoverIntentSchemaVersion,
		Candidate:     candidate,
		Floor:         candidateMinor.String(),
		AgentIDs:      stage.agentIDs(),
		RepairIDs:     stage.repairIDs(),
		ExecJobIDs:    stage.hosted.RunningIDs(),
	}
}

// unionCutoverAgentIDs merges the persisted original candidate IDs with a
// recomputed restart plan. Originals stay protected even when partial
// repairs/settlement made them recompute as settled; recomputed-only IDs
// (work staged before the crash that only now surfaces) join them.
func unionCutoverAgentIDs(original, recomputed []string) ([]string, error) {
	seen := make(map[string]struct{}, len(original)+len(recomputed))
	union := make([]string, 0, len(original)+len(recomputed))
	add := func(ids []string) error {
		for _, id := range ids {
			if !ValidReplyID(id) {
				return fmt.Errorf("%w: invalid candidate id %q", errHolderCutoverIntentCorrupt, id)
			}
			if _, dup := seen[id]; dup {
				continue
			}
			if len(union) >= holderCutoverIntentMaxIDs {
				return fmt.Errorf("%w: candidate set exceeds %d ids", errHolderCutoverIntentCorrupt, holderCutoverIntentMaxIDs)
			}
			seen[id] = struct{}{}
			union = append(union, id)
		}
		return nil
	}
	if err := add(original); err != nil {
		return nil, err
	}
	if err := add(recomputed); err != nil {
		return nil, err
	}
	sort.Strings(union)
	return union, nil
}

func normalizeCutoverIntentIDs(ids []string, what string) ([]string, error) {
	if len(ids) > holderCutoverIntentMaxIDs {
		return nil, fmt.Errorf("%w: %s exceeds %d ids", errHolderCutoverIntentCorrupt, what, holderCutoverIntentMaxIDs)
	}
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if what == "exec_job_ids" {
			if id == "" || len(id) > holderCutoverIntentMaxJobIDLen {
				return nil, fmt.Errorf("%w: invalid exec job id", errHolderCutoverIntentCorrupt)
			}
		} else if !ValidReplyID(id) {
			return nil, fmt.Errorf("%w: invalid %s id %q", errHolderCutoverIntentCorrupt, what, id)
		}
		if _, dup := seen[id]; dup {
			return nil, fmt.Errorf("%w: duplicate %s id %q", errHolderCutoverIntentCorrupt, what, id)
		}
		seen[id] = struct{}{}
	}
	out := append([]string(nil), ids...)
	sort.Strings(out)
	return out, nil
}

func validateHolderCutoverIntent(intent holderCutoverIntent) (holderCutoverIntent, error) {
	if intent.SchemaVersion != holderCutoverIntentSchemaVersion {
		return holderCutoverIntent{}, fmt.Errorf("%w: schema_version %d", errHolderCutoverIntentCorrupt, intent.SchemaVersion)
	}
	candidate, ok := parseMinorFromVersion(intent.Candidate)
	if !ok {
		return holderCutoverIntent{}, fmt.Errorf("%w: unparseable candidate %q", errHolderCutoverIntentCorrupt, intent.Candidate)
	}
	if candidate.Compare(holderCutoverFloor) < 0 {
		return holderCutoverIntent{}, fmt.Errorf("%w: candidate %q is below the cutover floor", errHolderCutoverIntentCorrupt, intent.Candidate)
	}
	floor, err := ParseMinorFloor(intent.Floor)
	if err != nil {
		return holderCutoverIntent{}, fmt.Errorf("%w: %v", errHolderCutoverIntentCorrupt, err)
	}
	if floor.Compare(candidate) != 0 {
		return holderCutoverIntent{}, fmt.Errorf("%w: floor %s does not match candidate %s", errHolderCutoverIntentCorrupt, floor, candidate)
	}
	var err2 error
	if intent.AgentIDs, err2 = normalizeCutoverIntentIDs(intent.AgentIDs, "agent_ids"); err2 != nil {
		return holderCutoverIntent{}, err2
	}
	if intent.RepairIDs, err2 = normalizeCutoverIntentIDs(intent.RepairIDs, "repair_ids"); err2 != nil {
		return holderCutoverIntent{}, err2
	}
	if intent.ExecJobIDs, err2 = normalizeCutoverIntentIDs(intent.ExecJobIDs, "exec_job_ids"); err2 != nil {
		return holderCutoverIntent{}, err2
	}
	return intent, nil
}

// writeHolderCutoverIntent persists the bounded intent atomically (owner-
// only) beside the minor floor. Callers invoke it only after the read-only
// stage and before the floor advance, under dashboard.lock.
func writeHolderCutoverIntent(dir string, intent holderCutoverIntent) error {
	normalized, err := validateHolderCutoverIntent(intent)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(normalized)
	if err != nil {
		return fmt.Errorf("marshal holder cutover intent: %w", err)
	}
	if len(raw) > holderCutoverIntentMaxBytes {
		return fmt.Errorf("%w: intent exceeds %d bytes", errHolderCutoverIntentCorrupt, holderCutoverIntentMaxBytes)
	}
	return writePrivateFile(dir, holderCutoverIntentFile, append(raw, '\n'))
}

// readHolderCutoverIntent reads the bounded intent marker. Absent reads
// (zero, false, nil). A symlink, non-regular, oversized, malformed,
// future-schema or changed-while-reading marker is corruption and fails
// closed with the marker retained.
func readHolderCutoverIntent(dir string) (holderCutoverIntent, bool, error) {
	path := filepath.Join(dir, holderCutoverIntentFile)
	before, exists, err := statHolderCutoverRegular(path)
	if err != nil {
		return holderCutoverIntent{}, false, fmt.Errorf("%w: %v", errHolderCutoverIntentCorrupt, err)
	}
	if !exists {
		return holderCutoverIntent{}, false, nil
	}
	if before.size > holderCutoverIntentMaxBytes {
		return holderCutoverIntent{}, true, fmt.Errorf("%w: intent exceeds %d bytes", errHolderCutoverIntentCorrupt, holderCutoverIntentMaxBytes)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return holderCutoverIntent{}, true, fmt.Errorf("%w: unreadable: %v", errHolderCutoverIntentCorrupt, err)
	}
	after, existsAfter, err := statHolderCutoverRegular(path)
	if err != nil {
		return holderCutoverIntent{}, true, fmt.Errorf("%w: %v", errHolderCutoverIntentCorrupt, err)
	}
	if !existsAfter || !sameHolderCutoverStamp(before, after) {
		return holderCutoverIntent{}, true, fmt.Errorf("%w: intent changed while reading", errHolderCutoverIntentCorrupt)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var intent holderCutoverIntent
	if err := dec.Decode(&intent); err != nil {
		return holderCutoverIntent{}, true, fmt.Errorf("%w: malformed", errHolderCutoverIntentCorrupt)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return holderCutoverIntent{}, true, fmt.Errorf("%w: trailing data", errHolderCutoverIntentCorrupt)
		}
		return holderCutoverIntent{}, true, fmt.Errorf("%w: malformed", errHolderCutoverIntentCorrupt)
	}
	normalized, err := validateHolderCutoverIntent(intent)
	if err != nil {
		return holderCutoverIntent{}, true, err
	}
	return normalized, true, nil
}

// clearHolderCutoverIntent removes the marker. A missing marker is success
// (idempotent cleanup after settlement and stale-marker cleanup alike).
func clearHolderCutoverIntent(dir string) error {
	if dir == "" {
		return errors.New("holder cutover intent: empty dashboard directory")
	}
	if err := os.Remove(filepath.Join(dir, holderCutoverIntentFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("clear holder cutover intent: %w", err)
	}
	return nil
}

// holderCutoverPendingError guides a failure while a committed-floor
// recovery is pending. It makes no unchanged-floor claim (the floor is
// committed), converts every class to records-unresolved so it never
// re-opens the confirmation modal, and states that the intent is retained
// and no endpoint was published.
func holderCutoverPendingError(err error) error {
	classified := asCutoverRecordsUnresolved(classifyCutoverError(err))
	return fmt.Errorf("dashboard: holder cutover recovery under %s failed after minor floor %s was committed; pending cutover intent is retained and no endpoint was published; restart the %s daemon to resume idempotent recovery: %w", lockFileName, holderCutoverFloor, holderCutoverFloor, classified)
}

// holderCutoverIntentReadError guides a corrupt/unreadable marker refusal.
// The marker is retained for inspection and startup fails closed before
// publication; no floor claim is made (the floor may or may not be
// committed underneath a corrupt marker).
func holderCutoverIntentReadError(err error) error {
	classified := asCutoverRecordsUnresolved(classifyCutoverError(err))
	return fmt.Errorf("dashboard: holder cutover intent marker is unreadable; startup refused before publication and the marker is retained for inspection: %w", classified)
}

func reconcileHolderCutoverRegistrations(dir string, plan holderRecordPlan, logw io.Writer) error {
	return plan.reconcileRegistrations(dir, logw)
}

func reconcileHolderCutoverHosted(ctx context.Context, plan execjob.HostedCutoverPlan, logw io.Writer) error {
	return plan.Reconcile(ctx, logw)
}

package wsdashboard

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsholder"
)

// holderCutoverIntentFile is the private crash-recovery marker written
// beside daemon-minor-floor (storage type 5: a small owner-only file
// replaced atomically). It is part of the floor commit: written after the
// read-only consented stage and before the atomic floor advance, and
// honored only on a later start whose committed floor already reaches the
// marker floor. A marker found before that floor commits is a pre-floor
// crash remnant — it is cleaned without being honored, so it can never
// authorize a later unconsented crossing.
//
// Wire format (v1, line-oriented and streamable; no legacy compatibility):
//
//	ws-cutover-intent 1 <floor>\n
//	<agent-id>\n            (sorted, strictly ascending, one per line)
//	#end <count>\n
//
// There is deliberately no total-size or total-count cutoff: a consented
// valid candidate set of any size must round-trip, or recovery would fail
// closed forever on exactly the data it exists to settle. Reads stream
// line by line, never allocate from the untrusted file size, and require
// the #end sentinel with a matching count plus clean EOF, so a truncated
// file (mid-line or at a line boundary) is detected rather than silently
// honored with a partial candidate set. Only the original agent ids are
// persisted: restart recomputes registration repairs and hosted-exec rows
// from the staged plan, so repair/exec ids were never read for recovery
// and persisting them only added bounds that valid data could exceed.
const holderCutoverIntentFile = "daemon-cutover-intent"

const (
	holderCutoverIntentSchemaVersion = 1
	holderCutoverIntentHeaderPrefix  = "ws-cutover-intent"
	holderCutoverIntentEndPrefix     = "#end"
	// holderCutoverIntentMaxLineBytes bounds a single record, never the
	// file. The longest legal line is a 64-char reply id plus '\n' (65);
	// header and sentinel carry at most two int64 decimals and are
	// shorter. 128 covers every legal line with margin.
	holderCutoverIntentMaxLineBytes = 128
)

// errHolderCutoverIntentCorrupt marks a malformed, truncated,
// future-schema or otherwise uninterpretable cutover intent marker.
// Startup fails closed and retains the marker for inspection; it is never
// silently dropped. Errors wrapping it carry only static class words,
// never raw marker content (ids, floors or versions from the file).
var errHolderCutoverIntentCorrupt = errors.New("holder cutover intent is corrupt or unreadable")

// holderCutoverIntent is the persisted pending-recovery set. Floor is the
// canonical candidate minor the consent was staged for. AgentIDs are the
// original consented candidates: after a partial repair or a partially
// settled crash they may no longer recompute as candidates (registration
// stopped, binding cleared, turn settled), so a restart unions them with
// the recomputed plan to keep their lifecycle settlement protected.
type holderCutoverIntent struct {
	SchemaVersion int
	Floor         string
	AgentIDs      []string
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

// stageHolderCutover builds the consented read-only plan under
// dashboard.lock. Legacy holder descriptors still refuse (the opt-in stop
// runs before staging on a fresh crossing and refuses them there; on a
// pending-floor restart they refuse settlement instead of being
// reconciled). Recoverable dead-record candidates stage a plan; corruption
// and future schemas refuse. It never writes. Go-holder quiescence is
// not part of this stage: the ladder verifies it through the
// verifyQuiescent hook after the stop and again after remediation, so
// dead/malformed Go remnants route through post-floor quarantine
// instead of staging silently.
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
// Only the original agent ids persist; registration repairs and hosted-exec
// rows are recomputed from the staged plan on restart.
func holderCutoverIntentFromStage(candidate string, stage holderCutoverStage) holderCutoverIntent {
	candidateMinor, _ := parseMinorFromVersion(candidate)
	ids := stage.agentIDs()
	sort.Strings(ids)
	return holderCutoverIntent{
		SchemaVersion: holderCutoverIntentSchemaVersion,
		Floor:         candidateMinor.String(),
		AgentIDs:      ids,
	}
}

// unionCutoverAgentIDs merges the persisted original candidate IDs with a
// recomputed restart plan. Originals stay protected even when partial
// repairs/settlement made them recompute as settled; recomputed-only IDs
// (work staged before the crash that only now surfaces) join them.
func unionCutoverAgentIDs(original, recomputed []string) ([]string, error) {
	seen := make(map[string]struct{})
	var union []string
	add := func(ids []string) error {
		for _, id := range ids {
			if !ValidReplyID(id) {
				return fmt.Errorf("%w: invalid candidate id", errHolderCutoverIntentCorrupt)
			}
			if _, dup := seen[id]; dup {
				continue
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

// intentFloorMinor parses and canonicalizes a marker floor. The wrapped
// parse error is discarded: it echoes raw file content, which must never
// reach diagnostics.
func intentFloorMinor(intent holderCutoverIntent) (MinorVersion, error) {
	floor, err := ParseMinorFloor(intent.Floor)
	if err != nil || floor.String() != intent.Floor {
		return MinorVersion{}, fmt.Errorf("%w: malformed floor", errHolderCutoverIntentCorrupt)
	}
	if floor.Compare(holderCutoverFloor) < 0 {
		return MinorVersion{}, fmt.Errorf("%w: floor below the cutover floor", errHolderCutoverIntentCorrupt)
	}
	return floor, nil
}

// validateHolderCutoverIntent normalizes an intent for writing: canonical
// floor and a sorted, deduplicated, valid agent set of any size. Reads
// additionally enforce strict ascending order while streaming (see
// readHolderCutoverIntent), so duplicate detection there is not masked by
// this write-side normalization.
func validateHolderCutoverIntent(intent holderCutoverIntent) (holderCutoverIntent, error) {
	if intent.SchemaVersion != holderCutoverIntentSchemaVersion {
		return holderCutoverIntent{}, fmt.Errorf("%w: unsupported schema", errHolderCutoverIntentCorrupt)
	}
	floor, err := intentFloorMinor(intent)
	if err != nil {
		return holderCutoverIntent{}, err
	}
	seen := make(map[string]struct{})
	var ids []string
	for _, id := range intent.AgentIDs {
		if !ValidReplyID(id) {
			return holderCutoverIntent{}, fmt.Errorf("%w: invalid candidate id", errHolderCutoverIntentCorrupt)
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return holderCutoverIntent{
		SchemaVersion: holderCutoverIntentSchemaVersion,
		Floor:         floor.String(),
		AgentIDs:      ids,
	}, nil
}

// writeHolderCutoverIntent persists the intent atomically (owner-only)
// beside the minor floor. Callers invoke it only after the read-only stage
// and before the floor advance, under dashboard.lock. The encoded buffer
// is built from the already-validated in-memory candidate set; there is no
// total-size cutoff, so a large consented set is never refused here.
func writeHolderCutoverIntent(dir string, intent holderCutoverIntent) error {
	normalized, err := validateHolderCutoverIntent(intent)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "%s %d %s\n", holderCutoverIntentHeaderPrefix, holderCutoverIntentSchemaVersion, normalized.Floor)
	for _, id := range normalized.AgentIDs {
		buf.WriteString(id)
		buf.WriteByte('\n')
	}
	fmt.Fprintf(&buf, "%s %d\n", holderCutoverIntentEndPrefix, len(normalized.AgentIDs))
	return writePrivateFile(dir, holderCutoverIntentFile, buf.Bytes())
}

// readHolderCutoverIntentLine reads one newline-terminated record bounded
// by holderCutoverIntentMaxLineBytes, without allocating from any untrusted
// size. cleanEOF reports EOF exactly at a record boundary; a partial line
// at EOF is truncation corruption, as is an overlong line.
func readHolderCutoverIntentLine(r *bufio.Reader) (line string, cleanEOF bool, err error) {
	var buf []byte
	for {
		frag, readErr := r.ReadSlice('\n')
		if len(frag) > 0 {
			if len(buf)+len(frag) > holderCutoverIntentMaxLineBytes {
				return "", false, fmt.Errorf("%w: record too long", errHolderCutoverIntentCorrupt)
			}
			buf = append(buf, frag...)
		}
		if errors.Is(readErr, bufio.ErrBufferFull) {
			continue
		}
		if readErr != nil {
			if len(buf) == 0 && errors.Is(readErr, io.EOF) {
				return "", true, nil
			}
			return "", false, fmt.Errorf("%w: truncated or unreadable record", errHolderCutoverIntentCorrupt)
		}
		return strings.TrimSuffix(string(buf), "\n"), false, nil
	}
}

// readHolderCutoverIntent reads the intent marker by streaming records.
// Absent reads (zero, false, nil). A symlink, non-regular, malformed,
// truncated (missing sentinel, count mismatch, partial last line, or
// trailing data after the sentinel), future-schema or changed-while-reading
// marker is corruption and fails closed with the marker retained. No total
// size/count cap applies; ids accumulate only as validated records arrive.
func readHolderCutoverIntent(dir string) (holderCutoverIntent, bool, error) {
	corrupt := func(err error) (holderCutoverIntent, bool, error) {
		return holderCutoverIntent{}, true, err
	}
	path := filepath.Join(dir, holderCutoverIntentFile)
	before, exists, err := statHolderCutoverRegular(path)
	if err != nil {
		return holderCutoverIntent{}, false, fmt.Errorf("%w: unreadable marker", errHolderCutoverIntentCorrupt)
	}
	if !exists {
		return holderCutoverIntent{}, false, nil
	}
	file, err := os.Open(path)
	if err != nil {
		return corrupt(fmt.Errorf("%w: unreadable marker", errHolderCutoverIntentCorrupt))
	}
	reader := bufio.NewReaderSize(file, 4096)
	header, cleanEOF, err := readHolderCutoverIntentLine(reader)
	if err != nil {
		_ = file.Close()
		return corrupt(err)
	}
	if cleanEOF {
		_ = file.Close()
		return corrupt(fmt.Errorf("%w: truncated marker", errHolderCutoverIntentCorrupt))
	}
	fields := strings.Split(header, " ")
	if len(fields) != 3 || fields[0] != holderCutoverIntentHeaderPrefix {
		_ = file.Close()
		return corrupt(fmt.Errorf("%w: malformed header", errHolderCutoverIntentCorrupt))
	}
	if fields[1] != fmt.Sprintf("%d", holderCutoverIntentSchemaVersion) {
		_ = file.Close()
		return corrupt(fmt.Errorf("%w: unsupported schema", errHolderCutoverIntentCorrupt))
	}
	floorText := fields[2]
	if _, err := intentFloorMinor(holderCutoverIntent{Floor: floorText}); err != nil {
		_ = file.Close()
		return corrupt(err)
	}
	var ids []string
	for {
		line, cleanEOF, err := readHolderCutoverIntentLine(reader)
		if err != nil {
			_ = file.Close()
			return corrupt(err)
		}
		if cleanEOF {
			_ = file.Close()
			return corrupt(fmt.Errorf("%w: truncated marker", errHolderCutoverIntentCorrupt))
		}
		if strings.HasPrefix(line, holderCutoverIntentEndPrefix) {
			end := strings.Split(line, " ")
			count, ok := 0, false
			if len(end) == 2 && end[0] == holderCutoverIntentEndPrefix {
				count, ok = parseUnsignedDecimal(end[1])
			}
			if !ok || count != len(ids) {
				_ = file.Close()
				return corrupt(fmt.Errorf("%w: end count mismatch", errHolderCutoverIntentCorrupt))
			}
			break
		}
		if !ValidReplyID(line) {
			_ = file.Close()
			return corrupt(fmt.Errorf("%w: invalid candidate id", errHolderCutoverIntentCorrupt))
		}
		if n := len(ids); n > 0 && !(ids[n-1] < line) {
			_ = file.Close()
			return corrupt(fmt.Errorf("%w: candidate ids not strictly ascending", errHolderCutoverIntentCorrupt))
		}
		ids = append(ids, line)
	}
	if _, cleanEOF, err := readHolderCutoverIntentLine(reader); err != nil {
		_ = file.Close()
		return corrupt(err)
	} else if !cleanEOF {
		_ = file.Close()
		return corrupt(fmt.Errorf("%w: trailing data", errHolderCutoverIntentCorrupt))
	}
	_ = file.Close()
	after, existsAfter, err := statHolderCutoverRegular(path)
	if err != nil {
		return corrupt(fmt.Errorf("%w: unreadable marker", errHolderCutoverIntentCorrupt))
	}
	if !existsAfter || !sameHolderCutoverStamp(before, after) {
		return corrupt(fmt.Errorf("%w: intent changed while reading", errHolderCutoverIntentCorrupt))
	}
	return holderCutoverIntent{
		SchemaVersion: holderCutoverIntentSchemaVersion,
		Floor:         floorText,
		AgentIDs:      ids,
	}, true, nil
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
// and no endpoint was published. It deliberately never names the
// historical cutover minimum as the committed floor: when the error
// chain carries no floor evidence the guidance stays generic, so a
// later-minor committed recovery is never told to restart a
// historical-minimum daemon.
func holderCutoverPendingError(err error) error {
	return holderCutoverPendingErrorFor(err, MinorVersion{}, false)
}

// holderCutoverPendingErrorFor is the committed-floor-aware form of
// holderCutoverPendingError. An explicit floor wins; otherwise the
// floor carried by the typed cutover diagnostic (or a typed minor-floor
// error) is used. With neither, the message names no minor at all.
func holderCutoverPendingErrorFor(err error, floor MinorVersion, hasFloor bool) error {
	classified := asCutoverRecordsUnresolved(classifyCutoverError(err))
	if !hasFloor {
		if diagFloor, ferr := ParseMinorFloor(ExtractCutoverDiagnostic(classified).Floor); ferr == nil {
			floor, hasFloor = diagFloor, true
		}
	}
	if hasFloor {
		return fmt.Errorf("dashboard: holder cutover recovery under %s failed after minor floor %s was committed; pending cutover intent is retained and no endpoint was published; restart a daemon at or above minor %s (the committed minor floor) to resume idempotent recovery: %w", lockFileName, floor, floor, classified)
	}
	return fmt.Errorf("dashboard: holder cutover recovery under %s failed after the minor floor was committed; pending cutover intent is retained and no endpoint was published; restart a daemon at or above the committed minor floor to resume idempotent recovery: %w", lockFileName, classified)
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

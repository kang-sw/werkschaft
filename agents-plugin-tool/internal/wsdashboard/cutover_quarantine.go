package wsdashboard

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsquarantine"
)

// Cutover quarantine contracts for the orchestration leaves that wire these
// primitives into Ensure and StartDaemon:
//
//   - Ensure (early, unlocked) may call CheckMinorFloor only. It is
//     read-only: when daemon-minor-floor is corrupt but trusted evidence
//     exists (high-water witness or a verified quarantine audit record),
//     the check decides from the effective floor whether to request
//     consent or admit a successor. The corrupt file itself may remain in
//     place until locked repair; early code must never move, rewrite, or
//     delete it. An absent floor with a valid witness is also decided from
//     the witness — absence is true legacy only when no witness exists.
//   - StartDaemon (locked) must repair before hooks.updateFloor: after its
//     OS zero-survivor proof, call RepairMinorFloor with
//     ZeroProofVerified=true. Repair preserves the corrupt floor intact in
//     a quarantine batch (verified copy, or rename when the file cannot be
//     read), durably writes the witness, then atomically replaces the
//     floor with the trusted effective value — the fence is never lowered
//     and admission never passes through a missing-floor window, because
//     the witness/audit evidence resolves at every instant of the swap.
//     Without repair, updateMinorFloor refuses a corrupt floor with
//     ErrMinorFloorRecoveryRequired so no path can silently overwrite
//     unprovenanced bytes.
//   - Hosted-exec sets move as one group via Batch.AddGroup (database plus
//     -wal/-shm and sidecars), never file by file.
//   - SQLite session records are preserved via Batch.AddRawRows (raw row
//     payloads) BEFORE their effective entries are transactionally retired,
//     and only after the floor has committed; healthy rows stay untouched
//     and the batch audit records table, row count, and file SHA-256.
//
// All batches live in <stateDir>/quarantine/, which no older binary reads;
// that directory is the whole quarantine compatibility surface (T0).

// newCutoverQuarantineBatch starts a lazy timestamped batch for a cutover
// remediation step.
func newCutoverQuarantineBatch(dir, reason string, now func() time.Time) *wsquarantine.Batch {
	return wsquarantine.NewBatch(dir, reason, now)
}

// scanQuarantineFloorEvidence returns the highest minor floor recorded by a
// verified quarantine audit entry (meta floor=...). It is the cold-path
// fallback evidence source for state directories whose floor was written by
// a pre-witness binary and later recovered by this code: the audit entry was
// written under the singleton lock after a verified backup of the corrupt
// artifact, so it is trusted to the same degree as the witness. Scanning is
// bounded per line and best-effort per batch — an unreadable audit file is
// skipped, never treated as evidence.
func scanQuarantineFloorEvidence(dir string) (MinorVersion, bool) {
	matches, err := filepath.Glob(filepath.Join(dir, wsquarantine.DirName, "*", wsquarantine.AuditFileName))
	if err != nil {
		return MinorVersion{}, false
	}
	var best MinorVersion
	found := false
	for _, path := range matches {
		floor, ok := scanAuditFileFloorEvidence(path)
		if ok && (!found || floor.Compare(best) > 0) {
			best, found = floor, true
		}
	}
	return best, found
}

type quarantineAuditProbe struct {
	Verified bool              `json:"verified"`
	Meta     map[string]string `json:"meta,omitempty"`
}

func scanAuditFileFloorEvidence(path string) (MinorVersion, bool) {
	file, err := os.Open(path)
	if err != nil {
		return MinorVersion{}, false
	}
	defer file.Close()
	reader := bufio.NewReaderSize(file, 4096)
	var best MinorVersion
	found := false
	for {
		line, err := readBoundedAuditLine(reader)
		if len(line) > 0 {
			var probe quarantineAuditProbe
			if json.Unmarshal(line, &probe) == nil && probe.Verified {
				if raw, ok := probe.Meta["floor"]; ok {
					if floor, perr := ParseMinorFloor(raw); perr == nil &&
						strings.TrimSpace(raw) == floor.String() {
						if !found || floor.Compare(best) > 0 {
							best, found = floor, true
						}
					}
				}
			}
		}
		if err != nil {
			break
		}
	}
	return best, found
}

const maxQuarantineAuditLineBytes = 1 << 20

// readBoundedAuditLine reads one newline-terminated audit record without
// allocating from an untrusted file size. Oversized records are drained and
// reported as an error with no line, so scanning can stop cleanly.
func readBoundedAuditLine(reader *bufio.Reader) ([]byte, error) {
	var buf []byte
	for {
		frag, err := reader.ReadSlice('\n')
		if len(frag) > 0 {
			if len(buf)+len(frag) > maxQuarantineAuditLineBytes {
				return nil, errors.New("quarantine audit line too long")
			}
			buf = append(buf, frag...)
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if err != nil {
			if errors.Is(err, io.EOF) && len(buf) == 0 {
				return nil, err
			}
			if errors.Is(err, io.EOF) {
				return buf, err
			}
			return nil, err
		}
		return buf, nil
	}
}

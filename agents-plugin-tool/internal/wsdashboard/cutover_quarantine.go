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

// Cutover quarantine caller contracts (exact; no other wiring is
// implied by this file):
//
//   - ReadMinorFloorState/CheckMinorFloor/ResolveMinorFloorEvidence
//     are read-only. Physical floor governs admission when readable,
//     absence is true legacy, and evidence fences only a corrupt
//     physical file's admission decision. checkMinorFloorForIntent
//     returns the physical pair for committed/crossing decisions;
//     evidence or a pending witness never authorizes either.
//   - RepairMinorFloor (locked, ZeroProofVerified) is the only
//     corrupt-floor replacement path and must run before any
//     crossing/stop/stage step that consumes the committed floor.
//     It never needs proof for a readable or absent physical floor
//     (no writes there); updateMinorFloor then commits/advances and
//     reconciles the witness under the same lock.
//   - Hosted-exec sets move as one group via Batch.AddGroup (fresh
//     group directory, never overwriting a prior group), and SQLite
//     rows are preserved via Batch.AddRawRows before their effective
//     entries retire. Batches live in <stateDir>/quarantine/, which
//     no older binary reads (T0).

// newCutoverQuarantineBatch starts a lazy timestamped batch for a cutover
// remediation step.
func newCutoverQuarantineBatch(dir, reason string, now func() time.Time) *wsquarantine.Batch {
	return wsquarantine.NewBatch(dir, reason, now)
}

// scanQuarantineFloorEvidence returns the highest minor floor recorded
// by a VERIFIED quarantine audit entry whose preserved backup artifact
// still verifies. It is a reconstruction-evidence source for a corrupt
// physical floor only (see ReadMinorFloorState). Scanning is bounded
// per line and best-effort per batch — an unreadable or symlinked
// audit file is skipped, never treated as evidence, and unverified,
// truncated (non-newline-terminated), or artifact-less lines never
// count even when they parse and claim verified:true.
func scanQuarantineFloorEvidence(dir string) (MinorVersion, bool) {
	root := filepath.Join(dir, wsquarantine.DirName)
	info, err := os.Lstat(root)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return MinorVersion{}, false
	}
	batches, err := os.ReadDir(root)
	if err != nil {
		return MinorVersion{}, false
	}
	var best MinorVersion
	found := false
	for _, batch := range batches {
		batchDir := filepath.Join(root, batch.Name())
		binfo, err := os.Lstat(batchDir)
		if err != nil || binfo.Mode()&os.ModeSymlink != 0 || !binfo.IsDir() {
			continue
		}
		floor, ok := scanAuditFileFloorEvidence(batchDir, filepath.Join(batchDir, wsquarantine.AuditFileName))
		if ok && (!found || floor.Compare(best) > 0) {
			best, found = floor, true
		}
	}
	return best, found
}

type quarantineAuditProbe struct {
	Kind       string            `json:"kind"`
	Source     string            `json:"source,omitempty"`
	Dest       string            `json:"dest,omitempty"`
	SHA256     string            `json:"sha256,omitempty"`
	Size       int64             `json:"size,omitempty"`
	Verified   bool              `json:"verified"`
	VerifyMode string            `json:"verify_mode,omitempty"`
	Meta       map[string]string `json:"meta,omitempty"`
}

func scanAuditFileFloorEvidence(batchDir, path string) (MinorVersion, bool) {
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return MinorVersion{}, false
	}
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
		// Only complete, newline-terminated records count: a final
		// line without its newline is a torn write (or foreign
		// content) even when the surviving bytes happen to parse.
		if len(line) > 0 && line[len(line)-1] == '\n' {
			if floor, ok := verifiedAuditFloorEntry(batchDir, line); ok && (!found || floor.Compare(best) > 0) {
				best, found = floor, true
			}
		}
		if err != nil {
			break
		}
	}
	return best, found
}

// verifiedAuditFloorEntry decides whether one audit line is genuine
// floor-recovery evidence: a verified backup entry for the floor
// artifact whose preserved backup file still exists, is a regular
// non-symlink file of the recorded size, and — for copy-mode entries —
// still hashes to the recorded SHA-256. Hardlink-mode entries recorded
// no hash (the bytes were never read); their recorded size plus the
// regular-file check is the available verification.
func verifiedAuditFloorEntry(batchDir string, line []byte) (MinorVersion, bool) {
	var probe quarantineAuditProbe
	if json.Unmarshal(line, &probe) != nil || !probe.Verified {
		return MinorVersion{}, false
	}
	if probe.Kind != wsquarantine.KindBackup {
		return MinorVersion{}, false
	}
	if probe.VerifyMode != wsquarantine.VerifyCopySHA256 && probe.VerifyMode != wsquarantine.VerifyHardlink {
		return MinorVersion{}, false
	}
	if probe.Meta["artifact"] != MinorFloorFile || filepath.Base(probe.Source) != MinorFloorFile {
		return MinorVersion{}, false
	}
	rawFloor, ok := probe.Meta["floor"]
	if !ok {
		return MinorVersion{}, false
	}
	floor, err := ParseMinorFloor(rawFloor)
	if err != nil || strings.TrimSpace(rawFloor) != floor.String() {
		return MinorVersion{}, false
	}
	// Dest must be exactly backups/<plain-name> inside this batch.
	name := strings.TrimPrefix(probe.Dest, "backups/")
	if name == probe.Dest || name == "" || name == "." || name == ".." || name != filepath.Base(name) {
		return MinorVersion{}, false
	}
	destPath := filepath.Join(batchDir, "backups", name)
	destInfo, err := os.Lstat(destPath)
	if err != nil || destInfo.Mode()&os.ModeSymlink != 0 || !destInfo.Mode().IsRegular() {
		return MinorVersion{}, false
	}
	if destInfo.Size() != probe.Size {
		return MinorVersion{}, false
	}
	if probe.VerifyMode == wsquarantine.VerifyCopySHA256 {
		sum, err := hashMinorFloorFile(destPath)
		if err != nil || !strings.EqualFold(sum, probe.SHA256) {
			return MinorVersion{}, false
		}
	}
	return floor, true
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

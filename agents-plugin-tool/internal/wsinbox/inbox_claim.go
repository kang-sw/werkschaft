package wsinbox

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// CronClaimDisposition records the background decision for a staged input.
type CronClaimDisposition string

const (
	CronClaimAuthorized CronClaimDisposition = "authorized"
	CronClaimRefused    CronClaimDisposition = "refused"
)

const cronClaimField = "runnerCronClaim"

func claimDir(dir string) string { return filepath.Join(dir, "runner-claims") }

// ClaimDir returns the staging directory for runner claims under inbox dir.
func ClaimDir(dir string) string { return claimDir(dir) }

// VisitTurnInputPaths visits held and claimed inputs a durable runner can
// restore, without opening their contents.
func VisitTurnInputPaths(dir string, visit func(string) error) error {
	for _, folder := range []string{dir, claimDir(dir)} {
		names, err := entryNames(folder)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		for _, name := range names {
			if err := visit(filepath.Join(folder, name)); err != nil {
				return err
			}
		}
	}
	return nil
}

// ClaimNames returns the staged entry names under runner-claims/, oldest first.
// A missing staging directory holds none.
func ClaimNames(dir string) ([]string, error) {
	return ClaimNamesWithin(dir, 0)
}

// ClaimNamesWithin is ClaimNames with an opt-in fallback revalidation window
// maxAge (see NamesWithin).
func ClaimNamesWithin(dir string, maxAge time.Duration) ([]string, error) {
	return NamesWithin(claimDir(dir), maxAge)
}

// DiscardClaims drops staging for a closed conversation. The runner must
// acknowledge committed claims first and stop admitting claims before this.
func DiscardClaims(dir string) error {
	err := os.RemoveAll(claimDir(dir))
	InvalidateNames(claimDir(dir))
	return err
}

// PendingClaims reads inbox entries a durable runner took before it could
// commit their input queue. The private queue record lists the names from
// its last committed claim, which are already represented in that queue.
func PendingClaims(dir string, committed []string) ([]Record, error) {
	return PendingClaimsWithin(dir, 0, committed)
}

// PendingClaimsWithin is PendingClaims with an opt-in fallback revalidation
// window maxAge (see NamesWithin). When no claims are staged (steady state), it
// returns nil without statting disk within maxAge; when non-empty, it reads the
// returned names directly without a second directory stat.
func PendingClaimsWithin(dir string, maxAge time.Duration, committed []string) ([]Record, error) {
	records, _, err := PendingClaimsWithinComplete(dir, maxAge, committed)
	return records, err
}

// PendingClaimsWithinComplete reports skipped unreadable or invalid claim
// entries so derived caches can retry a partial fill without changing generation.
func PendingClaimsWithinComplete(dir string, maxAge time.Duration, committed []string) ([]Record, bool, error) {
	claims := claimDir(dir)
	names, err := NamesWithin(claims, maxAge)
	if err != nil || len(names) == 0 {
		return nil, err == nil, err
	}
	complete := true
	var records []Record
	for _, name := range names {
		if slices.Contains(committed, name) {
			continue
		}
		path := filepath.Join(claims, name)
		raw, err := readFile(path)
		if err != nil {
			complete = false
			continue
		}
		var body struct {
			Entry
			Disposition CronClaimDisposition `json:"runnerCronClaim"`
		}
		if err := json.Unmarshal(raw, &body); err != nil {
			complete = false
			continue
		}
		entry, err := provenCron(path, body.Entry)
		if err != nil {
			complete = false
			continue
		}
		rec := Record{Name: name, Entry: entry}
		if entry.Cron != nil {
			switch body.Disposition {
			case CronClaimAuthorized, CronClaimRefused:
				rec.CronClaim = body.Disposition
			}
		}
		records = append(records, rec)
	}
	return records, complete, nil
}

// RecordCronClaim atomically augments the claimed entry before the runner
// commits it. A crash before publication leaves an unclassified claim.
func RecordCronClaim(dir string, rec Record) error {
	if rec.Entry.Cron == nil || !entryNamePattern.MatchString(rec.Name) || !isCronFile(rec.Name) ||
		(rec.CronClaim != CronClaimAuthorized && rec.CronClaim != CronClaimRefused) {
		return ErrInvalid
	}
	claims := claimDir(dir)
	path := filepath.Join(claims, rec.Name)
	raw, err := readFile(path)
	if err != nil {
		return err
	}
	var entry map[string]json.RawMessage
	if err := json.Unmarshal(raw, &entry); err != nil {
		return err
	}
	if entry == nil {
		return ErrInvalid
	}
	admission, err := json.Marshal(rec.CronClaim)
	if err != nil {
		return err
	}
	entry[cronClaimField] = admission
	raw, err = json.Marshal(entry)
	if err != nil {
		return err
	}
	tmp, err := wsstate.CreateTemp(claims, ".tmp-*")
	if err != nil {
		return err
	}
	published := false
	defer func() {
		if !published {
			_ = remove(tmp.Name())
		}
	}()
	_, err = tmp.Write(raw)
	if err == nil {
		err = tmp.Sync()
	}
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	if err := wsstate.AtomicReplaceFile(tmp.Name(), path); err != nil {
		return err
	}
	// The name stays the same, but revision-fenced derived readers must see
	// the newly published disposition even within their listing lease.
	InvalidateNames(claims)
	published = true
	return syncInboxDir(claims)
}

// ClaimInputs moves held messages into the durable runner's staging area.
// Cancel and steer still race the claim's rename as they do for Drain. The
// caller supplies the held snapshot it has already read, since claim never
// needs to reread an immutable entry after winning its rename.
func ClaimInputs(dir string, held []Record) ([]Record, error) {
	if len(held) == 0 {
		return nil, nil
	}
	claims := claimDir(dir)
	if err := os.MkdirAll(claims, 0o755); err != nil {
		return nil, err
	}
	out := make([]Record, 0, len(held))
	var firstErr error
	for _, rec := range held {
		if !entryNamePattern.MatchString(rec.Name) || rec.Entry.Interrupt {
			continue
		}
		err := rename(filepath.Join(dir, rec.Name), filepath.Join(claims, rec.Name))
		switch {
		case err == nil:
			out = append(out, rec)
			if rec.CronClaim != "" {
				if err := RecordCronClaim(dir, rec); err != nil && firstErr == nil {
					firstErr = err
				}
			}
		case !errors.Is(err, fs.ErrNotExist) && firstErr == nil:
			firstErr = err
		}
	}
	notifyCronRemoved(recordEntries(out)...)
	return out, firstErr
}

// AcknowledgeClaims moves committed claims to the regular drained history.
// It is safe to repeat after a partial move or daemon replacement.
func AcknowledgeClaims(dir string, committed []string) error {
	if len(committed) == 0 {
		return nil
	}
	drained := DrainedDir(dir)
	if err := os.MkdirAll(drained, 0o755); err != nil {
		return err
	}
	claims := claimDir(dir)
	for _, name := range committed {
		if !entryNamePattern.MatchString(name) {
			return ErrInvalid
		}
		err := rename(filepath.Join(claims, name), filepath.Join(drained, name))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	trimDrained(dir)
	return nil
}

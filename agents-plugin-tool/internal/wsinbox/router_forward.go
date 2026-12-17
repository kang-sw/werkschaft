package wsinbox

import (
	"errors"
	"fmt"
	"hash/maphash"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// A forward is already a complete inbox entry. Only the hidden name keeps
// it out of every generation's held, drain and steer paths until publication.
const routerForwardPrefix = ".router-forward-"

// Serialize read/replace with publication for the same request, including
// duplicate recovery. Fixed stripes avoid a growing per-request lock table.
var (
	forwardSeed  = maphash.MakeSeed()
	forwardLocks [256]sync.Mutex
)

func lockRouterForward(id string) func() {
	mu := &forwardLocks[maphash.String(forwardSeed, id)%uint64(len(forwardLocks))]
	mu.Lock()
	return mu.Unlock
}

func routerForwardName(id string) (string, bool) {
	name, ok := NameForID(id)
	return name, ok && !strings.HasSuffix(name, cronNameSuffix)
}

func routerReport(id, report string) string {
	return "[sidecar-pre " + id + " " + report + "]"
}

// StageRouterForward commits one freshly reserved user record before sidecar
// dispatch. As with SendJournaled the caller excludes concurrent answer replay.
// Only this initial stage writes the answer journal, using the unmodified input.
func StageRouterForward(dir string, record Record) error {
	id := record.ID()
	if name, ok := routerForwardName(id); !ok || record.Name != name || !stageableMessage(record.Entry) {
		return fmt.Errorf("%w: invalid router forward record", ErrInvalid)
	}
	unlock := lockRouterForward(id)
	defer unlock()
	if err := prepareInboxDir(dir, true); err != nil {
		return err
	}
	var answer *Record
	if len(record.Entry.Chips)+len(record.Entry.Topics) != 0 {
		answer = &record
	}
	forward := record
	forward.Name = routerForwardPrefix + id
	forward.Entry.Parts = append(slices.Clip(record.Entry.Parts),
		routerReport(id, "interrupted, inspect uncertain edits, do not replay"))
	_, err := storeRecord(dir, forward, true, answer)
	return err
}

// CheckpointRouterForward replaces only the reserved final paragraph with
// the current status and verified delta. Publication permanently ends updates.
func CheckpointRouterForward(dir, id, report string) error {
	if _, ok := routerForwardName(id); !ok || strings.TrimSpace(report) == "" {
		return fmt.Errorf("%w: invalid router forward checkpoint", ErrInvalid)
	}
	unlock := lockRouterForward(id)
	defer unlock()
	name := routerForwardPrefix + id
	entry, err := readEntry(filepath.Join(dir, name))
	if errors.Is(err, fs.ErrNotExist) {
		return ErrGone
	}
	if err != nil {
		return err
	}
	last := len(entry.Parts) - 1
	if last < 0 || !strings.HasPrefix(entry.Parts[last], "[sidecar-pre "+id+" ") {
		return fmt.Errorf("%w: missing router forward report", ErrInvalid)
	}
	next := routerReport(id, report)
	if entry.Parts[last] == next {
		return nil
	}
	entry.Parts[last] = next
	_, err = storeRecord(dir, Record{Name: name, Entry: entry}, true, nil)
	return err
}

// PublishRouterForward admits the original ID and retires the obligation
// in a single rename. A missing source means there is nothing left to send,
// even if Lead has already drained the public entry.
func PublishRouterForward(dir, id string) (bool, error) {
	name, ok := routerForwardName(id)
	if !ok {
		return false, fmt.Errorf("%w: invalid router forward ID", ErrInvalid)
	}
	unlock := lockRouterForward(id)
	defer unlock()
	err := wsstate.AtomicReplaceFile(filepath.Join(dir, routerForwardPrefix+id), filepath.Join(dir, name))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	InvalidateNames(dir)
	syncCommittedInbox(dir)
	return true, nil
}

// RecoverRouterForwards runs once at startup before new admissions. Forward
// the last durable reports without rerunning any sidecar work.
func RecoverRouterForwards(dir string) (int, error) {
	files, err := wsstate.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	count := 0
	var failures []error
	for _, file := range files {
		id, hidden := strings.CutPrefix(file.Name(), routerForwardPrefix)
		if !hidden || !file.Type().IsRegular() {
			continue
		}
		if _, ok := routerForwardName(id); !ok {
			continue
		}
		if published, err := PublishRouterForward(dir, id); err != nil {
			failures = append(failures, err)
		} else if published {
			count++
		}
	}
	return count, errors.Join(failures...)
}

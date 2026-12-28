// The staged-action journal remembers the actions of claimed entries until the
// board has taken them:
//
//	staged-pending/<entry-id>.json           claimed, not yet delivered
//	staged-pending/accepted/<entry-id>.json  the harness accepted the input
//	staged-pending/off-fence.json            latest settled OFF of each topic
//
// Accept renames a marker and Discard removes it under its first name, so of
// the two exactly one wins without a lock, as with every other entry claim in
// this package. Only accepted markers are ever applied. Entry IDs order the
// actions: they start with the time of the send or steer.
package wsinbox

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsstate"
)

const (
	// maxStagedFences bounds the topics off-fence.json names one by one.
	maxStagedFences = 256
	// stagedListingLease is how long HasStagedActions trusts a listing no
	// write in this process has touched.
	stagedListingLease = 5 * time.Second
)

func stagedPreparedDir(dir string) string { return filepath.Join(dir, "staged-pending") }
func stagedAcceptedDir(dir string) string { return filepath.Join(stagedPreparedDir(dir), "accepted") }
func stagedFencePath(dir string) string {
	return filepath.Join(stagedPreparedDir(dir), "off-fence.json")
}

// PrepareStagedActions durably stores one marker for each claimed record that
// carries actions. It touches no file for the others, and leaves an existing
// marker of the same entry as it is. A marker has no effect until
// AcceptStagedActions. One bad record does not hold back the rest: the error
// joins what could not be stored.
func PrepareStagedActions(dir string, records []Record) error {
	var failed error
	ready := false
	for _, rec := range records {
		if len(rec.Entry.StagedActions) == 0 {
			continue
		}
		if name, ok := NameForID(rec.ID()); !ok || name != rec.Name {
			failed = errors.Join(failed, fmt.Errorf("%w: staged action entry %.200q", ErrInvalid, rec.Name))
			continue
		}
		delivery := rec.Entry.StagedDelivery(rec.ID())
		actions, err := validStagedActions(delivery.Actions)
		failed = errors.Join(failed, err)
		if len(actions) == 0 {
			continue
		}
		delivery.Actions = actions
		if !ready {
			if err := os.MkdirAll(stagedAcceptedDir(dir), 0o700); err != nil {
				return errors.Join(failed, err)
			}
			if err := syncInboxDir(dir); err != nil {
				return errors.Join(failed, err)
			}
			ready = true
		}
		failed = errors.Join(failed, prepareStagedMarker(dir, rec.Name, delivery))
	}
	return failed
}

func prepareStagedMarker(dir, name string, delivery StagedDelivery) error {
	path := filepath.Join(stagedPreparedDir(dir), name)
	// An accepted marker may already hold less than the entry does. Preparing
	// the entry again must not bring back what was settled.
	for _, existing := range []string{filepath.Join(stagedAcceptedDir(dir), name), path} {
		if _, err := wsstate.Stat(existing); !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return writeStagedFile(dir, path, delivery)
}

// AcceptStagedActions durably marks the prepared actions of the entries ids as
// delivered. Call it only once the harness accepted their input. An ID without
// a prepared marker has nothing to apply, so repeating a call is safe. On an
// error the other IDs are still accepted, so the caller replays all the same.
func AcceptStagedActions(dir string, ids []string) error {
	names, failed := preparedMarkers(dir, ids)
	if len(names) == 0 {
		return failed
	}
	accepted := stagedAcceptedDir(dir)
	if err := os.MkdirAll(accepted, 0o700); err != nil {
		return errors.Join(failed, err)
	}
	for _, name := range names {
		err := rename(filepath.Join(stagedPreparedDir(dir), name), filepath.Join(accepted, name))
		if errors.Is(err, fs.ErrNotExist) {
			continue // a discard or another accept took it first
		}
		if err == nil && runtime.GOOS == "windows" {
			err = flushStagedFile(filepath.Join(accepted, name))
		}
		failed = errors.Join(failed, err)
	}
	return errors.Join(failed, syncInboxDir(accepted), syncInboxDir(stagedPreparedDir(dir)))
}

// flushStagedFile makes an exclusive rename durable on Windows, where neither
// that rename nor syncInboxDir writes through.
func flushStagedFile(path string) error {
	f, err := wsstate.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

// DiscardStagedActions drops the prepared markers of entries whose text will
// never be delivered. An accepted marker stays. The removal is not synced: a
// marker a power loss brings back is still only prepared.
func DiscardStagedActions(dir string, ids []string) error {
	names, failed := preparedMarkers(dir, ids)
	for _, name := range names {
		if err := remove(filepath.Join(stagedPreparedDir(dir), name)); !errors.Is(err, fs.ErrNotExist) {
			failed = errors.Join(failed, err)
		}
	}
	return failed
}

// preparedMarkers returns the marker names of those ids that have a prepared
// marker. It costs one stat while the directory is unchanged, however many ids
// the caller passes.
func preparedMarkers(dir string, ids []string) ([]string, error) {
	var names []string
	var failed error
	for _, id := range ids {
		if name, ok := NameForID(id); ok {
			names = append(names, name)
		} else {
			failed = errors.Join(failed, fmt.Errorf("%w: staged action entry ID %.200q", ErrInvalid, id))
		}
	}
	if len(names) == 0 {
		return nil, failed
	}
	prepared, err := Names(stagedPreparedDir(dir))
	if err != nil {
		return nil, errors.Join(failed, err)
	}
	return slices.DeleteFunc(names, func(name string) bool { return !slices.Contains(prepared, name) }), failed
}

// PreparedStagedActionIDs lists, oldest first, the entries whose actions were
// claimed but never accepted, and removes temporary files a crash left. It is
// for startup, before any PrepareStagedActions on dir: the caller discards the
// IDs whose text no store still holds for delivery.
func PreparedStagedActionIDs(dir string) ([]string, error) {
	root := stagedPreparedDir(dir)
	files, err := wsstate.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, file := range files {
		name := file.Name()
		switch {
		case file.IsDir():
		case entryNamePattern.MatchString(name):
			ids = append(ids, Record{Name: name}.ID())
		case strings.HasPrefix(name, ".tmp-"):
			_ = remove(filepath.Join(root, name))
		}
	}
	slices.Sort(ids)
	return ids, nil
}

// HasStagedActions reports whether accepted actions wait for a replay. It
// touches no file within a short lease, which every accept in this process
// ends at once. A listing that fails reports true, so the replay surfaces it.
func HasStagedActions(dir string) bool {
	names, err := NamesWithin(stagedAcceptedDir(dir), stagedListingLease)
	return err != nil || len(names) > 0
}

// stagedMarker is one accepted marker. stored counts the actions in its file,
// which may exceed those that decoded.
type stagedMarker struct {
	path      string
	delivery  StagedDelivery
	stored    int
	malformed bool
}

// stagedFence remembers the latest settled OFF of each topic after its marker
// is gone. An older ON can still be delivered later, from the follow-up queue
// or by a retried send, and must not undo it.
type stagedFence struct {
	// Off holds entry IDs by stagedKey.
	Off map[string]string `json:"off,omitempty"`
	// Floor stands in for every fence no longer named: it refuses each ON of
	// an older entry, whatever its topic.
	Floor string `json:"floor,omitempty"`
}

func stagedKey(a StagedAction) string { return a.Kind + " " + a.Topic }

func (f *stagedFence) refuses(a StagedAction, id string) bool {
	return *a.On && id < max(f.Floor, f.Off[stagedKey(a)])
}

func (f *stagedFence) raise(key, id string) bool {
	if id <= max(f.Floor, f.Off[key]) {
		return false
	}
	if f.Off == nil {
		f.Off = map[string]string{}
	}
	f.Off[key] = id
	if len(f.Off) > maxStagedFences {
		oldest := key
		for k, v := range f.Off {
			if v < f.Off[oldest] {
				oldest = k
			}
		}
		f.Floor = max(f.Floor, f.Off[oldest])
		delete(f.Off, oldest)
	}
	return true
}

type stagedReplay struct {
	dir   string
	fence stagedFence
	dirty bool // fence differs from its file
}

// ReplayStagedActions hands every accepted marker to apply, in entry order, and
// settles what apply reports. Calls for one inbox must not overlap, and no
// runner or inbox lock may be held: apply is the board mutation.
//
// apply returns one failure for each action that did not take effect, under
// the delivery's EntryID and the action's Topic and On. Everything else is
// consumed; only an OFF reported as Retrying is kept for the next replay. It
// stays until it succeeds, fails for good, or a later action of its topic takes
// over: an ON by succeeding, an OFF by succeeding or by waiting itself.
//
// An ON older than an accepted OFF of its topic is consumed without reaching
// apply, even when that OFF was settled by an earlier replay.
//
// After a file error or a failure that names no delivered action, nothing more
// is settled, and only OFFs are still applied: a marker that cannot be read or
// removed must neither delay a revocation nor let an ON through out of order.
func ReplayStagedActions(dir string, apply func(StagedDelivery) []StagedActionFailure) error {
	names, err := Names(stagedAcceptedDir(dir))
	if err != nil || len(names) == 0 {
		return err
	}
	r := &stagedReplay{dir: dir}
	failed := r.readFence(Record{Name: names[len(names)-1]}.ID())
	var markers []*stagedMarker
	later := stagedFence{Off: maps.Clone(r.fence.Off), Floor: r.fence.Floor}
	for _, name := range names {
		m, err := readStagedMarker(filepath.Join(stagedAcceptedDir(dir), name), Record{Name: name}.ID())
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			failed = errors.Join(failed, err)
			continue
		}
		if m.malformed {
			later.Floor = max(later.Floor, m.delivery.EntryID)
		}
		for _, a := range m.delivery.Actions {
			if !*a.On {
				later.raise(stagedKey(a), m.delivery.EntryID)
			}
		}
		markers = append(markers, m)
	}

	var waiting []*stagedMarker // older markers that still hold a retrying OFF
	for _, m := range markers {
		run := m.delivery
		run.Actions = slices.DeleteFunc(cloneStagedActions(m.delivery.Actions), func(a StagedAction) bool {
			return later.refuses(a, run.EntryID) || *a.On && failed != nil
		})
		var retry, replaces map[string]bool
		if len(run.Actions) > 0 {
			sent := run
			sent.Actions = cloneStagedActions(run.Actions)
			retry, replaces, err = stagedOutcome(run, apply(sent))
			failed = errors.Join(failed, err)
		}
		if failed != nil {
			continue
		}
		// Oldest first: a crash in between must not leave an older OFF behind
		// the ON that replaced it.
		for _, old := range waiting {
			if failed = r.settle(old, func(a StagedAction) bool { return !replaces[stagedKey(a)] }); failed != nil {
				break
			}
		}
		if failed != nil {
			continue
		}
		waiting = slices.DeleteFunc(waiting, func(old *stagedMarker) bool { return len(old.delivery.Actions) == 0 })
		if failed = r.settle(m, func(a StagedAction) bool { return retry[stagedKey(a)] }); failed == nil && len(m.delivery.Actions) > 0 {
			waiting = append(waiting, m)
		}
	}
	return failed
}

// stagedOutcome sorts the delivered actions by key: retry holds each OFF to
// keep, replaces each action that takes over from an older waiting OFF.
func stagedOutcome(d StagedDelivery, failures []StagedActionFailure) (retry, replaces map[string]bool, err error) {
	retry, replaces = map[string]bool{}, map[string]bool{}
	for _, a := range d.Actions {
		replaces[stagedKey(a)] = true
	}
	for _, f := range failures {
		i := slices.IndexFunc(d.Actions, func(a StagedAction) bool { return a.Topic == f.Topic && *a.On == f.On })
		if i < 0 || f.EntryID != d.EntryID {
			return nil, nil, fmt.Errorf("staged action failure for entry %.200q topic %.200q matches no action of entry %s", f.EntryID, f.Topic, d.EntryID)
		}
		key := stagedKey(d.Actions[i])
		if f.Retrying && !f.On {
			retry[key] = true
		} else {
			delete(replaces, key)
		}
	}
	return retry, replaces, nil
}

// settle reduces a marker to the actions keep accepts, and removes its file
// when none is left. Every OFF that leaves is fenced on disk first.
func (r *stagedReplay) settle(m *stagedMarker, keep func(StagedAction) bool) error {
	var kept []StagedAction
	for _, a := range m.delivery.Actions {
		if keep(a) {
			kept = append(kept, a)
		} else if !*a.On && r.fence.raise(stagedKey(a), m.delivery.EntryID) {
			r.dirty = true
		}
	}
	if m.malformed && m.delivery.EntryID > r.fence.Floor {
		// What cannot be read may have been a revocation.
		r.fence.Floor, r.dirty = m.delivery.EntryID, true
	}
	if len(kept) > 0 && len(kept) == m.stored {
		return nil
	}
	if r.dirty {
		if err := writeStagedFile(r.dir, stagedFencePath(r.dir), r.fence); err != nil {
			return err
		}
		r.dirty = false
	}
	if len(kept) > 0 {
		next := m.delivery
		next.Actions = kept
		if err := writeStagedFile(r.dir, m.path, next); err != nil {
			return err
		}
	} else {
		if err := remove(m.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := syncInboxDir(filepath.Dir(m.path)); err != nil {
			return err
		}
	}
	m.delivery.Actions, m.stored = kept, len(kept)
	return nil
}

// readFence loads the fence. One that does not parse is replaced by a floor at
// newest, the newest accepted entry.
func (r *stagedReplay) readFence(newest string) error {
	raw, err := readFile(stagedFencePath(r.dir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, &r.fence); err != nil {
		fmt.Fprintf(os.Stderr, "inbox: replaced unreadable staged action fence: %v\n", err)
		r.fence, r.dirty = stagedFence{Floor: newest}, true
	}
	return nil
}

// readStagedMarker reads an accepted marker. Its name, not its content, says
// which entry it belongs to. Actions this binary cannot apply are left out.
func readStagedMarker(path, id string) (*stagedMarker, error) {
	raw, err := readFile(path)
	if err != nil {
		return nil, err
	}
	m := &stagedMarker{path: path}
	err = json.Unmarshal(raw, &m.delivery)
	if err != nil {
		m.delivery = StagedDelivery{}
	}
	m.stored = len(m.delivery.Actions)
	actions, invalid := validStagedActions(m.delivery.Actions)
	if err = errors.Join(err, invalid); err != nil {
		fmt.Fprintf(os.Stderr, "inbox: dropped invalid staged actions of entry %s: %v\n", id, err)
	}
	m.delivery.EntryID, m.delivery.Actions = id, actions
	m.malformed = len(actions) == 0
	if utf8.RuneCountInString(m.delivery.Quote) > maxStagedQuoteRunes {
		m.delivery.Quote = ""
	}
	return m, nil
}

// validStagedActions returns the actions this binary can apply, normalized,
// and an error naming the others: one bad action must not lose an OFF.
func validStagedActions(actions []StagedAction) ([]StagedAction, error) {
	all, err := normalizeStagedActions(actions)
	if err == nil || len(actions) > maxTopics {
		return all, err
	}
	var valid []StagedAction
	var invalid error
	for _, a := range actions {
		if _, err := normalizeStagedActions([]StagedAction{a}); err != nil {
			invalid = errors.Join(invalid, err)
			continue
		}
		valid = append(valid, a)
	}
	valid, err = normalizeStagedActions(valid)
	return valid, errors.Join(invalid, err)
}

// writeStagedFile durably replaces path with value as JSON. The temporary file
// stays in the prepared directory, where startup finds a leftover.
func writeStagedFile(dir, path string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	tmp, err := wsstate.CreateTemp(stagedPreparedDir(dir), ".tmp-*")
	if err != nil {
		return fmt.Errorf("store staged actions: %w", err)
	}
	_, err = tmp.Write(raw)
	if err == nil {
		err = tmp.Sync()
	}
	if err = errors.Join(err, tmp.Close()); err == nil {
		err = wsstate.AtomicReplaceFile(tmp.Name(), path)
		InvalidateNames(filepath.Dir(path))
	}
	if err != nil {
		_ = remove(tmp.Name())
		return fmt.Errorf("store staged actions: %w", err)
	}
	return syncInboxDir(filepath.Dir(path))
}

// The staged-action journal remembers the actions of claimed entries until the
// board has taken them:
//
//	staged-pending/<entry-id>.json           claimed, not yet delivered
//	staged-pending/accepted/<entry-id>.json  the harness accepted the input
//	staged-pending/fence.json                what was settled last for each topic
//	staged-pending/replay.tmp                the next file a replay writes
//
// Accept renames a marker and Discard removes it under its first name, so of
// the two exactly one wins without a lock, as with every other entry claim in
// this package. Only accepted markers are ever applied, and the OFFs that
// StagedFallbacks holds while the journal cannot be written. Entry IDs order
// the actions: they start with the time of the send or steer.
package wsinbox

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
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
	// maxStagedFences bounds the topics fence.json names one by one, and
	// maxStagedTried the unsuccessful ONs it lists for each.
	maxStagedFences = 256
	maxStagedTried  = 8
	// stagedListingLease is how long HasStagedActions trusts a listing no
	// write in this process has touched.
	stagedListingLease = 5 * time.Second

	// Reason codes of the ONs a replay refuses by itself. The second is the
	// code of the board's own store errors: an earlier replay already tried the
	// ON, and the board does not hold it. The third says that nobody could ask
	// the board.
	stagedSuperseded  = "superseded"
	stagedStore       = "store"
	stagedUnconfirmed = "unconfirmed"
)

func stagedPreparedDir(dir string) string { return filepath.Join(dir, "staged-pending") }
func stagedAcceptedDir(dir string) string { return filepath.Join(stagedPreparedDir(dir), "accepted") }
func stagedFencePath(dir string) string {
	return filepath.Join(stagedPreparedDir(dir), "fence.json")
}

// createPrepareTemp and createReplayTemp keep the two writers apart:
// PreparedStagedActionIDs removes leftovers of the first kind while a replay
// may be writing. Replays do not overlap, so they share one name, and the next
// one overwrites what a crash left.
func createPrepareTemp(dir string) (*os.File, error) {
	return wsstate.CreateTemp(stagedPreparedDir(dir), ".tmp-*")
}

func createReplayTemp(dir string) (*os.File, error) {
	return wsstate.OpenFile(filepath.Join(stagedPreparedDir(dir), "replay.tmp"), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
}

// PrepareStagedActions durably stores one marker for each claimed record that
// carries actions. It touches no file for the others, and leaves an existing
// marker of the same entry as it is. A marker has no effect until
// AcceptStagedActions. One bad record does not hold back the rest: the error
// joins what could not be stored.
func PrepareStagedActions(dir string, records []Record) error {
	_, err := PrepareStagedActionsWithFallback(dir, records)
	return err
}

// PrepareStagedActionsWithFallback is PrepareStagedActions for a caller that
// also returns the valid deliveries without a durable marker, in the order of
// records and without their quotes. The caller keeps them in memory: once the
// harness accepted their text it hands them to StagedFallbacks.Replay and leaves
// their IDs out of AcceptStagedActions, and it forgets them when that text is
// dropped. A leftover marker of such an entry counts for nothing.
func PrepareStagedActionsWithFallback(dir string, records []Record) (unprepared []StagedDelivery, err error) {
	var failed, noDir error
	tried := false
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
		if !tried {
			tried, noDir = true, makeStagedDirs(dir)
			failed = errors.Join(failed, noDir)
		}
		if noDir == nil {
			if err = prepareStagedMarker(dir, rec.Name, delivery); err == nil {
				continue
			}
			failed = errors.Join(failed, err)
		}
		delivery.Quote = ""
		unprepared = append(unprepared, delivery)
	}
	return unprepared, failed
}

func makeStagedDirs(dir string) error {
	if err := os.MkdirAll(stagedAcceptedDir(dir), 0o700); err != nil {
		return err
	}
	return syncInboxDir(dir)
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
	return publishStagedFile(createPrepareTemp, dir, path, delivery)
}

// AcceptStagedActions durably marks the prepared actions of the entries ids as
// delivered. Call it only once the harness accepted their input. An ID without
// a prepared marker has nothing to apply, so repeating a call is safe. On an
// error the other IDs are still accepted, so the caller replays all the same.
func AcceptStagedActions(dir string, ids []string) error {
	_, err := AcceptStagedActionsWithRetry(dir, ids)
	return err
}

// AcceptStagedActionsWithRetry is AcceptStagedActions for a caller that repeats
// the call itself. unresolved holds those of ids that may still have a prepared
// marker: no replay sees their actions until a later call accepts them. It is
// empty beside an error that a repeat cannot mend.
func AcceptStagedActionsWithRetry(dir string, ids []string) (unresolved []string, err error) {
	names, unlisted, failed := preparedMarkers(dir, ids)
	if len(names) == 0 {
		return markerIDs(unlisted), failed
	}
	accepted := stagedAcceptedDir(dir)
	if err := os.MkdirAll(accepted, 0o700); err != nil {
		return markerIDs(names), errors.Join(failed, err)
	}
	var kept []string
	for _, name := range names {
		err := rename(filepath.Join(stagedPreparedDir(dir), name), filepath.Join(accepted, name))
		if errors.Is(err, fs.ErrNotExist) {
			continue // a discard or another accept took it first
		}
		if err != nil {
			kept = append(kept, name)
		} else if runtime.GOOS == "windows" {
			err = flushStagedFile(filepath.Join(accepted, name))
		}
		failed = errors.Join(failed, err)
	}
	return markerIDs(kept), errors.Join(failed, syncInboxDir(accepted), syncInboxDir(stagedPreparedDir(dir)))
}

func markerIDs(names []string) []string {
	var ids []string
	for _, name := range names {
		ids = append(ids, Record{Name: name}.ID())
	}
	return ids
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
	names, _, failed := preparedMarkers(dir, ids)
	for _, name := range names {
		if err := remove(filepath.Join(stagedPreparedDir(dir), name)); !errors.Is(err, fs.ErrNotExist) {
			failed = errors.Join(failed, err)
		}
	}
	return failed
}

// preparedMarkers returns the marker names of those ids that have a prepared
// marker, or of all valid ones as unlisted when the directory cannot tell. It
// costs one stat while the directory is unchanged, however many ids the caller
// passes.
func preparedMarkers(dir string, ids []string) (names, unlisted []string, failed error) {
	for _, id := range ids {
		if name, ok := NameForID(id); ok {
			names = append(names, name)
		} else {
			failed = errors.Join(failed, fmt.Errorf("%w: staged action entry ID %.200q", ErrInvalid, id))
		}
	}
	if len(names) == 0 {
		return nil, nil, failed
	}
	prepared, err := Names(stagedPreparedDir(dir))
	if err != nil {
		return nil, names, errors.Join(failed, err)
	}
	return slices.DeleteFunc(names, func(name string) bool {
		_, found := slices.BinarySearch(prepared, name) // Names sorts its listing
		return !found
	}), nil, failed
}

// PreparedStagedActionIDs lists, oldest first, the entries whose actions were
// claimed but never accepted, and removes temporary files a crashed
// PrepareStagedActions left. It is for startup, before any PrepareStagedActions
// on dir, but may run beside a replay: the caller discards the IDs whose text
// no store still holds for delivery.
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

// ErrStagedUnreadable marks a replay that could not read every accepted marker:
// one it missed may revoke anything the board still holds.
var ErrStagedUnreadable = errors.New("accepted staged actions cannot be read")

// stagedMarker is one accepted marker. stored counts the actions in its file,
// which may exceed those that decoded. A malformed one has none left to apply.
// It is opaque when what it asked for is unknown, not just foreign to this
// binary.
type stagedMarker struct {
	path      string
	delivery  StagedDelivery
	stored    int
	malformed bool
	opaque    bool
}

// stagedFence remembers, after the markers are gone, what was settled for each
// topic. An older ON can still be delivered later, from the follow-up queue or
// by a retried send, and must neither undo a newer OFF nor replace the quote
// of a newer ON. An entry delivered twice must not have its ON applied again.
// The fence never holds back an OFF.
type stagedFence struct {
	// Topics is keyed by stagedKey.
	Topics map[string]topicFence `json:"topics,omitempty"`
	// Floor stands in for every topic no longer named: it refuses each ON of
	// this entry and older ones, whatever its topic.
	Floor string `json:"floor,omitempty"`
}

// topicFence holds entry IDs.
type topicFence struct {
	// At is the newest settled OFF or ON that succeeded, or may have: a replay
	// that cannot ask the board assumes it.
	At string `json:"at,omitempty"`
	// Tried lists, oldest first, the ONs newer than At that were handed to the
	// board without a recorded success. They refuse only themselves: an ON that
	// failed supersedes nothing.
	Tried []string `json:"tried,omitempty"`
	// Replaces is the OFF that was waiting when the last of Tried was handed
	// over. That ON takes over from it by succeeding; any other older OFF that
	// turns up was delivered later, and revokes.
	Replaces string `json:"replaces,omitempty"`
}

func (t topicFence) newest() string {
	if n := len(t.Tried); n > 0 {
		return t.Tried[n-1]
	}
	return t.At
}

func stagedKey(a StagedAction) string { return a.Kind + " " + a.Topic }

// refuses reports whether a of entry id must not reach the board, and the
// reason to report. The reason is empty for an ON that already succeeded.
func (f *stagedFence) refuses(a StagedAction, id string) (reason string, refused bool) {
	t := f.Topics[stagedKey(a)]
	switch {
	case !*a.On:
		return "", false
	case id <= f.Floor || id < t.At:
		return stagedSuperseded, true
	case id == t.At:
		return "", true
	case slices.Contains(t.Tried, id):
		return stagedStore, true
	}
	return "", false
}

// settle records a settled OFF or a successful ON and reports whether that
// changed the fence.
func (f *stagedFence) settle(key, id string) bool {
	t := f.Topics[key]
	if id <= max(f.Floor, t.At) {
		return false
	}
	t.At = id
	t.Tried = slices.DeleteFunc(t.Tried, func(tried string) bool { return tried <= id })
	if len(t.Tried) == 0 {
		t.Replaces = ""
	}
	f.put(key, t)
	return true
}

// try records an ON the board is about to get, and the waiting OFF it replaces
// if it succeeds.
func (f *stagedFence) try(key, id, replaces string) {
	if id <= f.Floor {
		return
	}
	t := f.Topics[key]
	t.Tried, t.Replaces = append(t.Tried, id), replaces
	slices.Sort(t.Tried)
	if len(t.Tried) > maxStagedTried {
		t.At, t.Tried = t.Tried[0], t.Tried[1:]
	}
	f.put(key, t)
}

// fail records an ON that will never reach the board and reports whether that
// changed the fence. An attempted ON keeps the OFF it replaces.
func (f *stagedFence) fail(key, id string) bool {
	t := f.Topics[key]
	if id <= max(f.Floor, t.At) || slices.Contains(t.Tried, id) {
		return false
	}
	f.try(key, id, t.Replaces)
	return true
}

// merge makes f refuse every ON o refuses and reports whether that changed f.
func (f *stagedFence) merge(o stagedFence) bool {
	changed := o.Floor > f.Floor
	f.Floor = max(f.Floor, o.Floor)
	for key, t := range o.Topics {
		changed = f.settle(key, t.At) || changed
		for _, id := range t.Tried {
			changed = f.fail(key, id) || changed
		}
	}
	return changed
}

func (f *stagedFence) put(key string, t topicFence) {
	if f.Topics == nil {
		f.Topics = map[string]topicFence{}
	}
	f.Topics[key] = t
	if len(f.Topics) <= maxStagedFences {
		return
	}
	oldest := key
	for k, v := range f.Topics {
		if v.newest() < f.Topics[oldest].newest() {
			oldest = k
		}
	}
	f.Floor = max(f.Floor, f.Topics[oldest].newest())
	delete(f.Topics, oldest)
}

type stagedReplay struct {
	dir   string
	fence stagedFence
	dirty bool // fence differs from its file
	// offs holds the newest accepted OFF by stagedKey, unreadable the newest
	// malformed marker, which may have been one.
	offs       map[string]string
	unreadable string
	// unsure holds "<key> <entry ID>" of each attempted ON the board could not
	// be asked about.
	unsure map[string]bool
}

func (r *stagedReplay) flushFence() error {
	if !r.dirty {
		return nil
	}
	if err := r.write(stagedFencePath(r.dir), r.fence); err != nil {
		return err
	}
	r.dirty = false
	return nil
}

func (r *stagedReplay) write(path string, value any) error {
	return publishStagedFile(createReplayTemp, r.dir, path, value)
}

// begin durably records the ONs of run before the board gets them. Recorded
// only afterwards, an ON that failed could be tried again, and enable the
// topic after the user was told it did not, whenever that write failed too.
// waiting holds the older markers with a retrying OFF.
func (r *stagedReplay) begin(run StagedDelivery, waiting []*stagedMarker) error {
	for _, a := range run.Actions {
		if !*a.On {
			continue
		}
		key, replaces := stagedKey(a), ""
		for _, old := range waiting {
			if slices.ContainsFunc(old.delivery.Actions, func(o StagedAction) bool { return stagedKey(o) == key }) {
				replaces = old.delivery.EntryID
			}
		}
		r.fence.try(key, run.EntryID, replaces)
		r.dirty = true
	}
	return r.flushFence()
}

// reconcile settles each attempted ON whose marker is still there: a crash or
// file error hid its result. It must run before anything is applied, because an
// OFF or another ON takes the receipt away. An ON the board cannot be asked
// about may have succeeded, so it holds back older ones like a success. After
// an earlier error all this is in memory only, for this replay.
func (r *stagedReplay) reconcile(markers []*stagedMarker, verify func(string, StagedAction) (committed, available bool), failed error) error {
	for _, m := range markers {
		id := m.delivery.EntryID
		for _, a := range cloneStagedActions(m.delivery.Actions) {
			key := stagedKey(a)
			if !*a.On || !slices.Contains(r.fence.Topics[key].Tried, id) {
				continue
			}
			committed, available := verify(id, a)
			switch {
			case !available:
				r.unsure[key+" "+id] = true
			case committed:
				failed = r.dropReplaced(markers, key, failed)
			default:
				continue
			}
			if r.fence.settle(key, id) {
				r.dirty = true
			}
		}
	}
	if failed != nil {
		return failed
	}
	return r.flushFence()
}

// dropReplaced settles the OFF that a confirmed ON of key replaced. It must
// reach the disk before the fence settles that ON, or the OFF would pass for
// one delivered late.
func (r *stagedReplay) dropReplaced(markers []*stagedMarker, key string, failed error) error {
	replaced := r.fence.Topics[key].Replaces
	for _, m := range markers {
		if m.delivery.EntryID != replaced {
			continue
		}
		keep := func(a StagedAction) bool { return *a.On || stagedKey(a) != key }
		if failed == nil {
			failed = r.settle(m, keep)
		}
		if failed != nil {
			m.delivery.Actions = slices.DeleteFunc(m.delivery.Actions, func(a StagedAction) bool { return !keep(a) })
		}
	}
	return failed
}

// refuse extends stagedFence.refuses by what this replay knows.
func (r *stagedReplay) refuse(a StagedAction, id string) (reason string, refused bool) {
	key := stagedKey(a)
	unsure := r.unsure[key+" "+id]
	reason, refused = r.fence.refuses(a, id)
	switch {
	case !*a.On || refused && reason == "" && !unsure:
	case id < max(r.unreadable, r.offs[key]):
		return stagedSuperseded, true
	case unsure:
		return stagedUnconfirmed, true
	}
	return reason, refused
}

// ReplayStagedActionsWithReceipts hands every accepted marker to apply, in
// entry order, and settles what apply reports. Calls for one inbox must not
// overlap, and no runner or inbox lock may be held: apply is the board
// mutation, and verify reads the same board.
//
// apply returns one failure for each action that did not take effect, under
// the delivery's EntryID and the action's Topic and On. Everything else is
// consumed; only an OFF reported as Retrying is kept for the next replay. It
// stays until it succeeds, fails for good, or a later action of its topic takes
// over: an ON by succeeding, an OFF by succeeding or by waiting itself.
//
// Every accepted OFF reaches apply, even one older than an ON that already
// succeeded. An ON is consumed without reaching apply, and reported as
// "superseded", when it is older than an accepted OFF or a successful ON of its
// topic, also one an earlier replay settled.
//
// An ON is handed over once. If a crash or file error hid the result, the next
// replay asks verify whether the board holds the ON of entryID for the action's
// topic and incarnation, before it applies anything. A committed ON is settled
// like any other success. Otherwise the ON is consumed and reported: as "store"
// when the board does not hold it, as "unconfirmed" when the board is not
// available to tell. An unconfirmed ON still supersedes older ones, a failed
// one does not. verify is not called unless such an ON waits.
//
// The result holds the failures apply returned and the refused ONs, by entry.
// It is valid beside an error too. A later replay may report a failure again.
//
// After a file error or a failure that names no delivered action, nothing more
// is settled, and only OFFs are still applied: a marker that cannot be read or
// removed must neither delay a revocation nor let an ON through out of order.
// The error is ErrStagedUnreadable when an accepted marker could not be read.
//
// A marker whose content does not tell what it asked for may have been an OFF.
// Once the others are settled, apply gets it as a delivery without actions. Any
// failure it returns for that keeps the marker, and is not in the result;
// without one the marker is dropped. It never holds back a newer ON.
func ReplayStagedActionsWithReceipts(
	dir string,
	apply func(StagedDelivery) []StagedActionFailure,
	verify func(entryID string, a StagedAction) (committed, available bool),
) ([]StagedActionFailure, error) {
	failures, _, err := replayStaged(dir, nil, stagedFence{}, nil, apply, verify)
	return failures, err
}

// replayStaged is ReplayStagedActionsWithReceipts with what StagedFallbacks
// still holds in memory. unstored are accepted OFFs without a durable marker,
// and failed is the error that kept them from getting one: they are applied in
// entry order, but nothing is settled. lost is merged into the fence before
// anything is applied; fenced reports that the merged fence is on disk.
func replayStaged(
	dir string,
	unstored []StagedDelivery,
	lost stagedFence,
	failed error,
	apply func(StagedDelivery) []StagedActionFailure,
	verify func(entryID string, a StagedAction) (committed, available bool),
) (failures []StagedActionFailure, fenced bool, err error) {
	names, err := Names(stagedAcceptedDir(dir))
	if err != nil {
		err = fmt.Errorf("%w: %w", ErrStagedUnreadable, err)
	}
	if failed == nil && len(lost.Topics) == 0 && (err != nil || len(names) == 0) {
		return nil, false, err
	}
	r := &stagedReplay{dir: dir, offs: map[string]string{}, unsure: map[string]bool{}}
	newest := lost.Floor
	for _, t := range lost.Topics {
		newest = max(newest, t.newest())
	}
	if len(names) > 0 {
		newest = max(newest, Record{Name: names[len(names)-1]}.ID())
	}
	failed = errors.Join(failed, err, r.readFence(newest))
	r.dirty = r.fence.merge(lost) || r.dirty
	var markers []*stagedMarker
	for _, d := range unstored {
		markers = append(markers, &stagedMarker{delivery: d})
	}
	for _, name := range names {
		if slices.ContainsFunc(unstored, func(d StagedDelivery) bool { return d.EntryID+".json" == name }) {
			continue // left by a store that failed halfway
		}
		m, err := readStagedMarker(filepath.Join(stagedAcceptedDir(dir), name), Record{Name: name}.ID())
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			failed = errors.Join(failed, fmt.Errorf("%w: %w", ErrStagedUnreadable, err))
			continue
		}
		if m.malformed {
			r.unreadable = max(r.unreadable, m.delivery.EntryID)
		}
		markers = append(markers, m)
	}
	slices.SortFunc(markers, func(a, b *stagedMarker) int {
		return strings.Compare(a.delivery.EntryID, b.delivery.EntryID)
	})
	for _, m := range markers {
		for _, a := range m.delivery.Actions {
			if !*a.On {
				r.offs[stagedKey(a)] = m.delivery.EntryID
			}
		}
	}
	failed = r.reconcile(markers, verify, failed)
	fenced = failed == nil // reconcile flushed the fence

	var waiting []*stagedMarker // older markers that still hold a retrying OFF
	for _, m := range markers {
		if len(m.delivery.Actions) == 0 && !m.malformed || m.opaque {
			continue // dropReplaced took its last action, or it comes last
		}
		run := m.delivery
		run.Actions = slices.DeleteFunc(cloneStagedActions(m.delivery.Actions), func(a StagedAction) bool {
			reason, refused := r.refuse(a, run.EntryID)
			if reason != "" {
				failures = append(failures, StagedActionFailure{EntryID: run.EntryID, Topic: a.Topic, On: true, Reason: reason})
			}
			return refused || *a.On && failed != nil
		})
		if failed == nil {
			if failed = r.begin(run, waiting); failed != nil {
				run.Actions = slices.DeleteFunc(run.Actions, func(a StagedAction) bool { return *a.On })
			}
		}
		var retry, replaces map[string]bool
		if len(run.Actions) > 0 {
			sent := run
			sent.Actions = cloneStagedActions(run.Actions)
			reported := apply(sent)
			failures = append(failures, reported...)
			retry, replaces, err = stagedOutcome(run, reported)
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
		for _, a := range run.Actions {
			if *a.On && replaces[stagedKey(a)] && r.fence.settle(stagedKey(a), run.EntryID) {
				r.dirty = true
			}
		}
		if failed = r.settle(m, func(a StagedAction) bool { return retry[stagedKey(a)] }); failed == nil && len(m.delivery.Actions) > 0 {
			waiting = append(waiting, m)
		}
	}
	for _, m := range markers {
		if m.opaque && len(apply(StagedDelivery{EntryID: m.delivery.EntryID})) == 0 && failed == nil {
			failed = r.settle(m, func(StagedAction) bool { return false })
		}
	}
	return failures, fenced, failed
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
// when none is left. Every OFF that leaves is fenced on disk first. An ON is
// already in the fence, from begin and the caller.
func (r *stagedReplay) settle(m *stagedMarker, keep func(StagedAction) bool) error {
	var kept []StagedAction
	for _, a := range m.delivery.Actions {
		if keep(a) {
			kept = append(kept, a)
		} else if !*a.On && r.fence.settle(stagedKey(a), m.delivery.EntryID) {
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
	if err := r.flushFence(); err != nil {
		return err
	}
	if len(kept) > 0 {
		next := m.delivery
		next.Actions = kept
		if err := r.write(m.path, next); err != nil {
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
// newest, the newest accepted entry: it no longer tells which of the accepted
// ONs an earlier replay settled.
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
	foreign := m.stored > 0 && !slices.ContainsFunc(m.delivery.Actions, func(a StagedAction) bool {
		return a.Kind == "" || a.Kind == ActionTopicRubberStamp
	})
	actions, invalid := validStagedActions(m.delivery.Actions)
	if err = errors.Join(err, invalid); err != nil {
		fmt.Fprintf(os.Stderr, "inbox: skipped invalid staged actions of entry %s: %v\n", id, err)
	}
	m.delivery.EntryID, m.delivery.Actions = id, actions
	m.malformed = len(actions) == 0
	m.opaque = m.malformed && !foreign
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

// publishStagedFile durably replaces path with value as JSON, by way of the
// temporary file create makes in dir's journal.
func publishStagedFile(create func(dir string) (*os.File, error), dir, path string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	tmp, err := create(dir)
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

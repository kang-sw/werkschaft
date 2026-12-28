package wsinbox

import (
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strings"
)

// StagedFallbacks carries accepted staged actions the journal could not take.
// Its zero value is ready. Keep one for each inbox until Pending reports false,
// and call Replay under the serialization ReplayStagedActionsWithReceipts asks
// for. What it holds is lost with the process.
//
// While it holds anything, every replay of that inbox must go through it. That
// is what keeps an OFF, once stored, from undoing a newer ON: no ON is applied
// before all older OFFs held here are in the journal.
type StagedFallbacks struct {
	// offs maps each OFF, with On left out, to the newest entry that asked for
	// it. The newest also covers what the older ones would hold back.
	offs map[StagedAction]string
	// lost names the ONs that failed, until the journal refuses them too: their
	// entries may be delivered again.
	lost stagedFence
}

// Pending reports whether a later Replay still has to store something, so the
// caller must repeat it with nil unprepared on its next inbox pass.
func (f *StagedFallbacks) Pending() bool {
	return len(f.offs) > 0 || len(f.lost.Topics) > 0
}

// Replay is ReplayStagedActionsWithReceipts for an inbox that may also have
// accepted actions without a durable marker. unprepared holds those
// PrepareStagedActionsWithFallback returned and the harness accepted since the
// last call. Replay owns them from here on, also when it returns an error, so
// pass each one once: a repeated OFF would revoke like a late one.
//
// An ON among them is never applied and is reported once, as "store". The OFFs
// get their durable marker now and take part in the replay like any other. If
// that fails, they are applied all the same, in this replay and in each later
// one until they are stored, and meanwhile no ON is applied.
func (f *StagedFallbacks) Replay(
	dir string,
	unprepared []StagedDelivery,
	apply func(StagedDelivery) []StagedActionFailure,
	verify func(entryID string, a StagedAction) (committed, available bool),
) ([]StagedActionFailure, error) {
	var refused []StagedActionFailure
	for _, d := range unprepared {
		for _, a := range d.Actions {
			if *a.On {
				f.lost.fail(stagedKey(a), d.EntryID)
				refused = append(refused, StagedActionFailure{EntryID: d.EntryID, Topic: a.Topic, On: true, Reason: stagedStore})
				continue
			}
			if f.offs == nil {
				f.offs = map[StagedAction]string{}
			}
			a.On = nil
			f.offs[a] = max(f.offs[a], d.EntryID)
		}
	}
	failed := f.store(dir)
	for _, d := range unprepared {
		// A failed prepare can leave its marker behind. Should this fail as well,
		// lost still refuses the ONs in it.
		_ = remove(filepath.Join(stagedPreparedDir(dir), d.EntryID+".json"))
	}
	failures, fenced, err := replayStaged(dir, f.deliveries(), f.lost, failed, apply, verify)
	if fenced {
		f.lost = stagedFence{}
	}
	if len(refused) > 0 {
		failures = append(refused, failures...)
		slices.SortStableFunc(failures, func(a, b StagedActionFailure) int { return strings.Compare(a.EntryID, b.EntryID) })
	}
	return failures, err
}

// store moves the held OFFs into accepted markers and forgets those that got
// one. It creates the journal for lost as well.
func (f *StagedFallbacks) store(dir string) error {
	if !f.Pending() {
		return nil
	}
	if err := makeStagedDirs(dir); err != nil {
		return err
	}
	var failed error
	for _, d := range f.deliveries() {
		path := filepath.Join(stagedAcceptedDir(dir), d.EntryID+".json")
		if err := publishStagedFile(createReplayTemp, dir, path, d); err != nil {
			failed = errors.Join(failed, err)
			continue
		}
		maps.DeleteFunc(f.offs, func(_ StagedAction, id string) bool { return id == d.EntryID })
	}
	return failed
}

// deliveries groups the held OFFs by entry, oldest first.
func (f *StagedFallbacks) deliveries() []StagedDelivery {
	byEntry := map[string][]StagedAction{}
	for a, id := range f.offs {
		off := false
		a.On = &off
		byEntry[id] = append(byEntry[id], a)
	}
	var out []StagedDelivery
	for _, id := range slices.Sorted(maps.Keys(byEntry)) {
		actions := byEntry[id]
		slices.SortFunc(actions, func(a, b StagedAction) int { return strings.Compare(stagedKey(a), stagedKey(b)) })
		out = append(out, StagedDelivery{EntryID: id, Actions: actions})
	}
	return out
}

package wsagent

import (
	"bytes"
	"encoding/json"
	"io"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

// newLiveWriter restores finished subagents from the previous snapshot and
// completed call identities from the retained ring before accepting events.
func newLiveWriter(dir, key, adapter string, now func() time.Time, log io.Writer) *liveWriter {
	st := wslive.NewState(key)
	st.SetAdapter(adapter)
	records, folded, err := wslive.ReadObservedFold(dir)
	if err == nil {
		st.SeedObserved(records)
	}
	if rate, err := wslive.ReadOutputRate(dir); err == nil && rate != nil {
		st.SeedOutputRate(rate)
	} else if err != nil {
		folded = false
	}
	var restored restoredAgyNative
	extra, extraFound := wslive.ReadSnapshotExtra(dir)
	var extraDisk []byte
	if extraFound {
		extraDisk, _ = json.Marshal(extra)
	}
	var stateRev uint64 = 1
	var lastDiskHost *wslive.Host
	if prev, err := wslive.ReadSnapshot(wslive.SnapshotPath(dir)); err == nil {
		var diskPrevBytes []byte
		var diskPrevHost *wslive.Host
		if prev.HolderSeq != nil {
			// Seed disk state from the raw disk snapshot before overlaying
			// extra scales so unchanged startup projections publish to RAM
			// without rewriting snapshot.json on boot; legacy pre-coverage
			// files (HolderSeq == nil) still rewrite on first flush to upgrade.
			diskPrev := prev.ForDisk()
			diskPrev.UpdatedAt = 0
			diskPrev.HolderID = ""
			diskPrev.HolderSeq = nil
			diskPrevHost = diskPrev.Host
			diskPrevBytes, _ = json.Marshal(diskPrev)
		}
		restored = restoredAgyNativeOf(prev, st.ReplyID())
		restored.erased = restored.readable && !restored.covered && extra.Coverage
		// Rows an older writer seeded without their scale take it back.
		prev.OverlayAgentScales(extra.Agents)
		st.SeedFinished(prev)
		st.SeedLastTurn(prev)
		if prev.Lead.OutputRate != nil {
			st.SeedOutputRate(prev.Lead.OutputRate)
		}
		if u := prev.Usage; u != nil {
			_, _ = st.Apply(wslive.Event{Kind: wslive.KindStatus, Context: u.Context, Cost: u.Cost, Limits: u.Limits, LimitsAsOf: u.LimitsAsOf}, now().UnixMilli())
		}
		// The command list too: a session whose process is not running
		// reports it again only at its next turn (claude) or start (pi),
		// and the page offers commands only while the list is there.
		if len(prev.Commands) > 0 {
			_, _ = st.Apply(wslive.Event{Kind: wslive.KindCommands, Commands: prev.Commands}, now().UnixMilli())
		}
		if len(diskPrevBytes) > 0 {
			seededDisk := st.Snapshot(0).ForDisk()
			if seededBytes, err := json.Marshal(seededDisk); err == nil && bytes.Equal(seededBytes, diskPrevBytes) {
				stateRev = 0
				lastDiskHost = diskPrevHost
			}
		}
	}
	// Seed retained completion identities once at startup, including when no
	// snapshot survived. A hosted slot may already hold the ring in memory.
	if retained, ok := wslive.ReadPinnedRingTail(wslive.RingDir(dir), wslive.RingHistoryCap); ok {
		st.SeedCallIDs(retained)
	} else if retained, err := wslive.ReadRingRecords(wslive.RingDir(dir)); err == nil {
		st.SeedCallIDs(retained)
	}
	return &liveWriter{
		dir: dir, st: st, now: now, log: log,
		writeSnapshotFile: writeFileAtomic,
		appendRing:        wslive.AppendRingN,
		observedSeeded:    folded,
		outputRates:       wslive.NewOutputRateLog(dir),
		observedLog:       wslive.NewObservedLog(dir),
		restored:          restored,
		extra:             extra,
		extraDisk:         extraDisk,
		stateRev:          stateRev,
		lastDiskHost:      lastDiskHost,
	}
}

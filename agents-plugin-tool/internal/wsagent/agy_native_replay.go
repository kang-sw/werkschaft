package wsagent

import (
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wslive"
)

// agyNativeSettle is an agy native row whose observation ended at a time.
type agyNativeSettle struct {
	id string
	at int64
}

// endAgyNativeObservation is a live, accepted logical turn end's effect on
// agy native rows: agy reports no child end, so observation of every row
// still running ends at at (EndUnknown). While a replay runs, the end is
// staged in order with the rows' events instead (stageAgyNativeReplay) and
// settles when the replay ends: a replayed record that only follows the
// holder's sequence mark, such as a buffered prompt response, is not quiet,
// yet the replay is not over.
func (c *conv) endAgyNativeObservation(at int64) {
	if c.replaying {
		c.agyNativeReplay.staged = append(c.agyNativeReplay.staged, agyNativeStaged{endAt: at})
		return
	}
	for _, id := range c.live.st.RunningAgents(wslive.NativeAgyPrefix) {
		c.settleAgyNative([]agyNativeSettle{{id, at}})
	}
}

// agyNativeReplayRows is what a replay staged of agy native rows: their
// events and the live turn ends between them, in order (staged), the holder
// the replay read them from (holderID), the record of it each row was first
// seen at (start), and the time of the last record past the holder's
// sequence mark that touched it (live). holderID is taken with the first
// staged event: a process end releases the holder from the record
// (releaseHolder, processGone, a retirement) before its fold runs, and the
// fold still judges the staged starts against that holder's coverage.
type agyNativeReplayRows struct {
	staged   []agyNativeStaged
	holderID string
	start    map[string]uint64
	live     map[string]int64
}

// agyNativeStaged is one staged step: a row event (quiet when replayed from
// a record the previous daemon applied), or, with endAt set, a live turn
// end that ended observation of the rows then running.
type agyNativeStaged struct {
	ev    wslive.Event
	quiet bool
	endAt int64
}

// stageAgyNativeReplay holds an agy native row event of a running replay out
// of the state, and so out of retention, until the replay ends
// (resolveAgyNativeReplay); it reports whether it held ev. The event keeps
// the time it arrived at.
func (c *conv) stageAgyNativeReplay(ev wslive.Event, quiet bool) bool {
	if !c.replaying || ev.Kind != wslive.KindAgent || !strings.HasPrefix(ev.AgentID, wslive.NativeAgyPrefix) {
		return false
	}
	o := &c.agyNativeReplay
	if o.holderID == "" {
		o.holderID = c.rec.HolderID
	}
	if ev.At <= 0 {
		ev.At = c.r.opts.Now().UnixMilli()
	}
	if _, seen := o.start[ev.AgentID]; !seen {
		if o.start == nil {
			o.start = map[string]uint64{}
		}
		o.start[ev.AgentID] = c.eventSeq
	}
	if !quiet {
		if o.live == nil {
			o.live = map[string]int64{}
		}
		o.live[ev.AgentID] = ev.At
	}
	o.staged = append(o.staged, agyNativeStaged{ev: ev, quiet: quiet})
	return true
}

// finishAgyNativeReplay ends a rejoin's observation of agy native rows: it
// resolves what the replay staged (resolveAgyNativeReplay), then, since
// observation is not continuous across a daemon replacement and a replayed
// cancellation cannot be told from a watchdog continuation awaiting its
// first output, closes every row still running end-unknown at the time
// agyNativeReplayEnd gives it; with processGone, the process ended instead,
// and endAgents fails every subagent still running, as at any process end.
//
// Retention waits for the whole fold (wslive.State.HoldRetention): applied
// one by one, the staged starts of a long replay could reach the running
// cap and evict a row a later failure would have left the oldest open
// observation, so caps apply once, to the final lifecycles. Publications
// wait for it too (liveWriter.beginBatch): no reader sees an intermediate,
// uncapped roster, and the retained one goes out in a single snapshot
// write. Last, the restored recovery file's evidence is in the state, so
// the file may be replaced (liveWriter.diskHold): a fold that lifts the
// hold writes even when it changed nothing. It reports whether it wrote, so
// a caller with its own changes to write writes only when it did not.
func (c *conv) finishAgyNativeReplay(processGone bool) bool {
	c.live.beginBatch()
	release := c.live.st.HoldRetention()
	rows, restored := c.resolveAgyNativeReplay()
	if processGone {
		c.live.endAgents()
	} else {
		var rest []agyNativeSettle
		for _, id := range c.live.st.RunningAgents(wslive.NativeAgyPrefix) {
			rest = append(rest, agyNativeSettle{id, c.agyNativeReplayEnd(id, rows, restored)})
		}
		c.settleAgyNative(rest)
	}
	release()
	held := c.live.diskHold
	c.live.diskHold = false
	return c.live.endBatch(held)
}

// resolveAgyNativeReplay applies what a replay staged of agy native rows,
// once, and returns it with what the restored snapshot said. Retention
// already decided which finished rows the restored snapshot kept, so first
// the rows the snapshot shows evicted are dropped: rows the state does not
// hold, touched by no record past the holder's sequence mark, whose start
// the snapshot covers and which it does not list (restoredAgyNative.evicted).
// Their staged events never reach the state, so they cannot displace a
// restored row. The surviving events then apply in order (a row started
// after the snapshot's coverage keeps the terminal record that followed),
// noting at each staged live turn end the rows it found running; those rows
// settle at that end's time after every event, so a launch failure buffered
// later in the same replay still wins. The caller holds retention across
// the fold (finishAgyNativeReplay), so no cap sees an intermediate roster.
// Last, a row the
// snapshot listed running whose start left the holder ring is seeded from
// the snapshot and closes end-unknown at the snapshot's write time.
func (c *conv) resolveAgyNativeReplay() (agyNativeReplayRows, restoredAgyNative) {
	restored := c.live.takeRestored()
	rows := c.agyNativeReplay
	c.agyNativeReplay = agyNativeReplayRows{}
	holderID := rows.holderID
	dropped := map[string]bool{}
	for id, seq := range rows.start {
		if _, live := rows.live[id]; !live && !c.live.st.HasAgent(id) && restored.evicted(id, holderID, seq) {
			dropped[id] = true
		}
	}
	var deferred []agyNativeSettle
	for _, step := range rows.staged {
		if step.endAt > 0 {
			for _, id := range c.live.st.RunningAgents(wslive.NativeAgyPrefix) {
				if !slices.ContainsFunc(deferred, func(d agyNativeSettle) bool { return d.id == id }) {
					deferred = append(deferred, agyNativeSettle{id, step.endAt})
				}
			}
			continue
		}
		if !dropped[step.ev.AgentID] {
			c.applyAgyNativeRow(step.ev, step.quiet)
		}
	}
	c.settleAgyNative(deferred)
	var wrapped []string
	for id := range restored.running {
		if !c.live.st.HasAgent(id) && !dropped[id] {
			wrapped = append(wrapped, id)
		}
	}
	slices.Sort(wrapped)
	var seeded []agyNativeSettle
	for _, id := range wrapped {
		a := restored.running[id]
		at := restored.updatedAt
		if at <= 0 {
			at = c.r.opts.Now().UnixMilli()
		}
		start := a.StartedAt
		if start <= 0 || start > at {
			start = at
		}
		c.applyAgyNativeRow(wslive.Event{Kind: wslive.KindAgent, AgentID: id, ParentID: a.ParentID, Label: a.Label, Status: wslive.StatusRunning, At: start}, false)
		seeded = append(seeded, agyNativeSettle{id, at})
	}
	c.settleAgyNative(seeded)
	if len(dropped) > 0 {
		ids := make([]string, 0, len(dropped))
		for id := range dropped {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		if f, ok := c.proc.(nativeLaunchForgetter); ok {
			f.forgetNativeLaunches(ids)
		}
	}
	return rows, restored
}

// agyNativeReplayEnd is when a rejoin's observation of the agy native row id,
// still running at the replay's end, ended: the time of the last record past
// the holder's sequence mark that touched it; else, for a row the restored
// snapshot listed running, that snapshot's write time; else (no readable
// snapshot, a row started after the snapshot's coverage, or a later replay)
// the replay's end.
func (c *conv) agyNativeReplayEnd(id string, rows agyNativeReplayRows, restored restoredAgyNative) int64 {
	if at, ok := rows.live[id]; ok {
		return at
	}
	if _, listed := restored.running[id]; listed && restored.updatedAt > 0 {
		return restored.updatedAt
	}
	return c.r.opts.Now().UnixMilli()
}

// applyAgyNativeRow applies an agy native row event straight to the live
// writer, past replay staging: replayed (quiet) as a replay applies it,
// else RAM-only like every native row.
func (c *conv) applyAgyNativeRow(ev wslive.Event, quiet bool) {
	if quiet {
		c.live.applyQuiet(ev)
	} else {
		c.live.applyRAM(ev)
	}
}

// settleAgyNative ends each of rows that still runs done as observation
// ended, outcome unknown (EndUnknown), at its time. The reducer keeps a
// settled native row from changing again, so a later replayed or live event
// leaves it as it is. The process forgets the rows' launch correlations: no
// launch failure can change them any more.
func (c *conv) settleAgyNative(rows []agyNativeSettle) {
	var settled []string
	for _, row := range rows {
		if !slices.Contains(c.live.st.RunningAgents(wslive.NativeAgyPrefix), row.id) {
			continue
		}
		c.applyAgyNativeRow(wslive.Event{Kind: wslive.KindAgent, AgentID: row.id, Status: wslive.StatusDone, EndUnknown: true, At: row.at}, false)
		settled = append(settled, row.id)
	}
	if f, ok := c.proc.(nativeLaunchForgetter); ok && len(settled) > 0 {
		f.forgetNativeLaunches(settled)
	}
}

// nativeLaunchForgetter is a process whose mapper correlates native subagent
// launches with their rows (agy): forgetNativeLaunches drops the rows'
// pending launch correlations once the rows settled.
type nativeLaunchForgetter interface {
	forgetNativeLaunches(rowIDs []string)
}

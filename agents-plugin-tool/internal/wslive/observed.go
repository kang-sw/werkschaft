package wslive

import (
	"encoding/json"
	"io"
	"math"
	"os"
	"slices"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// ModelObservation is response evidence, never launch settings or RPC state.
// ID is the producer's stable message/step identity; At is its original
// observation time, not intake/heartbeat time. Effort is recorded for this
// response; EffortSource distinguishes message metadata from request metadata.
// OutputTps is supplied only by an eligible existing block-span rate tracker.
// Missing optional values do not inherit from another response or agent.
type ModelObservation struct {
	ID           string   `json:"id"`
	Model        string   `json:"model"`
	Source       string   `json:"source"`
	At           int64    `json:"at"`
	Effort       string   `json:"effort,omitempty"`
	EffortSource string   `json:"effortSource,omitempty"`
	OutputTps    *float64 `json:"outputTps,omitempty"`
}

// ModelChange is a concrete model transition at the answering evidence's time.
// The first entry has no Previous: it establishes the initial observed model.
type ModelChange struct {
	Model    string `json:"model"`
	Previous string `json:"previous,omitempty"`
	At       int64  `json:"at"`
	Source   string `json:"source"`
}

// ObservedModel keeps latest evidence independently of the history of changes.
// History is chronological, includes the first observation, and omits repeated
// output from the same model. This is additive to legacy agent telemetry.
type ObservedModel struct {
	Current ModelObservation `json:"current"`
	History []ModelChange    `json:"history"`
}

// ObservedRecord is one session-local immutable metadata record. AgentID is
// empty for the session's own output. No transcript text or credentials enter it.
type ObservedRecord struct {
	AgentID string `json:"agentId,omitempty"`
	ModelObservation
}

// ObservedDirName names the legacy read-only record layout beside the active
// and previous NDJSON segments. New binaries merge its evidence on read and
// never write, prune or delete its files.
const ObservedDirName = "model-evidence"

// Change is the latest transition, absent before a second model was observed.
func (o *ObservedModel) Change() *ModelChange {
	if o == nil || len(o.History) < 2 {
		return nil
	}
	v := o.History[len(o.History)-1]
	return &v
}

func cloneObservation(o *ModelObservation) *ModelObservation {
	if o == nil {
		return nil
	}
	v := *o
	if o.OutputTps != nil {
		rate := *o.OutputTps
		v.OutputTps = &rate
	}
	return &v
}

func (o *ObservedModel) clone() *ObservedModel {
	if o == nil {
		return nil
	}
	return &ObservedModel{Current: *cloneObservation(&o.Current), History: append([]ModelChange(nil), o.History...)}
}

// ObservedResponses returns one producer's immutable response metadata in
// evidence order, including responses coalesced before a parent reads state.
func (st *State) ObservedResponses(agentID string) []ModelObservation {
	var out []ModelObservation
	for _, r := range st.observations {
		if r.AgentID == agentID {
			out = append(out, *cloneObservation(&r.ModelObservation))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].At != out[j].At {
			return out[i].At < out[j].At
		}
		return out[i].Source+"\x00"+out[i].ID < out[j].Source+"\x00"+out[j].ID
	})
	return out
}

func observationKey(r ObservedRecord) string { return r.AgentID + "\x00" + r.Source + "\x00" + r.ID }

func (st *State) cleanObservation(o *ModelObservation) *ModelObservation {
	if o == nil || o.At <= 0 {
		return nil
	}
	switch o.Source {
	case "claude.step", "claude.assistant", "pi.assistant":
	default:
		return nil
	}
	out := *o
	out.ID = cleanLine(st.scrub.scrub(o.ID), 256)
	out.Model = cleanLine(st.scrub.scrub(o.Model), ModelRunes)
	if out.ID == "" || out.Model == "" {
		return nil
	}
	if strings.HasPrefix(out.Source, "claude.") {
		switch out.Model {
		case "opus", "sonnet", "haiku", "fable", "default", "<synthetic>":
			return nil
		}
	}
	out.Effort = cleanLine(st.scrub.scrub(o.Effort), EffortRunes)
	if out.EffortSource != "message" && out.EffortSource != "request" {
		out.Effort, out.EffortSource = "", ""
	}
	if out.Effort == "" {
		out.EffortSource = ""
	}
	out.OutputTps = nil
	if n := o.OutputTps; n != nil && !math.IsNaN(*n) && !math.IsInf(*n, 0) && *n > 0 && *n <= MaxOutputTps {
		v := *n
		out.OutputTps = &v
	}
	return &out
}

// SeedObserved restores durable evidence without creating agents, ring entries,
// or activity. Reset keeps this evidence, just as a transcript keeps history.
// Live observations are pruned immediately via observedKeep so restarting from
// an uncompacted on-disk log bounds resident memory per agent.
func (st *State) SeedObserved(records []ObservedRecord) {
	for _, r := range records {
		if r.AgentID != "" && !agentIDPattern.MatchString(r.AgentID) {
			continue
		}
		if o := st.cleanObservation(&r.ModelObservation); o != nil {
			r.ModelObservation = *o
			if st.observations == nil {
				st.observations = map[string]ObservedRecord{}
			}
			key := observationKey(r)
			if _, exists := st.observations[key]; !exists {
				st.observations[key] = r
			}
		}
	}
	if len(st.observations) > 0 {
		all := make([]ObservedRecord, 0, len(st.observations))
		for _, r := range st.observations {
			all = append(all, r)
		}
		kept := observedKeep(all)
		if len(kept) < len(all) {
			pruned := make(map[string]ObservedRecord, len(kept))
			for _, r := range kept {
				pruned[observationKey(r)] = r
			}
			st.observations = pruned
		}
	}
	st.observed = summarizeObserved(st.observations)
}

// SeedLastTurn restores only explicitly recorded last-turn evidence, never
// reconstructing a turn boundary from a model or snapshot heartbeat.
func (st *State) SeedLastTurn(prev Snapshot) {
	if prev.ReplyID != st.replyID {
		return
	}
	st.previousTurnMs = prev.Lead.PreviousTurnMs
	st.lastTurnOutput = st.cleanObservation(prev.Lead.LastTurnOutput)
}

// addObserved accepts a new identity that changes the agent's fold (first,
// model change, or latest) and returns the fold-changing records to append.
// Any replayed identity or same-model middle repeat (including inside the
// recent-8 window) is rejected without mutating st.observations or rebuilding
// st.observed, preserving commit 15c0409b18's zero-churn replay invariant
// (res.Changed remains false at state.go:748-750) and keeping accepted ==
// persisted by induction so live observedKeep pruning and durable SeedObserved
// pruning operate on identical record sets across out-of-order arrivals. A late
// different-model record also persists its successor when that becomes a return
// change. Writers seed from the merged evidence store; live pruning and
// compaction share observedKeepIndex and accept the bounded late-arrival window
// described in observed_prune.go.
func (st *State) addObserved(r ObservedRecord) (accepted bool, persist []ObservedRecord) {
	if st.observations == nil {
		st.observations = map[string]ObservedRecord{}
	}
	key := observationKey(r)
	if _, exists := st.observations[key]; exists {
		return false, nil
	}
	var list []ObservedRecord
	for _, o := range st.observations {
		if o.AgentID == r.AgentID {
			list = append(list, o)
		}
	}
	sort.Slice(list, func(i, j int) bool { return observedBefore(list[i], list[j]) })
	pos := sort.Search(len(list), func(i int) bool { return !observedBefore(list[i], r) })
	list = append(list, ObservedRecord{})
	copy(list[pos+1:], list[pos:])
	list[pos] = r
	hasPrev := pos > 0
	hasNext := pos+1 < len(list)
	var prev, next ObservedRecord
	if hasPrev {
		prev = list[pos-1]
	}
	if hasNext {
		next = list[pos+1]
	}
	// Reject any non-fold-changing same-model middle repeat (strictly stronger
	// than !observedKeepIndex, including inside the recent-8 window). Because
	// every accepted record is also persisted below, live observedKeep pruning
	// and durable SeedObserved pruning stay on identical record sets under
	// arbitrary out-of-order arrivals (no phantom transitions) with zero extra
	// disk writes. Normal in-order arrivals always have !hasNext, so the full
	// recent-8 window in ObservedResponses is preserved for in-order streams.
	if hasPrev && hasNext && prev.Model == r.Model {
		return false, nil
	}
	// r is the first, the latest or a model change (so observedKeepIndex(list, pos) is true).
	persist = append(persist, r)
	// A late record of another model makes its successor a change point back;
	// that successor may have been a repeat no append persisted.
	if hasPrev && hasNext && next.Model != r.Model && next.Model == prev.Model {
		persist = append(persist, next)
	}
	st.observations[key] = r
	kept := make([]ObservedRecord, 0, len(list))
	for i, o := range list {
		if observedKeepIndex(list, i) {
			kept = append(kept, o)
		} else if i != pos {
			delete(st.observations, observationKey(o))
		}
	}
	if st.observed == nil {
		st.observed = map[string]*ObservedModel{}
	}
	st.observed[r.AgentID] = summarizeAgentObserved(kept)
	return true, persist
}

// observedBefore is the fold order: observation time, then identity.
func observedBefore(a, b ObservedRecord) bool {
	if a.At != b.At {
		return a.At < b.At
	}
	return observationKey(a) < observationKey(b)
}

// summarizeAgentObserved builds one agent's read-only ObservedModel from a
// fold-sorted non-empty slice. History is clipped to its length so a reader's
// append reallocates rather than writing into a backing array another snapshot
// shares.
func summarizeAgentObserved(list []ObservedRecord) *ObservedModel {
	model := &ObservedModel{}
	for _, r := range list {
		if model.Current.Model != r.Model {
			model.History = append(model.History, ModelChange{Previous: model.Current.Model, Model: r.Model, At: r.At, Source: r.Source})
		}
		model.Current = r.ModelObservation
	}
	model.History = slices.Clip(model.History)
	return model
}

// summarizeObserved builds every agent's model afresh. The models it returns
// are published read-only: State replaces them whole on the next summary and
// never writes into one, so Snapshot shares them instead of cloning.
func summarizeObserved(records map[string]ObservedRecord) map[string]*ObservedModel {
	grouped := map[string][]ObservedRecord{}
	for _, r := range records {
		grouped[r.AgentID] = append(grouped[r.AgentID], r)
	}
	out := map[string]*ObservedModel{}
	for id, list := range grouped {
		sort.Slice(list, func(i, j int) bool { return observedBefore(list[i], list[j]) })
		out[id] = summarizeAgentObserved(list)
	}
	return out
}

// OverlayObserved adds retained evidence after a legacy snapshot rewrite. It
// does not revive activity, create missing children, or borrow parent evidence.
// The snapshot's own evidence wins when it is newer (e.g. an unflushed live slot).
func OverlayObserved(snap *Snapshot, records []ObservedRecord) {
	st := NewState("")
	st.SeedObserved(records)
	overlayObserved(snap, st.observed)
}

func overlayObserved(snap *Snapshot, models map[string]*ObservedModel) {
	overlay := func(id string, dst **ObservedModel) {
		if v := models[id]; v != nil && (*dst == nil || v.Current.At >= (*dst).Current.At) {
			*dst = v
		}
	}
	overlay("", &snap.Lead.Observed)
	histories := make(map[string]*ObservedModel, len(snap.ObservedAgents))
	for id, o := range snap.ObservedAgents {
		histories[id] = o
	}
	for id, o := range models {
		if id != "" && (histories[id] == nil || o.Current.At >= histories[id].Current.At) {
			histories[id] = o
		}
	}
	if len(histories) > 0 {
		snap.ObservedAgents = histories
	}
	// Clone before modifying: dashboard cache snapshots can share their slices.
	snap.Agents = append([]Agent(nil), snap.Agents...)
	for i := range snap.Agents {
		overlay(snap.Agents[i].ID, &snap.Agents[i].Observed)
	}
}

// ReadObserved reads only bounded metadata records, tolerating missing files,
// unknown JSON members, incomplete writes, and unsupported future sources.
func ReadObserved(dir string) ([]ObservedRecord, error) {
	records, _, err := ReadObservedFold(dir)
	return records, err
}

// ReadObservedFold returns the merged legacy and segment fold. Unreadable
// sources yield partial evidence with complete=false and a nil error, so callers
// can seed display evidence without declaring the hosted fold complete. Missing
// sources, invalid records and torn lines do not make a fold incomplete.
func ReadObservedFold(dir string) (records []ObservedRecord, complete bool, err error) {
	records, _, complete = readObservedSources(dir, wsstate.ReadFileShared)
	return records, complete, nil
}

func readObservedRecord(path string, open func(string) (*os.File, error)) (ObservedRecord, bool, error) {
	f, err := open(path)
	if err != nil {
		return ObservedRecord{}, false, err
	}
	raw, err := io.ReadAll(io.LimitReader(f, 4097))
	_ = f.Close()
	var r ObservedRecord
	valid := err == nil && len(raw) <= 4096 && json.Unmarshal(raw, &r) == nil
	return r, valid, err
}

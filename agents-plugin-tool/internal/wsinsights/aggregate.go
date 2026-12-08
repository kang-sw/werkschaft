package wsinsights

import (
	"sort"
	"sync"

	"github.com/kang-sw/devenv/internal/wslive"
)

// Aggregate holds the full retained history in RAM. Its zero value is usable.
// Flush never holds the read/ingest mutex during persistence.
type Aggregate struct {
	mu                        sync.RWMutex
	pendingWatermarks         map[string]*RingWatermark
	flushMu                   sync.Mutex
	buckets                   map[Key]Counters
	tools                     map[ToolKey]ToolBucket
	cursors                   map[string]Cursor
	pending                   map[Key]Counters
	pendingTools              map[ToolKey]ToolBucket
	pendingCursors            map[string]Cursor
	pruneBefore, pendingPrune int64
}

func New(state State) *Aggregate {
	a := &Aggregate{}
	a.init()
	for _, b := range state.Buckets {
		a.buckets[b.Key] = b.Counters
	}
	for _, b := range state.Tools {
		a.tools[b.ToolKey] = b
	}
	for _, c := range state.Cursors {
		a.cursors[c.SessionID] = c
	}
	return a
}

func (a *Aggregate) init() {
	if a.pendingWatermarks == nil {
		a.pendingWatermarks = map[string]*RingWatermark{}
	}
	if a.buckets == nil {
		a.buckets = map[Key]Counters{}
	}
	if a.tools == nil {
		a.tools = map[ToolKey]ToolBucket{}
	}
	if a.cursors == nil {
		a.cursors = map[string]Cursor{}
	}
	if a.pending == nil {
		a.pending = map[Key]Counters{}
	}
	if a.pendingTools == nil {
		a.pendingTools = map[ToolKey]ToolBucket{}
	}
	if a.pendingCursors == nil {
		a.pendingCursors = map[string]Cursor{}
	}
}

func (a *Aggregate) add(k Key, c Counters) {
	if k.BucketStart < a.pruneBefore || c == (Counters{}) {
		return
	}
	v := a.buckets[k]
	v.Add(c)
	a.buckets[k] = v
	v = a.pending[k]
	v.Add(c)
	a.pending[k] = v
}

func (a *Aggregate) addTool(b ToolBucket) {
	if b.DayStart < a.pruneBefore {
		return
	}
	merge := func(m map[ToolKey]ToolBucket) {
		v := m[b.ToolKey]
		v.ToolKey = b.ToolKey
		v.Calls += b.Calls
		v.Failed += b.Failed
		v.UnattributedFailures += b.UnattributedFailures
		m[b.ToolKey] = v
	}
	merge(a.tools)
	merge(a.pendingTools)
}

// Ingest orders a copied delta by record Name and skips all names at or below
// this session's own cursor. Callers must deliver a session's history in order
// (in particular, backfill precedes queued live deltas). Returns new entries.
func (a *Aggregate) Ingest(s Session, records []wslive.RingRecord) int {
	if s.ID == "" || len(records) == 0 {
		return 0
	}
	records = append([]wslive.RingRecord(nil), records...)
	sort.SliceStable(records, func(i, j int) bool { return records[i].Name < records[j].Name })
	a.mu.Lock()
	defer a.mu.Unlock()
	a.init()
	c := a.cursors[s.ID]
	c.SessionID = s.ID
	if s.Role != "worker" {
		s.Role = "lead"
	}
	n := 0
	for _, r := range records {
		if r.Name == "" || r.Name <= c.Name {
			continue
		}
		k := Key{BucketStart: FloorHour(r.At.UnixMilli()), Workspace: s.Workspace, Harness: s.Harness, Role: s.Role}
		var v Counters
		if c.Name == "" {
			v.Sessions = 1
		}
		switch r.Kind {
		case wslive.RingUser:
			v.Inputs = 1
			voice, answer := inputKind(r.Text)
			switch {
			case voice:
				v.VoiceInputs = 1
			case answer:
				v.AnswerInputs = 1
			default:
				v.DirectInputs = 1
			}
		case wslive.RingTools:
			if r.Tools != nil {
				v.ToolCalls = int64(r.Tools.Calls)
				v.ToolFailures = int64(r.Tools.Failed)
				v.OtherToolCalls = int64(r.Tools.OtherCalls)
				for _, tool := range toolBuckets(s, k.BucketStart, r.Tools) {
					a.addTool(tool)
				}
			}
		case wslive.RingReply:
			// Even a non-verdict reply replaces the candidate. Do not count a
			// matching earlier reply when the turn's final reply is ordinary prose.
			c.LastReply = ""
			if s.IsChild && !r.Truncated {
				c.LastReply = reviewVerdict(r.Text)
			}
			c.ReplyKey = k
		case wslive.RingNotice:
			if r.Notice != nil && wslive.ValidNoticeKind(r.Notice.Kind) && !c.NoticeFailure {
				v.TurnFailures = 1
				c.NoticeFailure = true
			}
		case wslive.RingTurn:
			v.Turns = 1
			if r.DurationMs >= 0 {
				v.Latency[LatencyBin(r.DurationMs)]++
			}
			if r.DurationMs > 10*60*1000 {
				v.LongTurns = 1
			}
			if turnFailed(r.Reason) && !c.NoticeFailure {
				v.TurnFailures = 1
			}
			var verdict Counters
			if c.LastReply == "PASS" {
				verdict.ReviewPass = 1
			}
			if c.LastReply == "NEEDS_FIX" {
				verdict.ReviewNeedsFix = 1
			}
			a.add(c.ReplyKey, verdict)
			c.LastReply = ""
			c.ReplyKey = Key{}
			c.NoticeFailure = false
		case wslive.RingCompact:
			v.Compactions = 1
			if r.CompactFailed {
				v.CompactionFailures = 1
			}
		case wslive.RingWake:
			if r.Cause == "background_exit" {
				v.ExecWakes = 1
				switch execOutcome(r.Text) {
				case "failed":
					v.ExecFailures = 1
				case "unknown":
					v.ExecUnclassified = 1
				}
			}
		}
		a.add(k, v)
		c.Name = r.Name
		c.LastAt = max(c.LastAt, r.At.UnixMilli())
		c.Entries++
		n++
	}
	if n > 0 {
		a.cursors[s.ID] = c
		a.pendingCursors[s.ID] = c
	}
	return n
}

// Prune removes only aggregate rows, never recovery cursors. Session directory
// deletion has no role in history retention. Returns the number of rows removed.
func (a *Aggregate) Prune(before int64) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.init()
	a.pruneBefore = max(a.pruneBefore, before)
	n := 0
	for k := range a.buckets {
		if k.BucketStart < before {
			delete(a.buckets, k)
			delete(a.pending, k)
			n++
		}
	}
	for k := range a.tools {
		if k.DayStart < before {
			delete(a.tools, k)
			delete(a.pendingTools, k)
			n++
		}
	}
	if n > 0 {
		a.pendingPrune = max(a.pendingPrune, before)
	}
	return n
}

func matches(f Filter, at int64, workspace string) bool {
	return (f.SinceMs == 0 || at >= f.SinceMs) && (f.UntilMs == 0 || at < f.UntilMs) && (len(f.Workspaces) == 0 || f.Workspaces[workspace])
}

// Buckets and Tools return independent copies in deterministic key order.
func (a *Aggregate) Buckets(f Filter) []Bucket {
	a.mu.RLock()
	defer a.mu.RUnlock()
	out := []Bucket{}
	for k, v := range a.buckets {
		if matches(f, k.BucketStart, k.Workspace) && (f.Role == "" || f.Role == k.Role) {
			out = append(out, Bucket{k, v})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		x, y := out[i].Key, out[j].Key
		if x.BucketStart != y.BucketStart {
			return x.BucketStart < y.BucketStart
		}
		if x.Workspace != y.Workspace {
			return x.Workspace < y.Workspace
		}
		if x.Harness != y.Harness {
			return x.Harness < y.Harness
		}
		return x.Role < y.Role
	})
	return out
}

func (a *Aggregate) Tools(f Filter) []ToolBucket {
	a.mu.RLock()
	defer a.mu.RUnlock()
	out := []ToolBucket{}
	for k, v := range a.tools {
		if matches(f, k.DayStart, k.Workspace) {
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		x, y := out[i], out[j]
		if x.DayStart != y.DayStart {
			return x.DayStart < y.DayStart
		}
		if x.Workspace != y.Workspace {
			return x.Workspace < y.Workspace
		}
		if x.Harness != y.Harness {
			return x.Harness < y.Harness
		}
		return x.Name < y.Name
	})
	return out
}

func (a *Aggregate) Cursor(sessionID string) (Cursor, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	c, ok := a.cursors[sessionID]
	return c, ok
}

// Dirty reports pending persistence work without touching the store.
func (a *Aggregate) Dirty() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return len(a.pendingWatermarks) > 0 || len(a.pending) > 0 || len(a.pendingTools) > 0 || len(a.pendingCursors) > 0 || a.pendingPrune > 0
}
func (a *Aggregate) Sync() Sync {
	a.mu.RLock()
	defer a.mu.RUnlock()
	s := Sync{SessionsCovered: len(a.cursors)}
	for _, c := range a.cursors {
		s.Entries += c.Entries
		s.LastSyncMs = max(s.LastSyncMs, c.LastAt)
	}
	return s
}

// Flush delivers one pending batch. No-op flushes never call write. Failed
// transactions restore deltas, preserving any concurrently advanced cursor.
// Hosts should prune immediately before flushing, even on otherwise idle ticks.
func (a *Aggregate) Flush(write func(Batch) error) error {
	a.flushMu.Lock()
	defer a.flushMu.Unlock()
	a.mu.Lock()
	a.init()
	b := Batch{PruneBefore: a.pendingPrune}
	for id, wm := range a.pendingWatermarks {
		if wm == nil {
			b.DeletedWatermarks = append(b.DeletedWatermarks, id)
		} else {
			b.Watermarks = append(b.Watermarks, *wm)
		}
	}
	a.pendingWatermarks = nil
	for k, v := range a.pending {
		b.Buckets = append(b.Buckets, Bucket{k, v})
	}
	for _, v := range a.pendingTools {
		b.Tools = append(b.Tools, v)
	}
	for _, v := range a.pendingCursors {
		b.Cursors = append(b.Cursors, v)
	}
	a.pending = nil
	a.pendingTools = nil
	a.pendingCursors = nil
	a.pendingPrune = 0
	a.mu.Unlock()
	if b.Empty() {
		return nil
	}
	if err := write(b); err != nil {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.init()
		for _, v := range b.Buckets {
			c := a.pending[v.Key]
			c.Add(v.Counters)
			a.pending[v.Key] = c
		}
		for _, v := range b.Tools {
			c := a.pendingTools[v.ToolKey]
			c.ToolKey = v.ToolKey
			c.Calls += v.Calls
			c.Failed += v.Failed
			c.UnattributedFailures += v.UnattributedFailures
			a.pendingTools[v.ToolKey] = c
		}
		for _, v := range b.Cursors {
			if a.pendingCursors[v.SessionID].Name < v.Name {
				a.pendingCursors[v.SessionID] = v
			}
		}
		for _, wm := range b.Watermarks {
			if _, newer := a.pendingWatermarks[wm.SessionID]; !newer {
				a.pendingWatermarks[wm.SessionID] = &wm
			}
		}
		for _, id := range b.DeletedWatermarks {
			if _, newer := a.pendingWatermarks[id]; !newer {
				a.pendingWatermarks[id] = nil
			}
		}
		a.pendingPrune = max(a.pendingPrune, b.PruneBefore)
		return err
	}
	return nil
}

// SetWatermark coalesces recovery state with the same transaction as cursors.
func (a *Aggregate) SetWatermark(wm RingWatermark) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.init()
	a.pendingWatermarks[wm.SessionID] = &wm
}

// DeleteWatermark is called only for watermarks known to the host.
func (a *Aggregate) DeleteWatermark(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.init()
	a.pendingWatermarks[id] = nil
}

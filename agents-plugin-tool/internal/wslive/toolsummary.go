package wslive

import (
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// The lead's tool-usage summaries use the same shape for historical batches,
// individual completed calls, and the snapshot's in-flight calls. toolGap
// builds each summary; State queues completed calls for the current intake's
// ring append. It holds tool names, counts, clocks,
// token counts, and each listed call's argument preview as the batch carried
// it (already capped at ArgsPreviewCap); no result content enters it.
//
// A batch that carries its calls (BatchView.Calls) credits each call to its
// own tool, so the per-tool counts are exact; calls past BatchCallCap count
// as OtherCalls. A batch without them (an older adapter) lists only distinct
// tool names: a batch whose calls share one tool credits all of them to it;
// otherwise each listed tool is credited one call and the rest of the
// batch's calls count as OtherCalls. The call total stays exact either way.
// A batch's usage adds to the gap's token totals; a gap none of whose
// batches carried any shows none.

const (
	// ToolSummaryKinds bounds the distinct tool names one summary tallies;
	// calls of any further tool count as OtherCalls.
	ToolSummaryKinds = 16
	// ToolSummaryBatches bounds the per-batch list one summary keeps; the
	// batches beyond it are only counted (BatchesOmitted).
	ToolSummaryBatches = 40
)

// ToolSummaryKeys are optional, unadvertised call-description inputs shared
// by MCP harvesting and harness-stream previews, in preference order.
var ToolSummaryKeys = [...]string{"summary", "toolSummary", "tool_summary"}

// ToolInputSummary reads the first nonblank string outside the tool's declared
// properties. A nil properties map is for a stream preview with no schema;
// this never changes the input, and ordinary tool arguments remain the fallback.
func ToolInputSummary(input, properties map[string]any) string {
	for _, key := range ToolSummaryKeys {
		if _, declared := properties[key]; declared {
			continue
		}
		if value, ok := input[key].(string); ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

// ToolTally is one tool's call count in a ToolSummary.
type ToolTally struct {
	Name  string `json:"name"`
	Calls int    `json:"calls"`
}

// ToolBatch describes calls of one model request. New ring entries carry one
// completion; historical entries can carry the whole batch. Usage is the
// request's unsent token delta, so summing entries never multiplies usage.
type ToolBatch struct {
	// Names are the batch's distinct tool names; Tools, when the batch
	// carried its calls, each name's exact call count in call order.
	Names  []string    `json:"names,omitempty"`
	Tools  []ToolTally `json:"tools,omitempty"`
	Calls  int         `json:"calls"`
	Failed int         `json:"failed,omitempty"`
	// DurationMs spans the carried call, or the whole historical batch.
	DurationMs int64 `json:"durationMs,omitempty"`
	// Usage is this entry's unsent request-token delta, when reported.
	Usage *TokenUsage `json:"usage,omitempty"`
	// InBytes and OutBytes sum the batch's tool call input and output byte
	// lengths across carried calls, when the adapter reported them.
	InBytes  int `json:"inBytes,omitempty"`
	OutBytes int `json:"outBytes,omitempty"`
	// CallArgs, when any call the batch carried had an argument preview, a
	// call ID, or byte counts, is every carried call's name, preview, ID,
	// failure flag, and byte counts in call order (up to BatchCallCap);
	// absent otherwise.
	CallArgs []ToolCallArgs `json:"callArgs,omitempty"`
}

// ToolCallArgs is one call's argument preview in a ToolBatch.
type ToolCallArgs struct {
	ParentID    string `json:"parentId,omitempty"`
	Name        string `json:"name"`
	ArgsPreview string `json:"argsPreview,omitempty"`
	// ID is the call's harness tool-call ID as the adapter normalized it
	// (wsaudit.NormalizeID), the key of the call's audit events (their
	// call_id); empty for an adapter that sends none and for entries
	// written before IDs were carried.
	ID       string `json:"id,omitempty"`
	Failed   bool   `json:"failed,omitempty"`
	InBytes  int    `json:"inBytes,omitempty"`
	OutBytes int    `json:"outBytes,omitempty"`
}

// ToolSummary describes tool calls using the historical batch summary shape.
type ToolSummary struct {
	// Calls is every call in the summary, Failed those that failed.
	Calls  int `json:"calls"`
	Failed int `json:"failed,omitempty"`
	// DurationMs runs from the first batch's start to the last one's end.
	DurationMs int64 `json:"durationMs,omitempty"`
	// Tools are the per-tool call counts, most calls first; OtherCalls are
	// the calls no listed name accounts for.
	Tools      []ToolTally `json:"tools,omitempty"`
	OtherCalls int         `json:"otherCalls,omitempty"`
	// Batches lists the summary's batches in order, up to ToolSummaryBatches;
	// BatchesOmitted counts the later ones left out.
	Batches        []ToolBatch `json:"batches,omitempty"`
	BatchesOmitted int         `json:"batchesOmitted,omitempty"`
	// Usage sums the tokens of the gap's batches that reported them, the
	// omitted ones included; absent when none did.
	Usage *TokenUsage `json:"usage,omitempty"`
	// InBytes and OutBytes sum the tool call input and output byte lengths
	// across all batches in the gap, omitted batches included.
	InBytes  int `json:"inBytes,omitempty"`
	OutBytes int `json:"outBytes,omitempty"`
}

// toolGap builds a bounded summary, shared by per-call ring entries, legacy
// whole batches, and in-flight snapshot projection.
type toolGap struct {
	counts         map[string]int
	otherCalls     int
	calls, failed  int
	inBytes        int
	outBytes       int
	startedAt      int64
	endedAt        int64
	batches        []ToolBatch
	batchesOmitted int
	usage          TokenUsage
	hasUsage       bool
	any            bool
}

func (g *toolGap) add(b BatchView) {
	if g.counts == nil {
		g.counts = map[string]int{}
	}
	// A zero start is an unknown one, not the epoch: it never sets the
	// gap's start, so no duration is measured from it.
	if b.StartedAt > 0 && (g.startedAt == 0 || b.StartedAt < g.startedAt) {
		g.startedAt = b.StartedAt
	}
	g.endedAt = max(g.endedAt, b.EndedAt)
	g.any = true
	g.calls += b.CallCount
	g.failed += b.Failed
	if b.Usage != nil {
		g.usage.add(*b.Usage)
		g.hasUsage = true
	}
	credited := 0
	credit := func(name string, n int) {
		if _, ok := g.counts[name]; !ok && len(g.counts) >= ToolSummaryKinds {
			return
		}
		g.counts[name] += n
		credited += n
	}
	var tallies []ToolTally
	var batchIn, batchOut int
	if len(b.Calls) > 0 {
		for _, c := range b.Calls {
			batchIn += max(c.InBytes, 0)
			batchOut += max(c.OutBytes, 0)
			credit(c.Name, 1)
			i := slices.IndexFunc(tallies, func(t ToolTally) bool { return t.Name == c.Name })
			if i < 0 {
				tallies = append(tallies, ToolTally{Name: c.Name})
				i = len(tallies) - 1
			}
			tallies[i].Calls++
		}
	} else if b.CallCount > 0 {
		for _, name := range b.ToolNames {
			n := 1
			if len(b.ToolNames) == 1 {
				n = b.CallCount
			}
			credit(name, n)
		}
	}
	g.inBytes += batchIn
	g.outBytes += batchOut
	g.otherCalls += max(b.CallCount-credited, 0)
	if len(g.batches) >= ToolSummaryBatches {
		g.batchesOmitted++
		return
	}
	tb := ToolBatch{
		Names:      append([]string(nil), b.ToolNames...),
		Tools:      tallies,
		Calls:      b.CallCount,
		Failed:     b.Failed,
		DurationMs: spanMs(b.StartedAt, b.EndedAt),
		InBytes:    batchIn,
		OutBytes:   batchOut,
	}
	if b.Usage != nil {
		u := *b.Usage
		tb.Usage = &u
	}
	if slices.ContainsFunc(b.Calls, func(c BatchCall) bool {
		return c.ArgsPreview != "" || c.ID != "" || c.ParentID != "" || c.InBytes > 0 || c.OutBytes > 0
	}) {
		for _, c := range b.Calls {
			tb.CallArgs = append(tb.CallArgs, ToolCallArgs{
				Name:        c.Name,
				ArgsPreview: c.ArgsPreview,
				ID:          c.ID,
				ParentID:    c.ParentID,
				Failed:      c.Failed,
				InBytes:     max(c.InBytes, 0),
				OutBytes:    max(c.OutBytes, 0),
			})
		}
	}
	g.batches = append(g.batches, tb)
}

// spanMs is the milliseconds from start to end; 0 when the start is unknown
// (zero) or the end precedes it.
func spanMs(start, end int64) int64 {
	if start <= 0 {
		return 0
	}
	return max(end-start, 0)
}

// summary is the gap as a ToolSummary, nil when no batch finished in it.
func (g *toolGap) summary() *ToolSummary {
	if !g.any {
		return nil
	}
	s := &ToolSummary{
		Calls:          g.calls,
		Failed:         g.failed,
		DurationMs:     spanMs(g.startedAt, g.endedAt),
		OtherCalls:     g.otherCalls,
		Batches:        cloneToolBatches(g.batches),
		BatchesOmitted: g.batchesOmitted,
		InBytes:        g.inBytes,
		OutBytes:       g.outBytes,
	}
	if g.hasUsage {
		u := g.usage
		s.Usage = &u
	}
	for name, n := range g.counts {
		s.Tools = append(s.Tools, ToolTally{Name: name, Calls: n})
	}
	sort.Slice(s.Tools, func(i, j int) bool {
		if s.Tools[i].Calls != s.Tools[j].Calls {
			return s.Tools[i].Calls > s.Tools[j].Calls
		}
		return s.Tools[i].Name < s.Tools[j].Name
	})
	return s
}

// cloneToolBatches is a deep copy, so a snapshot never shares the gap's
// slices or pointers.
func cloneToolBatches(in []ToolBatch) []ToolBatch {
	if in == nil {
		return nil
	}
	out := make([]ToolBatch, len(in))
	for i, b := range in {
		b.Names = append([]string(nil), b.Names...)
		b.Tools = append([]ToolTally(nil), b.Tools...)
		b.CallArgs = append([]ToolCallArgs(nil), b.CallArgs...)
		if b.Usage != nil {
			u := *b.Usage
			b.Usage = &u
		}
		out[i] = b
	}
	return out
}

// flush returns the gap's ring entry, nil when it is empty, and empties it.
func (g *toolGap) flush() *RingEntry {
	s := g.summary()
	*g = toolGap{}
	if s == nil {
		return nil
	}
	return &RingEntry{Kind: RingTools, Tools: s}
}

// callBatchLedger lives only while the adapter lists its batch. The keys use
// IDs when present, otherwise the raw index (never the filtered slice index).
type callBatchLedger struct {
	keys      map[string]bool
	completed int
	failed    int
	usageSent TokenUsage
}

const callIDCap = 4096

var doChildIDPattern = regexp.MustCompile(`^do-\d+-\d+$`)

func (st *State) rememberCallID(id string) {
	if id == "" {
		return
	}
	if _, ok := st.callIDs[id]; ok {
		return
	}
	if st.callIDs == nil {
		st.callIDs = make(map[string]struct{})
	}
	if len(st.callIDOrder) == callIDCap {
		delete(st.callUsage, st.callIDOrder[st.callIDNext])
		delete(st.callIDs, st.callIDOrder[st.callIDNext])
		st.callIDOrder[st.callIDNext] = id
		st.callIDNext = (st.callIDNext + 1) % callIDCap
	} else {
		st.callIDOrder = append(st.callIDOrder, id)
	}
	st.callIDs[id] = struct{}{}
}

// SeedCallIDs restores retained completions and their persisted usage deltas.
// Entries sharing calls in an incoming batch are summed once, even when a
// historical entry carries several call IDs. Identity-free usage-only entries
// cannot be attributed to a request by the existing ring shape. Synthetic
// ws/do child IDs restart their counters in each process and cannot be seeded.
func (st *State) SeedCallIDs(records []RingRecord) {
	for _, r := range records {
		if r.Kind != RingTools || r.Tools == nil {
			continue
		}
		for _, b := range r.Tools.Batches {
			u := new(TokenUsage)
			if b.Usage != nil {
				*u = *b.Usage
			}
			for _, c := range b.CallArgs {
				if !doChildIDPattern.MatchString(c.ID) {
					st.rememberCallID(c.ID)
					if c.ID != "" {
						if st.callUsage == nil {
							st.callUsage = make(map[string]*TokenUsage)
						}
						st.callUsage[c.ID] = u
					}
				}
			}
		}
	}
}

func (st *State) queueTools(b BatchView) {
	var g toolGap
	g.add(b)
	st.pending = append(st.pending, *g.flush())
}

func (l *callBatchLedger) usageDelta(u *TokenUsage) *TokenUsage {
	if u == nil {
		return nil
	}
	d := TokenUsage{
		Input:      max(u.Input-l.usageSent.Input, 0),
		Output:     max(u.Output-l.usageSent.Output, 0),
		CacheRead:  max(u.CacheRead-l.usageSent.CacheRead, 0),
		CacheWrite: max(u.CacheWrite-l.usageSent.CacheWrite, 0),
	}
	if d == (TokenUsage{}) {
		return nil
	}
	return &d
}

// completeCalls inspects the full normalized adapter window before BatchCap
// trimming. It changes no batch/turn counters: countFinished still owns them.
func (st *State) completeCalls(batches, fresh []BatchView, prune bool) {
	if st.callBatches == nil {
		st.callBatches = make(map[string]*callBatchLedger)
	}
	finished := make(map[string]bool, len(fresh))
	for _, b := range fresh {
		finished[batchKey(b)] = true
	}
	listed := make(map[string]bool, len(batches))
	type completion struct {
		batch      BatchView
		order, pos int
		ledger     *callBatchLedger
		usage      *TokenUsage
	}
	var ready []completion
	for order, b := range batches {
		key := batchKey(b)
		listed[key] = true
		l := st.callBatches[key]
		if l == nil {
			l = &callBatchLedger{keys: make(map[string]bool)}
			st.callBatches[key] = l
			seen := make(map[*TokenUsage]bool)
			for _, c := range b.Calls {
				if u := st.callUsage[c.ID]; u != nil && !seen[u] {
					l.usageSent.add(*u)
					seen[u] = true
				}
			}
		}
		before := len(ready)
		for _, c := range b.Calls {
			if b.EndedAt == 0 && !c.ended {
				continue
			}
			ck := c.ID
			if ck == "" {
				ck = key + "#" + strconv.Itoa(c.pos)
			}
			if l.keys[ck] {
				continue
			}
			_, known := st.callIDs[c.ID]
			l.keys[ck] = true
			l.completed++
			failed := 0
			if c.Failed {
				failed = 1
				l.failed++
			}
			if known {
				continue
			}
			st.rememberCallID(c.ID)
			single := BatchView{ToolNames: []string{c.Name}, CallCount: 1, Failed: failed,
				StartedAt: c.StartedAt, EndedAt: c.EndedAt, Calls: []BatchCall{c}}
			ready = append(ready, completion{single, order, c.pos, l, b.Usage})
		}
		if finished[key] {
			n := b.CallCount - max(len(b.Calls), l.completed)
			if len(b.Calls) == 0 && l.completed == 0 {
				// Older adapters carry only counts. Preserve their exact shape.
				ready = append(ready, completion{b, order, BatchCallCap, l, b.Usage})
			} else if n > 0 {
				carriedFailed := 0
				for _, c := range b.Calls {
					if c.Failed {
						carriedFailed++
					}
				}
				rest := BatchView{ToolNames: b.ToolNames, CallCount: n,
					Failed:    min(max(b.Failed-max(l.failed, carriedFailed), 0), n),
					StartedAt: b.StartedAt, EndedAt: b.EndedAt}
				ready = append(ready, completion{rest, order, BatchCallCap, l, b.Usage})
			}
		}
		if b.EndedAt > 0 && len(ready) == before && l.usageDelta(b.Usage) != nil {
			// Late usage without a remaining call still has to reach the ring.
			onlyUsage := BatchView{ToolNames: b.ToolNames, EndedAt: b.EndedAt}
			ready = append(ready, completion{onlyUsage, order, BatchCallCap + 1, l, b.Usage})
		}
	}
	sort.SliceStable(ready, func(i, j int) bool {
		a, b := ready[i], ready[j]
		if a.batch.EndedAt != b.batch.EndedAt {
			return a.batch.EndedAt < b.batch.EndedAt
		}
		if a.order != b.order {
			return a.order < b.order
		}
		return a.pos < b.pos
	})
	for _, c := range ready {
		c.batch.Usage = c.ledger.usageDelta(c.usage)
		if c.batch.Usage != nil {
			c.ledger.usageSent.add(*c.batch.Usage)
		}
		st.queueTools(c.batch)
	}
	// Keep the cumulative baseline with every retained identity. This also
	// survives a batch leaving the adapter window and later being replayed.
	if st.callUsage == nil {
		st.callUsage = make(map[string]*TokenUsage)
	}
	for _, b := range batches {
		u := st.callBatches[batchKey(b)].usageSent
		for _, c := range b.Calls {
			if _, known := st.callIDs[c.ID]; known {
				st.callUsage[c.ID] = &u
			}
		}
	}
	if prune {
		for k := range st.callBatches {
			if !listed[k] {
				delete(st.callBatches, k)
			}
		}
	}
}

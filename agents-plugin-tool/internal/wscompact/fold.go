package wscompact

import (
	"math"
	"strings"
)

// MaxFoldInputBytes bounds serialized fold input, including fixed content.
const MaxFoldInputBytes = 2 << 20

// EstimateTokens rounds UTF-8 bytes / 2.5 up without overflowing on large inputs.
func EstimateTokens(bytes int) int {
	if bytes <= 0 {
		return 0
	}
	return bytes/5*2 + (bytes%5*2+4)/5
}

// FoldBudget returns the delta byte allowance after the caller's fixed prompt
// (including the current prior, framing and any hint) and the output reserve.
func FoldBudget(windowTokens, fixedBytes int) int {
	if !validFoldWindow(int64(windowTokens)) || fixedBytes < 0 || fixedBytes >= MaxFoldInputBytes {
		return 0
	}
	tokens := int64(windowTokens)*7/10 - 12_000 - int64(EstimateTokens(fixedBytes))
	if tokens <= 0 {
		return 0
	}
	remaining := MaxFoldInputBytes - fixedBytes
	// validFoldWindow bounds windowTokens*7, so tokens <= MaxInt64/10
	// and multiplying by five is safe. Narrow only the bounded result.
	return int(min(tokens*5/2, int64(remaining)))
}

// validFoldWindow rejects telemetry before narrowing or cache admission.
func validFoldWindow(window int64) bool {
	return window > 0 && window <= math.MaxInt64/7 && window <= math.MaxInt
}

// FoldInput is an immutable chronological projection of scrubbed records.
// The evidence marker repeats per window. The caller owns the prior summary.
type FoldInput struct {
	marker  string
	records []foldRecord
}

type foldRecord struct {
	text  string
	group foldGroup
}

// FoldInput borrows immutable event text from the delta, excluding the prior cut.
func (s *FlatSpan) FoldInput() *FoldInput {
	if s == nil {
		return &FoldInput{}
	}
	in := &FoldInput{marker: s.evidenceMarker(), records: make([]foldRecord, len(s.events))}
	for i, item := range s.events {
		in.records[i].text = item.event.Text
		if item.dialog {
			in.records[i].group = foldDialog
		}
	}
	return in
}

// Len counts events, excluding the evidence marker and group wrappers.
func (in *FoldInput) Len() int {
	if in == nil {
		return 0
	}
	return len(in.records)
}

// FoldWindow holds a complete, independently framed delta for one prompt.
type FoldWindow struct {
	Stream  string
	End     int // Exclusive event index, also the next start.
	Windows int // Projected remaining windows at this budget, including this one.
}

// Next balances the suffix starting at start. Retry the same start with a
// smaller budget on overflow, or pass End with the next prior's new budget.
// An empty input has one marker-only window. Invalid starts and budgets that
// cannot represent every remaining event return false.
func (in *FoldInput) Next(start, budgetBytes int) (FoldWindow, bool) {
	return in.next(start, budgetBytes, false)
}

// NextSingle returns Next's window only when the entire suffix fits. Splits
// are measured without rendering a stream that the caller would discard.
func (in *FoldInput) NextSingle(start, budgetBytes int) (FoldWindow, bool) {
	return in.next(start, budgetBytes, true)
}

func (in *FoldInput) next(start, budgetBytes int, singleOnly bool) (FoldWindow, bool) {
	if in == nil {
		in = &FoldInput{}
	}
	if start < 0 || start >= max(1, in.Len()) || budgetBytes < len(in.marker) {
		return FoldWindow{}, false
	}
	if in.Len() == 0 {
		return FoldWindow{Stream: in.marker, Windows: 1}, true
	}

	capacity := budgetBytes - len(in.marker)
	limit := budgetBytes/5*2 + budgetBytes%5*2/5 // floor(40%)
	minEnd, windows, total := in.plan(start, capacity, limit)
	if windows == 0 || (singleOnly && windows != 1) {
		return FoldWindow{}, false
	}

	return in.render(start, in.Len(), budgetBytes, minEnd, windows, total)
}

// SplitFinal divides a suffix fitting one ordinary window into an unhinted
// intermediate and a final tail with its own preview allowance.
func (in *FoldInput) SplitFinal(start, budgetBytes, finalBytes int) (FoldWindow, bool) {
	if in == nil || start < 0 || start >= in.Len()-1 || budgetBytes < len(in.marker) || finalBytes < len(in.marker) {
		return FoldWindow{}, false
	}
	limit := budgetBytes/5*2 + budgetBytes%5*2/5
	_, windows, total := in.plan(start, budgetBytes-len(in.marker), limit)
	if windows != 1 {
		return FoldWindow{}, false
	}
	capacity := finalBytes - len(in.marker)
	finalLimit := finalBytes/5*2 + finalBytes%5*2/5
	used, tail := 0, in.Len()
	var group foldGroup
	for i := in.Len() - 1; i > start; i-- {
		next, size, _ := in.records[i].project(finalLimit, capacity)
		cost := size + 1 + next.extra(group)
		if size < 0 || cost > capacity-used {
			break
		}
		used += cost
		group, tail = next, i
	}
	if tail == in.Len() {
		return FoldWindow{}, false
	}
	return in.render(start, in.Len()-1, budgetBytes, tail, 2, total)
}

func (in *FoldInput) render(start, maxEnd, budgetBytes, minEnd, windows, total int) (FoldWindow, bool) {
	capacity := budgetBytes - len(in.marker)
	limit := budgetBytes/5*2 + budgetBytes%5*2/5
	// Pick the closest feasible boundary to the equal byte share. Replanning
	// from that boundary spreads any rounding error across the remaining folds.
	target := total / windows
	var out strings.Builder
	out.Grow(len(in.marker) + target)
	out.WriteString(in.marker)
	var group foldGroup
	used, end := 0, start
	for ; end < maxEnd; end++ {
		record := in.records[end]
		next, size, preview := record.project(limit, capacity)
		cost := size + 1 + next.extra(group)
		if cost > capacity-used {
			break
		}
		if end >= minEnd && used+cost-target >= target-used {
			break
		}
		group.transition(&out, next)
		if preview.OmittedBytes > 0 {
			preview.write(&out)
		} else {
			out.WriteString(record.text)
		}
		out.WriteByte('\n')
		group = next
		used += cost
	}
	group.transition(&out, foldJSON)
	if end == start || out.Len() > budgetBytes {
		return FoldWindow{}, false
	}
	return FoldWindow{Stream: out.String(), End: end, Windows: windows}, true
}

// Fit from the back to find the minimum number of windows and the earliest
// feasible first cut. Each suffix takes the longest run that fits, so any
// shorter first window would force another pass. Measure previews in place,
// without allocating a rendered stream or a table of possible cuts.
func (in *FoldInput) plan(start, capacity, limit int) (minEnd, windows, total int) {
	minEnd, windows = in.Len(), 1
	var group foldGroup
	used := 0
	for i := in.Len() - 1; i >= start; i-- {
		next, size, _ := in.records[i].project(limit, capacity)
		if size < 0 || size+1+next.extra(foldJSON) > capacity {
			return 0, 0, 0
		}
		if size+1+next.extra(group) > capacity-used {
			total += used
			used, group = 0, foldJSON
			minEnd, windows = i+1, windows+1
		}
		used += size + 1 + next.extra(group)
		group = next
	}
	return minEnd, windows, total + used
}

// The only nesting is dialog > tool-calls. JSONL is always outside both.
type foldGroup uint8

const (
	foldJSON foldGroup = iota
	foldDialog
	foldTools
)

// Charge both ends of each new run together, in either scan direction.
func (g foldGroup) extra(previous foldGroup) int {
	n := 0
	if g >= foldDialog && previous == foldJSON {
		n += dialogWrapperBytes
	}
	if g == foldTools && previous != foldTools {
		n += toolGroupWrapperBytes
	}
	return n
}

func (g foldGroup) transition(out *strings.Builder, next foldGroup) {
	if g == next {
		return
	}
	if g == foldTools {
		out.WriteString(toolGroupCloseTag + "\n")
	}
	if next == foldJSON {
		out.WriteString(dialogCloseTag + "\n")
	}
	if g == foldJSON {
		out.WriteString(dialogOpenTag + "\n")
	}
	if next == foldTools {
		out.WriteString(toolGroupOpenTag + "\n")
	}
}

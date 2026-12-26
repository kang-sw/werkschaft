package wscompact

import (
	"math"
	"strings"

	"github.com/kang-sw/devenv/internal/wsredact"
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

// FoldTokenBudget mirrors FoldBudget in tokens: the delta token allowance
// after the fixed prompt's EstimateTextTokens and the output reserve.
func FoldTokenBudget(windowTokens, fixedTokens int) int {
	if !validFoldWindow(int64(windowTokens)) || fixedTokens < 0 {
		return 0
	}
	tokens := int64(windowTokens)*7/10 - 12_000 - int64(fixedTokens)
	if tokens <= 0 {
		return 0
	}
	return int(tokens)
}

// validFoldWindow rejects telemetry before narrowing or cache admission.
func validFoldWindow(window int64) bool {
	return window > 0 && window <= math.MaxInt64/7 && window <= math.MaxInt
}

// EstimateTextTokens estimates s by content density in one allocation-free
// pass. Non-ASCII UTF-8 bytes cost one token each. A dense span, a maximal
// run of at least denseSpanMinBytes base64-alphabet bytes ([A-Za-z0-9+/=_-],
// where backslashes directly before '/' join the run so JSON-escaped "\/"
// payloads stay whole) holding upper, lower and digit classes, costs
// ceil(bytes*10/11) with the joined backslashes counted in its bytes. Every
// other ASCII byte is summed and charged at 2.5 bytes per token, so ASCII
// prose matches EstimateTokens. Empty text costs 0, other text at least 1.
func EstimateTextTokens(s string) int {
	if s == "" {
		return 0
	}
	return max(1, (textFifths(s)+4)/5)
}

// EstimateJoinedTextTokens equals EstimateTextTokens(strings.Join(parts, ""))
// without joining, including dense spans that cross part boundaries.
func EstimateJoinedTextTokens(parts ...string) int {
	var t tokenScan
	empty := true
	for _, part := range parts {
		empty = empty && part == ""
		t.addString(part)
	}
	if empty {
		return 0
	}
	return max(1, (t.fifths()+4)/5)
}

// textFifths is the exact density cost in fifths of a token. Fifths add
// across newline-delimited records, so a window total rounds only once.
func textFifths(s string) int {
	var t tokenScan
	t.addString(s)
	return t.fifths()
}

const denseSpanMinBytes = 64

const (
	denseUpper  = 1
	denseLower  = 2
	denseDigit  = 4
	denseMember = 8
	denseAll    = denseUpper | denseLower | denseDigit
)

var denseAlphabet = func() (t [256]uint8) {
	for b := 'A'; b <= 'Z'; b++ {
		t[b] = denseMember | denseUpper
	}
	for b := 'a'; b <= 'z'; b++ {
		t[b] = denseMember | denseLower
	}
	for b := '0'; b <= '9'; b++ {
		t[b] = denseMember | denseDigit
	}
	for _, b := range "+/=_-" {
		t[b] = denseMember
	}
	return t
}()

// tokenScan accumulates the EstimateTextTokens rule incrementally. Bytes
// feed either forward (add) or backward (addReverse), never both, and both
// directions segment the same sequence into identical runs.
type tokenScan struct {
	ascii   int   // Non-dense ASCII bytes, charged at 2/5.
	whole   int   // Non-ASCII bytes plus closed dense spans, in whole tokens.
	run     int   // Open base64-alphabet run, including joined backslashes.
	class   uint8 // Character classes seen in the open run.
	pending int   // Forward: backslashes awaiting a following '/'.
	joined  bool  // Reverse: a following '/' or joined backslash is open.
}

func (t *tokenScan) addString(s string) {
	for i := 0; i < len(s); i++ {
		t.add(s[i])
	}
}

func (t *tokenScan) add(b byte) {
	if b == '\\' {
		t.pending++
		return
	}
	if b == '/' && t.pending > 0 {
		t.run += t.pending
		t.pending = 0
	} else if t.pending > 0 {
		t.close()
		t.ascii += t.pending
		t.pending = 0
	}
	t.push(b)
}

func (t *tokenScan) addReverse(b byte) {
	if b == '\\' {
		if t.joined {
			t.run++
			return
		}
		t.close()
		t.ascii++
		return
	}
	t.joined = b == '/'
	t.push(b)
}

func (t *tokenScan) push(b byte) {
	if c := denseAlphabet[b]; c != 0 {
		t.run++
		t.class |= c
		return
	}
	t.close()
	if b < 0x80 {
		t.ascii++
	} else {
		t.whole++
	}
}

func (t *tokenScan) close() {
	if t.run >= denseSpanMinBytes && t.class&denseAll == denseAll {
		t.whole += (t.run*10 + 10) / 11
	} else {
		t.ascii += t.run
	}
	t.run, t.class = 0, 0
}

// fifths reports the total as if the text ended here, without closing it.
func (t tokenScan) fifths() int {
	t.close()
	return (t.ascii+t.pending)*2 + t.whole*5
}

// FoldLimits bounds one window's delta stream in bytes and estimated
// tokens. Tokens <= 0 leaves the stream bounded by bytes alone, exactly
// as Next, NextSingle and SplitFinal do.
type FoldLimits struct {
	Bytes  int
	Tokens int
}

// Fifths beyond any real window. Sums of record costs stay far below it.
const unboundedFifths = math.MaxInt / 4

// foldCaps is a window's allowance after the marker on both axes, plus the
// per-record preview thresholds (floor(40%) of each budget). Token fields
// are in fifths, so 2*Tokens is exactly 40% of the token budget.
type foldCaps struct {
	limit, capacity       int
	tokLimit, tokCapacity int
}

func (in *FoldInput) caps(l FoldLimits) (foldCaps, bool) {
	if l.Bytes < len(in.marker) {
		return foldCaps{}, false
	}
	c := foldCaps{
		limit: l.Bytes/5*2 + l.Bytes%5*2/5, capacity: l.Bytes - len(in.marker),
		tokLimit: unboundedFifths, tokCapacity: unboundedFifths,
	}
	if l.Tokens > 0 {
		tokens := min(l.Tokens, unboundedFifths/5)
		marker := textFifths(in.marker)
		if marker > tokens*5 {
			return foldCaps{}, false
		}
		c.tokLimit, c.tokCapacity = tokens*2, tokens*5-marker
	}
	return c, true
}

// byTokens reports whether tokens bind tighter than bytes for this suffix,
// so balancing follows the binding axis. Ties keep byte balancing.
func (c foldCaps) byTokens(total, totalTok int) bool {
	return c.tokCapacity < unboundedFifths &&
		int64(totalTok)*int64(max(c.capacity, 1)) > int64(total)*int64(max(c.tokCapacity, 1))
}

// FoldInput is an immutable chronological projection of scrubbed records.
// The evidence marker repeats per window. The caller owns the prior summary.
type FoldInput struct {
	marker  string
	records []foldRecord
	live    wsredact.LiveLookup // Masks live values that a preview cut splits.
}

type foldRecord struct {
	text   string
	group  foldGroup
	fifths int // textFifths(text), measured once at construction.
}

func newFoldRecord(text string, group foldGroup) foldRecord {
	return foldRecord{text: text, group: group, fifths: textFifths(text)}
}

// FoldInput borrows immutable event text from the delta, excluding the prior cut.
func (s *FlatSpan) FoldInput() *FoldInput {
	if s == nil {
		return &FoldInput{}
	}
	in := &FoldInput{marker: s.evidenceMarker(), records: make([]foldRecord, len(s.events))}
	for i, item := range s.events {
		group := foldJSON
		if item.dialog {
			group = foldDialog
		}
		in.records[i] = newFoldRecord(item.event.Text, group)
	}
	return in
}

// WithLiveTokens returns a copy of in that shares its records and masks the
// parts of live values that preview cuts leave. Whole values in the stream stay
// for the caller to mask, and budgets and window plans do not change.
func (in *FoldInput) WithLiveTokens(live wsredact.LiveLookup) *FoldInput {
	if in == nil {
		return nil
	}
	out := *in
	out.live = live
	return &out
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
	return in.next(start, FoldLimits{Bytes: budgetBytes}, false)
}

// NextLimits is Next with every window, record and preview also bounded by
// the token budget, measured with EstimateTextTokens.
func (in *FoldInput) NextLimits(start int, limits FoldLimits) (FoldWindow, bool) {
	return in.next(start, limits, false)
}

// NextSingle returns Next's window only when the entire suffix fits. Splits
// are measured without rendering a stream that the caller would discard.
func (in *FoldInput) NextSingle(start, budgetBytes int) (FoldWindow, bool) {
	return in.next(start, FoldLimits{Bytes: budgetBytes}, true)
}

// NextSingleLimits is NextSingle under both limits.
func (in *FoldInput) NextSingleLimits(start int, limits FoldLimits) (FoldWindow, bool) {
	return in.next(start, limits, true)
}

func (in *FoldInput) next(start int, limits FoldLimits, singleOnly bool) (FoldWindow, bool) {
	if in == nil {
		in = &FoldInput{}
	}
	c, ok := in.caps(limits)
	if start < 0 || start >= max(1, in.Len()) || !ok {
		return FoldWindow{}, false
	}
	if in.Len() == 0 {
		return FoldWindow{Stream: in.marker, Windows: 1}, true
	}

	minEnd, windows, total, totalTok := in.plan(start, c)
	if windows == 0 || (singleOnly && windows != 1) {
		return FoldWindow{}, false
	}

	return in.render(start, in.Len(), limits.Bytes, c, minEnd, windows, total, totalTok)
}

// SplitFinal divides a suffix fitting one ordinary window into an unhinted
// intermediate and a final tail with its own preview allowance.
func (in *FoldInput) SplitFinal(start, budgetBytes, finalBytes int) (FoldWindow, bool) {
	return in.SplitFinalLimits(start, FoldLimits{Bytes: budgetBytes}, FoldLimits{Bytes: finalBytes})
}

// SplitFinalLimits is SplitFinal with each window also bounded by its tokens.
func (in *FoldInput) SplitFinalLimits(start int, budget, final FoldLimits) (FoldWindow, bool) {
	if in == nil || start < 0 || start >= in.Len()-1 {
		return FoldWindow{}, false
	}
	c, ok := in.caps(budget)
	fc, finalOK := in.caps(final)
	if !ok || !finalOK {
		return FoldWindow{}, false
	}
	_, windows, total, totalTok := in.plan(start, c)
	if windows != 1 {
		return FoldWindow{}, false
	}
	used, tused, tail := 0, 0, in.Len()
	var group foldGroup
	for i := in.Len() - 1; i > start; i-- {
		next, size, tok, _ := in.records[i].project(fc)
		extra := next.extra(group)
		if size < 0 || size+1+extra > fc.capacity-used || tok+2+2*extra > fc.tokCapacity-tused {
			break
		}
		used += size + 1 + extra
		tused += tok + 2 + 2*extra
		group, tail = next, i
	}
	if tail == in.Len() {
		return FoldWindow{}, false
	}
	return in.render(start, in.Len()-1, budget.Bytes, c, tail, 2, total, totalTok)
}

func (in *FoldInput) render(start, maxEnd, budgetBytes int, c foldCaps, minEnd, windows, total, totalTok int) (FoldWindow, bool) {
	// Pick the closest feasible boundary to the equal share of the binding
	// axis. Replanning from that boundary spreads any rounding error across
	// the remaining folds.
	byTokens := c.byTokens(total, totalTok)
	target := total / windows
	if byTokens {
		target = totalTok / windows
	}
	var out strings.Builder
	out.Grow(len(in.marker) + total/windows)
	out.WriteString(in.marker)
	var group foldGroup
	used, tused, end := 0, 0, start
	for ; end < maxEnd; end++ {
		record := in.records[end]
		next, size, tok, preview := record.project(c)
		extra := next.extra(group)
		cost, tcost := size+1+extra, tok+2+2*extra
		if cost > c.capacity-used || tcost > c.tokCapacity-tused {
			break
		}
		share, step := used, cost
		if byTokens {
			share, step = tused, tcost
		}
		if end >= minEnd && share+step-target >= target-share {
			break
		}
		group.transition(&out, next)
		if preview.OmittedBytes > 0 {
			preview.maskLive(record.text, in.live).write(&out)
		} else {
			out.WriteString(record.text)
		}
		out.WriteByte('\n')
		group = next
		used += cost
		tused += tcost
	}
	group.transition(&out, foldJSON)
	if end == start || out.Len() > budgetBytes {
		return FoldWindow{}, false
	}
	return FoldWindow{Stream: out.String(), End: end, Windows: windows}, true
}

// Fit from the back to find the minimum number of windows and the earliest
// feasible first cut. Each suffix takes the longest run that fits both axes,
// so any shorter first window would force another pass. Measure previews in
// place, without allocating a rendered stream or a table of possible cuts.
// Newlines and group wrappers are plain ASCII: two fifths per byte.
func (in *FoldInput) plan(start int, c foldCaps) (minEnd, windows, total, totalTok int) {
	minEnd, windows = in.Len(), 1
	var group foldGroup
	used, tused := 0, 0
	for i := in.Len() - 1; i >= start; i-- {
		next, size, tok, _ := in.records[i].project(c)
		alone := next.extra(foldJSON)
		if size < 0 || size+1+alone > c.capacity || tok+2+2*alone > c.tokCapacity {
			return 0, 0, 0, 0
		}
		extra := next.extra(group)
		if size+1+extra > c.capacity-used || tok+2+2*extra > c.tokCapacity-tused {
			total += used
			totalTok += tused
			used, tused, group = 0, 0, foldJSON
			minEnd, windows = i+1, windows+1
			extra = alone
		}
		used += size + 1 + extra
		tused += tok + 2 + 2*extra
		group = next
	}
	return minEnd, windows, total + used, totalTok + tused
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

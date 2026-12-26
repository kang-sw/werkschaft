package wsredact

import (
	"strings"
	"time"
)

const (
	// RuleLiveToken identifies an exact credential match in audit metadata.
	RuleLiveToken = "live_token"

	// LiveTokenSize counts bytes in the lowercase hex wire representation.
	LiveTokenSize = 64

	// liveKeySize is how many hex digits fill the uint64 index key. It is also
	// the shortest fragment MaskOutput masks, so one key finds any fragment.
	liveKeySize = 16
)

// LiveLookup loads the runner's current immutable snapshot. A nil callback
// or nil result leaves the caller's existing redaction policy unchanged.
type LiveLookup func() *LiveTokens

// LiveTokens tracks exact values. A zero deadline denotes an active token.
// Consult the clock on reads so an idle runner still expires revoked tokens.
type LiveTokens struct {
	expires map[string]time.Time
	now     func() time.Time
	// heads and tails index the values by their first and last liveKeySize
	// digits, so a scan needs one lookup per position however many there are.
	heads map[uint64][]string
	tails map[uint64][]string
	// tailBits marks the low 14 bits of each tails key, to skip most map
	// lookups in long hex runs. Values can share those bits with unrelated
	// digits, so a set bit still needs the exact check.
	tailBits [256]uint64
}

// NewLiveTokens copies the active values and the retired ones with their
// expiry times. A value in both is active. A value that is not LiveTokenSize
// lowercase hex digits is ignored, as is a retired one without an expiry time.
// A nil now uses time.Now.
func NewLiveTokens(active []string, retired map[string]time.Time, now func() time.Time) *LiveTokens {
	if now == nil {
		now = time.Now
	}
	size := len(active) + len(retired)
	t := &LiveTokens{
		expires: make(map[string]time.Time, size),
		now:     now,
		heads:   make(map[uint64][]string, size),
		tails:   make(map[uint64][]string, size),
	}
	for _, value := range active {
		t.add(value, time.Time{})
	}
	for value, expires := range retired {
		if !expires.IsZero() {
			t.add(value, expires)
		}
	}
	return t
}

func (t *LiveTokens) add(value string, expires time.Time) {
	if len(value) != LiveTokenSize {
		return
	}
	for i := range len(value) {
		if _, ok := hexDigit(value[i]); !ok {
			return
		}
	}
	if _, dup := t.expires[value]; dup {
		return
	}
	// A caller may slice the value out of a larger body; do not retain that.
	value = strings.Clone(value)
	t.expires[value] = expires
	head, tail := hexKey(value, 0), hexKey(value, LiveTokenSize-liveKeySize)
	t.heads[head] = append(t.heads[head], value)
	t.tails[tail] = append(t.tails[tail], value)
	t.tailBits[uint8(tail>>6)] |= 1 << (tail & 63)
}

func (t *LiveTokens) enabled() bool {
	return t != nil && len(t.expires) != 0
}

// current reports whether value is active or still inside its retention.
func (t *LiveTokens) current(value string, now time.Time) bool {
	expires := t.expires[value]
	return expires.IsZero() || now.Before(expires)
}

func (lookup LiveLookup) snapshot() *LiveTokens {
	if lookup == nil {
		return nil
	}
	return lookup()
}

// Enabled reports whether a read might need context outside its byte window.
func (lookup LiveLookup) Enabled() bool {
	return lookup.snapshot().enabled()
}

// Redact is the package's Redact with the live values masked first, reported
// as RuleLiveToken.
func (lookup LiveLookup) Redact(s string) (string, []Match) {
	return redact(s, lookup.snapshot())
}

// Mask replaces each live value in s with Mask and applies no other rule.
func (lookup LiveLookup) Mask(s string) string {
	t := lookup.snapshot()
	if !t.enabled() {
		return s
	}
	spans := liveSpans(t, s, t.now())
	if len(spans) == 0 {
		return s
	}
	var out strings.Builder
	out.Grow(len(s))
	last := 0
	for _, span := range spans {
		out.WriteString(s[last:span[0]])
		out.WriteString(Mask)
		last = span[1]
	}
	out.WriteString(s[last:])
	return out.String()
}

// MaskOutput overwrites each live value in buf with '*' bytes, so offsets into
// the output stay valid. buf must be the caller's private copy. missingLeft
// and missingRight say that the bytes before or after buf are unavailable;
// a value's suffix at the left edge or prefix at the right edge is then masked
// too when it has at least liveKeySize digits. A caller that can still read
// those bytes widens buf instead.
func (lookup LiveLookup) MaskOutput(buf []byte, missingLeft, missingRight bool) {
	t := lookup.snapshot()
	if !t.enabled() {
		return
	}
	now := t.now()
	// Find every span before writing: an edge fragment can overlap a value.
	spans := liveSpans(t, buf, now)
	left, right := 0, len(buf)
	if missingLeft {
		left = t.leftFragment(buf, now)
	}
	if missingRight {
		right = t.rightFragment(buf, now)
	}
	for _, span := range spans {
		fillMask(buf[span[0]:span[1]])
	}
	fillMask(buf[:left])
	fillMask(buf[right:])
}

func fillMask(b []byte) {
	for i := range b {
		b[i] = '*'
	}
}

// liveSpans returns the [start, end) spans of t's current values in text, in
// order. Values that overlap merge into one span; adjacent ones stay separate.
//
// Each window is checked for hex from its end, so ordinary text is skipped up
// to a window at a time and every byte is classified at most once. Only a run
// of LiveTokenSize digits or more reaches the index.
func liveSpans[T string | []byte](t *LiveTokens, text T, now time.Time) [][2]int {
	var spans [][2]int
	start, known := 0, 0 // text[start:known] is already known to be hex.
windows:
	for start+LiveTokenSize <= len(text) {
		end := start + LiveTokenSize
		for i := end - 1; i >= known; i-- {
			if _, ok := hexDigit(text[i]); !ok {
				start, known = i+1, end
				continue windows
			}
		}
		key := hexKey(text, end-liveKeySize)
		for {
			if t.tailBits[uint8(key>>6)]&(1<<(key&63)) != 0 && liveEndsAt(t, text, end, key, now) {
				if n := len(spans); n > 0 && end-LiveTokenSize < spans[n-1][1] {
					spans[n-1][1] = end
				} else {
					spans = append(spans, [2]int{end - LiveTokenSize, end})
				}
			}
			if end == len(text) {
				return spans
			}
			digit, ok := hexDigit(text[end])
			if !ok {
				start, known = end+1, end+1
				continue windows
			}
			key = key<<4 | digit
			end++
		}
	}
	return spans
}

// liveEndsAt reports whether a current value occupies the LiveTokenSize bytes
// before end, where key packs the last liveKeySize of them.
func liveEndsAt[T string | []byte](t *LiveTokens, text T, end int, key uint64, now time.Time) bool {
	for _, value := range t.tails[key] {
		if t.current(value, now) && hasAt(text, end-LiveTokenSize, value[:LiveTokenSize-liveKeySize]) {
			return true
		}
	}
	return false
}

// leftFragment returns the length of the longest proper suffix of a current
// value that starts buf, or 0.
func (t *LiveTokens) leftFragment(buf []byte, now time.Time) int {
	longest := 0
	var key uint64
	for i := range min(len(buf), LiveTokenSize-1) {
		digit, ok := hexDigit(buf[i])
		if !ok {
			break
		}
		key = key<<4 | digit
		size := i + 1
		if size < liveKeySize {
			continue
		}
		for _, value := range t.tails[key] {
			if t.current(value, now) && hasAt(buf, 0, value[LiveTokenSize-size:LiveTokenSize-liveKeySize]) {
				longest = size
				break
			}
		}
	}
	return longest
}

// rightFragment returns where the longest proper prefix of a current value
// that ends buf starts, or len(buf).
func (t *LiveTokens) rightFragment(buf []byte, now time.Time) int {
	from := len(buf)
	for from > 0 && len(buf)-from < LiveTokenSize-1 {
		if _, ok := hexDigit(buf[from-1]); !ok {
			break
		}
		from--
	}
	var key uint64
	for i := from; i < len(buf); i++ {
		digit, _ := hexDigit(buf[i])
		key = key<<4 | digit
		at := i + 1 - liveKeySize
		if at < from {
			continue
		}
		for _, value := range t.heads[key] {
			if t.current(value, now) && hasAt(buf, at+liveKeySize, value[liveKeySize:len(buf)-at]) {
				return at
			}
		}
	}
	return len(buf)
}

// hasAt reports whether text holds want at offset at. The caller keeps the
// range in bounds.
func hasAt[T string | []byte](text T, at int, want string) bool {
	for i := range len(want) {
		if text[at+i] != want[i] {
			return false
		}
	}
	return true
}

// hexKey packs the liveKeySize hex digits at offset at.
func hexKey[T string | []byte](text T, at int) uint64 {
	var key uint64
	for i := at; i < at+liveKeySize; i++ {
		digit, _ := hexDigit(text[i])
		key = key<<4 | digit
	}
	return key
}

// hexDigit is c's value as a lowercase hex digit.
func hexDigit(c byte) (uint64, bool) {
	switch {
	case '0' <= c && c <= '9':
		return uint64(c - '0'), true
	case 'a' <= c && c <= 'f':
		return uint64(c-'a') + 10, true
	}
	return 0, false
}

package wsagent

import "math"

// Detector thresholds from the streaming output-degeneration contract.
const (
	degenerationWindowSize            = 8 * 1024
	degenerationWindowMask            = degenerationWindowSize - 1
	degenerationEntropyWindow         = 4 * 1024
	degenerationEntropyStride         = 512
	degenerationMaxShortPeriod        = 64
	degenerationMinRepeats            = 32
	degenerationBrokenTagMin          = 2 * 1024
	degenerationBrokenTagSpan         = 2 * 1024
	degenerationBrokenTagCount        = 8
	degenerationNoProgressMax         = 96 * 1024
	degenerationThinkingNoProgressMax = 1024 * 1024
	degenerationShortRepeatMinMatch   = 256
	degenerationEntropyMinBits        = 2.5
	degenerationLeadSize              = 64
	degenerationTagHistory            = 8
	degenerationLZIndexBits           = 11
	degenerationLZTableSize           = 1 << degenerationLZIndexBits
	degenerationLZLongMatch           = 512
	degenerationLZMediumMatch         = 256
	degenerationCollapseRatioN        = 3
	degenerationCollapseRatioD        = 5
)

const (
	degenerationSignalRepetition      = "repetition"
	degenerationSignalEntropyCollapse = "entropy_collapse"
	degenerationSignalBrokenToolTag   = "broken_tool_tag"
	degenerationSignalNoProgress      = "no_tool_progress"
)

var degenerationBrokenToolTags = [...]string{
	"</parameter>",
	"</tool_call>",
	"</tool_use>",
	"</function_call>",
	"</function_calls>",
	"</invoke>",
	"</arg_value>",
	"</arguments>",
}

// degenerationDetector is a bounded-memory, deterministic streaming detector.
// Its zero value is ready for use. Feed reports the first threshold crossing
// and latches until Reset is called.
type degenerationDetector struct {
	ring [degenerationWindowSize]byte

	// noProgressMax is segment policy, preserved by Reset. Zero keeps the text cap.
	noProgressMax int
	total         int
	tripped       bool

	// evictParser holds the ANSI parser state immediately before the retained
	// ring window. Streaming each evicted byte into it keeps the window start
	// accurate without copying a lead prefix on every byte.
	evictParser degenerationANSIParser

	repRun [degenerationMaxShortPeriod + 1]int32

	tagPos  [degenerationTagHistory]int
	tagNext int

	lzPos [degenerationLZTableSize]uint16
	lzGen [degenerationLZTableSize]uint16
	gen   uint16
}

// Feed consumes one raw text or thinking delta. It returns the first trip at
// the byte where a threshold crosses, then latches; later calls return nil.
func (d *degenerationDetector) Feed(delta string) *degenerationTrip {
	if d.tripped || len(delta) == 0 {
		return nil
	}
	for i := 0; i < len(delta); i++ {
		b := delta[i]
		idx := d.total & degenerationWindowMask
		if d.total >= degenerationWindowSize {
			d.evictParser.feed(d.ring[idx])
		}
		d.ring[idx] = b
		d.total++
		if trip := d.checkByte(b); trip != nil {
			return trip
		}
	}
	return nil
}

// Reset clears the detector for a new text/thinking segment. It keeps the
// backing arrays and generation counters so reset stays O(1) and allocation-free.
func (d *degenerationDetector) Reset() {
	d.total = 0
	d.tripped = false
	d.evictParser = degenerationANSIParser{}
	d.repRun = [degenerationMaxShortPeriod + 1]int32{}
	d.tagPos = [degenerationTagHistory]int{}
	d.tagNext = 0
}

func (d *degenerationDetector) checkByte(b byte) *degenerationTrip {
	maxPeriod := degenerationMaxShortPeriod
	if d.total-1 < maxPeriod {
		maxPeriod = d.total - 1
	}
	for p := 1; p <= maxPeriod; p++ {
		if d.ring[(d.total-1-p)&degenerationWindowMask] == b {
			d.repRun[p]++
			minMatch := (degenerationMinRepeats - 1) * p
			if p <= 4 && minMatch < degenerationShortRepeatMinMatch {
				minMatch = degenerationShortRepeatMinMatch
			}
			if int(d.repRun[p]) >= minMatch {
				if p > 4 && d.shortRepeatAlias(p) {
					continue
				}
				return d.trip(degenerationSignalRepetition)
			}
		} else {
			d.repRun[p] = 0
		}
	}

	if b == '>' {
		tagHit := false
		for _, tag := range degenerationBrokenToolTags {
			if d.hasSuffix(tag) {
				d.tagPos[d.tagNext] = d.total
				d.tagNext = (d.tagNext + 1) % len(d.tagPos)
				tagHit = true
				break
			}
		}
		if tagHit && d.total >= degenerationBrokenTagMin {
			recent := 0
			for _, pos := range d.tagPos {
				if pos > 0 && d.total-pos <= degenerationBrokenTagSpan {
					recent++
				}
			}
			if recent >= degenerationBrokenTagCount {
				return d.trip(degenerationSignalBrokenToolTag)
			}
		}
	}

	if d.total >= degenerationEntropyWindow && (d.total-degenerationEntropyWindow)%degenerationEntropyStride == 0 {
		if d.entropyCollapsed() {
			return d.trip(degenerationSignalEntropyCollapse)
		}
	}

	noProgressMax := d.noProgressMax
	if noProgressMax == 0 {
		noProgressMax = degenerationNoProgressMax
	}
	if d.total >= noProgressMax {
		return d.trip(degenerationSignalNoProgress)
	}
	return nil
}

func (d *degenerationDetector) shortRepeatAlias(p int) bool {
	candidateLength := int(d.repRun[p]) + p
	for q := 1; q <= 4; q++ {
		if int(d.repRun[q]) < degenerationShortRepeatMinMatch && int(d.repRun[q])+q >= candidateLength {
			return true
		}
	}
	return false
}

func (d *degenerationDetector) hasSuffix(s string) bool {
	if len(s) > d.total {
		return false
	}
	start := d.total - len(s)
	for i := 0; i < len(s); i++ {
		if d.ring[(start+i)&degenerationWindowMask] != s[i] {
			return false
		}
	}
	return true
}

func (d *degenerationDetector) trip(signal string) *degenerationTrip {
	d.tripped = true
	return &degenerationTrip{
		signal: signal,
		bytes:  d.total,
		sample: d.sanitizedSample(),
	}
}

func (d *degenerationDetector) entropyCollapsed() bool {
	const n = degenerationEntropyWindow
	start := d.total - n
	var hist [256]int32
	for i := 0; i < n; i++ {
		hist[d.ring[(start+i)&degenerationWindowMask]]++
	}
	entropy := 0.0
	for _, count := range hist {
		if count == 0 {
			continue
		}
		p := float64(count) / float64(n)
		entropy -= p * math.Log2(p)
	}
	if entropy < degenerationEntropyMinBits {
		return true
	}
	return d.compressionCollapsed(start, n)
}

// compressionCollapsed reports sustained collapse across the whole entropy
// window. Requiring a long match together with broad matched coverage rejects
// one duplicated chunk embedded in unrelated data.
func (d *degenerationDetector) compressionCollapsed(start, n int) bool {
	d.gen++
	if d.gen == 0 {
		d.lzGen = [degenerationLZTableSize]uint16{}
		d.gen = 1
	}
	matched := 0
	maxMatch := 0
	for i := 0; i+4 <= n; {
		slot := d.lzSlot(start + i)
		prev := -1
		if d.lzGen[slot] == d.gen {
			prev = int(d.lzPos[slot])
		}
		d.lzGen[slot] = d.gen
		d.lzPos[slot] = uint16(i)
		if prev >= 0 && prev < i && d.windowEqual(start+prev, start+i, 4) {
			length := 4
			for i+length < n && d.ring[(start+prev+length)&degenerationWindowMask] == d.ring[(start+i+length)&degenerationWindowMask] {
				length++
			}
			matched += length
			if length > maxMatch {
				maxMatch = length
			}
			for k := 1; k < length && i+k+4 <= n; k++ {
				s := d.lzSlot(start + i + k)
				d.lzGen[s] = d.gen
				d.lzPos[s] = uint16(i + k)
			}
			i += length
			continue
		}
		i++
	}
	if maxMatch < degenerationLZLongMatch {
		return false
	}
	return matched*degenerationCollapseRatioD >= n*degenerationCollapseRatioN
}

func (d *degenerationDetector) windowEqual(a, b, count int) bool {
	for i := 0; i < count; i++ {
		if d.ring[(a+i)&degenerationWindowMask] != d.ring[(b+i)&degenerationWindowMask] {
			return false
		}
	}
	return true
}

func (d *degenerationDetector) lzSlot(abs int) int {
	b0 := uint32(d.ring[abs&degenerationWindowMask])
	b1 := uint32(d.ring[(abs+1)&degenerationWindowMask])
	b2 := uint32(d.ring[(abs+2)&degenerationWindowMask])
	b3 := uint32(d.ring[(abs+3)&degenerationWindowMask])
	h := (b0 << 24) | (b1 << 16) | (b2 << 8) | b3
	return int((h * 2654435761) >> (32 - degenerationLZIndexBits))
}

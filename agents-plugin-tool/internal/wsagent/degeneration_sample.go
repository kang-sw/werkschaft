package wsagent

import (
	"unicode"
	"unicode/utf8"
)

const degenerationSampleLimit = 128

type degenerationANSIState uint8

const (
	degenerationANSINormal degenerationANSIState = iota
	degenerationANSIEsc
	degenerationANSICSI
	degenerationANSIOSC
	degenerationANSIOSCEsc
	degenerationANSIString
	degenerationANSIStringEsc
	degenerationANSIIntermediate
)

type degenerationANSIParser struct {
	state    degenerationANSIState
	utf8Need uint8
}

func (p *degenerationANSIParser) feed(b byte) {
	switch p.state {
	case degenerationANSINormal:
		if b == 0x1b {
			p.state = degenerationANSIEsc
			p.utf8Need = 0
		}
	case degenerationANSIEsc:
		p.utf8Need = 0
		switch {
		case b == '[':
			p.state = degenerationANSICSI
		case b == ']':
			p.state = degenerationANSIOSC
		case b == 'P' || b == 'X' || b == '^' || b == '_':
			p.state = degenerationANSIString
		case b >= 0x20 && b <= 0x2f:
			p.state = degenerationANSIIntermediate
		case b == 0x1b:
			p.state = degenerationANSIEsc
		default:
			p.state = degenerationANSINormal
		}
	case degenerationANSICSI:
		switch {
		case b == 0x1b:
			p.state = degenerationANSIEsc
			p.utf8Need = 0
		case b >= 0x40 && b <= 0x7e:
			p.state = degenerationANSINormal
		case b >= 0x20 && b <= 0x3f:
			// Parameter and intermediate bytes.
		default:
			p.state = degenerationANSINormal
		}
	case degenerationANSIOSC:
		p.feedString(b, true)
	case degenerationANSIOSCEsc:
		switch b {
		case '\\':
			p.state = degenerationANSINormal
			p.utf8Need = 0
		case 0x1b:
			p.state = degenerationANSIOSCEsc
		default:
			p.state = degenerationANSIOSC
		}
	case degenerationANSIString:
		p.feedString(b, false)
	case degenerationANSIStringEsc:
		switch b {
		case '\\':
			p.state = degenerationANSINormal
			p.utf8Need = 0
		case 0x1b:
			p.state = degenerationANSIStringEsc
		default:
			p.state = degenerationANSIString
		}
	case degenerationANSIIntermediate:
		switch {
		case b == 0x1b:
			p.state = degenerationANSIEsc
			p.utf8Need = 0
		case b >= 0x30 && b <= 0x7e:
			p.state = degenerationANSINormal
		case b >= 0x20 && b <= 0x2f:
			// Intermediate bytes.
		default:
			p.state = degenerationANSINormal
		}
	}
}

func (p *degenerationANSIParser) feedString(b byte, allowBEL bool) {
	// OSC/DCS payloads may carry UTF-8 text; a 0x9c continuation byte is not ST.
	if p.utf8Need > 0 {
		if b >= 0x80 && b <= 0xbf {
			p.utf8Need--
			return
		}
		p.utf8Need = 0
	}
	if b == 0x1b {
		p.utf8Need = 0
		if allowBEL {
			p.state = degenerationANSIOSCEsc
		} else {
			p.state = degenerationANSIStringEsc
		}
		return
	}
	if allowBEL && b == 0x07 {
		p.state = degenerationANSINormal
		return
	}
	if b == 0x9c {
		p.state = degenerationANSINormal
		return
	}
	switch {
	case b >= 0xc2 && b <= 0xdf:
		p.utf8Need = 1
	case b >= 0xe0 && b <= 0xef:
		p.utf8Need = 2
	case b >= 0xf0 && b <= 0xf4:
		p.utf8Need = 3
	}
}

func degenerationAppendRune(out *[degenerationSampleLimit]byte, n *int, pendingSpace *bool, raw []byte, size int) bool {
	need := size
	addSpace := false
	if *pendingSpace && *n > 0 {
		addSpace = true
		need++
	}
	if *n+need > len(out) {
		return false
	}
	if addSpace {
		out[*n] = ' '
		*n++
	}
	copy(out[*n:], raw[:size])
	*n += size
	*pendingSpace = false
	return true
}

// sanitizedSample streams the retained detector window into a bounded,
// parent-diagnostic sample. It removes ANSI sequences and controls, collapses
// whitespace, replaces invalid UTF-8, and stops at a <=128-byte UTF-8 boundary.
func (d *degenerationDetector) sanitizedSample() string {
	if d.total <= 0 {
		return ""
	}
	start := 0
	if d.total > len(d.ring) {
		start = d.total - len(d.ring)
	}
	parser := d.evictParser
	at := func(i int) byte {
		return d.ring[i&degenerationWindowMask]
	}
	if start > 0 && parser.state == degenerationANSINormal {
		for start < d.total {
			b := at(start)
			if b < 0x80 || b > 0xbf {
				break
			}
			start++
		}
	}

	var out [degenerationSampleLimit]byte
	n := 0
	pendingSpace := false
	replacement := [3]byte{0xef, 0xbf, 0xbd}
	var runeBuf [4]byte
	for i := start; i < d.total; {
		if n == len(out) {
			break
		}
		b := at(i)
		if parser.state != degenerationANSINormal || b == 0x1b {
			parser.feed(b)
			i++
			continue
		}
		if b < 0x80 {
			switch {
			case b == ' ' || b == '\t' || b == '\n' || b == '\v' || b == '\f' || b == '\r':
				if n > 0 {
					pendingSpace = true
				}
			case b < 0x20 || b == 0x7f:
				// Drop non-whitespace controls.
			default:
				runeBuf[0] = b
				if !degenerationAppendRune(&out, &n, &pendingSpace, runeBuf[:], 1) {
					return string(out[:n])
				}
			}
			i++
			continue
		}

		runeBuf[0] = b
		need := 1
		switch {
		case b >= 0xc2 && b <= 0xdf:
			need = 2
		case b >= 0xe0 && b <= 0xef:
			need = 3
		case b >= 0xf0 && b <= 0xf4:
			need = 4
		}
		avail := need
		if rem := d.total - i; rem < avail {
			avail = rem
		}
		for j := 1; j < avail; j++ {
			runeBuf[j] = at(i + j)
		}
		r, size := utf8.DecodeRune(runeBuf[:avail])
		if r == utf8.RuneError && size == 1 {
			if need > 1 && avail > 1 && avail < need {
				size = avail
			}
			if !degenerationAppendRune(&out, &n, &pendingSpace, replacement[:], len(replacement)) {
				return string(out[:n])
			}
			i += size
			continue
		}
		if unicode.IsSpace(r) {
			if n > 0 {
				pendingSpace = true
			}
		} else if unicode.IsControl(r) {
			// Drop non-whitespace controls.
		} else if !degenerationAppendRune(&out, &n, &pendingSpace, runeBuf[:], size) {
			return string(out[:n])
		}
		i += size
	}
	return string(out[:n])
}

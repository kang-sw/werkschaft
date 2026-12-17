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
	state degenerationANSIState
	count int
}

func (p *degenerationANSIParser) feed(b byte) {
	switch p.state {
	case degenerationANSINormal:
		if b == 0x1b {
			p.state = degenerationANSIEsc
			p.count = 0
		}
	case degenerationANSIEsc:
		switch {
		case b == '[':
			p.state = degenerationANSICSI
			p.count = 0
		case b == ']':
			p.state = degenerationANSIOSC
			p.count = 0
		case b == 'P' || b == 'X' || b == '^' || b == '_':
			p.state = degenerationANSIString
			p.count = 0
		case b >= 0x20 && b <= 0x2f:
			p.state = degenerationANSIIntermediate
			p.count = 0
		case b == 0x1b:
			p.state = degenerationANSIEsc
			p.count = 0
		default:
			p.state = degenerationANSINormal
		}
	case degenerationANSICSI:
		p.count++
		if b == 0x1b {
			p.state = degenerationANSIEsc
			p.count = 0
			return
		}
		if p.count > 64 || b < 0x20 || b == 0x7f {
			p.state = degenerationANSINormal
			return
		}
		if b >= 0x40 && b <= 0x7e {
			p.state = degenerationANSINormal
		}
	case degenerationANSIOSC:
		p.count++
		if b == 0x07 || b == 0x9c {
			p.state = degenerationANSINormal
			return
		}
		if b == 0x1b {
			p.state = degenerationANSIOSCEsc
			return
		}
		if p.count > 512 {
			p.state = degenerationANSINormal
		}
	case degenerationANSIOSCEsc:
		if b == '\\' {
			p.state = degenerationANSINormal
			return
		}
		if b == 0x1b {
			p.state = degenerationANSIOSCEsc
			return
		}
		p.state = degenerationANSIOSC
	case degenerationANSIString:
		p.count++
		if b == 0x9c {
			p.state = degenerationANSINormal
			return
		}
		if b == 0x1b {
			p.state = degenerationANSIStringEsc
			return
		}
		if p.count > 512 {
			p.state = degenerationANSINormal
		}
	case degenerationANSIStringEsc:
		if b == '\\' {
			p.state = degenerationANSINormal
			return
		}
		if b == 0x1b {
			p.state = degenerationANSIStringEsc
			return
		}
		p.state = degenerationANSIString
	case degenerationANSIIntermediate:
		p.count++
		if b == 0x1b {
			p.state = degenerationANSIEsc
			p.count = 0
			return
		}
		if p.count > 8 || b < 0x20 || b == 0x7f {
			p.state = degenerationANSINormal
			return
		}
		if b >= 0x30 && b <= 0x7e {
			p.state = degenerationANSINormal
		}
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
	var parser degenerationANSIParser
	if start > 0 && d.leadLen > 0 {
		lead := d.lead[len(d.lead)-d.leadLen:]
		for _, b := range lead {
			parser.feed(b)
		}
	}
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
				var one [1]byte
				one[0] = b
				if !degenerationAppendRune(&out, &n, &pendingSpace, one[:], 1) {
					return string(out[:n])
				}
			}
			i++
			continue
		}

		var tmp [4]byte
		tmp[0] = b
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
			tmp[j] = at(i + j)
		}
		r, size := utf8.DecodeRune(tmp[:avail])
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
		} else if !degenerationAppendRune(&out, &n, &pendingSpace, tmp[:], size) {
			return string(out[:n])
		}
		i += size
	}
	return string(out[:n])
}

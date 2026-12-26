package wsredact

import (
	"regexp"
	"strconv"
	"strings"
)

// ruleJWTDotted names the DoCredentials JWT rule.
const ruleJWTDotted = "jwt_dotted"

// doCredentialRules are credentialRules plus the PEM private key rule shared
// with Secrets and a JWT rule that, unlike Secrets' "jwt", needs at least one
// '.' after the eyJ head: a dot-less eyJ run is Base64 of any JSON object.
var doCredentialRules = func() []rule {
	out := append([]rule(nil), credentialRules...)
	for _, ru := range rules {
		if ru.name == "private_key_block" {
			out = append(out, ru)
		}
	}
	return append(out, rule{ruleJWTDotted, regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}(?:\.[A-Za-z0-9_-]*){1,2}`)})
}()

// DoCredentials masks credentials (Credentials) plus PEM private key blocks and
// dotted JWTs (at least one '.' after the eyJ head) with CredentialMask.
// Dot-less eyJ runs are ordinary Base64 of JSON and are left to
// ElideEncodedPayloads. Credentials and Secrets keep their existing rule sets.
func DoCredentials(s string, active ...string) string {
	if s == "" {
		return ""
	}
	return maskCredentials(maskActive(s, active), doCredentialRules)
}

const (
	// wrapRunMin is the shortest run taken for a full wrapped line; one side
	// of a line break must reach it for the block to continue.
	wrapRunMin = 60
	// wrapIndentMax bounds the spaces and tabs a line break absorbs.
	wrapIndentMax = 8
	// rawBlockMin and dataURIBlockMin are the shortest blocks elided without
	// and with a data URI header.
	rawBlockMin     = 128
	dataURIBlockMin = 32
	// fillRunMin is the 'A' or '/' streak that marks zero- or 0xFF-filled
	// binary, whose byte classes barely change.
	fillRunMin = 64
	// dataURIHeaderMax bounds "data:" through "," inclusive.
	dataURIHeaderMax = 128
	// pemDashes is a PEM marker edge: five or more dashes end a run.
	pemDashes = "-----"
)

// Byte classes of the Base64 alphabets. encNotHex marks every alphabet byte
// outside lowercase hex.
const (
	encUpper = 1 << iota
	encLower
	encDigit
	encOther
	encNotHex
	encClass = encUpper | encLower | encDigit | encOther
)

// encBytes maps each standard or URL-safe Base64 byte to its class; 0 is
// outside the alphabet ('=' is padding, not alphabet).
var encBytes = func() (t [256]uint8) {
	for c := 'A'; c <= 'Z'; c++ {
		t[c] = encUpper | encNotHex
	}
	for c := 'a'; c <= 'z'; c++ {
		t[c] = encLower
		if c > 'f' {
			t[c] |= encNotHex
		}
	}
	for c := '0'; c <= '9'; c++ {
		t[c] = encDigit
	}
	for _, c := range "+/-_" {
		t[c] = encOther | encNotHex
	}
	return t
}()

// ElideEncodedPayloads replaces large Base64 and data-URI Base64 payloads in s
// with "[omitted: N chars]" (preserving data:<mime>[;params];base64, prefixes
// and PEM certificate -----BEGIN/END----- markers). It runs in a single linear
// pass over bytes with no regexp and returns s without allocating when nothing
// matches.
func ElideEncodedPayloads(s string) string {
	var out strings.Builder // Not pre-grown: a large payload leaves few bytes.
	last := 0
	dataURI := false // i is right after a data URI header.
	for i := 0; i < len(s); {
		if next := skipNonPayload(s, i); next > i {
			i = next
			dataURI = false
			continue
		}
		b, end := scanBlock(s, i)
		if n := b.size(); dataURI && n >= dataURIBlockMin || !dataURI && b.isRawPayload() {
			var digits [20]byte
			out.WriteString(s[last:i])
			out.WriteString("[omitted: ")
			out.Write(strconv.AppendInt(digits[:0], int64(n), 10))
			out.WriteString(" chars]")
			last = end
		}
		body := dataURIBody(s, i, end)
		if body > 0 {
			i, dataURI = body, true
		} else {
			i, dataURI = end, false
		}
	}
	if last == 0 {
		return s
	}
	out.WriteString(s[last:])
	return out.String()
}

// skipNonPayload returns the index after the bytes at i that cannot start a
// run, or i when a run starts there. An escaped line break is skipped whole,
// so its letter never joins the payload after it.
func skipNonPayload(s string, i int) int {
	switch c := s[i]; {
	case c == '\\':
		for i < len(s) && s[i] == '\\' {
			i++
		}
		if i < len(s) && (s[i] == 'n' || s[i] == 'r') {
			i++
		}
	case c == '-' && strings.HasPrefix(s[i:], pemDashes):
		for i < len(s) && s[i] == '-' {
			i++
		}
	case encBytes[c] == 0:
		i++
	}
	return i
}

// encRun describes alphabet bytes read as one sequence: a single run, or all
// the runs of a block.
type encRun struct {
	alpha, pad  int   // alphabet bytes, then trailing '=' bytes
	seen        uint8 // union of the bytes' encBytes flags
	transitions int   // adjacent byte pairs of different classes
	fill        int   // longest streak of one fill byte ('A' or '/')
	first, last byte
	lead, tail  int // streak lengths of first and last at the two ends
}

func (r *encRun) size() int { return r.alpha + r.pad }

// looksEncoded reports whether the bytes look like encoded binary: mixed case
// with a class change in at least half of the adjacent pairs (identifiers and
// paths stay below), or a long fill.
func (r *encRun) looksEncoded() bool {
	const mixed = encUpper | encLower
	return r.seen&mixed == mixed && 2*r.transitions >= r.alpha-1 || r.fill >= fillRunMin
}

// isHexLine reports a line-long lowercase hex run, such as a digest in a list.
func (r *encRun) isHexLine() bool {
	return r.alpha >= wrapRunMin && r.pad == 0 && r.seen&encNotHex == 0
}

func isFill(c byte) bool { return c == 'A' || c == '/' }

// join appends next's bytes to r.
func (r *encRun) join(next *encRun) {
	r.transitions += next.transitions
	if (encBytes[r.last]^encBytes[next.first])&encClass != 0 {
		r.transitions++
	}
	r.fill = max(r.fill, next.fill)
	tail := next.tail
	if r.last == next.first {
		streak := r.tail + next.lead
		if isFill(r.last) {
			r.fill = max(r.fill, streak)
		}
		if next.lead == next.alpha {
			tail = streak
		}
		if r.lead == r.alpha {
			r.lead = streak
		}
	}
	r.tail, r.last = tail, next.last
	r.alpha += next.alpha
	r.pad = next.pad
	r.seen |= next.seen
}

// scanRun reads the maximal run of alphabet bytes at i, up to a PEM marker
// edge, with its padding. It returns the index after the run; r.alpha is 0
// when no run starts at i.
func scanRun(s string, i int) (r encRun, end int) {
	j, streak := i, 0
	var prev byte
	var prevFlags uint8
	for ; j < len(s); j++ {
		c := s[j]
		flags := encBytes[c]
		if flags == 0 {
			break
		}
		if c == prev {
			streak++
			continue
		}
		if c == '-' && strings.HasPrefix(s[j:], pemDashes) {
			break
		}
		if streak == j-i {
			r.lead = streak
		}
		if isFill(prev) {
			r.fill = max(r.fill, streak)
		}
		if (flags^prevFlags)&encClass != 0 {
			r.transitions++
		}
		r.seen |= flags
		prev, prevFlags, streak = c, flags, 1
	}
	r.alpha = j - i
	if r.alpha == 0 {
		return encRun{}, i
	}
	r.transitions-- // The first byte has no predecessor.
	if streak == r.alpha {
		r.lead = streak
	}
	if isFill(prev) {
		r.fill = max(r.fill, streak)
	}
	r.first, r.last, r.tail = s[i], prev, streak
	r.pad = padding(s[j:])
	return r, j + r.pad
}

// padding counts the one or two '=' starting s that end a Base64 run. A third
// '=' or an alphabet byte after them means they are ordinary text (key=value).
func padding(s string) int {
	n := 0
	for n < len(s) && s[n] == '=' {
		if n++; n > 2 {
			return 0
		}
	}
	if rest := s[n:]; rest != "" && encBytes[rest[0]] != 0 && !strings.HasPrefix(rest, pemDashes) {
		return 0
	}
	return n
}

// encBlock is a run continued across line wraps. As an encRun it describes
// all its runs together.
type encBlock struct {
	encRun
	wrapped bool // more than one run
	encoded bool // one line-long run looks encoded on its own
}

// isRawPayload is the test for a block with no data URI header. A wrapped
// block also needs a line that passes alone, so text lines that only look
// mixed together stay.
func (b *encBlock) isRawPayload() bool {
	return b.size() >= rawBlockMin && b.looksEncoded() && (!b.wrapped || b.encoded)
}

// scanBlock reads the block whose first run starts at i and returns the index
// after it. It looks at most one run past the block, so a scan stays linear.
func scanBlock(s string, i int) (b encBlock, end int) {
	cur, end := scanRun(s, i)
	b.encRun = cur
	b.encoded = cur.size() >= wrapRunMin && cur.looksEncoded()
	for cur.pad == 0 {
		start := skipLineBreak(s, end)
		if start < 0 {
			break
		}
		next, nextEnd := scanRun(s, start)
		if next.alpha == 0 || cur.size() < wrapRunMin && next.size() < wrapRunMin ||
			cur.isHexLine() || next.isHexLine() || dataURIBody(s, start, nextEnd) > 0 {
			break
		}
		b.join(&next)
		b.wrapped = true
		b.encoded = b.encoded || next.size() >= wrapRunMin && next.looksEncoded()
		cur, end = next, nextEnd
	}
	return b, end
}

// skipLineBreak returns the index after the line break at i and its indent, or
// -1 when none is there. A break is a real \n or \r\n, or either one escaped
// with any number of backslashes (nested JSON).
func skipLineBreak(s string, i int) int {
	if i < len(s) && s[i] == '\\' {
		i = skipEscape(s, i, 'r', i)
		i = skipEscape(s, i, 'n', -1)
	} else {
		if i < len(s) && s[i] == '\r' {
			i++
		}
		if i >= len(s) || s[i] != '\n' {
			return -1
		}
		i++
	}
	if i < 0 {
		return -1
	}
	for end := min(len(s), i+wrapIndentMax); i < end && (s[i] == ' ' || s[i] == '\t'); {
		i++
	}
	return i
}

// skipEscape returns the index after one or more backslashes and letter at i,
// or otherwise when they are not there.
func skipEscape(s string, i int, letter byte, otherwise int) int {
	j := i
	for j < len(s) && s[j] == '\\' {
		j++
	}
	if j == i || j >= len(s) || s[j] != letter {
		return otherwise
	}
	return j + 1
}

// dataURIBody returns the index after the ";base64," of a data URI header
// whose scheme run is s[start:colon], or 0 when there is no such header.
func dataURIBody(s string, start, colon int) int {
	const scheme, marker = "data", ";base64"
	if colon-start != len(scheme) || colon >= len(s) || s[colon] != ':' || !strings.EqualFold(s[start:colon], scheme) {
		return 0
	}
	for i := colon + 1; i < min(len(s), start+dataURIHeaderMax); i++ {
		switch c := s[i]; {
		case c == ',':
			if at := i - len(marker); at > colon && strings.EqualFold(s[at:i], marker) {
				return i + 1
			}
			return 0
		case c <= ' ' || c == '"' || c == '\'' || c == '<' || c == '>' || c == '\\':
			return 0
		}
	}
	return 0
}

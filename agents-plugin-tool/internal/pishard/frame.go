package pishard

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	maxLine = 16 << 20
	// A byte can expand to a six-byte Unicode escape. Leave room for
	// the child id and envelope, just as the SDK host does.
	maxEnvelope = 6*maxLine + 4096
)

type inputFrame struct {
	Child  string  `json:"vchild"`
	Stream string  `json:"stream"`
	Line   *string `json:"line,omitempty"`
}

type outputFrame struct {
	child, stream, line string
	code                int
}

func validID(id string) bool {
	return id != "" && len(id) <= 256 && utf8.ValidString(id) && !strings.ContainsAny(id, "\x00\r\n")
}

// Decode just the envelope. Reject ambiguous routing (including duplicate
// fields), missing values, extra records and newline injection. Never surface
// the offending data or parser errors, which may contain private input.
func decodeOutput(raw []byte) (outputFrame, bool) {
	var f outputFrame
	if !utf8.Valid(raw) {
		return f, false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return f, false
	}
	var hasLine, hasCode bool
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return f, false
		}
		value, err := d.Token()
		if err != nil {
			return f, false
		}
		s, isString := value.(string)
		switch key {
		case "vchild":
			if f.child != "" || !validID(s) {
				return f, false
			}
			f.child = s
		case "stream":
			if f.stream != "" || s == "" {
				return f, false
			}
			f.stream = s
		case "line":
			if hasLine || !isString || len(s) > maxLine || strings.ContainsAny(s, "\r\n") {
				return f, false
			}
			f.line, hasLine = s, true
		case "code":
			n, ok := value.(json.Number)
			if hasCode || !ok {
				return f, false
			}
			f.code, err = strconv.Atoi(n.String())
			if err != nil {
				return f, false
			}
			hasCode = true
		default:
			return f, false
		}
	}
	if t, err := d.Token(); err != nil || t != json.Delim('}') || f.child == "" || len(bytes.Trim(raw[d.InputOffset():], " \t\r\n")) != 0 {
		return f, false
	}
	switch f.stream {
	case "exit":
		return f, hasCode && !hasLine
	case "stdout", "stderr":
		return f, hasLine && !hasCode
	}
	return f, false
}

// A partial final line is a broken transport. Release large buffers after
// each frame instead of pinning the high-water mark until host retirement.
func readOutput(r *bufio.Reader) (outputFrame, bool) {
	var buf []byte
	for {
		part, err := r.ReadSlice('\n')
		if len(buf)+len(part) > maxEnvelope+1 {
			return outputFrame{}, false
		}
		if err == nil && buf == nil {
			return decodeOutput(part)
		}
		if err != nil && err != bufio.ErrBufferFull {
			return outputFrame{}, false
		}
		buf = append(buf, part...)
		if err == nil {
			return decodeOutput(buf)
		}
	}
}

var errInvalidInput = errors.New("pishard: invalid or oversized input line")

func (h *Host) readFrames(r io.Reader) {
	reader := bufio.NewReaderSize(r, 64<<10)
	for {
		frame, ok := readOutput(reader)
		if !ok || !h.route(frame) {
			h.stop(true)
			return
		}
	}
}

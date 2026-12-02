package wsholdergo

import (
	"bytes"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

var http2Prefix = regexp.MustCompile(`^(?:\d{4}/\d{2}/\d{2} \d{2}:\d{2}:\d{2}(?:\.\d+)? )?http2: `)
var http2Framer = regexp.MustCompile(`^(?:\d{4}/\d{2}/\d{2} \d{2}:\d{2}:\d{2}(?:\.\d+)? )?http2: (Framer 0x[0-9a-f]+: (?:wrote|read) [A-Z][A-Z0-9_]*)(?:[ \r\n]|$)`)
var http2Field = regexp.MustCompile(`^(stream|len|flags|ErrCode|LastStreamID|incr)=([A-Za-z0-9_|]+),?$`)

const captureStop = "ws holder: frame capture stopped at its byte cap\n"

func frameSummary(data []byte) string {
	m := http2Framer.FindSubmatchIndex(data)
	if m == nil {
		return ""
	}
	kept := []string{string(data[m[2]:m[3]])}
	for _, token := range strings.Fields(string(data[m[3]:])) {
		if token == "(conn)" {
			kept = append(kept, token)
			continue
		}
		field := http2Field.FindStringSubmatch(token)
		if field == nil {
			break
		}
		kept = append(kept, field[1]+"="+field[2])
	}
	return strings.Join(kept, " ")
}

// Type 5 capture: externally consumed, one lazily opened handle and bounded
// appends. No holder state file is touched by output without an explicit capture.
type frameCapture struct {
	mu     sync.Mutex
	config HTTP2Capture
	file   *os.File
	size   int64
	done   bool
}

func (c *frameCapture) write(text string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.done {
		return false
	}
	if c.file == nil {
		f, err := os.OpenFile(c.config.Path, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0600)
		if err != nil {
			c.done = true
			return false
		}
		c.file = f
		st, err := f.Stat()
		if err != nil {
			c.done = true
			return false
		}
		c.size = st.Size()
		if c.size >= c.config.MaxBytes {
			c.done = true
			return false
		}
		tail := make([]byte, len(captureStop))
		if c.size >= int64(len(tail)) {
			if _, err = f.ReadAt(tail, c.size-int64(len(tail))); err != nil || bytes.Equal(tail, []byte(captureStop)) {
				c.done = true
				return false
			}
		}
	}
	line := time.Now().UTC().Format("2006-01-02T15:04:05.000000Z07:00") + " " + text + "\n"
	if c.size+int64(len(line)+len(captureStop)) > c.config.MaxBytes {
		if c.size+int64(len(captureStop)) <= c.config.MaxBytes {
			_, _ = c.file.WriteString(captureStop)
			c.size += int64(len(captureStop))
		}
		c.done = true
		return false
	}
	n, err := c.file.WriteString(line)
	c.size += int64(n)
	if err != nil {
		c.done = true
		return false
	}
	return true
}
func (c *frameCapture) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.done = true
	if c.file != nil {
		_ = c.file.Close()
		c.file = nil
	}
}
func (s *Service) captureNote(id, text string) (bool, error) {
	if !utf8.ValidString(text) || text == "" {
		return false, bad("capture_note needs a text string")
	}
	s.mu.Lock()
	ch, err := s.lookupLocked(id)
	var capture *frameCapture
	if err == nil {
		capture = ch.capture
	}
	s.mu.Unlock()
	if err != nil {
		return false, err
	}
	if capture == nil {
		return false, nil
	}
	text = strings.NewReplacer("\r", " ", "\n", " ").Replace(text)
	if len(text) > 512 {
		text = text[:512]
	}
	return capture.write(text), nil
}
func auditCost(event Event) int { return ((len(event.Data)+2)/3)*4 + 96 }

func (s *Service) queueAuditLocked(c *child, event Event) bool {
	if c.attachment == nil || c.attachment.conn.closed || len(c.audit) >= 4096 || (event.Op == "audit" && c.auditBytes+auditCost(event) > 4<<20) {
		return false
	}
	event.Data = append([]byte(nil), event.Data...)
	c.audit = append(c.audit, event)
	c.auditBytes += auditCost(event)
	s.notifyChildLocked(c)
	return true
}
func (s *Service) auditLineLocked(c *child, data []byte, at int64) {
	c.index++
	if s.queueAuditLocked(c, Event{Op: "audit", Anchor: c.anchor, Index: c.index, At: at, Data: data}) {
		c.sent++
	} else {
		c.dropped++
	}
}
func (s *Service) auditFenceLocked(c *child, next, through uint64, final bool) {
	if final {
		next, through = 0, 0
	}
	event := Event{Op: "audit_fence", Anchor: c.anchor, Next: next, Through: through, Sent: c.sent, Dropped: c.dropped, Final: final, LostBefore: c.carry}
	if s.queueAuditLocked(c, event) {
		c.carry = 0
	} else {
		c.carry += c.dropped
	}
	if !final {
		c.anchor = through
	}
	c.index = 0
	c.sent = 0
	c.dropped = 0
}

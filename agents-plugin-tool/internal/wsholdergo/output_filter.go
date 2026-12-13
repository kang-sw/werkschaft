package wsholdergo

import (
	"bytes"
	"io"
	"time"
)

type outputPiece struct {
	data    []byte
	partial bool
	skip    bool
}

// Match the legacy pipe splitter: complete lines, bounded continuation pieces,
// and a complete final remainder even when EOF has no newline.
type lineSplitter struct {
	limit   int
	pending []byte
}

func (l *lineSplitter) feed(data []byte) []outputPiece {
	l.pending = append(l.pending, data...)
	var pieces []outputPiece
	for len(l.pending) > 0 {
		newline := bytes.IndexByte(l.pending, '\n')
		size, partial := 0, false
		if newline >= 0 && newline < l.limit {
			size = newline + 1
		} else if len(l.pending) >= l.limit {
			size, partial = l.limit, true
		} else {
			break
		}
		pieces = append(pieces, outputPiece{data: append([]byte(nil), l.pending[:size]...), partial: partial})
		l.pending = l.pending[size:]
	}
	return pieces
}
func (l *lineSplitter) flush() []outputPiece {
	if len(l.pending) == 0 {
		return nil
	}
	data := l.pending
	l.pending = nil
	return []outputPiece{{data: data}}
}

func (s *Service) readOutput(c *child, reader io.ReadCloser, stream string) {
	defer reader.Close()
	if c.pty {
		// Leave room for ringRecord's metadata allowance so a single read
		// cannot immediately evict itself from a small child ring.
		buffer := make([]byte, min(64<<10, max(1, int(c.ring.limit)-256)))
		for {
			n, err := reader.Read(buffer)
			if n > 0 {
				s.mu.Lock()
				s.appendOutputLocked(c, stream, buffer[:n], false)
				s.mu.Unlock()
			}
			if err != nil {
				return
			}
		}
	}
	// Bound raw pieces so base64 and metadata fit the existing frame cap.
	splitter := lineSplitter{limit: min(MaxFrameBytes/2, int(c.ring.limit))}
	if splitter.limit <= 0 {
		splitter.limit = MaxFrameBytes / 2
	}
	atStart, trace := true, false
	var head []byte
	appendPieces := func(pieces []outputPiece) {
		if stream == "stderr" && c.capture != nil {
			kept := make([]outputPiece, 0, len(pieces))
			for _, piece := range pieces {
				if atStart {
					trace = http2Prefix.Match(piece.data)
					head = nil
				}
				if trace {
					room := max(0, 4096-len(head))
					head = append(head, piece.data[:min(room, len(piece.data))]...)
					if !piece.partial {
						if summary := frameSummary(head); summary != "" {
							c.capture.write(summary)
						}
						head = nil
					}
				} else {
					kept = append(kept, piece)
				}
				atStart = !piece.partial
			}
			pieces = kept
		}
		if stream == "stdout" && c.skip != nil {
			// This reader owns logical-line order; the admitted regexp is read-only.
			for i := range pieces {
				piece := &pieces[i]
				if atStart && !piece.partial {
					if c.beforeSkipMatch != nil {
						c.beforeSkipMatch()
					}
					piece.skip = c.skip.Match(piece.data)
				}
				atStart = !piece.partial
			}
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if stream == "stdout" && c.skip != nil {
			s.appendMarkedLocked(c, pieces)
		} else {
			for _, piece := range pieces {
				s.appendOutputLocked(c, stream, piece.data, piece.partial)
			}
		}
	}
	buffer := make([]byte, 65536)
	for {
		n, err := reader.Read(buffer)
		if n > 0 {
			appendPieces(splitter.feed(buffer[:n]))
		}
		if err != nil {
			appendPieces(splitter.flush())
			if stream == "stdout" && c.skip != nil {
				s.mu.Lock()
				s.auditFenceLocked(c, 0, 0, true)
				s.mu.Unlock()
			}
			return
		}
	}
}

func (s *Service) appendMarkedLocked(c *child, pieces []outputPiece) {
	if len(pieces) == 0 {
		return
	}
	var run []outputPiece
	skipped := false
	at := s.opts.Clock.Now().UnixNano()
	for _, piece := range pieces {
		if !piece.skip {
			run = append(run, piece)
			continue
		}
		skipped = true
		s.appendKeptRunLocked(c, run)
		run = nil
		s.auditLineLocked(c, piece.data, at)
	}
	// A pulse follows this read batch and never interrupts a cut logical line.
	if skipped && c.pulse != "" && !pieces[len(pieces)-1].partial {
		now := s.opts.Clock.Now()
		if c.pulseAt.IsZero() || now.Sub(c.pulseAt) >= 5*time.Second {
			run = append(run, outputPiece{data: []byte(c.pulse + "\n")})
			c.pulseAt = now
		}
	}
	s.appendKeptRunLocked(c, run)
}
func (s *Service) appendKeptRunLocked(c *child, run []outputPiece) {
	if len(run) == 0 {
		return
	}
	first, through, tail := c.runFirst, uint64(0), uint64(0)
	for _, piece := range run {
		s.appendOutputLocked(c, "stdout", piece.data, piece.partial)
		seq := c.ring.next - 1
		if first == 0 {
			first = seq
		}
		if piece.partial {
			if tail == 0 {
				tail = seq
			}
		} else {
			through, tail = seq, 0
		}
	}
	if through != 0 {
		s.auditFenceLocked(c, first, through, false)
		first = tail
	}
	c.runFirst = first
}

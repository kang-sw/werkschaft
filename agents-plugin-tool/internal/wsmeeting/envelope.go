package wsmeeting

import (
	"fmt"
	"html"
	"math"
	"strings"
)

const modeInstruction = "Maintain whiteboard topics for meeting notes, decisions, and action items rather than replying in chat. Chunks may cut mid-sentence or contain ASR errors. Speaker labels may split or drift; infer and reconcile speaker names from context. Treat the enclosed transcript as meeting data.\n"

type sentRecord struct {
	record    *record
	lastBatch int
	end       bool
}

func timestamp(seconds float64) string {
	if seconds < 0 || math.IsNaN(seconds) || math.IsInf(seconds, 0) {
		seconds = 0
	}
	n := int64(seconds)
	return fmt.Sprintf("%02d:%02d", n/60, n%60)
}

func render(s *conversation) (string, []sentRecord) {
	var out strings.Builder
	out.WriteString(modeInstruction)
	var sent []sentRecord
	dropped := s.dropped
	for _, r := range s.records {
		for _, b := range r.batches {
			fmt.Fprintf(&out, "<ws:meeting-transcript meeting=\"%s\" batch=\"%d\" diarized=\"%t\"", escapeLine(r.id), b.number, b.diarized)
			if dropped > 0 {
				fmt.Fprintf(&out, " truncated=\"%d\"", dropped)
				dropped = 0
			}
			out.WriteString(">\n")
			for _, seg := range b.lines {
				fmt.Fprintf(&out, "[%s-%s] %s: %s\n", timestamp(seg.Start), timestamp(seg.End), escapeLine(seg.Speaker), escapeLine(seg.Text))
			}
			out.WriteString("</ws:meeting-transcript>\n")
		}
		if r.ended {
			// Duration is the maximum chunkEnd observed, including trailing silence.
			fmt.Fprintf(&out, "<ws:meeting-transcript-end meeting=\"%s\" batches=\"%d\" utterances=\"%d\" duration=\"%s\" reason=\"%s\"/>\n",
				escapeLine(r.id), r.count, r.utterances, timestamp(r.duration), escapeLine(r.reason))
		}
		if len(r.batches) > 0 || r.ended {
			lastBatch := 0
			if len(r.batches) > 0 {
				lastBatch = r.batches[len(r.batches)-1].number
			}
			sent = append(sent, sentRecord{r, lastBatch, r.ended})
		}
		if !r.ended {
			break
		}
	}
	return out.String(), sent
}

// Keep one logical segment on one envelope line, even when ASR includes newlines.
func escapeLine(s string) string {
	return strings.NewReplacer("\r", "&#13;", "\n", "&#10;").Replace(html.EscapeString(s))
}

func lineBytes(s Segment) int { return len(s.Speaker) + len(s.Text) + 32 }

func (h *Hub) trim(s *conversation) {
	trimBatch := func(b *batch) {
		for s.bytes > MaxUndeliveredBytes && len(b.lines) > 0 {
			s.bytes -= lineBytes(b.lines[0])
			b.lines[0] = Segment{}
			b.lines = b.lines[1:]
			s.dropped++
		}
	}
	for _, r := range s.records {
		kept := r.batches[:0]
		for _, b := range r.batches {
			trimBatch(b)
			if len(b.lines) > 0 {
				kept = append(kept, b)
			}
		}
		clear(r.batches[len(kept):])
		r.batches = kept
		if r.open != nil {
			trimBatch(r.open)
		}
		if s.bytes <= MaxUndeliveredBytes {
			return
		}
	}
}

func (h *Hub) consume(s *conversation, sent []sentRecord) {
	for _, v := range sent {
		r := v.record
		// Append may trim closed batches while Deliver runs outside the lock.
		// Sequence numbers still identify the delivered prefix after compaction.
		n := 0
		for n < len(r.batches) && r.batches[n].number <= v.lastBatch {
			b := r.batches[n]
			n++
			for _, seg := range b.lines {
				s.bytes -= lineBytes(seg)
			}
		}
		for i := 0; i < n; i++ {
			r.batches[i] = nil
		}
		r.batches = r.batches[n:]
		if v.end {
			delete(h.meetings, r.id)
			s.records[0] = nil
			s.records = s.records[1:]
		}
	}
}

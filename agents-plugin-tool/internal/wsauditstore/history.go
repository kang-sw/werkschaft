package wsauditstore

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sort"
)

// historyEvidence is recovery metadata, not an event/source ledger. It is
// carried by optional schema-1 header and lifecycle-index members. Only a
// matching generation in surviving RAW may authorize its use on recovery.
// Frozen ranges describe representation changes; Cut describes actual loss.
type historyEvidence struct {
	Revision   uint64          `json:"revision,omitempty"`
	Generation string          `json:"generation"`
	Legacy     []historyOrigin `json:"legacy,omitempty"`
	Frozen     []historyRange  `json:"frozen,omitempty"`
	Cut        bool            `json:"cut,omitempty"`
	Window     *uint64         `json:"window,omitempty"`
	Pending    *historyDrop    `json:"pending,omitempty"`
}

type historyRange struct {
	First uint64 `json:"first"`
	Last  uint64 `json:"last"`
}
type historyOrigin struct {
	Seq  uint64 `json:"seq"`
	Seal int64  `json:"seal"`
}

type historyDrop struct {
	Seq     uint64 `json:"seq"`
	Archive string `json:"archive,omitempty"`
}

func cloneHistory(h *historyEvidence) *historyEvidence {
	if h == nil {
		return nil
	}
	c := *h
	c.Frozen = append([]historyRange(nil), h.Frozen...)
	c.Legacy = append([]historyOrigin(nil), h.Legacy...)
	return &c // Window and Pending are immutable after publication too.
}

func historyGeneration() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func (h *historyEvidence) freeze(seq uint64) error {
	ranges := append(append([]historyRange(nil), h.Frozen...), historyRange{seq, seq})
	sort.Slice(ranges, func(i, j int) bool { return ranges[i].First < ranges[j].First })
	h.Frozen = nil
	for _, span := range ranges {
		n := len(h.Frozen) - 1
		if n >= 0 && span.First <= h.Frozen[n].Last+1 {
			h.Frozen[n].Last = max(h.Frozen[n].Last, span.Last)
		} else {
			h.Frozen = append(h.Frozen, span)
		}
	}
	// Leave the existing header budgets intact. A pathological fragmented
	// history fails closed instead of growing recovery headers without bound.
	if len(h.Frozen) > 24 {
		return errors.New("archive recovery metadata is fragmented")
	}
	return nil
}

func historyHasGap(segs []segment, h *historyEvidence) bool {
	if len(segs) == 0 {
		return false
	}
	spans := make([]historyRange, 0, len(segs))
	if h != nil {
		spans = append(spans, h.Frozen...)
	}
	for _, seg := range segs {
		spans = append(spans, historyRange{seg.seq, seg.seq})
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].First < spans[j].First })
	next := uint64(1)
	last := segs[len(segs)-1].seq
	for _, span := range spans {
		if span.First > next {
			return next <= last
		}
		if span.Last >= last {
			return false
		}
		next = max(next, span.Last+1)
	}
	return next <= last
}

func historyCovers(h *historyEvidence, seq uint64) bool {
	if h != nil {
		for _, span := range h.Frozen {
			if span.First <= seq && seq <= span.Last {
				return true
			}
		}
	}
	return false
}

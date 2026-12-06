package wsdashboard

import (
	"crypto/sha256"
	"encoding/hex"
	"hash"
	"html/template"
	"strings"
	"sync"
	"sync/atomic"
)

// lazyRegion belongs to one immutable theme render. Copies of renderedRegion
// share the memo; the HTML field stays empty until an explicit wire consumer
// asks for content. Hash-only and topic-delta reads never touch this memo.
type lazyRegion struct {
	once           sync.Once
	html           template.HTML
	pieces         *boardTopics
	serializations atomic.Uint64
}

func (r renderedRegion) content() template.HTML {
	if r.lazy == nil {
		return r.HTML
	}
	r.lazy.once.Do(func() {
		var out strings.Builder
		size := 0
		r.lazy.pieces.writePieces(func(s string) { size += len(s) })
		out.Grow(size)
		r.lazy.pieces.writePieces(func(s string) { out.WriteString(s) })
		r.lazy.html = template.HTML(out.String())
		r.lazy.serializations.Add(1)
	})
	return r.lazy.html
}

func (b *boardTopics) writePieces(write func(string)) {
	for i, key := range b.order {
		write(b.gaps[i])
		write(b.topics[key].HTML)
	}
	write(b.gaps[len(b.order)])
}

// hashBoard writes bounded chunks, avoiding a board-sized []byte conversion
// as well as the aggregate string the digest used to require.
func hashBoard(b *boardTopics) string {
	var h hash.Hash = sha256.New()
	var scratch [4096]byte
	b.writePieces(func(s string) {
		for len(s) != 0 {
			n := copy(scratch[:], s)
			_, _ = h.Write(scratch[:n])
			s = s[n:]
		}
	})
	return hex.EncodeToString(h.Sum(nil)[:8])
}

// windowBoardUnits assembles only the response window. It never asks the
// canonical region to serialize, including when every small topic stays whole.
func windowBoardUnits(board *boardTopics, start, n int) string {
	var out strings.Builder
	for i, key := range board.order {
		out.WriteString(board.gaps[i])
		topic := board.topics[key].HTML
		if i < start || i >= start+n {
			if stub, ok := topicStub(topic); ok {
				topic = stub
			}
		}
		out.WriteString(topic)
	}
	out.WriteString(board.gaps[len(board.order)])
	return out.String()
}

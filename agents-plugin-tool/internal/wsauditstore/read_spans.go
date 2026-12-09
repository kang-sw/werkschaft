package wsauditstore

import (
	"context"
	"io"
	"sort"

	"github.com/kang-sw/devenv/internal/wsaudit"
)

// recordSpan is shared by loaded View and selected RAW decoding. Nearby
// offsets share one ReadAt, bounded by 2 MiB with at most a 4 KiB gap.
func recordSpan(entries []eventIndex, start int) (end int, limit int64) {
	e := entries[start]
	end, limit = start+1, e.offset+int64(e.size)
	for end < len(entries) {
		next := entries[end]
		if next.segment != e.segment || next.offset < limit || next.offset-limit > 4096 || next.offset+int64(next.size)-e.offset > 2<<20 {
			break
		}
		limit = next.offset + int64(next.size)
		end++
	}
	return end, limit
}

func decodeRawSpans(ctx context.Context, refs []recordRef, indexes []int, rd *segmentReader, out []wsaudit.Envelope) error {
	sort.Slice(indexes, func(i, j int) bool { return refs[indexes[i]].entry.offset < refs[indexes[j]].entry.offset })
	entries := make([]eventIndex, len(indexes))
	for i, idx := range indexes {
		entries[i] = refs[idx].entry
	}
	var raw []byte
	for start := 0; start < len(entries); {
		if err := ctx.Err(); err != nil {
			return err
		}
		end, limit := recordSpan(entries, start)
		e := entries[start]
		size := int(limit - e.offset)
		if cap(raw) < size {
			raw = make([]byte, size)
		} else {
			raw = raw[:size]
		}
		n, err := readRecord(rd.file, raw, e.offset)
		if err != nil {
			return err
		}
		if n != len(raw) {
			return io.ErrUnexpectedEOF
		}
		for i := start; i < end; i++ {
			entry := entries[i]
			off := int(entry.offset - e.offset)
			ev, err := decodeRecord(raw[off : off+entry.size])
			if err != nil {
				return err
			}
			out[indexes[i]] = ev
		}
		start = end
	}
	return nil
}

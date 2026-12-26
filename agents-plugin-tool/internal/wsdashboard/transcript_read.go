package wsdashboard

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wslive"
)

// tsRec is one record of a read page with its full rendered text.
type tsRec struct {
	rec  TranscriptRecord
	pos  string // audit store position ("" for ring)
	text string
}

// TranscriptRead returns verbatim (scrubbed) records of one source: the
// record named by ID with Before/After neighbours, a cursor continuation, or
// forward pages from the oldest retained record. Text fills MaxBytes across
// records; a record cut by the budget continues in-record via next_cursor.
func (d *Daemon) TranscriptRead(ctx context.Context, req TranscriptReadRequest) (TranscriptReadResponse, error) {
	sc, err := d.transcriptScope(req.CallerReplyID, req.CallerWSKey, req.TargetReplyID)
	if err != nil {
		return TranscriptReadResponse{}, err
	}
	src := strings.ToLower(strings.TrimSpace(req.Source))
	if src != TranscriptSourceAudit && src != TranscriptSourceRing {
		return TranscriptReadResponse{}, fmt.Errorf("%w: source must be audit or ring", ErrTranscriptBadRequest)
	}
	if req.Before < 0 || req.After < 0 {
		return TranscriptReadResponse{}, fmt.Errorf("%w: before/after must be >= 0", ErrTranscriptBadRequest)
	}
	id := strings.TrimSpace(req.ID)
	before, after := min(req.Before, TranscriptContextMax), min(req.After, TranscriptContextMax)
	limit := clampTranscript(req.Limit, TranscriptReadLimitDefault, TranscriptReadLimitMax)
	budget := clampTranscript(req.MaxBytes, TranscriptReadBytesDefault, TranscriptReadBytesMax)
	fp := transcriptFingerprint(sc.fp, "read", src)
	var cur *transcriptCursor
	if strings.TrimSpace(req.Cursor) != "" {
		c, err := decodeTranscriptCursor(req.Cursor, "r", fp)
		if err != nil {
			return TranscriptReadResponse{}, err
		}
		cur = &c
	} else if id != "" && src == TranscriptSourceRing && !wslive.ValidRingName(id) {
		return TranscriptReadResponse{}, fmt.Errorf("%w: %q is not a ring entry name", ErrTranscriptBadRequest, id)
	}
	resp := TranscriptReadResponse{Records: []TranscriptRecord{}}
	if d.transcriptExpired(ctx, sc) {
		resp.HistoryEvicted = true
		return resp, nil
	}
	var pg readPage
	if src == TranscriptSourceRing {
		pg, err = d.transcriptRingPage(sc, cur, id, before, after, limit)
	} else {
		pg, err = d.transcriptAuditPage(ctx, sc, cur, id, before, after, limit)
	}
	if err != nil {
		return TranscriptReadResponse{}, err
	}
	resp.HistoryEvicted = pg.evicted
	resp.Records, resp.NextCursor, err = emitTranscriptRecords(pg, cur, fp, budget)
	return resp, err
}

// readPage is the ordered record list one read selected.
type readPage struct {
	recs    []tsRec
	window  bool   // id or windowed-cursor read: no paging past recs
	left    int    // windowed read: records remaining including recs[0]
	next    *tsRec // paging: the first record after recs (nil at end)
	evicted bool
}

// emitTranscriptRecords fills budget bytes across the page's records; the
// first record resumes at the cursor's byte offset.
func emitTranscriptRecords(pg readPage, cur *transcriptCursor, fp string, budget int) ([]TranscriptRecord, string, error) {
	out := []TranscriptRecord{}
	used := 0
	resume := func(k, off int) string {
		c := transcriptCursor{K: "r", F: fp, ID: pg.recs[k].rec.ID, P: pg.recs[k].pos, O: off}
		if pg.window {
			c.Left = pg.left - k
		}
		return encodeTranscriptCursor(c)
	}
	for k, r := range pg.recs {
		off := 0
		if k == 0 && cur != nil {
			off = cur.O
		}
		if off > len(r.text) || (off < len(r.text) && !utf8.RuneStart(r.text[off])) {
			return nil, "", ErrTranscriptBadCursor
		}
		body := r.text[off:]
		rec := r.rec
		rec.Bytes, rec.Offset = len(r.text), off
		if len(body) <= budget-used {
			rec.Text = body
			used += len(body)
			out = append(out, rec)
			continue
		}
		cut := clipUTF8(body, budget-used)
		if cut == "" {
			if used > 0 {
				return out, resume(k, off), nil
			}
			_, n := utf8.DecodeRuneInString(body)
			cut = body[:n]
		}
		rec.Text, rec.Truncated = cut, true
		out = append(out, rec)
		return out, resume(k, off+len(cut)), nil
	}
	if !pg.window && pg.next != nil {
		c := transcriptCursor{K: "r", F: fp, ID: pg.next.rec.ID, P: pg.next.pos}
		return out, encodeTranscriptCursor(c), nil
	}
	return out, "", nil
}

func (d *Daemon) transcriptRingPage(sc transcriptScope, cur *transcriptCursor, id string, before, after, limit int) (readPage, error) {
	var names []string
	if sc.ringDir != "" {
		var err error
		if names, err = wslive.RingNames(sc.ringDir); err != nil {
			return readPage{}, err
		}
	}
	// One batch read decodes the selected window: an unpinned ring lists its
	// directory and each segment once, not once per selected name.
	load := func(sel []string, match string) []tsRec {
		recs := wslive.ReadRingEntries(sc.ringDir, sel)
		out := make([]tsRec, 0, len(recs))
		for _, rec := range recs {
			out = append(out, tsRec{text: transcriptRingText(rec, sc), rec: TranscriptRecord{
				Source: TranscriptSourceRing, ID: rec.Name, Kind: rec.Kind, Timestamp: transcriptStamp(rec.At), Match: rec.Name == match,
			}})
		}
		return out
	}
	find := func(name string) (int, bool) {
		k := sort.SearchStrings(names, name)
		return k, k < len(names) && names[k] == name
	}
	switch {
	case cur != nil:
		k, ok := find(cur.ID)
		if !ok {
			return readPage{}, ErrTranscriptBadCursor
		}
		if cur.Left > 0 {
			end := min(len(names), k+cur.Left)
			recs := load(names[k:end], "")
			return readPage{recs: recs, window: true, left: len(recs)}, nil
		}
		return ringPaging(names, k, limit, load), nil
	case id != "":
		k, ok := find(id)
		if !ok {
			return readPage{evicted: true}, nil
		}
		lo, hi := max(0, k-before), min(len(names), k+after+1)
		recs := load(names[lo:hi], id)
		return readPage{recs: recs, window: true, left: len(recs)}, nil
	default:
		return ringPaging(names, 0, limit, load), nil
	}
}

func ringPaging(names []string, k, limit int, load func([]string, string) []tsRec) readPage {
	end := min(len(names), k+limit)
	pg := readPage{recs: load(names[k:end], "")}
	if end < len(names) {
		next := tsRec{rec: TranscriptRecord{ID: names[end]}}
		pg.next = &next
	}
	return pg
}

func (d *Daemon) transcriptAuditPage(ctx context.Context, sc transcriptScope, cur *transcriptCursor, id string, before, after, limit int) (readPage, error) {
	if sc.audit == nil {
		if id != "" {
			return readPage{evicted: true}, nil
		}
		return readPage{}, nil
	}
	toRec := func(r auditRef, match bool) tsRec {
		ev := &r.ev
		return tsRec{pos: r.pos, text: transcriptAuditText(r.ev, sc), rec: TranscriptRecord{
			Source: TranscriptSourceAudit, ID: r.id(), Kind: string(ev.Kind), Timestamp: transcriptStamp(ev.At),
			CallID: sc.scrub(ev.CallID), Tool: sc.scrub(transcriptTool(ev)), Match: match,
		}}
	}
	// following reads up to n records after r, oldest first.
	following := func(r auditRef, n int) ([]auditRef, error) {
		if n <= 0 {
			return nil, nil
		}
		p, found, err := readAuditCursor(ctx, sc.audit, sc.id, transcriptAuditQuery(n), r.id(), r.pos, true)
		if err != nil {
			return nil, transcriptAuditErr(err)
		}
		if !found {
			return nil, ErrTranscriptBadCursor
		}
		return pageRefs(p), nil
	}
	paging := func(first auditRef) (readPage, error) {
		rest, err := following(first, limit)
		if err != nil {
			return readPage{}, err
		}
		pg := readPage{recs: []tsRec{toRec(first, false)}}
		for i, r := range rest {
			if len(pg.recs) == limit {
				next := toRec(rest[i], false)
				next.text = ""
				pg.next = &next
				break
			}
			pg.recs = append(pg.recs, toRec(r, false))
		}
		return pg, nil
	}
	switch {
	case cur != nil:
		q := transcriptAuditQuery(0)
		q.EventID, q.EventPosition = cur.ID, cur.P
		p, err := readWholeHistory(ctx, sc.audit, sc.id, q)
		if err == nil && len(p.Events) == 0 && cur.P != "" {
			q.EventPosition = ""
			p, err = readWholeHistory(ctx, sc.audit, sc.id, q)
		}
		if err != nil {
			return readPage{}, transcriptAuditErr(err)
		}
		refs := pageRefs(p)
		if len(refs) == 0 {
			return readPage{}, ErrTranscriptBadCursor
		}
		first := refs[len(refs)-1]
		if cur.Left > 0 {
			rest, err := following(first, cur.Left-1)
			if err != nil {
				return readPage{}, err
			}
			pg := readPage{recs: []tsRec{toRec(first, false)}, window: true, left: cur.Left}
			for _, r := range rest {
				pg.recs = append(pg.recs, toRec(r, false))
			}
			return pg, nil
		}
		return paging(first)
	case id != "":
		ref, found, err := auditFind(ctx, sc.audit, sc.id, id)
		if err != nil {
			return readPage{}, transcriptAuditErr(err)
		}
		if !found {
			return readPage{evicted: true}, nil
		}
		var pg readPage
		pg.window = true
		if before > 0 {
			p, found, err := readAuditCursor(ctx, sc.audit, sc.id, transcriptAuditQuery(before), ref.id(), ref.pos, false)
			if err != nil {
				return readPage{}, transcriptAuditErr(err)
			}
			if found {
				for _, r := range pageRefs(p) {
					pg.recs = append(pg.recs, toRec(r, false))
				}
			}
		}
		pg.recs = append(pg.recs, toRec(ref, true))
		rest, err := following(ref, after)
		if err != nil {
			return readPage{}, err
		}
		for _, r := range rest {
			pg.recs = append(pg.recs, toRec(r, false))
		}
		pg.left = len(pg.recs)
		return pg, nil
	default:
		oldest, found, cut, err := auditOldest(ctx, sc.audit, sc.id, transcriptAuditQuery(1))
		if err != nil {
			return readPage{}, transcriptAuditErr(err)
		}
		if !found {
			return readPage{evicted: cut}, nil
		}
		pg, err := paging(oldest)
		pg.evicted = cut
		return pg, err
	}
}

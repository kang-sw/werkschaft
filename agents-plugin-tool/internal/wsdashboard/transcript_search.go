package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wsconvidx"
	"github.com/kang-sw/devenv/internal/wslive"
)

// tsCand is one candidate hit of the merged stream.
type tsCand struct {
	hit  TranscriptHit
	at   time.Time
	ring bool
	ref  auditRef
}

type auditScanResult struct {
	hits             []tsCand
	last             *auditRef // last fully examined event (exclusive resume point)
	end, capped, cut bool
}

func transcriptSources(src []string) (audit, ring bool, err error) {
	if len(src) == 0 {
		return true, true, nil
	}
	for _, s := range src {
		switch strings.ToLower(strings.TrimSpace(s)) {
		case TranscriptSourceAudit:
			audit = true
		case TranscriptSourceRing:
			ring = true
		default:
			return false, false, fmt.Errorf("%w: unknown source %q (expected audit or ring)", ErrTranscriptBadRequest, s)
		}
	}
	return audit, ring, nil
}

func clampTranscript(v, def, maxV int) int {
	if v <= 0 {
		return def
	}
	return min(v, maxV)
}

// TranscriptSearch merges ring hits (wsconvidx keyset range over the target's
// index, FTS when a query is given) with audit hits (bounded ReadPage scan,
// auditSearchBudget body bytes per request) in one time-ordered stream.
func (d *Daemon) TranscriptSearch(ctx context.Context, req TranscriptSearchRequest) (TranscriptSearchResponse, error) {
	sc, err := d.transcriptScope(req.CallerReplyID, req.CallerWSKey, req.TargetReplyID)
	if err != nil {
		return TranscriptSearchResponse{}, err
	}
	order := strings.ToLower(strings.TrimSpace(req.Order))
	if order == "" {
		order = "newest"
	}
	if order != "newest" && order != "oldest" {
		return TranscriptSearchResponse{}, fmt.Errorf("%w: invalid order %q (expected newest or oldest)", ErrTranscriptBadRequest, req.Order)
	}
	newest := order == "newest"
	if req.SinceMs < 0 || req.UntilMs < 0 || (req.UntilMs > 0 && req.SinceMs > req.UntilMs) {
		return TranscriptSearchResponse{}, fmt.Errorf("%w: invalid since/until range", ErrTranscriptBadRequest)
	}
	wantAudit, wantRing, err := transcriptSources(req.Sources)
	if err != nil {
		return TranscriptSearchResponse{}, err
	}
	limit := clampTranscript(req.Limit, TranscriptSearchLimitDefault, TranscriptSearchLimitMax)
	budget := clampTranscript(req.MaxBytes, TranscriptSearchBytesDefault, TranscriptSearchBytesMax)
	query := strings.TrimSpace(req.Query)
	var kinds []string
	for _, k := range req.Kinds {
		if k = strings.TrimSpace(k); k != "" && !slices.Contains(kinds, k) {
			kinds = append(kinds, k)
		}
	}
	slices.Sort(kinds)
	fp := transcriptFingerprint(sc.fp, "search", query, strconv.FormatBool(wantAudit), strconv.FormatBool(wantRing),
		strings.Join(kinds, ","), strconv.FormatInt(req.SinceMs, 10), strconv.FormatInt(req.UntilMs, 10), order)
	var cur transcriptCursor
	resumed := strings.TrimSpace(req.Cursor) != ""
	if resumed {
		if cur, err = decodeTranscriptCursor(req.Cursor, "s", fp); err != nil {
			return TranscriptSearchResponse{}, err
		}
	}
	resp := TranscriptSearchResponse{Hits: []TranscriptHit{}}
	if d.transcriptExpired(ctx, sc) {
		resp.HistoryEvicted = true
		return resp, nil
	}
	terms := transcriptTerms(query)

	// Ring side.
	var ring []tsCand
	ringEnd := true
	if wantRing && !cur.RD {
		if d.transcriptRingIndexed(ctx, sc) {
			resp.Indexing = "partial"
		}
		if d.convIdx != nil {
			p := wsconvidx.RangeParams{SessionID: sc.id, Query: query, Kinds: kinds, ExcludeKinds: sc.ringExcl,
				SinceMs: req.SinceMs, UntilMs: req.UntilMs, Ascending: !newest, Limit: limit + 1}
			if newest {
				p.BeforeID = cur.RL
			} else {
				p.AfterID = cur.RL
			}
			if cur.RL != "" && !wslive.ValidRingName(cur.RL) {
				return TranscriptSearchResponse{}, ErrTranscriptBadCursor
			}
			hits, err := d.convIdx.SearchRange(ctx, p)
			if err != nil {
				return TranscriptSearchResponse{}, err
			}
			if len(hits) > limit {
				hits, ringEnd = hits[:limit], false
			}
			for _, h := range hits {
				at := ringEntryTime(h.EntryID, h.TS)
				ring = append(ring, tsCand{ring: true, at: at, hit: TranscriptHit{
					Source: TranscriptSourceRing, ID: h.EntryID, Kind: h.Kind, Timestamp: transcriptStamp(at),
					Snippet: transcriptSnippet(sc.scrub(h.Text), terms),
				}})
			}
		}
	}

	// Audit side.
	as := auditScanResult{end: true}
	auditSkipped := !wantAudit || cur.AD || sc.audit == nil
	base := transcriptAuditQuery(transcriptAuditPage)
	for _, k := range kinds {
		if kk := wsaudit.Kind(k); kk.Valid() {
			base.Kinds = append(base.Kinds, kk)
		}
	}
	if len(kinds) > 0 && len(base.Kinds) == 0 {
		auditSkipped = true
	}
	if req.SinceMs > 0 {
		t := time.UnixMilli(req.SinceMs).UTC()
		base.Since = &t
	}
	if req.UntilMs > 0 {
		t := time.UnixMilli(req.UntilMs + 1).UTC() // inclusive ms bound, matching the ring
		base.Until = &t
	}
	if !auditSkipped {
		if as, err = d.transcriptAuditScan(ctx, sc, base, cur.AI, cur.AP, newest, terms, limit); err != nil {
			return TranscriptSearchResponse{}, err
		}
	}

	// Merge: audit capped mid-history blocks ring hits beyond its last
	// examined event, since unscanned audit events may precede them.
	before := func(a, b *tsCand) bool {
		if a.at.Equal(b.at) {
			return !a.ring && b.ring
		}
		if newest {
			return a.at.After(b.at)
		}
		return a.at.Before(b.at)
	}
	blocked := func(c *tsCand) bool {
		if !as.capped || as.end || as.last == nil {
			return false
		}
		bound := as.last.ev.At
		if newest {
			return c.at.Before(bound)
		}
		return c.at.After(bound)
	}
	var out []tsCand
	i, j, used := 0, 0, 0
	var lastRing string
	var lastAudit *auditRef
	for len(out) < limit {
		ai, rj := i < len(as.hits), j < len(ring) && !blocked(&ring[j])
		var pick *tsCand
		switch {
		case ai && rj:
			if before(&ring[j], &as.hits[i]) {
				pick = &ring[j]
			} else {
				pick = &as.hits[i]
			}
		case ai:
			pick = &as.hits[i]
		case rj:
			pick = &ring[j]
		}
		if pick == nil {
			break
		}
		if len(out) > 0 && used+len(pick.hit.Snippet) > budget {
			break
		}
		used += len(pick.hit.Snippet)
		out = append(out, *pick)
		if pick.ring {
			lastRing = pick.hit.ID
			j++
		} else {
			ref := pick.ref
			lastAudit = &ref
			i++
		}
	}

	next := transcriptCursor{K: "s", F: fp}
	next.RD = cur.RD || !wantRing || d.convIdx == nil || (j == len(ring) && ringEnd)
	next.RL = cur.RL
	if lastRing != "" {
		next.RL = lastRing
	}
	next.AD = auditSkipped || (i == len(as.hits) && as.end)
	next.AI, next.AP = cur.AI, cur.AP
	switch {
	case next.AD:
		next.AI, next.AP = "", ""
	case i == len(as.hits) && as.last != nil:
		next.AI, next.AP = as.last.id(), as.last.pos
	case lastAudit != nil:
		next.AI, next.AP = lastAudit.id(), lastAudit.pos
	}
	if !(next.RD && next.AD) {
		resp.NextCursor = encodeTranscriptCursor(next)
	}
	resp.ScanCapped = as.capped
	if as.cut && ((newest && as.end) || (!newest && !resumed)) {
		resp.HistoryEvicted = true
	}
	if len(out) > 0 {
		cuts := d.transcriptCuts(ctx, sc)
		for _, c := range out {
			c.hit.CompactionEpoch, c.hit.CutID = cutAt(cuts, c.at)
			resp.Hits = append(resp.Hits, c.hit)
		}
	}
	return resp, nil
}

// transcriptAuditScan walks the target's audit history in order from an
// exclusive cursor, collecting at most limit hits and examining at most
// auditSearchBudget body bytes (checked before each event, so every request
// examines at least one event and always progresses).
func (d *Daemon) transcriptAuditScan(ctx context.Context, sc transcriptScope, base wsauditstore.EventReadQuery, fromID, fromPos string, newest bool, terms []string, limit int) (auditScanResult, error) {
	var res auditScanResult
	scanned := 0
	posID, posPos := fromID, fromPos
	started := fromID != ""
	var pending []auditRef
	pageEnd := false
	for {
		if len(pending) == 0 {
			if pageEnd {
				res.end = true
				return res, nil
			}
			var p wsauditstore.EventPage
			var err error
			switch {
			case started:
				var found bool
				p, found, err = readAuditCursor(ctx, sc.audit, sc.id, base, posID, posPos, !newest)
				if err == nil && !found {
					return res, ErrTranscriptBadCursor
				}
			case newest:
				p, err = readWholeHistory(ctx, sc.audit, sc.id, base)
			default:
				oldest, found, cut, oerr := auditOldest(ctx, sc.audit, sc.id, base)
				if oerr != nil {
					return res, transcriptAuditErr(oerr)
				}
				res.cut = res.cut || cut
				if !found {
					res.end = true
					return res, nil
				}
				p.Events = []wsaudit.Envelope{oldest.ev}
				p.Origins = []wsauditstore.EventOrigin{{Position: oldest.pos}}
			}
			if err != nil {
				return res, transcriptAuditErr(err)
			}
			started = true
			res.cut = res.cut || p.Cut
			pending = pageRefs(p)
			if newest {
				slices.Reverse(pending)
			}
			// Descending End proves no older match. An ascending page's End
			// speaks about the older side too, so forward scans run until an
			// empty page instead (the synthetic oldest page never claims End).
			pageEnd = newest && p.End
			if len(pending) == 0 {
				res.end = true
				return res, nil
			}
		}
		ref := pending[0]
		pending = pending[1:]
		if scanned >= auditSearchBudget {
			res.capped = true
			return res, nil
		}
		scanned += len(ref.ev.In) + len(ref.ev.Out)
		if snippet, ok := transcriptAuditMatch(&ref.ev, sc, terms); ok {
			ev := &ref.ev
			res.hits = append(res.hits, tsCand{at: ev.At, ref: ref, hit: TranscriptHit{
				Source: TranscriptSourceAudit, ID: auditEventID(ev), Kind: string(ev.Kind), Timestamp: transcriptStamp(ev.At),
				Snippet: snippet, CallID: sc.scrub(ev.CallID), Tool: sc.scrub(transcriptTool(ev)),
			}})
		}
		r := ref
		res.last = &r
		// Every retained event has an address (an ID or its store sequence),
		// so the exclusive cursor always advances past what was examined.
		posID, posPos = ref.id(), ref.pos
		if len(res.hits) == limit {
			res.end = len(pending) == 0 && pageEnd
			return res, nil
		}
	}
}

func transcriptAuditErr(err error) error {
	if errors.Is(err, errStaleCursor) {
		return ErrTranscriptBadCursor
	}
	return auditReadError(err)
}

// transcriptCutMark is one compaction cut of the target's history.
type transcriptCutMark struct {
	at time.Time
	id string
}

// transcriptCuts lists the target's compaction cuts oldest first. Audit
// KindCompaction envelopes are authoritative; ring compact markers (the same
// rotations, written moments apart) only fill in cuts older than the oldest
// retained audit cut (minus a skew allowance), so no rotation counts twice.
func (d *Daemon) transcriptCuts(ctx context.Context, sc transcriptScope) []transcriptCutMark {
	var auditCuts, ringCuts []transcriptCutMark
	if sc.audit != nil {
		q := transcriptAuditQuery(1024)
		q.Kinds = []wsaudit.Kind{wsaudit.KindCompaction}
		if p, err := readWholeHistory(ctx, sc.audit, sc.id, q); err == nil {
			for _, ev := range p.Events {
				auditCuts = append(auditCuts, transcriptCutMark{at: ev.At, id: auditEventID(&ev)})
			}
		}
	}
	if d.convIdx != nil {
		hits, err := d.convIdx.SearchRange(ctx, wsconvidx.RangeParams{SessionID: sc.id, Kinds: []string{wslive.RingCompact}, Ascending: true, Limit: wsconvidx.MaxRangeLimit})
		if err == nil {
			for _, h := range hits {
				ringCuts = append(ringCuts, transcriptCutMark{at: ringEntryTime(h.EntryID, h.TS), id: h.EntryID})
			}
		}
	}
	if len(auditCuts) == 0 {
		return ringCuts
	}
	floor := auditCuts[0].at.Add(-transcriptCutSkew)
	var out []transcriptCutMark
	for _, c := range ringCuts {
		if c.at.Before(floor) {
			out = append(out, c)
		}
	}
	out = append(out, auditCuts...)
	sort.SliceStable(out, func(a, b int) bool { return out[a].at.Before(out[b].at) })
	return out
}

// ringEntryTime is a ring entry's nanosecond stamp from its name (the index
// keeps only milliseconds), so ring and audit order exactly when merged.
func ringEntryTime(name string, ms int64) time.Time {
	stamp, _, _ := strings.Cut(name, "-")
	if at, err := time.Parse("20060102T150405.000000000Z", stamp); err == nil {
		return at.UTC()
	}
	return time.UnixMilli(ms).UTC()
}

// transcriptCutSkew bounds the gap between a rotation's audit compaction
// envelope and its ring compact marker.
const transcriptCutSkew = 2 * time.Minute

// cutAt is the number of cuts strictly before at and the nearest one's ID.
func cutAt(cuts []transcriptCutMark, at time.Time) (int, string) {
	n := sort.Search(len(cuts), func(i int) bool { return !cuts[i].at.Before(at) })
	if n == 0 {
		return 0, ""
	}
	return n, cuts[n-1].id
}

// transcriptTerms are the query's ASCII-folded literal terms (FTS operator
// words and quoting dropped) used for audit matching and snippet centring.
func transcriptTerms(q string) []string {
	var out []string
	for _, f := range strings.Fields(q) {
		if f == "AND" || f == "OR" || f == "NOT" {
			continue
		}
		f = strings.Trim(f, `"*()`)
		if f != "" {
			out = append(out, asciiLower(f))
		}
	}
	return out
}

// asciiLower folds only ASCII letters, keeping byte offsets aligned with s.
func asciiLower(s string) string {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c >= 'A' && c <= 'Z' {
			b := []byte(s)
			for k := i; k < len(b); k++ {
				if b[k] >= 'A' && b[k] <= 'Z' {
					b[k] += 'a' - 'A'
				}
			}
			return string(b)
		}
	}
	return s
}

// transcriptAuditMatch reports whether every term occurs in the event's In
// or Out body (ASCII case-insensitive) and returns a snippet centred on the
// first occurrence; with no terms every event matches with a head snippet.
// Full bodies are scrubbed before excerpting so secrets straddling the cut
// cannot leak a prefix or suffix.
func transcriptAuditMatch(ev *wsaudit.Envelope, sc transcriptScope, terms []string) (string, bool) {
	if len(terms) == 0 {
		body := ev.In
		if strings.TrimSpace(body) == "" {
			body = ev.Out
		}
		return transcriptSnippet(sc.scrub(body), nil), true
	}
	in, out := asciiLower(ev.In), asciiLower(ev.Out)
	for _, t := range terms {
		if !strings.Contains(in, t) && !strings.Contains(out, t) {
			return "", false
		}
	}
	if strings.Contains(in, terms[0]) {
		scrubbed := sc.scrub(ev.In)
		if strings.Contains(asciiLower(scrubbed), terms[0]) || !strings.Contains(out, terms[0]) {
			return transcriptSnippet(scrubbed, terms), true
		}
	}
	return transcriptSnippet(sc.scrub(ev.Out), terms), true
}

// transcriptSnippet is the line holding the earliest term occurrence, cut to
// TranscriptSnippetMax around the match; the body head when no term occurs.
func transcriptSnippet(body string, terms []string) string {
	lower := asciiLower(body)
	at, n := -1, 0
	for _, t := range terms {
		if i := strings.Index(lower, t); i >= 0 && (at < 0 || i < at) {
			at, n = i, len(t)
		}
	}
	if at < 0 {
		line, _, _ := strings.Cut(strings.TrimLeft(body, "\n"), "\n")
		return clipUTF8(line, TranscriptSnippetMax)
	}
	start := strings.LastIndexByte(body[:at], '\n') + 1
	end := len(body)
	if k := strings.IndexByte(body[at:], '\n'); k >= 0 {
		end = at + k
	}
	s, _ := excerpt(body[start:end], at-start, at-start+n)
	return s
}

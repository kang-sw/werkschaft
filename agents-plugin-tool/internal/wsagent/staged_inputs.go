package wsagent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"

	"github.com/kang-sw/devenv/internal/wsinbox"
)

// Staged board actions take effect only once the text of their inbox entry is
// delivered. Every store that still owns such a text keeps the entry's ID in
// memory (stagedIDs), and Record.StagedInputs carries those IDs over a restart.
// The links are independent of the board sidecar and of dashboard delivery
// evidence (inboxIDs).

// The size of the texts a record stores bounds its stamp, so a corrupt one is
// refused before it is parsed and no count cuts a real link.
const (
	// stagedSpareBytes is allowed on top, for links without a text of their
	// own: an older writer keeps the links of inputs it took, and a board
	// executor's turn stores a short notice instead of its prompt.
	stagedSpareBytes = 384 << 10
	// stagedOwnerBytes holds one input's first ID with its position,
	// fingerprint, owner ID and indentation.
	stagedOwnerBytes = 384
	// stagedTextBytes holds one more ID with its indentation. Each entry put
	// its own request line into the text, so a text has more bytes than IDs.
	stagedTextBytes = 64
)

// stagedIDList holds links behind a pointer, nil for none, so the durable
// journal types stay comparable. It is immutable once published.
type stagedIDList struct{ ids []string }

func newStagedIDList(ids []string) *stagedIDList {
	if len(ids) == 0 {
		return nil
	}
	return &stagedIDList{ids: slices.Clone(ids)}
}

func (l *stagedIDList) list() []string {
	if l == nil {
		return nil
	}
	return l.ids
}

// stagedReport links one Record.Reports element to the staged entries whose
// text it holds. Text and position must both still match.
type stagedReport struct {
	At   int
	Text string
	IDs  []string
}

// stagedInputStamp is the wire form of Record.StagedInputs. Each owner has its
// own fingerprint, so an older writer that changes one keeps the others.
type stagedInputStamp struct {
	Turn    *stagedOwner           `json:"turn,omitempty"`
	Steers  map[string]stagedOwner `json:"steers,omitempty"`
	Steered *stagedList            `json:"steered,omitempty"`
	Queue   *stagedList            `json:"queue,omitempty"`
	Reports *stagedList            `json:"reports,omitempty"`
}

// stagedOwner covers an input with a unique durable ID.
type stagedOwner struct {
	IDs         []string `json:"ids"`
	Fingerprint string   `json:"fingerprint"`
}

// stagedList covers inputs known only by position.
type stagedList struct {
	Links       []stagedLink `json:"links"`
	Fingerprint string       `json:"fingerprint"`
}

type stagedLink struct {
	At int `json:"at"`
	// Input is the one-based index into a steer's nested Queued, and zero
	// for the element itself.
	Input int      `json:"input,omitempty"`
	IDs   []string `json:"ids"`
}

// stagedRecordIDs lists the entries among recs that carry staged actions.
func stagedRecordIDs(recs []wsinbox.Record) []string {
	var ids []string
	for _, rec := range recs {
		if len(rec.Entry.StagedActions) > 0 {
			ids = append(ids, rec.ID())
		}
	}
	return ids
}

func queuedStagedIDs(inputs []QueuedInput) []string {
	var ids []string
	for _, in := range inputs {
		ids = append(ids, in.stagedIDs...)
	}
	return ids
}

// allStagedIDs includes the inputs a lead steer keeps for its requeue.
func (s steeredReport) allStagedIDs() []string {
	return slices.Concat(s.stagedIDs, queuedStagedIDs(s.Queued))
}

// stagedPart picks the element that carries a split text's links: the first
// one that is not an exec notice.
func stagedPart(parts []livePart) int {
	return max(0, slices.IndexFunc(parts, func(p livePart) bool { return !p.Exec }))
}

// reportBatch collects texts with their links for one appendReportBatch.
type reportBatch struct {
	parts []string
	links []stagedReport // At counts from the start of parts
}

// add takes the parts of one text, whose staged entries are ids.
func (b *reportBatch) add(parts, ids []string) {
	at := len(b.parts)
	b.parts = append(b.parts, parts...)
	b.link(at, ids)
}

// link gives ids to the text that starts at part at and ends the batch.
func (b *reportBatch) link(at int, ids []string) {
	if at == len(b.parts) || len(ids) == 0 {
		return
	}
	at += stagedPart(reportParts(b.parts[at:]))
	b.links = append(b.links, stagedReport{At: at, Text: b.parts[at], IDs: slices.Clone(ids)})
}

// appendReports adds one text; use a reportBatch for several.
func (rec *Record) appendReports(parts, ids []string) {
	b := reportBatch{parts: parts}
	b.link(0, ids)
	rec.appendReportBatch(b)
}

// appendReportBatch is the only way to add linked texts to Reports. It also
// drops links whose element is gone, so clearing Reports elsewhere cannot hand
// an old link to a new report with the same text. It never writes to a slice
// another Record copy can see.
func (rec *Record) appendReportBatch(b reportBatch) {
	if len(b.parts) == 0 {
		return
	}
	var links []stagedReport
	if n := len(rec.stagedReports) + len(b.links); n > 0 {
		links = make([]stagedReport, 0, n)
	}
	for _, s := range rec.stagedReports {
		if rec.linksReport(s) {
			links = append(links, s)
		}
	}
	for _, s := range b.links {
		s.At += len(rec.Reports)
		links = append(links, s)
	}
	rec.Reports = slices.Concat(rec.Reports, b.parts)
	rec.stagedReports = links
}

// takeReports clears Reports with their links and returns the staged IDs.
func (rec *Record) takeReports() []string {
	ids := rec.reportStagedIDs()
	rec.Reports, rec.stagedReports = nil, nil
	return ids
}

func (rec *Record) linksReport(s stagedReport) bool {
	return s.At >= 0 && s.At < len(rec.Reports) && rec.Reports[s.At] == s.Text
}

// reportStagedIDs ignores links whose element is gone.
func (rec *Record) reportStagedIDs() []string {
	var ids []string
	for _, s := range rec.stagedReports {
		if rec.linksReport(s) {
			ids = append(ids, s.IDs...)
		}
	}
	return ids
}

// consumedStagedIDs lists the links a prompt takes off the queue when it
// leaves rest behind.
func consumedStagedIDs(queue, rest []QueuedInput) []string {
	ids := queuedStagedIDs(queue)
	if len(ids) == 0 {
		return nil
	}
	return withoutStagedIDs(ids, queuedStagedIDs(rest))
}

// withoutStagedIDs removes drop from ids in place.
func withoutStagedIDs(ids, drop []string) []string {
	if len(ids) == 0 || len(drop) == 0 {
		return ids
	}
	set := stagedIDSet(drop)
	return slices.DeleteFunc(ids, func(id string) bool { return set[id] })
}

// undeliveredStagedIDs lists, without repeats, every staged entry whose text a
// store of this record still holds: the admitted turn first, then its steers,
// the queue and the reports. The admitted turn counts until it settles, even
// after its process took the prompt.
func (rec *Record) undeliveredStagedIDs() []string {
	var ids []string
	if rec.DurableTurn != nil {
		ids = append(ids, rec.DurableTurn.stagedIDs.list()...)
	}
	for _, s := range rec.DurableSteers {
		ids = append(ids, s.stagedIDs.list()...)
	}
	for _, s := range rec.Steered {
		ids = append(ids, s.allStagedIDs()...)
	}
	ids = append(ids, queuedStagedIDs(rec.Queued)...)
	ids = append(ids, rec.reportStagedIDs()...)
	if len(ids) < 2 {
		return ids
	}
	seen := make(map[string]bool, len(ids))
	return slices.DeleteFunc(ids, func(id string) bool {
		again := seen[id]
		seen[id] = true
		return again
	})
}

// stagedFingerprint binds links to their lead, store and complete wire content.
func (rec *Record) stagedFingerprint(kind string, content, links any) string {
	raw, err := json.Marshal(struct {
		Lead, Kind     string
		Content, Links any
	}{rec.ReplyID, kind, content, links})
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// stagedListFingerprint also binds the turn and drain counters. An older writer
// that took an input and stored the same text again has moved at least one.
func (rec *Record) stagedListFingerprint(kind string, content any, links []stagedLink) string {
	return rec.stagedFingerprint(kind, []any{
		rec.TurnStartSeq, rec.TurnStartedAt, rec.LastTurnStartedAt, rec.Drained, rec.TurnMark, content,
	}, links)
}

func (rec *Record) stagedTurnFingerprint(ids []string) string {
	return rec.stagedFingerprint("turn", rec.DurableTurn, ids)
}

func (rec *Record) stagedSteerFingerprint(s durableSteer, ids []string) string {
	return rec.stagedFingerprint("steer", s, ids)
}

// stagedInputLimit is the largest stamp the stored inputs can account for.
func (rec *Record) stagedInputLimit() int {
	limit := stagedSpareBytes
	add := func(text string) { limit += stagedOwnerBytes + stagedTextBytes*len(text) }
	if rec.DurableTurn != nil {
		add(rec.DurableTurn.Text)
	}
	for _, s := range rec.DurableSteers {
		add(s.Text)
	}
	for _, s := range rec.Steered {
		add(s.Text)
		for _, in := range s.Queued {
			add(in.Text)
		}
	}
	for _, in := range rec.Queued {
		add(in.Text)
	}
	for _, text := range rec.Reports {
		add(text)
	}
	return limit
}

// uniqueStagedIDs returns the well-formed IDs of one input without repeats, or
// nil for none.
func uniqueStagedIDs(ids []string) []string {
	if len(ids) == 0 {
		return nil
	}
	var out []string
	var seen map[string]bool // most inputs hold one ID and need none
	if len(ids) > 1 {
		seen = make(map[string]bool, len(ids))
	}
	for _, id := range ids {
		if _, ok := wsinbox.NameForID(id); ok && !seen[id] {
			out = append(out, id)
			if seen != nil {
				seen[id] = true
			}
		}
	}
	return out
}

// stagedInputs derives the stamp, or nil when nothing is linked. It marshals
// only the stores that hold a link, and it never cuts a well-formed ID.
func (rec *Record) stagedInputs() json.RawMessage {
	var stamp stagedInputStamp
	list := func(kind string, content any, links []stagedLink) *stagedList {
		if len(links) == 0 {
			return nil
		}
		return &stagedList{Links: links, Fingerprint: rec.stagedListFingerprint(kind, content, links)}
	}
	if t := rec.DurableTurn; t != nil {
		if ids := uniqueStagedIDs(t.stagedIDs.list()); ids != nil {
			stamp.Turn = &stagedOwner{IDs: ids, Fingerprint: rec.stagedTurnFingerprint(ids)}
		}
	}
	for _, s := range rec.DurableSteers {
		if ids := uniqueStagedIDs(s.stagedIDs.list()); ids != nil {
			if stamp.Steers == nil {
				stamp.Steers = make(map[string]stagedOwner)
			}
			stamp.Steers[s.ID] = stagedOwner{IDs: ids, Fingerprint: rec.stagedSteerFingerprint(s, ids)}
		}
	}
	var links []stagedLink
	add := func(at, input int, ids []string) {
		if ids := uniqueStagedIDs(ids); ids != nil {
			links = append(links, stagedLink{At: at, Input: input, IDs: ids})
		}
	}
	for i, s := range rec.Steered {
		add(i, 0, s.stagedIDs)
		for j, in := range s.Queued {
			add(i, j+1, in.stagedIDs)
		}
	}
	stamp.Steered, links = list("steered", rec.Steered, links), nil
	for i, in := range rec.Queued {
		add(i, 0, in.stagedIDs)
	}
	stamp.Queue, links = list("queue", rec.Queued, links), nil
	for _, s := range rec.stagedReports {
		if rec.linksReport(s) {
			add(s.At, 0, s.IDs)
		}
	}
	stamp.Reports = list("reports", rec.Reports, links)
	if stamp.Turn == nil && stamp.Steers == nil && stamp.Steered == nil && stamp.Queue == nil && stamp.Reports == nil {
		return nil
	}
	raw, _ := json.Marshal(stamp)
	return raw
}

// restoreStagedInputs consumes the stamp. A malformed, oversized or stale one
// drops links and never makes the record unreadable. Fingerprints cover the IDs
// as written; only the well-formed ones are linked.
func (rec *Record) restoreStagedInputs() {
	raw := rec.StagedInputs
	rec.StagedInputs = nil
	if len(raw) == 0 || len(raw) > rec.stagedInputLimit() {
		return
	}
	var stamp stagedInputStamp
	if json.Unmarshal(raw, &stamp) != nil {
		return
	}
	if s := stamp.Turn; s != nil && rec.DurableTurn != nil && rec.DurableTurn.ID != "" &&
		s.Fingerprint == rec.stagedTurnFingerprint(s.IDs) {
		rec.DurableTurn.stagedIDs = newStagedIDList(uniqueStagedIDs(s.IDs))
	}
	if len(stamp.Steers) > 0 {
		for i := range rec.DurableSteers {
			steer := &rec.DurableSteers[i]
			if s, ok := stamp.Steers[steer.ID]; ok && steer.ID != "" &&
				s.Fingerprint == rec.stagedSteerFingerprint(*steer, s.IDs) {
				steer.stagedIDs = newStagedIDList(uniqueStagedIDs(s.IDs))
			}
		}
	}
	links := func(kind string, content any, l *stagedList) []stagedLink {
		if l == nil || l.Fingerprint != rec.stagedListFingerprint(kind, content, l.Links) {
			return nil
		}
		return l.Links
	}
	for _, l := range links("steered", rec.Steered, stamp.Steered) {
		if l.At < 0 || l.At >= len(rec.Steered) || l.Input < 0 || l.Input > len(rec.Steered[l.At].Queued) {
			continue
		}
		if l.Input == 0 {
			rec.Steered[l.At].stagedIDs = uniqueStagedIDs(l.IDs)
		} else {
			rec.Steered[l.At].Queued[l.Input-1].stagedIDs = uniqueStagedIDs(l.IDs)
		}
	}
	for _, l := range links("queue", rec.Queued, stamp.Queue) {
		if l.At >= 0 && l.At < len(rec.Queued) {
			rec.Queued[l.At].stagedIDs = uniqueStagedIDs(l.IDs)
		}
	}
	for _, l := range links("reports", rec.Reports, stamp.Reports) {
		if ids := uniqueStagedIDs(l.IDs); ids != nil && l.At >= 0 && l.At < len(rec.Reports) {
			rec.stagedReports = append(rec.stagedReports, stagedReport{At: l.At, Text: rec.Reports[l.At], IDs: ids})
		}
	}
}

func cloneStagedReports(in []stagedReport) []stagedReport {
	out := slices.Clone(in)
	for i := range out {
		out[i].IDs = slices.Clone(out[i].IDs)
	}
	return out
}

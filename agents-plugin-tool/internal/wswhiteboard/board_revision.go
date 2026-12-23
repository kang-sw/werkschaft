package wswhiteboard

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"hash"
	"slices"
	"strings"
)

// boardRevision fingerprints board authority, not render bookkeeping or daemon
// receipts. Explicit state and waiting-on records are command-authored despite
// their system entry kind; ordinary system entries are not board changes.
//
// The digest is byte-identical to the legacy sha256(json.Marshal(board))
// result: punctuation is streamed to the hash and every Item, Entry, and
// field value is marshaled individually with encoding/json (HTML escaping
// and invalid-UTF-8 handling included), so no full-board buffer or copied
// Items/Entries slices are built. A marshal failure anywhere discards the
// partial digest and returns the legacy empty-input digest, matching
// json.Marshal returning nil data alongside the ignored error.
func (s *State) boardRevision() string {
	h := newBoardRevisionHasher()
	h.writeBytes(revBoardItemsKey)
	if len(s.Items) == 0 {
		// Legacy built Items via append([]Item(nil), ...) so nil and empty
		// both marshaled as null.
		h.writeBytes(revNull)
	} else {
		h.writeBytes(revOpenArray)
		var proj Item
		for i := range s.Items {
			if i > 0 {
				h.writeBytes(revComma)
			}
			proj = s.Items[i]
			// Legacy age backfills and display-only times do not change authority.
			proj.ChangedAt = ""
			h.writeValue(proj)
		}
		h.writeBytes(revCloseArray)
	}
	h.writeBytes(revBoardTopicsKey)
	includedAny := false
	var markers []string
	var projEntry Entry
	for di := range s.Topics {
		d := &s.Topics[di]
		// One metadata pass decides inclusion and collects markers; the
		// encoding pass below only rechecks the cheap authority predicate.
		markers = markers[:0]
		hasAuthority := false
		for ei := range d.Entries {
			e := d.Entries[ei]
			if boardRevisionMarker(e) {
				markers = append(markers, e.ID)
			}
			if boardRevisionAuthorityEntry(e) {
				hasAuthority = true
			}
		}
		preIncluded := d.Body != "" || d.Recap != "" || len(d.Tickets) != 0
		// A system-only topic is not user activity.
		if !preIncluded && !hasAuthority && len(markers) == 0 {
			continue
		}
		if includedAny {
			h.writeBytes(revComma)
		} else {
			h.writeBytes(revOpenArray)
		}
		includedAny = true
		h.writeBytes(revTopicNameKey)
		h.writeValue(d.Name)
		h.writeBytes(revTopicBodyKey)
		h.writeValue(d.Body)
		h.writeBytes(revTopicRecapKey)
		h.writeValue(d.Recap)
		h.writeBytes(revTopicChangedKey)
		h.writeValue(d.Changed)
		h.writeBytes(revTopicRecapChangedKey)
		h.writeValue(d.RecapChanged)
		h.writeBytes(revTopicTicketsKey)
		h.writeValue(d.Tickets)
		h.writeBytes(revTopicEntriesKey)
		if !hasAuthority {
			h.writeBytes(revNull)
		} else {
			h.writeBytes(revOpenArray)
			first := true
			for ei := range d.Entries {
				e := d.Entries[ei]
				if !boardRevisionAuthorityEntry(e) {
					continue
				}
				if !first {
					h.writeBytes(revComma)
				}
				first = false
				projEntry = e
				// Display provenance can be populated independently of the entry.
				projEntry.Inputs, projEntry.InputsFloor, projEntry.Seq, projEntry.AnswerSentAt = nil, "", 0, 0
				projEntry.BoardNotice, projEntry.UnblockedReceipt = nil, nil
				h.writeValue(projEntry)
			}
			h.writeBytes(revCloseArray)
		}
		h.writeBytes(revTopicMarkersKey)
		if len(markers) == 0 {
			h.writeBytes(revNull)
		} else {
			h.writeValue(markers)
		}
		h.writeBytes(revCloseObject)
	}
	if !includedAny {
		h.writeBytes(revNull)
	} else {
		h.writeBytes(revCloseArray)
	}
	h.writeBytes(revBoardClosedTopicsKey)
	h.writeValue(s.ClosedTopics)
	h.writeBytes(revBoardCloseResultsKey)
	h.writeValue(s.CloseResults)
	h.writeBytes(revBoardLabelsKey)
	h.writeValue(s.Labels)
	if s.MetadataRevision != 0 {
		h.writeBytes(revBoardMetadataKey)
		h.writeValue(s.MetadataRevision)
	}
	h.writeBytes(revCloseObject)
	if h.failed {
		sum := sha256.Sum256(nil)
		return hex.EncodeToString(sum[:])
	}
	return hex.EncodeToString(h.hash.Sum(nil))
}

// boardRevisionAuthorityEntry reports whether e enters the legacy revision
// projection's Entries list (before display-provenance fields are zeroed).
func boardRevisionAuthorityEntry(e Entry) bool {
	return e.Kind == EntryAgent || e.Kind == EntryPanel || len(e.TopicState) != 0 || len(e.WaitingOn) != 0 ||
		(e.Kind == EntrySystem && strings.HasPrefix(e.Text, dashboardAnswerRevisionPrefix))
}

var (
	revBoardItemsKey        = []byte(`{"Items":`)
	revBoardTopicsKey       = []byte(`,"Topics":`)
	revBoardClosedTopicsKey = []byte(`,"ClosedTopics":`)
	revBoardCloseResultsKey = []byte(`,"CloseResults":`)
	revBoardLabelsKey       = []byte(`,"Labels":`)
	revBoardMetadataKey     = []byte(`,"MetadataRevision":`)
	revTopicNameKey         = []byte(`{"Name":`)
	revTopicBodyKey         = []byte(`,"Body":`)
	revTopicRecapKey        = []byte(`,"Recap":`)
	revTopicChangedKey      = []byte(`,"Changed":`)
	revTopicRecapChangedKey = []byte(`,"RecapChanged":`)
	revTopicTicketsKey      = []byte(`,"Tickets":`)
	revTopicEntriesKey      = []byte(`,"Entries":`)
	revTopicMarkersKey      = []byte(`,"RevisionMarkers":`)
	revOpenArray            = []byte(`[`)
	revCloseArray           = []byte(`]`)
	revCloseObject          = []byte(`}`)
	revComma                = []byte(`,`)
	revNull                 = []byte(`null`)
)

// boardRevisionHasher streams exact json.Marshal bytes into a SHA-256 hash.
// Values are encoded with a json.Encoder over a reused buffer; only the
// encoder's single framing newline is removed before hashing, preserving
// json.Marshal semantics (escaping, map key order, Marshaler handling).
type boardRevisionHasher struct {
	hash   hash.Hash
	buf    bytes.Buffer
	enc    *json.Encoder
	failed bool
}

func newBoardRevisionHasher() *boardRevisionHasher {
	h := &boardRevisionHasher{hash: sha256.New()}
	h.enc = json.NewEncoder(&h.buf)
	return h
}

func (h *boardRevisionHasher) writeBytes(b []byte) {
	if h.failed {
		return
	}
	_, _ = h.hash.Write(b)
}

func (h *boardRevisionHasher) writeValue(v any) {
	if h.failed {
		return
	}
	h.buf.Reset()
	if err := h.enc.Encode(v); err != nil {
		h.failed = true
		return
	}
	b := h.buf.Bytes()
	if len(b) > 0 && b[len(b)-1] == '\n' {
		b = b[:len(b)-1]
	}
	_, _ = h.hash.Write(b)
}

// noticeRevisionLocked reuses the exact legacy authority hash for the
// committed state. The memo is keyed by authorityGeneration plus the
// committed *State identity: a generation bump (authority commit, archive
// load, import, full load) or an unknown pointer swap at the same
// generation (direct test swaps) recomputes instead of trusting the memo,
// while a proven neutral commit explicitly advances the memo pointer to the
// newly committed state so no superseded State is retained.
func (b *BoardDB) noticeRevisionLocked() string {
	if b.noticeRevision != "" && b.noticeRevisionGeneration == b.authorityGeneration && b.noticeRevisionState == b.state {
		return b.noticeRevision
	}
	b.noticeRevision = b.state.boardRevision()
	b.noticeRevisionGeneration = b.authorityGeneration
	b.noticeRevisionState = b.state
	return b.noticeRevision
}

// invalidateNoticeRevisionLocked drops the memo and bumps the authority
// generation so the next noticeRevisionLocked recomputes from the newly
// published committed state.
func (b *BoardDB) invalidateNoticeRevisionLocked() {
	b.authorityGeneration++
	b.noticeRevisionState = nil
	b.noticeRevision = ""
}

// advanceNoticeRevisionOnNeutralCommitLocked carries a valid memo across a
// commit proven neutral for boardRevision: work's authority bytes equal
// before's, so the memoized hash stands and the memo pointer advances to
// work, releasing before. Without a memo valid for before, the memo is
// cleared rather than advanced on faith.
func (b *BoardDB) advanceNoticeRevisionOnNeutralCommitLocked(before, work *State) {
	if b.noticeRevision == "" || b.noticeRevisionGeneration != b.authorityGeneration || b.noticeRevisionState != before {
		b.noticeRevisionState = nil
		b.noticeRevision = ""
		return
	}
	b.noticeRevisionState = work
}

// boardRevisionFieldsUnchanged reports whether before and after agree on
// every boardRevision component except the per-topic entry lists, whose
// append-only neutrality boardRowsDelta establishes separately. It is
// deliberately exact about the distinctions the legacy projection preserves:
// global Item order (interleaving included) with ChangedAt ignored, topic
// order and Tickets nil-vs-empty, ClosedTopics order and nil-vs-empty, and
// CloseResults/Labels nil-vs-empty plus contents. Duplicate topic names make
// the proof fail conservatively, since the delta joins topics by name.
func boardRevisionFieldsUnchanged(before, after *State) bool {
	if before.MetadataRevision != after.MetadataRevision {
		return false
	}
	if (before.ClosedTopics == nil) != (after.ClosedTopics == nil) || !slices.Equal(before.ClosedTopics, after.ClosedTopics) {
		return false
	}
	if !boardStringMapUnchanged(before.CloseResults, after.CloseResults) || !boardStringMapUnchanged(before.Labels, after.Labels) {
		return false
	}
	if !boardItemsUnchanged(before.Items, after.Items) {
		return false
	}
	if len(before.Topics) != len(after.Topics) {
		return false
	}
	seen := make(map[string]struct{}, len(before.Topics))
	for i := range before.Topics {
		bd, ad := &before.Topics[i], &after.Topics[i]
		if _, dup := seen[bd.Name]; dup {
			return false
		}
		seen[bd.Name] = struct{}{}
		if bd.Name != ad.Name || bd.Body != ad.Body || bd.Recap != ad.Recap ||
			bd.Changed != ad.Changed || bd.RecapChanged != ad.RecapChanged ||
			(bd.Tickets == nil) != (ad.Tickets == nil) || !slices.Equal(bd.Tickets, ad.Tickets) {
			return false
		}
	}
	return true
}

func boardStringMapUnchanged(before, after map[string]string) bool {
	if (before == nil) != (after == nil) || len(before) != len(after) {
		return false
	}
	for k, v := range before {
		if av, ok := after[k]; !ok || av != v {
			return false
		}
	}
	return true
}

func boardItemsUnchanged(before, after []Item) bool {
	if len(before) != len(after) {
		return false
	}
	for i := range before {
		bi, ai := &before[i], &after[i]
		// ChangedAt is zeroed by the revision projection, so it is ignored.
		if bi.ID != ai.ID || bi.Class != ai.Class || bi.Topic != ai.Topic || bi.Title != ai.Title ||
			bi.Recommendation != ai.Recommendation || bi.Rationale != ai.Rationale || bi.Status != ai.Status ||
			bi.Answer != ai.Answer || bi.AnswerQuote != ai.AnswerQuote || bi.AnsweredAt != ai.AnsweredAt ||
			bi.Changed != ai.Changed || bi.Settled != ai.Settled || bi.ReaskedAt != ai.ReaskedAt || bi.Asked != ai.Asked ||
			!slices.Equal(bi.Options, ai.Options) || !slices.Equal(bi.Links, ai.Links) {
			return false
		}
	}
	return true
}

const revisionMarkerText = "Board revision recorded"

func boardRevisionMarker(e Entry) bool {
	if len(e.BoardNotice) == 0 {
		return false
	}
	var p struct {
		RevisionMarker bool `json:"revision_marker"`
	}
	return json.Unmarshal(e.BoardNotice, &p) == nil && p.RevisionMarker
}

func internalRevisionMarker(e Entry) bool {
	return e.Kind == EntrySystem && (e.Text == revisionMarkerText && boardRevisionMarker(e) ||
		strings.HasPrefix(e.Text, dashboardAnswerRevisionPrefix))
}

// Metadata changes lack the change sequence or immutable authored entry that
// other board changes carry. Give them durable identity, even if reverted.
func (s *State) markMetadataRevision(effects []Effect) {
	for _, effect := range effects {
		if effect.Kind == "setting" || effect.Kind == "topic" &&
			(effect.Field == "label" || effect.Field == "tickets" || effect.Field == "closed" || effect.Field == "result") {
			s.MetadataRevision++
			return
		}
	}
}

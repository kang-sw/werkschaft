package wswhiteboard

import (
	"crypto/sha256"
	"encoding/json"
	"hash"
	"reflect"
	"sort"
	"strconv"
)

// revisionHasher owns no retained JSON buffer. Each Encode writes one complete
// bounded leaf; Write removes only its framing newline (and, for field groups,
// its enclosing braces). Collections are streamed by the typed paths below.
type revisionHasher struct {
	hash              hash.Hash
	enc               *json.Encoder
	err               error
	fieldsOnly, comma bool
	// Deep recursive history uses encoding/json for its cycle detection.
	depth       int
	punctuation [64]byte
}

func newRevisionHasher() *revisionHasher {
	h := &revisionHasher{hash: sha256.New()}
	h.enc = json.NewEncoder(h)
	return h
}

func (h *revisionHasher) Write(p []byte) (int, error) {
	n := len(p)
	p = p[:n-1] // json.Encoder.Encode supplies exactly one framing newline.
	if h.fieldsOnly {
		p = p[1 : len(p)-1]
		if len(p) > 0 && h.comma {
			h.literal(",")
		}
	}
	_, _ = h.hash.Write(p)
	return n, nil
}

func (h *revisionHasher) literal(s string) {
	if h.err != nil {
		return
	}
	// A fixed call-local buffer avoids allocating a []byte for every delimiter.
	for len(s) > 0 {
		n := copy(h.punctuation[:], s)
		_, _ = h.hash.Write(h.punctuation[:n])
		s = s[n:]
	}
}

func (h *revisionHasher) value(v any) {
	if h.err == nil {
		h.err = h.enc.Encode(v)
	}
}

func (h *revisionHasher) fields(v any, comma bool) {
	h.fieldsOnly, h.comma = true, comma
	h.value(v)
	h.fieldsOnly, h.comma = false, false
}

// Slice elements and map values are passed by pointer, avoiding a separate
// interface-box allocation per element. All scratch is local to this hash.
func revisionValues[T any](h *revisionHasher, values []T) {
	revisionSequence(h, values, func(v *T) { h.value(v) })
}

func revisionSequence[T any](h *revisionHasher, values []T, write func(*T)) {
	if h.err != nil {
		return
	}
	if values == nil {
		h.literal("null")
		return
	}
	h.literal("[")
	for i := range values {
		if h.err != nil {
			return
		}
		if i > 0 {
			h.literal(",")
		}
		write(&values[i])
	}
	h.literal("]")
}

func revisionMap[V any](h *revisionHasher, values map[string]V) {
	if h.err != nil {
		return
	}
	if values == nil {
		h.literal("null")
		return
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	h.literal("{")
	var key string
	var value V
	for i := range keys {
		if h.err != nil {
			return
		}
		if i > 0 {
			h.literal(",")
		}
		key, value = keys[i], values[keys[i]]
		h.value(&key)
		h.literal(":")
		h.value(&value)
	}
	h.literal("}")
}

func (h *revisionHasher) intBools(values map[int]bool) {
	if h.err != nil {
		return
	}
	if values == nil {
		h.literal("null")
		return
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, strconv.Itoa(key))
	}
	// encoding/json orders the decimal strings, not the integer keys.
	sort.Strings(keys)
	h.literal("{")
	var key string
	var value bool
	for i := range keys {
		if i > 0 {
			h.literal(",")
		}
		key = keys[i]
		n, _ := strconv.Atoi(key)
		value = values[n]
		h.value(&key)
		h.literal(":")
		h.value(&value)
	}
	h.literal("}")
}

func (h *revisionHasher) entry(v *EntryView) {
	if h.err != nil {
		return
	}
	if len(v.unknown) != 0 {
		// The real promoted marshaler merges unknown fields and sorts all keys.
		h.value(*v)
		return
	}
	h.value((*entryJSON)(&v.Entry))
	if h.err != nil {
		// Entry.MarshalJSON normally supplies this outer error wrapper.
		h.err = &json.MarshalerError{Type: reflect.TypeOf(EntryView{}), Err: h.err}
	}
}

func (h *revisionHasher) entryPointer(v *Entry) {
	if h.err != nil {
		return
	}
	if v == nil || len(v.unknown) != 0 {
		h.value(v)
		return
	}
	h.value((*entryJSON)(v))
	if h.err != nil {
		h.err = &json.MarshalerError{Type: reflect.TypeOf((*Entry)(nil)), Err: h.err}
	}
}

func (h *revisionHasher) topic(v *TopicView) {
	h.literal(`{`)
	h.fields(&struct {
		Name     string
		Label    string
		Anchor   string
		OrderSeq int
		OrderMs  int64
	}{v.Name, v.Label, v.Anchor, v.OrderSeq, v.OrderMs}, false)
	h.literal(`,"Dependencies":`)
	revisionValues(h, v.Dependencies)
	h.fields(&struct {
		WaitingReady   bool
		WaitingDropped bool
	}{v.WaitingReady, v.WaitingDropped}, true)
	h.literal(`,"Waiters":`)
	revisionValues(h, v.Waiters)
	h.literal(`,"Doc":`)
	h.value(&v.Doc)
	h.literal(`,"DocMarks":`)
	revisionValues(h, v.DocMarks)
	h.fields(&struct {
		BodyUpdatedAt string
		DocStale      bool
	}{v.BodyUpdatedAt, v.DocStale}, true)
	h.literal(`,"Recap":`)
	h.value(&v.Recap)
	h.fields(&struct {
		RecapAt    string
		RecapMs    int64
		RecapClock string
		RecapStamp string
	}{v.RecapAt, v.RecapMs, v.RecapClock, v.RecapStamp}, true)
	h.literal(`,"LatestAgent":`)
	h.entryPointer(v.LatestAgent)
	h.fields(&struct {
		LatestMessageEntry string
	}{v.LatestMessageEntry}, true)
	h.literal(`,"Head":`)
	h.entryPointer(v.Head)
	h.literal(`,"Stream":`)
	h.entryPage(&v.Stream)
	h.literal(`,"Older":`)
	revisionSequence(h, v.Older, h.entryPage)
	h.literal(`,"PanelRecaps":`)
	revisionSequence(h, v.PanelRecaps, h.entry)
	h.literal(`,"Timeline":`)
	revisionSequence(h, v.Timeline, h.timelinePart)
	h.literal(`,"Asks":`)
	revisionSequence(h, v.Asks, h.askGroup)
	h.literal(`,"Policy":`)
	revisionValues(h, v.Policy)
	h.literal(`,"Acks":`)
	revisionValues(h, v.Acks)
	h.literal(`,"Checks":`)
	revisionValues(h, v.Checks)
	h.literal(`,"Expanded":`)
	revisionValues(h, v.Expanded)
	h.literal(`,"Collapsed":`)
	revisionValues(h, v.Collapsed)
	h.fields(&struct {
		Quiet           bool
		State           *TopicState
		StateDiagnostic *StateDiagnostic
		Closed          bool
		RubberStamp     bool
		UpdatedAt       string
		UpdatedStamp    string
		UpdatedMs       int64
		UpdatedClock    string
	}{v.Quiet, v.State, v.StateDiagnostic, v.Closed, v.RubberStamp, v.UpdatedAt, v.UpdatedStamp, v.UpdatedMs, v.UpdatedClock}, true)
	h.literal(`,"RelatedTopics":`)
	revisionValues(h, v.RelatedTopics)
	h.literal(`,"Agents":`)
	revisionValues(h, v.Agents)
	h.literal(`,"Tickets":`)
	revisionValues(h, v.Tickets)
	h.fields(&struct {
		Live           bool
		HasOpenTickets bool
	}{v.Live, v.HasOpenTickets}, true)
	h.literal(`}`)
}

func (h *revisionHasher) entryPage(v *EntryPage) {
	h.literal(`{`)
	h.literal(`"Runs":`)
	revisionSequence(h, v.Runs, h.entryRun)
	h.fields(&struct {
		Count int
	}{v.Count}, true)
	h.literal(`}`)
}

func (h *revisionHasher) entryRun(v *EntryRun) {
	h.literal(`{`)
	h.literal(`"Entry":`)
	h.entry(&v.Entry)
	h.literal(`,"Systems":`)
	revisionSequence(h, v.Systems, h.entry)
	h.literal(`}`)
}

func (h *revisionHasher) timelinePart(v *timelinePart) {
	h.literal(`{`)
	h.fields(&struct {
		RangeTime rangeTimeView
	}{v.RangeTime}, false)
	h.literal(`,"Rows":`)
	revisionSequence(h, v.Rows, h.timelineRow)
	h.fields(&struct {
		Gap    bool
		Above  bool
		Count  int
		From   string
		To     string
		After  int
		Before int
	}{v.Gap, v.Above, v.Count, v.From, v.To, v.After, v.Before}, true)
	h.literal(`}`)
}

func (h *revisionHasher) timelineRow(v *timelineRow) {
	if h.depth >= 64 {
		h.value(v)
		return
	}
	h.depth++
	defer func() { h.depth-- }()
	h.literal(`{`)
	h.fields(&struct {
		Key          string
		From         string
		To           string
		Reasked      string
		AnswerTarget string
	}{v.Key, v.From, v.To, v.Reasked, v.AnswerTarget}, false)
	h.literal(`,"Page":`)
	h.entryPage(&v.Page)
	h.fields(&struct {
		Item *ItemView
	}{v.Item}, true)
	h.literal(`,"Created":`)
	revisionSequence(h, v.Created, h.timelineRow)
	h.literal(`,"Members":`)
	revisionSequence(h, v.Members, h.timelineRow)
	h.fields(&struct {
		Ask          bool
		Answer       bool
		LatestAnswer bool
		Stub         bool
		Clock        string
		At           string
		Ms           int64
		Stamp        string
	}{v.Ask, v.Answer, v.LatestAnswer, v.Stub, v.Clock, v.At, v.Ms, v.Stamp}, true)
	h.literal(`,"Inputs":`)
	revisionValues(h, v.Inputs)
	h.literal(`}`)
}

func (h *revisionHasher) askGroup(v *askGroup) {
	h.literal(`{`)
	h.fields(&struct {
		Kind string
	}{v.Kind}, false)
	h.literal(`,"Asks":`)
	revisionValues(h, v.Asks)
	h.literal(`}`)
}

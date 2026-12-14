package wsauditstore

import (
	"strconv"
	"strings"
)

// LegacySeqIDPrefix addresses a retained event that was stored without an ID:
// "seq:<Seq>", where Seq is the sequence the store assigned on append. Older
// producers (ws/do inner-call records before they carried an ID) wrote such
// events. ReadPage's EventID, Before and After accept this address for an
// ID-less event; an event that has an ID is addressed by that ID only.
const LegacySeqIDPrefix = "seq:"

// EventAddress is the identifier ReadPage addresses an event by: id when it is
// set, otherwise the LegacySeqIDPrefix address of seq. It is "" only for an
// ID-less event without a store sequence, which the store never retains.
func EventAddress(id string, seq uint64) string {
	if id != "" || seq == 0 {
		return id
	}
	return LegacySeqIDPrefix + strconv.FormatUint(seq, 10)
}

// addressedBy reports whether want names e: by ID, or for an ID-less event by
// its legacy sequence address. An empty want names nothing.
func (e eventIndex) addressedBy(want string) bool {
	if want == "" {
		return false
	}
	if e.ID != "" {
		return e.ID == want
	}
	digits, ok := strings.CutPrefix(want, LegacySeqIDPrefix)
	if !ok || e.Seq == 0 {
		return false
	}
	seq, err := strconv.ParseUint(digits, 10, 64)
	return err == nil && seq == e.Seq
}

package wsauditstore

import (
	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsredact"
)

// normalizeIDs applies wsaudit.NormalizeID once, at ingestion, to every
// identifier field of e. An absent optional identifier stays absent.
func normalizeIDs(e *wsaudit.Envelope) {
	e.ID = wsaudit.NormalizeID(e.ID)
	e.Session = wsaudit.NormalizeID(e.Session)
	e.Harness = wsaudit.NormalizeID(e.Harness)
	e.Subkind = wsaudit.NormalizeID(e.Subkind)
	e.Turn = wsaudit.NormalizeID(e.Turn)
	e.CallID = wsaudit.NormalizeID(e.CallID)
	e.ParentID = wsaudit.NormalizeID(e.ParentID)
	e.AgentID = wsaudit.NormalizeID(e.AgentID)
}

// normalizeSourceID bounds the free-form parts of a source identity the same
// way.
func normalizeSourceID(id wsaudit.SourceID) wsaudit.SourceID {
	id.Source = wsaudit.NormalizeID(id.Source)
	id.Key = wsaudit.NormalizeID(id.Key)
	return id
}

// encodedLen delegates to wsredact.EncodedLen.
func encodedLen(s string) int {
	return wsredact.EncodedLen(s)
}

// encodedRuneLen delegates to wsredact.EncodedRuneLen.
func encodedRuneLen(s string) (encoded, size int) {
	return wsredact.EncodedRuneLen(s)
}

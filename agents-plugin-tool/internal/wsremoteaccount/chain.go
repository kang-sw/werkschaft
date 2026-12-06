package wsremoteaccount

import (
	"crypto/sha256"
	"encoding/json"
)

func shaBytes(b []byte) [32]byte { return sha256.Sum256(b) }

// EntryHash hashes the entry's sequence, predecessor and record ID.
// It returns an empty string for values outside the wire grammar.
func EntryHash(seq uint64, prevHash, recordID string) string {
	if seq == 0 || seq > maxInteger || !hexSize(prevHash, 64) || !hexSize(recordID, 64) {
		return ""
	}
	return hash(encode(struct {
		Seq      uint64 `json:"seq"`
		PrevHash string `json:"prev_hash"`
		RecordID string `json:"record_id"`
	}{seq, prevHash, recordID}))
}

type Head struct {
	Seq  uint64 `json:"seq"`
	Hash string `json:"hash"`
}
type Entry struct {
	Seq      uint64
	PrevHash string
	SignedRecord
}

func (e Entry) MarshalJSON() ([]byte, error) {
	if e.Seq == 0 || e.Seq > maxInteger || !hexSize(e.PrevHash, 64) {
		return nil, refusal("invalid_record")
	}
	b, err := e.SignedRecord.MarshalJSON()
	if err != nil {
		return nil, err
	}
	// Reuse the validated record and signature but flatten the envelope.
	var s struct {
		Record json.RawMessage `json:"record"`
		Sig    string          `json:"sig"`
	}
	if err = json.Unmarshal(b, &s); err != nil {
		return nil, err
	}
	return encode(struct {
		Seq      uint64          `json:"seq"`
		PrevHash string          `json:"prev_hash"`
		Record   json.RawMessage `json:"record"`
		Sig      string          `json:"sig"`
	}{e.Seq, e.PrevHash, s.Record, s.Sig}), nil
}
func (e Entry) clone() Entry { e.Record = e.Record.clone(); return e }

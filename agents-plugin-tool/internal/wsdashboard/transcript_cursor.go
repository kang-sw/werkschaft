package wsdashboard

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"strings"
	"sync"
)

// transcriptCursor is the opaque continuation token of transcript search and
// read: "t1.<base64url(json)>.<base64url(hmac16)>". The HMAC key is random per
// daemon process, so a tampered token, one minted for another caller/target/
// query, or one from a previous daemon run is ErrTranscriptBadCursor.
type transcriptCursor struct {
	V  int    `json:"v"`
	K  string `json:"k"`            // "s" search | "r" read
	F  string `json:"f"`            // sha256 binding: caller, target, request shape
	RD bool   `json:"rd,omitempty"` // search: ring exhausted
	RL string `json:"rl,omitempty"` // search: last consumed ring entry name (exclusive bound)
	AD bool   `json:"ad,omitempty"` // search: audit exhausted
	AI string `json:"ai,omitempty"` // search: last consumed/examined audit event ID (exclusive bound)
	AP string `json:"ap,omitempty"` // its opaque wsauditstore position
	// Read: resume at record ID (inclusive) at byte Offset; Left records remain
	// in a windowed read (0 = paging mode, unbounded).
	ID   string `json:"id,omitempty"`
	P    string `json:"p,omitempty"`
	O    int    `json:"o,omitempty"`
	Left int    `json:"n,omitempty"`
}

const transcriptCursorPrefix = "t1."

var transcriptCursorKey = sync.OnceValue(func() []byte {
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		panic("transcript cursor key: " + err.Error())
	}
	return k
})

func transcriptFingerprint(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil)[:18])
}

func transcriptMAC(payload []byte) []byte {
	m := hmac.New(sha256.New, transcriptCursorKey())
	m.Write(payload)
	return m.Sum(nil)[:16]
}

func encodeTranscriptCursor(c transcriptCursor) string {
	c.V = 1
	payload, _ := json.Marshal(c)
	return transcriptCursorPrefix + base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(transcriptMAC(payload))
}

func decodeTranscriptCursor(s, kind, fp string) (transcriptCursor, error) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(s), transcriptCursorPrefix)
	if !ok {
		return transcriptCursor{}, ErrTranscriptBadCursor
	}
	body, sig, ok := strings.Cut(rest, ".")
	if !ok {
		return transcriptCursor{}, ErrTranscriptBadCursor
	}
	payload, err1 := base64.RawURLEncoding.DecodeString(body)
	mac, err2 := base64.RawURLEncoding.DecodeString(sig)
	if err1 != nil || err2 != nil || !hmac.Equal(mac, transcriptMAC(payload)) {
		return transcriptCursor{}, ErrTranscriptBadCursor
	}
	var c transcriptCursor
	if json.Unmarshal(payload, &c) != nil || c.V != 1 || c.K != kind || c.F != fp || c.O < 0 || c.Left < 0 {
		return transcriptCursor{}, ErrTranscriptBadCursor
	}
	return c, nil
}

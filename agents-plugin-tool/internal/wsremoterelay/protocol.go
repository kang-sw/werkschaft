// Package wsremoterelay implements the blind ws-remote-relay/v1 transport.
package wsremoterelay

import (
	"encoding/json"
	"time"
)

const (
	Protocol                = "ws-remote-relay.v1"
	MaxFrameBytes           = 96 * 1024
	DefaultMaxEnvelopeBytes = 64 * 1024
	QueueCapacity           = 1000
	QueueTTL                = 7 * 24 * time.Hour
	PairTTL                 = 5 * time.Minute
)

type Direction string

const (
	ToHost   Direction = "device_to_host"
	ToDevice Direction = "host_to_device"
)

// Frame describes JSON control and data messages. Pointer sequence fields retain
// required zero values while omitting fields belonging to other frame types.
type Frame struct {
	Type        string  `json:"type"`
	SlotID      string  `json:"slot_id,omitempty"`
	EnvelopeID  string  `json:"envelope_id,omitempty"`
	Ciphertext  string  `json:"ciphertext,omitempty"`
	Seq         *uint64 `json:"seq,omitempty"`
	UpToSeq     uint64  `json:"up_to_seq,omitempty"`
	HeadSeq     *uint64 `json:"head_seq,omitempty"`
	EarliestSeq *uint64 `json:"earliest_seq,omitempty"`
	CreatedAt   string  `json:"created_at,omitempty"`
	PairingCode string  `json:"pairing_code,omitempty"`
	ClientBlob  string  `json:"client_blob,omitempty"`
	Code        string  `json:"code,omitempty"`
}

type Envelope struct {
	SlotID     string    `json:"slot_id"`
	EnvelopeID string    `json:"envelope_id"`
	Seq        uint64    `json:"seq"`
	Ciphertext string    `json:"ciphertext"`
	CreatedAt  time.Time `json:"created_at"`
}

type Slot struct {
	SlotID    string `json:"slot_id"`
	TokenHash string `json:"-"`
}

type Pair struct {
	PairingCode   string    `json:"pairing_code"`
	ExpiresAt     time.Time `json:"expires_at"`
	Status        string    `json:"status"`
	ClientBlob    string    `json:"client_blob,omitempty"`
	RedeemHash    string    `json:"-"`
	SlotID        string    `json:"slot_id,omitempty"`
	HostReplyBlob string    `json:"host_reply_blob,omitempty"`
}

func sequence(n uint64) *uint64 { return &n }

// MarshalJSON retains the required ciphertext field even for an empty envelope.
func (f Frame) MarshalJSON() ([]byte, error) {
	type wire Frame
	if f.Type == "envelope" {
		return json.Marshal(struct {
			wire
			Ciphertext string `json:"ciphertext"`
		}{wire(f), f.Ciphertext})
	}
	return json.Marshal(wire(f))
}

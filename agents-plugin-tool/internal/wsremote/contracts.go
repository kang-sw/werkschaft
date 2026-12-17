// Package wsremote owns the daemon's remote mailbox sidecar. It never owns
// local mailbox state or session lifecycle.
package wsremote

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/kang-sw/devenv/internal/wsmailbox"
)

type BindingMode string

const (
	Unbound     BindingMode = "unbound"
	LocalOnly   BindingMode = "local_only"
	RemoteBound BindingMode = "remote_bound"
)

type BindingRecord struct {
	SessionReplyID string      `json:"session_reply_id"`
	Mode           BindingMode `json:"mode"`
	UpdatedAt      time.Time   `json:"updated_at"`
}
type BindingManager interface {
	SetBinding(sessionReplyID string, mode BindingMode) error
	GetBinding(sessionReplyID string) (BindingMode, error)
	ListBindings() ([]BindingRecord, error)
}
type RemoteIngress interface {
	AdmitInbound(ctx context.Context, req InboundRequest) (AdmitResult, error)
}
type OutboxConsumer interface {
	SubscribeOutbox() <-chan struct{}
	ListPendingOutbox(clientID string, limit int) ([]OutboxRow, error)
	AckOutbox(seq int64) error
}

type SessionClass string

const (
	AutoWake   SessionClass = "auto-wake"
	ManualPoll SessionClass = "manual-poll"
	Stopped    SessionClass = "stopped"
	Ineligible SessionClass = "ineligible"
)

type ConversationKind string

const (
	DirectMessage ConversationKind = "dm"
	Group         ConversationKind = "group"
	Mesh          ConversationKind = "mesh"
)

// TrustedLocal is set by the daemon's authenticated localhost adapter, never
// copied from a device request. The reserved client ID alone conveys no trust.
type InboundRequest struct {
	ClientID       string
	ConvID         string
	EventID        string
	SessionReplyID string
	ConvKind       ConversationKind
	RoomTitle      string
	Sender         string
	Members        string
	Content        string
	TrustedLocal   bool
	// Internal pending-room fence; adapters never copy this from device JSON.
	RoomBinding meshBinding `json:"room_binding,omitempty"`
}
type AdmitResult struct {
	Handle      string
	DeliveryKey string
	Duplicate   bool
	Class       SessionClass
}

// Delivery is immutable across admission retries and daemon restarts.
// Enqueue must atomically enqueue Envelope and a durable Key witness in the
// mailbox transaction, or find that witness and do nothing (return false).
// The witness must survive claims and history eviction until Finalize removes
// it. Failed/uncertain enqueue is retried with the same Key and Envelope.
// No sidecar mutex or SQLite transaction is held during callbacks. Callers
// must likewise invoke sidecar hooks only after releasing the mailbox mutex.
type Delivery struct {
	Key            string
	SessionReplyID string
	ClientID       string
	ConvID         string
	EventID        string
	Handle         string
	Class          SessionClass
	Envelope       wsmailbox.Envelope
}
type Options struct {
	Now      func() time.Time
	Classify func(sessionReplyID string) SessionClass
	Enqueue  func(context.Context, Delivery) (bool, error)
	// Finalize removes the mailbox witness only AFTER delivered + receipt commit.
	// Errors leave the admission delivered; replay/Reconcile retries cleanup.
	// Finalize must be idempotent. CompletedDeliveries supports startup cleanup.
	Finalize func(context.Context, Delivery) error
	Logf     func(string, ...any)
}

type PeerRecord struct {
	Handle         string
	ClientID       string
	ConvID         string
	ConvKind       ConversationKind
	RoomTitle      string
	SessionReplyID string
	CreatedAt      time.Time
	RevokedAt      time.Time
	TrustedLocal   bool
}
type OutboxRow struct {
	Seq         int64           `json:"seq"`
	EventID     string          `json:"event_id"`
	ClientID    string          `json:"client_id"`
	ConvID      string          `json:"conv_id"`
	Handle      string          `json:"handle"`
	Kind        string          `json:"kind"`
	PayloadJSON json.RawMessage `json:"payload_json"`
	CreatedAt   time.Time       `json:"created_at"`
	AckedAt     time.Time       `json:"acked_at,omitempty"`
}

// ClaimHook is called after an explicit mailbox claim commits and unlocks.
type ClaimHook interface {
	Claimed(sessionReplyID string, envelopes []wsmailbox.Envelope) error
}

// Handles passed to hooks are full id:remote-<token> addresses.
// TurnHooks are called only for mail actually submitted to the model. Held
// mailbox arrival is not submission. Ordinary assistant output calls no hook.
type TurnHooks interface {
	Submitted(sessionReplyID string, envelopes []wsmailbox.Envelope) error
	SubmittedHandles(sessionReplyID string, handles []string) error
	EndTurn(sessionReplyID string) error
}

// PeerHooks is the common scalar/fan-out send seam, after mailbox unlock.
type PeerHooks interface {
	ValidatePeer(sessionReplyID, handle string) (PeerRecord, error)
	SendReply(sessionReplyID, handle, content string) error
	SystemNotice(sessionReplyID, handle, content string) error
}
type ErrorCode string

const (
	SessionNotBound   ErrorCode = "session_not_bound"
	SessionStopped    ErrorCode = "session_stopped"
	SessionIneligible ErrorCode = "session_ineligible"
	InvalidRequest    ErrorCode = "invalid_request"
	PeerUnavailable   ErrorCode = "peer_unavailable"
	MeshPaused        ErrorCode = "mesh_paused"
	MeshDisabled      ErrorCode = "mesh_disabled"
	MeshLoopBreaker   ErrorCode = "mesh_loop_breaker"
)

type Error struct {
	Code   ErrorCode
	Detail string
}

func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	return fmt.Sprintf("wsremote: %s: %s", e.Code, e.Detail)
}
func refusal(code ErrorCode, detail string) error { return &Error{Code: code, Detail: detail} }

// DurableInputHooks retains attribution separately from the runner's legacy
// record. Input IDs are daemon-generated; handles come from trusted mail fields.
type DurableInputHooks interface {
	StageInput(sessionReplyID, inputID string, handles []string) error
	SubmittedInput(sessionReplyID, inputID string) error
	DiscardInput(sessionReplyID, inputID string) error
	FinishInputs(sessionReplyID string) error
}

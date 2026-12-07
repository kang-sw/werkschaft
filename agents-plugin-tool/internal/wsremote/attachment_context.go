package wsremote

import (
	"context"
	"encoding/base64"
	"errors"
	"io"

	"github.com/kang-sw/devenv/internal/wsattach"
	"github.com/kang-sw/devenv/internal/wsremoterelay"
	"golang.org/x/crypto/chacha20poly1305"
)

const (
	AttachmentRejected    ErrorCode = "attachment_rejected"
	AttachmentUnavailable ErrorCode = "attachment_unavailable"
)

// AttachmentBlobStore transfers opaque ciphertext. Implementations must not
// consult local session state; every call runs outside the mailbox lock.
type AttachmentBlobStore interface {
	Health(context.Context) (bool, int64, error)
	Put(context.Context, string, io.ReaderAt, int64) error
	Get(context.Context, string, int64) (io.ReadCloser, error)
}

type AttachmentContext struct {
	BlobStore        AttachmentBlobStore
	Capable          func() bool
	SessionInbox     func(string) (string, bool)
	AttachOwnerSlots func() []RoomOwnerSlot
	Notify           func()
}

type AttachSendRequest struct {
	SessionReplyID, Handle, Content string
	Roots                           []string
}

type AttachSendResult struct {
	TransferID, TransferStatus string
}

type AttachPeerHooks interface {
	SendReplyAttachments(AttachSendRequest) (AttachSendResult, error)
}

func (s *Store) SetAttachmentContext(c AttachmentContext) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.attachments = c
}

// attachmentError exposes only the path-free validator detail, never a wrapped
// filesystem, crypto or HTTP error which could disclose a local source path.
func attachmentError(err error, name string) error {
	var e *wsattach.Error
	if errors.As(err, &e) {
		return refusal(AttachmentRejected, e.Detail)
	}
	return refusal(AttachmentRejected, wsattach.SanitizeName(name)+": attachment could not be prepared")
}

// envelopePayloadFits is shared by the actual host encryption and attachment
// thumbnail budgeting, including nonce, authentication tag and base64 expansion.
func envelopePayloadFits(n int) bool {
	const overhead = chacha20poly1305.NonceSizeX + chacha20poly1305.Overhead
	return n >= 0 && n <= wsremoterelay.DefaultMaxEnvelopeBytes &&
		base64.RawURLEncoding.EncodedLen(n+overhead) <= wsremoterelay.DefaultMaxEnvelopeBytes
}

package wsext

import (
	"slices"
	"time"
)

// ActiveChallenge represents an in-progress interactive re-auth challenge
// initiated by auth/reauth_required or advanced by auth/submit.
// ChallengeAssetBlobID is carried verbatim as an opaque string in Phase 2;
// resolving and rendering it uses the Phase 3 blob store.
type ActiveChallenge struct {
	ChallengeID          string            `json:"challenge_id"`
	Status               string            `json:"status"`
	FieldsSchema         []AuthFieldSchema `json:"fields_schema,omitempty"`
	ChallengeAssetBlobID string            `json:"challenge_asset_blob_id,omitempty"`
	QRText               string            `json:"qr_text,omitempty"`
	Message              string            `json:"message,omitempty"`
	StartedAt            time.Time         `json:"started_at"`
	ExpiresAt            time.Time         `json:"expires_at"`
}

func (c *ActiveChallenge) clone() *ActiveChallenge {
	if c == nil {
		return nil
	}
	cp := *c
	if len(c.FieldsSchema) > 0 {
		cp.FieldsSchema = slices.Clone(c.FieldsSchema)
	}
	return &cp
}

// authMachine holds the per-plugin interactive re-auth state machine.
// All methods must be called with the owning pluginRunner mutex held.
type authMachine struct {
	active      *ActiveChallenge
	timer       *time.Timer
	lastFailure string
}

func (m *authMachine) apply(res AuthChallengeResult, now time.Time, timeout time.Duration, onTimeout func(challengeID string)) {
	m.stopTimer()
	switch res.Status {
	case AuthStatusChallenge:
		ch := &ActiveChallenge{
			ChallengeID:          res.ChallengeID,
			Status:               res.Status,
			FieldsSchema:         slices.Clone(res.FieldsSchema),
			ChallengeAssetBlobID: res.ChallengeAssetBlobID,
			QRText:               res.QRText,
			Message:              res.Message,
			StartedAt:            now,
			ExpiresAt:            now.Add(timeout),
		}
		m.active = ch
		m.lastFailure = ""
		cid := res.ChallengeID
		if timeout > 0 && onTimeout != nil {
			m.timer = time.AfterFunc(timeout, func() {
				onTimeout(cid)
			})
		}
	case AuthStatusAuthenticated:
		m.active = nil
		m.lastFailure = ""
	case AuthStatusFailed:
		m.active = nil
		m.lastFailure = res.Message
	}
}

func (m *authMachine) clear() {
	m.stopTimer()
	m.active = nil
}

func (m *authMachine) stopTimer() {
	if m.timer != nil {
		m.timer.Stop()
		m.timer = nil
	}
}

func (m *authMachine) snapshot() *ActiveChallenge {
	return m.active.clone()
}

func (m *authMachine) hasActive() bool {
	return m.active != nil
}

func (m *authMachine) checkChallengeID(challengeID string) error {
	if m.active == nil {
		return ErrNoActiveChallenge
	}
	if m.active.ChallengeID != challengeID {
		return ErrChallengeMismatch
	}
	return nil
}

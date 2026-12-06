package wsremote

import (
	"context"
	"crypto/subtle"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
)

// ownAccountCert uses the pure verifier's idempotent Append check to select the
// newest valid own certificate. It does not substitute a re-certified issuer
// for an older invalid certificate, and an existing entry never appends twice.
func ownAccountCert(r *account.Roster, key string) string {
	entries := r.Entries(0)
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		if e.Cert == nil || e.Cert.Ed25519Pub != key {
			continue
		}
		if _, exists, err := r.Append(e.SignedRecord); err == nil && exists {
			id, _ := account.RecordID(e.Record)
			return id
		}
	}
	return ""
}

// ownApproverAccountCert selects the newest valid own certificate that grants
// approver authority. A newer non-approver certificate may provide the
// subject's current metadata without being allowed to issue account records.
func ownApproverAccountCert(r *account.Roster, key string) string {
	entries := r.Entries(0)
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		if e.Cert == nil || e.Cert.Ed25519Pub != key || !e.Cert.Approver {
			continue
		}
		if _, exists, err := r.Append(e.SignedRecord); err == nil && exists {
			id, _ := account.RecordID(e.Record)
			return id
		}
	}
	return ""
}
func (m *AccountManager) PendingEnrollments(ctx context.Context) (out []AccountPendingEnrollment, err error) {
	m.op.Lock()
	defer m.op.Unlock()
	defer func() { m.publish(err) }()
	return m.pendingLocked(ctx)
}
func (m *AccountManager) pendingLocked(ctx context.Context) ([]AccountPendingEnrollment, error) {
	c, err := m.memberClient()
	if err != nil {
		return nil, err
	}
	pending, err := c.Enrollments(ctx)
	if err != nil {
		return nil, err
	}
	id := m.roster.AccountID()
	for i := range pending {
		p := &pending[i]
		// The v2 spine omits account_id from pending-list rows. Bind those rows
		// to the verified local account before computing canonical bytes; reject
		// any explicit, differing account rather than overwriting it.
		if p.AccountID == "" {
			p.AccountID = id
		}
		if p.AccountID != id {
			return nil, &account.Error{Code: "account_mismatch"}
		}
		enrollmentID, err := account.EnrollmentID(p.Enrollment)
		if err != nil {
			return nil, err
		}
		if enrollmentID != p.EnrollmentID {
			return nil, &account.Error{Code: "invalid_record"}
		}
		p.SAS, err = account.SAS(p.Enrollment)
		if err != nil {
			return nil, err
		}
	}
	return pending, nil
}

// Approve defaults approver authority to true when approver is nil.
// expectedSAS is mandatory and compared against a freshly fetched enrollment.
func (m *AccountManager) Approve(ctx context.Context, enrollmentID string, approver *bool, expectedSAS string) (err error) {
	m.op.Lock()
	defer m.op.Unlock()
	defer func() { m.publish(err) }()
	if err = m.syncLocked(ctx); err != nil {
		return err
	}
	pending, err := m.pendingLocked(ctx)
	if err != nil {
		return err
	}
	for _, p := range pending {
		if p.EnrollmentID != enrollmentID {
			continue
		}
		if expectedSAS == "" || subtle.ConstantTimeCompare([]byte(expectedSAS), []byte(p.SAS)) != 1 {
			return &account.Error{Code: "sas_mismatch"}
		}
		grant := true
		if approver != nil {
			grant = *approver
		}
		cert := enrollmentCert(p.Enrollment, "", grant)
		return m.signAndPost(ctx, account.Record{Cert: cert})
	}
	return &account.Error{Code: "enrollment_expired"}
}
func (m *AccountManager) Revoke(ctx context.Context, subjectEd25519Pub, mode string, sinceLogSeq uint64) (err error) {
	m.op.Lock()
	defer m.op.Unlock()
	defer func() { m.publish(err) }()
	if err = m.syncLocked(ctx); err != nil {
		return err
	}
	return m.revokeLocked(ctx, subjectEd25519Pub, mode, sinceLogSeq)
}
func (m *AccountManager) revokeLocked(ctx context.Context, key, mode string, since uint64) error {
	if m.roster == nil || since > m.roster.Head().Seq {
		return &account.Error{Code: "invalid_record"}
	}
	hash := account.ZeroHash
	if since > 0 {
		entries := m.roster.Entries(since - 1)
		e := entries[0]
		id, _ := account.RecordID(e.Record)
		hash = account.EntryHash(e.Seq, e.PrevHash, id)
	}
	return m.signAndPost(ctx, account.Record{Revocation: &account.Revocation{AccountID: m.roster.AccountID(),
		SubjectEd25519Pub: key, Mode: mode, SinceLogSeq: since, SinceHash: hash}})
}
func (m *AccountManager) Affected(key, mode string, sinceLogSeq uint64) []AccountSubjectView {
	m.op.Lock()
	defer m.op.Unlock()
	out := []AccountSubjectView{}
	if m.roster != nil {
		for _, s := range m.roster.Affected(key, mode, sinceLogSeq) {
			view := accountSubjectView(s)
			view.LastAppendedSeq = m.roster.LastAppendedSeq(s.Ed25519Pub)
			out = append(out, view)
		}
	}
	return out
}
func (m *AccountManager) signAndPost(ctx context.Context, rec account.Record) error {
	if m.historyErr != nil {
		return m.historyErr
	}
	c, err := m.memberClient()
	if err != nil {
		return err
	}
	a := m.opts.Store.accountState()
	key := accountPublic(a.ApproverPrivate)
	entries := m.roster.Entries(0)
	// Append idempotence validates each candidate's own chain. Probe the final
	// signed record through the same pure verifier before sending any mutation.
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		if e.Cert == nil || e.Cert.Ed25519Pub != key || !e.Cert.Approver {
			continue
		}
		issuerID, _ := account.RecordID(e.Record)
		if rec.Cert != nil {
			rec.Cert.Issuer = "cert:" + issuerID
		} else {
			rec.Revocation.Issuer = "cert:" + issuerID
		}
		signed, err := account.Sign(a.ApproverPrivate, rec)
		if err != nil {
			return err
		}
		trial, _ := account.NewRoster(m.roster.RootPub())
		if err = trial.Extend(entries); err != nil {
			return err
		}
		_, _, err = trial.Append(signed)
		if err != nil {
			if accountErrorCode(err) == "issuer_invalid" {
				continue
			}
			return err
		}
		var result AccountAppendResult
		if rec.Cert != nil {
			result, err = c.Cert(ctx, signed)
		} else {
			result, err = c.Revoke(ctx, signed)
		}
		if err != nil {
			return err
		}
		id, _ := account.RecordID(signed.Record)
		if result.RecordID != id {
			return &account.Error{Code: "invalid_record"}
		}
		if result.Head != trial.Head() {
			// Concurrent posts require a verified suffix rather than guessing ordering.
			return m.syncLocked(ctx)
		}
		a.Head = trial.Head()
		a.Entries = trial.Entries(0)
		a.OwnCertID = ownAccountCert(trial, key)
		return m.save(a, nil)
	}
	return &account.Error{Code: "issuer_invalid"}
}

type AccountLeaveResult struct {
	RemoteRevoked bool                `json:"remote_revoked"`
	StillActive   *AccountSubjectView `json:"still_active,omitempty"`
}
type AccountLeaveError struct {
	Code  string
	Cause error
}

func (*AccountLeaveError) Error() string   { return "needs_approver_revoke" }
func (e *AccountLeaveError) Unwrap() error { return e.Cause }

// Leave never owns a Worker or a command runner. Forced leave discards local
// credentials and names the remaining remote identity for an approver to revoke.
func (m *AccountManager) Leave(ctx context.Context, force bool) (result AccountLeaveResult, err error) {
	m.op.Lock()
	defer m.op.Unlock()
	defer func() { m.publish(err) }()
	a := m.opts.Store.accountState()
	key := accountPublic(a.ApproverPrivate)
	var own account.Subject
	var exists bool
	if m.roster != nil {
		own, exists = m.roster.Subject(key)
	}
	if !force && a.State == "member" && exists && own.Active {
		if !own.Approver {
			return result, &AccountLeaveError{Code: "needs_approver_revoke", Cause: &account.Error{Code: "issuer_invalid"}}
		}
		if err = m.revokeLocked(ctx, key, "retire", 0); err != nil {
			return result, err
		}
		result.RemoteRevoked = true
	} else if !force && a.State == "member" && !exists {
		return result, &account.Error{Code: "not_member"}
	}
	if force && exists && own.Active {
		view := accountSubjectView(own)
		view.LastAppendedSeq = m.roster.LastAppendedSeq(own.Ed25519Pub)
		result.StillActive = &view
	}
	// A locally verified inactive/revoked own subject needs no further mutation.
	cfg := ServeConfig{TransportKind: TransportLocalOnly, HostID: m.opts.Store.HostIdentity().HostID}
	if err = m.save(accountStored{State: "none"}, &cfg); err != nil {
		return result, err
	}
	m.historyErr = nil
	if err = m.opts.Store.endRelayMove(); err != nil {
		return result, err
	}
	if err = m.connect(ctx); err != nil {
		return result, err
	}
	return result, nil
}

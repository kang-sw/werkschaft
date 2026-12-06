package wsremote

import (
	"context"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
)

// Recertify restores one inactive subject, not the certificates it issued.
// A revoked key is permanent and must be replaced with a new identity.
func (m *AccountManager) Recertify(ctx context.Context, ed25519Pub string) (status AccountStatus, err error) {
	m.op.Lock()
	defer m.op.Unlock()
	defer func() { m.publish(err); status = m.Status() }()
	if err = m.syncLocked(ctx); err != nil {
		return status, err
	}
	sub, ok := m.roster.Subject(ed25519Pub)
	if !ok {
		return status, &account.Error{Code: "unknown_subject"}
	}
	if sub.Revoked {
		return status, &account.Error{Code: "revoked_subject"}
	}
	if sub.Active {
		return status, &account.Error{Code: "subject_active"}
	}
	a := m.opts.Store.accountState()
	own, ok := m.roster.Subject(accountPublic(a.ApproverPrivate))
	if !ok || !own.Active || !own.Approver || own.Kind != "host" || own.SubjectID != m.opts.Store.HostIdentity().HostID {
		return status, &account.Error{Code: "not_approver"}
	}
	// Copy the newest actual certificate: inactive Subject.Approver summarizes
	// valid certificates and therefore cannot recover the original authority.
	entries := m.roster.Entries(0)
	for i := len(entries) - 1; i >= 0; i-- {
		if entries[i].Cert == nil || entries[i].Cert.Ed25519Pub != ed25519Pub {
			continue
		}
		cert := *entries[i].Cert
		cert.Issuer = "cert:" + ownApproverAccountCert(m.roster, accountPublic(a.ApproverPrivate))
		var signed account.SignedRecord
		signed, err = account.Sign(a.ApproverPrivate, account.Record{Cert: &cert})
		if err != nil {
			return status, err
		}
		trial, _ := account.NewRoster(m.roster.RootPub())
		if err = trial.Extend(entries); err != nil {
			return status, err
		}
		if _, _, err = trial.Append(signed); err != nil {
			return status, err
		}
		var client *AccountClient
		client, err = m.memberClient()
		if err != nil {
			return status, err
		}
		var result AccountAppendResult
		result, err = client.Cert(ctx, signed)
		if err != nil {
			return status, err
		}
		id, _ := account.RecordID(signed.Record)
		if result.RecordID != id {
			return status, &account.Error{Code: "invalid_record"}
		}
		err = m.syncLocked(ctx)
		return status, err
	}
	return status, &account.Error{Code: "unknown_subject"}
}

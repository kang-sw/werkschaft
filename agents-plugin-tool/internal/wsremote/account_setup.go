package wsremote

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"time"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
)

func (m *AccountManager) health(ctx context.Context, relayURL string) (TransportHealth, error) {
	h, err := CheckRelayHealth(ctx, m.opts.HTTPClient, relayURL, "", "")
	if err != nil {
		return h, err
	}
	for _, p := range h.Protocols {
		if p == "ws-remote-relay/v2" {
			return h, nil
		}
	}
	return h, &account.Error{Code: "v2_required"}
}
func (m *AccountManager) newEnrollment(accountID, label string) (account.Enrollment, ed25519.PrivateKey, string, error) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return account.Enrollment{}, nil, "", err
	}
	tokenBytes := make([]byte, 32)
	if _, err = rand.Read(tokenBytes); err != nil {
		return account.Enrollment{}, nil, "", err
	}
	token := base64.RawURLEncoding.EncodeToString(tokenBytes)
	h := m.opts.Store.HostIdentity()
	e := account.Enrollment{AccountID: accountID, HostID: h.HostID, HostLabel: label,
		X25519Pub: base64.RawURLEncoding.EncodeToString(h.PublicKey), Ed25519Pub: accountPublic(priv), TokenHash: account.TokenHash(token)}
	if _, err = account.EnrollmentCanonical(e); err != nil {
		return e, nil, "", err
	}
	return e, priv, token, nil
}
func enrollmentCert(e account.Enrollment, issuer string, approver bool) *account.Cert {
	return &account.Cert{AccountID: e.AccountID, Kind: "host", SubjectID: e.HostID, Label: e.HostLabel,
		X25519Pub: e.X25519Pub, Ed25519Pub: e.Ed25519Pub, Approver: approver, TokenHash: e.TokenHash, Issuer: issuer}
}

// Bootstrap persists credentials before the claim so a lost response or daemon
// restart reuses the same root, certificate and token rather than creating a
// second identity. A successful claim drops the bootstrap token atomically.
func (m *AccountManager) Bootstrap(ctx context.Context, relayURL, bootstrapToken, hostLabel string) (err error) {
	m.op.Lock()
	defer m.op.Unlock()
	defer func() {
		m.publish(err)
		if err == nil {
			m.signal()
		}
	}()
	h, err := m.health(ctx, relayURL)
	if err != nil {
		return err
	}
	a := m.opts.Store.accountState()
	if a.State == "member" || a.State == "enrolling" {
		return &account.Error{Code: "already_claimed"}
	}
	if a.RootPub != "" && a.RelayURL != relayURL {
		return &account.Error{Code: "account_mismatch"}
	}
	if a.RootPub == "" {
		if h.AccountClaimed {
			return &account.Error{Code: "already_claimed"}
		}
		pub, root, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return err
		}
		e, priv, token, err := m.newEnrollment(account.AccountID(pub), hostLabel)
		if err != nil {
			return err
		}
		a = accountStored{State: "unclaimed", AccountID: e.AccountID, RootPub: base64.RawURLEncoding.EncodeToString(pub),
			RelayURL: relayURL, HostToken: token, Enrollment: &e, ApproverPrivate: priv, RootPrivate: root, BootstrapToken: bootstrapToken, BootstrapInstalled: a.BootstrapInstalled && a.BootstrapToken == bootstrapToken, Head: account.Head{Hash: account.ZeroHash}}
		c := m.opts.Store.ServeConfig()
		c.PendingHostToken = token
		if err = m.save(a, &c); err != nil {
			return err
		}
	}
	if a.Enrollment == nil || len(a.RootPrivate) != ed25519.PrivateKeySize {
		return &account.Error{Code: "invalid_record"}
	}
	if bootstrapToken != "" && bootstrapToken != a.BootstrapToken {
		a.BootstrapToken = bootstrapToken
		if err = m.save(a, nil); err != nil {
			return err
		}
	}
	cert, err := account.Sign(a.RootPrivate, account.Record{Cert: enrollmentCert(*a.Enrollment, "root:"+a.RootPub, true)})
	if err != nil {
		return err
	}
	c, err := m.client(a, a.BootstrapToken)
	if err != nil {
		return err
	}
	verifyCtx, cancel := context.WithTimeout(ctx, m.opts.VerifyBudget)
	defer cancel()
	start := m.opts.Now()
	for attempts := 1; ; attempts++ {
		remaining := m.opts.VerifyBudget - m.opts.Now().Sub(start)
		if remaining <= 0 {
			return context.DeadlineExceeded
		}
		probe, stop := context.WithTimeout(verifyCtx, min(15*time.Second, remaining))
		_, err = c.Bootstrap(probe, a.RootPub, cert)
		stop()
		if err == nil || accountErrorCode(err) == "already_claimed" {
			// This also recovers a claim whose response was lost. Authenticate with
			// our staged token and verify every record before promoting credentials.
			return m.syncLocked(ctx)
		}
		code := accountErrorCode(err)
		if code != "unauthorized" && code != "unconfigured" {
			return err
		}
		remaining = m.opts.VerifyBudget - m.opts.Now().Sub(start)
		if remaining <= 0 {
			return context.DeadlineExceeded
		}
		if err = m.opts.Sleep(verifyCtx, min(time.Duration(min(attempts, 5))*time.Second, remaining)); err != nil {
			return err
		}
	}
}

// Enroll posts a pending identity and returns immediately for SAS comparison.
// PollActivation (or the bridge's Run loop) completes activation.
func (m *AccountManager) Enroll(ctx context.Context, relayURL, hostLabel string) (err error) {
	m.op.Lock()
	defer m.op.Unlock()
	defer func() {
		m.publish(err)
		// A lost POST response leaves a persisted enrollment to retry. Wake the
		// running bridge as well as preserving the restart recovery path.
		if m.opts.Store.accountState().State == "enrolling" {
			m.signal()
		}
	}()
	return m.enrollLocked(ctx, relayURL, hostLabel)
}

func (m *AccountManager) enrollLocked(ctx context.Context, relayURL, hostLabel string) (err error) {
	h, err := m.health(ctx, relayURL)
	if err != nil {
		return err
	}
	a := m.opts.Store.accountState()
	if a.State == "member" {
		return &account.Error{Code: "already_claimed"}
	}
	if !h.AccountClaimed {
		if a.RootPub == "" && a.State != "enrolling" {
			if err = m.save(accountStored{State: "unclaimed", RelayURL: relayURL}, nil); err != nil {
				return err
			}
		}
		return &account.Error{Code: "finish_setup_needed"}
	}
	if a.State == "enrolling" {
		if a.RelayURL != relayURL || a.AccountID != h.AccountID {
			return &account.Error{Code: "account_mismatch"}
		}
		m.signal()
		return nil
	}
	if a.RootPub != "" {
		return &account.Error{Code: "already_claimed"}
	}
	e, priv, token, err := m.newEnrollment(h.AccountID, hostLabel)
	if err != nil {
		return err
	}
	id, err := account.EnrollmentID(e)
	if err != nil {
		return err
	}
	a = accountStored{State: "enrolling", AccountID: h.AccountID, RelayURL: relayURL, Enrollment: &e,
		HostToken: token, EnrollmentID: id, ApproverPrivate: priv, ExpiresAt: m.opts.Now().Add(10 * time.Minute)}
	cfg := m.opts.Store.ServeConfig()
	cfg.PendingHostToken = token
	// Persist before the request; identical retry has the same enrollment ID.
	if err = m.save(a, &cfg); err != nil {
		return err
	}
	if err = m.postEnrollment(ctx, a); err != nil {
		return err
	}
	m.signal()
	return nil
}
func (m *AccountManager) postEnrollment(ctx context.Context, a accountStored) error {
	c, err := m.client(a, "")
	if err != nil {
		return err
	}
	out, err := c.Enroll(ctx, *a.Enrollment)
	if err != nil {
		return err
	}
	if out.EnrollmentID != a.EnrollmentID || out.ExpiresAt.IsZero() {
		return &account.Error{Code: "invalid_record"}
	}
	// Never extend beyond the original local 10 minute bound on a relay's word.
	if out.ExpiresAt.Before(a.ExpiresAt) {
		a.ExpiresAt = out.ExpiresAt
	}
	a.EnrollmentPosted = true
	return m.save(a, nil)
}
func (m *AccountManager) PollActivation(ctx context.Context) error {
	attempts := 0
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if m.Status().State == "member" {
			return nil
		}
		err := m.Sync(ctx)
		if err == nil && m.Status().State == "member" {
			return nil
		}
		code := accountErrorCode(err)
		if code != "unauthorized" && code != "unconfigured" && code != "network_or_protocol_error" && code != "timeout" {
			return err
		}
		attempts++
		if err = m.opts.Sleep(ctx, time.Duration(min(attempts, 5))*time.Second); err != nil {
			return err
		}
	}
}
func (m *AccountManager) Sync(ctx context.Context) (err error) {
	m.op.Lock()
	defer m.op.Unlock()
	defer func() { m.publish(err) }()
	return m.syncLocked(ctx)
}
func (m *AccountManager) syncLocked(ctx context.Context) error {
	if err := m.syncRosterLocked(ctx); err != nil {
		return err
	}
	if err := m.reconcileSlotsLocked(ctx); err != nil {
		return err
	}
	return m.reconcileMigrationLocked(ctx)
}

// Pairing runs on the bridge actor and must never call back into that actor.
// It refreshes the roster here and wakes Run for slot reconciliation.
func (m *AccountManager) syncRosterLocked(ctx context.Context) error {
	if m.historyErr != nil {
		return m.historyErr
	}
	a := m.opts.Store.accountState()
	if a.State != "enrolling" && a.State != "member" && !(a.State == "unclaimed" && a.RootPub != "") {
		return &account.Error{Code: "not_member"}
	}
	cfg := m.opts.Store.ServeConfig()
	token := a.HostToken
	c, err := m.client(a, token)
	if err != nil {
		return err
	}
	// Probe before expiry: a certificate accepted just before expiry removes the
	// enrollment, but the member's roster remains readable afterwards.
	out, err := c.Roster(ctx, a.Head.Seq)
	if err != nil {
		if a.State == "enrolling" && !m.opts.Now().Before(a.ExpiresAt) {
			cfg.PendingHostToken = ""
			if e := m.save(accountStored{State: "none"}, &cfg); e != nil {
				return e
			}
			return &account.Error{Code: "enrollment_expired"}
		}
		if a.State == "enrolling" && !a.EnrollmentPosted && accountErrorCode(err) == "unauthorized" {
			if postErr := m.postEnrollment(ctx, a); postErr != nil {
				return postErr
			}
		}
		return err
	}
	failHistory := func(code string) error { m.historyErr = &account.Error{Code: code}; return m.historyErr }
	if out.AccountID != a.AccountID || (a.RootPub != "" && out.RootPub != a.RootPub) {
		return failHistory("account_mismatch")
	}
	pub, err := base64.RawURLEncoding.Strict().DecodeString(out.RootPub)
	if err != nil || account.AccountID(pub) != a.AccountID {
		return failHistory("account_mismatch")
	}
	r, err := account.NewRoster(pub)
	if err != nil {
		return failHistory("invalid_record")
	}
	if err = r.Extend(a.Entries); err != nil {
		m.historyErr = err
		return err
	}
	if err = r.Extend(out.Entries); err != nil {
		m.historyErr = err
		return err
	}
	if r.Head() != out.Head {
		return failHistory("head_mismatch")
	}
	a.RootPub = out.RootPub
	a.Head = r.Head()
	a.Entries = r.Entries(0)
	wasMember := a.State == "member"
	if !wasMember {
		own, ok := r.Subject(accountPublic(a.ApproverPrivate))
		host := m.opts.Store.HostIdentity()
		if !ok || !own.Active || own.SubjectID != host.HostID ||
			own.X25519Pub != base64.RawURLEncoding.EncodeToString(host.PublicKey) ||
			own.TokenHash != account.TokenHash(token) {
			return &account.Error{Code: "not_member"}
		}
		a.State = "member"
		a.BootstrapToken = ""
		a.Enrollment = nil
		a.EnrollmentID = ""
		a.ExpiresAt = time.Time{}
		cfg.TransportKind = TransportDirectRelayWS
		cfg.RelayURL = a.RelayURL
		cfg.HostID = host.HostID
		cfg.HostToken = a.HostToken
		cfg.PendingHostToken = ""
	}
	if wasMember && a.HostToken != "" {
		cfg.TransportKind, cfg.RelayURL, cfg.HostToken = TransportDirectRelayWS, a.RelayURL, a.HostToken
		cfg.PendingHostToken = ""
	}
	a.OwnCertID = ownAccountCert(r, accountPublic(a.ApproverPrivate))
	if err = m.save(a, &cfg); err != nil {
		return err
	}
	if !wasMember {
		return m.connect(ctx)
	}
	return nil
}

// DirectURL keeps the original v1 behavior and capability-gates account calls.
// A v2 token argument is a bootstrap token; claimed v2 relays enroll instead.
func (m *AccountManager) DirectURL(ctx context.Context, relayURL, token, hostLabel string) error {
	h, err := CheckRelayHealth(ctx, m.opts.HTTPClient, relayURL, "", "")
	if err != nil {
		return err
	}
	for _, p := range h.Protocols {
		if p == "ws-remote-relay/v2" {
			if !h.AccountClaimed && token != "" {
				return m.Bootstrap(ctx, relayURL, token, hostLabel)
			}
			return m.Enroll(ctx, relayURL, hostLabel)
		}
	}
	m.op.Lock()
	defer m.op.Unlock()
	a := m.opts.Store.accountState()
	if a.State == "member" || a.State == "enrolling" {
		return &AccountMemberError{}
	}
	cfg := m.opts.Store.ServeConfig()
	if token == "" && relayOrigin(cfg.RelayURL) != relayOrigin(relayURL) {
		cfg.HostToken = ""
	}
	cfg.TransportKind = TransportDirectRelayWS
	cfg.RelayURL = relayURL
	if token != "" {
		cfg.HostToken = token
	}
	if cfg.HostToken == "" {
		return errors.New("wsremote: host token is required")
	}
	if err = m.opts.Store.SetServeConfig(cfg); err != nil {
		return err
	}
	return m.connect(ctx)
}

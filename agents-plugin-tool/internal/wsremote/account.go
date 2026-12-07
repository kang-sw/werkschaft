package wsremote

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"net/http"
	"sync"
	"time"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
)

type AccountOptions struct {
	Store          *BridgeStore
	HTTPClient     *http.Client
	VerifyBudget   time.Duration
	Now            func() time.Time
	Sleep          func(context.Context, time.Duration) error
	OnConnect      func(context.Context, ServeConfig) error
	OnRevokeDevice func(context.Context, PairedDevice) error
	OnMigration    func(context.Context) error
}
type AccountSubjectView struct {
	SubjectID       string `json:"subject_id"`
	Ed25519Pub      string `json:"ed25519_pub"`
	Label           string `json:"label"`
	Kind            string `json:"kind"`
	Approver        bool   `json:"approver"`
	Status          string `json:"status"`
	LastAppendedSeq uint64 `json:"last_appended_seq"`
}
type AccountStatus struct {
	State        string                  `json:"state"`
	AccountID    string                  `json:"account_id"`
	RelayURL     string                  `json:"relay_url"`
	EnrollmentID string                  `json:"enrollment_id,omitempty"`
	SAS          string                  `json:"sas,omitempty"`
	ExpiresAt    *time.Time              `json:"expires_at,omitempty"`
	Subjects     []AccountSubjectView    `json:"subjects"`
	AuthLost     bool                    `json:"auth_lost"`
	LastError    string                  `json:"last_error"`
	HeadSeq      uint64                  `json:"head_seq"`
	Migration    *AccountMigrationStatus `json:"migration,omitempty"`
}
type AccountManager struct {
	op            sync.Mutex
	mu            sync.RWMutex
	opts          AccountOptions
	roster        *account.Roster // op owns evaluation/cache mutations.
	status        AccountStatus
	historyErr    error
	wake          chan struct{}
	meshChanged   func()
	rosterChanged func(*account.Roster, bool)
}

func NewAccountManager(opts AccountOptions) (*AccountManager, error) {
	if opts.Store == nil {
		return nil, errors.New("wsremote: account store is required")
	}
	// Share the deployed relay's configurable budget/default and timing hooks.
	defaults := NewCFDeployRunner(CFDeployOptions{VerifyBudget: opts.VerifyBudget, Now: opts.Now, Sleep: opts.Sleep})
	opts.VerifyBudget, opts.Now, opts.Sleep = defaults.opts.VerifyBudget, defaults.opts.Now, defaults.opts.Sleep
	m := &AccountManager{opts: opts, wake: make(chan struct{}, 1)}
	var err error
	m.roster, err = verifiedAccountRoster(opts.Store.accountState())
	if err != nil {
		return nil, err
	}
	m.publish(nil)
	return m, nil
}
func (m *AccountManager) Status() AccountStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s := m.status
	s.Subjects = append([]AccountSubjectView{}, s.Subjects...)
	s.Migration = m.opts.Store.migrationStatus()
	if s.ExpiresAt != nil {
		t := *s.ExpiresAt
		s.ExpiresAt = &t
	}
	return s
}
func accountSubjectView(s account.Subject) AccountSubjectView {
	status := "inactive"
	if s.Active {
		status = "active"
	}
	if s.Revoked {
		status = "revoked"
	}
	return AccountSubjectView{SubjectID: s.SubjectID, Ed25519Pub: s.Ed25519Pub, Label: s.Label, Kind: s.Kind, Approver: s.Approver, Status: status}
}
func (m *AccountManager) publish(err error) {
	a := m.opts.Store.accountState()
	s := AccountStatus{State: a.State, AccountID: a.AccountID, RelayURL: a.RelayURL, Subjects: []AccountSubjectView{}, LastError: accountErrorCode(err)}
	if a.State == "enrolling" && a.Enrollment != nil {
		s.EnrollmentID = a.EnrollmentID
		s.SAS, _ = account.SAS(*a.Enrollment)
		if !a.ExpiresAt.IsZero() {
			t := a.ExpiresAt
			s.ExpiresAt = &t
		}
	}
	if m.roster != nil {
		s.HeadSeq = m.roster.Head().Seq
		for _, sub := range m.roster.Subjects() {
			view := accountSubjectView(sub)
			view.LastAppendedSeq = m.roster.LastAppendedSeq(sub.Ed25519Pub)
			s.Subjects = append(s.Subjects, view)
		}
	}
	// Refusal is an availability signal. Only verified signed records establish
	// revocation, so never change member state to revoked based on a response.
	s.AuthLost = a.State == "member" && (s.LastError == "unauthorized" || s.LastError == "unconfigured")
	m.mu.Lock()
	m.status = s
	m.mu.Unlock()
}
func (m *AccountManager) save(a accountStored, c *ServeConfig) error {
	if err := m.opts.Store.saveAccount(a, c); err != nil {
		return err
	}
	r, err := verifiedAccountRoster(a)
	if err != nil {
		return err
	}
	m.roster = r
	if m.rosterChanged != nil {
		m.rosterChanged(r, a.State == "member")
	}
	if m.meshChanged != nil {
		m.meshChanged()
	}
	return nil
}
func (m *AccountManager) signal() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}
func (m *AccountManager) client(a accountStored, token string) (*AccountClient, error) {
	return NewAccountClient(a.RelayURL, m.opts.Store.HostIdentity().HostID, token, m.opts.HTTPClient)
}
func (m *AccountManager) memberClient() (*AccountClient, error) {
	a := m.opts.Store.accountState()
	if a.State != "member" || m.roster == nil {
		return nil, &account.Error{Code: "not_member"}
	}
	return m.client(a, a.HostToken)
}
func (m *AccountManager) connect(ctx context.Context) error {
	if m.opts.OnConnect != nil {
		return m.opts.OnConnect(ctx, m.opts.Store.ServeConfig())
	}
	return nil
}
func accountPublic(key ed25519.PrivateKey) string {
	if len(key) != ed25519.PrivateKeySize {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(key.Public().(ed25519.PublicKey))
}

// Run belongs to the bridge lifecycle. Persisted enrollments resume on start;
// both enrollment and roster synchronization stop and join on bridge shutdown.
func (m *AccountManager) Run(ctx context.Context) {
	// A persisted member reconciles even if its first network sync is unavailable.
	m.op.Lock()
	if m.opts.Store.accountState().State == "member" {
		err := m.reconcileSlotsLocked(ctx)
		if err == nil {
			err = m.reconcileMigrationLocked(ctx)
		}
		m.publish(err)
	}
	m.op.Unlock()
	for ctx.Err() == nil {
		s := m.Status()
		if s.State != "enrolling" && s.State != "member" {
			select {
			case <-ctx.Done():
				return
			case <-m.wake:
				continue
			}
		}
		if s.State == "enrolling" {
			_ = m.PollActivation(ctx)
		} else {
			_ = m.Sync(ctx)
		}
		if m.opts.Sleep(ctx, 30*time.Second) != nil {
			return
		}
	}
}

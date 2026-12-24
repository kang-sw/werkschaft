package wsremote

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"reflect"
	"time"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
)

// Account state and keys are Type 2 small mutable state; roster rows are Type 4
// history. Reads use RAM and a mutation appends only its new suffix in one WAL
// commit on the bridge store's held connection. The account value, keys and
// bootstrap tokens are sealed columns (bridge_secrets.go); the roster is public.
const bridgeAccountSchema = `
CREATE TABLE IF NOT EXISTS bridge_account_bootstrap_installed (
 singleton INTEGER PRIMARY KEY CHECK(singleton=1), token TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS bridge_account (
 singleton INTEGER PRIMARY KEY CHECK(singleton=1), value TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS bridge_account_keys (
 singleton INTEGER PRIMARY KEY CHECK(singleton=1),
 approver_private BLOB NOT NULL, root_private BLOB NOT NULL, bootstrap_token TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS bridge_account_roster (
 account_id TEXT NOT NULL, seq INTEGER NOT NULL, value TEXT NOT NULL,
 PRIMARY KEY(account_id,seq));
`

type accountStored struct {
	BootstrapInstalled bool                `json:"-"`
	EnrollmentPosted   bool                `json:"enrollment_posted"`
	State              string              `json:"state"`
	AccountID          string              `json:"account_id"`
	RootPub            string              `json:"root_pub"`
	HostToken          string              `json:"host_token"`
	RelayURL           string              `json:"relay_url"`
	EnrollmentID       string              `json:"enrollment_id"`
	Enrollment         *account.Enrollment `json:"enrollment,omitempty"`
	ExpiresAt          time.Time           `json:"expires_at"`
	OwnCertID          string              `json:"own_cert_id"`
	Head               account.Head        `json:"head"`
	ApproverPrivate    ed25519.PrivateKey  `json:"-"`
	RootPrivate        ed25519.PrivateKey  `json:"-"`
	BootstrapToken     string              `json:"-"`
	Entries            []account.Entry     `json:"-"`
}

func (accountStored) String() string     { return "accountStored{credentials redacted}" }
func (s accountStored) GoString() string { return s.String() }

func cloneAccountState(a accountStored) accountStored {
	a.ApproverPrivate = append(ed25519.PrivateKey(nil), a.ApproverPrivate...)
	a.RootPrivate = append(ed25519.PrivateKey(nil), a.RootPrivate...)
	if a.Enrollment != nil {
		e := *a.Enrollment
		a.Enrollment = &e
	}
	// Entry contains pointers to record bodies; round trips yield owned copies.
	if len(a.Entries) > 0 {
		b, _ := json.Marshal(a.Entries)
		a.Entries = nil
		_ = json.Unmarshal(b, &a.Entries)
	}
	return a
}
func verifiedAccountRoster(a accountStored) (*account.Roster, error) {
	if a.RootPub == "" {
		if len(a.Entries) > 0 || a.Head.Seq > 0 {
			return nil, &account.Error{Code: "head_mismatch"}
		}
		return nil, nil
	}
	pub, err := base64.RawURLEncoding.Strict().DecodeString(a.RootPub)
	if err != nil {
		return nil, &account.Error{Code: "invalid_record"}
	}
	r, err := account.NewRoster(pub)
	if err != nil {
		return nil, err
	}
	if r.AccountID() != a.AccountID {
		return nil, &account.Error{Code: "account_mismatch"}
	}
	if err = r.Extend(a.Entries); err != nil {
		return nil, err
	}
	if r.Head() != a.Head {
		return nil, &account.Error{Code: "head_mismatch"}
	}
	return r, nil
}
func (s *BridgeStore) restoreAccountStore() error {
	ctx := context.Background()
	a := accountStored{State: "none"}
	var sealed []byte
	s.reads.Add(1)
	err := s.conn.QueryRowContext(ctx, "SELECT value FROM bridge_account WHERE singleton=1").Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		if _, err = s.conn.ExecContext(ctx, "DELETE FROM bridge_account_roster"); err != nil {
			return err
		}
		s.account = a
		return nil
	}
	if err != nil {
		return err
	}
	raw, err := s.openText("bridge_account", "value", bridgeSingletonRow, sealed)
	if err != nil {
		return err
	}
	if json.Unmarshal([]byte(raw), &a) != nil {
		return errors.New("wsremote: invalid account state")
	}
	s.reads.Add(1)
	var approver, rootKey, bootstrap, installedRaw []byte
	if err = s.conn.QueryRowContext(ctx, "SELECT approver_private,root_private,bootstrap_token FROM bridge_account_keys WHERE singleton=1").Scan(&approver, &rootKey, &bootstrap); err != nil {
		return err
	}
	if a.ApproverPrivate, err = s.openBlob("bridge_account_keys", "approver_private", bridgeSingletonRow, approver); err != nil {
		return err
	}
	if a.RootPrivate, err = s.openBlob("bridge_account_keys", "root_private", bridgeSingletonRow, rootKey); err != nil {
		return err
	}
	if a.BootstrapToken, err = s.openText("bridge_account_keys", "bootstrap_token", bridgeSingletonRow, bootstrap); err != nil {
		return err
	}
	s.reads.Add(1)
	err = s.conn.QueryRowContext(ctx, "SELECT token FROM bridge_account_bootstrap_installed WHERE singleton=1").Scan(&installedRaw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	installed, err := s.openText("bridge_account_bootstrap_installed", "token", bridgeSingletonRow, installedRaw)
	if err != nil {
		return err
	}
	a.BootstrapInstalled = a.BootstrapToken != "" && installed == a.BootstrapToken
	if a.State != "member" {
		if _, err = s.conn.ExecContext(ctx, "DELETE FROM bridge_account_roster"); err != nil {
			return err
		}
		s.account = a
		return s.recoverAccountCredentials(a, raw)
	}
	accountRaw := raw
	s.reads.Add(1)
	rows, err := s.conn.QueryContext(ctx, "SELECT value FROM bridge_account_roster WHERE account_id=? ORDER BY seq", a.AccountID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err = rows.Scan(&raw); err != nil {
			return err
		}
		var e account.Entry
		if json.Unmarshal([]byte(raw), &e) != nil {
			return errors.New("wsremote: invalid account roster")
		}
		a.Entries = append(a.Entries, e)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if _, err = verifiedAccountRoster(a); err != nil {
		return err
	}
	if err = rows.Close(); err != nil {
		return err
	}
	s.account = a
	return s.recoverAccountCredentials(a, accountRaw)
}

// Older writers only know bridge_serve. Account-owned credentials survive their
// disconnect and credential edits; reconcile the legacy projection at startup.
func (s *BridgeStore) recoverAccountCredentials(a accountStored, raw string) error {
	var fields map[string]json.RawMessage
	_ = json.Unmarshal([]byte(raw), &fields)
	if _, present := fields["host_token"]; !present {
		token := s.serve.PendingHostToken
		if a.State == "member" {
			token = s.serve.HostToken
		}
		// Backfill pre-bridge records only when the signed identity binds it.
		if a.Enrollment != nil && a.Enrollment.TokenHash == account.TokenHash(token) {
			a.HostToken = token
		} else if a.State == "member" {
			r, err := verifiedAccountRoster(a)
			if err != nil {
				return err
			}
			if own, ok := r.Subject(accountPublic(a.ApproverPrivate)); ok && own.TokenHash == account.TokenHash(token) {
				a.HostToken = token
			}
		}
	}
	c := s.serve
	if a.State == "member" && a.HostToken != "" {
		c.TransportKind, c.RelayURL, c.HostToken = TransportDirectRelayWS, a.RelayURL, a.HostToken
		c.PendingHostToken = ""
	} else if a.HostToken != "" {
		c.PendingHostToken = a.HostToken
	}
	return s.saveAccount(a, &c)
}
func (s *BridgeStore) accountState() accountStored {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneAccountState(s.account)
}

// saveAccount atomically checkpoints the root pin, enrollment/keys and optional
// serve credential transition. Leave deletes its roster in the same transaction;
// rejoining verifies the complete history against the account ID again.
func (s *BridgeStore) saveAccount(a accountStored, serve *ServeConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	if a.State == "" {
		a.State = "none"
	}
	switch a.State {
	case "none", "unclaimed", "enrolling", "member":
	default:
		return errors.New("wsremote: invalid account state")
	}
	if _, err := verifiedAccountRoster(a); err != nil {
		return err
	}
	prefix := uint64(0)
	if a.AccountID != "" && a.AccountID == s.account.AccountID {
		prefix = s.account.Head.Seq
		if a.Head.Seq < prefix || len(a.Entries) < int(prefix) ||
			(prefix > 0 && !reflect.DeepEqual(a.Entries[:int(prefix)], s.account.Entries)) {
			return &account.Error{Code: "head_mismatch"}
		}
	}
	c := s.serve
	if serve != nil {
		c = *serve
		if c.HostID == "" {
			c.HostID = s.host.HostID
		}
		if c.HostID != s.host.HostID {
			return errors.New("wsremote: account host differs from identity")
		}
		if err := validateBridgeConfig(c); err != nil {
			return err
		}
	}
	if reflect.DeepEqual(a, s.account) && c == s.serve {
		return nil
	}
	raw, err := json.Marshal(a)
	if err != nil {
		return errors.New("wsremote: invalid account state")
	}
	if err = s.delta(func(tx *sql.Tx) error {
		if err := s.writeMeshBinding(tx, a); err != nil {
			return err
		}
		value, e := s.sealText("bridge_account", "value", bridgeSingletonRow, string(raw))
		if e != nil {
			return e
		}
		if _, e = tx.Exec("INSERT INTO bridge_account VALUES(1,?) ON CONFLICT(singleton) DO UPDATE SET value=excluded.value", value); e != nil {
			return e
		}
		// sealBlob keeps an absent key a zero-length BLOB, never NULL.
		approver, e := s.sealBlob("bridge_account_keys", "approver_private", bridgeSingletonRow, a.ApproverPrivate)
		if e != nil {
			return e
		}
		rootKey, e := s.sealBlob("bridge_account_keys", "root_private", bridgeSingletonRow, a.RootPrivate)
		if e != nil {
			return e
		}
		bootstrap, e := s.sealText("bridge_account_keys", "bootstrap_token", bridgeSingletonRow, a.BootstrapToken)
		if e != nil {
			return e
		}
		if _, e = tx.Exec("INSERT INTO bridge_account_keys VALUES(1,?,?,?) ON CONFLICT(singleton) DO UPDATE SET approver_private=excluded.approver_private,root_private=excluded.root_private,bootstrap_token=excluded.bootstrap_token",
			approver, rootKey, bootstrap); e != nil {
			return e
		}
		if a.BootstrapInstalled {
			installed, e := s.sealText("bridge_account_bootstrap_installed", "token", bridgeSingletonRow, a.BootstrapToken)
			if e != nil {
				return e
			}
			if _, e = tx.Exec("INSERT INTO bridge_account_bootstrap_installed VALUES(1,?) ON CONFLICT(singleton) DO UPDATE SET token=excluded.token", installed); e != nil {
				return e
			}
		} else if _, e := tx.Exec("DELETE FROM bridge_account_bootstrap_installed"); e != nil {
			return e
		}
		if a.State == "none" {
			if _, e := tx.Exec("DELETE FROM bridge_account_roster WHERE account_id=?", s.account.AccountID); e != nil {
				return e
			}
		}
		for _, entry := range a.Entries {
			if entry.Seq <= prefix {
				continue
			}
			value, e := json.Marshal(entry)
			if e != nil {
				return e
			}
			if _, e = tx.Exec("INSERT INTO bridge_account_roster VALUES(?,?,?)", a.AccountID, entry.Seq, string(value)); e != nil {
				return e
			}
		}
		if c != s.serve {
			return s.writeBridgeConfig(tx, c)
		}
		return nil
	}); err != nil {
		return err
	}
	s.publishMeshBinding(a)
	s.account = cloneAccountState(a)
	s.serve = c
	return nil
}

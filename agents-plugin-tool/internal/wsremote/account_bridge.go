package wsremote

import "context"

// RelayAccountHealth is additive: a v1 relay leaves all four fields at their
// zero values and retains CheckRelayHealth's original health/auth behavior.
type RelayAccountHealth struct {
	Protocols      []string `json:"protocols,omitempty"`
	RelayVersion   int      `json:"relay_version,omitempty"`
	AccountClaimed bool     `json:"account_claimed"`
	AccountID      string   `json:"account_id"`
}

func (b *Bridge) initAccount() error {
	var err error
	cf := b.deploy.opts
	b.account, err = NewAccountManager(AccountOptions{Store: b.opts.Store, HTTPClient: b.opts.HTTPClient,
		VerifyBudget: cf.VerifyBudget, Now: cf.Now, Sleep: cf.Sleep,
		OnMigration: b.migrationReady,
		OnRevokeDevice: func(ctx context.Context, d PairedDevice) error {
			return b.call(ctx, func() error { return b.deletePairedDevice(d) })
		}, OnConnect: func(ctx context.Context, c ServeConfig) error {
			return b.call(ctx, func() error { return b.resetRemote(c) })
		}})
	return err
}
func (b *Bridge) Account() *AccountManager { return b.account }

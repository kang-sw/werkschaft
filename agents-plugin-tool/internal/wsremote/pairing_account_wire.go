package wsremote

import account "github.com/kang-sw/devenv/internal/wsremoteaccount"

// PairClientAccount accompanies the legacy payload without changing its Go
// field count or the bytes sent by clients that have no account identity.
type PairClientAccount struct{ DeviceEd25519Pub []byte }

type PairReplyAccount struct {
	AccountID  string               `json:"account_id"`
	RootPub    string               `json:"root_pub"`
	RelayURL   string               `json:"relay_url"`
	DeviceCert account.SignedRecord `json:"device_cert"`
}

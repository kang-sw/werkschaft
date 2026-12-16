package wslockremote

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

// IdentityFingerprint binds evidence to a profile configuration, never to a
// shared queue. Only connection and worker-location fields participate; tuning
// edits leave evidence valid. Values retain their configured spelling so an
// unresolved SSH alias or path change invalidates conservatively. Only the
// digest is published; endpoint configuration remains local.
func (p Profile) IdentityFingerprint() string {
	data, _ := json.Marshal(struct {
		Host, User                              string
		Port                                    int
		RemoteRoot, RemoteBinPath, IdentityFile string
	}{p.Host, p.User, p.Port, p.RemoteRoot, p.RemoteBinPath, p.IdentityFile})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

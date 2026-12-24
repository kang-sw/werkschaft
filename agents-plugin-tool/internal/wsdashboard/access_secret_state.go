package wsdashboard

import (
	"fmt"
	"path/filepath"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
)

const secretRevalidateWindow = 2 * time.Second

type secretState struct {
	secret    string
	err       error
	checkedAt time.Time
}

func (d *Daemon) secretClock() time.Time {
	if d.secretNow != nil {
		return d.secretNow()
	}
	return time.Now()
}

// tokenMu protects validation as well as publication: concurrent requests at
// the window boundary perform one validation, and never race a local mint.
func (d *Daemon) readSecretState(name string, tokenMuHeld bool) (string, error) {
	if !tokenMuHeld {
		d.tokenMu.Lock()
		defer d.tokenMu.Unlock()
		if cached, ok := d.secretStates[name]; ok && d.secretClock().Sub(cached.checkedAt) < secretRevalidateWindow {
			return cached.secret, cached.err
		}
	}
	secret, err := d.readSecretFile(name, tokenMuHeld)
	if err == nil && secret != "" {
		d.tightenSecretFileOnceLocked(name)
	}
	d.rememberSecret(name, secret, err)
	return secret, err
}

// tightenSecretFileOnceLocked tightens an existing secret file's permissions at
// most once per daemon per filename. Caller holds tokenMu. It marks the file
// attempted before calling restrict so repeated revalidations never retry
// SetNamedSecurityInfo or spam warnings on persistent failures.
func (d *Daemon) tightenSecretFileOnceLocked(name string) {
	if d.secretRestricted[name] {
		return
	}
	if d.secretRestricted == nil {
		d.secretRestricted = make(map[string]bool)
	}
	d.secretRestricted[name] = true
	restrictFn := d.secretRestrict
	if restrictFn == nil {
		restrictFn = wscred.RestrictPrivateFile
	}
	if err := restrictFn(filepath.Join(d.dir, name)); err != nil && d.log != nil {
		fmt.Fprintf(d.log, "dashboard: restrict %s permissions: %v\n", name, err)
	}
}

// rememberSecret is called under tokenMu, including after a successful mint.
func (d *Daemon) rememberSecret(name, secret string, err error) {
	if d.secretStates == nil {
		d.secretStates = make(map[string]secretState)
	}
	d.secretStates[name] = secretState{secret: secret, err: err, checkedAt: d.secretClock()}
}

package wsdashboard

import "time"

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
	d.rememberSecret(name, secret, err)
	return secret, err
}

// rememberSecret is called under tokenMu, including after a successful mint.
func (d *Daemon) rememberSecret(name, secret string, err error) {
	if d.secretStates == nil {
		d.secretStates = make(map[string]secretState)
	}
	d.secretStates[name] = secretState{secret: secret, err: err, checkedAt: d.secretClock()}
}

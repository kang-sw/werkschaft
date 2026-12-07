package wsremote

import (
	"errors"
	"net/http"
	"time"
)

// A relay outage must not turn the actor's one-second retry tick into a
// sustained HTTP poll. These deadlines are process-local and perform no I/O.
const relayIdlePollInterval = 30 * time.Second

func relayPollDelay(err error, responsive time.Duration) time.Duration {
	code := accountErrorCode(err)
	var api *APIError
	var accountHTTP *AccountHTTPError
	if code == "quota_exceeded" || code == "rate_limited" || code == "store_error" ||
		errors.As(err, &api) && api.StatusCode == http.StatusTooManyRequests ||
		errors.As(err, &accountHTTP) && accountHTTP.StatusCode == http.StatusTooManyRequests {
		return max(responsive, relayIdlePollInterval)
	}
	return responsive
}

// A failed pause fetch is an account HTTP poll too. Keep reconnect wakeups
// from bypassing the relay's quota/storage cooldown.
func (e *MeshEngine) failedPoll(err error) {
	e.failed()
	if delay := relayPollDelay(err, 0); delay > 0 {
		at := e.bridge.opts.Now().Add(delay)
		if e.nextRetry.Before(at) {
			e.nextRetry = at
		}
	}
}

func (b *Bridge) hasActivePairing() bool {
	s := b.opts.Store
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, choice := range s.pairingScopes {
		if choice.ExpiresAt.After(b.opts.Now()) {
			return true
		}
	}
	return false
}

func (b *Bridge) pairingRecoveryDelay(err error) time.Duration {
	delay := relayIdlePollInterval
	// Fast polling is useful only while an active pairing request succeeds.
	if err == nil && b.hasActivePairing() {
		delay = time.Second
	}
	return relayPollDelay(err, delay)
}

func (b *Bridge) recoverPairing() {
	if b.pairing == nil {
		b.recoverPairs = false
		return
	}
	// Reconnect notifications share the same deadline as retry ticks.
	if b.opts.Now().Before(b.pairRecoveryAt) {
		b.recoverPairs = true
		return
	}
	err := b.pairing.RecoverPending(b.ctx)
	b.recoverPairs = err != nil || b.hasActivePairing()
	b.pairRecoveryAt = b.opts.Now().Add(b.pairingRecoveryDelay(err))
	if err != nil {
		b.warn("remote pairing recovery failed")
	}
}

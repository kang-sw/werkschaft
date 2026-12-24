package wssecret

import (
	"errors"
	"strings"
)

// Typed failures. Test them with errors.Is; every message names files, key
// ids, and protector names only, never key, plaintext, or ciphertext bytes.
var (
	// ErrAbsent reports that no keyring file exists yet. Open returns it
	// with a usable handle; Sealer returns it because reads never mint.
	ErrAbsent = errors.New("wssecret: keyring absent")
	// ErrKeyMismatch reports sealed data written under a different keyring.
	ErrKeyMismatch = errors.New("wssecret: sealed with a different keyring")
	// ErrAuthFailed reports sealed data that is malformed, truncated, or
	// fails authentication (corruption or tampering).
	ErrAuthFailed = errors.New("wssecret: authentication failed")
	// ErrIdentityUnavailable reports that the machine identity a keyring
	// was wrapped under cannot be read on this host.
	ErrIdentityUnavailable = errors.New("wssecret: machine identity unavailable")
	// ErrKeyringUnreadable reports a keyring file that exists but cannot be
	// parsed or unwrapped (another machine, a reset DPAPI profile, a changed
	// machine identity, or corruption). The file is never replaced.
	ErrKeyringUnreadable = errors.New("wssecret: keyring unreadable")
	// ErrMintRefused reports that no keyring exists but sealed stores do, so
	// minting a replacement would orphan them.
	ErrMintRefused = errors.New("wssecret: keyring mint refused")
)

// keyringError is a typed failure bound to the keyring path. kind is one of
// the sentinels above; cause, when set, is an I/O or system error that never
// carries secret bytes.
type keyringError struct {
	kind   error
	path   string
	reason string
	cause  error
}

func (e *keyringError) Error() string {
	var b strings.Builder
	b.WriteString(e.kind.Error())
	if e.path != "" {
		b.WriteString(": ")
		b.WriteString(e.path)
	}
	if e.reason != "" {
		b.WriteString(" (")
		b.WriteString(e.reason)
		b.WriteString(")")
	}
	if e.cause != nil {
		b.WriteString(": ")
		b.WriteString(e.cause.Error())
	}
	return b.String()
}

func (e *keyringError) Is(target error) bool { return target == e.kind }

func (e *keyringError) Unwrap() error { return e.cause }

func newError(kind error, path, reason string, cause error) error {
	return &keyringError{kind: kind, path: path, reason: reason, cause: cause}
}

// refusedError marks a registry refusal (a *sealedStoreError) as
// ErrMintRefused while keeping its text and I/O causes.
type refusedError struct {
	path  string
	cause error
}

func (e *refusedError) Error() string { return e.cause.Error() }

func (e *refusedError) Is(target error) bool { return target == ErrMintRefused }

func (e *refusedError) Unwrap() error { return e.cause }

// recoveryError is a store failure that needs operator action.
type recoveryError struct {
	store string
	path  string
	cause error
}

func (e *recoveryError) Error() string {
	var b strings.Builder
	if e.store != "" {
		b.WriteString(e.store)
		b.WriteString(": ")
	}
	b.WriteString(e.cause.Error())
	b.WriteString("; the sealed data is left untouched")
	if e.path != "" {
		b.WriteString(" (keyring ")
		b.WriteString(e.path)
		b.WriteString(")")
	}
	b.WriteString(". If the keyring cannot be restored from the machine and user profile that wrote it, stop the daemon and run `ws-mcp credential reset-keyring` to list the files it would move aside, then `ws-mcp credential reset-keyring --confirm`; afterwards sign in and re-pair again")
	return b.String()
}

func (e *recoveryError) Unwrap() error { return e.cause }

// RecoveryError wraps err with the operator guidance for unopenable sealed
// data when err is one of this package's typed failures (ErrAbsent while the
// store is sealed, ErrKeyMismatch, ErrAuthFailed, ErrIdentityUnavailable,
// ErrKeyringUnreadable, ErrMintRefused). store names the affected store for
// the message. Other errors, and nil, are returned unchanged. The result still
// satisfies errors.Is for the original sentinel.
func RecoveryError(store string, err error) error {
	if err == nil {
		return nil
	}
	var already *recoveryError
	if errors.As(err, &already) {
		return err
	}
	typed := false
	for _, kind := range []error{ErrAbsent, ErrKeyMismatch, ErrAuthFailed, ErrIdentityUnavailable, ErrKeyringUnreadable, ErrMintRefused} {
		if errors.Is(err, kind) {
			typed = true
			break
		}
	}
	if !typed {
		return err
	}
	out := &recoveryError{store: store, cause: err}
	var ke *keyringError
	var re *refusedError
	switch {
	case errors.As(err, &ke):
		out.path = ke.path
	case errors.As(err, &re):
		out.path = re.path
	}
	return out
}

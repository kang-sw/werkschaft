package wsdashboard

import (
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/kang-sw/devenv/internal/wshttpauth"
)

// ws/curl's binding to one pinned HTTP auth slot (http_auth.go). Every
// managed destination, alias, and redirect refusal comes from the daemon's
// HTTP auth service; nothing here names a provider host.

var errCurlManagedConnect = errors.New("CONNECT cannot be sent to an HTTP auth slot's target; its path scope would not apply")

// curlManagedProvider is the managed_provider metadata of a pinned slot: the
// provider whose key a linked slot sends (openrouter), or http_auth:<immutable slot ID>.
func curlManagedProvider(s wshttpauth.Slot) string {
	if s.Linked {
		return wshttpauth.ProviderOpenRouter
	}
	return "http_auth:" + s.ID
}

// curlManagedAuthority rewrites u's authority to the slot target's canonical
// form (lowercase host, default port omitted). Matches already proved the
// same host and effective port, so this only normalizes spelling such as
// OPENROUTER.AI:443 to the wire Host the slot names.
func curlManagedAuthority(u *url.URL, s wshttpauth.Slot) error {
	target, err := url.Parse(s.TargetURL)
	if err != nil || target.Host == "" || !strings.EqualFold(target.Scheme, u.Scheme) || curlURLPort(target) != curlURLPort(u) {
		return errHTTPAuthChanged
	}
	u.Host = target.Host
	return nil
}

// curlManagedError names the pinned slot in a managed request's failure. The
// label carries the slot's validated name and immutable ID only; the message
// is still masked by the request's redactor afterwards.
func curlManagedError(t *httpAuthTarget, err error) error {
	if t == nil || err == nil {
		return err
	}
	label := httpAuthLabel(t.slot)
	if strings.Contains(err.Error(), label) {
		return err
	}
	return fmt.Errorf("HTTP auth slot %s: %s", label, err.Error())
}

// curlManagedFailure prefers the pin's own refusal (a revoked grant, a closed
// session gate, an edited or deleted slot) over the fixed fallback, so a
// managed failure says why without quoting transport-controlled text.
func curlManagedFailure(t *httpAuthTarget, fallback error) error {
	if t == nil {
		return fallback
	}
	if err := t.authorize(); err != nil {
		return curlManagedError(t, err)
	}
	return curlManagedError(t, fallback)
}

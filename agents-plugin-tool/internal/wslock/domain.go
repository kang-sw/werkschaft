package wslock

import (
	"fmt"
	"os/exec"

	"github.com/google/uuid"
)

// StartDomainOptions configures optional platform containment and QoS settings
// for StartDomainWithOptions. Zero values select conservative defaults
// (CPUAffinityAuto, strict no-breakaway, unset MaxCPUCount).
type StartDomainOptions struct {
	CPUAffinity  string
	JobBreakaway bool
	MaxCPUCount  int
}

// StartDomain starts cmd as a contained supervisor with default options. The
// caller supplies a canonical UUID and gates payload execution until lock
// acquisition succeeds.
func StartDomain(cmd *exec.Cmd, id string) (Domain, error) {
	d, _, err := StartDomainWithOptions(cmd, id, StartDomainOptions{})
	return d, err
}

// StartDomainWithOptions starts cmd as a contained supervisor using opts. The
// returned notice is non-empty when an optional QoS fallback or breakaway
// boundary notice applies; failure to establish core containment returns an
// error.
func StartDomainWithOptions(cmd *exec.Cmd, id string, opts StartDomainOptions) (Domain, string, error) {
	parsed, err := uuid.Parse(id)
	if err != nil || parsed.String() != id {
		return nil, "", fmt.Errorf("wslock: domain ID must be a canonical UUID: %q", id)
	}
	return startDomainWithOptions(cmd, id, opts)
}

// OpenDomain opens the OS containment domain for an identity from a lock record.
func OpenDomain(identity Identity) (Domain, error) {
	d, err := openDomain(identity)
	return d, classifyAccessDenied(err)
}

// InitializeSupervisor establishes platform supervisor duties before payloads.
func InitializeSupervisor() error { return initializeSupervisor() }

type domainNotifier interface {
	Notices() <-chan string
}

// DomainNotices returns an optional buffered channel delivering asynchronous
// runtime notices from d (for example, Windows descendant EcoQoS fallback
// notices). Returns nil on platforms or domains that emit no async notices.
func DomainNotices(d Domain) <-chan string {
	if notifier, ok := d.(domainNotifier); ok {
		return notifier.Notices()
	}
	return nil
}

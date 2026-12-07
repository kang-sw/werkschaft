package wslock

import (
	"fmt"
	"os/exec"

	"github.com/google/uuid"
)

// StartDomain starts cmd as a contained supervisor. The caller supplies a
// canonical UUID and gates payload execution until lock acquisition succeeds.
func StartDomain(cmd *exec.Cmd, id string) (Domain, error) {
	parsed, err := uuid.Parse(id)
	if err != nil || parsed.String() != id {
		return nil, fmt.Errorf("wslock: domain ID must be a canonical UUID: %q", id)
	}
	return startDomain(cmd, id)
}

// OpenDomain opens the OS containment domain for an identity from a lock record.
func OpenDomain(identity Identity) (Domain, error) {
	d, err := openDomain(identity)
	return d, classifyAccessDenied(err)
}

// InitializeSupervisor establishes platform supervisor duties before payloads.
func InitializeSupervisor() error { return initializeSupervisor() }

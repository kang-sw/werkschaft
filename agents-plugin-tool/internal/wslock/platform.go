package wslock

import "context"

// Liveness is deliberately three-valued: uncertainty never authorizes fencing.
type Liveness uint8

const (
	Unknown Liveness = iota
	Alive
	Dead
)

// Identity stores raw OS values; start times must never travel through floats.
type Identity struct {
	PID       int    `json:"pid"`
	Start     uint64 `json:"start"`
	Boot      string `json:"boot"`
	Namespace uint64 `json:"namespace"`
	Domain    string `json:"domain"`
}

// Domain contains a separately launched supervisor and its descendants.
// The controller stays outside the domain so it can publish done after emptiness.
type Domain interface {
	Identity() Identity
	Probe() Liveness
	Empty() (bool, error)
	Fence(context.Context) error
	Close() error
}

// Platform contract, implemented by build-tagged files:
// startDomain(cmd *exec.Cmd, id string) (Domain, error)
// openDomain(identity Identity) (Domain, error)
// localFilesystem(path string) error
// defaultRoot() (string, error)
// bootIdentity() (string, uint64, error)
// monotonicNow() time.Duration
// openReadFile(path string) (*os.File, error)
// createPublication(path string) (*os.File, error)
// publishFile(file *os.File, target string) error
// touchFile(file *os.File) error
// directoryNames(file *os.File) ([]string, error)
// gateScans() int

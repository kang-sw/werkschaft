package wsmeta

import (
	"errors"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// The daemon store and the process-local fallback use the same limits.
const (
	GeneratedPathGrantTTL            = 24 * time.Hour
	MaxGeneratedPathGrantsPerSession = 64
	GeneratedPathGrantPruneBatch     = 128
)

var (
	// ErrGeneratedPathMissing also covers expired grants and other sessions' paths.
	ErrGeneratedPathMissing  = errors.New("generated path grant missing")
	ErrGeneratedPathConsumed = errors.New("generated path grant already consumed")
)

// GeneratedPathKey identifies a capability, including its exact normalized path.
type GeneratedPathKey struct {
	SessionKey string
	Path       string
}

// GeneratedPathGrant binds one reserved cache artifact to its creation identity.
type GeneratedPathGrant struct {
	Path string
	Kind string
	ID   wsstate.FileID
}

// Valid permits a zero volume serial, but an unknown inode or file index cannot
// establish identity after a restart.
func (g GeneratedPathGrant) Valid() bool {
	return g.Path != "" && g.ID.Index != 0 && (g.Kind == "review" || g.Kind == "report" || g.Kind == "prompt")
}

package mcp

import (
	"context"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

// GrantGeneratedPaths atomically upserts the newest eligible reservations for
// one session and returns keys absent after pruning and capacity eviction.
// ConsumeGeneratedPath claims exactly once before any target I/O. The store
// distinguishes expired or absent grants from unexpired consumed tombstones.
type generatedPathTokenStore interface {
	GrantGeneratedPaths(context.Context, string, []wsmeta.GeneratedPathGrant) ([]wsmeta.GeneratedPathKey, error)
	ConsumeGeneratedPath(context.Context, wsmeta.GeneratedPathKey) (wsmeta.GeneratedPathGrant, error)
}

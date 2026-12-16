package wsagent

import (
	"context"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wscompact"
)

const summaryProbeTimeout = 12 * time.Second

// Keep the optional discovery path separate from the supervisor's turn API.
type summaryWindowPool interface {
	summaryWindowCache() *wscompact.WindowCache
	probeSummaryWindow(context.Context, AcquireSpec) (int64, error)
}

func summaryWindowKey(spec AcquireSpec) wscompact.WindowKey {
	return wscompact.WindowKey{Harness: spec.Harness, Provider: spec.Provider, Model: spec.Model}
}

func summaryWindow(ctx context.Context, pool SupervisorPool, spec AcquireSpec) int {
	return resolveSummaryWindow(ctx, pool, spec).Effective
}

func resolveSummaryWindow(ctx context.Context, pool SupervisorPool, spec AcquireSpec) wscompact.WindowResolution {
	key := summaryWindowKey(spec)
	source, ok := pool.(summaryWindowPool)
	if !ok {
		return wscompact.WindowResolution{Effective: wscompact.DefaultFoldWindow(key), Source: "fallback"}
	}
	ctx, cancel := context.WithTimeout(ctx, summaryProbeTimeout)
	defer cancel()
	return source.summaryWindowCache().ResolveWindow(ctx, key, func(ctx context.Context) (int64, error) {
		return source.probeSummaryWindow(ctx, spec)
	})
}

func tightenSummaryWindow(pool SupervisorPool, spec AcquireSpec, limitTokens int) {
	if source, ok := pool.(summaryWindowPool); ok {
		source.summaryWindowCache().Tighten(summaryWindowKey(spec), limitTokens)
	}
}

func (p *EphemeralPool) summaryWindowCache() *wscompact.WindowCache {
	return &p.windows
}

func (p *EphemeralPool) probeSummaryWindow(ctx context.Context, spec AcquireSpec) (int64, error) {
	if err := p.ctx.Err(); err != nil {
		return 0, err
	}
	harness := strings.TrimSpace(spec.Harness)
	backend, err := p.backendFor(harness)
	if err != nil {
		return 0, err
	}
	if metadata, ok := backend.(interface {
		summaryContextWindow(context.Context, string, string) int64
	}); ok {
		ctx, cancel := p.deriveCallContext(ctx, 0)
		defer cancel()
		window := metadata.summaryContextWindow(ctx, spec.Provider, spec.Model)
		return window, ctx.Err()
	}
	if builtinRegistration(harness).ProcessKind == ProcessDurable {
		// A replacement without metadata support cannot discover a window
		// from the in-process inference response.
		return 0, nil
	}

	// runTurn publishes the live window directly. Keep the resolved slot
	// (including implicit default admission) and bound even a blocked Send.
	_, err = p.Execute(ctx, EphemeralRequest{
		Acquire:              spec,
		Prompt:               "Reply with OK only.",
		Attribution:          EphemeralAttribution{Role: "compaction-window-probe"},
		ResponseStartTimeout: summaryProbeTimeout,
	})
	return 0, err
}

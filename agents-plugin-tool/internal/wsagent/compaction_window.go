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

type summaryWindowMetadata interface {
	summaryContextWindow(context.Context, string, string) int64
}

func summaryWindowKey(spec AcquireSpec) wscompact.WindowKey {
	harness := strings.TrimSpace(spec.Harness)
	if SharedSummaryCatalog(harness) {
		if id := openRouterModelID(spec.Provider, spec.Model); id != "" {
			return wscompact.WindowKey{Harness: harness, Model: "openrouter/" + id}
		}
	}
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
	cache := source.summaryWindowCache()
	window := cache.ResolveWindow(ctx, key, func(ctx context.Context) (int64, error) {
		return source.probeSummaryWindow(ctx, spec)
	})
	// A failed probe consumes the one lifetime attempt. Only retry the
	// public catalog (subject to its own backoff), never the inference.
	// Observe preserves the ceiling already learned by Tighten.
	if window.Observed == 0 && SharedSummaryCatalog(key.Harness) && ctx.Err() == nil {
		if p, ok := source.(interface {
			recoverPiWindow(context.Context, wscompact.WindowKey)
		}); ok {
			p.recoverPiWindow(ctx, key)
			window = cache.ResolveWindow(ctx, key, nil)
		}
	}
	return window
}

func tightenSummaryWindow(pool SupervisorPool, spec AcquireSpec, limitTokens int) {
	if source, ok := pool.(summaryWindowPool); ok {
		source.summaryWindowCache().Tighten(summaryWindowKey(spec), limitTokens)
	}
}

func (p *EphemeralPool) summaryWindowCache() *wscompact.WindowCache {
	return &p.windows
}

func (p *EphemeralPool) recoverPiWindow(ctx context.Context, key wscompact.WindowKey) {
	if openRouterModelID(key.Provider, key.Model) == "" || p.ctx.Err() != nil {
		return
	}
	backend, _ := p.backendFor(key.Harness)
	pi, ok := backend.(summaryWindowMetadata)
	if !ok {
		return
	}
	ctx, cancel := p.deriveCallContext(ctx, 0)
	defer cancel()
	if window := pi.summaryContextWindow(ctx, key.Provider, key.Model); window > 0 && ctx.Err() == nil {
		p.windows.Observe(key, window)
	}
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
	if metadata, ok := backend.(summaryWindowMetadata); ok {
		ctx, cancel := p.deriveCallContext(ctx, 0)
		defer cancel()
		window := metadata.summaryContextWindow(ctx, spec.Provider, spec.Model)
		if window > 0 || ctx.Err() != nil {
			return window, ctx.Err()
		}
	}
	if builtinRegistration(harness).ProcessKind == ProcessDurable {
		// A durable backend cannot discover a missing window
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

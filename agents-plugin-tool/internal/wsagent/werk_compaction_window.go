package wsagent

import (
	"context"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
)

// summaryContextWindow loads only the requested model's provider catalog.
// Inference responses do not carry the window, and Choices fans out to
// unrelated providers.
func (b WerkBackend) summaryContextWindow(ctx context.Context, provider, model string) int64 {
	provider, model = strings.TrimSpace(provider), strings.TrimSpace(model)
	if ctx.Err() != nil || model == "" {
		return 0
	}
	if wsconfig.IsLocalWerkProvider(provider) {
		return b.resolveLocalWindow(ctx, provider, model)
	}
	if provider == "" {
		provider = wsconfig.WerkDefaultProvider
	}
	id := wscred.ProviderID(provider)
	if id != wscred.ProviderOpenAI && id != wscred.ProviderOpenRouter {
		return 0
	}
	if window := b.providerContextWindow(provider, model); window > 0 {
		return window
	}

	var models []ModelChoice
	var err error
	if id == wscred.ProviderOpenAI {
		catalog, ok := b.credentials.(openAIModelCatalog)
		// The catalog authenticates this account. The picker status check
		// would additionally enumerate credentials for every provider.
		if !ok {
			return 0
		}
		models, err = b.openAIChoices(ctx, catalog)
	} else {
		models, _, err = b.openRouterChoices(ctx)
	}
	if err != nil || ctx.Err() != nil {
		return 0
	}
	for _, choice := range models {
		if choice.ID == model {
			return choice.contextWindow
		}
	}
	return 0
}

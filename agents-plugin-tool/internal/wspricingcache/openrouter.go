package wspricingcache

import (
	"context"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wspricing"
)

// openRouterCatalogURL is the fixed, unfiltered public model listing. It is
// deliberately independent of the voice catalog query/filter and sends no
// credentials.
const openRouterCatalogURL = wspricing.OpenRouterModelsURL

// openRouterStore is optional so legacy Store fakes that only implement the
// models.dev cache remain usable. When absent, OpenRouter refresh stays
// in-memory with stale-cache fallback and no persistence.
type openRouterStore interface {
	LoadOpenRouterPricingCatalog(context.Context) (wsmeta.PricingCatalogCache, bool, error)
	SaveOpenRouterPricingCatalog(context.Context, wsmeta.PricingCatalogCache) error
}

func openRouterRefreshSource(store openRouterStore) refreshSource {
	src := refreshSource{
		url:   openRouterCatalogURL,
		parse: wspricing.ParseOpenRouter,
	}
	if store != nil {
		src.load = store.LoadOpenRouterPricingCatalog
		src.save = store.SaveOpenRouterPricingCatalog
	}
	return src
}

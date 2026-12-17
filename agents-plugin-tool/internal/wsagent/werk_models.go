package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
)

// werkEfforts is the unlearned picker catalog; provider/model capabilities narrow it.
var werkEfforts = []string{"off", "minimal", "low", "medium", "high", "xhigh"}

// maxModelList bounds the model list read.
const maxModelList = 32 << 20

// werkModelsTimeout bounds one model list request.
const werkModelsTimeout = 15 * time.Second

// Choices lists OpenRouter's models for the dashboard's model picker
// (GET /api/v1/models) and the reasoning effort levels. The listing is
// public: it is sent with no credential, so a user can pick a tier's model
// before adding the key, and no token is spent or exposed by it.
//
// A model that declares its supported parameters and does not list tools is
// left out: the harness's loop is a tool loop, so such a model could not run
// a worker. Thinking is true for a model that lists reasoning, and false for
// one that declares its parameters without it; a listing that declares none
// says nothing.
func (b WerkBackend) Choices(ctx context.Context) (models []ModelChoice, efforts []string, err error) {
	defer func() { models = b.refreshModelEfforts(models) }()
	providers := b.localProviders()
	if len(providers) == 0 {
		return b.hostedChoices(ctx)
	}
	ctx, cancel := context.WithTimeout(ctx, werkModelsTimeout)
	defer cancel()
	type listing struct {
		models []ModelChoice
		err    error
	}
	local := make([]listing, len(providers))
	var requests sync.WaitGroup
	for i, provider := range providers {
		requests.Add(1)
		go func() {
			defer requests.Done()
			local[i].models, local[i].err = b.localChoices(ctx, provider)
		}()
	}
	models, efforts, err = b.hostedChoices(ctx)
	requests.Wait()
	for _, result := range local {
		models = append(models, result.models...)
		err = errors.Join(err, result.err)
	}
	return models, efforts, err
}

func (b WerkBackend) choiceRevision() uint64 {
	if source, ok := b.credentials.(interface{ ProviderRevision() uint64 }); ok {
		return source.ProviderRevision()
	}
	if source, ok := b.credentials.(interface{ LocalRevision() uint64 }); ok {
		return source.LocalRevision()
	}
	return 0
}

func (b WerkBackend) localChoices(ctx context.Context, provider wscred.Provider) ([]ModelChoice, error) {
	models, err := b.listLocalModels(ctx, provider)
	if err != nil {
		return nil, fmt.Errorf("list %s models: %w", provider.ID, err)
	}
	return models, nil
}

func (b WerkBackend) listLocalModels(ctx context.Context, provider wscred.Provider) ([]ModelChoice, error) {
	token, err := b.providerToken(ctx, provider, false)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, provider.BaseURL+"/models", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	client := b.httpClient
	if client == nil {
		client = http.DefaultClient
	}
	clientCopy := *client
	clientCopy.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := clientCopy.Do(req)
	if err != nil {
		return nil, errors.New("could not reach the endpoint")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the endpoint answered %d", resp.StatusCode)
	}
	var list localModelList
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxModelList+1))
	if err != nil || len(raw) > maxModelList || json.Unmarshal(raw, &list) != nil || list.Data == nil {
		return nil, errors.New("the endpoint model list is not readable")
	}
	seen := make(map[string]bool, len(list.Data))
	models := make([]ModelChoice, 0, len(list.Data))
	for _, entry := range list.Data {
		if modelPattern.MatchString(entry.ID) && !seen[entry.ID] {
			seen[entry.ID] = true
			if efforts, known := entry.reasoningEfforts(); known {
				key := providerEffortKey(provider, entry.ID)
				if _, cached := b.efforts.lookup(key); !cached {
					b.efforts.learn(key, efforts)
				}
			}
			models = append(models, ModelChoice{ID: entry.ID, Provider: string(provider.ID)})
			if window := entry.window(); window > 0 {
				value := authoritativeLocalWindow(provider.Dialect, "models", window)
				value.resolved = time.Now()
				b.localWindows.publish(localKey(provider, entry.ID), value)
			}
		}
	}
	slices.SortFunc(models, func(a, b ModelChoice) int { return strings.Compare(a.ID, b.ID) })
	return models, nil
}

type openAIModelCatalog interface {
	OpenAIModels(context.Context, wscred.Request) ([]wscred.OpenAIModel, error)
}

func (b WerkBackend) hostedChoices(ctx context.Context) ([]ModelChoice, []string, error) {
	ctx, cancel := context.WithTimeout(ctx, werkModelsTimeout)
	defer cancel()
	catalog, ok := b.credentials.(openAIModelCatalog)
	if !ok || b.providerGap(wscred.ProviderOpenAI) != "" {
		return b.openRouterChoices(ctx)
	}
	type listing struct {
		models []ModelChoice
		err    error
	}
	router := make(chan listing, 1)
	go func() {
		models, _, err := b.openRouterChoices(ctx)
		router <- listing{models, err}
	}()
	account, openAIErr := b.openAIChoices(ctx, catalog)
	result := <-router
	if openAIErr != nil {
		if b.openAIWindows != nil {
			b.openAIWindows.Store(nil)
		}
		return result.models, werkEfforts, errors.Join(result.err, openAIErr)
	}
	result.models = append(result.models, account...)
	if len(result.models) > 0 {
		return result.models, werkEfforts, nil
	}
	return result.models, werkEfforts, result.err
}

func (b WerkBackend) openAIChoices(ctx context.Context, catalog openAIModelCatalog) ([]ModelChoice, error) {
	// Listing account models does not start inference or require background
	// consent. The lead's credential request checks consent before every turn.
	account, err := catalog.OpenAIModels(ctx, wscred.Request{AgentSession: true})
	if err != nil {
		return nil, err
	}
	models := make([]ModelChoice, 0, len(account))
	windows := make(map[string]int64, len(account))
	for _, entry := range account {
		if !modelPattern.MatchString(entry.Slug) {
			continue
		}
		windows[entry.Slug] = max(entry.ContextWindow, 0)
		models = append(models, ModelChoice{
			ID: entry.Slug, Provider: string(wscred.ProviderOpenAI), DisplayName: entry.DisplayName,
			contextWindow: windows[entry.Slug],
		})
	}
	if b.openAIWindows != nil {
		b.openAIWindows.Store(&windows)
	}
	return models, nil
}

func (b WerkBackend) openRouterChoices(ctx context.Context) ([]ModelChoice, []string, error) {
	catalog := &sharedOpenRouterCatalog
	if b.modelsURL != "" || b.httpClient != nil {
		catalog = &openRouterCatalog{url: b.modelsURL, client: b.httpClient}
	}
	snapshot, err := catalog.load(ctx)
	if err != nil {
		return nil, werkEfforts, err
	}
	models := slices.Clone(snapshot.choices)
	for i, model := range models {
		if model.Thinking != nil {
			thinking := *model.Thinking
			models[i].Thinking = &thinking
		}
	}
	if b.modelWindows != nil {
		windows := make(map[string]int64, len(models))
		for _, model := range models {
			windows[model.ID] = model.contextWindow
		}
		b.modelWindows.Store(&windows)
	}
	return models, werkEfforts, err
}

func (b WerkBackend) contextWindow(model string) int64 {
	return b.providerContextWindow("", model)
}

func (b WerkBackend) providerContextWindow(provider, model string) int64 {
	if wsconfig.IsLocalWerkProvider(provider) {
		return b.localContextWindow(provider, model)
	}
	cache := b.modelWindows
	if provider == string(wscred.ProviderOpenAI) {
		cache = b.openAIWindows
	}
	if cache != nil {
		if windows := cache.Load(); windows != nil {
			return (*windows)[model]
		}
	}
	return 0
}

// parseWerkModels reads an OpenRouter model list answer.
func parseWerkModels(raw []byte) ([]ModelChoice, error) {
	snapshot, err := parseOpenRouterCatalog(raw)
	return snapshot.choices, err
}

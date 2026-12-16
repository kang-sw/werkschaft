package wsagent

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func foldCatalogJSON(body string) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
}

// Observe entry into the synchronous wait on the existing live probe.
type foldJoinContext struct {
	context.Context
	waiting chan struct{}
	once    sync.Once
}

func (c *foldJoinContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.waiting) })
	return c.Context.Done()
}

func TestFoldWerkLocalJoin(t *testing.T) {
	provider := wscred.Provider{ID: "local/fixture", BaseURL: "https://fixture.invalid/v1", Dialect: "vllm"}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	var requests atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	client := &http.Client{Transport: localWindowRoundTripper(func(r *http.Request) (*http.Response, error) {
		if requests.Add(1) != 1 || r.Method != "GET" || r.URL.Path != "/v1/models" {
			return nil, errors.New("unexpected metadata request")
		}
		close(entered)
		select {
		case <-r.Context().Done():
			return nil, r.Context().Err()
		case <-release:
			return foldCatalogJSON("{\"data\":[{\"id\":\"other\",\"context_window\":55555},{\"id\":\"small\",\"context_window\":81920}]}")
		}
	})}
	backend := WerkBackend{
		localWindows: newLocalWindowCache(),
		credentials:  localWindowCredentials{providers: []wscred.Provider{provider}, err: wscred.ErrNotConfigured},
		httpClient:   client,
	}
	defer backend.localWindows.close()
	defer unblock()
	id := string(provider.ID)
	if got := backend.providerContextWindow(id, "small"); got != 0 {
		t.Fatalf("cold live value = %d", got)
	}
	wstestutil.WaitSignal(t, "local live lookup entered transport", entered)

	// Cancelling a joiner must leave the live owner's round intact.
	for _, cancelJoin := range []bool{true, false} {
		joinCtx, stop := context.WithCancel(ctx)
		join := &foldJoinContext{Context: joinCtx, waiting: make(chan struct{})}
		done := make(chan struct{})
		var got int64
		go func() {
			defer close(done)
			got = backend.summaryContextWindow(join, id, "small")
		}()
		wstestutil.WaitSignal(t, "summary joined the existing local lookup", join.waiting)
		want := int64(81_920)
		if cancelJoin {
			stop()
			want = 0
		} else {
			unblock()
		}
		wstestutil.WaitSignal(t, "local summary lookup completed", done)
		stop()
		if got != want {
			t.Fatalf("cancelled=%t summary window=%d, want %d", cancelJoin, got, want)
		}
	}
	if got := backend.providerContextWindow(id, "small"); got != 81_920 || requests.Load() != 1 {
		t.Fatalf("published window=%d, local requests=%d", got, requests.Load())
	}
}

type foldAccountCatalog struct {
	localWindowCredentials
	calls atomic.Int32
}

func (c *foldAccountCatalog) OpenAIModels(ctx context.Context, req wscred.Request) ([]wscred.OpenAIModel, error) {
	c.calls.Add(1)
	if !req.AgentSession || ctx.Err() != nil {
		return nil, errors.New("unexpected account listing")
	}
	return []wscred.OpenAIModel{{Slug: "other", ContextWindow: 49_000}, {Slug: "small", ContextWindow: 93_000}}, nil
}

// Guard the inference boundary while retaining the real metadata methods.
type foldMetadataBackend struct{ WerkBackend }

func (*foldMetadataBackend) Start(context.Context, StartSpec) (Process, error) {
	return nil, errors.New("unexpected inference during metadata lookup")
}

func TestFoldWerkRemoteMetadata(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	catalog := new(foldAccountCatalog)
	var requests atomic.Int32
	client := &http.Client{Transport: localWindowRoundTripper(func(r *http.Request) (*http.Response, error) {
		requests.Add(1)
		if r.Method != "GET" || r.URL.Path != "/models" || r.Header.Get("Authorization") != "" {
			return nil, errors.New("unexpected authenticated or non-catalog request")
		}
		return foldCatalogJSON("{\"data\":[{\"id\":\"other\",\"context_length\":45000},{\"id\":\"small\",\"context_length\":1000000}]}")
	})}
	_, reg := (WerkBackend{credentials: catalog, httpClient: client, modelsURL: "https://fixture.invalid/models"}).registration()
	backend := &foldMetadataBackend{reg.Backend.(WerkBackend)}
	t.Cleanup(backend.localWindows.close)
	pool := newFoldPool(t, EphemeralPoolOptions{Backends: map[string]Backend{BackendWerk: backend}})
	for _, tc := range []struct {
		provider  string
		want      int
		httpCalls int32
	}{
		{string(wscred.ProviderOpenAI), 93_000, 0},
		{string(wscred.ProviderOpenRouter), 1_000_000, 1},
		{"", 1_000_000, 1},
		{"unknown", 128_000, 1},
	} {
		spec := AcquireSpec{Harness: BackendWerk, Provider: tc.provider, Model: "small"}
		for range 2 {
			if got := summaryWindow(ctx, pool, spec); got != tc.want {
				t.Fatalf("%q window = %d, want %d", tc.provider, got, tc.want)
			}
		}
		if n := requests.Load(); n != tc.httpCalls || catalog.calls.Load() != 1 {
			t.Fatalf("provider %q caused %d HTTP and %d account lookups", tc.provider, n, catalog.calls.Load())
		}
	}
	if n := pool.CallLog().List("").TotalRecorded; n != 0 || pool.SlotCount() != 0 {
		t.Fatalf("metadata triggered %d inference calls, %d slots", n, pool.SlotCount())
	}
}

func TestFoldWerkMetadataCancellation(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	entered, exited := make(chan struct{}), make(chan struct{})
	var requests atomic.Int32
	client := &http.Client{Transport: localWindowRoundTripper(func(r *http.Request) (*http.Response, error) {
		if requests.Add(1) != 1 {
			return nil, errors.New("unexpected retry")
		}
		close(entered)
		defer close(exited)
		<-r.Context().Done()
		return nil, r.Context().Err()
	})}
	backend := &foldMetadataBackend{WerkBackend{httpClient: client, modelsURL: "https://fixture.invalid/models"}}
	pool := newFoldPool(t, EphemeralPoolOptions{Backends: map[string]Backend{BackendWerk: backend}})
	spec := AcquireSpec{Harness: BackendWerk, Provider: string(wscred.ProviderOpenRouter), Model: "small"}
	call, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan struct{})
	var window int
	go func() {
		defer close(done)
		window = summaryWindow(call, pool, spec)
	}()
	wstestutil.WaitSignal(t, "remote metadata request started", entered)
	stop()
	wstestutil.WaitSignal(t, "summary released after cancellation", done)
	wstestutil.WaitSignal(t, "metadata transport cancelled", exited)
	if got := summaryWindow(ctx, pool, spec); got != 128_000 || window != got || requests.Load() != 1 || pool.SlotCount() != 0 {
		t.Fatalf("cancelled window=%d cached=%d requests=%d slots=%d", window, got, requests.Load(), pool.SlotCount())
	}
}

func TestFoldWerkWithoutMetadata(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	backend := &fakeEphemeralBackend{}
	pool := newFoldPool(t, EphemeralPoolOptions{Backends: map[string]Backend{BackendWerk: backend}})
	spec := AcquireSpec{Harness: BackendWerk, Model: "small"}
	if got := summaryWindow(ctx, pool, spec); got != 128_000 || backend.startCount() != 0 || pool.SlotCount() != 0 {
		t.Fatalf("fallback window=%d starts=%d slots=%d", got, backend.startCount(), pool.SlotCount())
	}
}

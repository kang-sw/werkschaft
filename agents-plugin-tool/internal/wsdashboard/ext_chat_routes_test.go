package wsdashboard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wschat"
	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func chatBlobRouteFixture(t *testing.T) (*Daemon, *http.ServeMux) {
	t.Helper()
	cache, err := wsext.OpenCache(t.TempDir(), wsext.CacheOptions{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := cache.Close(); err != nil {
			t.Error(err)
		}
	})
	blobs, err := wsext.NewBlobStore(cache.Dir(), wsext.BlobStoreOptions{Cache: cache})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(blobs.Close)
	d := &Daemon{extCache: cache, extBlobs: blobs}
	mux := http.NewServeMux()
	d.registerExtChatRoutes(mux)
	return d, mux
}
func chatBlobRequest(mux *http.ServeMux, method, plugin, ref, purpose, extra string) *httptest.ResponseRecorder {
	path := "/api/ext/chat/plugins/" + plugin + "/blobs/resolve?ext_ref=" + url.QueryEscape(ref) + "&purpose=" + url.QueryEscape(purpose) + extra
	r := httptest.NewRequest(method, "http://127.0.0.1"+path, nil)
	r.RemoteAddr = "127.0.0.1:12345"
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

func TestExtChatBlobResolveCachedSecurityAndMIME(t *testing.T) {
	d, mux := chatBlobRouteFixture(t)
	for _, tt := range []struct {
		mime, want string
		inline     bool
	}{
		{"image/png", "image/png", true}, {"IMAGE/JPEG; charset=binary", "image/jpeg", true},
		{"image/webp", "image/webp", true}, {"image/gif", "image/gif", true},
		{"image/svg+xml", "application/octet-stream", false}, {"text/html", "application/octet-stream", false},
		{"application/pdf", "application/octet-stream", false}, {"image/avif", "application/octet-stream", false},
		{"text/javascript", "application/octet-stream", false}, {"", "application/octet-stream", false},
	} {
		t.Run(tt.mime, func(t *testing.T) {
			ref := "ref:" + tt.mime
			meta, err := d.extBlobs.StageDirect(context.Background(), "chat-test", ref, tt.mime, "untrusted.html", wsext.BlobPurposeFull, []byte("payload"))
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range []string{ref, "blob:" + meta.BlobID} {
				w := chatBlobRequest(mux, http.MethodGet, "chat-test", r, "full", "")
				if w.Code != 200 || w.Body.String() != "payload" || w.Header().Get("Content-Type") != tt.want {
					t.Fatalf("%d %v %q", w.Code, w.Header(), w.Body.String())
				}
				if w.Header().Get("X-Content-Type-Options") != "nosniff" || w.Header().Get("Content-Security-Policy") != "default-src 'none'; sandbox" || w.Header().Get("Cache-Control") != "private, no-store" {
					t.Fatal(w.Header())
				}
				if inline := w.Header().Get("Content-Disposition") == ""; inline != tt.inline {
					t.Fatal(w.Header())
				}
			}
			w := chatBlobRequest(mux, http.MethodGet, "other-plugin", "blob:"+meta.BlobID, "full", "")
			if w.Code != 404 {
				t.Fatal(w.Code)
			}
			w = chatBlobRequest(mux, http.MethodHead, "chat-test", ref, "full", "")
			if w.Code != 200 || w.Body.Len() != 0 {
				t.Fatalf("HEAD=%d %q", w.Code, w.Body.String())
			}
			w = chatBlobRequest(mux, http.MethodGet, "chat-test", ref, "full", "&download=1")
			if w.Code != 200 || w.Header().Get("Content-Disposition") != "attachment" {
				t.Fatalf("download=%d %v", w.Code, w.Header())
			}
		})
	}
	for _, pair := range []struct{ host, remote string }{
		{"127.0.0.1", "192.168.0.2:123"}, {"192.168.0.2", "127.0.0.1:123"}, {"192.168.0.2", "192.168.0.3:123"},
	} {
		r := httptest.NewRequest(http.MethodGet, "http://"+pair.host+"/api/ext/chat/plugins/chat-test/blobs/resolve?ext_ref=x", nil)
		r.RemoteAddr = pair.remote
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != 404 || w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("nonlocal=%d %v", w.Code, w.Header())
		}
	}
	for _, tt := range []struct {
		ref, purpose string
		status       int
	}{
		{"", "full", 400}, {strings.Repeat("x", 513), "full", 400}, {"x", "invalid", 400},
		{"blob:../../escape", "full", 400}, {"missing", "full", 503},
	} {
		w := chatBlobRequest(mux, http.MethodGet, "chat-test", tt.ref, tt.purpose, "")
		if w.Code != tt.status {
			t.Fatalf("%+v: %d %s", tt, w.Code, w.Body.String())
		}
	}
	if w := chatBlobRequest(mux, http.MethodPost, "chat-test", "x", "full", ""); w.Code != 405 {
		t.Fatal(w.Code)
	}
}

// A bounded real adapter fixture; all blobs are generated locally and never
// contact an upstream service. Host RPC staging exercises plugin ownership.
const chatBlobAdapter = `import hashlib,json,sys
next_id = 1
count = 0
def send(msg):
    print(json.dumps(msg), flush=True)
def rpc(method,params):
    global next_id
    ident = "ext-" + str(next_id)
    next_id += 1
    send({"jsonrpc":"2.0","id":ident,"method":method,"params":params})
    while True:
        msg=json.loads(sys.stdin.readline())
        if msg.get("id")==ident:
            if "error" in msg: raise RuntimeError(str(msg["error"]))
            return msg["result"]
for line in sys.stdin:
    msg=json.loads(line)
    method=msg.get("method")
    ident=msg.get("id")
    params=msg.get("params") or {}
    if method=="ext/initialize":
        result={"protocol":"ws-ext/v1","name":"Blob test","version":"1","capabilities":["attachments_in","rich_ext_tags"]}
    elif method=="ext/ping": result={"ok":True}
    elif method=="ext/shutdown":
        send({"jsonrpc":"2.0","id":ident,"result":{"ok":True}})
        break
    elif method=="test/count": result={"count":count}
    elif method=="blob/fetch":
        count+=1
        if params["ext_ref"] == "concurrent": rpc("test/blob_gate",{})
        data=b"\x89PNG\r\n\x1a\npayload"
        prep=rpc("blob/prepare",{"ext_ref":params["ext_ref"],"mime":"image/png","filename":"image.png","size_hint":len(data),"purpose":params["purpose"]})
        with open(prep["path"],"wb") as f: f.write(data)
        result=rpc("blob/commit",{"blob_token":prep["blob_token"],"sha256":hashlib.sha256(data).hexdigest(),"size_bytes":len(data)})
    else:
        if ident is not None: send({"jsonrpc":"2.0","id":ident,"error":{"code":-32601,"message":"not found"}})
        continue
    if ident is not None: send({"jsonrpc":"2.0","id":ident,"result":result})
`

func TestExtChatBlobResolveLazySupervisorAndCache(t *testing.T) {
	requirePython3InDashboardTest(t)
	d, mux := chatBlobRouteFixture(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "adapter.py"), []byte(chatBlobAdapter), 0600); err != nil {
		t.Fatal(err)
	}
	sup, err := wsext.NewSupervisor(wsext.SupervisorOptions{Cache: d.extCache, Blobs: d.extBlobs, StateStore: wsext.NewStateStore(filepath.Join(d.extCache.Dir(), wsext.StateFileName))})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sup.Close(context.Background()) })
	d.extSupervisor = sup
	if _, err := sup.Register(wsext.PluginSpec{ID: "chat-test", Dir: dir, Runtime: wsext.RuntimePython, Entrypoint: "adapter.py", RunMode: wsext.RunModeOnDemand, TrustConsentValid: true}, true); err != nil {
		t.Fatal(err)
	}
	// Parsing never fetches a blob; the first local request is the lazy boundary.
	markup := wschat.ParseWsextMarkup(`<wsext:image ref="cookie-gated" alt="image"/>`, "")
	var counter struct {
		Count int `json:"count"`
	}
	if err := sup.Call(context.Background(), "chat-test", "test/count", nil, &counter); err != nil || counter.Count != 0 {
		t.Fatalf("eager count=%+v %v", counter, err)
	}
	for i := 0; i < 2; i++ {
		w := chatBlobRequest(mux, http.MethodGet, "chat-test", markup.Nodes[0].Ref, "", "")
		if w.Code != 200 || w.Header().Get("Content-Type") != "image/png" || !strings.HasSuffix(w.Body.String(), "payload") {
			t.Fatalf("%d %v %q", w.Code, w.Header(), w.Body.String())
		}
	}
	if err := sup.Call(context.Background(), "chat-test", "test/count", nil, &counter); err != nil || counter.Count != 1 {
		t.Fatalf("fetch count=%+v %v", counter, err)
	}
	// A cache hit survives adapter shutdown and remains purpose-scoped.
	if err := sup.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	d.extSupervisor = nil
	if w := chatBlobRequest(mux, http.MethodGet, "chat-test", "cookie-gated", "full", ""); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w := chatBlobRequest(mux, http.MethodGet, "chat-test", "cookie-gated", "thumbnail", ""); w.Code != 503 {
		t.Fatal(w.Code)
	}
}

// Done is observed only at Supervisor.BlobFetch's wait boundary in this
// fixture: the route has no metadata lookup and the supervisor is already
// initialized. This proves every caller joined before the producer is released.
type chatBlobWaitContext struct {
	context.Context
	entered chan struct{}
	once    sync.Once
}

func (c *chatBlobWaitContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.entered) })
	return c.Context.Done()
}

func TestExtChatBlobResolveConcurrentInFlightDedup(t *testing.T) {
	requirePython3InDashboardTest(t)
	d, mux := chatBlobRouteFixture(t)
	cache := d.extCache
	// Keep metadata attached to the actual BlobStore/Supervisor but bypass
	// route cache reads so every concurrent caller reaches the in-flight map.
	d.extCache = nil
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "adapter.py"), []byte(chatBlobAdapter), 0600); err != nil {
		t.Fatal(err)
	}
	gateEntered := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	sup, err := wsext.NewSupervisor(wsext.SupervisorOptions{
		Cache: cache, Blobs: d.extBlobs, StateStore: wsext.NewStateStore(filepath.Join(cache.Dir(), wsext.StateFileName)),
		OnRequest: func(ctx context.Context, plugin, method string, params json.RawMessage) (any, error) {
			if method == "test/blob_gate" {
				close(gateEntered)
				select {
				case <-release:
					return map[string]any{}, nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			return nil, &wsext.RPCError{Code: wsext.JSONRPCMethodNotFound, Message: "not found"}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sup.Close(context.Background()) })
	d.extSupervisor = sup
	if _, err := sup.Register(wsext.PluginSpec{ID: "chat-test", Dir: dir, Runtime: wsext.RuntimePython, Entrypoint: "adapter.py", RunMode: wsext.RunModeOnDemand, TrustConsentValid: true}, true); err != nil {
		t.Fatal(err)
	}
	var count struct {
		Count int `json:"count"`
	}
	if err := sup.Call(context.Background(), "chat-test", "test/count", nil, &count); err != nil {
		t.Fatal(err)
	}
	const callers = 4
	responses := make([]*httptest.ResponseRecorder, callers)
	contexts := make([]*chatBlobWaitContext, callers)
	var wg sync.WaitGroup
	finished := make(chan struct{})
	t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "concurrent blob routes joined", finished) })
	for i := 0; i < callers; i++ {
		contexts[i] = &chatBlobWaitContext{Context: context.Background(), entered: make(chan struct{})}
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/ext/chat/plugins/chat-test/blobs/resolve?ext_ref=concurrent", nil).WithContext(contexts[i])
			r.RemoteAddr = "127.0.0.1:12345"
			responses[i] = httptest.NewRecorder()
			mux.ServeHTTP(responses[i], r)
		}(i)
	}
	go func() { wg.Wait(); close(finished) }()
	wstestutil.WaitSignal(t, "adapter blob producer entered", gateEntered)
	for i := 0; i < callers; i++ {
		wstestutil.WaitSignal(t, "route joined blob flight", contexts[i].entered)
	}
	unblock()
	wstestutil.WaitSignal(t, "concurrent blob routes completed", finished)
	for _, w := range responses {
		if w.Code != 200 || w.Header().Get("Content-Type") != "image/png" || !strings.HasSuffix(w.Body.String(), "payload") {
			t.Fatalf("%d %v %q", w.Code, w.Header(), w.Body.String())
		}
	}
	if err := sup.Call(context.Background(), "chat-test", "test/count", nil, &count); err != nil || count.Count != 1 {
		t.Fatalf("dedup count=%+v %v", count, err)
	}
}

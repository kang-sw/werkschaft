// onboarding_intro.go proxies the Home Intro page's public manifest, posters
// and captions from GitHub Pages, so the browser reads them same-origin. The
// MP4s are not proxied: the browser streams them from GitHub Releases.
package wsdashboard

import (
	"container/list"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	introManifestRoute = "/api/onboarding/intro/manifest"
	introAssetRoute    = "/api/onboarding/intro/asset"

	// introPagesBase is the only production upstream.
	introPagesBase    = "https://kang-sw.github.io/werkschaft/"
	introManifestPath = "media.json"

	introManifestTimeout = 10 * time.Second
	introPosterTimeout   = 15 * time.Second
	introCaptionTimeout  = 10 * time.Second

	introManifestMaxBytes = 256 << 10
	introPosterMaxBytes   = 2 << 20
	introCaptionMaxBytes  = 512 << 10

	introManifestTTL = 5 * time.Minute
	introAssetTTL    = 30 * time.Minute

	introCacheMaxEntries = 64
	introCacheMaxBytes   = 8 << 20
)

// Fetch failures are fixed phrases: neither the log nor the browser sees raw
// upstream or transport error text.
var (
	errIntroTimeout  = errors.New("timeout")
	errIntroTooLarge = errors.New("response too large")
	errIntroType     = errors.New("unexpected content type")
)

// introResource is one upstream file and the bounds of its fetch.
type introResource struct {
	path        string // relative to the upstream base; the cache key
	mediaType   string // the only accepted upstream media type
	contentType string // what the daemon answers with
	maxBytes    int64
	timeout     time.Duration
	ttl         time.Duration
}

var introManifestResource = introResource{
	path: introManifestPath, mediaType: "application/json", contentType: "application/json",
	maxBytes: introManifestMaxBytes, timeout: introManifestTimeout, ttl: introManifestTTL,
}

// introPosterResource admits only posters/<safe-file> with an image extension.
func introPosterResource(p string) (introResource, bool) {
	name, ok := strings.CutPrefix(p, "posters/")
	if !ok || !introSafeName(name) {
		return introResource{}, false
	}
	var mediaType string
	switch path.Ext(name) {
	case ".jpg", ".jpeg":
		mediaType = "image/jpeg"
	case ".png":
		mediaType = "image/png"
	case ".webp":
		mediaType = "image/webp"
	default:
		return introResource{}, false
	}
	return introResource{path: p, mediaType: mediaType, contentType: mediaType,
		maxBytes: introPosterMaxBytes, timeout: introPosterTimeout, ttl: introAssetTTL}, true
}

// introCaptionResource admits only captions/<safe-file>.vtt.
func introCaptionResource(p string) (introResource, bool) {
	name, ok := strings.CutPrefix(p, "captions/")
	if !ok || !introSafeName(name) || path.Ext(name) != ".vtt" {
		return introResource{}, false
	}
	return introResource{path: p, mediaType: "text/vtt", contentType: "text/vtt; charset=utf-8",
		maxBytes: introCaptionMaxBytes, timeout: introCaptionTimeout, ttl: introAssetTTL}, true
}

// introProxy serves the two Intro routes. It starts no goroutine and holds no
// handle, so it needs no shutdown.
type introProxy struct {
	base   string
	client *http.Client
	log    io.Writer
	now    func() time.Time
	cache  introCache
}

// newIntroProxy takes only client's Transport (registryClient: no cookie jar,
// no followed redirect). Production passes nil and introPagesBase.
func newIntroProxy(client *http.Client, base string, log io.Writer) *introProxy {
	return &introProxy{
		base: base, client: registryClient(client), log: log, now: time.Now,
		cache: introCache{maxEntries: introCacheMaxEntries, maxBytes: introCacheMaxBytes},
	}
}

func (p *introProxy) register(mux *http.ServeMux) {
	mux.HandleFunc(introManifestRoute, p.handleManifest)
	mux.HandleFunc(introAssetRoute, p.handleAsset)
}

func (p *introProxy) handleManifest(w http.ResponseWriter, r *http.Request) {
	if !introAllowed(w, r) {
		return
	}
	p.serve(w, r, introManifestResource, func(raw []byte) ([]byte, error) {
		return rewriteIntroManifest(raw, p.log)
	})
}

func (p *introProxy) handleAsset(w http.ResponseWriter, r *http.Request) {
	if !introAllowed(w, r) {
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query["path"]) != 1 {
		introFail(w, http.StatusBadRequest, "one asset path is required")
		return
	}
	res, ok := introPosterResource(query["path"][0])
	if !ok {
		res, ok = introCaptionResource(query["path"][0])
	}
	if !ok {
		introFail(w, http.StatusBadRequest, "asset path not allowed")
		return
	}
	// An asset opened as a page of its own stays inert.
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	p.serve(w, r, res, nil)
}

// introAllowed sets the shared headers and refuses a viewer on another
// machine (Home is local-only) and every method but GET.
func introAllowed(w http.ResponseWriter, r *http.Request) bool {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	if !localViewer(r) {
		introFail(w, http.StatusNotFound, "not found")
		return false
	}
	if r.Method != http.MethodGet {
		h.Set("Allow", http.MethodGet)
		introFail(w, http.StatusMethodNotAllowed, "method not allowed")
		return false
	}
	return true
}

func introFail(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func (p *introProxy) serve(w http.ResponseWriter, r *http.Request, res introResource, transform func([]byte) ([]byte, error)) {
	body, err := p.load(r.Context(), res, transform)
	if err != nil {
		if r.Context().Err() == nil {
			fmt.Fprintf(p.log, "dashboard: onboarding intro %s unavailable: %v\n", res.path, err)
		}
		if errors.Is(err, errIntroTimeout) {
			introFail(w, http.StatusGatewayTimeout, "intro content timed out")
			return
		}
		introFail(w, http.StatusBadGateway, "intro content unavailable")
		return
	}
	h := w.Header()
	h.Set("Content-Type", res.contentType)
	h.Set("Content-Length", strconv.Itoa(len(body)))
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

// load answers from the cache or fetches on the request's own context. Only a
// complete, valid result is cached, so a retry after a failure asks again.
func (p *introProxy) load(ctx context.Context, res introResource, transform func([]byte) ([]byte, error)) ([]byte, error) {
	if body, ok := p.cache.get(res.path, p.now()); ok {
		return body, nil
	}
	body, err := p.fetch(ctx, res)
	if err != nil {
		return nil, err
	}
	if transform != nil {
		if body, err = transform(body); err != nil {
			return nil, err
		}
	}
	p.cache.put(res.path, body, p.now().Add(res.ttl))
	return body, nil
}

func (p *introProxy) fetch(ctx context.Context, res introResource) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, res.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.base+res.path, nil)
	if err != nil || req.URL.Scheme != "https" {
		return nil, errors.New("invalid request")
	}
	req.Header.Set("Accept", res.mediaType)
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, introNetworkError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if !introTypeMatches(resp.Header.Values("Content-Type"), res.mediaType) {
		return nil, errIntroType
	}
	if resp.ContentLength > res.maxBytes {
		return nil, errIntroTooLarge
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, res.maxBytes+1))
	if err != nil {
		return nil, introNetworkError(err)
	}
	if int64(len(body)) > res.maxBytes {
		return nil, errIntroTooLarge
	}
	return body, nil
}

func introNetworkError(err error) error {
	reason := fetchFailureReason(err)
	if reason == errIntroTimeout.Error() {
		return errIntroTimeout
	}
	return errors.New(reason)
}

// introTypeMatches requires exactly one Content-Type naming want, with no
// charset other than UTF-8.
func introTypeMatches(values []string, want string) bool {
	if len(values) != 1 {
		return false
	}
	got, params, err := mime.ParseMediaType(values[0])
	if err != nil || got != want {
		return false
	}
	charset, ok := params["charset"]
	return !ok || strings.EqualFold(charset, "utf-8")
}

// introCache is an LRU bounded by entries and bytes; an entry also expires.
// Lookup, insertion and each eviction are O(1).
type introCache struct {
	maxEntries int
	maxBytes   int

	mu    sync.Mutex
	items map[string]*list.Element
	order list.List // front is the most recently used
	bytes int
}

type introCacheEntry struct {
	key     string
	body    []byte // shared with readers; never modified
	expires time.Time
}

func (e *introCacheEntry) size() int { return len(e.key) + cap(e.body) }

func (c *introCache) get(key string, now time.Time) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.items[key]
	if !ok {
		return nil, false
	}
	entry := el.Value.(*introCacheEntry)
	if !now.Before(entry.expires) {
		c.removeLocked(el)
		return nil, false
	}
	c.order.MoveToFront(el)
	return entry.body, true
}

func (c *introCache) put(key string, body []byte, expires time.Time) {
	// QueryUnescape can return an unescaped input unchanged, so clone the key
	// before storing it to avoid retaining an oversized request query.
	key = strings.Clone(key)
	entry := &introCacheEntry{key: key, body: body, expires: expires}
	c.mu.Lock()
	defer c.mu.Unlock()
	if old, ok := c.items[key]; ok {
		c.removeLocked(old)
	}
	if entry.size() > c.maxBytes {
		return
	}
	if c.items == nil {
		c.items = make(map[string]*list.Element)
	}
	c.items[key] = c.order.PushFront(entry)
	c.bytes += entry.size()
	for len(c.items) > c.maxEntries || c.bytes > c.maxBytes {
		c.removeLocked(c.order.Back())
	}
}

func (c *introCache) removeLocked(el *list.Element) {
	entry := c.order.Remove(el).(*introCacheEntry)
	delete(c.items, entry.key)
	c.bytes -= entry.size()
}

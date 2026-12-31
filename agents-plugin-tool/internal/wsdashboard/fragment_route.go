package wsdashboard

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"golang.org/x/net/html"
)

// fragmentVersion is the fragment answer's shape; a page that does not know
// it navigates its frame instead of swapping.
const fragmentVersion = 1

// fragmentSlots are the ids of the per-session elements of the framed page
// that stand outside every region (the Workpanel's session chip, the
// composer's model pills, the session controls trigger): a swap replaces each
// whole, as the framed page draws it.
var fragmentSlots = []string{"wpsession", "composer-harness", "session-controls-trigger", "wb-item-states"}

// handleSessionFragment serves /s/<reply-id>/fragment: the session page as
// ?frame=1 draws it, as JSON, for a frame already showing another session
// page to swap to in place (dashboard-session-swap.js) instead of loading a
// second frame:
//
//	{"v":1,"kind","assets":{"id","script","css"},
//	 "boot":{"rid","mode","root":{attr:value},"body":{attr:value},"title"},
//	 "regions":{name:{"h","html"}},"slots":{id:outerHTML}}
//
// It reads as the framed page reads (a fresh read of the shared page,
// held for the stream the swapped page opens next) and windows
// the same way, so the regions and their hashes are the stream's baseline.
// root and body are the framed page's <html> and <body> attributes, title its
// title. kind (frameKind) names everything outside those that differs from
// one framed page to another (its scripts, its layout); a page asking with
// ?kind= that differs gets 409 {"kind"} and loads the page instead.
//
// With ?regions=tree it answers {"v":1,"regions":{"tree":{"h","html"}}}: the
// canonical agents region from the shared render the page's stream keeps
// current, unwindowed, for the page's lazy agents popover to materialize.
//
// The answer is per request and never cached (no-store); its ETag is
// diagnostic. A session the daemon does not know is 404 (the page then
// loads the frame, which waits for it), a failed read 503.
func (d *Daemon) handleSessionFragment(w http.ResponseWriter, r *http.Request, replyID string) {
	snap := wsdevassets.Current()
	tw, tr, finish := beginServerTiming(w, r, fragmentServerTimingNames)
	w, r = tw, tr
	defer finish()
	if !ValidReplyID(replyID) {
		http.Error(w, "unknown session", http.StatusNotFound)
		return
	}
	if fragmentCancelled(w, r) {
		return
	}
	if r.URL.Query().Get("regions") == "tree" {
		d.serveTreeFragment(w, r, replyID)
		return
	}
	page, pr, status := d.switchPageFor(snap, r, replyID)
	switch status {
	case http.StatusServiceUnavailable:
		http.Error(w, "session temporarily unavailable", status)
		return
	case http.StatusNotFound:
		http.Error(w, "unknown session", status)
		return
	}
	if fragmentCancelled(w, r) {
		return
	}
	timing := requestTiming(r)
	if writeLiveAssetError(w, r, snap, pr.assetErr, false) {
		return
	}
	if k := r.URL.Query().Get("kind"); k != "" && k != page.Kind {
		started := timing.Start()
		raw, _ := json.Marshal(struct {
			Kind string `json:"kind"`
		}{page.Kind})
		timing.End("envelope", started, "")
		serveNoStoreJSON(w, r, http.StatusConflict, raw)
		return
	}
	if pr.regions == nil {
		http.Error(w, "render failed", http.StatusInternalServerError)
		return
	}
	pr, err := pr.windowSplits(r.Context(), timing)
	if err != nil {
		fragmentCancelled(w, r)
		return
	}
	started := timing.Start()
	page.regions = frameLazyTree(frameWindowRegions(pr.regions, pr.entries, pr.board, r.URL.Query().Get("anchor")), pr.view)
	timing.End("window", started, "")
	if fragmentCancelled(w, r) {
		return
	}
	started = timing.Start()
	raw, err := sessionFragmentForContext(r.Context(), snap, page)
	timing.End("envelope", started, "")
	if fragmentCancelled(w, r) {
		return
	}
	if err != nil {
		fmt.Fprintf(d.log, "dashboard: render fragment %s: %v\n", replyID, err)
		if writeLiveAssetError(w, r, snap, err, false) {
			return
		}
		http.Error(w, "render failed", http.StatusInternalServerError)
		return
	}
	fragmentCompositionTiming(timing, page.regions, pr, len(raw))
	serveNoStoreJSON(w, r, http.StatusOK, raw)
}

func fragmentCancelled(w http.ResponseWriter, r *http.Request) bool {
	if r.Context().Err() == nil {
		return false
	}
	http.Error(w, "session temporarily unavailable", http.StatusServiceUnavailable)
	return true
}

// serveTreeFragment answers ?regions=tree from the shared render, as
// handleBoardTopics reads it: no store read while the page's stream is open.
func (d *Daemon) serveTreeFragment(w http.ResponseWriter, r *http.Request, replyID string) {
	snap := wsdevassets.Current()
	timing := requestTiming(r)
	started := timing.Start()
	lang, _ := requestLang(r)
	theme := requestTheme(r)
	timing.End("theme", started, "")
	pages := d.fragmentReader(replyID, lang, r.URL.Query().Get("copy") == "archive")
	pages.timing = timing
	src := d.sessionPageSourceForReader(snap, nil, replyID, theme, pages)
	src.requestCtx = r.Context()
	var pr pageRender
	if pages.coldID != "" {
		pr = src.renderUncached()
	} else {
		src.fragment = pages.index
		page := d.cache.acquire(src.key, timing)
		pr, _ = d.cache.get(page, src, false)
		d.cache.release(src.key, page)
	}
	if fragmentCancelled(w, r) {
		return
	}
	if writeLiveAssetError(w, r, snap, pr.assetErr, false) {
		return
	}
	tree, held := pr.regions[regionTree]
	switch {
	case pr.err != nil && (!pr.ok || pr.regions == nil):
		http.Error(w, "session temporarily unavailable", http.StatusServiceUnavailable)
	case !pr.ok || !held:
		http.Error(w, "unknown session", http.StatusNotFound)
	default:
		envStart := timing.Start()
		raw, _ := json.Marshal(struct {
			V       int                       `json:"v"`
			Regions map[string]fragmentRegion `json:"regions"`
		}{fragmentVersion, map[string]fragmentRegion{regionTree: {tree.Hash, string(tree.HTML)}}})
		timing.End("envelope", envStart, "")
		serveNoStoreJSON(w, r, http.StatusOK, raw)
	}
}

// framedPage reads replyID's session page as the shell frames it: a fresh
// render of the shared page, held for the stream the frame opens next (a
// page open costs one read pass, not two), with the viewer's fields set.
// status is 0 for a page to render, 503 for a failed read and 404 for a
// session the daemon does not know. The regions are left to the caller,
// which windows pr.regions; nil ones failed to render.
func (d *Daemon) framedPage(r *http.Request, replyID string) (sessionPageData, pageRender, int) {
	return d.framedPageFor(wsdevassets.Current(), r, replyID)
}

func (d *Daemon) framedPageFor(snap *wsdevassets.Snapshot, r *http.Request, replyID string) (sessionPageData, pageRender, int) {
	a, err := loadDashboardAssetsFor(snap)
	if err != nil {
		return sessionPageData{}, pageRender{assetErr: err}, 0
	}
	timing := requestTiming(r)
	started := timing.Start()
	lang, pref := requestLang(r)
	theme := requestTheme(r)
	timing.End("theme", started, "")
	src := d.sessionPageSourceWithAssetsFor(snap, a, replyID, lang, theme, true, timing)
	cold := d.pagesIn(lang)
	cold.archiveCopy = r.URL.Query().Get("copy") == "archive"
	cold = cold.coldReader(replyID)
	uncached := cold.coldID == replyID
	if uncached {
		pages := d.pagesIn(lang)
		pages.archiveCopy = cold.archiveCopy
		src = d.switchReadSourceForReader(r.Context(), snap, a, replyID, theme, timing, pages)
	}
	var held *sharedPage
	if !uncached {
		held = d.cache.acquire(src.key, timing)
	}
	var pr pageRender
	if uncached {
		pr = src.render(nil)
	} else {
		pr = d.cache.renderFresh(held, src)
	}
	if pr.err != nil || !pr.ok || pr.view == nil {
		if !uncached {
			d.cache.release(src.key, held)
		}
		if pr.err != nil {
			return sessionPageData{}, pr, http.StatusServiceUnavailable
		}
		return sessionPageData{}, pr, http.StatusNotFound
	}
	metaStart := timing.Start()
	if !uncached {
		d.cache.holdFor(src.key, held, pageHandoffHold)
	}
	page := d.switchFramePage(snap, r, a, *pr.view, lang, pref, theme)
	timing.End("meta", metaStart, "")
	return page, pr, 0
}

// switchPageFor mirrors framedPageFor, validating reuse only for fragments.
func (d *Daemon) switchPageFor(snap *wsdevassets.Snapshot, r *http.Request, replyID string) (sessionPageData, pageRender, int) {
	ctx := r.Context()
	if err := ctx.Err(); err != nil {
		return sessionPageData{}, pageRender{err: err}, http.StatusServiceUnavailable
	}
	a, err := loadDashboardAssetsFor(snap)
	if err != nil {
		return sessionPageData{}, pageRender{assetErr: err}, 0
	}
	timing := requestTiming(r)
	started := timing.Start()
	lang, pref := requestLang(r)
	theme := requestTheme(r)
	timing.End("theme", started, "")
	if err := ctx.Err(); err != nil {
		return sessionPageData{}, pageRender{err: err}, http.StatusServiceUnavailable
	}
	pages := d.fragmentReader(replyID, lang, r.URL.Query().Get("copy") == "archive").switchReader(timing)
	src := d.switchReadSourceForReader(ctx, snap, a, replyID, theme, timing, pages)
	if pages.coldID == "" {
		src.fragment = pages.index
	}
	if kind := r.URL.Query().Get("kind"); kind != "" && r.URL.Query().Get("regions") != "tree" {
		for {
			err := src.admitFragment()
			var view SessionView
			var ok bool
			if err == nil {
				started := timing.Start()
				view, ok, err = pages.readSessionFrameContext(ctx, replyID)
				timing.End("meta", started, "")
			}
			if err := ctx.Err(); err != nil {
				return sessionPageData{}, pageRender{err: err}, http.StatusServiceUnavailable
			}
			// Read failures can also belong to a replaced registration.
			if !src.fragmentCurrent() {
				continue
			}
			if err != nil {
				return sessionPageData{}, pageRender{err: err}, http.StatusServiceUnavailable
			}
			if !ok {
				return sessionPageData{}, pageRender{}, http.StatusNotFound
			}
			started := timing.Start()
			page := d.switchFramePage(snap, r, a, view, lang, pref, theme)
			timing.End("meta", started, "")
			if !src.fragmentCurrent() {
				continue
			}
			if page.Kind != kind {
				// The handler uses the existing no-store conflict envelope.
				// Never publish a metadata-only view into the page cache.
				return page, pageRender{}, 0
			}
			break
		}
	}
	var held *sharedPage
	var pr pageRender
	if src.fragment == nil {
		pr = src.renderUncached()
	} else {
		held = d.cache.acquire(src.key, timing)
		pr = d.cache.renderSwitch(held, src, !snap.Active())
		if pr.row.entry == nil {
			d.cache.release(src.key, held)
			held = nil
		}
	}
	if err := ctx.Err(); err != nil {
		pr = pageRender{err: err}
	}
	if pr.err != nil || !pr.ok || pr.view == nil {
		if held != nil {
			d.cache.release(src.key, held)
		}
		if pr.err != nil {
			return sessionPageData{}, pr, http.StatusServiceUnavailable
		}
		return sessionPageData{}, pr, http.StatusNotFound
	}
	metaStart := timing.Start()
	if held != nil {
		d.cache.holdFor(src.key, held, pageHandoffHold)
	}
	page := d.switchFramePage(snap, r, a, *pr.view, lang, pref, theme)
	timing.End("meta", metaStart, "")
	return page, pr, 0
}

// switchFramePage decorates both metadata-only and fully rendered frame views
// with the same request capabilities and captured assets before hashing them.
func (d *Daemon) switchFramePage(snap *wsdevassets.Snapshot, r *http.Request, a *dashboardAssets, view SessionView, lang, pref, theme string) sessionPageData {
	view.Lang, view.LangPref, view.Theme = lang, pref, theme
	view.Worktrees = d.worktrees != nil
	view.Holders = d.holdersOffered()
	view.CanEditSettings = view.Hosted && !view.IsChild && localViewer(r)
	compact := r.URL.Query().Get("compact") == "1"
	page := sessionPageData{resolvedAssets: a, SessionView: view, SysOpen: localViewer(r), Frame: true, Compact: compact, HideComposer: compact && r.URL.Query().Get("hide_composer") == "1", Companion: d.companion.current().config}
	if d.offersTerminals(r) {
		page.Terminal, _ = XtermAsset()
	}
	page.Kind = frameKindFor(snap, page)
	return page
}

// frameKind names what a framed session page holds outside its regions,
// its <html> and <body> attributes, its title and its slots: its scripts
// and stylesheets, and the layout its mode and capabilities draw. Two framed
// pages of one kind differ only in what a swap replaces.
func frameKind(p sessionPageData) string {
	return frameKindFor(wsdevassets.Current(), p)
}

func frameKindFor(snap *wsdevassets.Snapshot, p sessionPageData) string {
	var script, css string
	a := p.resolvedAssets
	if a == nil {
		a, _ = loadDashboardAssetsFor(snap)
	}
	if a != nil {
		script, css = a.data.FrameScriptFile, a.data.FrameCSSFile
	}
	parts := []string{
		p.Mode(), strconv.FormatBool(p.Worktree != ""), strconv.FormatBool(p.Adapter), p.Terminal,
		strconv.FormatBool(p.SysOpen), strconv.FormatBool(p.Hosted), strconv.FormatBool(p.IsChild),
		strconv.FormatBool(p.Compact), strconv.FormatBool(p.HideComposer), strconv.FormatBool(p.WhiteboardCapable),
		strconv.FormatBool(p.SavedConversation), p.Lang, p.LangPref,
		strconv.FormatBool(p.Worktrees), strconv.FormatBool(p.Holders), script, css,
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:8])
}

type fragmentRegion struct {
	H    string `json:"h"`
	HTML string `json:"html"`
}

// sessionFragment renders p as ?frame=1 does and answers it as the fragment
// route's JSON: the regions straight from p, everything else read back out
// of the rendered page, so a swap draws what a load would.
func sessionFragment(p sessionPageData) ([]byte, error) {
	return sessionFragmentFor(wsdevassets.Current(), p)
}

func sessionFragmentFor(snap *wsdevassets.Snapshot, p sessionPageData) ([]byte, error) {
	return sessionFragmentForContext(context.Background(), snap, p)
}

func sessionFragmentForContext(ctx context.Context, snap *wsdevassets.Snapshot, p sessionPageData) ([]byte, error) {
	a := p.resolvedAssets
	var err error
	if a == nil {
		a, err = loadDashboardAssetsFor(snap)
	}
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p.resolvedAssets = a
	// Tokenize only the outer envelope; region bodies go straight to JSON.
	skeleton := p
	skeleton.regions = nil
	doc, err := renderSessionPageDataFor(snap, skeleton)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out, err := splitFramedPage(doc)
	if err != nil {
		return nil, err
	}
	out.V, out.Kind = fragmentVersion, p.Kind
	out.Assets.ID, out.Assets.Script, out.Assets.CSS = a.data.ID, a.data.FrameScriptFile, a.data.FrameCSSFile
	out.Boot.RID, out.Boot.Mode = p.ReplyID, p.Mode()
	out.Regions = make(map[string]fragmentRegion, len(p.regions))
	for name, r := range p.regions {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		out.Regions[name] = fragmentRegion{r.Hash, string(r.content())}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return json.Marshal(out)
}

type fragmentAnswer struct {
	V      int    `json:"v"`
	Kind   string `json:"kind"`
	Assets struct {
		ID     string `json:"id"`
		Script string `json:"script"`
		CSS    string `json:"css"`
	} `json:"assets"`
	Boot struct {
		RID   string            `json:"rid"`
		Mode  string            `json:"mode"`
		Root  map[string]string `json:"root"`
		Body  map[string]string `json:"body"`
		Title string            `json:"title"`
	} `json:"boot"`
	Regions map[string]fragmentRegion `json:"regions"`
	Slots   map[string]string         `json:"slots"`
}

// splitFramedPage reads a rendered framed page's <html> and <body>
// attributes, its title and each fragmentSlots element's markup, verbatim.
func splitFramedPage(doc string) (fragmentAnswer, error) {
	var out fragmentAnswer
	out.Slots = map[string]string{}
	want := make(map[string]bool, len(fragmentSlots))
	for _, id := range fragmentSlots {
		want[id] = true
	}
	z := html.NewTokenizer(strings.NewReader(doc))
	offset, inTitle := 0, false
	slot, slotStart, depth := "", 0, 0
	for {
		kind := z.Next()
		n := len(z.Raw())
		switch kind {
		case html.ErrorToken:
			if out.Boot.Root == nil || out.Boot.Body == nil {
				return out, fmt.Errorf("framed page has no html or body element")
			}
			return out, nil
		case html.StartTagToken, html.SelfClosingTagToken:
			name, hasAttr := z.TagName()
			tag := string(name)
			attrs := map[string]string{}
			for hasAttr {
				var k, v []byte
				k, v, hasAttr = z.TagAttr()
				attrs[string(k)] = string(v)
			}
			switch {
			case slot != "":
				if kind == html.StartTagToken && !voidBoardTag(tag) {
					depth++
				}
			case tag == "html" && out.Boot.Root == nil:
				out.Boot.Root = attrs
			case tag == "body" && out.Boot.Body == nil:
				out.Boot.Body = attrs
			case tag == "title":
				inTitle = true
			case want[attrs["id"]] && out.Slots[attrs["id"]] == "":
				if kind == html.SelfClosingTagToken || voidBoardTag(tag) {
					out.Slots[attrs["id"]] = doc[offset : offset+n]
				} else {
					slot, slotStart, depth = attrs["id"], offset, 1
				}
			}
		case html.EndTagToken:
			if slot != "" {
				if depth--; depth == 0 {
					out.Slots[slot] = doc[slotStart : offset+n]
					slot = ""
				}
			} else if name, _ := z.TagName(); string(name) == "title" {
				inTitle = false
			}
		case html.TextToken:
			if inTitle {
				out.Boot.Title += html.UnescapeString(string(z.Raw()))
			}
		}
		offset += n
	}
}

// serveNoStoreJSON answers raw with status, never cached (no-store), with a
// diagnostic ETag over its bytes, gzip-compressed when large.
func serveNoStoreJSON(w http.ResponseWriter, r *http.Request, status int, raw []byte) {
	if fragmentCancelled(w, r) {
		return
	}
	timing := requestTiming(r)
	envStart := timing.Start()
	sum := sha256.Sum256(raw)
	timing.End("envelope", envStart, "")
	if fragmentCancelled(w, r) {
		return
	}
	h := w.Header()
	h.Set("ETag", `W/"`+hex.EncodeToString(sum[:16])+`"`)
	h.Set("Cache-Control", "no-store")
	h.Set("Vary", "Accept-Encoding")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Type", "application/json")
	body := timingBodyWriter{writer: w, timing: timing}
	if len(raw) < topicHistoryGzipMin || !acceptsGzip(r.Header.Get("Accept-Encoding")) {
		h.Set("Content-Length", strconv.Itoa(len(raw)))
		w.WriteHeader(status)
		_, _ = body.Write(raw)
		return
	}
	h.Set("Content-Encoding", "gzip")
	w.WriteHeader(status)
	started := timing.Start()
	zw := topicHistoryGzip.Get().(*gzip.Writer)
	zw.Reset(&body)
	_, _ = zw.Write(raw)
	_ = zw.Close()
	zw.Reset(nil)
	topicHistoryGzip.Put(zw)
	body.endCompression(started)
}

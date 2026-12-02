package wsdashboard

import (
	"encoding/hex"
	"net/http"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// Reference previews read only an existing shared page snapshot. In particular,
// do not call cache.get here: a hover must never trigger a store refresh.
func (d *Daemon) handleBoardRef(w http.ResponseWriter, r *http.Request, replyID string) {
	if !readMethod(w, r) {
		return
	}
	target := r.URL.Query().Get("target")
	if !topicTarget.MatchString(target) && !strings.HasPrefix(target, "topic-") || len(target) > 2048 {
		http.Error(w, "invalid reference", http.StatusBadRequest)
		return
	}
	lookupKey := ""
	switch {
	case strings.HasPrefix(target, "item-"):
		lookupKey = "q:" + strings.TrimPrefix(target, "item-")
	case strings.HasPrefix(target, "topic-"):
		name, err := hex.DecodeString(strings.TrimPrefix(target, "topic-"))
		if err != nil || len(name) == 0 {
			http.Error(w, "invalid reference", http.StatusBadRequest)
			return
		}
		lookupKey = "topic:" + string(name)
	default:
		lookupKey = target[:1] + ":" + target
	}
	if !ValidReplyID(replyID) {
		http.NotFound(w, r)
		return
	}
	lang, _ := requestLang(r)
	key := pageKey{replyID: replyID, lang: lang, theme: requestTheme(r)}
	d.cache.mu.Lock()
	page := d.cache.pages[key]
	d.cache.mu.Unlock()
	if page == nil {
		http.Error(w, "preview temporarily unavailable", http.StatusServiceUnavailable)
		return
	}
	// Never wait behind a source refresh, which can itself be waiting on I/O.
	if !page.mu.TryLock() {
		http.Error(w, "preview temporarily unavailable", http.StatusServiceUnavailable)
		return
	}
	reads, _ := page.r.reads.(*sessionReads)
	var ref wswhiteboard.Reference
	if page.r.ok && reads != nil {
		ref = reads.page.References[lookupKey]
	}
	page.mu.Unlock()
	if ref.Anchor == "" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, struct {
		Title   string `json:"title"`
		Summary string `json:"summary"`
		Status  string `json:"status"`
	}{ref.Label, ref.Summary, ref.Status})
}

const wrefHoverModule = "wref-hover.mjs"

var wrefHoverOnce = sync.OnceValues(func() (string, []byte) {
	body, err := generatedAssetFrom(nil, wrefHoverModule)
	return hashFrontendModule("wref-hover", body, err)
})

func wrefHoverAsset() (string, []byte) {
	if devAssets.Load() != nil {
		body, err := generatedAsset(wrefHoverModule)
		return hashFrontendModule("wref-hover", body, err)
	}
	return wrefHoverOnce()
}

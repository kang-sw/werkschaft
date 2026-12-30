//go:build browser

package wsdashboard

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

func TestCardOpenConfirmBrowser(t *testing.T) {
	f := startOutsideBrowser(t)
	writeFile(t, filepath.Join(f.away, "review.txt"), "first line\nprivate review contents\n")
	writeFile(t, filepath.Join(f.away, "moved.txt"), "original file")
	// The test driver can ask the real lead to open only fixture paths. All
	// metadata and decisions go through the authenticated dashboard itself.
	requests := map[string]CardOpenRequest{
		"/file":    {Kind: CardOpenPreview, Path: filepath.Join(f.away, "review.txt"), Line: 2},
		"/dir":     {Kind: CardOpenExplorer, Path: filepath.Join(f.away, "dir")},
		"/moved":   {Kind: CardOpenPreview, Path: filepath.Join(f.away, "moved.txt")},
		"/dismiss": {Kind: CardOpenPreview, Path: filepath.Join(f.away, "secret.txt")},
	}
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "expected POST", http.StatusMethodNotAllowed)
			return
		}
		if r.URL.Path == "/expire" {
			hub := &f.d.cardOpens
			hub.mu.Lock()
			hub.now = func() time.Time { return time.Now().Add(cardOpenQueueTTL) }
			hub.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		req, ok := requests[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		req.ReplyID, req.Focus = "livesession", true
		result, err := f.d.OpenSessionCard(r.Context(), req)
		if err != nil || result.Status != CardOpenPendingConfirmation || result.Path != "" {
			http.Error(w, "expected path-free pending confirmation", http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(result.RequestID)
	}))
	defer control.Close()
	runOutsideBrowser(t, f, "card-open-confirm", control.URL)
}

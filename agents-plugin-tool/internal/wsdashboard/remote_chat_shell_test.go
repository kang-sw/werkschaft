package wsdashboard

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRemoteChatShellBridgePrefetchFlag(t *testing.T) {
	f := remoteFixture(t, nil, nil)
	for _, enabled := range []bool{true, false} {
		if enabled {
			f.d.SetRemoteBridge(f.bridge)
		} else {
			f.d.SetRemoteBridge(nil)
		}
		w := httptest.NewRecorder()
		f.d.serveShellStatus(w, authRequest(http.MethodGet, "/", ""), nil, "/?frame=1", http.StatusOK)
		if w.Code != http.StatusOK {
			t.Fatalf("bridge=%v: %d: %s", enabled, w.Code, w.Body)
		}
		marker := strings.Contains(w.Body.String(), `id="rc-trigger-wrap" data-remote-bridge="1"`)
		if marker != enabled {
			t.Fatalf("bridge=%v: prefetch marker=%v", enabled, marker)
		}
	}
	remoteError(t, remoteRequest(t, f.d, http.MethodGet, "sessions", ""), http.StatusServiceUnavailable, "bridge_unavailable")
}

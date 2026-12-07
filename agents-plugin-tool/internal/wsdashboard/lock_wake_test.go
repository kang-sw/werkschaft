package wsdashboard

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestSendLockWakeBearerAndBody(t *testing.T) {
	for _, status := range []int{http.StatusNoContent, http.StatusNotFound} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			var got LockWakeBody
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != LockWakePath || r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer secret" || r.Header.Get("Origin") != "" {
					t.Errorf("invalid wake request: %s %s %v", r.Method, r.URL.Path, r.Header)
				}
				if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
					t.Error(err)
				}
				w.WriteHeader(status)
			}))
			defer server.Close()
			_, rawPort, _ := net.SplitHostPort(server.Listener.Addr().String())
			port, _ := strconv.Atoi(rawPort)
			ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 5*time.Second))
			defer cancel()
			body := LockWakeBody{Domain: "domain", Lane: "default", Event: "waiting", PID: 123, ETA: "15m", Profile: "remote", Notice: "exclusive", Remote: json.RawMessage(`{"host":"target"}`)}
			err := SendLockWake(ctx, server.Client(), Endpoint{Port: port, Token: "secret"}, body)
			if (err == nil) != (status == http.StatusNoContent) {
				t.Fatal(err)
			}
			if got.Domain != body.Domain || got.Lane != body.Lane || got.Event != body.Event || got.PID != body.PID || got.ETA != body.ETA || got.Profile != body.Profile || got.Notice != body.Notice || string(got.Remote) != string(body.Remote) {
				t.Fatalf("%+v", got)
			}
		})
	}
}

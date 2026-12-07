package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wslockview"
)

type wakeLockService struct{ p *wslockview.Projector }

func (s wakeLockService) LockProjection() *wslockview.Projector                     { return s.p }
func (s wakeLockService) RemoteFence(context.Context, string, string, string) error { return nil }
func (s wakeLockService) RemoteSnapshot(context.Context, string, string) (json.RawMessage, error) {
	return nil, nil
}

func TestLockWakeAuthAndProjection(t *testing.T) {
	p, err := wslockview.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	d := &Daemon{endpoint: Endpoint{Token: "secret"}}
	d.SetLockService(wakeLockService{p})
	domain := uuid.NewString()
	p.Track(domain, execjob.LockMeta{ExecID: "exec_test", Owner: "lead", Lane: "heavy", Profile: "build"})
	body := func(id, lane string, remote bool) string {
		value := map[string]any{"domain": id, "lane": lane, "event": "syncing"}
		if remote {
			value["profile"] = "build"
			value["remote"] = map[string]any{"state": "syncing", "position": 0}
		}
		b, _ := json.Marshal(value)
		return string(b)
	}
	for _, tc := range []struct {
		name, token, addr, body string
		want                    int
	}{
		{"bearer absent", "", "127.0.0.1:12", body(domain, "heavy", true), 401},
		{"bearer wrong", "bad", "127.0.0.1:12", body(domain, "heavy", true), 401},
		{"remote peer", "secret", "192.0.2.7:12", body(domain, "heavy", true), 401},
		{"uuid", "secret", "127.0.0.1:12", body("bad", "heavy", true), 400},
		{"lane", "secret", "127.0.0.1:12", body(domain, "../bad", true), 400},
		{"bounded", "secret", "127.0.0.1:12", body(domain, "heavy", true) + strings.Repeat(" ", 1<<20), 400},
		{"older body", "secret", "127.0.0.1:12", body(uuid.NewString(), "heavy", false), 204},
		{"remote wake", "secret", "127.0.0.1:12", body(domain, "heavy", true), 204},
		{"new outcome body", "secret", "127.0.0.1:12", fmt.Sprintf(`{"domain":%q,"lane":"heavy","event":"syncing","profile":"build","remote":{"state":"syncing","position":0},"outcome":"timeout","exit_code":124,"signal":"terminated","enqueued_at":100,"started_at":200,"finished_at":300,"timeout_sec":1,"command":"build","cwd":"tree","sync_dirs":["src"],"fetch_paths":["out"],"fetch_status":{"state":"partial","fetched":[],"missing":["out"]},"future_field":true}`, domain), 204},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1"+LockWakePath, strings.NewReader(tc.body))
			req.RemoteAddr = tc.addr
			if tc.token != "" {
				req.Header.Set("Authorization", "Bearer "+tc.token)
			}
			out := httptest.NewRecorder()
			d.Handler().ServeHTTP(out, req)
			if out.Code != tc.want {
				t.Fatalf("status=%d want=%d body=%s", out.Code, tc.want, out.Body.String())
			}
		})
	}
	if state, _ := p.Status("heavy", domain); state != "syncing" {
		t.Fatal(state)
	}
	exempt := httptest.NewRequest(http.MethodPost, "http://127.0.0.1"+LockWakePath, nil)
	exempt.RemoteAddr = "127.0.0.1:12"
	if !accessExempt(exempt) {
		t.Fatal("machine route not exempt")
	}
	exempt.RemoteAddr = "192.0.2.7:12"
	exempt.Header.Set("Authorization", "Bearer secret")
	refused := httptest.NewRecorder()
	d.handleLockWake(refused, exempt)
	if refused.Code != http.StatusForbidden {
		t.Fatalf("remote handler=%d", refused.Code)
	}
	_, err = d.DaemonCurl(context.Background(), DaemonCurlRequest{Method: "POST", Path: LockWakePath})
	if control, ok := IsDaemonControlError(err); !ok || control.Code != "forbidden_path" {
		t.Fatalf("self curl=%v", err)
	}
}

package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsremote"
	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
	"github.com/kang-sw/devenv/internal/wsremoterelay"
)

func accountRoute(t *testing.T, f *remoteRouteFixture, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	return remoteRequest(t, f.d, "POST", "serve/account/"+path, body)
}
func TestRemoteAccountMembershipRoutes(t *testing.T) {
	relay, err := wsremoterelay.NewServer(wsremoterelay.Config{AccountBootstrapToken: "bootstrap-secret"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = relay.Close() })
	server := httptest.NewServer(relay)
	t.Cleanup(server.Close)
	a, b := remoteFixture(t, nil, nil), remoteFixture(t, nil, nil)
	join := func(f *remoteRouteFixture, token, label string) {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"relay_url": server.URL, "bootstrap_token": token, "host_label": label})
		remoteObject(t, accountRoute(t, f, "join", string(body)), 200, "state", "subjects")
	}
	join(a, "bootstrap-secret", "")
	join(b, "", "second")
	status := remoteRequest(t, a.d, "GET", "serve/account/status", "")
	remoteObject(t, status, 200, "shared_deploy", "account_id")
	for _, secret := range []string{"bootstrap-secret", "token_hash", "private", "host_token"} {
		if strings.Contains(status.Body.String(), secret) {
			t.Fatalf("status exposed %s", secret)
		}
	}
	pending := remoteRequest(t, a.d, "GET", "serve/account/enrollments", "")
	obj := remoteObject(t, pending, 200, "enrollments")
	if strings.Contains(pending.Body.String(), "token_hash") {
		t.Fatal("enrollment hash leaked")
	}
	var rows []struct {
		EnrollmentID string `json:"enrollment_id"`
		SAS          string `json:"sas"`
	}
	if err = json.Unmarshal(obj["enrollments"], &rows); err != nil || len(rows) != 1 || len(rows[0].SAS) != 6 {
		t.Fatalf("pending=%s err=%v", pending.Body, err)
	}
	remoteError(t, accountRoute(t, a, "approve", fmt.Sprintf(`{"enrollment_id":%q,"sas":"bad"}`, rows[0].EnrollmentID)), 400, "sas_mismatch")
	remoteObject(t, accountRoute(t, a, "approve", fmt.Sprintf(`{"enrollment_id":%q,"sas":%q,"approver":false}`, rows[0].EnrollmentID, rows[0].SAS)), 200, "subjects")
	if err = b.bridge.Account().PollActivation(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"serve/disconnect", "serve/config", "serve/cf-deploy/start"} {
		body := "{}"
		method := "POST"
		if path == "serve/config" {
			method = "PUT"
			body = `{"transport_kind":"direct_relay_ws","relay_url":"https://other.example","host_token":"replacement"}`
		}
		remoteError(t, remoteRequest(t, b.d, method, path, body), 409, "account_member")
	}
	if b.bridge.Account().Status().State != "member" {
		t.Fatal("legacy mutation changed membership")
	}
	if err = b.bridge.Account().Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	remoteError(t, accountRoute(t, b, "leave", `{"force":false}`), 409, "needs_approver_revoke")
	remoteError(t, remoteRequest(t, b.d, "POST", "serve/cf-deploy/teardown", `{}`), 409, "needs_approver_revoke")
	remoteObject(t, accountRoute(t, b, "leave", `{"force":true}`), 200, "still_active", "remote_revoked")
	var key string
	for _, s := range a.bridge.Account().Status().Subjects {
		if s.Label == "second" {
			key = s.Ed25519Pub
		}
	}
	if key == "" {
		t.Fatal("missing second host")
	}
	body := fmt.Sprintf(`{"ed25519_pub":%q,"mode":"retire","since_log_seq":0}`, key)
	remoteObject(t, accountRoute(t, a, "affected", body), 200, "subjects")
	remoteObject(t, accountRoute(t, a, "revoke", body), 200, "subjects")
	remoteObject(t, accountRoute(t, a, "sync", `{}`), 200, "subjects")
	remoteObject(t, accountRoute(t, a, "leave", `{"force":false}`), 200, "remote_revoked")
}

func TestRemoteAccountErrorMapping(t *testing.T) {
	cases := []struct {
		err    error
		status int
		code   string
	}{
		{&wsremote.AccountLeaveError{Cause: errors.New("secret")}, 409, "needs_approver_revoke"},
		{&account.Error{Code: "issuer_invalid"}, 403, "issuer_invalid"},
		{&account.Error{Code: "not_member"}, 409, "not_member"},
		{&account.Error{Code: "invalid_record"}, 400, "invalid_record"},
		{errors.New("secret"), 400, "account_failed"},
		{wsremote.ErrDeployRunning, 409, "deploy_running"},
		{wsremote.ErrSharedConfirmationRequired, 400, "confirmation_required"},
		{&wsremote.DeployStepError{Code: "shared_probe_failed", Message: "secret"}, 502, "shared_probe_failed"},
	}
	for _, status := range []int{400, 401, 403, 404, 409, 429, 500, 503} {
		cases = append(cases, struct {
			err    error
			status int
			code   string
		}{&wsremote.AccountHTTPError{StatusCode: status, Protocol: &account.Error{Code: "unauthorized"}}, status, "unauthorized"})
	}
	cases = append(cases, struct {
		err    error
		status int
		code   string
	}{&wsremote.AccountHTTPError{StatusCode: 502, Protocol: &account.Error{Code: "secret"}}, 502, "account_failed"})
	for _, tc := range cases {
		w := httptest.NewRecorder()
		w.Header().Set("Cache-Control", "no-store")
		remoteAccountError(w, tc.err)
		remoteError(t, w, tc.status, tc.code)
		if strings.Contains(w.Body.String(), "secret") {
			t.Fatal("raw error exposed")
		}
	}
}

func TestRemoteAccountGates(t *testing.T) {
	f := remoteFixture(t, nil, nil)
	for _, path := range []string{"status", "enrollments", "deploy", "finish-setup", "join", "approve", "revoke", "affected", "sync", "leave", "delete-shared-worker"} {
		t.Run(path, func(t *testing.T) {
			remoteError(t, remoteRequest(t, f.d, "DELETE", "serve/account/"+path, `{}`), 405, "method_not_allowed")
			r := authRequest("POST", "/api/remote/serve/account/"+path, `{}`)
			r.Header.Set("Origin", "http://"+r.Host)
			remoteError(t, authServe(f.d, r), 401, "unauthorized")
			r = authRequest("POST", "/api/remote/serve/account/"+path, `{}`)
			r.AddCookie(authCookie(t, f.d))
			r.Header.Set("Origin", "https://evil.invalid")
			remoteError(t, authServe(f.d, r), 403, "forbidden")
			if path != "status" && path != "enrollments" {
				for _, body := range []string{`[]`, `{} {}`, `{"x":"` + strings.Repeat("x", 1<<20) + `"}`} {
					remoteError(t, accountRoute(t, f, path, body), 400, "invalid_request")
				}
			}
		})
	}
	remoteError(t, accountRoute(t, f, "delete-shared-worker", `{}`), 400, "confirmation_required")
	remoteError(t, accountRoute(t, f, "delete-shared-worker", `{"confirm":"wrong"}`), 400, "confirmation_required")
	f.d.SetRemoteBridge(nil)
	remoteError(t, remoteRequest(t, f.d, http.MethodGet, "serve/account/status", ""), 503, "bridge_unavailable")
}

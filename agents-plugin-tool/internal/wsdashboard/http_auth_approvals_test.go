package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func httpAuthTestCard(id string) ApprovalCard {
	return ApprovalCard{ID: id, Requester: "child", Label: "worker", Kind: "curl", Scope: "slt_a", Digest: strings.Repeat("ab", 32),
		Facts: json.RawMessage(`{"slot_id":"slt_a","method":"POST","has_query":true}`)}
}

// newHTTPAuthApprovalFixture has two waiting approvals and no metadata store,
// which is also what an unreadable request store looks like.
func newHTTPAuthApprovalFixture(t *testing.T) (*httpAuthRouteFixture, *httpAuthOwnerHost, *syncLogBuf) {
	t.Helper()
	owner, log := &httpAuthOwnerHost{cards: []ApprovalCard{httpAuthTestCard("apr_1"), httpAuthTestCard("apr_2")}}, &syncLogBuf{}
	d := &Daemon{agents: owner, log: log}
	return &httpAuthRouteFixture{pageFixture: &pageFixture{d: d}, host: &owner.httpAuthRouteHost}, owner, log
}

func (f *httpAuthRouteFixture) approvalNonce(t *testing.T, id string) string {
	t.Helper()
	return f.mint(t, "approval-nonce", map[string]string{"approval_id": id})
}

func TestHTTPAuthApprovalQueueView(t *testing.T) {
	f := newHTTPAuthDelegationFixture(t)
	view := func(status int) map[string]json.RawMessage {
		t.Helper()
		got, out := f.call(t, http.MethodGet, "requests", nil)
		if got != status {
			t.Fatalf("requests: %d %s", got, httpAuthRouteCode(out))
		}
		return out
	}
	if out := view(http.StatusOK); len(out) != 2 || string(out["requests"]) != "[]" || string(out["approvals"]) != "[]" {
		t.Fatalf("empty queues = %v", out)
	}
	card := httpAuthTestCard("apr_1")
	f.owner.cards = []ApprovalCard{card}
	out := view(http.StatusOK)
	want, _ := json.Marshal([]ApprovalCard{card})
	if len(out) != 2 || string(out["requests"]) != "[]" || string(out["approvals"]) != string(want) {
		t.Fatalf("queues = %s %s, want %s", out["requests"], out["approvals"], want)
	}

	// Approvals expire within minutes, so a broken request store never hides them.
	f.d.meta, f.d.httpAuthProposals.loaded = nil, false
	f.d.httpAuthProposals.pending.Store(nil)
	out = view(http.StatusOK)
	if string(out["requests"]) != "[]" || string(out["requests_unavailable"]) != "true" || string(out["approvals"]) != string(want) {
		t.Fatalf("queues in an outage = %v", out)
	}
	f.owner.cards = nil
	if out := view(http.StatusServiceUnavailable); httpAuthRouteCode(out) != "requests_unavailable" {
		t.Fatalf("outage without approvals = %s", httpAuthRouteCode(out))
	}
}

func TestHTTPAuthApprovalDecisions(t *testing.T) {
	f, owner, _ := newHTTPAuthApprovalFixture(t)
	decide := func(id, nonce string, approve bool) map[string]any {
		return map[string]any{"approval_id": id, "approve": approve, "nonce": nonce}
	}
	yes, no := f.approvalNonce(t, "apr_1"), f.approvalNonce(t, "apr_2")
	status, out := f.call(t, http.MethodPost, "decide", decide("apr_1", yes, true))
	if status != http.StatusOK || string(out["approval_id"]) != `"apr_1"` || string(out["status"]) != `"approved"` {
		t.Fatalf("approve: %d %v", status, out)
	}
	if status, out = f.call(t, http.MethodPost, "decide", decide("apr_2", no, false)); status != http.StatusOK || string(out["status"]) != `"denied"` {
		t.Fatalf("deny: %d %v", status, out)
	}
	want := []string{"apr_1=true", "apr_2=false"}
	if !slices.Equal(owner.decisions, want) {
		t.Fatalf("decisions = %v", owner.decisions)
	}

	// A nonce answers one approval once.
	f.expectError(t, "decide", decide("apr_1", yes, true), http.StatusForbidden, "invalid_nonce")
	crossed := f.approvalNonce(t, "apr_1")
	f.expectError(t, "decide", decide("apr_2", crossed, true), http.StatusForbidden, "invalid_nonce")
	f.expectError(t, "decide", decide("apr_1", crossed, true), http.StatusForbidden, "invalid_nonce")
	f.expectError(t, "decide", decide("apr_1", "", true), http.StatusForbidden, "invalid_nonce")
	other := f.d.httpAuthNonces.mint(httpAuthNonceIntent{ApprovalID: "apr_1"})
	f.expectError(t, "decide", decide("apr_1", other, true), http.StatusForbidden, "invalid_nonce")

	// A decision is the ID and the answer. A denial is final, so an answer is
	// never assumed, and an incomplete body leaves the nonce usable.
	nonce := f.approvalNonce(t, "apr_1")
	f.expectError(t, "decide", map[string]any{"approval_id": "apr_1", "nonce": nonce}, http.StatusBadRequest, "approve_required")
	f.expectError(t, "decide", map[string]any{"approve": true, "nonce": nonce}, http.StatusBadRequest, "approval_required")
	for _, extra := range []string{"approver", "actor", "facts", "digest", "scope"} {
		body := decide("apr_1", nonce, true)
		body[extra] = "x"
		f.expectError(t, "decide", body, http.StatusBadRequest, "invalid_json")
	}
	f.expectError(t, "approval-nonce", map[string]any{"approval_id": []string{"apr_1", "apr_2"}}, http.StatusBadRequest, "invalid_json")
	f.expectError(t, "approval-nonce", `{}`, http.StatusBadRequest, "approval_required")
	f.expectError(t, "approval-nonce", map[string]string{"approval_id": "apr_9"}, http.StatusNotFound, "approval_not_found")
	if !slices.Equal(owner.decisions, want) {
		t.Fatalf("a refused decision reached the queue: %v", owner.decisions)
	}
	if status, _ := f.call(t, http.MethodPost, "decide", decide("apr_1", nonce, false)); status != http.StatusOK {
		t.Fatalf("nonce spent by an incomplete body: %d", status)
	}
}

func TestHTTPAuthApprovalRefusedDecision(t *testing.T) {
	f, owner, log := newHTTPAuthApprovalFixture(t)
	const detail = "synthetic-queue-detail"
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{httpAuthStatusErr(http.StatusNotFound), http.StatusNotFound, "approval_not_found"},
		{httpAuthStatusErr(http.StatusConflict), http.StatusConflict, "approval_changed"},
		{httpAuthStatusErr(http.StatusServiceUnavailable), http.StatusServiceUnavailable, "approvals_unavailable"},
		{errors.New(detail), http.StatusInternalServerError, "internal"},
	} {
		owner.decideErr = tc.err
		nonce := f.approvalNonce(t, "apr_1")
		body := map[string]any{"approval_id": "apr_1", "approve": true, "nonce": nonce}
		f.expectError(t, "decide", body, tc.status, tc.code)
		f.expectError(t, "decide", body, http.StatusForbidden, "invalid_nonce")
	}
	if text := log.String(); !strings.Contains(text, "*errors.errorString") || strings.Contains(text, detail) {
		t.Fatalf("diagnostic = %q", text)
	}

	// A host without the queue has nothing to list and takes no decision.
	nonce := f.approvalNonce(t, "apr_1")
	f.d.agents = &httpAuthRouteHost{}
	f.expectError(t, "approval-nonce", map[string]string{"approval_id": "apr_1"}, http.StatusServiceUnavailable, "approvals_unavailable")
	f.expectError(t, "decide", map[string]any{"approval_id": "apr_1", "approve": true, "nonce": nonce}, http.StatusServiceUnavailable, "approvals_unavailable")
	if got := f.d.httpAuthPendingApprovals(); got == nil || len(got) != 0 {
		t.Fatalf("approvals without a queue = %v", got)
	}
}

// An agent's daemon.curl reaches neither the settings nor the decisions.
func TestHTTPAuthApprovalRefusedOverDaemonCurl(t *testing.T) {
	owner := &httpAuthOwnerHost{cards: []ApprovalCard{httpAuthTestCard("apr_1")}}
	f := startPageFixture(t, func(o *DaemonOptions) { o.Agents = owner })
	routes := &httpAuthRouteFixture{pageFixture: f}
	body, _ := json.Marshal(map[string]any{"approval_id": "apr_1", "approve": true, "nonce": routes.approvalNonce(t, "apr_1")})
	for _, path := range []string{"/decide", "/approval-nonce", "/delegation", "/delegation-nonce", "/requests", "/slots", "/./decide", "//decide", "/%64ecide", "/DECIDE"} {
		for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodPut} {
			req := DaemonCurlRequest{Method: method, Path: httpAuthRoutePrefix + path}
			if method != http.MethodGet {
				req.Body = string(body)
			}
			_, err := f.d.DaemonCurl(context.Background(), req)
			if dce, ok := IsDaemonControlError(err); !ok || dce.Code != "forbidden_path" {
				t.Errorf("%s %s: %v", method, path, err)
			}
		}
	}
	if len(owner.decisions) != 0 || len(owner.ended()) != 0 {
		t.Fatalf("daemon.curl decided %v", owner.decisions)
	}
}

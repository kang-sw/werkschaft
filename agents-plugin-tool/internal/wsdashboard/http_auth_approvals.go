package wsdashboard

import (
	"errors"
	"net/http"
)

// The owner's side of the single-use approval queue (request_approval.go).
// The queue belongs to the agent runner and is memory only, so it needs neither
// the request store nor a session page. A decision names one approval ID and
// nothing else: the actor is the trusted owner route, and the facts are the
// ones the queue already holds.

func (d *Daemon) httpAuthApprovalHost() (OwnerApprovalHost, error) {
	host, ok := d.agents.(OwnerApprovalHost)
	if !ok {
		return nil, httpAuthFail(http.StatusServiceUnavailable, "approvals_unavailable")
	}
	return host, nil
}

// httpAuthPendingApprovals returns the approvals waiting for the owner, never
// nil.
func (d *Daemon) httpAuthPendingApprovals() []ApprovalCard {
	host, err := d.httpAuthApprovalHost()
	if err != nil {
		return []ApprovalCard{}
	}
	if cards := host.PendingOwnerApprovals(); cards != nil {
		return cards
	}
	return []ApprovalCard{}
}

// httpAuthApprovalError maps a refused decision to its fixed code.
func httpAuthApprovalError(err error) error {
	var status interface{ HTTPStatus() int }
	if errors.As(err, &status) {
		switch status.HTTPStatus() {
		case http.StatusNotFound:
			return httpAuthFail(http.StatusNotFound, "approval_not_found")
		case http.StatusConflict:
			return httpAuthFail(http.StatusConflict, "approval_changed")
		case http.StatusServiceUnavailable:
			return httpAuthFail(http.StatusServiceUnavailable, "approvals_unavailable")
		}
	}
	return err
}

type httpAuthApprovalNonceBody struct {
	ApprovalID string `json:"approval_id"`
}

// httpAuthApprovalNonce mints the nonce of one decision on an approval that
// waits for the owner now.
func (d *Daemon) httpAuthApprovalNonce(w http.ResponseWriter, r *http.Request) (any, error) {
	var body httpAuthApprovalNonceBody
	if err := decodeHTTPAuthBody(w, r, &body); err != nil {
		return nil, err
	}
	if body.ApprovalID == "" {
		return nil, httpAuthFail(http.StatusBadRequest, "approval_required")
	}
	if _, err := d.httpAuthApprovalHost(); err != nil {
		return nil, err
	}
	for _, card := range d.httpAuthPendingApprovals() {
		if card.ID == body.ApprovalID {
			return d.mintHTTPAuthNonce(httpAuthNonceIntent{Action: httpAuthNonceApproval, ApprovalID: card.ID})
		}
	}
	return nil, httpAuthFail(http.StatusNotFound, "approval_not_found")
}

type httpAuthApprovalBody struct {
	ApprovalID string `json:"approval_id"`
	Approve    *bool  `json:"approve"`
	Nonce      string `json:"nonce"`
}

type httpAuthApprovalResult struct {
	ApprovalID string `json:"approval_id"`
	Status     string `json:"status"`
}

// httpAuthApprovalDecide records the owner's answer. approve must be present:
// a denial is final, so a missing member never counts as one.
func (d *Daemon) httpAuthApprovalDecide(w http.ResponseWriter, r *http.Request) (any, error) {
	var body httpAuthApprovalBody
	if err := decodeHTTPAuthBody(w, r, &body); err != nil {
		return nil, err
	}
	switch {
	case body.ApprovalID == "":
		return nil, httpAuthFail(http.StatusBadRequest, "approval_required")
	case body.Approve == nil:
		return nil, httpAuthFail(http.StatusBadRequest, "approve_required")
	}
	host, err := d.httpAuthApprovalHost()
	if err != nil {
		return nil, err
	}
	intent, err := d.consumeHTTPAuthIntent(body.Nonce, httpAuthNonceApproval)
	if err != nil {
		return nil, err
	}
	if intent.ApprovalID != body.ApprovalID {
		return nil, httpAuthFail(http.StatusForbidden, "invalid_nonce")
	}
	if err := host.DecideOwnerApproval(body.ApprovalID, *body.Approve); err != nil {
		return nil, httpAuthApprovalError(err)
	}
	status := "denied"
	if *body.Approve {
		status = "approved"
	}
	return httpAuthApprovalResult{ApprovalID: body.ApprovalID, Status: status}, nil
}

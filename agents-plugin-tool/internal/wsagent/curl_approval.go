package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"sync"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// curlApprovalKind is ws/curl's capability kind; its scope is the immutable
// HTTP auth slot ID.
const curlApprovalKind = "curl"

// curlApprover reports whether id is an open, writable, hosted top-level lead
// that may use slot now, with its open generation.
func (r *Runner) curlApprover(id, slot string, shared bool) (uint64, bool) {
	lead, why := r.curlAuthority(id)
	if why != "" || !lead.managed() || !shared && !slices.Contains(lead.rec.CurlSlotGrants, slot) {
		return 0, false
	}
	return lead.rec.OpenGen, true
}

// requestCurlApproval is CurlSession.RequestApproval for conversation owner at
// open generation gen.
func (r *Runner) requestCurlApproval(owner string, gen uint64, a wsdashboard.CurlApproval) (wsdashboard.CurlApprovalResult, error) {
	live, why := r.curlAuthority(owner)
	if why != "" {
		return wsdashboard.CurlApprovalResult{}, errors.New(why)
	}
	facts, err := json.Marshal(a.Facts)
	if err != nil {
		return wsdashboard.CurlApprovalResult{}, err
	}
	slot, shared := a.Facts.SlotID, a.Shared
	req := brokerRequest{
		requester: owner, gen: gen, label: approvalLabel(live.rec.Label),
		kind: curlApprovalKind, scope: slot, digest: a.Digest, facts: facts,
		ask: "send one HTTP request with a stored credential", retry: "ws/curl",
		current: a.Current,
		admit: func() error {
			now, why := r.curlAuthority(owner)
			switch {
			case why != "":
				return errors.New(why)
			case now.rec.OpenGen != gen || now.rec.Parent == nil:
				return errors.New(curlBindingRefusal)
			}
			return r.curlFenceRefusal(owner)
		},
	}
	if a.Delegable && !a.Facts.MetadataUnavailable {
		req.eligible = func(id string) (uint64, bool) { return r.curlApprover(id, slot, shared) }
	}
	pending, grant, err := r.requestApproval(req)
	if err != nil || grant == nil {
		return wsdashboard.CurlApprovalResult{PendingID: pending}, err
	}
	return wsdashboard.CurlApprovalResult{
		Granted: func(slotID string) bool { return r.approvalLive(grant, slotID) },
		Release: func() { r.releaseApproval(grant) },
	}, nil
}

// InvalidateCurlApprovals ends every pending, approved and in-use approval of
// slotID. The auth store calls it after an edit or a delegation change is
// visible. It never blocks and takes no lock but the broker's own.
func (r *Runner) InvalidateCurlApprovals(slotID string) {
	r.invalidateApprovals(curlApprovalKind, slotID)
}

// curlSlotsRevoked follows a published change of lead's grant list.
func (r *Runner) curlSlotsRevoked(lead string, before, after []string) {
	removed := slices.DeleteFunc(slices.Clone(before), func(id string) bool { return slices.Contains(after, id) })
	if len(removed) > 0 {
		r.approverLost(lead, 0, curlApprovalKind, removed)
	}
}

// preflightCurl runs a transfer's preflight once. It reads the request's files,
// so it holds one of the session's request slots; reserved reports that the
// caller still holds it, for admitCurlJob to take over.
func (r *Runner) preflightCurl(ctx context.Context, owner string, preflight func(context.Context) (wsdashboard.CurlApprovalResult, error)) (pending string, release func(), err error) {
	if err := r.reserveCurlPreflight(owner); err != nil {
		return "", nil, err
	}
	reserved := false
	defer func() {
		if !reserved {
			r.dropCurlPreflight(owner)
		}
	}()
	auth, err := preflight(ctx)
	release = func() {}
	if auth.Release != nil {
		release = sync.OnceFunc(auth.Release)
	}
	switch {
	case err != nil:
	case auth.PendingID != "":
		release()
		return auth.PendingID, nil, nil
	case auth.Granted == nil:
		err = errors.New("the HTTP request was not authorized")
	default:
		err = ctx.Err()
	}
	if err != nil {
		release()
		return "", nil, err
	}
	reserved = true
	return "", release, nil
}

// curlApprovalAudit is the audit metadata of a request that was not sent. The
// path is left out: it can hold a credential, and without the resolved one
// nothing here can redact it.
func curlApprovalAudit(f wsdashboard.CurlApprovalFacts) wsdashboard.CurlAudit {
	audit := wsdashboard.CurlAudit{Method: f.Method}
	if u, err := url.Parse(f.Target); err == nil {
		audit.Host = u.Host
	}
	return audit
}

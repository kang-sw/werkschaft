package wsdashboard

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"hash"
	"net/url"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/kang-sw/devenv/internal/wshttpauth"
)

// A session without managed access may use one stored slot for one exact
// request, once approved. Its transfer reads the files and builds the payload
// first, asks with a digest of all of it, and sends those same bytes only
// under a consumed approval. Nothing here reads a credential.

var (
	// errHTTPAuthNoSingleSlot names no slot: the asking session holds none, so
	// it must not learn which ones exist or match.
	errHTTPAuthNoSingleSlot = errors.New("no single stored HTTP auth credential can be chosen for this request; pass slot with an exact slot ID or name, or ask the lead to send it")
	errHTTPAuthNotApproved  = errors.New("the HTTP request has no live approval; repeat the call to ask for one")
)

// httpAuthApproval makes a pinned slot usable only through one consumed
// approval. granted is nil until then, and again after its release.
type httpAuthApproval struct {
	binding httpAuthApprovalBinding
	granted atomic.Pointer[func(slotID string) bool]
}

// httpAuthApprovalBinding is what an open request relies on. The broker keeps
// it, so it holds the service and bounded slot metadata only.
type httpAuthApprovalBinding struct {
	slot   wshttpauth.Slot
	gen    uint64 // the stored slot's or the linked key's generation
	policy httpAuthPolicy
}

// current reports whether nothing changed. It admits no token refresh: an
// approval covers the generation the approver was asked about.
func (b httpAuthApprovalBinding) current() bool {
	if !b.policy.current() {
		return false
	}
	if b.slot.ID == wshttpauth.LinkedOpenRouterID {
		return true
	}
	slot, _, gen, err := b.policy.a.store.Lookup(b.slot.ID)
	return err == nil && gen == b.gen && httpAuthSameBinding(slot, b.slot)
}

// resolveApproval is resolveSession for a session that must ask: every slot
// counts as ungranted, and exactly one must be selected.
func (a *HTTPAuth) resolveApproval(u *url.URL, requested string, session CurlSession) (*url.URL, *httpAuthTarget, error) {
	if session.Authorize == nil {
		return nil, nil, errors.New("HTTP session authorization is unavailable")
	}
	out, t, err := a.resolve(u, requested, func(s wshttpauth.Slot) bool {
		return s.Visibility == wshttpauth.DefaultShared || s.Visibility == wshttpauth.ExplicitGrant
	})
	if err != nil {
		for _, plain := range []error{errHTTPAuthUnavailable, errCurlTarget, errHTTPAuthUnsafePath, errHTTPAuthDowngrade, errHTTPAuthChanged} {
			if errors.Is(err, plain) {
				return nil, nil, err
			}
		}
		return nil, nil, errHTTPAuthNoSingleSlot
	}
	if t == nil {
		return out, nil, nil
	}
	b := httpAuthApprovalBinding{slot: t.slot, gen: t.gen.Load(), policy: a.policy(t.slot.ID)}
	b.slot.Scopes = nil // unused, and shared with the store's copy
	if t.slot.ID == wshttpauth.LinkedOpenRouterID {
		b.gen = b.policy.LinkedGeneration
	}
	t.live, t.session, t.approval = session.Authorize, true, &httpAuthApproval{binding: b}
	return out, t, nil
}

// checkPrepared re-reads everything but the approval itself: the session, the
// delegation policy and the pinned slot.
func (t *httpAuthTarget) checkPrepared(advanced bool) error {
	if t.live == nil || t.live() != nil {
		return errCurlUnauthorized
	}
	if !t.approval.binding.policy.current() {
		return errHTTPAuthChanged
	}
	if t.slot.ID == wshttpauth.LinkedOpenRouterID {
		return nil // the policy pins the linked key
	}
	_, err := t.checkStored(advanced)
	return err
}

// checkApproved adds the consumed approval, read last so that a revocation
// beside the other reads is still seen. No slot is exempt.
func (t *httpAuthTarget) checkApproved(advanced bool) error {
	if err := t.checkPrepared(advanced); err != nil {
		return err
	}
	granted := t.approval.granted.Load()
	if granted == nil || !(*granted)(t.slot.ID) {
		return errHTTPAuthNotApproved
	}
	return nil
}

func (x *curlTransfer) needsApproval() bool { return x.target != nil && x.target.approval != nil }

// preflight prepares the payload and asks for its approval, once. Only a
// consumed approval binds the payload to the transfer; any other outcome
// drops it, so run has nothing to send.
func (x *curlTransfer) preflight(ctx context.Context) (CurlApprovalResult, error) {
	refuse := func(err error) (CurlApprovalResult, error) {
		return CurlApprovalResult{}, curlRedactError(err, x.redact)
	}
	if x.ran.Load() || !x.preflighted.CompareAndSwap(false, true) {
		return refuse(errCurlAlreadyRun)
	}
	ctx, cancel := context.WithTimeout(ctx, x.timeout)
	defer cancel()
	prepared := func() error { return x.target.checkPrepared(false) }
	if err := prepared(); err != nil {
		return refuse(x.label(err))
	}
	work := x.session
	work.Authorize = prepared
	digest := &curlDigest{sha256.New()}
	x.digestRequest(digest)
	p, err := buildCurlPayload(ctx, work, x.req, digest)
	if err != nil {
		return refuse(x.payloadError(ctx, err, prepared))
	}
	// The generated Content-Type is known now; ask for nothing run would refuse.
	header := x.headers.Clone()
	p.setContentType(header)
	if err := x.target.CheckCaller(header, x.url.RawQuery); err != nil {
		return refuse(err)
	}
	if curlContextEnded(ctx) {
		return refuse(curlContextError(ctx))
	}
	if err := prepared(); err != nil {
		return refuse(x.label(err))
	}
	res, err := x.session.RequestApproval(x.approvalRequest(p, digest))
	giveBack := func() {
		if res.Release != nil {
			res.Release()
		}
	}
	switch {
	case err != nil:
		giveBack()
		return CurlApprovalResult{}, err // the runner's own text
	case res.PendingID != "":
		giveBack()
		return CurlApprovalResult{PendingID: res.PendingID}, nil
	case res.Granted == nil || res.Release == nil:
		giveBack()
		return refuse(x.label(errHTTPAuthNotApproved))
	}
	granted := res.Granted
	x.target.approval.granted.Store(&granted)
	x.payload.Store(p)
	release := sync.OnceFunc(func() {
		x.target.approval.granted.Store(nil)
		x.payload.Store(nil)
		res.Release()
	})
	if err := x.target.authorize(); err != nil {
		release()
		return refuse(x.label(err))
	}
	if curlContextEnded(ctx) {
		release()
		return refuse(curlContextError(ctx))
	}
	return CurlApprovalResult{Granted: granted, Release: release}, nil
}

// approvalRequest describes the prepared request without its query values,
// header values or body.
func (x *curlTransfer) approvalRequest(p *curlPayload, digest *curlDigest) CurlApproval {
	b := x.target.approval.binding
	target := url.URL{Scheme: x.url.Scheme, Host: x.url.Host, Path: x.url.Path, RawPath: x.url.RawPath}
	if target.Path == "" {
		target.Path = "/"
	}
	return CurlApproval{
		Facts: CurlApprovalFacts{
			SlotID: b.slot.ID, SlotName: b.slot.Name, Generation: b.gen,
			Method: x.method, Target: target.String(),
			HasQuery: x.url.RawQuery != "", HasHeaders: len(x.headers) != 0,
			// The whole encoded body, and the raw files inside it.
			BodyBytes: p.size, FileBytes: p.fileBytes,
			MetadataUnavailable: b.policy.Unavailable,
		},
		Digest:    digest.sum(),
		Shared:    b.slot.Visibility == wshttpauth.DefaultShared,
		Delegable: b.policy.Delegable && !b.policy.Unavailable,
		Current:   b.current,
	}
}

// digestRequest covers everything known before the payload. The policy is part
// of it, so an approval given under another setting never matches.
func (x *curlTransfer) digestRequest(d *curlDigest) {
	b := x.target.approval.binding
	d.text("ws/curl approval 1", b.slot.ID, b.slot.Visibility)
	d.numbers(b.gen, b.policy.Change, b.policy.LinkedGeneration)
	d.flags(b.policy.Delegable, b.policy.Unavailable)
	d.text(x.method, x.url.String())
	names := make([]string, 0, len(x.headers))
	for name := range x.headers {
		names = append(names, name)
	}
	slices.Sort(names)
	d.numbers(uint64(len(names)))
	for _, name := range names {
		d.text(name, x.headers.Get(name))
	}
	d.text(x.req.OutputPath, x.req.ExtractBase64Path)
	d.numbers(uint64(x.timeout))
}

// curlDigest hashes a fixed sequence of length-prefixed fields; every list is
// preceded by its length, so no two requests share an encoding. A nil digest
// ignores all input.
type curlDigest struct{ h hash.Hash }

func (d *curlDigest) numbers(values ...uint64) {
	if d == nil {
		return
	}
	for _, v := range values {
		var raw [8]byte
		binary.BigEndian.PutUint64(raw[:], v)
		d.h.Write(raw[:])
	}
}

func (d *curlDigest) flags(values ...bool) {
	for _, v := range values {
		if v {
			d.numbers(1)
		} else {
			d.numbers(0)
		}
	}
}

func (d *curlDigest) data(raw []byte) {
	if d == nil {
		return
	}
	d.numbers(uint64(len(raw)))
	d.h.Write(raw)
}

func (d *curlDigest) text(values ...string) {
	if d == nil {
		return
	}
	for _, v := range values {
		d.data([]byte(v))
	}
}

func (d *curlDigest) sum() string { return hex.EncodeToString(d.h.Sum(nil)) }

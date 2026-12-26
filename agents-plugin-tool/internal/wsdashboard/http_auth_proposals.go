package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wshttpauth"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsredact"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// HTTP auth secret request states. A request is pending until the owner
// saves a credential for it or rejects it; either outcome is final.
const (
	HTTPAuthProposalPending   = "pending"
	HTTPAuthProposalSaved     = "saved"
	HTTPAuthProposalCancelled = "cancelled"
)

const (
	// httpAuthProposalMaxOpen bounds undelivered requests (pending plus
	// decided-but-not-yet-mailed) across all requesters, and
	// httpAuthProposalMaxPerRequester bounds one requester's share.
	httpAuthProposalMaxOpen         = 32
	httpAuthProposalMaxPerRequester = 8
	// httpAuthProposalKeepDelivered is the delivered tail kept on disk after
	// each settle pass; older delivered rows are pruned.
	httpAuthProposalKeepDelivered = 64
	httpAuthProposalReasonMax     = 1024
	// httpAuthProposalFieldMax bounds every recipe field before any scan;
	// the policy validator applies the tighter per-field limits.
	httpAuthProposalFieldMax     = 4096
	httpAuthProposalRetryMin     = time.Second
	httpAuthProposalRetryMax     = time.Minute
	httpAuthProposalStoreTimeout = 10 * time.Second
)

var (
	// ErrHTTPAuthProposalNotFound reports an unknown request id.
	ErrHTTPAuthProposalNotFound = errors.New("HTTP auth request not found")
	// ErrHTTPAuthProposalSettled reports a decision on an already decided
	// request; the duplicate decision changes nothing.
	ErrHTTPAuthProposalSettled     = errors.New("HTTP auth request is already decided")
	errHTTPAuthRequestsUnavailable = errors.New("HTTP auth requests are unavailable without the metadata store")
)

// HTTPAuthProposal is the owner-facing view of one secret request. Recipe is
// the validated, canonical, non-secret recipe; nothing here is a credential.
// SaveInterrupted marks a pending request whose earlier save started but whose
// outcome was never recorded (a crash or a failed outcome write): the owner
// should re-enter the secret or reject it.
type HTTPAuthProposal struct {
	ID              string         `json:"id"`
	Requester       string         `json:"requester"`
	Recipe          HTTPAuthRecipe `json:"recipe"`
	Domain          string         `json:"domain"`
	Status          string         `json:"status"`
	SavedMethod     string         `json:"saved_method,omitempty"`
	CreatedAt       time.Time      `json:"created_at"`
	DecidedAt       time.Time      `json:"decided_at"`
	SaveInterrupted bool           `json:"save_interrupted,omitempty"`
}

// httpAuthOutcome is the entire requester mail body: exactly these five
// fields, never a secret, client ID, or stored-slot detail beyond the request.
type httpAuthOutcome struct {
	RequestID  string `json:"request_id"`
	Status     string `json:"status"`
	Domain     string `json:"domain"`
	Slot       string `json:"slot"`
	AuthMethod string `json:"auth_method"`
}

type httpAuthProposalRow struct {
	proposal HTTPAuthProposal
	notified bool
}

// httpAuthProposalQueue mirrors the bounded http_auth_proposals table. mu
// serializes requests, decisions, and settle passes; it is held across the
// owner's save callback, so that callback must never re-enter this queue.
type httpAuthProposalQueue struct {
	mu     sync.Mutex
	loaded bool
	rows   []httpAuthProposalRow
	// pending is the published owner snapshot (pending requests only).
	pending atomic.Pointer[[]HTTPAuthProposal]
	wake    chan struct{}
	done    chan struct{}
}

func httpAuthProposalCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), httpAuthProposalStoreTimeout)
}

// httpAuthRequesterEligible admits only live top-level lead sessions: child
// agents, unlisted (companion) sessions, and rail-nested sessions are refused.
// It reads the registration on disk, not the eventually refreshed index.
func (d *Daemon) httpAuthRequesterEligible(replyID string) error {
	if !ValidReplyID(replyID) {
		return errors.New("unknown requester")
	}
	reg, err := ReadRegistration(d.dir, replyID)
	if err != nil {
		return errors.New("unknown requester")
	}
	if !d.regLive(reg, time.Now()) {
		return errors.New("requester session has ended")
	}
	if reg.Agent || reg.Unlisted {
		return errors.New("only top-level lead sessions may request HTTP auth secrets")
	}
	if d.hireParent(replyID) != "" {
		return errors.New("only top-level lead sessions may request HTTP auth secrets")
	}
	return nil
}

// httpAuthSecretLike reports whether s carries anything a credential
// redactor would mask, or an already-redacted marker. Requests never echo the
// value back: refusals name only the field.
func httpAuthSecretLike(s string) bool {
	if s == "" {
		return false
	}
	if strings.Contains(s, wsredact.Mask) || strings.Contains(strings.ToUpper(s), "[REDACTED") {
		return true
	}
	return wsredact.Secrets(s) != s || wsredact.Credentials(s) != s || wsredact.URLCredentials(s) != s
}

func validHTTPAuthReason(reason string) error {
	if strings.TrimSpace(reason) == "" {
		return errors.New("reason is required")
	}
	if len(reason) > httpAuthProposalReasonMax || !utf8.ValidString(reason) {
		return fmt.Errorf("reason must be valid UTF-8 of at most %d bytes", httpAuthProposalReasonMax)
	}
	for _, r := range reason {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			return errors.New("reason must not contain control characters")
		}
	}
	return nil
}

// canonicalHTTPAuthRecipe refuses secret-like input, then validates the
// recipe as a lead proposal through the Phase 1 policy helpers and returns
// the canonical recipe and its domain. It never consults stored slots, so
// the answer for a target_slot_id is the same whether or not it exists.
func (d *Daemon) canonicalHTTPAuthRecipe(recipe HTTPAuthRecipe) (HTTPAuthRecipe, string, error) {
	fields := []struct{ name, value string }{
		{"target_url", recipe.TargetURL}, {"slot", recipe.Slot}, {"alias", recipe.Alias},
		{"target_slot_id", recipe.TargetSlotID}, {"auth_method", recipe.AuthMethod}, {"field", recipe.Field},
		{"prefix", recipe.Prefix}, {"token_endpoint", recipe.TokenEndpoint}, {"visibility", recipe.Visibility},
		{"reason", recipe.Reason},
	}
	// Bounds first: they are cheap and keep the redaction scan bounded.
	if err := validHTTPAuthReason(recipe.Reason); err != nil {
		return HTTPAuthRecipe{}, "", err
	}
	joined := make([]string, 0, len(fields))
	for _, f := range fields {
		if len(f.value) > httpAuthProposalFieldMax {
			return HTTPAuthRecipe{}, "", fmt.Errorf("%s must be at most %d bytes", f.name, httpAuthProposalFieldMax)
		}
	}
	for _, f := range fields {
		if httpAuthSecretLike(f.value) {
			return HTTPAuthRecipe{}, "", fmt.Errorf("%s looks like it carries a secret; propose only non-secret metadata and let the owner enter the secret", f.name)
		}
		joined = append(joined, f.value)
	}
	// NUL cannot join fields into a whitespace-delimited bearer token, while
	// retaining one dashboard-secret scan for the complete non-secret recipe.
	if all := strings.Join(joined, "\x00"); d.redactDaemonSecrets(all) != all {
		return HTTPAuthRecipe{}, "", errors.New("the request carries a dashboard credential; propose only non-secret metadata")
	}
	slot, err := wshttpauth.ValidateProposal(wshttpauth.Slot{
		ID: recipe.TargetSlotID, Name: recipe.Slot, Alias: recipe.Alias, TargetURL: recipe.TargetURL,
		Visibility: recipe.Visibility, Method: recipe.AuthMethod, Field: recipe.Field, Prefix: recipe.Prefix,
		TokenEndpoint: recipe.TokenEndpoint,
	}, d.endpoint.Port)
	if err != nil {
		return HTTPAuthRecipe{}, "", err
	}
	domain := httpAuthDomain(slot.TargetURL)
	if domain == "" {
		return HTTPAuthRecipe{}, "", errors.New("target_url has no host")
	}
	return HTTPAuthRecipe{
		TargetURL: slot.TargetURL, Slot: slot.Name, Alias: slot.Alias, TargetSlotID: slot.ID,
		AuthMethod: slot.Method, Field: slot.Field, Prefix: slot.Prefix, TokenEndpoint: slot.TokenEndpoint,
		Visibility: slot.Visibility, Reason: recipe.Reason,
	}, domain, nil
}

// httpAuthDomain is the target's lowercase host with its port, never a path:
// the scheme's default port is omitted, any other port kept.
func httpAuthDomain(target string) string {
	u, err := url.Parse(target)
	if err != nil {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return ""
	}
	port := u.Port()
	scheme := strings.ToLower(u.Scheme)
	if port == "" || (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		if strings.Contains(host, ":") {
			return "[" + host + "]"
		}
		return host
	}
	return net.JoinHostPort(host, port)
}

func httpAuthProposalOfMeta(m wsmeta.HTTPAuthProposal) (httpAuthProposalRow, error) {
	var recipe HTTPAuthRecipe
	if err := json.Unmarshal(m.Recipe, &recipe); err != nil {
		return httpAuthProposalRow{}, err
	}
	switch m.Status {
	case HTTPAuthProposalPending, HTTPAuthProposalSaved, HTTPAuthProposalCancelled:
	default:
		return httpAuthProposalRow{}, fmt.Errorf("unknown status %q", m.Status)
	}
	p := HTTPAuthProposal{
		ID: m.ID, Requester: m.Requester, Recipe: recipe, Domain: httpAuthDomain(recipe.TargetURL),
		Status: m.Status, SavedMethod: m.SavedMethod, CreatedAt: time.UnixMilli(m.CreatedAt),
		SaveInterrupted: m.SaveAttempted && m.Status == HTTPAuthProposalPending,
	}
	if m.DecidedAt != 0 {
		p.DecidedAt = time.UnixMilli(m.DecidedAt)
	}
	return httpAuthProposalRow{proposal: p, notified: m.Notified}, nil
}

func (r httpAuthProposalRow) meta() (wsmeta.HTTPAuthProposal, error) {
	raw, err := json.Marshal(r.proposal.Recipe)
	if err != nil {
		return wsmeta.HTTPAuthProposal{}, err
	}
	m := wsmeta.HTTPAuthProposal{
		ID: r.proposal.ID, Requester: r.proposal.Requester, Recipe: raw, Status: r.proposal.Status,
		SavedMethod: r.proposal.SavedMethod, CreatedAt: r.proposal.CreatedAt.UnixMilli(),
		SaveAttempted: r.proposal.SaveInterrupted, Notified: r.notified,
	}
	if !r.proposal.DecidedAt.IsZero() {
		m.DecidedAt = r.proposal.DecidedAt.UnixMilli()
	}
	return m, nil
}

func (d *Daemon) putHTTPAuthProposal(r httpAuthProposalRow) error {
	m, err := r.meta()
	if err != nil {
		return err
	}
	ctx, cancel := httpAuthProposalCtx()
	defer cancel()
	return d.meta.PutHTTPAuthProposal(ctx, m)
}

// loadHTTPAuthProposalsLocked reads the table once (and again after a prune)
// and publishes the pending snapshot. Undecodable rows stay on disk but are
// skipped, so they never count toward a bound or receive mail.
func (d *Daemon) loadHTTPAuthProposalsLocked(force bool) error {
	q := &d.httpAuthProposals
	if q.loaded && !force {
		return nil
	}
	if d.meta == nil {
		return errHTTPAuthRequestsUnavailable
	}
	ctx, cancel := httpAuthProposalCtx()
	defer cancel()
	stored, err := d.meta.HTTPAuthProposals(ctx)
	if err != nil {
		return err
	}
	rows := make([]httpAuthProposalRow, 0, len(stored))
	for _, m := range stored {
		row, err := httpAuthProposalOfMeta(m)
		if err != nil {
			fmt.Fprintf(d.log, "dashboard: skip HTTP auth request %s: %v\n", m.ID, err)
			continue
		}
		rows = append(rows, row)
	}
	q.rows, q.loaded = rows, true
	d.publishHTTPAuthProposalsLocked()
	return nil
}

func (d *Daemon) publishHTTPAuthProposalsLocked() {
	q := &d.httpAuthProposals
	pending := make([]HTTPAuthProposal, 0, len(q.rows))
	for _, r := range q.rows {
		if r.proposal.Status == HTTPAuthProposalPending {
			pending = append(pending, r.proposal)
		}
	}
	q.pending.Store(&pending)
}

func (d *Daemon) pokeHTTPAuthProposals() {
	select {
	case d.httpAuthProposals.wake <- struct{}{}:
	default:
	}
}

// RequestHTTPAuthSecret records a lead's non-secret recipe as a durable
// pending request and returns at once; the owner's decision reaches the
// requester's mailbox later. The recipe must carry no secret: a field that
// looks like one is refused by name, never echoed. An identical pending
// request from the same requester returns the existing request id.
func (d *Daemon) RequestHTTPAuthSecret(replyID string, recipe HTTPAuthRecipe) (HTTPAuthPending, error) {
	if d.meta == nil {
		return HTTPAuthPending{}, errHTTPAuthRequestsUnavailable
	}
	if err := d.httpAuthRequesterEligible(replyID); err != nil {
		return HTTPAuthPending{}, err
	}
	canon, domain, err := d.canonicalHTTPAuthRecipe(recipe)
	if err != nil {
		return HTTPAuthPending{}, err
	}
	q := &d.httpAuthProposals
	q.mu.Lock()
	defer q.mu.Unlock()
	if err := d.loadHTTPAuthProposalsLocked(false); err != nil {
		return HTTPAuthPending{}, err
	}
	open, mine := 0, 0
	for _, r := range q.rows {
		p := r.proposal
		if p.Requester == replyID && p.Status == HTTPAuthProposalPending && p.Recipe == canon {
			return HTTPAuthPending{RequestID: p.ID, Status: HTTPAuthProposalPending}, nil
		}
		if !r.notified {
			open++
			if p.Requester == replyID {
				mine++
			}
		}
	}
	if open >= httpAuthProposalMaxOpen || mine >= httpAuthProposalMaxPerRequester {
		return HTTPAuthPending{}, errors.New("too many open HTTP auth requests; wait for the owner to decide")
	}
	token, err := newToken()
	if err != nil {
		return HTTPAuthPending{}, err
	}
	row := httpAuthProposalRow{proposal: HTTPAuthProposal{
		ID: "har_" + token[:32], Requester: replyID, Recipe: canon, Domain: domain,
		Status: HTTPAuthProposalPending, CreatedAt: time.UnixMilli(time.Now().UnixMilli()),
	}}
	if err := d.putHTTPAuthProposal(row); err != nil {
		return HTTPAuthPending{}, err
	}
	q.rows = append(q.rows, row)
	d.publishHTTPAuthProposalsLocked()
	return HTTPAuthPending{RequestID: row.proposal.ID, Status: HTTPAuthProposalPending}, nil
}

// PendingHTTPAuthProposals returns a copy of the pending owner snapshot.
func (d *Daemon) PendingHTTPAuthProposals() ([]HTTPAuthProposal, error) {
	q := &d.httpAuthProposals
	if p := q.pending.Load(); p != nil {
		return slices.Clone(*p), nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if err := d.loadHTTPAuthProposalsLocked(false); err != nil {
		return nil, err
	}
	return slices.Clone(*q.pending.Load()), nil
}

func (d *Daemon) httpAuthProposalLocked(id string) (*httpAuthProposalRow, error) {
	if err := d.loadHTTPAuthProposalsLocked(false); err != nil {
		return nil, err
	}
	q := &d.httpAuthProposals
	for i := range q.rows {
		if q.rows[i].proposal.ID == id {
			if q.rows[i].proposal.Status != HTTPAuthProposalPending {
				return nil, ErrHTTPAuthProposalSettled
			}
			return &q.rows[i], nil
		}
	}
	return nil, ErrHTTPAuthProposalNotFound
}

// httpAuthSavedMethods are the methods an owner save may report.
var httpAuthSavedMethods = []string{
	wshttpauth.Bearer, wshttpauth.Header, wshttpauth.Basic, wshttpauth.Query,
	wshttpauth.ClientCredentials, wshttpauth.Device, wshttpauth.PKCE,
}

// DecideHTTPAuthProposal runs the owner's save for pending request id, one
// decision at a time. save receives the trusted stored proposal (never
// agent-supplied input) and returns the auth method it actually stored, or
// an error. It owns the slot write and its invariants: a TargetSlotID names
// the only slot it may mutate, that slot's name must equal Recipe.Slot, and
// no other domain is touched. save must not call back into these methods.
//
// A save attempt is durably marked before save runs; a failed save clears the
// mark and leaves the request pending. A crash, or a failed outcome write
// after save succeeded, leaves it pending with SaveInterrupted set. Once the
// saved outcome is durable, the requester's mail is delivered by the settle
// loop, which retries from disk; a crash between the mail append and its
// delivery checkpoint can resend the same request_id outcome. The result and
// errors never carry a secret. A duplicate decision returns
// ErrHTTPAuthProposalSettled and changes nothing.
func (d *Daemon) DecideHTTPAuthProposal(id string, save func(HTTPAuthProposal) (string, error)) (HTTPAuthProposal, error) {
	if d.meta == nil {
		return HTTPAuthProposal{}, errHTTPAuthRequestsUnavailable
	}
	if save == nil {
		return HTTPAuthProposal{}, errors.New("no save handler")
	}
	q := &d.httpAuthProposals
	q.mu.Lock()
	defer q.mu.Unlock()
	row, err := d.httpAuthProposalLocked(id)
	if err != nil {
		return HTTPAuthProposal{}, err
	}
	before := *row
	row.proposal.SaveInterrupted = true
	if err := d.putHTTPAuthProposal(*row); err != nil {
		*row = before
		return HTTPAuthProposal{}, err
	}
	method, saveErr := save(row.proposal)
	if saveErr == nil && !slices.Contains(httpAuthSavedMethods, method) {
		// The slot may already hold the secret: keep the attempt mark so the
		// owner sees an interrupted save rather than a clean pending request.
		d.publishHTTPAuthProposalsLocked()
		return HTTPAuthProposal{}, errors.New("the save reported an unknown auth method")
	}
	if saveErr != nil {
		row.proposal.SaveInterrupted = before.proposal.SaveInterrupted
		if err := d.putHTTPAuthProposal(*row); err != nil {
			fmt.Fprintf(d.log, "dashboard: HTTP auth request %s: clear save mark: %v\n", id, err)
			row.proposal.SaveInterrupted = true
		}
		d.publishHTTPAuthProposalsLocked()
		return HTTPAuthProposal{}, saveErr
	}
	attempted := *row
	row.proposal.Status = HTTPAuthProposalSaved
	row.proposal.SavedMethod = method
	row.proposal.DecidedAt = time.UnixMilli(time.Now().UnixMilli())
	row.proposal.SaveInterrupted = false
	if err := d.putHTTPAuthProposal(*row); err != nil {
		*row = attempted
		d.publishHTTPAuthProposalsLocked()
		return HTTPAuthProposal{}, fmt.Errorf("the secret was saved but the request outcome was not recorded: %w", err)
	}
	d.publishHTTPAuthProposalsLocked()
	d.pokeHTTPAuthProposals()
	return row.proposal, nil
}

// RejectHTTPAuthProposal cancels pending request id; the requester receives
// a cancelled outcome naming the proposed method. Dismissing the owner card
// without rejecting keeps the request pending.
func (d *Daemon) RejectHTTPAuthProposal(id string) (HTTPAuthProposal, error) {
	if d.meta == nil {
		return HTTPAuthProposal{}, errHTTPAuthRequestsUnavailable
	}
	q := &d.httpAuthProposals
	q.mu.Lock()
	defer q.mu.Unlock()
	row, err := d.httpAuthProposalLocked(id)
	if err != nil {
		return HTTPAuthProposal{}, err
	}
	before := *row
	row.proposal.Status = HTTPAuthProposalCancelled
	row.proposal.DecidedAt = time.UnixMilli(time.Now().UnixMilli())
	row.proposal.SaveInterrupted = false
	if err := d.putHTTPAuthProposal(*row); err != nil {
		*row = before
		return HTTPAuthProposal{}, err
	}
	d.publishHTTPAuthProposalsLocked()
	d.pokeHTTPAuthProposals()
	return row.proposal, nil
}

func (d *Daemon) notifyHTTPAuthOutcome(p HTTPAuthProposal) error {
	out := httpAuthOutcome{RequestID: p.ID, Status: p.Status, Domain: p.Domain, Slot: p.Recipe.Slot, AuthMethod: p.SavedMethod}
	if p.Status == HTTPAuthProposalCancelled {
		out.AuthMethod = p.Recipe.AuthMethod
	}
	body, err := json.Marshal(out)
	if err != nil {
		return err
	}
	store := (wsmailbox.Paths{State: wsstate.Options{CacheHome: filepath.Dir(d.dir)}}).Store()
	if err := store.PostSystem(p.Requester, wsmailbox.SystemLabel, string(body), time.Now()); err != nil {
		return err
	}
	if d.mailWake != nil {
		d.mailWake.Wake()
	}
	return nil
}

// settleHTTPAuthProposals mails every decided, undelivered outcome, then
// checkpoints it and prunes the delivered tail. Mail append and checkpoint
// are separate writes: a crash between them resends that request_id.
func (d *Daemon) settleHTTPAuthProposals() error {
	q := &d.httpAuthProposals
	q.mu.Lock()
	defer q.mu.Unlock()
	if err := d.loadHTTPAuthProposalsLocked(false); err != nil {
		return err
	}
	var errs []error
	delivered := false
	for i := range q.rows {
		r := &q.rows[i]
		if r.notified || r.proposal.Status == HTTPAuthProposalPending {
			continue
		}
		if err := d.notifyHTTPAuthOutcome(r.proposal); err != nil {
			errs = append(errs, fmt.Errorf("mail HTTP auth outcome %s: %w", r.proposal.ID, err))
			continue
		}
		r.notified = true
		if err := d.putHTTPAuthProposal(*r); err != nil {
			r.notified = false
			errs = append(errs, fmt.Errorf("checkpoint HTTP auth outcome %s: %w", r.proposal.ID, err))
			continue
		}
		delivered = true
	}
	if delivered {
		ctx, cancel := httpAuthProposalCtx()
		n, err := d.meta.PruneHTTPAuthProposals(ctx, httpAuthProposalKeepDelivered)
		cancel()
		if err != nil {
			errs = append(errs, fmt.Errorf("prune HTTP auth requests: %w", err))
		} else if n > 0 {
			if err := d.loadHTTPAuthProposalsLocked(true); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// httpAuthProposalLoop delivers outcomes: once at start (restart recovery),
// on each decision's wake, and on a backoff timer only after a failed pass.
// It never scans while idle.
func (d *Daemon) httpAuthProposalLoop() {
	q := &d.httpAuthProposals
	defer close(q.done)
	if d.meta == nil {
		return
	}
	var backoff time.Duration
	for {
		select {
		case <-d.stop:
			return
		default:
		}
		if err := d.settleHTTPAuthProposals(); err != nil {
			fmt.Fprintf(d.log, "dashboard: HTTP auth requests: %v\n", err)
			backoff = min(max(backoff*2, httpAuthProposalRetryMin), httpAuthProposalRetryMax)
		} else {
			backoff = 0
		}
		var retry <-chan time.Time
		var timer *time.Timer
		if backoff > 0 {
			timer = time.NewTimer(backoff)
			retry = timer.C
		}
		select {
		case <-d.stop:
		case <-q.wake:
		case <-retry:
		}
		if timer != nil {
			timer.Stop()
		}
	}
}

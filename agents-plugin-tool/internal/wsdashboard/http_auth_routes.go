package wsdashboard

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wshttpauth"
)

// The owner's HTTP auth routes. Every route answers only a browser on this
// machine; every write also needs the dashboard origin and a single-use
// nonce minted for that action. Responses carry slot metadata and request recipes but
// never a secret, and errors are a fixed {"error": code} without detail.
// ws/daemon.curl refuses the whole prefix for every method.
const (
	httpAuthRoutePrefix = "/api/http-auth"
	// httpAuthBodyMax bounds a write body: four secrets of at most 16 KiB
	// each plus slot metadata.
	httpAuthBodyMax = 96 << 10
)

// curlSlotGrantHost is the runner seam (wsagent.Runner) that adds one slot to
// a live lead's grant list on the owner's explicit grant-on-save choice.
type curlSlotGrantHost interface {
	GrantCurlSlot(id, slot string) error
}

// httpAuthWriter is the generation-bound write side of *wshttpauth.Store.
type httpAuthWriter interface {
	SaveIfGeneration(slot wshttpauth.Slot, m wshttpauth.Material, generation uint64) (wshttpauth.Slot, error)
	DeleteIfGeneration(id string, generation uint64) error
}

type httpAuthRouteError struct {
	status int
	code   string
}

func (e *httpAuthRouteError) Error() string { return "HTTP auth route: " + e.code }

func httpAuthFail(status int, code string) error {
	return &httpAuthRouteError{status: status, code: code}
}

// httpAuthErrorCode maps an error to the fixed status and code the owner UI
// receives. Unknown errors collapse to internal so no message leaks.
func httpAuthErrorCode(err error) (int, string) {
	var route *httpAuthRouteError
	var status interface{ HTTPStatus() int }
	switch {
	case errors.As(err, &route):
		return route.status, route.code
	case errors.Is(err, wshttpauth.ErrStale):
		return http.StatusConflict, "stale"
	case errors.Is(err, wshttpauth.ErrNotFound):
		return http.StatusNotFound, "slot_not_found"
	case errors.Is(err, wshttpauth.ErrReadOnly):
		return http.StatusForbidden, "read_only"
	case errors.Is(err, wshttpauth.ErrSecretRequired):
		return http.StatusBadRequest, "secret_required"
	case errors.Is(err, wshttpauth.ErrFull):
		return http.StatusConflict, "store_full"
	case errors.Is(err, wshttpauth.ErrConflict):
		return http.StatusConflict, "conflict"
	case errors.Is(err, wshttpauth.ErrInvalid):
		return http.StatusBadRequest, "invalid_profile"
	case errors.Is(err, ErrHTTPAuthProposalNotFound):
		return http.StatusNotFound, "request_not_found"
	case errors.Is(err, ErrHTTPAuthProposalSettled):
		return http.StatusConflict, "request_settled"
	case errors.Is(err, errHTTPAuthRequestsUnavailable):
		return http.StatusServiceUnavailable, "requests_unavailable"
	case errors.As(err, &status) && status.HTTPStatus() == http.StatusServiceUnavailable:
		return http.StatusServiceUnavailable, "unavailable"
	}
	return http.StatusInternalServerError, "internal"
}

func writeHTTPAuthError(w http.ResponseWriter, err error) {
	status, code := httpAuthErrorCode(err)
	writeJSON(w, status, map[string]string{"error": code})
}

// grantErrorCode names a failed grant-on-save without its message.
func grantErrorCode(err error) string {
	var status interface{ HTTPStatus() int }
	if errors.As(err, &status) {
		switch status.HTTPStatus() {
		case http.StatusConflict:
			return "session_not_running"
		case http.StatusForbidden:
			return "grant_refused"
		case http.StatusBadRequest:
			return "slot_not_grantable"
		case http.StatusServiceUnavailable:
			return "grant_unavailable"
		}
	}
	return "grant_failed"
}

func (d *Daemon) handleHTTPAuth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	local, own := TrustedWrite(r)
	if !local {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
		return
	}
	if r.URL.Path == httpAuthOAuthCallbackPath {
		d.httpAuthOAuthCallback(w, r)
		return
	}
	sub := strings.TrimPrefix(r.URL.Path, httpAuthRoutePrefix+"/")
	if d.httpAuthOAuthGet(w, r, sub) {
		return
	}
	reads := map[string]func() (any, error){
		"slots":        d.httpAuthSlotsView,
		"requests":     d.httpAuthRequestsView,
		"oauth/config": d.httpAuthOAuthConfig,
	}
	writes := map[string]func(http.ResponseWriter, *http.Request) (any, error){
		"registrations":      d.httpAuthRegister,
		"save":               d.httpAuthSave,
		"reject":             d.httpAuthReject,
		"delete":             d.httpAuthDelete,
		"oauth/device/start": d.httpAuthOAuthStart(wshttpauth.ForgeGitHub),
		"oauth/pkce/start":   d.httpAuthOAuthStart(wshttpauth.ForgeGitLab),
		"oauth/cancel":       d.httpAuthOAuthCancel,
		"delegation-nonce":   d.httpAuthDelegationNonce,
		"delegation":         d.httpAuthDelegationSet,
		"approval-nonce":     d.httpAuthApprovalNonce,
		"decide":             d.httpAuthApprovalDecide,
	}
	read, isRead := reads[sub]
	write, isWrite := writes[sub]
	switch {
	case !isRead && !isWrite:
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
		return
	case isRead && r.Method != http.MethodGet, isWrite && r.Method != http.MethodPost:
		if isRead {
			w.Header().Set("Allow", http.MethodGet)
		} else {
			w.Header().Set("Allow", http.MethodPost)
		}
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	case isWrite && !own:
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "cross_origin"})
		return
	}
	var out any
	var err error
	if isRead {
		out, err = read()
	} else {
		out, err = write(w, r)
	}
	if err != nil {
		if _, code := httpAuthErrorCode(err); code == "internal" && d.log != nil {
			// sub is one of the fixed route keys above. The class is the Go
			// type only: an error message may carry request values.
			fmt.Fprintf(d.log, "dashboard: HTTP auth route %s: unexpected error class %T\n", sub, err)
		}
		writeHTTPAuthError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// decodeHTTPAuthBody reads exactly one bounded JSON object with no unknown
// members and nothing after it.
func decodeHTTPAuthBody(w http.ResponseWriter, r *http.Request, v any) error {
	body := http.MaxBytesReader(w, r.Body, httpAuthBodyMax)
	dec := json.NewDecoder(body)
	dec.DisallowUnknownFields()
	err := dec.Decode(v)
	if err == nil {
		if extra := dec.Decode(&json.RawMessage{}); extra != io.EOF {
			err = extra
			if err == nil {
				err = errors.New("trailing data")
			}
		}
	}
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return httpAuthFail(http.StatusRequestEntityTooLarge, "payload_too_large")
		}
		return httpAuthFail(http.StatusBadRequest, "invalid_json")
	}
	return nil
}

func (d *Daemon) httpAuthService() (*HTTPAuth, error) {
	if d.httpAuth == nil || d.httpAuth.store == nil {
		return nil, httpAuthFail(http.StatusServiceUnavailable, "http_auth_unavailable")
	}
	return d.httpAuth, nil
}

// httpAuthWriterOf returns the slot writer every owner save and delete uses.
// Its writes end the approvals of the slot they change.
func (d *Daemon) httpAuthWriterOf() (*HTTPAuth, httpAuthWriter, error) {
	a, err := d.httpAuthService()
	if err != nil {
		return nil, nil, err
	}
	writer, ok := a.store.(httpAuthWriter)
	if !ok {
		return nil, nil, httpAuthFail(http.StatusServiceUnavailable, "http_auth_unavailable")
	}
	return a, httpAuthTrackedWriter{writer: writer, a: a}, nil
}

// httpAuthStoreError maps a store read failure; a missing slot stays
// slot_not_found, anything else is the unavailable store.
func httpAuthStoreError(err error) error {
	if errors.Is(err, wshttpauth.ErrNotFound) {
		return err
	}
	return httpAuthFail(http.StatusServiceUnavailable, "store_unavailable")
}

func (d *Daemon) httpAuthSlotsView() (any, error) {
	a, err := d.httpAuthService()
	if err != nil {
		return nil, err
	}
	slots, err := a.store.List()
	if err != nil {
		return nil, httpAuthStoreError(err)
	}
	views := make([]httpAuthSlotView, 0, len(slots))
	for _, s := range slots {
		views = append(views, newHTTPAuthSlotView(s))
	}
	return map[string]any{
		"slots": views, "delegation": a.delegationViews(slots), "linked_key_configured": a.linkedKey().configured,
	}, nil
}

// httpAuthSlotView is a slot as the owner's routes return it. LinkedProvider
// names the provider whose account key a linked slot sends; the slot itself
// never serializes that.
type httpAuthSlotView struct {
	wshttpauth.Slot
	LinkedProvider string `json:"linked_provider,omitempty"`
}

func newHTTPAuthSlotView(s wshttpauth.Slot) httpAuthSlotView {
	v := httpAuthSlotView{Slot: s}
	if s.Linked {
		v.LinkedProvider = wshttpauth.ProviderOpenRouter
	}
	return v
}

// httpAuthRequestsView lists the durable secret requests beside the in-memory
// approval queue. An unreadable request store must not hide approvals, which
// expire within minutes: while any wait, the answer is an empty request list
// marked unavailable instead of the plain failure.
func (d *Daemon) httpAuthRequestsView() (any, error) {
	approvals := d.httpAuthPendingApprovals()
	pending, err := d.PendingHTTPAuthProposals()
	if err != nil {
		if len(approvals) > 0 {
			return map[string]any{"requests": []HTTPAuthProposal{}, "requests_unavailable": true, "approvals": approvals}, nil
		}
		if errors.Is(err, errHTTPAuthRequestsUnavailable) {
			return nil, err
		}
		return nil, httpAuthFail(http.StatusServiceUnavailable, "requests_unavailable")
	}
	if pending == nil {
		pending = []HTTPAuthProposal{}
	}
	return map[string]any{"requests": pending, "approvals": approvals}, nil
}

func (d *Daemon) pendingHTTPAuthProposal(id string) (HTTPAuthProposal, error) {
	pending, err := d.PendingHTTPAuthProposals()
	if err != nil {
		if errors.Is(err, errHTTPAuthRequestsUnavailable) {
			return HTTPAuthProposal{}, err
		}
		return HTTPAuthProposal{}, httpAuthFail(http.StatusServiceUnavailable, "requests_unavailable")
	}
	for _, p := range pending {
		if p.ID == id {
			return p, nil
		}
	}
	return HTTPAuthProposal{}, ErrHTTPAuthProposalNotFound
}

type httpAuthRegistrationBody struct {
	RequestID string `json:"request_id,omitempty"`
	SlotID    string `json:"slot_id,omitempty"`
}

type httpAuthRegistration struct {
	Nonce    string            `json:"nonce"`
	Existing *httpAuthSlotView `json:"existing,omitempty"`
	Request  *HTTPAuthProposal `json:"request,omitempty"`
}

// httpAuthRegister opens one owner form. With request_id it binds the
// pending request's requester and target slot; the nonce is minted even when
// that target is missing, stale, unreadable, or a linked slot, which no
// request may change, so the owner can always reject. With only slot_id it
// binds that stored slot's generation for an edit or delete; with neither it
// opens a new slot.
func (d *Daemon) httpAuthRegister(w http.ResponseWriter, r *http.Request) (any, error) {
	var body httpAuthRegistrationBody
	if err := decodeHTTPAuthBody(w, r, &body); err != nil {
		return nil, err
	}
	a, err := d.httpAuthService()
	if err != nil {
		return nil, err
	}
	intent := httpAuthNonceIntent{RequestID: body.RequestID, SlotID: body.SlotID}
	var out httpAuthRegistration
	switch {
	case body.RequestID != "":
		p, err := d.pendingHTTPAuthProposal(body.RequestID)
		if err != nil {
			return nil, err
		}
		target := p.Recipe.TargetSlotID
		if body.SlotID != "" && body.SlotID != target {
			return nil, httpAuthFail(http.StatusBadRequest, "slot_mismatch")
		}
		intent.Requester, intent.Target = p.Requester, target
		out.Request = &p
		if target != "" {
			if slot, _, gen, err := a.ownerLookup(target); err == nil && !slot.Linked {
				view := newHTTPAuthSlotView(slot)
				out.Existing, intent.Generation = &view, gen
			}
		}
	case body.SlotID != "":
		slot, _, gen, err := a.ownerLookup(body.SlotID)
		if err != nil {
			return nil, httpAuthStoreError(err)
		}
		intent.Target, intent.Generation = slot.ID, gen
		view := newHTTPAuthSlotView(slot)
		out.Existing = &view
	}
	if out.Nonce = d.httpAuthNonces.mint(intent); out.Nonce == "" {
		return nil, httpAuthFail(http.StatusServiceUnavailable, "nonce_unavailable")
	}
	return out, nil
}

// httpAuthSecretBody is the owner-entered secret; it is decoded straight
// into Material and never echoed or logged.
type httpAuthSecretBody struct {
	Value        string `json:"value,omitempty"`
	Username     string `json:"username,omitempty"`
	Password     string `json:"password,omitempty"`
	ClientSecret string `json:"client_secret,omitempty"`
}

func (s *httpAuthSecretBody) material() wshttpauth.Material {
	if s == nil {
		return wshttpauth.Material{}
	}
	return wshttpauth.Material{
		Value:        wscred.NewSecret(s.Value),
		Username:     wscred.NewSecret(s.Username),
		Password:     wscred.NewSecret(s.Password),
		ClientSecret: wscred.NewSecret(s.ClientSecret),
	}
}

type httpAuthSaveBody struct {
	Nonce              string              `json:"nonce"`
	RequestID          string              `json:"request_id,omitempty"`
	SlotID             string              `json:"slot_id,omitempty"`
	Profile            wshttpauth.Slot     `json:"profile"`
	Secret             *httpAuthSecretBody `json:"secret,omitempty"`
	ConfirmMutation    bool                `json:"confirm_mutation,omitempty"`
	KeepSecret         bool                `json:"keep_secret,omitempty"`
	ConfirmSecretReuse bool                `json:"confirm_secret_reuse,omitempty"`
	GrantSession       bool                `json:"grant_session,omitempty"`
	// OAuthFlowID saves an authorized interactive sign-in (Settings only);
	// the token comes from the daemon-held flow, never from this body.
	OAuthFlowID string `json:"oauth_flow_id,omitempty"`
	// LinkedProvider asks for a new slot that sends this provider's account
	// key (Settings only). An edit follows the stored slot instead.
	LinkedProvider string `json:"linked_provider,omitempty"`
}

type httpAuthSaveResult struct {
	Slot       httpAuthSlotView `json:"slot"`
	Granted    *bool            `json:"granted,omitempty"`
	GrantError string           `json:"grant_error,omitempty"`
}

func interactiveOAuth(method string) bool {
	return method == wshttpauth.Device || method == wshttpauth.PKCE
}

// consumeHTTPAuthIntent spends nonce and requires it to have been minted for
// action.
func (d *Daemon) consumeHTTPAuthIntent(nonce string, action httpAuthNonceAction) (httpAuthNonceIntent, error) {
	intent, ok := d.httpAuthNonces.consume(nonce)
	if !ok || intent.Action != action {
		return httpAuthNonceIntent{}, httpAuthFail(http.StatusForbidden, "invalid_nonce")
	}
	return intent, nil
}

// consumeHTTPAuthNonce spends a registration nonce and requires it to have
// been minted for exactly requestID and slotID.
func (d *Daemon) consumeHTTPAuthNonce(nonce, requestID, slotID string) (httpAuthNonceIntent, error) {
	intent, err := d.consumeHTTPAuthIntent(nonce, httpAuthNonceRegistration)
	if err != nil {
		return httpAuthNonceIntent{}, err
	}
	if intent.RequestID != requestID || intent.SlotID != slotID {
		return httpAuthNonceIntent{}, httpAuthFail(http.StatusForbidden, "invalid_nonce")
	}
	return intent, nil
}

func (d *Daemon) httpAuthSave(w http.ResponseWriter, r *http.Request) (any, error) {
	var body httpAuthSaveBody
	if err := decodeHTTPAuthBody(w, r, &body); err != nil {
		return nil, err
	}
	a, writer, err := d.httpAuthWriterOf()
	if err != nil {
		return nil, err
	}
	intent, err := d.consumeHTTPAuthNonce(body.Nonce, body.RequestID, body.SlotID)
	if err != nil {
		return nil, err
	}
	m := body.Secret.material()
	switch {
	case !m.IsZero() && body.KeepSecret:
		return nil, httpAuthFail(http.StatusBadRequest, "secret_conflict")
	case !body.Profile.ExpiresAt.IsZero(), body.LinkedProvider != "" && body.LinkedProvider != wshttpauth.ProviderOpenRouter:
		return nil, httpAuthFail(http.StatusBadRequest, "invalid_profile")
	case body.LinkedProvider != "" && body.RequestID != "":
		// The agent behind the request would have started the link.
		return nil, httpAuthFail(http.StatusBadRequest, "linked_requires_settings")
	case body.LinkedProvider != "" && (!m.IsZero() || body.OAuthFlowID != ""):
		return nil, httpAuthFail(http.StatusBadRequest, "secret_conflict")
	case body.GrantSession && body.RequestID == "":
		return nil, httpAuthFail(http.StatusBadRequest, "grant_requires_request")
	}
	if body.OAuthFlowID != "" {
		if body.RequestID != "" {
			return nil, httpAuthFail(http.StatusBadRequest, "interactive_oauth_unsupported")
		}
		if !m.IsZero() || body.KeepSecret || body.ConfirmSecretReuse || body.ConfirmMutation {
			return nil, httpAuthFail(http.StatusBadRequest, "secret_conflict")
		}
		saved, err := d.httpAuthOAuthSave(r.Context(), writer, intent, body)
		if err != nil {
			return nil, err
		}
		return httpAuthSaveResult{Slot: newHTTPAuthSlotView(saved)}, nil
	}
	if body.RequestID == "" {
		saved, err := httpAuthSettingsSave(a, writer, intent, body, m)
		if err != nil {
			return nil, err
		}
		return httpAuthSaveResult{Slot: newHTTPAuthSlotView(saved)}, nil
	}
	var saved wshttpauth.Slot
	p, err := d.DecideHTTPAuthProposal(body.RequestID, func(p HTTPAuthProposal) (string, error) {
		s, err := httpAuthRequestSave(a, writer, intent, p, body, m)
		saved = s
		return s.Method, err
	})
	if err != nil {
		return nil, err
	}
	out := httpAuthSaveResult{Slot: newHTTPAuthSlotView(saved)}
	if body.GrantSession {
		// The slot is saved and the request decided whatever happens here:
		// a failed grant is reported, never retried by saving again.
		granted := false
		if host, ok := d.agents.(curlSlotGrantHost); !ok {
			out.GrantError = "grant_unavailable"
		} else if err := host.GrantCurlSlot(p.Requester, saved.ID); err != nil {
			out.GrantError = grantErrorCode(err)
		} else {
			granted = true
		}
		out.Granted = &granted
	}
	return out, nil
}

// httpAuthSettingsSave creates or edits a slot from Settings. An edit keeps
// the stored secret only on an explicit keep_secret, and the store refuses
// that when a protected field changes. A linked slot has no secret to keep:
// only creating one needs the account key, so it stays editable without it.
func httpAuthSettingsSave(a *HTTPAuth, writer httpAuthWriter, intent httpAuthNonceIntent, body httpAuthSaveBody, m wshttpauth.Material) (wshttpauth.Slot, error) {
	prof := body.Profile
	if prof.ID != body.SlotID {
		return wshttpauth.Slot{}, httpAuthFail(http.StatusBadRequest, "slot_mismatch")
	}
	if interactiveOAuth(prof.Method) && (body.SlotID == "" || !body.KeepSecret) {
		return wshttpauth.Slot{}, httpAuthFail(http.StatusBadRequest, "interactive_oauth_unsupported")
	}
	linked := body.LinkedProvider != ""
	if body.SlotID != "" {
		old, _, _, err := a.ownerLookup(body.SlotID)
		switch {
		case err != nil:
			return wshttpauth.Slot{}, httpAuthStoreError(err)
		case linked && !old.Linked:
			return wshttpauth.Slot{}, wshttpauth.ErrReadOnly
		}
		linked = old.Linked
	} else if linked && !a.linkedKey().configured {
		return wshttpauth.Slot{}, httpAuthFail(http.StatusConflict, "linked_key_missing")
	}
	if !linked && m.IsZero() && (body.SlotID == "" || !body.KeepSecret) {
		return wshttpauth.Slot{}, wshttpauth.ErrSecretRequired
	}
	prof.Linked = linked
	return writer.SaveIfGeneration(prof, m, intent.Generation)
}

// httpAuthRequestSave is the DecideHTTPAuthProposal save callback: it runs
// under the request queue lock and touches only the slot store. The
// request's target, slot name, alias, and slot ID are locked to the trusted
// recipe; while the owner keeps the proposed method, its injection and token
// endpoint are locked too, and a method change takes the owner's details.
func httpAuthRequestSave(a *HTTPAuth, writer httpAuthWriter, intent httpAuthNonceIntent, p HTTPAuthProposal, body httpAuthSaveBody, m wshttpauth.Material) (wshttpauth.Slot, error) {
	rec := p.Recipe
	if p.Requester != intent.Requester || rec.TargetSlotID != intent.Target {
		return wshttpauth.Slot{}, httpAuthFail(http.StatusForbidden, "invalid_nonce")
	}
	cand, err := httpAuthRequestCandidate(rec, body.Profile)
	if err != nil {
		return wshttpauth.Slot{}, err
	}
	if interactiveOAuth(cand.Method) {
		return wshttpauth.Slot{}, httpAuthFail(http.StatusBadRequest, "interactive_oauth_unsupported")
	}
	if body.GrantSession && cand.Visibility != wshttpauth.ExplicitGrant {
		return wshttpauth.Slot{}, httpAuthFail(http.StatusBadRequest, "grant_requires_explicit_grant")
	}
	if rec.TargetSlotID == "" {
		if m.IsZero() {
			return wshttpauth.Slot{}, wshttpauth.ErrSecretRequired
		}
		return writer.SaveIfGeneration(cand, m, intent.Generation)
	}
	old, oldM, gen, err := a.ownerLookup(rec.TargetSlotID)
	switch {
	case err != nil:
		return wshttpauth.Slot{}, httpAuthStoreError(err)
	case old.Linked:
		return wshttpauth.Slot{}, wshttpauth.ErrReadOnly
	case gen != intent.Generation:
		return wshttpauth.Slot{}, wshttpauth.ErrStale
	case old.Name != rec.Slot:
		return wshttpauth.Slot{}, httpAuthFail(http.StatusConflict, "slot_mismatch")
	case !body.ConfirmMutation:
		return wshttpauth.Slot{}, httpAuthFail(http.StatusBadRequest, "confirm_mutation_required")
	}
	// A same-target edit that names neither forge host keeps the stored
	// mapping. A new target never inherits one bound to the old target.
	if cand.TargetURL == old.TargetURL && cand.GitHost == "" && cand.APIHost == "" {
		cand.GitHost, cand.APIHost = old.GitHost, old.APIHost
	}
	if body.KeepSecret {
		if old.Method != cand.Method {
			return wshttpauth.Slot{}, httpAuthFail(http.StatusBadRequest, "secret_reuse_forbidden")
		}
		if !body.ConfirmSecretReuse {
			return wshttpauth.Slot{}, httpAuthFail(http.StatusBadRequest, "confirm_secret_reuse_required")
		}
		// Reuse is passed explicitly so a consented destination change keeps
		// the owner-entered secret; machine tokens are never carried over.
		m = wshttpauth.Material{Value: oldM.Value, Username: oldM.Username, Password: oldM.Password, ClientSecret: oldM.ClientSecret}
	}
	if m.IsZero() {
		return wshttpauth.Slot{}, wshttpauth.ErrSecretRequired
	}
	return writer.SaveIfGeneration(cand, m, intent.Generation)
}

// httpAuthRequestCandidate merges the owner's profile over the trusted
// recipe. A locked field the owner sent must equal the recipe's value.
func httpAuthRequestCandidate(rec HTTPAuthRecipe, prof wshttpauth.Slot) (wshttpauth.Slot, error) {
	locked := func(given, want string) bool { return given != "" && given != want }
	if locked(prof.ID, rec.TargetSlotID) || locked(prof.Name, rec.Slot) || locked(prof.Alias, rec.Alias) {
		return wshttpauth.Slot{}, httpAuthFail(http.StatusBadRequest, "locked_field")
	}
	if prof.TargetURL != "" {
		if canon, err := wshttpauth.CanonicalTarget(prof.TargetURL); err != nil || canon != rec.TargetURL {
			return wshttpauth.Slot{}, httpAuthFail(http.StatusBadRequest, "locked_field")
		}
	}
	c := prof
	c.ID, c.Name, c.Alias, c.TargetURL = rec.TargetSlotID, rec.Slot, rec.Alias, rec.TargetURL
	if c.Method == "" {
		c.Method = rec.AuthMethod
	}
	if c.Method == rec.AuthMethod {
		if locked(prof.Field, rec.Field) || locked(prof.Prefix, rec.Prefix) || locked(prof.TokenEndpoint, rec.TokenEndpoint) {
			return wshttpauth.Slot{}, httpAuthFail(http.StatusBadRequest, "locked_field")
		}
		c.Field, c.Prefix, c.TokenEndpoint = rec.Field, rec.Prefix, rec.TokenEndpoint
	}
	if c.Visibility == "" {
		c.Visibility = rec.Visibility
	}
	if c.Visibility == "" {
		c.Visibility = wshttpauth.ExplicitGrant
	}
	return c, nil
}

type httpAuthRejectBody struct {
	RequestID string `json:"request_id"`
	Nonce     string `json:"nonce"`
}

func (d *Daemon) httpAuthReject(w http.ResponseWriter, r *http.Request) (any, error) {
	var body httpAuthRejectBody
	if err := decodeHTTPAuthBody(w, r, &body); err != nil {
		return nil, err
	}
	if body.RequestID == "" {
		return nil, httpAuthFail(http.StatusBadRequest, "request_required")
	}
	intent, err := d.consumeHTTPAuthIntent(body.Nonce, httpAuthNonceRegistration)
	if err != nil {
		return nil, err
	}
	if intent.RequestID != body.RequestID {
		return nil, httpAuthFail(http.StatusForbidden, "invalid_nonce")
	}
	p, err := d.RejectHTTPAuthProposal(body.RequestID)
	if err != nil {
		return nil, err
	}
	return map[string]string{"request_id": p.ID, "status": p.Status}, nil
}

type httpAuthDeleteBody struct {
	SlotID string `json:"slot_id"`
	Nonce  string `json:"nonce"`
}

func (d *Daemon) httpAuthDelete(w http.ResponseWriter, r *http.Request) (any, error) {
	var body httpAuthDeleteBody
	if err := decodeHTTPAuthBody(w, r, &body); err != nil {
		return nil, err
	}
	if body.SlotID == "" {
		return nil, httpAuthFail(http.StatusBadRequest, "slot_required")
	}
	_, writer, err := d.httpAuthWriterOf()
	if err != nil {
		return nil, err
	}
	intent, err := d.consumeHTTPAuthNonce(body.Nonce, "", body.SlotID)
	if err != nil {
		return nil, err
	}
	if err := writer.DeleteIfGeneration(body.SlotID, intent.Generation); err != nil {
		return nil, err
	}
	return map[string]string{"deleted": body.SlotID}, nil
}

package wsdashboard

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
)

// Retained name check: these existing local HTTP route identifiers are consumed by the shipped usage page.
const (
	codexResetCreditsRoute        = "/rail/usage/codex-resets"
	codexResetCreditsConsumeRoute = "/rail/usage/codex-resets/consume"
	codexResetCreditsCacheTTL     = 30 * time.Second
	maxCodexResetResponseBytes    = 1 << 20
	maxCodexResetCreditIDBytes    = 256
)

var (
	errInvalidCodexSlotID     = errors.New("invalid_slot_id")
	errCodexSlotNotFound      = errors.New("account_slot_not_found")
	errCodexRedeemInProgress  = errors.New("redeem_in_progress")
	errCodexCredentialChanged = errors.New("credential_changed")
)

type codexResetCreditView struct {
	CreditID     string   `json:"credit_id"`
	Status       string   `json:"status"`
	Title        string   `json:"title,omitempty"`
	Description  string   `json:"description,omitempty"`
	ResetType    string   `json:"reset_type,omitempty"`
	GrantedAt    int64    `json:"granted_at,omitempty"`
	ExpiresAt    int64    `json:"expires_at,omitempty"`
	WindowsReset []string `json:"windows_reset"`
}

type codexResetCreditsResponse struct {
	SlotID         string                 `json:"slot_id"`
	AvailableCount int                    `json:"available_count"`
	FetchedAt      int64                  `json:"fetched_at"`
	StatusCode     int                    `json:"status_code,omitempty"`
	ErrorCode      string                 `json:"error_code,omitempty"`
	Credits        []codexResetCreditView `json:"credits"`
}

type codexResetCreditSummary struct {
	AvailableCount int   `json:"available_count"`
	FetchedAt      int64 `json:"fetched_at"`
}

type codexResetConsumeResponse struct {
	Outcome string                    `json:"outcome"`
	Resets  codexResetCreditsResponse `json:"resets"`
	Usage   map[string]any            `json:"usage"`
}

type codexSlotIdentity struct {
	configDir    string
	accountMatch string
	creditIDs    map[string]bool
}

type codexResetCacheEntry struct {
	snapshot     codexResetCreditsResponse
	configDir    string
	accountMatch string
	fetchedAt    time.Time
	stale        bool
}

type codexResetGetCall struct {
	identity codexSlotIdentity
	epoch    uint64
	done     chan struct{}
	resp     codexResetCreditsResponse
}

type codexRedeemKey struct {
	slotID   string
	creditID string
}

type codexRedeemIdentityKey struct {
	slotID       string
	creditID     string
	accountMatch string
}

// codexResetState holds strictly RAM-only reset-credit cache, identity
// bindings, per-slot GET coalescing, and per-(slot_id, credit_id) consume locks.
// Guarded by planUsageStore.mu; never persisted to plan-usage.json or SQLite.
type codexResetState struct {
	epoch           uint64
	ttl             time.Duration
	entries         map[string]codexResetCacheEntry
	boundIdentities map[string]codexSlotIdentity
	getInFlight     map[string]*codexResetGetCall
	redeemInFlight  map[codexRedeemKey]bool
	redeemReqIDs    map[codexRedeemIdentityKey]string
}

func (s *planUsageStore) codexResetTTL() time.Duration {
	if s != nil && s.codexResets.ttl > 0 {
		return s.codexResets.ttl
	}
	return codexResetCreditsCacheTTL
}

func (s *planUsageStore) httpClient() *http.Client {
	if s != nil && s.client != nil {
		return s.client
	}
	return &http.Client{
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// invalidateCodexResetsLocked marks cached snapshots stale on account/slot
// changes and prunes removed slots, while retaining read-identity bindings for
// surviving slots so an auth swap between read and consume cannot silently rebind.
// Caller must hold s.mu.
func (s *planUsageStore) invalidateCodexResetsLocked(validCodexSlots map[string]bool) {
	if s == nil {
		return
	}
	s.codexResets.epoch++
	s.codexResets.getInFlight = nil
	for slotID, entry := range s.codexResets.entries {
		if validCodexSlots != nil && slotID != wscred.DefaultAccountSlotID && !validCodexSlots[slotID] {
			delete(s.codexResets.entries, slotID)
			continue
		}
		entry.stale = true
		entry.fetchedAt = time.Time{}
		s.codexResets.entries[slotID] = entry
	}
	if validCodexSlots != nil {
		for slotID := range s.codexResets.boundIdentities {
			if slotID != wscred.DefaultAccountSlotID && !validCodexSlots[slotID] {
				delete(s.codexResets.boundIdentities, slotID)
			}
		}
		for k := range s.codexResets.redeemReqIDs {
			if k.slotID != wscred.DefaultAccountSlotID && !validCodexSlots[k.slotID] {
				delete(s.codexResets.redeemReqIDs, k)
			}
		}
	}
}

// codexResetSummaries returns non-stale RAM-cached reset counts per slot with
// zero disk or network I/O.
func (s *planUsageStore) codexResetSummaries() map[string]codexResetCreditSummary {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.codexResets.entries) == 0 {
		return nil
	}
	var out map[string]codexResetCreditSummary
	for slotID, entry := range s.codexResets.entries {
		if entry.stale || entry.snapshot.ErrorCode != "" {
			continue
		}
		if out == nil {
			out = make(map[string]codexResetCreditSummary, len(s.codexResets.entries))
		}
		out[slotID] = codexResetCreditSummary{
			AvailableCount: entry.snapshot.AvailableCount,
			FetchedAt:      entry.snapshot.FetchedAt,
		}
	}
	return out
}

// Retained name check: codex is the persisted account-slot registry key and external credential provider.
func (s *planUsageStore) resolveCodexSlotHome(slotID string) (string, string, error) {
	id := strings.TrimSpace(slotID)
	if id == "" || !wscred.ValidAccountSlotID(id) {
		return "", "", errInvalidCodexSlotID
	}
	var slotConfigDir string
	if id != wscred.DefaultAccountSlotID {
		if s == nil || s.accountSlots == nil {
			return "", "", errCodexSlotNotFound
		}
		slot, ok := s.accountSlots.ResolveSlot("codex", id)
		if !ok {
			return "", "", errCodexSlotNotFound
		}
		slotConfigDir = strings.TrimSpace(slot.ConfigDir)
		if slotConfigDir == "" {
			return "", "", errCodexSlotNotFound
		}
	}
	var explicitHome, home string
	var getenv func(string) string
	if s != nil {
		explicitHome = s.explicitHome
		home = s.home
		getenv = s.getenv
	}
	resolved := wscred.ResolveHarnessHome(wscred.HarnessHomeOptions{
		Harness:       "codex",
		ExplicitHome:  explicitHome,
		SlotConfigDir: slotConfigDir,
		Getenv:        getenv,
		UserHomeDir:   func() (string, error) { return home, nil },
	})
	if strings.TrimSpace(resolved) == "" {
		return "", "", errCodexSlotNotFound
	}
	return id, resolved, nil
}

func (s *planUsageStore) getCodexResetCredits(ctx context.Context, slotID string, refresh bool) (codexResetCreditsResponse, error) {
	id, configDir, err := s.resolveCodexSlotHome(slotID)
	if err != nil {
		return codexResetCreditsResponse{}, err
	}
	creds, authErrCode := s.loadCodexAuthCredentials(configDir)
	now := s.nowTime()
	nowMs := now.UnixMilli()

	if authErrCode != "" {
		s.mu.Lock()
		s.codexResets.epoch++
		s.codexResets.getInFlight = nil
		delete(s.codexResets.entries, id)
		delete(s.codexResets.boundIdentities, id)
		s.mu.Unlock()
		return codexResetCreditsResponse{
			SlotID:    id,
			FetchedAt: nowMs,
			ErrorCode: authErrCode,
			Credits:   []codexResetCreditView{},
		}, nil
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return codexResetCreditsResponse{
			SlotID:    id,
			FetchedAt: nowMs,
			ErrorCode: "unavailable",
			Credits:   []codexResetCreditView{},
		}, nil
	}
	if !refresh {
		if cached, ok := s.codexResets.entries[id]; ok && !cached.stale &&
			cached.configDir == configDir && cached.accountMatch == creds.MatchToken &&
			!cached.fetchedAt.IsZero() && now.Sub(cached.fetchedAt) < s.codexResetTTL() {
			resp := cloneCodexResetResponse(cached.snapshot)
			s.mu.Unlock()
			return resp, nil
		}
	}
	identity := codexSlotIdentity{configDir: configDir, accountMatch: creds.MatchToken}
	if call, ok := s.codexResets.getInFlight[id]; ok && call.identity.configDir == identity.configDir && call.identity.accountMatch == identity.accountMatch && call.epoch == s.codexResets.epoch {
		s.mu.Unlock()
		select {
		case <-call.done:
			return cloneCodexResetResponse(call.resp), nil
		case <-ctx.Done():
			return codexResetCreditsResponse{
				SlotID:    id,
				FetchedAt: s.nowTime().UnixMilli(),
				ErrorCode: "unavailable",
				Credits:   []codexResetCreditView{},
			}, nil
		}
	}
	call := &codexResetGetCall{done: make(chan struct{}), identity: identity, epoch: s.codexResets.epoch}
	if s.codexResets.getInFlight == nil {
		s.codexResets.getInFlight = map[string]*codexResetGetCall{}
	}
	s.codexResets.getInFlight[id] = call
	s.probes.Add(1)
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		if s.codexResets.getInFlight[id] == call {
			delete(s.codexResets.getInFlight, id)
		}
		s.mu.Unlock()
		close(call.done)
		s.probes.Done()
	}()

	baseCtx := s.lifetimeCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	probeCtx, cancel := context.WithTimeout(baseCtx, 10*time.Second)
	defer cancel()

	resp := s.fetchCodexResetCreditsHTTP(probeCtx, id, creds)
	call.resp = resp

	s.mu.Lock()
	if !s.closed && s.codexResets.getInFlight[id] == call && call.epoch == s.codexResets.epoch {
		if resp.ErrorCode == "" {
			if s.codexResets.entries == nil {
				s.codexResets.entries = map[string]codexResetCacheEntry{}
			}
			if s.codexResets.boundIdentities == nil {
				s.codexResets.boundIdentities = map[string]codexSlotIdentity{}
			}
			creditIDs := make(map[string]bool, len(resp.Credits))
			for _, c := range resp.Credits {
				if c.CreditID != "" {
					creditIDs[c.CreditID] = true
				}
			}
			s.codexResets.entries[id] = codexResetCacheEntry{
				snapshot:     cloneCodexResetResponse(resp),
				configDir:    configDir,
				accountMatch: creds.MatchToken,
				fetchedAt:    s.nowTime(),
			}
			s.codexResets.boundIdentities[id] = codexSlotIdentity{
				configDir:    configDir,
				accountMatch: creds.MatchToken,
				creditIDs:    creditIDs,
			}
		} else if resp.ErrorCode == "auth_expired" || resp.ErrorCode == "auth_rejected" {
			delete(s.codexResets.entries, id)
			delete(s.codexResets.boundIdentities, id)
		}
	}
	s.mu.Unlock()
	return cloneCodexResetResponse(resp), nil
}

func cloneCodexResetResponse(src codexResetCreditsResponse) codexResetCreditsResponse {
	out := src
	out.Credits = make([]codexResetCreditView, len(src.Credits))
	for i, c := range src.Credits {
		out.Credits[i] = c
		out.Credits[i].WindowsReset = append([]string{}, c.WindowsReset...)
	}
	return out
}

func (s *planUsageStore) fetchCodexResetCreditsHTTP(ctx context.Context, slotID string, creds codexAuthCredentials) codexResetCreditsResponse {
	nowMs := s.nowTime().UnixMilli()
	out := codexResetCreditsResponse{
		SlotID:    slotID,
		FetchedAt: nowMs,
		Credits:   []codexResetCreditView{},
	}
	endpoint := s.codexResetCreditsURL
	if endpoint == "" {
		endpoint = "https://chatgpt.com/backend-api/wham/rate-limit-reset-credits"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		out.ErrorCode = "unavailable"
		return out
	}
	setCodexOAuthHeaders(req, creds)
	req.Header.Set("Accept", "application/json")

	resp, err := s.httpClient().Do(req)
	if err != nil {
		out.ErrorCode = "unavailable"
		return out
	}
	defer resp.Body.Close()

	out.StatusCode = resp.StatusCode
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized:
		out.ErrorCode = "auth_expired"
		return out
	case http.StatusForbidden:
		out.ErrorCode = "auth_rejected"
		return out
	default:
		out.ErrorCode = "unavailable"
		return out
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxCodexResetResponseBytes+1))
	if err != nil || len(raw) > maxCodexResetResponseBytes {
		out.ErrorCode = "unavailable"
		return out
	}
	parsed, ok := parseCodexResetCreditsPayload(raw, creds)
	if !ok {
		out.ErrorCode = "unavailable"
		return out
	}
	out.AvailableCount = parsed.AvailableCount
	out.Credits = parsed.Credits
	return out
}

func parseCodexResetCreditsPayload(raw []byte, creds codexAuthCredentials) (codexResetCreditsResponse, bool) {
	var body struct {
		AvailableCount      *int              `json:"available_count"`
		AvailableCountCamel *int              `json:"availableCount"`
		Credits             []json.RawMessage `json:"credits"`
		ResetCredits        []json.RawMessage `json:"reset_credits"`
		ResetCreditsCamel   []json.RawMessage `json:"resetCredits"`
	}
	if len(bytes.TrimSpace(raw)) == 0 || json.Unmarshal(raw, &body) != nil {
		return codexResetCreditsResponse{}, false
	}
	// Reject bare JSON null or non-object top-level values.
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return codexResetCreditsResponse{}, false
	}
	rawCredits := body.Credits
	if rawCredits == nil {
		rawCredits = body.ResetCredits
	}
	if rawCredits == nil {
		rawCredits = body.ResetCreditsCamel
	}
	credits := make([]codexResetCreditView, 0, len(rawCredits))
	computedAvail := 0
	for _, itemRaw := range rawCredits {
		var item struct {
			CreditID         string          `json:"credit_id"`
			CreditIDCamel    string          `json:"creditId"`
			ID               string          `json:"id"`
			Status           string          `json:"status"`
			Title            string          `json:"title"`
			Description      string          `json:"description"`
			ResetType        string          `json:"reset_type"`
			ResetTypeCamel   string          `json:"resetType"`
			GrantedAt        json.RawMessage `json:"granted_at"`
			GrantedAtCamel   json.RawMessage `json:"grantedAt"`
			ExpiresAt        json.RawMessage `json:"expires_at"`
			ExpiresAtCamel   json.RawMessage `json:"expiresAt"`
			WindowsReset     json.RawMessage `json:"windows_reset"`
			WindowsResetCaml json.RawMessage `json:"windowsReset"`
		}
		if json.Unmarshal(itemRaw, &item) != nil {
			continue
		}
		cid := firstNonEmpty(item.CreditID, item.CreditIDCamel, item.ID)
		cid = sanitizeCodexResetText(strings.TrimSpace(cid), creds)
		if cid == "" {
			continue
		}
		status := strings.ToLower(strings.TrimSpace(sanitizeCodexResetText(item.Status, creds)))
		if status == "" {
			status = "available"
		}
		if status == "available" {
			computedAvail++
		}
		grantedRaw := item.GrantedAt
		if len(grantedRaw) == 0 {
			grantedRaw = item.GrantedAtCamel
		}
		expiresRaw := item.ExpiresAt
		if len(expiresRaw) == 0 {
			expiresRaw = item.ExpiresAtCamel
		}
		windowsRaw := item.WindowsReset
		if len(windowsRaw) == 0 {
			windowsRaw = item.WindowsResetCaml
		}
		credits = append(credits, codexResetCreditView{
			CreditID:     cid,
			Status:       status,
			Title:        sanitizeCodexResetText(strings.TrimSpace(item.Title), creds),
			Description:  sanitizeCodexResetText(strings.TrimSpace(item.Description), creds),
			ResetType:    sanitizeCodexResetText(strings.TrimSpace(firstNonEmpty(item.ResetType, item.ResetTypeCamel)), creds),
			GrantedAt:    usageReset(grantedRaw),
			ExpiresAt:    usageReset(expiresRaw),
			WindowsReset: parseCodexResetWindows(windowsRaw, creds),
		})
	}
	avail := computedAvail
	if body.AvailableCount != nil && *body.AvailableCount >= 0 {
		avail = *body.AvailableCount
	} else if body.AvailableCountCamel != nil && *body.AvailableCountCamel >= 0 {
		avail = *body.AvailableCountCamel
	}
	return codexResetCreditsResponse{
		AvailableCount: avail,
		Credits:        credits,
	}, true
}

func parseCodexResetWindows(raw json.RawMessage, creds codexAuthCredentials) []string {
	out := []string{}
	if len(bytes.TrimSpace(raw)) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return out
	}
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return out
	}
	seen := make(map[string]bool, len(items))
	add := func(label string) {
		norm := normalizeCodexResetWindow(sanitizeCodexResetText(label, creds))
		if norm == "" || seen[norm] {
			return
		}
		seen[norm] = true
		out = append(out, norm)
	}
	for _, elem := range items {
		var s string
		if json.Unmarshal(elem, &s) == nil {
			add(s)
			continue
		}
		var obj struct {
			Kind               string `json:"kind"`
			Window             string `json:"window"`
			Name               string `json:"name"`
			WindowType         string `json:"window_type"`
			Type               string `json:"type"`
			LimitWindowSeconds int    `json:"limit_window_seconds"`
			WindowDurationMins int    `json:"windowDurationMins"`
		}
		if json.Unmarshal(elem, &obj) == nil {
			label := firstNonEmpty(obj.Kind, obj.Window, obj.Name, obj.WindowType, obj.Type)
			if label == "" {
				switch {
				case obj.LimitWindowSeconds == 18000 || obj.WindowDurationMins == 300:
					label = "five_hour"
				case obj.LimitWindowSeconds == 604800 || obj.WindowDurationMins == 10080:
					label = "seven_day"
				}
			}
			add(label)
		}
	}
	return out
}

func normalizeCodexResetWindow(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	key := strings.NewReplacer("_", "", "-", "", " ", "").Replace(strings.ToLower(s))
	switch key {
	case "fivehour", "5hour", "5h":
		return "five_hour"
	case "sevenday", "7day", "7d", "weekly":
		return "seven_day"
	default:
		return s
	}
}

func sanitizeCodexResetText(value string, creds codexAuthCredentials) string {
	if value == "" {
		return ""
	}
	for _, secret := range []string{creds.AccessToken, creds.AccountID} {
		if secret != "" && strings.Contains(value, secret) {
			value = strings.ReplaceAll(value, secret, "[redacted]")
		}
		if trimmed := strings.TrimSpace(secret); trimmed != "" && trimmed != secret && strings.Contains(value, trimmed) {
			value = strings.ReplaceAll(value, trimmed, "[redacted]")
		}
	}
	return value
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func normalizeCodexConsumeOutcome(raw string) (string, bool) {
	key := strings.NewReplacer("_", "", "-", "", " ", "").Replace(strings.ToLower(strings.TrimSpace(raw)))
	switch key {
	case "redeemed":
		return "redeemed", true
	case "nothingtoreset":
		return "nothingToReset", true
	case "nocredit":
		return "noCredit", true
	case "alreadyredeemed":
		return "alreadyRedeemed", true
	case "notready":
		return "notReady", true
	case "notfound":
		return "notFound", true
	case "canceled", "cancelled":
		return "canceled", true
	default:
		return "", false
	}
}

func parseCodexConsumeOutcomePayload(raw []byte) (string, bool) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return "", false
	}
	var body struct {
		Outcome string `json:"outcome"`
		Status  string `json:"status"`
		Result  string `json:"result"`
	}
	if json.Unmarshal(raw, &body) != nil {
		return "", false
	}
	return normalizeCodexConsumeOutcome(firstNonEmpty(body.Outcome, body.Status, body.Result))
}

func newUUIDv4() (string, error) {
	var b [16]byte
	if _, err := io.ReadFull(rand.Reader, b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

func validCodexCreditID(creditID string) bool {
	if creditID == "" || len(creditID) > maxCodexResetCreditIDBytes {
		return false
	}
	for i := 0; i < len(creditID); i++ {
		if creditID[i] < 32 || creditID[i] == 127 {
			return false
		}
	}
	return true
}

func (s *planUsageStore) consumeCodexResetCredit(ctx context.Context, slotID, creditID string) (outcome string, resets codexResetCreditsResponse, httpStatus int, errCode string) {
	id, configDir, err := s.resolveCodexSlotHome(slotID)
	if err != nil {
		if errors.Is(err, errInvalidCodexSlotID) {
			return "", codexResetCreditsResponse{}, http.StatusBadRequest, "invalid_slot_id"
		}
		return "", codexResetCreditsResponse{}, http.StatusNotFound, "account_slot_not_found"
	}
	cid := strings.TrimSpace(creditID)
	if !validCodexCreditID(cid) {
		return "", codexResetCreditsResponse{}, http.StatusBadRequest, "invalid_credit_id"
	}

	inFlightKey := codexRedeemKey{slotID: id, creditID: cid}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return "", codexResetCreditsResponse{}, http.StatusServiceUnavailable, "usage_unavailable"
	}
	if s.codexResets.redeemInFlight[inFlightKey] {
		s.mu.Unlock()
		return "", codexResetCreditsResponse{}, http.StatusConflict, "redeem_in_progress"
	}
	if s.codexResets.redeemInFlight == nil {
		s.codexResets.redeemInFlight = map[codexRedeemKey]bool{}
	}
	s.codexResets.redeemInFlight[inFlightKey] = true
	s.probes.Add(1)
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.codexResets.redeemInFlight, inFlightKey)
		s.mu.Unlock()
		s.probes.Done()
	}()

	creds, authErrCode := s.loadCodexAuthCredentials(configDir)
	if authErrCode != "" {
		s.mu.Lock()
		delete(s.codexResets.entries, id)
		s.mu.Unlock()
		return "", codexResetCreditsResponse{}, http.StatusUnprocessableEntity, authErrCode
	}

	// Revalidate that the slot has a bound read snapshot matching the current
	// slot/account identity and containing the requested credit_id before mutating.
	s.mu.Lock()
	bound, ok := s.codexResets.boundIdentities[id]
	if !ok {
		s.mu.Unlock()
		return "", codexResetCreditsResponse{}, http.StatusConflict, "reset_credits_not_loaded"
	}
	if bound.configDir != configDir || bound.accountMatch != creds.MatchToken {
		delete(s.codexResets.entries, id)
		s.mu.Unlock()
		return "", codexResetCreditsResponse{}, http.StatusConflict, "credential_changed"
	}
	if !bound.creditIDs[cid] {
		s.mu.Unlock()
		return "", codexResetCreditsResponse{}, http.StatusNotFound, "credit_not_found"
	}
	reqKey := codexRedeemIdentityKey{slotID: id, creditID: cid, accountMatch: creds.MatchToken}
	redeemReqID := s.codexResets.redeemReqIDs[reqKey]
	if redeemReqID == "" {
		uuidStr, err := newUUIDv4()
		if err != nil {
			s.mu.Unlock()
			return "", codexResetCreditsResponse{}, http.StatusInternalServerError, "consume_unavailable"
		}
		redeemReqID = uuidStr
		if s.codexResets.redeemReqIDs == nil {
			s.codexResets.redeemReqIDs = map[codexRedeemIdentityKey]string{}
		}
		s.codexResets.redeemReqIDs[reqKey] = redeemReqID
	}
	s.mu.Unlock()

	baseCtx := s.lifetimeCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	callCtx, cancel := context.WithTimeout(baseCtx, 10*time.Second)
	defer cancel()

	outcome, upstreamStatus, upstreamErrCode := s.postCodexResetConsumeHTTP(callCtx, creds, cid, redeemReqID)
	if upstreamErrCode != "" {
		if upstreamErrCode == "auth_expired" || upstreamErrCode == "auth_rejected" {
			s.mu.Lock()
			delete(s.codexResets.entries, id)
			delete(s.codexResets.boundIdentities, id)
			delete(s.codexResets.redeemReqIDs, reqKey)
			s.mu.Unlock()
			if upstreamErrCode == "auth_expired" {
				return "", codexResetCreditsResponse{}, http.StatusUnauthorized, upstreamErrCode
			}
			return "", codexResetCreditsResponse{}, http.StatusForbidden, upstreamErrCode
		}
		// Keep redeemReqID on ambiguous/transient transport or 5xx failures so retries
		// reuse the same idempotent redeem_request_id UUID.
		return "", codexResetCreditsResponse{StatusCode: upstreamStatus}, http.StatusBadGateway, upstreamErrCode
	}

	s.mu.Lock()
	// Fence pre-mutation GETs before fetching the post-redemption snapshot.
	s.codexResets.epoch++
	s.codexResets.getInFlight = nil
	delete(s.codexResets.redeemReqIDs, reqKey)
	if entry, ok := s.codexResets.entries[id]; ok {
		entry.stale = true
		entry.fetchedAt = time.Time{}
		s.codexResets.entries[id] = entry
	}
	s.mu.Unlock()

	_ = upstreamStatus
	resets, _ = s.getCodexResetCredits(callCtx, id, true)
	s.reprobeCodexSlotBypassDebounce(callCtx, id)
	return outcome, resets, http.StatusOK, ""
}

func (s *planUsageStore) postCodexResetConsumeHTTP(ctx context.Context, creds codexAuthCredentials, creditID, redeemRequestID string) (outcome string, statusCode int, errCode string) {
	endpoint := s.codexResetConsumeURL
	if endpoint == "" {
		endpoint = "https://chatgpt.com/backend-api/wham/rate-limit-reset-credits/consume"
	}
	payload, err := json.Marshal(struct {
		CreditID        string `json:"credit_id"`
		RedeemRequestID string `json:"redeem_request_id"`
	}{
		CreditID:        creditID,
		RedeemRequestID: redeemRequestID,
	})
	if err != nil {
		return "", 0, "consume_unavailable"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return "", 0, "consume_unavailable"
	}
	setCodexOAuthHeaders(req, creds)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := s.httpClient().Do(req)
	if err != nil {
		return "", 0, "consume_unavailable"
	}
	defer resp.Body.Close()

	statusCode = resp.StatusCode
	if statusCode == http.StatusUnauthorized {
		return "", statusCode, "auth_expired"
	}
	if statusCode == http.StatusForbidden {
		return "", statusCode, "auth_rejected"
	}
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, maxCodexResetResponseBytes+1))
	if readErr != nil || len(raw) > maxCodexResetResponseBytes {
		return "", statusCode, "consume_unavailable"
	}
	if statusCode == http.StatusOK || (statusCode >= 400 && statusCode < 500) {
		if parsedOutcome, ok := parseCodexConsumeOutcomePayload(raw); ok {
			return parsedOutcome, statusCode, ""
		}
	}
	return "", statusCode, "consume_unavailable"
}

// Retained name check: codex is the persisted account-slot registry key for this provider-only endpoint.
func (d *Daemon) handleCodexResets(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !localViewer(r) {
		accountError(w, http.StatusNotFound, "not_found")
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		accountError(w, http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	slotID := strings.TrimSpace(r.URL.Query().Get("slot_id"))
	if slotID == "" || !wscred.ValidAccountSlotID(slotID) {
		accountError(w, http.StatusBadRequest, "invalid_slot_id")
		return
	}
	if d.planUsage == nil {
		if slotID != wscred.DefaultAccountSlotID {
			if d.accountSlots == nil {
				accountError(w, http.StatusNotFound, "account_slot_not_found")
				return
			}
			if _, ok := d.accountSlots.ResolveSlot("codex", slotID); !ok {
				accountError(w, http.StatusNotFound, "account_slot_not_found")
				return
			}
		}
		writeJSON(w, http.StatusOK, codexResetCreditsResponse{
			SlotID:    slotID,
			FetchedAt: time.Now().UnixMilli(),
			ErrorCode: "unavailable",
			Credits:   []codexResetCreditView{},
		})
		return
	}
	refresh := r.URL.Query().Get("refresh") == "1" && !crossSiteFetch(r) &&
		(r.Header.Get("Sec-Fetch-Site") == "same-origin" || sameOrigin(r) || r.Header.Get("X-WS-Usage-Refresh") == "1")
	resp, err := d.planUsage.getCodexResetCredits(r.Context(), slotID, refresh)
	if err != nil {
		if errors.Is(err, errInvalidCodexSlotID) {
			accountError(w, http.StatusBadRequest, "invalid_slot_id")
			return
		}
		accountError(w, http.StatusNotFound, "account_slot_not_found")
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (d *Daemon) handleCodexResetsConsume(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !localViewer(r) {
		accountError(w, http.StatusNotFound, "not_found")
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		accountError(w, http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	origins := r.Header.Values("Origin")
	if crossSiteFetch(r) || len(origins) != 1 || !sameOrigin(r) {
		accountError(w, http.StatusForbidden, "origin_required")
		return
	}
	var body struct {
		SlotID   string `json:"slot_id"`
		CreditID string `json:"credit_id"`
	}
	if !accountBody(w, r, &body) {
		return
	}
	if d.planUsage == nil {
		accountError(w, http.StatusServiceUnavailable, "usage_unavailable")
		return
	}
	outcome, resets, status, errCode := d.planUsage.consumeCodexResetCredit(r.Context(), body.SlotID, body.CreditID)
	if errCode != "" {
		if resets.StatusCode > 0 {
			writeJSON(w, status, struct {
				Error      string `json:"error"`
				StatusCode int    `json:"status_code,omitempty"`
			}{Error: errCode, StatusCode: resets.StatusCode})
			return
		}
		accountError(w, status, errCode)
		return
	}
	writeJSON(w, http.StatusOK, codexResetConsumeResponse{
		Outcome: outcome,
		Resets:  resets,
		Usage:   d.buildPlanUsagePayload(true),
	})
}

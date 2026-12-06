package wsdashboard

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wslive"
)

var errPlanUsage = errors.New("usage unavailable")

// Legacy CLI-owned credential provenance, not transport: acquisition is REST
// with no subprocess. Keep this wire/history identifier readable by old writers.
// Retained name check: the persisted history source label
// (TestPlanUsageHistoryValidatorsKeepPersistedNames).
const codexUsageSource = "via Codex CLI"

// Coalesce simultaneous popover opens as well as ordinary page polls.
func usageQueryInterval(force bool) time.Duration {
	if force {
		return 5 * time.Second
	}
	return 5 * time.Minute
}

// refresh answers viewers from the cached value: a due probe runs in the
// background, one at a time, so no viewer waits on the upstream round trip or
// queues behind queryMu. Only a store with nothing to show (no cached and no
// persisted GPT entry) probes inline, so a first page still gets a value.
func (s *planUsageStore) refresh(ctx context.Context, force bool) {
	if force {
		// A forced viewer refresh is the explicit boundary for external account
		// changes. Keychain-backed Claude slots have no file stat to invalidate
		// their memo, so refresh detection in the background and keep the
		// interactive response on its last known value.
		s.scheduleDetectionRefresh()
	}
	// Popover refreshes (force) and agy activity both reach refreshAgy. Neither
	// runs the agy probe inline or from ordinary page polls or visibility changes.
	if force {
		s.refreshAgy()
	}
	s.refreshOpenRouter()
	s.refreshWerkOpenAI()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	if s.gpt.AsOf == 0 && s.gpt.Status == "" && len(s.gpt.Windows) == 0 {
		s.mu.Unlock()
		s.query(ctx, force)
		return
	}
	if s.probing || time.Since(s.lastQuery) < usageQueryInterval(force) {
		s.mu.Unlock()
		return
	}
	parentCtx := s.lifetimeCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	s.probing = true
	s.probes.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.probes.Done()
		s.query(parentCtx, force)
		s.mu.Lock()
		s.probing = false
		s.mu.Unlock()
	}()
}

func (s *planUsageStore) scheduleDetectionRefresh() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.detectGeneration++
	if s.detectionRefreshPending {
		s.mu.Unlock()
		return
	}
	s.detectionRefreshPending = true
	s.probes.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.probes.Done()
		for {
			s.mu.Lock()
			generation := s.detectGeneration
			s.mu.Unlock()
			s.detectWithCodexMatchFresh(generation)
			s.mu.Lock()
			if generation == s.detectGeneration || s.closed {
				current := !s.closed
				s.detectionRefreshPending = false
				s.mu.Unlock()
				if current {
					// Detection must publish before OpenAI matching decides
					// whether its fallback probe is needed.
					s.refreshWerkOpenAI()
					// A login may appear while detection is pending. queryMu and
					// the cadence check suppress duplicates when a cached query is
					// already in flight, while this guarantees the fresh login is
					// probed when the cache was stale.
					s.query(context.Background(), true)
				}
				return
			}
			s.mu.Unlock()
		}
	}()
}

func (s *planUsageStore) query(ctx context.Context, force bool) {
	s.queryMu.Lock()
	defer s.queryMu.Unlock()
	if time.Since(s.lastQuery) < usageQueryInterval(force) {
		return
	}
	s.mu.Lock()
	detectionPending := s.detectionRefreshPending
	s.mu.Unlock()
	var codex bool
	if !detectionPending {
		_, codex = s.detect()
	}
	if !codex {
		return
	}
	s.mu.Lock()
	slotID := s.gptSlotID
	s.mu.Unlock()
	// A viewer disconnect must not cache a failed query for every viewer.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	entry, err := s.queryCodex(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.gptSlotID != slotID {
		return
	}
	if err != nil {
		s.gpt.Status = "usage unavailable"
		if s.gpt.Source == "" {
			s.gpt.Source = codexUsageSource
		}
	} else {
		s.gpt = entry
		s.recordCodexSamplesLocked(entry, slotID, time.Now().UnixMilli())
	}
	s.saveLocked()
	s.lastQuery = time.Now()
}

func (s *planUsageStore) recordCodexSamplesLocked(entry planUsageEntry, slotID string, now int64) {
	var shared, codex5h []planUsageSample
	for _, sample := range usageSamplesWithSlot(entry, slotID) {
		if s.harnesses.separateFiveHour(sample.Harness) && sample.Kind == wslive.LimitFiveHour {
			codex5h = append(codex5h, sample)
		} else {
			shared = append(shared, sample)
		}
	}
	s.appendHistoryLocked(shared, now)
	s.appendHistoryFileLocked(&s.codexHist, codexFiveHourHistorySpec, codex5h, now)
}

// reprobeCodexSlotBypassDebounce immediately probes usage for slotID's home,
// bypassing the 5-second forced debounce, and updates either the active gpt
// snapshot or the inactive slot's preview snapshot.
// Retained name check: codex is the persisted account-slot and history harness key.
func (s *planUsageStore) reprobeCodexSlotBypassDebounce(ctx context.Context, slotID string) bool {
	if s == nil {
		return false
	}
	s.queryMu.Lock()
	defer s.queryMu.Unlock()
	s.mu.Lock()
	_, configDir, err := s.resolveCodexSlotHome(slotID)
	creds, authErr := s.loadCodexAuthCredentials(configDir)
	generation := s.detectGeneration
	closed := s.closed
	s.mu.Unlock()
	if closed || err != nil || authErr != "" {
		return false
	}

	probeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	entry, err := s.queryCodexWithCredentials(probeCtx, creds)
	if err != nil {
		return false
	}

	var regActive string
	if s.accountSlots != nil {
		regActive = s.accountSlots.ActiveSlot("codex").ID
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// Slot invalidation and publication share mu: an old response must never
	// resurrect a removed preview or append samples for its replacement.
	_, currentDir, slotErr := s.resolveCodexSlotHome(slotID)
	currentCreds, currentAuthErr := s.loadCodexAuthCredentials(currentDir)
	if s.closed || generation != s.detectGeneration || slotErr != nil ||
		currentDir != configDir || currentAuthErr != "" || currentCreds.MatchToken != creds.MatchToken {
		return false
	}
	activeSlot := s.gptSlotID
	if activeSlot == "" {
		if regActive != "" {
			activeSlot = regActive
		} else {
			activeSlot = wscred.DefaultAccountSlotID
		}
	}
	now := s.nowTime().UnixMilli()
	if slotID == activeSlot {
		s.gpt = entry
		s.detected = usageDetectMemo{}
		s.recordCodexSamplesLocked(entry, slotID, now)
		s.saveLocked()
		s.lastQuery = time.Now()
	} else {
		s.stashSlotSnapshotLocked(slotKey{harness: "codex", slotID: slotID}, entry)
		s.recordCodexSamplesLocked(entry, slotID, now)
	}
	return true
}

type codexUsageWindow struct {
	Percent *float64        `json:"usedPercent"`
	Minutes int             `json:"windowDurationMins"`
	Reset   json.RawMessage `json:"resetsAt"`
}
type codexUsageLimits struct {
	Plan      string            `json:"planType"`
	Primary   *codexUsageWindow `json:"primary"`
	Secondary *codexUsageWindow `json:"secondary"`
}

// codexUsageEntry is the ChatGPT-account reader's entry, which keeps its
// persisted "codex" harness label (1881 survivor; see planUsageStore.entries).
func codexUsageEntry(limits codexUsageLimits, source string) (planUsageEntry, error) {
	at := time.Now().UnixMilli()
	e := planUsageEntry{Harness: "codex", Plan: limits.Plan, Source: source, AsOf: at, Windows: []planUsageWindow{}}
	var fiveHour, sevenDay *planUsageWindow
	for _, w := range []*codexUsageWindow{limits.Primary, limits.Secondary} {
		// Primary and secondary can exchange positions across plans.
		if w == nil || w.Percent == nil || !validUsage(*w.Percent) {
			continue
		}
		switch w.Minutes {
		case 300:
			if fiveHour == nil {
				fiveHour = &planUsageWindow{Kind: wslive.LimitFiveHour, Percent: *w.Percent, ResetsAt: usageReset(w.Reset), AsOf: at}
			}
		case 10080:
			if sevenDay == nil {
				sevenDay = &planUsageWindow{Kind: wslive.LimitSevenDay, Percent: *w.Percent, ResetsAt: usageReset(w.Reset), AsOf: at}
			}
		}
	}
	if fiveHour != nil {
		e.Windows = append(e.Windows, *fiveHour)
	}
	if sevenDay != nil {
		e.Windows = append(e.Windows, *sevenDay)
	}
	if len(e.Windows) == 0 {
		return planUsageEntry{}, errPlanUsage
	}
	return e, nil
}

type codexAuthCredentials struct {
	AccessToken string
	AccountID   string
	MatchToken  string
	ConfigDir   string
}

func (s *planUsageStore) loadCodexAuthCredentials(configDir string) (codexAuthCredentials, string) {
	if strings.TrimSpace(configDir) == "" {
		return codexAuthCredentials{}, "auth_missing"
	}
	// File selection stays narrower than the CLI's full auth resolver. Never
	// borrow an API key, refresh/login, or switch providers after selection.
	var auth struct {
		Mode   string          `json:"auth_mode"`
		APIKey json.RawMessage `json:"OPENAI_API_KEY"`
		Tokens struct {
			Access  string `json:"access_token"`
			Account string `json:"account_id"`
		} `json:"tokens"`
	}
	if !readUsageJSON(filepath.Join(configDir, "auth.json"), &auth) {
		return codexAuthCredentials{}, "auth_missing"
	}
	if auth.Mode != "chatgpt" && auth.Mode != "" {
		return codexAuthCredentials{}, "api_key_mode"
	}
	if auth.Mode == "" && len(auth.APIKey) > 0 && string(auth.APIKey) != "null" {
		return codexAuthCredentials{}, "api_key_mode"
	}
	if strings.TrimSpace(auth.Tokens.Access) == "" {
		return codexAuthCredentials{}, "auth_missing"
	}
	if !validUsageHeaderValue("Bearer "+auth.Tokens.Access) || !validUsageHeaderValue(auth.Tokens.Account) {
		return codexAuthCredentials{}, "unavailable"
	}
	if expiredUsageAccess(auth.Tokens.Access) {
		return codexAuthCredentials{}, "auth_expired"
	}
	return codexAuthCredentials{
		AccessToken: auth.Tokens.Access,
		AccountID:   auth.Tokens.Account,
		MatchToken:  codexCredentialIdentity(auth.Tokens.Account, auth.Tokens.Access),
		ConfigDir:   configDir,
	}, ""
}

func setCodexOAuthHeaders(req *http.Request, creds codexAuthCredentials) {
	req.Header.Set("Authorization", "Bearer "+creds.AccessToken)
	if creds.AccountID != "" {
		req.Header.Set("ChatGPT-Account-Id", creds.AccountID)
	}
	req.Header.Set("User-Agent", "ws-dashboard")
	// Retained name check: the provider's usage endpoint headers
	// (TestPlanUsageCodexRESTWindows).
	req.Header.Set("originator", "codex_cli_rs")
}

// Retained name check: CODEX_HOME and .codex select the external provider credential file.
func (s *planUsageStore) queryCodex(ctx context.Context) (planUsageEntry, error) {
	return s.queryCodexForDir(ctx, s.configHome("CODEX_HOME", ".codex"))
}

func (s *planUsageStore) queryCodexForDir(ctx context.Context, configDir string) (planUsageEntry, error) {
	creds, errCode := s.loadCodexAuthCredentials(configDir)
	if errCode != "" {
		return planUsageEntry{}, errPlanUsage
	}
	return s.queryCodexWithCredentials(ctx, creds)
}

func (s *planUsageStore) queryCodexWithCredentials(ctx context.Context, creds codexAuthCredentials) (planUsageEntry, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.usageURL, nil)
	if err != nil {
		return planUsageEntry{}, errPlanUsage
	}
	setCodexOAuthHeaders(req, creds)
	body, err := s.readUsageResponse(req)
	if err != nil {
		return planUsageEntry{}, err
	}
	convert := func(w *usageHTTPWindow) *codexUsageWindow {
		// Do not truncate arbitrary durations into 5-hour or weekly Codex quotas.
		if w == nil {
			return nil
		}
		switch w.Seconds {
		case 18000:
			return &codexUsageWindow{Percent: w.Percent, Minutes: 300, Reset: w.Reset}
		case 604800:
			return &codexUsageWindow{Percent: w.Percent, Minutes: 10080, Reset: w.Reset}
		default:
			return nil
		}
	}
	return codexUsageEntry(codexUsageLimits{Plan: body.Plan, Primary: convert(body.Limits.Primary), Secondary: convert(body.Limits.Secondary)}, codexUsageSource)
}

// HTTP field values allow horizontal tabs and visible/obs-text bytes, but not
// other controls or DEL. Validate before transport, including fake transports.
func validUsageHeaderValue(value string) bool {
	for i := 0; i < len(value); i++ {
		if value[i] == 127 || value[i] < 32 && value[i] != '\t' {
			return false
		}
	}
	return true
}

func expiredUsageAccess(access string) bool {
	parts := strings.Split(access, ".")
	if len(parts) != 3 {
		return false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return false
	}
	var claims struct {
		Exp *float64 `json:"exp"`
	}
	// Decoding is only an early expiry refusal, never signature validation.
	// Unknown/missing expiry remains server-authoritative for eligible tokens.
	return json.Unmarshal(payload, &claims) == nil && claims.Exp != nil && *claims.Exp <= float64(time.Now().Unix())
}

type usageHTTPWindow struct {
	Percent *float64        `json:"used_percent"`
	Seconds int             `json:"limit_window_seconds"`
	Reset   json.RawMessage `json:"reset_at"`
}
type usageHTTPResponse struct {
	Plan   string `json:"plan_type"`
	Limits struct {
		Primary   *usageHTTPWindow `json:"primary_window"`
		Secondary *usageHTTPWindow `json:"secondary_window"`
	} `json:"rate_limit"`
}

func (s *planUsageStore) readUsageResponse(req *http.Request) (usageHTTPResponse, error) {
	var body usageHTTPResponse
	response, err := s.client.Do(req)
	if err != nil {
		return body, errPlanUsage
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return body, errPlanUsage
	}
	// Read at most one byte beyond the cap, and reject trailing JSON as well
	// as oversized bodies. Never return body bytes or URL-bearing HTTP errors.
	const maxUsageResponse = 1 << 20
	raw, err := io.ReadAll(io.LimitReader(response.Body, maxUsageResponse+1))
	if err != nil || len(raw) > maxUsageResponse || json.Unmarshal(raw, &body) != nil {
		return usageHTTPResponse{}, errPlanUsage
	}
	return body, nil
}

// Without an upstream account ID, bind RAM-only reset state to the credential
// bytes. This fingerprint is never serialized or used as a credential.
func codexCredentialIdentity(account, access string) string {
	if account != "" {
		return wscred.AccountMatchToken(account)
	}
	return fmt.Sprintf("credential:%x", sha256.Sum256([]byte(access)))
}

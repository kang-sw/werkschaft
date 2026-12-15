package wscred

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/text/unicode/norm"
)

// ClaudeKeychainServicePrefix is the macOS Keychain generic-password service
// prefix used by Claude Code CLI ("Claude Code-credentials" for default home,
// or "Claude Code-credentials-<sha256[:8]>" when CLAUDE_CONFIG_DIR is set).
const ClaudeKeychainServicePrefix = "Claude Code-credentials"

var (
	errClaudeKeychainUnavailable = errors.New("claude keychain unavailable")
	errClaudeKeychainUnreadable  = errors.New("claude keychain unreadable")
	errClaudeKeychainChanged     = errors.New("claude keychain changed during restore")
)

// ClaudeKeychain abstracts platform Keychain access for Claude Code slot
// credentials so tests can inject an in-memory store without touching the
// host's real Keychain.
type ClaudeKeychain interface {
	Read(service string) ([]byte, error)
	Write(service string, payload []byte) error
	WriteIfMissing(service string, payload []byte) error
	Delete(service string) error
}

type claudeKeychainConditionalWriter interface {
	WriteIfUnchanged(service string, expected, payload []byte) error
}

// ClaudeSlotAuthStatus classifies the authentication state of a Claude slot.
type ClaudeSlotAuthStatus int

const (
	ClaudeSlotAuthUnauthenticated ClaudeSlotAuthStatus = iota
	ClaudeSlotAuthReady
	ClaudeSlotAuthUnreadable
	ClaudeSlotAuthCorrupt
)

// ClaudeSlotSource identifies where valid Claude slot credentials were found.
type ClaudeSlotSource int

const (
	ClaudeSlotSourceNone ClaudeSlotSource = iota
	ClaudeSlotSourceFile
	ClaudeSlotSourceKeychain
)

// ClaudeSlotCredentialInfo describes non-secret metadata for a Claude slot's
// credential lookup. Never contains raw OAuth tokens or credential bytes.
type ClaudeSlotCredentialInfo struct {
	Status           ClaudeSlotAuthStatus
	Source           ClaudeSlotSource
	KeychainService  string
	SubscriptionType string
	Hash             [sha256.Size]byte
}

// ClaudeSlotResolver resolves Claude Code slot credentials from
// <configDir>/.credentials.json and (on macOS) the slot-specific Keychain item.
type ClaudeSlotResolver struct {
	Keychain ClaudeKeychain
}

var (
	claudeKeychainMu       sync.RWMutex
	claudeKeychainOverride ClaudeKeychain
	hasKeychainOverride    bool
)

// SetClaudeKeychainForTest overrides the process-wide Keychain reader/writer
// used by package-level Claude slot credential helpers and returns a closure
// that restores the previous override.
func SetClaudeKeychainForTest(kc ClaudeKeychain) func() {
	claudeKeychainMu.Lock()
	prev := claudeKeychainOverride
	prevSet := hasKeychainOverride
	claudeKeychainOverride = kc
	hasKeychainOverride = true
	claudeKeychainMu.Unlock()
	return func() {
		claudeKeychainMu.Lock()
		claudeKeychainOverride = prev
		hasKeychainOverride = prevSet
		claudeKeychainMu.Unlock()
	}
}

func activeClaudeKeychain() ClaudeKeychain {
	claudeKeychainMu.RLock()
	override := claudeKeychainOverride
	isSet := hasKeychainOverride
	claudeKeychainMu.RUnlock()
	if isSet {
		return override
	}
	return platformClaudeKeychain()
}

func (r *ClaudeSlotResolver) keychain() ClaudeKeychain {
	if r != nil && r.Keychain != nil {
		return r.Keychain
	}
	return activeClaudeKeychain()
}

// ClaudeKeychainServiceName computes the macOS Keychain service name Claude
// Code CLI derives for a non-empty CLAUDE_CONFIG_DIR:
//
//	"Claude Code-credentials-" + sha256Hex(NFC(configDir))[:8]
//
// Returns "" when configDir is empty and never returns the unsuffixed default
// service name ("Claude Code-credentials").
func ClaudeKeychainServiceName(configDir string) string {
	if strings.TrimSpace(configDir) == "" {
		return ""
	}
	normalized := norm.NFC.String(configDir)
	sum := sha256.Sum256([]byte(normalized))
	return ClaudeKeychainServicePrefix + "-" + hex.EncodeToString(sum[:4])
}

// ClaudeKeychainServiceNames returns ordered, deduplicated Keychain service
// names for configDir, covering cleaned, literal, symlink-resolved, and
// macOS /private/<dir> symlink-alias paths. Returns nil if configDir is empty.
func ClaudeKeychainServiceNames(configDir string) []string {
	if strings.TrimSpace(configDir) == "" {
		return nil
	}
	raw := configDir
	clean := filepath.Clean(raw)
	candidates := make([]string, 0, 4)
	seen := make(map[string]struct{}, 4)
	addPath := func(p string) {
		svc := ClaudeKeychainServiceName(p)
		if svc == "" || !strings.HasPrefix(svc, ClaudeKeychainServicePrefix+"-") {
			return
		}
		if _, ok := seen[svc]; ok {
			return
		}
		seen[svc] = struct{}{}
		candidates = append(candidates, svc)
	}

	addWithPrivateAlias := func(p string) {
		addPath(p)
		// On macOS, callers may pass or resolve a canonical /private/{var,tmp,etc}/...
		// path even when CLAUDE_CONFIG_DIR was launched with /{var,tmp,etc}/... (or
		// through an alias symlink under /var or /tmp).
		if strings.HasPrefix(p, "/private/") {
			unpriv := strings.TrimPrefix(p, "/private")
			if res, err := filepath.EvalSymlinks(unpriv); err == nil && res == p {
				addPath(unpriv)
			}
		}
	}

	addWithPrivateAlias(clean)
	if raw != clean {
		addWithPrivateAlias(raw)
	}
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		addWithPrivateAlias(resolved)
	}
	return candidates
}

type claudeCredDoc struct {
	OAuth *struct {
		AccessToken      string          `json:"accessToken"`
		RefreshToken     string          `json:"refreshToken"`
		SubscriptionType string          `json:"subscriptionType"`
		ExpiresAt        json.RawMessage `json:"expiresAt"`
	} `json:"claudeAiOauth"`
}

func parseClaudeCredentialPayload(raw []byte) (status ClaudeSlotAuthStatus, subType string, hash [sha256.Size]byte) {
	return parseClaudeCredentialPayloadAt(raw, time.Now())
}

func parseClaudeCredentialPayloadAt(raw []byte, now time.Time) (status ClaudeSlotAuthStatus, subType string, hash [sha256.Size]byte) {
	var doc claudeCredDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return ClaudeSlotAuthCorrupt, "", sha256.Sum256(raw)
	}
	if doc.OAuth != nil {
		subType = strings.TrimSpace(doc.OAuth.SubscriptionType)
		expiry := claudeCredentialExpiry(doc.OAuth.ExpiresAt)
		refreshable := strings.TrimSpace(doc.OAuth.RefreshToken) != ""
		if refreshable || (strings.TrimSpace(doc.OAuth.AccessToken) != "" && (expiry == 0 || now.UnixMilli() < expiry)) {
			return ClaudeSlotAuthReady, subType, sha256.Sum256(raw)
		}
	}
	return ClaudeSlotAuthUnauthenticated, subType, sha256.Sum256(raw)
}

// claudeCredentialExpiry accepts Claude's numeric epochs and timestamp strings.
// Unknown or overflowing expiry must not turn an otherwise valid token corrupt.
func claudeCredentialExpiry(raw json.RawMessage) int64 {
	text := strings.TrimSpace(string(raw))
	if strings.HasPrefix(text, "\"") {
		if json.Unmarshal(raw, &text) != nil {
			return 0
		}
	}
	if n, err := strconv.ParseFloat(text, 64); err == nil && n > 0 && !math.IsNaN(n) && !math.IsInf(n, 0) {
		if n < 1e12 {
			n *= 1000
		}
		if n < float64(math.MaxInt64) {
			return int64(n)
		}
		return 0
	}
	if stamp, err := time.Parse(time.RFC3339Nano, text); err == nil {
		if ms := stamp.UnixMilli(); ms > 0 {
			return ms
		}
	}
	return 0
}

// ClaudeDefaultSlotAuthStatus checks the default file once. Only an absent file
// may defer authentication to the platform Keychain; named items are never read.
func ClaudeDefaultSlotAuthStatus(configDir string) ClaudeSlotAuthStatus {
	if strings.TrimSpace(configDir) == "" {
		return ClaudeSlotAuthUnauthenticated
	}
	raw, err := os.ReadFile(filepath.Join(configDir, ".credentials.json"))
	if err == nil {
		defer clear(raw)
		status, _, _ := parseClaudeCredentialPayload(raw)
		return status
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return ClaudeSlotAuthUnreadable
	}
	if activeClaudeKeychain() != nil {
		return ClaudeSlotAuthReady
	}
	return ClaudeSlotAuthUnauthenticated
}

// Inspect resolves non-secret authentication state and metadata for configDir.
func (r *ClaudeSlotResolver) Inspect(configDir string) ClaudeSlotCredentialInfo {
	info, raw := r.inspectRaw(configDir)
	clear(raw)
	return info
}

func (r *ClaudeSlotResolver) inspectRaw(configDir string) (ClaudeSlotCredentialInfo, []byte) {
	if strings.TrimSpace(configDir) == "" {
		return ClaudeSlotCredentialInfo{Status: ClaudeSlotAuthUnauthenticated}, nil
	}

	var (
		filePresent    bool
		fileUnreadable bool
		fileStatus     ClaudeSlotAuthStatus
		fileSubType    string
		fileHash       [sha256.Size]byte
		fileRaw        []byte
	)
	if raw, err := os.ReadFile(filepath.Join(configDir, ".credentials.json")); err == nil {
		filePresent = true
		fileStatus, fileSubType, fileHash = parseClaudeCredentialPayload(raw)
		if fileStatus == ClaudeSlotAuthReady {
			return ClaudeSlotCredentialInfo{
				Status:           ClaudeSlotAuthReady,
				Source:           ClaudeSlotSourceFile,
				SubscriptionType: fileSubType,
				Hash:             fileHash,
			}, raw
		}
		fileRaw = raw
	} else if !errors.Is(err, fs.ErrNotExist) {
		fileUnreadable = true
		fileStatus = ClaudeSlotAuthUnreadable
	}

	var (
		kcPresent    bool
		kcCorrupt    bool
		kcUnreadable bool
		kcSubType    string
		kcHash       [sha256.Size]byte
		kcRaw        []byte
	)
	if kc := r.keychain(); kc != nil {
		for _, svc := range ClaudeKeychainServiceNames(configDir) {
			kraw, kerr := kc.Read(svc)
			if kerr == nil {
				kstatus, ksub, khash := parseClaudeCredentialPayload(kraw)
				if kstatus == ClaudeSlotAuthReady {
					clear(fileRaw)
					return ClaudeSlotCredentialInfo{
						Status:           ClaudeSlotAuthReady,
						Source:           ClaudeSlotSourceKeychain,
						KeychainService:  svc,
						SubscriptionType: ksub,
						Hash:             khash,
					}, kraw
				}
				if !kcPresent {
					kcPresent = true
					kcSubType = ksub
					kcHash = khash
					kcRaw = kraw
				} else {
					clear(kraw)
				}
				if kstatus == ClaudeSlotAuthCorrupt {
					kcCorrupt = true
				}
				continue
			}
			if errors.Is(kerr, fs.ErrNotExist) || errors.Is(kerr, errClaudeKeychainUnavailable) {
				continue
			}
			kcUnreadable = true
		}
	}

	// Neither source yielded Ready credentials; preserve file corrupt/unreadable
	// semantics cleanly while surfacing any non-empty payload hash for callers.
	if filePresent && fileStatus == ClaudeSlotAuthCorrupt {
		clear(kcRaw)
		return ClaudeSlotCredentialInfo{
			Status:           ClaudeSlotAuthCorrupt,
			Source:           ClaudeSlotSourceFile,
			SubscriptionType: fileSubType,
			Hash:             fileHash,
		}, fileRaw
	}
	if kcCorrupt {
		clear(fileRaw)
		return ClaudeSlotCredentialInfo{
			Status:           ClaudeSlotAuthCorrupt,
			Source:           ClaudeSlotSourceKeychain,
			SubscriptionType: kcSubType,
			Hash:             kcHash,
		}, kcRaw
	}
	if fileUnreadable {
		clear(kcRaw)
		clear(fileRaw)
		return ClaudeSlotCredentialInfo{Status: ClaudeSlotAuthUnreadable}, nil
	}
	if kcUnreadable {
		clear(kcRaw)
		clear(fileRaw)
		return ClaudeSlotCredentialInfo{Status: ClaudeSlotAuthUnreadable}, nil
	}
	if filePresent {
		clear(kcRaw)
		return ClaudeSlotCredentialInfo{
			Status:           ClaudeSlotAuthUnauthenticated,
			Source:           ClaudeSlotSourceFile,
			SubscriptionType: fileSubType,
			Hash:             fileHash,
		}, fileRaw
	}
	if kcPresent {
		clear(fileRaw)
		return ClaudeSlotCredentialInfo{
			Status:           ClaudeSlotAuthUnauthenticated,
			Source:           ClaudeSlotSourceKeychain,
			SubscriptionType: kcSubType,
			Hash:             kcHash,
		}, kcRaw
	}
	return ClaudeSlotCredentialInfo{Status: ClaudeSlotAuthUnauthenticated}, nil
}

// InspectClaudeSlotCredentials inspects Claude slot credentials for configDir
// via the default resolver. Never returns or logs raw OAuth token material.
func InspectClaudeSlotCredentials(configDir string) ClaudeSlotCredentialInfo {
	return (&ClaudeSlotResolver{}).Inspect(configDir)
}

// ClaudeSlotPlan returns the non-secret subscriptionType from the slot's
// Keychain item (when .credentials.json is absent) or an empty string if none
// is stored. A transient Keychain read error is returned so callers do not
// negative-cache read failures.
func ClaudeSlotPlan(configDir string) (string, error) {
	return (&ClaudeSlotResolver{}).planFromKeychain(configDir)
}

func (r *ClaudeSlotResolver) planFromKeychain(configDir string) (string, error) {
	kc := r.keychain()
	if kc == nil {
		return "", nil
	}
	for _, svc := range ClaudeKeychainServiceNames(configDir) {
		kraw, kerr := kc.Read(svc)
		if kerr == nil {
			_, sub, _ := parseClaudeCredentialPayload(kraw)
			clear(kraw)
			return sub, nil
		}
		if errors.Is(kerr, fs.ErrNotExist) || errors.Is(kerr, errClaudeKeychainUnavailable) {
			continue
		}
		return "", kerr
	}
	return "", nil
}

// CleanupSlotCredentials removes any OS Keychain credentials scoped to the
// slot's configDir (never touching default/unsuffixed Keychain entries).
func CleanupSlotCredentials(harness, configDir string) error {
	return (&ClaudeSlotResolver{}).Cleanup(harness, configDir)
}

func (r *ClaudeSlotResolver) Cleanup(harness, configDir string) error {
	if harness != "claude" {
		return nil
	}
	kc := r.keychain()
	if kc == nil {
		return nil
	}
	var firstErr error
	for _, svc := range ClaudeKeychainServiceNames(configDir) {
		if err := kc.Delete(svc); err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, errClaudeKeychainUnavailable) && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// SlotCredentialFilePath returns the harness-specific on-disk credential file
// path inside slotDir, or "" if the harness is unrecognized.
func SlotCredentialFilePath(harness, slotDir string) string {
	switch harness {
	case "codex":
		return filepath.Join(slotDir, "auth.json")
	case "claude":
		return filepath.Join(slotDir, ".credentials.json")
	case "agy":
		return filepath.Join(AgyCLIDir(slotDir), "antigravity-oauth-token")
	default:
		return ""
	}
}

// ManagedSlotCredentialTargets returns the relative credential targets used
// by the managed-slot identity guard. Keep this order stable: the guard's
// bounded scan charges each missing prefix once and relies on the same target
// order as the slot writers.
func ManagedSlotCredentialTargets() []string {
	const slot = "__slot__"
	paths := []string{
		SlotCredentialFilePath("codex", slot),
		SlotCredentialFilePath("claude", slot),
		filepath.Join(slot, ".pi", "agent", "auth.json"),
		filepath.Join(slot, ".gemini", "oauth_creds.json"),
		filepath.Join(slot, ".gemini", "google_accounts.json"),
		SlotCredentialFilePath("agy", slot),
	}
	targets := make([]string, len(paths))
	for i, path := range paths {
		targets[i] = strings.TrimPrefix(filepath.ToSlash(path), slot+"/")
	}
	return targets
}

// SlotCredentialBackup captures the pre-reauthentication credential state for
// change detection and fail-closed restore without exposing raw Keychain bytes.
type SlotCredentialBackup struct {
	Harness         string
	SlotDir         string
	CredPath        string
	Existed         bool
	Ready           bool
	Hash            [sha256.Size]byte
	FileBytes       []byte
	KeychainService string
	keychainBytes   []byte
}

// Clear zeroes retained credential bytes in memory.
func (b *SlotCredentialBackup) Clear() {
	if b == nil {
		return
	}
	clear(b.FileBytes)
	b.FileBytes = nil
	clear(b.keychainBytes)
	b.keychainBytes = nil
}

// RestoreKeychain inserts a backed-up Keychain credential payload when the
// captured service is absent, or repairs an existing non-ready item after a
// live re-read. A concurrent valid credential wins and is preserved.
func (b *SlotCredentialBackup) RestoreKeychain() error {
	if b == nil || b.KeychainService == "" || len(b.keychainBytes) == 0 {
		return nil
	}
	kc := activeClaudeKeychain()
	if kc == nil {
		return errClaudeKeychainUnavailable
	}
	existingNonReady := false
	if raw, err := kc.Read(b.KeychainService); err == nil {
		status, _, _ := parseClaudeCredentialPayload(raw)
		clear(raw)
		if status == ClaudeSlotAuthReady {
			return nil
		}
		existingNonReady = true
	} else if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, errClaudeKeychainUnavailable) {
		return err
	}
	if err := kc.WriteIfMissing(b.KeychainService, b.keychainBytes); err == nil {
		return nil
	} else {
		// An existing item may have appeared after the first read. Re-read after
		// the atomic insert failure so a valid concurrent rotation wins.
		raw, readErr := kc.Read(b.KeychainService)
		if readErr == nil {
			status, _, _ := parseClaudeCredentialPayload(raw)
			if status == ClaudeSlotAuthReady {
				clear(raw)
				return nil
			}
			if existingNonReady {
				// Repair only through the conditional writer. A plain Write here
				// would reopen a read-to-write race with a valid rotation.
				if writer, ok := kc.(claudeKeychainConditionalWriter); ok {
					expected := slices.Clone(raw)
					clear(raw)
					err := writer.WriteIfUnchanged(b.KeychainService, expected, b.keychainBytes)
					clear(expected)
					if err == nil {
						return nil
					}
					if current, currentErr := kc.Read(b.KeychainService); currentErr == nil {
						status, _, _ := parseClaudeCredentialPayload(current)
						clear(current)
						if status == ClaudeSlotAuthReady {
							return nil
						}
					}
					return err
				}
				clear(raw)
			}
			clear(raw)
		}
		return err
	}
}

// CaptureSlotCredentialBackup snapshots the credential state of (harness, slotDir)
// prior to re-authentication.
func CaptureSlotCredentialBackup(harness, slotDir string) SlotCredentialBackup {
	credPath := SlotCredentialFilePath(harness, slotDir)
	b := SlotCredentialBackup{
		Harness:  harness,
		SlotDir:  slotDir,
		CredPath: credPath,
	}
	if harness == "claude" {
		info, raw := (&ClaudeSlotResolver{}).inspectRaw(slotDir)
		if len(raw) == 0 && info.Status == ClaudeSlotAuthUnauthenticated {
			return b
		}
		b.Existed = len(raw) > 0 || info.Source != ClaudeSlotSourceNone
		b.Hash = info.Hash
		b.Ready = info.Status == ClaudeSlotAuthReady
		if b.Ready {
			switch info.Source {
			case ClaudeSlotSourceFile:
				b.FileBytes = slices.Clone(raw)
			case ClaudeSlotSourceKeychain:
				b.KeychainService = info.KeychainService
				b.keychainBytes = slices.Clone(raw)
			}
		}
		clear(raw)
		return b
	}
	if credPath == "" {
		return b
	}
	if raw, err := os.ReadFile(credPath); err == nil {
		b.Existed = true
		b.Hash = sha256.Sum256(raw)
		b.Ready = len(raw) > 0 && SlotAuthReady(harness, slotDir)
		if b.Ready {
			b.FileBytes = raw
		} else {
			clear(raw)
		}
	}
	return b
}

// SlotCredentialFingerprint returns a non-secret SHA-256 digest of the slot's
// current credential payload, checking both file and (for Claude on macOS)
// slot-scoped Keychain storage.
func SlotCredentialFingerprint(harness, slotDir string) ([sha256.Size]byte, bool) {
	if harness == "claude" {
		info := InspectClaudeSlotCredentials(slotDir)
		if info.Status != ClaudeSlotAuthReady {
			return [sha256.Size]byte{}, false
		}
		return info.Hash, true
	}
	credPath := SlotCredentialFilePath(harness, slotDir)
	if credPath == "" {
		return [sha256.Size]byte{}, false
	}
	raw, err := os.ReadFile(credPath)
	if err != nil {
		return [sha256.Size]byte{}, false
	}
	sum := sha256.Sum256(raw)
	clear(raw)
	return sum, true
}

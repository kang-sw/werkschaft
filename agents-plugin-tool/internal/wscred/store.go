package wscred

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wssecret"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// The credential file (storage type 5, a plain file): one JSON document in
// the dashboard daemon's state directory under the per-user cache root (the
// directory the v0.51.0 file preview already refuses, so a rolled-back
// daemon cannot show it), never in a project tree, owner-only (POSIX mode
// 0600; on Windows a protected DACL granting the current user alone). It is
// a file, not a row in the daemon's SQLite stores, because the offline CLI
// writes it with no daemon running, and so that nothing which copies those
// stores ever copies a secret.
//
//	{
//	  "schema_version": 1,
//	  "providers": {
//	    "openrouter": {"kind": "api_key", "api_key": "...", "updated_at": "..."}
//	  }
//	}
//
// That document is stored sealed, as schema_version 2 (store_envelope.go):
// every write seals it, and the owner rewrites a plaintext file once
// (SealLegacy, or its first change). A plain read never writes or mints.
//
// Compatibility: a writer keeps every member it does not know - top-level
// members, other providers' entries, and unknown fields of the entry it
// rewrites - so a newer version's additions survive an older writer. A file
// whose schema_version is newer than this binary's is read for the entries
// it understands and never rewritten.
const (
	// FileName is the credential file's name, in the auth directory of the
	// dashboard state directory (DefaultPath).
	FileName = "credentials.json"
	dirName  = "auth"
	// daemonDirName is the dashboard daemon's state directory under the
	// cache root (wsdashboard's dirName, which a test pins equal). The
	// credential directory lives under it because v0.51.0's file preview
	// denies that whole directory (its deny set holds the daemon directory),
	// while a path beside it is readable by that release after a rollback.
	daemonDirName = "dashboard"
	// schemaVersion is the sealed file this version writes.
	schemaVersion = 2
	// maxKeyBytes bounds an API key; real keys are well under it.
	maxKeyBytes = 4096
)

// DefaultPath is the credential file under cacheHome's cache root ("" for
// the default root, wsstate.CacheRoot).
func DefaultPath(cacheHome string) (string, error) {
	root, err := wsstate.CacheRoot(wsstate.Options{CacheHome: cacheHome})
	if err != nil {
		return "", err
	}
	return filepath.Join(root, daemonDirName, dirName, FileName), nil
}

// legacyPath is where a pre-release build kept the file, beside the daemon
// directory, for the default path at path ("" for any other path). v0.51.0's
// preview does not refuse that location, so MigrateLegacy moves it.
func legacyPath(path string) string {
	authDir := filepath.Dir(path)
	daemonDir := filepath.Dir(authDir)
	if filepath.Base(path) != FileName || filepath.Base(authDir) != dirName || filepath.Base(daemonDir) != daemonDirName {
		return ""
	}
	return filepath.Join(filepath.Dir(daemonDir), dirName, FileName)
}

// MigrateLegacy moves a credential file a pre-release build wrote beside the
// daemon directory into the store's path, once: a rename, so no copy of the
// secret remains in the unprotected place. A file already at the store's path
// wins, and the stale legacy file is removed. The caller holds the daemon's
// single-instance lock (the file's writer lock), and calls it before the
// store's first use. It also completes any interrupted file replacement. It
// never seals: the owner's SealLegacy or next change does.
func (s *Store) MigrateLegacy() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.recoverLocked(); err != nil {
		return err
	}
	legacy := legacyPath(s.path)
	if legacy == "" {
		return nil
	}
	if _, err := os.Lstat(legacy); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("check the legacy credential file: %w", err)
	}
	if _, err := os.Lstat(s.path); err == nil {
		if err := os.Remove(legacy); err != nil {
			return fmt.Errorf("remove the legacy credential file: %w", err)
		}
	} else if errors.Is(err, fs.ErrNotExist) {
		dir := filepath.Dir(s.path)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("move the legacy credential file: %w", err)
		}
		if err := restrictDir(dir); err != nil {
			return fmt.Errorf("move the legacy credential file: %w", err)
		}
		if err := os.Rename(legacy, s.path); err != nil {
			return fmt.Errorf("move the legacy credential file: %w", err)
		}
	} else {
		return fmt.Errorf("check the credential file: %w", err)
	}
	// The emptied legacy directory goes too; a non-empty one stays.
	_ = os.Remove(filepath.Dir(legacy))
	return nil
}

// Store is the credential file's in-memory owner. It reads the file once, at
// its first use, and serves every later read from memory; a change writes
// the whole file by atomic replace and only then updates memory, so memory
// never holds what the file does not. While a daemon runs, its Store is the
// file's only writer (see the package doc).
type Store struct {
	// localMu orders catalog loads and edits before they take mu. Waiting
	// for the config file lock leaves credential reads free to take mu.
	localMu              sync.Mutex
	localProviders       atomic.Pointer[[]Provider]
	localRevision        atomic.Uint64
	openAIRevision       atomic.Uint64
	openRouterKeyGen     atomic.Uint64     // RAM-only; increments only when ProviderOpenRouter key material changes
	openRouterGeneration uint64            // guarded by mu; changes on key and verification publication
	openRouterTransport  http.RoundTripper // tests only; production uses the fixed HTTPS transport
	path                 string
	now                  func() time.Time

	// openAIMu serializes OpenAI changes and refreshes. Always acquire it
	// before mu. The browser wait and ordinary credential reads hold neither.
	openAIMu             sync.Mutex
	openAI               openAIOAuth
	openAIUsageURL       string // tests only; production uses fixed HTTPS wham/usage origin
	openAIAccount        openAIAccount
	pendingOpenAIRefresh *openAIAccount
	openAIPlanPauses     map[string]*openAIPlanPause // guarded by mu
	openAIConsent        openAIConsentPrompt         // guarded by mu

	mu        sync.Mutex
	recovered bool
	// loadedUnrecovered marks a document read before this store recovered
	// the file; the owner's recovery rereads it (recoverLocked).
	loadedUnrecovered bool
	loaded            bool
	loadErr           error
	// keyring is resolved once (keyringLocked) and shared by every load,
	// seal, and status of this store.
	keyring         *wssecret.Keyring
	keyringErr      error
	keyringResolved bool
	writeStep       func(credentialWriteStep) // test checkpoint during replacement
	// closed refuses every later change (Close).
	closed bool
	// failedAt identifies the file a failed load read (see loadLocked).
	failedAt fileStamp
	doc      document
	// keys are the API-key entries of doc, decoded.
	keys map[ProviderID]apiKeyEntry
}

// NewStore returns the store for the credential file at path. It touches
// no file until its first use.
func NewStore(path string) *Store { return &Store{path: path, now: time.Now, openAI: newOpenAIOAuth()} }

// Path is the credential file's path.
func (s *Store) Path() string { return s.path }

// OpenRouterKeyGeneration returns a monotonic in-memory counter that
// increments only when ProviderOpenRouter key material is added, changed, or
// deleted (never on metadata-only verification rechecks).
func (s *Store) OpenRouterKeyGeneration() uint64 {
	if s == nil {
		return 0
	}
	return s.openRouterKeyGen.Load()
}

// ErrStoreClosed is a change that reached a store its daemon has closed
// (Close): the daemon is stopping, and its successor, or the offline CLI once
// none runs, is the file's writer.
var ErrStoreClosed = errors.New("the credential store is closed to changes: its daemon is stopping; run the command again")

// beforeCredentialWrite, when set by a test, runs inside Apply's critical
// section just before the file is written.
var beforeCredentialWrite func()

// Close closes the store to changes and returns once none is in flight: a
// change that already holds the store finishes first, and every later one
// fails with ErrStoreClosed. Reads still answer from memory. The daemon calls
// it before it releases its single-instance lock, so no write of its lands
// after another process has become the file's writer.
func (s *Store) Close() {
	s.openAIMu.Lock()
	defer s.openAIMu.Unlock()
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
}

// ChangeOp is a credential change's kind.
type ChangeOp string

const (
	// OpSet stores Change.APIKey as the provider's key.
	OpSet ChangeOp = "set"
	// OpRemove forgets the provider's credential.
	OpRemove ChangeOp = "remove"
)

// Change is one credential change, from the CLI (or, later, the dashboard).
type Change struct {
	Op       ChangeOp
	Provider ProviderID
	// APIKey is the key OpSet stores; surrounding whitespace is trimmed.
	APIKey Secret
}

// ChangeResult is a change's outcome: Changed is false when the file
// already held the requested state (nothing was written).
type ChangeResult struct {
	Changed bool           `json:"changed"`
	Status  ProviderStatus `json:"status"`
}

// ProviderStatus is a provider's display state; it never carries a secret,
// only its masked form.
type ProviderStatus struct {
	Verification   *OpenRouterVerificationStatus `json:"verification,omitempty"`
	Provider       ProviderID                    `json:"provider"`
	Name           string                        `json:"name"`
	Kind           Kind                          `json:"kind"`
	Configured     bool                          `json:"configured"`
	Masked         string                        `json:"masked,omitempty"`
	UpdatedAt      string                        `json:"updated_at,omitempty"`
	OpenAIAccounts []OpenAIAccountStatus         `json:"accounts,omitempty"`
	// ProtectionWarning is the keyring's reduced-protection warning (a
	// salt-only keyring), on every provider, configured or not.
	ProtectionWarning string `json:"protection_warning,omitempty"`
}

type apiKeyEntry struct {
	Verification *openRouterVerification `json:"verification,omitempty"`
	Kind         Kind                    `json:"kind"`
	APIKey       string                  `json:"api_key"`
	UpdatedAt    string                  `json:"updated_at,omitempty"`
}

// document is the file's content: the members this version knows, decoded,
// and every other member raw.
type document struct {
	version   int
	extra     map[string]json.RawMessage
	providers map[string]json.RawMessage
	// outer holds a sealed file's unsealed top-level members other than
	// schema_version and the envelope; a rewrite keeps them as they are.
	outer map[string]json.RawMessage
}

func (d document) clone() document {
	out := document{version: d.version, extra: make(map[string]json.RawMessage, len(d.extra)), providers: make(map[string]json.RawMessage, len(d.providers)), outer: d.outer}
	for k, v := range d.extra {
		out.extra[k] = v
	}
	for k, v := range d.providers {
		out.providers[k] = v
	}
	return out
}

var errInvalidFile = errors.New("invalid credential file")

// decodeDocument parses a plaintext document; one naming no schema_version
// is legacy. Its error never quotes the content.
func decodeDocument(raw []byte) (document, error) {
	doc := document{version: legacySchemaVersion, extra: map[string]json.RawMessage{}, providers: map[string]json.RawMessage{}}
	if len(bytes.TrimSpace(raw)) == 0 {
		return doc, nil
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil || top == nil {
		return document{}, errInvalidFile
	}
	for name, value := range top {
		switch name {
		case "schema_version":
			if err := json.Unmarshal(value, &doc.version); err != nil {
				return document{}, errInvalidFile
			}
		case "providers":
			var providers map[string]json.RawMessage
			if err := json.Unmarshal(value, &providers); err != nil {
				return document{}, errInvalidFile
			}
			for id, entry := range providers {
				doc.providers[id] = entry
			}
		default:
			doc.extra[name] = value
		}
	}
	return doc, nil
}

func (d document) encode() ([]byte, error) {
	top := make(map[string]any, len(d.extra)+2)
	for k, v := range d.extra {
		top[k] = v
	}
	top["schema_version"] = d.version
	top["providers"] = d.providers
	raw, err := json.MarshalIndent(top, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(raw, '\n'), nil
}

// apiKeys decodes API-key entries. Lookup checks the registry on access.
// An entry of another kind (a newer version's) is not this version's to
// read and counts as absent.
func (d document) apiKeys() map[ProviderID]apiKeyEntry {
	out := map[ProviderID]apiKeyEntry{}
	for id, raw := range d.providers {
		var entry apiKeyEntry
		if json.Unmarshal(raw, &entry) != nil || entry.Kind != KindAPIKey || entry.APIKey == "" {
			continue
		}
		out[ProviderID(id)] = entry
	}
	return out
}

// fileStamp is what a stat says about a file: enough to tell that a broken
// file was edited, replaced, or removed since it was read.
type fileStamp struct {
	exists  bool
	size    int64
	modTime int64 // UnixNano: comparable with ==, unlike time.Time
}

func stampOf(path string) fileStamp {
	info, err := os.Stat(path)
	if err != nil {
		return fileStamp{}
	}
	return fileStamp{exists: true, size: info.Size(), modTime: info.ModTime().UnixNano()}
}

// loadLocked reads the file at the first use. A failed read is kept while the
// file stays as it was, so a broken file costs a stat, not a read and a
// parse, per request; once the user fixes, replaces, or removes it, the next
// use reads it again. retry (a change) rereads it regardless. It reads the
// committed generation only: recovering another writer's staged or retiring
// generation is the owner's (recoverLocked, from its write paths).
func (s *Store) loadLocked(retry bool) error {
	if s.loaded && s.loadErr == nil {
		return nil
	}
	if s.loaded && !retry && stampOf(s.path) == s.failedAt {
		return s.loadErr
	}
	s.loaded, s.loadErr = true, nil
	s.loadedUnrecovered = !s.recovered
	s.failedAt = stampOf(s.path)
	file, _, err := OpenCredentialFileForRead(s.path)
	var raw []byte
	if err == nil && file != nil {
		raw, err = io.ReadAll(file)
		_ = file.Close()
	}
	if err != nil {
		s.loadErr = fmt.Errorf("read the credential file: %w", err)
		return s.loadErr
	}
	doc, err := s.decodeFileLocked(raw)
	clear(raw)
	if err != nil {
		s.loadErr = err
		return s.loadErr
	}
	s.useDocumentLocked(doc)
	return nil
}

// recoverLocked completes an interrupted replacement once per writer turn.
// Only owner paths call it (MigrateLegacy, SealLegacy, prepareWriteLocked);
// a document read before it ran is read again, so the owner's write builds
// on the recovered file.
func (s *Store) recoverLocked() error {
	if s.recovered {
		return nil
	}
	if err := recoverPrivateFile(s.path); err != nil {
		return fmt.Errorf("recover the credential file: %w", err)
	}
	s.recovered = true
	if s.loadedUnrecovered {
		s.loaded, s.loadedUnrecovered = false, false
	}
	return nil
}

func (s *Store) useDocumentLocked(doc document) {
	s.doc, s.keys = doc, doc.apiKeys()
	openAI := doc.openAIState()
	current := openAI.account(openAI.Active)
	previous := s.openAIAccount
	if current.ClientID != previous.ClientID || current.IDToken != previous.IDToken || current.planEnabled() != previous.planEnabled() {
		s.openAIRevision.Add(1)
	}
	s.openAIAccount = current
	s.syncOpenAIConsentPromptLocked()
}

// Credential returns req.Provider's current credential (Source).
func (s *Store) Credential(ctx context.Context, req Request) (Credential, error) {
	p, ok := s.lookupProvider(req.Provider)
	if !ok {
		return Credential{}, &ProviderError{Provider: req.Provider, Err: ErrUnknownProvider}
	}
	if p.Kind == KindSIWC {
		return s.openAICredential(ctx, req)
	}
	if p.Dialect != "" && req.BaseURL != p.BaseURL {
		return Credential{}, &ProviderError{Provider: p.ID, Err: ErrNotPermitted}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(false); err != nil {
		return Credential{}, err
	}
	entry, ok := s.keys[p.keyID()]
	if !ok {
		return Credential{}, &ProviderError{Provider: p.ID, Err: ErrNotConfigured}
	}
	return Credential{Provider: p.ID, Kind: KindAPIKey, Secret: NewSecret(entry.APIKey)}, nil
}

// Status returns every registered provider's display state, in registry
// order.
func (s *Store) Status() ([]ProviderStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(false); err != nil {
		return nil, err
	}
	registered := append(Providers(), s.LocalProviders()...)
	out := make([]ProviderStatus, 0, len(registered))
	for _, p := range registered {
		out = append(out, s.statusLocked(p))
	}
	return out, nil
}

func (s *Store) statusLocked(p Provider) ProviderStatus {
	status := ProviderStatus{Provider: p.ID, Name: p.Name, Kind: p.Kind, ProtectionWarning: s.protectionWarningLocked()}
	if p.Kind == KindSIWC {
		account := s.openAIAccount
		status.Configured = account.planEnabled() && account.IDToken != "" && account.AccessToken != "" && account.RefreshToken != ""
		status.OpenAIAccounts = s.doc.openAIState().status()
		for i := range status.OpenAIAccounts {
			status.OpenAIAccounts[i].PlanPaused = s.openAIPlanPauses[status.OpenAIAccounts[i].ClientID] != nil
		}
		if !account.UpdatedAt.IsZero() {
			status.UpdatedAt = account.UpdatedAt.Format(time.RFC3339)
		}
	}
	if entry, ok := s.keys[p.keyID()]; p.Kind == KindAPIKey && ok {
		status.Configured, status.Masked, status.UpdatedAt = true, Mask(p, entry.APIKey), entry.UpdatedAt
		if p.ID == ProviderOpenRouter {
			v := entry.verificationStatus()
			status.Verification = &v
		}
	}
	return status
}

// Apply makes one change: it writes the file and then updates memory, or
// writes nothing when the file already holds the requested state. Its
// errors never quote the key.
func (s *Store) Apply(change Change) (ChangeResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.lookupProvider(change.Provider)
	if !ok {
		return ChangeResult{}, &ProviderError{Provider: change.Provider, Err: ErrUnknownProvider}
	}
	if p.Kind != KindAPIKey {
		return ChangeResult{}, fmt.Errorf("provider %q does not take an API key", p.ID)
	}
	key := ""
	if change.Op == OpSet {
		key = trimKey(change.APIKey.Reveal())
		if err := validateKey(key); err != nil {
			return ChangeResult{}, err
		}
	} else if change.Op != OpRemove {
		return ChangeResult{}, fmt.Errorf("unknown credential change %q", change.Op)
	}
	if err := s.prepareWriteLocked(); err != nil {
		return ChangeResult{}, err
	}
	next := s.doc.clone()
	keyID := p.keyID()
	switch change.Op {
	case OpSet:
		if cur, ok := s.keys[keyID]; ok && cur.APIKey == key {
			return ChangeResult{Status: s.statusLocked(p)}, nil
		}
		entry, err := mergeEntry(next.providers[string(keyID)], apiKeyEntry{Kind: KindAPIKey, APIKey: key, UpdatedAt: s.now().UTC().Format(time.RFC3339)})
		if err != nil {
			return ChangeResult{}, err
		}
		next.providers[string(keyID)] = entry
	case OpRemove:
		if _, ok := next.providers[string(keyID)]; !ok {
			return ChangeResult{Status: s.statusLocked(p)}, nil
		}
		delete(next.providers, string(keyID))
	}
	if err := s.writeLocked(next); err != nil {
		return ChangeResult{}, err
	}
	if p.Dialect != "" {
		s.localRevision.Add(1)
	}
	return ChangeResult{Changed: true, Status: s.statusLocked(p)}, nil
}

// prepareWriteLocked readies an owner's change: it recovers, rereads, refuses
// a newer file, and seals a plaintext one first, even when the change itself
// turns out to be a no-op.
func (s *Store) prepareWriteLocked() error {
	if s.closed {
		return ErrStoreClosed
	}
	if err := s.recoverLocked(); err != nil {
		return err
	}
	if err := s.loadLocked(true); err != nil {
		return err
	}
	if s.doc.version > schemaVersion {
		return fmt.Errorf("the credential file was written by a newer ws version (schema %d); update ws to change it", s.doc.version)
	}
	return s.sealLegacyLocked()
}

func (s *Store) writeLocked(next document) error {
	next.version = schemaVersion
	data, err := s.sealLocked(next)
	if err != nil {
		return err
	}
	if beforeCredentialWrite != nil {
		beforeCredentialWrite()
	}
	published, err := writePrivateFile(s.path, data, replaceCredentialFile, s.writeStep)
	if published {
		if string(s.doc.providers[string(ProviderOpenRouter)]) != string(next.providers[string(ProviderOpenRouter)]) {
			s.openRouterGeneration++
			oldEntry, oldOK := s.keys[ProviderOpenRouter]
			nextKey, nextOK := rawAPIKeyMaterial(next.providers[string(ProviderOpenRouter)])
			if oldOK != nextOK || oldEntry.APIKey != nextKey {
				s.openRouterKeyGen.Add(1)
			}
		}
		s.useDocumentLocked(next)
	}
	if err != nil {
		s.recovered = false
		return fmt.Errorf("write the credential file: %w", err)
	}
	return nil
}

// mergeEntry lays entry's fields over the raw entry it replaces, keeping
// the fields this version does not know.
func mergeEntry(old json.RawMessage, entry any) (json.RawMessage, error) {
	fields := map[string]json.RawMessage{}
	if len(old) > 0 {
		// An entry that is not an object is replaced whole.
		_ = json.Unmarshal(old, &fields)
		if fields == nil {
			fields = map[string]json.RawMessage{}
		}
	}
	raw, err := json.Marshal(entry)
	if err != nil {
		return nil, err
	}
	var known map[string]json.RawMessage
	if err := json.Unmarshal(raw, &known); err != nil {
		return nil, err
	}
	for k, v := range known {
		fields[k] = v
	}
	return json.Marshal(fields)
}

func trimKey(key string) string {
	start, end := 0, len(key)
	for start < end && isSpace(key[start]) {
		start++
	}
	for end > start && isSpace(key[end-1]) {
		end--
	}
	return key[start:end]
}

// rawAPIKeyMaterial extracts the API key string from one raw provider JSON
// entry, matching document.apiKeys() semantics.
func rawAPIKeyMaterial(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 {
		return "", false
	}
	var entry apiKeyEntry
	if json.Unmarshal(raw, &entry) != nil || entry.Kind != KindAPIKey || entry.APIKey == "" {
		return "", false
	}
	return entry.APIKey, true
}

func isSpace(b byte) bool { return b == ' ' || b == '\t' || b == '\r' || b == '\n' }

// InvalidKeyError reports why a key failed local format validation.
type InvalidKeyError string

func (e InvalidKeyError) Error() string { return string(e) }

// validateKey checks a key's shape without quoting it.
func validateKey(key string) error {
	switch {
	case key == "":
		return InvalidKeyError("the API key is empty")
	case len(key) > maxKeyBytes:
		return InvalidKeyError(fmt.Sprintf("the API key is longer than %d bytes", maxKeyBytes))
	}
	for i := 0; i < len(key); i++ {
		if c := key[i]; c <= ' ' || c >= 0x7f {
			return InvalidKeyError("the API key holds whitespace, control, or non-ASCII characters")
		}
	}
	return nil
}

// String and GoString keep a printed Store from showing the keys it holds
// (fmt prints unexported fields raw).
func (s *Store) String() string   { return "wscred.Store(" + s.path + ")" }
func (s *Store) GoString() string { return s.String() }

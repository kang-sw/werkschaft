package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
)

type legacySessionRecord struct {
	key           string
	replyID       string
	parent        string
	policyParent  string
	scope         string
	root          string
	lastTouchedAt int64
	identity      []byte
	agenda        []byte
	todos         []byte
	whiteboard    []byte
	sublead       []byte
	playbook      []byte
	boardExplorer []byte
	boardSidecar  []byte
}

// legacyIdentityError marks an invalid or unsupported-schema legacy identity on
// disk. On-demand lookups surface it as unreadable, while batch import skips
// inserting a row so no authority is granted and migration can finish.
type legacyIdentityError struct {
	err error
}

func (e legacyIdentityError) Error() string { return e.err.Error() }
func (e legacyIdentityError) Unwrap() error { return e.err }

func isLegacyIdentityError(err error) bool {
	var target legacyIdentityError
	return errors.As(err, &target)
}

// legacyKeys lists every path-safe legacy session key from the split and
// pre-split directories in sorted order. Missing directories are treated as
// empty; storage errors are returned.
func (db *sessionDB) legacyKeys() ([]string, error) {
	if db == nil || db.db == nil {
		return nil, errSessionDBClosed
	}
	return listLegacySessionKeys(db.dirs)
}

func listLegacySessionKeys(d sessionDirs) ([]string, error) {
	seen := map[string]bool{}
	if d.sessions != "" {
		entries, err := wsstate.ReadDir(d.sessions)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("read session keys dir: %w", err)
		}
		for _, entry := range entries {
			if entry.IsDir() && sessionKeyFilenamePattern.MatchString(entry.Name()) {
				seen[entry.Name()] = true
			}
		}
	}
	if d.legacy != "" {
		entries, err := wsstate.ReadDir(d.legacy)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("read legacy session keys dir: %w", err)
		}
		for _, entry := range entries {
			key, isJSON := strings.CutSuffix(entry.Name(), ".json")
			if isJSON && !entry.IsDir() && sessionKeyFilenamePattern.MatchString(key) {
				seen[key] = true
			}
		}
	}
	if len(seen) == 0 {
		return nil, nil
	}
	keys := make([]string, 0, len(seen))
	for key := range seen {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys, nil
}

// loadLegacySession reads one session record from disk using split-over-legacy
// precedence without mutating any legacy file or falling back on invalid or
// future split identities.
func loadLegacySession(d sessionDirs, key string) (legacySessionRecord, error) {
	if !sessionKeyFilenamePattern.MatchString(key) {
		return legacySessionRecord{}, errSessionNotFound
	}
	keyPath := d.partPath(key, partKey)
	keyData, err := wsstate.ReadFile(keyPath)
	if err == nil {
		return loadLegacySplitSession(d, key, keyPath, keyData)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return legacySessionRecord{}, sessionUnreadableError{err: err}
	}
	return loadLegacySingleSession(d, key)
}

func loadLegacySplitSession(d sessionDirs, key, keyPath string, keyData []byte) (legacySessionRecord, error) {
	info, err := statLegacyActivityMark(keyPath, d.keyDir(key))
	if err != nil {
		return legacySessionRecord{}, err
	}
	rec, identityBytes, err := parseLegacyIdentity(keyData)
	if err != nil {
		return legacySessionRecord{}, err
	}
	agenda, err := readOptionalLegacyBlob(d.partPath(key, partAgenda))
	if err != nil {
		return legacySessionRecord{}, err
	}
	todos, err := readOptionalLegacyBlob(d.partPath(key, partTodos))
	if err != nil {
		return legacySessionRecord{}, err
	}
	whiteboard, err := readOptionalLegacyWhiteboard(d, key)
	if err != nil {
		return legacySessionRecord{}, err
	}
	keyDir := d.keyDir(key)
	sublead, err := readOptionalLegacyBlob(filepath.Join(keyDir, subleadMarkerName))
	if err != nil {
		return legacySessionRecord{}, err
	}
	playbook, err := readOptionalLegacyBlob(filepath.Join(keyDir, playbookMarkerName))
	if err != nil {
		return legacySessionRecord{}, err
	}
	boardExplorer, err := readOptionalLegacyBlob(filepath.Join(keyDir, boardExplorerMarkerName))
	if err != nil {
		return legacySessionRecord{}, err
	}
	boardSidecar, err := readOptionalLegacyBlob(filepath.Join(keyDir, boardSidecarMarkerName))
	if err != nil {
		return legacySessionRecord{}, err
	}
	policyParent, err := readOptionalPolicyParent(filepath.Join(keyDir, policyParentName))
	if err != nil {
		return legacySessionRecord{}, err
	}
	return legacySessionRecord{
		key:           key,
		replyID:       wsmailbox.ReplyID(key),
		parent:        rec.Parent,
		policyParent:  policyParent,
		scope:         rec.Scope,
		root:          rec.Root,
		lastTouchedAt: info.ModTime().UnixNano(),
		identity:      identityBytes,
		agenda:        agenda,
		todos:         todos,
		whiteboard:    whiteboard,
		sublead:       sublead,
		playbook:      playbook,
		boardExplorer: boardExplorer,
		boardSidecar:  boardSidecar,
	}, nil
}

func loadLegacySingleSession(d sessionDirs, key string) (legacySessionRecord, error) {
	if d.legacy == "" {
		return legacySessionRecord{}, errSessionNotFound
	}
	legacyPath := d.legacyPath(key)
	data, err := wsstate.ReadFile(legacyPath)
	if err != nil {
		return legacySessionRecord{}, recordNotFound(err)
	}
	info, err := wsstate.Stat(legacyPath)
	if err != nil {
		return legacySessionRecord{}, recordNotFound(err)
	}
	rec, identityBytes, err := parseLegacyIdentity(data)
	if err != nil {
		return legacySessionRecord{}, err
	}
	var rawFields map[string]json.RawMessage
	if err := json.Unmarshal(data, &rawFields); err != nil {
		return legacySessionRecord{}, legacyIdentityError{err: sessionUnreadableError{err: err}}
	}
	return legacySessionRecord{
		key:           key,
		replyID:       wsmailbox.ReplyID(key),
		parent:        rec.Parent,
		scope:         rec.Scope,
		root:          rec.Root,
		lastTouchedAt: info.ModTime().UnixNano(),
		identity:      identityBytes,
		agenda:        rawLegacyField(rawFields, "agenda"),
		todos:         rawLegacyField(rawFields, "todos"),
		whiteboard:    rawLegacyField(rawFields, "whiteboard"),
	}, nil
}

func statLegacyActivityMark(keyPath, keyDir string) (os.FileInfo, error) {
	info, err := wsstate.Stat(keyPath)
	if errors.Is(err, fs.ErrNotExist) {
		info, err = wsstate.Stat(keyDir)
	}
	if err != nil {
		return nil, recordNotFound(err)
	}
	return info, nil
}

func parseLegacyIdentity(data []byte) (sessionKeyRecord, []byte, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return sessionKeyRecord{}, nil, legacyIdentityError{
			err: sessionUnreadableError{err: errors.New("session identity must be a JSON object")},
		}
	}
	var rec sessionKeyRecord
	if err := json.Unmarshal(trimmed, &rec); err != nil {
		return sessionKeyRecord{}, nil, legacyIdentityError{err: sessionUnreadableError{err: err}}
	}
	if rec.SchemaVersion > sessionRecordSchemaVersion {
		return sessionKeyRecord{}, nil, legacyIdentityError{
			err: fmt.Errorf("session schema_version %d is newer than supported %d", rec.SchemaVersion, sessionRecordSchemaVersion),
		}
	}
	if rec.SchemaVersion < 0 {
		return sessionKeyRecord{}, nil, legacyIdentityError{
			err: sessionUnreadableError{err: fmt.Errorf("invalid session schema_version %d", rec.SchemaVersion)},
		}
	}
	normalized := rec
	normalized.SchemaVersion = sessionRecordSchemaVersion
	identityBytes, err := json.Marshal(normalized)
	if err != nil {
		return sessionKeyRecord{}, nil, legacyIdentityError{err: sessionUnreadableError{err: err}}
	}
	return rec, identityBytes, nil
}

func readOptionalLegacyWhiteboard(d sessionDirs, key string) ([]byte, error) {
	whiteboard, err := readOptionalLegacyBlob(d.partPath(key, partWhiteboard))
	if err != nil {
		return nil, err
	}
	if whiteboard != nil || d.legacy == "" {
		return whiteboard, nil
	}
	data, err := wsstate.ReadFile(d.legacyPath(key))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, sessionUnreadableError{err: err}
	}
	// Only extract the raw whiteboard field; malformed unrelated legacy payload
	// must not mask an authoritative split identity.
	var rawFields map[string]json.RawMessage
	if json.Unmarshal(data, &rawFields) != nil {
		return nil, nil
	}
	return rawLegacyField(rawFields, "whiteboard"), nil
}

func readOptionalLegacyBlob(path string) ([]byte, error) {
	data, err := wsstate.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, sessionUnreadableError{err: err}
	}
	return data, nil
}

func readOptionalPolicyParent(path string) (string, error) {
	data, err := wsstate.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", sessionUnreadableError{err: err}
	}
	var marker policyParentMarker
	if json.Unmarshal(data, &marker) != nil {
		return "", nil
	}
	return strings.TrimSpace(marker.Key), nil
}

func rawLegacyField(fields map[string]json.RawMessage, name string) []byte {
	raw := bytes.TrimSpace(fields[name])
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil
	}
	return append([]byte(nil), raw...)
}

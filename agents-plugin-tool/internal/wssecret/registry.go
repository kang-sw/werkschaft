package wssecret

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
)

// KeyringName is the keyring file's name inside the auth directory.
const KeyringName = "secret-keyring.json"

// Store names a store sealed under the keyring. The zero value names none.
type Store string

// The stores in the sealed-store registry.
const (
	StoreCredentials Store = "credentials"
	StoreBridge      Store = "remote-bridge"
	StoreHTTPAuth    Store = "http-auth"
)

// sealedStore is one registry row: every on-disk generation of a store, and
// the cheap marker probe that tells whether any of them is already sealed.
type sealedStore struct {
	store Store
	// files lists every generation and sidecar, slash-separated and relative
	// to the daemon directory (the auth directory's parent), primary first.
	files []string
	// sealedFrom is the first on-disk version written sealed.
	sealedFrom uint32
	probe      func(paths []string, sealedFrom uint32) []markerFinding
}

// sealedStores is the static sealed-store registry. Reset renames exactly
// these files plus the keyring; Ensure refuses to mint while any is sealed.
// A new sealed store appends one row.
var sealedStores = []sealedStore{
	{
		// wscred.GenerationPaths: committed, retiring, staged.
		store:      StoreCredentials,
		files:      []string{"auth/credentials.json", "auth/credentials.json.retiring", "auth/credentials.json.staged"},
		sealedFrom: 2,
		probe:      probeJSONSchemaVersion,
	},
	{
		// wsremote.BridgeDBName with its SQLite WAL sidecars; -shm holds no
		// marker of its own.
		store:      StoreBridge,
		files:      []string{"remote-bridge.sqlite", "remote-bridge.sqlite-wal", "remote-bridge.sqlite-shm"},
		sealedFrom: 2,
		probe:      probeSQLiteUserVersion,
	},
	{
		// wshttpauth.FileName and its staged generation. The store is sealed
		// from its first version, so any schema_version counts.
		store:      StoreHTTPAuth,
		files:      []string{"auth/http-auth.json", "auth/http-auth.json.staged"},
		sealedFrom: 1,
		probe:      probeJSONSchemaVersion,
	},
}

// ResetPaths returns, for the auth directory authDir, the keyring path
// followed by every file of every registered sealed store, as full paths.
// An offline reset moves exactly these files aside.
func ResetPaths(authDir string) []string {
	authDir = filepath.Clean(authDir)
	daemonDir := filepath.Dir(authDir)
	out := []string{filepath.Join(authDir, KeyringName)}
	for _, row := range sealedStores {
		out = append(out, row.paths(daemonDir)...)
	}
	return out
}

func (row sealedStore) paths(daemonDir string) []string {
	out := make([]string, len(row.files))
	for i, rel := range row.files {
		out[i] = filepath.Join(daemonDir, filepath.FromSlash(rel))
	}
	return out
}

// markerFinding is one file that is sealed or whose state cannot be told.
// reason is fixed text; it never quotes file content.
type markerFinding struct {
	store  Store
	path   string
	reason string
	err    error // I/O cause, if any
}

// sealedStoreError reports sibling stores that forbid minting a keyring. Its
// text names files and versions only, never their content.
type sealedStoreError struct {
	findings []markerFinding
}

func (e *sealedStoreError) Error() string {
	var b strings.Builder
	b.WriteString("wssecret: keyring missing while sealed stores exist: ")
	for i, f := range e.findings {
		if i > 0 {
			b.WriteString("; ")
		}
		b.WriteString(f.path)
		b.WriteString(" (")
		b.WriteString(f.reason)
		if f.err != nil && !errors.Is(f.err, errUnparseable) {
			b.WriteString(": ")
			b.WriteString(f.err.Error())
		}
		b.WriteString(")")
	}
	return b.String()
}

// Unwrap exposes the I/O causes so callers can test them with errors.Is.
func (e *sealedStoreError) Unwrap() []error {
	var out []error
	for _, f := range e.findings {
		if f.err != nil {
			out = append(out, f.err)
		}
	}
	return out
}

// stores lists the affected stores once each, in registry order.
func (e *sealedStoreError) stores() []Store {
	var out []Store
	for _, f := range e.findings {
		if len(out) == 0 || out[len(out)-1] != f.store {
			out = append(out, f.store)
		}
	}
	return out
}

// checkSealedStores probes every registered store under the auth directory
// authDir except exclude (the caller, which judges itself from its own
// authoritative state; the zero Store excludes none). It returns a
// *sealedStoreError naming each sealed or unreadable file, or nil. It reads
// only marker bytes and runs only when a keyring must be minted.
func checkSealedStores(authDir string, exclude Store) error {
	daemonDir := filepath.Dir(filepath.Clean(authDir))
	var findings []markerFinding
	for _, row := range sealedStores {
		if exclude != "" && row.store == exclude {
			continue
		}
		for _, f := range row.probe(row.paths(daemonDir), row.sealedFrom) {
			f.store = row.store
			findings = append(findings, f)
		}
	}
	if len(findings) == 0 {
		return nil
	}
	return &sealedStoreError{findings: findings}
}

func unreadableFinding(path string, err error) markerFinding {
	reason := "unreadable"
	if errors.Is(err, errUnparseable) {
		reason = strings.TrimPrefix(err.Error(), errUnparseable.Error()+": ") + "; treated as sealed"
	}
	return markerFinding{path: path, reason: reason, err: err}
}

func versionFinding(path, field string, version int64) markerFinding {
	return markerFinding{path: path, reason: fmt.Sprintf("%s %d", field, version)}
}

// probeJSONSchemaVersion peeks the top-level schema_version of each JSON
// generation. Missing or blank files and a missing member are unsealed.
func probeJSONSchemaVersion(paths []string, sealedFrom uint32) []markerFinding {
	var out []markerFinding
	for _, path := range paths {
		version, err := jsonSchemaVersion(path)
		switch {
		case err != nil:
			out = append(out, unreadableFinding(path, err))
		case version >= int64(sealedFrom):
			out = append(out, versionFinding(path, "schema_version", version))
		}
	}
	return out
}

// jsonSchemaVersion streams path's top-level object and returns its last
// schema_version member (0 when absent), skipping every other value token by
// token. Like the stores' own decoder it accepts only one object.
func jsonSchemaVersion(path string) (int64, error) {
	f, err := openRegular(path)
	if err != nil || f == nil {
		return 0, err
	}
	defer f.Close()
	return readJSONSchemaVersion(f)
}

func readJSONSchemaVersion(r io.Reader) (int64, error) {
	dec := json.NewDecoder(r)
	dec.UseNumber()
	tok, err := dec.Token()
	if errors.Is(err, io.EOF) {
		return 0, nil // blank file: no document yet
	}
	if err != nil || tok != json.Delim('{') {
		return 0, ioOrInvalid(err, "not a JSON object")
	}
	var version int64
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return 0, ioOrInvalid(err, "invalid JSON")
		}
		if key != "schema_version" {
			if err := skipJSONValue(dec); err != nil {
				return 0, err
			}
			continue
		}
		tok, err := dec.Token()
		if err != nil {
			return 0, ioOrInvalid(err, "invalid JSON")
		}
		num, ok := tok.(json.Number)
		if !ok {
			return 0, unparseable("schema_version is not an integer")
		}
		if version, err = num.Int64(); err != nil {
			return 0, unparseable("schema_version is not an integer")
		}
	}
	if _, err := dec.Token(); err != nil { // closing '}'
		return 0, ioOrInvalid(err, "invalid JSON")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return 0, ioOrInvalid(err, "trailing data after JSON object")
	}
	return version, nil
}

// skipJSONValue consumes one complete value without retaining it.
func skipJSONValue(dec *json.Decoder) error {
	depth := 0
	for {
		tok, err := dec.Token()
		if err != nil {
			return ioOrInvalid(err, "invalid JSON")
		}
		switch tok {
		case json.Delim('{'), json.Delim('['):
			depth++
		case json.Delim('}'), json.Delim(']'):
			depth--
		}
		if depth == 0 {
			return nil
		}
	}
}

// ioOrInvalid keeps a read failure as-is and maps every syntax failure to a
// fixed reason, because json errors can quote content.
func ioOrInvalid(err error, reason string) error {
	var syntax *json.SyntaxError
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.As(err, &syntax) {
		return err
	}
	return unparseable(reason)
}

// probeSQLiteUserVersion judges a SQLite store from paths[0] (main file) and
// paths[1] (its -wal). A committed page-1 frame in the WAL supersedes the main
// header, since a WAL-mode commit can sit there until checkpoint.
func probeSQLiteUserVersion(paths []string, sealedFrom uint32) []markerFinding {
	mainPath, walPath := paths[0], paths[1]
	var out []markerFinding
	mainVersion, _, err := mainUserVersion(mainPath)
	if err != nil {
		out = append(out, unreadableFinding(mainPath, err))
	}
	walVersion, found, err := walUserVersion(walPath)
	switch {
	case err != nil:
		out = append(out, unreadableFinding(walPath, err))
	case found:
		if walVersion >= sealedFrom {
			out = append(out, versionFinding(walPath, "user_version", int64(walVersion)))
		}
	case len(out) == 0 && mainVersion >= sealedFrom:
		out = append(out, versionFinding(mainPath, "user_version", int64(mainVersion)))
	}
	return out
}

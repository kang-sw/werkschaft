package wscred

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/kang-sw/devenv/internal/wssecret"
)

// The sealed credential file (schema_version 2) is one whole-document
// envelope under the keyring in the file's own directory:
//
//	{"schema_version": 2, "envelope": {"alg": "A256GCM", "key_id": "...", "nonce": "...", "ciphertext": "..."}}
//
// The plaintext is exactly the schema_version 1 document (providers and every
// other member), so mergeEntry, unknown-member preservation, and the staged
// replacement are unchanged; only the bytes on disk differ. Members beside
// the envelope in a v2 file are folded into the sealed document on read and
// rewritten under the seal; a newer file's are kept as they are (never
// rewritten).
const (
	// legacySchemaVersion is the plaintext document, and the version of a
	// file that names none. The sealed plaintext carries it too.
	legacySchemaVersion = 1
	// envelopeMember is the sealed document's member in a v2 file.
	envelopeMember = "envelope"
	// envelopeAAD binds the envelope to this file and format.
	envelopeAAD = "werkschaft/credentials.json/v2"
)

// openKeyring resolves the keyring for an auth directory: wssecret.Open, so
// every Store in a process shares one handle. Tests replace it with an
// injected protector so they never read host identity.
var openKeyring = wssecret.Open

// keyringLocked returns the store's keyring handle, resolving it once per
// Store; later calls answer from memory. An absent keyring still yields its
// handle, which re-checks the file only when a seal or an open needs it.
func (s *Store) keyringLocked() (*wssecret.Keyring, error) {
	if !s.keyringResolved {
		s.keyringResolved = true
		s.keyring, s.keyringErr = openKeyring(filepath.Dir(s.path))
	}
	if s.keyring == nil {
		if s.keyringErr == nil {
			s.keyringErr = errors.New("wscred: no keyring handle")
		}
		return nil, s.keyringErr
	}
	return s.keyring, nil
}

// protectionWarningLocked is the keyring's reduced-protection warning, or ""
// (including while no keyring exists). It never touches disk after the
// store's first keyring resolution.
func (s *Store) protectionWarningLocked() string {
	k, err := s.keyringLocked()
	if err != nil {
		return ""
	}
	return k.Warning()
}

func (s *Store) recoveryError(err error) error {
	return wssecret.RecoveryError("the credential file "+s.path, err)
}

// decodeFileLocked parses the file's bytes: a legacy document as it is, a
// sealed one by opening its envelope. A v2 file must be sealed; a newer
// version is read for what this version understands. Errors never quote the
// content.
func (s *Store) decodeFileLocked(raw []byte) (document, error) {
	outer, err := decodeDocument(raw)
	if err != nil {
		return document{}, s.invalidFileError()
	}
	envRaw, sealed := outer.extra[envelopeMember]
	if outer.version < schemaVersion {
		// A structured envelope under a reduced schema tag is sealed data
		// with a damaged tag: reading it as legacy would overwrite it. An
		// unrelated legacy "envelope" member stays an ordinary extra.
		if sealed && looksSealed(envRaw) {
			return document{}, s.malformedError("has a sealed envelope under schema_version " + fmt.Sprint(outer.version))
		}
		return outer, nil
	}
	if !sealed {
		if outer.version == schemaVersion {
			return document{}, s.malformedError(fmt.Sprintf("has schema_version %d but no sealed envelope", outer.version))
		}
		return outer, nil
	}
	if len(outer.providers) > 0 {
		return document{}, s.malformedError("holds unsealed providers beside its envelope")
	}
	plain, err := s.openEnvelopeLocked(envRaw)
	if err != nil {
		if outer.version > schemaVersion {
			return document{}, fmt.Errorf("the credential file %s was written by a newer ws version (schema %d) whose sealed content this version cannot open; update ws: %w", s.path, outer.version, err)
		}
		return document{}, err
	}
	doc, err := decodeDocument(plain)
	clear(plain)
	if err != nil {
		return document{}, s.malformedError("opened, but its sealed document is not of the expected shape")
	}
	doc.version = outer.version
	delete(outer.extra, envelopeMember)
	if outer.version > schemaVersion {
		// Read-only: a newer file is never rewritten, so its siblings stay.
		doc.outer = outer.extra
		return doc, nil
	}
	// A v2 file keeps nothing unsealed. A member beside the envelope is
	// ambiguous legacy content (possibly a secret); it moves under the
	// seal on the next write, unless it conflicts with a sealed member.
	for name, value := range outer.extra {
		if _, dup := doc.extra[name]; dup {
			return document{}, s.malformedError("holds a member beside its envelope that conflicts with the sealed document")
		}
		doc.extra[name] = value
	}
	return doc, nil
}

// looksSealed reports whether raw is a structured envelope.
func looksSealed(raw json.RawMessage) bool {
	var env wssecret.Envelope
	return json.Unmarshal(raw, &env) == nil && env.Alg != "" && len(env.Ciphertext) > 0
}

// malformedError is an unopenable-file failure with the reset guidance. It
// never quotes content.
func (s *Store) malformedError(what string) error {
	return s.recoveryError(fmt.Errorf("the credential file %s %s; it is left untouched: %w", s.path, what, wssecret.ErrAuthFailed))
}

func (s *Store) invalidFileError() error {
	return fmt.Errorf("the credential file %s is not valid JSON of the expected shape; fix or remove it", s.path)
}

func (s *Store) openEnvelopeLocked(raw json.RawMessage) ([]byte, error) {
	var env wssecret.Envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, s.malformedError("has a malformed envelope")
	}
	k, err := s.keyringLocked()
	if err != nil {
		return nil, s.recoveryError(err)
	}
	sealer, err := k.Sealer(wssecret.PurposeCredentials)
	if err != nil {
		return nil, s.recoveryError(err)
	}
	plain, err := sealer.OpenEnvelope(env, []byte(envelopeAAD))
	if err != nil {
		return nil, s.recoveryError(err)
	}
	return plain, nil
}

// sealLocked returns next's sealed v2 file bytes. It may mint the keyring
// (the caller is the store's owner and has judged its own file: legacy or
// absent), and fails without writing when the keyring cannot be read or
// minting is refused.
func (s *Store) sealLocked(next document) ([]byte, error) {
	k, err := s.keyringLocked()
	if err == nil {
		err = k.EnsureFor(wssecret.StoreCredentials)
	}
	var sealer *wssecret.Sealer
	if err == nil {
		sealer, err = k.Sealer(wssecret.PurposeCredentials)
	}
	if err != nil {
		return nil, fmt.Errorf("seal the credential file: %w", s.recoveryError(err))
	}
	inner := next
	inner.version = legacySchemaVersion
	plain, err := inner.encode()
	if err != nil {
		return nil, err
	}
	env, err := sealer.SealEnvelope(plain, []byte(envelopeAAD))
	clear(plain)
	if err != nil {
		return nil, fmt.Errorf("seal the credential file: %w", err)
	}
	top := make(map[string]any, len(next.outer)+2)
	for k, v := range next.outer {
		top[k] = v
	}
	top["schema_version"] = schemaVersion
	top[envelopeMember] = env
	raw, err := json.MarshalIndent(top, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(raw, '\n'), nil
}

// holdsMembers reports whether a legacy document has anything to seal.
func (d document) holdsMembers() bool { return len(d.providers) > 0 || len(d.extra) > 0 }

// SealLegacy rewrites a plaintext (schema_version 1) credential file as the
// sealed v2 file, once, minting the keyring if none exists and no sibling
// store is sealed. Only the file's owner calls it: the daemon once after
// NewStore and MigrateLegacy, or an offline path holding the daemon lock. A
// missing, empty, already sealed, or newer file is left as it is. When
// sealing is impossible the plaintext file stays untouched and readable, and
// the error carries the recovery guidance. It never changes key material, so
// it bumps no generation counter.
func (s *Store) SealLegacy() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrStoreClosed
	}
	if err := s.recoverLocked(); err != nil {
		return err
	}
	if err := s.loadLocked(true); err != nil {
		return err
	}
	return s.sealLegacyLocked()
}

func (s *Store) sealLegacyLocked() error {
	if s.doc.version >= schemaVersion || !s.doc.holdsMembers() {
		return nil
	}
	return s.writeLocked(s.doc.clone())
}

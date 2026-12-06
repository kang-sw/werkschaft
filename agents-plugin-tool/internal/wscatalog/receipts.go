package wscatalog

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsstate"
)

const (
	receiptSchemaVersion = 1
	receiptMaxJSONDepth  = 256
	receiptMaxIDLen      = 128
	receiptMaxRepoLen    = 4096
)

// ErrReceiptNewerSchema reports that trust-receipts.json declares a schema
// version newer than this binary supports.
var ErrReceiptNewerSchema = errors.New("trust-receipts.json uses a newer schema version")

// ReceiptKey identifies one trust-receipt subject across kind, scope, entry ID,
// and repository identity (required for repo scope).
type ReceiptKey struct {
	Kind       Kind
	Scope      string
	ID         string
	Repository string
}

// ReceiptStore manages user-owned trust receipts in trust-receipts.json
// (Storage Type 5: lazy memory-first reads, reload-before-write atomic
// updates, unknown-field preservation, and fail-closed newer-schema refusal).
type ReceiptStore struct {
	path string
	now  func() time.Time

	mu     sync.RWMutex
	loaded bool
	doc    *receiptDoc
}

type receiptHashEntry struct {
	grantedAt string
	fields    map[string]json.RawMessage
}

type receiptRecord struct {
	key    ReceiptKey
	fields map[string]json.RawMessage
	hashes map[string]receiptHashEntry
}

type receiptDoc struct {
	top     map[string]json.RawMessage
	records map[ReceiptKey]*receiptRecord
	unknown []json.RawMessage
}

// NewReceiptStore returns a lazy memory-first trust receipt store backed by path.
func NewReceiptStore(path string) *ReceiptStore {
	return &ReceiptStore{
		path: path,
		now:  time.Now,
	}
}

// Has reports whether hash is explicitly consented for key.
func (s *ReceiptStore) Has(key ReceiptKey, hash string) (bool, error) {
	if s == nil || strings.TrimSpace(s.path) == "" {
		return false, errors.New("receipt store path is required")
	}
	if err := validateReceiptKey(key); err != nil {
		return false, err
	}
	if !isLowerHexSHA256(hash) {
		return false, errors.New("receipt hash must be 64 lowercase hex characters")
	}

	s.mu.RLock()
	if s.loaded {
		ok := s.doc.has(key, hash)
		s.mu.RUnlock()
		return ok, nil
	}
	s.mu.RUnlock()

	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.loaded {
		doc, _, err := s.readFromDisk()
		if err != nil {
			return false, err
		}
		s.doc = doc
		s.loaded = true
	}
	return s.doc.has(key, hash), nil
}

// Grant records explicit consent for (key, hash), reloading on-disk state first
// and skipping disk writes when hash is already consented.
func (s *ReceiptStore) Grant(key ReceiptKey, hash string) error {
	if s == nil || strings.TrimSpace(s.path) == "" {
		return errors.New("receipt store path is required")
	}
	if err := validateReceiptKey(key); err != nil {
		return err
	}
	if !isLowerHexSHA256(hash) {
		return errors.New("receipt hash must be 64 lowercase hex characters")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	doc, _, err := s.readFromDisk()
	if err != nil {
		return err
	}
	if doc.has(key, hash) {
		s.doc = doc
		s.loaded = true
		return nil
	}

	rec := doc.records[key]
	if rec == nil {
		rec = &receiptRecord{
			key:    key,
			fields: map[string]json.RawMessage{},
			hashes: map[string]receiptHashEntry{},
		}
		doc.records[key] = rec
	}
	rec.hashes[hash] = receiptHashEntry{
		grantedAt: s.now().UTC().Format(time.RFC3339Nano),
		fields:    map[string]json.RawMessage{},
	}

	if err := s.writeToDisk(doc); err != nil {
		return err
	}
	s.doc = doc
	s.loaded = true
	return nil
}

// Revoke removes hash consent for key (or all hashes for key when hash is ""),
// reloading on-disk state first and skipping disk writes when nothing changes.
func (s *ReceiptStore) Revoke(key ReceiptKey, hash string) error {
	if s == nil || strings.TrimSpace(s.path) == "" {
		return errors.New("receipt store path is required")
	}
	if err := validateReceiptKey(key); err != nil {
		return err
	}
	if hash != "" && !isLowerHexSHA256(hash) {
		return errors.New("receipt hash must be empty or 64 lowercase hex characters")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	doc, exists, err := s.readFromDisk()
	if err != nil {
		return err
	}
	if !exists {
		s.doc = doc
		s.loaded = true
		return nil
	}

	rec := doc.records[key]
	if rec == nil {
		s.doc = doc
		s.loaded = true
		return nil
	}
	if hash == "" {
		delete(doc.records, key)
	} else {
		if _, ok := rec.hashes[hash]; !ok {
			s.doc = doc
			s.loaded = true
			return nil
		}
		delete(rec.hashes, hash)
		if len(rec.hashes) == 0 {
			delete(doc.records, key)
		}
	}

	if err := s.writeToDisk(doc); err != nil {
		return err
	}
	s.doc = doc
	s.loaded = true
	return nil
}

func (d *receiptDoc) has(key ReceiptKey, hash string) bool {
	if d == nil {
		return false
	}
	rec := d.records[key]
	if rec == nil {
		return false
	}
	_, ok := rec.hashes[hash]
	return ok
}

func (s *ReceiptStore) readFromDisk() (*receiptDoc, bool, error) {
	raw, err := wsstate.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return newEmptyReceiptDoc(), false, nil
		}
		return nil, false, err
	}
	doc, err := parseReceiptDoc(raw)
	if err != nil {
		return nil, true, err
	}
	return doc, true, nil
}

func (s *ReceiptStore) writeToDisk(doc *receiptDoc) error {
	raw, err := encodeReceiptDoc(doc)
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := wsstate.CreateTemp(dir, ".trust-receipts-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := f.Name()
	defer os.Remove(tmpPath)
	if _, err := f.Write(append(raw, '\n')); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return wsstate.AtomicReplaceFile(tmpPath, s.path)
}

func newEmptyReceiptDoc() *receiptDoc {
	return &receiptDoc{
		top:     map[string]json.RawMessage{},
		records: map[ReceiptKey]*receiptRecord{},
	}
}

func parseReceiptDoc(raw []byte) (*receiptDoc, error) {
	if !utf8.Valid(raw) {
		return nil, errors.New("trust-receipts.json must be valid UTF-8")
	}
	top, err := decodeJSONObject(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid trust-receipts.json: %w", err)
	}
	verRaw, ok := top["schema_version"]
	if !ok {
		return nil, errors.New("invalid trust-receipts.json: missing schema_version")
	}
	var version int
	if isJSONNull(verRaw) || json.Unmarshal(verRaw, &version) != nil {
		return nil, errors.New("invalid trust-receipts.json: invalid schema_version")
	}
	if version > receiptSchemaVersion {
		return nil, fmt.Errorf("%w: got %d, supported %d", ErrReceiptNewerSchema, version, receiptSchemaVersion)
	}
	if version != receiptSchemaVersion {
		return nil, fmt.Errorf("invalid trust-receipts.json: unsupported schema_version %d", version)
	}

	doc := &receiptDoc{
		top:     top,
		records: map[ReceiptKey]*receiptRecord{},
	}
	recsRaw, hasRecs := top["receipts"]
	if !hasRecs {
		return doc, nil
	}
	if isJSONNull(recsRaw) {
		return nil, errors.New("invalid trust-receipts.json: receipts must be an array")
	}
	var rawRecords []json.RawMessage
	if json.Unmarshal(recsRaw, &rawRecords) != nil {
		return nil, errors.New("invalid trust-receipts.json: receipts must be an array")
	}
	for i, item := range rawRecords {
		fields, err := decodeJSONObject(item)
		if err != nil {
			return nil, fmt.Errorf("invalid trust-receipts.json: receipts[%d]: %w", i, err)
		}
		var kindStr string
		kindRaw, hasKind := fields["kind"]
		if !hasKind || isJSONNull(kindRaw) || json.Unmarshal(kindRaw, &kindStr) != nil || kindStr == "" {
			return nil, fmt.Errorf("invalid trust-receipts.json: receipts[%d]: invalid kind", i)
		}
		if !isKnownKind(kindStr) {
			// Preserve records from additive kinds written by newer patch versions.
			doc.unknown = append(doc.unknown, append(json.RawMessage(nil), item...))
			continue
		}
		rec, err := parseReceiptRecord(Kind(kindStr), fields)
		if err != nil {
			return nil, fmt.Errorf("invalid trust-receipts.json: receipts[%d]: %w", i, err)
		}
		if _, dup := doc.records[rec.key]; dup {
			return nil, fmt.Errorf("invalid trust-receipts.json: duplicate receipt key for %q/%q/%q", rec.key.Kind, rec.key.Scope, rec.key.ID)
		}
		doc.records[rec.key] = rec
	}
	return doc, nil
}

func parseReceiptRecord(kind Kind, fields map[string]json.RawMessage) (*receiptRecord, error) {
	var scope, id, repo string
	if err := decodeRequiredString(fields, "scope", &scope); err != nil {
		return nil, err
	}
	if err := decodeRequiredString(fields, "id", &id); err != nil {
		return nil, err
	}
	if repoRaw, ok := fields["repository"]; ok {
		if isJSONNull(repoRaw) || json.Unmarshal(repoRaw, &repo) != nil {
			return nil, errors.New("invalid repository")
		}
	}
	key := ReceiptKey{
		Kind:       kind,
		Scope:      scope,
		ID:         id,
		Repository: repo,
	}
	if err := validateReceiptKey(key); err != nil {
		return nil, err
	}
	hashesRaw, ok := fields["hashes"]
	if !ok {
		return nil, errors.New("missing hashes")
	}
	hashMap, err := decodeJSONObject(hashesRaw)
	if err != nil {
		return nil, fmt.Errorf("hashes: %w", err)
	}
	parsedHashes := make(map[string]receiptHashEntry, len(hashMap))
	for h, entryRaw := range hashMap {
		if !isLowerHexSHA256(h) {
			return nil, fmt.Errorf("invalid receipt hash key %q", h)
		}
		entryFields, err := decodeJSONObject(entryRaw)
		if err != nil {
			return nil, fmt.Errorf("hashes[%s]: %w", h, err)
		}
		var grantedAt string
		if err := decodeRequiredString(entryFields, "granted_at", &grantedAt); err != nil {
			return nil, fmt.Errorf("hashes[%s]: %w", h, err)
		}
		if !isSafeSingleLineText(grantedAt, 128) {
			return nil, fmt.Errorf("hashes[%s]: invalid granted_at", h)
		}
		parsedHashes[h] = receiptHashEntry{
			grantedAt: grantedAt,
			fields:    entryFields,
		}
	}
	return &receiptRecord{
		key:    key,
		fields: fields,
		hashes: parsedHashes,
	}, nil
}

func encodeReceiptDoc(doc *receiptDoc) ([]byte, error) {
	top := make(map[string]json.RawMessage, len(doc.top)+2)
	for k, v := range doc.top {
		top[k] = v
	}
	top["schema_version"] = json.RawMessage(strconv.Itoa(receiptSchemaVersion))

	keys := make([]ReceiptKey, 0, len(doc.records))
	for k := range doc.records {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.Scope != b.Scope {
			return a.Scope < b.Scope
		}
		if a.ID != b.ID {
			return a.ID < b.ID
		}
		return a.Repository < b.Repository
	})

	encodedRecords := make([]json.RawMessage, 0, len(keys)+len(doc.unknown))
	for _, k := range keys {
		rec := doc.records[k]
		rawRec, err := encodeReceiptRecord(rec)
		if err != nil {
			return nil, err
		}
		encodedRecords = append(encodedRecords, rawRec)
	}
	encodedRecords = append(encodedRecords, doc.unknown...)

	recsJSON, err := json.Marshal(encodedRecords)
	if err != nil {
		return nil, err
	}
	top["receipts"] = recsJSON
	return json.MarshalIndent(top, "", "  ")
}

func encodeReceiptRecord(rec *receiptRecord) (json.RawMessage, error) {
	fields := make(map[string]json.RawMessage, len(rec.fields)+5)
	for k, v := range rec.fields {
		fields[k] = v
	}
	var err error
	if fields["kind"], err = json.Marshal(string(rec.key.Kind)); err != nil {
		return nil, err
	}
	if fields["scope"], err = json.Marshal(rec.key.Scope); err != nil {
		return nil, err
	}
	if fields["id"], err = json.Marshal(rec.key.ID); err != nil {
		return nil, err
	}
	if rec.key.Repository != "" {
		if fields["repository"], err = json.Marshal(rec.key.Repository); err != nil {
			return nil, err
		}
	} else {
		delete(fields, "repository")
	}

	hashesOut := make(map[string]json.RawMessage, len(rec.hashes))
	for h, entry := range rec.hashes {
		hFields := make(map[string]json.RawMessage, len(entry.fields)+1)
		for k, v := range entry.fields {
			hFields[k] = v
		}
		if hFields["granted_at"], err = json.Marshal(entry.grantedAt); err != nil {
			return nil, err
		}
		rawEntry, err := json.Marshal(hFields)
		if err != nil {
			return nil, err
		}
		hashesOut[h] = rawEntry
	}
	if fields["hashes"], err = json.Marshal(hashesOut); err != nil {
		return nil, err
	}
	return json.Marshal(fields)
}

func decodeJSONObject(raw []byte) (map[string]json.RawMessage, error) {
	if isJSONNull(raw) {
		return nil, errors.New("expected a JSON object")
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return nil, errors.New("expected a JSON object")
	}
	return obj, nil
}

func decodeRequiredString(fields map[string]json.RawMessage, name string, out *string) error {
	raw, ok := fields[name]
	if !ok || isJSONNull(raw) || json.Unmarshal(raw, out) != nil {
		return fmt.Errorf("invalid %s", name)
	}
	return nil
}

func isJSONNull(raw []byte) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

func isKnownKind(k string) bool {
	switch k {
	case "skills", "agents", "mcp", "avatars", "shaders", "extensions":
		return true
	default:
		return false
	}
}

func validateReceiptKey(key ReceiptKey) error {
	if !isKnownKind(string(key.Kind)) {
		return fmt.Errorf("invalid receipt kind %q", key.Kind)
	}
	if !isValidScope(key.Scope) {
		return fmt.Errorf("invalid receipt scope %q", key.Scope)
	}
	if !isValidEntryID(key.ID) {
		return fmt.Errorf("invalid receipt id %q", key.ID)
	}
	if key.Scope == "repo" {
		if !isValidRepository(key.Repository) {
			return fmt.Errorf("repo scope requires a valid repository identity, got %q", key.Repository)
		}
	} else if key.Repository != "" && !isValidRepository(key.Repository) {
		return fmt.Errorf("invalid receipt repository %q", key.Repository)
	}
	return nil
}

func isValidScope(scope string) bool {
	switch scope {
	case "user", "repo", "legacy", "bundled":
		return true
	default:
		return false
	}
}

func isValidEntryID(id string) bool {
	if len(id) == 0 || len(id) > receiptMaxIDLen || strings.Contains(id, "..") {
		return false
	}
	for i := 0; i < len(id); i++ {
		b := id[i]
		isAlpha := (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
		isDigit := b >= '0' && b <= '9'
		if i == 0 {
			if !isAlpha && !isDigit && b != '_' {
				return false
			}
			continue
		}
		if !isAlpha && !isDigit && b != '.' && b != '_' && b != '-' {
			return false
		}
	}
	return true
}

func isValidRepository(repo string) bool {
	if !isSafeSingleLineText(repo, receiptMaxRepoLen) {
		return false
	}
	if repo == "." || repo == ".." {
		return false
	}
	return true
}

func isSafeSingleLineText(s string, maxBytes int) bool {
	if s == "" || len(s) > maxBytes || !utf8.ValidString(s) {
		return false
	}
	if strings.TrimSpace(s) != s {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func isLowerHexSHA256(h string) bool {
	if len(h) != 64 {
		return false
	}
	for i := 0; i < len(h); i++ {
		b := h[i]
		if !((b >= '0' && b <= '9') || (b >= 'a' && b <= 'f')) {
			return false
		}
	}
	return true
}

// CanonicalHash computes the lowercase hex SHA-256 of a canonical normalized
// JSON object declaration. It rejects duplicate JSON keys, trailing content,
// invalid UTF-8, and non-object roots, and normalizes numbers without float64
// rounding.
func CanonicalHash(raw []byte) (string, error) {
	if !utf8.Valid(raw) {
		return "", errors.New("declaration must be valid UTF-8")
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return "", errors.New("declaration JSON is empty")
	}

	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()

	tok, err := dec.Token()
	if err != nil {
		return "", fmt.Errorf("invalid declaration JSON: %w", err)
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		return "", errors.New("declaration must be a JSON object")
	}

	var canonical bytes.Buffer
	if err := writeCanonicalObject(dec, &canonical, 1); err != nil {
		return "", err
	}
	if extra, err := dec.Token(); err != io.EOF {
		if err != nil {
			return "", fmt.Errorf("invalid trailing declaration JSON: %w", err)
		}
		return "", fmt.Errorf("declaration JSON has trailing token %v", extra)
	}

	sum := sha256.Sum256(canonical.Bytes())
	return hex.EncodeToString(sum[:]), nil
}

type canonicalKV struct {
	key string
	val []byte
}

func writeCanonicalObject(dec *json.Decoder, out *bytes.Buffer, depth int) error {
	if depth > receiptMaxJSONDepth {
		return errors.New("declaration JSON exceeds maximum nesting depth")
	}
	seen := make(map[string]struct{})
	var entries []canonicalKV

	for dec.More() {
		ktok, err := dec.Token()
		if err != nil {
			return fmt.Errorf("invalid declaration JSON key: %w", err)
		}
		key, ok := ktok.(string)
		if !ok {
			return errors.New("invalid declaration JSON: expected string key")
		}
		if _, dup := seen[key]; dup {
			return fmt.Errorf("duplicate JSON key %q", key)
		}
		seen[key] = struct{}{}

		var vbuf bytes.Buffer
		if err := writeCanonicalNextValue(dec, &vbuf, depth+1); err != nil {
			return err
		}
		entries = append(entries, canonicalKV{key: key, val: vbuf.Bytes()})
	}

	endTok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("invalid declaration JSON object end: %w", err)
	}
	if delim, ok := endTok.(json.Delim); !ok || delim != '}' {
		return errors.New("invalid declaration JSON: expected closing '}'")
	}

	sort.Slice(entries, func(i, j int) bool {
		return entries[i].key < entries[j].key
	})

	out.WriteByte('{')
	for i, entry := range entries {
		if i > 0 {
			out.WriteByte(',')
		}
		if err := writeCanonicalString(out, entry.key); err != nil {
			return err
		}
		out.WriteByte(':')
		out.Write(entry.val)
	}
	out.WriteByte('}')
	return nil
}

func writeCanonicalArray(dec *json.Decoder, out *bytes.Buffer, depth int) error {
	if depth > receiptMaxJSONDepth {
		return errors.New("declaration JSON exceeds maximum nesting depth")
	}
	out.WriteByte('[')
	first := true
	for dec.More() {
		if !first {
			out.WriteByte(',')
		}
		first = false
		if err := writeCanonicalNextValue(dec, out, depth+1); err != nil {
			return err
		}
	}
	endTok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("invalid declaration JSON array end: %w", err)
	}
	if delim, ok := endTok.(json.Delim); !ok || delim != ']' {
		return errors.New("invalid declaration JSON: expected closing ']'")
	}
	out.WriteByte(']')
	return nil
}

func writeCanonicalNextValue(dec *json.Decoder, out *bytes.Buffer, depth int) error {
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("invalid declaration JSON value: %w", err)
	}
	switch v := tok.(type) {
	case json.Delim:
		switch v {
		case '{':
			return writeCanonicalObject(dec, out, depth)
		case '[':
			return writeCanonicalArray(dec, out, depth)
		default:
			return fmt.Errorf("unexpected JSON delimiter %q", v)
		}
	case string:
		return writeCanonicalString(out, v)
	case json.Number:
		num, err := canonicalNumber(string(v))
		if err != nil {
			return err
		}
		out.WriteString(num)
		return nil
	case bool:
		if v {
			out.WriteString("true")
		} else {
			out.WriteString("false")
		}
		return nil
	case nil:
		out.WriteString("null")
		return nil
	default:
		return fmt.Errorf("unsupported JSON token %T", tok)
	}
}

func writeCanonicalString(out *bytes.Buffer, s string) error {
	var tmp bytes.Buffer
	enc := json.NewEncoder(&tmp)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return err
	}
	b := tmp.Bytes()
	if len(b) > 0 && b[len(b)-1] == '\n' {
		b = b[:len(b)-1]
	}
	out.Write(b)
	return nil
}

// canonicalNumber normalizes a valid JSON number token into an exact canonical
// decimal string without float64 rounding or unbounded exponent expansion.
func canonicalNumber(raw string) (string, error) {
	if raw == "" {
		return "", errors.New("empty JSON number")
	}
	s := raw
	neg := false
	if s[0] == '-' {
		neg = true
		s = s[1:]
	}
	if s == "" {
		return "", fmt.Errorf("invalid JSON number %q", raw)
	}

	mantissaPart := s
	expStr := ""
	if idx := strings.IndexAny(s, "eE"); idx >= 0 {
		mantissaPart = s[:idx]
		expStr = s[idx+1:]
		if expStr == "" {
			return "", fmt.Errorf("invalid JSON number %q", raw)
		}
	}

	intPart := mantissaPart
	fracPart := ""
	if dot := strings.IndexByte(mantissaPart, '.'); dot >= 0 {
		intPart = mantissaPart[:dot]
		fracPart = mantissaPart[dot+1:]
		if fracPart == "" {
			return "", fmt.Errorf("invalid JSON number %q", raw)
		}
	}
	if intPart == "" {
		return "", fmt.Errorf("invalid JSON number %q", raw)
	}

	digits := make([]byte, 0, len(intPart)+len(fracPart))
	for i := 0; i < len(intPart); i++ {
		if intPart[i] < '0' || intPart[i] > '9' {
			return "", fmt.Errorf("invalid JSON number %q", raw)
		}
		digits = append(digits, intPart[i])
	}
	for i := 0; i < len(fracPart); i++ {
		if fracPart[i] < '0' || fracPart[i] > '9' {
			return "", fmt.Errorf("invalid JSON number %q", raw)
		}
		digits = append(digits, fracPart[i])
	}

	exp10 := new(big.Int)
	if expStr != "" {
		if _, ok := exp10.SetString(expStr, 10); !ok {
			return "", fmt.Errorf("invalid JSON number exponent %q", raw)
		}
	}
	exp10.Sub(exp10, big.NewInt(int64(len(fracPart))))

	// Strip leading zeroes.
	lead := 0
	for lead < len(digits) && digits[lead] == '0' {
		lead++
	}
	digits = digits[lead:]
	if len(digits) == 0 {
		return "0", nil
	}

	// Strip trailing zeroes and compensate in exp10.
	trail := 0
	for len(digits) > 0 && digits[len(digits)-1] == '0' {
		digits = digits[:len(digits)-1]
		trail++
	}
	if trail > 0 {
		exp10.Add(exp10, big.NewInt(int64(trail)))
	}

	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}

	zero := big.NewInt(0)
	if exp10.Cmp(zero) >= 0 && exp10.IsInt64() {
		e := exp10.Int64()
		if e <= 20 && int64(len(digits))+e <= 32 {
			b.Write(digits)
			for i := int64(0); i < e; i++ {
				b.WriteByte('0')
			}
			return b.String(), nil
		}
	}

	if exp10.Cmp(zero) < 0 && exp10.IsInt64() {
		e := exp10.Int64()
		split := int64(len(digits)) + e
		if split > 0 {
			b.Write(digits[:split])
			b.WriteByte('.')
			b.Write(digits[split:])
			return b.String(), nil
		}
		leadingZeros := -split
		if leadingZeros <= 6 {
			b.WriteString("0.")
			for i := int64(0); i < leadingZeros; i++ {
				b.WriteByte('0')
			}
			b.Write(digits)
			return b.String(), nil
		}
	}

	// Normalized scientific notation: d(.ddd)?e<sciExp>.
	sciExp := new(big.Int).Add(exp10, big.NewInt(int64(len(digits)-1)))
	b.WriteByte(digits[0])
	if len(digits) > 1 {
		b.WriteByte('.')
		b.Write(digits[1:])
	}
	b.WriteByte('e')
	b.WriteString(sciExp.String())
	return b.String(), nil
}

package wsconfigservice

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

const (
	transferFormat      = "ws-settings-bundle/v1"
	transferMaxMembers  = 32
	transferMaxExpanded = 2 << 20
)

var errTransferBundle = errors.New("invalid settings transfer bundle")

// TransferRecordID identifies a stored leaf independently of its value.
func TransferRecordID(r TransferRecord) string {
	keys := make([]string, 0, len(r.Selectors))
	for key := range r.Selectors {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	identity := []string{string(r.Scope), r.Key}
	for _, key := range keys {
		identity = append(identity, key, r.Selectors[key])
	}
	raw, _ := json.Marshal(identity)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// EncodeTransferBundle builds an in-memory interchange ZIP; it never touches
// config persistence or creates bundle temporary files.
func EncodeTransferBundle(bundle TransferBundle) ([]byte, error) {
	groups := map[wsconfig.Scope][]TransferRecord{}
	seen := map[string]bool{}
	minimumSize := 0
	for _, record := range bundle.Records {
		minimumSize += len(record.Key) + len(record.ID) + len(record.Value)
		for key, value := range record.Selectors {
			minimumSize += len(key) + len(value)
		}
		if minimumSize > transferMaxExpanded {
			return nil, errTransferBundle
		}
		if err := validateTransferRecord(&record, seen); err != nil {
			return nil, err
		}
		groups[record.Scope] = append(groups[record.Scope], record)
	}
	scopes := []wsconfig.Scope{}
	for _, scope := range []wsconfig.Scope{wsconfig.ScopeGlobal, wsconfig.ScopeProject} {
		if len(groups[scope]) != 0 {
			scopes = append(scopes, scope)
		}
	}
	manifest, _ := json.Marshal(struct {
		Format string           `json:"format"`
		Scopes []wsconfig.Scope `json:"scopes"`
	}{transferFormat, scopes})
	members := [][]byte{manifest}
	names := []string{"manifest.json"}
	total := len(manifest)
	for _, scope := range scopes {
		raw := []byte{'['}
		for i, record := range groups[scope] {
			if i != 0 {
				raw = append(raw, ',')
			}
			// json.Marshal compacts RawMessage values. Append the validated value
			// separately to retain number/string encodings and object whitespace.
			header, err := json.Marshal(struct {
				ID        string            `json:"id"`
				Scope     wsconfig.Scope    `json:"scope"`
				Key       string            `json:"key"`
				Selectors map[string]string `json:"selectors,omitempty"`
			}{record.ID, record.Scope, record.Key, record.Selectors})
			if err != nil {
				return nil, errTransferBundle
			}
			if total+len(raw)+len(header)+len(record.Value)+10 > transferMaxExpanded {
				return nil, errTransferBundle
			}
			raw = append(raw, header[:len(header)-1]...)
			raw = append(raw, `,"value":`...)
			raw = append(raw, record.Value...)
			raw = append(raw, '}')
		}
		raw = append(raw, ']')
		total += len(raw)
		members = append(members, raw)
		names = append(names, "records/"+string(scope)+".json")
	}
	diagnostics := bundle.Diagnostics
	if diagnostics == nil {
		diagnostics = []TransferDiagnostic{}
	}
	diagnosticMinimum := total
	for _, diagnostic := range diagnostics {
		if !validTransferDiagnostic(diagnostic) {
			return nil, errTransferBundle
		}
		diagnosticMinimum += len(diagnostic.Code) + len(diagnostic.Key) + len(diagnostic.Scope)
		if diagnosticMinimum > transferMaxExpanded {
			return nil, errTransferBundle
		}
	}
	raw, err := json.Marshal(diagnostics)
	if err != nil || total+len(raw) > transferMaxExpanded {
		return nil, errTransferBundle
	}
	members = append(members, raw)
	names = append(names, "diagnostics.json")
	var out bytes.Buffer
	writer := zip.NewWriter(&out)
	for i, name := range names {
		member, err := writer.Create(name)
		if err != nil {
			return nil, errTransferBundle
		}
		if _, err := member.Write(members[i]); err != nil {
			return nil, errTransferBundle
		}
	}
	if err := writer.Close(); err != nil {
		return nil, errTransferBundle
	}
	return out.Bytes(), nil
}

// DecodeTransferBundle accepts only the v1 member inventory. All expansion is
// bounded by bytes actually read, including when archive headers lie.
func DecodeTransferBundle(data []byte) (TransferBundle, error) {
	fail := func() (TransferBundle, error) { return TransferBundle{}, errTransferBundle }
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(reader.File) > transferMaxMembers {
		return fail()
	}
	members := map[string][]byte{}
	remaining := int64(transferMaxExpanded)
	for _, file := range reader.File {
		// An exact allowlist also rejects both path separator forms, absolute
		// names, drive paths, directory entries, and traversal aliases.
		switch file.Name {
		case "manifest.json", "diagnostics.json", "records/global.json", "records/project.json":
		default:
			return fail()
		}
		if _, duplicate := members[file.Name]; duplicate || file.Flags&1 != 0 || !file.Mode().IsRegular() {
			return fail()
		}
		member, err := file.Open()
		if err != nil {
			return fail()
		}
		raw, readErr := io.ReadAll(io.LimitReader(member, remaining+1))
		closeErr := member.Close()
		if readErr != nil || closeErr != nil || int64(len(raw)) > remaining {
			return fail()
		}
		remaining -= int64(len(raw))
		members[file.Name] = raw
	}
	manifest, err := transferObject(members["manifest.json"], []string{"format", "scopes"}, []string{"format", "scopes"})
	if err != nil {
		return fail()
	}
	var format string
	if json.Unmarshal(manifest["format"], &format) != nil || format != transferFormat {
		return fail()
	}
	var scopes []wsconfig.Scope
	if !transferArray(manifest["scopes"]) || json.Unmarshal(manifest["scopes"], &scopes) != nil {
		return fail()
	}
	seenScopes := map[wsconfig.Scope]bool{}
	seenRecords := map[string]bool{}
	bundle := TransferBundle{Records: []TransferRecord{}}
	for _, scope := range scopes {
		if !transferScope(scope) || seenScopes[scope] {
			return fail()
		}
		seenScopes[scope] = true
		var records []json.RawMessage
		raw := members["records/"+string(scope)+".json"]
		if !transferArray(raw) || json.Unmarshal(raw, &records) != nil {
			return fail()
		}
		for _, raw := range records {
			record, err := decodeTransferRecord(raw)
			if err != nil || record.Scope != scope {
				return fail()
			}
			if err := validateTransferRecord(&record, seenRecords); err != nil {
				return fail()
			}
			bundle.Records = append(bundle.Records, record)
		}
	}
	if len(members) != 2+len(scopes) {
		return fail()
	}
	var diagnostics []json.RawMessage
	if !transferArray(members["diagnostics.json"]) || json.Unmarshal(members["diagnostics.json"], &diagnostics) != nil {
		return fail()
	}
	for _, raw := range diagnostics {
		fields, err := transferObject(raw, []string{"code", "key", "scope"}, []string{"code"})
		if err != nil {
			return fail()
		}
		var d TransferDiagnostic
		if !transferString(fields["code"], &d.Code) {
			return fail()
		}
		if key, ok := fields["key"]; ok && !transferString(key, &d.Key) {
			return fail()
		}
		if scope, ok := fields["scope"]; ok {
			var s string
			if !transferString(scope, &s) {
				return fail()
			}
			d.Scope = wsconfig.Scope(s)
		}
		if !validTransferDiagnostic(d) {
			return fail()
		}
	}
	// Upload diagnostics are validated for bundle structure, then discarded.
	// Preview derives record statuses from the records and destination config.
	return bundle, nil
}

func decodeTransferRecord(raw []byte) (TransferRecord, error) {
	fields, err := transferObject(raw, []string{"id", "scope", "key", "selectors", "value"}, []string{"scope", "key", "value"})
	if err != nil {
		return TransferRecord{}, err
	}
	r := TransferRecord{Value: fields["value"]}
	var scope string
	if !transferString(fields["scope"], &scope) || !transferString(fields["key"], &r.Key) {
		return TransferRecord{}, errTransferBundle
	}
	r.Scope = wsconfig.Scope(scope)
	if id, ok := fields["id"]; ok && !transferString(id, &r.ID) {
		return TransferRecord{}, errTransferBundle
	}
	if raw, ok := fields["selectors"]; ok {
		selectors, err := transferObject(raw, nil, nil)
		if err != nil {
			return TransferRecord{}, err
		}
		r.Selectors = map[string]string{}
		for key, raw := range selectors {
			var value string
			if !transferString(raw, &value) {
				return TransferRecord{}, errTransferBundle
			}
			r.Selectors[key] = value
		}
	}
	return r, nil
}

func validateTransferRecord(r *TransferRecord, seen map[string]bool) error {
	if !transferScope(r.Scope) || !transferToken(r.Key) || len(r.Value) > transferMaxExpanded || !json.Valid(r.Value) || bytes.Equal(bytes.TrimSpace(r.Value), []byte("null")) {
		return errTransferBundle
	}
	for key, value := range r.Selectors {
		if !transferToken(key) || !transferToken(value) {
			return errTransferBundle
		}
	}
	id := TransferRecordID(*r)
	if (r.ID != "" && r.ID != id) || seen[id] {
		return errTransferBundle
	}
	seen[id] = true
	r.ID = id
	return nil
}

func transferScope(scope wsconfig.Scope) bool {
	return scope == wsconfig.ScopeGlobal || scope == wsconfig.ScopeProject
}

func transferToken(s string) bool {
	if len(s) == 0 || len(s) > 256 {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("._-*", c)) {
			return false
		}
	}
	return true
}

func validTransferDiagnostic(d TransferDiagnostic) bool {
	return transferToken(d.Code) && (d.Key == "" || transferToken(d.Key)) && (d.Scope == "" || transferScope(d.Scope))
}

func transferArray(raw []byte) bool {
	raw = bytes.TrimSpace(raw)
	return len(raw) > 0 && raw[0] == '['
}

func transferString(raw []byte, value *string) bool {
	raw = bytes.TrimSpace(raw)
	return len(raw) > 0 && raw[0] == '"' && json.Unmarshal(raw, value) == nil
}

// transferObject enforces exact, case-sensitive structural names and rejects
// duplicates, which encoding/json's struct decoder otherwise accepts.
func transferObject(raw []byte, allowed, required []string) (map[string]json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	token, err := decoder.Token()
	if err != nil || token != json.Delim('{') {
		return nil, errTransferBundle
	}
	fields := map[string]json.RawMessage{}
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil, errTransferBundle
		}
		key, ok := token.(string)
		if !ok {
			return nil, errTransferBundle
		}
		if allowed != nil {
			found := false
			for _, name := range allowed {
				found = found || name == key
			}
			if !found {
				return nil, errTransferBundle
			}
		}
		if _, duplicate := fields[key]; duplicate {
			return nil, errTransferBundle
		}
		var value json.RawMessage
		if decoder.Decode(&value) != nil {
			return nil, errTransferBundle
		}
		fields[key] = value
	}
	if token, err := decoder.Token(); err != nil || token != json.Delim('}') {
		return nil, errTransferBundle
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, errTransferBundle
	}
	for _, key := range required {
		if _, ok := fields[key]; !ok {
			return nil, errTransferBundle
		}
	}
	return fields, nil
}

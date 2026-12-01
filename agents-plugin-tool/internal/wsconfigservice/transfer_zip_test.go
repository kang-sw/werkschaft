package wsconfigservice

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

type transferZipMember struct{ name, body string }

func transferTestZIP(t *testing.T, members []transferZipMember) []byte {
	t.Helper()
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	for _, member := range members {
		f, err := w.Create(member.name)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(member.name, "/") {
			if _, err := io.WriteString(f, member.body); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func transferValidMembers() []transferZipMember {
	return []transferZipMember{
		{"manifest.json", `{"format":"ws-settings-bundle/v1","scopes":["global"]}`},
		{"records/global.json", `[{"scope":"global","key":"workflow.lang","value":"en"}]`},
		{"diagnostics.json", `[]`},
	}
}

func TestTransferRecordID(t *testing.T) {
	r := TransferRecord{Scope: wsconfig.ScopeGlobal, Key: "agents.tier", Selectors: map[string]string{"harness": "codex", "tier": "small"}, Value: json.RawMessage(`"one"`)}
	id := TransferRecordID(r)
	other := r
	other.Selectors = map[string]string{"tier": "small", "harness": "codex"}
	other.Value = json.RawMessage(`{"different":true}`)
	other.ID = "untrusted"
	if len(id) != 64 || TransferRecordID(other) != id {
		t.Fatal("identity depends on value, supplied ID, or map order")
	}
	for _, change := range []func(*TransferRecord){
		func(r *TransferRecord) { r.Scope = wsconfig.ScopeProject },
		func(r *TransferRecord) { r.Key = "agents.model_aliases" },
		func(r *TransferRecord) { r.Selectors = map[string]string{"harness": "codex", "tier": "medium"} },
		func(r *TransferRecord) { r.Selectors = map[string]string{"harness": "codex:small"} },
	} {
		changed := r
		change(&changed)
		if TransferRecordID(changed) == id {
			t.Fatal("different identity collided")
		}
	}
	r.Selectors = nil
	other = r
	other.Selectors = map[string]string{}
	if TransferRecordID(r) != TransferRecordID(other) {
		t.Fatal("empty selectors differ from absent selectors")
	}
}

func TestTransferZIPRoundTrip(t *testing.T) {
	bundle := TransferBundle{Records: []TransferRecord{
		{Scope: wsconfig.ScopeProject, Key: "agent.tier_routing", Value: json.RawMessage(`{ "medium": { "target": "@caller", "relative": "@lead" }, "number": 1e+02 }`)},
		{Scope: wsconfig.ScopeGlobal, Key: "agents.tier", Selectors: map[string]string{"harness": "codex", "tier": "small"}, Value: json.RawMessage(`{ "model":"test", "provider":"local", "effort":"low" }`)},
		{Scope: wsconfig.ScopeGlobal, Key: "workflow.lang", Value: json.RawMessage(`"\u0065n"`)},
		{Scope: wsconfig.ScopeProject, Key: "agents.model_aliases", Value: json.RawMessage(`{"custom":{"model":"vendor/model"}}`)},
	}, Diagnostics: []TransferDiagnostic{{Code: "excluded", Key: "agent.werk_endpoints", Scope: wsconfig.ScopeGlobal}}}
	raw, err := EncodeTransferBundle(bundle)
	if err != nil {
		t.Fatal(err)
	}
	if bundle.Records[0].ID != "" {
		t.Fatal("encoder mutated caller records")
	}
	reader, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, file := range reader.File {
		names = append(names, file.Name)
		if file.Name == "manifest.json" {
			r, _ := file.Open()
			body, _ := io.ReadAll(r)
			r.Close()
			if string(body) != `{"format":"ws-settings-bundle/v1","scopes":["global","project"]}` {
				t.Fatalf("manifest = %s", body)
			}
		}
	}
	if !reflect.DeepEqual(names, []string{"manifest.json", "records/global.json", "records/project.json", "diagnostics.json"}) {
		t.Fatalf("members = %v", names)
	}
	decoded, err := DecodeTransferBundle(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(decoded.Diagnostics) != 0 {
		t.Fatal("upload diagnostics must be regenerated")
	}
	byID := map[string]TransferRecord{}
	for _, record := range decoded.Records {
		byID[record.ID] = record
	}
	for _, want := range bundle.Records {
		got := byID[TransferRecordID(want)]
		if !bytes.Equal(got.Value, want.Value) || got.Scope != want.Scope || !reflect.DeepEqual(got.Selectors, want.Selectors) {
			t.Fatalf("raw record changed: got %+v, want %+v", got, want)
		}
	}
	for _, scope := range []wsconfig.Scope{wsconfig.ScopeGlobal, wsconfig.ScopeProject} {
		raw, err := EncodeTransferBundle(TransferBundle{Records: []TransferRecord{{Scope: scope, Key: "workflow.lang", Value: json.RawMessage(`"en"`)}}})
		if err != nil {
			t.Fatal(err)
		}
		got, err := DecodeTransferBundle(raw)
		if err != nil || len(got.Records) != 1 || got.Records[0].Scope != scope {
			t.Fatalf("single scope: %+v %v", got, err)
		}
	}
	raw, err = EncodeTransferBundle(TransferBundle{})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := DecodeTransferBundle(raw); err != nil || len(got.Records) != 0 {
		t.Fatalf("empty bundle: %+v %v", got, err)
	}
}

func TestTransferZIPRejectsUntrustedStructure(t *testing.T) {
	replace := func(index int, body string) []transferZipMember {
		m := transferValidMembers()
		m[index].body = body
		return m
	}
	tests := map[string][]transferZipMember{
		"unsupported format":       replace(0, `{"format":"ws-settings-bundle/v2","scopes":["global"]}`),
		"trailing manifest":        replace(0, `{"format":"ws-settings-bundle/v1","scopes":["global"]} {}`),
		"unknown manifest field":   replace(0, `{"format":"ws-settings-bundle/v1","scopes":["global"],"path":"secret"}`),
		"duplicate manifest field": replace(0, `{"format":"ws-settings-bundle/v1","format":"ws-settings-bundle/v1","scopes":["global"]}`),
		"manifest case":            replace(0, `{"Format":"ws-settings-bundle/v1","scopes":["global"]}`),
		"null manifest":            replace(0, `null`),
		"invalid json":             replace(0, `{`),
		"missing format":           replace(0, `{"scopes":["global"]}`),
		"null scopes":              replace(0, `{"format":"ws-settings-bundle/v1","scopes":null}`),
		"duplicate scopes":         replace(0, `{"format":"ws-settings-bundle/v1","scopes":["global","global"]}`),
		"unsupported scope":        replace(0, `{"format":"ws-settings-bundle/v1","scopes":["session"]}`),
		"undeclared member":        replace(0, `{"format":"ws-settings-bundle/v1","scopes":[]}`),
		"missing member":           replace(0, `{"format":"ws-settings-bundle/v1","scopes":["global","project"]}`),
		"null records":             replace(1, `null`),
		"null record":              replace(1, `[null]`),
		"record scope mismatch":    replace(1, `[{"scope":"project","key":"workflow.lang","value":"en"}]`),
		"missing value":            replace(1, `[{"scope":"global","key":"workflow.lang"}]`),
		"null value":               replace(1, `[{"scope":"global","key":"workflow.lang","value":null}]`),
		"null key":                 replace(1, `[{"scope":"global","key":null,"value":"en"}]`),
		"empty key":                replace(1, `[{"scope":"global","key":"","value":"en"}]`),
		"record category":          replace(1, `[{"scope":"global","key":"workflow.lang","value":"en","category":"workflow"}]`),
		"duplicate record field":   replace(1, `[{"scope":"global","key":"workflow.lang","key":"workflow.lang","value":"en"}]`),
		"case record field":        replace(1, `[{"Scope":"global","key":"workflow.lang","value":"en"}]`),
		"trailing records":         replace(1, `[] []`),
		"forged id":                replace(1, `[{"id":"forged","scope":"global","key":"workflow.lang","value":"en"}]`),
		"null id":                  replace(1, `[{"id":null,"scope":"global","key":"workflow.lang","value":"en"}]`),
		"null selectors":           replace(1, `[{"scope":"global","key":"workflow.lang","selectors":null,"value":"en"}]`),
		"nonstring selector":       replace(1, `[{"scope":"global","key":"agents.tier","selectors":{"harness":1},"value":"en"}]`),
		"duplicate selector":       replace(1, `[{"scope":"global","key":"agents.tier","selectors":{"harness":"codex","harness":"claude"},"value":"en"}]`),
		"null selector":            replace(1, `[{"scope":"global","key":"agents.tier","selectors":{"harness":null},"value":"en"}]`),
		"null diagnostics":         replace(2, `null`),
		"diagnostic message":       replace(2, `[{"code":"excluded","message":"secret value"}]`),
		"duplicate diagnostic":     replace(2, `[{"code":"excluded","code":"unsafe_value"}]`),
		"diagnostic code text":     replace(2, `[{"code":"secret value"}]`),
		"diagnostic key text":      replace(2, `[{"code":"excluded","key":"secret value"}]`),
		"diagnostic scope":         replace(2, `[{"code":"excluded","scope":"session"}]`),
		"diagnostic null":          replace(2, `[{"code":null}]`),
		"trailing diagnostics":     replace(2, `[] true`),
	}
	record := `{"scope":"global","key":"workflow.lang","value":"en"}`
	tests["duplicate identity"] = replace(1, "["+record+","+strings.Replace(record, `"en"`, `"ko"`, 1)+"]")
	for _, missing := range []int{0, 1, 2} {
		m := transferValidMembers()
		tests["missing "+m[missing].name] = append(m[:missing:missing], m[missing+1:]...)
	}
	for _, name := range []string{"../manifest.json", `..\manifest.json`, "/manifest.json", `C:\manifest.json`, "C:/manifest.json", `records\global.json`, "records/../global.json", "records/", "extra.json"} {
		tests["forbidden member "+name] = append(transferValidMembers(), transferZipMember{name, "secret"})
	}
	tests["duplicate name"] = append(transferValidMembers(), transferZipMember{"manifest.json", `{}`})
	tests["duplicate record id"] = replace(1, "["+strings.Replace(record, `{"scope"`, `{"id":"`+TransferRecordID(TransferRecord{Scope: wsconfig.ScopeGlobal, Key: "workflow.lang"})+`","scope"`, 1)+","+record+"]")
	for name, members := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := DecodeTransferBundle(transferTestZIP(t, members))
			if err == nil || len(got.Records) != 0 || len(got.Diagnostics) != 0 {
				t.Fatalf("accepted or exposed partial bundle: %+v %v", got, err)
			}
			if strings.Contains(err.Error(), "secret") {
				t.Fatalf("error echoes upload data: %v", err)
			}
		})
	}
}

func TestTransferZIPBoundsAndHostileHeaders(t *testing.T) {
	members := transferValidMembers()
	for len(members) <= transferMaxMembers {
		members = append(members, transferZipMember{"extra.json", `[]`})
	}
	if _, err := DecodeTransferBundle(transferTestZIP(t, members)); err == nil {
		t.Fatal("accepted too many members")
	}
	for _, flagsOffset := range []int{6, 8} {
		raw := transferTestZIP(t, transferValidMembers())
		signature := []byte{'P', 'K', 3, 4}
		if flagsOffset == 8 {
			signature = []byte{'P', 'K', 1, 2}
		}
		index := bytes.Index(raw, signature)
		binary.LittleEndian.PutUint16(raw[index+flagsOffset:], binary.LittleEndian.Uint16(raw[index+flagsOffset:])|1)
		// Central-directory encryption is authoritative; also mark it when
		// testing a local header so both encryption declarations are covered.
		index = bytes.Index(raw, []byte{'P', 'K', 1, 2})
		binary.LittleEndian.PutUint16(raw[index+8:], binary.LittleEndian.Uint16(raw[index+8:])|1)
		if _, err := DecodeTransferBundle(raw); err == nil {
			t.Fatal("accepted encrypted member")
		}
	}
	base := []transferZipMember{{"manifest.json", `{"format":"ws-settings-bundle/v1","scopes":[]}`}, {"diagnostics.json", `[]`}}
	base[0].body += strings.Repeat(" ", transferMaxExpanded-len(base[0].body)-len(base[1].body))
	if _, err := DecodeTransferBundle(transferTestZIP(t, base)); err != nil {
		t.Fatalf("exact expanded limit: %v", err)
	}
	base[0].body += " "
	bomb := transferTestZIP(t, base)
	if _, err := DecodeTransferBundle(bomb); err == nil {
		t.Fatal("accepted expanded bomb")
	}
	central := bytes.Index(bomb, []byte{'P', 'K', 1, 2})
	binary.LittleEndian.PutUint32(bomb[central+24:], 1)
	if _, err := DecodeTransferBundle(bomb); err == nil {
		t.Fatal("trusted deceptive expanded size")
	}
	if _, err := DecodeTransferBundle([]byte("not a zip")); err == nil {
		t.Fatal("accepted garbage")
	}
	truncated := transferTestZIP(t, transferValidMembers())
	if _, err := DecodeTransferBundle(truncated[:len(truncated)-20]); err == nil {
		t.Fatal("accepted truncated archive")
	}
	corrupt := transferTestZIP(t, transferValidMembers())
	central = bytes.Index(corrupt, []byte{'P', 'K', 1, 2})
	corrupt[central+16] ^= 0xff
	if _, err := DecodeTransferBundle(corrupt); err == nil {
		t.Fatal("accepted bad checksum")
	}
}

func TestTransferZIPEncodeRejectsInvalidAndOversized(t *testing.T) {
	base := TransferRecord{Scope: wsconfig.ScopeGlobal, Key: "workflow.lang", Value: json.RawMessage(`""`)}
	for name, record := range map[string]TransferRecord{
		"scope":    {Scope: wsconfig.ScopeSession, Key: base.Key, Value: base.Value},
		"key":      {Scope: base.Scope, Value: base.Value},
		"value":    {Scope: base.Scope, Key: base.Key, Value: json.RawMessage(`{`)},
		"id":       {Scope: base.Scope, Key: base.Key, Value: base.Value, ID: "forged"},
		"selector": {Scope: base.Scope, Key: base.Key, Value: base.Value, Selectors: map[string]string{"harness": ""}},
	} {
		t.Run(name, func(t *testing.T) {
			if raw, err := EncodeTransferBundle(TransferBundle{Records: []TransferRecord{record}}); err == nil || raw != nil {
				t.Fatal("accepted invalid export")
			}
		})
	}
	if _, err := EncodeTransferBundle(TransferBundle{Records: []TransferRecord{base, base}}); err == nil {
		t.Fatal("accepted duplicate export")
	}
	if _, err := EncodeTransferBundle(TransferBundle{Diagnostics: []TransferDiagnostic{{Code: "secret text"}}}); err == nil {
		t.Fatal("accepted diagnostic text")
	}
	raw, err := EncodeTransferBundle(TransferBundle{Records: []TransferRecord{base}})
	if err != nil {
		t.Fatal(err)
	}
	zr, _ := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	total := 0
	for _, f := range zr.File {
		total += int(f.UncompressedSize64)
	}
	base.Value = json.RawMessage(`"` + strings.Repeat("x", transferMaxExpanded-total) + `"`)
	if _, err := EncodeTransferBundle(TransferBundle{Records: []TransferRecord{base}}); err != nil {
		t.Fatalf("exact export limit: %v", err)
	}
	base.Value = append(base.Value[:len(base.Value)-1], 'x', '"')
	if _, err := EncodeTransferBundle(TransferBundle{Records: []TransferRecord{base}}); err == nil {
		t.Fatal("accepted oversized export")
	}
}

func TestTransferZIPFailureHasNoFilesystemSideEffects(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "config.json")
	want := []byte(`{"existing":"preserved"}`)
	if err := os.WriteFile(path, want, 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{path, filepath.Join(root, "new.json"), "../config.json", `..\config.json`} {
		members := append(transferValidMembers(), transferZipMember{name, `{"overwrite":true}`})
		if _, err := DecodeTransferBundle(transferTestZIP(t, members)); err == nil {
			t.Fatal("accepted extraction path")
		}
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("target changed: %s %v", got, err)
		}
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 1 {
		t.Fatalf("bundle created files: %v %v", entries, err)
	}
}

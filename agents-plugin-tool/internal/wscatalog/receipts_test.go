package wscatalog

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestCanonicalHashDeterminismAndFieldChanges(t *testing.T) {
	base := []byte(`{
		"transport": "http",
		"url": "https://mcp.example.com/v1?a=1&b=2",
		"headers": {
			"X-Token": "abc",
			"Accept": "application/json"
		},
		"env": {
			"MODE": "prod",
			"PORT": 8080
		}
	}`)
	reordered := []byte(`{"env":{"PORT":8080.0,"MODE":"prod"},"headers":{"Accept":"application/json","X-Token":"abc"},"url":"https://mcp.example.com/v1?a=1\u0026b=2","transport":"http"}`)

	hBase, err := CanonicalHash(base)
	if err != nil {
		t.Fatalf("CanonicalHash(base): %v", err)
	}
	if len(hBase) != 64 {
		t.Fatalf("hash length = %d, want 64", len(hBase))
	}
	hReordered, err := CanonicalHash(reordered)
	if err != nil {
		t.Fatalf("CanonicalHash(reordered): %v", err)
	}
	if hBase != hReordered {
		t.Fatalf("reordered/normalized declaration hash mismatch: %s != %s", hBase, hReordered)
	}

	// Changes to url, headers, or env must invalidate the declaration hash.
	variants := map[string]string{
		"url":     strings.ReplaceAll(string(base), "https://mcp.example.com/v1?a=1&b=2", "https://mcp.example.com/v2?a=1&b=2"),
		"headers": strings.ReplaceAll(string(base), `"X-Token": "abc"`, `"X-Token": "xyz"`),
		"env":     strings.ReplaceAll(string(base), `"MODE": "prod"`, `"MODE": "staging"`),
	}
	for field, modified := range variants {
		hMod, err := CanonicalHash([]byte(modified))
		if err != nil {
			t.Fatalf("CanonicalHash(%s): %v", field, err)
		}
		if hMod == hBase {
			t.Fatalf("%s change did not alter CanonicalHash", field)
		}
	}
}

func TestCanonicalHashNumberPreservationAndAdversarialInputs(t *testing.T) {
	// Avoid float64 rounding collisions above 2^53 and at high precision.
	distinctPairs := [][2]string{
		{`{"n":9007199254740992}`, `{"n":9007199254740993}`},
		{`{"n":99999999999999999999999999998}`, `{"n":99999999999999999999999999999}`},
		{`{"n":0.1}`, `{"n":0.10000000000000000555}`},
		{`{"n":1e400}`, `{"n":1e401}`},
		{`{"n":1e999999999}`, `{"n":2e999999999}`},
		{`{"n":-1}`, `{"n":1}`},
	}
	for _, pair := range distinctPairs {
		h1, err := CanonicalHash([]byte(pair[0]))
		if err != nil {
			t.Fatalf("CanonicalHash(%s): %v", pair[0], err)
		}
		h2, err := CanonicalHash([]byte(pair[1]))
		if err != nil {
			t.Fatalf("CanonicalHash(%s): %v", pair[1], err)
		}
		if h1 == h2 {
			t.Fatalf("number collision between %s and %s: %s", pair[0], pair[1], h1)
		}
	}

	// Mathematically identical JSON numbers normalize to the same hash.
	equalPairs := [][2]string{
		{`{"n":1}`, `{"n":1.0}`},
		{`{"n":100}`, `{"n":1e2}`},
		{`{"n":0.1}`, `{"n":1e-1}`},
		{`{"n":-0.0}`, `{"n":0}`},
	}
	for _, pair := range equalPairs {
		h1, err := CanonicalHash([]byte(pair[0]))
		if err != nil {
			t.Fatalf("CanonicalHash(%s): %v", pair[0], err)
		}
		h2, err := CanonicalHash([]byte(pair[1]))
		if err != nil {
			t.Fatalf("CanonicalHash(%s): %v", pair[1], err)
		}
		if h1 != h2 {
			t.Fatalf("equivalent numbers %s and %s differed: %s != %s", pair[0], pair[1], h1, h2)
		}
	}

	// Reject duplicate keys, trailing content, non-objects, and malformed JSON.
	badInputs := [][]byte{
		nil,
		[]byte(""),
		[]byte("   \n\t "),
		[]byte("null"),
		[]byte("true"),
		[]byte("123"),
		[]byte(`"str"`),
		[]byte(`[1,2]`),
		[]byte(`{"a":1,"a":2}`),
		[]byte(`{"nested":{"k":1,"k":2}}`),
		[]byte(`{"arr":[{"x":1,"x":2}]}`),
		[]byte(`{"a":1}{"b":2}`),
		[]byte(`{"a":1} trailing`),
		[]byte(`{"a":1,}`),
		[]byte(`{"a":1`),
		[]byte(`{"a":1}}`),
		[]byte{0x7b, 0x22, 0x61, 0x22, 0x3a, 0x22, 0xff, 0x22, 0x7d}, // invalid UTF-8
	}
	for _, raw := range badInputs {
		if _, err := CanonicalHash(raw); err == nil {
			t.Fatalf("CanonicalHash accepted invalid input %q", raw)
		}
	}

	// Excessive nesting depth must fail cleanly without stack overflow.
	deep := strings.Repeat(`{"a":`, receiptMaxJSONDepth+5) + `1` + strings.Repeat(`}`, receiptMaxJSONDepth+5)
	if _, err := CanonicalHash([]byte(deep)); err == nil {
		t.Fatal("CanonicalHash accepted excessive nesting depth")
	}
}

func TestReceiptStoreValidationAndScopes(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "trust-receipts.json")
	store := NewReceiptStore(storePath)
	validHash := strings.Repeat("a", 64)

	badKeys := []ReceiptKey{
		{Kind: "", Scope: "user", ID: "srv"},
		{Kind: "unknown", Scope: "user", ID: "srv"},
		{Kind: "../mcp", Scope: "user", ID: "srv"},
		{Kind: MCP, Scope: "", ID: "srv"},
		{Kind: MCP, Scope: "Repo", ID: "srv", Repository: "/repo"},
		{Kind: MCP, Scope: "global", ID: "srv"},
		{Kind: MCP, Scope: "user", ID: ""},
		{Kind: MCP, Scope: "user", ID: " "},
		{Kind: MCP, Scope: "user", ID: "."},
		{Kind: MCP, Scope: "user", ID: ".."},
		{Kind: MCP, Scope: "user", ID: "a..b"},
		{Kind: MCP, Scope: "user", ID: "a/b"},
		{Kind: MCP, Scope: "user", ID: "a\\b"},
		{Kind: MCP, Scope: "user", ID: "a\x00b"},
		{Kind: MCP, Scope: "repo", ID: "srv", Repository: ""},
		{Kind: MCP, Scope: "repo", ID: "srv", Repository: "   "},
		{Kind: MCP, Scope: "repo", ID: "srv", Repository: "."},
		{Kind: MCP, Scope: "repo", ID: "srv", Repository: ".."},
		{Kind: MCP, Scope: "repo", ID: "srv", Repository: " /repo/.git "},
		{Kind: MCP, Scope: "repo", ID: "srv", Repository: "/repo\n/.git"},
		{Kind: MCP, Scope: "repo", ID: "srv", Repository: "/repo\x00/.git"},
	}
	for _, k := range badKeys {
		if _, err := store.Has(k, validHash); err == nil {
			t.Fatalf("Has accepted invalid key %+v", k)
		}
		if err := store.Grant(k, validHash); err == nil {
			t.Fatalf("Grant accepted invalid key %+v", k)
		}
		if err := store.Revoke(k, validHash); err == nil {
			t.Fatalf("Revoke accepted invalid key %+v", k)
		}
		if err := store.Revoke(k, ""); err == nil {
			t.Fatalf("Revoke(all) accepted invalid key %+v", k)
		}
	}

	goodKey := ReceiptKey{Kind: MCP, Scope: "user", ID: "srv"}
	for _, badHash := range []string{"", "abc", strings.Repeat("a", 63), strings.Repeat("a", 65), strings.Repeat("A", 64), strings.Repeat("g", 64)} {
		if _, err := store.Has(goodKey, badHash); err == nil {
			t.Fatalf("Has accepted invalid hash %q", badHash)
		}
		if err := store.Grant(goodKey, badHash); err == nil {
			t.Fatalf("Grant accepted invalid hash %q", badHash)
		}
		if badHash != "" {
			if err := store.Revoke(goodKey, badHash); err == nil {
				t.Fatalf("Revoke accepted invalid hash %q", badHash)
			}
		}
	}

	// Empty store path fails closed.
	emptyStore := NewReceiptStore("   ")
	if _, err := emptyStore.Has(goodKey, validHash); err == nil {
		t.Fatal("Has succeeded with empty store path")
	}
	if err := emptyStore.Grant(goodKey, validHash); err == nil {
		t.Fatal("Grant succeeded with empty store path")
	}
	if err := emptyStore.Revoke(goodKey, ""); err == nil {
		t.Fatal("Revoke succeeded with empty store path")
	}

	// All four scopes and all six kinds are valid; repository is required only for repo scope.
	for _, kind := range []Kind{Skills, Agents, MCP, Avatars, Shaders, Extensions} {
		for _, scope := range []string{"user", "repo", "legacy", "bundled"} {
			k := ReceiptKey{Kind: kind, Scope: scope, ID: "entry_1.v2"}
			if scope == "repo" {
				k.Repository = "/repos/demo/.git"
			}
			ok, err := store.Has(k, validHash)
			if err != nil || ok {
				t.Fatalf("Has(%+v) = %v, %v; want false, nil", k, ok, err)
			}
		}
	}
}

func TestReceiptStoreMultiHashTimestampsRevokeAndReopen(t *testing.T) {
	dir := t.TempDir()
	storePath := filepath.Join(dir, "nested", "trust-receipts.json")

	now := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	store := NewReceiptStore(storePath)
	store.now = func() time.Time { return now }

	repoA := ReceiptKey{Kind: MCP, Scope: "repo", ID: "github", Repository: "/work/repo-a/.git"}
	repoB := ReceiptKey{Kind: MCP, Scope: "repo", ID: "github", Repository: "/work/repo-b/.git"}
	hash1, err := CanonicalHash([]byte(`{"transport":"http","url":"https://a.example/mcp","headers":{"X-A":"1"},"env":{"K":"1"}}`))
	if err != nil {
		t.Fatal(err)
	}
	hash2, err := CanonicalHash([]byte(`{"transport":"http","url":"https://a.example/mcp","headers":{"X-A":"2"},"env":{"K":"1"}}`))
	if err != nil {
		t.Fatal(err)
	}

	// Missing file: Has and Revoke must not create parent directory or file.
	if ok, err := store.Has(repoA, hash1); err != nil || ok {
		t.Fatalf("Has on missing file = %v, %v", ok, err)
	}
	if err := store.Revoke(repoA, ""); err != nil {
		t.Fatalf("Revoke on missing file = %v", err)
	}
	if _, err := os.Stat(storePath); !os.IsNotExist(err) {
		t.Fatalf("missing file was created on read/revoke: %v", err)
	}

	// Grant two hashes for the same key at different timestamps.
	if err := store.Grant(repoA, hash1); err != nil {
		t.Fatalf("Grant hash1: %v", err)
	}
	now = now.Add(5 * time.Minute)
	if err := store.Grant(repoA, hash2); err != nil {
		t.Fatalf("Grant hash2: %v", err)
	}

	for _, h := range []string{hash1, hash2} {
		ok, err := store.Has(repoA, h)
		if err != nil || !ok {
			t.Fatalf("Has(repoA, %s) = %v, %v; want true", h, ok, err)
		}
	}
	// Different repository identity must remain denied.
	if ok, err := store.Has(repoB, hash1); err != nil || ok {
		t.Fatalf("Has(repoB, hash1) = %v, %v; want false", ok, err)
	}

	// Reopen with a new store instance and verify persisted multi-hash grants & timestamps.
	reopened := NewReceiptStore(storePath)
	for _, h := range []string{hash1, hash2} {
		ok, err := reopened.Has(repoA, h)
		if err != nil || !ok {
			t.Fatalf("reopened Has(repoA, %s) = %v, %v", h, ok, err)
		}
	}

	raw, err := os.ReadFile(storePath)
	if err != nil {
		t.Fatal(err)
	}
	var disk struct {
		SchemaVersion int `json:"schema_version"`
		Receipts      []struct {
			Kind       string `json:"kind"`
			Scope      string `json:"scope"`
			ID         string `json:"id"`
			Repository string `json:"repository"`
			Hashes     map[string]struct {
				GrantedAt string `json:"granted_at"`
			} `json:"hashes"`
		} `json:"receipts"`
	}
	if err := json.Unmarshal(raw, &disk); err != nil {
		t.Fatalf("decode written file: %v", err)
	}
	if disk.SchemaVersion != 1 || len(disk.Receipts) != 1 {
		t.Fatalf("unexpected disk header/records: %+v", disk)
	}
	if disk.Receipts[0].Hashes[hash1].GrantedAt != "2026-12-06T10:00:00Z" ||
		disk.Receipts[0].Hashes[hash2].GrantedAt != "2026-12-06T10:05:00Z" {
		t.Fatalf("unexpected timestamps: %+v", disk.Receipts[0].Hashes)
	}

	// Revoke single hash keeps the other hash consented.
	if err := store.Revoke(repoA, hash1); err != nil {
		t.Fatalf("Revoke hash1: %v", err)
	}
	if ok, err := reopened.Has(repoA, hash1); err != nil || !ok {
		t.Fatalf("reopened should stay memory-cached until reopened/mutated, got %v %v", ok, err)
	}
	reopened2 := NewReceiptStore(storePath)
	if ok, err := reopened2.Has(repoA, hash1); err != nil || ok {
		t.Fatalf("reopened2 Has(hash1) = %v, %v; want false", ok, err)
	}
	if ok, err := reopened2.Has(repoA, hash2); err != nil || !ok {
		t.Fatalf("reopened2 Has(hash2) = %v, %v; want true", ok, err)
	}

	// Revoke with empty hash revokes all remaining hashes for the key.
	if err := reopened2.Revoke(repoA, ""); err != nil {
		t.Fatalf("Revoke all: %v", err)
	}
	reopened3 := NewReceiptStore(storePath)
	if ok, err := reopened3.Has(repoA, hash2); err != nil || ok {
		t.Fatalf("reopened3 Has(hash2) = %v, %v; want false", ok, err)
	}
}

func TestReceiptStoreMemoryFirstAndNoOpWrites(t *testing.T) {
	dir := t.TempDir()
	storePath := filepath.Join(dir, "trust-receipts.json")
	store := NewReceiptStore(storePath)
	key := ReceiptKey{Kind: Extensions, Scope: "user", ID: "ext-alpha"}
	hash1 := strings.Repeat("1", 64)
	hash2 := strings.Repeat("2", 64)

	if err := store.Grant(key, hash1); err != nil {
		t.Fatal(err)
	}
	beforeBytes, err := os.ReadFile(storePath)
	if err != nil {
		t.Fatal(err)
	}

	// Repeated Has calls after initial load perform zero file I/O.
	startCounts := wsstate.FileIOCounters()
	for i := 0; i < 20; i++ {
		ok, err := store.Has(key, hash1)
		if err != nil || !ok {
			t.Fatalf("Has[%d] = %v, %v", i, ok, err)
		}
	}
	afterHas := wsstate.FileIOCounters()
	if afterHas["file_io_total"] != startCounts["file_io_total"] {
		t.Fatalf("Has performed disk I/O after cache load: before=%d after=%d", startCounts["file_io_total"], afterHas["file_io_total"])
	}

	// No-op Grant (already consented) and no-op Revoke (absent hash/key) perform zero writes.
	if err := store.Grant(key, hash1); err != nil {
		t.Fatalf("no-op Grant: %v", err)
	}
	if err := store.Revoke(key, hash2); err != nil {
		t.Fatalf("no-op Revoke missing hash: %v", err)
	}
	if err := store.Revoke(ReceiptKey{Kind: Extensions, Scope: "user", ID: "other"}, ""); err != nil {
		t.Fatalf("no-op Revoke missing key: %v", err)
	}
	afterNoOp := wsstate.FileIOCounters()
	if afterNoOp["file_io_create_temp"] != afterHas["file_io_create_temp"] ||
		afterNoOp["file_io_atomic_replace"] != afterHas["file_io_atomic_replace"] {
		t.Fatalf("no-op Grant/Revoke wrote to disk: before=%+v after=%+v", afterHas, afterNoOp)
	}

	afterBytes, err := os.ReadFile(storePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(beforeBytes, afterBytes) {
		t.Fatal("file bytes changed on no-op Grant/Revoke")
	}
}

func TestReceiptStoreUnknownFieldsPreservedAndNewerSchemaRefused(t *testing.T) {
	dir := t.TempDir()
	storePath := filepath.Join(dir, "trust-receipts.json")
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	store := NewReceiptStore(storePath)
	store.now = func() time.Time { return now }

	key := ReceiptKey{Kind: MCP, Scope: "repo", ID: "srv", Repository: "/repo/.git"}
	hash1 := strings.Repeat("a", 64)
	hash2 := strings.Repeat("b", 64)
	if err := store.Grant(key, hash1); err != nil {
		t.Fatal(err)
	}

	// Simulate an external writer adding future top-level, record, hash fields,
	// plus an unknown future kind record under schema_version 1.
	injected := []byte(fmt.Sprintf(`{
  "schema_version": 1,
  "future_top": {"feature": "enabled", "count": 3},
  "receipts": [
    {
      "kind": "mcp",
      "scope": "repo",
      "id": "srv",
      "repository": "/repo/.git",
      "future_record": ["keep", "me"],
      "hashes": {
        %q: {
          "granted_at": "2026-12-06T12:00:00Z",
          "future_hash": {"signer": "v2"}
        }
      }
    },
    {
      "kind": "future_kind",
      "scope": "user",
      "id": "future-entry",
      "hashes": {}
    }
  ]
}`, hash1))
	if err := os.WriteFile(storePath, injected, 0o600); err != nil {
		t.Fatal(err)
	}

	// Memory cache stays isolated until write reloads external state first.
	if ok, err := store.Has(key, hash1); err != nil || !ok {
		t.Fatalf("cached Has = %v, %v", ok, err)
	}

	// Granting a second hash reloads disk and preserves all unknown fields.
	now = now.Add(time.Minute)
	if err := store.Grant(key, hash2); err != nil {
		t.Fatalf("Grant hash2 over external edit: %v", err)
	}

	afterGrant, err := os.ReadFile(storePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, needle := range []string{`"future_top"`, `"future_record"`, `"future_hash"`, `"future_kind"`, hash1, hash2} {
		if !bytes.Contains(afterGrant, []byte(needle)) {
			t.Fatalf("missing %s after Grant:\n%s", needle, afterGrant)
		}
	}

	// Revoking hash2 leaves hash1 and all unknown fields intact.
	if err := store.Revoke(key, hash2); err != nil {
		t.Fatalf("Revoke hash2: %v", err)
	}
	afterRevoke, err := os.ReadFile(storePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, needle := range []string{`"future_top"`, `"future_record"`, `"future_hash"`, `"future_kind"`, hash1} {
		if !bytes.Contains(afterRevoke, []byte(needle)) {
			t.Fatalf("missing %s after Revoke:\n%s", needle, afterRevoke)
		}
	}
	if bytes.Contains(afterRevoke, []byte(hash2)) {
		t.Fatalf("revoked hash2 still present:\n%s", afterRevoke)
	}

	// Newer schema version on disk must refuse Has, Grant, and Revoke without overwriting.
	newer := bytes.Replace(afterRevoke, []byte(`"schema_version": 1`), []byte(`"schema_version": 2`), 1)
	if err := os.WriteFile(storePath, newer, 0o600); err != nil {
		t.Fatal(err)
	}

	fresh := NewReceiptStore(storePath)
	if ok, err := fresh.Has(key, hash1); !errors.Is(err, ErrReceiptNewerSchema) || ok {
		t.Fatalf("fresh Has on schema 2 = (%v, %v); want (false, ErrReceiptNewerSchema)", ok, err)
	}
	if err := store.Grant(key, strings.Repeat("c", 64)); !errors.Is(err, ErrReceiptNewerSchema) {
		t.Fatalf("Grant on schema 2 = %v; want ErrReceiptNewerSchema", err)
	}
	if err := store.Revoke(key, hash1); !errors.Is(err, ErrReceiptNewerSchema) {
		t.Fatalf("Revoke(hash) on schema 2 = %v; want ErrReceiptNewerSchema", err)
	}
	if err := store.Revoke(key, ""); !errors.Is(err, ErrReceiptNewerSchema) {
		t.Fatalf("Revoke(all) on schema 2 = %v; want ErrReceiptNewerSchema", err)
	}

	finalBytes, err := os.ReadFile(storePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(finalBytes, newer) {
		t.Fatal("newer schema file was modified on refused operations")
	}

	temps, _ := filepath.Glob(filepath.Join(dir, ".trust-receipts-*.tmp"))
	if len(temps) != 0 {
		t.Fatalf("temporary files leaked: %v", temps)
	}
}

func TestReceiptStoreMalformedDiskFailClosed(t *testing.T) {
	cases := []string{
		`not json`,
		`null`,
		`{}`,
		`{"schema_version":0,"receipts":[]}`,
		`{"schema_version":"1","receipts":[]}`,
		`{"schema_version":null,"receipts":[]}`,
		`{"schema_version":1,"receipts":{}}`,
		`{"schema_version":1,"receipts":null}`,
		`{"schema_version":1,"receipts":[{"kind":"mcp","scope":"repo","id":"srv","hashes":{}}]}`,
		`{"schema_version":1,"receipts":[{"kind":"mcp","scope":"user","id":"srv","hashes":{"bad":{}}}]}`,
	}
	key := ReceiptKey{Kind: MCP, Scope: "user", ID: "srv"}
	h := strings.Repeat("d", 64)
	for i, content := range cases {
		path := filepath.Join(t.TempDir(), "trust-receipts.json")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		s := NewReceiptStore(path)
		if ok, err := s.Has(key, h); err == nil || ok {
			t.Fatalf("case %d: Has = (%v, %v), want error", i, ok, err)
		}
		if err := s.Grant(key, h); err == nil {
			t.Fatalf("case %d: Grant succeeded on malformed file", i)
		}
		got, _ := os.ReadFile(path)
		if string(got) != content {
			t.Fatalf("case %d: malformed file overwritten", i)
		}
	}
}

func TestReceiptStoreConcurrency(t *testing.T) {
	dir := t.TempDir()
	storePath := filepath.Join(dir, "trust-receipts.json")
	store := NewReceiptStore(storePath)

	const workers = 12
	const opsPerWorker = 15
	start := make(chan struct{})
	errs := make(chan error, workers*opsPerWorker)

	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			<-start
			key := ReceiptKey{
				Kind:       MCP,
				Scope:      "repo",
				ID:         fmt.Sprintf("srv-%d", worker%4),
				Repository: fmt.Sprintf("/repos/r-%d/.git", worker%2),
			}
			hashA := strings.Repeat(fmt.Sprintf("%x", worker%16), 64)
			hashB := strings.Repeat(fmt.Sprintf("%x", (worker+1)%16), 64)
			for i := 0; i < opsPerWorker; i++ {
				if err := store.Grant(key, hashA); err != nil {
					errs <- fmt.Errorf("Grant A: %w", err)
					return
				}
				if _, err := store.Has(key, hashA); err != nil {
					errs <- fmt.Errorf("Has A: %w", err)
					return
				}
				if i%3 == 0 {
					if err := store.Grant(key, hashB); err != nil {
						errs <- fmt.Errorf("Grant B: %w", err)
						return
					}
					if err := store.Revoke(key, hashB); err != nil {
						errs <- fmt.Errorf("Revoke B: %w", err)
						return
					}
				}
			}
		}(w)
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	// Reopened store must parse cleanly with no leaked temp files.
	reopened := NewReceiptStore(storePath)
	probe := ReceiptKey{Kind: MCP, Scope: "repo", ID: "srv-0", Repository: "/repos/r-0/.git"}
	if ok, err := reopened.Has(probe, strings.Repeat("0", 64)); err != nil || !ok {
		t.Fatalf("reopened Has = (%v, %v); want (true, nil)", ok, err)
	}
	temps, _ := filepath.Glob(filepath.Join(dir, ".trust-receipts-*.tmp"))
	if len(temps) != 0 {
		t.Fatalf("temporary files leaked: %v", temps)
	}
}

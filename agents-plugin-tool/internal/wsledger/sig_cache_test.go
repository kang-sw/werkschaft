package wsledger

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsgit"
)

type sigCacheRunner struct {
	inner    wsgit.Runner
	verified []string
	bad      bool
	genesis  string // loadGenesis deliberately retains its independent trust check
}

func (r *sigCacheRunner) RunGit(ctx context.Context, root string, args ...string) ([]byte, error) {
	verify := false
	for i, arg := range args {
		if arg == "--format=%H %G? %GF" {
			verify = true
			for _, oid := range args[i+1:] {
				if oid == "--" {
					break
				}
				if oid == r.genesis {
					verify = false
					continue
				}
				r.verified = append(r.verified, oid)
			}
		}
	}
	out, err := r.inner.RunGit(ctx, root, args...)
	if verify && r.bad && err == nil {
		var replaced strings.Builder
		for _, line := range strings.Split(string(out), "\n") {
			if fields := strings.Fields(line); len(fields) >= 2 {
				replaced.WriteString(fields[0] + " E\n")
			}
		}
		out = []byte(replaced.String())
	}
	return out, err
}

func sigCacheRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func sigCacheOpen(t *testing.T, opts Options, r *sigCacheRunner) *Ledger {
	t.Helper()
	if r.genesis == "" {
		out, err := r.inner.RunGit(context.Background(), opts.RepoDir, "rev-parse", genesisRef)
		if err != nil {
			t.Fatal(err)
		}
		r.genesis = strings.TrimSpace(string(out))
	}
	opts.Runner = r
	l, err := Open(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return l
}

func TestSigCacheWarmOpenAndIncremental(t *testing.T) {
	w := newWorld(t)
	l := w.create("ada", "c1")
	t.Cleanup(func() { _ = l.Close() })
	appendOne(t, l, "note", map[string]string{"text": "first"})
	syncOK(t, l)
	path := filepath.Join(l.opts.Dir, sigCacheFile)
	before := sigCacheRead(t, path)
	old := time.Unix(1_600_000_000, 0)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	r := &sigCacheRunner{inner: l.git.runner}
	fresh := sigCacheOpen(t, l.opts, r)
	if len(r.verified) != 0 || !reflect.DeepEqual(l.sigCache, fresh.sigCache) {
		t.Fatalf("warm Open verified %v or changed cache key set", r.verified)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(old) || !bytes.Equal(before, sigCacheRead(t, path)) {
		t.Fatal("cache hit changed disk cache")
	}
	// A second writer appends while fresh retains its once-loaded disk map.
	appendOne(t, l, "note", map[string]string{"text": "second"})
	syncOK(t, l)
	tip := refTip(t, l, l.ownRef())
	// Simulate an old binary that wrote the commit without a disk verdict.
	if err := os.WriteFile(path, before, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := fresh.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(r.verified, []string{tip}) {
		t.Fatalf("increment verified %v, want only %s", r.verified, tip)
	}
	after := sigCacheRead(t, path)
	if !bytes.HasPrefix(after, before) || bytes.Count(after, []byte(`"oid"`)) != bytes.Count(before, []byte(`"oid"`))+1 {
		t.Fatal("increment did not append exactly one row")
	}
	// Extra unreferenced disk rows must never enter sigCache.
	extra := strings.Repeat("a", 40)
	if err := appendSigCache(path, fresh.sigDiskDigest, map[string]sigInfo{extra: {state: sigUnsigned}}); err != nil {
		t.Fatal(err)
	}
	r.verified = nil
	next := sigCacheOpen(t, l.opts, r)
	if _, ok := next.sigCache[extra]; ok || len(r.verified) != 0 {
		t.Fatal("unreferenced disk entry leaked into memory")
	}
}

func TestSigCacheCanonicalSignersDigest(t *testing.T) {
	a := []byte("ada ssh-ed25519 abc\nbo ssh-ed25519 xyz\n")
	b := []byte("\nbo ssh-ed25519 xyz\nada ssh-ed25519 abc\nada ssh-ed25519 abc\n")
	if canonicalSignersDigest(a) != canonicalSignersDigest(b) {
		t.Fatal("order/duplicates changed signer digest")
	}
	if canonicalSignersDigest(a) == canonicalSignersDigest([]byte("ada ssh-ed25519 def\n")) {
		t.Fatal("different signer set shared digest")
	}
	w := newWorld(t)
	l := w.create("ada", "c1")
	defer l.Close()
	p, _ := json.Marshal(KeyPayload{Member: "ada", Key: l.pubKey})
	q, _ := json.Marshal(KeyPayload{Member: "bo", Key: l.pubKey})
	claims1 := map[string]*commitRec{"ada": {Lines: []lineRec{{Type: TypeMemberJoin, Payload: p}}}, "bo": {Lines: []lineRec{{Type: TypeMemberJoin, Payload: q}}}}
	claims2 := map[string]*commitRec{"bo": claims1["bo"], "ada": claims1["ada"]}
	want := canonicalSignersDigest(allowedSigners(Roles{}, nil, claims1))
	for range 30 {
		if got := canonicalSignersDigest(allowedSigners(Roles{}, nil, claims2)); got != want {
			t.Fatal("claims order changed digest")
		}
	}
}

func TestSigCacheRejectsBadAndRetries(t *testing.T) {
	w := newWorld(t)
	l := w.create("ada", "c1")
	defer l.Close()
	path := filepath.Join(l.opts.Dir, sigCacheFile)
	digest := canonicalSignersDigest(allowedSigners(l.genesis.roles, l.refCommitList(), l.claims))
	var seeded bytes.Buffer
	for oid := range l.sigCache {
		data, err := json.Marshal(sigCacheRecord{OID: oid, State: sigBad, Signers: digest})
		if err != nil {
			t.Fatal(err)
		}
		seeded.Write(data)
		seeded.WriteByte('\n')
	}
	if err := os.WriteFile(path, seeded.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	r := &sigCacheRunner{inner: l.git.runner, bad: true}
	bad := sigCacheOpen(t, l.opts, r)
	if len(r.verified) != len(l.sigCache) {
		t.Fatalf("seeded bad rows trusted: %v", r.verified)
	}
	for _, info := range bad.sigCache {
		if info.state != sigBad {
			t.Fatal("fixture did not produce E verdict")
		}
	}
	if !bytes.Equal(seeded.Bytes(), sigCacheRead(t, path)) {
		t.Fatal("E verdict was persisted")
	}
	r.bad = false
	r.verified = nil
	good := sigCacheOpen(t, l.opts, r)
	if len(r.verified) != len(l.sigCache) || !reflect.DeepEqual(good.sigCache, l.sigCache) {
		t.Fatal("bad/E verdict did not reverify live")
	}
}

func TestSigCacheSignerChangeCompactionAndCorruption(t *testing.T) {
	w := newWorld(t)
	l := w.create("ada", "c1")
	defer l.Close()
	path := filepath.Join(l.opts.Dir, sigCacheFile)
	before := sigCacheRead(t, path)
	bo := w.join("bo", "c1")
	defer bo.Close()
	// Enough obsolete lines to require compaction on the next miss write.
	if err := os.WriteFile(path, bytes.Repeat(before, 8), 0o600); err != nil {
		t.Fatal(err)
	}
	r := &sigCacheRunner{inner: l.git.runner}
	fresh := sigCacheOpen(t, l.opts, r)
	if len(r.verified) != len(fresh.sigCache) {
		t.Fatalf("changed signer digest reused old rows: %v", r.verified)
	}
	loaded, stale := loadSigCache(path, fresh.sigDiskDigest)
	if stale != 0 || len(loaded) != len(fresh.sigCache) {
		t.Fatalf("compacted cache = %d entries, %d stale", len(loaded), stale)
	}
	// Even stale-majority files stay unchanged when every requested OID hits.
	data := append(sigCacheRead(t, path), bytes.Repeat([]byte("corrupt\n"), len(loaded)+1)...)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	r.verified = nil
	sigCacheOpen(t, l.opts, r)
	if len(r.verified) != 0 || !bytes.Equal(data, sigCacheRead(t, path)) {
		t.Fatal("clean hit rewrote stale lines")
	}
	// Corrupt/truncated data falls back to live checks. The next append must
	// also be readable despite the unterminated corrupt tail.
	if err := os.WriteFile(path, []byte("bad\n{\"oid\":"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.verified = nil
	fixed := sigCacheOpen(t, l.opts, r)
	if len(r.verified) != len(fixed.sigCache) {
		t.Fatal("corruption did not fall back to live verification")
	}
	r.verified = nil
	sigCacheOpen(t, l.opts, r)
	if len(r.verified) != 0 {
		t.Fatal("recovered cache could not be reused")
	}
	// A cache I/O failure is best effort and never fails Open.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	r.verified = nil
	sigCacheOpen(t, l.opts, r)
	if len(r.verified) == 0 {
		t.Fatal("unreadable cache did not use live verification")
	}
}

func TestSigCacheCompactionPreservesConcurrentAppends(t *testing.T) {
	path := filepath.Join(t.TempDir(), sigCacheFile)
	digest := canonicalSignersDigest([]byte("signers"))
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	local := map[string]sigInfo{a: {state: sigUnsigned}}
	if err := appendSigCache(path, digest, local); err != nil {
		t.Fatal(err)
	}
	// Another instance appended after this Ledger last loaded its map.
	if err := appendSigCache(path, digest, map[string]sigInfo{b: {state: sigGood, fp: "SHA256:b"}}); err != nil {
		t.Fatal(err)
	}
	if err := compactSigCache(path, digest, local); err != nil {
		t.Fatal(err)
	}
	got, stale := loadSigCache(path, digest)
	if len(got) != 2 || stale != 0 {
		t.Fatalf("compaction lost concurrent row: %v stale=%d", got, stale)
	}
	tmp, err := os.ReadDir(filepath.Join(filepath.Dir(path), "tmp"))
	if err != nil || len(tmp) != 0 {
		t.Fatalf("temp cleanup: %v %v", tmp, err)
	}
}

func TestSigCacheLoadValidation(t *testing.T) {
	path := filepath.Join(t.TempDir(), sigCacheFile)
	digest := "current"
	oid := strings.Repeat("c", 40)
	rows := []sigCacheRecord{
		{OID: oid, State: sigGood, FP: "SHA256:good", Signers: digest},
		{OID: strings.Repeat("d", 40), State: sigUnsigned, Signers: digest},
		{OID: strings.Repeat("e", 40), State: sigBad, Signers: digest},
		{OID: strings.Repeat("f", 40), State: sigGood, FP: "bad", Signers: digest},
		{OID: "invalid", State: sigUnsigned, Signers: digest},
		{OID: oid, State: sigUnsigned, Signers: "old"},
	}
	var data bytes.Buffer
	for _, row := range rows {
		_ = json.NewEncoder(&data).Encode(row)
	}
	data.WriteString("{\"oid\":")
	if err := os.WriteFile(path, data.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	got, stale := loadSigCache(path, digest)
	if len(got) != 2 || stale != 5 || got[oid].state != sigGood {
		t.Fatalf("loaded %v stale=%d", got, stale)
	}
}

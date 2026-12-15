package wsmeta

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func generatedPathFixture(t *testing.T) (*Store, *time.Time) {
	t.Helper()
	now := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	opts := testOpts()
	opts.Now = func() time.Time { return now }
	return openTest(t, t.TempDir(), opts), &now
}

func generatedPathBatch(prefix string, count int) []GeneratedPathGrant {
	batch := make([]GeneratedPathGrant, 0, count)
	for i := 0; i < count; i++ {
		batch = append(batch, generatedPathGrant(fmt.Sprintf("%s/%03d", prefix, i)))
	}
	return batch
}

func generatedPathGrant(path string) GeneratedPathGrant {
	return GeneratedPathGrant{Path: path, Kind: "report", ID: wsstate.FileID{Index: 1}}
}

func grantGeneratedPaths(t *testing.T, s *Store, session string, grants ...GeneratedPathGrant) []GeneratedPathKey {
	t.Helper()
	keys, err := s.GrantGeneratedPaths(context.Background(), session, grants)
	if err != nil {
		t.Fatal(err)
	}
	return keys
}

func consumeGeneratedPath(t *testing.T, s *Store, session, path string, want error) GeneratedPathGrant {
	t.Helper()
	g, err := s.ConsumeGeneratedPath(context.Background(), GeneratedPathKey{SessionKey: session, Path: path})
	if !errors.Is(err, want) {
		t.Fatalf("consume %q/%q: %v, want %v", session, path, err, want)
	}
	return g
}

func TestGeneratedPathRestartIdentityAndExactKey(t *testing.T) {
	s, _ := generatedPathFixture(t)
	for _, g := range []GeneratedPathGrant{
		{Path: "/high", Kind: "review", ID: wsstate.FileID{Volume: 1<<63 + 7, Index: ^uint64(0)}},
		{Path: "/zero-volume", Kind: "prompt", ID: wsstate.FileID{Index: 1 << 63}},
	} {
		grantGeneratedPaths(t, s, "owner", g)
	}
	grantGeneratedPaths(t, s, "owner", GeneratedPathGrant{Path: "/invalid", Kind: "report"})
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openTest(t, s.dir, s.opts)
	consumeGeneratedPath(t, s, "other", "/high", ErrGeneratedPathMissing)
	consumeGeneratedPath(t, s, "owner", "/./high", ErrGeneratedPathMissing)
	consumeGeneratedPath(t, s, "owner", "/invalid", ErrGeneratedPathMissing)
	for _, want := range []GeneratedPathGrant{
		{Path: "/high", Kind: "review", ID: wsstate.FileID{Volume: 1<<63 + 7, Index: ^uint64(0)}},
		{Path: "/zero-volume", Kind: "prompt", ID: wsstate.FileID{Index: 1 << 63}},
	} {
		if got := consumeGeneratedPath(t, s, "owner", want.Path, nil); got != want {
			t.Fatalf("got %+v, want %+v", got, want)
		}
		consumeGeneratedPath(t, s, "owner", want.Path, ErrGeneratedPathConsumed)
	}
}

func TestGeneratedPathSchemaOneAndReimportPreservation(t *testing.T) {
	if SchemaVersion != 1 {
		t.Fatalf("schema version = %d", SchemaVersion)
	}
	for _, table := range keyedTables {
		if table == "generated_path_grants" {
			t.Fatal("runtime grants must survive legacy reimport")
		}
	}
	s, _ := generatedPathFixture(t)
	g := generatedPathGrant("/persist")
	grantGeneratedPaths(t, s, "owner", g)
	// Commit replaces the imported tables and must leave runtime grants intact.
	if _, err := s.Commit(context.Background(), testCommit()); err != nil {
		t.Fatal(err)
	}
	if got := consumeGeneratedPath(t, s, "owner", g.Path, nil); got != g {
		t.Fatalf("grant after import = %+v", got)
	}
}

func TestGeneratedPathExpiryBoundaryWithoutPrune(t *testing.T) {
	s, now := generatedPathFixture(t)
	grantGeneratedPaths(t, s, "owner", generatedPathGrant("/before"), generatedPathGrant("/boundary"), generatedPathGrant("/consumed"))
	consumeGeneratedPath(t, s, "owner", "/consumed", nil)
	*now = now.Add(GeneratedPathGrantTTL - time.Nanosecond)
	consumeGeneratedPath(t, s, "owner", "/before", nil)
	*now = now.Add(time.Nanosecond)
	consumeGeneratedPath(t, s, "owner", "/boundary", ErrGeneratedPathMissing)
	consumeGeneratedPath(t, s, "owner", "/consumed", ErrGeneratedPathMissing)
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM generated_path_grants").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 3 {
		t.Fatalf("expiry check pruned rows: count %d", count)
	}
}

func TestGeneratedPathSessionCapAndOversizedOrder(t *testing.T) {
	s, now := generatedPathFixture(t)
	grantGeneratedPaths(t, s, "other", generatedPathGrant("/protected"))
	var batch []GeneratedPathGrant
	for i := 0; i < 70; i++ {
		batch = append(batch, generatedPathGrant(fmt.Sprintf("/%03d", i)))
	}
	// Invalid trailing input cannot displace an eligible reservation; the last
	// duplicate supplies metadata without consuming a second capacity slot.
	batch = append(batch, GeneratedPathGrant{Path: "/invalid", Kind: "report"})
	replacement := generatedPathGrant("/069")
	replacement.Kind = "prompt"
	batch = append(batch, replacement)
	grantGeneratedPaths(t, s, "owner", batch...)
	for i := 0; i < 6; i++ {
		consumeGeneratedPath(t, s, "owner", fmt.Sprintf("/%03d", i), ErrGeneratedPathMissing)
	}
	*now = now.Add(time.Second)
	evicted := grantGeneratedPaths(t, s, "owner", generatedPathGrant("/new"))
	if !reflect.DeepEqual(evicted, []GeneratedPathKey{{SessionKey: "owner", Path: "/006"}}) {
		t.Fatalf("evictions = %+v", evicted)
	}
	for i := 7; i < 70; i++ {
		got := consumeGeneratedPath(t, s, "owner", fmt.Sprintf("/%03d", i), nil)
		if i == 69 && got != replacement {
			t.Fatalf("duplicate metadata = %+v", got)
		}
	}
	consumeGeneratedPath(t, s, "owner", "/new", nil)
	consumeGeneratedPath(t, s, "other", "/protected", nil)
}

func TestGeneratedPathTombstonePriorityAndRegrant(t *testing.T) {
	s, now := generatedPathFixture(t)
	var batch []GeneratedPathGrant
	for i := 0; i < 64; i++ {
		batch = append(batch, generatedPathGrant(fmt.Sprintf("/%03d", i)))
	}
	grantGeneratedPaths(t, s, "owner", batch...)
	consumeGeneratedPath(t, s, "owner", "/063", nil)
	*now = now.Add(time.Second)
	evicted := grantGeneratedPaths(t, s, "owner", generatedPathGrant("/new"))
	if !reflect.DeepEqual(evicted, []GeneratedPathKey{{SessionKey: "owner", Path: "/063"}}) {
		t.Fatalf("tombstone eviction = %+v", evicted)
	}
	consumeGeneratedPath(t, s, "owner", "/000", nil)
	renewed := generatedPathGrant("/000")
	renewed.ID.Index = 42
	*now = now.Add(time.Second)
	if keys := grantGeneratedPaths(t, s, "owner", renewed); len(keys) != 0 {
		t.Fatalf("regrant evicted %+v", keys)
	}
	if got := consumeGeneratedPath(t, s, "owner", "/000", nil); got != renewed {
		t.Fatalf("renewal = %+v", got)
	}
	consumeGeneratedPath(t, s, "owner", "/000", ErrGeneratedPathConsumed)
}

func TestGeneratedPathPruneBoundAndCoveringIndexes(t *testing.T) {
	s, now := generatedPathFixture(t)
	for i := 0; i < 3; i++ {
		grantGeneratedPaths(t, s, fmt.Sprint(i), generatedPathBatch("", 64)...)
	}
	*now = now.Add(GeneratedPathGrantTTL)
	keys := grantGeneratedPaths(t, s, "fresh", generatedPathGrant("/fresh"))
	if len(keys) != 128 {
		t.Fatalf("pruned %d rows, want 128", len(keys))
	}
	seen := make(map[GeneratedPathKey]bool)
	for _, key := range keys {
		if key.SessionKey == "fresh" || seen[key] {
			t.Fatalf("invalid prune key %+v", key)
		}
		seen[key] = true
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM generated_path_grants WHERE expires_at<=?", now.UnixNano()).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 64 {
		t.Fatalf("expired rows remaining = %d", count)
	}
	for _, tc := range []struct {
		query, index string
		args         []any
	}{
		{"SELECT session_key, path FROM generated_path_grants WHERE session_key=? ORDER BY consumed DESC, created_at ASC, path ASC LIMIT ?", "generated_path_grants_session", []any{"0", 1}},
		{"SELECT session_key, path FROM generated_path_grants WHERE expires_at<=? ORDER BY expires_at, session_key, path LIMIT ?", "generated_path_grants_expiry", []any{now.UnixNano(), 128}},
	} {
		rows, err := s.db.Query("EXPLAIN QUERY PLAN "+tc.query, tc.args...)
		if err != nil {
			t.Fatal(err)
		}
		var details []string
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				rows.Close()
				t.Fatal(err)
			}
			details = append(details, detail)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			t.Fatal(err)
		}
		plan := strings.Join(details, "; ")
		if !strings.Contains(plan, "USING COVERING INDEX "+tc.index) || strings.Contains(plan, "SCAN") || strings.Contains(plan, "TEMP B-TREE") {
			t.Fatalf("unbounded candidate query plan: %s", plan)
		}
	}
	consumeGeneratedPath(t, s, "fresh", "/fresh", nil)
}

func TestGeneratedPathSharedExpiryBudgetAcrossCapAndPrune(t *testing.T) {
	t.Run("combined-all-expired", func(t *testing.T) {
		s, now := generatedPathFixture(t)
		for i := 0; i < 3; i++ {
			grantGeneratedPaths(t, s, fmt.Sprint(i), generatedPathBatch("", 64)...)
		}
		*now = now.Add(GeneratedPathGrantTTL)
		fresh := generatedPathBatch("/fresh", 64)
		keys := grantGeneratedPaths(t, s, "0", fresh...)
		if len(keys) != 128 {
			t.Fatalf("removed %d rows, want 128", len(keys))
		}
		seen := make(map[GeneratedPathKey]bool, len(keys))
		for _, key := range keys {
			if strings.HasPrefix(key.Path, "/fresh/") || seen[key] {
				t.Fatalf("unexpected removal key %+v", key)
			}
			seen[key] = true
		}
		var expiredLeft int
		if err := s.db.QueryRow("SELECT count(*) FROM generated_path_grants WHERE expires_at<=?", now.UnixNano()).Scan(&expiredLeft); err != nil {
			t.Fatal(err)
		}
		if expiredLeft != 64 {
			t.Fatalf("expired rows remaining = %d, want 64", expiredLeft)
		}
		for _, g := range fresh {
			consumeGeneratedPath(t, s, "0", g.Path, nil)
		}
	})

	t.Run("mixed-live-and-expired-cap-victims", func(t *testing.T) {
		s, now := generatedPathFixture(t)
		grantGeneratedPaths(t, s, "0", generatedPathBatch("/exp", 32)...)
		grantGeneratedPaths(t, s, "1", generatedPathBatch("", 64)...)
		grantGeneratedPaths(t, s, "2", generatedPathBatch("", 64)...)
		*now = now.Add(time.Hour)
		grantGeneratedPaths(t, s, "0", generatedPathBatch("/live", 32)...)
		*now = now.Add(GeneratedPathGrantTTL - time.Hour)
		fresh := generatedPathBatch("/fresh", 64)
		keys := grantGeneratedPaths(t, s, "0", fresh...)
		// 64 cap victims from session "0" (32 expired + 32 live) + 96 pruned from "1"/"2" = 160 total,
		// capping total expired removals at 128 and leaving 32 expired rows.
		if len(keys) != 160 {
			t.Fatalf("removed %d rows, want 160", len(keys))
		}
		seen := make(map[GeneratedPathKey]bool, len(keys))
		for _, key := range keys {
			if strings.HasPrefix(key.Path, "/fresh/") || seen[key] {
				t.Fatalf("unexpected removal key %+v", key)
			}
			seen[key] = true
		}
		var expiredLeft int
		if err := s.db.QueryRow("SELECT count(*) FROM generated_path_grants WHERE expires_at<=?", now.UnixNano()).Scan(&expiredLeft); err != nil {
			t.Fatal(err)
		}
		if expiredLeft != 32 {
			t.Fatalf("expired rows remaining = %d, want 32", expiredLeft)
		}
		for _, g := range fresh {
			consumeGeneratedPath(t, s, "0", g.Path, nil)
		}
	})
}

func TestGeneratedPathFailedTransactionRollsBack(t *testing.T) {
	s, _ := generatedPathFixture(t)
	grantGeneratedPaths(t, s, "owner", generatedPathGrant("/existing"))
	injected := errors.New("injected commit failure")
	s.opts.Fault = func(stage string) error {
		if stage == "before-commit" {
			return injected
		}
		return nil
	}
	keys, err := s.GrantGeneratedPaths(context.Background(), "owner", []GeneratedPathGrant{generatedPathGrant("/new")})
	if !errors.Is(err, injected) || len(keys) != 0 {
		t.Fatalf("failed grant = %+v, %v", keys, err)
	}
	if _, err := s.ConsumeGeneratedPath(context.Background(), GeneratedPathKey{SessionKey: "owner", Path: "/existing"}); !errors.Is(err, injected) {
		t.Fatalf("failed consume = %v", err)
	}
	s.opts.Fault = nil
	consumeGeneratedPath(t, s, "owner", "/new", ErrGeneratedPathMissing)
	consumeGeneratedPath(t, s, "owner", "/existing", nil)
}

func TestGeneratedPathConcurrentConditionalClaim(t *testing.T) {
	s, _ := generatedPathFixture(t)
	grantGeneratedPaths(t, s, "owner", generatedPathGrant("/claim"))
	const workers = 8
	results := make(chan error, workers)
	done := make(chan struct{})
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := s.ConsumeGeneratedPath(context.Background(), GeneratedPathKey{SessionKey: "owner", Path: "/claim"})
			results <- err
		}()
	}
	go func() { wg.Wait(); close(results); close(done) }()
	close(start)
	wstestutil.WaitSignal(t, "all conditional claims complete", done)
	wins := 0
	for err := range results {
		if err == nil {
			wins++
		} else if !errors.Is(err, ErrGeneratedPathConsumed) {
			t.Fatalf("claim error: %v", err)
		}
	}
	if wins != 1 {
		t.Fatalf("successful claims = %d", wins)
	}
}

func TestGeneratedPathAdditivePriorSchemaWriter(t *testing.T) {
	current := schema
	prior := make([]string, 0, len(current)-3)
	for _, stmt := range current {
		if stmt != generatedPathGrantsSchema && stmt != generatedPathGrantsSessionIndex && stmt != generatedPathGrantsExpiryIndex {
			prior = append(prior, stmt)
		}
	}
	if len(prior) != len(current)-3 {
		t.Fatal("fixture must remove exactly the grant table and two indexes")
	}
	defer func() { schema = current }()
	dir := t.TempDir()
	opts := testOpts()
	opts.Now = func() time.Time { return time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC) }
	closeStore := func(s *Store) {
		t.Helper()
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
	schema = prior
	old := openTest(t, dir, opts)
	if _, err := old.Commit(context.Background(), testCommit()); err != nil {
		t.Fatal(err)
	}
	closeStore(old)
	schema = current
	upgraded := openTest(t, dir, opts)
	g := generatedPathGrant("/additive")
	grantGeneratedPaths(t, upgraded, "owner", g)
	closeStore(upgraded)
	schema = prior
	old = openTest(t, dir, opts)
	if err := old.RecordHarnessTokenUsage(context.Background(), 1796083200000, "codex", "default", "model", 1, 2, 3, 4, 1, 0); err != nil {
		t.Fatal(err)
	}
	closeStore(old)
	schema = current
	upgraded = openTest(t, dir, opts)
	if got := consumeGeneratedPath(t, upgraded, "owner", g.Path, nil); got != g {
		t.Fatalf("grant after old writer = %+v", got)
	}
}

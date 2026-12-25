package wscodeindex

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	grammarruntime "github.com/odvcencio/gotreesitter/grammars/wsruntime"
)

const usageSQLFixture = "SELECT TgCall();\n"

func warmUsageSQLLease(t *testing.T, h *managerHarness, opts Options) int {
	t.Helper()
	lang, release, status, err := h.m.grammarLoader().lease(context.Background(), opts, sqlGrammarName)
	if lang == nil || status != "" || err != nil {
		t.Fatalf("warm SQL lease: lang=%v status=%q err=%v", lang != nil, status, err)
	}
	release()
	if n := sqlLeases(); n == 0 {
		t.Fatal("warm SQL lease did not leave the loader residency entry held")
	} else {
		return n
	}
	return 0
}

func TestSearchUsageReleasesGrammarLeases(t *testing.T) {
	requireNoSQLLease(t)
	h := newUsageHarness(t, "sql", "go")
	repo := newGitRepo(t, map[string]string{
		"a.sql": usageSQLFixture,
		"b.go":  "package p\n\nfunc f() { TgCall() }\n",
		"c.go":  "package p\n\nfunc g() { TgCall() }\n",
	})
	opts := h.usageOpts(repo)
	q := Query{Pattern: "TgCall", Kinds: []string{KindPossibleCall}, Limit: 100}
	baseline := warmUsageSQLLease(t, h, opts)

	t.Run("complete", func(t *testing.T) {
		res, err := h.m.SearchUsage(context.Background(), opts, q, true)
		if err != nil {
			t.Fatalf("SearchUsage: %v", err)
		}
		assertStrings(t, "SQL rows", usageLines(res), "a.sql:1 possible_call t1 TgCall syntactic-call", "b.go:3 possible_call t1 TgCall syntactic-call", "c.go:3 possible_call t1 TgCall syntactic-call")
		if got := sqlLeases(); got != baseline {
			t.Fatalf("SQL leases after complete search = %d, want baseline %d", got, baseline)
		}
	})

	t.Run("early exit", func(t *testing.T) {
		res, err := h.m.SearchUsage(context.Background(), opts, Query{Pattern: "TgCall", Kinds: []string{KindPossibleCall}, Limit: 1}, true)
		if err != nil {
			t.Fatalf("SearchUsage: %v", err)
		}
		if len(res.Notes) == 0 || !LowerBoundNote(res.Notes[0]) {
			t.Fatalf("early-exit notes = %q", res.Notes)
		}
		if got := sqlLeases(); got != baseline {
			t.Fatalf("SQL leases after early-exit search = %d, want baseline %d", got, baseline)
		}
	})

	t.Run("canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var parsed atomic.Bool
		ctx = withParseHook(ctx, func(rel string) {
			if rel == "a.sql" {
				parsed.Store(true)
				cancel()
			}
		})
		if _, err := h.m.SearchUsage(ctx, opts, q, true); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled SearchUsage: %v", err)
		}
		if !parsed.Load() {
			t.Fatal("canceled search did not reach the SQL parse boundary")
		}
		if got := sqlLeases(); got != baseline {
			t.Fatalf("SQL leases after canceled search = %d, want baseline %d", got, baseline)
		}
	})
}

func TestSearchUsageSQLBusyDegradesToText(t *testing.T) {
	requireNoSQLLease(t)
	moduleDir, _ := pinnedGrammarModule(t)
	orig := pinnedGrammarBlob(t, moduleDir, sqlGrammarName)
	other := regzipped(t, orig)
	if _, err := grammarruntime.DecodeAndCertifyLanguageBlob(sqlGrammarName, other); err != nil {
		t.Fatalf("recompressed SQL blob does not decode: %v", err)
	}

	holder, _ := offlineLoader(t, map[string][]byte{sqlGrammarName: other})
	holdOpts := Options{LocalDir: writeBlob(t, sqlGrammarName, other)}
	lang, release, status, err := holder.lease(context.Background(), holdOpts, sqlGrammarName)
	if lang == nil || status != "" || err != nil {
		release()
		holder.close()
		t.Fatalf("holder SQL lease: lang=%v status=%q err=%v", lang != nil, status, err)
	}
	release()
	t.Cleanup(holder.close)

	h := newUsageHarness(t, sqlGrammarName, "go")
	repo := newGitRepo(t, map[string]string{
		"a.sql": usageSQLFixture,
		"z.go":  "package p\n\nfunc f() { TgCall() }\n",
	})
	res, err := h.m.SearchUsage(context.Background(), h.usageOpts(repo), Query{Pattern: "TgCall", Kinds: []string{KindPossibleCall}, Limit: 100}, true)
	if err != nil {
		t.Fatalf("SearchUsage while SQL is busy: %v", err)
	}
	if res.Status != grammarPartial {
		t.Fatalf("status = %q, want %q; notes = %q", res.Status, grammarPartial, res.Notes)
	}
	if want := "grammar partial for sql: 1 candidate files left to text search"; !containsString(res.Notes, want) {
		t.Fatalf("notes = %q, want %q", res.Notes, want)
	}
	assertStrings(t, "other-language rows", usageLines(res), "z.go:3 possible_call t1 TgCall syntactic-call")
	for _, row := range res.Rows {
		if row.Path == "a.sql" && row.Tier <= 2 {
			t.Fatalf("busy SQL file produced a Tier %d row: %+v", row.Tier, row)
		}
	}
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if strings.Contains(value, want) {
			return true
		}
	}
	return false
}

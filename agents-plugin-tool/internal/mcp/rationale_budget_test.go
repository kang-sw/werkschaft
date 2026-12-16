package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdo"
	"github.com/kang-sw/devenv/internal/wsrationale"
)

func TestDoRationaleSharedPathBudget(t *testing.T) {
	useLeadProfile(t)
	root := t.TempDir()
	initGit(t, root)
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))

	// A single commit stays together at limit=1. The repeated paths
	// alone exceed 4 MiB. A query selects a smaller group for exact fits.
	const shared, matches = 1024, 8
	files := map[string]string{}
	for i := 0; i < 64; i++ {
		files[fmt.Sprintf("src/%080d.go", i)] = "package src\n"
	}
	message := "shared <&>\n\n## AI Context\n" + strings.Repeat("- shared\n", shared) +
		strings.Repeat("- boundary 界 \"quoted\" \\ <&>\n", matches)
	commitDated(t, root, "2026-01-01", message, files)
	s := NewServer(root, "test")
	t.Cleanup(s.Close)
	key, err := s.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}

	dispatch := func(t *testing.T, query string, max int, wantMarshal bool) (response, int) {
		t.Helper()
		var calls, probes int
		var marshaled bool
		ctx := context.WithValue(doBudgetCtx(max), rationaleJSONObserverKey{}, func(records int, marshaling bool) {
			calls++
			probes, marshaled = records, marshaling
		})
		args := map[string]any{"session_key": key, "detail": "full", "format": "json", "limit": 1, "query": query}
		resp := s.handleRationaleQuery(ctx, json.RawMessage("1"), args, nil)
		if calls != 1 || marshaled != wantMarshal {
			t.Fatalf("observer calls=%d, probes=%d, marshaling=%v, want one call with marshaling=%v", calls, probes, marshaled, wantMarshal)
		}
		return resp, probes
	}

	// The only text on failure must be the ceiling error. A bounded probe
	// may report an unknown size even when the last byte tipped it over.
	checkExceeded := func(t *testing.T, resp response, max, size int) {
		t.Helper()
		budget := wsdo.CallBudget{MaxPayloadBytes: max}
		const advice = "limit, paths, or a narrower query"
		got := doResponseText(resp)
		if !responseIsError(resp) || (got != budget.Exceeded("rationale.query", -1, advice).Error() &&
			got != budget.Exceeded("rationale.query", size, advice).Error()) {
			t.Fatalf("want only the ceiling error, got error=%v, %.300q", responseIsError(resp), got)
		}
	}

	t.Run("cutoff", func(t *testing.T) {
		resp, probes := dispatch(t, "", 0, false)
		checkExceeded(t, resp, wsdo.DefaultCallPayloadBytes, -1)
		if probes <= 1 || probes >= shared+matches {
			t.Fatalf("probed %d of %d records, want cutoff inside the group", probes, shared+matches)
		}
		t.Logf("4 MiB cutoff after %d of %d records, no full marshal", probes, shared+matches)
	})

	res, err := wsrationale.Query(context.Background(), nil, root, wsrationale.Options{Detail: wsrationale.DetailFull, Limit: 1, Query: "boundary"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Threads) != 1 || len(res.Threads[0].Records) != matches || len(res.Threads[0].Paths) != len(files) {
		t.Fatal("expected all matching bullets and paths in one thread")
	}
	want := wsrationale.FormatJSON(res) + "\n"
	t.Run("exactFit", func(t *testing.T) {
		resp, probes := dispatch(t, "boundary", len(want), true)
		if got := doResponseText(resp); responseIsError(resp) || probes != matches || got != want {
			t.Fatalf("error=%v, probes=%d, got %d bytes, want all %d records in %d identical bytes", responseIsError(resp), probes, len(got), matches, len(want))
		}
	})
	t.Run("newlineOver", func(t *testing.T) {
		max := len(want) - 1
		resp, probes := dispatch(t, "boundary", max, false)
		checkExceeded(t, resp, max, len(want))
		if probes != matches {
			t.Fatalf("probed %d records, want %d including the first overflow", probes, matches)
		}
	})
}

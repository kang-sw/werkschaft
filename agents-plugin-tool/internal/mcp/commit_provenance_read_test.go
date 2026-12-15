package mcp

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdostate"
	"github.com/kang-sw/devenv/internal/wsprovenance"
)

func TestReadProvenanceTools(t *testing.T) {
	root := t.TempDir()
	initGit(t, root)
	mustWrite(t, root, "seed", "seed")
	runGit(t, root, "add", "seed")
	runGit(t, root, "commit", "-m", "seed\n\n## AI Context\n- widget decision")
	sha := strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "HEAD")))
	f := newCommitProvenanceFixture(t, root)
	want := f.want
	want.Kind = "commit"
	want.Branch = "test"
	want.CreatedAt = "2026-12-10T00:00:00Z"
	store, err := f.s.doStateStores().GetOrOpen(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.RecordCommitProvenance(context.Background(), sha, want); err != nil {
		t.Fatal(err)
	}
	original := readCommitProvenance
	defer func() { readCommitProvenance = original }()
	for _, present := range []bool{true, false} {
		for _, tool := range []string{"git.log", "rationale.query"} {
			for _, format := range []string{"json", "text"} {
				calls := 0
				readCommitProvenance = func(ctx context.Context, r *wsdostate.DoStateStores, dir string, shas []string) (map[string]wsprovenance.Provenance, error) {
					calls++
					if !reflect.DeepEqual(shas, []string{sha}) {
						t.Fatalf("SHA batch %v", shas)
					}
					if r.Existing(dir) != store {
						t.Fatal("held store not reused")
					}
					if !present {
						return nil, nil
					}
					return original(ctx, r, dir, shas)
				}
				args := map[string]any{"session_key": f.key, "format": format}
				if tool == "rationale.query" {
					compact := toolText(t, callToolOnce(t, f.s, 2, tool, args))
					if calls != 0 || strings.Contains(compact, "provenance") {
						t.Fatalf("compact queried provenance: calls=%d output=%s", calls, compact)
					}
					args["detail"] = "full"
				}
				text := toolText(t, callToolOnce(t, f.s, 2, tool, args))
				if calls != 1 {
					t.Fatalf("%s calls=%d", tool, calls)
				}
				if strings.Contains(text, "provenance") != present {
					t.Fatalf("%s %s: %s", tool, format, text)
				}
				if present {
					if format == "json" {
						for _, v := range []string{want.Harness, want.Model, want.Provider, want.Effort, want.Tier, want.Playbook, want.WT, want.ReplyID, want.Branch, want.Kind, want.CreatedAt} {
							if !strings.Contains(text, v) {
								t.Fatalf("missing %q: %s", v, text)
							}
						}
					} else if !strings.Contains(text, "provenance: harness=") {
						t.Fatal(text)
					}
				}
			}
		}
	}
}

func TestReadProvenanceMissingAndLegacy(t *testing.T) {
	t.Parallel()

	for _, legacy := range []bool{false, true} {
		t.Run(map[bool]string{false: "missing", true: "legacy"}[legacy], func(t *testing.T) {
			root := t.TempDir()
			initGit(t, root)
			f := newCommitProvenanceFixture(t, root)
			if legacy {
				store, err := wsdostate.Open(f.dir, wsdostate.Options{})
				if err != nil {
					t.Fatal(err)
				}
				store.Close()
				db, err := sql.Open("sqlite", filepath.Join(f.dir, wsdostate.DBName))
				if err != nil {
					t.Fatal(err)
				}
				if _, err = db.Exec("DROP TABLE commit_provenance"); err != nil {
					t.Fatal(err)
				}
				db.Close()
			}
			rows := f.s.lookupCommitProvenance(context.Background(), f.root, []string{"sha"})
			if len(rows) != 0 {
				t.Fatal(rows)
			}
			if f.s.existingDoStateStores() != nil {
				t.Fatal("read allocated registry")
			}
			if !legacy {
				if _, err := os.Stat(f.dir); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("created state directory: %v", err)
				}
			}
		})
	}
}

func TestReadProvenanceFailureIsBestEffort(t *testing.T) {
	root := t.TempDir()
	initGit(t, root)
	f := newCommitProvenanceFixture(t, root)
	original := readCommitProvenance
	defer func() { readCommitProvenance = original }()
	readCommitProvenance = func(context.Context, *wsdostate.DoStateStores, string, []string) (map[string]wsprovenance.Provenance, error) {
		return nil, errors.New("fixture")
	}
	if got := f.s.lookupCommitProvenance(context.Background(), f.root, []string{"sha"}); len(got) != 0 {
		t.Fatal(got)
	}
}

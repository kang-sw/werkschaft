package mcp

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdostate"
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsprovenance"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type commitProvenanceFixture struct {
	s    *Server
	root string
	key  string
	dir  string
	diag *bytes.Buffer
	want wsprovenance.Provenance
}

func newCommitProvenanceFixture(t *testing.T, root string) *commitProvenanceFixture {
	t.Helper()
	// Per-test cache/config roots reach the Server through its connection
	// environment (stateOptions, configOptions and the daemon lookup read
	// Server.environ), so tests on this fixture may run under t.Parallel().
	// TestMain already scrubs inherited WS_* (the old useLeadProfile).
	root = canonicalRootForTest(t, root)
	diag := new(bytes.Buffer)
	env := parallelTestEnv(t, "WS_CACHE_HOME="+t.TempDir(), "WS_CONFIG_HOME="+t.TempDir())
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Diag: diag, Env: env})
	t.Cleanup(s.Close)
	s.debug = &debugRing{logPath: func() string { return "" }}
	key, err := s.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	rec := wsagent.Record{
		WSKey: key, ReplyID: wsmailbox.ReplyID(key), Backend: "codex",
		Model: "fixture-model", Provider: "fixture-provider", Effort: "high",
		Tier: "implementer:medium", Playbook: "delegate-implementer",
	}
	s.recordReader = newTestRecordReader(rec)
	now := time.Date(2026, 12, 10, 18, 30, 0, 0, time.FixedZone("fixture", 9*60*60))
	s.sessions.now = func() time.Time { return now }
	dir, err := wsstate.CloneProjectDir(s.stateOptions(), root)
	if err != nil {
		t.Fatal(err)
	}
	wt, err := wsstate.WorktreeHash(s.stateOptions(), root)
	if err != nil {
		t.Fatal(err)
	}
	return &commitProvenanceFixture{s: s, root: root, key: key, dir: dir, diag: diag, want: wsprovenance.Provenance{
		Harness: rec.Backend, Model: rec.Model, Provider: rec.Provider,
		Effort: rec.Effort, Tier: rec.Tier, Playbook: rec.Playbook,
		ReplyID: rec.ReplyID, WT: wt, CreatedAt: now.UTC().Format(time.RFC3339),
	}}
}

func (f *commitProvenanceFixture) commitArgs(branch, path, format string) map[string]any {
	return map[string]any{
		"session_key": f.key, "expected_branch": branch,
		"paths": []any{path}, "title": "test: provenance",
		"ai_context": []any{"Record caller provenance independently of Git messages."},
		"format":     format,
	}
}

func (f *commitProvenanceFixture) commit(t *testing.T, branch, path, format string) string {
	t.Helper()
	resp := f.s.handleGitCommit(context.Background(), json.RawMessage("1"), f.commitArgs(branch, path, format), nil)
	provisioningResponseOK(t, "provenance commit", resp)
	sha := strings.TrimSpace(string(runGitOutput(t, f.root, "rev-parse", "HEAD")))
	// Compare the full response with the normal Git result, including text
	// session hints. A provenance failure must never add a tool warning.
	result := wsgit.CommitResult{Hash: sha, Paths: []string{path}, Title: "test: provenance"}
	var expected response
	if format == "json" {
		expected = toolJSONResponse(json.RawMessage("1"), result, nil)
	} else {
		expected = toolTextResponse(json.RawMessage("1"), appendSessionKeyTip(formatGitCommit(result), f.key), nil)
	}
	if !reflect.DeepEqual(resp, expected) {
		t.Fatalf("provenance changed the commit response:\ngot %+v\nwant %+v", resp, expected)
	}
	f.requireTrailer(t, f.s.commitProvenanceMode(f.key) != commitProvenanceOff)
	return sha
}

func (f *commitProvenanceFixture) merge(t *testing.T, branch, strategy, format string) implMergeResult {
	t.Helper()
	resp := f.s.handleGitMerge(context.Background(), json.RawMessage("1"), map[string]any{
		"session_key": f.key, "branch": branch, "target": "develop",
		"strategy": strategy, "title": "test: provenance merge",
		"ai_context": []any{"Record the tool that creates the commit."}, "format": format,
	}, nil)
	text := provisioningResponseOK(t, "provenance merge", resp)
	var result implMergeResult
	if format == "json" {
		if err := json.Unmarshal([]byte(text), &result); err != nil {
			t.Fatal(err)
		}
	} else {
		if !strings.Contains(text, "merged") {
			t.Fatalf("merge text: %s", text)
		}
		result.Status, result.Target = "merged", "develop"
		result.Commit = strings.TrimSpace(string(runGitOutput(t, f.root, "rev-parse", "HEAD")))
	}
	return result
}

func provenanceTestDB(t *testing.T, dir string) *sql.DB {
	t.Helper()
	path := filepath.ToSlash(filepath.Join(dir, wsdostate.DBName))
	// A drive path needs a leading slash: file://C:/... treats C: as a host.
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	u := url.URL{Scheme: "file", Path: path}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	return db
}

func (f *commitProvenanceFixture) rows(t *testing.T, shas ...string) map[string]wsprovenance.Provenance {
	t.Helper()
	got, err := wsdostate.ReadCommitProvenance(context.Background(), f.s.doStateStores(), f.dir, shas)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func (f *commitProvenanceFixture) requireRow(t *testing.T, sha, branch, kind string, count int) {
	t.Helper()
	got := f.rows(t, sha)
	want := f.want
	want.Branch, want.Kind = branch, kind
	if len(got) != 1 || got[sha] != want {
		t.Fatalf("provenance rows=%+v, want %s: %+v", got, sha, want)
	}
	var n int
	if err := provenanceTestDB(t, f.dir).QueryRow("SELECT count(*) FROM commit_provenance").Scan(&n); err != nil || n != count {
		t.Fatalf("row count=%d want=%d err=%v", n, count, err)
	}
}

func (f *commitProvenanceFixture) requireWarnings(t *testing.T, count int) {
	t.Helper()
	lines := strings.Count(f.diag.String(), "git.commit_provenance warning:")
	if lines != count || strings.Count(f.diag.String(), "\n") != count {
		t.Fatalf("diagnostic warnings=%d want=%d: %q", lines, count, f.diag.String())
	}
	events := 0
	for _, event := range f.s.debug.recent(0) {
		if event["event"] == "git.commit_provenance.warning" {
			events++
		}
	}
	if events != count {
		t.Fatalf("warning events=%d want=%d", events, count)
	}
}

func TestCommitProvenanceGitCommitAndStoreReuse(t *testing.T) {
	t.Parallel()

	for _, warm := range []bool{false, true} {
		for _, format := range []string{"json", "text"} {
			name := format + "/cold"
			if warm {
				name = format + "/held"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				root, branch := mergeFixture(t, "develop")
				f := newCommitProvenanceFixture(t, root)
				registry := f.s.doStateStores()
				var held *wsdostate.Store
				if warm {
					var err error
					held, err = registry.GetOrOpenBounded(context.Background(), f.dir)
					if err != nil {
						t.Fatal(err)
					}
				} else if registry.Existing(f.dir) != nil {
					t.Fatal("cold registry already held a store")
				}
				mustWrite(t, root, "shared.txt", "first provenance commit\n")
				sha := f.commit(t, branch, "shared.txt", format)
				first := registry.Existing(f.dir)
				if first == nil || (held != nil && first != held) {
					t.Fatal("commit failed to reuse/register the held store")
				}
				f.requireRow(t, sha, branch, wsprovenance.KindCommit, 1)
				mustWrite(t, root, "shared.txt", "second provenance commit\n")
				sha = f.commit(t, branch, "shared.txt", format)
				if registry.Existing(f.dir) != first {
					t.Fatal("second commit reopened the store")
				}
				f.requireRow(t, sha, branch, wsprovenance.KindCommit, 2)
				f.requireWarnings(t, 0)
			})
		}
	}
}

func TestCommitProvenanceGitMerge(t *testing.T) {
	t.Parallel()

	for _, strategy := range []string{"merge", "linear_docs"} {
		for _, format := range []string{"json", "text"} {
			t.Run(strategy+"/"+format, func(t *testing.T) {
				t.Parallel()
				root, branch := linearDocsFixture(t)
				docsCommit(t, root, "ai-docs/a.md", "landed\n")
				f := newCommitProvenanceFixture(t, root)
				result := f.merge(t, branch, strategy, format)
				if result.Status != "merged" || result.Commit == "" {
					t.Fatalf("merge=%+v", result)
				}
				f.requireRow(t, result.Commit, "develop", wsprovenance.KindMerge, 1)
				parents := strings.Fields(string(runGitOutput(t, root, "rev-list", "--parents", "-n", "1", result.Commit)))
				wantParents := 3
				if strategy == "linear_docs" {
					wantParents = 2
				}
				if len(parents) != wantParents {
					t.Fatalf("%s parents=%v", strategy, parents)
				}
				f.requireWarnings(t, 0)
			})
		}
	}
}

func TestCommitProvenanceFailurePreservesResult(t *testing.T) {
	t.Parallel()

	for _, format := range []string{"json", "text"} {
		t.Run(format, func(t *testing.T) {
			t.Parallel()
			root, branch := mergeFixture(t, "develop")
			f := newCommitProvenanceFixture(t, root)
			if err := f.s.doStateStores().Close(); err != nil {
				t.Fatal(err)
			}
			mustWrite(t, root, "shared.txt", "still committed\n")
			sha := f.commit(t, branch, "shared.txt", format)
			if rows := f.rows(t, sha); len(rows) != 0 {
				t.Fatalf("failure inserted rows: %+v", rows)
			}
			f.requireWarnings(t, 1)
		})
	}
}

// Exec returning establishes the competing write lock; no observation sleep.
func holdCommitProvenanceWriter(t *testing.T, dir string) func() {
	t.Helper()
	db := provenanceTestDB(t, dir)
	if _, err := db.Exec("BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	release := func() { once.Do(func() { db.Exec("ROLLBACK"); db.Close() }) }
	t.Cleanup(release)
	return release
}

func boundedCommitProvenance(t *testing.T, release func(), fn func() response) response {
	t.Helper()
	done := make(chan struct{})
	var result response
	go func() {
		defer close(done)
		result = fn()
	}()
	// On failed waits, release before joining and before the fixture closes.
	t.Cleanup(func() {
		release()
		wstestutil.WaitSignal(t, "provenance handler joined", done)
	})
	// A lock held until completion distinguishes a bounded single attempt
	// from retries that wait for release. Include CI-scaled Git/scheduler slack.
	wstestutil.WaitFor(t, commitProvenanceDeadline+2*time.Second, "commit succeeds with provenance writer locked", func() (bool, string) {
		select {
		case <-done:
			return true, "completed with lock held"
		default:
			return false, "writer lock remains held"
		}
	})
	return result
}

func TestCommitProvenanceBoundedWriteAndFirstOpen(t *testing.T) {
	for _, cold := range []bool{false, true} {
		name := "held"
		if cold {
			name = "cold"
		}
		t.Run(name, func(t *testing.T) {
			root, branch := mergeFixture(t, "develop")
			f := newCommitProvenanceFixture(t, root)
			registry := f.s.doStateStores()
			var store *wsdostate.Store
			var err error
			if cold {
				// Seed the database outside the registry so its first handler
				// access is a genuine cold open.
				store, err = wsdostate.Open(f.dir, wsdostate.Options{})
				if err == nil {
					err = store.Close()
				}
			} else {
				store, err = registry.GetOrOpenBounded(context.Background(), f.dir)
			}
			if err != nil {
				t.Fatal(err)
			}
			release := holdCommitProvenanceWriter(t, f.dir)
			mustWrite(t, root, "shared.txt", "commit under writer lock\n")
			resp := boundedCommitProvenance(t, release, func() response {
				return f.s.handleGitCommit(context.Background(), json.RawMessage("1"), f.commitArgs(branch, "shared.txt", "json"), nil)
			})
			var result wsgit.CommitResult
			if err := json.Unmarshal([]byte(provisioningResponseOK(t, "bounded commit", resp)), &result); err != nil {
				t.Fatal(err)
			}
			if result.Hash == "" || len(result.Warnings) != 0 {
				t.Fatalf("Git commit failed: %+v", result)
			}
			sha := strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "HEAD")))
			if sha != result.Hash {
				t.Fatalf("result=%+v head=%s", result, sha)
			}
			if rows := f.rows(t, sha); len(rows) != 0 {
				t.Fatalf("locked write inserted rows: %+v", rows)
			}
			f.requireWarnings(t, 1)
			if cold && registry.Existing(f.dir) != nil {
				t.Fatal("failed cold open registered a store")
			}
			if !cold && registry.Existing(f.dir) != store {
				t.Fatal("failed write replaced the held store")
			}
			release()
			mustWrite(t, root, "shared.txt", "commit after release\n")
			next := f.commit(t, branch, "shared.txt", "json")
			f.requireRow(t, next, branch, wsprovenance.KindCommit, 1)
			if rows := f.rows(t, sha); len(rows) != 0 {
				t.Fatalf("failed provenance was retried: %+v", rows)
			}
			f.requireWarnings(t, 1)
		})
	}
}

func TestCommitProvenanceConflictResolution(t *testing.T) {
	t.Parallel()

	for _, mode := range []string{"off", "commit", "all"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			root, branch := mergeFixture(t, "develop")
			runGit(t, root, "switch", "develop")
			mustWrite(t, root, "shared.txt", "conflicting target\n")
			runGit(t, root, "commit", "-am", "target conflict")
			f := newCommitProvenanceFixture(t, root)
			f.setMode(t, mode)
			// Hold the store so row absence checks do not create it.
			if _, err := f.s.doStateStores().GetOrOpenBounded(context.Background(), f.dir); err != nil {
				t.Fatal(err)
			}
			result := f.merge(t, branch, "merge", "json")
			if result.Status != "conflict" || result.Commit != "" {
				t.Fatalf("merge=%+v", result)
			}
			var n int
			if err := provenanceTestDB(t, f.dir).QueryRow("SELECT count(*) FROM commit_provenance").Scan(&n); err != nil || n != 0 {
				t.Fatalf("conflict recorded %d rows: %v", n, err)
			}
			mustWrite(t, root, "shared.txt", "resolved\n")
			sha := f.commit(t, "develop", "shared.txt", "json")
			f.requireRow(t, sha, "develop", wsprovenance.KindCommit, 1)
			f.requireWarnings(t, 0)
		})
	}
}

func TestCommitProvenanceUnknownRecord(t *testing.T) {
	t.Parallel()

	root, branch := mergeFixture(t, "develop")
	f := newCommitProvenanceFixture(t, root)
	// No hosted reader and no daemon endpoint in the isolated cache:
	// the normal out-of-daemon lookup fails and yields partial metadata.
	f.s.recordReader = nil
	f.want.Harness, f.want.Model, f.want.Provider = "", "", ""
	f.want.Effort, f.want.Tier, f.want.Playbook = "", "", ""
	mustWrite(t, root, "shared.txt", "unknown caller still recorded\n")
	sha := f.commit(t, branch, "shared.txt", "json")
	f.requireRow(t, sha, branch, wsprovenance.KindCommit, 1)
	if len(f.want.WT) != 8 || f.want.ReplyID == "" || f.want.CreatedAt == "" {
		t.Fatalf("incomplete partial provenance: %+v", f.want)
	}
	f.requireWarnings(t, 0)
}

func TestCommitProvenanceGitFailureSkipsStore(t *testing.T) {
	t.Parallel()

	root, branch := mergeFixture(t, "develop")
	f := newCommitProvenanceFixture(t, root)
	mustWrite(t, root, "shared.txt", "refused commit\n")
	resp := f.s.handleGitCommit(context.Background(), json.RawMessage("1"), f.commitArgs(branch+"-wrong", "shared.txt", "json"), nil)
	raw, err := json.Marshal(resp)
	if err != nil || !toolIsError(t, string(raw)) {
		t.Fatalf("branch mismatch accepted: %s err=%v", raw, err)
	}
	if f.s.existingDoStateStores() != nil {
		t.Fatal("Git refusal opened the provenance registry")
	}
	f.requireWarnings(t, 0)
}

// setMode uses the real resolver's project config, including its scoped read path.
func (f *commitProvenanceFixture) setMode(t *testing.T, mode string) {
	t.Helper()
	resolver := f.s.sessionResolver(f.key, builtinConfigDefaults())
	if err := resolver.Set(wsconfig.ItemGitCommitProvenance, mode, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeProject}); err != nil {
		t.Fatal(err)
	}
	// The process-wide config snapshot is invalidated asynchronously; wait for
	// the written mode rather than reading it back once.
	wstestutil.Wait(t, "configured commit provenance mode "+mode, func() (bool, string) {
		got := f.s.commitProvenanceMode(f.key)
		return got == mode, fmt.Sprintf("mode = %q", got)
	})
}

func (f *commitProvenanceFixture) requireTrailer(t *testing.T, emitted bool) {
	t.Helper()
	message := string(runGitOutput(t, f.root, "log", "-1", "--format=%B"))
	if strings.Contains(message, f.want.ReplyID) {
		t.Fatalf("reply id leaked into Git message: %s", message)
	}
	want := f.want.Trailer()
	if emitted {
		if strings.Count(message, "WS-Agent:") != 1 || !strings.HasSuffix(strings.TrimRight(message, "\n"), "\n\n"+want) {
			t.Fatalf("missing or misplaced provenance trailer %q: %s", want, message)
		}
	} else if strings.Contains(message, "WS-Agent:") {
		t.Fatalf("unexpected provenance trailer: %s", message)
	}
}

func TestCommitProvenanceTrailerModes(t *testing.T) {
	t.Parallel()

	for _, mode := range []string{"off", "commit", "all"} {
		t.Run(mode+"/commit", func(t *testing.T) {
			t.Parallel()
			root, branch := mergeFixture(t, "develop")
			f := newCommitProvenanceFixture(t, root)
			f.setMode(t, mode)
			mustWrite(t, root, "shared.txt", "configured commit\n")
			sha := f.commit(t, branch, "shared.txt", "json")
			f.requireRow(t, sha, branch, wsprovenance.KindCommit, 1)
			f.requireWarnings(t, 0)
		})
		for _, strategy := range []string{"merge", "linear_docs"} {
			t.Run(mode+"/"+strategy, func(t *testing.T) {
				t.Parallel()
				root, branch := linearDocsFixture(t)
				docsCommit(t, root, "ai-docs/a.md", "configured merge\n")
				f := newCommitProvenanceFixture(t, root)
				f.setMode(t, mode)
				result := f.merge(t, branch, strategy, "json")
				if result.Status != "merged" || result.Commit == "" {
					t.Fatalf("merge=%+v", result)
				}
				f.requireTrailer(t, mode == "all")
				f.requireRow(t, result.Commit, "develop", wsprovenance.KindMerge, 1)
				f.requireWarnings(t, 0)
			})
		}
	}
}

func TestCommitProvenanceBoundedDuringConcurrentOrdinaryOpen(t *testing.T) {
	for _, op := range []string{"commit", "merge"} {
		t.Run(op, func(t *testing.T) {
			root, branch := mergeFixture(t, "develop")
			f := newCommitProvenanceFixture(t, root)
			// Seed do-state.db outside the registry so an ordinary GetOrOpen
			// stalls on the held SQLite writer lock rather than initializing cold.
			seed, err := wsdostate.Open(f.dir, wsdostate.Options{})
			if err != nil {
				t.Fatal(err)
			}
			if err := seed.Close(); err != nil {
				t.Fatal(err)
			}
			release := holdCommitProvenanceWriter(t, f.dir)
			registry := f.s.doStateStores()
			openDone := make(chan struct{})
			var opened *wsdostate.Store
			var openErr error
			go func() {
				defer close(openDone)
				opened, openErr = registry.GetOrOpen(f.dir)
			}()
			t.Cleanup(func() {
				release()
				wstestutil.WaitSignal(t, "ordinary open joined", openDone)
			})
			wstestutil.Wait(t, "ordinary open registered", func() (bool, string) {
				return registry.Opening(f.dir), "waiting for in-flight ordinary open"
			})

			var sha string
			if op == "commit" {
				mustWrite(t, root, "shared.txt", "commit during concurrent ordinary open\n")
				resp := boundedCommitProvenance(t, release, func() response {
					return f.s.handleGitCommit(context.Background(), json.RawMessage("1"), f.commitArgs(branch, "shared.txt", "json"), nil)
				})
				var result wsgit.CommitResult
				if err := json.Unmarshal([]byte(provisioningResponseOK(t, "bounded commit", resp)), &result); err != nil {
					t.Fatal(err)
				}
				if result.Hash == "" || len(result.Warnings) != 0 {
					t.Fatalf("Git commit failed: %+v", result)
				}
				sha = strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "HEAD")))
				if sha != result.Hash {
					t.Fatalf("result=%+v head=%s", result, sha)
				}
			} else {
				resp := boundedCommitProvenance(t, release, func() response {
					return f.s.handleGitMerge(context.Background(), json.RawMessage("1"), map[string]any{
						"session_key": f.key, "branch": branch, "target": "develop",
						"strategy": "merge", "title": "test: provenance merge during ordinary open",
						"ai_context": []any{"Keep merge response bounded when ordinary open contends."}, "format": "json",
					}, nil)
				})
				var result implMergeResult
				if err := json.Unmarshal([]byte(provisioningResponseOK(t, "bounded merge", resp)), &result); err != nil {
					t.Fatal(err)
				}
				if result.Status != "merged" || result.Commit == "" {
					t.Fatalf("Git merge failed: %+v", result)
				}
				sha = result.Commit
			}

			if registry.Existing(f.dir) != nil || !registry.Opening(f.dir) {
				t.Fatalf("ordinary open should still be blocked: existing=%p opening=%v", registry.Existing(f.dir), registry.Opening(f.dir))
			}
			f.requireWarnings(t, 1)

			release()
			wstestutil.WaitSignal(t, "ordinary open completes after release", openDone)
			if openErr != nil || opened == nil || registry.Existing(f.dir) != opened {
				t.Fatalf("ordinary open: %p %v", opened, openErr)
			}
			if rows := f.rows(t, sha); len(rows) != 0 {
				t.Fatalf("bounded provenance unexpectedly recorded rows: %+v", rows)
			}
		})
	}
}

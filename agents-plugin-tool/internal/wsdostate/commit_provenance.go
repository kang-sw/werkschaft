package wsdostate

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsprovenance"
)

// CommitProvenanceBusyTimeout bounds each best-effort provenance lock wait.
const CommitProvenanceBusyTimeout = 100 * time.Millisecond
const defaultBusyTimeout = 5000 * time.Millisecond

const commitProvenanceColumns = "commit_sha,harness,model,provider,effort,tier,playbook,wt,reply_id,branch,kind,created_at"
const commitProvenanceDDL = "CREATE TABLE IF NOT EXISTS commit_provenance (commit_sha TEXT PRIMARY KEY, harness TEXT NOT NULL DEFAULT '', model TEXT NOT NULL DEFAULT '', provider TEXT NOT NULL DEFAULT '', effort TEXT NOT NULL DEFAULT '', tier TEXT NOT NULL DEFAULT '', playbook TEXT NOT NULL DEFAULT '', wt TEXT NOT NULL DEFAULT '', reply_id TEXT NOT NULL DEFAULT '', branch TEXT NOT NULL DEFAULT '', kind TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL DEFAULT '')"

func busyTimeoutPragma(d time.Duration) string {
	return fmt.Sprintf("PRAGMA busy_timeout=%d", d.Milliseconds())
}

// RecordCommitProvenance makes one attempt without the ordinary write retry loop.
func (s *Store) RecordCommitProvenance(ctx context.Context, commitSHA string, p wsprovenance.Provenance) (err error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return ErrClosed
	}
	if s.readOnly {
		return ErrReadOnly
	}
	if commitSHA == "" {
		return fmt.Errorf("wsdostate: empty commit SHA")
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	// Restore even after cancellation, before returning the pinned connection.
	defer func() {
		_, restoreErr := conn.ExecContext(context.Background(), busyTimeoutPragma(defaultBusyTimeout))
		err = errors.Join(err, restoreErr)
	}()
	if _, err = conn.ExecContext(ctx, busyTimeoutPragma(CommitProvenanceBusyTimeout)); err != nil {
		return err
	}
	_, err = conn.ExecContext(ctx, "INSERT OR REPLACE INTO commit_provenance("+commitProvenanceColumns+") VALUES(?,?,?,?,?,?,?,?,?,?,?,?)",
		commitSHA, p.Harness, p.Model, p.Provider, p.Effort, p.Tier, p.Playbook, p.WT, p.ReplyID, p.Branch, p.Kind, p.CreatedAt)
	return err
}

// GetOrOpenBounded uses a short busy timeout and no retries for a cold store.
func (r *DoStateStores) GetOrOpenBounded(ctx context.Context, projectDir string) (*Store, error) {
	return r.GetOrOpenBoundedWait(ctx, ctx, projectDir)
}

// GetOrOpenBoundedWait bounds waiting on an in-flight open with waitCtx while
// giving a self-owned cold initialization openCtx, using a short busy timeout
// and no retries.
func (r *DoStateStores) GetOrOpenBoundedWait(waitCtx, openCtx context.Context, projectDir string) (*Store, error) {
	return r.getOrOpen(waitCtx, openCtx, projectDir, func(dir string) (*Store, error) {
		return openStore(openCtx, dir, r.opts, CommitProvenanceBusyTimeout, singleAttempt)
	})
}

// LookupCommitProvenance batches indexed reads, tolerating pre-provenance stores.
func (s *Store) LookupCommitProvenance(ctx context.Context, shas []string) (out map[string]wsprovenance.Provenance, err error) {
	out = make(map[string]wsprovenance.Provenance)
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return nil, ErrClosed
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	defer func() {
		_, restoreErr := conn.ExecContext(context.Background(), busyTimeoutPragma(defaultBusyTimeout))
		err = errors.Join(err, restoreErr)
	}()
	if _, err = conn.ExecContext(ctx, busyTimeoutPragma(CommitProvenanceBusyTimeout)); err != nil {
		return nil, err
	}
	seen := make(map[string]bool)
	args := make([]any, 0, len(shas))
	for _, sha := range shas {
		if sha != "" && !seen[sha] {
			seen[sha] = true
			args = append(args, sha)
		}
	}
	for start := 0; start < len(args); start += 900 {
		batch := args[start:min(start+900, len(args))]
		rows, err := conn.QueryContext(ctx, "SELECT "+commitProvenanceColumns+" FROM commit_provenance WHERE commit_sha IN ("+strings.TrimSuffix(strings.Repeat("?,", len(batch)), ",")+")", batch...)
		if err != nil {
			if strings.Contains(err.Error(), "no such table: commit_provenance") {
				return map[string]wsprovenance.Provenance{}, nil
			}
			return nil, err
		}
		for rows.Next() {
			var sha string
			var p wsprovenance.Provenance
			if err := rows.Scan(&sha, &p.Harness, &p.Model, &p.Provider, &p.Effort, &p.Tier, &p.Playbook, &p.WT, &p.ReplyID, &p.Branch, &p.Kind, &p.CreatedAt); err != nil {
				rows.Close()
				return nil, err
			}
			out[sha] = p
		}
		err = rows.Err()
		closeErr := rows.Close()
		if err = errors.Join(err, closeErr); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// ReadCommitProvenance never creates or migrates a store.
func ReadCommitProvenance(ctx context.Context, registry *DoStateStores, projectDir string, shas []string) (map[string]wsprovenance.Provenance, error) {
	empty := make(map[string]wsprovenance.Provenance)
	if len(shas) == 0 {
		return empty, nil
	}
	if registry != nil {
		if s := registry.Existing(projectDir); s != nil {
			return s.LookupCommitProvenance(ctx, shas)
		}
	}
	if _, err := os.Stat(filepath.Join(projectDir, DBName)); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return empty, nil
		}
		return nil, err
	}
	s, err := openReadOnly(ctx, projectDir, CommitProvenanceBusyTimeout, singleAttempt)
	if errors.Is(err, fs.ErrNotExist) {
		return empty, nil
	}
	if err != nil {
		return nil, err
	}
	defer s.Close()
	return s.LookupCommitProvenance(ctx, shas)
}

package wsmeta

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wsinsights"
)

// All numeric fields are added in SQLite, preserving unknown JSON members on
// downgrade. Only aggregate numbers enter this column, never conversation text.
var insightsHourlyUpsert = func() string {
	raw, _ := json.Marshal(wsinsights.Counters{})
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(raw, &fields)
	paths := []string{}
	for name := range fields {
		if name == "latency" {
			for i := 0; i < wsinsights.LatencyBinCount; i++ {
				paths = append(paths, fmt.Sprintf("$.latency[%d]", i))
			}
		} else {
			paths = append(paths, "$."+name)
		}
	}
	sort.Strings(paths)
	args := make([]string, 0, len(paths))
	for _, p := range paths {
		args = append(args, fmt.Sprintf("'%s', COALESCE(json_extract(insights_hourly_buckets.counters, '%s'),0) + COALESCE(json_extract(excluded.counters, '%s'),0)", p, p, p))
	}
	return `INSERT INTO insights_hourly_buckets (bucket_start,workspace,harness,role,counters) VALUES (?,?,?,?,?)
	ON CONFLICT(bucket_start,workspace,harness,role) DO UPDATE SET counters=json_set(insights_hourly_buckets.counters, ` + strings.Join(args, ", ") + `)`
}()

// ApplyInsights atomically adds every dirty bucket delta, advances its session
// cursors and prunes history in ONE relaxed WAL commit on the held connection.
// An empty batch performs no read, write, or transaction. Caller retries only a
// failed transaction (Aggregate.Flush preserves its batch until success).
func (s *Store) ApplyInsights(ctx context.Context, batch wsinsights.Batch) error {
	if batch.Empty() {
		return nil
	}
	return s.write(ctx, relaxed, func(tx *sql.Tx) error {
		if len(batch.Buckets) > 0 {
			stmt, err := tx.PrepareContext(driverCtx(ctx), insightsHourlyUpsert)
			if err != nil {
				return err
			}
			defer stmt.Close()
			for _, b := range batch.Buckets {
				raw, err := json.Marshal(b.Counters)
				if err != nil {
					return err
				}
				if _, err = stmt.ExecContext(driverCtx(ctx), b.BucketStart, b.Workspace, b.Harness, b.Role, string(raw)); err != nil {
					return err
				}
			}
		}
		if len(batch.Tools) > 0 {
			stmt, err := tx.PrepareContext(driverCtx(ctx), `INSERT INTO insights_tool_day_buckets (day_start,workspace,harness,name,calls,failed,unattributed_failures) VALUES (?,?,?,?,?,?,?)
			ON CONFLICT(day_start,workspace,harness,name) DO UPDATE SET calls=calls+excluded.calls, failed=failed+excluded.failed, unattributed_failures=unattributed_failures+excluded.unattributed_failures`)
			if err != nil {
				return err
			}
			defer stmt.Close()
			for _, b := range batch.Tools {
				if _, err = stmt.ExecContext(driverCtx(ctx), b.DayStart, b.Workspace, b.Harness, b.Name, b.Calls, b.Failed, b.UnattributedFailures); err != nil {
					return err
				}
			}
		}
		if len(batch.Cursors) > 0 {
			stmt, err := tx.PrepareContext(driverCtx(ctx), `INSERT INTO insights_session_cursors (session_id,cursor_json) VALUES (?,?) ON CONFLICT(session_id) DO UPDATE SET cursor_json=excluded.cursor_json`)
			if err != nil {
				return err
			}
			defer stmt.Close()
			for _, c := range batch.Cursors {
				raw, err := json.Marshal(c)
				if err != nil {
					return err
				}
				if _, err = stmt.ExecContext(driverCtx(ctx), c.SessionID, string(raw)); err != nil {
					return err
				}
			}
		}
		for _, id := range batch.DeletedWatermarks {
			if _, err := tx.ExecContext(driverCtx(ctx), `DELETE FROM insights_ring_watermarks WHERE session_id = ?`, id); err != nil {
				return err
			}
		}
		for _, wm := range batch.Watermarks {
			if _, err := tx.ExecContext(driverCtx(ctx), `INSERT INTO insights_ring_watermarks (session_id,fingerprint,cursor_name,cursor_entries,updated_at) VALUES (?,?,?,?,?) ON CONFLICT(session_id) DO UPDATE SET fingerprint=excluded.fingerprint,cursor_name=excluded.cursor_name,cursor_entries=excluded.cursor_entries,updated_at=excluded.updated_at`, wm.SessionID, wm.Fingerprint, wm.CursorName, wm.CursorEntries, wm.UpdatedAt); err != nil {
				return err
			}
		}
		if batch.PruneBefore > 0 {
			if _, err := tx.ExecContext(driverCtx(ctx), `DELETE FROM insights_hourly_buckets WHERE bucket_start < ?`, batch.PruneBefore); err != nil {
				return err
			}
			if _, err := tx.ExecContext(driverCtx(ctx), `DELETE FROM insights_tool_day_buckets WHERE day_start < ?`, batch.PruneBefore); err != nil {
				return err
			}
		}
		return nil
	})
}

// LoadInsights reads once at startup; all interactive access uses Aggregate's
// copy-returning RAM readers. It is separate from Load so the metadata cutover
// snapshot need not be reloaded when attaching the insights host.
func (s *Store) LoadInsights(ctx context.Context) (wsinsights.State, error) {
	var state wsinsights.State
	err := s.read(ctx, func(q querier) error {
		if err := each(ctx, q, `SELECT bucket_start,workspace,harness,role,counters FROM insights_hourly_buckets`, func(r scanner) error {
			var b wsinsights.Bucket
			var raw string
			if err := r.Scan(&b.BucketStart, &b.Workspace, &b.Harness, &b.Role, &raw); err != nil {
				return err
			}
			if err := json.Unmarshal([]byte(raw), &b.Counters); err != nil {
				return err
			}
			state.Buckets = append(state.Buckets, b)
			return nil
		}); err != nil {
			return err
		}
		if err := each(ctx, q, `SELECT day_start,workspace,harness,name,calls,failed,unattributed_failures FROM insights_tool_day_buckets`, func(r scanner) error {
			var b wsinsights.ToolBucket
			if err := r.Scan(&b.DayStart, &b.Workspace, &b.Harness, &b.Name, &b.Calls, &b.Failed, &b.UnattributedFailures); err != nil {
				return err
			}
			state.Tools = append(state.Tools, b)
			return nil
		}); err != nil {
			return err
		}
		if err := each(ctx, q, `SELECT session_id,fingerprint,cursor_name,cursor_entries,updated_at FROM insights_ring_watermarks`, func(r scanner) error {
			var wm wsinsights.RingWatermark
			if err := r.Scan(&wm.SessionID, &wm.Fingerprint, &wm.CursorName, &wm.CursorEntries, &wm.UpdatedAt); err != nil {
				return err
			}
			state.Watermarks = append(state.Watermarks, wm)
			return nil
		}); err != nil {
			return err
		}
		return each(ctx, q, `SELECT cursor_json FROM insights_session_cursors`, func(r scanner) error {
			var raw string
			var c wsinsights.Cursor
			if err := r.Scan(&raw); err != nil {
				return err
			}
			if err := json.Unmarshal([]byte(raw), &c); err != nil {
				return err
			}
			state.Cursors = append(state.Cursors, c)
			return nil
		})
	})
	return state, err
}

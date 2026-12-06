package wsremoterelay

import (
	"crypto/ed25519"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
)

var meshStoreTime = time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)

func meshStoreBackends(t *testing.T, run func(*testing.T, *MemoryStore)) {
	t.Helper()
	for _, backend := range []string{"memory", "sqlite"} {
		t.Run(backend, func(t *testing.T) {
			var s *MemoryStore
			if backend == "memory" {
				s = NewMemoryStore()
			} else {
				db, e := OpenSQLite(filepath.Join(t.TempDir(), "relay.sqlite"))
				if e != nil {
					t.Fatal(e)
				}
				s = db.MemoryStore
			}
			t.Cleanup(func() { s.Close() })
			run(t, s)
		})
	}
}
func meshStoreAppend(t *testing.T, s *MemoryStore, dst, src, id string, now time.Time, seq uint64, duplicate bool) Envelope {
	t.Helper()
	e, dup, err := s.MeshAppend(dst, src, id, "cipher-"+id, now)
	if err != nil || e.Seq != seq || dup != duplicate {
		t.Fatalf("append %s/%s/%s: seq=%d duplicate=%v err=%v; want %d %v", dst, src, id, e.Seq, dup, err, seq, duplicate)
	}
	return e
}
func meshStoreInbox(t *testing.T, s *MemoryStore, dst, src string, now time.Time, head, earliest uint64, count int) MeshInbox {
	t.Helper()
	rows, err := s.MeshReplay(dst, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, in := range rows {
		if in.Source == src {
			if in.Head != head || in.Earliest != earliest || len(in.Envelopes) != count {
				t.Fatalf("inbox %s/%s head=%d earliest=%d count=%d; want %d %d %d", dst, src, in.Head, in.Earliest, len(in.Envelopes), head, earliest, count)
			}
			return in
		}
	}
	t.Fatalf("missing edge %s/%s", dst, src)
	return MeshInbox{}
}
func meshStorePause(t *testing.T, seq uint64, paused bool) account.SignedMeshPause {
	t.Helper()
	priv := ed25519.NewKeyFromSeed(make([]byte, 32))
	p, e := account.SignMeshPause(priv, account.MeshPause{AccountID: strings.Repeat("a", 32), PauseSeq: seq, Paused: paused, Issuer: "cert:" + strings.Repeat("b", 64)})
	if e != nil {
		t.Fatal(e)
	}
	return p
}
func TestMeshStoreEdgesRetention(t *testing.T) {
	meshStoreBackends(t, func(t *testing.T, s *MemoryStore) {
		now := meshStoreTime
		first := meshStoreAppend(t, s, "dst-a", "src-a", "first", now, 1, false)
		if got := meshStoreAppend(t, s, "dst-a", "src-a", "first", now, 1, true); got != first {
			t.Fatal("duplicate changed envelope")
		}
		meshStoreAppend(t, s, "dst-a", "src-b", "first", now, 1, false)
		meshStoreAppend(t, s, "dst-b", "src-a", "first", now, 1, false)
		for i := 2; i <= 1001; i++ {
			meshStoreAppend(t, s, "dst-a", "src-a", fmt.Sprint(i), now, uint64(i), false)
		}
		meshStoreInbox(t, s, "dst-a", "src-a", now, 1001, 2, 1000)
		meshStoreInbox(t, s, "dst-a", "src-b", now, 1, 1, 1)
		meshStoreInbox(t, s, "dst-b", "src-a", now, 1, 1, 1)
		// Cap eviction ends deduplication; IDs are scoped to retained rows only.
		meshStoreAppend(t, s, "dst-a", "src-a", "first", now, 1002, false)
		rows, e := s.MeshReplay("dst-a", map[string]uint64{"src-a": 1001, "src-b": 1}, now)
		if e != nil || len(rows) != 2 || rows[0].Source != "src-a" || len(rows[0].Envelopes) != 1 || len(rows[1].Envelopes) != 0 {
			t.Fatalf("cursor/sort: %v %v", rows, e)
		}
		beforeExpiry := now.Add(7*24*time.Hour - time.Nanosecond)
		meshStoreInbox(t, s, "dst-b", "src-a", beforeExpiry, 1, 1, 1)
		boundary := now.Add(7 * 24 * time.Hour)
		if e = s.PruneMesh(boundary); e != nil {
			t.Fatal(e)
		}
		meshStoreInbox(t, s, "dst-a", "src-a", boundary, 1002, 1003, 0)
		meshStoreAppend(t, s, "dst-a", "src-a", "first", boundary, 1003, false)
		if e = s.MeshAck("dst-a", "src-a", 999999); e != nil {
			t.Fatal(e)
		}
		meshStoreInbox(t, s, "dst-a", "src-a", boundary, 1003, 1004, 0)
		meshStoreAppend(t, s, "dst-a", "src-a", "first", boundary, 1004, false)
		if e = s.MeshAck("missing", "missing", 999999); e != nil {
			t.Fatal(e)
		}
		meshStoreAppend(t, s, "missing", "missing", "new", boundary, 1, false)
		// Replay copies must not allow a reader to alter retained ciphertext.
		in := meshStoreInbox(t, s, "missing", "missing", boundary, 1, 1, 1)
		in.Envelopes[0].Ciphertext = "mutated"
		if meshStoreInbox(t, s, "missing", "missing", boundary, 1, 1, 1).Envelopes[0].Ciphertext == "mutated" {
			t.Fatal("replay aliases queue")
		}
	})
}
func TestMeshStorePauseAndRevoke(t *testing.T) {
	meshStoreBackends(t, func(t *testing.T, s *MemoryStore) {
		now := meshStoreTime
		for _, edge := range [][2]string{{"a", "b"}, {"b", "a"}, {"c", "d"}} {
			meshStoreAppend(t, s, edge[0], edge[1], "one", now, 1, false)
		}
		p := meshStorePause(t, 1, true)
		if e := s.CommitMeshPause(p); e != nil {
			t.Fatal(e)
		}
		for _, edge := range [][2]string{{"a", "b"}, {"b", "a"}, {"c", "d"}} {
			meshStoreInbox(t, s, edge[0], edge[1], now, 1, 2, 0)
		}
		got, e := s.MeshPause()
		if e != nil || got == nil || *got != p {
			t.Fatalf("pause %v %v", got, e)
		}
		got.Record.Paused = false
		got, _ = s.MeshPause()
		if !got.Record.Paused {
			t.Fatal("pause returned alias")
		}
		if e = s.CommitMeshPause(meshStorePause(t, 2, false)); e != nil {
			t.Fatal(e)
		}
		for _, edge := range [][2]string{{"a", "b"}, {"b", "a"}, {"c", "d"}} {
			meshStoreAppend(t, s, edge[0], edge[1], "two", now, 2, false)
		}
		if e = s.CommitDirectory(DirectoryChange{RevokeHosts: []string{"a"}}); e != nil {
			t.Fatal(e)
		}
		meshStoreInbox(t, s, "a", "b", now, 2, 3, 0)
		meshStoreInbox(t, s, "b", "a", now, 2, 3, 0)
		meshStoreInbox(t, s, "c", "d", now, 2, 2, 1)
	})
}
func TestMeshStoreSQLiteRecoveryAndRollback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "relay.sqlite")
	disk, e := OpenSQLite(path)
	if e != nil {
		t.Fatal(e)
	}
	s := disk.MemoryStore
	t.Cleanup(func() { s.Close() })
	now := meshStoreTime
	meshStoreAppend(t, s, "a", "b", "one", now, 1, false)
	meshStoreAppend(t, s, "b", "a", "one", now, 1, false)
	// Same query-only fault injection as the existing account rollback fixtures.
	if _, e = s.db.Exec("PRAGMA query_only=ON"); e != nil {
		t.Fatal(e)
	}
	if e = s.CommitMeshPause(meshStorePause(t, 1, true)); e == nil {
		t.Fatal("pause write unexpectedly succeeded")
	}
	if e = s.CommitDirectory(DirectoryChange{RootPub: "root-fixture", RevokeHosts: []string{"a"}}); e == nil {
		t.Fatal("revoke write unexpectedly succeeded")
	}
	if _, _, e = s.MeshAppend("a", "b", "two", "cipher", now); e == nil {
		t.Fatal("append write unexpectedly succeeded")
	}
	if e = s.MeshAck("a", "b", 1); e == nil {
		t.Fatal("ack write unexpectedly succeeded")
	}
	if e = s.PruneMesh(now.Add(7 * 24 * time.Hour)); e == nil {
		t.Fatal("prune write unexpectedly succeeded")
	}
	meshStoreInbox(t, s, "a", "b", now, 1, 1, 1)
	meshStoreInbox(t, s, "b", "a", now, 1, 1, 1)
	p, e := s.MeshPause()
	if e != nil || p != nil {
		t.Fatalf("failed pause published %v %v", p, e)
	}
	dir, e := s.Directory()
	if e != nil || dir.RootPub != "" {
		t.Fatalf("failed directory published %v %v", dir, e)
	}
	if _, e = s.db.Exec("PRAGMA query_only=OFF"); e != nil {
		t.Fatal(e)
	}
	pause := meshStorePause(t, 1, true)
	if e = s.CommitMeshPause(pause); e != nil {
		t.Fatal(e)
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	disk, e = OpenSQLite(path)
	if e != nil {
		t.Fatal(e)
	}
	s = disk.MemoryStore
	p, e = s.MeshPause()
	if e != nil || p == nil || *p != pause {
		t.Fatalf("recovered pause %v %v", p, e)
	}
	meshStoreInbox(t, s, "a", "b", now, 1, 2, 0)
	meshStoreInbox(t, s, "b", "a", now, 1, 2, 0)
	if e = s.CommitMeshPause(meshStorePause(t, 2, false)); e != nil {
		t.Fatal(e)
	}
	meshStoreAppend(t, s, "a", "b", "one", now, 2, false)
	meshStoreAppend(t, s, "b", "a", "one", now, 2, false)
	if e = s.CommitDirectory(DirectoryChange{RevokeHosts: []string{"a"}}); e != nil {
		t.Fatal(e)
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	disk, e = OpenSQLite(path)
	if e != nil {
		t.Fatal(e)
	}
	s = disk.MemoryStore
	meshStoreInbox(t, s, "a", "b", now, 2, 3, 0)
	meshStoreInbox(t, s, "b", "a", now, 2, 3, 0)
	meshStoreAppend(t, s, "a", "b", "one", now, 3, false)
}

func meshStoreLegacyRows(t *testing.T, db *sql.DB) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	// Frozen pre-mesh table selection: the old loader never discovers new tables.
	for _, table := range []string{"relay_records", "relay_account_records", "relay_account_roster"} {
		rows, e := db.Query("SELECT * FROM " + table + " ORDER BY 1,2")
		if e != nil {
			t.Fatal(e)
		}
		cols, e := rows.Columns()
		if e != nil {
			t.Fatal(e)
		}
		for rows.Next() {
			values := make([]string, len(cols))
			ptrs := make([]any, len(cols))
			for i := range values {
				ptrs[i] = &values[i]
			}
			if e = rows.Scan(ptrs...); e != nil {
				t.Fatal(e)
			}
			switch table {
			case "relay_records":
				switch values[0] {
				case "slot":
					if _, e = decodeSlot(values[4]); e != nil {
						t.Fatal(e)
					}
				case "head":
					var n uint64
					if e = json.Unmarshal([]byte(values[4]), &n); e != nil {
						t.Fatal(e)
					}
				case "envelope":
					var envelope Envelope
					if e = json.Unmarshal([]byte(values[4]), &envelope); e != nil {
						t.Fatal(e)
					}
				case "pair":
					if _, e = decodePair(values[4]); e != nil {
						t.Fatal(e)
					}
				default:
					t.Fatalf("old v1 reader rejects %q", values[0])
				}
			case "relay_account_records":
				switch values[0] {
				case "root", "enrollment", "grant", "nonce":
				default:
					t.Fatalf("old account reader rejects %q", values[0])
				}
			case "relay_account_roster":
				var entry account.Entry
				if e = json.Unmarshal([]byte(values[1]), &entry); e != nil {
					t.Fatal(e)
				}
			}
			out[table] = append(out[table], strings.Join(values, "|"))
		}
		if e = rows.Err(); e != nil {
			t.Fatal(e)
		}
		if e = rows.Close(); e != nil {
			t.Fatal(e)
		}
	}
	return out
}
func TestMeshStoreLegacyTablesAndMemoryReads(t *testing.T) {
	disk, e := OpenSQLite(filepath.Join(t.TempDir(), "relay.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	s := disk.MemoryStore
	t.Cleanup(func() { s.Close() })
	now := meshStoreTime
	if e = s.SaveSlot("hostaaaa", Slot{"phone", tokenHash("token")}); e != nil {
		t.Fatal(e)
	}
	if _, _, e = s.Append("hostaaaa", "phone", ToHost, "legacy", "cipher", now); e != nil {
		t.Fatal(e)
	}
	if e = s.CommitDirectory(DirectoryChange{RootPub: "root-fixture", Enrollments: []PendingEnrollment{{EnrollmentID: "pending", HostID: "hostbbbb"}}}); e != nil {
		t.Fatal(e)
	}
	before := meshStoreLegacyRows(t, s.db)
	meshStoreAppend(t, s, "a", "b", "one", now, 1, false)
	if e = s.CommitMeshPause(meshStorePause(t, 1, true)); e != nil {
		t.Fatal(e)
	}
	if after := meshStoreLegacyRows(t, s.db); !reflect.DeepEqual(before, after) {
		t.Fatalf("legacy rows changed %v -> %v", before, after)
	}
	if e = s.CommitMeshPause(meshStorePause(t, 2, false)); e != nil {
		t.Fatal(e)
	}
	meshStoreAppend(t, s, "a", "b", "two", now, 2, false)
	var beforeChanges, afterChanges int
	if e = s.db.QueryRow("SELECT total_changes()").Scan(&beforeChanges); e != nil {
		t.Fatal(e)
	}
	meshStoreInbox(t, s, "a", "b", now, 2, 2, 1)
	meshStoreAppend(t, s, "a", "b", "two", now, 2, true)
	if e = s.PruneMesh(now); e != nil {
		t.Fatal(e)
	}
	if e = s.MeshAck("a", "b", 0); e != nil {
		t.Fatal(e)
	}
	if e = s.CommitMeshPause(meshStorePause(t, 2, false)); e != nil {
		t.Fatal(e)
	}
	if e = s.db.QueryRow("SELECT total_changes()").Scan(&afterChanges); e != nil {
		t.Fatal(e)
	}
	if beforeChanges != afterChanges {
		t.Fatalf("unchanged operations wrote %d -> %d", beforeChanges, afterChanges)
	}
	// Closing just the held SQL handle proves populated reads and unchanged
	// mutations need no SQL queries or writes, with logical store still open.
	if e = s.db.Close(); e != nil {
		t.Fatal(e)
	}
	meshStoreInbox(t, s, "a", "b", now, 2, 2, 1)
	if _, e = s.MeshPause(); e != nil {
		t.Fatal(e)
	}
	meshStoreAppend(t, s, "a", "b", "two", now, 2, true)
	if e = s.PruneMesh(now); e != nil {
		t.Fatal(e)
	}
	if e = s.MeshAck("a", "b", 0); e != nil {
		t.Fatal(e)
	}
}

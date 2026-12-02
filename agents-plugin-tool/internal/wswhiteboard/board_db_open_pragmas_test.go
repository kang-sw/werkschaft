package wswhiteboard

import (
	"strings"
	"testing"
)

func TestBoardDBOpenPragmasProtectWALInitialization(t *testing.T) {
	if boardDBOpenPragmas[0] != "PRAGMA locking_mode=EXCLUSIVE" {
		t.Fatal("exclusive locking must precede WAL initialization")
	}
	busy, wal, syncMode := -1, -1, -1
	for i, stmt := range boardDBOpenPragmas {
		switch {
		case strings.HasPrefix(stmt, "PRAGMA busy_timeout="):
			busy = i
		case stmt == "PRAGMA journal_mode=WAL":
			wal = i
		case stmt == "PRAGMA synchronous=NORMAL":
			syncMode = i
		}
	}
	if busy < 0 || wal <= busy || syncMode <= wal {
		t.Fatalf("initialization order: busy=%d WAL=%d synchronous=%d", busy, wal, syncMode)
	}
	board, err := openBoardDBHandle(t.TempDir(), BoardDBOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer board.Close()
	for pragma, want := range map[string]int{"busy_timeout": 100, "synchronous": 1, "wal_autocheckpoint": 0, "foreign_keys": 1} {
		var got int
		if err := board.db.QueryRow("PRAGMA " + pragma).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("%s=%d, want %d", pragma, got, want)
		}
	}
}

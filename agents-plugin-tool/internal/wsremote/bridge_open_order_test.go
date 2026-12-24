package wsremote

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wssecret"
)

func TestBridgeOpenOrphanWAL(t *testing.T) {
	for _, tc := range []struct {
		name string
		main []byte // nil: main file absent
	}{{"absent-main", nil}, {"empty-main", []byte{}}} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, BridgeDBName)
			wal := []byte("orphan-wal-bytes-must-survive")
			if tc.main != nil {
				if err := os.WriteFile(path, tc.main, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(path+"-wal", wal, 0600); err != nil {
				t.Fatal(err)
			}
			s, err := openFixtureBridgeStore(t, path, BridgeStoreOptions{})
			if err == nil {
				_ = s.Close()
				t.Fatal("open accepted an orphan WAL")
			}
			if !errors.Is(err, wssecret.ErrMintRefused) || !bytes.Contains([]byte(err.Error()), []byte("ws-mcp credential reset-keyring")) {
				t.Fatalf("err = %v, want wssecret.ErrMintRefused", err)
			}
			got, rerr := os.ReadFile(path + "-wal")
			if rerr != nil || !bytes.Equal(got, wal) {
				t.Fatalf("WAL not preserved: %q, %v", got, rerr)
			}
			info, serr := os.Stat(path)
			switch {
			case tc.main == nil && serr == nil:
				t.Fatal("main file was created")
			case tc.main != nil && (serr != nil || info.Size() != 0):
				t.Fatalf("empty main changed: %v %v", info, serr)
			}
			if _, serr := os.Stat(path + "-shm"); serr == nil {
				t.Fatal("-shm was created")
			}
			if _, serr := os.Stat(filepath.Join(dir, "auth")); serr == nil {
				t.Fatal("a keyring was minted")
			}
		})
	}
}

func TestBridgeOpenEmptyWALStillOpens(t *testing.T) {
	path := filepath.Join(t.TempDir(), BridgeDBName)
	if err := os.WriteFile(path+"-wal", nil, 0600); err != nil {
		t.Fatal(err)
	}
	s, err := openFixtureBridgeStore(t, path, BridgeStoreOptions{})
	if err != nil {
		t.Fatalf("open with an empty WAL: %v", err)
	}
	_ = s.Close()
}

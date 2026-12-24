package wsremote

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
)

func TestAccountCredentialsLegacyWriterRecovery(t *testing.T) {
	for _, mode := range []string{"disconnect", "replace", "backfill"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			relay := accountTestRelay(t, "", nil)
			root := accountTestManager(t, testBridgeStore(t), nil)
			if err := root.Bootstrap(ctx, relay.URL, "bootstrap-secret", "root"); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "bridge.sqlite")
			s, err := openFixtureBridgeStore(t, path, BridgeStoreOptions{})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = s.Close() })
			m := accountTestManager(t, s, nil)
			if err = m.Enroll(ctx, relay.URL, "member"); err != nil {
				t.Fatal(err)
			}
			accountTestApprove(t, root, m, nil)
			if err = m.Sync(ctx); err != nil {
				t.Fatal(err)
			}
			before, cfg, host := s.accountState(), s.ServeConfig(), s.HostIdentity()
			if before.HostToken == "" || before.HostToken != cfg.HostToken {
				t.Fatal("account bearer not checkpointed")
			}
			if mode == "backfill" {
				// The account value is sealed whole: open it, drop the member a
				// pre-bridge record lacks, and reseal it under the same AAD.
				var sealed []byte
				if err = s.conn.QueryRowContext(ctx, "SELECT value FROM bridge_account WHERE singleton=1").Scan(&sealed); err != nil {
					t.Fatal(err)
				}
				raw, err := s.openText("bridge_account", "value", bridgeSingletonRow, sealed)
				if err != nil {
					t.Fatal(err)
				}
				var fields map[string]json.RawMessage
				if err = json.Unmarshal([]byte(raw), &fields); err != nil {
					t.Fatal(err)
				}
				delete(fields, "host_token")
				b, _ := json.Marshal(fields)
				resealed, err := s.sealText("bridge_account", "value", bridgeSingletonRow, string(b))
				if err != nil {
					t.Fatal(err)
				}
				if _, err = s.conn.ExecContext(ctx, "UPDATE bridge_account SET value=? WHERE singleton=1", resealed); err != nil {
					t.Fatal(err)
				}
			} else {
				// Baseline DisconnectServeConfig has no account guard. Disable only its
				// in-memory guard to execute the real legacy writer without changing the
				// account-owned SQLite row, as an old binary does.
				s.mu.Lock()
				s.account = accountStored{State: "none"}
				s.mu.Unlock()
				if err = s.DisconnectServeConfig(); err != nil {
					t.Fatal(err)
				}
				if mode == "replace" {
					c := s.ServeConfig()
					c.TransportKind, c.RelayURL, c.HostToken = TransportDirectRelayWS, "https://other.example", "unrelated-token"
					if err = s.SetServeConfig(c); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err = s.Close(); err != nil {
				t.Fatal(err)
			}
			s, err = openFixtureBridgeStore(t, path, BridgeStoreOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(s.accountState(), before) || s.ServeConfig() != cfg || !(s.HostIdentity().HostID == host.HostID && reflect.DeepEqual(s.HostIdentity().PrivateKey, host.PrivateKey)) {
				t.Fatalf("recovery differs: state=%t config=%t host=%t", reflect.DeepEqual(s.accountState(), before), s.ServeConfig() == cfg, (s.HostIdentity().HostID == host.HostID && reflect.DeepEqual(s.HostIdentity().PrivateKey, host.PrivateKey)))
			}
			var version int
			if err = s.conn.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil || version != bridgeSchemaVersion {
				t.Fatalf("version=%d error=%v", version, err)
			}
			m = accountTestManager(t, s, nil)
			// Concurrent authenticated sync/member requests and RAM snapshots exercise
			// the restored credential path under the race detector without timers.
			var wg sync.WaitGroup
			for i := 0; i < 4; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for j := 0; j < 5; j++ {
						if err := m.Sync(ctx); err != nil {
							t.Error(err)
							return
						}
						m.op.Lock()
						c, err := m.memberClient()
						if err == nil {
							_, err = c.Roster(ctx, 0)
						}
						m.op.Unlock()
						if err != nil {
							t.Error(err)
							return
						}
						_ = m.Status()
						_ = s.accountState()
					}
				}()
			}
			wg.Wait()
			counters := s.Counters()
			for i := 0; i < 10; i++ {
				if err = m.Sync(ctx); err != nil {
					t.Fatal(err)
				}
			}
			if s.Counters() != counters {
				t.Fatal("unchanged sync touched SQLite")
			}
		})
	}
}

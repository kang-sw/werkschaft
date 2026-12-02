package wsremoterelay

import (
	"path/filepath"
	"testing"
	"time"
)

func TestStoreIndexesRetentionAndSingleCiphertext(t *testing.T) {
	path := filepath.Join(t.TempDir(), "relay.sqlite")
	store, err := OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for _, host := range []string{"hostaaaa", "hostbbbb"} {
		if err := store.SaveSlot(host, Slot{"phone", tokenHash(host)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := store.Append("hostaaaa", "phone", ToHost, "message", "YQ", now); err != nil {
		t.Fatal(err)
	}
	for k, v := range store.records {
		if k.kind == "envelope" && v != "" {
			t.Fatal("ciphertext duplicated in record cache")
		}
	}
	for _, status := range []string{"created", "redeemed", "approved", "rejected"} {
		if err := store.SavePair("hostaaaa", Pair{PairingCode: status, Status: status, ExpiresAt: now.Add(-pairTombstoneGrace)}); err != nil {
			t.Fatal(err)
		}
	}
	live := Pair{PairingCode: "live", Status: "created", ExpiresAt: now.Add(time.Minute)}
	if err := store.SavePair("hostbbbb", live); err != nil {
		t.Fatal(err)
	}
	if err := store.PrunePairs(now); err != nil {
		t.Fatal(err)
	}
	pairs, err := store.Pairs("hostaaaa")
	if err != nil || len(pairs) != 0 {
		t.Fatalf("expired pairs: %v %v", pairs, err)
	}
	if _, ok, err := store.Pair("hostbbbb", "live"); err != nil || !ok {
		t.Fatalf("live pair missing: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	pairs, err = store.Pairs("hostaaaa")
	if err != nil || len(pairs) != 0 {
		t.Fatalf("pairs after recovery: %v %v", pairs, err)
	}
	pairs, err = store.Pairs("hostbbbb")
	if err != nil || len(pairs) != 1 || pairs[0] != live {
		t.Fatalf("live pairs after recovery: %v %v", pairs, err)
	}
	slots, err := store.Slots("hostaaaa")
	if err != nil || len(slots) != 1 || slots[0].TokenHash != tokenHash("hostaaaa") {
		t.Fatalf("slots after recovery: %v %v", slots, err)
	}
	rows, _, _, err := store.Queue("hostaaaa", "", ToHost, 0, now)
	if err != nil || len(rows) != 1 || rows[0].Ciphertext != "YQ" {
		t.Fatalf("queue recovery: %v %v", rows, err)
	}
	for k, v := range store.records {
		if k.kind == "envelope" && v != "" {
			t.Fatal("recovery duplicated ciphertext")
		}
	}
	if err := store.Revoke("hostaaaa", "phone"); err != nil {
		t.Fatal(err)
	}
	slots, err = store.Slots("hostaaaa")
	if err != nil || len(slots) != 0 {
		t.Fatalf("revoked slots: %v %v", slots, err)
	}
	slots, err = store.Slots("hostbbbb")
	if err != nil || len(slots) != 1 {
		t.Fatalf("other tenant slots: %v %v", slots, err)
	}
}

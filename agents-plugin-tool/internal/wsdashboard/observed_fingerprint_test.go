package wsdashboard

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestObservedFingerprintTracksSegmentAppendRotationAndLegacyPresence(t *testing.T) {
	dir, id := t.TempDir(), "evidenceprint"
	sessionDir := SessionDir(dir, id)
	if err := os.MkdirAll(sessionDir, 0700); err != nil {
		t.Fatal(err)
	}
	cache := &SnapshotCache{}
	cache.SetLive(dir, id, wslive.Snapshot{SchemaVersion: 1, UpdatedAt: testNow.UnixMilli()})
	read := func(previous LiveStoreFingerprint) LiveStoreFingerprint {
		t.Helper()
		var h bytes.Buffer
		next, _, _ := cache.ReadLiveStoresClock(&h, dir, id, testNow, previous, LiveObserved)
		if next.parts[0] == "" {
			t.Fatal("evidence fingerprint absent")
		}
		return next
	}
	initial := read(LiveStoreFingerprint{})
	log := wslive.NewObservedLog(sessionDir)
	defer log.Close()
	record := func(i int) wslive.ObservedRecord {
		return wslive.ObservedRecord{ModelObservation: wslive.ModelObservation{
			ID: fmt.Sprintf("o%d", i), Model: strings.Repeat("m", 1800) + fmt.Sprint(i), Source: "pi.assistant", At: int64(i + 1),
		}}
	}
	appendRecord := func(i int) {
		t.Helper()
		if err := log.Append([]wslive.ObservedRecord{record(i)}); err != nil {
			t.Fatal(err)
		}
	}
	appendRecord(0)
	first := read(initial)
	if first.parts[0] == initial.parts[0] {
		t.Fatal("first append did not change evidence fingerprint")
	}
	info, err := os.Stat(wslive.ObservedLogPath(sessionDir))
	if err != nil {
		t.Fatal(err)
	}
	appendRecord(1)
	// Freeze mtime to prove that growth alone changes the fingerprint.
	if err := os.Chtimes(wslive.ObservedLogPath(sessionDir), info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	cache.invalidateObserved(sessionDir)
	grown := read(first)
	if grown.parts[0] == first.parts[0] {
		t.Fatal("size-only append did not change evidence fingerprint")
	}
	previous := filepath.Join(sessionDir, wslive.ObservedLogPreviousName)
	rotated := false
	for i := 2; i < 100; i++ {
		appendRecord(i)
		if _, err := os.Stat(previous); err == nil {
			rotated = true
			break
		} else if !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	if !rotated {
		t.Fatal("burst never rotated a segment")
	}
	rotation := read(grown)
	if rotation.parts[0] == grown.parts[0] || strings.Contains(rotation.parts[0], wslive.ObservedLogPreviousName+" absent") {
		t.Fatal("rotation did not add previous segment to fingerprint")
	}
	before := wsstate.FileIOCounters()
	same := read(rotation)
	after := wsstate.FileIOCounters()
	if same.parts[0] != rotation.parts[0] {
		t.Fatal("unchanged evidence fingerprint changed")
	}
	if delta := after["file_io_read_dir"] - before["file_io_read_dir"]; delta != 0 {
		t.Fatalf("unchanged evidence listings=%d, want 0", delta)
	}
	if delta := after["file_io_stat"] - before["file_io_stat"]; delta != 0 {
		t.Fatalf("unchanged evidence stats=%d, want 0", delta)
	}
	legacy := filepath.Join(sessionDir, wslive.ObservedDirName)
	if err := os.Mkdir(legacy, 0700); err != nil {
		t.Fatal(err)
	}
	cache.invalidateObserved(sessionDir)
	mixed := read(same)
	if mixed.parts[0] == same.parts[0] || strings.Contains(mixed.parts[0], wslive.ObservedDirName+" absent") {
		t.Fatal("legacy directory presence did not change fingerprint")
	}
	if err := os.Remove(legacy); err != nil {
		t.Fatal(err)
	}
	cache.invalidateObserved(sessionDir)
	if absent := read(mixed); absent.parts[0] != same.parts[0] {
		t.Fatal("absent legacy directory did not restore fingerprint")
	}
	t.Log("unchanged evidence fingerprint: zero stats/listings; append size, rotation and legacy presence detected")
}

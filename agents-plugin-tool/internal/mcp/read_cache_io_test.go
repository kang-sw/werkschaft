package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// configSnapshotFileReads counts the config file reads performed by wsconfig's
// snapshot cache (wsconfig/ram_snapshot.go) and wsstate.ReadFileCached.
func configSnapshotFileReads() int64 {
	var n int64
	for site, count := range wsstate.FileIOCounters() {
		if strings.HasSuffix(site, ":read_file") &&
			(strings.HasPrefix(site, "file_io_site:wsconfig/ram_snapshot.go:") ||
				strings.HasPrefix(site, "file_io_site:wsstate/read_cache.go:")) {
			n += count
		}
	}
	return n
}

// TestKeyedCallReadsKeyAndConfigAtMostOnce: with sessions.db bound, the keyed
// gate, the handler's root resolution, and the config session overlay share
// one sessions.db identity load on a cold/invalidated entry and hit the bound
// identity cache on warm and write-through calls with zero legacy file I/O.
// Config publication reloads before returning; warm config.get calls perform
// zero config file reads.
//
// The first call for a key also resolves prepare.mode for the prepare gate,
// which adds two identity cache hits: one for the config options lookup and one
// for the session override. The mode is memoized per key and config generation,
// so later calls here add none.
func TestKeyedCallReadsKeyAndConfigAtMostOnce(t *testing.T) {
	wsconfig.CloseWatchers()
	t.Cleanup(wsconfig.CloseWatchers)

	server, _, key := manifestServer(t)
	t.Cleanup(server.Close)
	configPath, err := wsconfig.Path(server.sessionConfigOptions(key))
	if err != nil {
		t.Fatal(err)
	}
	dirs, err := server.sessions.dirs()
	if err != nil {
		t.Fatal(err)
	}
	caches := NewSessionRecordCaches()
	wstestutil.CloseBeforeTempDir(t, caches.Close)
	if err := caches.BindSessions(dirs.cacheRoot()); err != nil {
		t.Fatalf("BindSessions: %v", err)
	}
	server.sessions.records = caches
	writeConfig := func(value string) {
		t.Helper()
		tmp := configPath + ".test.tmp"
		if err := os.MkdirAll(filepath.Dir(configPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(tmp, []byte(`{"overrides":{"acme.limit":"`+value+`"}}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := wsstate.AtomicReplaceFile(tmp, configPath); err != nil {
			t.Fatal(err)
		}
		wsconfig.InvalidatePath(configPath) // same contract as wsconfig writers
	}

	type callObs struct {
		value        any
		configReads  int64
		legacyIO     int64
		hitsDelta    int64
		missesDelta  int64
		invalidDelta int64
		entriesAfter int64
	}
	id := 961000
	get := func() callObs {
		t.Helper()
		id++
		beforeReads := configSnapshotFileReads()
		beforeLegacy := wsstate.FileIOCounters()
		beforeCounts := map[string]int64{}
		caches.identityCounters(beforeCounts)

		resp := keyedCall(t, server, id, key, "config.get", map[string]any{"key": "acme.limit", "format": "json"})

		afterCounts := map[string]int64{}
		caches.identityCounters(afterCounts)
		if toolIsError(t, resp) {
			t.Fatalf("config.get failed: %s", resp)
		}
		var result configGetResult
		if err := json.Unmarshal([]byte(toolText(t, resp)), &result); err != nil {
			t.Fatal(err)
		}
		return callObs{
			value:        result.Value,
			configReads:  configSnapshotFileReads() - beforeReads,
			legacyIO:     legacySessionIODelta(beforeLegacy),
			hitsDelta:    afterCounts["record_cache_hits"] - beforeCounts["record_cache_hits"],
			missesDelta:  afterCounts["record_cache_misses"] - beforeCounts["record_cache_misses"],
			invalidDelta: afterCounts["record_cache_invalidations"] - beforeCounts["record_cache_invalidations"],
			entriesAfter: afterCounts["record_cache_entries"],
		}
	}

	writeConfig("7")
	cold := get()
	if cold.value != float64(7) || cold.entriesAfter != 1 || cold.missesDelta != 1 || cold.hitsDelta != 4 || cold.legacyIO != 0 {
		t.Fatalf("cold keyed call = %+v, want value=7 entries=1 misses=1 hits=4 legacyIO=0", cold)
	}
	warm := get()
	if warm.value != float64(7) || warm.configReads != 0 || warm.missesDelta != 0 || warm.hitsDelta != 3 || warm.invalidDelta != 0 || warm.legacyIO != 0 {
		t.Fatalf("warm keyed call = %+v, want value=7 configReads=0 misses=0 hits=3 invalidations=0 legacyIO=0", warm)
	}

	// An in-process config writer invalidates after replacement.
	writeConfig("9")
	if afterCfg := get(); afterCfg.value != float64(9) || afterCfg.missesDelta != 0 || afterCfg.hitsDelta != 3 || afterCfg.legacyIO != 0 {
		t.Fatalf("call after config change = %+v, want value=9 misses=0 hits=3 legacyIO=0", afterCfg)
	}
	wsconfig.InvalidatePath(configPath)
	if settledCfg := get(); settledCfg.value != float64(9) || settledCfg.configReads != 0 || settledCfg.missesDelta != 0 || settledCfg.hitsDelta != 3 || settledCfg.legacyIO != 0 {
		t.Fatalf("warm call after config change = %+v, want value=9 configReads=0 misses=0 hits=3 legacyIO=0", settledCfg)
	}

	// Write-through session override updates sessions.db and the bound identity
	// cache in place: the next call sees it with zero SQLite misses and zero
	// config reads.
	if err := server.sessions.setOverride(key, "acme.limit", "5"); err != nil {
		t.Fatal(err)
	}
	afterOverride := get()
	if afterOverride.value != float64(5) || afterOverride.configReads != 0 || afterOverride.missesDelta != 0 || afterOverride.hitsDelta != 3 || afterOverride.invalidDelta != 0 || afterOverride.legacyIO != 0 {
		t.Fatalf("call after write-through override = %+v, want value=5 configReads=0 misses=0 hits=3 invalidations=0 legacyIO=0", afterOverride)
	}

	// An invalidated identity entry re-reads sessions.db once across the gate,
	// root resolution, and overlay, and subsequent warm calls hit RAM only.
	row := sessionTestRow(t, server.sessions, key)
	var rec sessionKeyRecord
	if err := json.Unmarshal(row.identity, &rec); err != nil {
		t.Fatal(err)
	}
	if rec.Overrides == nil {
		rec.Overrides = map[string]string{}
	}
	rec.Overrides["acme.limit"] = "3"
	updatedIdentity, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	sessionTestExec(t, server.sessions, key, `UPDATE sessions SET identity = ? WHERE key = ?`, updatedIdentity, key)
	coldReload := get()
	if coldReload.value != float64(3) || coldReload.configReads != 0 || coldReload.missesDelta != 1 || coldReload.hitsDelta != 2 || coldReload.legacyIO != 0 {
		t.Fatalf("call after identity invalidation = %+v, want value=3 configReads=0 misses=1 hits=2 legacyIO=0", coldReload)
	}
	warmReload := get()
	if warmReload.value != float64(3) || warmReload.configReads != 0 || warmReload.missesDelta != 0 || warmReload.hitsDelta != 3 || warmReload.invalidDelta != 0 || warmReload.legacyIO != 0 {
		t.Fatalf("warm call after reload = %+v, want value=3 configReads=0 misses=0 hits=3 invalidations=0 legacyIO=0", warmReload)
	}
}

package wsruntimeupdate

import (
	"archive/tar"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/flock"
)

func fetchOK(t *testing.T, opts Options, want string) Result {
	t.Helper()
	res := Fetch(context.Background(), opts)
	if res.Status != want {
		t.Fatalf("status = %q (error %q, reason %q), want %q", res.Status, res.Error, res.Reason, want)
	}
	return res
}

func fetchErr(t *testing.T, opts Options, fragment string) Result {
	t.Helper()
	res := Fetch(context.Background(), opts)
	if res.Status != StatusError || !strings.Contains(res.Error, fragment) {
		t.Fatalf("status = %q error = %q, want error containing %q", res.Status, res.Error, fragment)
	}
	if res.Dir != "" {
		t.Fatalf("error result names dir %q", res.Dir)
	}
	return res
}

// assertNoLeftovers fails when a partial dir or temp download remains in into.
func assertNoLeftovers(t *testing.T, into string) {
	t.Helper()
	entries, err := os.ReadDir(into)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), partialSuffix) || strings.HasPrefix(entry.Name(), downloadPrefix) {
			t.Fatalf("leftover %s in %s", entry.Name(), into)
		}
	}
}

func TestFetchInstallsTarGzThenPresent(t *testing.T) {
	feed := newTestFeed(t)
	platform := "darwin-arm64"
	archive := buildTarGz(t, runtimePackage(t, "0.55.1", platform))
	feed.publish(archive, platform, formatTarGz, nil)
	into := t.TempDir()
	opts := feed.options(into, platform)
	opts.CurrentVersion = "0.55.0"
	fixed := time.Date(2026, 11, 29, 1, 2, 3, 0, time.UTC)
	opts.Now = func() time.Time { return fixed }

	res := fetchOK(t, opts, StatusInstalled)
	sha := sha256Hex(archive)
	wantDir := filepath.Join(into, "0.55.1-"+sha[:16])
	if res.Dir != wantDir || res.Version != "0.55.1" || res.ArchiveSHA256 != sha || res.MinShellAPI != 1 ||
		res.MCPProtocol != testProtocol || res.Channel != "stable" || res.Error != "" {
		t.Fatalf("result = %+v", res)
	}
	var marker Marker
	data, err := os.ReadFile(filepath.Join(wantDir, MarkerName))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &marker); err != nil {
		t.Fatal(err)
	}
	want := Marker{SchemaVersion: 1, Version: "0.55.1", Channel: "stable", ArchiveSHA256: sha, MinShellAPI: 1,
		MCPProtocol: testProtocol, Platform: platform, FetchedAt: "2026-11-29T01:02:03Z"}
	if marker != want {
		t.Fatalf("marker = %+v, want %+v", marker, want)
	}
	if _, err := os.Stat(filepath.Join(wantDir, "rsrc", "readme.md")); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(wantDir, "ws-mcp"))
		if err != nil || info.Mode().Perm() != 0o755 {
			t.Fatalf("binary mode = %v, %v; want 0755", info, err)
		}
	}
	assertNoLeftovers(t, into)

	again := fetchOK(t, opts, StatusPresent)
	if again.Dir != wantDir || feed.archiveHits.Load() != 1 {
		t.Fatalf("second fetch dir %q, archive hits %d; want %q and 1", again.Dir, feed.archiveHits.Load(), wantDir)
	}
}

func TestFetchInstallsZipForWindows(t *testing.T) {
	feed := newTestFeed(t)
	platform := "windows-amd64"
	archive := buildZip(t, runtimePackage(t, "0.55.1", platform))
	feed.publish(archive, platform, formatZip, nil)
	into := t.TempDir()
	res := fetchOK(t, feed.options(into, platform), StatusInstalled)
	if _, err := os.Stat(filepath.Join(res.Dir, "ws-mcp.exe")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(res.Dir, "rsrc", "readme.md")); err != nil {
		t.Fatal(err)
	}
	assertNoLeftovers(t, into)
}

func TestFetchRejectsSignatureProblems(t *testing.T) {
	feed := newTestFeed(t)
	platform := "linux-amd64"
	feed.publish(buildTarGz(t, runtimePackage(t, "0.55.1", platform)), platform, formatTarGz, nil)
	into := t.TempDir()
	opts := feed.options(into, platform)

	feed.setSig(feed.signer.sign([]byte("other bytes"), "0.55.1"))
	fetchErr(t, opts, "could not verify")

	other := newTestSigner(t)
	feed.setSig(other.sign(feed.rawManifest(), "0.55.1"))
	fetchErr(t, opts, "mismatched key")
	other.id = feed.signer.id // same key id, different key
	feed.setSig(other.sign(feed.rawManifest(), "0.55.1"))
	fetchErr(t, opts, "could not verify")

	feed.setSig(feed.signer.sign(feed.rawManifest(), "0.55.2"))
	fetchErr(t, opts, "does not bind version 0.55.1")

	feed.setSig("not base64!")
	fetchErr(t, opts, "base64")
	if feed.archiveHits.Load() != 0 {
		t.Fatalf("archive downloaded %d times despite bad signatures", feed.archiveHits.Load())
	}
}

func TestFetchRejectsInvalidSignedManifest(t *testing.T) {
	feed := newTestFeed(t)
	platform := "linux-amd64"
	archive := buildTarGz(t, runtimePackage(t, "0.55.1", platform))
	into := t.TempDir()
	opts := feed.options(into, platform)
	for name, tc := range map[string]struct {
		edit func(map[string]any)
		want string
	}{
		"channel": {func(m map[string]any) { m["channel"] = "canary" }, "does not match requested channel"},
		"schema":  {func(m map[string]any) { m["schema_version"] = 2 }, "schema_version"},
		"semver":  {func(m map[string]any) { m["version"] = "0.55.01" }, "invalid runtime manifest version"},
		"build":   {func(m map[string]any) { m["version"] = "0.55.1+7" }, "invalid runtime manifest version"},
		"http": {func(m map[string]any) {
			m["platforms"].(map[string]any)[platform].(map[string]any)["url"] = "http://example.com/pkg"
		}, "must use https"},
		"format": {func(m map[string]any) {
			m["platforms"].(map[string]any)[platform].(map[string]any)["format"] = "7z"
		}, "unsupported format"},
	} {
		feed.publish(archive, platform, formatTarGz, tc.edit)
		t.Run(name, func(t *testing.T) { fetchErr(t, opts, tc.want) })
	}
	opts.Pubkey = ""
	fetchErr(t, opts, "no runtime update public key configured")
}

func TestFetchRejectsBadArchiveDigestAndSize(t *testing.T) {
	feed := newTestFeed(t)
	platform := "linux-amd64"
	archive := buildTarGz(t, runtimePackage(t, "0.55.1", platform))
	into := t.TempDir()
	opts := feed.options(into, platform)

	feed.publish(archive, platform, formatTarGz, func(m map[string]any) {
		m["platforms"].(map[string]any)[platform].(map[string]any)["sha256"] = sha256Hex([]byte("x"))
	})
	fetchErr(t, opts, "sha256")
	assertNoLeftovers(t, into)

	feed.publish(archive, platform, formatTarGz, func(m map[string]any) {
		m["platforms"].(map[string]any)[platform].(map[string]any)["size"] = len(archive) - 1
	})
	fetchErr(t, opts, "larger than")
	assertNoLeftovers(t, into)

	feed.publish(archive, platform, formatTarGz, func(m map[string]any) {
		delete(m["platforms"].(map[string]any)[platform].(map[string]any), "size")
	})
	opts.archiveMax = int64(len(archive) / 2)
	fetchErr(t, opts, "larger than")
	assertNoLeftovers(t, into)
}

func TestFetchCompatibilityAndCurrency(t *testing.T) {
	feed := newTestFeed(t)
	platform := "linux-amd64"
	archive := buildTarGz(t, runtimePackage(t, "0.55.1", platform))
	into := t.TempDir()
	opts := feed.options(into, platform)

	feed.publish(archive, platform, formatTarGz, func(m map[string]any) { m["min_shell_api"] = 2 })
	res := fetchOK(t, opts, StatusIncompatible)
	if res.MinShellAPI != 2 || res.Dir != "" {
		t.Fatalf("incompatible result = %+v", res)
	}
	feed.publish(archive, platform, formatTarGz, func(m map[string]any) { m["mcp_protocol"] = "2099-01-01" })
	fetchOK(t, opts, StatusIncompatible)
	feed.publish(archive, platform, formatTarGz, nil)
	other := opts
	other.Platform = "darwin-amd64"
	fetchOK(t, other, StatusIncompatible)

	// 0.55.1-dev precedes 0.55.1 under SemVer, so it is no longer up to date
	// (TestFetchCurrentVersionPrecedence covers that it installs).
	for _, current := range []string{"0.55.1", "0.55.1+build.2", "0.56.0", "0.56.0-dev", "1.0.0-canary.1"} {
		cur := opts
		cur.CurrentVersion = current
		fetchOK(t, cur, StatusUpToDate)
	}
	bad := opts
	bad.CurrentVersion = "latest"
	fetchErr(t, bad, "invalid current version")
	if feed.archiveHits.Load() != 0 {
		t.Fatalf("archive downloaded %d times for non-installing statuses", feed.archiveHits.Load())
	}
}

func TestFetchQuarantinedTarget(t *testing.T) {
	feed := newTestFeed(t)
	platform := "linux-amd64"
	archive := buildTarGz(t, runtimePackage(t, "0.55.1", platform))
	feed.publish(archive, platform, formatTarGz, nil)
	into := t.TempDir()
	name := "0.55.1-" + sha256Hex(archive)[:16]
	list := `{"schema_version":1,"entries":[{"dir":"` + name + `","version":"0.55.1","reason":"unhealthy","at":"2026-11-29T00:00:00Z"}]}`
	if err := os.WriteFile(filepath.Join(into, QuarantineName), []byte(list), 0o644); err != nil {
		t.Fatal(err)
	}
	res := fetchOK(t, feed.options(into, platform), StatusQuarantined)
	if res.Dir != filepath.Join(into, name) || feed.archiveHits.Load() != 0 {
		t.Fatalf("quarantined result %+v, archive hits %d", res, feed.archiveHits.Load())
	}
	if err := os.WriteFile(filepath.Join(into, QuarantineName), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	fetchErr(t, feed.options(into, platform), "invalid quarantine.json")
}

func TestFetchCleansPartialAfterFailure(t *testing.T) {
	feed := newTestFeed(t)
	platform := "linux-amd64"
	into := t.TempDir()
	opts := feed.options(into, platform)

	traversal := append(runtimePackage(t, "0.55.1", platform), pkgFile{name: "../evil", body: []byte("x")})
	feed.publish(buildTarGz(t, traversal), platform, formatTarGz, nil)
	fetchErr(t, opts, "unsafe archive entry")
	if _, err := os.Stat(filepath.Join(filepath.Dir(into), "evil")); err == nil {
		t.Fatal("traversal entry escaped the staging directory")
	}
	assertNoLeftovers(t, into)

	link := append(runtimePackage(t, "0.55.1", platform), pkgFile{name: "link", typeflag: tar.TypeSymlink, linkname: "/etc/passwd"})
	feed.publish(buildTarGz(t, link), platform, formatTarGz, nil)
	fetchErr(t, opts, "not a regular file or directory")
	assertNoLeftovers(t, into)

	wrong := runtimePackage(t, "0.55.0", platform) // metadata version differs from manifest
	archive := buildTarGz(t, wrong)
	feed.publish(archive, platform, formatTarGz, nil)
	stale := filepath.Join(into, "0.55.1-"+sha256Hex(archive)[:16]+partialSuffix)
	if err := os.MkdirAll(filepath.Join(stale, "junk"), 0o755); err != nil {
		t.Fatal(err)
	}
	fetchErr(t, opts, "does not match manifest version")
	assertNoLeftovers(t, into)

	good := buildTarGz(t, runtimePackage(t, "0.55.1", platform))
	feed.publish(good, platform, formatTarGz, nil)
	staleGood := filepath.Join(into, "0.55.1-"+sha256Hex(good)[:16]+partialSuffix)
	if err := os.MkdirAll(filepath.Join(staleGood, "junk"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(into, downloadPrefix+"crashed.tmp"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	res := fetchOK(t, opts, StatusInstalled)
	if _, err := os.Stat(filepath.Join(res.Dir, "junk")); err == nil {
		t.Fatal("stale partial content survived into the staged runtime")
	}
	assertNoLeftovers(t, into)
}

func TestFetchRefusesForeignExistingDirAndConcurrentFetch(t *testing.T) {
	feed := newTestFeed(t)
	platform := "linux-amd64"
	archive := buildTarGz(t, runtimePackage(t, "0.55.1", platform))
	feed.publish(archive, platform, formatTarGz, nil)
	into := t.TempDir()
	opts := feed.options(into, platform)

	lock := flock.New(filepath.Join(into, lockName))
	if ok, err := lock.TryLock(); err != nil || !ok {
		t.Fatalf("TryLock = %v, %v", ok, err)
	}
	fetchErr(t, opts, "another runtime fetch is in progress")
	if err := lock.Unlock(); err != nil {
		t.Fatal(err)
	}

	foreign := filepath.Join(into, "0.55.1-"+sha256Hex(archive)[:16])
	if err := os.MkdirAll(foreign, 0o755); err != nil {
		t.Fatal(err)
	}
	fetchErr(t, opts, "has no readable")
	if err := os.WriteFile(filepath.Join(foreign, MarkerName), []byte(`{"schema_version":1,"version":"0.55.0","archive_sha256":"`+sha256Hex(archive)+`"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	fetchErr(t, opts, "does not match the manifest")
	if feed.archiveHits.Load() != 0 {
		t.Fatalf("archive downloaded %d times", feed.archiveHits.Load())
	}
}

func TestCheckURL(t *testing.T) {
	for _, ok := range []string{"https://example.com/a", "http://127.0.0.1:8080/a", "http://localhost/a", "http://[::1]:1/a"} {
		if err := checkURL(ok); err != nil {
			t.Errorf("checkURL(%s) = %v", ok, err)
		}
	}
	for _, bad := range []string{"http://example.com/a", "ftp://example.com/a", "file:///etc/passwd", "https://", "http://127.0.0.1.example.com/a"} {
		if err := checkURL(bad); err == nil {
			t.Errorf("checkURL(%s) accepted", bad)
		}
	}
}

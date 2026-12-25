package wscodeindex

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The guard tests never reach the internet: loaders use refusingTransport or
// a client trusting only httptest TLS fixtures, and pack URLs point at those
// fixtures.

type refusingTransport struct{ calls atomic.Int32 }

func (rt *refusingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	rt.calls.Add(1)
	return nil, errors.New("network disabled in grammar guard tests")
}

const offlinePackURL = "https://grammar-fixture.invalid/pack.tar.gz"

// guardGrammars is a small pinned subset so crafted packs stay cheap; the
// loader treats whatever sums it is given as the trust anchor.
var guardGrammars = []string{"go", "json"}

type guardFixture struct {
	blobs map[string][]byte
	files map[string][]byte // attribution file contents
	sums  grammarSums
}

func newGuardFixture(t *testing.T) guardFixture {
	t.Helper()
	moduleDir, _ := pinnedGrammarModule(t)
	f := guardFixture{
		blobs: map[string][]byte{}, files: map[string][]byte{},
		sums: grammarSums{blobs: map[string][sha256.Size]byte{}, files: map[string][sha256.Size]byte{}},
	}
	for _, name := range guardGrammars {
		data := pinnedGrammarBlob(t, moduleDir, name)
		f.blobs[name] = data
		f.sums.blobs[name] = sha256.Sum256(data)
	}
	for _, name := range grammarAttributionFiles {
		data := []byte("guard fixture " + name + "\n")
		f.files[name] = data
		f.sums.files[name] = sha256.Sum256(data)
	}
	return f
}

type tarEntry struct {
	name     string
	data     []byte
	typeflag byte
}

// entries returns a valid pack: the attribution files, then the blobs.
func (f guardFixture) entries() []tarEntry {
	var out []tarEntry
	for _, name := range grammarAttributionFiles {
		out = append(out, tarEntry{name: name, data: f.files[name]})
	}
	for _, name := range guardGrammars {
		out = append(out, tarEntry{name: name + ".bin", data: f.blobs[name]})
	}
	return out
}

// entry returns the valid entry named name.
func (f guardFixture) entry(t *testing.T, name string) tarEntry {
	t.Helper()
	for _, e := range f.entries() {
		if e.name == name {
			return e
		}
	}
	t.Fatalf("no fixture entry %s", name)
	return tarEntry{}
}

// replaced returns the valid entries with the one named name swapped for e,
// in place.
func (f guardFixture) replaced(name string, e tarEntry) []tarEntry {
	out := f.entries()
	for i := range out {
		if out[i].name == name {
			out[i] = e
		}
	}
	return out
}

// without returns the valid entries minus the one named name.
func (f guardFixture) without(name string) []tarEntry {
	return slices.DeleteFunc(f.entries(), func(e tarEntry) bool { return e.name == name })
}

// writeGuardDir writes entries as flat files into dir.
func writeGuardDir(t *testing.T, dir string, entries []tarEntry) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if err := os.WriteFile(filepath.Join(dir, e.name), e.data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func writeTestTarGz(t *testing.T, entries []tarEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		flag := e.typeflag
		if flag == 0 {
			flag = tar.TypeReg
		}
		hdr := &tar.Header{Typeflag: flag, Name: e.name, Mode: 0o644, Size: int64(len(e.data))}
		if flag != tar.TypeReg {
			hdr.Size = 0
			if flag == tar.TypeSymlink || flag == tar.TypeLink {
				hdr.Linkname = "go.bin"
			}
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if flag == tar.TypeReg {
			if _, err := tw.Write(e.data); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := errors.Join(tw.Close(), gz.Close()); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// corruptions returns the corruption matrix for data, keyed by kind. A nil
// value means the file is absent ("missing") or the bytes are nil ("nil").
func corruptions(data []byte) map[string][]byte {
	flipped := bytes.Clone(data)
	flipped[len(flipped)/2] ^= 0x40
	return map[string][]byte{
		"nil":       nil,
		"empty":     {},
		"garbage":   []byte("this is not a grammar blob \x00\xff\x13"),
		"truncated": bytes.Clone(data[:len(data)/2]),
		"bitflip":   flipped,
	}
}

func fetchState(l *grammarLoader, dir string) (running, present bool, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	st := l.fetches[dir]
	if st == nil {
		return false, false, nil
	}
	return st.running, true, st.err
}

// waitFetchFailed waits for the install of dir to finish with an error.
func waitFetchFailed(t *testing.T, l *grammarLoader, dir string) error {
	t.Helper()
	var last error
	wstestutil.Wait(t, "grammar install failed", func() (bool, string) {
		running, present, err := fetchState(l, dir)
		last = err
		return present && !running && err != nil, fmt.Sprintf("present=%v running=%v err=%v", present, running, err)
	})
	return last
}

func waitLanguage(t *testing.T, l *grammarLoader, opts Options, name string) {
	t.Helper()
	wstestutil.Wait(t, name+" grammar ready", func() (bool, string) {
		lang, status, err := l.language(context.Background(), opts, name)
		return lang != nil, fmt.Sprintf("status=%q err=%v", status, err)
	})
}

func dirSnapshot(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]byte{}
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		out[e.Name()] = data
	}
	return out
}

func assertNoInstallLeftovers(t *testing.T, cacheRoot string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(grammarCacheDir(cacheRoot)))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != filepath.Base(grammarCacheDir(cacheRoot)) {
			t.Errorf("install left %s behind", e.Name())
		}
	}
}

func assertNoSecret(t *testing.T, what, text string, secrets ...string) {
	t.Helper()
	for _, s := range secrets {
		if strings.Contains(text, s) {
			t.Errorf("%s leaks %q: %s", what, s, text)
		}
	}
}

func TestGrammarSumsCorruptionMatrix(t *testing.T) {
	good := grammarSumsFile
	lines := strings.SplitAfter(good, "\n")
	attribution := func(name string) string {
		for _, line := range lines {
			if strings.HasSuffix(line, "  "+name+"\n") {
				return line
			}
		}
		t.Fatalf("SHA256SUMS has no %s line", name)
		return ""
	}
	without := func(names ...string) string {
		out := good
		for _, name := range names {
			out = strings.Replace(out, attribution(name), "", 1)
		}
		return out
	}
	zero := strings.Repeat("0", 64)
	cases := map[string]string{
		"missing":          "",
		"whitespace only":  "   \t \n",
		"whitespace line":  lines[0] + "  \n" + strings.Join(lines[1:], ""),
		"crlf blank line":  lines[0] + "\r\n" + strings.Join(lines[1:], ""),
		"garbage":          "\x00\xffnot a manifest\n",
		"one field":        strings.Fields(lines[0])[0] + "\n",
		"three fields":     strings.TrimSpace(lines[0]) + " extra\n",
		"short digest":     "abcd  go.bin\n",
		"truncated":        good[:len(good)/2],
		"pack only":        lines[len(lines)-2],
		"blobs only":       strings.Join(lines[:len(lines)-2], ""),
		"duplicate blob":   lines[0] + good,
		"unexpected file":  strings.Repeat("0", 64) + "  ../escape.bin\n" + good,
		"duplicate pack":   good + lines[len(lines)-2],
		"non-hex digest":   strings.Repeat("z", 64) + "  go.bin\n" + good,
		"uppercase name":   strings.Repeat("0", 64) + "  Go.bin\n" + good,
		"non-bin blob":     strings.Repeat("0", 64) + "  go.txt\n" + good,
		"empty name blob":  strings.Repeat("0", 64) + "  .bin\n" + good,
		"trailing garbage": good + "garbage\n",

		"no attribution":         without(grammarAttributionFiles...),
		"no LICENSE":             without("LICENSE"),
		"no README":              without("README"),
		"no THIRD_PARTY_NOTICES": without("THIRD_PARTY_NOTICES"),
		"duplicate attribution":  good + attribution("LICENSE"),
		"attribution traversal":  zero + "  ../LICENSE\n" + good,
		"attribution nested":     zero + "  docs/README\n" + good,
		"attribution lowercase":  zero + "  license\n" + good,
		"attribution unknown":    zero + "  NOTICE\n" + good,
	}
	for name, text := range cases {
		t.Run(name, func(t *testing.T) {
			sums, err := parseGrammarSums(text)
			if err == nil {
				t.Fatalf("accepted a corrupt manifest: %d blobs", len(sums.blobs))
			}
			if sums.blobs != nil {
				t.Fatal("a rejected manifest still returned digests")
			}
			l := newGrammarLoaderWith(sums, err, &http.Client{Transport: &refusingTransport{}}, offlinePackURL)
			defer l.close()
			lang, status, lerr := l.language(context.Background(), Options{CacheRoot: t.TempDir()}, "go")
			if lang != nil || status != grammarPartial || !errors.Is(lerr, err) {
				t.Fatalf("loader over a corrupt manifest: lang=%v status=%q err=%v", lang != nil, status, lerr)
			}
		})
	}

	// A bit flip inside a digest keeps the manifest well formed, so the
	// loader must refuse the pinned bytes against the flipped digest.
	i := strings.Index(good, "  go.bin")
	j := strings.LastIndex(good[:i], "\n") + 1
	flipped := []byte(good)
	if flipped[j] == '0' {
		flipped[j] = '1'
	} else {
		flipped[j] = '0'
	}
	sums, err := parseGrammarSums(string(flipped))
	if err != nil {
		t.Fatalf("bit-flipped digest should still parse: %v", err)
	}
	moduleDir, _ := pinnedGrammarModule(t)
	local := t.TempDir()
	if err := os.WriteFile(filepath.Join(local, "go.bin"), pinnedGrammarBlob(t, moduleDir, "go"), 0o644); err != nil {
		t.Fatal(err)
	}
	l := newGrammarLoaderWith(sums, nil, &http.Client{Transport: &refusingTransport{}}, offlinePackURL)
	defer l.close()
	lang, status, lerr := l.language(context.Background(), Options{LocalDir: local}, "go")
	if lang != nil || status != grammarPartial || !errors.Is(lerr, errGrammarDigest) {
		t.Fatalf("pinned blob under a flipped digest: lang=%v status=%q err=%v", lang != nil, status, lerr)
	}
}

// TestGrammarDecodeCorruptionMatrix drives corrupt bytes past the digest
// check (the digest is computed over the corrupt bytes) so the decoder and
// its recover boundary see them.
func TestGrammarDecodeCorruptionMatrix(t *testing.T) {
	f := newGuardFixture(t)
	for kind, data := range corruptions(f.blobs["json"]) {
		t.Run(kind, func(t *testing.T) {
			lang, _, err := loadGrammarLanguage("json", data)
			if lang != nil || err == nil {
				t.Fatalf("decoder accepted %s bytes: lang=%v err=%v", kind, lang != nil, err)
			}
			if kind == "nil" {
				return // a nil file cannot exist on disk
			}
			local := t.TempDir()
			if err := os.WriteFile(filepath.Join(local, "json.bin"), data, 0o644); err != nil {
				t.Fatal(err)
			}
			sums := grammarSums{blobs: map[string][sha256.Size]byte{"json": sha256.Sum256(data)}}
			rt := &refusingTransport{}
			l := newGrammarLoaderWith(sums, nil, &http.Client{Transport: rt}, offlinePackURL)
			defer l.close()
			lang, status, err := l.language(context.Background(), Options{LocalDir: local}, "json")
			if lang != nil || status != grammarPartial || !errors.Is(err, errGrammarDecode) {
				t.Fatalf("loader decoded %s bytes: lang=%v status=%q err=%v", kind, lang != nil, status, err)
			}
			if rt.calls.Load() != 0 {
				t.Fatal("a local decode failure reached the network")
			}
		})
	}
	if lang, _, err := loadGrammarLanguage("json", f.blobs["json"]); err != nil || lang == nil {
		t.Fatalf("pristine blob: lang=%v err=%v", lang != nil, err)
	}
}

func TestGrammarLocalDirCorruptionMatrix(t *testing.T) {
	f := newGuardFixture(t)
	cases := corruptions(f.blobs["go"])
	delete(cases, "nil")
	cases["missing"] = nil
	cases["oversize"] = make([]byte, maxGrammarBlobBytes+1)
	for kind, data := range cases {
		t.Run(kind, func(t *testing.T) {
			local := t.TempDir()
			if kind != "missing" {
				if err := os.WriteFile(filepath.Join(local, "go.bin"), data, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			rt := &refusingTransport{}
			l := newGrammarLoaderWith(f.sums, nil, &http.Client{Transport: rt}, offlinePackURL)
			defer l.close()
			now := time.Unix(1_000_000, 0)
			l.now = func() time.Time { return now }
			opts := Options{LocalDir: local}
			lang, status, err := l.language(context.Background(), opts, "go")
			notes := l.grammarNotes(opts)
			switch kind {
			case "missing":
				if lang != nil || status != grammarOffline || err == nil || len(notes) != 0 {
					t.Fatalf("missing local blob without a cache root: lang=%v status=%q err=%v notes=%q", lang != nil, status, err, notes)
				}
			default:
				if lang != nil || status != grammarPartial || err == nil {
					t.Fatalf("lang=%v status=%q err=%v", lang != nil, status, err)
				}
				if kind != "oversize" && !errors.Is(err, errGrammarDigest) {
					t.Fatalf("err = %v, want a digest mismatch", err)
				}
				if len(notes) != 1 || !strings.Contains(notes[0], "local grammar go skipped") {
					t.Fatalf("notes = %q", notes)
				}
			}
			if rt.calls.Load() != 0 {
				t.Fatal("a local fault reached the network")
			}

			// Repair the file: the remembered miss holds until the retry
			// window passes, then the source loads and its note clears.
			if err := os.WriteFile(filepath.Join(local, "go.bin"), f.blobs["go"], 0o644); err != nil {
				t.Fatal(err)
			}
			now = now.Add(grammarRetryMin + time.Second)
			lang, status, err = l.language(context.Background(), opts, "go")
			if lang == nil || status != "" || err != nil {
				t.Fatalf("repaired local blob: lang=%v status=%q err=%v", lang != nil, status, err)
			}
			if notes := l.grammarNotes(opts); len(notes) != 0 {
				t.Fatalf("note survived the repair: %q", notes)
			}
		})
	}
	t.Run("not a regular file", func(t *testing.T) {
		local := t.TempDir()
		if err := os.Mkdir(filepath.Join(local, "go.bin"), 0o755); err != nil {
			t.Fatal(err)
		}
		l := newGrammarLoaderWith(f.sums, nil, &http.Client{Transport: &refusingTransport{}}, offlinePackURL)
		defer l.close()
		lang, status, err := l.language(context.Background(), Options{LocalDir: local}, "go")
		if lang != nil || status != grammarPartial || err == nil {
			t.Fatalf("directory as blob: lang=%v status=%q err=%v", lang != nil, status, err)
		}
	})
}

// TestGrammarCacheIsSourceAware checks that a language verified under one
// LocalDir or cache root never answers a request configured with another.
func TestGrammarCacheIsSourceAware(t *testing.T) {
	f := newGuardFixture(t)
	archive := writeTestTarGz(t, f.entries())
	sums := f.sums
	sums.pack = sha256.Sum256(archive)
	var requests atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write(archive)
	}))
	defer srv.Close()
	l := newGrammarLoaderWith(sums, nil, srv.Client(), srv.URL+"/pack.tar.gz")
	defer l.close()
	ctx := context.Background()

	goodDir, badDir := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(goodDir, "go.bin"), f.blobs["go"], 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(badDir, "go.bin"), []byte("tampered"), 0o644); err != nil {
		t.Fatal(err)
	}
	good, bad := Options{LocalDir: goodDir}, Options{LocalDir: badDir}
	if lang, status, err := l.language(ctx, good, "go"); lang == nil || status != "" || err != nil {
		t.Fatalf("valid local dir: lang=%v status=%q err=%v", lang != nil, status, err)
	}
	lang, status, err := l.language(ctx, bad, "go")
	if lang != nil || status != grammarPartial || !errors.Is(err, errGrammarDigest) {
		t.Fatalf("tampered local dir after another dir loaded go: lang=%v status=%q err=%v", lang != nil, status, err)
	}
	if notes := l.grammarNotes(bad); len(notes) != 1 || !strings.Contains(notes[0], "go") {
		t.Fatalf("tampered dir notes = %q", notes)
	}
	if notes := l.grammarNotes(good); len(notes) != 0 {
		t.Fatalf("another local dir's note leaked: %q", notes)
	}
	if notes := l.grammarNotes(Options{}); len(notes) != 0 {
		t.Fatalf("a request without a local dir saw notes: %q", notes)
	}
	if lang, _, _ := l.language(ctx, Options{LocalDir: goodDir + string(filepath.Separator)}, "go"); lang == nil {
		t.Fatal("an equivalent local dir spelling missed the cache")
	}

	// A cache root switch must not reuse a language verified under another.
	warmRoot, coldRoot := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(grammarCacheDir(warmRoot), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(grammarCacheDir(warmRoot), "go.bin"), f.blobs["go"], 0o644); err != nil {
		t.Fatal(err)
	}
	if lang, status, err := l.language(ctx, Options{CacheRoot: warmRoot}, "go"); lang == nil || status != "" || err != nil {
		t.Fatalf("warm cache root: lang=%v status=%q err=%v", lang != nil, status, err)
	}
	if requests.Load() != 0 {
		t.Fatal("a warm cache root downloaded")
	}
	cold := Options{CacheRoot: coldRoot}
	lang, status, err = l.language(ctx, cold, "go")
	if lang != nil || status != grammarDownloading || !errors.Is(err, errGrammarDownloading) {
		t.Fatalf("cold cache root after a warm one: lang=%v status=%q err=%v", lang != nil, status, err)
	}
	waitLanguage(t, l, cold, "go")
	if n := requests.Load(); n != 1 {
		t.Fatalf("pack requested %d times, want 1", n)
	}
	l.mu.Lock()
	fetches := len(l.fetches)
	l.mu.Unlock()
	if fetches != 0 {
		t.Fatalf("%d fetch states retained after a successful install", fetches)
	}
}

func TestGrammarInstallMirrorOverTLS(t *testing.T) {
	f := newGuardFixture(t)
	archive := writeTestTarGz(t, f.entries())
	sums := f.sums
	sums.pack = sha256.Sum256(archive)
	var primary, mirror atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/mirror/" + grammarPackName:
			mirror.Add(1)
			_, _ = w.Write(archive)
		default:
			primary.Add(1)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	l := newGrammarLoaderWith(sums, nil, srv.Client(), srv.URL+"/primary.tar.gz")
	defer l.close()
	opts := Options{CacheRoot: t.TempDir(), MirrorURL: srv.URL + "/mirror/"}
	if err := ValidateMirrorURL(opts.MirrorURL); err != nil {
		t.Fatal(err)
	}
	waitLanguage(t, l, opts, "json")
	if mirror.Load() != 1 || primary.Load() != 0 {
		t.Fatalf("mirror served %d, primary %d; want 1 and 0", mirror.Load(), primary.Load())
	}
	if notes := l.grammarNotes(opts); len(notes) != 0 {
		t.Fatalf("notes = %q", notes)
	}
	assertNoInstallLeftovers(t, opts.CacheRoot)
}

// TestGrammarInstallRejectsDowngrade covers non-HTTPS mirrors and redirect
// hops, and checks that errors and notes never carry mirror credentials, a
// query, or a signed redirect URL.
func TestGrammarInstallRejectsDowngrade(t *testing.T) {
	f := newGuardFixture(t)
	archive := writeTestTarGz(t, f.entries())
	sums := f.sums
	sums.pack = sha256.Sum256(archive)
	var plain atomic.Int32
	plainSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		plain.Add(1)
		_, _ = w.Write(archive)
	}))
	defer plainSrv.Close()
	var srvURL string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/good.tar.gz":
			_, _ = w.Write(archive)
		case strings.HasPrefix(r.URL.Path, "/downgrade/"):
			http.Redirect(w, r, plainSrv.URL+"/signed/pack.tar.gz?X-Amz-Signature=SECRETSIG", http.StatusFound)
		case r.URL.Path == "/to-signed.tar.gz":
			http.Redirect(w, r, srvURL+"/signed/pack.tar.gz?X-Amz-Signature=SECRETSIG", http.StatusFound)
		case r.URL.Path == "/signed/pack.tar.gz":
			// Drop the connection so the client error names this hop.
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				_ = conn.Close()
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL
	secrets := []string{"SECRETSIG", "hunter2", "SECRETTOKEN", "/signed/"}

	t.Run("redirect to http falls back to the release URL", func(t *testing.T) {
		l := newGrammarLoaderWith(sums, nil, srv.Client(), srv.URL+"/good.tar.gz")
		defer l.close()
		opts := Options{CacheRoot: t.TempDir(), MirrorURL: srv.URL + "/downgrade/"}
		waitLanguage(t, l, opts, "go")
		if plain.Load() != 0 {
			t.Fatal("the client followed a redirect to plain HTTP")
		}
	})

	t.Run("redirect failures stay redacted", func(t *testing.T) {
		l := newGrammarLoaderWith(sums, nil, srv.Client(), srv.URL+"/to-signed.tar.gz")
		defer l.close()
		opts := Options{CacheRoot: t.TempDir(), MirrorURL: srv.URL + "/downgrade/"}
		if _, status, _ := l.language(context.Background(), opts, "go"); status != grammarDownloading {
			t.Fatalf("status = %q", status)
		}
		err := waitFetchFailed(t, l, grammarCacheDir(opts.CacheRoot))
		if !strings.Contains(err.Error(), "redirect to http://") {
			t.Errorf("downgrade error does not explain the rejected hop: %v", err)
		}
		assertNoSecret(t, "install error", err.Error(), secrets...)
		_, status, lerr := l.language(context.Background(), opts, "go")
		if status != grammarOffline || lerr == nil {
			t.Fatalf("after failure: status=%q err=%v", status, lerr)
		}
		assertNoSecret(t, "language error", lerr.Error(), secrets...)
		if plain.Load() != 0 {
			t.Fatal("the client followed a redirect to plain HTTP")
		}
		assertNoInstallLeftovers(t, opts.CacheRoot)
	})

	t.Run("invalid mirror is skipped with a redacted note", func(t *testing.T) {
		for _, mirror := range []string{
			plainSrv.URL + "/m/",
			"https://user:hunter2@" + strings.TrimPrefix(srv.URL, "https://") + "/m/",
			srv.URL + "/m/?token=SECRETTOKEN",
			srv.URL + "/m/#SECRETTOKEN",
			"https:///nohost",
			"::not a url SECRETTOKEN",
		} {
			verr := ValidateMirrorURL(mirror)
			if verr == nil {
				t.Fatalf("ValidateMirrorURL accepted %q", mirror)
			}
			assertNoSecret(t, "ValidateMirrorURL", verr.Error(), secrets...)
			l := newGrammarLoaderWith(sums, nil, srv.Client(), srv.URL+"/good.tar.gz")
			t.Cleanup(l.close)
			opts := Options{CacheRoot: t.TempDir(), MirrorURL: mirror}
			if _, status, _ := l.language(context.Background(), opts, "go"); status != grammarDownloading {
				t.Fatalf("mirror %q: status = %q", mirror, status)
			}
			notes := l.grammarNotes(opts)
			if len(notes) != 1 || !strings.Contains(notes[0], "grammar mirror skipped") {
				t.Fatalf("mirror %q: notes = %q", mirror, notes)
			}
			assertNoSecret(t, "mirror note", notes[0], secrets...)
			if other := l.grammarNotes(Options{CacheRoot: opts.CacheRoot}); len(other) != 0 {
				t.Fatalf("a request without that mirror saw its note: %q", other)
			}
			waitLanguage(t, l, opts, "go")
		}
		if plain.Load() != 0 {
			t.Fatal("a plain HTTP mirror was contacted")
		}
	})
}

// TestGrammarInstallFailuresPreserveCache serves broken packs over TLS and
// checks that each failure leaves the published dir untouched, removes its
// temp files and stage, and never panics; a good pack then replaces the dir.
func TestGrammarInstallFailuresPreserveCache(t *testing.T) {
	f := newGuardFixture(t)
	good := writeTestTarGz(t, f.entries())
	flippedGo := bytes.Clone(f.blobs["go"])
	flippedGo[len(flippedGo)/2] ^= 0x01
	entries := f.entries()
	type packCase struct {
		body      []byte
		status    int
		length    string
		trustBody bool // the manifest pack digest covers this body
		want      string
	}
	cases := map[string]packCase{
		"missing":            {status: http.StatusNotFound, want: "HTTP 404"},
		"empty":              {body: []byte{}, want: errGrammarDigest.Error()},
		"garbage":            {body: []byte("not a pack"), want: errGrammarDigest.Error()},
		"truncated":          {body: good[:len(good)/2], want: errGrammarDigest.Error()},
		"bitflip":            {body: append(bytes.Clone(good[:len(good)/2]), append([]byte{good[len(good)/2] ^ 1}, good[len(good)/2+1:]...)...), want: errGrammarDigest.Error()},
		"oversize length":    {body: []byte("x"), length: strconv.Itoa(maxGrammarPackBytes + 1), want: "exceeds"},
		"trusted garbage":    {body: []byte("not a pack"), trustBody: true, want: "grammar pack"},
		"trusted truncated":  {body: good[:len(good)/2], trustBody: true, want: "grammar pack"},
		"entry digest":       {body: writeTestTarGz(t, f.replaced("go.bin", tarEntry{name: "go.bin", data: flippedGo})), trustBody: true, want: errGrammarDigest.Error()},
		"entry missing":      {body: writeTestTarGz(t, f.without("json.bin")), trustBody: true, want: "1 of 2 grammars"},
		"entry unexpected":   {body: writeTestTarGz(t, append(slices.Clone(entries), tarEntry{name: "python.bin", data: []byte("x")})), trustBody: true, want: "unexpected entry"},
		"entry duplicate":    {body: writeTestTarGz(t, append(slices.Clone(entries), f.entry(t, "go.bin"))), trustBody: true, want: "unexpected entry"},
		"entry nested path":  {body: writeTestTarGz(t, f.replaced("go.bin", tarEntry{name: "sub/go.bin", data: f.blobs["go"]})), trustBody: true, want: "unexpected entry"},
		"entry traversal":    {body: writeTestTarGz(t, f.replaced("go.bin", tarEntry{name: "../go.bin", data: f.blobs["go"]})), trustBody: true, want: "unexpected entry"},
		"entry symlink":      {body: writeTestTarGz(t, f.replaced("go.bin", tarEntry{name: "go.bin", typeflag: tar.TypeSymlink})), trustBody: true, want: "unexpected entry"},
		"entry zero size":    {body: writeTestTarGz(t, f.replaced("go.bin", tarEntry{name: "go.bin", data: []byte{}})), trustBody: true, want: "size 0"},
		"entry not grammars": {body: writeTestTarGz(t, []tarEntry{{name: "NOTICE", data: []byte("x")}}), trustBody: true, want: "unexpected entry"},
		"attribution only":   {body: writeTestTarGz(t, entries[:len(grammarAttributionFiles)]), trustBody: true, want: "0 of 2 grammars"},

		// The attribution entries are as strict as the blobs: exact flat
		// names, regular files, once each, listed digests, all present.
		"attribution missing LICENSE":   {body: writeTestTarGz(t, f.without("LICENSE")), trustBody: true, want: "lacks attribution file LICENSE"},
		"attribution missing README":    {body: writeTestTarGz(t, f.without("README")), trustBody: true, want: "lacks attribution file README"},
		"attribution missing NOTICES":   {body: writeTestTarGz(t, f.without("THIRD_PARTY_NOTICES")), trustBody: true, want: "lacks attribution file THIRD_PARTY_NOTICES"},
		"attribution digest":            {body: writeTestTarGz(t, f.replaced("README", tarEntry{name: "README", data: []byte("tampered README\n")})), trustBody: true, want: errGrammarDigest.Error()},
		"attribution duplicate":         {body: writeTestTarGz(t, append(slices.Clone(entries), f.entry(t, "LICENSE"))), trustBody: true, want: "unexpected entry"},
		"attribution nested":            {body: writeTestTarGz(t, f.replaced("README", tarEntry{name: "docs/README", data: f.files["README"]})), trustBody: true, want: "unexpected entry"},
		"attribution traversal":         {body: writeTestTarGz(t, f.replaced("LICENSE", tarEntry{name: "../LICENSE", data: f.files["LICENSE"]})), trustBody: true, want: "unexpected entry"},
		"attribution absolute":          {body: writeTestTarGz(t, f.replaced("LICENSE", tarEntry{name: "/LICENSE", data: f.files["LICENSE"]})), trustBody: true, want: "unexpected entry"},
		"attribution dot prefix":        {body: writeTestTarGz(t, f.replaced("LICENSE", tarEntry{name: "./LICENSE", data: f.files["LICENSE"]})), trustBody: true, want: "unexpected entry"},
		"attribution symlink":           {body: writeTestTarGz(t, f.replaced("LICENSE", tarEntry{name: "LICENSE", typeflag: tar.TypeSymlink})), trustBody: true, want: "unexpected entry"},
		"attribution hard link":         {body: writeTestTarGz(t, f.replaced("LICENSE", tarEntry{name: "LICENSE", typeflag: tar.TypeLink})), trustBody: true, want: "unexpected entry"},
		"attribution directory":         {body: writeTestTarGz(t, f.replaced("README", tarEntry{name: "README", typeflag: tar.TypeDir})), trustBody: true, want: "unexpected entry"},
		"attribution lowercase":         {body: writeTestTarGz(t, f.replaced("LICENSE", tarEntry{name: "license", data: f.files["LICENSE"]})), trustBody: true, want: "unexpected entry"},
		"attribution zero size":         {body: writeTestTarGz(t, f.replaced("README", tarEntry{name: "README", data: []byte{}})), trustBody: true, want: "size 0"},
		"attribution oversize":          {body: writeTestTarGz(t, f.replaced("THIRD_PARTY_NOTICES", tarEntry{name: "THIRD_PARTY_NOTICES", data: make([]byte, maxGrammarAttributionBytes+1)})), trustBody: true, want: "has size"},
		"attribution unknown extra":     {body: writeTestTarGz(t, append(slices.Clone(entries), tarEntry{name: "NOTICE", data: []byte("x")})), trustBody: true, want: "unexpected entry"},
		"attribution named like a blob": {body: writeTestTarGz(t, append(slices.Clone(entries), tarEntry{name: "LICENSE.bin", data: []byte("x")})), trustBody: true, want: "unexpected entry"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if c.length != "" {
					w.Header().Set("Content-Length", c.length)
				}
				if c.status != 0 {
					w.WriteHeader(c.status)
					return
				}
				_, _ = w.Write(c.body)
			}))
			defer srv.Close()
			sums := f.sums
			sums.pack = sha256.Sum256(good)
			if c.trustBody {
				sums.pack = sha256.Sum256(c.body)
			}
			cacheRoot := t.TempDir()
			dir := grammarCacheDir(cacheRoot)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			// A damaged earlier install: present but not valid.
			if err := os.WriteFile(filepath.Join(dir, "go.bin"), flippedGo, 0o644); err != nil {
				t.Fatal(err)
			}
			before := dirSnapshot(t, dir)
			l := newGrammarLoaderWith(sums, nil, srv.Client(), srv.URL+"/pack.tar.gz")
			defer l.close()
			opts := Options{CacheRoot: cacheRoot}
			lang, status, err := l.language(context.Background(), opts, "go")
			if lang != nil || status != grammarDownloading || !strings.Contains(err.Error(), "cached grammar go rejected") {
				t.Fatalf("damaged cache: lang=%v status=%q err=%v", lang != nil, status, err)
			}
			ferr := waitFetchFailed(t, l, dir)
			if !strings.Contains(ferr.Error(), c.want) {
				t.Fatalf("install error %q does not mention %q", ferr, c.want)
			}
			if after := dirSnapshot(t, dir); len(after) != len(before) || !bytes.Equal(after["go.bin"], before["go.bin"]) {
				t.Fatalf("a failed install changed the published dir: %d entries", len(after))
			}
			assertNoInstallLeftovers(t, cacheRoot)
			if _, status, err := l.language(context.Background(), opts, "go"); status != grammarOffline || err == nil {
				t.Fatalf("within the retry window: status=%q err=%v", status, err)
			}
		})
	}

	t.Run("good pack replaces the damaged dir", func(t *testing.T) {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write(good)
		}))
		defer srv.Close()
		sums := f.sums
		sums.pack = sha256.Sum256(good)
		cacheRoot := t.TempDir()
		dir := grammarCacheDir(cacheRoot)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "go.bin"), flippedGo, 0o644); err != nil {
			t.Fatal(err)
		}
		l := newGrammarLoaderWith(sums, nil, srv.Client(), srv.URL+"/pack.tar.gz")
		defer l.close()
		opts := Options{CacheRoot: cacheRoot}
		waitLanguage(t, l, opts, "go")
		assertGuardDir(t, f, dir)
		assertNoInstallLeftovers(t, cacheRoot)
	})
}

// assertGuardDir checks that dir holds exactly the fixture's blobs and
// attribution files.
func assertGuardDir(t *testing.T, f guardFixture, dir string) {
	t.Helper()
	after := dirSnapshot(t, dir)
	if len(after) != len(guardGrammars)+len(grammarAttributionFiles) {
		t.Fatalf("published dir has %d entries, want %d", len(after), len(guardGrammars)+len(grammarAttributionFiles))
	}
	for _, e := range f.entries() {
		if !bytes.Equal(after[e.name], e.data) {
			t.Errorf("published %s differs from the pack entry", e.name)
		}
	}
}

// TestGrammarDirValidNeedsAttribution keeps the attribution files beside the
// blobs: a cache dir without them, or with a damaged one, is not a valid
// install, so a publisher replaces it instead of keeping it.
func TestGrammarDirValidNeedsAttribution(t *testing.T) {
	f := newGuardFixture(t)
	ctx := context.Background()
	complete := t.TempDir()
	writeGuardDir(t, complete, f.entries())
	if !grammarDirValid(ctx, complete, f.sums) {
		t.Fatal("a complete dir is not valid")
	}
	for _, name := range grammarAttributionFiles {
		t.Run("missing "+name, func(t *testing.T) {
			dir := t.TempDir()
			writeGuardDir(t, dir, f.without(name))
			if grammarDirValid(ctx, dir, f.sums) {
				t.Fatalf("a dir without %s is valid", name)
			}
		})
		t.Run("tampered "+name, func(t *testing.T) {
			dir := t.TempDir()
			writeGuardDir(t, dir, f.replaced(name, tarEntry{name: name, data: []byte("tampered\n")}))
			if grammarDirValid(ctx, dir, f.sums) {
				t.Fatalf("a dir with a tampered %s is valid", name)
			}
		})
		t.Run("directory "+name, func(t *testing.T) {
			dir := t.TempDir()
			writeGuardDir(t, dir, f.without(name))
			if err := os.Mkdir(filepath.Join(dir, name), 0o755); err != nil {
				t.Fatal(err)
			}
			if grammarDirValid(ctx, dir, f.sums) {
				t.Fatalf("a dir whose %s is a directory is valid", name)
			}
		})
	}

	// A blob-only dir, as an older install or a local dir holds, is replaced
	// by a complete stage.
	parent := t.TempDir()
	final, stage := filepath.Join(parent, "final"), filepath.Join(parent, "stage")
	var blobs []tarEntry
	for _, name := range guardGrammars {
		blobs = append(blobs, f.entry(t, name+".bin"))
	}
	writeGuardDir(t, final, blobs)
	writeGuardDir(t, stage, f.entries())
	if err := publishGrammarDir(ctx, stage, final, f.sums); err != nil {
		t.Fatal(err)
	}
	assertGuardDir(t, f, final)
	if entries, err := os.ReadDir(parent); err != nil || len(entries) != 1 {
		t.Fatalf("publish left %v behind (err %v)", entries, err)
	}
}

// TestGrammarLocalDirNeedsNoAttribution keeps the local-dir override
// blob-only: attribution files are neither required nor read there.
func TestGrammarLocalDirNeedsNoAttribution(t *testing.T) {
	f := newGuardFixture(t)
	local := t.TempDir()
	writeGuardDir(t, local, []tarEntry{f.entry(t, "go.bin")})
	rt := &refusingTransport{}
	l := newGrammarLoaderWith(f.sums, nil, &http.Client{Transport: rt}, offlinePackURL)
	defer l.close()
	opts := Options{LocalDir: local}
	if lang, status, err := l.language(context.Background(), opts, "go"); lang == nil || status != "" || err != nil {
		t.Fatalf("blob-only local dir: lang=%v status=%q err=%v", lang != nil, status, err)
	}
	if notes := l.grammarNotes(opts); len(notes) != 0 || rt.calls.Load() != 0 {
		t.Fatalf("blob-only local dir: notes=%q downloads=%d", notes, rt.calls.Load())
	}
}

// TestGrammarFetchStateIsBounded keeps per-cache-dir fetch state bounded:
// idle failures are evicted earliest-retry first, and a full set of running
// installs refuses a new dir instead of growing.
func TestGrammarFetchStateIsBounded(t *testing.T) {
	f := newGuardFixture(t)
	rt := &refusingTransport{}
	l := newGrammarLoaderWith(f.sums, nil, &http.Client{Transport: rt}, offlinePackURL)
	defer l.close()
	now := time.Unix(1_000_000, 0)
	l.now = func() time.Time { return now }
	l.mu.Lock()
	for i := range grammarFetchEntries {
		l.fetches[fmt.Sprintf("idle-%02d", i)] = &grammarFetch{failures: 1, retryAt: now.Add(time.Duration(i+1) * time.Minute), err: errors.New("old")}
	}
	l.mu.Unlock()

	root := t.TempDir()
	if _, status, _ := l.language(context.Background(), Options{CacheRoot: root}, "go"); status != grammarDownloading {
		t.Fatalf("status = %q", status)
	}
	waitFetchFailed(t, l, grammarCacheDir(root))
	l.mu.Lock()
	n, evicted := len(l.fetches), l.fetches["idle-00"] == nil
	l.mu.Unlock()
	if n != grammarFetchEntries || !evicted {
		t.Fatalf("fetch states = %d (cap %d), earliest idle evicted = %v", n, grammarFetchEntries, evicted)
	}
	if rt.calls.Load() != 1 {
		t.Fatalf("transport called %d times, want 1", rt.calls.Load())
	}

	l.mu.Lock()
	for _, st := range l.fetches {
		st.running = true
	}
	l.mu.Unlock()
	lang, status, err := l.language(context.Background(), Options{CacheRoot: t.TempDir()}, "go")
	if lang != nil || status != grammarOffline || err == nil || !strings.Contains(err.Error(), "already downloading") {
		t.Fatalf("all slots running: lang=%v status=%q err=%v", lang != nil, status, err)
	}
	l.mu.Lock()
	n = len(l.fetches)
	l.mu.Unlock()
	if n != grammarFetchEntries {
		t.Fatalf("fetch states grew to %d", n)
	}
}

func TestGrammarTransportFallback(t *testing.T) {
	custom := grammarTransport(&refusingTransport{})
	if custom == nil || custom.Proxy == nil {
		t.Fatal("a non-*http.Transport default did not get a proxied fallback")
	}
	if fallback := grammarTransport(nil); fallback == nil {
		t.Fatal("nil default transport")
	}
	var nilTransport *http.Transport
	if fallback := grammarTransport(nilTransport); fallback == nil {
		t.Fatal("typed nil default transport")
	}
	base := &http.Transport{MaxIdleConns: 7}
	if clone := grammarTransport(base); clone == base || clone.MaxIdleConns != 7 {
		t.Fatal("an *http.Transport default was not cloned")
	}
}

func TestGrammarRedactURL(t *testing.T) {
	cases := map[string]string{
		"https://user:pw@example.test/m/?token=x#frag": "https://example.test/m/",
		"https://example.test/a/b.tar.gz":              "https://example.test/a/b.tar.gz",
		"http://example.test:8080/p?q=1":               "http://example.test:8080/p",
		"::bad":                                        "(unparsable URL)",
	}
	for raw, want := range cases {
		if got := redactGrammarURL(raw); got != want {
			t.Errorf("redactGrammarURL(%q) = %q, want %q", raw, got, want)
		}
	}
}

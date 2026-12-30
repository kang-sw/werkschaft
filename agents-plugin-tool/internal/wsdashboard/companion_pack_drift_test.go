package wsdashboard

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type companionDriftResource struct{ endpoint, name string }

var companionDriftResources = []companionDriftResource{
	{"assets/model.vrm", "model.vrm"},
	{"assets/thumb.png", "thumb.png"},
	{"clips/old.clip.json", "clips/old.clip.json"},
	{"clips/motion.vrma", "clips/motion.vrma"},
	{"clips-v2/hello.clip2.json", "clips-v2/hello.clip2.json"},
	{"state-machine", companionStateMachineFile},
	{"pack.json", companionManifestName},
}

type companionDriftReadError struct{ companionPackFile }

func (f companionDriftReadError) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

// Inject permission/read errors rather than relying on platform-specific chmod
// behavior or the privileges of the test process.
func companionDriftDamage(t *testing.T, f companionRouteFixture, id, name, fault string) func() {
	t.Helper()
	s := &f.d.companionPacks
	target := filepath.Join(f.packDir(id), filepath.FromSlash(name))
	raw, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	switch fault {
	case "digest":
		changed := bytes.Clone(raw)
		changed[len(changed)-1] ^= 1 // same length: size checks alone cannot pass.
		companionTestWriteFile(t, f.packDir(id), name, changed)
	case "missing":
		if err := os.Remove(target); err != nil {
			t.Fatal(err)
		}
	case "unreadable", "read-error":
		s.open = func(parent companionPackFile, entry string, directory bool) (companionPackFile, error) {
			file, err := openCompanionPackEntry(parent, entry, directory)
			if err == nil && !directory && filepath.Clean(file.Name()) == filepath.Clean(target) {
				if fault == "unreadable" {
					file.Close()
					return nil, fs.ErrPermission
				}
				return companionDriftReadError{file}, nil
			}
			return file, err
		}
	default:
		t.Fatalf("unknown damage fixture %s", fault)
	}
	return func() {
		s.open = nil
		companionTestWriteFile(t, f.packDir(id), name, raw)
	}
}

func companionDriftConflict(t *testing.T, w *httptest.ResponseRecorder, method string) {
	t.Helper()
	h := w.Header()
	if w.Code != http.StatusConflict || h.Get("Cache-Control") != "private, no-store" ||
		h.Get("X-Content-Type-Options") != "nosniff" || h.Get("ETag") != "" ||
		h.Get("X-Companion-Current-Rev") != "" {
		t.Fatalf("drift %s: status=%d headers=%v", method, w.Code, h)
	}
	if method == http.MethodHead {
		if w.Body.Len() != 0 {
			t.Fatalf("drift HEAD body=%q", w.Body.String())
		}
	} else if !strings.Contains(w.Body.String(), "TrustedWrite POST /api/companion/packs/reload") {
		t.Fatalf("drift response lacks explicit recovery advice: %q", w.Body.String())
	}
}

func TestCompanionPackDriftResourceAndExportContracts(t *testing.T) {
	for _, resource := range companionDriftResources {
		for _, fault := range []string{"digest", "missing", "unreadable", "read-error"} {
			t.Run(resource.endpoint+"/"+fault, func(t *testing.T) {
				f := companionRichExportFixture(t)
				s := &f.d.companionPacks
				p := companionResidencyPack(t, f, "rich")
				snapshot := s.active.Load()
				goodHead := companionResidencyRequest(f, "HEAD", "rich", resource.endpoint, p.info.Rev)
				if goodHead.Code != 200 {
					t.Fatalf("fixture resource: %d", goodHead.Code)
				}
				restore := companionDriftDamage(t, f, "rich", resource.name, fault)
				defer restore()
				ops := 0
				s.trace = func(string) { ops++ }
				// Requested-revision disagreement wins before any lazy disk access.
				for _, method := range []string{"GET", "HEAD"} {
					before := ops
					stale := companionResidencyRequest(f, method, "rich", resource.endpoint, "stale")
					if stale.Code != 409 || stale.Header().Get("X-Companion-Current-Rev") != p.info.Rev ||
						stale.Header().Get("Cache-Control") != "private, no-store" || stale.Header().Get("ETag") != "" || ops != before {
						t.Fatalf("%s requested-rev precedence: %d %v ops=%d", method, stale.Code, stale.Header(), ops-before)
					}
				}
				before := ops
				head := companionResidencyRequest(f, "HEAD", "rich", resource.endpoint, p.info.Rev)
				if head.Code != 200 || head.Body.Len() != 0 || !reflect.DeepEqual(head.Header(), goodHead.Header()) || ops != before {
					t.Fatalf("metadata HEAD consulted changed disk: %d %v ops=%d", head.Code, head.Header(), ops-before)
				}
				for _, rev := range []string{"", p.info.Rev} {
					get := companionResidencyRequest(f, "GET", "rich", resource.endpoint, rev)
					if resource.name == companionManifestName {
						// pack.json is retained as validated metadata, including after
						// disk drift. Export still verifies its original digest.
						if get.Code != 200 || get.Header().Get("ETag") != `"`+p.info.Rev+`"` || ops != before {
							t.Fatalf("retained manifest: %d ops=%d", get.Code, ops-before)
						}
					} else {
						companionDriftConflict(t, get, "GET")
					}
				}
				before = ops
				for _, method := range []string{"GET", "HEAD"} {
					check := companionExportRequest(f, method, "rich", "export-check")
					if check.Code != 200 || (method == "HEAD" && check.Body.Len() != 0) || ops != before {
						t.Fatalf("drift metadata export-check %s: %d ops=%d", method, check.Code, ops-before)
					}
				}
				zipGet := companionExportRequest(f, "GET", "rich", "export.zip")
				zipHead := companionExportRequest(f, "HEAD", "rich", "export.zip")
				companionDriftConflict(t, zipGet, "GET")
				companionDriftConflict(t, zipHead, "HEAD")
				if !reflect.DeepEqual(zipGet.Header(), zipHead.Header()) {
					t.Fatalf("drift ZIP headers differ: GET=%v HEAD=%v", zipGet.Header(), zipHead.Header())
				}
				if s.active.Load() != snapshot || snapshot.byID["rich"] != p {
					t.Fatal("read failure implicitly reloaded or mutated active snapshot")
				}
				companionResidencyPublished(t, p)
				if n, b, _ := companionResidencyState(t, s); n != 0 || b != 0 {
					t.Fatal("failed verification cached untrusted bytes")
				}
				restore()
				// Recovery uses the actual TrustedWrite route, never GET/HEAD.
				reload := f.post(companionPacksRoute+"/reload", nil)
				if reload.Code != 200 || s.active.Load() == snapshot {
					t.Fatalf("explicit reload: %d", reload.Code)
				}
				recovered := companionResidencyPack(t, f, "rich")
				if recovered.info.Rev != p.info.Rev {
					t.Fatal("repair changed raw-content revision")
				}
				if w := companionResidencyRequest(f, "GET", "rich", resource.endpoint, recovered.info.Rev); w.Code != 200 {
					t.Fatalf("repair GET: %d", w.Code)
				}
				if w := companionExportRequest(f, "GET", "rich", "export.zip"); w.Code != 200 {
					t.Fatalf("repair export: %d %s", w.Code, w.Body)
				}
			})
		}
	}
}

func TestCompanionPackDriftExportBypassesHotResource(t *testing.T) {
	for _, resource := range companionDriftResources {
		t.Run(resource.endpoint, func(t *testing.T) {
			f := companionRichExportFixture(t)
			s := &f.d.companionPacks
			p := companionResidencyPack(t, f, "rich")
			first := companionResidencyRequest(f, "GET", "rich", resource.endpoint, p.info.Rev)
			if first.Code != 200 {
				t.Fatalf("warm resource: %d", first.Code)
			}
			restore := companionDriftDamage(t, f, "rich", resource.name, "digest")
			defer restore()
			reads := 0
			s.trace = func(op string) {
				if op == "read" {
					reads++
				}
			}
			warm := companionResidencyRequest(f, "GET", "rich", resource.endpoint, p.info.Rev)
			if warm.Code != 200 || !bytes.Equal(first.Body.Bytes(), warm.Body.Bytes()) || reads != 0 {
				t.Fatal("verified hot bytes changed on disk edit")
			}
			for _, method := range []string{"GET", "HEAD"} {
				companionDriftConflict(t, companionExportRequest(f, method, "rich", "export.zip"), method)
			}
			if reads == 0 {
				t.Fatal("export incorrectly trusted hot bytes")
			}
			// A matching If-None-Match must not turn failed cold verification
			// into 304. Resource HEAD remains the active metadata view.
			s.sweepBytes(time.Unix(1<<40, 0))
			if resource.name != companionManifestName {
				r := authRequest("GET", companionPacksRoute+"/rich/"+resource.endpoint+"?rev="+p.info.Rev, "")
				r.AddCookie(f.cookie)
				r.Header.Set("If-None-Match", `"`+p.info.Rev+`"`)
				companionDriftConflict(t, authServe(f.d, r), "GET")
			}
			if current := s.active.Load().byID["rich"]; current != p {
				t.Fatal("hot export failure swapped active")
			}
		})
	}
}

type companionDriftReadBarrier struct {
	companionPackFile
	entered chan struct{}
	release chan struct{}
	once    sync.Once
	reader  *bytes.Reader
	err     error
}

func (f *companionDriftReadBarrier) Read(dst []byte) (int, error) {
	f.once.Do(func() {
		// Complete the pinned file read before publication, then delay its
		// return to the verifier. Later disk writes cannot alter these bytes.
		raw, err := io.ReadAll(f.companionPackFile)
		f.reader, f.err = bytes.NewReader(raw), err
		close(f.entered)
		<-f.release
	})
	if f.err != nil {
		return 0, f.err
	}
	return f.reader.Read(dst)
}

func TestCompanionPackDriftReloadDuringOldRead(t *testing.T) {
	f := companionRichExportFixture(t)
	s := &f.d.companionPacks
	old := companionResidencyPack(t, f, "rich")
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	t.Cleanup(func() {
		releaseOnce.Do(func() { close(release) })
		wstestutil.WaitSignal(t, "old resource read completed", done)
	})
	var claimed atomic.Bool
	s.open = func(parent companionPackFile, name string, directory bool) (companionPackFile, error) {
		file, err := openCompanionPackEntry(parent, name, directory)
		if err == nil && !directory && name == companionStateMachineFile && claimed.CompareAndSwap(false, true) {
			return &companionDriftReadBarrier{companionPackFile: file, entered: entered, release: release}, nil
		}
		return file, err
	}
	var response *httptest.ResponseRecorder
	go func() {
		defer close(done)
		response = companionResidencyRequest(f, "GET", "rich", "state-machine", old.info.Rev)
	}()
	wstestutil.WaitSignal(t, "old script bytes read before reload", entered)
	newScript := []byte(companionSMTestScript + "// new revision\n")
	companionTestWriteFile(t, f.packDir("rich"), companionStateMachineFile, newScript)
	if w := f.post(companionPacksRoute+"/reload", nil); w.Code != 200 {
		t.Fatalf("reload: %d", w.Code)
	}
	current := companionResidencyPack(t, f, "rich")
	if current.info.Rev == old.info.Rev {
		t.Fatal("reload did not adopt new script")
	}
	releaseOnce.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "old GET completed after reload", done)
	companionResidencyOK(t, response, "GET", old.info.Rev, old.fileMeta[companionStateMachineFile].bytes)
	if sha256.Sum256(response.Body.Bytes()) != old.fileMeta[companionStateMachineFile].digest {
		t.Fatal("old response mixed snapshot bytes")
	}
	// The old reader inserts residency after publication. It must not satisfy
	// a new-revision GET, even though both use the same pack ID and filename.
	fresh := companionResidencyRequest(f, "GET", "rich", "state-machine", current.info.Rev)
	if fresh.Code != 200 || !bytes.Equal(fresh.Body.Bytes(), newScript) || fresh.Header().Get("ETag") != `"`+current.info.Rev+`"` {
		t.Fatalf("new revision used old resident bytes: %d %v", fresh.Code, fresh.Header())
	}
	if n, b, _ := companionResidencyState(t, s); n != 2 || b != old.fileMeta[companionStateMachineFile].bytes+len(newScript) {
		t.Fatalf("old/new residency accounting: %d/%d", n, b)
	}
	if _, err := old.fileBytes(companionStateMachineFile, true); !errors.Is(err, errCompanionByteDrift) {
		t.Fatalf("forced old read trusted new bytes: %v", err)
	}
	for _, method := range []string{"GET", "HEAD"} {
		w := companionResidencyRequest(f, method, "rich", "state-machine", old.info.Rev)
		if w.Code != 409 || w.Header().Get("X-Companion-Current-Rev") != current.info.Rev || w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("old requested rev after reload: %d %v", w.Code, w.Header())
		}
	}
	companionResidencyPublished(t, old)
	companionResidencyPublished(t, current)
}

func TestCompanionPackDriftStudioColdScriptRepair(t *testing.T) {
	f := newCompanionClipFixture(t, `,"stateMachine":"state-machine.js"`)
	companionTestWriteFile(t, f.dir, companionStateMachineFile, []byte(companionSMTestScript))
	s := &f.d.companionPacks
	now := time.Unix(1000, 0)
	s.resident.now = func() time.Time { return now }
	session := companionStudioBind(t, f)
	// Unchanged observed clip stamps may retain only the cache key/stat facts.
	clip := companionTestClipV2("hello", `["expr","happy",0.4]`)
	companionTestClipV2Put(t, f, "hello", clip)
	if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err != nil {
		t.Fatal(err)
	}
	before := companionResidencyPack(t, f.companionRouteFixture, companionClipTestPack)
	f.d.companionStudio.mu.Lock()
	observed := f.d.companionStudio.byReply[session.ReplyID].observed["hello"]
	f.d.companionStudio.mu.Unlock()
	if observed.data != nil || observed.cacheKey.rev != before.info.Rev || observed.cacheKey.name != companionClipV2File("hello") || observed.size != int64(len(clip)) {
		t.Fatal("Studio observation retained payload or lost its stamp/key")
	}
	// Warm last-good rejection is covered by TestCompanionStateMachineNotify.
	// Once that last-good cache entry expires, a broken edit cannot be served
	// under the old revision or silently replace the active script.
	now = now.Add(companionResidentIdleTTL)
	s.sweepBytes(now)
	companionTestWriteFile(t, f.dir, companionStateMachineFile, []byte("export const invalid = 1;\x00"))
	if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err == nil {
		t.Fatal("invalid cold script accepted")
	}
	if s.active.Load().byID[companionClipTestPack] != before {
		t.Fatal("invalid cold script replaced active pack")
	}
	companionDriftConflict(t, companionResidencyRequest(f.companionRouteFixture, "GET", companionClipTestPack, "state-machine", before.info.Rev), "GET")
	head := companionResidencyRequest(f.companionRouteFixture, "HEAD", companionClipTestPack, "state-machine", before.info.Rev)
	companionResidencyOK(t, head, "HEAD", before.info.Rev, len(companionSMTestScript))
	repaired := []byte(companionSMTestScript + "// repaired after eviction\n")
	companionTestWriteFile(t, f.dir, companionStateMachineFile, repaired)
	seq := companionStudioSeq(f)
	if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err != nil {
		t.Fatal(err)
	}
	event := requireCompanionSMEvent(t, f, seq, companionStudioSMUpdated, "agent")
	after := companionResidencyPack(t, f.companionRouteFixture, companionClipTestPack)
	if after.info.Rev == before.info.Rev || event.ETag != after.info.Rev {
		t.Fatal("repaired script did not publish revision")
	}
	w := companionResidencyRequest(f.companionRouteFixture, "GET", companionClipTestPack, "state-machine", after.info.Rev)
	if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), repaired) {
		t.Fatalf("repaired script GET: %d", w.Code)
	}
	// Explicit replacement remains available even when the cold disk script
	// differs from the published revision.
	now = now.Add(companionResidentIdleTTL)
	s.sweepBytes(now)
	companionTestWriteFile(t, f.dir, companionStateMachineFile, []byte("export const drift = 1;"))
	replacement := []byte(companionSMTestScript + "// explicit replacement\n")
	put := companionSMPut(f, companionClipTestPack, after.info.Rev, "text/javascript", replacement)
	if put.Code != 200 {
		t.Fatalf("explicit replacement blocked: %d %s", put.Code, put.Body)
	}
	published := companionResidencyPack(t, f.companionRouteFixture, companionClipTestPack)
	got := companionResidencyRequest(f.companionRouteFixture, "GET", companionClipTestPack, "state-machine", published.info.Rev)
	if got.Code != 200 || !bytes.Equal(got.Body.Bytes(), replacement) {
		t.Fatalf("replacement GET: %d", got.Code)
	}
	// Reload must reconstruct exactly the revision that authoring published.
	if reload := f.post(companionPacksRoute+"/reload", nil); reload.Code != 200 || f.rev(t) != published.info.Rev {
		t.Fatal("replacement/reload revision mismatch")
	}
}

func TestCompanionPackDriftInstalledRawRevisionComparison(t *testing.T) {
	f := newCompanionRouteFixture(t)
	s := &f.d.companionPacks
	entries := companionTestBundle(t, "", "alpha")
	entries[1].data = companionTestVRMManifest("alpha", "model.vrm", `,"actions":[{"key":"motion","kind":"vrma","file":"clips/motion.vrma"}]`)
	entries = append(entries, companionZipEntry{name: "packs/alpha/clips/motion.vrma", data: syntheticVRMAGLB()})
	archive := companionTestZip(t, entries...)
	run := func(dryRun bool) (companionInstallResult, error) {
		a, err := openCompanionArchive(archive, newCompanionInflate())
		if err != nil {
			return companionInstallResult{}, err
		}
		market, err := a.marketplace()
		if err != nil {
			return companionInstallResult{}, err
		}
		origin := companionTestInstallOrigin()
		origin.Kind = "zip" // Source-managed clips are replaceable; local authored clips are intentionally protected.
		return s.install(f.d.companionOptions(), companionInstallPlan{archive: a, market: market, origin: origin}, nil, dryRun)
	}
	result, err := run(false)
	if err != nil || companionListed(result, "alpha") == nil || !companionListed(result, "alpha").Installed {
		t.Fatalf("install: %v %+v", err, result)
	}
	p := companionResidencyPack(t, f, "alpha")
	raw, err := p.hydrate(true, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := companionPackRevision(raw.manifest, raw.files, raw.assets, raw.clips)
	if p.info.Rev != want || p.info.Origin == nil || p.info.Origin.PackSHA256 != want {
		t.Fatal("frozen revision or sidecar changed raw byte coverage")
	}
	if len(p.clips) != 1 {
		t.Fatalf("installed clip fixture lost: %d", len(p.clips))
	}
	// Embedded marketplace entries use PackSHA256 when the prepared
	// bytes are compared in install. Source-managed clip replacement remains
	// available while local Studio-authored content keeps its separate guard.
	s.reload(f.d.companionOptions())
	preview, err := run(true)
	item := companionListed(preview, "alpha")
	if err != nil || item == nil || item.Error != nil || item.Status != companionStatusInstalled || item.Rev != want {
		t.Fatalf("unchanged raw install comparison: %v %+v", err, item)
	}
	if _, err := p.fileBytes("clips/motion.vrma", false); err != nil {
		t.Fatalf("installed lazy clip: %v", err)
	}
}

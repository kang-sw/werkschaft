package wsdashboard

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Inspect both indexes: a retag collision can leave an unreachable list element
// even while the map's count and byte cap appear correct.
func companionResidencyState(t *testing.T, s *CompanionPackStore) (int, int, uint64) {
	t.Helper()
	c := &s.resident
	c.mu.Lock()
	defer c.mu.Unlock()
	seen := map[companionByteKey]bool{}
	total := 0
	for e := c.use.Front(); e != nil; e = e.Next() {
		f := e.Value.(*companionResidentFile)
		if seen[f.key] || c.files[f.key] != e {
			t.Fatalf("resident list/map mismatch for %s/%s", f.key.name, f.key.rev)
		}
		seen[f.key] = true
		total += len(f.data)
		if cap(f.data) != len(f.data) {
			t.Fatalf("uncharged backing capacity: len=%d cap=%d", len(f.data), cap(f.data))
		}
	}
	if total != c.bytes || len(seen) != len(c.files) || c.use.Len() != len(c.files) ||
		c.bytes > companionResidentByteCap || len(c.files) > companionResidentEntryCap {
		t.Fatalf("resident accounting: list=%d map=%d sum=%d bytes=%d", c.use.Len(), len(c.files), total, c.bytes)
	}
	return len(c.files), c.bytes, c.evictions
}

func companionResidencyPublished(t *testing.T, p *companionPack) {
	t.Helper()
	if p == nil || p.fileMeta == nil || len(p.manifest) == 0 {
		t.Fatal("published pack lacks validated metadata")
	}
	total := len(p.manifest)
	for _, files := range []map[string][]byte{p.assets, p.clips} {
		for name, data := range files {
			m, ok := p.fileMeta[name]
			if !ok || data != nil {
				t.Fatalf("published payload retained or unindexed: %s", name)
			}
			total += m.bytes
		}
	}
	if total != p.size || len(p.fileMeta) != len(p.assets)+len(p.clips)+1 {
		t.Fatalf("installed accounting: sum=%d size=%d metadata=%d", total, p.size, len(p.fileMeta))
	}
}

func companionResidencyPack(t *testing.T, f companionRouteFixture, id string) *companionPack {
	t.Helper()
	snap := f.d.companionPacks.snapshot(f.d.companionOptions())
	p := snap.byID[id]
	if p == nil {
		t.Fatalf("pack %s absent: %+v", id, snap.errors)
	}
	companionResidencyPublished(t, p)
	return p
}

func companionResidencyRequest(f companionRouteFixture, method, id, endpoint, rev string) *httptest.ResponseRecorder {
	path := companionPacksRoute + "/" + id + "/" + endpoint
	if rev != "" {
		path += "?rev=" + rev
	}
	return f.author(method, path, "", nil)
}

func companionResidencyOK(t *testing.T, w *httptest.ResponseRecorder, method, rev string, size int) {
	t.Helper()
	if w.Code != http.StatusOK || w.Header().Get("Content-Length") != strconv.Itoa(size) ||
		w.Header().Get("ETag") != `"`+rev+`"` || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("%s resource: status=%d headers=%v", method, w.Code, w.Header())
	}
	if (method == http.MethodHead && w.Body.Len() != 0) || (method == http.MethodGet && w.Body.Len() != size) {
		t.Fatalf("%s resource body length=%d want=%d", method, w.Body.Len(), size)
	}
}

func TestCompanionPackResidencyPublishedMetadataAndHotReads(t *testing.T) {
	f := companionRichExportFixture(t)
	s := &f.d.companionPacks
	p := companionResidencyPack(t, f, "rich")
	if n, b, e := companionResidencyState(t, s); n != 0 || b != 0 || e != 0 {
		t.Fatalf("scan populated byte cache: %d/%d/%d", n, b, e)
	}
	reads, opens, ops := 0, 0, 0
	s.trace = func(op string) {
		ops++
		if op == "read" {
			reads++
		}
	}
	s.open = func(parent companionPackFile, name string, dir bool) (companionPackFile, error) {
		opens++
		return openCompanionPackEntry(parent, name, dir)
	}
	resources := []struct{ endpoint, name string }{
		{"assets/model.vrm", "model.vrm"}, {"assets/thumb.png", "thumb.png"},
		{"clips/old.clip.json", "clips/old.clip.json"}, {"clips/motion.vrma", "clips/motion.vrma"},
		{"clips-v2/hello.clip2.json", "clips-v2/hello.clip2.json"},
		{"state-machine", companionStateMachineFile},
	}
	for _, r := range resources {
		t.Run(r.endpoint, func(t *testing.T) {
			beforeOps, beforeOpens, beforeReads := ops, opens, reads
			size := p.fileMeta[r.name].bytes
			head := companionResidencyRequest(f, "HEAD", "rich", r.endpoint, p.info.Rev)
			companionResidencyOK(t, head, "HEAD", p.info.Rev, size)
			if ops != beforeOps || opens != beforeOpens {
				t.Fatal("cold HEAD touched disk")
			}
			get := companionResidencyRequest(f, "GET", "rich", r.endpoint, p.info.Rev)
			companionResidencyOK(t, get, "GET", p.info.Rev, size)
			if reads != beforeReads+1 || opens == beforeOpens || sha256.Sum256(get.Body.Bytes()) != p.fileMeta[r.name].digest {
				t.Fatalf("lazy GET: reads=%d opens=%d", reads-beforeReads, opens-beforeOpens)
			}
			warmOps, warmOpens := ops, opens
			again := companionResidencyRequest(f, "GET", "rich", r.endpoint, p.info.Rev)
			if again.Code != 200 || !bytes.Equal(get.Body.Bytes(), again.Body.Bytes()) || ops != warmOps || opens != warmOpens {
				t.Fatalf("hot GET missed cache: status=%d ops=%d opens=%d", again.Code, ops-warmOps, opens-warmOpens)
			}
			if !reflect.DeepEqual(head.Header(), get.Header()) {
				t.Fatalf("HEAD headers=%v GET headers=%v", head.Header(), get.Header())
			}
			n, _, _ := companionResidencyState(t, s)
			if n == 0 {
				t.Fatal("GET did not populate residency")
			}
		})
	}
	// Export verifies all bytes even after resource hits and never hydrates the
	// LRU with the archive's private scratch buffers.
	n, b, e := companionResidencyState(t, s)
	for _, method := range []string{"GET", "HEAD"} {
		before := reads
		w := companionExportRequest(f, method, "rich", "export.zip")
		if w.Code != 200 || (method == "HEAD" && w.Body.Len() != 0) || reads-before != len(p.fileMeta) {
			t.Fatalf("%s export: status=%d reads=%d want=%d", method, w.Code, reads-before, len(p.fileMeta))
		}
		if nn, bb, ee := companionResidencyState(t, s); nn != n || bb != b || ee != e {
			t.Fatalf("export altered residency: %d/%d/%d -> %d/%d/%d", n, b, e, nn, bb, ee)
		}
	}
	// Digest comparisons and snapshot/catalog queries use only retained facts.
	beforeOps, beforeOpens := ops, opens
	for _, r := range resources {
		raw, err := os.ReadFile(filepath.Join(f.packDir("rich"), filepath.FromSlash(r.name)))
		if err != nil {
			t.Fatal(err)
		}
		if !p.fileEquals(r.name, raw) || p.fileEquals(r.name, append(raw, 0)) {
			t.Fatalf("metadata equality failed: %s", r.name)
		}
		sameLength := bytes.Clone(raw)
		sameLength[0] ^= 1
		if p.fileEquals(r.name, sameLength) {
			t.Fatalf("digest ignored: %s", r.name)
		}
	}
	for _, endpoint := range []string{"pack.json", "export-check"} {
		get := companionResidencyRequest(f, "GET", "rich", endpoint, p.info.Rev)
		head := companionResidencyRequest(f, "HEAD", "rich", endpoint, p.info.Rev)
		if get.Code != 200 || head.Code != 200 || head.Body.Len() != 0 ||
			head.Header().Get("Content-Length") != strconv.Itoa(get.Body.Len()) || !reflect.DeepEqual(get.Header(), head.Header()) {
			t.Fatalf("metadata %s GET/HEAD mismatch", endpoint)
		}
	}
	if s.snapshot(f.d.companionOptions()) != s.active.Load() || ops != beforeOps || opens != beforeOpens {
		t.Fatal("metadata access touched disk")
	}
	companionResidencyPublished(t, p)
	t.Logf("cold resource reads=%d; repeated GET and resource HEAD=0 reads; resident entries=%d bytes=%d", len(resources), n, b)
}

func companionResidencyModel(t *testing.T, size int) []byte {
	t.Helper()
	const json = `{"asset":{"version":"2.0"},"extensions":{"VRMC_vrm":{"specVersion":"1.0"}}}`
	overhead := len(buildSyntheticGLB(json, []byte{0, 0, 0, 0})) - 4
	if size <= overhead || size%4 != 0 {
		t.Fatalf("invalid model fixture size %d", size)
	}
	return buildSyntheticGLB(json, make([]byte, size-overhead))
}

func TestCompanionPackResidencyByteCapLRUAndIdleClock(t *testing.T) {
	f := newCompanionRouteFixture(t)
	const size = 20 << 20
	model := companionResidencyModel(t, size)
	for _, id := range []string{"one", "two", "three"} {
		companionTestVRMPack(t, f.home, id, companionTestVRMManifest(id, "model.vrm", ""), model, nil)
	}
	s := &f.d.companionPacks
	now := time.Unix(1000, 0)
	s.resident.now = func() time.Time { return now }
	for _, id := range []string{"one", "two", "three"} {
		companionResidencyPack(t, f, id)
	}
	reads := 0
	s.trace = func(op string) {
		if op == "read" {
			reads++
		}
	}
	get := func(id string) {
		t.Helper()
		w := companionResidencyRequest(f, "GET", id, "assets/model.vrm", "")
		if w.Code != 200 || len(w.Body.Bytes()) != size {
			t.Fatalf("%s GET: %d", id, w.Code)
		}
	}
	get("one")
	now = now.Add(time.Minute)
	get("two")
	get("one") // one is most recent; two must lose the capacity eviction.
	if n, b, e := companionResidencyState(t, s); n != 2 || b != 40<<20 || e != 0 {
		t.Fatalf("at cap: %d/%d/%d", n, b, e)
	}
	get("three")
	if n, b, e := companionResidencyState(t, s); n != 2 || b != 40<<20 || e != 1 {
		t.Fatalf("over cap: %d/%d/%d", n, b, e)
	}
	before := reads
	get("one")
	if reads != before {
		t.Fatal("LRU evicted the recently used file")
	}
	get("two")
	if reads != before+1 {
		t.Fatal("LRU retained the least recently used file")
	}
	now = now.Add(companionResidentIdleTTL - time.Nanosecond)
	s.sweepBytes(now)
	if n, _, _ := companionResidencyState(t, s); n != 2 {
		t.Fatal("trim expired bytes before TTL")
	}
	now = now.Add(time.Nanosecond)
	s.sweepBytes(now)
	if n, b, e := companionResidencyState(t, s); n != 0 || b != 0 || e != 4 {
		t.Fatalf("idle trim: %d/%d/%d", n, b, e)
	}
	get("one")
	if reads != before+2 {
		t.Fatal("evicted bytes did not load on demand")
	}
	now = now.Add(companionResidentIdleTTL)
	get("one") // get also rejects expired entries before the next daemon tick.
	if n, b, e := companionResidencyState(t, s); n != 1 || b != size || e != 5 {
		t.Fatalf("idle GET: %d/%d/%d", n, b, e)
	}
	if reads != before+3 {
		t.Fatal("expired GET served stale residency")
	}
}

func TestCompanionPackResidencyEntryCeiling(t *testing.T) {
	f := newCompanionRouteFixture(t)
	dir := companionTestVRMPack(t, f.home, "tiny", companionTestVRMManifest("tiny", "model.vrm", ""), syntheticVRM1GLB(), nil)
	s := &f.d.companionPacks
	s.resident.now = func() time.Time { return time.Unix(1000, 0) }
	var first, latest *companionPack
	// Retained snapshot readers may populate old revisions. Tiny valid payloads
	// hit the entry ceiling independently of the 40 MiB byte ceiling.
	for i := 0; i <= 4096; i++ {
		raw := companionTestVRMManifest("tiny", "model.vrm", fmt.Sprintf(`,"extension":{"edition":%d}`, i))
		companionTestWriteFile(t, dir, companionManifestName, raw)
		p := s.reload(f.d.companionOptions()).byID["tiny"]
		if p == nil {
			t.Fatal("tiny pack rejected")
		}
		if _, err := p.fileBytes("model.vrm", false); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = p
		}
		latest = p
	}
	n, b, e := companionResidencyState(t, s)
	if n != 4096 || b != 4096*len(syntheticVRM1GLB()) || e != 1 || b >= 40<<20 {
		t.Fatalf("entry ceiling: %d/%d/%d", n, b, e)
	}
	s.resident.mu.Lock()
	firstPresent := s.resident.files[first.byteKey("model.vrm")] != nil
	latestPresent := s.resident.files[latest.byteKey("model.vrm")] != nil
	s.resident.mu.Unlock()
	if firstPresent || !latestPresent {
		t.Fatal("entry LRU evicted the wrong revision")
	}
	reads := 0
	s.trace = func(op string) {
		if op == "read" {
			reads++
		}
	}
	if w := companionResidencyRequest(f, "GET", "tiny", "assets/model.vrm", latest.info.Rev); w.Code != 200 || reads != 0 {
		t.Fatalf("latest revision not hot: %d reads=%d", w.Code, reads)
	}
	if _, err := first.fileBytes("model.vrm", false); err != nil || reads != 1 {
		t.Fatalf("old snapshot reload: %v reads=%d", err, reads)
	}
	if n, b, e := companionResidencyState(t, s); n != 4096 || b != 4096*len(syntheticVRM1GLB()) || e != 2 {
		t.Fatalf("entry replacement: %d/%d/%d", n, b, e)
	}
}

func TestCompanionPackResidencyInstalledBudgetAndSidecar(t *testing.T) {
	f := newCompanionRouteFixture(t)
	s := &f.d.companionPacks
	model := companionResidencyModel(t, 32<<20)
	for i, id := range []string{"one", "two", "three", "zlast"} {
		raw := companionTestVRMManifest(id, "model.vrm", "")
		raw = append(raw, bytes.Repeat([]byte(" "), 1024-len(raw))...)
		payload := model
		if i == 3 {
			payload = companionResidencyModel(t, (32<<20)-4096)
		}
		dir := companionTestVRMPack(t, f.home, id, raw, payload, nil)
		origin := []byte(`{"source":"fixture.zip","kind":"local","version":"1.0.0"}` + strings.Repeat(" ", 1024))
		companionTestWriteFile(t, dir, companionSidecarName, origin)
	}
	snap := s.snapshot(f.d.companionOptions())
	if len(snap.byID) != 4 || len(snap.errors) != 0 {
		t.Fatalf("128 MiB admission: packs=%d errors=%+v", len(snap.byID), snap.errors)
	}
	total := 0
	for _, p := range snap.byID {
		companionResidencyPublished(t, p)
		total += p.size
		if p.info.Origin == nil || p.info.Origin.Version != "1.0.0" {
			t.Fatal("sidecar metadata lost")
		}
	}
	if total != 128<<20 {
		t.Fatalf("installed charge=%d want=128 MiB", total)
	}
	if n, b, _ := companionResidencyState(t, s); n != 0 || b != 0 {
		t.Fatal("installed budget became resident budget")
	}
	// Exceed the installed cap by four valid model bytes. Empty residency must
	// not free installed admission, and sidecar metadata must not consume it.
	companionTestWriteFile(t, f.packDir("zlast"), "model.vrm", companionResidencyModel(t, (32<<20)-4092))
	over := s.reload(f.d.companionOptions())
	if len(over.byID) != 3 || len(over.errors) != 1 || over.errors[0].ID != "zlast" ||
		!strings.Contains(over.errors[0].Message, "total local pack cache byte limit") {
		t.Fatalf("installed overflow: packs=%d errors=%+v", len(over.byID), over.errors)
	}
	s.sweepBytes(time.Unix(2000, 0))
	if retry := s.reload(f.d.companionOptions()); len(retry.byID) != 3 {
		t.Fatal("empty resident cache bypassed installed budget")
	}
}

func TestCompanionPackResidencyReplacementRetagCollision(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	s := &f.d.companionPacks
	now := time.Unix(1000, 0)
	s.resident.now = func() time.Time { return now }
	// Use exact on-disk A and B manifests so A -> B -> A returns to the same
	// real revision key, including when an old snapshot has re-warmed A.
	a := f.pack(t, companionClipTestPack)
	if _, err := a.fileBytes("model.vrm", false); err != nil {
		t.Fatal(err)
	}
	rawA := bytes.Clone(a.manifest)
	rawB := bytes.Replace(rawA, []byte(`"name":"Sample studio"`), []byte(`"name":"other"`), 1)
	if bytes.Equal(rawA, rawB) {
		rawB = bytes.Replace(rawA, []byte(`"name": "Sample studio"`), []byte(`"name": "other"`), 1)
	}
	if bytes.Equal(rawA, rawB) {
		t.Fatal("fixture did not change manifest name")
	}
	publish := func(raw []byte) *companionPack {
		t.Helper()
		current := s.active.Load()
		old := current.byID[companionClipTestPack]
		eager, err := old.hydrate(false, nil)
		if err != nil {
			t.Fatal(err)
		}
		next, err := rebuildCompanionPack(eager, raw, eager.clips, companionCacheCap, nil)
		if err != nil {
			t.Fatal(err)
		}
		companionTestWriteFile(t, f.dir, companionManifestName, raw)
		s.active.Store(current.replace(next))
		return s.active.Load().byID[companionClipTestPack]
	}
	b := publish(rawB)
	if b.info.Rev == a.info.Rev {
		t.Fatal("A to B did not change revision")
	}
	companionResidencyPublished(t, b)
	if _, err := a.fileBytes("model.vrm", false); err != nil {
		t.Fatal(err)
	}
	s.resident.mu.Lock()
	both := s.resident.files[a.byteKey("model.vrm")] != nil && s.resident.files[b.byteKey("model.vrm")] != nil
	s.resident.mu.Unlock()
	if !both {
		t.Fatal("retag collision precondition absent")
	}
	again := publish(rawA)
	if again.info.Rev != a.info.Rev {
		t.Fatal("B to A changed raw-content revision")
	}
	companionResidencyPublished(t, again)
	// hydrate also warms wave.vrma; each payload must have exactly one list
	// element and charge after the destination-key collision is resolved.
	if n, b, _ := companionResidencyState(t, s); n != 2 || b != len(syntheticVRM1GLB())+len(syntheticVRMAGLB()) {
		t.Fatalf("retag duplicated residency: %d/%d", n, b)
	}
	now = now.Add(companionResidentIdleTTL)
	s.sweepBytes(now)
	if n, b, _ := companionResidencyState(t, s); n != 0 || b != 0 {
		t.Fatalf("retag eviction leaked: %d/%d", n, b)
	}
}

func TestCompanionPackResidencyEmbeddedHEADAndMetadataZeroIO(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	p := companionResidencyPack(t, f.companionRouteFixture, companionClipTestPack)
	s := &f.d.companionPacks
	ops := 0
	s.trace = func(string) { ops++ }
	s.open = func(companionPackFile, string, bool) (companionPackFile, error) {
		ops++
		return nil, os.ErrPermission
	}
	for _, resource := range []struct {
		endpoint string
		size     int
	}{
		{"pack.json", len(p.effectiveManifest)},
		{"state-machine", len(companionBase().script)},
		{"clips-v2/laptop_swap.clip2.json", len(companionBase().clips["laptop_swap"])},
	} {
		w := companionResidencyRequest(f.companionRouteFixture, "HEAD", companionClipTestPack, resource.endpoint, p.info.Rev)
		companionResidencyOK(t, w, "HEAD", p.info.Rev, resource.size)
	}
	for _, method := range []string{"GET", "HEAD"} {
		if w := f.author(method, companionPacksRoute, "", nil); w.Code != 200 || (method == "HEAD" && w.Body.Len() != 0) {
			t.Fatalf("metadata catalog %s: %d", method, w.Code)
		}
	}
	if ops != 0 {
		t.Fatalf("metadata/base HEAD touched disk %d times", ops)
	}
	if n, b, e := companionResidencyState(t, s); n != 0 || b != 0 || e != 0 {
		t.Fatalf("embedded HEAD populated local cache: %d/%d/%d", n, b, e)
	}
}

func TestCompanionPackResidencyAuthoringPublishesMetadata(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	s := &f.d.companionPacks
	before := companionResidencyPack(t, f.companionRouteFixture, companionClipTestPack)
	result := f.put(t, "hello", companionTestClipJSON("hello", false, ""), companionTestEntryJSON("hello", "clip", "Hello", true, ""))
	after := companionResidencyPack(t, f.companionRouteFixture, companionClipTestPack)
	if after.info.Rev == before.info.Rev || after.info.Rev != result.Pack.Rev || before.hasClip("clips/hello.clip.json") {
		t.Fatal("clip edit did not publish an immutable replacement")
	}
	// PUT's private eager model must not survive on active. Changed authored
	// bytes enter only the bounded cache and serve their exact disk spelling.
	reads := 0
	s.trace = func(op string) {
		if op == "read" {
			reads++
		}
	}
	w := companionResidencyRequest(f.companionRouteFixture, "GET", companionClipTestPack, "clips/hello.clip.json", after.info.Rev)
	if w.Code != 200 || reads != 0 || sha256.Sum256(w.Body.Bytes()) != after.fileMeta["clips/hello.clip.json"].digest {
		t.Fatalf("authored hot clip: %d reads=%d", w.Code, reads)
	}
	companionTestClipV2Put(t, f, "second", companionTestClipV2("second", `["expr","happy",0.5]`))
	latest := companionResidencyPack(t, f.companionRouteFixture, companionClipTestPack)
	companionResidencyPublished(t, before)
	companionResidencyPublished(t, after)
	if latest.info.Rev == after.info.Rev {
		t.Fatal("v2 edit did not change revision")
	}
	raw, err := latest.hydrate(true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := companionPackRevision(raw.manifest, raw.files, raw.assets, raw.clips); latest.info.Rev != want {
		t.Fatal("published edit revision differs from raw file coverage")
	}
	companionResidencyState(t, s)
}

package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// leadHTTPHost answers classification with a Lead verdict: the inbox keeps
// ownership and SteerAtCommit decides steer versus follow-up under
// PageInput.
type leadHTTPHost struct {
	*routerHTTPHost
	verdict     bool
	steerArgs   []bool
	steerInPage []bool
}

func (h *leadHTTPHost) ClassifyPageInput(ctx context.Context, id string, e wsinbox.Entry) PageRoute {
	if h.routerHTTPHost.ClassifyPageInput(ctx, id, e) == nil {
		return nil
	}
	return leadHTTPRoute{h}
}

type leadHTTPRoute struct{ h *leadHTTPHost }

func (r leadHTTPRoute) Admit(wsinbox.Record) bool {
	r.h.admissions++
	return false
}

func (r leadHTTPRoute) Start() { r.h.starts++ }

func (r leadHTTPRoute) SteerAtCommit(canSteer bool) bool {
	r.h.steerArgs = append(r.h.steerArgs, canSteer)
	r.h.steerInPage = append(r.h.steerInPage, r.h.inPage)
	return canSteer && r.h.verdict
}

const oldAttachment = 72 * time.Hour

func ageAttachment(t *testing.T, path string) {
	t.Helper()
	old := time.Now().Add(-oldAttachment)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
}

func (f *pageFixture) noPins(t *testing.T) {
	t.Helper()
	f.d.inboxMu.Lock()
	defer f.d.inboxMu.Unlock()
	if len(f.d.attachPins) != 0 {
		t.Fatalf("attachment pins leaked: %v", f.d.attachPins)
	}
}

var stagingUploads = `"images":` + imagesJSON("a.png", pngBytes) + `,` +
	`"textFiles":[{"name":"a.txt","data":"` + b64("abc") + `","n":1}],"files":[{"n":1,"data":"AP8="}]`

// A Lead verdict publishes the staged entry with real uploads intact; steer
// is the commit-time decision from live capability, asked inside PageInput.
func TestRouterStagingLeadDelivery(t *testing.T) {
	for _, tc := range []struct {
		name               string
		canSteer, verdict  bool
		wantSteer, wantArg bool
	}{
		{"steer", true, true, true, true},
		{"follow-up verdict", true, false, false, true},
		{"steer unavailable", false, true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &leadHTTPHost{routerHTTPHost: &routerHTTPHost{canSteer: tc.canSteer}, verdict: tc.verdict}
			f := routerStreamFixture(t, h, false)
			res := routerPost(f.d, `{"text":"look [Text #1] [File #1]",`+stagingUploads+`}`)
			var ack map[string]any
			if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &ack) != nil {
				t.Fatalf("send %d %s", res.Code, res.Body)
			}
			id, _ := ack["id"].(string)
			if !reflect.DeepEqual(ack, map[string]any{"id": id, "merged": false, "steered": tc.wantSteer, "textFiles": float64(1), "files": float64(1)}) {
				t.Fatalf("ack %v", ack)
			}
			if h.classified.Load() != 1 || !reflect.DeepEqual(h.steerArgs, []bool{tc.wantArg}) ||
				!reflect.DeepEqual(h.steerInPage, []bool{true}) || h.admissions != 0 || h.starts != 0 ||
				h.commits.Load() != 1 || h.wakes.Load() != 1 {
				t.Fatalf("classified=%d steer=%v inPage=%v admissions=%d starts=%d commits=%d wakes=%d",
					h.classified.Load(), h.steerArgs, h.steerInPage, h.admissions, h.starts, h.commits.Load(), h.wakes.Load())
			}
			routing := h.classifiedEntry.Routing
			if routing == nil || routing.Text != "look [Text #1] [File #1]" || len(routing.Attachments) != 3 {
				t.Fatalf("routing %+v", routing)
			}
			held := f.held(t)
			if len(held) != 1 || held[0].ID() != id || held[0].Entry.Steer != tc.wantSteer || len(held[0].Entry.Images) != 1 ||
				!strings.Contains(held[0].Entry.Parts[0], "abc") {
				t.Fatalf("held %+v", held)
			}
			if raw, err := os.ReadFile(held[0].Entry.Images[0]); err != nil || string(raw) != pngBytes {
				t.Fatalf("image bytes %q %v", raw, err)
			}
			for _, a := range routing.Attachments {
				if a.MIME == "application/octet-stream" {
					if raw, err := os.ReadFile(a.Path); err != nil || string(raw) != "\x00\xff" {
						t.Fatalf("binary bytes %q %v", raw, err)
					}
				}
			}
			if got := f.attachments(t); len(got) != 3 {
				t.Fatalf("attachments %v", got)
			}
			f.noPins(t)
		})
	}
}

// The classifier sees the user's own text only; a large text file reaches
// the Lead as its block and stored file but never the classifier query.
func TestRouterStagingLargeTextFileExcluded(t *testing.T) {
	h := &routerHTTPHost{decline: true}
	f := routerStreamFixture(t, h, false)
	body := strings.Repeat("Z", 9<<10)
	res := routerPost(f.d, `{"text":"see [Text #1]","textFiles":[{"name":"big.txt","data":"`+b64(body)+`","n":1}]}`)
	if res.Code != http.StatusOK || h.classified.Load() != 1 {
		t.Fatalf("send %d %s classified=%d", res.Code, res.Body, h.classified.Load())
	}
	routing := h.classifiedEntry.Routing
	if routing == nil || routing.Text != "see [Text #1]" || strings.Contains(routing.Text, "ZZZ") ||
		len(routing.Attachments) != 1 || routing.Attachments[0].MIME != "text/plain" {
		t.Fatalf("routing %+v", routing)
	}
	held := f.held(t)
	if len(held) != 1 || !strings.Contains(held[0].Entry.Parts[0], `<textfile id="#1" bytes="9216"`) ||
		!strings.Contains(held[0].Entry.Parts[0], routing.Attachments[0].Path) {
		t.Fatalf("held entry lost the text file block")
	}
	if raw, err := os.ReadFile(routing.Attachments[0].Path); err != nil || string(raw) != body {
		t.Fatalf("stored text file %d bytes, %v", len(raw), err)
	}
}

// An Explore-routed send keeps its new files and gives a reused reference a
// fresh sweep age, since no held entry lists it.
func TestRouterStagingExploreKeepsFiles(t *testing.T) {
	h := &routerHTTPHost{accept: true}
	f := routerStreamFixture(t, h, false)
	ref := filepath.Join(f.attachDir(), binRef)
	writeFile(t, ref, "ab")
	ageAttachment(t, ref)
	res := routerPost(f.d, `{"text":"Check [File #1]","fileRefs":[{"n":1,"ref":"`+binRef+`"}],"images":`+imagesJSON("a.png", pngBytes)+`}`)
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `"routed":true`) || h.starts != 1 || len(f.held(t)) != 0 {
		t.Fatalf("send %d %s starts=%d", res.Code, res.Body, h.starts)
	}
	if got := f.attachments(t); len(got) != 2 || !slices.Contains(got, binRef) {
		t.Fatalf("routed attachments %v", got)
	}
	info, err := os.Stat(ref)
	if err != nil || time.Since(info.ModTime()) > oldAttachment/2 {
		t.Fatalf("reference age not refreshed: %v %v", info, err)
	}
	for _, a := range h.classifiedEntry.Routing.Attachments {
		if _, err := os.Stat(a.Path); err != nil {
			t.Fatalf("routed attachment %s: %v", a.Path, err)
		}
	}
	f.noPins(t)
}

// A staged candidate that never commits removes the files it wrote and
// releases its pins, keeping a pre-existing reference.
func TestRouterStagingFailureCleanup(t *testing.T) {
	image := `"images":` + imagesJSON("a.png", pngBytes)
	for _, tc := range []struct {
		name, body string
		pageErr    error
		code       int
		classified int32
	}{
		{"page input error", `{"text":"Check [File #1]","fileRefs":[{"n":1,"ref":"` + binRef + `"}],` + image + `}`, errors.New("page unavailable"), http.StatusInternalServerError, 1},
		{"stage refused", `{"text":"hi","utcOffsetMinutes":900,` + image + `}`, nil, 0, 0},
		{"board replaced", `{"text":"note","boardIncarnation":"stale","topics":[{"topic":"plan","note":"approved"}],` + image + `}`, nil, http.StatusConflict, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &routerHTTPHost{decline: true, pageErr: tc.pageErr}
			f := routerStreamFixture(t, h, false)
			writeFile(t, filepath.Join(f.attachDir(), binRef), "ab")
			res := routerPost(f.d, tc.body)
			if res.Code == http.StatusOK || (tc.code != 0 && res.Code != tc.code) || h.classified.Load() != tc.classified {
				t.Fatalf("send %d %s classified=%d", res.Code, res.Body, h.classified.Load())
			}
			if got := f.attachments(t); !reflect.DeepEqual(got, []string{binRef}) || len(f.held(t)) != 0 {
				t.Fatalf("attachments after failure %v", got)
			}
			f.noPins(t)
		})
	}
}

// Classification runs without d.inboxMu; meanwhile a direct send's sweep
// spares the candidate's old reference and new upload and still deletes an
// unreferenced old file.
func TestRouterStagingConcurrentPins(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	h := &routerHTTPHost{decline: true, onClassify: func() {
		close(entered)
		<-release
	}}
	f := routerStreamFixture(t, h, false)
	ref := filepath.Join(f.attachDir(), binRef)
	writeFile(t, ref, "ab")
	const orphanName = "fedcba9876543210-1.bin"
	orphan := filepath.Join(f.attachDir(), orphanName)
	writeFile(t, orphan, "zz")
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		done <- routerPost(f.d, `{"text":"Check [File #1]","fileRefs":[{"n":1,"ref":"`+binRef+`"}],"images":`+imagesJSON("a.png", pngBytes)+`}`)
	}()
	wstestutil.WaitSignal(t, "classification", entered)
	if !f.d.inboxMu.TryLock() {
		t.Fatal("classification holds d.inboxMu")
	}
	f.d.inboxMu.Unlock()
	names := f.attachments(t)
	if len(names) != 3 {
		t.Fatalf("staged attachments %v", names)
	}
	for _, name := range names {
		ageAttachment(t, filepath.Join(f.attachDir(), name))
	}
	if res := composerHTTP(f.d, http.MethodPost, routerMessagePath, `{"text":"unrelated"}`, routerOrigin, routerPeer, nil); res.Code != http.StatusOK {
		t.Fatalf("direct send %d %s", res.Code, res.Body)
	}
	got := f.attachments(t)
	if slices.Contains(got, orphanName) || len(got) != 2 || !slices.Contains(got, binRef) {
		t.Fatalf("sweep during classification left %v", got)
	}
	unblock()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	var res *httptest.ResponseRecorder
	select {
	case res = <-done:
	case <-ctx.Done():
		t.Fatal("staged send did not finish")
	}
	if res.Code != http.StatusOK || len(f.held(t)) != 2 {
		t.Fatalf("staged send %d %s", res.Code, res.Body)
	}
	if got := f.attachments(t); len(got) != 2 {
		t.Fatalf("committed attachments %v", got)
	}
	f.noPins(t)
}

// Pins are counted per name: one settled send leaves another's pin, and a
// second settle of the same send is a no-op.
func TestRouterStagingPinRefcount(t *testing.T) {
	f := routerStreamFixture(t, &routerHTTPHost{}, false)
	dir := f.inbox("livesession")
	ref := filepath.Join(f.attachDir(), binRef)
	writeFile(t, ref, "ab")
	ageAttachment(t, ref)
	a := &messageFiles{dir: dir, refs: []string{binRef}}
	b := &messageFiles{dir: dir, refs: []string{binRef}}
	now := time.Now()
	f.d.inboxMu.Lock()
	defer f.d.inboxMu.Unlock()
	f.d.pinAttachments(a)
	f.d.pinAttachments(b)
	f.d.settleAttachments(a, true, false, now)
	f.d.settleAttachments(a, true, false, now)
	f.d.sweepAttachments(dir, now, nil)
	if f.d.attachPins[dir][binRef] != 1 {
		t.Fatalf("pins %v", f.d.attachPins)
	}
	if _, err := os.Stat(ref); err != nil {
		t.Fatalf("pinned reference swept: %v", err)
	}
	f.d.settleAttachments(b, true, false, now)
	if len(f.d.attachPins) != 0 {
		t.Fatalf("pins %v", f.d.attachPins)
	}
	f.d.sweepAttachments(dir, now, nil)
	if _, err := os.Stat(ref); !os.IsNotExist(err) {
		t.Fatalf("unpinned old reference kept: %v", err)
	}
}

// A Lead verdict on board-bearing input publishes through CommitLead with
// the answer journal, so the board revision is recorded exactly once.
func TestRouterStagingLeadBoardJournal(t *testing.T) {
	h := &leadHTTPHost{routerHTTPHost: &routerHTTPHost{canSteer: true}}
	ids := make(chan string, 4)
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.Agents = h
		o.Sessions = &answerRevisionRecorder{SessionSource: o.Sessions, ids: ids}
	})
	reg, err := ReadRegistration(f.dir, "livesession")
	if err != nil {
		t.Fatal(err)
	}
	reg.Hosted = true
	if err := WriteRegistration(f.dir, reg); err != nil {
		t.Fatal(err)
	}
	f.d.Index().Refresh()
	wstestutil.Wait(t, "hosted Lead registration", func() (bool, string) {
		return f.d.routerSessionOpen("livesession"), "Lead not visible"
	})
	res := routerPost(f.d, `{"text":"record this","chips":[{"id":"42","answer":"a","sentAt":1}],"topics":[{"topic":"plan","note":"approved"}]}`)
	var ack struct{ ID string }
	if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &ack) != nil || ack.ID == "" {
		t.Fatalf("send %d %s", res.Code, res.Body)
	}
	if h.classified.Load() != 1 || len(h.steerArgs) != 1 || h.admissions != 0 || h.starts != 0 {
		t.Fatalf("classified=%d steer=%v admissions=%d starts=%d", h.classified.Load(), h.steerArgs, h.admissions, h.starts)
	}
	wstestutil.Wait(t, "board answer replay", func() (bool, string) {
		f.d.inboxMu.Lock()
		defer f.d.inboxMu.Unlock()
		return !f.d.answerPending["livesession"], "answer still pending"
	})
	if len(ids) != 1 || <-ids != ack.ID {
		t.Fatalf("expected exactly one revision for %s", ack.ID)
	}
	held := f.held(t)
	if len(held) != 1 || held[0].ID() != ack.ID || len(held[0].Entry.Chips) != 1 || len(held[0].Entry.Topics) != 1 {
		t.Fatalf("held %+v", held)
	}
}

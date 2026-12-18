package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// labelPost posts a label body to session id's label route with the
// daemon's own Origin.
func (f *pageFixture) labelPost(t *testing.T, id, body string) (int, string) {
	t.Helper()
	code, _, raw := postJSON(t, f.base+"/s/"+id+"/label", f.base, body)
	return code, raw
}

// waitLabel waits until the index holds label for session id.
func (f *pageFixture) waitLabel(t *testing.T, id, label string) {
	t.Helper()
	waitFor(t, "the index to read label "+label, func() bool {
		s, ok := f.d.Index().Session(id)
		return ok && s.Label == label
	})
}

// TestLabelRouteImmediatePublish pins the label route's synchronous
// publication before its response: two rapid writes and a clear are visible
// to an immediate root GET and the session revision without waiting for the
// asynchronous re-read, while another session and the source read count stay
// untouched.
func TestLabelRouteImmediatePublish(t *testing.T) {
	f := startStoredRailFixture(t)
	idx := f.d.index
	// Keep scheduled re-reads in their cooldown so any observed change came
	// from publication, not a background source read.
	idx.lanesMu.Lock()
	if idx.lastScheduled == nil {
		idx.lastScheduled = map[string]time.Time{}
	}
	future := time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)
	idx.lastScheduled["livesession"] = future
	idx.lastScheduled["boardsession"] = future
	idx.lanesMu.Unlock()
	readsBefore := f.src.readCounts()
	session := func(id string) Session {
		t.Helper()
		s, ok := f.d.Index().Session(id)
		if !ok {
			t.Fatalf("session %s missing from index", id)
		}
		return s
	}
	railRow := func(page, id string) string {
		t.Helper()
		rail := regexp.MustCompile(`(?s)<aside id="rail"[^>]*>(.*?)</aside>`).FindStringSubmatch(page)
		if rail == nil {
			t.Fatal("root lacks the shell's session rail")
		}
		row := regexp.MustCompile(`(?s)<a class="rl" href="/s/` + regexp.QuoteMeta(id) + `">(.*?)</a>`).FindStringSubmatch(rail[1])
		if row == nil {
			t.Fatalf("root rail lacks %s", id)
		}
		return row[1]
	}
	postLabel := func(id, body, want string) {
		t.Helper()
		code, raw := f.labelPost(t, id, body)
		if code != http.StatusOK || strings.TrimSpace(raw) != `{"label":"`+want+`"}` {
			t.Fatalf("label %s %s = %d %s, want 200 %q", id, body, code, raw, want)
		}
	}
	// Give another session a label first so its row can be checked for changes.
	initialBoard := session("boardsession")
	postLabel("boardsession", `{"label":"peer"}`, "peer")
	board := session("boardsession")
	if board.Label != "peer" || board.Rev != initialBoard.Rev+1 {
		t.Fatalf("boardsession after label = %+v, want label peer rev %d", board, initialBoard.Rev+1)
	}
	live := session("livesession")
	_, page := get(t, f.base+"/")
	if row := railRow(page, "boardsession"); !strings.Contains(row, `<span class="rid lbl">peer</span>`) {
		t.Fatalf("root rail boardsession row after label lacks peer: %s", row)
	}
	postLabel("livesession", `{"label":"one"}`, "one")
	if got := session("livesession"); got.Label != "one" || got.Rev != live.Rev+1 {
		t.Fatalf("livesession after first write = %+v, want label one rev %d", got, live.Rev+1)
	}
	if got := session("boardsession"); got.Label != board.Label || got.Rev != board.Rev {
		t.Fatalf("unrelated boardsession changed by livesession write: %+v, want %+v", got, board)
	}
	_, page = get(t, f.base+"/")
	if row := railRow(page, "livesession"); !strings.Contains(row, `<span class="rid lbl">one</span>`) {
		t.Fatalf("root rail livesession row after first write lacks one: %s", row)
	}
	postLabel("livesession", `{"label":"two"}`, "two")
	if got := session("livesession"); got.Label != "two" || got.Rev != live.Rev+2 {
		t.Fatalf("livesession after second write = %+v, want label two rev %d", got, live.Rev+2)
	}
	if got := session("boardsession"); got.Label != board.Label || got.Rev != board.Rev {
		t.Fatalf("unrelated boardsession changed by second livesession write: %+v, want %+v", got, board)
	}
	_, page = get(t, f.base+"/")
	if row := railRow(page, "livesession"); !strings.Contains(row, `<span class="rid lbl">two</span>`) || strings.Contains(row, `<span class="rid lbl">one</span>`) {
		t.Fatalf("root rail livesession row after second write lacks two or kept one: %s", row)
	}
	postLabel("livesession", `{"label":"   "}`, "")
	if got := session("livesession"); got.Label != "" || got.Rev != live.Rev+3 {
		t.Fatalf("livesession after clear = %+v, want clear rev %d", got, live.Rev+3)
	}
	if got := session("boardsession"); got.Label != board.Label || got.Rev != board.Rev {
		t.Fatalf("unrelated boardsession changed by livesession clear: %+v, want %+v", got, board)
	}
	_, page = get(t, f.base+"/")
	if row := railRow(page, "livesession"); !strings.Contains(row, `<span class="rid">livesession</span>`) || strings.Contains(row, `<span class="rid lbl">two</span>`) {
		t.Fatalf("root rail livesession row after clear does not show the reply-id: %s", row)
	}
	if row := railRow(page, "boardsession"); !strings.Contains(row, `<span class="rid lbl">peer</span>`) {
		t.Fatalf("root rail boardsession row lost its label after livesession clear: %s", row)
	}
	if after := f.src.readCounts(); after["livesession"] != readsBefore["livesession"] || after["boardsession"] != readsBefore["boardsession"] || len(after) != len(readsBefore) {
		t.Fatalf("label publication triggered session reads: before %v after %v", readsBefore, after)
	}
}

// TestLabelRouteSerializesInFlightRereadWithPublication pins the label
// route's lane ordering against a concurrent re-read: publication holds the
// session lane from persistence through the indexed update and change hook, so
// an older re-read that already sampled the old label cannot overwrite it.
func TestLabelRouteSerializesInFlightRereadWithPublication(t *testing.T) {
	var armed atomic.Bool
	lookupEntered := make(chan struct{})
	releaseLookup := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseLookup) }) }
	var noticesMu sync.Mutex
	var notices []string
	var goroutines sync.WaitGroup

	f := startStoredRailFixture(t, func(o *DaemonOptions) {
		o.OnMetaReady = func(d *Daemon, _ *wsmeta.Store, _ *wsmeta.Snapshot) {
			if d.index == nil || d.index.opts.LabelLookup == nil {
				t.Fatal("fixture index lacks the SQLite label lookup")
			}
			baseLookup := d.index.opts.LabelLookup
			d.index.opts.LabelLookup = func(id string) string {
				if id != "livesession" || !armed.CompareAndSwap(true, false) {
					return baseLookup(id)
				}
				stale := baseLookup(id)
				close(lookupEntered)
				<-releaseLookup
				return stale
			}
			baseOnChange := d.index.opts.OnChange
			d.index.opts.OnChange = func(id string) {
				noticesMu.Lock()
				notices = append(notices, id)
				noticesMu.Unlock()
				if baseOnChange != nil {
					baseOnChange(id)
				}
			}
		}
	})
	t.Cleanup(func() {
		release()
		goroutines.Wait()
	})
	wstestutil.WaitSignal(t, "the initial session refresh", f.d.InitialRefreshDone())

	idx := f.d.index
	live, ok := idx.Session("livesession")
	if !ok || live.Label != "" {
		t.Fatalf("initial livesession = %+v, ok=%v, want no label", live, ok)
	}
	board, ok := idx.Session("boardsession")
	if !ok {
		t.Fatal("boardsession missing from the index")
	}
	noticesMu.Lock()
	notices = nil
	noticesMu.Unlock()

	// The older re-read samples the old label and waits inside the label
	// callback, still holding the session lane.
	armed.Store(true)
	rereadDone := make(chan struct{})
	goroutines.Add(1)
	go func() {
		defer goroutines.Done()
		defer close(rereadDone)
		idx.RefreshSession("livesession")
	}()
	wstestutil.WaitSignal(t, "the older re-read to reach the label lookup", lookupEntered)

	// Publish through the label route while the older re-read is in flight.
	req := httptest.NewRequest(http.MethodPost, f.base+"/s/livesession/label", strings.NewReader(`{"label":"fresh"}`))
	req.RemoteAddr = "127.0.0.1:50000"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", f.base)
	addLocalhostTestCookie(t, f.d, req)
	rec := httptest.NewRecorder()
	writerDone := make(chan struct{})
	goroutines.Add(1)
	go func() {
		defer goroutines.Done()
		defer close(writerDone)
		f.d.Handler().ServeHTTP(rec, req)
	}()

	wstestutil.Wait(t, "the label writer to wait on the session lane", func() (bool, string) {
		idx.lanesMu.Lock()
		l := idx.lanes["livesession"]
		refs := 0
		if l != nil {
			refs = l.refs
		}
		idx.lanesMu.Unlock()
		if refs >= 2 {
			return true, ""
		}
		select {
		case <-writerDone:
			return true, "label writer returned without taking the lane"
		default:
			return false, fmt.Sprintf("livesession lane refs = %d, want 2", refs)
		}
	})
	select {
	case <-writerDone:
		t.Fatal("label publication returned while the older reread still held the lane")
	default:
	}
	if got := f.d.sessionLabel("livesession"); got != "" {
		t.Fatalf("label writer stored %q before the older reread released the lane", got)
	}
	release()
	wstestutil.WaitSignal(t, "the older re-read to finish", rereadDone)
	wstestutil.WaitSignal(t, "the label publication to finish", writerDone)
	idx.Settle()

	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"label":"fresh"}` {
		t.Fatalf("label publication = %d %q, want 200 fresh", rec.Code, rec.Body.String())
	}
	if got := f.d.sessionLabel("livesession"); got != "fresh" {
		t.Fatalf("stored label = %q, want fresh", got)
	}
	snap, err := f.d.meta.Load(context.Background())
	if err != nil {
		t.Fatalf("load metadata snapshot: %v", err)
	}
	if got := snap.Labels["livesession"]; got != "fresh" {
		t.Fatalf("durable stored label = %q, want fresh", got)
	}
	got, ok := idx.Session("livesession")
	if !ok || got.Label != "fresh" || got.Rev != live.Rev+1 {
		t.Fatalf("indexed livesession = %+v, ok=%v; want label fresh rev %d", got, ok, live.Rev+1)
	}
	published := false
	for _, s := range idx.Sessions() {
		switch s.ReplyID {
		case "livesession":
			published = s.Label == "fresh" && s.Rev == live.Rev+1
		case "boardsession":
			if s.Label != board.Label || s.Rev != board.Rev {
				t.Fatalf("unrelated boardsession changed: got %+v, want label %q rev %d", s, board.Label, board.Rev)
			}
		}
	}
	if !published {
		t.Fatal("published session list lacks livesession label fresh at the expected revision")
	}
	boardAfter, ok := idx.Session("boardsession")
	if !ok || boardAfter.Label != board.Label || boardAfter.Rev != board.Rev {
		t.Fatalf("unrelated boardsession changed: got %+v, ok=%v, want %+v", boardAfter, ok, board)
	}
	noticesMu.Lock()
	gotNotices := append([]string(nil), notices...)
	noticesMu.Unlock()
	if len(gotNotices) != 1 || gotNotices[0] != "livesession" {
		t.Fatalf("change notifications = %v, want [livesession]", gotNotices)
	}
}

// TestLabelRouteSavesShowsAndResets pins the display label: a POST stores
// the trimmed label in the session directory and answers it; the session
// page's head, tab title, and rail row, and the root shell's session list,
// then show it in place of the reply-id. The head keeps the reply-id in its
// tooltip and copies a mailbox address naming the label. A session without
// a live adapter takes a label too. An empty label removes the file and
// shows the reply-id again.
func TestLabelRouteSavesShowsAndResets(t *testing.T) {
	f := startStoredRailFixture(t)

	// No label file: the head, title, and rail show the reply-id.
	_, page := get(t, f.base+"/s/livesession")
	for _, want := range []string{
		`<title>livesession - Werkschaft (alpha)</title>`,
		`data-label="" data-max="64" data-title="livesession - Werkschaft (alpha)"`,
		`data-copy="` + html.EscapeString((SessionView{ReplyID: "livesession", Project: f.project, Harness: "claude"}).MailboxRef()) + `"`,
		`class="sren" title="Rename (shown on this dashboard only)"`,
		`<span class="rid">livesession</span>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("unlabelled page lacks %q", want)
		}
	}

	rev := func() uint64 { s, _ := f.d.Index().Session("livesession"); return s.Rev }
	before := rev()
	code, raw := f.labelPost(t, "livesession", `{"label":"  Build bot  "}`)
	if code != http.StatusOK || strings.TrimSpace(raw) != `{"label":"Build bot"}` {
		t.Fatalf("label = %d %s", code, raw)
	}
	if got := f.d.sessionLabel("livesession"); got != "Build bot" {
		t.Fatalf("stored label = %q", got)
	}
	f.waitLabel(t, "livesession", "Build bot")
	if rev() <= before {
		t.Errorf("a label change did not raise the session's revision")
	}

	_, page = get(t, f.base+"/s/livesession")
	for _, want := range []string{
		`<title>Build bot - Werkschaft (alpha)</title>`,
		`data-label="Build bot" data-max="64" data-title="Build bot - Werkschaft (alpha)"`,
		`data-copy="` + html.EscapeString((SessionView{ReplyID: "livesession", Project: f.project, Harness: "claude", Label: "Build bot"}).MailboxRef()) + `"`,
		`class="snm lbl"`,
		`title="livesession&#10;click to copy">Build bot</button>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("labelled page lacks %q", want)
		}
	}
	// Display only: every address and link keeps the reply-id.
	if !strings.Contains(page, `data-rid="livesession"`) || !strings.Contains(page, `href="/s/livesession"`) {
		t.Errorf("the label replaced the reply-id outside the display")
	}
	assertRailName := func(path, want string) {
		t.Helper()
		_, body := get(t, f.base+path)
		rail := regexp.MustCompile(`(?s)<aside id="rail"[^>]*>(.*?)</aside>`).FindStringSubmatch(body)
		if rail == nil {
			t.Fatalf("%s lacks the shell's session rail", path)
		}
		row := regexp.MustCompile(`(?s)<a class="rl" href="/s/livesession">(.*?)</a>`).FindStringSubmatch(rail[1])
		if row == nil || !strings.Contains(row[1], want) {
			t.Errorf("%s: livesession rail name lacks %q", path, want)
		}
	}
	// The shell owns the session list; its row's rich hover replaces the
	// old native reply-id tooltip, not the visible display label.
	for _, path := range []string{"/s/livesession", "/"} {
		assertRailName(path, `<span class="rid lbl">Build bot</span>`)
	}

	// A board-first session (no live adapter) is renamed all the same.
	if code, raw := f.labelPost(t, "boardsession", `{"label":"보드 세션"}`); code != http.StatusOK {
		t.Fatalf("board session label = %d %s", code, raw)
	}
	f.waitLabel(t, "boardsession", "보드 세션")

	// An empty label resets to the reply-id and removes the file.
	if code, raw := f.labelPost(t, "livesession", `{"label":"   "}`); code != http.StatusOK || strings.TrimSpace(raw) != `{"label":""}` {
		t.Fatalf("reset = %d %s", code, raw)
	}
	if _, err := os.Stat(filepath.Join(SessionDir(f.dir, "livesession"), labelFileName)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("reset left the label file: %v", err)
	}
	f.waitLabel(t, "livesession", "")
	_, page = get(t, f.base+"/s/livesession")
	if !strings.Contains(page, `<title>livesession - Werkschaft (alpha)</title>`) || !strings.Contains(page, `title="livesession&#10;click to copy">livesession</button>`) {
		t.Errorf("reset page does not show the reply-id")
	}
	for _, path := range []string{"/s/livesession", "/"} {
		assertRailName(path, `<span class="rid">livesession</span>`)
	}
	// Resetting again is no error.
	if code, raw := f.labelPost(t, "livesession", `{"label":""}`); code != http.StatusOK {
		t.Fatalf("second reset = %d %s", code, raw)
	}
}

// TestLabelRouteValidates pins the label's limits: at most 64 characters
// (counted as characters, not bytes), one line without control characters,
// and a JSON body. A refused label leaves the stored one alone.
func TestLabelRouteValidates(t *testing.T) {
	f := startPageFixture(t)
	if code, raw := f.labelPost(t, "livesession", `{"label":"kept"}`); code != http.StatusOK {
		t.Fatalf("label = %d %s", code, raw)
	}
	for _, tc := range []struct{ body, want string }{
		{`{"label":"a\"b"}`, "a session label cannot contain double quotes\n"},
		{`{"label":"` + strings.Repeat("가", 65) + `"}`, "a label holds at most 64 characters\n"},
		{`{"label":"` + strings.Repeat("😀", 65) + `"}`, "a label holds at most 64 characters\n"},
		{`{"label":"two\nlines"}`, "a label is one line of text: no line breaks or control characters\n"},
		{`{"label":"tab\there"}`, "a label is one line of text: no line breaks or control characters\n"},
		{`{"label":"nul\u0000"}`, "a label is one line of text: no line breaks or control characters\n"},
		{`{"label":"line\u2028sep"}`, "a label is one line of text: no line breaks or control characters\n"},
		{`{"label":`, "malformed request body\n"},
		{`{"label":7}`, "malformed request body\n"},
	} {
		if code, raw := f.labelPost(t, "livesession", tc.body); code != http.StatusBadRequest || raw != tc.want {
			t.Errorf("label %s = %d %q, want 400 %q", tc.body, code, raw, tc.want)
		}
	}
	if code, raw := f.labelPost(t, "livesession", `{"label":"`+strings.Repeat("x", labelBodyLimit)+`"}`); code != http.StatusRequestEntityTooLarge || raw != "request body too large\n" {
		t.Errorf("oversized body = %d %q, want 413 request body too large", code, raw)
	}
	if got := f.d.sessionLabel("livesession"); got != "kept" {
		t.Fatalf("a refused label changed the stored one to %q", got)
	}
	if _, _, label := f.d.SessionAddressContext("livesession", f.project, "old"); label != "kept" {
		t.Fatalf("ambient label = %q", label)
	}
	full := strings.Repeat("가", 64)
	if code, raw := f.labelPost(t, "livesession", `{"label":"`+full+`"}`); code != http.StatusOK {
		t.Fatalf("64-character label = %d %s", code, raw)
	}
	if got := f.d.sessionLabel("livesession"); got != full {
		t.Fatalf("stored label = %q", got)
	}
	nonBMP := strings.Repeat("😀", 64)
	wantNonBMP, _ := json.Marshal(labelRecord{Label: nonBMP})
	if code, raw := f.labelPost(t, "livesession", `{"label":"`+nonBMP+`"}`); code != http.StatusOK || strings.TrimSpace(raw) != string(wantNonBMP) {
		t.Fatalf("64 non-BMP code points = %d %s, want %s", code, raw, wantNonBMP)
	}
	if got := f.d.sessionLabel("livesession"); got != nonBMP {
		t.Fatalf("stored non-BMP label = %q", got)
	}

	// A file no route wrote (hand-edited, or invalid) reads as no label.
	dir := SessionDir(f.dir, "livesession")
	for _, raw := range []string{"not json", `{"label":"a\nb"}`, `{"label":"` + strings.Repeat("x", 65) + `"}`} {
		if err := os.WriteFile(filepath.Join(dir, labelFileName), []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := readSessionLabel(dir); got != "" {
			t.Errorf("label file %q reads as %q", raw, got)
		}
	}
}

// TestLabelRouteLegacySlashLabels pins the route's T0 transparency: malformed
// slash strings stored by older callers remain accepted verbatim (outer
// whitespace still trimmed by cleanLabel), 64 non-BMP code points fit while 65
// do not, and new-entry quote/control refusals keep the exact error bodies.
func TestLabelRouteLegacySlashLabels(t *testing.T) {
	f := startPageFixture(t)
	accepted := []struct{ name, raw, stored string }{
		{"leading slash", "/a", "/a"},
		{"trailing slash", "a/", "a/"},
		{"double slash", "a//b", "a//b"},
		{"padded segments", "  a / b  ", "a / b"},
		{"padded leading segment", " a/ b /c ", "a/ b /c"},
		{"64 non-BMP code points", strings.Repeat("😀", 64), strings.Repeat("😀", 64)},
	}
	lastStored := ""
	for _, tc := range accepted {
		t.Run(tc.name, func(t *testing.T) {
			body, err := json.Marshal(labelRecord{Label: tc.raw})
			if err != nil {
				t.Fatal(err)
			}
			code, raw := f.labelPost(t, "livesession", string(body))
			want, _ := json.Marshal(labelRecord{Label: tc.stored})
			if code != http.StatusOK || strings.TrimSpace(raw) != string(want) {
				t.Fatalf("label = %d %s, want 200 %s", code, raw, want)
			}
			if got := f.d.sessionLabel("livesession"); got != tc.stored {
				t.Fatalf("stored label = %q, want %q", got, tc.stored)
			}
		})
		lastStored = tc.stored
	}
	f.waitLabel(t, "livesession", lastStored)
	if _, page := get(t, f.base+"/s/livesession"); !strings.Contains(page, `data-label="`+html.EscapeString(lastStored)+`"`) {
		t.Errorf("legacy slash label is not shown verbatim on the session page")
	}
	before := f.d.sessionLabel("livesession")
	for _, tc := range []struct{ name, raw, want string }{
		{"65 non-BMP code points", strings.Repeat("😀", 65), "a label holds at most 64 characters\n"},
		{"quote", `Folder/"quoted`, "a session label cannot contain double quotes\n"},
		{"padded slash quote", ` a/"b `, "a session label cannot contain double quotes\n"},
		{"control in slash label", "a/\tb", "a label is one line of text: no line breaks or control characters\n"},
	} {
		t.Run("refuse "+tc.name, func(t *testing.T) {
			body, err := json.Marshal(labelRecord{Label: tc.raw})
			if err != nil {
				t.Fatal(err)
			}
			if code, raw := f.labelPost(t, "livesession", string(body)); code != http.StatusBadRequest || raw != tc.want {
				t.Fatalf("label = %d %q, want 400 %q", code, raw, tc.want)
			}
		})
	}
	if got := f.d.sessionLabel("livesession"); got != before {
		t.Fatalf("refused labels changed the stored label to %q, want %q", got, before)
	}
}

// TestLabelRouteGate pins the route's gate, the board-answer write routes'
// own: a POST, the daemon's own Origin (403 without it), a session the index
// holds (404 otherwise). No refused request writes a file, and no answer
// carries a CORS header.
func TestLabelRouteGate(t *testing.T) {
	f := startPageFixture(t)
	for _, origin := range []string{"", "null", "http://evil.example", "https://" + strings.TrimPrefix(f.base, "http://"), "http://localhost:1"} {
		code, header, _ := postJSON(t, f.base+"/s/livesession/label", origin, `{"label":"x"}`)
		if code != http.StatusForbidden {
			t.Errorf("label with Origin %q = %d, want 403", origin, code)
		}
		assertNoCORS(t, header)
	}
	for _, id := range []string{"nosuchsession", "Bad-ID"} {
		if code, _ := f.labelPost(t, id, `{"label":"x"}`); code != http.StatusNotFound {
			t.Errorf("label of %q = %d, want 404", id, code)
		}
	}
	if code, _ := get(t, f.base+"/s/livesession/label"); code != http.StatusMethodNotAllowed {
		t.Errorf("GET label = %d, want 405", code)
	}
	if _, err := os.Stat(filepath.Join(SessionDir(f.dir, "livesession"), labelFileName)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a refused request wrote the label file: %v", err)
	}
	if _, err := os.Stat(SessionDir(f.dir, "nosuchsession")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a refused request made a session directory: %v", err)
	}
}

// TestSessionLabelBodyFace pins the manual label's face: a session with a
// label marks its name lbl (the body face, dashboard.css) in the head, the
// rail row, and the sessions index row; a bare reply-id keeps the mono face.
func TestSessionLabelBodyFace(t *testing.T) {
	cases := []struct {
		name          string
		labeled, bare any
		mark          string
	}{
		{"sname", SessionView{ReplyID: "s", Label: "빌드 봇"}, SessionView{ReplyID: "s"}, `class="snm lbl"`},
		{"rrow", RailRow{ReplyID: "s", Label: "빌드 봇", Live: true}, RailRow{ReplyID: "s", Live: true}, `class="rid lbl"`},
		{"srow", IndexRow{ReplyID: "s", Label: "빌드 봇", Live: true}, IndexRow{ReplyID: "s", Live: true}, `class="rid lbl"`},
	}
	for _, c := range cases {
		if got := renderNamed(t, c.name, c.labeled); !strings.Contains(got, c.mark) || !strings.Contains(got, "빌드 봇") {
			t.Errorf("%s with a label lacks %s:\n%s", c.name, c.mark, got)
		}
		if got := renderNamed(t, c.name, c.bare); strings.Contains(got, " lbl") {
			t.Errorf("%s without a label carries lbl:\n%s", c.name, got)
		}
	}
	css := mustAsset(t, "dashboard.css")
	for _, sel := range []string{".sname .snm.lbl {", ".sess .rid.lbl {", ".rail .rid.lbl {"} {
		i := strings.Index(css, sel)
		if i < 0 || !strings.Contains(css[i:i+strings.Index(css[i:], "}")], "font-family: var(--wb-sans); font-weight: 600;") {
			t.Errorf("dashboard.css: %s does not set the body face at 600", sel)
		}
	}
}

// TestMailboxRef pins attributes, omission rules, and XML escaping.
func TestMailboxRef(t *testing.T) {
	for _, c := range []struct {
		view SessionView
		want string
	}{
		{SessionView{ReplyID: "sess", Project: "/repo/sub", Harness: "pi", Label: `a" & <b>`, Git: &GitBadge{TopLevel: "/repo", Repo: wslive.Repo{Branch: "main"}}}, `<mailbox id="id:sess" dir="/repo/sub" root="/repo" branch="main" harness="pi">a" &amp; &lt;b&gt;</mailbox>`},
		{SessionView{ReplyID: "sess", Project: `/a"&<b>`, Git: &GitBadge{TopLevel: `/a"&<b>`, Repo: wslive.Repo{Branch: "abc", Detached: true}}}, `<mailbox id="id:sess" dir="/a&quot;&amp;&lt;b&gt;"/>`},
		{SessionView{ReplyID: "sess", Project: "/repo/.", Git: &GitBadge{TopLevel: "/repo"}}, `<mailbox id="id:sess" dir="/repo/."/>`},
	} {
		if got := c.view.MailboxRef(); got != c.want {
			t.Errorf("MailboxRef() = %q, want %q", got, c.want)
		}
	}
}

func TestMailboxBadgeTopLevel(t *testing.T) {
	root := t.TempDir()
	gitRun(t, root, "init", "-q")
	gitRun(t, root, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-qm", "initial")
	sub := filepath.Join(root, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	badge := readGitBadge(sub)
	// git reports the resolved path; t.TempDir may sit behind a symlink (macOS /var).
	want, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := filepath.EvalSymlinks(badge.TopLevel); err != nil || got != want {
		t.Fatalf("badge toplevel = %q, want %q (err %v)", badge.TopLevel, want, err)
	}
}

// labelledPeers is the sessions a labelled-peer view looks up: "named" with
// a label that must be escaped, "plain" with none.
func labelledPeers(now time.Time) map[string]Session {
	named := liveSession("named", "/q", now)
	named.Label = `<b>메인 & "x"</b>`
	return map[string]Session{"named": named, "plain": liveSession("plain", "/r", now)}
}

// TestMailRowsShowPeerLabels pins the conversation's mail rows: a served
// peer named by its id: address shows its label, HTML-escaped, with the
// address in the tooltip; an unlabelled or unserved peer shows its address,
// and a named address stays the name even when its owner has a label. A
// rename re-renders the cached row.
func TestMailRowsShowPeerLabels(t *testing.T) {
	now := testNow
	mail := func(name, peer string) wslive.RingRecord {
		return wslive.RingRecord{Name: name, At: now, RingEntry: wslive.RingEntry{Kind: wslive.RingMail, Direction: wslive.MailRecv, Peer: peer, Title: "hi"}}
	}
	ring := []wslive.RingRecord{mail("m1", "id:named"), mail("m2", "id:plain"), mail("m3", "lead@machine"), mail("m4", "id:gone")}
	cache := newEntryCache()
	render := func(sessions map[string]Session) string {
		v := buildSessionView(pageInputs{Session: liveSession("self", "/p", now), Snapshot: liveSnap(now, wslive.Lead{}), Ring: ring, Now: now,
			Page:   PageContent{Contacts: []Contact{{Address: "lead@machine", ReplyID: "named", LastExchange: now}}},
			Lookup: lookupOf(sessions, nil)})
		set, err := renderSessionRegions(v, cache)
		if err != nil {
			t.Fatal(err)
		}
		return string(set[regionEntries].HTML)
	}
	sessions := labelledPeers(now)
	html := render(sessions)
	for _, want := range []string{
		`<a class="mpeer" href="/s/named" title="id:named">&lt;b&gt;메인 &amp; &#34;x&#34;&lt;/b&gt;</a>`,
		`<a class="mpeer" href="/s/plain">id:plain</a>`,
		`<a class="mpeer" href="/s/named">lead@machine</a>`,
		`<span class="mpeer">id:gone</span>`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("mail rows lack %s:\n%s", want, html)
		}
	}
	if strings.Contains(html, "<b>메인") {
		t.Errorf("a label rendered unescaped:\n%s", html)
	}

	renamed := sessions["named"]
	renamed.Label = "빌드 봇"
	sessions["named"] = renamed
	if html := render(sessions); !strings.Contains(html, `title="id:named">빌드 봇</a>`) {
		t.Errorf("a rename did not re-render the cached row:\n%s", html)
	}
}

// TestPeerRowsShowPeerLabels pins the agents panel's peer rows: a served
// peer known by its id: address shows its label, HTML-escaped, with the
// address and folder in the tooltip; an unlabelled peer shows its address
// with the folder alone in the tooltip; a peer reached by a named address
// keeps the name.
func TestPeerRowsShowPeerLabels(t *testing.T) {
	now := testNow
	sessions := labelledPeers(now)
	byName := liveSession("byname", "/s", now)
	byName.Label = "unused"
	sessions["byname"] = byName
	v := buildSessionView(pageInputs{Session: liveSession("self", "/p", now), Snapshot: liveSnap(now, wslive.Lead{}), Now: now,
		Page: PageContent{Contacts: []Contact{
			{Address: "id:named", ReplyID: "named", LastExchange: now},
			{Address: "id:plain", ReplyID: "plain", LastExchange: now.Add(-time.Minute)},
			{Address: "lead@machine", ReplyID: "byname", LastExchange: now.Add(-2 * time.Minute)},
		}},
		Lookup: lookupOf(sessions, nil)})
	html := renderNamed(t, "peers", v.Tree.Peers)
	for _, want := range []string{
		`<a class="pname" href="/s/named" title="id:named` + "\n" + `/q"><span class="pfolder">q/</span>&lt;b&gt;메인 &amp; &#34;x&#34;&lt;/b&gt;</a>`,
		`<a class="pname" href="/s/plain" title="/r"><span class="pfolder">r/</span>id:plain</a>`,
		`<a class="pname" href="/s/byname" title="/s"><span class="pfolder">s/</span>lead@machine</a>`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("peer rows lack %s:\n%s", want, html)
		}
	}
	if strings.Contains(html, "unused") {
		t.Errorf("a named address gave way to its owner's label:\n%s", html)
	}
}

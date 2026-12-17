package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

type boardSearchRouteFake struct {
	*pageFake
	calls       int
	mode, query string
	ctx         context.Context
	raw         []byte
	err         error
}

func (s *boardSearchRouteFake) ReadBoardSearch(ctx context.Context, reg Registration, mode, q string) ([]byte, error) {
	s.calls++
	s.mode, s.query, s.ctx = mode, q, ctx
	return s.raw, s.err
}

func TestBoardSearchRoutesAndAgentSessions(t *testing.T) {
	// Use the real indexed session routing wrapper, without starting a listener.
	dir := t.TempDir()
	now := time.Now()
	register(t, dir, "boardsession", t.TempDir(), now)
	src := &boardSearchRouteFake{pageFake: newPageFake(), raw: []byte(`{"revision":7,"complete":true,"results":[]}`)}
	index, _ := newTestIndex(t, dir, src, &now)
	index.Refresh()
	d := &Daemon{source: agentSessions{inner: src}, index: index}
	request := func(method, path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		d.handleSessionRoutes(w, httptest.NewRequest(method, path, nil))
		return w
	}
	for _, mode := range []string{"quick", "board", "jump"} {
		q := "검색 😀"
		w := request("GET", "/s/boardsession/board/search?mode="+mode+"&q="+url.QueryEscape(q))
		if w.Code != 200 || src.mode != mode || src.query != q || w.Body.String() != string(src.raw) {
			t.Fatalf("%s: %d %s", mode, w.Code, w.Body.String())
		}
		if w.Header().Get("Content-Type") != "application/json; charset=utf-8" || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("ETag") != "" {
			t.Fatal(w.Header())
		}
	}
	before := src.calls
	for _, q := range []string{"", "mode=no", "mode=quick&mode=board", "mode=quick&q=a&q=b", "mode=quick&limit=", "mode="} {
		if w := request("GET", "/s/boardsession/board/search?"+q); w.Code != 400 {
			t.Fatalf("%q: %d", q, w.Code)
		}
	}
	if src.calls != before {
		t.Fatal("invalid query reached source")
	}
	if w := request("POST", "/s/boardsession/board/search?mode=quick"); w.Code != 405 || w.Header().Get("Allow") != "GET" {
		t.Fatal(w.Code, w.Header())
	}
	for _, id := range []string{"missing", "bad!"} {
		if w := request("GET", "/s/"+id+"/board/search?mode=quick"); w.Code != 404 {
			t.Fatal(id, w.Code)
		}
	}
	src.err = os.ErrNotExist
	if w := request("GET", "/s/boardsession/board/search?mode=quick"); w.Code != 404 {
		t.Fatal(w.Code)
	}
	src.err = errors.New("private failure")
	if w := request("GET", "/s/boardsession/board/search?mode=quick"); w.Code != 500 || strings.Contains(w.Body.String(), "private") {
		t.Fatal(w.Code, w.Body.String())
	}
	src.err = nil
	// The wrapper preserves the optional interface for lead sessions and returns
	// the canonical empty envelope for agent conversations without delegation.
	wrapper := agentSessions{inner: src}
	before = src.calls
	raw, err := wrapper.ReadBoardSearch(context.Background(), Registration{Agent: true}, "board", "")
	if err != nil || string(raw) != string(emptyBoardSearch) || src.calls != before {
		t.Fatalf("agent delegation: %s %v", raw, err)
	}
	d.source = agentSessions{inner: newPageFake()}
	w := request("GET", "/s/boardsession/board/search?mode=board")
	var out struct {
		Revision int
		Complete bool
		Results  []any
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || !out.Complete || out.Revision != 0 || len(out.Results) != 0 || out.Results == nil {
		t.Fatalf("no board: %s %v", w.Body.String(), err)
	}
}

type boardSearchCancelWriter struct {
	*httptest.ResponseRecorder
	cancel context.CancelFunc
	writes int
}

func (w *boardSearchCancelWriter) Write(p []byte) (int, error) {
	w.writes++
	n, e := w.ResponseRecorder.Write(p)
	w.cancel()
	return n, e
}

func TestBoardSearchRouteCancellation(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	register(t, dir, "boardsession", t.TempDir(), now)
	src := &boardSearchRouteFake{pageFake: newPageFake(), raw: []byte(strings.Repeat("x", 100000))}
	index, _ := newTestIndex(t, dir, src, &now)
	index.Refresh()
	d := &Daemon{source: agentSessions{inner: src}, index: index}
	ctx, cancel := context.WithCancel(context.Background())
	r := httptest.NewRequest("GET", "/s/boardsession/board/search?mode=quick&q=x", nil).WithContext(ctx)
	w := &boardSearchCancelWriter{ResponseRecorder: httptest.NewRecorder(), cancel: cancel}
	d.handleSessionRoutes(w, r)
	if src.ctx != ctx || w.writes != 1 || w.Body.Len() != 32<<10 {
		t.Fatalf("cancellation propagation/writes=%d bytes=%d", w.writes, w.Body.Len())
	}
	recorder := httptest.NewRecorder()
	before := src.calls
	d.handleSessionRoutes(recorder, r)
	if src.calls != before || recorder.Body.Len() != 0 {
		t.Fatal("pre-canceled request reached source")
	}
	for _, err := range []error{context.Canceled, context.DeadlineExceeded} {
		src.err = err
		recorder = httptest.NewRecorder()
		d.handleSessionRoutes(recorder, httptest.NewRequest("GET", "/s/boardsession/board/search?mode=board", nil))
		if recorder.Body.Len() != 0 {
			t.Fatal("canceled source delivered body")
		}
	}
}

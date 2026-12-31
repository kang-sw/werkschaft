//go:build browser

package wsdashboard

import (
	"encoding/json"
	"fmt"
	"image/color"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// TestImageRelaySwitchBrowser keeps real image response bodies outstanding
// while the user switches through a rendered Rail row. No latency SLA is used.
func TestImageRelaySwitchBrowser(t *testing.T) {
	runPageBrowser(t, "testdata/image-relay-switch.browser.cjs", func(f *pageFixture) {
		addLivePeer(t, f)
		for _, rid := range []string{"livesession", "livepeer", "boardsession"} {
			names := []string{"shared", "one", "two", "three", "four", "five"}
			topic := wswhiteboard.TopicDoc{Name: "Relay", Changed: 20}
			if rid == "boardsession" {
				// A fresh frame with one real outstanding ID retries on host size.
				names = []string{"retry"}
			} else {
				topic.Entries = []wswhiteboard.Entry{{ID: "e1", Kind: wswhiteboard.EntryPanel,
					PanelID: "p1", Recap: "Duplicate image", Text: fmt.Sprintf("<img src=%q alt=\"shared\" width=\"80\">", rid+"-shared.png")}}
			}
			var body strings.Builder
			for _, name := range names {
				path := filepath.Join(f.project, rid+"-"+name+".png")
				writeTestPNG(t, path, color.RGBA{R: 40, G: 120, B: 200, A: 255})
				fmt.Fprintf(&body, "<img src=%q alt=%q width=\"80\"> ", filepath.Base(path), name)
			}
			topic.Body = body.String()
			state := &wswhiteboard.State{Seq: 20, Topics: []wswhiteboard.TopicDoc{topic}}
			view := wswhiteboard.BuildView(state, wswhiteboard.ViewInput{
				Layout: wswhiteboard.LayoutFull, ReplyID: rid,
				FileText:    func(p string) string { return p },
				ImageSrc:    func(p string) string { return ImageSrc(f.project, rid, p) },
				DocImageSrc: func(string) string { return "" },
				FileActions: FileActions(f.project, rid), OutsideImage: OutsideImage(f.project, rid),
			})
			regions, err := wswhiteboard.RenderRegions(view)
			if err != nil {
				t.Fatal(err)
			}
			f.src.setPage(rid, PageContent{HasBoard: true, Seq: state.Seq, Board: regions})
		}
		f.d.Index().Refresh()

		target, err := url.Parse(f.base)
		if err != nil {
			t.Fatal(err)
		}
		proxy := httputil.NewSingleHostReverseProxy(target)
		type counts struct {
			Starts    map[string]int
			Held      map[string]int
			Max       map[string]int
			Cancelled map[string]int
			Released  map[string]bool
			Paths     map[string]int
		}
		mu := sync.Mutex{}
		stats := counts{Starts: map[string]int{}, Held: map[string]int{}, Max: map[string]int{},
			Cancelled: map[string]int{}, Released: map[string]bool{}, Paths: map[string]int{}}
		gates := map[string]chan struct{}{"outgoing": make(chan struct{}), "incoming": make(chan struct{}), "retry": make(chan struct{})}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/__relay/state" {
				mu.Lock()
				defer mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(stats)
				return
			}
			if r.URL.Path == "/__relay/release" && r.Method == http.MethodPost {
				group := r.URL.Query().Get("group")
				mu.Lock()
				defer mu.Unlock()
				if gate, ok := gates[group]; ok && !stats.Released[group] {
					stats.Released[group] = true
					close(gate)
				}
				w.WriteHeader(http.StatusNoContent)
				return
			}
			if !strings.HasSuffix(r.URL.Path, "/image") {
				proxy.ServeHTTP(w, r)
				return
			}
			group := map[string]string{
				"/s/livesession/image":  "outgoing",
				"/s/livepeer/image":     "incoming",
				"/s/boardsession/image": "retry",
			}[r.URL.Path]
			if group == "" {
				http.NotFound(w, r)
				return
			}
			path := r.URL.Query().Get("path")
			mu.Lock()
			stats.Paths[path]++
			attempt := stats.Paths[path]
			stats.Starts[group]++
			mu.Unlock()

			// Keep the browser's fixture cookie and fetch metadata. RoundTrip
			// makes one request to this fixture and never follows a redirect.
			req := r.Clone(r.Context())
			req.URL.Scheme, req.URL.Host = target.Scheme, target.Host
			req.RequestURI = ""
			resp, err := http.DefaultTransport.RoundTrip(req)
			if err != nil {
				t.Errorf("image %s upstream: %v", path, err)
				http.Error(w, "image upstream", http.StatusBadGateway)
				return
			}
			defer resp.Body.Close()
			var prefix [8]byte
			mime := resp.Header.Get("Content-Type")
			if resp.StatusCode != http.StatusOK || mime != "image/png" || resp.ContentLength <= int64(len(prefix)) {
				t.Errorf("image %s: status=%d type=%q length=%d", path, resp.StatusCode, mime, resp.ContentLength)
				http.Error(w, "invalid image response", http.StatusBadGateway)
				return
			}
			if _, err := io.ReadFull(resp.Body, prefix[:]); err != nil || string(prefix[:]) != "\x89PNG\r\n\x1a\n" {
				t.Errorf("image %s: bad PNG signature (read error %v)", path, err)
				http.Error(w, "invalid PNG", http.StatusBadGateway)
				return
			}
			for key, values := range resp.Header {
				w.Header()[key] = values
			}
			// The visibility retry must reach the fixture even for versioned URLs.
			w.Header().Set("Cache-Control", "no-store")
			if _, err := w.Write(prefix[:]); err != nil {
				t.Errorf("image %s prefix: %v", path, err)
				return
			}
			if err := http.NewResponseController(w).Flush(); err != nil {
				t.Errorf("image %s flush: %v", path, err)
				return
			}
			if group != "retry" || attempt > 1 {
				mu.Lock()
				stats.Held[group]++
				stats.Max[group] = max(stats.Max[group], stats.Held[group])
				mu.Unlock()
				cancelled := false
				select {
				case <-gates[group]:
				case <-r.Context().Done():
					cancelled = true
				}
				mu.Lock()
				stats.Held[group]--
				if cancelled {
					stats.Cancelled[group]++
				}
				mu.Unlock()
				if cancelled {
					return
				}
			}
			if _, err := io.Copy(w, resp.Body); err != nil {
				t.Errorf("image %s body: %v", path, err)
			}
		}))
		t.Cleanup(server.Close)
		t.Cleanup(func() {
			mu.Lock()
			defer mu.Unlock()
			for group, gate := range gates {
				if !stats.Released[group] {
					stats.Released[group] = true
					close(gate)
				}
			}
		})
		f.base = server.URL
	})
}

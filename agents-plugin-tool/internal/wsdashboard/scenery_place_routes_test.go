package wsdashboard

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The bodies are written out, as the page sends them. S stands for the search.
const (
	placeTestViewJSON    = `{"eye":{"lat":37.2,"lon":128.5},"altitude":60,"bearing":90,"pitch":0,"halfAngle":44,"near":4000,"far":30000,"nearRound":1300,"farRound":6000}`
	placeTestOpenJSON    = `{"op":"open"}`
	placeTestLookJSON    = `{"op":"look","search":"S","look":{"generation":1,"point":{"lat":37.2,"lon":128.5}},"keep":[]}`
	placeTestSketchJSON  = `{"op":"batch","search":"S","generation":1,"tiles":[{"service":"map","z":12,"x":1,"y":0},{"service":"height","z":11,"x":1,"y":0}]}`
	placeTestMoreJSON    = `{"op":"batch","search":"S","generation":1,"tiles":[{"service":"map","z":12,"x":3,"y":0},{"service":"height","z":11,"x":2,"y":0},{"service":"map","z":12,"x":2,"y":0}]}`
	placeTestDoneJSON    = `{"op":"batch","search":"S","generation":1,"sketchDone":true}`
	placeTestSettleJSON  = `{"op":"settle","search":"S","generation":1}`
	placeTestConfirmJSON = `{"op":"confirm","search":"S","generation":1,"view":` + placeTestViewJSON + `,"settlement":"present","version":1}`
	placeTestAbortJSON   = `{"op":"abort","search":"S"}`
	placeTestCloseJSON   = `{"op":"close","search":"S"}`
)

// placeTestHTTP sends requests through the whole handler of a daemon in LAN
// mode, whose searches have a fake clock and fake services.
type placeTestHTTP struct {
	*placeTestSearches
	d      *Daemon
	cookie *http.Cookie
}

func newPlaceTestHTTP(t *testing.T, change func(*placeLimits)) *placeTestHTTP {
	t.Helper()
	m, d := newPlaceTestSearches(t, change), authFixture(t)
	d.sceneryPlaces, d.lan = m.placeManager, true
	return &placeTestHTTP{m, d, authCookie(t, d)}
}

// serve holds what every reply of the routes has in common.
func (h *placeTestHTTP) serve(r *http.Request, status int) *httptest.ResponseRecorder {
	h.t.Helper()
	w := authServe(h.d, r)
	if w.Code != status {
		h.t.Fatalf("%s %s gave %d %s, want %d", r.Method, r.URL, w.Code, w.Body, status)
	}
	if w.Header().Get("Cache-Control") != "private, no-store" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		h.t.Errorf("%s %s has the headers %v", r.Method, r.URL, w.Header())
	}
	if r.Method == http.MethodHead {
		if w.Body.Len() != 0 {
			h.t.Errorf("HEAD %s has a body", r.URL)
		}
		return w
	}
	if w.Header().Get("Content-Length") != strconv.Itoa(w.Body.Len()) {
		h.t.Errorf("%s %s announces %s of %d bytes", r.Method, r.URL, w.Header().Get("Content-Length"), w.Body.Len())
	}
	if status >= 400 {
		sceneryTestJSONError(h.t, w, status)
	}
	return w
}

func (h *placeTestHTTP) request(method, target, body string) *http.Request {
	r := authRequest(method, target, body)
	r.AddCookie(h.cookie)
	if method == http.MethodPost {
		r.Header.Set("Origin", companionTestOrigin)
	}
	return r
}

func (h *placeTestHTTP) post(search, body string, status int) *httptest.ResponseRecorder {
	h.t.Helper()
	return h.serve(h.request(http.MethodPost, sceneryPlaceRoute, strings.ReplaceAll(body, `"S"`, strconv.Quote(search))), status)
}

func (h *placeTestHTTP) get(target string, status int) string {
	h.t.Helper()
	body := h.serve(h.request(http.MethodGet, target, ""), status)
	head := h.serve(h.request(http.MethodHead, target, ""), status)
	if body.Header().Get("Content-Length") != head.Header().Get("Content-Length") || body.Header().Get("Content-Type") != head.Header().Get("Content-Type") {
		h.t.Errorf("GET %s has %v and HEAD %v", target, body.Header(), head.Header())
	}
	return body.Body.String()
}

func (h *placeTestHTTP) openSearch() string {
	h.t.Helper()
	var reply map[string]string
	body := h.post("", placeTestOpenJSON, 200).Body.Bytes()
	if json.Unmarshal(body, &reply) != nil || len(reply) != 1 || !placeSearchForm.MatchString(reply["search"]) {
		h.t.Fatalf("open gave %s", body)
	}
	return reply["search"]
}

// done posts operations that answer with an empty object.
func (h *placeTestHTTP) done(search string, bodies ...string) {
	h.t.Helper()
	for _, body := range bodies {
		if got := h.post(search, body, 200).Body.String(); got != "{}" {
			h.t.Fatalf("%s gave %s", body, got)
		}
	}
}

// publish leads a search to a saved place.
func (h *placeTestHTTP) publish(search string) placeEntry {
	h.t.Helper()
	h.done(search, placeTestLookJSON)
	h.post(search, placeTestSketchJSON, 200)
	h.done(search, placeTestDoneJSON, placeTestSettleJSON)
	var reply map[string]placeEntry
	body := h.post(search, placeTestConfirmJSON, 200).Body.Bytes()
	if json.Unmarshal(body, &reply) != nil || len(reply) != 1 || reply["entry"].ID == "" {
		h.t.Fatalf("confirm gave %s", body)
	}
	return reply["entry"]
}

// placeTestFrame splits a frame into its header and one body per record.
func placeTestFrame(t *testing.T, frame []byte) (header placeHeader, bodies []string) {
	t.Helper()
	start := placePrefixBytes + int(binary.LittleEndian.Uint32(frame))
	if err := json.Unmarshal(frame[placePrefixBytes:start], &header); err != nil {
		t.Fatal(err)
	}
	rest := frame[start:]
	for _, record := range header.Records {
		body := rest[:record.Length]
		if !record.Missing && record.SHA256 != placeTestSum(body) {
			t.Errorf("%v has another checksum", record.Tile)
		}
		bodies, rest = append(bodies, string(body)), rest[record.Length:]
	}
	if len(rest) != 0 {
		t.Errorf("%d bytes follow the last record", len(rest))
	}
	return header, bodies
}

func TestSceneryPlaceHTTPPublishes(t *testing.T) {
	h := newPlaceTestHTTP(t, nil)
	if got := h.get(sceneryPlaceRoute, 200); got != `{"entries":[]}` {
		t.Errorf("the empty catalog is %s", got)
	}
	near, ground := placeTestMaps(0, 4), placeTestHeights(0, 3)
	h.net.missing[placeTestKey(ground[2])] = true
	search := h.openSearch()
	h.done(search, placeTestLookJSON)
	if h.net.total() != 0 {
		t.Error("a look alone caused a request")
	}

	batch := func(body string, tiles ...placeTile) {
		t.Helper()
		w := h.post(search, body, 200)
		header, bodies := placeTestFrame(t, w.Body.Bytes())
		if w.Header().Get("Content-Type") != "application/octet-stream" || header.Version != 1 || header.Look != nil || header.Entry != nil || len(bodies) != len(tiles) {
			t.Fatalf("the batch gave %v %+v", w.Header(), header)
		}
		for i, tile := range tiles {
			want := string(placeTestBytes(tile, 100))
			if tile == ground[2] {
				want = ""
			}
			if header.Records[i].Tile != tile || header.Records[i].Missing != (want == "") || bodies[i] != want {
				t.Errorf("record %d is %+v with %d bytes", i, header.Records[i], len(bodies[i]))
			}
		}
	}
	batch(placeTestSketchJSON, near[1], ground[1])
	h.post(search, placeTestSettleJSON, 409)
	h.done(search, placeTestDoneJSON)
	h.post(search, placeTestMoreJSON, 409)
	h.done(search, placeTestSettleJSON)
	batch(placeTestMoreJSON, near[3], ground[2], near[2])

	var confirmed struct{ Entry placeEntry }
	if err := json.Unmarshal(h.post(search, placeTestConfirmJSON, 200).Body.Bytes(), &confirmed); err != nil {
		t.Fatal(err)
	}
	entry := confirmed.Entry
	if entry.ID != placeID(placePoint{Lat: 37.2, Lon: 128.5}) || entry.Settlement != "present" || entry.Completed != h.clock.Now().Format(placeTimeLayout) {
		t.Errorf("confirmed %+v", entry)
	}
	h.done(search, placeTestCloseJSON)
	h.post(search, placeTestLookJSON, 410)

	target := sceneryPlaceRoute + "/" + entry.ID
	catalog, frame := h.get(sceneryPlaceRoute, 200), h.get(target, 200)
	var listed struct{ Entries []placeEntry }
	if err := json.Unmarshal([]byte(catalog), &listed); err != nil || !slices.Equal(listed.Entries, []placeEntry{entry}) {
		t.Errorf("the catalog is %s", catalog)
	}
	header, _ := placeTestFrame(t, []byte(frame))
	if *header.Entry != entry || header.Look.Generation != 1 || len(header.Records) != 5 || len(header.Credits) != 2 {
		t.Errorf("the saved header is %+v", header)
	}

	// A restart keeps the place. Another device may read it, but only with the
	// token of the LAN, and reading never causes a request.
	calls := h.net.total()
	h.closeAndReopen()
	if h.get(sceneryPlaceRoute, 200) != catalog || h.get(target, 200) != frame {
		t.Error("the place changed with the restart")
	}
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		for path, want := range map[string]string{sceneryPlaceRoute: catalog, target: frame} {
			w := h.serve(h.lan(method, path, ""), 200)
			if w.Header().Get("Content-Length") != strconv.Itoa(len(want)) || method == http.MethodGet && w.Body.String() != want {
				t.Errorf("%s %s differs on another device", method, path)
			}
		}
	}
	if h.net.total() != calls {
		t.Error("reading a saved place caused a request")
	}
}

// closeAndReopen replaces the manager as a restart of the daemon does.
func (h *placeTestHTTP) closeAndReopen() {
	h.t.Helper()
	h.d.closeSceneryPlaces()
	h.files.placeDisk = nil // closed by the manager
	h.files.restart(h.t, h.limits)
	next := newPlaceManager(h.files.placeDisk, h.net.fetch, h.limits)
	next.clock = h.clock
	h.t.Cleanup(next.shutdown)
	h.placeManager = next
	h.d = &Daemon{dir: h.d.dir, log: h.d.log, endpoint: h.d.endpoint, lan: true, sceneryPlaces: next}
}

// lan is a request of another device that has the token.
func (h *placeTestHTTP) lan(method, target, body string) *http.Request {
	h.t.Helper()
	token, err := h.d.lanToken()
	if err != nil {
		h.t.Fatal(err)
	}
	r := authRequest(method, target, body)
	r.Host, r.RemoteAddr = "192.0.2.1:43210", "192.0.2.2:1234"
	r.AddCookie(&http.Cookie{Name: lanTokenCookie, Value: token})
	r.Header.Set("Origin", "http://"+r.Host)
	return r
}

// untouched holds that refused requests had no effect.
func (h *placeTestHTTP) untouched() {
	h.t.Helper()
	h.mu.Lock()
	open := len(h.searches)
	h.mu.Unlock()
	if files := h.files.files(h.t); open != 0 || h.net.total() != 0 || len(files) != 0 {
		h.t.Errorf("%d searches, %d requests and %d files after refused requests", open, h.net.total(), len(files))
	}
}

var placeTestField = regexp.MustCompile(`"([a-zA-Z]+)":`)

// placeTestVariants changes one field of a body at a time, at any depth.
func placeTestVariants(t *testing.T, body string) map[string]string {
	t.Helper()
	variants := map[string]string{}
	for _, at := range placeTestField.FindAllStringSubmatchIndex(body, -1) {
		before, name, after := body[:at[0]], body[at[2]:at[3]], body[at[1]:]
		var value json.RawMessage
		if err := json.NewDecoder(strings.NewReader(after)).Decode(&value); err != nil {
			t.Fatal(err)
		}
		field, rest := body[at[0]:at[1]]+string(value), after[len(value):]
		label := fmt.Sprintf("%s at %d ", name, at[0])
		variants[label+"null"] = before + body[at[0]:at[1]] + "null" + rest
		variants[label+"repeated"] = before + field + "," + body[at[0]:]
		variants[label+"in another case"] = before + `"` + strings.ToUpper(name) + `":` + after
		variants[label+"after an unknown field"] = before + `"url":"https://example.com/",` + body[at[0]:]
		if rest[0] == ',' {
			variants[label+"missing"] = before + rest[1:]
		} else {
			variants[label+"missing"] = strings.TrimSuffix(before, ",") + rest
		}
	}
	return variants
}

func TestSceneryPlaceHTTPForms(t *testing.T) {
	h := newPlaceTestHTTP(t, nil)
	withView := strings.Replace(placeTestLookJSON, `}},`, `},"view":`+placeTestViewJSON+`},`, 1)
	for _, body := range []string{
		placeTestLookJSON, withView, placeTestSketchJSON, placeTestDoneJSON, placeTestSettleJSON, placeTestConfirmJSON, placeTestAbortJSON, placeTestCloseJSON,
	} {
		h.post(placeTestSearch, body, 410) // well formed, but there is no such search
		for name, variant := range placeTestVariants(t, body) {
			w := authServe(h.d, h.request(http.MethodPost, sceneryPlaceRoute, strings.ReplaceAll(variant, `"S"`, strconv.Quote(placeTestSearch))))
			if body == withView && strings.HasPrefix(name, "view at") && strings.HasSuffix(name, "missing") {
				if w.Code != 410 {
					t.Errorf("a look without a view gave %d", w.Code)
				}
			} else if w.Code != 400 {
				t.Errorf("%s gave %d for %s", name, w.Code, variant)
			}
		}
	}
	for name, variant := range placeTestVariants(t, placeTestOpenJSON) {
		if w := authServe(h.d, h.request(http.MethodPost, sceneryPlaceRoute, variant)); w.Code != 400 {
			t.Errorf("open with %s gave %d", name, w.Code)
		}
	}

	replace := func(body, old, new string) string {
		t.Helper()
		if !strings.Contains(body, old) {
			t.Fatalf("%s does not contain %s", body, old)
		}
		return strings.Replace(body, old, new, 1)
	}
	tile := `{"service":"map","z":12,"x":1,"y":0}`
	var many []string
	for x := range 12 {
		many = append(many, fmt.Sprintf(`{"service":"map","z":12,"x":%d,"y":0}`, x))
	}
	for name, body := range map[string]string{
		"nothing":                 ``,
		"null":                    `null`,
		"a list":                  `[` + placeTestOpenJSON + `]`,
		"a cut body":              `{"op":"open"`,
		"a trailing comma":        `{"op":"open",}`,
		"a second value":          placeTestOpenJSON + placeTestOpenJSON,
		"a trailing word":         placeTestOpenJSON + ` x`,
		"an unknown operation":    `{"op":"fetch"}`,
		"open with a search":      replace(placeTestAbortJSON, "abort", "open"),
		"invalid UTF-8":           "{\"op\":\"open\",\"\xff\":1}",
		"a short search":          replace(placeTestAbortJSON, `"S"`, `"0123"`),
		"a search in capitals":    replace(placeTestAbortJSON, `"S"`, strconv.Quote(strings.ToUpper(placeTestSearch))),
		"a fraction":              replace(placeTestSettleJSON, `:1`, `:1.5`),
		"an exponent":             replace(placeTestSettleJSON, `:1`, `:1e3`),
		"a number in quotes":      replace(placeTestSettleJSON, `:1`, `:"1"`),
		"generation 0":            replace(placeTestSettleJSON, `:1`, `:0`),
		"an unsafe generation":    replace(placeTestSettleJSON, `:1`, `:9007199254740992`),
		"a huge generation":       replace(placeTestSettleJSON, `:1`, `:99999999999999999999`),
		"a huge altitude":         replace(placeTestConfirmJSON, `:60`, `:1e999`),
		"a point beyond the pole": replace(placeTestLookJSON, `37.2`, `90.1`),
		"version 2":               replace(placeTestConfirmJSON, `"version":1`, `"version":2`),
		"another settlement":      replace(placeTestConfirmJSON, `present`, `absent`),
		"sketchDone false":        replace(placeTestDoneJSON, `true`, `false`),
		"tiles and sketchDone":    replace(placeTestDoneJSON, `"sketchDone"`, `"tiles":[],"sketchDone"`),
		"no tiles":                replace(placeTestDoneJSON, `"sketchDone":true`, `"tiles":[]`),
		"tiles that are no list":  replace(placeTestDoneJSON, `"sketchDone":true`, `"tiles":`+tile),
		"the same tile twice":     replace(placeTestDoneJSON, `"sketchDone":true`, `"tiles":[`+tile+`,`+tile+`]`),
		"five tiles":              replace(placeTestDoneJSON, `"sketchDone":true`, `"tiles":[`+strings.Join(many[:5], ",")+`]`),
		"an address as service":   replace(placeTestSketchJSON, `"map"`, `"https://example.com/"`),
		"a tile off the map":      replace(placeTestSketchJSON, `"x":1`, `"x":4096`),
		"twelve kept tiles":       replace(placeTestLookJSON, `[]`, `[`+strings.Join(many, ",")+`]`),
	} {
		if w := h.post(placeTestSearch, body, 400); w.Body.String() != `{"error":"the request has an invalid value"}` {
			t.Errorf("%s gave %s", name, w.Body)
		}
	}
	h.post(placeTestSearch, replace(placeTestLookJSON, `[]`, `[`+strings.Join(many[:11], ",")+`]`), 410)

	large := placeTestOpenJSON + strings.Repeat(" ", h.limits.BodyBytes)
	h.post("", large, 413)
	for _, query := range []string{"?", "?rev=1", "?url=https://example.com/"} {
		h.serve(h.request(http.MethodPost, sceneryPlaceRoute+query, placeTestOpenJSON), 400)
		h.get(sceneryPlaceRoute+query, 400)
		h.get(sceneryPlaceRoute+"/"+placeTestSearch+query, 400)
	}
	h.untouched()
	h.done(h.openSearchPadded(large[:h.limits.BodyBytes]), placeTestAbortJSON)
}

// openSearchPadded opens a search with a body of the largest size.
func (h *placeTestHTTP) openSearchPadded(body string) string {
	h.t.Helper()
	var reply placeReply
	if err := json.Unmarshal(h.post("", body, 200).Body.Bytes(), &reply); err != nil {
		h.t.Fatal(err)
	}
	return reply.Search
}

func TestSceneryPlaceHTTPAccess(t *testing.T) {
	h := newPlaceTestHTTP(t, nil)
	frame := sceneryPlaceRoute + "/" + placeTestSearch

	// The guard in front of all routes answers without a login.
	for _, target := range []string{sceneryPlaceRoute, frame} {
		if w := companionTestRequest(h.d, nil, http.MethodGet, target, ""); w.Code != 401 {
			t.Errorf("GET %s without a login gave %d", target, w.Code)
		}
	}
	stranger := authRequest(http.MethodPost, sceneryPlaceRoute, placeTestOpenJSON)
	stranger.Header.Set("Origin", companionTestOrigin)
	if w := authServe(h.d, stranger); w.Code != 401 {
		t.Errorf("open without a login gave %d", w.Code)
	}
	unknown := h.lan(http.MethodGet, sceneryPlaceRoute, "")
	unknown.Header.Del("Cookie")
	if w := authServe(h.d, unknown); w.Code == 200 {
		t.Error("another device read the catalog without the token")
	}

	// A search is only for a page of this daemon on this machine.
	for _, origin := range []string{"", "null", "http://evil.test", "http://127.0.0.1:1"} {
		r := h.request(http.MethodPost, sceneryPlaceRoute, placeTestOpenJSON)
		r.Header.Del("Origin")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		h.serve(r, 403)
	}
	h.serve(h.lan(http.MethodPost, sceneryPlaceRoute, placeTestOpenJSON), 404)

	for target, allow := range map[string]string{sceneryPlaceRoute: "GET, HEAD, POST", frame: "GET, HEAD"} {
		for _, method := range []string{http.MethodPut, http.MethodDelete, http.MethodPost} {
			if method == http.MethodPost && target == sceneryPlaceRoute {
				continue
			}
			if w := h.serve(h.request(method, target, placeTestOpenJSON), 405); w.Header().Get("Allow") != allow {
				t.Errorf("%s %s allows %q", method, target, w.Header().Get("Allow"))
			}
		}
	}
	for _, id := range []string{placeTestSearch, "x", "%2e%2e%2fendpoint.json", placeTestSearch + ".v1.place"} {
		if got := h.get(sceneryPlaceRoute+"/"+id, 404); got != `{"error":"there is no such place"}` {
			t.Errorf("%s gave %s", id, got)
		}
	}
	h.untouched()

	// A daemon whose cache could not be opened looks like one without places.
	h.d.sceneryPlaces = nil
	h.get(sceneryPlaceRoute, 404)
	h.get(frame, 404)
	h.post("", placeTestOpenJSON, 404)
	h.untouched()
}

func TestSceneryPlaceHTTPSlots(t *testing.T) {
	h := newPlaceTestHTTP(t, nil)
	first, second := h.openSearch(), h.openSearch()
	if first == second {
		t.Error("two searches have the same handle")
	}
	h.post("", placeTestOpenJSON, 429)
	h.done(first, placeTestAbortJSON)
	third := h.openSearch()
	h.post(first, placeTestLookJSON, 410)

	// Moves keep the search, and an older look is refused.
	h.done(third, strings.Replace(placeTestLookJSON, `"generation":1`, `"generation":7`, 1))
	h.post(third, placeTestLookJSON, 409)
	h.post(third, placeTestSketchJSON, 409)

	h.clock.Advance(time.Duration(h.limits.IdleSeconds) * time.Second)
	h.post(second, placeTestLookJSON, 410)
	h.post(third, placeTestCloseJSON, 410)
	h.until("both slots to be free", func() bool { return len(h.searches) == 0 })
	h.untouched()
}

func TestSceneryPlaceHTTPBudgets(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*placeLimits)
		code   int
		calls  int
	}{
		{"requests of the search", func(l *placeLimits) { l.Requests = 2 }, 429, 0},
		{"requests of the sketch", func(l *placeLimits) { l.SketchRequests = 2 }, 429, 0},
		{"bytes of the search", func(l *placeLimits) { l.WireBytes = 150 }, 429, 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := newPlaceTestHTTP(t, test.change)
			search := h.openSearch()
			h.done(search, placeTestLookJSON)
			h.post(search, placeTestSketchJSON, test.code)
			if calls := h.net.total(); calls != test.calls {
				t.Errorf("%d requests were sent, want %d", calls, test.calls)
			}
			h.quiet()
			if h.net.wire > h.limits.WireBytes {
				t.Errorf("the services sent %d bytes", h.net.wire)
			}
		})
	}
}

// startPost sends a request that waits for a service.
func (h *placeTestHTTP) startPost(ctx context.Context, search, body string) <-chan *httptest.ResponseRecorder {
	result := make(chan *httptest.ResponseRecorder, 1)
	r := h.request(http.MethodPost, sceneryPlaceRoute, strings.ReplaceAll(body, `"S"`, strconv.Quote(search))).WithContext(ctx)
	go func() { result <- authServe(h.d, r) }()
	return result
}

func TestSceneryPlaceHTTPWaiting(t *testing.T) {
	for _, test := range []struct {
		name string
		end  func(h *placeTestHTTP, search string, leave context.CancelFunc)
		code int
	}{
		{"the page leaves", func(_ *placeTestHTTP, _ string, leave context.CancelFunc) { leave() }, 408},
		{"the search is aborted", func(h *placeTestHTTP, search string, _ context.CancelFunc) { h.done(search, placeTestAbortJSON) }, 410},
		{"the page moves", func(h *placeTestHTTP, search string, _ context.CancelFunc) {
			h.done(search, strings.Replace(placeTestLookJSON, `"generation":1`, `"generation":2`, 1))
		}, 409},
		{"the look runs out of time", func(h *placeTestHTTP, _ string, _ context.CancelFunc) {
			h.clock.Advance(time.Duration(h.limits.LookSeconds) * time.Second)
		}, 504},
		{"the daemon stops", func(h *placeTestHTTP, _ string, _ context.CancelFunc) { h.d.closeSceneryPlaces() }, 503},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := newPlaceTestHTTP(t, nil)
			search := h.openSearch()
			h.done(search, placeTestLookJSON)
			hold := h.net.hold(placeTestKey(placeTestHeights(1, 1)[0]))
			ctx, leave := context.WithCancel(context.Background())
			defer leave()
			result := h.startPost(ctx, search, placeTestSketchJSON)
			wstestutil.WaitSignal(t, "the request to the service", hold.arrived)

			// The daemon goes on meanwhile.
			if w := companionTestRequest(h.d, h.cookie, http.MethodGet, "/health", ""); w.Code != 200 {
				t.Errorf("/health gave %d", w.Code)
			}
			h.get(sceneryPlaceRoute, 200)

			test.end(h, search, leave)
			w, _ := wstestutil.WaitSignalOr(t, "the waiting batch", nil, result)
			if w.Code != test.code {
				t.Errorf("the batch gave %d %s, want %d", w.Code, w.Body, test.code)
			}
			sceneryTestJSONError(t, w, test.code)
			wstestutil.WaitSignal(t, "the end of the request", hold.canceled)
		})
	}
}

func TestSceneryPlaceHTTPStorage(t *testing.T) {
	// No place without room for it, and the search may go on.
	h := newPlaceTestHTTP(t, nil)
	search := h.openSearch()
	h.done(search, placeTestLookJSON)
	h.post(search, placeTestSketchJSON, 200)
	h.done(search, placeTestDoneJSON, placeTestSettleJSON)
	h.disk.mu.Lock()
	room := h.disk.limits.DiskBytes
	h.disk.limits.DiskBytes = 100
	h.disk.mu.Unlock()
	h.post(search, placeTestConfirmJSON, http.StatusInsufficientStorage)
	if got := h.get(sceneryPlaceRoute, 200); got != `{"entries":[]}` {
		t.Errorf("the catalog after a failed write is %s", got)
	}
	h.disk.mu.Lock()
	h.disk.limits.DiskBytes, h.disk.limits.DiskEntries = room, 1
	h.disk.mu.Unlock()
	h.post(search, placeTestConfirmJSON, 200)
	first := placeID(placePoint{Lat: 37.2, Lon: 128.5})
	h.get(sceneryPlaceRoute+"/"+first, 200)

	// The oldest place makes room for the next, and a damaged one is not served.
	next := newPlaceTestPlace(placePoint{Lat: 1, Lon: 2}, 59, 1000)
	next.Entry.Completed = h.clock.Now().Add(time.Hour).UTC().Format(placeTimeLayout)
	next.save(t, h.disk)
	h.get(sceneryPlaceRoute+"/"+first, 404)
	target := sceneryPlaceRoute + "/" + next.Entry.ID
	if got := h.get(target, 200); !bytes.Equal([]byte(got), next.frame(t)) {
		t.Errorf("%d bytes differ from the saved place", len(got))
	}
	h.files.damage(t, next.Entry.ID)
	if got := h.get(target, 404); got != `{"error":"there is no such place"}` {
		t.Errorf("a damaged place gave %s", got)
	}
}

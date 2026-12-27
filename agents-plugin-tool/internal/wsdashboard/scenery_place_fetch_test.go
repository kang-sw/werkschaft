package wsdashboard

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsnetguard"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const placeTestRevision = "20261220_080001_pt"

var (
	placeTestMetadata = placeKey{Metadata: true}
	placeTestMap      = placeKey{Tile: placeTile{Service: "map", Z: 14, X: 13971, Y: 6394}, Revision: placeTestRevision}
	placeTestHeight   = placeKey{Tile: placeTile{Service: "height", Z: 11, X: 1746, Y: 799}}

	// The smallest gzip member without content, as the map service stores it.
	placeTestEmpty = []byte("\x1f\x8b\x08\x00\x00\x00\x00\x00\x00\x03\x03\x00\x00\x00\x00\x00\x00\x00\x00\x00")
)

// placeTestServer stands in for every service host. The fetcher keeps its real
// transport and addresses; only the dialed address and the trust are replaced.
type placeTestServer struct {
	*placeFetcher
	transport *http.Transport

	mu       sync.Mutex
	dials    []string
	requests []*http.Request
}

func newPlaceTestServer(t *testing.T, refuse func(netip.Addr) bool, handler http.HandlerFunc) *placeTestServer {
	t.Helper()
	s := &placeTestServer{}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.requests = append(s.requests, r)
		s.mu.Unlock()
		handler(w, r)
	}))
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.StartTLS()
	t.Cleanup(server.Close)
	pool := x509.NewCertPool()
	pool.AddCert(server.Certificate())
	s.transport = placeTransport(&tls.Config{RootCAs: pool, ServerName: "example.com"}, refuse)
	t.Cleanup(s.transport.CloseIdleConnections)
	dial := s.transport.DialContext
	s.transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		s.mu.Lock()
		s.dials = append(s.dials, address)
		s.mu.Unlock()
		return dial(ctx, network, server.Listener.Addr().String())
	}
	s.placeFetcher = newPlaceFetcher("v0.57.0-dev", s.transport)
	s.now = func() time.Time {
		return time.Date(2026, 12, 27, 20, 1, 2, 3_999_999, time.FixedZone("", 9*3600))
	}
	return s
}

func placeTestLoopback(a netip.Addr) bool { return !a.IsLoopback() && wsnetguard.RefuseLocal(a) }

func (s *placeTestServer) seen() (dials []string, requests []*http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.dials...), append([]*http.Request(nil), s.requests...)
}

type placeTestReply struct {
	status   int // 0 is 200
	encoding string
	body     []byte
	chunked  bool
	cut      bool // the connection ends before the reply does
	header   http.Header
}

func (reply placeTestReply) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	for name, values := range reply.header {
		w.Header()[name] = values
	}
	if reply.encoding != "" {
		w.Header().Set("Content-Encoding", reply.encoding)
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	if !reply.chunked {
		length := len(reply.body)
		if reply.cut {
			length += 100
		}
		w.Header().Set("Content-Length", strconv.Itoa(length))
	}
	if reply.status != 0 {
		w.WriteHeader(reply.status)
	}
	w.Write(reply.body)
	if reply.chunked || reply.cut {
		w.(http.Flusher).Flush()
	}
	if reply.cut {
		panic(http.ErrAbortHandler)
	}
}

func servePlaceReply(t *testing.T, reply placeTestReply) *placeTestServer {
	t.Helper()
	return newPlaceTestServer(t, placeTestLoopback, reply.ServeHTTP)
}

func placeTestGzip(t *testing.T, data []byte) []byte {
	t.Helper()
	var packed bytes.Buffer
	writer := gzip.NewWriter(&packed)
	if _, err := writer.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return packed.Bytes()
}

func placeTestSum(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func placeTestPlanet(templates ...string) []byte {
	return []byte(`{"tilejson":"3.0.0","tiles":["` + strings.Join(templates, `","`) + `"],"maxzoom":14}`)
}

func TestSceneryPlaceServiceTable(t *testing.T) {
	for address, want := range map[string]string{
		placeTable.Map.Metadata:    "https://tiles.openfreemap.org/planet",
		placeTable.Map.Template:    "https://tiles.openfreemap.org/planet/{revision}/{z}/{x}/{y}.pbf",
		placeTable.Height.Template: "https://tiles.mapterhorn.com/{z}/{x}/{y}.webp",
	} {
		if address != want {
			t.Errorf("service address %q, want %q", address, want)
		}
	}
	if limits := placeTable.Limits; limits.RequestSeconds != 10 || limits.MetadataBytes != 64<<10 ||
		limits.TileBytes != 2<<20 || limits.ExpandedBytes != 8<<20 || limits.Parallel != 4 {
		t.Errorf("fetch limits %+v", limits)
	}
}

func TestSceneryPlaceServiceTiles(t *testing.T) {
	for _, tc := range []struct {
		tile placeTile
		want bool
	}{
		{placeTile{"map", 0, 0, 0}, true},
		{placeTile{"map", 14, 16383, 16383}, true},
		{placeTile{"height", 11, 2047, 0}, true},
		{placeTile{"map", 14, 16384, 0}, false},
		{placeTile{"map", 14, 0, 16384}, false},
		{placeTile{"map", 0, 1, 0}, false},
		{placeTile{"map", 3, -1, 0}, false},
		{placeTile{"map", 3, 0, -1}, false},
		{placeTile{"map", 15, 0, 0}, false},
		{placeTile{"map", -1, 0, 0}, false},
		{placeTile{"map", 1 << 40, 0, 0}, false},
		{placeTile{"height", 12, 0, 0}, false},
		{placeTile{"Map", 0, 0, 0}, false},
		{placeTile{"", 0, 0, 0}, false},
		{placeTile{"https://example.com", 0, 0, 0}, false},
	} {
		if got := validPlaceTile(tc.tile); got != tc.want {
			t.Errorf("validPlaceTile(%+v) = %v, want %v", tc.tile, got, tc.want)
		}
	}
}

func TestSceneryPlaceServiceAgent(t *testing.T) {
	for version, want := range map[string]string{
		"0.57.0": "0.57.0", "v0.57.0": "0.57.0", "0.57.0-dev": "0.57.0", "v1.20.3-rc.1+a1b2": "1.20.3", "10.0.1+host": "10.0.1",
		"": "0.0.0", "dev": "0.0.0", "0.57": "0.0.0", "1.2.3.4": "0.0.0", "vv1.2.3": "0.0.0", "1.2.3 (name)": "0.0.0", "1.2.3-a\r\nX: y": "0.0.0",
	} {
		if got := placeAgent(version); got != "Werkschaft/"+want {
			t.Errorf("placeAgent(%q) = %q, want version %s", version, got, want)
		}
	}
}

func TestSceneryPlaceFetchTile(t *testing.T) {
	shapes := []byte(strings.Repeat("shapes ", 500))
	packed := placeTestGzip(t, shapes)
	for _, tc := range []struct {
		name       string
		key        placeKey
		reply      placeTestReply
		host, path string
		date       string
	}{
		{"map gzip", placeTestMap, placeTestReply{encoding: "gzip", body: packed},
			"tiles.openfreemap.org", "/planet/20261220_080001_pt/14/13971/6394.pbf", "2026-12-20"},
		{"map gzip chunked", placeTestMap, placeTestReply{encoding: "gzip", body: packed, chunked: true},
			"tiles.openfreemap.org", "/planet/20261220_080001_pt/14/13971/6394.pbf", "2026-12-20"},
		{"map plain", placeTestMap, placeTestReply{body: shapes},
			"tiles.openfreemap.org", "/planet/20261220_080001_pt/14/13971/6394.pbf", "2026-12-20"},
		{"height", placeTestHeight, placeTestReply{body: []byte("RIFF....WEBP")},
			"tiles.mapterhorn.com", "/11/1746/799.webp", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := servePlaceReply(t, tc.reply)
			payload, wire, err := s.fetch(context.Background(), tc.key, 1<<20)
			if err != nil {
				t.Fatal(err)
			}
			want := placePayload{Bytes: tc.reply.body, Record: placeRecord{
				Tile: tc.key.Tile, Retrieved: "2026-12-27T11:01:02.003Z", Date: tc.date,
				Encoding: tc.reply.encoding, Length: len(tc.reply.body), SHA256: placeTestSum(tc.reply.body),
			}}
			if !reflect.DeepEqual(payload, want) || wire != len(tc.reply.body) {
				t.Fatalf("fetched %+v with %d bytes, want %+v", payload.Record, wire, want.Record)
			}
			dials, requests := s.seen()
			if !reflect.DeepEqual(dials, []string{tc.host + ":443"}) || len(requests) != 1 {
				t.Fatalf("dialed %v for %d requests, want %s once", dials, len(requests), tc.host)
			}
			r := requests[0]
			if r.Method != http.MethodGet || r.Host != tc.host || r.RequestURI != tc.path || r.ProtoMajor != 1 ||
				r.ContentLength != 0 || r.TransferEncoding != nil {
				t.Errorf("request %s %s%s %s, body %d %v", r.Method, r.Host, r.RequestURI, r.Proto, r.ContentLength, r.TransferEncoding)
			}
			if want := (http.Header{"User-Agent": {"Werkschaft/0.57.0"}, "Accept-Encoding": {"gzip"}}); !reflect.DeepEqual(r.Header, want) {
				t.Errorf("request headers %v, want %v", r.Header, want)
			}
		})
	}
}

func TestSceneryPlaceFetchEmpty(t *testing.T) {
	long := placeTestGzip(t, nil)
	if len(long) == placeEmptyLength || len(placeTestEmpty) != placeEmptyLength {
		t.Fatalf("empty bodies of %d and %d bytes cannot tell the forms apart", len(long), len(placeTestEmpty))
	}
	for _, tc := range []struct {
		name  string
		key   placeKey
		reply placeTestReply
		ok    bool
	}{
		{"map", placeTestMap, placeTestReply{encoding: "gzip", body: placeTestEmpty}, true},
		{"map in another form", placeTestMap, placeTestReply{encoding: "gzip", body: long}, false},
		{"map without a body", placeTestMap, placeTestReply{}, false},
		{"map without a gzip body", placeTestMap, placeTestReply{encoding: "gzip"}, false},
		{"height", placeTestHeight, placeTestReply{encoding: "gzip", body: placeTestEmpty}, false},
		{"height without a body", placeTestHeight, placeTestReply{chunked: true}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload, wire, err := servePlaceReply(t, tc.reply).fetch(context.Background(), tc.key, 1<<20)
			if wire != len(tc.reply.body) {
				t.Errorf("charged %d bytes, want %d", wire, len(tc.reply.body))
			}
			if !tc.ok {
				if !errors.Is(err, errPlaceFetchBroken) || payload.Bytes != nil {
					t.Fatalf("got %+v, %v, want a broken reply", payload, err)
				}
				return
			}
			if err != nil || !payload.Record.Empty || payload.Record.Missing || payload.Record.Length != 20 || !bytes.Equal(payload.Bytes, tc.reply.body) {
				t.Fatalf("got %+v, %v, want a verified empty tile", payload.Record, err)
			}
		})
	}
}

func TestSceneryPlaceFetchMissing(t *testing.T) {
	page := bytes.Repeat([]byte("not here "), 20)
	for _, tc := range []struct {
		name string
		key  placeKey
		date string
	}{{"map", placeTestMap, "2026-12-20"}, {"height", placeTestHeight, ""}} {
		t.Run(tc.name, func(t *testing.T) {
			s := servePlaceReply(t, placeTestReply{status: http.StatusNotFound, body: page})
			for maxWire, charged := range map[int]int{1 << 20: len(page), 7: 7} {
				payload, wire, err := s.fetch(context.Background(), tc.key, maxWire)
				want := placePayload{Record: placeRecord{Tile: tc.key.Tile, Retrieved: "2026-12-27T11:01:02.003Z",
					Date: tc.date, Missing: true, SHA256: placeTestSum(nil)}}
				if err != nil || !reflect.DeepEqual(payload, want) || wire != charged {
					t.Fatalf("within %d bytes got %+v, %d, %v", maxWire, payload, wire, err)
				}
			}
		})
	}
}

func TestSceneryPlaceFetchMetadata(t *testing.T) {
	good := strings.Replace(placeTable.Map.Template, "{revision}", placeTestRevision, 1)
	for name, reply := range map[string]placeTestReply{
		"plain": {body: placeTestPlanet(good)},
		"gzip":  {body: placeTestGzip(t, placeTestPlanet(good)), encoding: "gzip", chunked: true},
	} {
		t.Run(name, func(t *testing.T) {
			s := servePlaceReply(t, reply)
			payload, wire, err := s.fetch(context.Background(), placeTestMetadata, 1<<20)
			if err != nil || !reflect.DeepEqual(payload, placePayload{Revision: placeTestRevision}) || wire != len(reply.body) {
				t.Fatalf("got %+v, %d, %v", payload, wire, err)
			}
			if _, requests := s.seen(); len(requests) != 1 || requests[0].Host != "tiles.openfreemap.org" || requests[0].RequestURI != "/planet" {
				t.Fatalf("requests %v", requests)
			}
		})
	}

	foreign := map[string][]byte{
		"no JSON":       []byte("<html>"),
		"cut JSON":      placeTestPlanet(good)[:40],
		"more JSON":     append(placeTestPlanet(good), "{}"...),
		"no template":   []byte(`{"tilejson":"3.0.0"}`),
		"two templates": placeTestPlanet(good, good),
		"wrong type":    []byte(`{"tiles":"` + good + `"}`),
		"empty":         {},
	}
	for name, template := range map[string]string{
		"other host":       strings.Replace(good, "tiles.openfreemap.org", "tiles.example.com", 1),
		"longer host":      strings.Replace(good, ".org", ".org.example.com", 1),
		"user in host":     strings.Replace(good, "https://", "https://name@", 1),
		"port":             strings.Replace(good, ".org", ".org:8443", 1),
		"plain HTTP":       strings.Replace(good, "https", "http", 1),
		"other path":       strings.Replace(good, "/planet/", "/other/", 1),
		"other order":      strings.Replace(good, "{x}/{y}", "{y}/{x}", 1),
		"query":            good + "?key=1",
		"no version":       placeTable.Map.Template,
		"no zoom":          strings.Replace(good, "{z}", "3", 1),
		"path in version":  strings.Replace(good, placeTestRevision, "../"+placeTestRevision, 1),
		"impossible day":   strings.Replace(good, "20261220", "20261320", 1),
		"impossible time":  strings.Replace(good, "080001", "250001", 1),
		"other suffix":     strings.Replace(good, "_pt", "_ptx", 1),
		"line end":         strings.Replace(good, "_pt", `_pt\n`, 1),
		"shared affix":     "https://tiles.openfreemap.org/planet/{z}/{x}/{y}.pbf",
		"empty template":   "",
		"template in text": "see " + good,
	} {
		foreign[name] = placeTestPlanet(template)
	}
	for name, body := range foreign {
		t.Run(name, func(t *testing.T) {
			s := servePlaceReply(t, placeTestReply{body: body})
			payload, wire, err := s.fetch(context.Background(), placeTestMetadata, 1<<20)
			if !errors.Is(err, errPlaceFetchBroken) || !reflect.DeepEqual(payload, placePayload{}) || wire != len(body) {
				t.Fatalf("got %+v, %d, %v, want a broken reply", payload, wire, err)
			}
			if dials, requests := s.seen(); len(dials) != 1 || len(requests) != 1 {
				t.Fatalf("dialed %v for %d requests, want one", dials, len(requests))
			}
		})
	}
}

func TestSceneryPlaceFetchBroken(t *testing.T) {
	packed := placeTestGzip(t, bytes.Repeat([]byte("shapes "), 500))
	wrongSum := bytes.Clone(packed)
	wrongSum[len(wrongSum)-8] ^= 1
	inflated := placeTestGzip(t, make([]byte, placeTable.Limits.ExpandedBytes+1))
	for _, tc := range []struct {
		name  string
		reply placeTestReply
		want  error
		wire  int
	}{
		{"short of its length", placeTestReply{body: packed, encoding: "gzip", cut: true}, errPlaceFetchBroken, len(packed)},
		{"chunks without an end", placeTestReply{body: packed, encoding: "gzip", cut: true, chunked: true}, errPlaceFetchBroken, len(packed)},
		{"plain chunks without an end", placeTestReply{body: packed, cut: true, chunked: true}, errPlaceFetchBroken, len(packed)},
		{"gzip cut", placeTestReply{body: packed[:len(packed)-3], encoding: "gzip"}, errPlaceFetchBroken, len(packed) - 3},
		{"gzip sum", placeTestReply{body: wrongSum, encoding: "gzip"}, errPlaceFetchBroken, len(packed)},
		{"gzip followed by data", placeTestReply{body: append(bytes.Clone(packed), 0), encoding: "gzip"}, errPlaceFetchBroken, len(packed) + 1},
		{"gzip twice", placeTestReply{body: append(bytes.Clone(packed), packed...), encoding: "gzip"}, errPlaceFetchBroken, 2 * len(packed)},
		{"no gzip", placeTestReply{body: []byte("RIFF....WEBP"), encoding: "gzip"}, errPlaceFetchBroken, 12},
		{"inflated", placeTestReply{body: inflated, encoding: "gzip"}, errPlaceFetchTooLarge, len(inflated)},
		{"other encoding", placeTestReply{body: packed, encoding: "br"}, errPlaceFetchBroken, 0},
		{"two encodings", placeTestReply{body: packed, encoding: "gzip, gzip"}, errPlaceFetchBroken, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload, wire, err := servePlaceReply(t, tc.reply).fetch(context.Background(), placeTestMap, 1<<20)
			if !errors.Is(err, tc.want) || !reflect.DeepEqual(payload, placePayload{}) || wire != tc.wire {
				t.Fatalf("got %+v, %d, %v, want %d bytes and %v", payload.Record, wire, err, tc.wire, tc.want)
			}
		})
	}

	t.Run("no length", func(t *testing.T) {
		s := newPlaceTestServer(t, placeTestLoopback, func(w http.ResponseWriter, _ *http.Request) {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			defer conn.Close()
			io.WriteString(conn, "HTTP/1.1 200 OK\r\nConnection: close\r\n\r\nRIFF....WEBP")
		})
		if payload, wire, err := s.fetch(context.Background(), placeTestHeight, 1<<20); !errors.Is(err, errPlaceFetchBroken) || wire != 0 {
			t.Fatalf("got %+v, %d, %v, want a broken reply", payload, wire, err)
		}
	})
}

func TestSceneryPlaceFetchOverflow(t *testing.T) {
	most := placeTable.Limits
	for _, tc := range []struct {
		name             string
		key              placeKey
		length, maxWire  int
		chunked, tooLong bool
		wire             int
	}{
		{"fits the budget", placeTestHeight, 9000, 9000, false, false, 9000},
		{"fits the budget in chunks", placeTestHeight, 9000, 9000, true, false, 9000},
		{"over the budget", placeTestHeight, 9001, 9000, false, true, 0},
		{"over the budget in chunks", placeTestHeight, 9001, 9000, true, true, 9000},
		{"no budget", placeTestHeight, 1, 0, false, true, 0},
		{"negative budget", placeTestHeight, 1, -1, false, true, 0},
		{"fits a tile", placeTestHeight, most.TileBytes, 1 << 30, true, false, most.TileBytes},
		{"over a tile", placeTestHeight, most.TileBytes + 1, 1 << 30, false, true, 0},
		{"over a tile in chunks", placeTestHeight, most.TileBytes + 1, 1 << 30, true, true, most.TileBytes},
		{"over the metadata", placeTestMetadata, most.MetadataBytes + 1, 1 << 30, false, true, 0},
		{"over the metadata in chunks", placeTestMetadata, most.MetadataBytes + 1, 1 << 30, true, true, most.MetadataBytes},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := servePlaceReply(t, placeTestReply{body: bytes.Repeat([]byte("h"), tc.length), chunked: tc.chunked})
			payload, wire, err := s.fetch(context.Background(), tc.key, tc.maxWire)
			if wire != tc.wire || errors.Is(err, errPlaceFetchTooLarge) != tc.tooLong || (err != nil) != tc.tooLong {
				t.Fatalf("charged %d bytes with %v, want %d and too long %v", wire, err, tc.wire, tc.tooLong)
			}
			if tc.tooLong && payload.Bytes != nil || !tc.tooLong && len(payload.Bytes) != tc.length {
				t.Fatalf("kept %d bytes", len(payload.Bytes))
			}
			if _, requests := s.seen(); tc.maxWire <= 0 && len(requests) != 0 {
				t.Fatal("a request went out without a budget")
			}
		})
	}
}

func TestSceneryPlaceFetchRefusals(t *testing.T) {
	reason := []byte("go away")
	for _, status := range []int{204, 206, 301, 302, 304, 307, 308, 401, 403, 407, 410, 429, 500, 503} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			reply := placeTestReply{status: status, body: reason, header: http.Header{
				"Location": {"https://tiles.openfreemap.org/elsewhere"}, "Www-Authenticate": {"Basic"}, "Retry-After": {"0"}, "Set-Cookie": {"a=b"}}}
			wire := len(reason)
			if status == 204 || status == 304 {
				reply.body, reply.chunked, wire = nil, true, 0
			}
			s := servePlaceReply(t, reply)
			for range 2 {
				payload, got, err := s.fetch(context.Background(), placeTestMap, 1<<20)
				if !errors.Is(err, errPlaceFetchRefused) || !reflect.DeepEqual(payload, placePayload{}) || got != wire {
					t.Fatalf("got %+v, %d, %v, want a refusal with %d bytes", payload, got, err, wire)
				}
			}
			_, requests := s.seen()
			if len(requests) != 2 {
				t.Fatalf("%d requests for two fetches", len(requests))
			}
			for _, r := range requests {
				if len(r.Header) != 2 || r.RequestURI == "/elsewhere" {
					t.Errorf("request %s with headers %v", r.RequestURI, r.Header)
				}
			}
		})
	}
	t.Run("missing metadata", func(t *testing.T) {
		s := servePlaceReply(t, placeTestReply{status: http.StatusNotFound, body: reason})
		if payload, wire, err := s.fetch(context.Background(), placeTestMetadata, 1<<20); !errors.Is(err, errPlaceFetchRefused) || payload.Record.Missing || wire != len(reason) {
			t.Fatalf("got %+v, %d, %v, want a refusal", payload, wire, err)
		}
	})
}

func TestSceneryPlaceFetchKeys(t *testing.T) {
	s := servePlaceReply(t, placeTestReply{body: []byte("tile")})
	for name, key := range map[string]placeKey{
		"nothing":               {},
		"unknown service":       {Tile: placeTile{Service: "roads"}},
		"outside the grid":      {Tile: placeTile{Service: "height", Z: 1, X: 2}},
		"map without version":   {Tile: placeTestMap.Tile},
		"map with a path":       {Tile: placeTestMap.Tile, Revision: "../20261220_080001_pt"},
		"map with a false day":  {Tile: placeTestMap.Tile, Revision: "20260230_080001_pt"},
		"height with version":   {Tile: placeTestHeight.Tile, Revision: placeTestRevision},
		"metadata with tile":    {Tile: placeTestMap.Tile, Metadata: true},
		"metadata with version": {Revision: placeTestRevision, Metadata: true},
	} {
		if payload, wire, err := s.fetch(context.Background(), key, 1<<20); !errors.Is(err, errPlaceFetchKey) || wire != 0 || payload.Bytes != nil {
			t.Errorf("%s: got %+v, %d, %v", name, payload, wire, err)
		}
	}
	if dials, requests := s.seen(); len(dials) != 0 || len(requests) != 0 {
		t.Fatalf("rejected keys dialed %v and sent %d requests", dials, len(requests))
	}
}

func TestSceneryPlaceFetchGuard(t *testing.T) {
	s := newPlaceTestServer(t, wsnetguard.RefuseLocal, placeTestReply{body: []byte("tile")}.ServeHTTP)
	_, wire, err := s.fetch(context.Background(), placeTestHeight, 1<<20)
	var refused *wsnetguard.RefusedError
	var address *url.Error
	if !errors.As(err, &refused) || errors.As(err, &address) || wire != 0 {
		t.Fatalf("got %d, %v, want a refused local address", wire, err)
	}
	if dials, requests := s.seen(); len(dials) != 1 || len(requests) != 0 {
		t.Fatalf("dialed %v and served %d requests", dials, len(requests))
	}
	if s.transport.Proxy != nil || s.client.Jar != nil {
		t.Fatal("the fetcher uses a proxy or keeps cookies")
	}
}

// placeTestBarrier signals once the fetcher has read a number of body bytes.
type placeTestBarrier struct {
	http.RoundTripper
	after int
	read  chan struct{}
}

type placeTestBody struct {
	io.ReadCloser
	barrier *placeTestBarrier
	length  int
}

func (b *placeTestBarrier) RoundTrip(r *http.Request) (*http.Response, error) {
	response, err := b.RoundTripper.RoundTrip(r)
	if err == nil {
		response.Body = &placeTestBody{ReadCloser: response.Body, barrier: b}
	}
	return response, err
}

func (b *placeTestBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if b.length < b.barrier.after && b.length+n >= b.barrier.after {
		close(b.barrier.read)
	}
	b.length += n
	return n, err
}

func TestSceneryPlaceFetchCancel(t *testing.T) {
	part := bytes.Repeat([]byte("h"), 5000)
	for _, tc := range []struct {
		name   string
		status int // 0 cancels before any reply
		wire   int
	}{{"before the reply", 0, 0}, {"inside a tile", 200, len(part)}, {"inside a miss", 404, len(part)}} {
		t.Run(tc.name, func(t *testing.T) {
			barrier := &placeTestBarrier{after: len(part), read: make(chan struct{})}
			s := newPlaceTestServer(t, placeTestLoopback, func(w http.ResponseWriter, r *http.Request) {
				if tc.status == 0 {
					close(barrier.read)
				} else {
					w.WriteHeader(tc.status)
					w.Write(part)
					w.(http.Flusher).Flush()
				}
				<-r.Context().Done()
			})
			barrier.RoundTripper = s.transport
			s.client.Transport = barrier
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var payload placePayload
			var wire int
			var err error
			done := make(chan struct{})
			go func() {
				defer close(done)
				payload, wire, err = s.fetch(ctx, placeTestHeight, 1<<20)
			}()
			wstestutil.WaitSignal(t, "the fetch to be under way", barrier.read)
			cancel()
			wstestutil.WaitSignal(t, "the canceled fetch to return", done)
			if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(payload, placePayload{}) || wire != tc.wire {
				t.Fatalf("got %+v, %d, %v, want a cancellation with %d bytes", payload, wire, err, tc.wire)
			}
		})
	}
}

func TestSceneryPlaceFetchTimeout(t *testing.T) {
	s := newPlaceTestServer(t, placeTestLoopback, func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	if s.timeout != 10*time.Second {
		t.Fatalf("a request may take %s, want 10 s", s.timeout)
	}
	s.timeout = 50 * time.Millisecond
	if _, wire, err := s.fetch(context.Background(), placeTestHeight, 1<<20); !errors.Is(err, context.DeadlineExceeded) || wire != 0 {
		t.Fatalf("got %d, %v, want an exceeded deadline", wire, err)
	}
}

// A connection that dies under a second request must not make net/http send it
// again, because the search counts one request.
func TestSceneryPlaceFetchSendsOnce(t *testing.T) {
	var s *placeTestServer
	s = newPlaceTestServer(t, placeTestLoopback, func(w http.ResponseWriter, r *http.Request) {
		if _, requests := s.seen(); len(requests) == 2 {
			panic(http.ErrAbortHandler)
		}
		placeTestReply{body: []byte("tile")}.ServeHTTP(w, r)
	})
	if _, _, err := s.fetch(context.Background(), placeTestHeight, 1<<20); err != nil {
		t.Fatal(err)
	}
	if _, wire, err := s.fetch(context.Background(), placeTestHeight, 1<<20); err == nil || wire != 0 {
		t.Fatalf("got %d, %v, want a failed request", wire, err)
	}
	if dials, requests := s.seen(); len(dials) != 1 || len(requests) != 2 {
		t.Fatalf("%d dials and %d requests, want one connection for two", len(dials), len(requests))
	}
}

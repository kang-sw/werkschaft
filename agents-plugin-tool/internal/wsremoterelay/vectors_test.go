package wsremoterelay

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type fakeClock struct {
	mu sync.Mutex
	at time.Time
}

func (c *fakeClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.at }
func (c *fakeClock) Advance(seconds float64) {
	c.mu.Lock()
	c.at = c.at.Add(time.Duration(seconds * float64(time.Second)))
	c.mu.Unlock()
}

type vectorSocket struct {
	conn   net.Conn
	reader *bufio.Reader
}

func dialSocket(t *testing.T, endpoint, token, carrier string) (*vectorSocket, int) {
	t.Helper()
	u, err := url.Parse(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.DialTimeout("tcp", u.Host, time.Until(wstestutil.Deadline(t, 0)))
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.SetDeadline(wstestutil.Deadline(t, 0))
	req, err := http.NewRequest("GET", endpoint, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Sec-WebSocket-Version", "13")
	req.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
	if carrier == "bearer" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if carrier == "protocol" {
		req.Header.Set("Sec-WebSocket-Protocol", Protocol+", ws-auth."+base64.RawURLEncoding.EncodeToString([]byte(token)))
	}
	if err := req.Write(conn); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(conn)
	resp, err := http.ReadResponse(reader, req)
	if err != nil {
		_ = conn.Close()
		t.Fatal(err)
	}
	if resp.StatusCode != 101 {
		_ = resp.Body.Close()
		_ = conn.Close()
		return nil, resp.StatusCode
	}
	want := ""
	if carrier == "protocol" {
		want = Protocol
	}
	if got := resp.Header.Get("Sec-WebSocket-Protocol"); got != want {
		_ = conn.Close()
		t.Fatalf("echoed protocol %q; want %q", got, want)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return &vectorSocket{conn, reader}, 101
}
func (s *vectorSocket) send(t *testing.T, text string) {
	t.Helper()
	_ = s.conn.SetWriteDeadline(wstestutil.Deadline(t, 0))
	// A real masked RFC6455 text frame. This small client can observe close codes
	// that x/net/websocket's client hides behind io.EOF.
	var b bytes.Buffer
	b.WriteByte(0x81)
	n := len(text)
	switch {
	case n < 126:
		b.WriteByte(0x80 | byte(n))
	case n <= 65535:
		b.WriteByte(0x80 | 126)
		_ = binary.Write(&b, binary.BigEndian, uint16(n))
	default:
		b.WriteByte(0x80 | 127)
		_ = binary.Write(&b, binary.BigEndian, uint64(n))
	}
	mask := []byte{1, 2, 3, 4}
	b.Write(mask)
	for i, c := range []byte(text) {
		b.WriteByte(c ^ mask[i%4])
	}
	if _, err := s.conn.Write(b.Bytes()); err != nil {
		t.Fatal(err)
	}
}
func (s *vectorSocket) receive(t *testing.T) (string, int) {
	t.Helper()
	_ = s.conn.SetReadDeadline(wstestutil.Deadline(t, 0))
	first, err := s.reader.ReadByte()
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.reader.ReadByte()
	if err != nil {
		t.Fatal(err)
	}
	if second&0x80 != 0 {
		t.Fatal("server frame masked")
	}
	n := uint64(second & 0x7f)
	if n == 126 {
		var size uint16
		if err := binary.Read(s.reader, binary.BigEndian, &size); err != nil {
			t.Fatal(err)
		}
		n = uint64(size)
	}
	if second&0x7f == 127 {
		if err := binary.Read(s.reader, binary.BigEndian, &n); err != nil {
			t.Fatal(err)
		}
	}
	if n > 1<<20 {
		t.Fatalf("unbounded server frame: %d", n)
	}
	b := make([]byte, int(n))
	if _, err := io.ReadFull(s.reader, b); err != nil {
		t.Fatal(err)
	}
	switch first & 0xf {
	case 1:
		return string(b), 0
	case 8:
		if len(b) < 2 {
			t.Fatal("close without status")
		}
		return "", int(binary.BigEndian.Uint16(b[:2]))
	default:
		t.Fatalf("unexpected opcode %d", first&0xf)
		return "", 0
	}
}

type borrowedStore struct {
	Store
	MeshStore
}

func (borrowedStore) Close() error { return nil }

type vectorHarness struct {
	t       *testing.T
	sqlite  bool
	path    string
	clock   *fakeClock
	store   Store
	server  *Server
	http    *httptest.Server
	sockets map[string]*vectorSocket
	vars    map[string]any
	config  map[string]*string
	keys    map[string]string
}

func (h *vectorHarness) start() {
	h.t.Helper()
	if h.store == nil {
		if h.sqlite {
			s, err := OpenSQLite(h.path)
			if err != nil {
				h.t.Fatal(err)
			}
			h.store = s
		} else {
			h.store = NewMemoryStore()
		}
	}
	store := h.store
	if !h.sqlite {
		store = borrowedStore{store, store.(MeshStore)}
	}
	s, err := NewServer(h.serverConfig(store))
	if err != nil {
		h.t.Fatal(err)
	}
	h.server = s
	h.http = httptest.NewServer(s)
	h.sockets = map[string]*vectorSocket{}
}
func (h *vectorHarness) stop() {
	h.t.Helper()
	for _, s := range h.sockets {
		_ = s.conn.Close()
	}
	if err := h.server.Close(); err != nil {
		h.t.Fatal(err)
	}
	h.http.Close()
	if h.sqlite {
		h.store = nil
	}
}
func (h *vectorHarness) expand(v any) any {
	switch x := v.(type) {
	case string:
		if strings.HasPrefix(x, "$"+"{") && strings.HasSuffix(x, "}") && strings.Count(x, "$"+"{") == 1 {
			key := x[2 : len(x)-1]
			v, ok := h.vars[key]
			if !ok {
				h.t.Fatalf("unknown variable %s", key)
			}
			return h.expand(v)
		}
		for key, v := range h.vars {
			x = strings.ReplaceAll(x, "$"+"{"+key+"}", fmt.Sprint(v))
		}
		if strings.Contains(x, "$"+"{") {
			h.t.Fatalf("unresolved variable in %s", x)
		}
		return x
	case map[string]any:
		if n, ok := x["$bytes"]; ok {
			return base64.RawURLEncoding.EncodeToString(make([]byte, int(n.(float64))))
		}
		if n, ok := x["$text"]; ok {
			return strings.Repeat("x", int(n.(float64)))
		}
		out := map[string]any{}
		for k, v := range x {
			out[k] = h.expand(v)
		}
		return h.construct(out)
	case []any:
		out := make([]any, len(x))
		for i, v := range x {
			out[i] = h.expand(v)
		}
		return out
	default:
		return v
	}
}
func matchSubset(want, got any) error {
	switch w := want.(type) {
	case map[string]any:
		actual, ok := got.(map[string]any)
		if !ok {
			return fmt.Errorf("want object, got %v", got)
		}
		for key, v := range w {
			g, ok := actual[key]
			if !ok {
				return fmt.Errorf("missing %s", key)
			}
			if err := matchSubset(v, g); err != nil {
				return fmt.Errorf("%s: %w", key, err)
			}
		}
	case []any:
		a, ok := got.([]any)
		if !ok || len(a) != len(w) {
			return fmt.Errorf("array length: want %v, got %v", w, got)
		}
		for i := range w {
			if err := matchSubset(w[i], a[i]); err != nil {
				return fmt.Errorf("[%d]: %w", i, err)
			}
		}
	default:
		if !reflect.DeepEqual(want, got) {
			return fmt.Errorf("want %v, got %v", want, got)
		}
	}
	return nil
}
func (h *vectorHarness) check(step map[string]any, got any) {
	if want, ok := step["expect"]; ok {
		if err := matchSubset(want, got); err != nil {
			h.t.Fatal(err)
		}
	}
	if absent, ok := step["absent"].([]any); ok {
		object := got.(map[string]any)
		for _, key := range absent {
			if _, ok := object[key.(string)]; ok {
				h.t.Fatalf("unexpected field %s", key)
			}
		}
	}
	if captures, ok := step["capture"].(map[string]any); ok {
		for name, path := range captures {
			current := got
			for _, field := range strings.Split(path.(string), ".") {
				row, ok := current.(map[string]any)
				if !ok {
					h.t.Fatalf("capture %s is not an object", path)
				}
				current, ok = row[field]
				if !ok {
					h.t.Fatalf("capture missing %s", path)
				}
			}
			h.vars[name] = current
		}
	}
}
func (h *vectorHarness) steps(steps []any) {
	h.t.Helper()
	for index, raw := range steps {
		original := raw.(map[string]any)
		if original["op"] == "repeat" {
			start, count := int(original["start"].(float64)), int(original["count"].(float64))
			for i := start; i < start+count; i++ {
				h.vars["i"] = float64(i)
				h.steps(original["steps"].([]any))
			}
			delete(h.vars, "i")
			continue
		}
		step := h.expand(original).(map[string]any)
		name, _ := step["name"].(string)
		if _, repeated := h.vars["i"]; !repeated {
			h.t.Logf("step %d: %s %s", index, step["op"], name)
		}
		switch step["op"] {
		case "http":
			var body io.Reader
			if b, ok := step["body"]; ok {
				data, err := json.Marshal(b)
				if err != nil {
					h.t.Fatal(err)
				}
				body = bytes.NewReader(data)
			}
			req, err := http.NewRequest(step["method"].(string), h.http.URL+step["path"].(string), body)
			if err != nil {
				h.t.Fatal(err)
			}
			if tok, ok := step["token"].(string); ok {
				req.Header.Set("Authorization", "Bearer "+tok)
			}
			if body != nil {
				req.Header.Set("Content-Type", "application/json")
			}
			if headers, ok := step["headers"].(map[string]any); ok {
				for key, value := range headers {
					req.Header.Set(key, value.(string))
				}
			}
			client := h.http.Client()
			client.Timeout = time.Until(wstestutil.Deadline(h.t, 0))
			resp, err := client.Do(req)
			if err != nil {
				h.t.Fatal(err)
			}
			b, err := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if err != nil {
				h.t.Fatal(err)
			}
			if resp.StatusCode != int(step["status"].(float64)) {
				h.t.Fatalf("HTTP %s: want %v got %d: %s", step["path"], step["status"], resp.StatusCode, b)
			}
			if headers, ok := step["expect_headers"].(map[string]any); ok {
				for key, value := range headers {
					if resp.Header.Get(key) != value.(string) {
						h.t.Fatalf("header %s: got %q want %q", key, resp.Header.Get(key), value)
					}
				}
			}
			if headers, ok := step["absent_headers"].([]any); ok {
				for _, key := range headers {
					if _, present := resp.Header[http.CanonicalHeaderKey(key.(string))]; present {
						h.t.Fatalf("unexpected header %s", key)
					}
				}
			}
			var got any
			if len(b) > 0 {
				if err := json.Unmarshal(b, &got); err != nil {
					h.t.Fatal(err)
				}
			}
			h.check(step, got)
		case "connect":
			socket, status := dialSocket(h.t, h.http.URL+step["path"].(string), step["token"].(string), step["carrier"].(string))
			if status != int(step["status"].(float64)) {
				h.t.Fatalf("upgrade: want %v got %d", step["status"], status)
			}
			if socket != nil {
				h.sockets[name] = socket
			}
		case "send":
			socket := h.sockets[name]
			if text, ok := step["text"].(string); ok {
				socket.send(h.t, text)
			} else {
				b, err := json.Marshal(step["frame"])
				if err != nil {
					h.t.Fatal(err)
				}
				socket.send(h.t, string(b))
			}
		case "receive":
			text, code := h.sockets[name].receive(h.t)
			if code != 0 {
				h.t.Fatalf("unexpected close %d", code)
			}
			if want, ok := step["text"]; ok {
				if text != want {
					h.t.Fatalf("want %q got %q", want, text)
				}
			} else {
				var got any
				if err := json.Unmarshal([]byte(text), &got); err != nil {
					h.t.Fatal(err)
				}
				h.check(step, got)
			}
		case "expect_close":
			_, code := h.sockets[name].receive(h.t)
			if code != int(step["code"].(float64)) {
				h.t.Fatalf("close: want %v got %d", step["code"], code)
			}
			_ = h.sockets[name].conn.Close()
			delete(h.sockets, name)
		case "disconnect":
			_ = h.sockets[name].conn.Close()
			delete(h.sockets, name)
		case "advance":
			h.clock.Advance(step["seconds"].(float64))
		case "sweep":
			h.server.Sweep()
			h.server.mu.Lock()
			active := len(h.server.devices)
			h.server.mu.Unlock()
			if active != int(step["active_devices"].(float64)) {
				h.t.Fatalf("active devices: want %v got %d", step["active_devices"], active)
			}
		case "reopen":
			h.stop()
			h.start()
		default:
			h.t.Fatalf("unknown vector op %v", step["op"])
		}
	}
}
func TestProtocolVectors(t *testing.T) {
	runProtocolVectors(t, "testdata/protocol_vectors.json", 1)
}

func runProtocolVectors(t *testing.T, path string, version int) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Version     int                `json:"version"`
		InitialTime time.Time          `json:"initial_time"`
		Variables   map[string]any     `json:"variables"`
		Config      map[string]*string `json:"config"`
		Keys        map[string]string  `json:"keys"`
		Cases       []struct {
			Name   string             `json:"name"`
			Config map[string]*string `json:"config"`
			Steps  []any              `json:"steps"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Version != version {
		t.Fatalf("unsupported vectors v%d", doc.Version)
	}
	for _, sqlite := range []bool{false, true} {
		for i, c := range doc.Cases {
			t.Run(fmt.Sprintf("sqlite=%v/%d_%s", sqlite, i, c.Name), func(t *testing.T) {
				filename := "queue?#%.sqlite"
				if runtime.GOOS == "windows" {
					filename = "queue#%.sqlite"
				}
				h := &vectorHarness{t: t, sqlite: sqlite, path: filepath.Join(t.TempDir(), filename), clock: &fakeClock{at: doc.InitialTime}, vars: map[string]any{}, config: map[string]*string{}, keys: doc.Keys}
				for k, v := range doc.Config {
					h.config[k] = v
				}
				for k, v := range c.Config {
					h.config[k] = v
				}
				for k, v := range doc.Variables {
					h.vars[k] = v
				}
				h.start()
				t.Cleanup(func() {
					h.stop()
					if !h.sqlite {
						if err := h.store.Close(); err != nil {
							t.Error(err)
						}
					}
				})
				h.steps(c.Steps)
			})
		}
	}
}

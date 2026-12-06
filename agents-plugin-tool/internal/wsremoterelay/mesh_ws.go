package wsremoterelay

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/websocket"
)

func meshCursor(raw string) (map[string]uint64, bool) {
	after := map[string]uint64{}
	if raw == "" {
		return after, true
	}
	for _, item := range strings.Split(raw, ",") {
		host, seq, ok := strings.Cut(item, ":")
		if !ok || !hostPattern.MatchString(host) || seq == "" {
			return nil, false
		}
		for _, c := range seq {
			if c < '0' || c > '9' {
				return nil, false
			}
		}
		n, err := strconv.ParseUint(seq, 10, 64)
		if _, exists := after[host]; exists || err != nil || n > 1<<53-1 {
			return nil, false
		}
		after[host] = n
	}
	return after, true
}

// meshHost derives a host solely from its account token, never HOST_TOKEN.
// Caller holds Server.mu, as for accountHost and all roster access.
func (s *Server) meshHost(token string) string {
	if token == "" || !s.account.claimed() {
		return ""
	}
	hash := tokenHash(token)
	for _, sub := range s.account.roster.Subjects() {
		if sub.Kind == "host" && sub.Active && equal(hash, sub.TokenHash) {
			return sub.SubjectID
		}
	}
	return ""
}

func (s *Server) meshSocket(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	locked := true
	defer func() {
		if locked {
			s.mu.Unlock()
		}
	}()
	if s.closed {
		httpError(w, 503, "closed")
		return
	}
	if r.Method != http.MethodGet {
		httpError(w, 405, "method_not_allowed")
		return
	}
	if !s.account.claimed() {
		httpError(w, 503, "unconfigured")
		return
	}
	token, supported := protocolToken(r)
	host := ""
	if strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
		host = s.meshHost(bearer(r))
	}
	if host == "" && supported {
		host = s.meshHost(token)
	}
	if host == "" {
		httpError(w, 401, "unauthorized")
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query["after"]) > 1 {
		httpError(w, 400, "invalid_cursor")
		return
	}
	after, ok := meshCursor(query.Get("after"))
	if !ok {
		httpError(w, 400, "invalid_cursor")
		return
	}
	if s.meshStore == nil {
		httpError(w, 500, "store_error")
		return
	}
	inboxes, err := s.meshStore.MeshReplay(host, after, s.now())
	if err != nil {
		httpError(w, 500, "store_error")
		return
	}
	// Preload the entire replay before publishing the socket; the output buffer
	// must fit every source, rather than v1's single QueueCapacity flush.
	frames := []any{}
	if s.meshPause != nil {
		frames = append(frames, meshPauseFrame(*s.meshPause))
	}
	heads := map[string]uint64{}
	for src := range after {
		heads[src] = 0
	}
	for _, inbox := range inboxes {
		if inbox.Head > 0 {
			heads[inbox.Source] = inbox.Head
		}
		if n := after[inbox.Source]; n > 0 && n < inbox.Earliest-1 {
			frames = append(frames, map[string]any{"type": "gap_detected", "src_host": inbox.Source, "earliest_seq": inbox.Earliest})
		}
		for _, e := range inbox.Envelopes {
			frames = append(frames, meshEnvelopeFrame(e))
		}
	}
	frames = append(frames, map[string]any{"type": "flush_complete", "heads": heads})
	handler := websocket.Server{
		Handshake: func(c *websocket.Config, _ *http.Request) error {
			c.Protocol = nil
			if supported {
				c.Protocol = []string{Protocol}
			}
			return nil
		},
		Handler: func(ws *websocket.Conn) {
			ws.MaxPayloadBytes = MaxFrameBytes
			p := &peer{ws: ws, host: host, mesh: true, out: make(chan any, len(frames)+128), stop: make(chan struct{}), done: make(chan struct{})}
			if old := s.meshHosts[host]; old != nil {
				old.shutdown(1000)
			}
			s.meshHosts[host] = p
			s.peers[p] = true
			for _, f := range frames {
				s.emit(p, f)
			}
			s.wg.Add(2)
			go s.writeLoop(p)
			locked = false
			s.mu.Unlock()
			defer s.wg.Done()
			s.readLoop(p)
			<-p.done
		},
	}
	handler.ServeHTTP(w, r)
}

func meshEnvelopeFrame(e Envelope) map[string]any {
	return map[string]any{"type": "envelope", "src_host": e.SlotID, "envelope_id": e.EnvelopeID, "seq": e.Seq, "ciphertext": e.Ciphertext, "created_at": e.CreatedAt.Format(time.RFC3339Nano)}
}

// processMesh runs inside the same serialization boundary as initial replay,
// pause, invalidation and ACK. All errors leave the socket usable.
func (s *Server) processMesh(p *peer, text string) {
	var f map[string]json.RawMessage
	if json.Unmarshal([]byte(text), &f) != nil || f == nil {
		s.emit(p, map[string]any{"type": "error", "code": "invalid_frame"})
		return
	}
	readString := func(k string) (string, bool) {
		var v string
		b, exists := f[k]
		ok := exists && len(b) > 0 && b[0] == '"' && json.Unmarshal(b, &v) == nil
		return v, ok
	}
	str := func(k string) string { v, _ := readString(k); return v }
	fail := func(code string) {
		out := map[string]any{"type": "error", "code": code}
		for _, key := range []string{"envelope_id", "dst_host"} {
			if _, ok := readString(key); ok {
				out[key] = str(key)
			}
		}
		s.emit(p, out)
	}
	switch str("type") {
	case "ack":
		var upTo uint64
		_, srcOK := readString("src_host")
		if !srcOK || json.Unmarshal(f["up_to_seq"], &upTo) != nil || string(f["up_to_seq"]) == "null" || upTo > 1<<53-1 {
			fail("invalid_frame")
			return
		}
		if err := s.meshStore.MeshAck(p.host, str("src_host"), upTo); err != nil {
			fail("store_error")
		}
	case "send":
		for _, k := range []string{"dst_host", "envelope_id", "ciphertext"} {
			if _, ok := readString(k); !ok {
				fail("invalid_frame")
				return
			}
		}
		dst, id, cipher := str("dst_host"), str("envelope_id"), str("ciphertext")
		if !idPattern.MatchString(id) {
			fail("invalid_envelope_id")
			return
		}
		decoded, err := base64.RawURLEncoding.Strict().DecodeString(cipher)
		if !ciphertextPattern.MatchString(cipher) || err != nil {
			fail("invalid_ciphertext")
			return
		}
		if len(decoded) > s.maxBytes {
			fail("payload_too_large")
			return
		}
		sub, ok := s.account.roster.HostByID(dst)
		sender, senderOK := s.account.roster.HostByID(p.host)
		if !ok || !sub.Active || dst == p.host || !senderOK || !sender.Active {
			fail("not_member")
			return
		}
		if s.meshPause != nil && s.meshPause.Record.Paused {
			fail("mesh_paused")
			return
		}
		if !s.allow("mesh/"+p.host+"/"+dst, 20, 1) {
			fail("rate_limited")
			return
		}
		e, duplicate, err := s.meshStore.MeshAppend(dst, p.host, id, cipher, s.now())
		if err != nil {
			fail("store_error")
			return
		}
		s.emit(p, map[string]any{"type": "accepted", "envelope_id": id, "seq": e.Seq, "dst_host": dst})
		s.meshExpiry = s.now().Add(QueueTTL)
		s.wakeSweep()
		if !duplicate {
			s.emit(s.meshHosts[dst], meshEnvelopeFrame(e))
		}
	default:
		fail("invalid_frame")
	}
}

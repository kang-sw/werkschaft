package wsremoterelay

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
	"golang.org/x/net/websocket"
)

const pairTombstoneGrace = 10 * time.Minute

type Config struct {
	HostToken             string
	AccountBootstrapToken string
	Store                 Store
	// Now supplies protocol time, including retention, rate refill and liveness.
	// It must be safe for concurrent calls. nil selects time.Now.
	Now              func() time.Time
	MaxEnvelopeBytes int
}

// Server is an embeddable HTTP handler. Close stops sockets, joins all owned
// goroutines, and closes the Store. A Store must belong to only one Server.
type Server struct {
	mu             sync.Mutex
	store          Store
	meshStore      MeshStore
	meshPause      *account.SignedMeshPause
	meshHosts      map[string]*peer
	meshExpiry     time.Time
	token          string
	bootstrapToken string
	account        *accountDirectory
	now            func() time.Time
	maxBytes       int
	closed         bool
	hosts          map[string]*peer
	devices        map[deviceKey]*peer
	peers          map[*peer]bool
	buckets        map[string]*bucket
	wake           chan struct{}
	stop           chan struct{}
	done           chan struct{}
	wg             sync.WaitGroup
	closeOnce      sync.Once
	closeErr       error
	nextSweep      time.Time
	pairExpiry     time.Time
}
type deviceKey struct{ host, slot string }
type bucket struct {
	tokens float64
	at     time.Time
}
type peer struct {
	ws         *websocket.Conn
	host, slot string
	mesh       bool
	lastSeen   time.Time
	out        chan any
	stop       chan struct{}
	once       sync.Once
	closeCode  int
	done       chan struct{}
}

var hostPattern = regexp.MustCompile(`^[a-z0-9_-]{8,64}$`)
var idPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
var ciphertextPattern = regexp.MustCompile(`^[A-Za-z0-9_-]*$`)
var hashPattern = regexp.MustCompile(`^[a-fA-F0-9]{64}$`)

func NewServer(c Config) (*Server, error) {
	if c.HostToken == "" && c.AccountBootstrapToken == "" {
		return nil, errors.New("HostToken or AccountBootstrapToken is required")
	}
	if c.MaxEnvelopeBytes == 0 {
		c.MaxEnvelopeBytes = DefaultMaxEnvelopeBytes
	}
	if c.MaxEnvelopeBytes < 1 || c.MaxEnvelopeBytes > DefaultMaxEnvelopeBytes {
		return nil, errors.New("MaxEnvelopeBytes must be between 1 and 65536")
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.Store == nil {
		c.Store = NewMemoryStore()
	}
	s := &Server{store: c.Store, token: c.HostToken, bootstrapToken: c.AccountBootstrapToken, now: c.Now, maxBytes: c.MaxEnvelopeBytes,
		hosts: map[string]*peer{}, devices: map[deviceKey]*peer{}, peers: map[*peer]bool{}, buckets: map[string]*bucket{},
		wake: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{})}
	s.meshStore, _ = c.Store.(MeshStore)
	s.meshHosts = map[string]*peer{}
	if err := s.loadAccount(); err != nil {
		return nil, err
	}
	if err := s.loadMeshState(); err != nil {
		return nil, err
	}
	// Recovered pairs expire within PairTTL; retain maintenance through tombstone cleanup.
	s.pairExpiry = s.now().Add(PairTTL + pairTombstoneGrace)
	go s.liveness()
	return s, nil
}
func (s *Server) Close() error {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		close(s.stop)
		for p := range s.peers {
			p.shutdown(1001)
		}
		s.mu.Unlock()
		<-s.done
		s.wg.Wait()
		s.closeErr = s.store.Close()
	})
	return s.closeErr
}
func (p *peer) shutdown(code int) { p.once.Do(func() { p.closeCode = code; close(p.stop) }) }
func (s *Server) emit(p *peer, v any) {
	if p == nil {
		return
	}
	select {
	case <-p.stop:
		return
	default:
	}
	select {
	case p.out <- v:
	default:
		p.shutdown(1013)
	}
}
func (s *Server) presence(host, slot, event string) {
	s.emit(s.hosts[host], Frame{Type: event, SlotID: slot})
}
func (s *Server) wakeSweep() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}
func (s *Server) detach(p *peer) {
	if p.mesh {
		if s.meshHosts[p.host] == p {
			delete(s.meshHosts, p.host)
		}
	} else if p.slot == "" {
		if s.hosts[p.host] == p {
			delete(s.hosts, p.host)
		}
	} else {
		key := deviceKey{p.host, p.slot}
		if s.devices[key] == p {
			delete(s.devices, key)
			s.wakeSweep()
			s.presence(p.host, p.slot, "device_offline")
		}
	}
}

// sweepDelay keeps an absolute deadline across registration and detach wakes.
// Caller holds mu; a negative delay means there is no maintenance work.
func (s *Server) sweepDelay() time.Duration {
	now := s.now()
	hasRedeem := false
	for key := range s.buckets {
		if strings.HasPrefix(key, "redeem/") {
			hasRedeem = true
			break
		}
	}
	if len(s.devices) == 0 && !hasRedeem && s.pairExpiry.IsZero() && s.meshExpiry.IsZero() {
		s.nextSweep = time.Time{}
		return -1
	}
	if s.nextSweep.IsZero() {
		s.nextSweep = now.Add(time.Minute)
	}
	return max(0, s.nextSweep.Sub(now))
}
func (s *Server) liveness() {
	defer close(s.done)
	for {
		s.mu.Lock()
		delay := s.sweepDelay()
		s.mu.Unlock()
		if delay < 0 {
			select {
			case <-s.stop:
				return
			case <-s.wake:
			}
			continue
		}
		timer := time.NewTimer(delay)
		select {
		case <-s.stop:
			timer.Stop()
			return
		case <-s.wake:
			timer.Stop()
		case <-timer.C:
			s.Sweep()
		}
	}
}

// Sweep expires idle devices, redeem buckets and pairing records.
// Embedders with a simulated clock call it after advancing.
func (s *Server) Sweep() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	now := s.now()
	s.nextSweep = now.Add(time.Minute)
	s.sweepMesh(now)
	pruned := s.store.PrunePairs(now) == nil
	if pruned && !now.Before(s.pairExpiry) {
		s.pairExpiry = time.Time{}
	}
	for key, b := range s.buckets {
		// Redeem buckets refill completely in one minute. Idle eviction cannot
		// grant any additional tokens; send buckets remain tied to slot revoke.
		if strings.HasPrefix(key, "redeem/") && now.Sub(b.at) >= time.Minute {
			delete(s.buckets, key)
		}
	}
	for key, p := range s.devices {
		if now.Sub(p.lastSeen) > 90*time.Second {
			delete(s.devices, key)
			s.wakeSweep()
			s.presence(p.host, p.slot, "device_offline")
			p.shutdown(1001)
		}
	}
}
func (s *Server) allow(key string, capacity, perSecond float64) bool {
	now := s.now()
	b := s.buckets[key]
	if b == nil {
		b = &bucket{tokens: capacity, at: now}
		s.buckets[key] = b
		s.wakeSweep()
	}
	if now.After(b.at) {
		b.tokens = min(capacity, b.tokens+now.Sub(b.at).Seconds()*perSecond)
		b.at = now
	}
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}
func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
func equal(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }
func bearer(r *http.Request) string {
	return strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
}
func protocolToken(r *http.Request) (string, bool) {
	supported := false
	token := ""
	for _, item := range strings.Split(r.Header.Get("Sec-WebSocket-Protocol"), ",") {
		item = strings.TrimSpace(item)
		if item == Protocol {
			supported = true
		}
		if strings.HasPrefix(item, "ws-auth.") {
			b, err := base64.RawURLEncoding.Strict().DecodeString(strings.TrimPrefix(item, "ws-auth."))
			if err == nil {
				token = string(b)
			}
		}
	}
	return token, supported
}
func (s *Server) hasSlot(host, slot string) (Slot, bool, error) {
	slots, err := s.store.Slots(host)
	for _, row := range slots {
		if row.SlotID == slot {
			return row, true, err
		}
	}
	return Slot{}, false, err
}
func (s *Server) socket(w http.ResponseWriter, r *http.Request, host, role string) {
	s.mu.Lock()
	locked := true
	defer func() {
		if locked {
			s.mu.Unlock()
		}
	}()
	if s.closed {
		http.Error(w, "closed", 503)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method", 405)
		return
	}
	after := uint64(0)
	if raw := r.URL.Query().Get("after_seq"); raw != "" {
		n, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			http.Error(w, "cursor", 400)
			return
		}
		after = n
	}
	tok, supported := protocolToken(r)
	slot := ""
	if role == "host" {
		if !s.hostAuth(r, host) && !(supported && s.hostToken(host, tok)) {
			status, code := s.hostAuthError(host)
			httpError(w, status, code)
			return
		}
	} else {
		slot = r.URL.Query().Get("slot")
		row, ok, err := s.hasSlot(host, slot)
		if err != nil {
			http.Error(w, "store", 500)
			return
		}
		if !supported || tok == "" || !ok || !equal(tokenHash(tok), row.TokenHash) {
			http.Error(w, "unauthorized", 401)
			return
		}
	}
	// Authentication, upgrade, registration and initial replay share the same
	// serialization boundary as sends and revocation: no live frame overtakes flush.
	var replay []Envelope
	var head, earliest uint64
	direction := ToHost
	if slot != "" {
		direction = ToDevice
	}
	var err error
	replay, head, earliest, err = s.store.Queue(host, slot, direction, after, s.now())
	if err != nil {
		http.Error(w, "store", 500)
		return
	}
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
			p := &peer{ws: ws, host: host, slot: slot, lastSeen: s.now(), out: make(chan any, QueueCapacity+128), stop: make(chan struct{}), done: make(chan struct{})}
			s.peers[p] = true
			if slot == "" {
				if old := s.hosts[host]; old != nil {
					old.shutdown(1000)
				}
				s.hosts[host] = p
			} else {
				key := deviceKey{host, slot}
				old := s.devices[key]
				if old != nil {
					old.shutdown(1000)
				}
				s.devices[key] = p
				if old == nil {
					s.presence(host, slot, "device_online")
				}
				select {
				case s.wake <- struct{}{}:
				default:
				}
			}
			if after > 0 && after < earliest-1 {
				s.emit(p, Frame{Type: "gap_detected", EarliestSeq: sequence(earliest)})
			}
			for _, e := range replay {
				s.emit(p, envelopeFrame(e, slot == ""))
			}
			s.emit(p, Frame{Type: "flush_complete", HeadSeq: sequence(head)})
			if slot == "" {
				for key := range s.devices {
					if key.host == host {
						s.emit(p, Frame{Type: "device_online", SlotID: key.slot})
					}
				}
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
func envelopeFrame(e Envelope, toHost bool) Frame {
	f := Frame{Type: "envelope", EnvelopeID: e.EnvelopeID, Seq: sequence(e.Seq), Ciphertext: e.Ciphertext, CreatedAt: e.CreatedAt.Format(time.RFC3339Nano)}
	if toHost {
		f.SlotID = e.SlotID
	}
	return f
}

var closeCodec = websocket.Codec{Marshal: func(v any) ([]byte, byte, error) {
	code := v.(int)
	return []byte{byte(code >> 8), byte(code)}, websocket.CloseFrame, nil
}}
var textCodec = websocket.Codec{Unmarshal: func(data []byte, kind byte, v any) error {
	if kind != websocket.TextFrame {
		return errors.New("text frames required")
	}
	*(v.(*string)) = string(data)
	return nil
}}

func (s *Server) writeLoop(p *peer) {
	defer s.wg.Done()
	defer close(p.done)
	defer func() {
		_ = p.ws.Close()
		s.mu.Lock()
		s.detach(p)
		delete(s.peers, p)
		s.mu.Unlock()
	}()
	send := func(v any) error {
		_ = p.ws.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if text, ok := v.(string); ok {
			return websocket.Message.Send(p.ws, text)
		}
		return websocket.JSON.Send(p.ws, v)
	}
	closeSocket := func() {
		_ = p.ws.SetWriteDeadline(time.Now().Add(5 * time.Second))
		_ = closeCodec.Send(p.ws, p.closeCode)
		if p.closeCode == 1009 {
			// Codec.Receive leaves the oversized payload unread. Closing TCP
			// with that data pending can reset the connection on Windows and
			// erase the close status. Receive has returned and readLoop exits
			// after shutdown, so this writer now owns the read side. Drain
			// until the peer closes, with both a byte and a time bound.
			_ = p.ws.SetReadDeadline(time.Now().Add(5 * time.Second))
			_, _ = io.CopyN(io.Discard, p.ws, 2*MaxFrameBytes)
		}
	}
	for {
		select {
		case <-p.stop:
			closeSocket()
			return
		default:
		}
		select {
		case <-p.stop:
			closeSocket()
			return
		case v := <-p.out:
			if send(v) != nil {
				p.shutdown(1001)
				return
			}
		}
	}
}
func (s *Server) readLoop(p *peer) {
	defer func() { s.mu.Lock(); s.detach(p); p.shutdown(1000); s.mu.Unlock() }()
	for {
		var text string
		if err := textCodec.Receive(p.ws, &text); err != nil {
			if errors.Is(err, websocket.ErrFrameTooLarge) {
				p.shutdown(1009)
			}
			return
		}
		s.mu.Lock()
		select {
		case <-p.stop:
			s.mu.Unlock()
			return
		default:
		}
		if s.closed {
			s.mu.Unlock()
			return
		}
		if text == "ping" {
			p.lastSeen = s.now()
			s.emit(p, "pong")
			s.mu.Unlock()
			continue
		}
		if p.mesh {
			s.processMesh(p, text)
			s.mu.Unlock()
			continue
		}
		var frame Frame
		if err := json.Unmarshal([]byte(text), &frame); err != nil {
			s.emit(p, Frame{Type: "error", Code: "invalid_frame"})
			s.mu.Unlock()
			continue
		}
		s.process(p, frame)
		s.mu.Unlock()
	}
}
func (s *Server) process(p *peer, f Frame) {
	slot := p.slot
	direction := ToHost
	if slot == "" {
		slot = f.SlotID
		direction = ToDevice
	}
	fail := func(code string) {
		out := Frame{Type: "error", EnvelopeID: f.EnvelopeID, Code: code}
		if p.slot == "" {
			out.SlotID = slot
		}
		s.emit(p, out)
	}
	switch f.Type {
	case "ack":
		d := ToDevice
		if p.slot == "" {
			d = ToHost
		}
		if err := s.store.Ack(p.host, p.slot, d, f.UpToSeq); err != nil {
			fail("store_error")
		}
	case "send":
		if !idPattern.MatchString(f.EnvelopeID) {
			fail("invalid_envelope_id")
			return
		}
		_, ok, err := s.hasSlot(p.host, slot)
		if err != nil {
			fail("store_error")
			return
		}
		if !ok {
			fail("unknown_slot")
			return
		}
		if !ciphertextPattern.MatchString(f.Ciphertext) {
			fail("invalid_ciphertext")
			return
		}
		decoded, err := base64.RawURLEncoding.Strict().DecodeString(f.Ciphertext)
		if err != nil {
			fail("invalid_ciphertext")
			return
		}
		if len(decoded) > s.maxBytes {
			fail("payload_too_large")
			return
		}
		if !s.allow(fmt.Sprintf("send/%s/%s/%s", p.host, slot, direction), 20, 1) {
			fail("rate_limited")
			return
		}
		e, duplicate, err := s.store.Append(p.host, slot, direction, f.EnvelopeID, f.Ciphertext, s.now())
		if err != nil {
			fail("store_error")
			return
		}
		receipt := Frame{Type: "accepted", EnvelopeID: e.EnvelopeID, Seq: sequence(e.Seq)}
		if p.slot == "" {
			receipt.SlotID = slot
		}
		s.emit(p, receipt)
		if !duplicate {
			if direction == ToHost {
				s.emit(s.hosts[p.host], envelopeFrame(e, true))
			} else {
				s.emit(s.devices[deviceKey{p.host, slot}], envelopeFrame(e, false))
			}
		}
	default:
		fail("invalid_frame")
	}
}

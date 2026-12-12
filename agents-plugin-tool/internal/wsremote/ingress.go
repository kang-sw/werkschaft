package wsremote

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wswake"
)

func validSession(id string) bool { return wsmailbox.IsValidReplyID(id) }
func deliveryKey(r InboundRequest) string {
	sum := sha256.Sum256([]byte(tuple(r.ClientID, r.ConvID, r.EventID, r.SessionReplyID)))
	return hex.EncodeToString(sum[:])
}
func envelopeKey(session string, e wsmailbox.Envelope) string {
	// Maintenance may change this flag while queued; it is not identity.
	e.UndeliveredNotified = false
	b, _ := json.Marshal(e)
	sum := sha256.Sum256(b)
	return tuple(session, hex.EncodeToString(sum[:]))
}
func sanitize(raw string, limit int) string {
	var out strings.Builder
	n := 0
	for _, r := range raw {
		if unicode.IsControl(r) {
			continue
		}
		if n >= limit {
			break
		}
		n++
		switch r {
		case '[':
			out.WriteString("\\u005b")
		case ']':
			out.WriteString("\\u005d")
		default:
			out.WriteRune(r)
		}
	}
	return out.String()
}
func provenance(r InboundRequest, handle string) string {
	if r.ConvKind == DirectMessage {
		return fmt.Sprintf("[ws note: message from paired remote owner (1:1 remote chat). Reply with mailbox.send(to: %q). Ordinary assistant replies and whiteboard updates are not delivered there. In Code Mode, call mailbox.send through ws/do using ws.mailbox_send({...}); it is not a direct mcp__ws__mailbox_send tool.]", handle)
	}
	return fmt.Sprintf("[ws note: group room %s (members: %s). Sender: %s. Reply to the room with mailbox.send(to: %q). Ordinary assistant replies and whiteboard updates are not posted to the room. You may choose not to reply — staying silent is completely fine if you have nothing new to add. In Code Mode, call mailbox.send through ws/do using ws.mailbox_send({...}); it is not a direct mcp__ws__mailbox_send tool.]",
		strconv.Quote(sanitize(r.RoomTitle, 80)), strconv.Quote(sanitize(r.Members, 256)), strconv.Quote(sanitize(r.Sender, 64)), handle)
}
func bindingAllows(mode BindingMode, local bool) bool {
	return mode == RemoteBound || local && mode == LocalOnly
}
func validateRequest(r InboundRequest) error {
	if r.ClientID == "" || r.ConvID == "" || r.EventID == "" || !validSession(r.SessionReplyID) {
		return refusal(InvalidRequest, "client, conversation, event and local session reply ID are required")
	}
	if r.ConvKind != DirectMessage && r.ConvKind != Group {
		return refusal(InvalidRequest, "unknown conversation kind")
	}
	if (r.ClientID == "local-drawer") != r.TrustedLocal {
		return refusal(InvalidRequest, "reserved local-drawer requires trusted localhost source")
	}
	return nil
}
func eligible(class SessionClass) error {
	switch class {
	case AutoWake, ManualPoll:
		return nil
	case Stopped:
		return refusal(SessionStopped, "session is stopped")
	default:
		return refusal(SessionIneligible, "session cannot receive remote mail")
	}
}

// AdmitInbound persists prepared intent before calling Enqueue without locks.
// The admission linearizes its binding/eligibility check at preparation. A
// completed event retry does not re-enqueue while retained in inbound_dedupe
// (7 days, capped at 10,000 completed entries), even after mailbox eviction.
// Prepared retries require Enqueue's durable witness reconciliation.
func (s *Store) AdmitInbound(ctx context.Context, r InboundRequest) (AdmitResult, error) {
	if err := validateRequest(r); err != nil {
		return AdmitResult{}, err
	}
	key := deliveryKey(r)
	if err := s.acquire(ctx, key); err != nil {
		return AdmitResult{}, err
	}
	defer s.release(key)
	s.mu.Lock()
	if err := s.checkRoomRequestLocked(r); err != nil {
		s.mu.Unlock()
		return AdmitResult{}, err
	}
	prior, found := s.admissions[key]
	s.mu.Unlock()
	if found && prior.Status == "delivered" {
		if !sameInboundRequest(prior.Request, r) {
			return AdmitResult{}, refusal(InvalidRequest, "event ID reused with different content")
		}
		s.finalize(ctx, prior.Delivery)
		return AdmitResult{Handle: prior.Delivery.Handle, DeliveryKey: key, Duplicate: true, Class: prior.Delivery.Class}, nil
	}
	class := s.opts.Classify(r.SessionReplyID) // Live owner callback, outside locks.
	if err := eligible(class); err != nil {
		return AdmitResult{}, err
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return AdmitResult{}, ErrClosed
	}
	if !bindingAllows(s.binding(r.SessionReplyID), r.TrustedLocal) {
		s.mu.Unlock()
		return AdmitResult{}, refusal(SessionNotBound, "session binding does not permit this source")
	}
	if err := s.checkRoomRequestLocked(r); err != nil {
		s.mu.Unlock()
		return AdmitResult{}, err
	}
	a, exists := s.admissions[key]
	if exists {
		// A retry may not change the meaning of an event ID.
		if !sameInboundRequest(a.Request, r) {
			s.mu.Unlock()
			return AdmitResult{}, refusal(InvalidRequest, "event ID reused with different content")
		}
		if _, err := s.validatePeer(r.SessionReplyID, a.Delivery.Handle); err != nil {
			s.mu.Unlock()
			return AdmitResult{}, err
		}
	} else {
		var err error
		a, err = s.prepare(r, class, key)
		if err != nil {
			s.mu.Unlock()
			return AdmitResult{}, err
		}
	}
	s.mu.Unlock()
	result := AdmitResult{Handle: a.Delivery.Handle, DeliveryKey: key, Duplicate: exists, Class: a.Delivery.Class}
	if a.Status == "delivered" {
		s.finalize(ctx, a.Delivery)
		return result, nil
	}
	if s.opts.Enqueue == nil {
		return result, fmt.Errorf("wsremote: mailbox enqueue callback unavailable")
	}
	// No sidecar/store mutex, database transaction, or mailbox mutex is held.
	// The callback returns only after its mailbox transaction has unlocked.
	fresh, err := s.opts.Enqueue(ctx, a.Delivery)
	if err != nil {
		return result, err
	}
	if fresh {
		wswake.Mailbox.Wake()
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return result, ErrClosed
	}
	err = s.checkRoomRequestLocked(r)
	enqueuedDelivery := a.Delivery
	var retained bool
	a, retained = s.admissions[key] // Claim or account cleanup may race the callback.
	if err != nil || !retained {
		s.mu.Unlock()
		if !retained {
			s.finalize(ctx, enqueuedDelivery)
		}
		if err == nil {
			err = refusal(PeerUnavailable, "remote admission belongs to a previous account binding")
		}
		return result, err
	}
	receipt := s.event(a.Delivery, "receipt", "delivered_to_mailbox")
	err = s.write(func(tx *sql.Tx) error {
		_, e := tx.Exec("UPDATE inbound_dedupe SET status='delivered' WHERE delivery_key=?", key)
		return e
	}, s.deliveryReceipts(a, receipt))
	if err == nil {
		a.Status = "delivered"
		s.admissions[key] = a
	}
	s.mu.Unlock()
	if err != nil {
		return result, err
	}
	s.finalize(ctx, a.Delivery)
	return result, nil
}
func (s *Store) acquire(ctx context.Context, key string) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			return ErrClosed
		}
		wait, ok := s.flights[key]
		if !ok {
			s.flights[key] = make(chan struct{})
			s.mu.Unlock()
			return nil
		}
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-wait:
		}
	}
}
func (s *Store) release(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	close(s.flights[key])
	delete(s.flights, key)
}

func (s *Store) prepare(r InboundRequest, class SessionClass, key string) (admission, error) {
	var p PeerRecord
	active := s.active[tuple(r.ClientID, r.ConvID, r.SessionReplyID)]
	created := active == ""
	if created {
		var token [12]byte
		if _, err := rand.Read(token[:]); err != nil {
			return admission{}, err
		}
		p = PeerRecord{Handle: "id:remote-" + hex.EncodeToString(token[:]), ClientID: r.ClientID, ConvID: r.ConvID, ConvKind: r.ConvKind, RoomTitle: sanitize(r.RoomTitle, 80), SessionReplyID: r.SessionReplyID, CreatedAt: s.opts.Now(), TrustedLocal: r.TrustedLocal}
	} else {
		p = s.peers[active]
		if p.ConvKind != r.ConvKind || p.TrustedLocal != r.TrustedLocal {
			return admission{}, refusal(InvalidRequest, "conversation kind or source changed")
		}
	}
	// SentAt remains a legacy timestamp, made unique for durable envelope
	// correlation even when two identical bodies enter the same room at once.
	nano := s.opts.Now().UnixNano()
	if nano <= s.lastStamp {
		nano = s.lastStamp + 1
	}
	d := Delivery{Key: key, SessionReplyID: r.SessionReplyID, ClientID: r.ClientID, ConvID: r.ConvID, EventID: r.EventID, Handle: p.Handle, Class: class,
		Envelope: wsmailbox.Envelope{ReplyTo: p.Handle, Label: sanitize(r.Sender, 64), Content: provenance(r, p.Handle) + "\n" + r.Content, SentAt: stamp(time.Unix(0, nano))}}
	roomProvenance, roomOwned := s.roomHandleForRequest(r)
	if roomOwned && s.rooms.context.Binding != nil {
		r.RoomBinding = s.rooms.binding
	}
	a := admission{Request: r, Delivery: d, Status: "prepared"}
	reqJSON, _ := json.Marshal(r)
	deliveryJSON, _ := json.Marshal(d)
	err := s.write(func(tx *sql.Tx) error {
		if created {
			if _, e := tx.Exec("INSERT INTO remote_peers VALUES(?,?,?,?,?,?,?,NULL,?)", p.Handle, p.ClientID, p.ConvID, p.ConvKind, p.RoomTitle, p.SessionReplyID, stamp(p.CreatedAt), p.TrustedLocal); e != nil {
				return e
			}
		}
		if roomOwned {
			if err := saveRoomHandle(tx, p.Handle, roomProvenance); err != nil {
				return err
			}
		}
		_, e := tx.Exec("INSERT INTO inbound_dedupe(client_id,conv_id,event_id,session_reply_id,status,created_at,delivery_key,request_json,delivery_json) VALUES(?,?,?,?,?,?,?,?,?)",
			r.ClientID, r.ConvID, r.EventID, r.SessionReplyID, a.Status, stamp(s.opts.Now()), key, string(reqJSON), string(deliveryJSON))
		return e
	}, nil)
	if err != nil {
		return admission{}, err
	}
	if created {
		s.peers[p.Handle] = p
		s.active[peerKey(p)] = p.Handle
	}
	if roomOwned {
		if s.rooms.handles == nil {
			s.rooms.handles = map[string]roomHandle{}
		}
		s.rooms.handles[p.Handle] = roomProvenance
	}
	s.admissions[key] = a
	s.correlation[envelopeKey(r.SessionReplyID, d.Envelope)] = key
	s.lastStamp = nano
	return a, nil
}
func (s *Store) finalize(ctx context.Context, d Delivery) {
	if s.opts.Finalize != nil {
		if err := s.opts.Finalize(ctx, d); err != nil && s.opts.Logf != nil {
			s.opts.Logf("remote mailbox witness cleanup: %v", err)
		}
	}
}

// Deliveries returns every persisted immutable delivery from memory, including
// prepared admissions whose target queue may already have committed. Seed trusted
// input attribution from this snapshot before any runner can claim restored mail.
func (s *Store) Deliveries() []Delivery {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Delivery
	for _, a := range s.admissions {
		out = append(out, a.Delivery)
	}
	for _, a := range s.mesh.admissions {
		if a.Status != "refused" {
			out = append(out, a.Delivery)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// CompletedDeliveries returns a memory snapshot for startup witness cleanup.
// Entries are retained alongside canonical dedupe, so cleanup can be retried
// after a crash without trusting the bounded local history window.
func (s *Store) CompletedDeliveries() []Delivery {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Delivery
	for _, a := range s.admissions {
		if a.Status == "delivered" {
			out = append(out, a.Delivery)
		}
	}
	for _, a := range s.mesh.admissions {
		if a.Status == "delivered" {
			out = append(out, a.Delivery)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// Reconcile is run after the mailbox and live session classifier are ready.
// Prepared intents replay idempotently; completed intents only clean witnesses.
func (s *Store) Reconcile(ctx context.Context) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrClosed
	}
	if err := s.syncRoomBindingLocked(); err != nil {
		s.mu.Unlock()
		return err
	}
	var requests []InboundRequest
	var completed []Delivery
	for _, a := range s.admissions {
		if a.Status == "delivered" {
			completed = append(completed, a.Delivery)
		} else {
			requests = append(requests, a.Request)
		}
	}
	s.mu.Unlock()
	for _, d := range completed {
		s.finalize(ctx, d)
	}
	errs := []error{s.reconcileMesh(ctx), s.DeliverPendingRoomLocal(ctx)}
	for _, r := range requests {
		if _, err := s.AdmitInbound(ctx, r); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

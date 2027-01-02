package wsholdergo

import (
	"bytes"
	"container/list"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/regexcache"
)

const (
	maxShardBuckets  = 128
	maxShardsPerKey  = 8
	defaultShardRing = 32 << 20
	maxShardRing     = 1 << 30
)

type tenantSlotKey struct {
	harness string
	slot    string
}

type tenantBoot struct {
	maxSequence uint64
	spent       [tenantReplayWindow / 64]uint64
	floors      map[tenantSlotKey]uint64
}

type tenantBucketKey struct {
	boot string
	key  ShardKey
}

type tenantBucket struct {
	key     tenantBucketKey
	entries []*tenantEntry
	lru     *list.Element
}

type tenantEntry struct {
	id      string
	boot    string
	key     ShardKey
	service *Service
	bucket  *tenantBucket
}

func (s *Service) ensureTenantMapsLocked() {
	if s.tenants == nil {
		s.tenants = make(map[string]*tenantEntry)
	}
	if s.tenantBoots == nil {
		s.tenantBoots = make(map[string]*tenantBoot)
	}
	if s.tenantBuckets == nil {
		s.tenantBuckets = make(map[tenantBucketKey]*tenantBucket)
	}
}

func parseTenantInstanceID(id string) (string, uint64, error) {
	if !validHex(id, 32) {
		return "", 0, bad("candidate_instance_id must be 32 lowercase hex")
	}
	incarnation, err := strconv.ParseUint(id[16:], 16, 64)
	if err != nil || incarnation == 0 {
		return "", 0, bad("candidate_instance_id must have a nonzero incarnation")
	}
	return id[:16], incarnation, nil
}

func validateShardLaunchSession(raw json.RawMessage) (json.RawMessage, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, bad("session is required")
	}
	if len(raw) > maxTenantSessionBytes {
		return nil, bad("session exceeds 16 KiB")
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, bad("session must be a JSON object")
	}
	var v any
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return nil, bad("session must be JSON")
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return nil, bad("session must contain one JSON value")
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return nil, bad("session must be a JSON object")
	}
	normalized, err := json.Marshal(obj)
	if err != nil {
		return nil, bad("session must be JSON")
	}
	if len(normalized) > maxTenantSessionBytes {
		return nil, bad("session exceeds 16 KiB")
	}
	return normalized, nil
}

func validateShardLaunchRing(o ShardLaunchOptions) (int, error) {
	ring := o.RingBytes
	if ring == 0 {
		ring = defaultShardRing
	}
	if ring < 1 || ring > maxShardRing {
		return 0, bad("ring_bytes must be 1..1073741824")
	}
	if o.RingCeilingBytes < 0 || o.RingCeilingBytes > maxShardRing {
		return 0, bad("ring_ceiling_bytes must be 0..1073741824")
	}
	if o.RingSkip != "" {
		if _, err := regexcache.Compile("^(?:" + o.RingSkip + ")"); err != nil {
			return 0, bad("invalid ring_skip pattern")
		}
	}
	return ring, nil
}

func shardAdapterName(harness string) string {
	if harness == "pi-rpc" {
		return ShardAdapterFramed
	}
	return harness
}

func (s *Service) buildTenantCandidate(o ShardLaunchOptions, id string) (t *Service, starter ShardStarter, err error) {
	g := &tenantPanicGuard{core: s, key: o.ShardKey, fault: make(chan struct{})}
	guarded := &tenantStarter{guard: g, done: make(chan struct{})}
	g.starter = guarded
	starter = guarded
	defer func() {
		if recover() != nil {
			g.fail()
			err = refusal("quarantined", "tenant adapter panicked before admission")
		}
	}()
	factory := s.opts.ShardAdapters
	if factory == nil {
		return nil, guarded, refusal("adapter", "shard adapter factory is unavailable")
	}
	// Raw adapter diagnostics are not a trusted panic boundary. Only the
	// guard's sanitized function-name stack may reach the tenant diagnostics
	// sink; adapter-local output can include panic payloads or credentials.
	guarded.raw, err = factory(shardAdapterName(o.Harness), s.opts.ShardNeutralDir, io.Discard)
	if err != nil {
		return nil, guarded, refusal("adapter", "shard adapter factory failed")
	}
	if guarded.raw == nil {
		return nil, guarded, refusal("adapter", "shard adapter factory returned no starter")
	}
	if registrar, ok := guarded.raw.(TenantPanicHandlerSetter); ok {
		registrar.SetTenantPanicHandler(g.fail)
	}
	t, err = s.newTenant(id, guarded)
	if t != nil {
		s.mu.Lock()
		t.tenantPanic = g
		g.tenant = t
		if g.failed {
			g.quarantineLocked()
			err = refusal("quarantined", "tenant adapter panicked before admission")
		}
		s.mu.Unlock()
	}
	return t, guarded, err
}

func (s *Service) releaseTenantPinLocked() {
	if s.tenantPins > 0 {
		s.tenantPins--
	}
	if s.tenantPins == 0 {
		s.resetIdleLocked()
		s.scheduleLocked()
	}
	s.maybeCloseLocked()
}

func (s *Service) watchTenantDoneLocked(entry *tenantEntry) {
	go func() {
		<-entry.service.Done()
		s.mu.Lock()
		s.forgetTenantLocked(entry)
		s.mu.Unlock()
	}()
}

func (s *Service) touchTenantBucketLocked(b *tenantBucket) {
	if b != nil {
		s.tenantLRU.MoveToBack(b.lru)
	}
}

func (s *Service) unlinkTenantBucketLocked(b *tenantBucket) {
	if b != nil && s.tenantBuckets[b.key] == b {
		delete(s.tenantBuckets, b.key)
		s.tenantLRU.Remove(b.lru)
		b.lru = nil
	}
}

func (s *Service) pruneTenantBucketLocked(b *tenantBucket) {
	if b == nil {
		return
	}
	kept := b.entries[:0]
	for _, e := range b.entries {
		if e != nil && e.service != nil && e.service.state == "accepting" {
			kept = append(kept, e)
			continue
		}
		if e != nil && e.bucket == b {
			e.bucket = nil
		}
	}
	for i := len(kept); i < len(b.entries); i++ {
		b.entries[i] = nil
	}
	b.entries = kept
	if len(b.entries) == 0 {
		s.unlinkTenantBucketLocked(b)
	}
}

func (s *Service) removeTenantFromBucketLocked(e *tenantEntry) {
	if e == nil {
		return
	}
	b := e.bucket
	if b == nil {
		return
	}
	for i, cur := range b.entries {
		if cur == e {
			copy(b.entries[i:], b.entries[i+1:])
			b.entries[len(b.entries)-1] = nil
			b.entries = b.entries[:len(b.entries)-1]
			break
		}
	}
	e.bucket = nil
	if len(b.entries) == 0 {
		s.unlinkTenantBucketLocked(b)
	}
}

// Evict only one indexed bucket (at most eight tenants). Detached residents
// remain charged to tenantPins until their services and cleanup have finished.
func (s *Service) evictTenantBucketIfNeededLocked() {
	if len(s.tenantBuckets) < maxShardBuckets {
		return
	}
	victim := s.tenantLRU.Front().Value.(*tenantBucket)
	s.unlinkTenantBucketLocked(victim)
	for _, e := range victim.entries {
		e.bucket = nil
		e.service.enterDrainLocked()
	}
	victim.entries = nil
}

func (s *Service) addTenantToBucketLocked(e *tenantEntry) {
	s.ensureTenantMapsLocked()
	bk := tenantBucketKey{boot: e.boot, key: e.key}
	b := s.tenantBuckets[bk]
	if b == nil {
		s.evictTenantBucketIfNeededLocked()
		b = &tenantBucket{key: bk}
		b.lru = s.tenantLRU.PushBack(b)
		s.tenantBuckets[bk] = b
	}
	b.entries = append(b.entries, e)
	e.bucket = b
	s.touchTenantBucketLocked(b)
}

func (s *Service) touchTenantEntryLocked(e *tenantEntry) {
	b := e.bucket
	if b == nil {
		return
	}
	for i, cur := range b.entries {
		if cur == e {
			copy(b.entries[i:], b.entries[i+1:])
			b.entries[len(b.entries)-1] = e
			break
		}
	}
	s.touchTenantBucketLocked(b)
}

func reserveTenantChildLocked(t *Service, o ShardLaunchOptions) (string, error) {
	id, err := t.reserveLocked()
	if err != nil {
		return "", err
	}
	c := t.children[id]
	c.shardLaunch = &shardReservation{
		ringBytes: o.RingBytes,
		ringSkip:  strings.Clone(o.RingSkip),
		ringPulse: strings.Clone(o.RingPulse),
	}
	c.session = append(json.RawMessage(nil), o.Session...)
	c.ring.limit = int64(o.RingBytes)
	c.pulse = c.shardLaunch.ringPulse
	return id, nil
}

func (s *Service) tryReserveFromBucketLocked(boot string, key ShardKey, o ShardLaunchOptions, conn *serverConn, requestID uint64) (string, bool, error) {
	bk := tenantBucketKey{boot: boot, key: key}
	b := s.tenantBuckets[bk]
	if b == nil {
		return "", false, nil
	}
	s.pruneTenantBucketLocked(b)
	if s.tenantBuckets[bk] != b {
		return "", false, nil
	}
	for i := len(b.entries) - 1; i >= 0; i-- {
		if i >= len(b.entries) {
			continue
		}
		e := b.entries[i]
		// Transport refusal must not spend a child allocation, and a full
		// instance must still allow selection of a healthy overflow sibling.
		t := e.service
		if t.state == "accepting" && !t.lifetimeExhaustedLocked() && t.active+t.pending < t.opts.Limits.LiveEntries && t.allocation != ^uint64(0) {
			if err := conn.bindTenantCallLocked(requestID, t); err != nil {
				return "", true, err
			}
		}
		id, err := reserveTenantChildLocked(e.service, o)
		if err == nil {
			s.touchTenantEntryLocked(e)
			return id, true, nil
		}
		var failure *Error
		if !errors.As(err, &failure) || !failure.PreAdmission || failure.Uncertain ||
			(failure.Code != "capacity" && failure.Code != "draining") {
			return "", true, err
		}
		if failure.Code == "draining" {
			s.removeTenantFromBucketLocked(e)
		}
	}
	if len(b.entries) >= maxShardsPerKey {
		return "", true, refusal("capacity", "shard slot overflow capacity reached")
	}
	return "", false, nil
}

func (s *Service) liftTenantKeyLocked(boot string, key ShardKey) ShardKey {
	if b := s.tenantBoots[boot]; b != nil {
		if floor := b.floors[tenantSlotKey{harness: key.Harness, slot: key.Slot}]; floor > key.CredGen {
			key.CredGen = floor
		}
	}
	return key
}

// The construction pin covers cleanup as well as factory residency. A blocked
// CloseHost cannot create unbounded detached candidates outside the outer cap.
func (s *Service) discardTenantCandidate(t *Service, starter ShardStarter) {
	if t != nil {
		// A drain callback may already own cleanup. Join that lifecycle instead
		// of calling CloseHost concurrently or releasing its pin early.
		s.mu.Lock()
		t.enterDrainLocked()
		t.maybeCloseLocked()
		s.mu.Unlock()
		go func() {
			<-t.Done()
			s.mu.Lock()
			s.releaseTenantPinLocked()
			s.mu.Unlock()
		}()
		return
	}
	// Failed factories can still return an owned host. Keep the construction
	// pin until CloseHost succeeds, just as for an indexed tenant.
	go func() {
		if starter != nil {
			for delay := time.Second; ; delay = min(2*delay, 30*time.Second) {
				if err := starter.CloseHost(); err == nil {
					break
				}
				ready := make(chan struct{})
				s.opts.Clock.AfterFunc(delay, func() { close(ready) })
				<-ready
			}
			starter.SetDrain(nil)
		}
		s.mu.Lock()
		s.releaseTenantPinLocked()
		s.mu.Unlock()
	}()
}

// shardLaunch spends each valid candidate before any reservation or factory
// attempt. The bounded replay window accepts concurrent out-of-order candidates;
// neither failed attempts nor candidates unused by sharing can be replayed.
func (s *Service) shardLaunch(o ShardLaunchOptions) (string, error) {
	return s.shardLaunchOnConnection(o, nil, 0)
}
func (s *Service) shardLaunchOnConnection(o ShardLaunchOptions, conn *serverConn, requestID uint64) (string, error) {
	boot, incarnation, err := parseTenantInstanceID(o.CandidateInstanceID)
	if err != nil {
		return "", err
	}
	// Compute bounded validation outside the lifecycle lock, but spend the
	// candidate before returning any payload validation error.
	validationErr := validateTenantLaunch(o)
	var session json.RawMessage
	var ring int
	if validationErr == nil {
		session, validationErr = validateShardLaunchSession(o.Session)
	}
	if validationErr == nil {
		ring, validationErr = validateShardLaunchRing(o)
	}

	s.mu.Lock()
	if holderKind(s.endpoint.Kind) != holderCore {
		s.mu.Unlock()
		return "", refusal("identity", "shard launch requires Core holder")
	}
	s.ensureTenantMapsLocked()
	if err := s.spendTenantCandidateLocked(boot, incarnation); err != nil {
		s.mu.Unlock()
		return "", err
	}
	if validationErr != nil {
		s.mu.Unlock()
		return "", validationErr
	}
	if s.state != "accepting" {
		s.mu.Unlock()
		return "", refusal("draining", "holder is draining")
	}
	if o.CandidateInstanceID == s.endpoint.ID {
		s.mu.Unlock()
		return "", refusal("identity", "candidate instance id collides with Core identity")
	}
	o.Session, o.RingBytes = session, ring
	key := s.liftTenantKeyLocked(boot, o.ShardKey)
	if s.tenantKeyCoolingLocked(key) {
		s.mu.Unlock()
		return "", refusal("quarantined", "shard key is cooling down")
	}
	if id, found, err := s.tryReserveFromBucketLocked(boot, key, o, conn, requestID); found {
		s.mu.Unlock()
		return id, err
	}
	if s.tenantPins >= maxTenantResidents {
		s.mu.Unlock()
		return "", refusal("capacity", "resident tenant capacity reached")
	}
	key.Harness = strings.Clone(key.Harness)
	key.Slot = strings.Clone(key.Slot)
	key.Profile = strings.Clone(key.Profile)
	// Keep only bounded, independently owned launch metadata while the factory
	// is outside the lock. Sidecar settings are not used by tenant Spawn.
	o.ShardKey = key
	o.CandidateInstanceID = strings.Clone(o.CandidateInstanceID)
	o.RingSkip = strings.Clone(o.RingSkip)
	o.RingPulse = strings.Clone(o.RingPulse)
	o.ExitCopy = ""
	building := &tenantAdmission{boot: strings.Clone(boot), key: key}
	pending := s.tenantBuilding.PushBack(building)
	s.tenantPins++
	s.resetIdleLocked()
	s.scheduleLocked()
	s.mu.Unlock()

	t, starter, err := s.buildTenantCandidate(o, o.CandidateInstanceID)
	s.mu.Lock()
	s.tenantBuilding.Remove(pending)
	if err == nil && (s.state != "accepting" || building.drained || s.tenantKeyCoolingLocked(key)) {
		err = refusal("draining", "holder or selected shard key is draining")
	}
	if err != nil {
		s.mu.Unlock()
		s.discardTenantCandidate(t, starter)
		return "", err
	}
	key = s.liftTenantKeyLocked(boot, key)
	if t.tenantPanic != nil {
		t.tenantPanic.key = key
	}
	if s.tenantKeyCoolingLocked(key) {
		s.mu.Unlock()
		s.discardTenantCandidate(t, starter)
		return "", refusal("quarantined", "shard key is cooling down")
	}
	if id, found, err := s.tryReserveFromBucketLocked(boot, key, o, conn, requestID); found {
		s.mu.Unlock()
		s.discardTenantCandidate(t, starter)
		return id, err
	}
	entry := &tenantEntry{id: o.CandidateInstanceID, boot: building.boot, key: key, service: t}
	s.tenants[entry.id] = entry
	s.addTenantToBucketLocked(entry)
	var id string
	err = conn.bindTenantCallLocked(requestID, t)
	if err == nil {
		id, err = reserveTenantChildLocked(t, o)
	}
	if err != nil {
		delete(s.tenants, entry.id)
		s.removeTenantFromBucketLocked(entry)
		s.mu.Unlock()
		s.discardTenantCandidate(t, starter)
		return "", err
	}
	s.watchTenantDoneLocked(entry)
	s.mu.Unlock()
	return id, nil
}

// shardDrain selects tenants by exact boot, harness, slot and optional profile.
// A positive credential generation raises the boot-scoped floor and drains
// only matching tenants below it; zero drains current matches without raising
// the floor. Active children stay attached and retirement remains per tenant.
func (s *Service) shardDrain(o ShardDrainOptions) error {
	if err := validateShardDrainOptions(o); err != nil {
		return err
	}
	if err := validateTenantKey(o.Harness, o.Slot, o.Profile); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if holderKind(s.endpoint.Kind) != holderCore {
		return refusal("identity", "shard drain requires Core holder")
	}
	s.ensureTenantMapsLocked()
	slot := tenantSlotKey{harness: o.Harness, slot: o.Slot}
	boot := s.tenantBoots[o.DaemonBootNonce]
	if o.CredGen > 0 {
		if boot != nil {
			if _, exists := boot.floors[slot]; !exists && len(boot.floors) >= maxTenantFloors {
				return refusal("capacity", "tenant credential floor capacity reached")
			}
		} else {
			var err error
			boot, err = s.tenantBootLocked(o.DaemonBootNonce)
			if err != nil {
				return err
			}
		}
		if o.CredGen > boot.floors[slot] {
			slot = tenantSlotKey{harness: strings.Clone(o.Harness), slot: strings.Clone(o.Slot)}
			boot.floors[slot] = o.CredGen
		}
	}
	var floor uint64
	if boot != nil {
		floor = boot.floors[slot]
	}
	// A zero/profile drain is transient: cancel only matching in-flight
	// construction, without retaining an unbounded set of drain tombstones.
	for el := s.tenantBuilding.Front(); el != nil; el = el.Next() {
		b := el.Value.(*tenantAdmission)
		if tenantDrainMatches(b.boot, b.key, o, floor) {
			b.drained = true
		}
	}
	for _, e := range s.tenants {
		if !tenantDrainMatches(e.boot, e.key, o, floor) {
			continue
		}
		s.removeTenantFromBucketLocked(e)
		if e.service != nil {
			// Explicit profile/credential drains revoke unspawned reservations;
			// idle, lifetime and bucket retirement preserve ordinary expiry.
			e.service.invalidateReservationsLocked()
			if e.service.idleAt.IsZero() {
				e.service.resetIdleLocked()
			}
			e.service.enterDrainLocked()
			e.service.scheduleLocked()
			e.service.maybeCloseLocked()
		}
	}
	return nil
}

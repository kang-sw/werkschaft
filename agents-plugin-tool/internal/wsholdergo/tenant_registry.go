package wsholdergo

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strconv"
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
	floors      map[tenantSlotKey]uint64
}

type tenantBucketKey struct {
	boot string
	key  ShardKey
}

type tenantBucket struct {
	key     tenantBucketKey
	entries []*tenantEntry
	used    uint64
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
	if len(raw) > 16<<10 {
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
	if len(normalized) > 16<<10 {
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
		if _, err := regexp.Compile("^(?:" + o.RingSkip + ")"); err != nil {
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

func (s *Service) buildTenantCandidate(o ShardLaunchOptions, id string) (*Service, ShardStarter, error) {
	factory := s.opts.ShardAdapters
	if factory == nil {
		return nil, nil, refusal("adapter", "shard adapter factory is unavailable")
	}
	starter, err := factory(shardAdapterName(o.Harness), s.opts.ShardNeutralDir, s.opts.ShardDiagnostics)
	if err != nil {
		if starter != nil {
			_ = starter.CloseHost()
		}
		return nil, nil, refusal("adapter", "shard adapter factory failed: "+err.Error())
	}
	if starter == nil {
		return nil, nil, refusal("adapter", "shard adapter factory returned no starter")
	}
	t, err := s.newTenant(id, starter)
	if err != nil {
		_ = starter.CloseHost()
		return nil, nil, err
	}
	return t, starter, nil
}

func (s *Service) releaseTenantPinLocked() {
	if s.tenantPins > 0 {
		s.tenantPins--
	}
	s.maybeCloseLocked()
}

func (s *Service) watchTenantDoneLocked(entry *tenantEntry) {
	go func() {
		<-entry.service.Done()
		s.mu.Lock()
		if cur := s.tenants[entry.id]; cur == entry {
			delete(s.tenants, entry.id)
		}
		s.removeTenantFromBucketLocked(entry)
		s.releaseTenantPinLocked()
		s.mu.Unlock()
	}()
}

func (s *Service) touchTenantBucketLocked(b *tenantBucket) {
	if b == nil {
		return
	}
	s.tenantUse++
	b.used = s.tenantUse
}

func (s *Service) unlinkTenantBucketLocked(b *tenantBucket) {
	if b == nil {
		return
	}
	if s.tenantBuckets[b.key] == b {
		delete(s.tenantBuckets, b.key)
	}
}

func tenantEntryEligible(e *tenantEntry) bool {
	return e != nil && e.service != nil && e.service.state == "accepting"
}

func (s *Service) pruneTenantBucketLocked(b *tenantBucket) {
	if b == nil {
		return
	}
	kept := b.entries[:0]
	for _, e := range b.entries {
		if tenantEntryEligible(e) {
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

func (s *Service) evictTenantBucketIfNeededLocked() {
	for len(s.tenantBuckets) >= maxShardBuckets {
		var victim *tenantBucket
		for _, b := range s.tenantBuckets {
			if victim == nil || b.used < victim.used {
				victim = b
			}
		}
		if victim == nil {
			return
		}
		delete(s.tenantBuckets, victim.key)
		for _, e := range victim.entries {
			if e == nil {
				continue
			}
			if e.bucket == victim {
				e.bucket = nil
			}
			if e.service != nil && e.service.state == "accepting" {
				e.service.enterDrainLocked()
			}
		}
		victim.entries = nil
	}
}

func (s *Service) addTenantToBucketLocked(e *tenantEntry) {
	s.ensureTenantMapsLocked()
	bk := tenantBucketKey{boot: e.boot, key: e.key}
	b := s.tenantBuckets[bk]
	if b == nil {
		s.evictTenantBucketIfNeededLocked()
		b = &tenantBucket{key: bk}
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

func reserveTenantChildLocked(t *Service, session json.RawMessage, ring int, pulse string) (string, error) {
	id, err := t.reserveLocked()
	if err != nil {
		return "", err
	}
	c := t.children[id]
	if c == nil {
		return "", refusal("draining", "reserved child is unavailable")
	}
	c.session = append(json.RawMessage(nil), session...)
	if ring > 0 {
		c.ring.limit = int64(ring)
	}
	if pulse != "" {
		c.pulse = pulse
	}
	return id, nil
}

func tenantReservationRetryable(err error) bool {
	var e *Error
	if !errors.As(err, &e) || !e.PreAdmission || e.Uncertain {
		return false
	}
	return e.Code == "capacity" || e.Code == "draining"
}

func isTenantDrainingError(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == "draining"
}

func (s *Service) tryReserveFromBucketLocked(boot string, key ShardKey, session json.RawMessage, ring int, pulse string) (string, *tenantEntry, bool, error) {
	bk := tenantBucketKey{boot: boot, key: key}
	b := s.tenantBuckets[bk]
	if b == nil {
		return "", nil, false, nil
	}
	s.pruneTenantBucketLocked(b)
	if s.tenantBuckets[bk] != b {
		return "", nil, false, nil
	}
	for i := len(b.entries) - 1; i >= 0; i-- {
		if i >= len(b.entries) {
			continue
		}
		e := b.entries[i]
		id, err := reserveTenantChildLocked(e.service, session, ring, pulse)
		if err == nil {
			s.touchTenantEntryLocked(e)
			return id, e, true, nil
		}
		if !tenantReservationRetryable(err) {
			return "", nil, true, err
		}
		if isTenantDrainingError(err) {
			s.removeTenantFromBucketLocked(e)
		}
	}
	if len(b.entries) >= maxShardsPerKey {
		return "", nil, true, refusal("capacity", "shard slot overflow capacity reached")
	}
	return "", nil, false, nil
}

func (s *Service) liftTenantKeyLocked(boot string, key ShardKey) ShardKey {
	if b := s.tenantBoots[boot]; b != nil {
		if floor := b.floors[tenantSlotKey{harness: key.Harness, slot: key.Slot}]; floor > key.CredGen {
			key.CredGen = floor
		}
	}
	return key
}

func discardTenantCandidate(t *Service, starter ShardStarter) {
	if starter != nil {
		_ = starter.CloseHost()
	}
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.state != "closed" {
		t.state = "closed"
		t.retired = true
		t.timerGeneration++
		if t.timer != nil {
			t.timer.Stop()
			t.timer = nil
		}
		close(t.done)
	}
	t.mu.Unlock()
}

// shardLaunch reserves a child on an eligible same-boot/key tenant or creates
// a new tenant from the candidate identity. Factory and adapter work runs
// outside the shared lifecycle lock; state, floors, reuse and capacity are
// rechecked before publication.
func (s *Service) shardLaunch(o ShardLaunchOptions) (string, error) {
	if err := validateShardLaunchOptions(o); err != nil {
		return "", err
	}
	boot, incarnation, err := parseTenantInstanceID(o.CandidateInstanceID)
	if err != nil {
		return "", err
	}
	session, err := validateShardLaunchSession(o.Session)
	if err != nil {
		return "", err
	}
	ring, err := validateShardLaunchRing(o)
	if err != nil {
		return "", err
	}

	s.mu.Lock()
	if holderKind(s.endpoint.Kind) != holderCore {
		s.mu.Unlock()
		return "", refusal("identity", "shard launch requires Core holder")
	}
	if s.state != "accepting" {
		s.mu.Unlock()
		return "", refusal("draining", "holder is draining")
	}
	if o.CandidateInstanceID == s.endpoint.ID {
		s.mu.Unlock()
		return "", refusal("identity", "candidate instance id collides with Core identity")
	}
	s.ensureTenantMapsLocked()
	key := s.liftTenantKeyLocked(boot, o.ShardKey)
	bootRec := s.tenantBoots[boot]

	if existing := s.tenants[o.CandidateInstanceID]; existing != nil {
		if existing.boot != boot || existing.key != key {
			s.mu.Unlock()
			return "", refusal("id_conflict", "candidate instance id belongs to another shard key")
		}
		if existing.service == nil || existing.service.state != "accepting" {
			s.mu.Unlock()
			return "", refusal("draining", "holder is draining")
		}
		id, err := reserveTenantChildLocked(existing.service, session, ring, o.RingPulse)
		if err == nil {
			s.touchTenantEntryLocked(existing)
		}
		s.mu.Unlock()
		return id, err
	}
	if bootRec != nil && incarnation <= bootRec.maxSequence {
		s.mu.Unlock()
		return "", refusal("id_conflict", "candidate instance id was already allocated")
	}
	if id, _, found, err := s.tryReserveFromBucketLocked(boot, key, session, ring, o.RingPulse); found {
		s.mu.Unlock()
		return id, err
	}

	if bootRec == nil {
		bootRec = &tenantBoot{floors: make(map[tenantSlotKey]uint64)}
		s.tenantBoots[boot] = bootRec
	}
	bootRec.maxSequence = incarnation
	s.tenantPins++
	s.mu.Unlock()

	t, starter, err := s.buildTenantCandidate(o, o.CandidateInstanceID)
	if err != nil {
		s.mu.Lock()
		s.releaseTenantPinLocked()
		s.mu.Unlock()
		return "", err
	}

	s.mu.Lock()
	if s.state != "accepting" {
		s.releaseTenantPinLocked()
		s.mu.Unlock()
		discardTenantCandidate(t, starter)
		return "", refusal("draining", "holder is draining")
	}
	key = s.liftTenantKeyLocked(boot, key)
	if id, _, found, err := s.tryReserveFromBucketLocked(boot, key, session, ring, o.RingPulse); found {
		s.releaseTenantPinLocked()
		s.mu.Unlock()
		discardTenantCandidate(t, starter)
		return id, err
	}
	entry := &tenantEntry{id: o.CandidateInstanceID, boot: boot, key: key, service: t}
	s.ensureTenantMapsLocked()
	s.tenants[entry.id] = entry
	s.addTenantToBucketLocked(entry)
	id, err := reserveTenantChildLocked(t, session, ring, o.RingPulse)
	if err != nil {
		delete(s.tenants, entry.id)
		s.removeTenantFromBucketLocked(entry)
		s.releaseTenantPinLocked()
		s.mu.Unlock()
		discardTenantCandidate(t, starter)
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
	s.mu.Lock()
	defer s.mu.Unlock()
	if holderKind(s.endpoint.Kind) != holderCore {
		return refusal("identity", "shard drain requires Core holder")
	}
	s.ensureTenantMapsLocked()
	slot := tenantSlotKey{harness: o.Harness, slot: o.Slot}
	boot := s.tenantBoots[o.DaemonBootNonce]
	if o.CredGen > 0 {
		if boot == nil {
			boot = &tenantBoot{floors: make(map[tenantSlotKey]uint64)}
			s.tenantBoots[o.DaemonBootNonce] = boot
		}
		if boot.floors == nil {
			boot.floors = make(map[tenantSlotKey]uint64)
		}
		if o.CredGen > boot.floors[slot] {
			boot.floors[slot] = o.CredGen
		}
	}
	if boot == nil {
		return nil
	}
	floor := boot.floors[slot]
	for _, e := range s.tenants {
		if e == nil || e.boot != o.DaemonBootNonce || e.key.Harness != o.Harness || e.key.Slot != o.Slot {
			continue
		}
		if o.Profile != nil && e.key.Profile != *o.Profile {
			continue
		}
		if o.CredGen > 0 && e.key.CredGen >= floor {
			continue
		}
		s.removeTenantFromBucketLocked(e)
		if e.service != nil {
			e.service.enterDrainLocked()
		}
	}
	return nil
}

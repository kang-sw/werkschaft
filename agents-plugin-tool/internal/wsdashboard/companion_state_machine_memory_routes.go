package wsdashboard

import (
	"container/heap"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
	"unicode/utf8"
)

// Ephemeral companion state-machine memory: a RAM-only per-pack mirror of the
// host page's snapshot. No disk I/O, no session IDs, and no payload logging on
// this path; a daemon restart starts empty.

const (
	companionSMMemoryRoute      = companionPacksRoute + "/{id}/state-machine/memory"
	companionSMMemorySavedAt    = "X-Companion-Memory-Saved-At-Ms"
	companionSMMemoryExpiresAt  = "X-Companion-Memory-Expires-At-Ms"
	companionSMMemoryMaxBytes   = 1024
	companionSMMemoryMaxSlots   = 64
	companionSMMemoryTTLMaxMs   = 1800000
	companionSMMemoryBodyCap    = 64 << 10
	companionSMMemoryMaxSafeMs  = 9007199254740991
	companionSMMemoryParseDepth = 32
)

const (
	companionSMMemoryPrefix = `{"schema":1,"value":`
	companionSMMemoryMid    = `,"savedAtMs":`
	companionSMMemoryTTLKey = `,"ttlMs":`
)

// companionStateMachineMemoryStore is the daemon-owned zero-value store. Slots
// expire lazily: a min-heap by deadline lets a mutation purge only entries
// already due (an O(1) peek when none is), never a full-collection scan.
type companionStateMachineMemoryStore struct {
	mu             sync.Mutex
	slots          map[string]companionSMMemorySlot
	expiry         companionSMMemoryExpiryHeap
	nextGeneration uint64
}

type companionSMMemorySlot struct {
	snapshot    []byte
	expiresAtMs int64
	generation  uint64
}

type companionSMMemoryExpiryEntry struct {
	expiresAtMs int64
	packID      string
	generation  uint64
}

type companionSMMemoryExpiryHeap []companionSMMemoryExpiryEntry

func (h companionSMMemoryExpiryHeap) Len() int { return len(h) }

func (h companionSMMemoryExpiryHeap) Less(i, j int) bool {
	if h[i].expiresAtMs != h[j].expiresAtMs {
		return h[i].expiresAtMs < h[j].expiresAtMs
	}
	return h[i].packID < h[j].packID
}

func (h companionSMMemoryExpiryHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }

func (h *companionSMMemoryExpiryHeap) Push(x any) {
	*h = append(*h, x.(companionSMMemoryExpiryEntry))
}

func (h *companionSMMemoryExpiryHeap) Pop() any {
	old := *h
	entry := old[len(old)-1]
	*h = old[:len(old)-1]
	return entry
}

func (s *companionStateMachineMemoryStore) get(packID string, nowMs int64) ([]byte, int64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	slot, ok := s.slots[packID]
	if !ok {
		return nil, 0, false
	}
	if nowMs >= slot.expiresAtMs {
		delete(s.slots, packID)
		return nil, 0, false
	}
	return slot.snapshot, slot.expiresAtMs, true
}

func (s *companionStateMachineMemoryStore) delete(packID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.slots, packID)
}

type companionSMMemoryPutOutcome int

const (
	companionSMMemoryPutOK companionSMMemoryPutOutcome = iota
	companionSMMemoryPutInvalid
	companionSMMemoryPutGone
	companionSMMemoryPutFull
)

// put commits under the store lock: pack membership is rechecked (a body that
// blocked while the pack was unpublished must not resurrect it), the deadline
// is revalidated against the injected clock, and only then is capacity
// judged against live slots after the due-expiry purge.
func (s *companionStateMachineMemoryStore) put(packID string, snapshot []byte, savedAtMs, expiresAtMs int64, known func() bool, now func() int64) companionSMMemoryPutOutcome {
	s.mu.Lock()
	defer s.mu.Unlock()
	if known != nil && !known() {
		return companionSMMemoryPutGone
	}
	nowMs := now()
	if savedAtMs > nowMs || expiresAtMs <= nowMs {
		return companionSMMemoryPutInvalid
	}
	s.purgeExpiredLocked(nowMs)
	if _, exists := s.slots[packID]; !exists && len(s.slots) >= companionSMMemoryMaxSlots {
		return companionSMMemoryPutFull
	}
	if s.slots == nil {
		s.slots = make(map[string]companionSMMemorySlot)
	}
	s.nextGeneration++
	generation := s.nextGeneration
	s.slots[packID] = companionSMMemorySlot{snapshot: snapshot, expiresAtMs: expiresAtMs, generation: generation}
	heap.Push(&s.expiry, companionSMMemoryExpiryEntry{expiresAtMs: expiresAtMs, packID: packID, generation: generation})
	if len(s.expiry) > 4*len(s.slots)+64 {
		s.rebuildExpiryLocked()
	}
	return companionSMMemoryPutOK
}

func (s *companionStateMachineMemoryStore) purgeExpiredLocked(nowMs int64) {
	for len(s.expiry) > 0 && s.expiry[0].expiresAtMs <= nowMs {
		entry := heap.Pop(&s.expiry).(companionSMMemoryExpiryEntry)
		if slot, ok := s.slots[entry.packID]; ok && slot.generation == entry.generation {
			delete(s.slots, entry.packID)
		}
	}
}

// rebuildExpiryLocked drops stale heap entries left by replacements/deletes.
// It is bounded by the live slot count and only runs once stale entries
// outnumber live slots several times over.
func (s *companionStateMachineMemoryStore) rebuildExpiryLocked() {
	entries := make(companionSMMemoryExpiryHeap, 0, len(s.slots))
	for packID, slot := range s.slots {
		entries = append(entries, companionSMMemoryExpiryEntry{
			expiresAtMs: slot.expiresAtMs,
			packID:      packID,
			generation:  slot.generation,
		})
	}
	s.expiry = entries
	heap.Init(&s.expiry)
}

// companionSMMemoryNowMs is the store clock: the injected test seam when set,
// else the wall clock. It returns epoch milliseconds.
func (d *Daemon) companionSMMemoryNowMs() int64 {
	now := time.Now()
	if d.smMemoryNow != nil {
		now = d.smMemoryNow()
	}
	return now.UnixMilli()
}

func (d *Daemon) companionSMMemoryPackStatus(id string) int {
	snapshot := d.companionPacks.active.Load()
	if snapshot == nil {
		return http.StatusServiceUnavailable
	}
	if snapshot.byID[id] == nil {
		return http.StatusNotFound
	}
	return http.StatusOK
}

// companionSMMemoryPackGate answers (and returns false) unless the pack is in
// the currently published catalog. A cold, unpublished catalog is 503: the
// memory path never triggers a lazy catalog load.
func (d *Daemon) companionSMMemoryPackGate(w http.ResponseWriter, r *http.Request, id string) bool {
	switch d.companionSMMemoryPackStatus(id) {
	case http.StatusOK:
		return true
	case http.StatusServiceUnavailable:
		companionWriteError(w, http.StatusServiceUnavailable, "companion pack catalog is not ready")
	default:
		http.NotFound(w, r)
	}
	return false
}

func (d *Daemon) handleCompanionStateMachineMemory(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	switch r.Method {
	case http.MethodGet:
		d.handleCompanionSMMemoryGet(w, r)
	case http.MethodPost:
		d.handleCompanionSMMemoryPost(w, r)
	case http.MethodDelete:
		d.handleCompanionSMMemoryDelete(w, r)
	default:
		w.Header().Set("Allow", "GET, POST, DELETE")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (d *Daemon) handleCompanionSMMemoryGet(w http.ResponseWriter, r *http.Request) {
	if !localViewer(r) {
		http.NotFound(w, r)
		return
	}
	id := r.PathValue("id")
	if !d.companionSMMemoryPackGate(w, r, id) {
		return
	}
	snapshot, expiresAtMs, ok := d.companionSMMemory.get(id, d.companionSMMemoryNowMs())
	if !ok {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	header := w.Header()
	header.Set("Content-Type", "application/json")
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set(companionSMMemoryExpiresAt, strconv.FormatInt(expiresAtMs, 10))
	header.Set("Content-Length", strconv.Itoa(len(snapshot)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(snapshot)
}

func (d *Daemon) handleCompanionSMMemoryPost(w http.ResponseWriter, r *http.Request) {
	local, own := TrustedWrite(r)
	if !local {
		http.NotFound(w, r)
		return
	}
	if !own {
		http.Error(w, "same-origin request required", http.StatusForbidden)
		return
	}
	id := r.PathValue("id")
	if !d.companionSMMemoryPackGate(w, r, id) {
		return
	}
	savedAtMs, savedOK := companionSMMemoryEpochHeader(r.Header.Values(companionSMMemorySavedAt))
	expiresAtMs, expiresOK := companionSMMemoryEpochHeader(r.Header.Values(companionSMMemoryExpiresAt))
	if !savedOK || !expiresOK {
		companionWriteError(w, http.StatusBadRequest, "invalid companion memory timestamps")
		return
	}
	body, ok := companionReadBody(w, r, companionSMMemoryBodyCap)
	if !ok {
		return
	}
	write, valid := parseCompanionSMMemoryWrite(body)
	if !valid || !validCompanionSMMemoryPair(write, savedAtMs, expiresAtMs) {
		companionWriteError(w, http.StatusBadRequest, "invalid companion memory write")
		return
	}
	snapshot, valid := buildCompanionSMMemorySnapshot(write, savedAtMs)
	if !valid {
		companionWriteError(w, http.StatusBadRequest, "invalid companion memory write")
		return
	}
	nowMs := d.companionSMMemoryNowMs()
	if savedAtMs > nowMs || expiresAtMs <= nowMs {
		companionWriteError(w, http.StatusBadRequest, "invalid companion memory timestamps")
		return
	}
	known := func() bool {
		return d.companionSMMemoryPackStatus(id) == http.StatusOK
	}
	outcome := d.companionSMMemory.put(id, snapshot, savedAtMs, expiresAtMs, known, d.companionSMMemoryNowMs)
	switch outcome {
	case companionSMMemoryPutOK:
	case companionSMMemoryPutGone:
		http.NotFound(w, r)
		return
	case companionSMMemoryPutFull:
		companionWriteError(w, http.StatusTooManyRequests, "companion state machine memory is full")
		return
	default:
		companionWriteError(w, http.StatusBadRequest, "invalid companion memory timestamps")
		return
	}
	header := w.Header()
	header.Set("Content-Type", "application/json")
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set(companionSMMemoryExpiresAt, strconv.FormatInt(expiresAtMs, 10))
	header.Set("Content-Length", strconv.Itoa(len(snapshot)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(snapshot)
}

func (d *Daemon) handleCompanionSMMemoryDelete(w http.ResponseWriter, r *http.Request) {
	local, own := TrustedWrite(r)
	if !local {
		http.NotFound(w, r)
		return
	}
	if !own {
		http.Error(w, "same-origin request required", http.StatusForbidden)
		return
	}
	id := r.PathValue("id")
	if !d.companionSMMemoryPackGate(w, r, id) {
		return
	}
	d.companionSMMemory.delete(id)
	w.WriteHeader(http.StatusNoContent)
}

// companionSMMemoryEpochHeader parses one header value as a safe-integer
// epoch-ms decimal: exactly one value, digits only, no leading zero (except
// "0" itself), at most 2^53-1. Surrounding whitespace is trimmed, matching
// the host parser.
func companionSMMemoryEpochHeader(values []string) (int64, bool) {
	if len(values) != 1 {
		return 0, false
	}
	text := strings.TrimSpace(values[0])
	if text == "" || (len(text) > 1 && text[0] == '0') {
		return 0, false
	}
	for i := 0; i < len(text); i++ {
		if text[i] < '0' || text[i] > '9' {
			return 0, false
		}
	}
	value, err := strconv.ParseUint(text, 10, 64)
	if err != nil || value > companionSMMemoryMaxSafeMs {
		return 0, false
	}
	return int64(value), true
}

func validCompanionSMMemoryPair(write companionSMMemoryWrite, savedAtMs, expiresAtMs int64) bool {
	if expiresAtMs <= savedAtMs {
		return false
	}
	effectiveTTL := float64(companionSMMemoryTTLMaxMs)
	if write.hasTTL {
		effectiveTTL = write.ttlMs
	}
	// The difference is small once bounded by the TTL check, so the float
	// comparison against a fractional ttlMs is exact.
	return float64(expiresAtMs-savedAtMs) <= effectiveTTL
}

// --- JS-faithful JSON values -------------------------------------------------
//
// The daemon validates sizes exactly as the host's JSON.stringify would
// measure them: no HTML escaping, Unicode as-is, JS number formatting, and
// lone surrogates escaped. Strings are kept as UTF-16 code units (the JS
// string model) so those rules are implementable losslessly.

type companionSMMemoryString []uint16

type companionSMMemoryObject struct {
	keys   []companionSMMemoryString
	values []any
}

type companionSMMemoryWrite struct {
	value  any
	ttlMs  float64
	hasTTL bool
}

func parseCompanionSMMemoryWrite(body []byte) (companionSMMemoryWrite, bool) {
	var write companionSMMemoryWrite
	root, ok := parseCompanionSMMemoryJSON(body)
	if !ok {
		return write, false
	}
	obj, ok := root.(*companionSMMemoryObject)
	if !ok {
		return write, false
	}
	var schema, value any
	var haveSchema, haveValue bool
	for i, key := range obj.keys {
		name, ascii := companionSMMemoryASCII(key)
		if !ascii {
			return write, false
		}
		switch name {
		case "schema":
			schema, haveSchema = obj.values[i], true
		case "value":
			value, haveValue = obj.values[i], true
		case "ttlMs":
			ttl, isNumber := obj.values[i].(float64)
			if !isNumber || !(ttl > 0) || ttl > companionSMMemoryTTLMaxMs {
				return write, false
			}
			write.ttlMs, write.hasTTL = ttl, true
		default:
			return write, false
		}
	}
	schemaNumber, isNumber := schema.(float64)
	if !haveSchema || !haveValue || !isNumber || schemaNumber != 1 {
		return write, false
	}
	if _, isObject := value.(*companionSMMemoryObject); !isObject {
		return write, false
	}
	if !validCompanionSMMemoryValue(value, 1) {
		return write, false
	}
	write.value = value
	if companionSMMemoryWriteBytes(write) > companionSMMemoryMaxBytes {
		return write, false
	}
	return write, true
}

func companionSMMemoryWriteBytes(write companionSMMemoryWrite) int {
	size := len(companionSMMemoryPrefix) + companionSMMemoryValueBytes(write.value) + 1
	if write.hasTTL {
		size += len(companionSMMemoryTTLKey) + len(companionSMMemoryJSNumber(write.ttlMs))
	}
	return size
}

func buildCompanionSMMemorySnapshot(write companionSMMemoryWrite, savedAtMs int64) ([]byte, bool) {
	savedText := strconv.FormatInt(savedAtMs, 10)
	snapshotBytes := len(companionSMMemoryPrefix) + companionSMMemoryValueBytes(write.value) +
		len(companionSMMemoryMid) + len(savedText) + 1
	if snapshotBytes > companionSMMemoryMaxBytes {
		return nil, false
	}
	buf := make([]byte, 0, snapshotBytes)
	buf = append(buf, companionSMMemoryPrefix...)
	buf = appendCompanionSMMemoryValue(buf, write.value)
	buf = append(buf, companionSMMemoryMid...)
	buf = append(buf, savedText...)
	buf = append(buf, '}')
	if len(buf) != snapshotBytes {
		return nil, false
	}
	return buf, true
}

// validCompanionSMMemoryValue mirrors the host sanitize walk: depth counts
// containers (the root value object is depth 1, a nested container adds one,
// scalar leaves of a depth-4 container are fine), dangerous keys are refused
// at any depth, and numbers must be finite.
func validCompanionSMMemoryValue(node any, depth int) bool {
	switch typed := node.(type) {
	case *companionSMMemoryObject:
		if depth > 4 {
			return false
		}
		for i, key := range typed.keys {
			if companionSMMemoryDangerousKey(key) {
				return false
			}
			if !validCompanionSMMemoryValue(typed.values[i], depth+1) {
				return false
			}
		}
		return true
	case []any:
		if depth > 4 {
			return false
		}
		for _, child := range typed {
			if !validCompanionSMMemoryValue(child, depth+1) {
				return false
			}
		}
		return true
	case float64:
		return !math.IsNaN(typed) && !math.IsInf(typed, 0)
	case nil, bool, companionSMMemoryString:
		return true
	}
	return false
}

func companionSMMemoryDangerousKey(key companionSMMemoryString) bool {
	name, ascii := companionSMMemoryASCII(key)
	return ascii && (name == "__proto__" || name == "constructor" || name == "prototype")
}

func companionSMMemoryASCII(value companionSMMemoryString) (string, bool) {
	bytes := make([]byte, len(value))
	for i, unit := range value {
		if unit > 0x7f {
			return "", false
		}
		bytes[i] = byte(unit)
	}
	return string(bytes), true
}

func companionSMMemoryValueBytes(value any) int {
	switch typed := value.(type) {
	case nil:
		return 4
	case bool:
		if typed {
			return 4
		}
		return 5
	case float64:
		return len(companionSMMemoryJSNumber(typed))
	case companionSMMemoryString:
		return companionSMMemoryStringBytes(typed)
	case []any:
		size := 2
		for i, child := range typed {
			if i > 0 {
				size++
			}
			size += companionSMMemoryValueBytes(child)
		}
		return size
	case *companionSMMemoryObject:
		size := 2
		for i, key := range typed.keys {
			if i > 0 {
				size++
			}
			size += companionSMMemoryStringBytes(key) + 1 + companionSMMemoryValueBytes(typed.values[i])
		}
		return size
	}
	return 0
}

func companionSMMemoryStringBytes(value companionSMMemoryString) int {
	size := 2
	for i := 0; i < len(value); i++ {
		unit := value[i]
		switch {
		case unit == '"' || unit == '\\' || unit == '\b' || unit == '\f' || unit == '\n' || unit == '\r' || unit == '\t':
			size += 2
		case unit < 0x20 || companionSMMemoryIsSurrogate(unit):
			if companionSMMemoryIsHighSurrogate(unit) && i+1 < len(value) && companionSMMemoryIsLowSurrogate(value[i+1]) {
				size += 4
				i++
			} else {
				size += 6
			}
		case unit < 0x80:
			size++
		case unit < 0x800:
			size += 2
		default:
			size += 3
		}
	}
	return size
}

func companionSMMemoryIsHighSurrogate(unit uint16) bool { return unit >= 0xd800 && unit <= 0xdbff }

func companionSMMemoryIsLowSurrogate(unit uint16) bool { return unit >= 0xdc00 && unit <= 0xdfff }

func companionSMMemoryIsSurrogate(unit uint16) bool {
	return companionSMMemoryIsHighSurrogate(unit) || companionSMMemoryIsLowSurrogate(unit)
}

const companionSMMemoryHex = "0123456789abcdef"

func appendCompanionSMMemoryValue(buf []byte, value any) []byte {
	switch typed := value.(type) {
	case nil:
		return append(buf, "null"...)
	case bool:
		if typed {
			return append(buf, "true"...)
		}
		return append(buf, "false"...)
	case float64:
		return append(buf, companionSMMemoryJSNumber(typed)...)
	case companionSMMemoryString:
		return appendCompanionSMMemoryString(buf, typed)
	case []any:
		buf = append(buf, '[')
		for i, child := range typed {
			if i > 0 {
				buf = append(buf, ',')
			}
			buf = appendCompanionSMMemoryValue(buf, child)
		}
		return append(buf, ']')
	case *companionSMMemoryObject:
		buf = append(buf, '{')
		for i, key := range typed.keys {
			if i > 0 {
				buf = append(buf, ',')
			}
			buf = appendCompanionSMMemoryString(buf, key)
			buf = append(buf, ':')
			buf = appendCompanionSMMemoryValue(buf, typed.values[i])
		}
		return append(buf, '}')
	}
	return buf
}

func appendCompanionSMMemoryString(buf []byte, value companionSMMemoryString) []byte {
	buf = append(buf, '"')
	for i := 0; i < len(value); i++ {
		unit := value[i]
		switch unit {
		case '"':
			buf = append(buf, '\\', '"')
		case '\\':
			buf = append(buf, '\\', '\\')
		case '\b':
			buf = append(buf, '\\', 'b')
		case '\f':
			buf = append(buf, '\\', 'f')
		case '\n':
			buf = append(buf, '\\', 'n')
		case '\r':
			buf = append(buf, '\\', 'r')
		case '\t':
			buf = append(buf, '\\', 't')
		default:
			switch {
			case unit < 0x20:
				buf = append(buf, '\\', 'u', '0', '0',
					companionSMMemoryHex[unit>>4], companionSMMemoryHex[unit&0xf])
			case companionSMMemoryIsHighSurrogate(unit) && i+1 < len(value) && companionSMMemoryIsLowSurrogate(value[i+1]):
				buf = utf8.AppendRune(buf, utf16.DecodeRune(rune(unit), rune(value[i+1])))
				i++
			case companionSMMemoryIsSurrogate(unit):
				buf = append(buf, '\\', 'u',
					companionSMMemoryHex[unit>>12], companionSMMemoryHex[(unit>>8)&0xf],
					companionSMMemoryHex[(unit>>4)&0xf], companionSMMemoryHex[unit&0xf])
			default:
				buf = utf8.AppendRune(buf, rune(unit))
			}
		}
	}
	return append(buf, '"')
}

// companionSMMemoryJSNumber renders a float64 with ECMAScript
// Number::toString (radix 10) semantics, so serialized sizes match
// JSON.stringify byte for byte.
func companionSMMemoryJSNumber(value float64) string {
	if value == 0 {
		return "0"
	}
	if value < 0 {
		return "-" + companionSMMemoryJSNumber(-value)
	}
	formatted := strconv.FormatFloat(value, 'e', -1, 64)
	ePos := strings.IndexByte(formatted, 'e')
	mantissa := formatted[:ePos]
	exponent, _ := strconv.Atoi(formatted[ePos+1:])
	digits := strings.Replace(mantissa, ".", "", 1)
	digits = strings.TrimRight(digits, "0")
	if digits == "" {
		return "0"
	}
	k := len(digits)
	n := exponent + 1
	switch {
	case k <= n && n <= 21:
		return digits + strings.Repeat("0", n-k)
	case 0 < n && n <= 21:
		return digits[:n] + "." + digits[n:]
	case -6 < n && n <= 0:
		return "0." + strings.Repeat("0", -n) + digits
	default:
		var head string
		if k == 1 {
			head = digits
		} else {
			head = digits[:1] + "." + digits[1:]
		}
		if n-1 >= 0 {
			return head + "e+" + strconv.Itoa(n-1)
		}
		return head + "e" + strconv.Itoa(n-1)
	}
}

// --- Strict JSON parser -------------------------------------------------------

type companionSMMemoryParser struct {
	data []byte
	pos  int
}

func parseCompanionSMMemoryJSON(body []byte) (any, bool) {
	parser := &companionSMMemoryParser{data: body}
	value, ok := parser.parseValue(1)
	if !ok {
		return nil, false
	}
	parser.skipWS()
	if parser.pos != len(parser.data) {
		return nil, false
	}
	return value, true
}

func (p *companionSMMemoryParser) skipWS() {
	for p.pos < len(p.data) {
		switch p.data[p.pos] {
		case ' ', '\t', '\n', '\r':
			p.pos++
		default:
			return
		}
	}
}

func (p *companionSMMemoryParser) parseValue(depth int) (any, bool) {
	p.skipWS()
	if p.pos >= len(p.data) {
		return nil, false
	}
	switch c := p.data[p.pos]; {
	case c == '{':
		if depth > companionSMMemoryParseDepth {
			return nil, false
		}
		return p.parseObject(depth)
	case c == '[':
		if depth > companionSMMemoryParseDepth {
			return nil, false
		}
		return p.parseArray(depth)
	case c == '"':
		return p.parseString()
	case c == 't':
		return p.parseLiteral("true", true)
	case c == 'f':
		return p.parseLiteral("false", false)
	case c == 'n':
		return p.parseLiteral("null", nil)
	case c == '-' || (c >= '0' && c <= '9'):
		return p.parseNumber()
	}
	return nil, false
}

func (p *companionSMMemoryParser) parseLiteral(literal string, value any) (any, bool) {
	if len(p.data)-p.pos < len(literal) || string(p.data[p.pos:p.pos+len(literal)]) != literal {
		return nil, false
	}
	p.pos += len(literal)
	return value, true
}

func (p *companionSMMemoryParser) parseObject(depth int) (any, bool) {
	p.pos++
	obj := &companionSMMemoryObject{}
	p.skipWS()
	if p.pos < len(p.data) && p.data[p.pos] == '}' {
		p.pos++
		return obj, true
	}
	for {
		p.skipWS()
		if p.pos >= len(p.data) || p.data[p.pos] != '"' {
			return nil, false
		}
		key, ok := p.parseString()
		if !ok {
			return nil, false
		}
		for _, existing := range obj.keys {
			if companionSMMemoryStringEqual(existing, key) {
				return nil, false
			}
		}
		p.skipWS()
		if p.pos >= len(p.data) || p.data[p.pos] != ':' {
			return nil, false
		}
		p.pos++
		value, ok := p.parseValue(depth + 1)
		if !ok {
			return nil, false
		}
		obj.keys = append(obj.keys, key)
		obj.values = append(obj.values, value)
		p.skipWS()
		if p.pos >= len(p.data) {
			return nil, false
		}
		switch p.data[p.pos] {
		case ',':
			p.pos++
		case '}':
			p.pos++
			return obj, true
		default:
			return nil, false
		}
	}
}

func (p *companionSMMemoryParser) parseArray(depth int) (any, bool) {
	p.pos++
	values := []any{}
	p.skipWS()
	if p.pos < len(p.data) && p.data[p.pos] == ']' {
		p.pos++
		return values, true
	}
	for {
		value, ok := p.parseValue(depth + 1)
		if !ok {
			return nil, false
		}
		values = append(values, value)
		p.skipWS()
		if p.pos >= len(p.data) {
			return nil, false
		}
		switch p.data[p.pos] {
		case ',':
			p.pos++
		case ']':
			p.pos++
			return values, true
		default:
			return nil, false
		}
	}
}

func (p *companionSMMemoryParser) parseString() (companionSMMemoryString, bool) {
	p.pos++
	units := companionSMMemoryString{}
	for {
		if p.pos >= len(p.data) {
			return nil, false
		}
		c := p.data[p.pos]
		switch {
		case c == '"':
			p.pos++
			return units, true
		case c == '\\':
			p.pos++
			if p.pos >= len(p.data) {
				return nil, false
			}
			esc := p.data[p.pos]
			p.pos++
			switch esc {
			case '"', '\\', '/':
				units = append(units, uint16(esc))
			case 'b':
				units = append(units, '\b')
			case 'f':
				units = append(units, '\f')
			case 'n':
				units = append(units, '\n')
			case 'r':
				units = append(units, '\r')
			case 't':
				units = append(units, '\t')
			case 'u':
				if len(p.data)-p.pos < 4 {
					return nil, false
				}
				code, ok := companionSMMemoryHex4(p.data[p.pos : p.pos+4])
				if !ok {
					return nil, false
				}
				units = append(units, code)
				p.pos += 4
			default:
				return nil, false
			}
		case c < 0x20:
			return nil, false
		case c < 0x80:
			units = append(units, uint16(c))
			p.pos++
		default:
			r, size := utf8.DecodeRune(p.data[p.pos:])
			if r == utf8.RuneError && size <= 1 {
				return nil, false
			}
			if r < 0x10000 {
				units = append(units, uint16(r))
			} else {
				hi, lo := utf16.EncodeRune(r)
				units = append(units, uint16(hi), uint16(lo))
			}
			p.pos += size
		}
	}
}

func companionSMMemoryHex4(text []byte) (uint16, bool) {
	var value uint16
	for _, c := range text {
		value <<= 4
		switch {
		case c >= '0' && c <= '9':
			value |= uint16(c - '0')
		case c >= 'a' && c <= 'f':
			value |= uint16(c-'a') + 10
		case c >= 'A' && c <= 'F':
			value |= uint16(c-'A') + 10
		default:
			return 0, false
		}
	}
	return value, true
}

func (p *companionSMMemoryParser) parseNumber() (any, bool) {
	start := p.pos
	if p.data[p.pos] == '-' {
		p.pos++
		if p.pos >= len(p.data) {
			return nil, false
		}
	}
	switch {
	case p.data[p.pos] == '0':
		p.pos++
	case p.data[p.pos] >= '1' && p.data[p.pos] <= '9':
		for p.pos < len(p.data) && p.data[p.pos] >= '0' && p.data[p.pos] <= '9' {
			p.pos++
		}
	default:
		return nil, false
	}
	if p.pos < len(p.data) && p.data[p.pos] == '.' {
		p.pos++
		if p.pos >= len(p.data) || p.data[p.pos] < '0' || p.data[p.pos] > '9' {
			return nil, false
		}
		for p.pos < len(p.data) && p.data[p.pos] >= '0' && p.data[p.pos] <= '9' {
			p.pos++
		}
	}
	if p.pos < len(p.data) && (p.data[p.pos] == 'e' || p.data[p.pos] == 'E') {
		p.pos++
		if p.pos < len(p.data) && (p.data[p.pos] == '+' || p.data[p.pos] == '-') {
			p.pos++
		}
		if p.pos >= len(p.data) || p.data[p.pos] < '0' || p.data[p.pos] > '9' {
			return nil, false
		}
		for p.pos < len(p.data) && p.data[p.pos] >= '0' && p.data[p.pos] <= '9' {
			p.pos++
		}
	}
	value, err := strconv.ParseFloat(string(p.data[start:p.pos]), 64)
	if err != nil {
		// Overflow to an infinite JS number is invalid; underflow to zero
		// keeps a finite JS number and stays valid.
		if math.IsInf(value, 0) {
			return nil, false
		}
		if value != 0 {
			return nil, false
		}
	}
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return nil, false
	}
	return value, true
}

func companionSMMemoryStringEqual(a, b companionSMMemoryString) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

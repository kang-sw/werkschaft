package wsdashboard

import (
	"bytes"
	"container/heap"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// RAM-only per-pack mirror of the host state-machine snapshot: zero disk
// I/O, no session IDs or payload logging, empty after a daemon restart.

const (
	companionSMMemoryRoute     = companionPacksRoute + "/{id}/state-machine/memory"
	companionSMMemorySavedAt   = "X-Companion-Memory-Saved-At-Ms"
	companionSMMemoryExpiresAt = "X-Companion-Memory-Expires-At-Ms"
	companionSMMemoryMaxBytes  = 1024
	companionSMMemoryMaxSlots  = 64
	companionSMMemoryTTLMaxMs  = 1800000
	companionSMMemoryMaxSafeMs = 9007199254740991
)

// Zero-value store: pack map plus an indexed expiry heap (heap.Fix/Remove
// on replacement/deletion), so expiry work is never a collection scan.
type companionStateMachineMemoryStore struct {
	mu     sync.Mutex
	slots  map[string]*companionSMMemorySlot
	expiry companionSMMemoryHeap
}

type companionSMMemorySlot struct {
	packID      string
	snapshot    []byte
	expiresAtMs int64
	heapIndex   int
}

type companionSMMemoryHeap []*companionSMMemorySlot

func (h companionSMMemoryHeap) Len() int { return len(h) }
func (h companionSMMemoryHeap) Less(i, j int) bool {
	if h[i].expiresAtMs != h[j].expiresAtMs {
		return h[i].expiresAtMs < h[j].expiresAtMs
	}
	return h[i].packID < h[j].packID
}
func (h companionSMMemoryHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].heapIndex, h[j].heapIndex = i, j
}
func (h *companionSMMemoryHeap) Push(x any) {
	slot := x.(*companionSMMemorySlot)
	slot.heapIndex = len(*h)
	*h = append(*h, slot)
}
func (h *companionSMMemoryHeap) Pop() any {
	old := *h
	slot := old[len(old)-1]
	old[len(old)-1] = nil // Release cleared snapshots from the heap's backing array.
	slot.heapIndex = -1
	*h = old[:len(old)-1]
	return slot
}

func (s *companionStateMachineMemoryStore) removeLocked(slot *companionSMMemorySlot) {
	heap.Remove(&s.expiry, slot.heapIndex)
	delete(s.slots, slot.packID)
}

func (s *companionStateMachineMemoryStore) get(packID string, nowMs int64) ([]byte, int64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	slot, ok := s.slots[packID]
	if !ok {
		return nil, 0, false
	}
	if nowMs >= slot.expiresAtMs {
		s.removeLocked(slot)
		return nil, 0, false
	}
	return slot.snapshot, slot.expiresAtMs, true
}

func (s *companionStateMachineMemoryStore) delete(packID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if slot, ok := s.slots[packID]; ok {
		s.removeLocked(slot)
	}
}

// put commits under the lock, rechecking catalog membership and the
// deadline inside it, and answers with an HTTP status.
func (s *companionStateMachineMemoryStore) put(packID string, snapshot []byte, savedAtMs, expiresAtMs int64, known func() bool, now func() int64) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !known() {
		return http.StatusNotFound
	}
	nowMs := now()
	if savedAtMs > nowMs || expiresAtMs <= nowMs {
		return http.StatusBadRequest
	}
	for len(s.expiry) > 0 && s.expiry[0].expiresAtMs <= nowMs {
		delete(s.slots, heap.Pop(&s.expiry).(*companionSMMemorySlot).packID)
	}
	if slot, exists := s.slots[packID]; exists {
		slot.snapshot, slot.expiresAtMs = snapshot, expiresAtMs
		heap.Fix(&s.expiry, slot.heapIndex)
		return http.StatusOK
	}
	if len(s.slots) >= companionSMMemoryMaxSlots {
		return http.StatusTooManyRequests
	}
	if s.slots == nil {
		s.slots = make(map[string]*companionSMMemorySlot)
	}
	slot := &companionSMMemorySlot{packID: packID, snapshot: snapshot, expiresAtMs: expiresAtMs}
	s.slots[packID] = slot
	heap.Push(&s.expiry, slot)
	return http.StatusOK
}

func (d *Daemon) companionSMMemoryNowMs() int64 {
	now := time.Now()
	if d.smMemoryNow != nil {
		now = d.smMemoryNow()
	}
	return now.UnixMilli()
}

// companionSMMemoryPackStatus uses only the published RAM catalog: a cold
// catalog is 503, never a lazy disk-backed load.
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

// companionSMMemoryGate: localViewer for GET, TrustedWrite for writes, then membership.
func (d *Daemon) companionSMMemoryGate(w http.ResponseWriter, r *http.Request) (string, bool) {
	if r.Method == http.MethodGet {
		if !localViewer(r) {
			http.NotFound(w, r)
			return "", false
		}
	} else if local, own := TrustedWrite(r); !local {
		http.NotFound(w, r)
		return "", false
	} else if !own {
		http.Error(w, "same-origin request required", http.StatusForbidden)
		return "", false
	}
	id := r.PathValue("id")
	switch d.companionSMMemoryPackStatus(id) {
	case http.StatusOK:
		return id, true
	case http.StatusServiceUnavailable:
		companionWriteError(w, http.StatusServiceUnavailable, "companion pack catalog is not ready")
	default:
		http.NotFound(w, r)
	}
	return "", false
}

func (d *Daemon) handleCompanionStateMachineMemory(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	switch r.Method {
	case http.MethodGet, http.MethodPost, http.MethodDelete:
	default:
		w.Header().Set("Allow", "GET, POST, DELETE")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	id, ok := d.companionSMMemoryGate(w, r)
	if !ok {
		return
	}
	writeSnapshot := func(snapshot []byte, expiresAtMs int64) {
		header := w.Header()
		header.Set("Content-Type", "application/json")
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set(companionSMMemoryExpiresAt, strconv.FormatInt(expiresAtMs, 10))
		header.Set("Content-Length", strconv.Itoa(len(snapshot)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(snapshot)
	}
	switch r.Method {
	case http.MethodGet:
		if snapshot, expiresAtMs, found := d.companionSMMemory.get(id, d.companionSMMemoryNowMs()); found {
			writeSnapshot(snapshot, expiresAtMs)
		} else {
			w.WriteHeader(http.StatusNoContent)
		}
	case http.MethodDelete:
		d.companionSMMemory.delete(id)
		w.WriteHeader(http.StatusNoContent)
	default: // POST
		savedAtMs, savedOK := companionSMMemoryEpochHeader(r.Header.Values(companionSMMemorySavedAt))
		expiresAtMs, expiresOK := companionSMMemoryEpochHeader(r.Header.Values(companionSMMemoryExpiresAt))
		if !savedOK || !expiresOK {
			companionWriteError(w, http.StatusBadRequest, "invalid companion memory timestamps")
			return
		}
		// Any oversize actual body, valid envelope plus whitespace included,
		// is a 400 (never 413) and leaves the slot unchanged.
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, companionSMMemoryMaxBytes))
		if err != nil {
			var tooLarge *http.MaxBytesError
			message := "the request body could not be read"
			if errors.As(err, &tooLarge) {
				message = "invalid companion memory write"
			}
			companionWriteError(w, http.StatusBadRequest, message)
			return
		}
		if len(body) > companionSMMemoryMaxBytes {
			companionWriteError(w, http.StatusBadRequest, "invalid companion memory write")
			return
		}
		write, valid := parseCompanionSMMemoryWrite(body)
		ttlMs := float64(companionSMMemoryTTLMaxMs)
		if write.hasTTL {
			ttlMs = write.ttlMs
		}
		if !valid || expiresAtMs <= savedAtMs || float64(expiresAtMs-savedAtMs) > ttlMs {
			companionWriteError(w, http.StatusBadRequest, "invalid companion memory write")
			return
		}
		snapshot := append([]byte(`{"schema":1,"value":`), write.value...)
		snapshot = append(snapshot, `,"savedAtMs":`...)
		snapshot = append(snapshot, strconv.FormatInt(savedAtMs, 10)...)
		snapshot = append(snapshot, '}')
		if len(snapshot) > companionSMMemoryMaxBytes || len(snapshot)+write.numberAdj > companionSMMemoryMaxBytes {
			companionWriteError(w, http.StatusBadRequest, "invalid companion memory write")
			return
		}
		known := func() bool { return d.companionSMMemoryPackStatus(id) == http.StatusOK }
		switch d.companionSMMemory.put(id, snapshot, savedAtMs, expiresAtMs, known, d.companionSMMemoryNowMs) {
		case http.StatusOK:
			writeSnapshot(snapshot, expiresAtMs)
		case http.StatusNotFound:
			http.NotFound(w, r)
		case http.StatusTooManyRequests:
			companionWriteError(w, http.StatusTooManyRequests, "companion state machine memory is full")
		default:
			companionWriteError(w, http.StatusBadRequest, "invalid companion memory timestamps")
		}
	}
}

// companionSMMemoryEpochHeader: one safe-integer epoch-ms decimal value.
func companionSMMemoryEpochHeader(values []string) (int64, bool) {
	if len(values) != 1 {
		return 0, false
	}
	text := strings.TrimSpace(values[0])
	value, err := strconv.ParseUint(text, 10, 64)
	// The canonical-format comparison rejects signs, leading zeroes, and
	// any non-decimal spelling ParseUint would otherwise accept.
	if err != nil || value > companionSMMemoryMaxSafeMs || strconv.FormatUint(value, 10) != text {
		return 0, false
	}
	return int64(value), true
}

// value is the compacted value object exactly as sent, so string byte
// counts match the host's JSON.stringify measuring, and numberAdj is the
// size delta of re-serializing its numbers the JavaScript way, so a
// hand-crafted token such as 1e21 (JS: 1e+21) cannot expand uncounted.
type companionSMMemoryWrite struct {
	value     []byte
	ttlMs     float64
	hasTTL    bool
	numberAdj int
}

func parseCompanionSMMemoryWrite(body []byte) (companionSMMemoryWrite, bool) {
	var write companionSMMemoryWrite
	if len(body) == 0 || len(body) > companionSMMemoryMaxBytes || !utf8.Valid(body) {
		return write, false
	}
	var compactBuf bytes.Buffer
	if err := json.Compact(&compactBuf, body); err != nil {
		return write, false
	}
	compact := compactBuf.Bytes()

	dec := json.NewDecoder(bytes.NewReader(compact))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return write, false
	}
	seen := make(map[string]struct{}, 3)
	haveSchema, haveValue := false, false
	for dec.More() {
		keyTok, err := dec.Token()
		key, isString := keyTok.(string)
		if err != nil || !isString {
			return write, false
		}
		if _, dup := seen[key]; dup {
			return write, false
		}
		seen[key] = struct{}{}
		switch key {
		case "schema":
			value, valid := companionSMMemoryNextNumber(dec)
			if !valid || value != 1 {
				return write, false
			}
			haveSchema = true
		case "value":
			isObject, valid := companionSMMemoryValidValue(dec, 1)
			if !valid || !isObject {
				return write, false
			}
			haveValue = true
		case "ttlMs":
			value, valid := companionSMMemoryNextNumber(dec)
			if !valid || !(value > 0) || value > companionSMMemoryTTLMaxMs {
				return write, false
			}
			write.ttlMs, write.hasTTL = value, true
		default:
			return write, false
		}
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') || !haveSchema || !haveValue {
		return write, false
	}
	if tok, err := dec.Token(); err != io.EOF || tok != nil {
		return write, false
	}

	// The walk pinned the root shape, so extracting the raw value is safe.
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(compact, &fields); err != nil {
		return write, false
	}
	var valueBuf bytes.Buffer
	if err := json.Compact(&valueBuf, fields["value"]); err != nil {
		return write, false
	}
	write.value = valueBuf.Bytes()
	var decoded any
	valueDecoder := json.NewDecoder(bytes.NewReader(write.value))
	valueDecoder.UseNumber()
	if err := valueDecoder.Decode(&decoded); err != nil {
		return write, false
	}
	write.numberAdj = companionSMMemoryNumberAdj(decoded)
	envelopeAdj := write.numberAdj
	if write.hasTTL {
		serial, _ := json.Marshal(write.ttlMs)
		envelopeAdj += len(serial) - len(fields["ttlMs"])
	}
	if len(compact)+envelopeAdj > companionSMMemoryMaxBytes {
		return write, false
	}
	return write, true
}

func companionSMMemoryNextNumber(dec *json.Decoder) (float64, bool) {
	tok, err := dec.Token()
	value, isNumber := tok.(float64)
	return value, err == nil && isNumber && !math.IsInf(value, 0) && !math.IsNaN(value)
}

// Depth counts containers only (the value object is depth 1), so scalar
// leaves of a depth-4 container pass. Default float64 tokens already
// reject overflow (1e999); underflow stays a finite zero, as in JS.
func companionSMMemoryValidValue(dec *json.Decoder, depth int) (isObject, ok bool) {
	tok, err := dec.Token()
	if err != nil {
		return false, false
	}
	switch typed := tok.(type) {
	case float64:
		return false, !math.IsInf(typed, 0) && !math.IsNaN(typed)
	case string, bool, nil:
		return false, true
	case json.Delim:
		if depth > 4 {
			return false, false
		}
		switch typed {
		case '{':
			seen := make(map[string]struct{})
			for dec.More() {
				keyTok, err := dec.Token()
				key, isString := keyTok.(string)
				if err != nil || !isString || key == "__proto__" || key == "constructor" || key == "prototype" {
					return false, false
				}
				if _, dup := seen[key]; dup {
					return false, false
				}
				seen[key] = struct{}{}
				if _, valid := companionSMMemoryValidValue(dec, depth+1); !valid {
					return false, false
				}
			}
			end, err := dec.Token()
			return true, err == nil && end == json.Delim('}')
		case '[':
			for dec.More() {
				if _, valid := companionSMMemoryValidValue(dec, depth+1); !valid {
					return false, false
				}
			}
			end, err := dec.Token()
			return false, err == nil && end == json.Delim(']')
		}
	}
	return false, false
}

func companionSMMemoryNumberAdj(value any) int {
	var children []any
	switch typed := value.(type) {
	case json.Number:
		f, _ := typed.Float64()
		serial, err := json.Marshal(f)
		if err == nil {
			return len(serial) - len(typed)
		}
	case []any:
		children = typed
	case map[string]any:
		for _, child := range typed {
			children = append(children, child)
		}
	}
	adj := 0
	for _, child := range children {
		adj += companionSMMemoryNumberAdj(child)
	}
	return adj
}

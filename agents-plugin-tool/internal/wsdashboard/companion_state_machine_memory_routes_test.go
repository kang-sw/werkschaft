package wsdashboard

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// RAM-only SM memory mirror tests: fake clock via Daemon.smMemoryNow, a
// manually published (disk-free) pack catalog, and a counting pack opener
// proving the memory path never touches the lazy disk-backed loader.
const smMemBaseNow = int64(1700000000000)

type smMemFixture struct {
	d      *Daemon
	h      http.Handler
	cookie *http.Cookie
	lan    *http.Cookie
	now    atomic.Int64
	opens  atomic.Int64
}

func newSMMemFixture(t *testing.T, packs ...string) *smMemFixture {
	t.Helper()
	f := &smMemFixture{}
	f.now.Store(smMemBaseNow)
	d := authFixture(t)
	d.lan = true
	f.d = d
	f.cookie = authCookie(t, d)
	token, err := d.lanToken()
	if err != nil {
		t.Fatal(err)
	}
	f.lan = &http.Cookie{Name: lanTokenCookie, Value: token}
	d.smMemoryNow = func() time.Time { return time.UnixMilli(f.now.Load()) }
	d.companionPacks.open = func(parent companionPackFile, name string, directory bool) (companionPackFile, error) {
		f.opens.Add(1)
		return openCompanionPackEntry(parent, name, directory)
	}
	if packs != nil {
		f.publish(packs...)
	}
	f.h = d.Handler()
	return f
}

func (f *smMemFixture) publish(packs ...string) {
	byID := make(map[string]*companionPack, len(packs))
	for _, id := range packs {
		byID[id] = &companionPack{}
	}
	f.d.companionPacks.active.Store(&companionSnapshot{byID: byID})
}

func smMemPath(pack string) string { return companionPacksRoute + "/" + pack + "/state-machine/memory" }

func (f *smMemFixture) serve(r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	return w
}

// req builds a local authenticated request; origin "" sends no Origin.
func (f *smMemFixture) req(method, pack, body, origin string) *http.Request {
	r := authRequest(method, smMemPath(pack), body)
	r.AddCookie(f.cookie)
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	return r
}

func (f *smMemFixture) get(pack, origin string) *httptest.ResponseRecorder {
	return f.serve(f.req(http.MethodGet, pack, "", origin))
}

func (f *smMemFixture) del(pack, origin string) *httptest.ResponseRecorder {
	return f.serve(f.req(http.MethodDelete, pack, "", origin))
}

// postH sends a same-origin POST; an empty header string omits that header.
func (f *smMemFixture) postH(pack, body, saved, expires string) *httptest.ResponseRecorder {
	r := f.req(http.MethodPost, pack, body, companionTestOrigin)
	if saved != "" {
		r.Header.Set(companionSMMemorySavedAt, saved)
	}
	if expires != "" {
		r.Header.Set(companionSMMemoryExpiresAt, expires)
	}
	return f.serve(r)
}

func (f *smMemFixture) post(pack, body string, saved, expires int64) *httptest.ResponseRecorder {
	return f.postH(pack, body, strconv.FormatInt(saved, 10), strconv.FormatInt(expires, 10))
}

func (f *smMemFixture) lanDo(method, pack, body string, saved, expires int64) *httptest.ResponseRecorder {
	r := authRequest(method, smMemPath(pack), body)
	r.Host, r.RemoteAddr = "192.0.2.1:43210", "192.0.2.2:1234"
	r.AddCookie(f.lan)
	r.Header.Set("Origin", "http://"+r.Host)
	if saved != 0 {
		r.Header.Set(companionSMMemorySavedAt, strconv.FormatInt(saved, 10))
		r.Header.Set(companionSMMemoryExpiresAt, strconv.FormatInt(expires, 10))
	}
	return f.serve(r)
}

func smMemWantCode(t *testing.T, w *httptest.ResponseRecorder, code int) {
	t.Helper()
	if w.Code != code {
		t.Fatalf("status = %d, want %d (body %s)", w.Code, code, w.Body.String())
	}
}

// smMemWantSnapshot pins the exact stored envelope: strict own keys
// {schema,value,savedAtMs} with schema 1, the value exactly as sent, and
// the original host expiry carried only in the response header.
func smMemWantSnapshot(t *testing.T, w *httptest.ResponseRecorder, value string, savedAtMs, expiresAtMs int64) {
	t.Helper()
	smMemWantCode(t, w, http.StatusOK)
	h := w.Header()
	if h.Get("Cache-Control") != "private, no-store" || h.Get("Content-Type") != "application/json" ||
		h.Get(companionSMMemoryExpiresAt) != strconv.FormatInt(expiresAtMs, 10) {
		t.Fatalf("headers %+v", h)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &fields); err != nil {
		t.Fatalf("snapshot decode: %v (%s)", err, w.Body.String())
	}
	if len(fields) != 3 || string(fields["schema"]) != "1" ||
		string(fields["value"]) != value || string(fields["savedAtMs"]) != strconv.FormatInt(savedAtMs, 10) {
		t.Fatalf("snapshot = %s, want schema 1, value %s, savedAtMs %d, no other keys", w.Body.String(), value, savedAtMs)
	}
}

func smMemWant204(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	smMemWantCode(t, w, http.StatusNoContent)
	if w.Body.Len() != 0 {
		t.Fatalf("204 body = %q, want empty", w.Body.String())
	}
}

func (f *smMemFixture) noOpens(t *testing.T) {
	t.Helper()
	if n := f.opens.Load(); n != 0 {
		t.Fatalf("pack-store opener called %d times on the memory path, want 0", n)
	}
}

func smMemSnapshot(value string, savedAtMs int64) string {
	return fmt.Sprintf(`{"schema":1,"value":%s,"savedAtMs":%d}`, value, savedAtMs)
}

// smMemPadValue returns a value built from tmpl (one %s pad hole) whose
// stored snapshot is exactly total bytes.
func smMemPadValue(t *testing.T, total int, savedAtMs int64, tmpl string) string {
	t.Helper()
	pad := total - len(smMemSnapshot(fmt.Sprintf(tmpl, ""), savedAtMs))
	if pad < 0 {
		t.Fatalf("template snapshot already over %d bytes", total)
	}
	return fmt.Sprintf(tmpl, strings.Repeat("x", pad))
}

func TestCompanionStateMachineMemoryRoundTrip(t *testing.T) {
	f := newSMMemFixture(t, "one")
	base := smMemBaseNow
	smMemWant204(t, f.get("one", ""))
	body := `{"schema":1,"value":{"a":1,"b":[true,null,"x"]},"ttlMs":1000}`
	value := `{"a":1,"b":[true,null,"x"]}`
	smMemWantSnapshot(t, f.post("one", body, base, base+1000), value, base, base+1000)
	seed := func() { t.Helper(); smMemWantSnapshot(t, f.get("one", ""), value, base, base+1000) }
	seed()
	// GET needs no Origin, and a foreign Origin does not change that.
	smMemWantSnapshot(t, f.get("one", "http://evil.test"), value, base, base+1000)
	// DELETE clears idempotently; a known unset pack still answers 204.
	smMemWant204(t, f.del("one", companionTestOrigin))
	smMemWant204(t, f.del("one", companionTestOrigin))
	smMemWant204(t, f.get("one", ""))
	smMemWantSnapshot(t, f.post("one", body, base, base+1000), value, base, base+1000)
	// Unauthenticated local request is refused by the outer guard.
	smMemWantCode(t, f.serve(authRequest(http.MethodGet, smMemPath("one"), "")), http.StatusUnauthorized)
	// Non-local (LAN) viewer: 404 on GET/POST/DELETE, slot untouched.
	smMemWantCode(t, f.lanDo(http.MethodGet, "one", "", 0, 0), http.StatusNotFound)
	smMemWantCode(t, f.lanDo(http.MethodPost, "one", body, base, base+1000), http.StatusNotFound)
	smMemWantCode(t, f.lanDo(http.MethodDelete, "one", "", 0, 0), http.StatusNotFound)
	seed()
	// Local but cross-origin or Origin-less writes: 403, slot untouched.
	for _, origin := range []string{"http://evil.test", ""} {
		r := f.req(http.MethodPost, "one", body, origin)
		r.Header.Set(companionSMMemorySavedAt, strconv.FormatInt(base, 10))
		r.Header.Set(companionSMMemoryExpiresAt, strconv.FormatInt(base+1000, 10))
		smMemWantCode(t, f.serve(r), http.StatusForbidden)
		smMemWantCode(t, f.del("one", origin), http.StatusForbidden)
	}
	seed()
	// Unknown pack: 404 on every method.
	smMemWantCode(t, f.get("ghost", ""), http.StatusNotFound)
	smMemWantCode(t, f.post("ghost", body, base, base+1000), http.StatusNotFound)
	smMemWantCode(t, f.del("ghost", companionTestOrigin), http.StatusNotFound)
	// PUT is not part of the route.
	w := f.serve(f.req(http.MethodPut, "one", body, companionTestOrigin))
	smMemWantCode(t, w, http.StatusMethodNotAllowed)
	if !strings.Contains(w.Header().Get("Allow"), "POST") {
		t.Fatalf("Allow = %q", w.Header().Get("Allow"))
	}
	seed()
	f.noOpens(t)
}

func TestCompanionStateMachineMemoryValidation(t *testing.T) {
	f := newSMMemFixture(t, "one")
	base := smMemBaseNow
	smMemWantSnapshot(t, f.post("one", `{"schema":1,"value":{"seed":1},"ttlMs":1000}`, base, base+1000), `{"seed":1}`, base, base+1000)
	invalid := []struct{ name, body string }{
		{"schema zero", `{"schema":0,"value":{}}`}, {"schema two", `{"schema":2,"value":{}}`},
		{"schema fractional", `{"schema":1.5,"value":{}}`}, {"schema string", `{"schema":"1","value":{}}`},
		{"schema bool", `{"schema":true,"value":{}}`}, {"schema missing", `{"value":{}}`},
		{"value missing", `{"schema":1}`}, {"extra envelope key", `{"schema":1,"value":{},"extra":1}`},
		{"envelope ttl extra spelling", `{"schema":1,"value":{},"ttl":1000}`}, {"duplicate schema", `{"schema":1,"schema":1,"value":{}}`},
		{"duplicate value key", `{"schema":1,"value":{},"value":{}}`}, {"duplicate ttlMs", `{"schema":1,"value":{},"ttlMs":1000,"ttlMs":1000}`},
		{"escaped duplicate envelope key", `{"schema":1,"sch\u0065ma":1,"value":{}}`}, {"envelope array", `[]`},
		{"envelope string", `"x"`}, {"envelope null", `null`},
		{"value array root", `{"schema":1,"value":[]}`}, {"value scalar root", `{"schema":1,"value":"x"}`},
		{"value null root", `{"schema":1,"value":null}`}, {"trailing value", `{"schema":1,"value":{}} {}`},
		{"dangerous proto", `{"schema":1,"value":{"__proto__":{"x":1}}}`}, {"dangerous constructor nested", `{"schema":1,"value":{"a":{"constructor":1}}}`},
		{"dangerous prototype in array", `{"schema":1,"value":{"a":[{"prototype":1}]}}`}, {"dangerous escaped", `{"schema":1,"value":{"\u005f\u005fproto\u005f\u005f":1}}`},
		{"duplicate in value", `{"schema":1,"value":{"a":1,"a":2}}`}, {"escaped duplicate in value", `{"schema":1,"value":{"a":1,"\u0061":2}}`},
		{"depth object 5", `{"schema":1,"value":{"a":{"b":{"c":{"d":{"e":1}}}}}}`}, {"depth array 5", `{"schema":1,"value":{"a":[[[[1]]]]}}`},
		{"depth mixed 5", `{"schema":1,"value":{"a":[{"b":[[1]]}]}}`}, {"depth empty container 5", `{"schema":1,"value":{"a":[[[[]]]]}}`},
		{"overflow number", `{"schema":1,"value":{"n":1e999}}`}, {"negative overflow number", `{"schema":1,"value":{"n":-1e999}}`},
		{"NaN literal", `{"schema":1,"value":{"n":NaN}}`}, {"Infinity literal", `{"schema":1,"value":{"n":Infinity}}`},
		{"ttl zero", `{"schema":1,"value":{},"ttlMs":0}`}, {"ttl negative", `{"schema":1,"value":{},"ttlMs":-1}`},
		{"ttl over max", `{"schema":1,"value":{},"ttlMs":1800001}`}, {"ttl fractional over max", `{"schema":1,"value":{},"ttlMs":1800000.5}`},
		{"ttl string", `{"schema":1,"value":{},"ttlMs":"1000"}`}, {"ttl null", `{"schema":1,"value":{},"ttlMs":null}`},
		{"ttl bool", `{"schema":1,"value":{},"ttlMs":true}`}, {"ttl overflow", `{"schema":1,"value":{},"ttlMs":1e999}`},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			smMemWantCode(t, f.post("one", tc.body, base, base+1000), http.StatusBadRequest)
			smMemWantSnapshot(t, f.get("one", ""), `{"seed":1}`, base, base+1000)
		})
	}
	// Depth counts containers from the value object (=1); scalar leaves of
	// a depth-4 container pass, as do depth-4 empty containers.
	accepts := []struct{ name, body, value string }{
		{"empty object", `{"schema":1,"value":{},"ttlMs":1000}`, `{}`}, {"depth object 4 scalar", `{"schema":1,"value":{"a":{"b":{"c":{"d":1}}}},"ttlMs":1000}`, `{"a":{"b":{"c":{"d":1}}}}`},
		{"depth array 4 scalar", `{"schema":1,"value":{"a":[[[1]]]},"ttlMs":1000}`, `{"a":[[[1]]]}`}, {"depth mixed 4 scalar", `{"schema":1,"value":{"a":[{"b":[1]}]},"ttlMs":1000}`, `{"a":[{"b":[1]}]}`},
		{"depth empty containers 4", `{"schema":1,"value":{"a":{"b":{"c":{}}},"d":[[[]]]},"ttlMs":1000}`, `{"a":{"b":{"c":{}}},"d":[[[]]]}`}, {"escaped envelope key", `{"sch\u0065ma":1,"value":{"\u0061":1},"ttlMs":1000}`, `{"\u0061":1}`},
		{"leaf kinds", `{"schema":1,"value":{"s":"x","n":-0,"b":true,"z":null,"f":1.5e3},"ttlMs":1000}`, `{"s":"x","n":-0,"b":true,"z":null,"f":1.5e3}`}, {"underflow number", `{"schema":1,"value":{"n":1e-999},"ttlMs":1000}`, `{"n":1e-999}`},
		{"ttl fractional", `{"schema":1,"value":{"n":1},"ttlMs":1500.5}`, `{"n":1}`}, {"ttl max float spelling", `{"schema":1,"value":{"n":1},"ttlMs":1800000.0}`, `{"n":1}`},
	}
	for _, tc := range accepts {
		t.Run(tc.name, func(t *testing.T) {
			expires := base + 1000
			if strings.Contains(tc.body, "1500.5") {
				expires = base + 1500
			} else if strings.Contains(tc.body, "1800000") {
				expires = base + 1800000
			}
			smMemWantSnapshot(t, f.post("one", tc.body, base, expires), tc.value, base, expires)
			smMemWantSnapshot(t, f.get("one", ""), tc.value, base, expires)
		})
	}
	f.noOpens(t)
}

func TestCompanionStateMachineMemoryTimestamps(t *testing.T) {
	f := newSMMemFixture(t, "one", "two", "three", "four", "five", "six")
	base := smMemBaseNow
	body := `{"schema":1,"value":{"a":1},"ttlMs":1000}`
	smMemWantSnapshot(t, f.post("one", body, base, base+1000), `{"a":1}`, base, base+1000)
	seedIntact := func() { t.Helper(); smMemWantSnapshot(t, f.get("one", ""), `{"a":1}`, base, base+1000) }
	savedStr, expStr := strconv.FormatInt(base, 10), strconv.FormatInt(base+1000, 10)
	// Missing or non-canonical epoch headers: 400, slot unchanged.
	for _, tc := range []struct{ name, saved, expires string }{
		{"both missing", "", ""}, {"saved missing", "", expStr}, {"expires missing", savedStr, ""},
		{"saved plus sign", "+" + savedStr, expStr}, {"saved negative", "-1700000000000", expStr},
		{"saved leading zero", "0" + savedStr, expStr}, {"saved decimal", savedStr + ".0", expStr},
		{"saved exponent", "1700000000000e0", expStr}, {"saved hex", "0x18bc", expStr},
		{"saved internal space", "1700 000000000", expStr}, {"saved overflow", "99999999999999999999999", expStr},
		{"saved above safe integer", "9007199254740992", expStr}, {"expires plus sign", savedStr, "+" + expStr},
		{"expires leading zero", savedStr, "0" + expStr}, {"expires above safe integer", savedStr, "9007199254740992"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			smMemWantCode(t, f.postH("one", body, tc.saved, tc.expires), http.StatusBadRequest)
			seedIntact()
		})
	}
	// Duplicated headers are not one safe-integer value.
	for _, dup := range []string{companionSMMemorySavedAt, companionSMMemoryExpiresAt} {
		r := f.req(http.MethodPost, "one", body, companionTestOrigin)
		r.Header.Set(companionSMMemorySavedAt, savedStr)
		r.Header.Set(companionSMMemoryExpiresAt, expStr)
		r.Header.Add(dup, r.Header.Get(dup))
		smMemWantCode(t, f.serve(r), http.StatusBadRequest)
		seedIntact()
	}
	// Relation bounds: future saved, non-positive lifetime, already expired
	// at receipt, and delta beyond the effective TTL (never clamped).
	for _, tc := range []struct {
		name           string
		body           string
		saved, expires int64
	}{
		{"future saved", body, base + 1, base + 1001}, {"expires equals saved", body, base, base},
		{"expires before saved", body, base, base - 1}, {"expires equals now", body, base - 1000, base},
		{"already expired", body, base - 2000, base - 1000}, {"delta over custom ttl", body, base, base + 1001},
		{"delta over default ttl", `{"schema":1,"value":{"a":1}}`, base, base + 1800001}, {"delta over fractional ttl", `{"schema":1,"value":{"a":1},"ttlMs":1500.5}`, base, base + 1501},
	} {
		t.Run(tc.name, func(t *testing.T) {
			smMemWantCode(t, f.post("one", tc.body, tc.saved, tc.expires), http.StatusBadRequest)
			seedIntact()
		})
	}
	// A delayed write and its retry preserve the original deadline exactly.
	smMemWantSnapshot(t, f.post("one", `{"schema":1,"value":{"t":1},"ttlMs":1000}`, base, base+1000), `{"t":1}`, base, base+1000)
	f.now.Store(base + 999)
	smMemWantSnapshot(t, f.get("one", ""), `{"t":1}`, base, base+1000)
	smMemWantSnapshot(t, f.post("one", `{"schema":1,"value":{"t":1},"ttlMs":1000}`, base, base+1000), `{"t":1}`, base, base+1000)
	f.now.Store(base + 1000)
	smMemWant204(t, f.get("one", ""))
	// Replacement survives the replaced snapshot's old deadline.
	f.now.Store(base)
	smMemWantSnapshot(t, f.post("two", `{"schema":1,"value":{"v":1},"ttlMs":1000}`, base, base+1000), `{"v":1}`, base, base+1000)
	f.now.Store(base + 500)
	smMemWantSnapshot(t, f.post("two", `{"schema":1,"value":{"v":2},"ttlMs":100000}`, base+500, base+100500), `{"v":2}`, base+500, base+100500)
	f.now.Store(base + 1500)
	smMemWantSnapshot(t, f.get("two", ""), `{"v":2}`, base+500, base+100500)
	// A fresh slot after DELETE (then after expiry) is not killed by the
	// obsolete deadline of its predecessor.
	f.now.Store(base)
	smMemWantSnapshot(t, f.post("three", `{"schema":1,"value":{"v":1},"ttlMs":1000}`, base, base+1000), `{"v":1}`, base, base+1000)
	smMemWant204(t, f.del("three", companionTestOrigin))
	smMemWantSnapshot(t, f.post("three", `{"schema":1,"value":{"v":2},"ttlMs":100000}`, base, base+100000), `{"v":2}`, base, base+100000)
	f.now.Store(base + 5000)
	smMemWantSnapshot(t, f.get("three", ""), `{"v":2}`, base, base+100000)
	f.now.Store(base + 100000)
	smMemWant204(t, f.get("three", ""))
	smMemWantSnapshot(t, f.post("three", `{"schema":1,"value":{"v":3},"ttlMs":100000}`, base+100000, base+200000), `{"v":3}`, base+100000, base+200000)
	f.now.Store(base + 100001)
	smMemWantSnapshot(t, f.get("three", ""), `{"v":3}`, base+100000, base+200000)
	// Default TTL and the safe-integer ceiling, exactly at their bounds.
	f.now.Store(base)
	smMemWantSnapshot(t, f.post("four", `{"schema":1,"value":{"d":1}}`, base, base+1800000), `{"d":1}`, base, base+1800000)
	smMemWantSnapshot(t, f.post("five", `{"schema":1,"value":{"f":1},"ttlMs":1500.5}`, base, base+1500), `{"f":1}`, base, base+1500)
	const maxSafe = int64(companionSMMemoryMaxSafeMs)
	f.now.Store(maxSafe - 1000)
	smMemWantSnapshot(t, f.post("six", `{"schema":1,"value":{"s":1},"ttlMs":1000}`, maxSafe-1000, maxSafe), `{"s":1}`, maxSafe-1000, maxSafe)
	f.noOpens(t)
}

func TestCompanionStateMachineMemoryByteBounds(t *testing.T) {
	f := newSMMemFixture(t, "one")
	base := smMemBaseNow
	// Snapshot exactly 1024 bytes passes; 1025 fails with the slot unchanged.
	value := smMemPadValue(t, 1024, base, `{"a":"%s"}`)
	smMemWantSnapshot(t, f.post("one", `{"schema":1,"value":`+value+`}`, base, base+1800000), value, base, base+1800000)
	if w := f.get("one", ""); w.Body.Len() != 1024 {
		t.Fatalf("stored snapshot = %d bytes, want 1024", w.Body.Len())
	}
	over := smMemPadValue(t, 1025, base, `{"a":"%s"}`)
	smMemWantCode(t, f.post("one", `{"schema":1,"value":`+over+`}`, base, base+1800000), http.StatusBadRequest)
	smMemWantSnapshot(t, f.get("one", ""), value, base, base+1800000)
	// Raw body budget is independent: valid envelope plus whitespace past
	// 1024 raw bytes (and past 64KiB) is 400, while exactly 1024 raw passes.
	rawValue := `{"a":"` + strings.Repeat("x", 1024-len(smMemSnapshot(`{"a":""}`, base))) + `"}`
	compact := `{"schema":1,"value":` + rawValue + `}` // snapshot = 1024 bytes
	if len(compact) != 998 || len(smMemSnapshot(rawValue, base)) != 1024 {
		t.Fatalf("compact fixture = %d bytes, snapshot = %d, want 998/1024", len(compact), len(smMemSnapshot(rawValue, base)))
	}
	smMemWantSnapshot(t, f.post("one", compact+strings.Repeat(" ", 1024-len(compact)), base, base+1800000), rawValue, base, base+1800000)
	smMemWantCode(t, f.post("one", compact+strings.Repeat(" ", 1025-len(compact)), base, base+1800000), http.StatusBadRequest)
	smMemWantCode(t, f.post("one", compact+strings.Repeat(" ", 70<<10), base, base+1800000), http.StatusBadRequest)
	smMemWantSnapshot(t, f.get("one", ""), rawValue, base, base+1800000)
	// Write envelope exactly 1024 passes only when the snapshot also fits:
	// with a 7-digit ttlMs and 1-digit savedAtMs the snapshot is 1 byte
	// smaller, so a 1025-byte write is rejected on the write bound alone.
	f.now.Store(0)
	writeTmpl := `{"schema":1,"value":{"a":"%s"},"ttlMs":1800000}`
	padFor := func(total int) string { return strings.Repeat("x", total-len(fmt.Sprintf(writeTmpl, ""))) }
	smMemWantCode(t, f.post("one", fmt.Sprintf(writeTmpl, padFor(1025)), 0, 1800000), http.StatusBadRequest)
	smMemWantSnapshot(t, f.post("one", fmt.Sprintf(writeTmpl, padFor(1024)), 0, 1800000), fmt.Sprintf(`{"a":"%s"}`, padFor(1024)), 0, 1800000)
	f.now.Store(base)
	// 1e21 expands to 1e+21 under JS serialization (+1 byte): a raw
	// 1024-byte snapshot is over the JS-measured bound, 1023 is exact-fit.
	numValue := smMemPadValue(t, 1024, base, `{"n":1e21,"a":"%s"}`)
	smMemWantCode(t, f.post("one", `{"schema":1,"value":`+numValue+`}`, base, base+1800000), http.StatusBadRequest)
	numValue = smMemPadValue(t, 1023, base, `{"n":1e21,"a":"%s"}`)
	smMemWantSnapshot(t, f.post("one", `{"schema":1,"value":`+numValue+`}`, base, base+1800000), numValue, base, base+1800000)
	if w := f.get("one", ""); !strings.Contains(w.Body.String(), `"n":1e21`) {
		t.Fatalf("stored numbers rewritten: %s", w.Body.String())
	}
	// Raw <>& and multi-byte Unicode count as UTF-8 bytes (JS stringify
	// spelling), hitting the snapshot bound exactly.
	uniValue := smMemPadValue(t, 1024, base, "{\"s\":\"<>&é😀中文%s\"}")
	smMemWantSnapshot(t, f.post("one", `{"schema":1,"value":`+uniValue+`}`, base, base+1800000), uniValue, base, base+1800000)
	if w := f.get("one", ""); w.Body.Len() != 1024 || !strings.Contains(w.Body.String(), "<>&é😀中文") {
		t.Fatalf("unicode snapshot = %d bytes %q", w.Body.Len(), w.Body.String()[:64])
	}
	// Escaped surrogate pair is accepted and stored exactly as sent.
	escValue := smMemPadValue(t, 1024, base, `{"s":"\ud83d\ude00%s"}`)
	smMemWantSnapshot(t, f.post("one", `{"schema":1,"value":`+escValue+`}`, base, base+1800000), escValue, base, base+1800000)
	if w := f.get("one", ""); !strings.Contains(w.Body.String(), `\ud83d\ude00`) {
		t.Fatalf("escaped surrogate rewritten: %s", w.Body.String())
	}
	// Invalid UTF-8 anywhere in the body is a 400 with the slot unchanged.
	badUTF8 := string(append(append([]byte(`{"schema":1,"value":{"s":"`), 0xff), []byte(`"}}`)...))
	smMemWantCode(t, f.post("one", badUTF8, base, base+1800000), http.StatusBadRequest)
	smMemWantSnapshot(t, f.get("one", ""), escValue, base, base+1800000)
	f.noOpens(t)
}

func TestCompanionStateMachineMemoryColdCatalogAndRemovedPack(t *testing.T) {
	f := newSMMemFixture(t) // no catalog published yet
	base := smMemBaseNow
	body := `{"schema":1,"value":{"a":1},"ttlMs":1000}`
	smMemWantCode(t, f.get("one", ""), http.StatusServiceUnavailable)
	smMemWantCode(t, f.post("one", body, base, base+1000), http.StatusServiceUnavailable)
	smMemWantCode(t, f.del("one", companionTestOrigin), http.StatusServiceUnavailable)
	if f.d.companionPacks.active.Load() != nil {
		t.Fatal("cold memory request published a catalog")
	}
	f.noOpens(t)
	// The refused cold POST stored nothing; warm known packs work, and a
	// pack removed from the published catalog answers 404 on all methods.
	f.publish("one")
	smMemWant204(t, f.get("one", ""))
	smMemWantSnapshot(t, f.post("one", body, base, base+1000), `{"a":1}`, base, base+1000)
	smMemWantSnapshot(t, f.get("one", ""), `{"a":1}`, base, base+1000)
	f.publish()
	smMemWantCode(t, f.get("one", ""), http.StatusNotFound)
	smMemWantCode(t, f.post("one", body, base, base+1000), http.StatusNotFound)
	smMemWantCode(t, f.del("one", companionTestOrigin), http.StatusNotFound)
	f.noOpens(t)
}

func TestCompanionStateMachineMemoryCapacityAndRestart(t *testing.T) {
	var packs []string
	for i := 0; i <= companionSMMemoryMaxSlots+1; i++ {
		packs = append(packs, fmt.Sprintf("p%02d", i))
	}
	f := newSMMemFixture(t, packs...)
	base := smMemBaseNow
	for _, pack := range packs[:companionSMMemoryMaxSlots] {
		body, expires := `{"schema":1,"value":{"p":1}}`, base+1800000
		if pack == "p01" { // short-lived slot for the expiry-reclaim step
			body, expires = `{"schema":1,"value":{"p":1},"ttlMs":1000}`, base+1000
		}
		smMemWantCode(t, f.post(pack, body, base, expires), http.StatusOK)
	}
	// The 65th distinct pack is rejected without evicting live slots.
	smMemWantCode(t, f.post("p64", `{"schema":1,"value":{"p":64}}`, base, base+1800000), http.StatusTooManyRequests)
	smMemWant204(t, f.get("p64", ""))
	smMemWantSnapshot(t, f.get("p00", ""), `{"p":1}`, base, base+1800000)
	// Replacement of an existing slot still succeeds at capacity.
	smMemWantSnapshot(t, f.post("p00", `{"schema":1,"value":{"p":100}}`, base, base+1800000), `{"p":100}`, base, base+1800000)
	// DELETE frees capacity for the previously rejected pack.
	smMemWant204(t, f.del("p00", companionTestOrigin))
	smMemWantCode(t, f.post("p64", `{"schema":1,"value":{"p":64}}`, base, base+1800000), http.StatusOK)
	smMemWantCode(t, f.post("p65", `{"schema":1,"value":{"p":65}}`, base, base+1800000), http.StatusTooManyRequests)
	// Expiry also reclaims: past p01's deadline a new pack fits again.
	f.now.Store(base + 1001)
	smMemWantCode(t, f.post("p65", `{"schema":1,"value":{"p":65}}`, base+1001, base+1001+1800000), http.StatusOK)
	smMemWant204(t, f.get("p01", ""))
	smMemWantSnapshot(t, f.get("p65", ""), `{"p":65}`, base+1001, base+1001+1800000)
	f.noOpens(t)
	// Daemon restart: a fresh daemon RAM store starts empty for every pack.
	f2 := newSMMemFixture(t, packs...)
	smMemWant204(t, f2.get("p00", ""))
	smMemWant204(t, f2.get("p64", ""))
	f2.noOpens(t)
}

func TestCompanionStateMachineMemoryConcurrentLastWriterWins(t *testing.T) {
	f := newSMMemFixture(t, "one")
	base := smMemBaseNow
	const workers, perWorker = 8, 25
	var wg sync.WaitGroup
	var bad atomic.Int64
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				body := fmt.Sprintf(`{"schema":1,"value":{"w":%d,"n":%d},"ttlMs":1000}`, w, i)
				if rec := f.post("one", body, base, base+1000); rec.Code != http.StatusOK {
					bad.Add(1)
				}
				if rec := f.get("one", ""); rec.Code != http.StatusOK {
					bad.Add(1)
				}
			}
		}(w)
	}
	wg.Wait()
	// No DELETEs and the fake clock never advances past base+1000, so the
	// slot can neither be cleared nor expire underneath the writers: every
	// post-following GET above must have been a 200, never a 204.
	// Each worker writes sequentially (n = 0..perWorker-1), so the globally
	// last accepted write is necessarily some worker's final iteration:
	// one complete {w, n: perWorker-1} value, never a torn mix and never an
	// absent field read back as zero. Pointer fields make a missing key a
	// nil failure instead of a silent 0.
	if n := bad.Load(); n != 0 {
		t.Fatalf("%d concurrent requests failed", n)
	}
	rec := f.get("one", "")
	var snap struct {
		Schema *int `json:"schema"`
		Value  *struct {
			W *int `json:"w"`
			N *int `json:"n"`
		} `json:"value"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &snap) != nil ||
		snap.Schema == nil || *snap.Schema != 1 || snap.Value == nil ||
		snap.Value.W == nil || snap.Value.N == nil ||
		*snap.Value.W < 0 || *snap.Value.W >= workers || *snap.Value.N != perWorker-1 {
		t.Fatalf("final snapshot: %d %s", rec.Code, rec.Body.String())
	}
	// Pin the exact body of one complete final write via a fresh GET (no
	// writers remain, the clock is fixed, so the slot is unchanged).
	smMemWantSnapshot(t, f.get("one", ""),
		fmt.Sprintf(`{"w":%d,"n":%d}`, *snap.Value.W, perWorker-1), base, base+1000)
	f.noOpens(t)
}

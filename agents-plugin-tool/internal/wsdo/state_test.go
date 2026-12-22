package wsdo

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dop251/goja"
)

type memoryStateRow struct {
	data string
	rev  int64
}
type memoryState struct {
	mu                       sync.Mutex
	auth                     StateAuthority
	rows                     map[string]memoryStateRow
	revision                 int64
	writes, reads, conflicts int
	storageErr               error
	getHook                  func(context.Context)
}

func newMemoryState() *memoryState {
	return &memoryState{auth: StateAuthority{true, true, true, true}, rows: make(map[string]memoryStateRow)}
}
func (m *memoryState) Authority() StateAuthority  { m.mu.Lock(); defer m.mu.Unlock(); return m.auth }
func (m *memoryState) authority(a StateAuthority) { m.mu.Lock(); defer m.mu.Unlock(); m.auth = a }
func (m *memoryState) Get(ctx context.Context, scope, key string) (string, int64, bool, error) {
	if m.getHook != nil {
		m.getHook(ctx)
	}
	if err := ctx.Err(); err != nil {
		return "", 0, false, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reads++
	r, ok := m.rows[scope+"/"+key]
	return r.data, r.rev, ok, m.storageErr
}
func (m *memoryState) Set(ctx context.Context, scope, key, data string, expected *int64) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.storageErr != nil {
		return 0, m.storageErr
	}
	id := scope + "/" + key
	r, found := m.rows[id]
	if expected != nil {
		if m.conflicts > 0 {
			m.conflicts--
			return 0, fmt.Errorf("fixture: %w", ErrStateCASConflict)
		}
		if (*expected == 0 && found) || (*expected != 0 && (!found || r.rev != *expected)) {
			return 0, ErrStateCASConflict
		}
	}
	m.revision++
	m.rows[id] = memoryStateRow{data, m.revision}
	m.writes++
	return m.revision, nil
}
func (m *memoryState) Delete(ctx context.Context, scope, key string, expected *int64) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.storageErr != nil {
		return false, m.storageErr
	}
	id := scope + "/" + key
	r, found := m.rows[id]
	if expected != nil {
		if m.conflicts > 0 {
			m.conflicts--
			return false, ErrStateCASConflict
		}
		if !found || r.rev != *expected {
			return false, ErrStateCASConflict
		}
	}
	if found {
		delete(m.rows, id)
		m.writes++
	}
	return found, nil
}
func (m *memoryState) Keys(ctx context.Context, scope, prefix string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	keys := []string{}
	for k := range m.rows {
		if strings.HasPrefix(k, scope+"/"+prefix) {
			keys = append(keys, strings.TrimPrefix(k, scope+"/"))
		}
	}
	sort.Strings(keys)
	return keys, m.storageErr
}
func (m *memoryState) Clear(ctx context.Context, scope string) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int64
	for k := range m.rows {
		if strings.HasPrefix(k, scope+"/") {
			delete(m.rows, k)
			n++
		}
	}
	m.writes++
	return n, m.storageErr
}
func stateRun(code string, state StateBridge, limits Limits, invoke InvokeFunc) Result {
	return Run(context.Background(), RunOptions{Code: code, StateBridge: state, Limits: limits, ToolPaths: []string{"tick", "git.status"}, Invoke: invoke})
}

const stateAssert = "function check(v){if(!v)throw new Error('state assertion failed');}\n"

func stateOK(t *testing.T, r Result) {
	t.Helper()
	if r.Err != nil {
		t.Fatal(r.Formatted)
	}
}

func TestStateHappyPaths(t *testing.T) {
	m := newMemoryState()
	r := stateRun(stateAssert+`
check(ws.local.get("missing")===undefined);
check(ws.global.getWithRev("missing")===undefined);
check(ws.local.set("null",null)===undefined);check(ws.local.get("null")===null);
check(ws.local.set("a",{n:1,list:[true,"<&>",null]})===undefined);
let a=ws.local.get("a");check(Array.isArray(a.list));check(a.n===1);a.n=9;check(ws.local.get("a").n===1);
check(ws.local.keys().join(",")==="a,null");check(ws.local.keys("n").join(",")==="null");check(ws.local.keys(undefined).length===2);
check(ws.local.del("missing")===false);check(ws.local.del("a")===true);
let first=ws.global.set("a",{x:2});check(first.rev>=1);
let cur=ws.global.getWithRev("a");check(cur.rev===first.rev&&cur.value.x===2);
check(ws.global.get("a").x===2);ws.global.set("null",null);check(ws.global.get("null")===null);
check(ws.global.keys().join(",")==="a,null");check(ws.global.keys("a").join(",")==="a");check(ws.global.keys(undefined).length===2);
check(ws.global.del("a")===true);check(ws.global.del("a")===false);
check(ws.local.clear()===1);check(ws.local.clear()===0);check(ws.global.get("null")===null);
return true;`, m, Limits{}, nil)
	stateOK(t, r)
	if r.Value != true {
		t.Fatal(r)
	}
	r = stateRun(`return [ws.local.keys().length,ws.global.get("null")===null];`, m, Limits{}, nil)
	stateOK(t, r)
	if !reflect.DeepEqual(r.Value, []any{float64(0), true}) {
		t.Fatal(r.Value)
	}
}
func TestStateToolNativeContainersAndSafeDecode(t *testing.T) {
	r := stateRun(stateAssert+`
const st=ws.git.status();check(Array.isArray(st.files));check(Array.isArray(st.files[0].names));
ws.local.set("st",st);const got=ws.local.get("st");
check(Array.isArray(got.files));check(got.files[0].names[0]==="a");
check(Object.getOwnPropertyDescriptor(got,"__proto__").value.safe===true);
check(Object.getPrototypeOf(got)===Object.prototype);ws.local.set("copy",got);return true;`, newMemoryState(), Limits{}, func(context.Context, CallRequest) CallResult {
		return CallResult{Value: map[string]any{"files": []any{map[string]any{"names": []any{"a", "b"}}}, "__proto__": map[string]any{"safe": true}}}
	})
	stateOK(t, r)
	if r.Value != true {
		t.Fatal(r)
	}
	r = stateRun(`const a=ws.tick();ws.local.set("arr",a);return Array.isArray(ws.local.get("arr"));`, newMemoryState(), Limits{}, func(context.Context, CallRequest) CallResult {
		return CallResult{Value: []any{1, map[string]any{"a": true}}}
	})
	stateOK(t, r)
	if r.Value != true {
		t.Fatal(r)
	}
}
func TestStateStrictGraphRejections(t *testing.T) {
	cases := []struct{ name, expr, want string }{
		{"undefined", "undefined", "undefined"}, {"property-undefined", "({x:undefined})", "undefined"}, {"array-undefined", "[undefined]", "undefined"},
		{"sparse", "[1,,3]", "sparse"}, {"empty-array", "new Array(2)", "sparse"},
		{"function", "(function(){})", "functions"}, {"arrow", "(()=>1)", "functions"}, {"async", "(async()=>1)", "functions"},
		{"closure", "(()=>{const x=1;return ()=>x})()", "functions"}, {"method", "({x(){return 1}})", "functions"}, {"toJSON", "({toJSON(){return 1}})", "functions"},
		{"symbol", "Symbol('secret')", "symbols"}, {"symbol-key", "({[Symbol('s')]:1})", "symbol keys"},
		{"hidden-symbol", "Object.defineProperty({},Symbol('s'),{value:1})", "symbol keys"}, {"bigint", "1n", "JSON"},
		{"NaN", "NaN", "finite"}, {"infinity", "Infinity", "finite"}, {"negative-infinity", "-Infinity", "finite"},
		{"cycle", "(()=>{const a={};a.x=a;return a})()", "circular reference"}, {"array-cycle", "(()=>{const a=[];a.push(a);return a})()", "circular reference"},
		{"depth", "(()=>{let a=0;for(let i=0;i<66;i++)a={x:a};return a})()", "depth"},
		{"date", "new Date()", "native array"}, {"regexp", "/x/", "native array"}, {"map", "new Map()", "native array"}, {"set", "new Set()", "native array"},
		{"weakmap", "new WeakMap()", "native array"}, {"weakset", "new WeakSet()", "native array"}, {"error", "new Error('secret')", "native array"},
		{"type-error", "new TypeError('secret')", "native array"}, {"promise", "Promise.resolve(1)", "native array"},
		{"buffer", "new ArrayBuffer(4)", "native array"}, {"view", "new DataView(new ArrayBuffer(4))", "native array"}, {"typed", "new Uint8Array(2)", "native array"},
		{"number-box", "new Number(1)", "native array"}, {"string-box", "new String('a')", "native array"}, {"boolean-box", "new Boolean(true)", "native array"},
		{"class", "new (class Foo {})()", "native array"}, {"custom-prototype", "Object.create({custom:1})", "native array"},

		{"array-extra-key", "(()=>{const a=[1];a.extra=2;return a})()", "non-index"},
		{"oversize", "'x'.repeat(262144)", "byte limit"}, {"exponential-DAG", "(()=>{let a={};for(let i=0;i<30;i++)a={a,b:a};return a})()", "byte limit"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := newMemoryState()
			r := stateRun("const value="+tc.expr+`;ws.local.set("k",value);`, m, Limits{}, nil)
			if r.Err == nil || r.StaticRefused || !strings.Contains(r.Err.Error(), tc.want) || m.writes != 0 {
				t.Fatalf("want %s writes=%d: %s", tc.want, m.writes, r.Formatted)
			}
		})
	}
}

func TestStateUndefinedPathErrors(t *testing.T) {
	cases := []struct {
		name, expr, want string
	}{
		{"top-level", "undefined", "state value must not be undefined"},
		{"object-field", "({foo:undefined})", "state value must not be undefined at foo"},
		{"array-element", "[undefined]", "state value must not be undefined at [0]"},
		{"nested-array-in-object", "({tools:[{}, {returnShape:undefined}]})", "state value must not be undefined at tools[1].returnShape"},
		{"non-identifier-key", "({items:[{\"a.b\":undefined}]})", "state value must not be undefined at items[0][\"a.b\"]"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			vm := goja.New()
			s := newRunState(context.Background(), vm, DefaultLimits())
			defer s.close()
			b := &hostBridge{vm: vm, state: s}
			if err := b.bindState(vm.NewObject(), map[string]*goja.Object{}); err != nil {
				t.Fatal(err)
			}
			value, err := vm.RunString(tc.expr)
			if err != nil {
				t.Fatal(err)
			}
			_, err = b.encodeStateJSON(value)
			if err == nil || err.Error() != tc.want {
				t.Fatalf("want %q, got %v", tc.want, err)
			}
		})
	}
}

func TestStateStrictAcceptedValues(t *testing.T) {
	m := newMemoryState()
	r := stateRun(stateAssert+`
const shared={v:1};ws.local.set("dag",{a:shared,b:shared});check(ws.local.get("dag").b.v===1);
let invoked=false;const obj=Object.create(null);obj.x=1;
Object.defineProperty(obj,"toJSON",{value(){invoked=true;throw new Error("must not run")}});
ws.local.set("hidden",obj);check(!invoked);
const text='\b\f\n\r\t"\\\u0000한😀<&>';
ws.local.set("text",text);check(ws.local.get("text")===text);
ws.local.set("zero",-0);check(ws.local.get("zero")===0);
ws.local.set("primitive",[null,true,false,123,1.25]);return true;`, m, Limits{}, nil)
	stateOK(t, r)
	if r.Value != true || m.rows["local/zero"].data != "0" || strings.Contains(m.rows["local/text"].data, "\\u003c") {
		t.Fatal(r.Formatted, m.rows)
	}
	r = stateRun(`ws.local.set("exact","x".repeat(262142));`, m, Limits{}, nil)
	stateOK(t, r)
	if len(m.rows["local/exact"].data) != 262144 {
		t.Fatal("wrong encoded size")
	}
}
func TestStateHostObjectsRejected(t *testing.T) {
	for _, host := range []any{struct{ X int }{1}, &struct{ X int }{1}, make(chan int), func() {}, map[string]int{"a": 1}, []int{1, 2}} {
		t.Run(fmt.Sprintf("%T", host), func(t *testing.T) {
			m := newMemoryState()
			r := stateRun(`const host=ws.tick();ws.local.set("host",host);`, m, Limits{}, func(context.Context, CallRequest) CallResult { return CallResult{Value: host} })
			if r.Err == nil || m.writes != 0 {
				t.Fatal(r.Formatted)
			}
		})
	}
	// Raw Go containers must fail even when ExportType matches native containers.
	for _, host := range []any{map[string]any{"a": 1}, []any{1}, map[string]int{"a": 1}, []int{1}} {
		vm := goja.New()
		s := newRunState(context.Background(), vm, DefaultLimits())
		b := &hostBridge{vm: vm, state: s}
		if err := b.bindState(vm.NewObject(), map[string]*goja.Object{}); err != nil {
			t.Fatal(err)
		}
		_, err := b.encodeStateJSON(vm.ToValue(host))
		s.close()
		if err == nil {
			t.Fatalf("host accepted: %T", host)
		}
	}
}
func TestStateGetterAndCallbackWatchdogs(t *testing.T) {
	for _, expr := range []string{"({get x(){while(true){}}})", "Object.defineProperty([1],'0',{get(){while(true){}}})"} {
		r := runBounded(t, RunOptions{Code: "const value=" + expr + `;ws.local.set("k",value);`, StateBridge: newMemoryState(), Limits: Limits{CPUSliceLimit: 20 * time.Millisecond}})
		if r.Err == nil || !strings.Contains(r.Err.Error(), "CPU slice") || len(r.Trace) != 1 || r.Trace[0].OK {
			t.Fatal(r.Formatted)
		}
	}
	r := stateRun(`ws.local.set("k",{get x(){throw new Error("getter exploded")}});`, newMemoryState(), Limits{}, nil)
	if r.Err == nil || !strings.Contains(r.Err.Error(), "getter exploded") {
		t.Fatal(r.Formatted)
	}
	r = runBounded(t, RunOptions{Code: `ws.global.update("k",()=>{while(true){}});`, StateBridge: newMemoryState(), Limits: Limits{CPUSliceLimit: 20 * time.Millisecond}})
	if r.Err == nil || !strings.Contains(r.Err.Error(), "CPU slice") || len(r.Trace) != 1 || r.Trace[0].OK {
		t.Fatal(r.Formatted)
	}
	var samples atomic.Uint64
	r = runBounded(t, RunOptions{Code: `ws.local.set("k",{get x(){while(true){}}});`, StateBridge: newMemoryState(), Limits: Limits{CPUSliceLimit: 10 * time.Second, HeapSamplePeriod: time.Millisecond, HeapGrowthLimit: 1, ReadHeapObjects: func() uint64 { return samples.Add(2) }}})
	if r.Err == nil || !strings.Contains(r.Err.Error(), "memory growth") {
		t.Fatal(r.Formatted)
	}
}

func TestStateCASSetAndDelete(t *testing.T) {
	m := newMemoryState()
	r := stateRun(stateAssert+`
const a=ws.global.set("k",1,{expectedRev:0});
function conflict(fn){let caught=false;try{fn()}catch(e){caught=e instanceof Error&&e.message.startsWith("cas_conflict:")}check(caught)}
conflict(()=>ws.global.set("k",2,{expectedRev:0}));
conflict(()=>ws.global.set("missing",2,{expectedRev:1}));
conflict(()=>ws.global.set("k",2,{expectedRev:a.rev+1}));
const b=ws.global.set("k",2,{expectedRev:a.rev});check(b.rev>a.rev);
conflict(()=>ws.global.del("k",{expectedRev:a.rev}));
conflict(()=>ws.global.del("missing",{expectedRev:1}));
conflict(()=>ws.global.del("missing",{expectedRev:0}));
check(ws.global.del("k",{expectedRev:b.rev})===true);
const c=ws.global.set("k",3,{expectedRev:0});check(c.rev>b.rev);
conflict(()=>ws.global.set("k",4,{expectedRev:a.rev}));
check(ws.global.del("k",undefined)===true);
check(ws.global.set("k",5,undefined).rev>c.rev);return true;`, m, Limits{}, nil)
	stateOK(t, r)
	if r.Value != true {
		t.Fatal(r)
	}
}
func TestStateUpdateOutcomes(t *testing.T) {
	r := stateRun(stateAssert+`
const a=ws.global.update("k",cur=>{check(cur===undefined);return {n:1}});
check(a.value.n===1&&a.rev>=1);a.value.n=9;check(ws.global.get("k").n===1);
const b=ws.global.update("k",cur=>({n:cur.n+1}),{maxRetries:1});
check(b.value.n===2&&b.rev>a.rev);
const d=ws.global.update("k",cur=>{check(cur.n===2);return undefined});
check(d.deleted===true&&d.rev===0);
const absent=ws.global.update("k",()=>undefined,{maxRetries:64});
check(absent.deleted===false&&absent.rev===0);check(ws.global.get("k")===undefined);return true;`, newMemoryState(), Limits{}, nil)
	stateOK(t, r)
	if r.Value != true {
		t.Fatal(r)
	}
}
func TestStateUpdateRetries(t *testing.T) {
	for _, mode := range []string{"write", "delete", "exhaust"} {
		t.Run(mode, func(t *testing.T) {
			m := newMemoryState()
			if _, err := m.Set(context.Background(), "global", "k", "1", nil); err != nil {
				t.Fatal(err)
			}
			m.conflicts = 2
			code := `let calls=0;const r=ws.global.update("k",cur=>{calls++;return cur+1},{maxRetries:3});return calls===3&&r.value===2;`
			if mode == "delete" {
				code = `let calls=0;const r=ws.global.update("k",cur=>{calls++;return undefined},{maxRetries:3});return calls===3&&r.deleted===true;`
			}
			if mode == "exhaust" {
				code = `try{ws.global.update("k",x=>x+1,{maxRetries:2})}catch(e){return e instanceof Error&&e.message.startsWith("cas_conflict:")}`
			}
			r := stateRun(code, m, Limits{MaxStateOps: 1}, nil)
			stateOK(t, r)
			if r.Value != true || len(r.Trace) != 1 || r.Trace[0].OK == (mode == "exhaust") || !strings.Contains(r.Trace[0].Summary, "attempts=") {
				t.Fatal(r.Formatted)
			}
		})
	}
}
func TestStateUpdateNestedCalls(t *testing.T) {
	for _, body := range []string{
		`return ws.tick()`, `return ws.local.get("k")`, `ws.local.set("k",1);return 1`, `return ws.global.get("k")`,
		`return ws.global.update("k",()=>1)`, `function helper(){return ws.tick()}return helper()`,
		`return {get x(){return ws.tick()}}`, `return {get x(){return ws.local.get("k")}}`, `return {get x(){return ws.global.get("k")}}`,
	} {
		t.Run(body, func(t *testing.T) {
			m := newMemoryState()
			r := stateRun(`ws.global.update("k",()=>{`+body+`});`, m, Limits{}, func(context.Context, CallRequest) CallResult { t.Error("nested tool executed"); return CallResult{} })
			if r.Err == nil || !strings.Contains(r.Err.Error(), "nested ws.* calls are forbidden") || m.writes != 0 || len(r.Trace) != 1 || r.Trace[0].OK {
				t.Fatal(r.Formatted)
			}
		})
	}
	r := stateRun(`try{ws.global.update("k",()=>{throw new Error("transform failed")})}catch(e){if(!e.message.includes("transform failed"))throw e}ws.local.set("after",1);return ws.local.get("after");`, newMemoryState(), Limits{}, nil)
	stateOK(t, r)
	if r.Value != float64(1) {
		t.Fatal(r)
	}
}
func TestStateStaticPreflight(t *testing.T) {
	invalid := []string{
		`const ws={};`, `const l=ws.local;`, `const g=ws.global;`, `const fn=ws.local.get;`,
		`ws.local[k]("a");`, `ws["local"].get("a");`, `ws.local?.get("a");`, `Object.defineProperty(ws.local,"get",{});`,
		`ws.local();`, `ws.global();`, `ws.global.clear();`, `ws.local.unknown();`, `ws.local.get.bar();`,
		`ws.local.get();`, `ws.local.get("a",1);`, `ws.local.set("a");`, `ws.local.clear(1);`,
		`ws.global.getWithRev();`, `ws.global.update("a");`, `ws.global.del("a",{},{});`, `ws.local.keys("a","b");`,
		`ws.local.get("");`, `ws.local.get("` + strings.Repeat("a", 257) + `");`, `ws.local.get("\u0000");`, `ws.local.get("\u007f");`,
		`ws.local.get(1);`, `ws.local.get({x:dynamic});`,
		`ws.local.set("a",undefined);`, `ws.local.set("a",()=>1);`, `ws.local.set("a",function(){});`, `ws.local.set("a",class{});`, `ws.local.set("a",/a/);`,
		`ws.local.keys(1);`, `ws.global.keys(null);`,
		`ws.global.update("a","no");`, `ws.global.update("a",{});`, `ws.global.update("a",[]);`, `ws.global.update("a",null);`, `ws.global.update("a",undefined);`, `ws.global.update("a",true);`,
		`ws.global.set("a",1,[]);`, `ws.global.del("a",null);`, `ws.global.set("a",1,"no");`,
		`ws.global.set("a",1,{unexpected:1});`, `ws.global.del("a",{expectedRev:-1});`, `ws.global.set("a",1,{expectedRev:1.5});`,
		`ws.global.set("a",1,{expectedRev:"1"});`, `ws.global.set("a",1,{expectedRev:9007199254740992});`,
		`ws.global.update("a",()=>1,{expectedRev:0});`, `ws.global.update("a",()=>1,{maxRetries:0});`, `ws.global.update("a",()=>1,{maxRetries:65});`, `ws.global.update("a",()=>1,{maxRetries:1.5});`,
	}
	for _, code := range invalid {
		t.Run(code, func(t *testing.T) {
			calls := 0
			r := stateRun("ws.tick();\n"+code, newMemoryState(), Limits{}, func(context.Context, CallRequest) CallResult { calls++; return CallResult{} })
			if r.Err == nil || !r.StaticRefused || calls != 0 || len(r.Trace) != 0 {
				t.Fatal(r.Formatted)
			}
			if strings.Contains(r.Formatted, "accept at most one argument object") {
				t.Fatal("state call hit MCP argument rule", r.Formatted)
			}
		})
	}
	checks := 0
	r := Run(context.Background(), RunOptions{Code: `ws.local.set("a",1);ws.global.update("a",()=>1);`, StateBridge: newMemoryState(), StaticCheck: func(ToolCallSite) []Diagnostic { checks++; return []Diagnostic{{Message: "MCP only"}} }})
	stateOK(t, r)
	if checks != 0 {
		t.Fatal(checks)
	}
	for _, code := range []string{`ws.local.foo()`, `ws.global.clear()`, `ws.local()`, `ws.local.get.bar()`} {
		_, ds, err := Validate(code, nil, Limits{})
		if err == nil || len(ds) != 1 || !strings.Contains(ds[0].Message, "unknown state method: ws.") {
			t.Fatal(ds, err)
		}
	}
}
func TestStateAvailabilityAndAuthority(t *testing.T) {
	for _, path := range []string{`ws.local.get("a")`, `ws.local.set("a",1)`, `ws.global.get("a")`, `ws.global.update("a",()=>1)`} {
		calls := 0
		r := stateRun("ws.tick();"+path, nil, Limits{}, func(context.Context, CallRequest) CallResult { calls++; return CallResult{} })
		if r.Err == nil || !r.StaticRefused || calls != 0 || !strings.Contains(r.Formatted, "state storage is unavailable") {
			t.Fatal(r.Formatted)
		}
	}
	for _, tc := range []struct {
		code string
		auth StateAuthority
	}{
		{`ws.local.get("a")`, StateAuthority{LocalWrite: true, GlobalRead: true, GlobalWrite: true}},
		{`ws.local.keys()`, StateAuthority{LocalWrite: true, GlobalRead: true, GlobalWrite: true}},
		{`ws.local.set("a",1)`, StateAuthority{LocalRead: true, GlobalRead: true, GlobalWrite: true}},
		{`ws.local.del("a")`, StateAuthority{LocalRead: true, GlobalRead: true, GlobalWrite: true}},
		{`ws.local.clear()`, StateAuthority{LocalRead: true, GlobalRead: true, GlobalWrite: true}},
		{`ws.global.get("a")`, StateAuthority{LocalRead: true, LocalWrite: true, GlobalWrite: true}},
		{`ws.global.getWithRev("a")`, StateAuthority{LocalRead: true, LocalWrite: true, GlobalWrite: true}},
		{`ws.global.keys()`, StateAuthority{LocalRead: true, LocalWrite: true, GlobalWrite: true}},
		{`ws.global.set("a",1)`, StateAuthority{LocalRead: true, LocalWrite: true, GlobalRead: true}},
		{`ws.global.del("a")`, StateAuthority{LocalRead: true, LocalWrite: true, GlobalRead: true}},
		{`ws.global.update("a",()=>1)`, StateAuthority{LocalRead: true, LocalWrite: true, GlobalRead: true}},
		{`ws.global.update("a",()=>1)`, StateAuthority{LocalRead: true, LocalWrite: true, GlobalWrite: true}},
	} {
		t.Run(tc.code+fmt.Sprint(tc.auth), func(t *testing.T) {
			m := newMemoryState()
			m.authority(tc.auth)
			calls := 0
			r := stateRun("ws.tick();"+tc.code, m, Limits{}, func(context.Context, CallRequest) CallResult { calls++; return CallResult{} })
			if r.Err == nil || !r.StaticRefused || calls != 0 || !strings.Contains(r.Formatted, "state authority") {
				t.Fatal(r.Formatted)
			}
			m.authority(StateAuthority{true, true, true, true})
			r = stateRun("ws.tick();"+tc.code, m, Limits{}, func(context.Context, CallRequest) CallResult { m.authority(tc.auth); return CallResult{} })
			if r.Err == nil || r.StaticRefused || m.writes != 0 || m.reads != 0 || !strings.Contains(r.Formatted, "state authority") {
				t.Fatal(r.Formatted)
			}
		})
	}
	m := newMemoryState()
	r := stateRun(`ws.global.set("a",{get x(){ws.tick();return 1}});`, m, Limits{}, func(context.Context, CallRequest) CallResult {
		m.authority(StateAuthority{true, true, true, false})
		return CallResult{}
	})
	if r.Err == nil || m.writes != 0 || !strings.Contains(r.Formatted, "state authority") {
		t.Fatal(r.Formatted)
	}
	for _, path := range []string{"local", "local.get", "local.other", "global", "global.clear"} {
		r := Run(context.Background(), RunOptions{Code: `return 1`, ToolPaths: []string{path}, StateBridge: newMemoryState()})
		if r.Err == nil || !strings.Contains(r.Formatted, "reserved state tool path") {
			t.Fatal(r.Formatted)
		}
	}
}
func TestStateDynamicArguments(t *testing.T) {
	for _, code := range []string{
		`const k="";ws.local.get(k)`, `const k="x".repeat(257);ws.local.get(k)`, `const k="\n";ws.local.get(k)`,
		`const k=1;ws.local.get(k)`, `const p=null;ws.local.keys(p)`, `const f=1;ws.global.update("a",f)`,
		`const o={expectedRev:-1};ws.global.set("a",1,o)`, `const o={expectedRev:1.5};ws.global.set("a",1,o)`,
		`const o={expectedRev:9007199254740992};ws.global.set("a",1,o)`, `const o={expectedRev:NaN};ws.global.set("a",1,o)`,
		`const o={expectedRev:new Number(1)};ws.global.set("a",1,o)`, `const o={x:1};ws.global.set("a",1,o)`,
		`const o=Object.create({});ws.global.set("a",1,o)`, `const o=[];ws.global.del("a",o)`,
		`const o={maxRetries:0};ws.global.update("a",()=>1,o)`, `const o={maxRetries:65};ws.global.update("a",()=>1,o)`, `const o={maxRetries:1.5};ws.global.update("a",()=>1,o)`,
		`const o={[Symbol()]:1};ws.global.update("a",()=>1,o)`, `const args=["a"];ws.local.set(...args)`, `const args=["a",1];ws.local.get(...args)`,
	} {
		t.Run(code, func(t *testing.T) {
			m := newMemoryState()
			r := stateRun(code, m, Limits{}, nil)
			if r.Err == nil || r.StaticRefused || m.writes != 0 {
				t.Fatal(r.Formatted)
			}
		})
	}
	if validateStateKey(string([]byte{0xff})) == nil {
		t.Fatal("invalid UTF-8 accepted")
	}
	r := stateRun(`const args=["a",1];ws.local.set(...args);ws.global.set("g",1,{expectedRev:undefined});return ws.local.get("a");`, newMemoryState(), Limits{}, nil)
	stateOK(t, r)
	if r.Value != float64(1) {
		t.Fatal(r)
	}
}
func TestStateBudgetsAndCleanup(t *testing.T) {
	m := newMemoryState()
	r := stateRun(`for(let i=0;i<5;i++)ws.local.set("k"+i,i);ws.tick();`, m, Limits{MaxMainCalls: 1, MaxStateOps: 5}, func(context.Context, CallRequest) CallResult { return CallResult{} })
	stateOK(t, r)
	if len(r.Trace) != 6 {
		t.Fatal(r.Trace)
	}
	for _, trigger := range []string{`for(let i=0;i<3;i++)ws.local.set("main"+i,i);`, `for(let i=0;i<2;i++)ws.tick();`} {
		t.Run(trigger, func(t *testing.T) {
			m := newMemoryState()
			r := stateRun(`try{`+trigger+`}finally{for(let i=0;i<3;i++)ws.local.set("cleanup"+i,i)}`, m, Limits{MaxMainCalls: 1, MaxStateOps: 2, MaxCleanupStateOps: 2}, func(context.Context, CallRequest) CallResult { return CallResult{} })
			if r.Err == nil || r.SecondaryFinallyErr == nil {
				t.Fatal(r.Formatted)
			}
			keys, _ := m.Keys(context.Background(), "local", "cleanup")
			if len(keys) != 2 {
				t.Fatal(keys, r.Formatted)
			}
			count := 0
			for _, e := range r.Trace {
				if e.Finally && e.OK {
					count++
				}
			}
			if count != 2 {
				t.Fatal(r.Trace)
			}
		})
	}
	m = newMemoryState()
	r = stateRun(`try{ws.local.set("outer",{get x(){ws.local.set("inner",1);return 2}})}finally{ws.local.set("cleanup",1)}`, m, Limits{MaxStateOps: 1, MaxCleanupStateOps: 1}, nil)
	if r.Err == nil || m.rows["local/outer"].rev != 0 || m.rows["local/inner"].rev == 0 || m.rows["local/cleanup"].rev == 0 {
		t.Fatal(r.Formatted, m.rows)
	}
	m = newMemoryState()
	r = stateRun(`try{ws.local.get("a");ws.local.get("a")}finally{ws.local.set("outer",{get x(){ws.local.set("inner",1);return 2}})}`, m, Limits{MaxStateOps: 1, MaxCleanupStateOps: 1}, nil)
	if r.Err == nil || m.rows["local/outer"].rev != 0 || m.rows["local/inner"].rev == 0 {
		t.Fatal(r.Formatted, m.rows)
	}
}
func TestStateWallCancellationAndRetryBoundaries(t *testing.T) {
	for _, mode := range []string{"soft", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			clock := &virtualClock{}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			m := newMemoryState()
			calls := 0
			m.getHook = func(context.Context) {
				calls++
				if calls == 1 {
					if mode == "soft" {
						clock.add(111 * time.Second)
					} else {
						cancel()
					}
				}
			}
			r := Run(ctx, RunOptions{Code: `try{ws.global.update("k",()=>1)}finally{ws.local.set("cleanup",1)}`, StateBridge: m, Limits: Limits{Now: clock.now}})
			if r.Err == nil || m.rows["global/k"].rev != 0 || m.rows["local/cleanup"].rev == 0 || !r.Trace[len(r.Trace)-1].Finally {
				t.Fatal(r.Formatted, m.rows)
			}
		})
	}
	clock := &virtualClock{}
	m := newMemoryState()
	r := stateRun(`try{ws.tick()}finally{ws.tick();ws.local.set("late",1)}`, m, Limits{Now: clock.now, MaxMainCalls: 1, CleanupGrace: time.Second}, func(context.Context, CallRequest) CallResult { clock.add(111 * time.Second); return CallResult{} })
	if r.Err == nil || m.writes != 0 {
		t.Fatal(r.Formatted)
	}
}
func TestStateTraceOmitsValues(t *testing.T) {
	const secret = "SECRET_VALUE_SHOULD_NOT_LEAK"
	m := newMemoryState()
	clock := &virtualClock{}
	m.getHook = func(context.Context) { clock.add(time.Millisecond) }
	r := stateRun(`ws.local.set("safe","`+secret+`");
ws.local.get("safe");
ws.global.set("shared","`+secret+`");
ws.global.getWithRev("shared");
ws.global.update("shared",()=>"`+secret+`");
ws.global.keys("sh");
ws.global.del("shared");
ws.local.keys();
ws.local.del("safe");
ws.local.clear();`, m, Limits{Now: clock.now}, nil)
	stateOK(t, r)
	want := []string{"local.set", "local.get", "global.set", "global.getWithRev", "global.update", "global.keys", "global.del", "local.keys", "local.del", "local.clear"}
	if len(r.Trace) != len(want) {
		t.Fatal(r.Trace)
	}
	for i, e := range r.Trace {
		if e.Tool != want[i] || e.Step != i+1 || e.Line != i+1 || !e.OK || e.DurationMS < 0 || e.Summary == "" || strings.Contains(e.Summary, secret) || !strings.Contains(r.Formatted, e.Tool+" ok (") {
			t.Fatal(e, r.Formatted)
		}
	}
	if r.Trace[1].DurationMS != 1 || strings.Contains(r.Formatted, secret) || !strings.Contains(r.Formatted, `key="safe"`) || !strings.Contains(r.Trace[4].Summary, "attempts=1") {
		t.Fatal(r.Formatted)
	}
	m.storageErr = errors.New(secret)
	r = stateRun(`ws.global.set("safe","secret")`, m, Limits{}, nil)
	if r.Err == nil || strings.Contains(r.Formatted, secret) || strings.Contains(r.Err.Error(), secret) || r.Trace[0].OK {
		t.Fatal(r.Formatted)
	}
}
func TestStateConcurrentUpdateLosesNoIncrements(t *testing.T) {
	m := newMemoryState()
	const workers = 8
	const increments = 20
	results := make(chan Result, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- stateRun(fmt.Sprintf(`for(let i=0;i<%d;i++)ws.global.update("counter",cur=>(cur??0)+1,{maxRetries:64});`, increments), m, Limits{}, nil)
		}()
	}
	wg.Wait()
	close(results)
	for r := range results {
		stateOK(t, r)
	}
	data, _, found, err := m.Get(context.Background(), "global", "counter")
	if err != nil || !found || data != fmt.Sprint(workers*increments) {
		t.Fatal(data, found, err)
	}
}

func TestStateTemplateKeysAndOptionsGetters(t *testing.T) {
	m := newMemoryState()
	code := "const i=1;ws.local.set(`key" + "$" + "{i}`,1);return ws.local.keys(`key" + "$" + "{i}`)[0];"
	r := stateRun(code, m, Limits{}, nil)
	stateOK(t, r)
	if r.Value != "key1" {
		t.Fatal(r)
	}
	r = stateRun(`let calls=0;ws.global.set("a",1,{get expectedRev(){calls++;return 0}});return calls;`, m, Limits{}, nil)
	stateOK(t, r)
	if r.Value != float64(1) {
		t.Fatal(r)
	}
	r = runBounded(t, RunOptions{Code: `ws.global.update("a",()=>1,{get maxRetries(){while(true){}}});`, StateBridge: newMemoryState(), Limits: Limits{CPUSliceLimit: 20 * time.Millisecond}})
	if r.Err == nil || !strings.Contains(r.Err.Error(), "CPU slice") {
		t.Fatal(r.Formatted)
	}
}

func TestStateNamespacesFrozenAndWSValueRejected(t *testing.T) {
	vm := goja.New()
	s := newRunState(context.Background(), vm, DefaultLimits())
	defer s.close()
	b := &hostBridge{vm: vm, state: s, stateBridge: newMemoryState()}
	if err := b.bind([]string{"tick"}); err != nil {
		t.Fatal(err)
	}
	val, err := vm.RunString(`Object.isFrozen(ws)&&Object.isFrozen(ws.local)&&Object.isFrozen(ws.global)`)
	if err != nil || !val.ToBoolean() {
		t.Fatal(val, err)
	}
	_, err = b.encodeStateJSON(b.wsObject)
	if err == nil || !strings.Contains(err.Error(), "host objects") {
		t.Fatal(err)
	}
}

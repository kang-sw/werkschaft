package wsdo

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/dop251/goja"
)

func TestRuntimeHardenRunAllocation(t *testing.T) {
	cases := []string{
		`Array(100000000)`, `new Array(100000000)`, `Array.from({length:100000000})`,
		`Array.from({[Symbol.iterator](){return {next(){return {value:1,done:false}}}}})`,
		`Array.of(1,2,3,4,5,6,7,8,9)`,
		`Array(8).concat([1])`, `Array.prototype.fill.call({length:1e8},0)`,
		`Array.prototype.join.call({length:1e8},'')`,
		`'a'.repeat(1e9)`, `'a'.padStart(1e8,'x')`, `'a'.padEnd(1e8,'x')`,
		`['123456789','123456789'].join('')`,
		`'界'.repeat(6)`, `'a'.padStart(8,'界')`, `'a'.padEnd(8,'界')`,
		`[].concat({length:1e8,[Symbol.isConcatSpreadable]:true})`,
	}
	for i, expr := range cases {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			r := Run(context.Background(), RunOptions{Code: `try { ` + expr + `; return 'missed'; } catch(e) { return e instanceof RangeError; }`, Limits: Limits{MaxArrayLen: 8, MaxStringBytes: 16}})
			if r.Err != nil || r.Value != true {
				t.Fatalf("%s: err=%v value=%v", expr, r.Err, r.Value)
			}
		})
	}
}

func TestRuntimeHardenSafeSemantics(t *testing.T) {
	cases := map[string]string{
		`return Array.isArray(Array(2)) && Array(2) instanceof Array;`: `true`,
		`return Array.of(1,2,3);`:                                      `[1,2,3]`,
		`return Array.from({0:3,1:4,length:2},(v,i)=>v+i);`:            `[3,5]`,
		`return Array.from(new Set([1,2]));`:                           `[1,2]`,
		`return Array.from('🙂a');`:                                     `["🙂","a"]`,
		`return Array(3).fill(1,-2);`:                                  `[null,1,1]`,
		`return [1,,3].concat([4]);`:                                   `[1,null,3,4]`,
		`return [1,null,undefined,2].join('-');`:                       `"1---2"`,
		`return 'ab'.repeat(2.9);`:                                     `"abab"`,
		`return 'a'.padStart(4,'bc');`:                                 `"bcba"`,
		`return 'a'.padEnd(4,'bc');`:                                   `"abcb"`,
		`return '界'.repeat(5);`:                                        `"界界界界界"`,
		`return 'a'.padEnd(1e8,'');`:                                   `"a"`,
	}
	for code, want := range cases {
		t.Run(code, func(t *testing.T) {
			r := Run(context.Background(), RunOptions{Code: code, Limits: Limits{MaxArrayLen: 8, MaxStringBytes: 16}})
			if r.Err != nil || r.Formatted != want {
				t.Fatalf("err=%v got=%s", r.Err, r.Formatted)
			}
		})
	}
}

func hardenTestVM(t *testing.T) *goja.Runtime {
	t.Helper()
	vm := goja.New()
	if err := harden(vm, Limits{MaxArrayLen: 8, MaxStringBytes: 16}); err != nil {
		t.Fatal(err)
	}
	return vm
}

func TestRuntimeHardenDynamicConstructors(t *testing.T) {
	for _, expr := range []string{
		`(function(){})[key]('return 1')`, `(async function(){})[key]('return 1')`,
		`Object.getPrototypeOf(function(){})[key]('return 1')`,
		`Object.getPrototypeOf(async function(){})[key]('return 1')`,
		`Array[key]('return 1')`, `[].fill[key]('return 1')`,
	} {
		t.Run(expr, func(t *testing.T) {
			vm := hardenTestVM(t)
			v, err := vm.RunString(`'use strict'; const key='con'+'structor';try{` + expr + `;false}catch(e){e instanceof TypeError}`)
			if err != nil || !v.ToBoolean() {
				t.Fatalf("got %v %v", v, err)
			}
		})
	}
	vm := hardenTestVM(t)
	v, err := vm.RunString(`const key='con'+'structor';try{[][key](1e8);false}catch(e){e instanceof RangeError}`)
	if err != nil || !v.ToBoolean() {
		t.Fatalf("array constructor bypass: %v %v", v, err)
	}
	for _, source := range []string{`(function*(){})`, `(async function*(){})`} {
		// Goja has not implemented generators yet. If that changes, run the
		// constructor escape test against the newly supported intrinsic.
		probe := goja.New()
		if _, err := probe.RunString(source); err != nil {
			continue
		}
		vm := hardenTestVM(t)
		v, err := vm.RunString(`try{(` + source + `)[['con','structor'].join('')]('return 1');false}catch(e){e instanceof TypeError}`)
		if err != nil || !v.ToBoolean() {
			t.Fatalf("generator bypass: %v %v", v, err)
		}
	}
}

func TestRuntimeHardenFrozenObjects(t *testing.T) {
	for _, target := range []string{
		`Object.prototype`, `Array.prototype`, `String.prototype`, `Number.prototype`, `Boolean.prototype`,
		`Object.getPrototypeOf(function(){})`, `Object.getPrototypeOf(async function(){})`,
		`Promise.prototype`, `RegExp.prototype`, `Date.prototype`, `Map.prototype`, `Set.prototype`,
		`Error.prototype`, `TypeError.prototype`, `RangeError.prototype`, `SyntaxError.prototype`, `Math`, `JSON`,
	} {
		t.Run(target, func(t *testing.T) {
			vm := hardenTestVM(t)
			v, err := vm.RunString(`'use strict';const o=` + target + `;let caught=false;try{o['mut'+'ate']=1}catch(e){caught=e instanceof TypeError}Object.isFrozen(o)&&caught`)
			if err != nil || !v.ToBoolean() {
				t.Fatalf("not frozen %s: %v %v", target, v, err)
			}
		})
	}
	for _, key := range []string{"eval", "Function", "Proxy", "Reflect", "globalThis", "window", "self", "global", "process", "require", "module", "exports"} {
		vm := hardenTestVM(t)
		v, err := vm.RunString(`typeof ` + key + ` === 'undefined'`)
		if err != nil || !v.ToBoolean() {
			t.Fatalf("global %s exposed: %v %v", key, v, err)
		}
	}
	vm := hardenTestVM(t)
	v, err := vm.RunString(`'use strict';const p=Object.getPrototypeOf(function(){}),k='con'+'structor',d=Object.getOwnPropertyDescriptor(p,k);let caught=false;try{p[k]=()=>1}catch(e){caught=e instanceof TypeError}caught&&!d.writable&&!d.configurable`)
	if err != nil || !v.ToBoolean() {
		t.Fatalf("constructor descriptor: %v %v", v, err)
	}
}

func TestRuntimeHardenIteratorCloseAndCoercion(t *testing.T) {
	vm := hardenTestVM(t)
	v, err := vm.RunString(`let closed=false;try{Array.from({[Symbol.iterator](){return {next(){return {value:1,done:false}},return(){closed=true;return {done:true}}}}})}catch(e){}closed`)
	if err != nil || !v.ToBoolean() {
		t.Fatalf("iterator not closed: %v %v", v, err)
	}
	v, err = vm.RunString(`let count=0;const x={toString(){count++;return 'a'}};[x,x].join('')==='aa'&&count===2`)
	if err != nil || !v.ToBoolean() {
		t.Fatalf("join coercion: %v %v", v, err)
	}
}

func TestRuntimeHardenHostDynamicMutation(t *testing.T) {
	code := `const key='sta'+'tus';try{ws.git[key]=()=>1;return false}catch(e){return e instanceof TypeError}`
	r := Run(context.Background(), RunOptions{Code: code, ToolPaths: []string{"git.status"}})
	if !r.StaticRefused {
		t.Fatal("computed host mutation must be refused statically")
	}
	vm := hardenTestVM(t)
	bridge := hostBridge{vm: vm}
	if err := bridge.bind([]string{"git.status"}); err != nil {
		t.Fatal(err)
	}
	v, err := vm.RunString(`'use strict';const key='sta'+'tus';try{ws.git[key]=()=>1;false}catch(e){e instanceof TypeError}`)
	if err != nil || !v.ToBoolean() {
		t.Fatalf("dynamic host mutation: %v %v", v, err)
	}
}

func TestRuntimeHardenJoinLargeAndOrder(t *testing.T) {
	t.Run("large-2000-lines", func(t *testing.T) {
		lines := make([]string, 2000)
		for i := range lines {
			if i%10 == 0 {
				lines[i] = fmt.Sprintf("line-%04d: status ok 界 🙂 padding-text-for-realistic-160kb-output-check", i)
			} else {
				lines[i] = fmt.Sprintf("line-%04d: status ok ASCII padding-text-for-realistic-160kb-output-check", i)
			}
		}
		want := strings.Join(lines, "\n")
		if len(want) < 120*1024 || len(want) > 200*1024 {
			t.Fatalf("unexpected test fixture size: %d", len(want))
		}
		r := Run(context.Background(), RunOptions{
			Blobs: map[string]string{"want": want},
			Code: `const want = ws.blob('want');
const parts = [];
for (let i = 0; i < 2000; i++) {
	const id = String(i).padStart(4, '0');
	parts.push(i % 10 === 0
		? 'line-' + id + ': status ok 界 🙂 padding-text-for-realistic-160kb-output-check'
		: 'line-' + id + ': status ok ASCII padding-text-for-realistic-160kb-output-check');
}
const joined = parts.join('\n');
return { match: joined === want, len: joined.length };`,
		})
		if r.Err != nil {
			t.Fatalf("large join failed: %v\n%s", r.Err, r.Formatted)
		}
		m, ok := r.Value.(map[string]any)
		if !ok || m["match"] != true {
			t.Fatalf("unexpected join result: %#v", r.Value)
		}
	})

	t.Run("exceeds-max-string-bytes", func(t *testing.T) {
		r := Run(context.Background(), RunOptions{
			Limits: Limits{MaxArrayLen: 5000, MaxStringBytes: 4096},
			Code: `const parts = [];
for (let i = 0; i < 2000; i++) parts.push('abc');
try {
	parts.join('\n');
	return 'missed';
} catch (e) {
	return e instanceof RangeError;
}`,
		})
		if r.Err != nil || r.Value != true {
			t.Fatalf("expected RangeError, err=%v val=%v", r.Err, r.Value)
		}
	})

	t.Run("single-coercion-order-and-sparse", func(t *testing.T) {
		r := Run(context.Background(), RunOptions{
			Limits: Limits{MaxArrayLen: 16, MaxStringBytes: 64},
			Code: `const order = [];
const sep = { toString() { order.push('sep'); return '|'; } };
const mk = (tag, out) => ({ toString() { order.push(tag); return out; } });
const arr = [mk('a', '1'), null, undefined, , mk('b', '2')];
const joined = arr.join(sep);
const defJoined = [mk('c', 'x'), mk('d', 'y')].join();
let threw = false;
try {
	[mk('e', 'x'.repeat(40) + 'y'.repeat(30)), mk('f', 'should-not-run')].join('');
} catch (e) {
	threw = e instanceof RangeError;
}
return { joined, defJoined, order, threw };`,
		})
		if r.Err != nil {
			t.Fatalf("unexpected error: %v", r.Err)
		}
		m := r.Value.(map[string]any)
		if m["joined"] != "1||||2" || m["defJoined"] != "x,y" || m["threw"] != true {
			t.Fatalf("unexpected result: %#v", m)
		}
		order := m["order"].([]any)
		wantOrder := []any{"sep", "a", "b", "c", "d", "e"}
		if fmt.Sprint(order) != fmt.Sprint(wantOrder) {
			t.Fatalf("coercion order = %v, want %v", order, wantOrder)
		}
	})

	t.Run("surrogates-and-hidden-helpers", func(t *testing.T) {
		vm := hardenTestVM(t)
		v, err := vm.RunString(`'use strict';
const okEmoji = ['🙂','🙂','🙂','🙂'].join('') === '🙂🙂🙂🙂';
let overEmoji = false;
try { ['🙂','🙂','🙂','🙂','a'].join(''); } catch (e) { overEmoji = e instanceof RangeError; }
const loneJoined = ['\ud800','x'].join('');
const okLone = loneJoined.length === 2 && loneJoined.charCodeAt(0) === 0xd800 && loneJoined.charCodeAt(1) === 0x78;
const loneSep = ['a','b'].join('\ud800');
const okLoneSep = loneSep.length === 3 && loneSep.charCodeAt(1) === 0xd800;
const splitPair = ['\ud83d','\ude00'].join('');
const okSplitPair = splitPair === '\u{1F600}';
let overSplitPair = false;
try { ['\ud83d','\ude00','12345678901'].join(''); } catch (e) { overSplitPair = e instanceof RangeError; }
let overLone = false;
try { ['\ud800','\ud800','\ud800','\ud800','\ud800','ab'].join(''); } catch (e) { overLone = e instanceof RangeError; }
const hidden = typeof utf8Bytes === 'undefined' && typeof origJoin === 'undefined'
	&& !Object.getOwnPropertyNames(this).includes('utf8Bytes')
	&& !Object.getOwnPropertyNames(this).includes('origJoin');
okEmoji && overEmoji && okLone && okLoneSep && okSplitPair && overSplitPair && overLone && hidden`)
		if err != nil || !v.ToBoolean() {
			t.Fatalf("surrogate/helper check failed: val=%v err=%v", v, err)
		}
	})
}

package wsdo

import (
	"context"
	"runtime"
	"testing"

	"github.com/dop251/goja"
)

// splitOutcome runs expr and describes its result or thrown error.
func splitOutcome(t *testing.T, vm *goja.Runtime, expr string) string {
	t.Helper()
	v, err := vm.RunString(`(function(){'use strict';try{
const r=(function(){` + expr + `})();
if(!Array.isArray(r))return 'value:'+typeof r+':'+JSON.stringify(r);
return JSON.stringify([r instanceof Array, r.length, r.map(x=>typeof x), r]);
}catch(e){return 'throw:'+(e instanceof TypeError)+':'+e.name+':'+e.message;}})()`)
	if err != nil {
		t.Fatalf("%s: %v", expr, err)
	}
	return v.String()
}

func TestNativeSplitMatchesBuiltin(t *testing.T) {
	cases := []string{
		// ASCII separator positions and shapes.
		`return 'abc'.split(',');`,
		`return ',a,b'.split(',');`,
		`return 'a,b,'.split(',');`,
		`return ','.split(',');`,
		`return 'a,,b,,,c'.split(',');`,
		`return '--a----b--'.split('--');`,
		`return 'abc'.split('abc');`,
		`return 'ababa'.split('abc');`,
		`return 'aaab'.split('aab');`,
		`return 'ababc'.split('abc');`,
		`return 'aaaa'.split('aa');`,
		`return 'aaaaa'.split('aa');`,
		`return 'ababa'.split('aba');`,
		`return 'abababab'.split('abab');`,
		`return 'aabaabaaab'.split('aabaaa');`,
		`return 'ab'.split('abc');`,
		`return 'x0123456789abcdefghijy0123456789abcdefghij'.split('0123456789abcdefghij');`,
		`return ''.split(',');`,
		`return ''.split('ab');`,
		// Non-ASCII.
		`return '한글 문자열'.split(',');`,
		`return ',한글,漢字'.split(',');`,
		`return '한글,漢字,'.split(',');`,
		`return '한글'.split('한글');`,
		`return '가,,나,,,다'.split(',');`,
		`return '가나다가나다'.split('나');`,
		`return '🙂a🙂🙂b🙂'.split('🙂');`,
		`return 'x🙂🚀y🙂🚀'.split('🙂🚀');`,
		`return '가나가나가'.split('가나다');`,
		`return '가가가나'.split('가가나');`,
		`return '가가가가'.split('가가');`,
		`return '가나가나가'.split('가나가');`,
		`return '한'.split('한글');`,
		`return '한글 ascii\n한글\nascii\n'.split('\n');`,
		`return '한글 ascii'.split('');`,
		// Empty and undefined separators.
		`return 'abc'.split('');`,
		`return ''.split('');`,
		`return 'abc'.split('',2);`,
		`return '가나다'.split('',0);`,
		`return 'a,b'.split();`,
		`return 'a,b'.split(undefined);`,
		`return 'a,b'.split(undefined,0);`,
		`return 'a,b'.split(undefined,5);`,
		`return '가,나'.split(undefined,'1');`,
		// Fallback limit values.
		`return 'a,b,c'.split(',','1');`,
		`return '가,나,다'.split(',','0');`,
		`let n=0;const r='a,b,c'.split(',',{valueOf(){n++;return 2}});r.push(String(n));return r;`,
		`return 'a,b,c'.split(',',true);`,
		`return 'a,b,c'.split(',',false);`,
		`return 'a,b,c'.split(',',null);`,
		`return 'a,b,c'.split(',',Symbol());`,
		// Non-string separators.
		`return 'a1b2c'.split(/\d/);`,
		`return 'a1b2c'.split(/\d/g);`,
		`return '가1나2다'.split(/(\d)/);`,
		`return 'ab'.split(/(x)?b/);`,
		`return 'a1b1c'.split(/1/,2);`,
		`return 'a1b1c'.split(1);`,
		`return 'anullb'.split(null);`,
		`return 'a[object Object]b'.split({});`,
		`return 'a,b'.split(new String(','));`,
		`const o={[Symbol.split](s,l){return [String(this===o),typeof s,s,typeof l,String(l)]}};return '가,b'.split(o,'2');`,
		`const o={[Symbol.split](s,l){return [String(this===o),typeof s,typeof l,String(l)]}};return 'a,b'.split(o);`,
		`const rcv=new String('a,b');const o={[Symbol.split](s,l){return [String(s===rcv),String(l)]}};return String.prototype.split.call(rcv,o,3);`,
		// Non-string receivers.
		`return new String('a,b').split(',');`,
		`return new String('가,나').split(',',1);`,
		`return String.prototype.split.call(12321,'2');`,
		`return String.prototype.split.call(['가','나'],',');`,
		`return String.prototype.split.call(null,',');`,
		`return String.prototype.split.call(undefined,',');`,
		`return String.prototype.split.apply(null,[]);`,
	}
	for _, limit := range []string{
		"0", "-0", "1", "2", "4", "5", "-1", "-2", "-1.9", "-0.5", "-4294967296", "-4294967297",
		"0.5", "1.9", "2.9", "4294967295", "4294967296", "4294967297", "NaN", "Infinity", "-Infinity", "undefined",
	} {
		cases = append(cases,
			`return 'a,b,,c'.split(',',`+limit+`);`,
			`return '가::나::::다'.split('::',`+limit+`);`,
			`return ''.split(',',`+limit+`);`,
			`return '한글'.split(',',`+limit+`);`,
		)
	}
	for _, expr := range cases {
		t.Run(expr, func(t *testing.T) {
			want := splitOutcome(t, goja.New(), expr)
			if got := splitOutcome(t, hardenTestVM(t), expr); got != want {
				t.Fatalf("got %s\nwant %s", got, want)
			}
		})
	}
}

// Lone surrogates follow ECMAScript, not goja's built-in U+FFFD replacement.
func TestNativeSplitLoneSurrogates(t *testing.T) {
	for expr, want := range map[string]string{
		`'a\ud800b,c'.split(',')`:                       `[[97,55296,98],[99]]`,
		`'\ud83d\ude00x'.split('\ud83d')`:               `[[],[56832,120]]`,
		`'\ud800a\udc00'.split('\ud800')`:               `[[],[97,56320]]`,
		`'\ud83d\ude00x'.split('\ude00')`:               `[[55357],[120]]`,
		`'a\ud800\udc00b\ud800c'.split('\ud800\udc00')`: `[[97],[98,55296,99]]`,
		`'\ud800,\udc00,z'.split(',')`:                  `[[55296],[56320],[122]]`,
		`'\ud800,\udc00,z'.split(',',2)`:                `[[55296],[56320]]`,
		`'\ud800,\udc00,z'.split(',',1e20)`:             `[[55296],[56320],[122]]`,
		`'\ud800,\udc00,z'.split(',',Math.pow(2,84))`:   `[]`,
		`'\ud800'.split(',')`:                           `[[55296]]`,
		`'\ud800'.split('\udc00\ud800')`:                `[[55296]]`,
		`'x\udc00\ud800y\udc00'.split('\udc00\ud800')`:  `[[120],[121,56320]]`,
	} {
		t.Run(expr, func(t *testing.T) {
			v, err := hardenTestVM(t).RunString(`JSON.stringify(` + expr + `.map(p=>{const c=[];for(let i=0;i<p.length;i++)c.push(p.charCodeAt(i));return c;}))`)
			if err != nil || v.String() != want {
				t.Fatalf("got %v (err %v), want %s", v, err, want)
			}
		})
	}
}

func TestNativeSplitHardening(t *testing.T) {
	for name, expr := range map[string]string{
		"descriptor":  `const d=Object.getOwnPropertyDescriptor(String.prototype,'split');d.writable===false&&d.configurable===false&&d.enumerable===false`,
		"name-length": `String.prototype.split.name==='split'&&String.prototype.split.length===2`,
		"overwrite":   `let c=false;try{String.prototype['spl'+'it']=()=>1}catch(e){c=e instanceof TypeError}c&&'a,b'.split(',').length===2`,
		"delete":      `let c=false;try{delete String.prototype['spl'+'it']}catch(e){c=e instanceof TypeError}c&&typeof String.prototype.split==='function'`,
		"redefine":    `let c=false;try{Object.defineProperty(String.prototype,'split',{value:()=>1})}catch(e){c=e instanceof TypeError}c`,
		"hidden":      `typeof nativeSplit==='undefined'&&typeof origSplit==='undefined'&&!Object.getOwnPropertyNames(this).includes('nativeSplit')&&!Object.getOwnPropertyNames(this).includes('origSplit')`,
		"constructor": `const k='con'+'structor';let c=false;try{String.prototype.split[k]('return 1')}catch(e){c=e instanceof TypeError}c`,
		"new":         `let c=false;try{new String.prototype.split()}catch(e){c=e instanceof TypeError}c`,
	} {
		t.Run(name, func(t *testing.T) {
			v, err := hardenTestVM(t).RunString(`'use strict';` + expr)
			if err != nil || !v.ToBoolean() {
				t.Fatalf("got %v %v", v, err)
			}
		})
	}
}

// splitFixtureScript builds s, a non-ASCII string of over 2Mi UTF-16 code units
// (4 MiB), by doubling a chunk of one ASCII and one Korean line with +=. It
// avoids repeat so that hardened and unhardened VMs build the same string.
const splitFixtureScript = `let ascii='ascii line ', korean='한글 줄 ';
for(let i=0;i<8;i++){ascii+='abcdefghij';korean+='가나다라마바사아자차';}
let s=ascii+'\n'+korean+'\n', pairs=1;
while(s.length<2*1024*1024){s+=s;pairs*=2;}`

// splitAllocRatio returns the bytes allocated by s.split('\n') relative to the
// UTF-16 size of s.
func splitAllocRatio(t *testing.T, vm *goja.Runtime) float64 {
	t.Helper()
	if _, err := vm.RunString(splitFixtureScript); err != nil {
		t.Fatal(err)
	}
	length, err := vm.RunString(`s.length`)
	if err != nil {
		t.Fatal(err)
	}
	program := goja.MustCompile("split.js", `var parts=s.split('\n');`, true)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	_, err = vm.RunProgram(program)
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatal(err)
	}
	size := 2 * length.ToInteger()
	allocated := after.TotalAlloc - before.TotalAlloc
	t.Logf("UTF-16 size %d bytes, split allocated %d bytes (%.2fx)", size, allocated, float64(allocated)/float64(size))
	return float64(allocated) / float64(size)
}

func TestNativeSplitAllocation(t *testing.T) {
	t.Run("native", func(t *testing.T) {
		// Default limits: the fixture needs more than hardenTestVM allows.
		vm := goja.New()
		if err := harden(vm, Limits{}); err != nil {
			t.Fatal(err)
		}
		if ratio := splitAllocRatio(t, vm); ratio >= 6 {
			t.Fatalf("split allocated %.2fx the UTF-16 size, want below 6x", ratio)
		}
		v, err := vm.RunString(`parts.length===2*pairs+1&&parts[0]===ascii&&parts[1]===korean&&parts[parts.length-3]===ascii&&parts[parts.length-2]===korean&&parts[parts.length-1]===''`)
		if err != nil || !v.ToBoolean() {
			t.Fatalf("unexpected pieces: %v %v", v, err)
		}
	})
	// Logged for comparison only.
	t.Run("builtin", func(t *testing.T) { splitAllocRatio(t, goja.New()) })
}

func TestNativeSplitThroughRun(t *testing.T) {
	r := Run(context.Background(), RunOptions{Code: splitFixtureScript + `
const parts=s.split('\n');
return parts.length===2*pairs+1&&parts[0]===ascii&&parts[1]===korean&&parts[parts.length-1]==='';`})
	if r.Err != nil || r.Value != true {
		t.Fatalf("err=%v value=%v\n%s", r.Err, r.Value, r.Formatted)
	}
}

package wsdo

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/dop251/goja"
)

func statePathBridge(t *testing.T) *hostBridge {
	t.Helper()
	vm := goja.New()
	s := newRunState(context.Background(), vm, DefaultLimits())
	t.Cleanup(s.close)
	b := &hostBridge{vm: vm, state: s}
	if err := b.bindState(vm.NewObject(), map[string]*goja.Object{}); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestStatePathEscaping(t *testing.T) {
	for _, tc := range []struct{ key, path string }{
		{"", `[""]`},
		{"a.b", `["a.b"]`},
		{"0", `["0"]`},
		{"a[1]", `["a[1]"]`},
		{"a\"\\\n\t\x00", `["a\"\\\n\t\u0000"]`},
		{"<&>\u2028\u2029", `["\u003c\u0026\u003e\u2028\u2029"]`},
		{"한글9", "한글9"},
		{"_$x9", "_$x9"},
		{"😀", `["😀"]`},
	} {
		t.Run(fmt.Sprintf("%q", tc.key), func(t *testing.T) {
			b := statePathBridge(t)
			obj := b.vm.NewObject()
			if err := obj.Set(tc.key, goja.Undefined()); err != nil {
				t.Fatal(err)
			}
			if err := b.vm.Set("value", obj); err != nil {
				t.Fatal(err)
			}
			value, err := b.vm.RunString(`({root:[0,value]})`)
			if err != nil {
				t.Fatal(err)
			}
			sep := "."
			if strings.HasPrefix(tc.path, "[") {
				sep = ""
			}
			want := "state value must not be undefined at root[1]" + sep + tc.path
			if _, err := b.encodeStateJSON(value); err == nil || err.Error() != want {
				t.Fatalf("want %q, got %v", want, err)
			}
		})
	}
}

func TestStatePathDepthAndIndices(t *testing.T) {
	for _, depth := range []int{StateMaxDepth, StateMaxDepth + 1} {
		t.Run(fmt.Sprint(depth), func(t *testing.T) {
			b := statePathBridge(t)
			value, err := b.vm.RunString(fmt.Sprintf(`(()=>{let v=undefined;for(let i=0;i<%d;i++)v=i%%2?[0,v]:{x:v};return v})()`, depth))
			if err != nil {
				t.Fatal(err)
			}
			path := ""
			for i := depth - 1; i >= 0; i-- {
				if i%2 == 1 {
					path += "[1]"
				} else {
					if path != "" {
						path += "."
					}
					path += "x"
				}
			}
			want := "state value must not be undefined at " + path
			if depth > StateMaxDepth {
				want = "state JSON exceeds maximum depth"
			}
			if _, err := b.encodeStateJSON(value); err == nil || err.Error() != want {
				t.Fatalf("want %q, got %v", want, err)
			}
		})
	}
	t.Run("multi-digit-index-after-valid-sibling", func(t *testing.T) {
		b := statePathBridge(t)
		value, err := b.vm.RunString(`({first:{old:[1]},next:Array(124).fill(0).concat([{leaf:undefined}])})`)
		if err != nil {
			t.Fatal(err)
		}
		want := "state value must not be undefined at next[124].leaf"
		if _, err := b.encodeStateJSON(value); err == nil || err.Error() != want {
			t.Fatalf("want %q, got %v", want, err)
		}
	})
}

func TestStatePathAllocationLinearBound(t *testing.T) {
	// Keep serial: MemStats counts process allocations. Each case owns its VM;
	// fixture construction and output validation are outside the measured region.
	for _, size := range []struct{ key, zeros int }{{50000, 30000}, {100000, 60000}} {
		t.Run(fmt.Sprintf("key%d-zeros%d", size.key, size.zeros), func(t *testing.T) {
			b := statePathBridge(t)
			value, err := b.vm.RunString(fmt.Sprintf(`({["a".repeat(%d)]:Array(%d).fill(0)})`, size.key, size.zeros))
			if err != nil {
				t.Fatal(err)
			}
			want := `{"` + strings.Repeat("a", size.key) + `":[` + strings.Repeat("0,", size.zeros-1) + `0]}`
			// Warm engine caches without including setup in the regression budget.
			if got, err := b.encodeStateJSON(value); err != nil || got != want {
				t.Fatalf("warm encoding: err=%v, bytes=%d, want=%d", err, len(got), len(want))
			}
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			got, err := b.encodeStateJSON(value)
			runtime.ReadMemStats(&after)
			if err != nil || got != want {
				t.Fatalf("encoding: err=%v, bytes=%d, want=%d", err, len(got), len(want))
			}
			bytes := after.TotalAlloc - before.TotalAlloc
			// Linear in serialized input, with room for Goja and race builds.
			// Eagerly copying the long key per element costs ~6 GB in the large case.
			bound := uint64(128*len(want) + 1<<20)
			t.Logf("encoded=%d allocated=%d bytes allocations=%d linear-bound=%d", len(got), bytes, after.Mallocs-before.Mallocs, bound)
			if bytes > bound {
				t.Fatalf("allocated %d bytes exceeds linear bound %d", bytes, bound)
			}
		})
	}
}

package wsdo

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestBlobs(t *testing.T) {
	payload := "`" + "${x}" + "\\\r\n한\n"
	calls := 0
	opts := RunOptions{Code: "const a=ws.blob('K'); const b=ws.blob('K'); return await ws.echo({text:a+b});", Blobs: map[string]string{"K": payload}, ToolPaths: []string{"echo"}, Limits: Limits{MaxMainCalls: 1}, Invoke: func(_ context.Context, r CallRequest) CallResult { calls++; return CallResult{Value: r.Args["text"]} }}
	r := Run(context.Background(), opts)
	if r.Err != nil || r.Value != payload+payload || calls != 1 || len(r.Trace) != 1 {
		t.Fatalf("%+v calls=%d", r, calls)
	}
	opts.Code = "return ws.blob('K');"
	opts.Blobs = nil
	r = Run(context.Background(), opts)
	if !r.StaticRefused || !strings.Contains(r.Err.Error(), "blob not found: K") || calls != 1 {
		t.Fatalf("%+v", r)
	}
	for _, code := range []string{"const k='missing'; try { ws.blob(k); } catch(e) { return e.message; }", "try { ws.blob(3); } catch(e) { return e.message; }"} {
		r = Run(context.Background(), RunOptions{Code: code})
		if r.Err != nil || !strings.HasPrefix(fmt.Sprint(r.Value), "blob not found:") || len(r.Trace) != 0 {
			t.Fatalf("%+v", r)
		}
	}
	r = Run(context.Background(), RunOptions{Code: "ws.echo({}); return ws.blob('missing');", ToolPaths: []string{"echo"}, Invoke: opts.Invoke})
	if !r.StaticRefused || calls != 1 {
		t.Fatalf("%+v calls=%d", r, calls)
	}
}

func TestBlobBounds(t *testing.T) {
	d := DefaultLimits()
	count := map[string]string{}
	for i := 0; i < 65; i++ {
		count[fmt.Sprint(i)] = ""
	}
	total := map[string]string{}
	for i := 0; i < 4; i++ {
		total[fmt.Sprint(i)] = strings.Repeat("a", d.MaxBlobBytes)
	}
	for name, blobs := range map[string]map[string]string{
		"value": {"K": strings.Repeat("a", d.MaxBlobBytes+1)},
		"total": total, "count": count, "key": {strings.Repeat("한", 86): ""}, "empty": {"": ""},
	} {
		t.Run(name, func(t *testing.T) {
			calls := 0
			r := Run(context.Background(), RunOptions{Code: "ws.echo({});", ToolPaths: []string{"echo"}, Blobs: blobs, Invoke: func(context.Context, CallRequest) CallResult { calls++; return CallResult{} }})
			if !r.StaticRefused || r.Err == nil || calls != 0 {
				t.Fatalf("%+v calls=%d", r, calls)
			}
		})
	}
}

func TestBlobReadOnly(t *testing.T) {
	r := Run(context.Background(), RunOptions{Code: "try { ws.blob = () => 'changed'; } catch(e) {} return ws.blob('K');", Blobs: map[string]string{"K": "original"}})
	if !r.StaticRefused || r.Err == nil || !strings.Contains(r.Err.Error(), "ws cannot be shadowed") {
		t.Fatalf("%+v", r)
	}
}

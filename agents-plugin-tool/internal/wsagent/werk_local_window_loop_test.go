package wsagent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestWerkLocalWindowColdStartAndModelChange(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"ready before first response", "slow probe", "opaque proxy"} {
		t.Run(mode, func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			var probes atomic.Int32
			b, provider := localWindowBackend(t, "vllm", func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/prefix/v1/responses" {
					var req struct{ Model string }
					if json.NewDecoder(r.Body).Decode(&req) != nil {
						t.Error("invalid model request")
					}
					if req.Model != "m" && req.Model != "next" {
						t.Errorf("request model=%q", req.Model)
					}
					w.Header().Set("Content-Type", "text/event-stream")
					io.WriteString(w, "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"r\",\"output\":[{\"type\":\"message\",\"id\":\"msg\",\"role\":\"assistant\",\"content\":[{\"type\":\"output_text\",\"text\":\"answer\"}]}],\"usage\":{\"input_tokens\":200,\"output_tokens\":20}}}\n\n")
					return
				}
				if probes.Add(1) == 1 {
					close(entered)
					select {
					case <-release:
					case <-r.Context().Done():
						return
					}
				}
				if mode == "opaque proxy" {
					http.NotFound(w, r)
					return
				}
				if r.URL.Path == "/prefix/v1/models" {
					io.WriteString(w, `{"data":[{"id":"m","max_model_len":280},{"id":"next","max_model_len":8192}]}`)
				} else {
					http.NotFound(w, r)
				}
			})
			t.Cleanup(unblock)
			dir := t.TempDir()
			process, err := b.startLoop(context.Background(), StartSpec{
				Dir: dir, Root: dir, SessionID: "local-window", Provider: string(provider.ID), Model: "m",
				PermissionLevel: PermissionReadOnly, Ephemeral: true,
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = process.Close() })
			loop := process.(*werkLoop)
			// No Choices call or explicit window lookup: only startLoop can
			// have launched this probe. Its fixture gate stays blocked while
			// startLoop returns and (in slow/opaque cases) a whole turn runs.
			wstestutil.WaitSignal(t, "cold-start probe entered", entered)
			done := b.localWindows.completion(localKey(provider, "m"))
			if done == nil {
				t.Fatal("startLoop did not launch discovery")
			}
			turn := func(want int64) {
				t.Helper()
				if err := loop.Send("answer"); err != nil {
					t.Fatal(err)
				}
				event := nextWerkLoopEvent(t, loop, func(e Event) bool { return e.Live != nil && e.Live.Context != nil })
				if event.Live.Context.Window != want {
					t.Fatalf("usage window=%d, want %d", event.Live.Context.Window, want)
				}
				if want > 0 {
					if event.Live.Context.Percent == nil {
						t.Fatal("window has no usage ratio")
					}
					c := &conv{compactLoaded: true, compactAdvisory: wsconfig.Threshold{Percent: 70}, compactHard: wsconfig.Threshold{Percent: 80}}
					bands := c.usageCompaction(event.Live.Context.Window)
					if bands == nil || bands.Soft != want*70/100 || bands.Hard != int64(float64(want)*0.8+0.5) {
						t.Fatalf("compaction bands=%+v for window %d", bands, want)
					}
				}
				nextWerkLoopEvent(t, loop, func(e Event) bool { return e.TurnEnd })
			}
			if mode != "ready before first response" {
				turn(0)
			}
			unblock()
			wstestutil.WaitSignal(t, "cold probe complete", done)
			if mode == "opaque proxy" {
				before := probes.Load()
				turn(0)
				turn(0)
				if before != 4 || probes.Load() != before {
					t.Fatalf("opaque probe requests=%d -> %d", before, probes.Load())
				}
				return
			}
			turn(280)
			if err := loop.SetModel("next"); err != nil {
				t.Fatal(err)
			}
			turn(0) // The new model's first lookup launches its own probe.
			wstestutil.WaitSignal(t, "new model probe complete", b.localWindows.completion(localKey(provider, "next")))
			turn(8192)
			if probes.Load() != 2 {
				t.Fatalf("probe requests=%d, want two model-specific rounds", probes.Load())
			}
		})
	}
}

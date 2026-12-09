package werk

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func assertToolImagesReleased(t *testing.T, a *Agent) {
	t.Helper()
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.toolImages) != 0 || a.toolImageBytes != 0 || a.toolImageCount != 0 {
		t.Errorf("pending image budget retained: calls=%d bytes=%d images=%d", len(a.toolImages), a.toolImageBytes, a.toolImageCount)
	}
}

func TestToolImagesConcurrentRequestBudget(t *testing.T) {
	for _, tc := range []struct {
		name     string
		size     int
		admitted int
	}{
		{"entry-limit", 1 << 20, 4},
		{"byte-limit", 6 << 20, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const calls = 6
			data := base64.StdEncoding.EncodeToString(make([]byte, tc.size))
			image := ToolImage{MIMEType: "image/png", Data: data}
			var entered, release, ended [calls]chan struct{}
			var outputs []string
			for i := range calls {
				entered[i], release[i], ended[i] = make(chan struct{}), make(chan struct{}), make(chan struct{})
				outputs = append(outputs, callOf(fmt.Sprintf("budget-%d", i), "fs_read", fmt.Sprintf(`{"index":%d}`, i)))
			}
			ctx, cancel := context.WithCancel(context.Background())
			ws := &fakeWS{
				tools: []MCPTool{{Name: "fs.read", InputSchema: json.RawMessage(`{"type":"object"}`)}},
				byName: map[string]func(context.Context, json.RawMessage) (CallResult, error){
					"fs.read": func(ctx context.Context, args json.RawMessage) (CallResult, error) {
						var call struct{ Index int }
						if err := json.Unmarshal(args, &call); err != nil {
							return CallResult{}, err
						}
						close(entered[call.Index])
						select {
						case <-release[call.Index]:
							return CallResult{Text: "image metadata", Images: []ToolImage{image}}, nil
						case <-ctx.Done():
							return CallResult{}, ctx.Err()
						}
					},
				},
			}
			var a *Agent
			model := &scripted{steps: []func(context.Context, Request, StreamHandler) (*Response, error){
				reply(outputs...),
				func(ctx context.Context, req Request, h StreamHandler) (*Response, error) {
					a.mu.Lock()
					count, size, residents := a.toolImageCount, a.toolImageBytes, len(a.toolImages)
					a.mu.Unlock()
					if count != tc.admitted || size != tc.admitted*tc.size || residents != tc.admitted {
						t.Errorf("request exceeded budget: images=%d bytes=%d calls=%d", count, size, residents)
					}
					found := 0
					for _, raw := range req.Input {
						var item struct {
							Type   string          `json:"type"`
							CallID string          `json:"call_id"`
							Output json.RawMessage `json:"output"`
						}
						if json.Unmarshal(raw, &item) != nil || item.Type != "function_call_output" {
							continue
						}
						found++
						i, err := strconv.Atoi(strings.TrimPrefix(item.CallID, "budget-"))
						if err != nil {
							t.Error(err)
							continue
						}
						if i < tc.admitted {
							assertImageWire(t, item.Output, data)
						} else {
							var text string
							if json.Unmarshal(item.Output, &text) != nil || !strings.Contains(text, "pending request image budget") || !strings.Contains(text, image.placeholder()) || strings.Contains(text, data) {
								t.Errorf("call %s did not receive a metadata-only budget fallback", item.CallID)
							}
						}
					}
					if found != calls {
						t.Errorf("received %d tool outputs, want %d", found, calls)
					}
					return reply(msgItem("done"))(ctx, req, h)
				},
			}}
			var err error
			a, err = New(Config{Dir: t.TempDir(), Authority: AuthorityFull, Provider: wscred.ProviderOpenAI,
				Endpoint: model, WS: ws, Out: io.Discard,
				Emit: func(line Line) {
					if line.T == LineToolEnd {
						i, err := strconv.Atoi(strings.TrimPrefix(line.Call, "budget-"))
						if err == nil && i >= 0 && i < calls {
							close(ended[i])
						}
					}
				},
			})
			must(t, err)
			done, result := make(chan struct{}), make(chan error, 1)
			t.Cleanup(func() {
				cancel()
				wstestutil.WaitSignal(t, "concurrent image turn stopped", done)
				_ = a.Close()
			})
			go func() {
				defer close(done)
				result <- a.runDurableTurn(ctx, ctx, Command{TurnID: "budget-turn", Text: "inspect concurrently"})
			}()
			for i := range calls {
				wstestutil.WaitSignal(t, fmt.Sprintf("image call %d entered", i), entered[i])
			}
			// All six reads are running before any can return. Tool-end events
			// prove each reservation completed before releasing the next result,
			// so the earliest reservations win independently of scheduler order.
			ws.mu.Lock()
			peak := ws.peak
			ws.mu.Unlock()
			if peak != calls {
				t.Fatalf("reads did not execute concurrently: peak=%d", peak)
			}
			for i := range calls {
				close(release[i])
				wstestutil.WaitSignal(t, fmt.Sprintf("image call %d reserved and finished", i), ended[i])
			}
			wstestutil.WaitSignal(t, "image request answered", done)
			must(t, <-result)
			if a.lastReason != ReasonDone || len(ws.callNames()) != calls || len(model.requests()) != 2 {
				t.Fatalf("budget fallback interrupted/repeated work: reason=%s calls=%d requests=%d", a.lastReason, len(ws.callNames()), len(model.requests()))
			}
			assertToolImagesReleased(t, a)
			if !a.reserveToolImage(image) {
				t.Fatal("completed request did not release capacity for the next image")
			}
			a.dropToolImages()
			assertToolImagesReleased(t, a)
		})
	}
}

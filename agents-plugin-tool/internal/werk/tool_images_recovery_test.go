package werk

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
)

func imageWSTools() *fakeWS {
	return &fakeWS{
		tools: []MCPTool{{Name: "fs.read", InputSchema: json.RawMessage(`{"type":"object"}`)}},
		byName: map[string]func(context.Context, json.RawMessage) (CallResult, error){
			"fs.read": func(context.Context, json.RawMessage) (CallResult, error) {
				return CallResult{Text: "image metadata", Images: []ToolImage{{MIMEType: "image/png", Data: toolImageData}}}, nil
			},
		},
	}
}

func TestToolImagesDurableResumeUsesPlaceholder(t *testing.T) {
	dir, session := t.TempDir(), NewSessionID()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ws := imageWSTools()
	firstModel := &scripted{steps: []func(context.Context, Request, StreamHandler) (*Response, error){
		reply(callOf("image-call", "fs_read", `{}`)),
		func(_ context.Context, req Request, _ StreamHandler) (*Response, error) {
			assertImageWire(t, imageToolOutput(t, req.Input), toolImageData)
			cancel() // deterministic replacement after the tool result, before its answer
			return nil, ctx.Err()
		},
	}}
	cmd := Command{TurnID: "interrupted-image", Text: "inspect"}
	a, err := New(Config{Dir: dir, Session: session, Authority: AuthorityFull, Provider: wscred.ProviderOpenAI,
		Endpoint: firstModel, WS: ws, Out: io.Discard})
	must(t, err)
	t.Cleanup(func() { _ = a.Close() })
	must(t, a.runDurableTurn(ctx, ctx, cmd))
	assertToolImagesReleased(t, a)
	if len(a.toolImages) != 0 {
		t.Fatal("cancelled request kept the pending image")
	}
	must(t, a.Close())

	secondModel := &scripted{steps: []func(context.Context, Request, StreamHandler) (*Response, error){
		func(ctx context.Context, req Request, h StreamHandler) (*Response, error) {
			output := imageToolOutput(t, req.Input)
			var text string
			must(t, json.Unmarshal(output, &text))
			if strings.Contains(text, toolImageData) || !strings.Contains(text, "not retained in history") {
				t.Fatalf("unsafe resumed image history: %s", output)
			}
			return reply(msgItem("resumed"))(ctx, req, h)
		},
	}}
	b, err := New(Config{Dir: dir, Session: session, Authority: AuthorityFull, Provider: wscred.ProviderOpenAI,
		Endpoint: secondModel, WS: ws, Out: io.Discard})
	must(t, err)
	defer b.Close()
	ctx = context.Background()
	must(t, b.runDurableTurn(ctx, ctx, cmd))
	if b.lastReason != ReasonDone || len(ws.callNames()) != 1 {
		t.Fatalf("resume repeated a completed image tool: reason=%s calls=%v", b.lastReason, ws.callNames())
	}
}

func TestToolImagesRetriedUntilAnsweredThenReleased(t *testing.T) {
	var attempts atomic.Int32
	model := &scripted{steps: []func(context.Context, Request, StreamHandler) (*Response, error){
		reply(callOf("image-call", "fs_read", `{}`)),
		func(_ context.Context, req Request, _ StreamHandler) (*Response, error) {
			assertImageWire(t, imageToolOutput(t, req.Input), toolImageData)
			attempts.Add(1)
			return nil, &HTTPError{Status: 503, Message: "unavailable"}
		},
		func(ctx context.Context, req Request, h StreamHandler) (*Response, error) {
			assertImageWire(t, imageToolOutput(t, req.Input), toolImageData)
			attempts.Add(1)
			return reply(msgItem("done"))(ctx, req, h)
		},
	}}
	a, err := New(Config{Dir: t.TempDir(), Authority: AuthorityFull, Provider: wscred.ProviderOpenAI,
		Endpoint: model, WS: imageWSTools(), Out: io.Discard,
		Sleep: func(context.Context, time.Duration) error { return nil },
	})
	must(t, err)
	defer a.Close()
	ctx := context.Background()
	must(t, a.runDurableTurn(ctx, ctx, Command{TurnID: "retry-image", Text: "inspect"}))
	assertToolImagesReleased(t, a)
	if attempts.Load() != 2 || a.lastReason != ReasonDone || len(a.toolImages) != 0 {
		t.Fatalf("retry/release failed: attempts=%d reason=%s", attempts.Load(), a.lastReason)
	}
}

func TestToolImagesInvalidRequestFallbackOnlyOnce(t *testing.T) {
	model := &scripted{steps: []func(context.Context, Request, StreamHandler) (*Response, error){
		reply(callOf("image-call", "fs_read", `{}`)),
		failWith(&HTTPError{Status: 415, Code: "unsupported_content", Message: "unsupported content"}),
		failWith(&HTTPError{Status: 400, Code: "invalid_image", Message: "image still refused"}),
	}}
	a, err := New(Config{Dir: t.TempDir(), Authority: AuthorityFull, Provider: wscred.ProviderOpenAI,
		Endpoint: model, WS: imageWSTools(), Out: io.Discard})
	must(t, err)
	defer a.Close()
	ctx := context.Background()
	must(t, a.runDurableTurn(ctx, ctx, Command{TurnID: "reject-image", Text: "inspect"}))
	assertToolImagesReleased(t, a)
	if len(model.requests()) != 3 || len(a.toolImages) != 0 {
		t.Fatalf("repeated an image fallback: requests=%d", len(model.requests()))
	}
	output := imageToolOutput(t, model.requests()[2].Input)
	if strings.Contains(string(output), toolImageData) || !strings.Contains(string(output), "HTTP 415, unsupported_content") {
		t.Fatalf("fallback request did not drop the rejected image: %s", output)
	}
}

func TestToolImagesAbortBeforeFollowupReleasesPayload(t *testing.T) {
	model := &scripted{steps: []func(context.Context, Request, StreamHandler) (*Response, error){reply(callOf("image-call", "fs_read", `{}`))}}
	a, err := New(Config{Dir: t.TempDir(), Authority: AuthorityFull, Provider: wscred.ProviderOpenAI,
		Endpoint: model, WS: imageWSTools(), Out: io.Discard, AfterToolBatch: func(context.Context) bool { return true }})
	must(t, err)
	defer a.Close()
	ctx := context.Background()
	must(t, a.runDurableTurn(ctx, ctx, Command{TurnID: "abort-image", Text: "inspect"}))
	assertToolImagesReleased(t, a)
	if a.lastReason != ReasonAborted || len(a.toolImages) != 0 || len(model.requests()) != 1 {
		t.Fatal("an aborted tool batch kept an image for a later turn")
	}
	// Other invalid requests retain the original failure contract.
	if a.rejectToolImages(errors.New("image")) || a.rejectToolImages(&HTTPError{Status: 401, Message: "image forbidden"}) {
		t.Fatal("an unrelated error was treated as an image validation refusal")
	}
}

func TestToolImagesRequestFailureReleasesBudget(t *testing.T) {
	for _, imageBearing := range []bool{false, true} {
		t.Run(map[bool]string{false: "text-only-413", true: "image-request-401"}[imageBearing], func(t *testing.T) {
			refusal := failWith(&HTTPError{Status: 413, Message: "request too large"})
			steps := []func(context.Context, Request, StreamHandler) (*Response, error){refusal}
			if imageBearing {
				steps = []func(context.Context, Request, StreamHandler) (*Response, error){
					reply(callOf("image-call", "fs_read", `{}`)),
					failWith(&HTTPError{Status: 401, Message: "image forbidden"}),
				}
			}
			model, ws := &scripted{steps: steps}, imageWSTools()
			a, err := New(Config{Dir: t.TempDir(), Authority: AuthorityFull, Provider: wscred.ProviderOpenAI,
				Endpoint: model, WS: ws, Out: io.Discard})
			must(t, err)
			defer a.Close()
			ctx := context.Background()
			must(t, a.runDurableTurn(ctx, ctx, Command{TurnID: "failed-request", Text: "inspect"}))
			assertToolImagesReleased(t, a)
			if a.lastReason != ReasonError || len(model.requests()) != len(steps) {
				t.Fatalf("unrelated refusal retried: reason=%s requests=%d", a.lastReason, len(model.requests()))
			}
		})
	}
}

package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type disabledHarnessInboxHost struct {
	stubAgentHost
	pageErr   error
	pageCalls int
}

func (h *disabledHarnessInboxHost) PageInput(_ string, write func() bool) error {
	h.pageCalls++
	if h.pageErr != nil {
		return h.pageErr
	}
	write()
	return nil
}

func wrappedDisabledHarnessError(harness string) error {
	return fmt.Errorf("wrapped: %w: harness %q is disabled", wsconfig.ErrDisabledHarness, harness)
}

func TestDisabledHarnessInboxMessageHTTP409AndRestore(t *testing.T) {
	host := &disabledHarnessInboxHost{pageErr: errors.Join(
		errors.New("outer context"),
		wrappedDisabledHarnessError("claude"),
	)}
	f := startPageFixture(t, func(o *DaemonOptions) { o.Agents = host })
	reg, err := ReadRegistration(f.dir, "livesession")
	if err != nil {
		t.Fatal(err)
	}
	reg.Hosted = true
	if err := WriteRegistration(f.dir, reg); err != nil {
		t.Fatal(err)
	}
	f.d.Index().Refresh()
	wstestutil.Wait(t, "hosted livesession", func() (bool, string) {
		s, ok := f.d.Index().Session("livesession")
		if !ok {
			return false, "livesession not indexed"
		}
		return s.Hosted, fmt.Sprintf("hosted=%v state=%+v", s.Hosted, s)
	})

	res := composerHTTP(f.d, http.MethodPost, "/s/livesession/message", `{"text":"blocked"}`, "http://127.0.0.1", "127.0.0.1:1234", nil)
	if res.Code != http.StatusConflict || host.pageCalls != 1 ||
		!strings.Contains(res.Body.String(), "disabled_harness") || !strings.Contains(res.Body.String(), `"claude"`) {
		t.Fatalf("disabled inbox message = %d %q (calls=%d), want 409 disabled_harness", res.Code, res.Body.String(), host.pageCalls)
	}
	if held := f.held(t); len(held) != 0 {
		t.Fatalf("refused disabled message held %d entries: %+v", len(held), held)
	}

	// A plain host failure keeps its existing 500 classification.
	host.pageErr = errors.New("broken page input")
	res = composerHTTP(f.d, http.MethodPost, "/s/livesession/message", `{"text":"blocked"}`, "http://127.0.0.1", "127.0.0.1:1234", nil)
	if res.Code != http.StatusInternalServerError {
		t.Fatalf("plain page failure = %d %q, want 500", res.Code, res.Body.String())
	}
	if held := f.held(t); len(held) != 0 {
		t.Fatalf("failed page input held %d entries", len(held))
	}

	host.pageErr = nil
	res = composerHTTP(f.d, http.MethodPost, "/s/livesession/message", `{"text":"after restore"}`, "http://127.0.0.1", "127.0.0.1:1234", nil)
	if res.Code != http.StatusOK {
		t.Fatalf("restored inbox message = %d %q, want 200", res.Code, res.Body.String())
	}
	if held := f.held(t); len(held) != 1 || inboxBody(t, held[0].Entry) != "after restore" {
		t.Fatalf("restored held = %+v", held)
	}
}

type disabledHarnessMiniManager struct {
	*miniRouteManager
	ensureErr  error
	sendErr    error
	harnessErr error
}

func (m *disabledHarnessMiniManager) Ensure(ctx context.Context, id string) (MiniChatState, error) {
	if m.ensureErr != nil {
		return MiniChatState{}, m.ensureErr
	}
	return m.miniRouteManager.Ensure(ctx, id)
}

func (m *disabledHarnessMiniManager) Send(ctx context.Context, id, prompt string) (MiniChatState, error) {
	if m.sendErr != nil {
		return MiniChatState{}, m.sendErr
	}
	return m.miniRouteManager.Send(ctx, id, prompt)
}

func (m *disabledHarnessMiniManager) SetHarness(ctx context.Context, id, h, p, model, e string) (MiniChatState, error) {
	if m.harnessErr != nil {
		return MiniChatState{}, m.harnessErr
	}
	return m.miniRouteManager.SetHarness(ctx, id, h, p, model, e)
}

func minichatErrorBody(t *testing.T, r *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(r.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode %q: %v", r.Body.String(), err)
	}
	return body
}

func TestDisabledHarnessMiniChatHTTP409PreservesStateAndRestores(t *testing.T) {
	d, base := miniRouteFixture(t)
	m := &disabledHarnessMiniManager{
		miniRouteManager: base,
		ensureErr:        wrappedDisabledHarnessError("claude"),
		sendErr:          wrappedDisabledHarnessError("claude"),
		harnessErr:       wrappedDisabledHarnessError("claude"),
	}
	d.SetMiniAssistant(m, nil)
	path := "/s/" + miniLeadA + "/mini-chat"

	r := miniRequest(t, d, http.MethodPost, path+"/ensure", "")
	if r.Code != http.StatusConflict {
		t.Fatalf("disabled ensure = %d %s, want 409", r.Code, r.Body.String())
	}
	if body := minichatErrorBody(t, r); body["code"] != "disabled_harness" || !strings.Contains(fmt.Sprint(body["error"]), "claude") {
		t.Fatalf("disabled ensure body = %v", body)
	}
	r = miniRequest(t, d, http.MethodPost, path+"/send", `{"prompt":"hello"}`)
	if r.Code != http.StatusConflict || minichatErrorBody(t, r)["code"] != "disabled_harness" {
		t.Fatalf("disabled send = %d %s, want 409 disabled_harness", r.Code, r.Body.String())
	}
	r = miniRequest(t, d, http.MethodPost, path+"/harness", `{"harness":"codex"}`)
	if r.Code != http.StatusConflict || minichatErrorBody(t, r)["code"] != "disabled_harness" {
		t.Fatalf("disabled harness = %d %s, want 409 disabled_harness", r.Code, r.Body.String())
	}
	base.mu.Lock()
	creates := base.creates[miniLeadA]
	_, mapped := base.states[miniLeadA]
	base.mu.Unlock()
	if creates != 0 || mapped {
		t.Fatalf("disabled mini operations mutated state: creates=%d mapped=%v", creates, mapped)
	}

	// A wrapped disabled error wins over an unavailable classification.
	m.ensureErr = errors.Join(
		&MiniChatUnavailable{Code: "mini_harness_unavailable", Harness: "codex", Message: "offline"},
		wrappedDisabledHarnessError("claude"),
	)
	r = miniRequest(t, d, http.MethodPost, path+"/ensure", "")
	if r.Code != http.StatusConflict || minichatErrorBody(t, r)["code"] != "disabled_harness" {
		t.Fatalf("precedence ensure = %d %s, want 409 disabled_harness", r.Code, r.Body.String())
	}
	// MiniUnavailable disabled_harness without a cause is also 409.
	m.harnessErr = &MiniChatUnavailable{Code: "disabled_harness", Harness: "codex", Message: "codex is disabled"}
	r = miniRequest(t, d, http.MethodPost, path+"/harness", `{"harness":"codex"}`)
	body := minichatErrorBody(t, r)
	if r.Code != http.StatusConflict || body["code"] != "disabled_harness" || body["harness"] != "codex" {
		t.Fatalf("unavailable disabled harness = %d %s", r.Code, r.Body.String())
	}

	// Re-enable restores normal mini routes and creates the pinned mini.
	m.ensureErr, m.sendErr, m.harnessErr = nil, nil, nil
	st := miniStateResponse(t, miniRequest(t, d, http.MethodPost, path+"/ensure", ""))
	if st.MiniReplyID != miniA {
		t.Fatalf("restored ensure = %+v", st)
	}
	st = miniStateResponse(t, miniRequest(t, d, http.MethodPost, path+"/harness", `{"harness":"codex","model":"codex-small"}`))
	if st.Explicit.Harness != "codex" || st.MiniReplyID != miniA {
		t.Fatalf("restored harness = %+v", st)
	}
}

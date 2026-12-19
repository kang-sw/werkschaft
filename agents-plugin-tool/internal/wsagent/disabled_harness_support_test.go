package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

type disabledHarnessListingBackend struct {
	ClaudeBackend
	mu      sync.Mutex
	calls   int
	models  []ModelChoice
	efforts []string
}

func (b *disabledHarnessListingBackend) Executable() string { return "claude-x" }

func (b *disabledHarnessListingBackend) Choices(context.Context) ([]ModelChoice, []string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls++
	return slices.Clone(b.models), slices.Clone(b.efforts), nil
}

func (b *disabledHarnessListingBackend) set(models []ModelChoice) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.models = models
}

func (b *disabledHarnessListingBackend) count() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.calls
}

func disabledHarnessMemoryRecord(t *testing.T, r *Runner, id string) Record {
	t.Helper()
	rec, ok := r.memoryRecordOf(id)
	if !ok {
		t.Fatalf("no in-memory record for %s", id)
	}
	return rec
}

func disabledHarnessPostSupportRefresh(t *testing.T, s *Support, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/support/choices/refresh", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	return w
}

func TestDisabledHarnessSupportChoicesRefreshAndAliasResolution(t *testing.T) {
	stubLookPath(t)
	listing := &disabledHarnessListingBackend{
		ClaudeBackend: ClaudeBackend{Command: "claude-x"},
		models:        []ModelChoice{{ID: "old-model"}},
		efforts:       []string{"low", "high"},
	}
	now := time.Now()
	s := supportChoices(t, &now, listing)
	cfg := s.opts.Runner.opts.Config
	ctx := context.Background()

	baseline := s.Choices(ctx)
	if baseline.DisabledHarnesses == nil || len(baseline.DisabledHarnesses) != 0 {
		t.Fatalf("baseline disabled_harnesses = %#v, want non-nil empty", baseline.DisabledHarnesses)
	}
	claude := harnessByName(t, baseline, BackendClaude)
	if len(claude.Models) != 1 || claude.Models[0].ID != "old-model" || listing.count() != 1 {
		t.Fatalf("baseline choices = %+v, calls=%d", claude, listing.count())
	}

	setDisabledHarnessPolicy(t, cfg, BackendClaude)
	hidden := s.Choices(ctx)
	if len(hidden.Harnesses) != 0 || !slices.Equal(hidden.DisabledHarnesses, []string{BackendClaude}) || hidden.Last != (Selection{}) {
		t.Fatalf("disabled choices = %+v", hidden)
	}
	if listing.count() != 1 {
		t.Fatalf("disabled choices listed again: calls=%d", listing.count())
	}
	for _, body := range []string{`{}`, `{"harness":"claude"}`} {
		if w := disabledHarnessPostSupportRefresh(t, s, body); w.Code != http.StatusOK {
			t.Fatalf("refresh while disabled %s = %d %s", body, w.Code, w.Body.String())
		}
	}
	if listing.count() != 1 {
		t.Fatalf("refresh while disabled listed harness: calls=%d", listing.count())
	}

	listing.set([]ModelChoice{{ID: "new-model"}})
	clearDisabledHarnessPolicy(t, cfg)
	restored := s.Choices(ctx)
	if restored.DisabledHarnesses == nil || len(restored.DisabledHarnesses) != 0 {
		t.Fatalf("restored disabled_harnesses = %#v, want non-nil empty", restored.DisabledHarnesses)
	}
	claude = harnessByName(t, restored, BackendClaude)
	if len(claude.Models) != 1 || claude.Models[0].ID != "new-model" || listing.count() != 2 {
		t.Fatalf("re-enabled choices reused stale listing: %+v, calls=%d", claude, listing.count())
	}

	listing.set([]ModelChoice{{ID: "refreshed-model"}})
	if w := disabledHarnessPostSupportRefresh(t, s, `{"harness":"claude"}`); w.Code != http.StatusOK {
		t.Fatalf("explicit refresh = %d %s", w.Code, w.Body.String())
	}
	claude = harnessByName(t, s.Choices(ctx), BackendClaude)
	if len(claude.Models) != 1 || claude.Models[0].ID != "refreshed-model" || listing.count() != 3 {
		t.Fatalf("explicit refresh choices = %+v, calls=%d", claude, listing.count())
	}

	// GET /support/choices always serializes disabled_harnesses, empty included.
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/support/choices", nil))
	var wire ChoicesAnswer
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &wire) != nil || wire.DisabledHarnesses == nil {
		t.Fatalf("GET /support/choices = %d %s", w.Code, w.Body.String())
	}
	setDisabledHarnessPolicy(t, cfg, BackendCodex)
	w = httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/support/choices", nil))
	wire = ChoicesAnswer{}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &wire) != nil || !slices.Equal(wire.DisabledHarnesses, []string{BackendCodex}) {
		t.Fatalf("GET /support/choices disabled = %d %s", w.Code, w.Body.String())
	}
	clearDisabledHarnessPolicy(t, cfg)

	// Explicit pi expands to pi-rpc; stored legacy pi redirects to werk.
	setDisabledHarnessPolicy(t, cfg, BackendPiRPC)
	disabledHarnessRefused(t, s.checkExplicitSupportHarness(BackendPi), BackendPiRPC)
	if err := s.checkStoredSupportHarness(BackendPi); err != nil {
		t.Fatalf("stored legacy pi checked as pi-rpc instead of werk: %v", err)
	}
	setDisabledHarnessPolicy(t, cfg, BackendWerk)
	disabledHarnessRefused(t, s.checkStoredSupportHarness(BackendPi), BackendWerk)
	if err := s.checkExplicitSupportHarness(BackendPi); err != nil {
		t.Fatalf("explicit pi checked as werk instead of pi-rpc: %v", err)
	}
	clearDisabledHarnessPolicy(t, cfg)
}

func TestDisabledHarnessSupportImplicit503Explicit409PreservationAndRestore(t *testing.T) {
	sh, d := supportDaemon(t)
	cfg := sh.config.Config

	r := d.post("/support/stores/alpha/select", map[string]string{"harness": BackendClaude, "effort": "high"})
	var selected SelectAnswer
	if r.status != http.StatusOK || json.Unmarshal([]byte(r.body), &selected) != nil || selected.Selection != (Selection{Harness: BackendClaude, Effort: "high"}) {
		t.Fatalf("baseline select: %d %s", r.status, r.body)
	}
	r = d.post("/support/stores/alpha/send", map[string]string{"text": "before"})
	if r.status != http.StatusOK {
		t.Fatalf("baseline send: %d %s", r.status, r.body)
	}
	conv := decodeState(t, r)
	p := sh.claude.waitProc(t, 0)
	p.nextSent(t)
	p.reply("baseline answer")
	eventually(t, "baseline idle", func() bool { return sh.state(conv.ID).Status == StatusIdle })
	beforeRecord := disabledHarnessMemoryRecord(t, sh.runner, conv.ID)
	beforeProfile, err := ResolveProfile(cfg, sh.stores["alpha"], SupportProfileClaude, sh.runner.opts.Backends)
	if err != nil {
		t.Fatal(err)
	}

	setDisabledHarnessPolicy(t, cfg, BackendClaude+","+BackendCodex)

	// A disabled harness still protects its existing mapping from archive
	// expiry. The reference must not grant permission to open it below.
	if refs, known := sh.support.ArchiveSupportMembership([]string{conv.ID}); !known || !refs[conv.ID] {
		t.Fatalf("disabled support mapping lost GC protection: %v known=%v", refs, known)
	}
	r = d.do(http.MethodGet, "/support/choices", "", "", nil)
	var choices ChoicesAnswer
	if r.status != http.StatusOK || json.Unmarshal([]byte(r.body), &choices) != nil ||
		len(choices.Harnesses) != 0 || !slices.Equal(choices.DisabledHarnesses, []string{BackendClaude, BackendCodex}) || choices.Last != (Selection{}) {
		t.Fatalf("disabled choices: %d %s", r.status, r.body)
	}
	r = d.do(http.MethodGet, "/support/stores/alpha", "", "", nil)
	var store StoreAnswer
	if r.status != http.StatusOK || json.Unmarshal([]byte(r.body), &store) != nil || store.Conversation == nil || store.Conversation.ID != conv.ID || store.Selection != (Selection{}) {
		t.Fatalf("disabled store alpha: %d %s", r.status, r.body)
	}

	// Implicit opening with no conversation and no enabled profile is 503.
	r = d.post("/support/stores/beta/send", map[string]string{"text": "hello"})
	if r.status != http.StatusServiceUnavailable {
		t.Fatalf("implicit beta send while disabled = %d %s, want 503", r.status, r.body)
	}
	r = d.do(http.MethodGet, "/support/stores/beta", "", "", nil)
	store = StoreAnswer{}
	if r.status != http.StatusOK || json.Unmarshal([]byte(r.body), &store) != nil || store.Conversation != nil {
		t.Fatalf("refused implicit send mapped beta: %d %s", r.status, r.body)
	}

	// An explicit new turn against an existing disabled conversation is 409.
	r = d.post("/support/stores/alpha/send", map[string]string{"text": "blocked"})
	if r.status != http.StatusConflict || !strings.Contains(r.body, "disabled_harness") || !strings.Contains(r.body, `"claude"`) {
		t.Fatalf("explicit disabled turn = %d %s, want 409 disabled_harness claude", r.status, r.body)
	}
	// New refuses before closing the mapped conversation when no profile remains.
	r = d.post("/support/stores/alpha/new", nil)
	if r.status != http.StatusServiceUnavailable {
		t.Fatalf("implicit new while disabled = %d %s, want 503", r.status, r.body)
	}
	r = d.do(http.MethodGet, "/support/stores/alpha", "", "", nil)
	store = StoreAnswer{}
	if r.status != http.StatusOK || json.Unmarshal([]byte(r.body), &store) != nil || store.Conversation == nil || store.Conversation.ID != conv.ID || store.Conversation.Status == StatusClosed {
		t.Fatalf("failed new changed mapped conversation: %d %s", r.status, r.body)
	}

	// Explicit disabled targets are 409, including a disabled non-profile target.
	r = d.post("/support/stores/alpha/select", map[string]string{"harness": BackendClaude})
	if r.status != http.StatusConflict || !strings.Contains(r.body, "disabled_harness") || !strings.Contains(r.body, `"claude"`) {
		t.Fatalf("explicit disabled claude select = %d %s", r.status, r.body)
	}
	r = d.post("/support/stores/alpha/select", map[string]string{"harness": BackendCodex})
	if r.status != http.StatusConflict || !strings.Contains(r.body, "disabled_harness") || !strings.Contains(r.body, `"codex"`) {
		t.Fatalf("explicit disabled non-profile codex select = %d %s", r.status, r.body)
	}
	r = d.post("/support/stores/alpha/select", map[string]string{"harness": BackendAgy})
	if r.status != http.StatusBadRequest {
		t.Fatalf("unknown non-disabled select = %d %s, want 400", r.status, r.body)
	}

	afterRecord := disabledHarnessMemoryRecord(t, sh.runner, conv.ID)
	if afterRecord.Sends != beforeRecord.Sends || afterRecord.SessionID != beforeRecord.SessionID || afterRecord.ClosedAt != beforeRecord.ClosedAt || afterRecord.Backend != BackendClaude {
		t.Fatalf("failed operations mutated mapped conversation: before=%+v after=%+v", beforeRecord, afterRecord)
	}
	r = d.do(http.MethodGet, "/support/stores/alpha", "", "", nil)
	store = StoreAnswer{}
	if r.status != http.StatusOK || json.Unmarshal([]byte(r.body), &store) != nil || store.Conversation == nil || store.Conversation.ID != conv.ID || store.Selection != (Selection{}) {
		t.Fatalf("failed operations mutated store alpha: %d %s", r.status, r.body)
	}

	clearDisabledHarnessPolicy(t, cfg)
	r = d.do(http.MethodGet, "/support/choices", "", "", nil)
	choices = ChoicesAnswer{}
	if r.status != http.StatusOK || json.Unmarshal([]byte(r.body), &choices) != nil ||
		choices.DisabledHarnesses == nil || len(choices.DisabledHarnesses) != 0 ||
		choices.Last != (Selection{Harness: BackendClaude, Effort: "high"}) {
		t.Fatalf("restored choices: %d %s", r.status, r.body)
	}
	r = d.do(http.MethodGet, "/support/stores/alpha", "", "", nil)
	store = StoreAnswer{}
	if r.status != http.StatusOK || json.Unmarshal([]byte(r.body), &store) != nil || store.Conversation == nil || store.Conversation.ID != conv.ID {
		t.Fatalf("restored store alpha: %d %s", r.status, r.body)
	}
	r = d.post("/support/stores/alpha/send", map[string]string{"text": "after"})
	if r.status != http.StatusOK || decodeState(t, r).ID != conv.ID {
		t.Fatalf("restored send: %d %s", r.status, r.body)
	}
	afterProfile, err := ResolveProfile(cfg, sh.stores["alpha"], SupportProfileClaude, sh.runner.opts.Backends)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(afterProfile.Definition.Tools, beforeProfile.Definition.Tools) ||
		!reflect.DeepEqual(afterProfile.Definition.WSTools, beforeProfile.Definition.WSTools) ||
		!reflect.DeepEqual(afterProfile.Definition.Tools, SupportClaudeTools) ||
		!reflect.DeepEqual(afterProfile.Definition.WSTools, SupportWSTools) {
		t.Fatalf("restored support profile broadened tools: before=%+v after=%+v", beforeProfile.Definition, afterProfile.Definition)
	}

	// Explicit pi alias uses pi-rpc for the HTTP refusal too.
	setDisabledHarnessPolicy(t, cfg, BackendPiRPC)
	r = d.post("/support/stores/alpha/select", map[string]string{"harness": BackendPi})
	if r.status != http.StatusConflict || !strings.Contains(r.body, "disabled_harness") || !strings.Contains(r.body, `"pi-rpc"`) {
		t.Fatalf("explicit pi select with pi-rpc disabled = %d %s", r.status, r.body)
	}
	clearDisabledHarnessPolicy(t, cfg)
}

func TestDisabledHarnessSupportCanonicalHTTP409Precedence(t *testing.T) {
	// A wrapped disabled-harness error wins over requestError status mapping.
	err := errors.Join(
		&requestError{status: http.StatusBadRequest, msg: "bad request"},
		fmt.Errorf("wrapped: %w: harness %q is disabled", wsconfig.ErrDisabledHarness, BackendClaude),
	)
	if !errors.Is(err, wsconfig.ErrDisabledHarness) {
		t.Fatalf("setup error = %v, want disabled harness wrap", err)
	}
	w := httptest.NewRecorder()
	writeAnswer(w, http.StatusOK, map[string]bool{"ok": true}, err)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "disabled_harness") {
		t.Fatalf("writeAnswer = %d %q, want 409 disabled_harness", w.Code, w.Body.String())
	}
}

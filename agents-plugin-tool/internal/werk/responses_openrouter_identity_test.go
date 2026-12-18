package werk

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const (
	openRouterIdentityFixtureKeyA = "fixture-openrouter-key-alpha"
	openRouterIdentityFixtureKeyB = "fixture-openrouter-key-beta"
)

func redactOpenRouterIdentitySecrets(text string) string {
	for _, secret := range []string{openRouterIdentityFixtureKeyA, openRouterIdentityFixtureKeyB} {
		text = strings.ReplaceAll(text, secret, "[redacted]")
	}
	return text
}

func openRouterIdentityStream(id string, input, output int) string {
	item := `{"type":"message","id":"msg_` + id + `","role":"assistant","content":[{"type":"output_text","text":"ok"}]}`
	completed := fmt.Sprintf(
		`{"type":"response.completed","response":{"id":%q,"model":"deepseek/deepseek-v4.1-flash-1214","status":"completed","output":[%s],"usage":{"input_tokens":%d,"output_tokens":%d}}}`,
		id, item, input, output,
	)
	return sse(ev("response.completed", completed))
}

func TestRespondOpenRouterFingerprintActualTokenRotation(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var auths []string
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		auths = append(auths, r.Header.Get("Authorization"))
		mu.Unlock()
		n := calls.Add(1)
		streamOK(w, openRouterIdentityStream(fmt.Sprintf("resp-%d", n), 10, 2))
	}))
	t.Cleanup(srv.Close)

	keys := []string{openRouterIdentityFixtureKeyA, openRouterIdentityFixtureKeyB}
	var next atomic.Int32
	client := &Client{
		BaseURL: srv.URL, Provider: wscred.ProviderOpenRouter, HTTP: srv.Client(),
		Token: func(context.Context) (string, error) {
			i := int(next.Add(1)) - 1
			return keys[i%len(keys)], nil
		},
	}
	req := Request{Model: "deepseek/deepseek-v4.1-flash-1214"}
	first, err := client.Respond(context.Background(), req, StreamHandler{})
	if err != nil {
		t.Fatal(redactOpenRouterIdentitySecrets(err.Error()))
	}
	second, err := client.Respond(context.Background(), req, StreamHandler{})
	if err != nil {
		t.Fatal(redactOpenRouterIdentitySecrets(err.Error()))
	}
	fpA := wscred.OpenRouterFingerprint(openRouterIdentityFixtureKeyA)
	fpB := wscred.OpenRouterFingerprint(openRouterIdentityFixtureKeyB)
	if fpA == "" || fpB == "" || fpA == fpB {
		t.Fatalf("fixture fingerprints are not distinct: %q / %q", fpA, fpB)
	}
	if first.OpenRouterFingerprint != fpA || second.OpenRouterFingerprint != fpB {
		t.Fatalf("rotated response fingerprints = %q/%q, want %q/%q", first.OpenRouterFingerprint, second.OpenRouterFingerprint, fpA, fpB)
	}
	// The first response keeps the identity of the token its own request used.
	if first.OpenRouterFingerprint != fpA {
		t.Fatalf("first response changed after rotation: %q", first.OpenRouterFingerprint)
	}
	mu.Lock()
	gotAuths := append([]string(nil), auths...)
	mu.Unlock()
	if len(gotAuths) != 2 || gotAuths[0] != "Bearer "+openRouterIdentityFixtureKeyA || gotAuths[1] != "Bearer "+openRouterIdentityFixtureKeyB {
		t.Fatalf("sent authorizations = %s", redactOpenRouterIdentitySecrets(strings.Join(gotAuths, ", ")))
	}
	for _, resp := range []*Response{first, second} {
		raw, err := json.Marshal(resp)
		if err != nil {
			t.Fatal(err)
		}
		for _, banned := range []struct{ name, value string }{
			{"fixture key alpha", openRouterIdentityFixtureKeyA},
			{"fixture key beta", openRouterIdentityFixtureKeyB},
			{"response field", "OpenRouterFingerprint"},
			{"wire field", "openrouter_fingerprint"},
		} {
			if strings.Contains(string(raw), banned.value) {
				t.Fatalf("serialized response leaks %s: %s", banned.name, redactOpenRouterIdentitySecrets(string(raw)))
			}
		}
	}
}

func TestRespondOpenRouterFingerprintTrimsToken(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		streamOK(w, openRouterIdentityStream("resp-trimmed", 4, 1))
	}))
	t.Cleanup(srv.Close)
	client := &Client{
		BaseURL: srv.URL, Provider: wscred.ProviderOpenRouter, HTTP: srv.Client(),
		Token: func(context.Context) (string, error) {
			return "  " + openRouterIdentityFixtureKeyA + "  ", nil
		},
	}
	resp, err := client.Respond(context.Background(), Request{Model: "deepseek/deepseek-v4.1-flash-1214"}, StreamHandler{})
	if err != nil {
		t.Fatal(redactOpenRouterIdentitySecrets(err.Error()))
	}
	if resp.OpenRouterFingerprint != wscred.OpenRouterFingerprint(openRouterIdentityFixtureKeyA) {
		t.Fatalf("trimmed token fingerprint = %q", resp.OpenRouterFingerprint)
	}
	if strings.Contains(resp.OpenRouterFingerprint, openRouterIdentityFixtureKeyA) {
		t.Fatalf("fingerprint contains raw key: %q", resp.OpenRouterFingerprint)
	}
}

func TestRespondOpenRouterFingerprintOnlyForOpenRouter(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		streamOK(w, openRouterIdentityStream(fmt.Sprintf("resp-provider-%d", n), 10, 2))
	}))
	t.Cleanup(srv.Close)
	for _, provider := range []wscred.ProviderID{wscred.ProviderOpenAI, ""} {
		client := &Client{
			BaseURL: srv.URL, Provider: provider, HTTP: srv.Client(),
			Token: func(context.Context) (string, error) { return openRouterIdentityFixtureKeyA, nil },
		}
		resp, err := client.Respond(context.Background(), Request{Model: "gpt-5.4"}, StreamHandler{})
		if err != nil {
			t.Fatal(redactOpenRouterIdentitySecrets(err.Error()))
		}
		if resp.OpenRouterFingerprint != "" {
			t.Fatalf("provider %q carried OpenRouter fingerprint %q", provider, resp.OpenRouterFingerprint)
		}
	}
}

func TestRespondOpenRouterFingerprintFailureAndRotationIsolation(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	var mu sync.Mutex
	var auths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		mu.Lock()
		auths = append(auths, r.Header.Get("Authorization"))
		mu.Unlock()
		if n == 1 {
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, `{"error":{"message":"no auth","code":401}}`)
			return
		}
		streamOK(w, openRouterIdentityStream("resp-after-failure", 10, 2))
	}))
	t.Cleanup(srv.Close)
	keys := []string{openRouterIdentityFixtureKeyA, openRouterIdentityFixtureKeyB}
	var next atomic.Int32
	client := &Client{
		BaseURL: srv.URL, Provider: wscred.ProviderOpenRouter, HTTP: srv.Client(),
		Token: func(context.Context) (string, error) {
			i := int(next.Add(1)) - 1
			return keys[i%len(keys)], nil
		},
	}
	req := Request{Model: "deepseek/deepseek-v4.1-flash-1214"}
	resp, err := client.Respond(context.Background(), req, StreamHandler{})
	if err == nil || resp != nil {
		t.Fatalf("refused request returned response=%+v err=%s", resp, redactOpenRouterIdentitySecrets(fmt.Sprint(err)))
	}
	if strings.Contains(err.Error(), openRouterIdentityFixtureKeyA) {
		t.Fatal("refused request error leaks raw token material")
	}
	nextResp, err := client.Respond(context.Background(), req, StreamHandler{})
	if err != nil {
		t.Fatal(redactOpenRouterIdentitySecrets(err.Error()))
	}
	if nextResp.OpenRouterFingerprint != wscred.OpenRouterFingerprint(openRouterIdentityFixtureKeyB) {
		t.Fatalf("response after failure fingerprint = %q", nextResp.OpenRouterFingerprint)
	}
	mu.Lock()
	gotAuths := append([]string(nil), auths...)
	mu.Unlock()
	if len(gotAuths) != 2 || gotAuths[0] != "Bearer "+openRouterIdentityFixtureKeyA || gotAuths[1] != "Bearer "+openRouterIdentityFixtureKeyB {
		t.Fatalf("sent authorizations = %s", redactOpenRouterIdentitySecrets(strings.Join(gotAuths, ", ")))
	}
}

func TestRespondOpenRouterFingerprintConcurrentIsolation(t *testing.T) {
	t.Parallel()
	arrived := make(chan struct{}, 2)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		arrived <- struct{}{}
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		streamOK(w, openRouterIdentityStream("resp-concurrent", 10, 2))
	}))
	t.Cleanup(srv.Close)

	reqCtx, cancelReq := context.WithCancel(context.Background())
	var releaseOnce sync.Once
	releaseAll := func() { releaseOnce.Do(func() { close(release) }) }
	var wg sync.WaitGroup
	t.Cleanup(func() {
		releaseAll()
		cancelReq()
		wg.Wait()
	})

	type outcome struct {
		key  string
		resp *Response
		err  error
	}
	results := make(chan outcome, 2)
	start := func(key string) {
		defer wg.Done()
		client := &Client{
			BaseURL: srv.URL, Provider: wscred.ProviderOpenRouter, HTTP: srv.Client(),
			Token: func(context.Context) (string, error) { return key, nil },
		}
		resp, err := client.Respond(reqCtx, Request{Model: "deepseek/deepseek-v4.1-flash-1214"}, StreamHandler{})
		results <- outcome{key: key, resp: resp, err: err}
	}
	wg.Add(2)
	go start(openRouterIdentityFixtureKeyA)
	go start(openRouterIdentityFixtureKeyB)
	wstestutil.WaitSignal(t, "first concurrent OpenRouter request arrived", arrived)
	wstestutil.WaitSignal(t, "second concurrent OpenRouter request arrived", arrived)
	releaseAll()
	waitCtx, cancelWait := wstestutil.WaitContext(t)
	defer cancelWait()
	for i := 0; i < 2; i++ {
		var got outcome
		select {
		case got = <-results:
		case <-waitCtx.Done():
			t.Fatal("concurrent OpenRouter responses did not finish")
		}
		if got.err != nil {
			t.Fatal(redactOpenRouterIdentitySecrets(got.err.Error()))
		}
		want := wscred.OpenRouterFingerprint(got.key)
		gotFP := ""
		if got.resp != nil {
			gotFP = got.resp.OpenRouterFingerprint
		}
		if got.resp == nil || gotFP != want {
			t.Fatalf("concurrent response fingerprint = %q, want %q", gotFP, want)
		}
	}
}

func TestRespondOpenRouterFingerprintTransientAndLegacyLine(t *testing.T) {
	t.Parallel()
	fp := wscred.OpenRouterFingerprint(openRouterIdentityFixtureKeyA)
	resp := Response{ID: "resp-legacy", Output: []json.RawMessage{}, Usage: Usage{InputTokens: 3, OutputTokens: 1}}
	rawResp, err := json.Marshal(resp)
	if err != nil {
		t.Fatal(err)
	}
	var parsed Response
	if err := json.Unmarshal(rawResp, &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed.OpenRouterFingerprint != "" {
		t.Fatalf("legacy response decoded fingerprint %q", parsed.OpenRouterFingerprint)
	}
	line := Line{T: LineUsage, Response: "resp-legacy", Model: "deepseek/deepseek-v4.1-flash-1214", InputTokens: 3, OutputTokens: 1, OpenRouterFingerprint: fp}
	rawLine, err := json.Marshal(line)
	if err != nil {
		t.Fatal(err)
	}
	for _, banned := range []struct{ name, value string }{
		{"fingerprint", fp},
		{"fixture key alpha", openRouterIdentityFixtureKeyA},
		{"response field", "OpenRouterFingerprint"},
		{"wire field", "openrouter_fingerprint"},
	} {
		if strings.Contains(string(rawLine), banned.value) {
			t.Fatalf("serialized usage line leaks %s: %s", banned.name, redactOpenRouterIdentitySecrets(string(rawLine)))
		}
	}
	parsedLine, err := ParseLine(rawLine)
	if err != nil {
		t.Fatal(err)
	}
	if parsedLine.OpenRouterFingerprint != "" {
		t.Fatalf("serialized usage line retained transient fingerprint %q", parsedLine.OpenRouterFingerprint)
	}
}

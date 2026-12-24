package wsagent

import "testing"

// imageEvidenceBackend answers ReadsImageInput from fixed evidence and
// records the provider and model it was asked about.
type imageEvidenceBackend struct {
	Backend
	reads, known    bool
	provider, model *string
}

func (b imageEvidenceBackend) ReadsImageInput(provider, model string) (bool, bool) {
	*b.provider, *b.model = provider, model
	return b.reads, b.known
}

// Only explicit adapter evidence enables image reading. A provider byte
// cap (ImageMaxBytes) without evidence, an unknown answer or a missing
// registration all stay false.
func TestRouterReadsImagesEvidence(t *testing.T) {
	var provider, model string
	evidence := func(reads, known bool) *BackendRegistration {
		return &BackendRegistration{
			Backend:    imageEvidenceBackend{reads: reads, known: known, provider: &provider, model: &model},
			Connection: ConnectionPolicy{ImageMaxBytes: AnthropicImageMaxBytes},
		}
	}
	for _, tc := range []struct {
		name string
		reg  *BackendRegistration
		want bool
	}{
		{"positive", (evidence(true, true)), true},
		{"negative", (evidence(false, true)), false},
		{"unknown", (evidence(true, false)), false},
		{"byte cap only", &BackendRegistration{Connection: ConnectionPolicy{ImageMaxBytes: AnthropicImageMaxBytes}}, false},
		{"unregistered", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider, model = "", ""
			r := &Runner{opts: Options{Backends: map[string]BackendRegistration{}}}
			if tc.reg != nil {
				r.opts.Backends["explorer"] = *tc.reg
			}
			spec := SpawnSpec{Model: "m-1", provider: "p-1", silent: &silentReport{backend: "explorer"}}
			if got := r.routerReadsImages(spec); got != tc.want {
				t.Fatalf("routerReadsImages = %t, want %t", got, tc.want)
			}
			if tc.reg != nil && tc.reg.Backend != nil && (provider != "p-1" || model != "m-1") {
				t.Fatalf("asked about %q/%q", provider, model)
			}
			spec.silent = nil
			if r.routerReadsImages(spec) {
				t.Fatal("a non-silent spec reads images")
			}
		})
	}
}

func TestClaudeReadsImageInput(t *testing.T) {
	for model, want := range map[string]bool{"": true, "opus": true, "sonnet[1m]": true, "claude-haiku-5-5": true, "gateway/other": false} {
		reads, known := ClaudeBackend{}.ReadsImageInput("", model)
		if reads != want || known != want {
			t.Errorf("%q: reads=%t known=%t, want %t", model, reads, known, want)
		}
	}
}

// Pi answers from the published OpenRouter snapshot only; the isolated
// catalog has no URL or client, so any load attempt would fail the test.
func TestPiRPCReadsImageInput(t *testing.T) {
	catalog := &openRouterCatalog{snapshot: openRouterSnapshot{metadata: map[string]piModelMetadata{
		"vendor/vision": {Provider: "openrouter", ID: "vendor/vision", Input: []string{"text", "image"}},
		"vendor/text":   {Provider: "openrouter", ID: "vendor/text", Input: []string{"text"}},
		"vendor/bare":   {Provider: "openrouter", ID: "vendor/bare"},
	}}}
	b := PiRPCBackend{catalog: catalog}
	for _, tc := range []struct {
		provider, model string
		reads, known    bool
	}{
		{"openrouter", "vendor/vision", true, true},
		{"", "openrouter/vendor/vision", true, true},
		{"openrouter", "vendor/text", false, true},
		{"openrouter", "vendor/bare", false, false},
		{"openrouter", "vendor/unpublished", false, false},
		{"direct", "vendor-model", false, false},
	} {
		reads, known := b.ReadsImageInput(tc.provider, tc.model)
		if reads != tc.reads || known != tc.known {
			t.Errorf("%s/%s: reads=%t known=%t, want %t/%t", tc.provider, tc.model, reads, known, tc.reads, tc.known)
		}
	}
	if catalog.pending != nil || !catalog.refreshAt.IsZero() {
		t.Fatal("ReadsImageInput loaded the catalog")
	}
}

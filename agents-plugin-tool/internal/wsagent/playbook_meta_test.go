package wsagent

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestPlaybookMetaMarker(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ stem, role, want string }{
		{"ticket-worker", "worker", "<!-- ws:playbook-meta stem=ticket-worker role=worker -->"},
		{"explore", "", "<!-- ws:playbook-meta stem=explore -->"},
		{" Mixed_0.v1 ", " leaf ", "<!-- ws:playbook-meta stem=Mixed_0.v1 role=leaf -->"},
		{strings.Repeat("s", 128), "r", "<!-- ws:playbook-meta stem=" + strings.Repeat("s", 128) + " role=r -->"},
		{"", "worker", ""},
		{"ticket-worker:implement:small", "worker", ""},
		{"a/b", "worker", ""},
		{"two words", "worker", ""},
		{"worker", "two words", ""},
		{"worker", "r\nextra", ""},
		{"worker", "r-->", ""},
		{strings.Repeat("s", 129), "worker", ""},
		{"worker", strings.Repeat("r", 129), ""},
		{"작업", "worker", ""},
	} {
		if got := PlaybookMetaMarker(tc.stem, tc.role); got != tc.want {
			t.Errorf("marker(%q, %q) = %q, want %q", tc.stem, tc.role, got, tc.want)
		}
	}
}

func TestParsePlaybookMeta(t *testing.T) {
	t.Parallel()
	first := PlaybookMetaMarker("ticket-worker", "worker")
	second := PlaybookMetaMarker("explore", "leaf")
	for _, tc := range []struct {
		name, system, stem, role string
		ok                       bool
	}{
		{"valid", "Instructions.\n" + first + "\nWork.", "ticket-worker", "worker", true},
		{"missing-role", PlaybookMetaMarker("explore", ""), "explore", "", true},
		{"trimmed-line", " \t" + first + "\r\n", "ticket-worker", "worker", true},
		{"first-marker-wins", first + "\n" + second, "ticket-worker", "worker", true},
		{"legacy", "# Instructions\nWork.", "", "", false},
		{"opt-out-only", PlaybookNoMailboxMarker, "", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stem, role, ok := ParsePlaybookMeta(tc.system)
			if stem != tc.stem || role != tc.role || ok != tc.ok {
				t.Fatalf("parse = %q, %q, %v; want %q, %q, %v", stem, role, ok, tc.stem, tc.role, tc.ok)
			}
		})
	}
	for _, malformed := range []string{
		"<!-- ws:playbook-meta -->",
		"<!-- ws:playbook-meta stem= -->",
		"<!-- ws:playbook-meta role=worker -->",
		"<!-- ws:playbook-meta stem=a role= -->",
		"<!-- ws:playbook-meta stem=a:b role=worker -->",
		"<!-- ws:playbook-meta stem=a role=b/c -->",
		"<!-- ws:playbook-meta stem=a role=two words -->",
		"<!-- ws:playbook-meta stem=a stem=b -->",
		"<!-- ws:playbook-meta stem=a role=leaf role=lead -->",
		"<!-- ws:playbook-meta role=leaf stem=a -->",
		"<!-- ws:playbook-meta stem=a extra=value -->",
		"<!-- ws:playbook-meta stem=a role=worker",
		"<!-- ws:playbook-meta stem=a role=worker--> Use this.",
		"Prefix <!-- ws:playbook-meta stem=a -->",
		"<!-- ws:playbook-meta stem=a --> suffix",
		"<!-- ws:playbook-meta stem=" + strings.Repeat("s", 129) + " -->",
	} {
		if stem, role, ok := ParsePlaybookMeta(malformed); ok || stem != "" || role != "" {
			t.Errorf("malformed %q parsed as %q, %q, %v", malformed, stem, role, ok)
		}
		if stem, role, ok := ParsePlaybookMeta(malformed + "\n" + second); !ok || stem != "explore" || role != "leaf" {
			t.Errorf("malformed line hid first valid marker: %q => %q, %q, %v", malformed, stem, role, ok)
		}
	}
}

func TestPlaybookMetaCoexistsWithMailboxMarker(t *testing.T) {
	t.Parallel()
	original := Profile{WSTools: []string{"fs.read", "mailbox.send", "mailbox.recv", "agent.spawn"}}
	before := slices.Clone(original.WSTools)
	system := PlaybookMetaMarker("explore", "leaf") + "\n" + PlaybookNoMailboxMarker + "\nInvestigate."
	got := playbookProfile(original, system)
	if !slices.Equal(got.WSTools, []string{"fs.read", "agent.spawn"}) || !slices.Equal(original.WSTools, before) {
		t.Fatalf("mailbox opt-out changed: got %v, original %v", got.WSTools, original.WSTools)
	}
	if stem, role, ok := ParsePlaybookMeta(system); !ok || stem != "explore" || role != "leaf" {
		t.Fatalf("coexisting metadata = %q, %q, %v", stem, role, ok)
	}
}

func TestRecordPlaybookVerifiedT0RoundTrip(t *testing.T) {
	t.Parallel()
	verified := Record{
		SchemaVersion:    1,
		ReplyID:          "reply-verified",
		Profile:          "claude-worker",
		Backend:          "claude",
		Root:             "/tmp/repo",
		WSKey:            "key-verified",
		CreatedAt:        "2027-01-02T00:00:00Z",
		Playbook:         "review-router",
		Role:             "delegate",
		PlaybookVerified: true,
	}
	raw, err := json.Marshal(verified)
	if err != nil {
		t.Fatalf("marshal verified: %v", err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatalf("unmarshal verified map: %v", err)
	}
	if string(fields["playbook_verified"]) != "true" {
		t.Fatalf("playbook_verified JSON = %s, want true", fields["playbook_verified"])
	}

	// Simulate v0.57.1 Record codec rewrite: mutates a known field while preserving
	// unknown top-level members verbatim in rec.unknown.
	legacyKnown := map[string]bool{
		"schema_version": true, "reply_id": true, "profile": true, "backend": true,
		"root": true, "ws_session_key": true, "created_at": true, "playbook": true,
		"role": true, "last_active_at": true,
	}
	unknown := map[string]json.RawMessage{}
	for k, v := range fields {
		if !legacyKnown[k] {
			unknown[k] = v
		}
	}
	fields["last_active_at"] = json.RawMessage(`"2027-01-02T01:00:00Z"`)
	for k, v := range unknown {
		fields[k] = v
	}
	rewritten, err := json.Marshal(fields)
	if err != nil {
		t.Fatalf("marshal simulated v0.57.1 rewrite: %v", err)
	}

	var reopened Record
	if err := json.Unmarshal(rewritten, &reopened); err != nil {
		t.Fatalf("reopen after v0.57.1 rewrite: %v", err)
	}
	if !reopened.PlaybookVerified || reopened.Playbook != "review-router" {
		t.Fatalf("reopened PlaybookVerified=%v Playbook=%q, want true/review-router", reopened.PlaybookVerified, reopened.Playbook)
	}

	// Legacy v0.57.1 record lacking playbook_verified decodes as false (fail closed)
	// and omits playbook_verified on write (omitempty).
	var legacy Record
	if err := json.Unmarshal([]byte(`{"schema_version":1,"reply_id":"reply-old","profile":"claude-worker","backend":"claude","root":"/tmp/repo","ws_session_key":"key-old","created_at":"2026-12-30T00:00:00Z","playbook":"review-router","role":"delegate"}`), &legacy); err != nil {
		t.Fatalf("unmarshal legacy: %v", err)
	}
	if legacy.PlaybookVerified {
		t.Fatal("legacy record without playbook_verified decoded as true")
	}
	legacyOut, err := json.Marshal(legacy)
	if err != nil {
		t.Fatalf("marshal legacy: %v", err)
	}
	if strings.Contains(string(legacyOut), "playbook_verified") {
		t.Fatalf("false PlaybookVerified was not omitted: %s", legacyOut)
	}
}

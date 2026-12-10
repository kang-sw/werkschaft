package wsrationale

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsgit"
)

func TestStripTrailerBlock(t *testing.T) {
	for _, tc := range []struct {
		name, body, want string
	}{
		{"empty", "", ""},
		{"only trailers", "WS-Agent: harness=codex\nCo-Authored-By: Caller\n\n", ""},
		{"empty value", "Key:", ""},
		{"continuation", "context\n\nWS-Agent: harness=codex\n continued\n\tcontinued again\n\n", "context\n\n"},
		{"crlf", "context\r\n\r\nWS-Agent: harness=codex\r\n\r\n", "context\r\n\r\n"},
		{"list", "## AI Context\n- Keep this: value\n", "## AI Context\n- Keep this: value\n"},
		{"mid-line colon", "## AI Context\n\nProse containing a colon: stays.\n", "## AI Context\n\nProse containing a colon: stays.\n"},
		{"mixed paragraph", "context\n\nWS-Agent: example\nOrdinary prose\n", "context\n\nWS-Agent: example\nOrdinary prose\n"},
		{"orphan continuation", "context\n\n indented prose\nWS-Agent: example", "context\n\n indented prose\nWS-Agent: example"},
		{"invalid token", "context\n\nBad_Key: value", "context\n\nBad_Key: value"},
		{"compact value", "context\n\nKey:value", "context\n\n"},
		{"tab-separated value", "context\n\nKey:\tvalue", "context\n\n"},
		{"whitespace before colon", "context\n\nKey \t: value", "context\n\n"},
		{"mixed compact trailers", "context\n\nWS-Agent:harness=codex\nCo-Authored-By:Caller <caller@example.com>", "context\n\n"},
		{"url-only final paragraph", "context\n\nhttps://example.com/x", "context\n\nhttps://example.com/x"},
		{"no boundary", "## AI Context\nWS-Agent: example", "## AI Context\nWS-Agent: example"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := stripTrailerBlock(tc.body); got != tc.want {
				t.Fatalf("stripTrailerBlock(%q) = %q, want %q", tc.body, got, tc.want)
			}
		})
	}
}

func TestCommitTrailerQueryAndOpenFollowups(t *testing.T) {
	trailers := []string{
		"WS-Agent: playbook=260101-feat-trailer-only",
		"Co-Authored-By: Caller <caller@example.com>",
		"WS-Agent: playbook=260101-feat-trailer-only\nCo-Authored-By: Caller <caller@example.com>\n continuation",
		"WS-Agent:playbook=260101-feat-trailer-only\nCo-Authored-By:Caller <caller@example.com>",
		"WS-Agent:\tharness=codex\nCo-Authored-By:\tCaller <caller@example.com>",
	}
	for _, trailer := range trailers {
		for _, body := range []string{
			"## AI Context\n\nKeep rationale.",
			"## Ticket Updates\n\nKeep ticket context.",
			"## AI Context\n- Keep rationale.\n\n## Follow-ups\n",
			"## AI Context\n- Keep rationale.\n\n## Resolves\n",
			"",
		} {
			t.Run(trailer+"/"+body, func(t *testing.T) {
				// Compare with the same body before trailers, including stems.
				c := rawCommit{hash: "fixture", body: body}
				want := commitRecords(c)
				c.body = strings.TrimRight(body, "\n") + "\n\n" + trailer + "\n\n"
				if body == "" {
					c.body = trailer + "\n\n" // git log %b omits the subject.
				}
				if got := commitRecords(c); !reflect.DeepEqual(got, want) {
					t.Fatalf("trailer changed rationale: got %+v, want %+v", got, want)
				}
				followups, resolves := commitFollowups(c.body)
				if len(followups) != 0 || len(resolves) != 0 {
					t.Fatalf("trailer became followups=%+v resolves=%v", followups, resolves)
				}
				root := initRepo(t)
				commitFixture(t, root, "2026-10-01", map[string]string{"a.txt": "a"}, "subject\n\n"+c.body)
				result := query(t, root, Options{})
				if totalRecords(result) != len(want) {
					t.Fatalf("Query returned trailer records: %+v", result)
				}
				for _, thread := range result.Threads {
					if thread.Stem == "260101-feat-trailer-only" {
						t.Fatalf("trailer leaked into stem extraction: %+v", thread)
					}
					for _, record := range thread.Records {
						if strings.Contains(record.Text, "WS-Agent:") || strings.Contains(record.Text, "Co-Authored-By:") {
							t.Fatalf("trailer record: %+v", record)
						}
					}
				}
				if got := openFollowups(t, root, FollowupOptions{}); len(got.Followups) != 0 || got.ScannedCommits != 1 {
					t.Fatalf("OpenFollowups = %+v", got)
				}
			})
		}
	}
}

func TestCommitTrailerPreservesExistingSections(t *testing.T) {
	body := "## AI Context\n- Preserve rationale: including colons.\n\n## Follow-ups\n- minor/review still-open: Keep content.\n\n## Resolves\n- already-done\n"
	withTrailer := body + "\nWS-Agent: harness=codex\nCo-Authored-By: Caller\n"
	wantF, wantR := commitFollowups(body)
	gotF, gotR := commitFollowups(withTrailer)
	if !reflect.DeepEqual(gotF, wantF) || !reflect.DeepEqual(gotR, wantR) || len(gotF) != 1 || len(gotR) != 1 {
		t.Fatalf("existing sections changed: followups=%+v resolves=%v", gotF, gotR)
	}
	root := initRepo(t)
	commitFixture(t, root, "2026-10-01", map[string]string{"a.txt": "a"}, "subject\n\n"+withTrailer)
	got, err := OpenFollowups(context.Background(), wsgit.ExecRunner{}, root, FollowupOptions{})
	if err != nil || len(got.Followups) != 1 || got.Followups[0].ID != "still-open" {
		t.Fatalf("OpenFollowups = %+v, %v", got, err)
	}
}

func TestTrailerBoundaryLeavesTicketResultsUnchanged(t *testing.T) {
	root := initRepo(t)
	commitFixture(t, root, "2026-10-01", map[string]string{"a.txt": "a"}, "subject")
	writeFile(t, root, "ai-docs/tickets/.done/260101-feat-example.md",
		"---\ntitle: Example\n---\n\n## Phases\n\n### Phase 1: Example\n\n### Result\n\nCompleted implementation.\n\nVerification: passed\nKey: value\n")
	result := query(t, root, Options{Kinds: []string{"ticket"}})
	texts := allRecordTexts(result)
	if totalRecords(result) != 2 || !texts["Completed implementation."] || !texts["Verification: passed Key: value"] {
		t.Fatalf("ticket result truncated: %+v", result)
	}
}

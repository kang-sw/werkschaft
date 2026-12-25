package mcp

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdoc"
)

func TestTicketQueryProjectionAllowlist(t *testing.T) {
	t.Parallel()

	typ := reflect.TypeOf(wsdoc.TicketInfo{})
	keys := map[string]bool{}
	for i := 0; i < typ.NumField(); i++ {
		keys[strings.Split(typ.Field(i).Tag.Get("json"), ",")[0]] = true
	}
	// JSON-row-only keys are TicketInfo fields that are deliberately not
	// projectable; every other key must be on the allowlist.
	for _, key := range ticketQueryJSONOnlyFields {
		if !keys[key] {
			t.Fatalf("JSON-only key %q is not a TicketInfo field", key)
		}
		delete(keys, key)
	}
	if len(keys) != len(ticketQueryAllowedFields) {
		t.Fatal("TicketInfo allowlist drift")
	}
	for _, key := range ticketQueryAllowedFields {
		if !keys[key] {
			t.Fatal(key)
		}
	}
}

func TestTicketsQueryFields(t *testing.T) {
	t.Parallel()
	useLeadProfile(t)
	root := t.TempDir()
	mustWrite(t, root, "ai-docs/tickets/todo/260101-feat-projection.md", "---\ntitle: Projection\n---\n# Projection\n")
	initGit(t, root)
	for _, point := range []bool{false, true} {
		args := map[string]any{"format": "JSON"}
		if point {
			args["ticket_stem"] = "260101-feat-projection"
		}
		original := callScopedTool(t, root, 1, "tickets.query", args)
		args["fields"] = []string{}
		if got := callScopedTool(t, root, 2, "tickets.query", args); got != original {
			t.Fatalf("empty fields changed legacy JSON: %s / %s", got, original)
		}
		args["fields"] = []string{"stem", "result_present", "title", "parent", "stem"}
		got := callScopedTool(t, root, 3, "tickets.query", args)
		var row map[string]any
		if point {
			if err := json.Unmarshal([]byte(got), &row); err != nil {
				t.Fatal(err, got)
			}
		} else {
			var rows []map[string]any
			if err := json.Unmarshal([]byte(got), &rows); err != nil || len(rows) != 1 {
				t.Fatal(err, got)
			}
			row = rows[0]
		}
		if len(row) != 3 || row["stem"] != "260101-feat-projection" || row["title"] != "Projection" || row["result_present"] != false {
			t.Fatalf("projection: %s", got)
		}
	}
	for _, field := range []string{"bogus", "", " "} {
		got := callScopedTool(t, root, 4, "tickets.query", map[string]any{"format": "json", "fields": []string{field}})
		if !strings.Contains(got, "allowed keys: stem, path") {
			t.Fatal(got)
		}
	}
	for _, format := range []string{"", "text"} {
		got := callScopedTool(t, root, 5, "tickets.query", map[string]any{"format": format, "fields": []string{"stem"}})
		if !strings.Contains(got, "requires format") {
			t.Fatal(got)
		}
	}
	got := callScopedTool(t, root, 6, "tickets.query", map[string]any{"format": "json", "query": "absent", "fields": []string{"stem"}})
	if strings.TrimSpace(got) != "[]" {
		t.Fatal(got)
	}
}

func TestDoUppercaseJSONParsing(t *testing.T) {
	t.Parallel()
	s, key := newParallelDoTestServer(t)
	mustWrite(t, s.root, "ai-docs/tickets/todo/260101-feat-json.md", "---\ntitle: JSON\n---\n")
	for _, format := range []string{"JSON", " Json "} {
		code := "const rows = ws.tickets.query({format: " + strconvQuote(format) + ", fields: ['stem']}); return {array: Array.isArray(rows), count: rows.length};"
		got := doValue(t, runDo(t, s, key, code)).(map[string]any)
		if got["array"] != true || got["count"] != float64(1) {
			t.Fatal(got)
		}
	}
}

func strconvQuote(s string) string { raw, _ := json.Marshal(s); return string(raw) }

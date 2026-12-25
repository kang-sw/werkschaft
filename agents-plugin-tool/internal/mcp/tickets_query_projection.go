package mcp

import (
	"encoding/json"
	"fmt"
	"strings"
)

// ticketQueryJSONOnlyFields are TicketInfo keys deliberately left out of the
// projection allowlist: they ride unprojected JSON rows (omitempty) only. The
// allowlist's text is generated into the tickets.query catalog detail, which is
// hash-pinned, so a new key lands here instead of widening the projection.
var ticketQueryJSONOnlyFields = []string{"promoted"}

// Explicit allowlist: projection never exposes newly added fields implicitly.
var ticketQueryAllowedFields = []string{
	"stem", "path", "status", "title", "parent", "related", "plans", "skeletons",
	"completed", "dropped", "result_present", "unresolved_phases", "phases",
	"matching_snippets", "mentions_ticket_stem", "route_facts_present", "route_facts",
	"hidden", "blocked_by", "dispatch_blocked", "blocked_headings", "assignee",
	"assignee_gate", "ownership",
}

func ticketQueryFields(args map[string]any) ([]string, error) {
	var fields []string
	switch raw := args["fields"].(type) {
	case nil:
	case []string:
		fields = raw
	case []any:
		for _, value := range raw {
			field, ok := value.(string)
			if !ok {
				return nil, fmt.Errorf("tickets.query fields must contain strings")
			}
			fields = append(fields, field)
		}
	default:
		return nil, fmt.Errorf("tickets.query fields must be an array of strings")
	}
	if len(fields) == 0 {
		return nil, nil
	}
	allowed := make(map[string]bool, len(ticketQueryAllowedFields))
	for _, field := range ticketQueryAllowedFields {
		allowed[field] = true
	}
	seen := make(map[string]bool, len(fields))
	unique := make([]string, 0, len(fields))
	for _, field := range fields {
		if !allowed[field] {
			return nil, fmt.Errorf("unknown tickets.query field %q; allowed keys: %s", field, strings.Join(ticketQueryAllowedFields, ", "))
		}
		if !seen[field] {
			unique = append(unique, field)
			seen[field] = true
		}
	}
	if !wantsJSON(args) {
		return nil, fmt.Errorf("tickets.query fields requires format: \"json\"")
	}
	return unique, nil
}

// Only the opt-in path re-encodes the in-memory result. No additional ticket
// reads are needed; serialization preserves optional-key omission and types.
func ticketQueryJSONResponse(id json.RawMessage, result any, fields []string, err error) response {
	if err != nil || len(fields) == 0 {
		return toolJSONResponse(id, result, err)
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return toolJSONResponse(id, nil, err)
	}
	project := func(raw json.RawMessage) (map[string]json.RawMessage, error) {
		var row map[string]json.RawMessage
		if err := json.Unmarshal(raw, &row); err != nil {
			return nil, err
		}
		out := make(map[string]json.RawMessage, len(fields))
		for _, field := range fields {
			if value, ok := row[field]; ok {
				out[field] = value
			}
		}
		return out, nil
	}
	if len(raw) > 0 && raw[0] == '[' {
		var rows []json.RawMessage
		if err := json.Unmarshal(raw, &rows); err != nil {
			return toolJSONResponse(id, nil, err)
		}
		out := make([]map[string]json.RawMessage, 0, len(rows))
		for _, row := range rows {
			projected, err := project(row)
			if err != nil {
				return toolJSONResponse(id, nil, err)
			}
			out = append(out, projected)
		}
		return toolJSONResponse(id, out, nil)
	}
	if string(raw) == "null" {
		return toolJSONResponse(id, result, nil)
	}
	out, err := project(raw)
	return toolJSONResponse(id, out, err)
}

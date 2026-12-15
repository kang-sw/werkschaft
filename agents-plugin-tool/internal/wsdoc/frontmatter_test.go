package wsdoc

import (
	"reflect"
	"testing"
)

func TestCleanScalarAndFrontmatterTitleHashInQuotes(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "double-quoted Korean title with #N",
			raw:  ` "컴포저 긴 붙여넣기 자동 접기(#N 텍스트 참조 배지)"`,
			want: "컴포저 긴 붙여넣기 자동 접기(#N 텍스트 참조 배지)",
		},
		{
			name: "double-quoted with space-hash inside",
			raw:  ` "foo (#1 text ref) #2"`,
			want: "foo (#1 text ref) #2",
		},
		{
			name: "double-quoted with trailing comment",
			raw:  ` "foo (#1 text ref) #2" # trailing comment`,
			want: "foo (#1 text ref) #2",
		},
		{
			name: "double-quoted escaped quote",
			raw:  ` "say \"#1\" ok"`,
			want: `say "#1" ok`,
		},
		{
			name: "single-quoted with space-hash inside",
			raw:  ` 'foo (#1 text ref) #2'`,
			want: "foo (#1 text ref) #2",
		},
		{
			name: "single-quoted with doubled quote and trailing comment",
			raw:  ` 'it''s #1 ref' # trailing comment`,
			want: "it's #1 ref",
		},
		{
			name: "unquoted strips inline comment",
			raw:  ` foo bar # real comment`,
			want: "foo bar",
		},
		{
			name: "unquoted keeps hash without leading space",
			raw:  ` foo#bar`,
			want: "foo#bar",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := cleanScalar(tc.raw); got != tc.want {
				t.Fatalf("cleanScalar(%q) = %q, want %q", tc.raw, got, tc.want)
			}
			doc := "---\ntitle:" + tc.raw + "\n---\n# Body\n"
			fm := frontmatterFromText(doc)
			if got, _ := fm["title"].(string); got != tc.want {
				t.Fatalf("frontmatterFromText title = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParseFlowSequence(t *testing.T) {
	cases := []struct {
		name   string
		raw    string
		want   []string
		wantOK bool
	}{
		{
			name:   "single item",
			raw:    " [stem]",
			want:   []string{"stem"},
			wantOK: true,
		},
		{
			name:   "multi item",
			raw:    " [a, b]",
			want:   []string{"a", "b"},
			wantOK: true,
		},
		{
			name:   "whitespace padded",
			raw:    " [ a , b ] ",
			want:   []string{"a", "b"},
			wantOK: true,
		},
		{
			name:   "quoted items",
			raw:    ` ["a", 'b']`,
			want:   []string{"a", "b"},
			wantOK: true,
		},
		{
			name:   "quoted commas and hash",
			raw:    ` ["a, b", 'c#1']`,
			want:   []string{"a, b", "c#1"},
			wantOK: true,
		},
		{
			name:   "quoted brackets and hash",
			raw:    ` ['c [d]', "e#1"]`,
			want:   []string{"c [d]", "e#1"},
			wantOK: true,
		},
		{
			name:   "quoted escapes",
			raw:    ` ["a\"b\\c", 'd''e']`,
			want:   []string{`a"b\c`, "d'e"},
			wantOK: true,
		},
		{
			name:   "trailing comment",
			raw:    " [a, b] # note",
			want:   []string{"a", "b"},
			wantOK: true,
		},
		{
			name:   "trailing comma",
			raw:    " [a, ]",
			want:   []string{"a"},
			wantOK: true,
		},
		{
			name:   "empty sequence",
			raw:    " []",
			want:   []string{},
			wantOK: true,
		},
		{
			name:   "whitespace-only empty sequence",
			raw:    " [   ]",
			want:   []string{},
			wantOK: true,
		},
		{
			name:   "double-quoted bracketed scalar",
			raw:    ` "[not-a-list]"`,
			want:   nil,
			wantOK: false,
		},
		{
			name:   "single-quoted bracketed scalar",
			raw:    ` '[not-a-list]'`,
			want:   nil,
			wantOK: false,
		},
		{
			name:   "bracket prefix with trailing text",
			raw:    " [WIP] title",
			want:   nil,
			wantOK: false,
		},
		{
			name:   "hash without preceding whitespace after bracket",
			raw:    " [a, b]#note",
			want:   nil,
			wantOK: false,
		},
		{
			name:   "unclosed bracket",
			raw:    " [stem",
			want:   nil,
			wantOK: false,
		},
		{
			name:   "unclosed quote inside bracket",
			raw:    ` ["a, b]`,
			want:   nil,
			wantOK: false,
		},
		{
			name:   "nested opening bracket",
			raw:    " [[a]]",
			want:   nil,
			wantOK: false,
		},
		{
			name:   "nested element bracket",
			raw:    " [a, [b]]",
			want:   nil,
			wantOK: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := parseFlowSequence(tc.raw)
			if ok != tc.wantOK {
				t.Fatalf("parseFlowSequence(%q) ok = %v, want %v (got=%#v)", tc.raw, ok, tc.wantOK, got)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("parseFlowSequence(%q) = %#v, want %#v", tc.raw, got, tc.want)
			}
		})
	}
}

func TestFrontmatterFlowSequences(t *testing.T) {
	cases := []struct {
		name string
		key  string
		raw  string
		want any
	}{
		{
			name: "single item",
			key:  "blocked-by",
			raw:  " [stem]",
			want: []string{"stem"},
		},
		{
			name: "multi item",
			key:  "blocked-by",
			raw:  " [a, b]",
			want: []string{"a", "b"},
		},
		{
			name: "whitespace padded",
			key:  "related",
			raw:  " [ a , b ]",
			want: []string{"a", "b"},
		},
		{
			name: "quoted items",
			key:  "plans",
			raw:  ` ["a", 'b']`,
			want: []string{"a", "b"},
		},
		{
			name: "quoted comma and hash",
			key:  "plans",
			raw:  ` ["a, b", 'c#1']`,
			want: []string{"a, b", "c#1"},
		},
		{
			name: "quoted brackets and hash",
			key:  "plans",
			raw:  ` ['c [d]', "e#1"]`,
			want: []string{"c [d]", "e#1"},
		},
		{
			name: "trailing comment",
			key:  "blocked-by",
			raw:  " [a, b] # note",
			want: []string{"a", "b"},
		},
		{
			name: "trailing comma",
			key:  "blocked-by",
			raw:  " [a, ]",
			want: []string{"a"},
		},
		{
			name: "empty sequence yields empty map",
			key:  "blocked-by",
			raw:  " []",
			want: map[string]string{},
		},
		{
			name: "whitespace empty sequence yields empty map",
			key:  "blocked-by",
			raw:  " [   ]",
			want: map[string]string{},
		},
		{
			name: "double-quoted literal stays string",
			key:  "title",
			raw:  ` "[not-a-list]"`,
			want: "[not-a-list]",
		},
		{
			name: "single-quoted literal stays string",
			key:  "title",
			raw:  ` '[not-a-list]'`,
			want: "[not-a-list]",
		},
		{
			name: "WIP prefix stays string",
			key:  "title",
			raw:  " [WIP] title",
			want: "[WIP] title",
		},
		{
			name: "unclosed bracket stays string",
			key:  "blocked-by",
			raw:  " [stem",
			want: "[stem",
		},
		{
			name: "nested bracket stays string",
			key:  "blocked-by",
			raw:  " [[a]]",
			want: "[[a]]",
		},
		{
			name: "nested element bracket stays string",
			key:  "blocked-by",
			raw:  " [a, [b]]",
			want: "[a, [b]]",
		},
		{
			name: "key-agnostic unquoted title becomes slice",
			key:  "title",
			raw:  " [Draft]",
			want: []string{"Draft"},
		},
		{
			name: "key-agnostic unquoted parent becomes slice",
			key:  "parent",
			raw:  " [stem]",
			want: []string{"stem"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := "---\n" + tc.key + ":" + tc.raw + "\n---\n# Body\n"
			fm := frontmatterFromText(doc)
			got := fm[tc.key]
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("frontmatterFromText(%q)[%q] = %#v (%T), want %#v (%T)", tc.raw, tc.key, got, got, tc.want, tc.want)
			}
		})
	}

	t.Run("element cleaning pin blocked-by quoted space-hash", func(t *testing.T) {
		doc := "---\nblocked-by: [\"a #b\"]\n---\n# Body\n"
		fm := frontmatterFromText(doc)
		wantFM := []string{"a #b"}
		if !reflect.DeepEqual(fm["blocked-by"], wantFM) {
			t.Fatalf("fm[blocked-by] = %#v, want %#v", fm["blocked-by"], wantFM)
		}
		wantEntries := []string{"a"}
		if got := blockedByEntries(fm["blocked-by"]); !reflect.DeepEqual(got, wantEntries) {
			t.Fatalf("blockedByEntries(fm[blocked-by]) = %#v, want %#v", got, wantEntries)
		}
	})
}

func TestReadTicketFromBytesFlowSequences(t *testing.T) {
	doc := `---
title: "[not-a-list] Ticket"
blocked-by: [260101-feat-a, 260102-fix-b#phase2] # prereqs
related: [260103-chore-c, "260104-refactor-d: follow-up"]
plans: [ "ai-docs/plans/plan-a.md" , 'ai-docs/plans/plan-b.md' ]
assignee: [alice@example.com, bob@example.com]
---

# Body
`
	info := readTicketFromBytes("ai-docs/tickets/ready/260105-feat-target.md", "ready", doc)
	if info.Title != "[not-a-list] Ticket" {
		t.Fatalf("Title = %q, want %q", info.Title, "[not-a-list] Ticket")
	}
	wantBlockedBy := []string{"260101-feat-a", "260102-fix-b#phase2"}
	if !reflect.DeepEqual(info.BlockedBy, wantBlockedBy) {
		t.Fatalf("BlockedBy = %#v, want %#v", info.BlockedBy, wantBlockedBy)
	}
	wantRelated := map[string]string{
		"260103-chore-c":    "",
		"260104-refactor-d": "follow-up",
	}
	if !reflect.DeepEqual(info.Related, wantRelated) {
		t.Fatalf("Related = %#v, want %#v", info.Related, wantRelated)
	}
	wantPlans := []string{"ai-docs/plans/plan-a.md", "ai-docs/plans/plan-b.md"}
	if !reflect.DeepEqual(info.Plans, wantPlans) {
		t.Fatalf("Plans = %#v, want %#v", info.Plans, wantPlans)
	}
	wantAssignee := []string{"alice@example.com", "bob@example.com"}
	if !reflect.DeepEqual(info.Assignee, wantAssignee) {
		t.Fatalf("Assignee = %#v, want %#v", info.Assignee, wantAssignee)
	}
}

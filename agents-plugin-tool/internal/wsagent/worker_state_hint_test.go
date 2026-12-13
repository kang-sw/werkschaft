package wsagent

import (
	"slices"
	"strings"
	"testing"
)

func TestWorkerWorkflowToolsIncludeAgendaList(t *testing.T) {
	if !slices.Contains(workerWorkflowTools, "agenda.list") {
		t.Fatalf("workerWorkflowTools = %v, want agenda.list", workerWorkflowTools)
	}
}

func TestLegacyWorkerPermissionAgendaListStaysReadOnly(t *testing.T) {
	readOnly := Profile{Tools: []string{"read", "grep"}, WSTools: []string{"git.status", "compact", "agenda.list"}}
	if got := legacyWorkerPermission(readOnly); got != PermissionReadOnly {
		t.Fatalf("read tools + agenda.list = %q, want %q", got, PermissionReadOnly)
	}
	writer := Profile{Tools: []string{"read"}, WSTools: []string{"agenda.list", "agenda.set"}}
	if got := legacyWorkerPermission(writer); got != PermissionWorkdirWrite {
		t.Fatalf("agenda.set profile = %q, want %q", got, PermissionWorkdirWrite)
	}
}

func TestCompactionFallbackRestoreNoteWorkerHints(t *testing.T) {
	cases := []struct {
		name    string
		allowed []string
		want    []string
		banned  []string
	}{
		{
			name:    "all readers",
			allowed: []string{"agenda.set", "agenda.list", "todo.list", "todo.read", "note.query"},
			want:    []string{"agenda.list (pass key, or full: true", "todo.list or todo.read", "note.query"},
		},
		{
			name:    "no agenda reader",
			allowed: []string{"agenda.set", "todo.read"},
			want:    []string{"todo.read"},
			banned:  []string{"agenda.list", "note.query", "todo.list"},
		},
		{
			name: "no readers",
			want: []string{"cannot re-read its carried state", "report to your lead"},
			banned: []string{
				"agenda.list", "todo.", "note.query",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := &conv{rec: Record{WSKey: "worker-key"}, workerAllowedTools: tc.allowed}
			got := c.compactionFallbackRestoreNote()
			for _, banned := range append([]string{"workflow_state", "agenda.clear"}, tc.banned...) {
				if strings.Contains(got, banned) {
					t.Fatalf("worker note mentions %q:\n%s", banned, got)
				}
			}
			for _, want := range append([]string{"`worker-key`", "Keep using this same key."}, tc.want...) {
				if !strings.Contains(got, want) {
					t.Fatalf("worker note missing %q:\n%s", want, got)
				}
			}
		})
	}
}

func TestCompactionFallbackRestoreNoteLeadUnchanged(t *testing.T) {
	c := &conv{rec: Record{WSKey: "lead-key", Lead: true}, workerAllowedTools: []string{"agenda.list"}}
	want := "<ws-restore cause=\"compaction\">\nYour ws session key is `lead-key`. Context was compacted. Fresh session state is available through the lead-only ws workflow_state tool. Keep using this same key.\n</ws-restore>\n"
	if got := c.compactionFallbackRestoreNote(); got != want {
		t.Fatalf("lead note = %q, want %q", got, want)
	}
}

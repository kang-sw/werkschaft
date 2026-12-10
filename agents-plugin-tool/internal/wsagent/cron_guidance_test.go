package wsagent

import (
	"os"
	"strings"
	"testing"
)

func TestLeadCronGuidance(t *testing.T) {
	t.Parallel()
	leadPath, err := composeLeadInstructions(
		t.TempDir(),
		Record{WSKey: "pi-lead", Backend: BackendPiRPC, Lead: true},
		"# Workflow Manual",
		"",
		true,
	)
	if err != nil {
		t.Fatalf("compose Pi lead instructions: %v", err)
	}
	lead, err := os.ReadFile(leadPath)
	if err != nil {
		t.Fatalf("read Pi lead instructions: %v", err)
	}
	if !strings.Contains(string(lead), hostedLeadCronGuidance) {
		t.Fatalf("Pi lead instructions missing cron guidance:\n%s", lead)
	}

	workerPath, err := composeInstructions(
		t.TempDir(),
		Record{WSKey: "worker"},
		Profile{},
		PermissionWorkdirWrite,
		"Follow the task.",
		"",
		"",
	)
	if err != nil {
		t.Fatalf("compose worker instructions: %v", err)
	}
	worker, err := os.ReadFile(workerPath)
	if err != nil {
		t.Fatalf("read worker instructions: %v", err)
	}
	if strings.Contains(string(worker), hostedLeadCronGuidance) {
		t.Fatalf("worker instructions leaked lead-only cron guidance:\n%s", worker)
	}
}

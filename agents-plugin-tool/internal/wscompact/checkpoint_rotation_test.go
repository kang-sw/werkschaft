package wscompact

import (
	"strings"
	"testing"
)

func TestWorkerCheckpointRotationConvergence(t *testing.T) {
	for _, n := range []int{1, 3} {
		in := CheckpointInput{WorkerRotation: n, WorkerRotationLimit: 3}
		directive := WorkerConvergenceDirective(n, 3)
		if !strings.Contains(BuildCheckpoint(in), directive) || !strings.Contains(directive, "report retained findings") {
			t.Fatal(BuildCheckpoint(in))
		}
		in.Lead = true
		if strings.Contains(BuildCheckpoint(in), directive) {
			t.Fatal("worker directive leaked to lead")
		}
	}
	if WorkerConvergenceDirective(0, 3) != "" || WorkerConvergenceDirective(1, 0) != "" {
		t.Fatal("zero counters emitted guidance")
	}
	if strings.Contains(BuildCheckpoint(CheckpointInput{}), "Worker rotation") {
		t.Fatal("legacy checkpoint changed")
	}
}

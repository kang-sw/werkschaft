package wsledger

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"testing"
)

type inputRecorder struct {
	ledgerRunner
	inputCalls, directUpdates int
}

func (r *inputRecorder) RunGit(ctx context.Context, root string, args ...string) ([]byte, error) {
	if slices.Contains(args, "update-ref") {
		r.directUpdates++
	}
	return r.ledgerRunner.RunGit(ctx, root, args...)
}
func (r *inputRecorder) RunGitInput(ctx context.Context, root string, input []byte, args ...string) ([]byte, error) {
	r.inputCalls++
	return r.ledgerRunner.RunGitInput(ctx, root, input, args...)
}
func TestBatchedRefsAtomicAndSnapshotCoherent(t *testing.T) {
	w := newWorld(t)
	l := w.create("ada", "c1")
	defer l.Close()
	r := &inputRecorder{ledgerRunner: l.git.runner.(ledgerRunner)}
	l.git.runner = r
	ctx, err := l.refSnapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	oid := refTip(t, l, l.ownRef())
	var updates []refUpdate
	for i := range 8 {
		updates = append(updates, refUpdate{ref: claimRef(fmt.Sprintf("m%d", i)), oid: oid, check: true})
	}
	if err := l.git.updateRefs(ctx, updates); err != nil {
		t.Fatal(err)
	}
	if r.inputCalls != 1 || r.directUpdates != 0 {
		t.Fatalf("input=%d direct=%d", r.inputCalls, r.directUpdates)
	}
	for _, u := range updates {
		refs, err := l.git.listRefs(ctx, u.ref)
		if err != nil || refs[u.ref] != oid {
			t.Fatalf("snapshot ref %s=%v, %v", u.ref, refs, err)
		}
	}
	before := maps.Clone(ctx.Value(refSnapshotKey{}).(map[string]string))
	single := context.WithValue(context.Background(), refSnapshotKey{}, map[string]string{})
	for _, u := range updates {
		if _, err := l.git.run(single, "update-ref", u.ref, u.oid); err != nil {
			t.Fatal(err)
		}
	}
	for _, u := range updates {
		if single.Value(refSnapshotKey{}).(map[string]string)[u.ref] != before[u.ref] {
			t.Fatal("batch snapshot differs from single writes")
		}
	}
	invalid := []refUpdate{{ref: "refs/heads/tracker/claims/new", oid: oid, check: true}, updates[0]}
	if err := l.git.updateRefs(ctx, invalid); err == nil {
		t.Fatal("conflicting transaction succeeded")
	}
	after, err := l.git.listRefs(context.Background(), "refs/heads/")
	if err != nil {
		t.Fatal(err)
	}
	if after[invalid[0].ref] != "" || !maps.Equal(before, ctx.Value(refSnapshotKey{}).(map[string]string)) {
		t.Fatal("failed transaction changed refs or snapshot")
	}
}
func TestAbsorbBatchesLocalAndKnownWrites(t *testing.T) {
	w := newWorld(t)
	l := w.create("ada", "c1")
	defer l.Close()
	ctx := context.Background()
	oid := refTip(t, l, l.ownRef())
	for i := range 8 {
		ref := claimRef(fmt.Sprintf("m%d", i))
		if _, err := l.git.run(ctx, "update-ref", snapRef(ref), oid); err != nil {
			t.Fatal(err)
		}
	}
	r := &inputRecorder{ledgerRunner: l.git.runner.(ledgerRunner)}
	l.git.runner = r
	ctx, err := l.refSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.absorbRemote(ctx); err != nil {
		t.Fatal(err)
	}
	if r.inputCalls != 1 || r.directUpdates != 0 {
		t.Fatalf("8 absorbed refs: input=%d direct=%d", r.inputCalls, r.directUpdates)
	}
	for i := range 8 {
		ref := claimRef(fmt.Sprintf("m%d", i))
		for _, name := range []string{ref, knownRef(ref)} {
			refs, err := l.git.listRefs(context.Background(), name)
			if err != nil || refs[name] != oid {
				t.Fatalf("ref %s=%v %v", name, refs, err)
			}
		}
	}
}

func TestRegistrationRetainsInputRunnerCapability(t *testing.T) {
	w := newWorld(t)
	remote := w.newRemote("r")
	normalized, err := w.remoteOpts("ada", "c1").normalize()
	if err != nil {
		t.Fatal(err)
	}
	recorder := &inputRecorder{ledgerRunner: normalized.Runner.(ledgerRunner)}
	normalized.Runner = recorder
	var commands int
	ctx := WithRegistrationObserver(context.Background(), func(m RegistrationMetric) { commands += m.GitCommands })
	l, err := Register(ctx, normalized, remote)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if recorder.inputCalls == 0 || commands <= recorder.inputCalls {
		t.Fatalf("input=%d commands=%d", recorder.inputCalls, commands)
	}
}

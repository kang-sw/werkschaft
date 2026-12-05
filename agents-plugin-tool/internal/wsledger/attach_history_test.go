package wsledger

import (
	"context"
	"fmt"
	"reflect"
	"testing"
)

func TestBatchAttachmentHistoryMatchesFirstParentWalks(t *testing.T) {
	w := newWorld(t)
	l := w.create("ada", "c1")
	defer l.Close()
	ctx := context.Background()
	refs := map[string]string{}
	expected := map[string][]*attachCommit{}
	for i := range 8 {
		ref := attachRef(fmt.Sprintf("m%d", i), "c1")
		oid := forgeAttach(t, l, ref, "", map[string]string{attachPath(blob(fmt.Sprint(i)).OID): fmt.Sprint(i)}, l)
		refs[ref] = oid
		commits, err := l.git.attachCommits(ctx, oid, "")
		if err != nil {
			t.Fatal(err)
		}
		expected[ref] = commits
	}
	r := &historyRecorder{inner: l.git.runner}
	l.git.runner = r
	ctx, err := l.refSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	before := r.total
	if err := l.loadAttachRefs(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if got := r.total - before; got != 2 {
		t.Fatalf("8 attachment refs use %d commands, want 2 (old: 8)", got)
	}
	for ref, want := range expected {
		if !reflect.DeepEqual(l.attach[ref].commits, want) {
			t.Fatalf("ref %s differs from first-parent traversal", ref)
		}
	}
	before = r.total
	if err := l.loadAttachRefs(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if r.total != before {
		t.Fatal("unchanged attachment refs launched Git")
	}
	ref := attachRef("m0", "c1")
	old := refs[ref]
	tip := forgeAttach(t, l, ref, old, map[string]string{attachPath(blob("append").OID): "append"}, l)
	full, err := l.git.attachCommits(context.Background(), tip, "")
	if err != nil {
		t.Fatal(err)
	}
	ctx, err = l.refSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	r.failPatch = true
	beforeTip := l.attach[ref].tip
	if err := l.loadAttachRefs(ctx, ""); err == nil {
		t.Fatal("injected history read succeeded")
	}
	if l.attach[ref].tip != beforeTip {
		t.Fatal("failed history read advanced cached tip")
	}
	r.failPatch = false
	if err := l.loadAttachRefs(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(l.attach[ref].commits, full) {
		t.Fatal("warm append differs from full traversal")
	}
	// Rewinds must rebuild rather than append the old chain.
	if _, err := l.git.run(ctx, "update-ref", ref, old); err != nil {
		t.Fatal(err)
	}
	if err := l.loadAttachRefs(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(l.attach[ref].commits, expected[ref]) {
		t.Fatal("rewind differs from first-parent traversal")
	}
}

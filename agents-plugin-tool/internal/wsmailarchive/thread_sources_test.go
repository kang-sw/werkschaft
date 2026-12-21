package wsmailarchive

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

func sourceFolderIDs(t *testing.T, s *Store, inReplyTo, replyThreadID string) []string {
	t.Helper()
	folders, err := s.SourceFoldersByReply(context.Background(), "p1", "w1", inReplyTo, replyThreadID)
	if err != nil {
		t.Fatalf("SourceFoldersByReply(%q, %q): %v", inReplyTo, replyThreadID, err)
	}
	out := make([]string, 0, len(folders))
	for _, folder := range folders {
		if folder.PluginID != "p1" || folder.WorkspaceExtID != "w1" {
			t.Fatalf("folder scope widened: %+v", folder)
		}
		out = append(out, folder.FolderExtID)
	}
	return out
}

func wantSourceFolders(t *testing.T, s *Store, inReplyTo, replyThreadID string, want []string) {
	t.Helper()
	got := sourceFolderIDs(t, s, inReplyTo, replyThreadID)
	if !equalStrings(got, want) {
		t.Fatalf("SourceFoldersByReply(%q, %q) = %v, want %v", inReplyTo, replyThreadID, got, want)
	}
}

// Cross-folder inferred threads: a fallback reply chain and explicit
// children of a root that itself lacks thread_root_id must contribute
// every folder, whichever reference (parent, thread, or both) is used.
func TestSourceFoldersByReplyCrossFolderFallbackAndExplicitChildren(t *testing.T) {
	s := openTestStore(t)

	root := threadTestMessage("root", "inbox", 1000)
	putThreadMessage(t, s, root)
	fbReply := threadTestMessage("fb-reply", "denied", 2000)
	fbReply.InReplyTo = "root"
	putThreadMessage(t, s, fbReply)
	fbChild := threadTestMessage("fb-child", "sent", 3000)
	fbChild.InReplyTo = "fb-reply"
	putThreadMessage(t, s, fbChild)
	// Explicit child of the root: the root carries no thread_root_id.
	expChild := threadTestMessage("exp-child", "project", 4000)
	expChild.ThreadRootID = "root"
	putThreadMessage(t, s, expChild)
	// Fallback grandchild through the explicit child.
	expGrandchild := threadTestMessage("exp-gc", "vault", 5000)
	expGrandchild.InReplyTo = "exp-child"
	putThreadMessage(t, s, expGrandchild)

	want := []string{"denied", "inbox", "project", "sent", "vault"}
	wantSourceFolders(t, s, "root", "", want)
	wantSourceFolders(t, s, "fb-child", "", want)
	wantSourceFolders(t, s, "exp-child", "", want)
	wantSourceFolders(t, s, "", "root", want)
	// Same-ID scopes: parent and thread reference name the same
	// message/root; folders de-duplicate, never double-count.
	wantSourceFolders(t, s, "root", "root", want)
	wantSourceFolders(t, s, "exp-child", "root", want)
}

// Missing inputs fail closed on either supplied reference, even when
// the other resolves; a thread that exists only as an explicit root or
// as a missing-parent root still resolves on its own.
func TestSourceFoldersByReplyMissingFailsClosed(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	root := threadTestMessage("root", "inbox", 1000)
	root.ThreadRootID = "rt-1"
	putThreadMessage(t, s, root)
	member := threadTestMessage("member", "sent", 2000)
	member.ThreadRootID = "rt-1"
	putThreadMessage(t, s, member)
	// Explicit thread with no message carrying the root ID.
	orphanRootMember := threadTestMessage("gr-member", "archive", 3000)
	orphanRootMember.ThreadRootID = "ghostroot"
	putThreadMessage(t, s, orphanRootMember)
	// Missing-parent inferred thread across two folders.
	op1 := threadTestMessage("op-1", "alpha", 4000)
	op1.InReplyTo = "ghost-parent"
	putThreadMessage(t, s, op1)
	op2 := threadTestMessage("op-2", "beta", 5000)
	op2.InReplyTo = "op-1"
	putThreadMessage(t, s, op2)
	// Cycle across folders plus a feeder child.
	cyA := threadTestMessage("cy-a", "inbox", 6000)
	cyA.InReplyTo = "cy-b"
	putThreadMessage(t, s, cyA)
	cyB := threadTestMessage("cy-b", "denied", 7000)
	cyB.InReplyTo = "cy-a"
	putThreadMessage(t, s, cyB)
	cyC := threadTestMessage("cy-c", "sent", 8000)
	cyC.InReplyTo = "cy-a"
	putThreadMessage(t, s, cyC)

	missing := []struct{ parent, thread string }{
		{"ghost", "rt-1"},          // parent missing, thread resolves
		{"root", "no-such"},        // thread missing, parent resolves
		{"no-such", ""},            // parent only, missing
		{"", "no-such"},            // thread only, missing
		{"ghostroot", "ghostroot"}, // same ID: parent message missing though explicit thread exists
		{"   ", "rt-1"},            // blank-but-supplied parent, thread resolves
		{"root", " \t"},            // parent resolves, blank-but-supplied thread
		{"   ", ""},                // blank-but-supplied parent only
		{"", "  "},                 // blank-but-supplied thread only
	}
	for _, tc := range missing {
		if _, err := s.SourceFoldersByReply(ctx, "p1", "w1", tc.parent, tc.thread); !errors.Is(err, ErrInvalidThreadQuery) {
			t.Fatalf("SourceFoldersByReply(%q, %q) err = %v, want ErrInvalidThreadQuery", tc.parent, tc.thread, err)
		}
	}

	// Thread-only references that resolve without a root message.
	wantSourceFolders(t, s, "", "ghostroot", []string{"archive"})
	wantSourceFolders(t, s, "", "ghost-parent", []string{"alpha", "beta"})
	wantSourceFolders(t, s, "op-1", "", []string{"alpha", "beta"})
	wantSourceFolders(t, s, "op-2", "ghost-parent", []string{"alpha", "beta"})
	// Cycle members and their feeder share one inferred thread.
	wantSourceFolders(t, s, "cy-a", "", []string{"denied", "inbox", "sent"})
	wantSourceFolders(t, s, "cy-c", "", []string{"denied", "inbox", "sent"})
}

// TestSourceFoldersAndDetailLargeLinkedChain pushes a linked fallback
// chain longer than one temp-map batch (320 replies rotating across
// three folders) through detail and source lookups: the mapped
// membership must stay exact — detail returns only the requested
// folder's members oldest-first, source folders cover every folder
// the chain touches, and unrelated missing-parent noise in the same
// folder neither joins the chain nor widens its scope.
func TestSourceFoldersAndDetailLargeLinkedChain(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	folders := []string{"inbox", "denied", "sent"}
	const chainLen = 320
	chainID := func(i int) string { return fmt.Sprintf("chain-%03d", i) }
	for i := 0; i < chainLen; i++ {
		m := threadTestMessage(chainID(i), folders[i%len(folders)], int64(1000+i*1000))
		if i > 0 {
			m.InReplyTo = chainID(i - 1)
		}
		putThreadMessage(t, s, m)
	}
	// Unrelated linked noise in the detail folder.
	for i := 0; i < 30; i++ {
		noise := threadTestMessage(fmt.Sprintf("chain-noise-%02d", i), "inbox", int64(500000+i*1000))
		noise.InReplyTo = "chain-ghost"
		putThreadMessage(t, s, noise)
	}

	wantInbox := make([]string, 0, chainLen/len(folders)+1)
	for i := 0; i < chainLen; i += len(folders) {
		wantInbox = append(wantInbox, chainID(i))
	}
	q := ThreadQuery{PluginID: "p1", WorkspaceExtID: "w1", FolderExtID: "inbox"}
	msgs, err := s.GetThreadMessages(ctx, q, "chain-000")
	if err != nil {
		t.Fatalf("GetThreadMessages chain: %v", err)
	}
	gotIDs := make([]string, 0, len(msgs))
	for _, m := range msgs {
		gotIDs = append(gotIDs, m.ExtMsgID)
	}
	if !equalStrings(gotIDs, wantInbox) {
		t.Fatalf("chain inbox detail = %d msgs %v..., want %d msgs %v...", len(gotIDs), gotIDs[:min(3, len(gotIDs))], len(wantInbox), wantInbox[:3])
	}

	// The noise forms its own missing-parent thread, inbox-only.
	noiseMsgs, err := s.GetThreadMessages(ctx, q, "chain-ghost")
	if err != nil || len(noiseMsgs) != 30 {
		t.Fatalf("noise detail = %d msgs, %v; want 30", len(noiseMsgs), err)
	}

	wantFolders := []string{"denied", "inbox", "sent"}
	wantSourceFolders(t, s, chainID(chainLen-1), "", wantFolders)
	wantSourceFolders(t, s, "", chainID(0), wantFolders)
	wantSourceFolders(t, s, chainID(chainLen/2), chainID(0), wantFolders)
}

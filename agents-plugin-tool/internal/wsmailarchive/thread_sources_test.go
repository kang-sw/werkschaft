package wsmailarchive

import (
	"context"
	"errors"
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

package wscompact

import (
	"strings"
	"testing"
)

func TestRestoreInlineDialogMail(t *testing.T) {
	for _, large := range []bool{false, true} {
		body := "first report"
		if large {
			body += strings.Repeat("日本語🙂 result\n", 500)
		}
		items := restorePair(body)
		items = append(items, DialogItem{Kind: DialogAssistant, Text: "between reports"},
			DialogItem{Kind: DialogWake, Cause: "mail", Text: restoreEnvelope("id:other", "second report", restoreMailAt)})
		dialog := BuildDialog("", items, DialogBytes)
		preview := body
		if large {
			preview = BoundedText(body, 700) + "\n[truncated; call mailbox.read(id: \"full-history-id\") for full body]"
		}
		recent := restoreRecent("full-history-id", "id:peer", preview, restoreMailAt, body)
		p := new(MailProjection)
		got := p.ProjectRestore(recent+dialog, "compaction")
		if strings.Contains(got, "<recent-mail>") || strings.Count(got, "first report") != 1 ||
			strings.Index(got, "first report") > strings.Index(got, "between reports") ||
			strings.Index(got, "between reports") > strings.Index(got, "second report") {
			t.Fatal("inline chronology or omission failed", got)
		}
		assertRestoreMailBounds(t, got)
		outside := restoreRecent("outside-id", "id:older", "older report", restoreMailAt, "older report")
		_, outsideEntries, _ := strings.Cut(outside, "<recent-mail>\n")
		outsideEntries, _, _ = strings.Cut(outsideEntries, "</recent-mail>")
		mixed := strings.Replace(recent, "</recent-mail>", outsideEntries+"</recent-mail>", 1)
		mixed = p.ProjectRestore(mixed+dialog, "compaction")
		if strings.Count(mixed, "first report") != 1 || !strings.Contains(mixed, "- id=outside-id ") ||
			strings.Contains(mixed, "- id=full-history-id ") {
			t.Fatal("mixed inside/outside mail projection failed", mixed)
		}
		if large && !strings.Contains(got, "mailbox.read") {
			t.Fatal("missing full body hint")
		}
		if p.ProjectRestore(got, "compaction") != got {
			t.Fatal("not idempotent")
		}
		// A later retained reference must follow the promoted dialog body.
		_, label, _ := strings.Cut(got, "[mail-body ")
		id, _, _ := strings.Cut(label, " ")
		later := "<wake cause=\"mail\">\n" + restoreEnvelope("id:peer",
			"[mail-ref "+id+" at recent-mail]", restoreMailAt) + "\n</wake>\n"
		repeated := p.ProjectRestore(strings.Replace(got, "</dialog>", later+"</dialog>", 1), "compaction")
		if strings.Contains(repeated, "at recent-mail]") || strings.Count(repeated, "first report") != 1 {
			t.Fatal("later reference did not follow dialog canonical body", repeated)
		}
		assertMailReferences(t, repeated)
		t.Logf("large=%t: prior=%d bytes inline=%d bytes", large, len(p.Project(recent+dialog)), len(got))
		live := restoreEnvelope("id:peer", body, restoreMailAt)
		final := p.Project(got + "\n" + live)
		if strings.Count(final, "first report") != 1 || !strings.Contains(final, "at triggering-mail]") {
			t.Fatal("triggering mail duplicated", final)
		}
		assertMailReferences(t, final)
	}
}

func TestRestoreInlineDialogWindowAndRestart(t *testing.T) {
	body := "outside window report"
	recent := restoreRecent("full-history-id", "id:peer", body, restoreMailAt, body)
	p := new(MailProjection)
	restart := "<ws-restore cause=\"restart\">\n" + recent + "</ws-restore>\n"
	if p.ProjectRestore(restart, "restart") != p.Project(restart) {
		t.Fatal("restart changed")
	}
	nativeDialog := BuildDialog("", restorePair(body), DialogBytes)
	withDialog := restart + nativeDialog
	if !strings.Contains(nativeDialog, body) {
		t.Fatal("missing body-bearing wake")
	}
	nativeRestart := p.ProjectRestore(withDialog, "restart")
	if nativeRestart != p.Project(withDialog) || !strings.Contains(nativeRestart, "<recent-mail>") {
		t.Fatal("restart with native-session dialog changed", nativeRestart)
	}
	assertMailReferences(t, nativeRestart)
	items := restorePair(body)
	for i := 0; i < 40; i++ {
		items = append(items, DialogItem{Kind: DialogUser, Text: strings.Repeat("later activity ", 200)})
	}
	dialog := BuildDialog("", items, DialogBytes)
	if strings.Contains(dialog, "outside window report") {
		t.Fatal("fixture did not evict wake")
	}
	got := p.ProjectRestore(recent+dialog, "compaction")
	if !strings.Contains(got, "<recent-mail>") || strings.Count(got, body) != 1 {
		t.Fatal("outside mail lost", got)
	}
	assertRestoreMailBounds(t, got)
}

// A checkpoint can already contain references from BuildDialog's projection.
// Such a wake cannot replace recent-mail without relocating and rebudgeting a body.
func TestRestoreInlineDialogProjectedReferenceFallback(t *testing.T) {
	body := "projected report"
	items := restorePair(body)
	items[0].Text = body
	items[0].Title = "receipt"
	dialog := BuildDialog("", items, DialogBytes)
	if !strings.Contains(dialog, "[mail-ref ") {
		t.Fatal("fixture did not project the body-bearing receipt")
	}
	recent := restoreRecent("full-history-id", "id:peer", body, restoreMailAt, body)
	p := new(MailProjection)
	got := p.ProjectRestore(recent+dialog, "compaction")
	if !strings.Contains(got, "<recent-mail>") || strings.Count(got, body) != 1 {
		t.Fatal("reference fallback lost or duplicated body", got)
	}
	assertMailReferences(t, got)
	if p.ProjectRestore(got, "compaction") != got {
		t.Fatal("fallback not idempotent")
	}
	final := p.Project(got + "\n" + restoreEnvelope("id:peer", body, restoreMailAt))
	if strings.Count(final, body) != 1 || strings.Contains(final, "at recent-mail]") {
		t.Fatal("fallback failed triggering-mail dedupe", final)
	}
	assertMailReferences(t, final)
	assertRestoreMailBounds(t, got)
}

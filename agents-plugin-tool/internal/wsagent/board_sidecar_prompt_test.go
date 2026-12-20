package wsagent

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsmailbox"
)

func TestBoardSidecarPromptBaseBoundToKeyAndBaseAffine(t *testing.T) {
	const baseA = "executor-v1\x00grammar-v1"
	const baseB = "executor-v2\x00grammar-v1"
	cases := []struct {
		name      string
		base, key string
		wantEmpty bool
	}{
		{"both empty", "", "", true},
		{"empty base", "", "child-a", true},
		{"empty key", baseA, "", true},
		{"normal", baseA, "child-a", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := BoardSidecarPromptBase(tc.base).BoundTo(tc.key)
			if tc.wantEmpty && got != "" {
				t.Fatalf("BoundTo(%q,%q) = %q, want empty", tc.base, tc.key, got)
			}
			if !tc.wantEmpty && (len(got) != 64 || got == tc.base) {
				t.Fatalf("BoundTo(%q,%q) = %q, want a 64-char fingerprint distinct from the base", tc.base, tc.key, got)
			}
		})
	}

	aChild := BoardSidecarPromptBase(baseA).BoundTo("child-a")
	if aChild != BoardSidecarPromptBase(baseA).BoundTo("child-a") {
		t.Fatal("BoundTo is not deterministic for the same base and key")
	}
	if got := BoardSidecarPromptBase(baseA).BoundTo("child-b"); got == aChild {
		t.Fatal("BoundTo ignores the child key: another executor shares the fingerprint")
	}
	if got := BoardSidecarPromptBase(baseB).BoundTo("child-a"); got == aChild {
		t.Fatal("BoundTo ignores the base digest: a prompt change keeps the fingerprint")
	}
	// Length-framed fields cannot be repartitioned into the same fingerprint.
	if BoardSidecarPromptBase("ab").BoundTo("c") == BoardSidecarPromptBase("a").BoundTo("bc") {
		t.Fatal("BoundTo framing lets (base,key) pairs collide across the boundary")
	}
	if BoardSidecarPromptBase(baseA).BoundTo("child-a ") == aChild {
		t.Fatal("BoundTo treats a padded key as the same child")
	}
}

func TestBoardSidecarRecordDigestOmitEmptyAndLegacyRoundTrip(t *testing.T) {
	base := BoardSidecarPromptBase("base-bytes")
	rec := Record{WSKey: "lead", BoardSidecarEnabled: true, BoardSidecarKey: "child-a"}
	raw := mustJSON(t, rec)
	if strings.Contains(string(raw), "board_sidecar_prompt_digest") {
		t.Fatalf("an empty digest must omit its field (T0 omitempty): %s", raw)
	}
	rec.BoardSidecarPromptDigest = base.BoundTo("child-a")
	raw = mustJSON(t, rec)
	if !strings.Contains(string(raw), `"board_sidecar_prompt_digest":"`+rec.BoardSidecarPromptDigest+`"`) {
		t.Fatalf("a stored digest must persist verbatim: %s", raw)
	}

	// Legacy JSON without the field reads as the empty legacy digest.
	var legacyRead Record
	if err := json.Unmarshal([]byte(`{"ws_session_key":"lead","board_sidecar_key":"child-a"}`), &legacyRead); err != nil {
		t.Fatal(err)
	}
	if legacyRead.BoardSidecarPromptDigest != "" {
		t.Fatalf("legacy record acquired digest %q", legacyRead.BoardSidecarPromptDigest)
	}

	// New writer -> old reader: the frozen pre-sidecar codec retains the
	// digest (and the key) as unknown top-level fields across a rewrite.
	var old preSidecarRecord
	if err := json.Unmarshal(raw, &old); err != nil {
		t.Fatal(err)
	}
	if string(old.unknown["board_sidecar_prompt_digest"]) != `"`+rec.BoardSidecarPromptDigest+`"` {
		t.Fatalf("legacy codec dropped the digest: %s", old.unknown["board_sidecar_prompt_digest"])
	}
	old.Label = "old writer"
	rewritten := mustJSON(t, old)
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(rewritten, &fields); err != nil {
		t.Fatal(err)
	}
	if string(fields["board_sidecar_prompt_digest"]) != `"`+rec.BoardSidecarPromptDigest+`"` {
		t.Fatalf("legacy rewrite lost the digest: %s", rewritten)
	}

	// An old writer that changes only the child key retains the unknown
	// digest, but the fingerprint no longer matches the new key: the new
	// binary must reject it (one-time refresh), while the original key
	// still validates against the same digest.
	old.unknown["board_sidecar_key"] = []byte(`"child-b"`)
	var transferred Record
	if err := json.Unmarshal(mustJSON(t, old), &transferred); err != nil {
		t.Fatal(err)
	}
	if transferred.BoardSidecarKey != "child-b" || transferred.BoardSidecarPromptDigest != rec.BoardSidecarPromptDigest {
		t.Fatalf("legacy transfer lost key or digest: %+v", transferred.BoardSidecarKey)
	}
	if transferred.BoardSidecarPromptDigest == base.BoundTo("child-b") {
		t.Fatal("a stale digest transferred by an old writer validates for the new child")
	}
	if transferred.BoardSidecarPromptDigest != base.BoundTo("child-a") {
		t.Fatal("the retained digest no longer names its original child")
	}
}

func TestBoardSidecarBindPromptAtomicNoRestampAndReopen(t *testing.T) {
	h := newLeadHarness(t)
	db, _ := openCutoverTestMeta(t, h.dir)
	const leadKey = "lead-prompt-bind"
	const child = "prompt-child"
	const successor = "prompt-successor"
	id := wsmailbox.ReplyID(leadKey)
	lead := Record{SchemaVersion: 1, Root: h.root, Lead: true, ReplyID: id, WSKey: leadKey,
		Backend: BackendClaude, Profile: LeadProfileClaude, CreatedAt: "2026-12-20T00:00:00Z",
		BoardSidecarEnabled: true}
	snap := seedSQLiteRecords(t, db, map[string][]byte{id: sidecarRow(t, lead)})
	r := startRunnerOverStore(t, h.opts, db, snap)
	c := r.resident(id)
	if c == nil {
		t.Fatal("seeded lead is not resident")
	}
	base := BoardSidecarPromptBase("base-v1")
	wantDigest := base.BoundTo(child)
	assertBinding := func(step, wantKey, wantDigest string) {
		t.Helper()
		rec := c.record()
		if rec.BoardSidecarKey != wantKey || rec.BoardSidecarPromptDigest != wantDigest {
			t.Fatalf("%s: binding = (%q,%q), want (%q,%q)", step, rec.BoardSidecarKey, rec.BoardSidecarPromptDigest, wantKey, wantDigest)
		}
	}

	if err := r.BindBoardSidecarPrompt(leadKey, "", child, base); err != nil {
		t.Fatal(err)
	}
	assertBinding("atomic bind", child, wantDigest)
	members := readSQLiteRecordMembers(t, db, id)
	if string(members["board_sidecar_key"]) != `"prompt-child"` ||
		string(members["board_sidecar_prompt_digest"]) != `"`+wantDigest+`"` {
		t.Fatalf("binding and digest did not persist together: %s", mustJSON(t, members))
	}

	// Naming the already-bound child never stamps a new digest onto it,
	// even with a different base or with no base at all.
	if err := r.BindBoardSidecarPrompt(leadKey, child, child, BoardSidecarPromptBase("base-v2")); err != nil {
		t.Fatal(err)
	}
	assertBinding("same-child rebind is a no-op", child, wantDigest)
	if err := r.BindBoardSidecarPrompt(leadKey, child, child, ""); err != nil {
		t.Fatal(err)
	}
	assertBinding("same-child empty-base rebind is a no-op", child, wantDigest)

	// Stale CAS and stale rollback leave key and digest untouched.
	if err := r.BindBoardSidecarPrompt(leadKey, "stale", successor, base); err == nil {
		t.Fatal("stale previousKey transferred the binding")
	}
	assertBinding("stale bind", child, wantDigest)
	if err := r.BindBoardSidecarPrompt(leadKey, "stale", "", base); err == nil {
		t.Fatal("stale rollback cleared the binding")
	}
	assertBinding("stale rollback", child, wantDigest)

	// A failed persist publishes neither the new key nor its digest.
	c.do(func() { c.onPersistRecord = func(Record) error { return errors.New("injected write failure") } })
	err := r.BindBoardSidecarPrompt(leadKey, child, successor, BoardSidecarPromptBase("base-v2"))
	c.do(func() { c.onPersistRecord = nil })
	if err == nil {
		t.Fatal("bind reported success after the persist failed")
	}
	assertBinding("failed persist", child, wantDigest)
	members = readSQLiteRecordMembers(t, db, id)
	if string(members["board_sidecar_key"]) != `"prompt-child"` ||
		string(members["board_sidecar_prompt_digest"]) != `"`+wantDigest+`"` {
		t.Fatalf("failed persist leaked into the store: %s", members["board_sidecar_prompt_digest"])
	}

	// Transfer stores the successor's fingerprint atomically; the legacy
	// digest-less bind clears the digest with the transfer; clearing the
	// binding clears both fields.
	succDigest := BoardSidecarPromptBase("base-v2").BoundTo(successor)
	if err := r.BindBoardSidecarPrompt(leadKey, child, successor, BoardSidecarPromptBase("base-v2")); err != nil {
		t.Fatal(err)
	}
	assertBinding("successor transfer", successor, succDigest)
	if err := r.BindBoardSidecar(leadKey, successor, child); err != nil {
		t.Fatal(err)
	}
	assertBinding("legacy digest-less bind clears digest", child, "")
	if err := r.BindBoardSidecarPrompt(leadKey, child, "", base); err != nil {
		t.Fatal(err)
	}
	assertBinding("clear", "", "")
	if err := r.BindBoardSidecarPrompt(leadKey, "", child, base); err != nil {
		t.Fatal(err)
	}
	assertBinding("rebind after clear", child, wantDigest)
	r.Close()
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	// Durable reopen: key and digest come back together from the store.
	db, snap = openCutoverTestMeta(t, h.dir)
	r = startRunnerOverStore(t, h.opts, db, snap)
	rec, ok := r.RecordByReplyID(id)
	if !ok || rec.BoardSidecarKey != child || rec.BoardSidecarPromptDigest != wantDigest || !rec.BoardSidecarEnabled {
		t.Fatalf("reopen lost the atomic binding: %+v ok=%v", rec.BoardSidecarKey, ok)
	}
	if got := rec.BoardSidecarPromptDigest; got != base.BoundTo(rec.BoardSidecarKey) {
		t.Fatal("reopened digest does not affine-match its key")
	}
	r.Close()
}

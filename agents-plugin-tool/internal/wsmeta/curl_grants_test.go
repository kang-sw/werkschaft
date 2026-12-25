package wsmeta

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"
)

func curlGrantTestSlot(i int) string { return fmt.Sprintf("slt_%032x", i) }

func curlGrantMembers(t *testing.T, raw []byte) (map[string]json.RawMessage, []string) {
	t.Helper()
	m, err := object(raw)
	if err != nil {
		t.Fatal(err)
	}
	var grants []string
	if _, err := member(m, curlSlotGrantsMember, &grants); err != nil {
		t.Fatal(err)
	}
	return m, grants
}

func allCurlSlotGrantCandidates(t *testing.T, store *Store, slot string, page int) []string {
	t.Helper()
	var out []string
	after := ""
	for {
		ids, err := store.CurlSlotGrantCandidates(context.Background(), slot, after, page)
		if err != nil {
			t.Fatal(err)
		}
		if len(ids) > page {
			t.Fatalf("page of %d exceeds limit %d", len(ids), page)
		}
		out = append(out, ids...)
		if len(ids) < page {
			return out
		}
		after = ids[len(ids)-1]
	}
}

func TestCurlSlotGrantCandidatesAndDrop(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, _ := importedStore(t)
	x, y := curlGrantTestSlot(1), curlGrantTestSlot(2)
	put := func(id, gen string, members map[string]any) {
		t.Helper()
		members["reply_id"] = id
		raw, err := json.Marshal(members)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.PutRecord(ctx, id, gen, raw); err != nil {
			t.Fatal(err)
		}
	}
	patch := func(id string, members map[string]any) {
		t.Helper()
		p := map[string]json.RawMessage{}
		for k, v := range members {
			p[k], _ = json.Marshal(v)
		}
		if err := store.PatchRecord(ctx, id, p); err != nil {
			t.Fatal(err)
		}
	}
	// Snapshot holder with a generation, holder cursor and unknown member.
	put("alpha", "gen-alpha", map[string]any{curlSlotGrantsMember: []string{x, y}, "future": map[string]bool{"kept": true}, "holder_id": "h1"})
	if err := store.SetHolderCursor(ctx, "alpha", "h1", 5); err != nil {
		t.Fatal(err)
	}
	// Delta holder.
	put("bravo", "", map[string]any{"label": "b"})
	patch("bravo", map[string]any{curlSlotGrantsMember: []string{x}})
	// Durable holder beside a grant-free common projection.
	put("charlie", "", map[string]any{"label": "c"})
	if err := store.PutDurableAgentRecord(ctx, DurableAgentRecord{ReplyID: "charlie", Backend: "werk", JSON: json.RawMessage(`{"reply_id":"charlie","curl_slot_grants":["` + x + `"],"future":7}`)}); err != nil {
		t.Fatal(err)
	}
	put("delta", "", map[string]any{curlSlotGrantsMember: []string{y}})
	// Superseded mention: the assembled record no longer holds x.
	put("echo", "", map[string]any{curlSlotGrantsMember: []string{x}})
	patch("echo", map[string]any{curlSlotGrantsMember: []string{y}})
	// Malformed member naming x fails closed.
	put("foxtrot", "", map[string]any{curlSlotGrantsMember: x})
	// Delta bound reached.
	put("golf", "", map[string]any{curlSlotGrantsMember: []string{x}})
	for i := range RecordDeltaBound {
		patch("golf", map[string]any{"turn": i})
	}

	want := []string{"alpha", "bravo", "charlie", "echo", "foxtrot", "golf"}
	if got := allCurlSlotGrantCandidates(t, store, x, 2); !slices.Equal(got, want) {
		t.Fatalf("candidates = %v, want %v", got, want)
	}
	if _, err := store.CurlSlotGrantCandidates(ctx, "", "", 2); err == nil {
		t.Fatal("empty slot accepted")
	}
	echoBefore := transferState(t, store, "echo")

	res, err := store.DropCurlSlotGrant(ctx, "alpha", x)
	if err != nil || !res.Common || res.Durable || !slices.Equal(res.Remaining, []string{y}) {
		t.Fatalf("alpha: %+v %v", res, err)
	}
	ar, ok, err := store.Record(ctx, "alpha")
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	m, grants := curlGrantMembers(t, ar.JSON)
	if !slices.Equal(grants, []string{y}) || string(m["future"]) != `{"kept":true}` || ar.SessionGen != "gen-alpha" || ar.HolderCursors["h1"] != 5 {
		t.Fatalf("alpha after drop: %s gen=%q cursors=%v", ar.JSON, ar.SessionGen, ar.HolderCursors)
	}

	for _, id := range []string{"bravo", "golf"} {
		res, err := store.DropCurlSlotGrant(ctx, id, x)
		if err != nil || !res.Common || res.Remaining != nil {
			t.Fatalf("%s: %+v %v", id, res, err)
		}
		ar, _, err := store.Record(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		m, _ := curlGrantMembers(t, ar.JSON)
		if _, held := m[curlSlotGrantsMember]; held || ar.Deltas != 0 {
			t.Fatalf("%s after drop: %s deltas=%d", id, ar.JSON, ar.Deltas)
		}
	}
	ar, _, _ = store.Record(ctx, "golf")
	if m, _ := curlGrantMembers(t, ar.JSON); string(m["turn"]) != fmt.Sprint(RecordDeltaBound-1) {
		t.Fatalf("golf lost folded deltas: %s", ar.JSON)
	}

	res, err = store.DropCurlSlotGrant(ctx, "charlie", x)
	if err != nil || res.Common || !res.Durable {
		t.Fatalf("charlie: %+v %v", res, err)
	}
	private, _, err := store.DurableAgentRecord(ctx, "charlie")
	if err != nil {
		t.Fatal(err)
	}
	if m, grants := curlGrantMembers(t, private.JSON); grants != nil || string(m["future"]) != "7" || private.Backend != "werk" {
		t.Fatalf("charlie durable: %s", private.JSON)
	}

	if res, err := store.DropCurlSlotGrant(ctx, "echo", x); err != nil || res.Common || res.Durable {
		t.Fatalf("echo: %+v %v", res, err)
	}
	assertTransferState(t, transferState(t, store, "echo"), echoBefore)
	if _, err := store.DropCurlSlotGrant(ctx, "foxtrot", x); err == nil {
		t.Fatal("malformed grant member accepted")
	}
	if res, err := store.DropCurlSlotGrant(ctx, "alpha", x); err != nil || res.Common || res.Durable {
		t.Fatalf("repeat: %+v %v", res, err)
	}
	if res, err := store.DropCurlSlotGrant(ctx, "missing", x); err != nil || res.Common || res.Durable {
		t.Fatalf("missing: %+v %v", res, err)
	}
	// Folded rows no longer surface; the superseded and malformed rows do.
	if got := allCurlSlotGrantCandidates(t, store, x, MaxCurlSlotGrantCandidatePage); !slices.Equal(got, []string{"echo", "foxtrot"}) {
		t.Fatalf("candidates after drop = %v", got)
	}
}

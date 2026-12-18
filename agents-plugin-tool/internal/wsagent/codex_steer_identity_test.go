package wsagent

import (
	"slices"
	"testing"

	"github.com/kang-sw/devenv/internal/codexshard"
)

func startCodexSteerIdentityTurn(t *testing.T, m *codexMapper, session, turn string) {
	t.Helper()
	evs := m.mapLine([]byte(codexSyntheticNotification("turn/started", map[string]any{
		"threadId": session,
		"turn":     map[string]any{"id": turn},
	})), nopReplies{})
	if len(evs) != 1 || !evs[0].TurnStart {
		t.Fatalf("turn/started = %+v", evs)
	}
}

func codexSteerIdentityItemLine(session, turn, itemID, text string, tag *string) string {
	params := map[string]any{
		"threadId": session,
		"turnId":   turn,
		"item": map[string]any{
			"id":      itemID,
			"type":    "userMessage",
			"content": []map[string]any{{"type": "text", "text": text}},
		},
	}
	if tag != nil {
		params["wsPreMaskID"] = *tag
	}
	return codexSyntheticNotification("item/started", params)
}

func newCodexSteerIdentityConv(t *testing.T, entries ...steeredReport) *conv {
	t.Helper()
	rec := Record{
		ReplyID: "worker", WSKey: "worker-key", Root: t.TempDir(), Backend: "worker",
		Parent: &leadParent, TurnOpen: true, Steered: slices.Clone(entries), SteerSeq: len(entries),
	}
	c, _ := restoreQueuedMailWorker(t, ProcessExternal, rec)
	return c
}

func checkCodexSteerIdentitySteered(t *testing.T, c *conv, want ...steeredReport) {
	t.Helper()
	for _, got := range [][]steeredReport{c.steered, queuedMailSnapshot(t, c).Steered} {
		if len(got) != len(want) {
			t.Fatalf("pending steers = %+v, want %+v", got, want)
		}
		for i := range want {
			if got[i].Seq != want[i].Seq || got[i].Text != want[i].Text || got[i].Mail != want[i].Mail {
				t.Fatalf("pending steer %d = %+v, want %+v", i, got[i], want[i])
			}
		}
	}
}

func TestCodexSteerIdentityMapperTagAndGating(t *testing.T) {
	const session, turn = "thread-worker", "turn-1"
	const text = "Check the fixture Authorization: Bearer example-token"
	m := newCodexMapper(session)
	m.worker = true
	startCodexSteerIdentityTurn(t, m, session, turn)

	tag := codexshard.PreMaskID(text)
	evs := m.mapLine([]byte(codexSteerIdentityItemLine(session, turn, "item-tagged", text, &tag)), nopReplies{})
	if len(evs) != 1 || evs[0].UserTaken != text || evs[0].userTakenID == nil ||
		!evs[0].userTakenID.matches(text) || evs[0].userTakenID.matches("another message") {
		t.Fatalf("tagged item = %+v", evs)
	}

	// The mapper carries the holder's tag instead of recomputing it from the
	// already scrubbed visible text.
	original := "original prompt Authorization: Bearer example-token"
	otherTag := codexshard.PreMaskID(original)
	evs = m.mapLine([]byte(codexSteerIdentityItemLine(session, turn, "item-visible", "original prompt [redacted]", &otherTag)), nopReplies{})
	if len(evs) != 1 || evs[0].UserTaken != "original prompt [redacted]" || evs[0].userTakenID == nil ||
		!evs[0].userTakenID.matches(original) || evs[0].userTakenID.matches("original prompt [redacted]") {
		t.Fatalf("parsed tag was not preserved: %+v", evs)
	}

	for _, tc := range []struct {
		name string
		line string
	}{
		{"stale turn", codexSteerIdentityItemLine(session, "turn-stale", "item-stale", text, &tag)},
		{"foreign thread", codexSteerIdentityItemLine("thread-foreign", turn, "item-foreign", text, &tag)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if evs := m.mapLine([]byte(tc.line), nopReplies{}); len(evs) != 0 {
				t.Fatalf("gated item produced %+v", evs)
			}
		})
	}
}

func TestCodexSteerIdentityMapperFallbackTagOmittedAndEmpty(t *testing.T) {
	const session, turn = "thread-worker", "turn-1"
	const text = "visible prompt"
	empty := ""
	for _, tc := range []struct {
		name string
		tag  *string
	}{
		{"omitted", nil},
		{"empty", &empty},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newCodexMapper(session)
			m.worker = true
			startCodexSteerIdentityTurn(t, m, session, turn)
			evs := m.mapLine([]byte(codexSteerIdentityItemLine(session, turn, "item-"+tc.name, text, tc.tag)), nopReplies{})
			if len(evs) != 1 || evs[0].UserTaken != text || evs[0].userTakenID != nil {
				t.Fatalf("untagged item = %+v", evs)
			}

			other := steeredReport{Seq: 1, Text: "other", Mail: "mail-other"}
			visible := steeredReport{Seq: 2, Text: text, Mail: "mail-visible"}
			c := newCodexSteerIdentityConv(t, other, visible)
			c.handle(Event{UserTaken: "missing"})
			checkCodexSteerIdentitySteered(t, c, other, visible)
			c.handle(evs[0])
			checkCodexSteerIdentitySteered(t, c, other)
			if len(c.rec.Reports) != 0 {
				t.Fatalf("exact fallback requeued reports: %q", c.rec.Reports)
			}
		})
	}
}

func TestCodexSteerIdentityRunnerRejectsWrongDigest(t *testing.T) {
	const session, turn = "thread-worker", "turn-1"
	const text = "visible prompt"
	m := newCodexMapper(session)
	m.worker = true
	startCodexSteerIdentityTurn(t, m, session, turn)

	wrong := codexshard.PreMaskID("different prompt")
	evs := m.mapLine([]byte(codexSteerIdentityItemLine(session, turn, "item-wrong", text, &wrong)), nopReplies{})
	if len(evs) != 1 || evs[0].UserTaken != text || evs[0].userTakenID == nil ||
		evs[0].userTakenID.matches(text) || !evs[0].userTakenID.matches("different prompt") {
		t.Fatalf("wrong-digest item = %+v", evs)
	}
	visible := steeredReport{Seq: 1, Text: text, Mail: "mail-visible"}
	keep := steeredReport{Seq: 2, Text: "keep", Mail: "mail-keep"}
	c := newCodexSteerIdentityConv(t, visible, keep)
	c.handle(evs[0])
	checkCodexSteerIdentitySteered(t, c, visible, keep)
	if len(c.rec.Reports) != 0 {
		t.Fatalf("wrong digest requeued reports: %q", c.rec.Reports)
	}

	right := codexshard.PreMaskID(text)
	evs = m.mapLine([]byte(codexSteerIdentityItemLine(session, turn, "item-right", text, &right)), nopReplies{})
	if len(evs) != 1 || evs[0].userTakenID == nil || !evs[0].userTakenID.matches(text) {
		t.Fatalf("right-digest item = %+v", evs)
	}
	c.handle(evs[0])
	checkCodexSteerIdentitySteered(t, c, keep)
}

func TestCodexSteerIdentityRunnerAtMostFirstDuplicate(t *testing.T) {
	for _, tc := range []struct {
		name string
		id   steerIdentity
	}{
		{"exact", nil},
		{"digest", codexSteerID(codexshard.PreMaskID("duplicate"))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first := steeredReport{Seq: 1, Text: "duplicate", Mail: "mail-1"}
			second := steeredReport{Seq: 2, Text: "duplicate", Mail: "mail-2"}
			c := newCodexSteerIdentityConv(t, first, second)
			c.handle(Event{UserTaken: "duplicate", userTakenID: tc.id})
			checkCodexSteerIdentitySteered(t, c, second)
			c.handle(Event{UserTaken: "duplicate", userTakenID: tc.id})
			checkCodexSteerIdentitySteered(t, c)
		})
	}
}

func TestCodexSteerIdentityRunnerControlAnswerLeavesPending(t *testing.T) {
	m := newCodexMapper("thread-worker")
	m.worker = true
	evs := m.mapLine([]byte(jsonLine(map[string]any{"id": "wsc/control/e/1", "result": map[string]any{}})), nopReplies{})
	if len(evs) != 1 || evs[0].SteerAnswer == nil || evs[0].SteerAnswer.Refusal != "" {
		t.Fatalf("successful control answer = %+v", evs)
	}
	first := steeredReport{Seq: 1, Text: "first", Mail: "mail-first"}
	second := steeredReport{Seq: 2, Text: "second", Mail: "mail-second"}
	c := newCodexSteerIdentityConv(t, first, second)
	c.handle(evs[0])
	if c.steerAnswers != 1 {
		t.Fatalf("steer answers = %d, want 1", c.steerAnswers)
	}
	checkCodexSteerIdentitySteered(t, c, first, second)
	rec := queuedMailSnapshot(t, c)
	if rec.SteerAnswers != 1 || len(rec.Reports) != 0 {
		t.Fatalf("successful control alone changed pending state: answers=%d reports=%q", rec.SteerAnswers, rec.Reports)
	}
}

func TestCodexSteerIdentityRunnerRefusalRequeuesCorrectEntry(t *testing.T) {
	m := newCodexMapper("thread-worker")
	m.worker = true
	accept := m.mapLine([]byte(jsonLine(map[string]any{"id": "wsc/control/e/1", "result": map[string]any{}})), nopReplies{})
	refuse := m.mapLine([]byte(jsonLine(map[string]any{
		"id": "wsc/control/e/2", "error": map[string]any{"code": -32600, "message": "refused"},
	})), nopReplies{})
	if len(accept) != 1 || accept[0].SteerAnswer == nil || accept[0].SteerAnswer.Refusal != "" {
		t.Fatalf("successful control answer = %+v", accept)
	}
	if len(refuse) != 1 || refuse[0].SteerAnswer == nil || refuse[0].SteerAnswer.Refusal != "refused" {
		t.Fatalf("refused control answer = %+v", refuse)
	}
	first := steeredReport{Seq: 1, Text: "first", Mail: "mail-first"}
	second := steeredReport{Seq: 2, Text: "second", Mail: "mail-second"}
	c := newCodexSteerIdentityConv(t, first, second)
	c.handle(accept[0])
	checkCodexSteerIdentitySteered(t, c, first, second)
	c.handle(refuse[0])
	if c.steerAnswers != 2 {
		t.Fatalf("steer answers = %d, want 2", c.steerAnswers)
	}
	checkCodexSteerIdentitySteered(t, c, first)
	rec := queuedMailSnapshot(t, c)
	if !slices.Equal(rec.Reports, []string{"mail-second"}) {
		t.Fatalf("refusal requeued reports = %q, want [%q]", rec.Reports, "mail-second")
	}
}

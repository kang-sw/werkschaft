package wsagent

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

func unansweredRecordJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func unansweredRecordMembers(t *testing.T, raw []byte) map[string]json.RawMessage {
	t.Helper()
	var members map[string]json.RawMessage
	if err := json.Unmarshal(raw, &members); err != nil {
		t.Fatal(err)
	}
	return members
}

func unansweredRecordHeader(t *testing.T, raw []byte) *unansweredJournal {
	t.Helper()
	var top struct {
		UnansweredInputs *unansweredJournal `json:"unanswered_inputs"`
	}
	if err := json.Unmarshal(raw, &top); err != nil {
		t.Fatal(err)
	}
	return top.UnansweredInputs
}

func unansweredRecordPatchBytes(patch map[string]json.RawMessage) (total, body int) {
	for key, raw := range patch {
		total += len(raw)
		if strings.HasPrefix(key, unansweredBodyPrefix) {
			body += len(raw)
		}
	}
	return total, body
}

func unansweredRecordSampleEntries() []unansweredInput {
	return []unansweredInput{
		{
			ID: "inbox-1", Seq: 1, Accepted: 1, Published: true, Sends: 4,
			InboxIDs: []string{"inbox-id-a", "inbox-id-b"},
			Queued: []QueuedInput{{
				Operator: true, Text: "QUEUED-ALPHA", Exec: true, SystemNotice: true,
				WhiteboardFirst: true, User: true, After: 7, InboxClaims: []string{"claim-a"},
			}},
			Mail: "MAIL-EQUAL-BODY", Text: "MAIL-EQUAL-BODY",
		},
		{
			ID: "mail-2", Seq: 2, Accepted: 2, Published: true, Sends: 5,
			Mail: "MAIL-PREFIX-BODY", Text: "[senders: One : id:one]\n\nMAIL-PREFIX-BODY",
		},
		{
			ID: "mail-3", Seq: 3, Accepted: 0, Sends: 6,
			Mail: "mail head\n\nMAIL-HEAD-BODY",
			Text: "mail head\n[senders: Two : id:two]\n\nMAIL-HEAD-BODY",
		},
		{
			ID: "custom-4", Accepted: 0, Sends: 6,
			Mail: "MAIL-CUSTOM-BODY", Text: "CUSTOM-RENDERED-BODY",
		},
	}
}

func unansweredRecordSampleJournal() unansweredJournal {
	return unansweredJournal{
		TurnID: "sample-turn", StartedAt: 1000, StartSeq: 3, Sends: 6,
		RequestID: "sample-request", Stage: compactStageQueued, Fence: "sample-fence", IssuedFor: "sample-issued",
		Entries: unansweredRecordSampleEntries(),
	}
}

// The durable store patches top-level JSON members. Successive write-only mail
// stages and acceptances must only carry the new body once; unchanged bodies
// stay out of the diff and acceptance only moves header fields.
func TestUnansweredRecordDeltaBodies(t *testing.T) {
	c, _ := unansweredConv(t, "lead", BackendClaude)
	c.rec.SchemaVersion = recordSchemaVersion
	c.r.opts.MailLegend = func(_ string, texts, senders []string) []string {
		return []string{"[senders: " + senders[0] + "]\n\n" + texts[0]}
	}
	const messages = 40
	const payloadSize = 8 * 1024
	var writes [][]byte
	c.onPersistRecord = func(rec Record) error {
		raw, err := json.Marshal(rec)
		if err != nil {
			return err
		}
		writes = append(writes, raw)
		return nil
	}

	var prev []byte
	seenBodies := map[string]bool{}
	totalPayload := 0
	cumulativePatchBytes := 0
	encodedPatchBytes := 0
	bodyPatchBytes := 0
	for i := 0; i < messages; i++ {
		prefix := fmt.Sprintf("payload-%02d-", i)
		suffix := fmt.Sprintf("-%02d", i)
		payload := prefix + strings.Repeat(string(rune('a'+i%26)), payloadSize-len(prefix)-len(suffix)) + suffix
		if len(payload) != payloadSize {
			t.Fatalf("payload %d is %d bytes, want %d", i, len(payload), payloadSize)
		}
		totalPayload += len(payload)
		c.rec.Mail = []string{payload}
		c.heldSenders = []string{fmt.Sprintf("sender-%02d", i)}
		prev = unansweredRecordJSON(t, c.rec)

		start := len(writes)
		c.steerQueuedMail()
		if got := len(writes) - start; got != 2 {
			t.Fatalf("message %d wrote %d records, want stage and acceptance", i, got)
		}
		stageRaw, acceptRaw := writes[start], writes[start+1]

		stageHeader := unansweredRecordHeader(t, stageRaw)
		if stageHeader == nil || len(stageHeader.Entries) != i+1 {
			t.Fatalf("stage %d header = %+v", i, stageHeader)
		}
		candidate := stageHeader.Entries[len(stageHeader.Entries)-1]
		if candidate.ID == "" || candidate.Accepted != 0 || candidate.BodyKey != unansweredBodyPrefix+candidate.ID {
			t.Fatalf("stage %d candidate = %+v", i, candidate)
		}
		newBodyKey := candidate.BodyKey
		if seenBodies[newBodyKey] {
			t.Fatalf("message %d reused body key %q", i, newBodyKey)
		}
		seenBodies[newBodyKey] = true

		stagePatch, err := wsmeta.DiffJSONObjects(prev, stageRaw)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := stagePatch["unanswered_inputs"]; !ok {
			t.Fatalf("stage %d did not update journal header: %v", i, stagePatch)
		}
		for key := range stagePatch {
			if strings.HasPrefix(key, unansweredBodyPrefix) && key != newBodyKey {
				t.Fatalf("stage %d re-persisted unchanged body %q", i, key)
			}
		}
		stageBody, ok := stagePatch[newBodyKey]
		if !ok {
			t.Fatalf("stage %d omitted new body %q", i, newBodyKey)
		}
		if strings.Count(string(stageBody), payload) != 1 {
			t.Fatalf("stage %d body carried payload %d times, want once", i, strings.Count(string(stageBody), payload))
		}
		if strings.Contains(string(stagePatch["unanswered_inputs"]), payload) {
			t.Fatalf("stage %d inlined payload in journal header", i)
		}

		acceptHeader := unansweredRecordHeader(t, acceptRaw)
		if acceptHeader == nil || len(acceptHeader.Entries) != i+1 {
			t.Fatalf("acceptance %d header = %+v", i, acceptHeader)
		}
		accepted := acceptHeader.Entries[len(acceptHeader.Entries)-1]
		if accepted.ID != candidate.ID || accepted.Accepted == 0 || !accepted.Published || accepted.BodyKey != newBodyKey {
			t.Fatalf("acceptance %d entry = %+v, want accepted %+v", i, accepted, candidate)
		}
		acceptPatch, err := wsmeta.DiffJSONObjects(stageRaw, acceptRaw)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := acceptPatch["unanswered_inputs"]; !ok {
			t.Fatalf("acceptance %d did not update journal header: %v", i, acceptPatch)
		}
		for key, raw := range acceptPatch {
			if strings.HasPrefix(key, unansweredBodyPrefix) {
				t.Fatalf("acceptance %d repeated body %q", i, key)
			}
			if strings.Contains(string(raw), payload) {
				t.Fatalf("acceptance %d repeated payload in %q", i, key)
			}
		}

		stageBytes, stageBodyBytes := unansweredRecordPatchBytes(stagePatch)
		acceptBytes, acceptBodyBytes := unansweredRecordPatchBytes(acceptPatch)
		if stageBodyBytes == 0 || acceptBodyBytes != 0 {
			t.Fatalf("message %d body patch bytes: stage=%d acceptance=%d", i, stageBodyBytes, acceptBodyBytes)
		}
		cumulativePatchBytes += stageBytes + acceptBytes
		bodyPatchBytes += stageBodyBytes + acceptBodyBytes
		encodedPatchBytes += len(unansweredRecordJSON(t, stagePatch)) + len(unansweredRecordJSON(t, acceptPatch))
		prev = acceptRaw
	}
	if len(seenBodies) != messages {
		t.Fatalf("emitted %d unique bodies, want %d", len(seenBodies), messages)
	}
	if cumulativePatchBytes >= 2*totalPayload {
		t.Fatalf("cumulative patch bytes %d are not bounded by payload bytes %d", cumulativePatchBytes, totalPayload)
	}
	t.Logf("write-only mail stage/accept: messages=%d payload_bytes=%d cumulative_patch_bytes=%d encoded_patch_bytes=%d body_patch_bytes=%d",
		messages, totalPayload, cumulativePatchBytes, encodedPatchBytes, bodyPatchBytes)
	rec := queuedMailSnapshot(t, c)
	if rec.UnansweredInputs == nil || len(rec.UnansweredInputs.Entries) != messages {
		t.Fatalf("persisted journal entries = %+v", rec.UnansweredInputs)
	}
	for i, entry := range rec.UnansweredInputs.Entries {
		if entry.ID == "" || entry.Accepted == 0 || !entry.Published || entry.Mail == "" {
			t.Fatalf("persisted entry %d = %+v", i, entry)
		}
	}
}

func TestUnansweredRecordWireRoundTrip(t *testing.T) {
	want := unansweredRecordSampleJournal()
	rec := Record{
		SchemaVersion: 1, ReplyID: "record", WSKey: "record-key", Root: "root",
		Backend: BackendClaude, Label: "before", TurnOpen: true,
		UnansweredInputs: &want,
	}
	raw := unansweredRecordJSON(t, rec)
	members := unansweredRecordMembers(t, raw)
	headerRaw, ok := members["unanswered_inputs"]
	if !ok {
		t.Fatalf("missing journal header: %s", raw)
	}
	var header struct {
		Entries []map[string]json.RawMessage `json:"entries"`
	}
	if err := json.Unmarshal(headerRaw, &header); err != nil {
		t.Fatal(err)
	}
	if len(header.Entries) != len(want.Entries) {
		t.Fatalf("wire entries = %d, want %d", len(header.Entries), len(want.Entries))
	}
	for i, entry := range header.Entries {
		key := unansweredBodyPrefix + want.Entries[i].ID
		var bodyKey string
		if err := json.Unmarshal(entry["body_key"], &bodyKey); err != nil || bodyKey != key {
			t.Fatalf("entry %d body_key = %q, %v, want %q", i, bodyKey, err, key)
		}
		if _, ok := members[key]; !ok {
			t.Fatalf("missing body member %q: %s", key, raw)
		}
		for _, payload := range []string{want.Entries[i].Mail, want.Entries[i].Text, "QUEUED-ALPHA"} {
			if payload != "" && strings.Contains(string(headerRaw), payload) {
				t.Fatalf("header repeated payload %q for entry %d", payload, i)
			}
		}
	}

	var got Record
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.UnansweredInputs == nil || !reflect.DeepEqual(*got.UnansweredInputs, want) {
		t.Fatalf("round trip journal = %+v, want %+v", got.UnansweredInputs, want)
	}
	for i, entry := range got.UnansweredInputs.Entries {
		w := want.Entries[i]
		if entry.ID != w.ID || entry.BodyKey != "" || entry.Mail != w.Mail || entry.Text != w.Text ||
			!slices.Equal(entry.InboxIDs, w.InboxIDs) || !reflect.DeepEqual(entry.Queued, w.Queued) {
			t.Fatalf("entry %d = %+v, want %+v", i, entry, w)
		}
	}
	raw2 := unansweredRecordJSON(t, got)
	members2 := unansweredRecordMembers(t, raw2)
	for _, entry := range want.Entries {
		key := unansweredBodyPrefix + entry.ID
		if string(members2[key]) != string(members[key]) {
			t.Fatalf("body %q changed on round trip: %s -> %s", key, members[key], members2[key])
		}
	}
	var got2 Record
	if err := json.Unmarshal(raw2, &got2); err != nil {
		t.Fatal(err)
	}
	if got2.UnansweredInputs == nil || !reflect.DeepEqual(*got2.UnansweredInputs, want) {
		t.Fatalf("second round trip journal = %+v, want %+v", got2.UnansweredInputs, want)
	}
}

func TestUnansweredRecordLegacyNested(t *testing.T) {
	legacy := unansweredRecordSampleJournal()
	members := map[string]json.RawMessage{
		"schema_version":    json.RawMessage(`1`),
		"reply_id":          json.RawMessage(`"legacy-record"`),
		"ws_session_key":    json.RawMessage(`"legacy-key"`),
		"root":              json.RawMessage(`"root"`),
		"backend":           json.RawMessage(`"claude"`),
		"unanswered_inputs": unansweredRecordJSON(t, legacy),
		"future_recovery":   json.RawMessage(`{"sequence":9007199254740993,"items":[true,"saved",null]}`),
		"future_null":       json.RawMessage(`null`),
		"future_string":     json.RawMessage(`"keep me"`),
		"unknown":           json.RawMessage(`[1,2,3]`),
	}
	raw := unansweredRecordJSON(t, members)
	var got Record
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.UnansweredInputs == nil || !reflect.DeepEqual(*got.UnansweredInputs, legacy) {
		t.Fatalf("legacy nested journal = %+v, want %+v", got.UnansweredInputs, legacy)
	}
	if len(got.unknown) != 4 || string(got.unknown["future_recovery"]) != string(members["future_recovery"]) {
		t.Fatalf("legacy unknown members = %v", got.unknown)
	}
	for _, key := range []string{"unanswered_body_" + legacy.Entries[0].ID} {
		if _, exists := unansweredRecordMembers(t, raw)[key]; exists {
			t.Fatalf("legacy fixture unexpectedly carried %q", key)
		}
	}

	upgraded := unansweredRecordJSON(t, got)
	upgradedMembers := unansweredRecordMembers(t, upgraded)
	header := unansweredRecordHeader(t, upgraded)
	if header == nil || len(header.Entries) != len(legacy.Entries) {
		t.Fatalf("upgraded header = %+v", header)
	}
	for i, entry := range header.Entries {
		key := unansweredBodyPrefix + legacy.Entries[i].ID
		if entry.BodyKey != key {
			t.Fatalf("upgraded entry %d body_key = %q, want %q", i, entry.BodyKey, key)
		}
		if _, ok := upgradedMembers[key]; !ok {
			t.Fatalf("upgraded record missing body %q", key)
		}
	}
	for _, key := range []string{"future_recovery", "future_null", "future_string", "unknown"} {
		if string(upgradedMembers[key]) != string(members[key]) {
			t.Fatalf("legacy unknown %q changed: %s -> %s", key, members[key], upgradedMembers[key])
		}
	}
	var got2 Record
	if err := json.Unmarshal(upgraded, &got2); err != nil {
		t.Fatal(err)
	}
	if got2.UnansweredInputs == nil || !reflect.DeepEqual(*got2.UnansweredInputs, legacy) {
		t.Fatalf("upgraded round trip journal = %+v, want %+v", got2.UnansweredInputs, legacy)
	}
}

func TestUnansweredRecordMailLegend(t *testing.T) {
	const legend = "[senders: One : id:one]"
	for i, tc := range []struct {
		name       string
		mail       string
		text       string
		marker     string
		checkCount bool
	}{
		{name: "equal text", mail: "EQUAL-MARKER", text: "EQUAL-MARKER", marker: "EQUAL-MARKER", checkCount: true},
		{name: "prefix legend", mail: "PREFIX-MARKER", text: legend + "\n\nPREFIX-MARKER", marker: "PREFIX-MARKER", checkCount: true},
		{name: "batch head legend", mail: "mail from id:one\n\nHEAD-MARKER", text: "mail from id:one\n" + legend + "\n\nHEAD-MARKER", marker: "HEAD-MARKER", checkCount: true},
		{name: "custom text", mail: "CUSTOM-MAIL-MARKER", text: "CUSTOM-RENDERED-MARKER", marker: "CUSTOM-MAIL-MARKER"},
		{name: "empty text", mail: "EMPTY-TEXT-MARKER", text: "", marker: "EMPTY-TEXT-MARKER", checkCount: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := fmt.Sprintf("legend-%d", i)
			want := unansweredJournal{TurnID: "legend-turn", Entries: []unansweredInput{{ID: id, Seq: 1, Accepted: 1, Published: true, Sends: 1, Mail: tc.mail, Text: tc.text}}}
			rec := Record{SchemaVersion: 1, ReplyID: "legend", WSKey: "legend-key", Root: "root", Backend: BackendClaude, UnansweredInputs: &want}
			raw := unansweredRecordJSON(t, rec)
			members := unansweredRecordMembers(t, raw)
			bodyRaw := string(members[unansweredBodyPrefix+id])
			if tc.checkCount && strings.Count(bodyRaw, tc.marker) != 1 {
				t.Fatalf("body carried mail marker %d times, want once: %s", strings.Count(bodyRaw, tc.marker), bodyRaw)
			}
			var got Record
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			if got.UnansweredInputs == nil || len(got.UnansweredInputs.Entries) != 1 {
				t.Fatalf("journal = %+v", got.UnansweredInputs)
			}
			entry := got.UnansweredInputs.Entries[0]
			if entry.ID != id || entry.Mail != tc.mail || entry.Text != tc.text {
				t.Fatalf("restored entry = %+v, want mail=%q text=%q", entry, tc.mail, tc.text)
			}
			var again Record
			if err := json.Unmarshal(unansweredRecordJSON(t, got), &again); err != nil {
				t.Fatal(err)
			}
			if again.UnansweredInputs == nil || again.UnansweredInputs.Entries[0].Text != tc.text || again.UnansweredInputs.Entries[0].Mail != tc.mail {
				t.Fatalf("second restore = %+v, want mail=%q text=%q", again.UnansweredInputs, tc.mail, tc.text)
			}
		})
	}
}

func TestUnansweredRecordReservedBodySweepAndConsumption(t *testing.T) {
	want := unansweredJournal{
		TurnID: "sweep-turn",
		Entries: []unansweredInput{
			{ID: "body-a", Seq: 1, Accepted: 1, Published: true, Sends: 3, Mail: "ALPHA-BODY", Text: "ALPHA-BODY"},
			{ID: "body-b", Seq: 2, Accepted: 0, Sends: 3, Mail: "BETA-BODY", Text: "BETA-BODY"},
		},
	}
	rec := Record{SchemaVersion: 1, ReplyID: "sweep", WSKey: "sweep-key", Root: "root", Backend: BackendClaude, UnansweredInputs: &want}
	baseRaw := unansweredRecordJSON(t, rec)
	members := unansweredRecordMembers(t, baseRaw)
	bodyA, bodyB := unansweredBodyPrefix+"body-a", unansweredBodyPrefix+"body-b"
	for _, key := range []string{bodyA, bodyB} {
		if _, ok := members[key]; !ok {
			t.Fatalf("missing base body %q: %s", key, baseRaw)
		}
	}
	orphans := []string{"unanswered_body_orphan", "unanswered_body_stale", "unanswered_body_"}
	members[orphans[0]] = json.RawMessage(`{"mail":"ORPHAN-BODY"}`)
	members[orphans[1]] = json.RawMessage(`{"mail":"STALE-BODY"}`)
	members[orphans[2]] = json.RawMessage(`{"mail":"PREFIX-ONLY"}`)
	unknownKeys := []string{"future_recovery", "future_null", "future_string", "unknown"}
	members[unknownKeys[0]] = json.RawMessage(`{"sequence":9007199254740993,"items":[true,"saved",null]}`)
	members[unknownKeys[1]] = json.RawMessage(`null`)
	members[unknownKeys[2]] = json.RawMessage(`"keep me"`)
	members[unknownKeys[3]] = json.RawMessage(`[1,2,3]`)
	rawWith := unansweredRecordJSON(t, members)

	var got Record
	if err := json.Unmarshal(rawWith, &got); err != nil {
		t.Fatal(err)
	}
	if got.UnansweredInputs == nil || !reflect.DeepEqual(*got.UnansweredInputs, want) {
		t.Fatalf("rehydrated journal = %+v, want %+v", got.UnansweredInputs, want)
	}
	for key := range got.unknown {
		if strings.HasPrefix(key, unansweredBodyPrefix) {
			t.Fatalf("reserved body %q survived decode", key)
		}
	}
	for _, key := range unknownKeys {
		if string(got.unknown[key]) != string(members[key]) {
			t.Fatalf("unknown %q = %s, want %s", key, got.unknown[key], members[key])
		}
	}

	afterRaw := unansweredRecordJSON(t, got)
	afterMembers := unansweredRecordMembers(t, afterRaw)
	for _, key := range orphans {
		if _, exists := afterMembers[key]; exists {
			t.Fatalf("orphan body %q resurrected: %s", key, afterRaw)
		}
	}
	for _, key := range []string{bodyA, bodyB} {
		if _, exists := afterMembers[key]; !exists {
			t.Fatalf("referenced body %q lost: %s", key, afterRaw)
		}
	}
	diff, err := wsmeta.DiffJSONObjects(rawWith, afterRaw)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range orphans {
		if string(diff[key]) != "null" {
			t.Fatalf("orphan %q removal = %s, want null", key, diff[key])
		}
	}
	for _, key := range append([]string{bodyA, bodyB}, unknownKeys...) {
		if _, changed := diff[key]; changed {
			t.Fatalf("unchanged member %q re-persisted", key)
		}
	}

	consumed := got
	consumed.discardCandidates()
	if consumed.UnansweredInputs == nil || len(consumed.UnansweredInputs.Entries) != 1 || consumed.UnansweredInputs.Entries[0].ID != "body-a" {
		t.Fatalf("consumed journal = %+v", consumed.UnansweredInputs)
	}
	consumedRaw := unansweredRecordJSON(t, consumed)
	consumedDiff, err := wsmeta.DiffJSONObjects(afterRaw, consumedRaw)
	if err != nil {
		t.Fatal(err)
	}
	if string(consumedDiff[bodyB]) != "null" {
		t.Fatalf("consumed body %q removal = %s, want null", bodyB, consumedDiff[bodyB])
	}
	for _, key := range append([]string{bodyA}, unknownKeys...) {
		if _, changed := consumedDiff[key]; changed {
			t.Fatalf("consumption re-persisted %q", key)
		}
	}

	cleared := consumed
	cleared.UnansweredInputs = nil
	clearedRaw := unansweredRecordJSON(t, cleared)
	clearedMembers := unansweredRecordMembers(t, clearedRaw)
	for key := range clearedMembers {
		if strings.HasPrefix(key, unansweredBodyPrefix) || key == "unanswered_inputs" {
			t.Fatalf("journal member %q remained after clear: %s", key, clearedRaw)
		}
	}
	clearedDiff, err := wsmeta.DiffJSONObjects(consumedRaw, clearedRaw)
	if err != nil {
		t.Fatal(err)
	}
	if string(clearedDiff[bodyA]) != "null" || string(clearedDiff["unanswered_inputs"]) != "null" {
		t.Fatalf("clear removals = %v", clearedDiff)
	}
	for _, key := range unknownKeys {
		if _, changed := clearedDiff[key]; changed {
			t.Fatalf("no-journal clear re-persisted %q", key)
		}
	}

	noJournal := unansweredRecordMembers(t, baseRaw)
	delete(noJournal, "unanswered_inputs")
	noJournal["future_string"] = json.RawMessage(`"keep me"`)
	rawNoJournal := unansweredRecordJSON(t, noJournal)
	var empty Record
	if err := json.Unmarshal(rawNoJournal, &empty); err != nil {
		t.Fatal(err)
	}
	emptyRaw := unansweredRecordJSON(t, empty)
	emptyDiff, err := wsmeta.DiffJSONObjects(rawNoJournal, emptyRaw)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{bodyA, bodyB} {
		if string(emptyDiff[key]) != "null" {
			t.Fatalf("orphan body %q without journal = %s, want null", key, emptyDiff[key])
		}
	}
	if _, changed := emptyDiff["future_string"]; changed {
		t.Fatal("unrelated unknown changed on no-journal sweep")
	}
}

func TestUnansweredRecordOldWriterT0(t *testing.T) {
	want := unansweredRecordSampleJournal()
	rec := Record{
		SchemaVersion: 1, ReplyID: "t0-record", WSKey: "t0-key", Root: "root",
		Backend: BackendClaude, Profile: "chat", CreatedAt: "2026-12-17T00:00:00Z",
		Label: "before", Lead: true, BoardSidecarEnabled: true, BoardSidecarKey: "board-child",
		TurnOpen: true, TurnStartedAt: 1000, TurnStartSeq: 3, Sends: 6,
		UnansweredInputs: &want,
	}
	members := unansweredRecordMembers(t, unansweredRecordJSON(t, rec))
	unknownKeys := []string{"future_recovery", "future_null", "future_string", "unknown"}
	members[unknownKeys[0]] = json.RawMessage(`{"sequence":9007199254740993,"items":[true,"saved",null]}`)
	members[unknownKeys[1]] = json.RawMessage(`null`)
	members[unknownKeys[2]] = json.RawMessage(`"keep me"`)
	members[unknownKeys[3]] = json.RawMessage(`[1,2,3]`)
	fixture := unansweredRecordJSON(t, members)
	additions := []string{"unanswered_inputs", "board_sidecar_enabled", "board_sidecar_key"}
	additions = append(additions, unknownKeys...)
	for _, entry := range want.Entries {
		additions = append(additions, unansweredBodyPrefix+entry.ID)
	}

	var old preSidecarRecord
	if err := json.Unmarshal(fixture, &old); err != nil {
		t.Fatal(err)
	}
	if old.Label != "before" {
		t.Fatalf("old writer known field = %q", old.Label)
	}
	for _, key := range additions {
		if string(old.unknown[key]) != string(members[key]) {
			t.Fatalf("old writer did not preserve %q: got %s want %s", key, old.unknown[key], members[key])
		}
	}
	old.Label = "old writer"
	rewritten := unansweredRecordJSON(t, old)
	rewrittenMembers := unansweredRecordMembers(t, rewritten)
	for _, key := range additions {
		if string(rewrittenMembers[key]) != string(members[key]) {
			t.Fatalf("old writer rewrite changed %q: got %s want %s", key, rewrittenMembers[key], members[key])
		}
	}

	var restored Record
	if err := json.Unmarshal(rewritten, &restored); err != nil {
		t.Fatal(err)
	}
	if restored.Label != "old writer" || !restored.BoardSidecarEnabled || restored.BoardSidecarKey != "board-child" {
		t.Fatalf("restored known fields = label %q board %v %q", restored.Label, restored.BoardSidecarEnabled, restored.BoardSidecarKey)
	}
	if restored.UnansweredInputs == nil || !reflect.DeepEqual(*restored.UnansweredInputs, want) {
		t.Fatalf("restored journal = %+v, want %+v", restored.UnansweredInputs, want)
	}
	for _, key := range unknownKeys {
		if string(restored.unknown[key]) != string(members[key]) {
			t.Fatalf("restored unknown %q = %s, want %s", key, restored.unknown[key], members[key])
		}
	}
	finalRaw := unansweredRecordJSON(t, restored)
	finalMembers := unansweredRecordMembers(t, finalRaw)
	for _, key := range unknownKeys {
		if string(finalMembers[key]) != string(members[key]) {
			t.Fatalf("new writer changed unknown %q: %s -> %s", key, members[key], finalMembers[key])
		}
	}
	for _, entry := range want.Entries {
		key := unansweredBodyPrefix + entry.ID
		if string(finalMembers[key]) != string(members[key]) {
			t.Fatalf("new writer changed body %q: %s -> %s", key, members[key], finalMembers[key])
		}
	}
	diff, err := wsmeta.DiffJSONObjects(fixture, finalRaw)
	if err != nil {
		t.Fatal(err)
	}
	if _, changed := diff["label"]; !changed {
		t.Fatal("old writer label edit lost")
	}
	for _, key := range unknownKeys {
		if _, changed := diff[key]; changed {
			t.Fatalf("T0 rewrite changed unrelated unknown %q", key)
		}
	}
	for _, entry := range want.Entries {
		key := unansweredBodyPrefix + entry.ID
		if _, changed := diff[key]; changed {
			t.Fatalf("T0 rewrite re-persisted body %q", key)
		}
	}
	if _, changed := diff["unanswered_inputs"]; changed {
		t.Fatal("T0 rewrite changed journal header")
	}
}

func TestUnansweredRecordCopyIsolation(t *testing.T) {
	rec := Record{
		SchemaVersion: 1, ReplyID: "copy", WSKey: "copy-key", Root: "root", Backend: BackendClaude,
		UnansweredInputs: &unansweredJournal{TurnID: "copy-turn", Entries: []unansweredInput{
			{ID: "accepted-1", Seq: 1, Accepted: 1, Published: true, Sends: 4, Mail: "ACCEPTED-BODY", Text: "ACCEPTED-BODY"},
			{ID: "pending-2", Seq: 2, Accepted: 0, Sends: 4, Mail: "PENDING-TWO", Text: "PENDING-TWO"},
			{ID: "pending-3", Seq: 3, Accepted: 0, Sends: 4, Mail: "PENDING-THREE", Text: "PENDING-THREE"},
		}},
	}
	members := unansweredRecordMembers(t, unansweredRecordJSON(t, rec))
	members["future_recovery"] = json.RawMessage(`{"sequence":9007199254740993}`)
	var decoded Record
	if err := json.Unmarshal(unansweredRecordJSON(t, members), &decoded); err != nil {
		t.Fatal(err)
	}
	rec = decoded
	published := rec.UnansweredInputs
	publishedJSON := unansweredRecordJSON(t, published)
	publishedEntries := slices.Clone(published.Entries)
	recordBefore := unansweredRecordJSON(t, rec)
	unknownBefore := map[string]json.RawMessage{}
	for key, value := range rec.unknown {
		unknownBefore[key] = slices.Clone(value)
	}

	stageCopy := rec
	stageCopy.stageUnanswered([]unansweredInput{{ID: "copy-4", Seq: 4, Sends: 4, Mail: "COPY-FOUR", Text: "COPY-FOUR"}})
	settleCopy := rec
	settleCopy.settleUnanswered(1, 1, 1)
	discardCopy := rec
	discardCopy.discardCandidates()

	stageRaw := unansweredRecordJSON(t, stageCopy)
	if !strings.Contains(string(stageRaw), unansweredBodyPrefix+"copy-4") {
		t.Fatalf("copy stage missing new body: %s", stageRaw)
	}
	if settleCopy.UnansweredInputs == nil || len(settleCopy.UnansweredInputs.Entries) != 3 ||
		settleCopy.UnansweredInputs.Entries[1].ID != "pending-2" || settleCopy.UnansweredInputs.Entries[1].Accepted == 0 ||
		settleCopy.UnansweredInputs.Entries[2].Accepted != 0 {
		t.Fatalf("copy settle journal = %+v", settleCopy.UnansweredInputs)
	}
	discardRaw := unansweredRecordJSON(t, discardCopy)
	if !strings.Contains(string(discardRaw), unansweredBodyPrefix+"accepted-1") ||
		strings.Contains(string(discardRaw), unansweredBodyPrefix+"pending-2") {
		t.Fatalf("copy discard bodies = %s", discardRaw)
	}

	if rec.UnansweredInputs != published {
		t.Fatal("copy operations replaced published journal")
	}
	if string(unansweredRecordJSON(t, rec.UnansweredInputs)) != string(publishedJSON) {
		t.Fatalf("published journal changed: %s -> %s", publishedJSON, unansweredRecordJSON(t, rec.UnansweredInputs))
	}
	if !reflect.DeepEqual(rec.UnansweredInputs.Entries, publishedEntries) {
		t.Fatalf("published entries changed: %+v -> %+v", publishedEntries, rec.UnansweredInputs.Entries)
	}
	if string(unansweredRecordJSON(t, rec)) != string(recordBefore) {
		t.Fatalf("published record JSON changed: %s -> %s", recordBefore, unansweredRecordJSON(t, rec))
	}
	for _, entry := range rec.UnansweredInputs.Entries {
		if entry.BodyKey != "" || entry.Mail == "" {
			t.Fatalf("marshal mutated published entry: %+v", entry)
		}
	}
	if !reflect.DeepEqual(rec.unknown, unknownBefore) {
		t.Fatalf("published unknown map changed: %v -> %v", unknownBefore, rec.unknown)
	}
}

func TestUnansweredRecordBoardCoexistence(t *testing.T) {
	const boardID = "20261217T010203.000000000Z-abcdef01"
	key := "board-journal-key"
	rec := Record{
		SchemaVersion: 1, ReplyID: wsmailbox.ReplyID(key), WSKey: key, Root: "root",
		Backend: BackendClaude, Lead: true, WhiteboardOnly: true,
		BoardSidecarEnabled: true, BoardSidecarKey: "board-child",
		TurnOpen: true, TurnStartedAt: 1000,
		Queued: []QueuedInput{{User: true, Text: "BOARD-INPUT", WhiteboardFirst: true, inboxIDs: []string{boardID}}},
		UnansweredInputs: &unansweredJournal{TurnID: "board-turn", Entries: []unansweredInput{
			{ID: "board-mail", Seq: 1, Accepted: 1, Published: true, Sends: 1, Mail: "BOARD-MAIL-BODY", Text: "BOARD-MAIL-BODY"},
		}},
	}
	raw := unansweredRecordJSON(t, rec)
	members := unansweredRecordMembers(t, raw)
	if _, ok := members["board_sidecar_queue"]; !ok {
		t.Fatalf("missing derived board sidecar queue: %s", raw)
	}
	bodyKey := unansweredBodyPrefix + "board-mail"
	if _, ok := members[bodyKey]; !ok {
		t.Fatalf("missing journal body: %s", raw)
	}
	var restored Record
	if err := json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	if restored.BoardSidecarQueue != nil {
		t.Fatalf("board sidecar queue was not consumed: %s", restored.BoardSidecarQueue)
	}
	if len(restored.Queued) != 1 || !slices.Equal(restored.Queued[0].boardInboxIDs, []string{boardID}) {
		t.Fatalf("board delivery evidence lost: %+v", restored.Queued)
	}
	if restored.UnansweredInputs == nil || len(restored.UnansweredInputs.Entries) != 1 ||
		restored.UnansweredInputs.Entries[0].Mail != "BOARD-MAIL-BODY" {
		t.Fatalf("journal lost beside board state: %+v", restored.UnansweredInputs)
	}
	raw2 := unansweredRecordJSON(t, restored)
	members2 := unansweredRecordMembers(t, raw2)
	if string(members2["board_sidecar_queue"]) != string(members["board_sidecar_queue"]) {
		t.Fatalf("board sidecar queue changed: %s -> %s", members["board_sidecar_queue"], members2["board_sidecar_queue"])
	}
	if string(members2[bodyKey]) != string(members[bodyKey]) {
		t.Fatalf("journal body changed: %s -> %s", members[bodyKey], members2[bodyKey])
	}
}

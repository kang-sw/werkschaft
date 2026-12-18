package wsagent

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func newContinuityFixture(t *testing.T) (*leadHarness, *conv, migrationContinuity, []byte) {
	t.Helper()
	h := newLeadHarness(t)
	h.start()
	src, _ := settleMigrationLead(t, h, "continuity task", "continuity answer")
	c := h.runner.resident(src)
	if c == nil {
		t.Fatal("missing source conversation")
	}
	cont, raw, err := h.runner.captureMigrationContinuity(c)
	if err != nil {
		t.Fatalf("captureMigrationContinuity: %v", err)
	}
	return h, c, cont, raw
}

func TestMigrationContinuityCaptureDecodeAndVerify(t *testing.T) {
	h, c, cont, raw := newContinuityFixture(t)
	rec := c.record()
	if cont.Version != migrationContinuityVersion {
		t.Fatalf("continuity version = %d, want %d", cont.Version, migrationContinuityVersion)
	}
	if migrationContinuityVersion != 2 {
		t.Fatalf("continuity wire version = %d, want the frozen v2 contract", migrationContinuityVersion)
	}
	if cont.SourceReplyID != c.id || cont.SourceReplyID != rec.ReplyID || cont.SourceWSKey != rec.WSKey || cont.SourceRoot != rec.Root {
		t.Fatalf("continuity identity = %+v, want reply=%s key=%s root=%s", cont, rec.ReplyID, rec.WSKey, rec.Root)
	}
	if cont.RecordDigest == "" {
		t.Fatal("continuity record digest is empty")
	}
	if len(c.readRingRecords()) > 0 && cont.RingDigest == "" {
		t.Fatal("continuity ring digest is empty for a source with ring records")
	}
	if len(raw) == 0 || !json.Valid(raw) {
		t.Fatalf("continuity raw = %q, want valid JSON", raw)
	}
	if err := cont.validate(); err != nil {
		t.Fatalf("continuity validate: %v", err)
	}
	decoded, err := decodeMigrationContinuity(raw)
	if err != nil {
		t.Fatalf("decodeMigrationContinuity: %v", err)
	}
	if !decoded.equal(cont) {
		t.Fatalf("decoded continuity differs:\nwant=%+v\ngot=%+v", cont, decoded)
	}
	if err := h.runner.verifyMigrationContinuity(c, raw); err != nil {
		t.Fatalf("verifyMigrationContinuity: %v", err)
	}
	if err := h.runner.verifyMigrationContinuityValue(c, cont); err != nil {
		t.Fatalf("verifyMigrationContinuityValue: %v", err)
	}
	if err := h.runner.verifyMigrationContinuityRecord(c, cont); err != nil {
		t.Fatalf("verifyMigrationContinuityRecord: %v", err)
	}

	if _, _, err := h.runner.captureMigrationContinuity(nil); err == nil {
		t.Fatal("captureMigrationContinuity(nil) succeeded")
	}
	if _, _, err := h.runner.captureMigrationContinuity(&conv{r: h.runner}); err == nil {
		t.Fatal("captureMigrationContinuity with empty dir succeeded")
	}
	if err := h.runner.verifyMigrationContinuityValue(nil, cont); err == nil {
		t.Fatal("verifyMigrationContinuityValue(nil) succeeded")
	}
	if err := h.runner.verifyMigrationContinuityRecord(nil, cont); err == nil {
		t.Fatal("verifyMigrationContinuityRecord(nil) succeeded")
	}
	if err := h.runner.verifyMigrationContinuityRecord(c, migrationContinuity{}); err == nil {
		t.Fatal("verifyMigrationContinuityRecord accepted incomplete expected evidence")
	}
}

func TestMigrationContinuityDetectsEvidenceChanges(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(t *testing.T, h *leadHarness, c *conv)
		record bool
	}{
		{
			name: "record",
			mutate: func(t *testing.T, h *leadHarness, c *conv) {
				var updateErr error
				if !c.do(func() {
					updateErr = c.update(func(rec *Record) {
						rec.Sends++
						rec.LastActiveAt = "changed-after-capture"
					})
				}) || updateErr != nil {
					t.Fatalf("mutate source record: %v", updateErr)
				}
			},
			record: true,
		},
		{
			name: "held inbox",
			mutate: func(t *testing.T, h *leadHarness, c *conv) {
				inbox := wsinbox.Dir(wsdashboard.SessionDir(h.dir, c.id))
				if _, _, err := wsinbox.Send(inbox, wsinbox.Entry{Parts: []string{"late held input"}, Operator: true, User: true}, h.opts.Now()); err != nil {
					t.Fatalf("write held inbox entry: %v", err)
				}
			},
		},
		{
			name: "drained inbox",
			mutate: func(t *testing.T, h *leadHarness, c *conv) {
				inbox := wsinbox.Dir(wsdashboard.SessionDir(h.dir, c.id))
				if _, _, err := wsinbox.Send(inbox, wsinbox.Entry{Parts: []string{"late drained input"}, Operator: true, User: true}, h.opts.Now()); err != nil {
					t.Fatalf("send drained input: %v", err)
				}
				if drained, err := wsinbox.Drain(inbox); err != nil || len(drained) == 0 {
					t.Fatalf("drain inbox: records=%d err=%v", len(drained), err)
				}
			},
		},
		{
			name: "claimed inbox",
			mutate: func(t *testing.T, h *leadHarness, c *conv) {
				inbox := wsinbox.Dir(wsdashboard.SessionDir(h.dir, c.id))
				if _, _, err := wsinbox.Send(inbox, wsinbox.Entry{Parts: []string{"late claimed input"}, Operator: true, User: true}, h.opts.Now()); err != nil {
					t.Fatalf("send claimed input: %v", err)
				}
				held, err := wsinbox.Held(inbox)
				if err != nil || len(held) == 0 {
					t.Fatalf("held inbox: records=%d err=%v", len(held), err)
				}
				if claimed, err := wsinbox.ClaimInputs(inbox, held); err != nil || len(claimed) == 0 {
					t.Fatalf("claim inputs: records=%d err=%v", len(claimed), err)
				}
			},
		},
		{
			name: "ring growth",
			mutate: func(t *testing.T, h *leadHarness, c *conv) {
				h.send(c.id, "second continuity task")
				holder := h.holder(c.id)
				if got := waitFirstInput(t, h, holder); got == "" {
					t.Fatal("second source turn did not receive input")
				}
				h.holders.out(holder,
					stateLine(HarnessRunning),
					replyLine("u2", "second continuity answer"),
					resultLine(),
					stateLine(HarnessIdle),
				)
				h.idle(c.id)
			},
			record: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, c, cont, raw := newContinuityFixture(t)
			tc.mutate(t, h, c)
			if err := h.runner.verifyMigrationContinuityValue(c, cont); err == nil {
				t.Fatalf("verifyMigrationContinuityValue accepted %s change", tc.name)
			}
			if err := h.runner.verifyMigrationContinuity(c, raw); err == nil {
				t.Fatalf("verifyMigrationContinuity accepted %s change", tc.name)
			}
			err := h.runner.verifyMigrationContinuityRecord(c, cont)
			if tc.record && err == nil {
				t.Fatalf("record-only continuity guard accepted %s record change", tc.name)
			}
			if !tc.record && err != nil {
				t.Fatalf("record-only continuity guard rejected unchanged record on %s change: %v", tc.name, err)
			}
			if tc.name == "held inbox" || tc.name == "drained inbox" || tc.name == "claimed inbox" {
				next, _, err := h.runner.captureMigrationContinuity(c)
				if err != nil {
					t.Fatalf("recapture continuity: %v", err)
				}
				inbox := wsinbox.Dir(wsdashboard.SessionDir(h.dir, c.id))
				switch tc.name {
				case "held inbox":
					assertMigrationDirEvidenceMatches(t, "held inbox", next.HeldInbox, inbox)
				case "drained inbox":
					assertMigrationDirEvidenceMatches(t, "drained inbox", next.DrainedInbox, wsinbox.DrainedDir(inbox))
				case "claimed inbox":
					assertMigrationDirEvidenceMatches(t, "claimed inbox", next.ClaimedInbox, wsinbox.ClaimDir(inbox))
				}
			}
		})
	}
}

func assertMigrationDirEvidenceMatches(t *testing.T, label string, got migrationDirEvidence, dir string) []string {
	t.Helper()
	names, err := wsinbox.Names(dir)
	if err != nil {
		t.Fatalf("%s names: %v", label, err)
	}
	if len(names) == 0 {
		t.Fatalf("%s directory %s is empty, want populated evidence", label, dir)
	}
	if !got.Present || !got.valid() || got.NameCount != len(names) {
		t.Fatalf("%s evidence = %+v, want present valid count=%d names=%v", label, got, len(names), names)
	}
	wantDigest, err := migrationNamesDigest(names)
	if err != nil {
		t.Fatal(err)
	}
	if got.NamesDigest != wantDigest {
		t.Fatalf("%s names digest = %q, want %q for names %v", label, got.NamesDigest, wantDigest, names)
	}
	return names
}

func containsMigrationName(names []string, want string) bool {
	for _, name := range names {
		if name == want {
			return true
		}
	}
	return false
}

func TestMigrationContinuityCapturesPopulatedDrainedAndClaimedEvidence(t *testing.T) {
	for _, kind := range []string{"drained", "claimed"} {
		t.Run(kind, func(t *testing.T) {
			h, c, _, _ := newContinuityFixture(t)
			inbox := wsinbox.Dir(wsdashboard.SessionDir(h.dir, c.id))

			drainedName, _, err := wsinbox.Send(inbox, wsinbox.Entry{Parts: []string{"continuity drained alpha"}, Operator: true, User: true}, h.opts.Now())
			if err != nil {
				t.Fatalf("send drained alpha: %v", err)
			}
			drained, err := wsinbox.Drain(inbox)
			if err != nil || len(drained) == 0 {
				t.Fatalf("drain alpha: records=%d err=%v", len(drained), err)
			}

			claimedName, _, err := wsinbox.Send(inbox, wsinbox.Entry{Parts: []string{"continuity claimed beta"}, Operator: true, User: true}, h.opts.Now())
			if err != nil {
				t.Fatalf("send claimed beta: %v", err)
			}
			held, err := wsinbox.Held(inbox)
			if err != nil || len(held) == 0 {
				t.Fatalf("held beta: records=%d err=%v", len(held), err)
			}
			claimed, err := wsinbox.ClaimInputs(inbox, held)
			if err != nil || len(claimed) == 0 {
				t.Fatalf("claim beta: records=%d err=%v", len(claimed), err)
			}

			cont, raw, err := h.runner.captureMigrationContinuity(c)
			if err != nil {
				t.Fatalf("captureMigrationContinuity: %v", err)
			}
			drainedNames := assertMigrationDirEvidenceMatches(t, "drained", cont.DrainedInbox, wsinbox.DrainedDir(inbox))
			claimedNames := assertMigrationDirEvidenceMatches(t, "claimed", cont.ClaimedInbox, wsinbox.ClaimDir(inbox))
			if !containsMigrationName(drainedNames, drainedName) {
				t.Fatalf("drained names %v missing sent entry %q", drainedNames, drainedName)
			}
			if !containsMigrationName(claimedNames, claimedName) {
				t.Fatalf("claimed names %v missing sent entry %q", claimedNames, claimedName)
			}
			if err := h.runner.verifyMigrationContinuity(c, raw); err != nil {
				t.Fatalf("verify populated continuity: %v", err)
			}

			// Adding an entry directly inside the actual nested directory leaves
			// the parent inbox stamp unchanged, so only the directory's own
			// authoritative name evidence can detect the change.
			var dir string
			if kind == "drained" {
				dir = wsinbox.DrainedDir(inbox)
			} else {
				dir = wsinbox.ClaimDir(inbox)
			}
			extra := "20000101T000000.000000001Z-aaaaaaaa.json"
			if err := os.WriteFile(filepath.Join(dir, extra), []byte("{}"), 0600); err != nil {
				t.Fatalf("write extra %s entry: %v", kind, err)
			}
			if err := h.runner.verifyMigrationContinuityValue(c, cont); err == nil {
				t.Fatalf("verifyMigrationContinuityValue accepted added %s entry", kind)
			}
			if err := h.runner.verifyMigrationContinuity(c, raw); err == nil {
				t.Fatalf("verifyMigrationContinuity accepted added %s entry", kind)
			}
			next, _, err := h.runner.captureMigrationContinuity(c)
			if err != nil {
				t.Fatalf("recapture %s continuity: %v", kind, err)
			}
			var got migrationDirEvidence
			if kind == "drained" {
				got = next.DrainedInbox
			} else {
				got = next.ClaimedInbox
			}
			names := assertMigrationDirEvidenceMatches(t, kind+" after growth", got, dir)
			if len(names) != len(drainedNames)+1 && kind == "drained" {
				t.Fatalf("drained names after growth = %d, want %d", len(names), len(drainedNames)+1)
			}
			if len(names) != len(claimedNames)+1 && kind == "claimed" {
				t.Fatalf("claimed names after growth = %d, want %d", len(names), len(claimedNames)+1)
			}
			if !containsMigrationName(names, extra) {
				t.Fatalf("%s names %v missing added entry %q", kind, names, extra)
			}
		})
	}
}

func TestMigrationContinuityDecodeRejectsMalformed(t *testing.T) {
	base := migrationContinuity{
		Version:       migrationContinuityVersion,
		SourceReplyID: "replyid1",
		SourceWSKey:   "wskey1",
		SourceRoot:    "/tmp/root",
		RecordDigest:  "digest1",
		RingDigest:    "ring1",
	}
	validRaw, err := json.Marshal(base)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := decodeMigrationContinuity(validRaw)
	if err != nil || !decoded.equal(base) {
		t.Fatalf("decode valid continuity = %+v err=%v", decoded, err)
	}
	marshal := func(mut func(*migrationContinuity)) []byte {
		v := base
		mut(&v)
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	cases := []struct {
		name string
		raw  []byte
	}{
		{name: "empty", raw: nil},
		{name: "invalid json", raw: []byte("{")},
		{name: "zero version", raw: []byte("{}")},
		{name: "unsupported version", raw: marshal(func(c *migrationContinuity) { c.Version = 99 })},
		{name: "missing source reply", raw: marshal(func(c *migrationContinuity) { c.SourceReplyID = "" })},
		{name: "missing source key", raw: marshal(func(c *migrationContinuity) { c.SourceWSKey = "" })},
		{name: "missing source root", raw: marshal(func(c *migrationContinuity) { c.SourceRoot = "" })},
		{name: "missing record digest", raw: marshal(func(c *migrationContinuity) { c.RecordDigest = "" })},
		{name: "present dir without identity", raw: marshal(func(c *migrationContinuity) {
			c.HeldInbox = migrationDirEvidence{Present: true}
		})},
		{name: "present dir count without digest", raw: marshal(func(c *migrationContinuity) {
			c.HeldInbox = migrationDirEvidence{Present: true, Stamp: wsstate.DirStamp{Identity: "id"}, NameCount: 1}
		})},
		{name: "missing dir with stamp", raw: marshal(func(c *migrationContinuity) {
			c.HeldInbox = migrationDirEvidence{Present: false, Stamp: wsstate.DirStamp{Identity: "id"}}
		})},
		{name: "empty dir with digest", raw: marshal(func(c *migrationContinuity) {
			c.HeldInbox = migrationDirEvidence{Present: true, Stamp: wsstate.DirStamp{Identity: "id"}, NamesDigest: "d"}
		})},
		{name: "negative name count", raw: marshal(func(c *migrationContinuity) {
			c.HeldInbox = migrationDirEvidence{Present: true, Stamp: wsstate.DirStamp{Identity: "id"}, NameCount: -1}
		})},
		{name: "name count without digest", raw: marshal(func(c *migrationContinuity) {
			c.HeldInbox = migrationDirEvidence{Present: true, Stamp: wsstate.DirStamp{Identity: "id"}, NameCount: 2}
		})},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := decodeMigrationContinuity(tc.raw); err == nil {
				t.Fatalf("decodeMigrationContinuity accepted %s", tc.name)
			}
		})
	}
}

func TestMigrationContinuityVerifyRejectsCorruptRawAndMismatch(t *testing.T) {
	h, c, cont, raw := newContinuityFixture(t)
	if err := h.runner.verifyMigrationContinuity(c, nil); err == nil {
		t.Fatal("verifyMigrationContinuity accepted empty raw")
	}
	if err := h.runner.verifyMigrationContinuity(c, []byte("{bad")); err == nil {
		t.Fatal("verifyMigrationContinuity accepted corrupt JSON")
	}
	if err := h.runner.verifyMigrationContinuity(c, raw); err != nil {
		t.Fatalf("verifyMigrationContinuity(unchanged): %v", err)
	}

	mismatch := cont
	mismatch.SourceReplyID = "other-reply-id"
	if err := h.runner.verifyMigrationContinuityValue(c, mismatch); err == nil {
		t.Fatal("verifyMigrationContinuityValue accepted changed identity")
	}
	if err := h.runner.verifyMigrationContinuityRecord(c, mismatch); err == nil {
		t.Fatal("verifyMigrationContinuityRecord accepted changed identity")
	}
	mismatch = cont
	mismatch.RecordDigest = "different-digest"
	if err := h.runner.verifyMigrationContinuityRecord(c, mismatch); err == nil {
		t.Fatal("verifyMigrationContinuityRecord accepted changed record digest")
	}
}

func TestMigrationContinuityDirEvidenceAt(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	ev, err := migrationDirEvidenceAt(missing, func(string) ([]string, error) { return nil, nil })
	if err != nil {
		t.Fatalf("missing dir evidence: %v", err)
	}
	if ev != (migrationDirEvidence{}) || !ev.valid() {
		t.Fatalf("missing dir evidence = %+v valid=%v, want zero valid", ev, ev.valid())
	}

	empty := t.TempDir()
	ev, err = migrationDirEvidenceAt(empty, func(string) ([]string, error) { return nil, nil })
	if err != nil {
		t.Fatalf("empty dir evidence: %v", err)
	}
	if !ev.Present || ev.Stamp.Identity == "" || ev.NameCount != 0 || ev.NamesDigest != "" || !ev.valid() {
		t.Fatalf("empty dir evidence = %+v valid=%v", ev, ev.valid())
	}

	populated := t.TempDir()
	for _, name := range []string{"b-entry", "a-entry"} {
		if err := os.WriteFile(filepath.Join(populated, name), []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	first, err := migrationDirEvidenceAt(populated, func(string) ([]string, error) {
		return []string{"b-entry", "a-entry"}, nil
	})
	if err != nil {
		t.Fatalf("populated dir evidence: %v", err)
	}
	second, err := migrationDirEvidenceAt(populated, func(string) ([]string, error) {
		return []string{"a-entry", "b-entry"}, nil
	})
	if err != nil {
		t.Fatalf("populated dir evidence reordered: %v", err)
	}
	if first != second || !first.Present || first.NameCount != 2 || first.NamesDigest == "" || !first.valid() {
		t.Fatalf("populated dir evidence = %+v vs %+v", first, second)
	}
	wantDigest, err := migrationNamesDigest([]string{"a-entry", "b-entry"})
	if err != nil || first.NamesDigest != wantDigest {
		t.Fatalf("names digest = %q want %q err=%v", first.NamesDigest, wantDigest, err)
	}

	if _, err := migrationDirEvidenceAt(t.TempDir(), func(string) ([]string, error) {
		return nil, errors.New("list failed")
	}); err == nil {
		t.Fatal("migrationDirEvidenceAt accepted list failure")
	}
	file := filepath.Join(t.TempDir(), "regular-file")
	if err := os.WriteFile(file, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := migrationDirEvidenceAt(file, func(string) ([]string, error) { return nil, nil }); err == nil {
		t.Fatal("migrationDirEvidenceAt accepted a regular file")
	}
	if _, err := migrationDirEvidenceAt("", func(string) ([]string, error) { return nil, nil }); err == nil {
		t.Fatal("migrationDirEvidenceAt accepted an empty path")
	}
}

func TestMigrationContinuityDigestHelpers(t *testing.T) {
	base := func() Record {
		return Record{
			ReplyID: "replyid1", WSKey: "wskey1", Root: "/tmp/root", Backend: BackendClaude,
			Lead: true, Sends: 1, LastActiveAt: "t0",
		}
	}
	digestA, err := migrationRecordDigest(base())
	if err != nil {
		t.Fatal(err)
	}
	digestB, err := migrationRecordDigest(base())
	if err != nil {
		t.Fatal(err)
	}
	if digestA == "" || digestA != digestB {
		t.Fatalf("record digest deterministic = %q vs %q", digestA, digestB)
	}
	mutations := map[string]func(*Record){
		"sends":     func(r *Record) { r.Sends++ },
		"mail":      func(r *Record) { r.Mail = append(r.Mail, "claimed") },
		"redirect":  func(r *Record) { r.RedirectTo = "other" },
		"closed":    func(r *Record) { r.ClosedAt = "closed" },
		"turn open": func(r *Record) { r.TurnOpen = true },
		"compaction": func(r *Record) {
			r.PendingCompaction = &PendingCompaction{Note: "pending"}
		},
	}
	for name, mutate := range mutations {
		rec := base()
		mutate(&rec)
		got, err := migrationRecordDigest(rec)
		if err != nil {
			t.Fatalf("%s digest: %v", name, err)
		}
		if got == digestA {
			t.Fatalf("record digest ignored %s change", name)
		}
	}

	if got, err := migrationNamesDigest(nil); err != nil || got != "" {
		t.Fatalf("nil names digest = %q err=%v, want empty", got, err)
	}
	namesA, err := migrationNamesDigest([]string{"a", "b"})
	if err != nil {
		t.Fatal(err)
	}
	namesB, err := migrationNamesDigest([]string{"a", "c"})
	if err != nil {
		t.Fatal(err)
	}
	if namesA == "" || namesA == namesB {
		t.Fatalf("names digests = %q vs %q, want distinct nonempty", namesA, namesB)
	}

	if !migrationContinuityMatchesFile(t.TempDir()) {
		t.Fatal("migrationContinuityMatchesFile rejected an existing directory")
	}
	if migrationContinuityMatchesFile(filepath.Join(t.TempDir(), "missing")) {
		t.Fatal("migrationContinuityMatchesFile accepted a missing path")
	}

	baseCont := migrationContinuity{
		Version: migrationContinuityVersion, SourceReplyID: "rid", SourceWSKey: "key", SourceRoot: "/root", RecordDigest: "digest",
	}
	if !baseCont.equal(baseCont) {
		t.Fatal("continuity equality failed for identical values")
	}
	changes := []func(*migrationContinuity){
		func(c *migrationContinuity) { c.Version++ },
		func(c *migrationContinuity) { c.SourceReplyID = "other" },
		func(c *migrationContinuity) { c.SourceWSKey = "other" },
		func(c *migrationContinuity) { c.SourceRoot = "other" },
		func(c *migrationContinuity) { c.RecordDigest = "other" },
		func(c *migrationContinuity) { c.RingDigest = "other" },
		func(c *migrationContinuity) { c.HeldInbox.NameCount = 1 },
		func(c *migrationContinuity) { c.DrainedInbox.NameCount = 1 },
		func(c *migrationContinuity) { c.ClaimedInbox.NameCount = 1 },
	}
	for i, change := range changes {
		other := baseCont
		change(&other)
		if baseCont.equal(other) {
			t.Fatalf("continuity equality ignored change %d", i)
		}
	}
}

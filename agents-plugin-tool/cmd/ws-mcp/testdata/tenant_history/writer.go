// Command tenant-history-producer writes frozen data using the module in which
// it is compiled. Copy this file into cmd/tenant-history-producer in each pinned
// git archive; never compile it against the consumer's current module.
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

const stamp = "2026-12-01T12:00:00Z"
const project = "/fixture/project"
const unknownKey = "fixture_future_member"

type fixtureCase struct {
	Name             string          `json:"name"`
	ReplyID          string          `json:"reply_id"`
	Backend          string          `json:"backend"`
	SessionID        string          `json:"backend_session_id"`
	HolderID         string          `json:"holder_id"`
	RawChildID       string          `json:"raw_child_id"`
	HolderSeq        uint64          `json:"holder_seq"`
	Lead             bool            `json:"lead"`
	Multiplexer      bool            `json:"simulated_multiplexer_enabled"`
	RingFormat       string          `json:"ring_format"`
	ExitCode         *int            `json:"exit_code"`
	ExitSignal       *int            `json:"exit_signal"`
	ExitReason       string          `json:"exit_reason"`
	StoppedAt        string          `json:"stopped_at"`
	UserText         string          `json:"user_text"`
	ReplyText        string          `json:"reply_text"`
	RingNames        []string        `json:"ring_names"`
	SnapshotPath     string          `json:"snapshot_path"`
	RegistrationPath string          `json:"registration_path"`
	CredentialMarker string          `json:"credential_marker"`
	Unknown          json.RawMessage `json:"unknown_member"`
}

type member struct {
	Path   string `json:"path"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}

type provenance struct {
	Baseline      string        `json:"baseline"`
	Source        string        `json:"source_commit"`
	BinarySHA256  string        `json:"producer_binary_sha256"`
	GoVersion     string        `json:"go_version"`
	Compiler      string        `json:"compiler"`
	GOOS          string        `json:"goos"`
	GOARCH        string        `json:"goarch"`
	ArchiveSHA256 string        `json:"archive_sha256"`
	Cases         []fixtureCase `json:"cases"`
	Members       []member      `json:"members"`
}

func check(err error) {
	if err != nil {
		panic(err)
	}
}

func digest(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func number(n int) *int { return &n }

func cases(baseline string) []fixtureCase {
	core := "102030405060708090a0b0c0d0e0f001"
	pty := "102030405060708090a0b0c0d0e0f002"
	agy := "102030405060708090a0b0c0d0e0f003"
	out := []fixtureCase{
		{Name: "corelead", Backend: "pi", RawChildID: core + ":1", Lead: true, HolderSeq: 11, ExitCode: number(0)},
		{Name: "coreworker", Backend: "claude", RawChildID: core + ":2", HolderSeq: 21, ExitCode: number(7)},
		{Name: "ptyterminal", Backend: "terminal", RawChildID: pty + ":1", Lead: true, HolderSeq: 31, ExitSignal: number(15)},
		{Name: "agydisabled", Backend: "agy", RawChildID: core + ":3", Lead: true, HolderSeq: 41, ExitCode: number(0)},
		{Name: "agyenabled", Backend: "agy", RawChildID: agy + ":1", Lead: true, Multiplexer: true, HolderSeq: 51, ExitCode: number(9)},
		{Name: "unresolved", Backend: "agy", RawChildID: agy + ":2", Multiplexer: true, HolderSeq: 61},
	}
	if baseline == "development" {
		out = append(out,
			fixtureCase{Name: "codexenabled", Backend: "codex", RawChildID: "102030405060708090a0b0c0d0e0f004:1", Lead: true, Multiplexer: true, HolderSeq: 71, ExitCode: number(3)},
			fixtureCase{Name: "framedenabled", Backend: "pi", RawChildID: "102030405060708090a0b0c0d0e0f005:1", Lead: true, Multiplexer: true, HolderSeq: 81, ExitCode: number(0)},
		)
	}
	for i := range out {
		c := &out[i]
		c.SessionID = fmt.Sprintf("05511000-0000-4000-8000-%012d", i+1)
		prefix := "gc-"
		if c.Name == "ptyterminal" {
			prefix = "gp-"
		}
		if c.Multiplexer {
			prefix = "gs-"
		}
		c.HolderID = prefix + strings.ReplaceAll(c.RawChildID, ":", "-")
		c.RingFormat = "segmented"
		if c.Name == "ptyterminal" {
			c.RingFormat = "legacy-entry"
		}
		c.CredentialMarker = "fixture-nonsecret-" + baseline + "-" + c.Name
		c.ReplyID = wslive.NewState(c.CredentialMarker).ReplyID()
		c.Unknown = json.RawMessage(fmt.Sprintf("{\"marker\":%q,\"ordinal\":%d}", "retain-"+baseline+"-"+c.Name, i+1))
		c.UserText = baseline + "/" + c.Name + ": user payload α"
		c.ReplyText = baseline + "/" + c.Name + ": retained reply β"
		c.SnapshotPath = "sessions/" + c.ReplyID + "/snapshot.json"
		c.RegistrationPath = "sessions/" + c.ReplyID + "/registration.json"
		if c.ExitCode != nil || c.ExitSignal != nil {
			c.ExitReason = "exit"
			if c.ExitSignal != nil {
				c.ExitReason = "signal"
			}
			c.StoppedAt = "2026-12-01T12:01:00Z"
		}
		for j := 0; j < 2; j++ {
			c.RingNames = append(c.RingNames, fmt.Sprintf("20261201T1200%02d.000000000Z-%08x.json", j, (i+1)*16+j))
		}
	}
	return out
}

func writeCase(ctx context.Context, store *wsmeta.Store, root string, c fixtureCase) {
	rec := wsagent.Record{
		SchemaVersion: 1, ReplyID: c.ReplyID, Profile: "fixture", Backend: c.Backend,
		Root: project, Cwd: project, SessionID: c.SessionID, WSKey: c.CredentialMarker,
		Capability: c.CredentialMarker, MCPToken: c.CredentialMarker, MCPHolder: c.HolderID,
		HolderID: c.HolderID, HolderSeq: c.HolderSeq, Lead: c.Lead, CreatedAt: stamp,
		Label: c.Name, Listed: true, TurnOpen: c.StoppedAt == "",
	}
	// Exercise the historical typed record's unknown-field round trip before
	// passing its bytes to the historical public database writer.
	raw, err := json.Marshal(rec)
	check(err)
	var fields map[string]json.RawMessage
	check(json.Unmarshal(raw, &fields))
	fields[unknownKey] = c.Unknown
	raw, err = json.Marshal(fields)
	check(err)
	check(json.Unmarshal(raw, &rec))
	raw, err = json.Marshal(rec)
	check(err)
	check(wsagent.ValidateLegacyRecord("", c.ReplyID, raw))
	check(store.PutRecord(ctx, c.ReplyID, "fixture-session-generation", raw))

	reg := wsdashboard.Registration{
		ReplyID: c.ReplyID, Project: project, Harness: c.Backend,
		Agent: !c.Lead, Hosted: c.Lead, RegisteredAt: stamp, HeartbeatAt: stamp,
		HostStopped: c.StoppedAt != "", HostExitCode: c.ExitCode,
		HostExitSignal: c.ExitSignal, HostExitReason: c.ExitReason, HostStoppedAt: c.StoppedAt,
	}
	check(wsdashboard.WriteRegistration(root, reg))

	session := wsdashboard.SessionDir(root, c.ReplyID)
	st := wslive.NewState(c.CredentialMarker)
	st.SetAdapter(c.Backend)
	snap := st.Snapshot(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC).UnixMilli()).ForDisk()
	snap.HolderID, snap.HolderSeq = c.HolderID, &c.HolderSeq
	if c.StoppedAt == "" {
		// Outstanding evidence must stay unresolved; an old timestamp does not
		// establish completion. This is serialized history, not live RAM proof.
		snap.Lead.Phase = "thinking"
		snap.Lead.Caption = "unresolved: no durable exit"
	} else {
		snap.Lead.Phase = "idle"
		snap.Lead.Caption = c.ReplyText
	}
	raw, err = json.Marshal(snap)
	check(err)
	// Snapshot has no public file writer. Encode the actual historical
	// State.Snapshot.ForDisk projection, with explicit historical holder coverage.
	check(os.WriteFile(wslive.SnapshotPath(session), append(raw, '\n'), 0600))

	records := []wslive.RingRecord{
		{Name: c.RingNames[0], RingEntry: wslive.RingEntry{Kind: "user", Text: c.UserText}},
		{Name: c.RingNames[1], RingEntry: wslive.RingEntry{Kind: "reply", Text: c.ReplyText}},
	}
	ring := wslive.RingDir(session)
	var release func() error
	if c.RingFormat == "segmented" {
		release = wslive.PinRing(ring)
	}
	n, err := wslive.SeedRing(ring, records)
	check(err)
	if n != len(records) {
		panic("historical ring writer dropped records")
	}
	if release != nil {
		check(release())
	}
	// Self-check each frozen producer through its own production readers.
	got, err := wslive.ReadRing(ring)
	check(err)
	if len(got) != 2 || got[0].Name != c.RingNames[0] || got[0].Text != c.UserText ||
		got[1].Name != c.RingNames[1] || got[1].Text != c.ReplyText {
		panic("historical ring reader mismatch")
	}
	saved, ok, err := store.Record(ctx, c.ReplyID)
	check(err)
	if !ok {
		panic("historical metadata reader lost record")
	}
	var savedFields map[string]json.RawMessage
	check(json.Unmarshal(saved.JSON, &savedFields))
	if !bytes.Equal(savedFields[unknownKey], c.Unknown) {
		panic("unknown field lost")
	}
	var decoded wsagent.Record
	check(json.Unmarshal(saved.JSON, &decoded))
	if decoded.ReplyID != c.ReplyID || decoded.SessionID != c.SessionID ||
		decoded.HolderID != c.HolderID || decoded.HolderSeq != c.HolderSeq ||
		decoded.WSKey != c.CredentialMarker || decoded.Capability != c.CredentialMarker ||
		decoded.MCPToken != c.CredentialMarker || decoded.MCPHolder != c.HolderID {
		panic("historical record identity or credential mismatch")
	}
	snapshot, err := wslive.ReadSnapshot(wslive.SnapshotPath(session))
	check(err)
	if snapshot.ReplyID != c.ReplyID || snapshot.HolderID != c.HolderID ||
		snapshot.HolderSeq == nil || *snapshot.HolderSeq != c.HolderSeq {
		panic("historical snapshot identity or coverage mismatch")
	}
	row, err := wsdashboard.ReadRegistration(root, c.ReplyID)
	check(err)
	exits, err := json.Marshal([]any{row.HostExitCode, row.HostExitSignal, row.HostExitReason, row.HostStoppedAt})
	check(err)
	wantExits, err := json.Marshal([]any{c.ExitCode, c.ExitSignal, c.ExitReason, c.StoppedAt})
	check(err)
	if !bytes.Equal(exits, wantExits) || row.HostStopped != (c.StoppedAt != "") {
		panic("historical durable exit mismatch")
	}
}

func archive(root, output string) []member {
	var paths []string
	check(filepath.WalkDir(root, func(p string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("irregular member")
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		paths = append(paths, filepath.ToSlash(rel))
		return nil
	}))
	sort.Strings(paths)
	f, err := os.Create(output)
	check(err)
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	var members []member
	for _, p := range paths {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(p)))
		check(err)
		check(tw.WriteHeader(&tar.Header{Name: p, Mode: 0600, Size: int64(len(raw)), ModTime: time.Unix(0, 0), Format: tar.FormatUSTAR}))
		_, err = tw.Write(raw)
		check(err)
		members = append(members, member{Path: p, Bytes: int64(len(raw)), SHA256: digest(raw)})
	}
	check(tw.Close())
	check(gz.Close())
	check(f.Close())
	return members
}

func main() {
	baseline := flag.String("baseline", "", "release or development")
	output := flag.String("out", "", "archive output path")
	flag.Parse()
	sources := map[string]string{
		"release":     "d5135abab00c747c5afaf47ad0e8e805f72bb402",
		"development": "48e01392ad8160a6be1d502cbc17e05dd9a1a68a",
	}
	if sources[*baseline] == "" || *output == "" {
		panic("baseline and out required")
	}
	root, err := os.MkdirTemp("", "tenant-history-data-")
	check(err)
	defer os.RemoveAll(root)
	ctx := context.Background()
	store, err := wsmeta.Open(root, wsmeta.Options{Now: func() time.Time {
		v, err := time.Parse(time.RFC3339, stamp)
		check(err)
		return v
	}, CheckpointIdle: -1, CheckpointMaxDirtyAge: -1, CheckpointMaxWrites: -1})
	check(err)
	// Commit an empty historical store before public record writes. No
	// legacy files are imported, fenced or migrated by this producer.
	_, err = store.Commit(ctx, wsmeta.CommitOptions{})
	check(err)
	p := provenance{Baseline: *baseline, Source: sources[*baseline], Cases: cases(*baseline),
		GoVersion: runtime.Version(), Compiler: runtime.Compiler, GOOS: runtime.GOOS, GOARCH: runtime.GOARCH}
	for _, c := range p.Cases {
		writeCase(ctx, store, root, c)
	}
	check(store.Close()) // folds WAL; the portable fixture needs only metadata.sqlite
	p.Members = archive(root, *output)
	raw, err := os.ReadFile(*output)
	check(err)
	p.ArchiveSHA256 = digest(raw)
	executable, err := os.Executable()
	check(err)
	raw, err = os.ReadFile(executable)
	check(err)
	p.BinarySHA256 = digest(raw)
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	check(enc.Encode(p))
}

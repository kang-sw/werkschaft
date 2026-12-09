//go:build !windows

package wslockremote

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSftpLegacyHeaderKeepsUpfrontHashes(t *testing.T) {
	remote := t.TempDir()
	putSync(t, remote, "a", "aaa")
	putSync(t, remote, "b", "bbb")
	f := newSyncFixture(t, remote)
	ch, err := f.Open(f.ctx, "sftp_push", nil, ".")
	mustSync(t, err)
	e := entry{Path: ".", Type: "dir", Mode: 0755, Mtime: 1700000000}
	mustSync(t, writeMessage(ch, syncMessage{Entry: &e}))
	stage, err := readMessage(ch)
	mustSync(t, err)
	if stage.Stage == "" || stage.LazyHash {
		t.Fatalf("legacy stage=%+v", stage)
	}
	var manifest []syncMessage
	for {
		m, err := readMessage(ch)
		mustSync(t, err)
		if m.Done {
			break
		}
		if m.Entry == nil || m.Entry.Type != "file" || len(m.SHA256) != 64 {
			t.Fatalf("legacy manifest=%+v", m)
		}
		manifest = append(manifest, m)
	}
	if len(manifest) != 2 {
		t.Fatal(manifest)
	}
	// Desired follows immediately: a legacy caller sends no hash round-trip.
	for _, m := range manifest {
		mustSync(t, writeMessage(ch, syncMessage{Entry: m.Entry}))
	}
	mustSync(t, writeMessage(ch, syncMessage{Done: true}))
	mustSync(t, writeMessage(ch, syncMessage{Done: true}))
	mustSync(t, writeMessage(ch, syncMessage{Done: true}))
	mustSync(t, ch.CloseWrite())
	ack, err := readMessage(ch)
	mustSync(t, err)
	if !ack.Done {
		t.Fatal(ack)
	}
	_, err = io.Copy(io.Discard, ch)
	mustSync(t, err)
}

func TestSftpLazyRequestedWithoutStageAckUsesLegacy(t *testing.T) {
	fakeSyncClients(t)
	local := t.TempDir()
	putSync(t, local, "file", "body")
	info, err := os.Stat(filepath.Join(local, "file"))
	mustSync(t, err)
	e, err := describe(local, "file", info)
	mustSync(t, err)
	hash, err := fileHash(context.Background(), local, "file")
	mustSync(t, err)
	// A scripted older worker sees the request but does not acknowledge it.
	left, right := pair(t, ConnOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	f := &syncFixture{t: t, ctx: ctx, controller: left, worker: right, errors: make(chan error, 1)}
	done := make(chan error, 1)
	go func() {
		done <- func() error {
			req := <-right.Controls()
			ch := right.Channel(req.Channel)
			defer ch.CloseWrite()
			if err := right.SendControl(Control{Type: ControlOpened, Channel: req.Channel}); err != nil {
				return err
			}
			header, err := readMessage(ch)
			if err != nil {
				return err
			}
			if !header.LazyHash {
				return fmt.Errorf("controller did not request lazy hashing")
			}
			for _, m := range []syncMessage{{Stage: "/unused-stage"}, {Entry: &e, SHA256: hash}, {Done: true}} {
				if err := writeMessage(ch, m); err != nil {
					return err
				}
			}
			// With no ack, the first entry must be the desired local manifest,
			// followed by only desired Done, needed Done and apply Done.
			m, err := readMessage(ch)
			if err != nil {
				return err
			}
			if m.Entry == nil || *m.Entry != e {
				return fmt.Errorf("unexpected desired entry: %+v", m)
			}
			for i := 0; i < 3; i++ {
				m, err := readMessage(ch)
				if err != nil {
					return err
				}
				if !m.Done {
					return fmt.Errorf("unexpected legacy message %d: %+v", i, m)
				}
			}
			return writeMessage(ch, syncMessage{Done: true})
		}()
	}()
	p := SyncPlan{LocalRoot: local, Dirs: []string{"."}, Transport: f, Profile: Profile{Host: "host"}, Hello: Control{Features: []string{FeatureSyncLazyHash}}}
	mustSync(t, (sftpSyncDriver{}).Push(ctx, p))
	mustSync(t, result(t, "legacy no-ack worker", done))
}

type hashBatchWire struct {
	in  *bytes.Reader
	out bytes.Buffer
}

func (w *hashBatchWire) Read(p []byte) (int, error)  { return w.in.Read(p) }
func (w *hashBatchWire) Write(p []byte) (int, error) { return w.out.Write(p) }

func hashWire(t *testing.T, messages ...syncMessage) *hashBatchWire {
	t.Helper()
	var input bytes.Buffer
	for _, m := range messages {
		mustSync(t, writeMessage(&input, m))
	}
	return &hashBatchWire{in: bytes.NewReader(input.Bytes())}
}

func TestSftpLazyHashRejectsInvalidRequests(t *testing.T) {
	root := t.TempDir()
	putSync(t, root, "file", "body")
	info, err := os.Stat(filepath.Join(root, "file"))
	mustSync(t, err)
	e, err := describe(root, "file", info)
	mustSync(t, err)
	changed, absent, dir := e, e, e
	changed.Mtime++
	absent.Path = "missing"
	dir.Path, dir.Type, dir.Size = "dir", "dir", 0
	for name, requests := range map[string][]syncMessage{
		"missing entry":    {{}},
		"absent":           {{Entry: &absent}},
		"changed metadata": {{Entry: &changed}},
		"directory":        {{Entry: &dir}},
		"duplicate":        {{Entry: &e}, {Entry: &e}},
	} {
		t.Run(name, func(t *testing.T) {
			requests = append(requests, syncMessage{Done: true})
			wire := hashWire(t, requests...)
			err := serveSftpHashes(context.Background(), wire, root, []entry{e, dir})
			if err == nil {
				t.Fatal("invalid request accepted")
			}
			if wire.out.Len() != 0 {
				t.Fatal("responded before validating the whole request batch")
			}
		})
	}
}

func TestSftpLazyHashResponseOrderAndTermination(t *testing.T) {
	a, b := entry{Path: "a", Type: "file"}, entry{Path: "b", Type: "file"}
	for name, responses := range map[string][]syncMessage{
		"out of order":   {{Entry: &b, SHA256: "hash"}, {Entry: &a, SHA256: "hash"}, {Done: true}},
		"early done":     {{Done: true}},
		"missing hash":   {{Entry: &a}},
		"extra response": {{Entry: &a, SHA256: "hash"}, {Entry: &b, SHA256: "hash"}, {Entry: &a, SHA256: "hash"}},
	} {
		t.Run(name, func(t *testing.T) {
			wire := hashWire(t, responses...)
			if err := requestSftpHashes(wire, []entry{a, b}, map[string]syncMessage{}); err == nil {
				t.Fatal("invalid response accepted")
			}
		})
	}
	wire := hashWire(t, syncMessage{Done: true})
	mustSync(t, requestSftpHashes(wire, nil, nil))
	m, err := readMessage(&wire.out)
	mustSync(t, err)
	if !m.Done || wire.out.Len() != 0 {
		t.Fatal("empty batch must still send exactly Done")
	}
}

func TestSftpLazyHashBatchBeyondChannelCredit(t *testing.T) {
	root := t.TempDir()
	var entries []entry
	for i := 0; i < 80; i++ {
		name := fmt.Sprintf("file-%03d-%s", i, strings.Repeat("x", 80))
		putSync(t, root, name, "body")
		info, err := os.Stat(filepath.Join(root, name))
		mustSync(t, err)
		e, err := describe(root, name, info)
		mustSync(t, err)
		entries = append(entries, e)
	}
	left, right := pair(t, ConnOptions{Window: 512})
	id := left.NextChannel()
	ch, peer := left.Channel(id), right.Channel(id)
	done := make(chan error, 1)
	go func() { done <- serveSftpHashes(context.Background(), peer, root, entries) }()
	remote := make(map[string]syncMessage)
	for _, e := range entries {
		remote[e.Path] = syncMessage{Entry: &e}
	}
	mustSync(t, requestSftpHashes(ch, entries, remote))
	mustSync(t, result(t, "hash batch beyond channel credit", done))
	for _, m := range remote {
		if len(m.SHA256) != 64 {
			t.Fatal(m)
		}
	}
}

func TestSftpFallbackForcesContentCheckWithoutV2(t *testing.T) {
	local, remote := t.TempDir(), t.TempDir()
	putSync(t, local, "file", "new")
	putSync(t, remote, "file", "old")
	f := newSyncFixture(t, remote)
	missing := &sftpClientResolver{goos: "linux", lookPath: func(string, []string) (string, error) { return "", os.ErrNotExist }}
	p := SyncPlan{LocalRoot: local, Dirs: []string{"."}, Transport: f, Profile: Profile{Host: "host"}}
	mustSync(t, PushSyncDrivers(f.ctx, []SyncDriver{sftpSyncDriver{clients: missing}, muxSyncDriver(SyncDriverTar)}, p))
	checkSftpFile(t, remote, "file", "new", 1700000000, 0755)
}

func TestSftpFutureMtimeIsRacy(t *testing.T) {
	fakeSyncClients(t)
	local, remote := t.TempDir(), t.TempDir()
	putSync(t, local, "file", "body")
	f := newSyncFixture(t, remote)
	p := SyncPlan{LocalRoot: local, Dirs: []string{"."}, Transport: f, Profile: Profile{Host: "host"}, Hello: Control{Features: []string{FeatureSyncLazyHash}}, now: func() time.Time { return time.Unix(1600000000, 0) }}
	mustSync(t, (sftpSyncDriver{}).Push(f.ctx, p))
	checkSftpFile(t, remote, "file", "body", 1700000001, 0755)
}

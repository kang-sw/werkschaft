package wslockremote

import (
	"archive/tar"
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type tarRecordingTuner struct {
	tier       CompressionTier
	calls      int
	compressed bool
	stats      TransferStats
}

func (t *tarRecordingTuner) Tier(d string) CompressionTier {
	if d != DirectionUpload {
		panic(d)
	}
	return t.tier
}
func (t *tarRecordingTuner) Observe(d string, s TransferStats, compressed bool) {
	if d != DirectionUpload {
		panic(d)
	}
	t.calls++
	t.compressed, t.stats = compressed, s
}

// Keep the existing byte recorder while exercising the production reply opener.
func tarReplyRouter(t *testing.T, f *syncFixture) *OpenRouter {
	t.Helper()
	router := NewOpenRouter(f.controller)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for m := range f.controller.Controls() {
			router.Route(m)
		}
	}()
	t.Cleanup(func() {
		_ = f.controller.Close()
		wstestutil.WaitSignal(t, "tar reply router stopped", done)
	})
	return router
}

func tarUploadWire(t *testing.T, wire []byte) (syncMessage, []syncMessage, syncMessage, map[string]int64) {
	t.Helper()
	r := bytes.NewReader(wire)
	header, err := readMessage(r)
	mustSync(t, err)
	var manifest []syncMessage
	for {
		m, err := readMessage(r)
		mustSync(t, err)
		if m.Done {
			break
		}
		manifest = append(manifest, m)
	}
	var codec syncMessage
	if header.Codec == CodecZstd {
		codec, err = readMessage(r)
		mustSync(t, err)
	}
	receiver, err := newTransferReceiver(r, codec.Codec)
	mustSync(t, err)
	defer receiver.Release()
	tr := tar.NewReader(receiver)
	content := map[string]int64{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		mustSync(t, err)
		if h.Typeflag == tar.TypeReg && h.PAXRecords[metadataKey] != "1" {
			content[h.Name] = h.Size
		}
	}
	mustSync(t, receiver.Finish())
	if r.Len() != 0 {
		t.Fatalf("unconsumed transfer bytes: %d", r.Len())
	}
	return header, manifest, codec, content
}

func TestTarPushTransferMatrix(t *testing.T) {
	for _, reply := range []bool{false, true} {
		for _, features := range [][]string{nil, {FeatureTransferZstd}, {FeatureBulkMuxWindow}, {FeatureTransferZstd, FeatureBulkMuxWindow, FeatureTarLazyHash}} {
			t.Run(fmt.Sprintf("reply=%v/%s", reply, strings.Join(features, "+")), func(t *testing.T) {
				local, remote := t.TempDir(), t.TempDir()
				body := strings.Repeat("compressible upload\n", 70000)
				putSync(t, local, "tree/nested/file.txt", body)
				f := newSyncFixture(t, remote)
				var op Opener = f
				if reply {
					op = tarReplyRouter(t, f)
				}
				tuner := &tarRecordingTuner{tier: TierFastest}
				mustSync(t, PushSync(f.ctx, op, SyncOptions{LocalRoot: local, Dirs: []string{"tree"}, Transport: "tar", Features: features, Tuner: tuner}))
				assertFetchFile(t, remote, "tree/nested/file.txt", body)
				header, _, codec, _ := tarUploadWire(t, f.record.take())
				zstd := reply && HasFeature(features, FeatureTransferZstd)
				bulk := reply && HasFeature(features, FeatureBulkMuxWindow)
				if (header.BulkWindow == DefaultBulkWindow) != bulk || (header.Codec == CodecZstd) != zstd {
					t.Fatalf("header=%+v zstd=%v bulk=%v", header, zstd, bulk)
				}
				wantCalls := 0
				if zstd {
					wantCalls = 1
					if codec.Codec != CodecZstd || codec.CodecLevel != CompressionFastest || !tuner.compressed || tuner.stats.RawBytes <= tuner.stats.WireBytes {
						t.Fatalf("codec=%+v tuner=%+v", codec, tuner)
					}
				}
				if tuner.calls != wantCalls {
					t.Fatalf("observations=%d want %d", tuner.calls, wantCalls)
				}
				f.worker.mu.Lock()
				for _, ch := range f.worker.channels {
					ch.mu.Lock()
					want := DefaultWindow
					if bulk {
						want = DefaultBulkWindow
					}
					if ch.maxAllowance != want {
						t.Errorf("receive cap=%d want %d", ch.maxAllowance, want)
					}
					ch.mu.Unlock()
				}
				f.worker.mu.Unlock()
			})
		}
	}
}

func TestTarPushTransferPostDeltaBypass(t *testing.T) {
	for _, tc := range []struct {
		name, codec string
		tier        CompressionTier
		prepare     func(*testing.T, string, string)
	}{
		{"tiny delta beside unchanged binaries", CodecNone, TierFastest, func(t *testing.T, local, remote string) {
			body := strings.Repeat("a", 2<<20)
			putSync(t, local, "tree/unchanged.bin", body)
			putSync(t, remote, "tree/unchanged.bin", body)
			putSync(t, local, "tree/source.go", "changed source")
		}},
		{"metadata excluded", CodecNone, TierFastest, func(t *testing.T, local, remote string) {
			body := strings.Repeat("a", 2<<20)
			putSync(t, local, "tree/metadata.bin", body)
			putSync(t, remote, "tree/metadata.bin", body)
			stamp := time.Unix(1700000100, 0)
			mustSync(t, os.Chtimes(filepath.Join(local, "tree/metadata.bin"), stamp, stamp))
			putSync(t, local, "tree/source.go", "small")
		}},
		{"precompressed dominance", CodecNone, TierFastest, func(t *testing.T, local, _ string) {
			putSync(t, local, "tree/archive.zip", strings.Repeat("z", 4*65536))
			putSync(t, local, "tree/source.txt", strings.Repeat("s", 65536))
		}},
		{"mixed compressible", CodecZstd, TierDefault, func(t *testing.T, local, _ string) {
			putSync(t, local, "tree/archive.zip", strings.Repeat("z", 65536))
			putSync(t, local, "tree/source.txt", strings.Repeat("s", 4*65536))
		}},
		{"adaptive off keeps sampling", CodecNone, TierOff, func(t *testing.T, local, _ string) {
			putSync(t, local, "tree/source.txt", strings.Repeat("s", 1<<20))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			local, remote := t.TempDir(), t.TempDir()
			tc.prepare(t, local, remote)
			f := newSyncFixture(t, remote)
			router := tarReplyRouter(t, f)
			tuner := &tarRecordingTuner{tier: tc.tier}
			mustSync(t, PushSync(f.ctx, router, SyncOptions{LocalRoot: local, Dirs: []string{"tree"}, Transport: "tar", Features: []string{FeatureTransferZstd, FeatureBulkMuxWindow}, Tuner: tuner}))
			_, _, codec, content := tarUploadWire(t, f.record.take())
			if codec.Codec != tc.codec || tuner.calls != 1 || tuner.compressed != (tc.codec == CodecZstd) || tuner.stats.WireBytes == 0 {
				t.Fatalf("codec=%+v tuner=%+v", codec, tuner)
			}
			if tc.codec == CodecZstd && codec.CodecLevel != tc.tier.Level() || tc.codec == CodecNone && codec.CodecLevel != "" {
				t.Fatal(codec)
			}
			if _, ok := content["metadata.bin"]; ok {
				t.Fatal("metadata-only entry carried content")
			}
			if tc.tier == TierOff && tuner.stats.WireBytes < QualifyingWireBytes {
				t.Fatalf("TierOff did not produce qualifying raw sample: %+v", tuner.stats)
			}
		})
	}
}

func TestTarPushTransferSymlinkAndSingleFile(t *testing.T) {
	for _, single := range []bool{false, true} {
		t.Run(fmt.Sprint(single), func(t *testing.T) {
			local, remote := t.TempDir(), t.TempDir()
			body := strings.Repeat("nested payload\n", 100000)
			putSync(t, local, "tree/nested/file", body)
			putSync(t, remote, "tree/nested/sibling", "keep")
			if !single && runtime.GOOS != "windows" {
				mustSync(t, os.Symlink("nested/file", filepath.Join(local, "tree/link")))
			}
			f := newSyncFixture(t, remote)
			router := tarReplyRouter(t, f)
			dir := "tree"
			if single {
				dir = "tree/nested/file"
			}
			tuner := &tarRecordingTuner{tier: TierBetter}
			mustSync(t, (muxSyncDriver(SyncDriverTar)).Push(f.ctx, SyncPlan{LocalRoot: local, Dirs: []string{dir}, Transport: router, Tuner: tuner,
				Hello: Control{Features: []string{FeatureSyncFile, FeatureTarLazyHash, FeatureBulkMuxWindow, FeatureTransferZstd}}}))
			assertFetchFile(t, remote, "tree/nested/file", body)
			if single {
				assertFetchFile(t, remote, "tree/nested/sibling", "keep")
			} else if runtime.GOOS != "windows" {
				link, err := os.Readlink(filepath.Join(remote, "tree/link"))
				mustSync(t, err)
				if link != "nested/file" {
					t.Fatal(link)
				}
			}
			if tuner.calls != 1 || !tuner.compressed {
				t.Fatalf("%+v", tuner)
			}
		})
	}
}

// This worker emulates the pre-feature protocol: it ignores unknown JSON
// fields, grants no extra credit and treats the post-manifest stream as raw tar.
func serveOldTarPush(ctx context.Context, ch *Channel, root string) error {
	if _, err := readMessage(ch); err != nil {
		return err
	}
	needed := map[string]entry{}
	for {
		m, err := readMessage(ch)
		if err != nil {
			return err
		}
		if m.Done {
			break
		}
		if m.Entry == nil {
			return fmt.Errorf("missing legacy manifest entry")
		}
		needed[m.Entry.Path] = *m.Entry
		if err := writeMessage(ch, syncMessage{Entry: m.Entry}); err != nil {
			return err
		}
	}
	if err := writeMessage(ch, syncMessage{Done: true}); err != nil {
		return err
	}
	if err := applyTar(ctx, root, ch, "", needed, nil); err != nil {
		return err
	}
	if _, err := io.Copy(io.Discard, ch); err != nil {
		return err
	}
	return writeMessage(ch, syncMessage{Done: true})
}

func TestTarPushTransferOldWorker(t *testing.T) {
	local, remote := t.TempDir(), t.TempDir()
	body := strings.Repeat("legacy raw\n", 100000)
	putSync(t, local, "file", body)
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 0))
	defer cancel()
	a, b := net.Pipe()
	record := &syncRecorder{Writer: a}
	n := testNonce(t)
	c, w := NewConn(a, record, n, ConnOptions{}), NewConn(b, b, n, ConnOptions{})
	mustSync(t, c.Start(ctx))
	mustSync(t, w.Start(ctx))
	t.Cleanup(func() { _ = a.Close(); _ = b.Close(); _ = c.Close(); _ = w.Close() })
	f := &syncFixture{controller: c}
	router := tarReplyRouter(t, f)
	done := make(chan error, 1)
	go func() {
		req := <-w.Controls()
		ch := w.Channel(req.Channel)
		err := w.SendControl(Control{Type: ControlOpened, Channel: req.Channel})
		if err == nil {
			err = serveOldTarPush(ctx, ch, remote)
		}
		if err != nil {
			ch.Reset(err.Error())
		} else {
			err = ch.CloseWrite()
		}
		done <- err
	}()
	tuner := &tarRecordingTuner{tier: TierFastest}
	// An old hello advertises none of the new feature tokens, even though the
	// local opener supports replies and the profile requests compression.
	mustSync(t, PushSync(ctx, router, SyncOptions{LocalRoot: local, Dirs: []string{"."}, Transport: "tar", Tuner: tuner}))
	mustSync(t, result(t, "old tar worker", done))
	header, _, codec, _ := tarUploadWire(t, record.take())
	if header.BulkWindow != 0 || header.Codec != "" || codec.Codec != "" || tuner.calls != 0 {
		t.Fatalf("header=%+v codec=%+v tuner=%+v", header, codec, tuner)
	}
	assertFetchFile(t, remote, "file", body)
}

func TestTarPushTransferBulkBeforeRead(t *testing.T) {
	local := t.TempDir()
	body := strings.Repeat("b", DefaultWindow+65536)
	putSync(t, local, "file", body)
	c, w := pair(t, ConnOptions{})
	f := &syncFixture{controller: c}
	router := tarReplyRouter(t, f)
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 0))
	defer cancel()
	worker := make(chan error, 1)
	go func() {
		worker <- func() error {
			req := <-w.Controls()
			ch := w.Channel(req.Channel)
			if err := w.SendControl(Control{Type: ControlOpened, Channel: req.Channel}); err != nil {
				return err
			}
			header, err := readMessage(ch)
			if err != nil {
				return err
			}
			if header.BulkWindow != DefaultBulkWindow || header.Codec != "" {
				return fmt.Errorf("unexpected bulk-only header: %+v", header)
			}
			if err := ch.grantRecvWindow(header.BulkWindow); err != nil {
				return err
			}
			m, err := readMessage(ch)
			if err != nil {
				return err
			}
			if _, err := readMessage(ch); err != nil {
				return err
			}
			if err := writeMessage(ch, m); err != nil {
				return err
			}
			if err := writeMessage(ch, syncMessage{Done: true}); err != nil {
				return err
			}
			// EOF can arrive with >256 KiB buffered because the receiver has
			// consumed no tar bytes and the sender has the negotiated credit.
			wstestutil.Wait(t, "bulk tar fully buffered before read", func() (bool, string) {
				ch.mu.Lock()
				defer ch.mu.Unlock()
				return ch.eof && len(ch.buf) > DefaultWindow, fmt.Sprintf("eof=%v bytes=%d", ch.eof, len(ch.buf))
			})
			if _, err := io.Copy(io.Discard, ch); err != nil {
				return err
			}
			if err := writeMessage(ch, syncMessage{Done: true}); err != nil {
				return err
			}
			return ch.CloseWrite()
		}()
	}()
	mustSync(t, PushSync(ctx, router, SyncOptions{LocalRoot: local, Dirs: []string{"."}, Transport: "tar", Features: []string{FeatureBulkMuxWindow}}))
	mustSync(t, result(t, "bulk tar worker", worker))
}

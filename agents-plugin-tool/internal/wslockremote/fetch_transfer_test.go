package wslockremote

import (
	"context"
	"io"
	"strings"
	"testing"
)

type fetchRecordingTuner struct {
	calls      int
	compressed bool
	stats      TransferStats
}

func (*fetchRecordingTuner) Tier(string) CompressionTier { return TierFastest }
func (t *fetchRecordingTuner) Observe(d string, s TransferStats, compressed bool) {
	if d != DirectionDownload {
		panic(d)
	}
	t.calls++
	t.compressed = compressed
	t.stats = s
}

// Emulate the old worker's raw stream and empty reply, including no telemetry.
type oldFetchPeer struct{ *OpenRouter }

func (o oldFetchPeer) OpenControlWithReply(ctx context.Context, req Control, opts OpenOptions) (*Opened, error) {
	req.Codec = ""
	req.CodecLevel = ""
	req.BulkWindow = 0
	req.WantStats = false
	opts.Stats = false
	return o.OpenRouter.OpenControlWithReply(ctx, req, opts)
}

func TestFetchTransferMatrix(t *testing.T) {
	for _, old := range []bool{false, true} {
		for _, features := range [][]string{nil, {FeatureTransferZstd}, {FeatureBulkMuxWindow}, {FeatureTransferZstd, FeatureBulkMuxWindow}} {
			t.Run(strings.Join(features, "+")+map[bool]string{true: "/old", false: "/new"}[old], func(t *testing.T) {
				remote, local := t.TempDir(), t.TempDir()
				data := strings.Repeat("compressible payload\n", 70000)
				putSync(t, remote, "out/nested/data.txt", data)
				f := newFetchTestFixture(t, Workspace{Root: remote})
				var op Opener = f.router
				if old {
					op = oldFetchPeer{f.router}
				}
				tuner := &fetchRecordingTuner{}
				status := FetchPathsStatusWithOptions(f.ctx, op, local, []string{"out"}, FetchOptions{Features: features, Tuner: tuner})
				if status.Error != "" {
					t.Fatal(status)
				}
				assertFetchFile(t, local, "out/nested/data.txt", data)
				want := 0
				if !old && HasFeature(features, FeatureTransferZstd) {
					want = 1
				}
				if tuner.calls != want || (want == 1 && (!tuner.compressed || tuner.stats.RawBytes <= tuner.stats.WireBytes)) {
					t.Fatalf("unexpected telemetry: %+v", tuner)
				}
			})
		}
	}
}

func TestFetchTransferSelection(t *testing.T) {
	remote := t.TempDir()
	putSync(t, remote, "out/large.txt", strings.Repeat("a", 1<<20))
	putSync(t, remote, "out/small.txt", "small")
	putSync(t, remote, "out/image.png", strings.Repeat("p", 1<<20))
	f := newFetchTestFixture(t, Workspace{Root: remote})
	for _, tc := range []struct {
		name    string
		filters FetchFilters
		codec   string
	}{
		{"out", FetchFilters{Includes: []string{"small.txt"}}, CodecNone},
		{"out", FetchFilters{Includes: []string{"*.png"}}, CodecNone},
		{"out", FetchFilters{}, CodecZstd},
		{"out/large.txt", FetchFilters{}, CodecZstd},
	} {
		opened, err := f.router.OpenControlWithReply(f.ctx, Control{Kind: "tar_pull", Path: tc.name, Includes: tc.filters.Includes, Codec: CodecZstd}, OpenOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if opened.Reply.Codec != tc.codec {
			t.Fatalf("reply=%+v want %s", opened.Reply, tc.codec)
		}
		mustSync(t, opened.Channel.CloseWrite())
		receiver, err := newTransferReceiver(opened.Channel, opened.Reply.Codec)
		if err != nil {
			t.Fatal(err)
		}
		_, err = io.Copy(io.Discard, receiver)
		mustSync(t, err)
		mustSync(t, receiver.Finish())
		opened.Release()
	}
	// A compressed single file and a filtered subtree both extract intact.
	for _, name := range []string{"out/large.txt", "out"} {
		local := t.TempDir()
		tuner := &fetchRecordingTuner{}
		status := FetchPathsStatusWithOptions(f.ctx, f.router, local, []string{name}, FetchOptions{Features: []string{FeatureTransferZstd}, Tuner: tuner, Filters: FetchFilters{Includes: []string{"*.txt"}}})
		if status.Error != "" {
			t.Fatal(status)
		}
		assertFetchFile(t, local, "out/large.txt", strings.Repeat("a", 1<<20))
	}
}

// replyFetchPeer changes only reply metadata/telemetry, leaving stream ownership
// with the real router so failure cleanup exercises the production reset path.
type replyFetchPeer struct {
	*OpenRouter
	codec   string
	samples <-chan TransferStats
}

func (o replyFetchPeer) OpenControlWithReply(ctx context.Context, req Control, opts OpenOptions) (*Opened, error) {
	req.Codec = CodecNone
	req.WantStats = false
	opts.Stats = false
	opened, err := o.OpenRouter.OpenControlWithReply(ctx, req, opts)
	if err == nil {
		opened.Reply.Codec = o.codec
		opened.Stats = o.samples
	}
	return opened, err
}

func TestFetchTransferReplyAndStats(t *testing.T) {
	remote := t.TempDir()
	putSync(t, remote, "file.txt", "payload")
	f := newFetchTestFixture(t, Workspace{Root: remote})
	features := []string{FeatureTransferZstd}
	t.Run("unknown reply codec", func(t *testing.T) {
		status := FetchPathsStatusWithOptions(f.ctx, replyFetchPeer{OpenRouter: f.router, codec: "future"}, t.TempDir(), []string{"file.txt"}, FetchOptions{Features: features})
		if !strings.Contains(status.Error, "unknown transfer codec") {
			t.Fatal(status)
		}
	})
	t.Run("uncompressed sample", func(t *testing.T) {
		tuner := &fetchRecordingTuner{}
		status := FetchPathsStatusWithOptions(f.ctx, f.router, t.TempDir(), []string{"file.txt"}, FetchOptions{Features: features, Tuner: tuner})
		if status.Error != "" || tuner.calls != 1 || tuner.compressed {
			t.Fatalf("status=%+v tuner=%+v", status, tuner)
		}
	})
}

func TestFetchTransferStatsWait(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	samples := make(chan TransferStats, 1)
	ch := &Channel{conn: &Conn{done: make(chan struct{})}}
	done := make(chan struct{})
	go func() { samples <- TransferStats{RawBytes: 42}; close(done) }()
	sample, ok := awaitFetchStats(ctx, ch, samples)
	if !ok || sample.RawBytes != 42 {
		t.Fatalf("sample=%+v ok=%v", sample, ok)
	}
	<-done
	cancel()
	if _, ok := awaitFetchStats(ctx, ch, samples); ok {
		t.Fatal("missing stats observed")
	}
	close(ch.conn.done)
	if _, ok := awaitFetchStats(context.Background(), ch, samples); ok {
		t.Fatal("closed connection produced stats")
	}
}

func TestFetchTransferOldControllerNoStats(t *testing.T) {
	remote := t.TempDir()
	putSync(t, remote, "file", "legacy")
	c, w := pair(t, ConnOptions{})
	completed := make(chan error, 1)
	go func() {
		req := <-w.Controls()
		err := (Workspace{Root: remote}).ServeOpen(context.Background(), w.Channel(req.Channel), req)
		if err == nil {
			err = w.SendControl(Control{Type: ControlHello})
		}
		completed <- err
	}()
	mustSync(t, c.SendControl(Control{Type: ControlOpen, Channel: 16, Kind: "tar_pull", Path: "file"}))
	reply := result(t, "legacy opened", c.Controls())
	if reply.Type != ControlOpened || reply.Codec != "" || reply.BulkWindow != 0 {
		t.Fatalf("nonlegacy reply: %+v", reply)
	}
	mustSync(t, c.Channel(16).CloseWrite())
	_, err := io.Copy(io.Discard, c.Channel(16))
	mustSync(t, err)
	// A control barrier after ServeOpen makes absence of stats deterministic.
	next := result(t, "control barrier", c.Controls())
	if next.Type != ControlHello {
		t.Fatalf("unsolicited control: %+v", next)
	}
	mustSync(t, result(t, "legacy worker", completed))
}

func TestFetchTransferEOFBeforeStats(t *testing.T) {
	remote := t.TempDir()
	putSync(t, remote, "file", "payload")
	c, w := pair(t, ConnOptions{})
	router := NewOpenRouter(c)
	routed := make(chan struct{})
	go func() {
		defer close(routed)
		for m := range c.Controls() {
			router.Route(m)
		}
	}()
	t.Cleanup(func() { c.Close(); result(t, "router stopped", routed) })
	worker := make(chan error, 1)
	go func() {
		req := <-w.Controls()
		ch := w.Channel(req.Channel)
		entries, err := scanTarPullEntries(context.Background(), remote, req.Path, FetchFilters{})
		if err == nil {
			err = w.SendControl(Control{Type: ControlOpened, Channel: req.Channel, Codec: CodecNone})
		}
		if err == nil {
			err = writeTar(context.Background(), ch, remote, entries, nil)
		}
		if err == nil {
			err = ch.CloseWrite()
		}
		if err == nil {
			_, err = io.Copy(io.Discard, ch)
		}
		if err == nil {
			err = w.SendControl(Control{Type: ControlTransferStats, Channel: req.Channel, Stats: &TransferStats{RawBytes: 123}})
		}
		worker <- err
	}()
	tuner := &fetchRecordingTuner{}
	status := FetchPathsStatusWithOptions(context.Background(), router, t.TempDir(), []string{"file"}, FetchOptions{Features: []string{FeatureTransferZstd}, Tuner: tuner})
	if status.Error != "" || tuner.calls != 1 || tuner.compressed || tuner.stats.RawBytes != 123 {
		t.Fatalf("status=%+v tuner=%+v", status, tuner)
	}
	mustSync(t, result(t, "stats after EOF worker", worker))
	if !router.Route(Control{Type: ControlTransferStats, Channel: 16, Stats: &TransferStats{}}) {
		t.Fatal("late stats not claimed")
	}
}

package wslockremote

import (
	"bytes"
	"io"
	"math/rand"
	"testing"
	"time"
)

func TestTransferCodecRoundTrip(t *testing.T) {
	random := make([]byte, 300000)
	rand.New(rand.NewSource(42)).Read(random)
	for _, tier := range []CompressionTier{TierOff, TierFastest, TierDefault, TierBetter} {
		for _, payload := range [][]byte{bytes.Repeat([]byte("text payload\n"), 100000), random, {}} {
			for repeat := 0; repeat < 2; repeat++ {
				codec := CodecZstd
				if tier == TierOff {
					codec = CodecNone
				}
				var dst bytes.Buffer
				clock := time.Unix(0, 0)
				now := func() time.Time { clock = clock.Add(time.Nanosecond); return clock }
				s, err := newTransferSender(&dst, codec, tier, now)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = s.Write(payload); err != nil {
					t.Fatal(err)
				}
				stats, err := s.Finish()
				if err != nil {
					t.Fatal(err)
				}
				if stats.RawBytes != int64(len(payload)) || stats.WireBytes != int64(dst.Len()) || stats.StreamNs != clock.Sub(s.start).Nanoseconds() {
					t.Fatalf("bad stats %+v", stats)
				}
				if stats.WireBytes > 0 && stats.WireIONs <= 0 {
					t.Fatal("missing wire timing")
				}
				r, err := newTransferReceiver(&dst, codec)
				if err != nil {
					t.Fatal(err)
				}
				got, err := io.ReadAll(r)
				if err != nil {
					t.Fatal(err)
				}
				if err = r.Finish(); err != nil {
					t.Fatal(err)
				}
				r.Release()
				if !bytes.Equal(got, payload) {
					t.Fatal("roundtrip mismatch")
				}
			}
		}
	}
}
func TestTransferCodecIntegrity(t *testing.T) {
	if _, err := newTransferSender(io.Discard, "future", TierFastest, nil); err == nil {
		t.Fatal("unknown sender codec")
	}
	if _, err := newTransferReceiver(bytes.NewReader(nil), "future"); err == nil {
		t.Fatal("unknown receiver codec")
	}
	var b bytes.Buffer
	s, _ := newTransferSender(&b, CodecZstd, TierFastest, nil)
	s.Write(bytes.Repeat([]byte("hello"), 100000))
	if _, err := s.Finish(); err != nil {
		t.Fatal(err)
	}
	original := append([]byte(nil), b.Bytes()...)
	for _, corrupt := range []bool{false, true} {
		data := append([]byte(nil), original...)
		if corrupt {
			data[len(data)-1] ^= 255
		} else {
			data = data[:len(data)-2]
		}
		r, err := newTransferReceiver(bytes.NewReader(data), CodecZstd)
		if err != nil {
			continue
		}
		if err = r.Finish(); err == nil {
			t.Fatal("invalid stream accepted")
		}
	}
}
func TestTransferStatsClock(t *testing.T) {
	now := time.Unix(0, 0)
	var b bytes.Buffer
	s, _ := newTransferSender(&b, CodecNone, TierOff, func() time.Time { v := now; now = now.Add(time.Second); return v })
	s.Write([]byte("abc"))
	s.Write([]byte("defg"))
	stats, err := s.Finish()
	if err != nil || stats != (TransferStats{WireBytes: 7, RawBytes: 7, WireIONs: int64(2 * time.Second), StreamNs: int64(5 * time.Second)}) {
		t.Fatalf("%+v %v", stats, err)
	}
	s.Abort()
	stats2, _ := s.Finish()
	if stats2 != stats {
		t.Fatal("finish not idempotent")
	}
}
func TestPrecompressedAndChooseCodec(t *testing.T) {
	for name, want := range map[string]bool{"A.PNG": true, "x.tar.gz": true, "x.tgz": true, "noext": false, "dir.zip/file.txt": false} {
		if isPrecompressed(name) != want {
			t.Fatal(name)
		}
	}
	for _, tt := range []struct {
		tier      CompressionTier
		size, pre int64
		want      string
	}{{TierOff, 100000, 0, CodecNone}, {TierFastest, 65535, 0, CodecNone}, {TierFastest, 65536, 0, CodecZstd}, {TierFastest, 100000, 79000, CodecZstd}, {TierFastest, 100000, 80000, CodecNone}} {
		if got := chooseCodec(tt.tier, tt.size, tt.pre); got != tt.want {
			t.Fatal(tt, got)
		}
	}
	entries := []entry{{Path: "a.PNG", Type: "file", Size: 80}, {Path: "b.txt", Type: "file", Size: 20}, {Path: "skip.zip", Type: "file", Size: 999}, {Type: "dir", Size: 999}, {Type: "link", Size: 999}}
	size, pre := classifyContent(entries, func(e entry) bool { return e.Path == "skip.zip" })
	if size != 100 || pre != 80 {
		t.Fatal(size, pre)
	}
}

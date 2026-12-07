package wslockremote

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"strings"
	"testing"
)

func testNonce(t *testing.T) Nonce {
	t.Helper()
	n, err := NewNonce()
	if err != nil {
		t.Fatal(err)
	}
	return n
}
func TestNonce(t *testing.T) {
	n := testNonce(t)
	got, err := ParseNonce(n.String())
	if err != nil || got != n {
		t.Fatalf("%v %v", got, err)
	}
	for _, s := range []string{"", strings.Repeat("a", 31), strings.Repeat("A", 32), strings.Repeat("z", 32)} {
		if _, err := ParseNonce(s); err == nil {
			t.Fatalf("accepted %q", s)
		}
	}
}
func TestFrameRoundTripAndLimits(t *testing.T) {
	n := testNonce(t)
	var grant [4]byte
	binary.BigEndian.PutUint32(grant[:], 123)
	cases := []frame{
		{FrameData, 16, bytes.Repeat([]byte("x"), MaxFramePayload)},
		{FrameEOF, 16, nil}, {FrameCredit, 16, grant[:]},
		{FrameControl, 0, []byte(`{"type":"hello"}`)},
		{FrameReset, 16, []byte("aborted")}, {FramePing, 0, nil},
	}
	var wire bytes.Buffer
	for _, f := range cases {
		if err := writeFrame(&wire, n, f); err != nil {
			t.Fatal(err)
		}
	}
	r := newFrameReader(&wire, n)
	for _, want := range cases {
		got, err := r.read()
		if err != nil || got.kind != want.kind || got.channel != want.channel || !bytes.Equal(got.payload, want.payload) {
			t.Fatalf("frame %d: %+v %v", want.kind, got, err)
		}
	}
	if _, err := r.read(); !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	invalid := []frame{
		{FrameData, 16, make([]byte, MaxFramePayload+1)},
		{FrameData, 0, nil}, {FrameEOF, 0, nil}, {FrameEOF, 1, []byte{0}},
		{FrameCredit, 1, []byte{1}}, {FrameCredit, 1, make([]byte, 4)},
		{FrameCredit, 0, grant[:]}, {FrameControl, 1, nil},
		{FrameReset, 0, nil}, {FrameReset, 1, []byte{0xff}},
		{FramePing, 1, nil}, {FramePing, 0, []byte{0}}, {255, 1, nil},
	}
	for _, f := range invalid {
		if err := writeFrame(io.Discard, n, f); err == nil {
			t.Fatalf("accepted invalid %+v", f)
		}
	}
	var oversized bytes.Buffer
	_ = writeFrame(&oversized, n, frame{kind: FramePing})
	raw := oversized.Bytes()
	binary.BigEndian.PutUint32(raw[25:29], MaxFramePayload+1)
	if _, err := newFrameReader(bytes.NewReader(raw), n).read(); err == nil {
		t.Fatal("accepted oversized inbound length")
	}
}
func TestFrameSyncNoiseAndDiagnostics(t *testing.T) {
	n := testNonce(t)
	var wire bytes.Buffer
	noise := bytes.Repeat([]byte("MOTD WSL1 wrong nonce\r\n"), 300)
	wire.Write(noise)
	_ = writeFrame(&wire, n, frame{kind: FramePing})
	r := newFrameReader(&wire, n)
	if _, err := r.read(); err != nil {
		t.Fatal(err)
	}
	if got := r.Noise(); len(got) != 4096 || !bytes.Equal(got, noise[len(noise)-4096:]) {
		t.Fatalf("noise=%q", got)
	}
	copyNoise := r.Noise()
	copyNoise[0] = 0
	if r.Noise()[0] == 0 {
		t.Fatal("Noise aliases diagnostic storage")
	}
	for _, s := range []string{"cmd echo", "ws-mcp: command not found"} {
		r := newFrameReader(strings.NewReader(s), n)
		if _, err := r.read(); !errors.Is(err, io.EOF) {
			t.Fatal(err)
		}
		if string(r.Noise()) != s {
			t.Fatalf("lost trailing noise: %q", r.Noise())
		}
	}
	r = newFrameReader(strings.NewReader(strings.Repeat("x", maxSyncDiscard+32)), n)
	if _, err := r.read(); err == nil || !strings.Contains(err.Error(), "discard limit") {
		t.Fatalf("limit: %v", err)
	}
	if len(r.Noise()) != 4096 {
		t.Fatalf("diagnostics length=%d", len(r.Noise()))
	}
}
func TestFrameMismatchAfterSyncIsFatal(t *testing.T) {
	n := testNonce(t)
	for _, offset := range []int{0, 4} {
		var wire bytes.Buffer
		_ = writeFrame(&wire, n, frame{kind: FramePing})
		good := bytes.Clone(wire.Bytes())
		bad := bytes.Clone(good)
		bad[offset] ^= 1
		wire.Write(bad)
		wire.Write(good)
		r := newFrameReader(&wire, n)
		if _, err := r.read(); err != nil {
			t.Fatal(err)
		}
		if _, err := r.read(); err == nil || !strings.Contains(err.Error(), "mismatch after sync") {
			t.Fatalf("resynced: %v", err)
		}
	}
}

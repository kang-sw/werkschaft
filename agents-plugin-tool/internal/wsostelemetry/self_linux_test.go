//go:build linux

package wsostelemetry

import (
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
)

func selfFDCount(t *testing.T) int {
	t.Helper()
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Fatal(err)
	}
	return len(entries)
}

func TestSelfCollectorLinux(t *testing.T) {
	before := selfFDCount(t)
	var opens []string
	s := newLinuxSelfCollector(func(path string) (*os.File, error) {
		opens = append(opens, path)
		return os.Open(path)
	})
	wantOpens := []string{"/proc/self/stat", "/proc/self/io"}
	if !reflect.DeepEqual(opens, wantOpens) {
		t.Fatalf("construction opens = %v, want %v", opens, wantOpens)
	}
	smokeSelfCollector(t, s, SelfCapabilities{
		OSCPU: true, OSIOOps: true, OSIOBytes: true, IOBytesKind: IOBytesTransfer, RSS: true,
	})
	// The smoke helper reads three times before closing. FD count alone cannot
	// detect transient open/close pairs, so the injected opener proves no opens.
	if !reflect.DeepEqual(opens, wantOpens) {
		t.Fatalf("sample opens = %v", opens)
	}
	if after := selfFDCount(t); after != before {
		t.Fatalf("FDs before = %d, after = %d", before, after)
	}
}

func TestSelfCollectorLinuxUnavailableProc(t *testing.T) {
	for _, tt := range []struct {
		name, path  string
		readFailure bool
	}{
		{"io_open", "/proc/self/io", false},
		{"io_read", "/proc/self/io", true},
		{"stat_open", "/proc/self/stat", false},
		{"stat_read", "/proc/self/stat", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			before, opens := selfFDCount(t), 0
			s := newLinuxSelfCollector(func(path string) (*os.File, error) {
				opens++
				if path == tt.path {
					if tt.readFailure {
						return os.Open("/proc/self")
					} // ReadAt on a directory fails.
					return nil, os.ErrPermission
				}
				return os.Open(path)
			})
			want := SelfCapabilities{OSCPU: true, RSS: tt.path != "/proc/self/stat"}
			if tt.path != "/proc/self/io" {
				want.OSIOOps, want.OSIOBytes, want.IOBytesKind = true, true, IOBytesTransfer
			}
			smokeSelfCollector(t, s, want)
			if opens != 2 {
				t.Fatalf("opens = %d, want 2", opens)
			}
			if after := selfFDCount(t); after != before {
				t.Fatalf("FDs before = %d, after = %d", before, after)
			}
		})
	}
}

func TestSelfCollectorLinuxReadAllocations(t *testing.T) {
	s := NewSelfCollector()
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	var readErr error
	allocs := testing.AllocsPerRun(100, func() { _, readErr = s.Read() })
	if readErr != nil {
		t.Fatal(readErr)
	}
	if allocs != 0 {
		t.Fatalf("steady Read allocations = %g, want 0", allocs)
	}
}

func TestParseSelfRSS(t *testing.T) {
	// Field 3 is state; fields 4..23 are deliberately unrelated to CPU/RSS.
	data := []byte("123 (worker ) ( with spaces) S " + strings.Repeat("0 ", 20) + "456 999\n")
	if got, err := parseSelfRSS(data); err != nil || got != 456 {
		t.Fatalf("RSS pages = %d, %v; want 456", got, err)
	}
	for _, bad := range []string{"no closing delimiter", "1 (name) S", "1 (name) S " + strings.Repeat("0 ", 20) + "-1"} {
		if _, err := parseSelfRSS([]byte(bad)); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}

func TestParseSelfIO(t *testing.T) {
	data := []byte("rchar: 101\nwchar: 202\nsyscr: 3\nsyscw: 4\nread_bytes: 900\nwrite_bytes: 800\ncancelled_write_bytes: -5\n")
	want := SelfReading{ReadBytes: 101, WriteBytes: 202, ReadOps: 3, WriteOps: 4}
	if got, err := parseSelfIO(data); err != nil || got != want {
		t.Fatalf("I/O = %+v, %v; want %+v", got, err, want)
	}
	for _, bad := range []string{"rchar: 1\n", "rchar: -1\nwchar: 2\nsyscr: 3\nsyscw: 4\n"} {
		if _, err := parseSelfIO([]byte(bad)); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	if _, err := selfUint([]byte("18446744073709551616")); !errors.Is(err, errSelfProcFormat) {
		t.Fatalf("overflow error = %v", err)
	}
}

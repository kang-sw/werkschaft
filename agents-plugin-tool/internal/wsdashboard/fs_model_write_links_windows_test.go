//go:build windows

package wsdashboard

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsfs"
	"golang.org/x/sys/windows"
)

// modelVolumeWriteFiles binds a full write to fresh guards whose link walk
// reads volumes through query instead of the real volume query.
func modelVolumeWriteFiles(f modelWriteFixture, query modelVolumeQuery, guards *[]*modelFileWriteProtection) *wsfs.Files {
	opts := f.opts()
	return &wsfs.Files{
		Root: f.work, Cwd: f.work, Authority: wsfs.AuthorityFull,
		Protection: func() wsfs.FileProtection {
			p := NewModelFileWriteProtectionFor(opts)
			p.linkVolume = query
			*guards = append(*guards, p)
			return p
		},
	}
}

// linkedModelVolumeAlias writes the destination in the work folder and hard
// links it at original.
func linkedModelVolumeAlias(t *testing.T, f modelWriteFixture, original string) string {
	t.Helper()
	alias := filepath.Join(f.work, "alias.txt")
	writeModelFixtureFile(t, alias, "original")
	if err := os.MkdirAll(filepath.Dir(original), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(alias, original); err != nil {
		t.Skipf("hard link unsupported: %v", err)
	}
	return alias
}

// wantModelLinkUnproven checks an unproven link walk refusal naming reason,
// with the destination left untouched.
func wantModelLinkUnproven(t *testing.T, err error, reason, alias string) {
	t.Helper()
	if !errors.Is(err, errModelDaemonState) {
		t.Fatalf("write = %v, want the daemon state sentinel", err)
	}
	for _, want := range []string{reason, "could not be proven to lie outside the protected ws cache", "Copy the file to break the hard link"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal %q lacks %q", err, want)
		}
	}
	if got := readModelFixture(t, alias); got != "original" {
		t.Errorf("destination = %q, want it untouched", got)
	}
}

func TestModelFileWriteProtectionLinkWalkRequiresVolumeFileIDs(t *testing.T) {
	const missing = "the destination volume's file system does not report file IDs for directory entries"
	for _, tc := range []struct {
		name  string
		flags uint32
		err   error
		want  string // "" admitted, else the unproven reason
	}{
		{name: "query failure", flags: modelLinkFileIDFlags, err: errors.New("injected volume query failure"),
			want: "cannot read the destination volume's file system capabilities: injected volume query failure"},
		{name: "no flags", want: missing},
		{name: "object IDs only", flags: windows.FILE_SUPPORTS_OBJECT_IDS, want: missing},
		{name: "open by file ID only", flags: windows.FILE_SUPPORTS_OPEN_BY_FILE_ID, want: missing},
		{name: "both flags", flags: modelLinkFileIDFlags},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newModelWriteFixture(t)
			alias := linkedModelVolumeAlias(t, f, filepath.Join(f.work, "original.txt"))
			queries := 0
			query := func(*os.File) (uint32, uint32, error) {
				queries++
				return 7, tc.flags, tc.err
			}
			var guards []*modelFileWriteProtection
			err := modelWrite(modelVolumeWriteFiles(f, query, &guards), alias, "changed")
			walks := walkedLinks(guards)
			if walks == 0 {
				t.Fatal("general link walk did not run")
			}
			if tc.want == "" {
				if err != nil {
					t.Fatalf("write = %v, want admitted", err)
				}
				if got := readModelFixture(t, alias); got != "changed" {
					t.Errorf("destination = %q, want changed", got)
				}
				return
			}
			wantModelLinkUnproven(t, err, tc.want, alias)
			// The destination volume is read once per walk, and a refused
			// precheck reads no protected root.
			if queries != walks {
				t.Errorf("volume queries = %d, want one per walk (%d)", queries, walks)
			}
		})
	}
}

func TestModelFileWriteProtectionLinkWalkSkipsRootsOnOtherVolumes(t *testing.T) {
	for _, tc := range []struct {
		name    string
		rootErr error
		other   bool
		want    string // "" admitted, else a refusal substring
	}{
		{name: "same volume", want: "proj area"},
		{name: "other volume", other: true},
		{name: "root query failure", rootErr: errors.New("injected root volume failure"),
			want: "cannot read the volume of protected directory"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newModelWriteFixture(t)
			alias := linkedModelVolumeAlias(t, f, filepath.Join(f.conn, "proj", "key", "artifact.md"))
			query := func(file *os.File) (uint32, uint32, error) {
				info, err := file.Stat()
				if err != nil {
					return 0, 0, err
				}
				if !info.IsDir() {
					return 1, modelLinkFileIDFlags, nil
				}
				if tc.rootErr != nil {
					return 0, 0, tc.rootErr
				}
				if tc.other {
					return 2, modelLinkFileIDFlags, nil
				}
				return 1, modelLinkFileIDFlags, nil
			}
			var guards []*modelFileWriteProtection
			err := modelWrite(modelVolumeWriteFiles(f, query, &guards), alias, "changed")
			if walkedLinks(guards) == 0 {
				t.Fatal("general link walk did not run")
			}
			switch {
			case tc.rootErr != nil:
				wantModelLinkUnproven(t, err, tc.want, alias)
				if !strings.Contains(err.Error(), tc.rootErr.Error()) {
					t.Errorf("refusal %q lacks the query error", err)
				}
			case tc.want != "":
				wantModelRefusal(t, "write", err, tc.want)
			case err != nil:
				t.Fatalf("write = %v, want admitted: no protected root shares the destination volume", err)
			}
		})
	}
}

package wslockremote

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestSingleFileHeaderAndManifest(t *testing.T) {
	for _, tc := range []struct {
		dir string
		e   entry
		ok  bool
	}{
		{".", entry{Path: "pyproject.toml", Type: "file"}, true},
		{"sub", entry{Path: "sub/config.json", Type: "file"}, true},
		{".", entry{Path: ".", Type: "file"}, false},
		{".", entry{Path: "sub/config.json", Type: "file"}, false},
		{"sub", entry{Path: "sub", Type: "file"}, false},
	} {
		t.Run(fmt.Sprint(tc.dir, tc.e), func(t *testing.T) {
			_, err := syncFileBase(&tc.e, tc.dir)
			if (err == nil) != tc.ok {
				t.Fatal(err)
			}
		})
	}
	for _, entries := range [][]entry{
		{{Path: "config.json", Type: "file"}},
		{{Path: "config.json", Type: "dir"}},
		{{Path: "sibling", Type: "file"}},
		{{Path: "config.json", Type: "file"}, {Path: "ignored", Type: "file"}},
	} {
		var wire bytes.Buffer
		for _, e := range entries {
			mustSync(t, writeMessage(&wire, syncMessage{Entry: &e}))
		}
		mustSync(t, writeMessage(&wire, syncMessage{Done: true}))
		_, _, err := readSftpEntries(&wire, t.TempDir(), []string{"ignored"}, SymlinkPreserve, "config.json")
		if (err == nil) != (len(entries) == 1 && entries[0].Path == "config.json" && entries[0].Type == "file") {
			t.Fatal(entries, err)
		}
	}
}

func TestSingleFileWorkerExcludes(t *testing.T) {
	for _, kind := range []string{"sftp_push", "tar_push", "rsync_prepare"} {
		t.Run(kind, func(t *testing.T) {
			remote := t.TempDir()
			putSync(t, remote, "sub/keep", "sibling")
			f := newSyncFixture(t, remote)
			ch, err := f.Open(f.ctx, kind, nil, "sub")
			mustSync(t, err)
			e := entry{Path: "sub/config.json", Type: "file"}
			mustSync(t, writeMessage(ch, syncMessage{Entry: &e, Excludes: []string{"config.json"}}))
			if kind == "tar_push" {
				mustSync(t, writeMessage(ch, syncMessage{Entry: &entry{Path: "config.json", Type: "file"}}))
				mustSync(t, writeMessage(ch, syncMessage{Done: true}))
			}
			_, err = readMessage(ch)
			if err == nil {
				t.Fatal("worker accepted excluded file")
			}
			checkFileBody(t, remote, "sub/keep", "sibling")
		})
	}
}

func checkFileBody(t *testing.T, root, rel, want string) {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(root, rel))
	mustSync(t, err)
	if string(body) != want {
		t.Fatalf("%s=%q want %q", rel, body, want)
	}
}

func TestSingleFileLegacyRsyncRejected(t *testing.T) {
	local := t.TempDir()
	putSync(t, local, "file", "body")
	// An opener that fails the test if legacy rsync attempts an Open.
	op := singleFileRejectOpener{t}
	err := PushSync(context.Background(), op, SyncOptions{LocalRoot: local, Dirs: []string{"file"}, Transport: "rsync"})
	if err == nil {
		t.Fatal("legacy rsync accepted a file")
	}
}

type singleFileRejectOpener struct{ t *testing.T }

func (o singleFileRejectOpener) Open(context.Context, string, []string, string) (*Channel, error) {
	o.t.Fatal("unexpected Open")
	return nil, fmt.Errorf("unexpected Open")
}

func TestSingleFileWorkerRejectsOtherDesiredEntries(t *testing.T) {
	for _, kind := range []string{"tar_push", "sftp_push"} {
		for _, entries := range [][]entry{
			nil,
			{{Path: "sibling", Type: "file"}},
			{{Path: "config.json", Type: "dir"}},
			{{Path: "config.json", Type: "file"}, {Path: "config.json", Type: "file"}},
			{{Path: "config.json", Type: "file"}, {Path: "ignored", Type: "file"}},
		} {
			t.Run(fmt.Sprint(kind, entries), func(t *testing.T) {
				remote := t.TempDir()
				putSync(t, remote, "sub/sibling", "keep")
				f := newSyncFixture(t, remote)
				ch, err := f.Open(f.ctx, kind, nil, "sub")
				mustSync(t, err)
				header := entry{Path: "sub/config.json", Type: "file"}
				mustSync(t, writeMessage(ch, syncMessage{Entry: &header, Excludes: []string{"ignored"}}))
				if kind == "sftp_push" {
					stage, err := readMessage(ch)
					mustSync(t, err)
					if stage.Stage == "" {
						t.Fatal(stage)
					}
					for {
						m, err := readMessage(ch)
						mustSync(t, err)
						if m.Done {
							break
						}
					}
				}
				// A rejection may reset the channel while the last record is being sent.
				for _, e := range entries {
					if err = writeMessage(ch, syncMessage{Entry: &e}); err != nil {
						break
					}
				}
				if err == nil {
					err = writeMessage(ch, syncMessage{Done: true})
				}
				if err == nil {
					_, err = readMessage(ch)
				}
				if err == nil {
					t.Fatal("worker accepted invalid desired manifest")
				}
				checkFileBody(t, remote, "sub/sibling", "keep")
			})
		}
	}
}

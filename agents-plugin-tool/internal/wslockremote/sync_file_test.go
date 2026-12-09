//go:build !windows

package wslockremote

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func singleFileHello() Control {
	return Control{Features: []string{FeatureSyncV2, FeatureSyncSftp, FeatureSyncFile, FeatureSyncLazyHash}}
}

func singleFilePush(t *testing.T, driver string, p SyncPlan, f *syncFixture) error {
	t.Helper()
	switch driver {
	case "sftp":
		return (sftpSyncDriver{}).Push(f.ctx, p)
	case "rsync":
		return (directRsyncDriver{}).Push(f.ctx, p)
	case "tar":
		return muxSyncDriver(SyncDriverTar).Push(f.ctx, p)
	case "legacy-tar":
		return PushSync(f.ctx, f, SyncOptions{LocalRoot: p.LocalRoot, Dirs: p.Dirs, Excludes: p.Excludes, Transport: "tar", SymlinkPolicy: p.SymlinkPolicy})
	}
	t.Fatal(driver)
	return nil
}

func TestSingleFileSyncDrivers(t *testing.T) {
	for _, driver := range []string{"sftp", "tar", "legacy-tar", "rsync"} {
		for _, rel := range []string{"pyproject.toml", "sub/config.json"} {
			t.Run(driver+"/"+rel, func(t *testing.T) {
				rsync, log := fakeSyncClients(t)
				local, remote := t.TempDir(), t.TempDir()
				putSync(t, local, rel, "initial")
				putSync(t, local, "unrelated", "must not send")
				putSync(t, remote, "other.txt", "root sibling")
				putSync(t, remote, "sub/keep.json", "nested sibling")
				// Scanning the parent would reject this unrelated special file.
				mustSync(t, syscall.Mkfifo(filepath.Join(remote, "unrelated-fifo"), 0600))
				mustSync(t, syscall.Mkfifo(filepath.Join(remote, "sub", "unrelated-fifo"), 0600))
				parent := filepath.Join(remote, filepath.FromSlash(path.Dir(rel)))
				mustSync(t, os.Chmod(parent, 0701))
				counts := observeSftpHashes(t, local, remote)
				f := newSyncFixture(t, remote)
				p := SyncPlan{LocalRoot: local, RemoteWorkdir: remote, Dirs: []string{rel}, Transport: f, LocalRsync: rsync, Profile: Profile{Host: "host"}, Hello: singleFileHello()}
				push := func(body string, stamp int64, mode os.FileMode) {
					t.Helper()
					mustSync(t, singleFilePush(t, driver, p, f))
					checkSftpFile(t, remote, rel, body, stamp, mode)
					for name, body := range map[string]string{"other.txt": "root sibling", "sub/keep.json": "nested sibling"} {
						checkSftpFile(t, remote, name, body, 1700000000, 0755)
					}
					info, err := os.Stat(parent)
					mustSync(t, err)
					if info.Mode().Perm() != 0701 {
						t.Fatalf("parent metadata changed: %o", info.Mode().Perm())
					}
					if _, err := os.Stat(filepath.Join(remote, "unrelated")); !os.IsNotExist(err) {
						t.Fatal("sent sibling", err)
					}
					calls := takeClientCalls(t, log)
					if driver == "rsync" {
						if len(calls) != 1 {
							t.Fatal(calls)
						}
						args := calls[0]
						if args[len(args)-2] != "./"+rel || args[len(args)-1] != "host:"+path.Join(remote, path.Dir(rel))+"/" {
							t.Fatal(args)
						}
						for _, arg := range args {
							if arg == "--delete" {
								t.Fatal(args)
							}
						}
					}
				}
				push("initial", 1700000000, 0755)
				counts.reset()
				push("initial", 1700000000, 0755)
				if driver == "sftp" {
					counts.check(t, 0, 0)
				}
				putSync(t, local, rel, "changed")
				setSftpTime(t, local, rel, 1700000010)
				push("changed", 1700000010, 0755)
				mustSync(t, os.Chmod(filepath.Join(local, rel), 0640))
				counts.reset()
				push("changed", 1700000010, 0640)
				if driver == "sftp" {
					counts.check(t, 0, 0)
				}
			})
		}
	}
}

func TestSingleFileMissingParentAndReplacement(t *testing.T) {
	for _, driver := range []string{"sftp", "tar", "legacy-tar", "rsync"} {
		for _, state := range []string{"absent", "dir", "protected", "link-preserve", "link-skip", "link-error"} {
			t.Run(driver+"/"+state, func(t *testing.T) {
				rsync, _ := fakeSyncClients(t)
				local, remote := t.TempDir(), t.TempDir()
				rel := "sub/config.json"
				putSync(t, local, rel, "file")
				policy := SymlinkPreserve
				if strings.HasPrefix(state, "link-") {
					policy = strings.TrimPrefix(state, "link-")
					putSync(t, remote, "sub/sibling", "keep")
					makeSyncLink(t, "sibling", filepath.Join(remote, rel))
				} else if state != "absent" {
					putSync(t, remote, rel+"/child", "old")
					if state == "protected" {
						putSync(t, remote, rel+"/keep", "protected")
					}
				}
				f := newSyncFixture(t, remote, policy)
				p := SyncPlan{LocalRoot: local, RemoteWorkdir: remote, Dirs: []string{rel}, Transport: f, LocalRsync: rsync, Profile: Profile{Host: "host"}, Hello: singleFileHello(), SymlinkPolicy: policy}
				if state == "protected" {
					p.Excludes = []string{"keep"}
				}
				err := singleFilePush(t, driver, p, f)
				wantErr := state == "protected" || state == "link-skip" || state == "link-error"
				if (err != nil) != wantErr {
					t.Fatalf("error=%v wantErr=%v", err, wantErr)
				}
				if state == "protected" {
					if !strings.Contains(err.Error(), "protected") {
						t.Fatal(err)
					}
					checkSftpFile(t, remote, rel+"/keep", "protected", 1700000000, 0755)
				}
				if !wantErr {
					checkSftpFile(t, remote, rel, "file", 1700000000, 0755)
				}
				if strings.HasPrefix(state, "link-") {
					checkSftpFile(t, remote, "sub/sibling", "keep", 1700000000, 0755)
				}
			})
		}
	}
}

type noFileOpen struct{ opens int }

func (o *noFileOpen) Open(context.Context, string, []string, string) (*Channel, error) {
	o.opens++
	return nil, fmt.Errorf("unexpected Open")
}
func (*noFileOpen) SendControl(Control) error { return nil }

func TestSingleFileControllerRejectsBeforeOpen(t *testing.T) {
	for _, driver := range []SyncDriver{sftpSyncDriver{}, muxSyncDriver(SyncDriverTar), directRsyncDriver{}, externalSyncDriver{}} {
		for _, scenario := range []string{"old-worker", "symlink", "fifo", "excluded"} {
			t.Run(driver.Name()+"/"+scenario, func(t *testing.T) {
				local := t.TempDir()
				putSync(t, local, "dir/valid/file", "directory first")
				putSync(t, local, "sub/config.json", "file")
				rel := "sub/config.json"
				if scenario == "symlink" {
					makeSyncLink(t, "config.json", filepath.Join(local, "sub/link"))
					rel = "sub/link"
				}
				if scenario == "fifo" {
					mustSync(t, syscall.Mkfifo(filepath.Join(local, "sub/fifo"), 0600))
					rel = "sub/fifo"
				}
				op := &noFileOpen{}
				p := SyncPlan{LocalRoot: local, RemoteWorkdir: "/remote", Dirs: []string{"dir/valid", rel}, Transport: op, Hello: singleFileHello(), LocalRsync: "rsync", Profile: Profile{SyncExternalCmd: "must-not-run"}}
				if scenario == "old-worker" {
					p.Hello.Features = nil
				}
				if scenario == "excluded" {
					p.Excludes = []string{"config.json"}
				}
				err := driver.Push(context.Background(), p)
				if err == nil || op.opens != 0 {
					t.Fatalf("error=%v opens=%d", err, op.opens)
				}
				if scenario == "old-worker" && driver.Name() != SyncDriverExternal && (!strings.Contains(err.Error(), rel) || !strings.Contains(err.Error(), "remote_bin_path")) {
					t.Fatal(err)
				}
			})
		}
	}
}

func TestSingleFileSftpRacy(t *testing.T) {
	for _, packed := range []bool{false, true} {
		t.Run(fmt.Sprint(packed), func(t *testing.T) {
			fakeSyncClients(t)
			local, remote := t.TempDir(), t.TempDir()
			rel := "sub/config.json"
			putSync(t, local, rel, "old")
			setSftpTime(t, local, rel, 1700000100)
			f := newSyncFixture(t, remote)
			p := SyncPlan{LocalRoot: local, Dirs: []string{rel}, Transport: f, Hello: singleFileHello(), Profile: Profile{Host: "host"}, now: func() time.Time { return time.Unix(1700000100, 0) }}
			if packed {
				p.SyncMode = SyncModeEphemeral
			}
			mustSync(t, (sftpSyncDriver{}).Push(f.ctx, p))
			checkSftpFile(t, remote, rel, "old", 1700000101, 0755)
			putSync(t, local, rel, "new")
			setSftpTime(t, local, rel, 1700000100)
			mustSync(t, (sftpSyncDriver{}).Push(f.ctx, p))
			checkSftpFile(t, remote, rel, "new", 1700000101, 0755)
			p.now = func() time.Time { return time.Unix(1700000110, 0) }
			mustSync(t, (sftpSyncDriver{}).Push(f.ctx, p))
			checkSftpFile(t, remote, rel, "new", 1700000100, 0755)
		})
	}
}

package main

import (
	"bytes"
	"fmt"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

func TestPrepareLockRemoteLayeredSyncExcludes(t *testing.T) {
	for _, checkout := range []bool{false, true} {
		t.Run(map[bool]string{false: "workdir", true: "checkout"}[checkout], func(t *testing.T) {
			f := newControllerFixture(t)
			t.Setenv("WS_CACHE_HOME", wstestutil.CanonicalTempDir(t))
			root := f.work
			if checkout {
				if out, err := exec.Command("git", "-C", root, "init", "-q").CombinedOutput(); err != nil {
					t.Fatalf("git init: %v: %s", err, out)
				}
				nested := filepath.Join(root, "nested")
				if err := os.Mkdir(nested, 0755); err != nil {
					t.Fatal(err)
				}
				f.opts.Remote.Worktree = nested
			}
			f.storeProfiles(t, map[string]wslockremote.Profile{"build": {Host: "host", RemoteRoot: f.remote, RemoteBinPath: f.self, SyncExcludes: []string{"profile/", "shared/"}}})
			r := wsconfig.NewResolver(wsconfig.Options{RepoRoot: root, ProjectRoot: root}, nil, nil, nil)
			for scope, raw := range map[wsconfig.Scope]string{wsconfig.ScopeGlobal: `["global/","shared/"]`, wsconfig.ScopeRepo: `["repo/","shared/"]`, wsconfig.ScopeProject: `["project/","shared/"]`} {
				if err := r.Set(wslockremote.SyncExcludesConfigKey, raw, wsconfig.SetOptions{ExplicitScope: scope}); err != nil {
					t.Fatal(err)
				}
			}
			opts := f.opts
			opts.Remote.SyncExcludes = []string{"call/", "shared/", "call/"}
			_, start, err := prepareLockRemote(&opts)
			want := []string{"call/", "global/", "profile/", "project/", "repo/", "shared/"}
			if err != nil || !reflect.DeepEqual(start.Excludes, want) {
				t.Fatalf("excludes=%v err=%v", start.Excludes, err)
			}
		})
	}
}

func TestLockSyncExcludeCLIRejections(t *testing.T) {
	for _, flags := range [][]string{{}, {"--profile", "build", "--hold"}, {"probe", "--profile", "build"}} {
		var out, diagnostic bytes.Buffer
		args := append(append([]string(nil), flags...), "--sync-exclude", "cache/", "--sync-exclude", "*.o", "--", "echo")
		if code := lockMain(args, nil, &out, &diagnostic); code != 2 || !strings.Contains(diagnostic.String(), "reject") && !strings.Contains(diagnostic.String(), "require") {
			t.Fatalf("%v: code=%d %s", args, code, diagnostic.String())
		}
	}
}
func TestPrepareLockRemoteSyncExcludeUnionCap(t *testing.T) {
	f := newControllerFixture(t)
	patterns := make([]string, 128)
	for i := range patterns {
		patterns[i] = fmt.Sprintf("cache%d/", i)
	}
	f.storeProfiles(t, map[string]wslockremote.Profile{"build": {Host: "host", RemoteRoot: f.remote, RemoteBinPath: f.self, SyncExcludes: patterns}})
	opts := f.opts
	opts.Remote.SyncExcludes = []string{patterns[0]}
	if _, _, err := prepareLockRemote(&opts); err != nil {
		t.Fatal(err)
	}
	opts.Remote.SyncExcludes = []string{"extra/"}
	if _, _, err := prepareLockRemote(&opts); err == nil {
		t.Fatal("merged cap not enforced")
	}
	opts.Remote.SyncExcludes = []string{"../bad"}
	if _, _, err := prepareLockRemote(&opts); err == nil {
		t.Fatal("invalid excludes accepted")
	}
}

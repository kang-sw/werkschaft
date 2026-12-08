package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

func TestPrepareLockRemoteLayeredSyncExcludes(t *testing.T) {
	for _, checkout := range []bool{false, true} {
		t.Run(map[bool]string{false: "workdir", true: "checkout"}[checkout], func(t *testing.T) {
			f := newControllerFixture(t)
			t.Setenv("WS_CACHE_HOME", t.TempDir())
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
			_, start, err := prepareLockRemote(&opts)
			want := []string{"global/", "profile/", "project/", "repo/", "shared/"}
			if err != nil || !reflect.DeepEqual(start.Excludes, want) {
				t.Fatalf("excludes=%v err=%v", start.Excludes, err)
			}
		})
	}
}

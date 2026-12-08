package wsconfig

import (
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

func TestLockSyncExcludesLayers(t *testing.T) {
	opts := Options{RepoRoot: t.TempDir(), CacheHome: t.TempDir(), ConfigHome: t.TempDir()}
	r := NewResolver(opts, nil, nil, nil)
	key := wslockremote.SyncExcludesConfigKey
	for scope, raw := range map[Scope]string{ScopeGlobal: `["global/","shared/"]`, ScopeRepo: `["repo/","shared/"]`, ScopeProject: `["project/","shared/"]`} {
		if err := r.Set(key, raw, SetOptions{ExplicitScope: scope}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := LockSyncExcludes(opts, []string{"profile/", "shared/"})
	want := []string{"global/", "profile/", "project/", "repo/", "shared/"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("%v %v", got, err)
	}
	if err := r.Set(key, `[]`, SetOptions{ExplicitScope: ScopeProject}); err != nil {
		t.Fatal(err)
	}
	got, err = LockSyncExcludes(opts, []string{"profile/"})
	if err != nil || !reflect.DeepEqual(got, []string{"global/", "profile/", "repo/", "shared/"}) {
		t.Fatalf("%v %v", got, err)
	}
	for _, scope := range []Scope{ScopeSession, ScopeBuiltin} {
		if err := r.Set(key, `[]`, SetOptions{ExplicitScope: scope}); err == nil {
			t.Fatalf("accepted %s", scope)
		}
	}
	if err := r.Set(key, `["../bad"]`, SetOptions{ExplicitScope: ScopeRepo}); err != nil {
		t.Fatal(err)
	}
	if _, err := LockSyncExcludes(opts, nil); err == nil || !strings.Contains(err.Error(), "repo") {
		t.Fatalf("%v", err)
	}
}
func TestParseLockSyncExcludes(t *testing.T) {
	for _, raw := range []string{`null`, `{}`, `[null]`, `[1]`, `["../bad"]`, `["[bad]"]`, `["a**b"]`, `["a\b"]`, `[""]`, `[] trailing`} {
		if _, err := ParseLockSyncExcludes(raw); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	for _, raw := range []string{`[]`, `["**/cache/","*.tmp","/root/"]`} {
		if _, err := ParseLockSyncExcludes(raw); err != nil {
			t.Fatal(err)
		}
	}
}

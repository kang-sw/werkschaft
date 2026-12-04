package wsconfig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProjectPathUsesCallerGitEnvironment(t *testing.T) {
	opts := projectOptions(t)
	opts.ProjectRoot = projectRepo(t)
	baseline, err := Path(opts)
	if err != nil {
		t.Fatal(err)
	}
	other := opts
	other.ProjectRoot = projectRepo(t)
	want, err := Path(other)
	if err != nil {
		t.Fatal(err)
	}
	redirected := opts
	redirected.Env = make([]string, 0, len(os.Environ())+2)
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if !strings.EqualFold(key, "GIT_DIR") && !strings.EqualFold(key, "GIT_WORK_TREE") {
			redirected.Env = append(redirected.Env, entry)
		}
	}
	redirected.Env = append(redirected.Env, "GIT_DIR="+filepath.Join(other.ProjectRoot, ".git"), "GIT_WORK_TREE="+other.ProjectRoot)
	got, err := Path(redirected)
	if err != nil || got != want || got == baseline {
		t.Fatalf("caller Git environment path = %s, %v; want %s, baseline %s", got, err, want, baseline)
	}
	// The same anchor with the inherited environment retains its own memo entry.
	if got, err := Path(opts); err != nil || got != baseline {
		t.Fatalf("inherited environment path = %s, %v; want %s", got, err, baseline)
	}
}

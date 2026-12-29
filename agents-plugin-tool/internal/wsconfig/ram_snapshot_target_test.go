package wsconfig

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdirwatch"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// targetWatches records every watch admission. Its factory delivers no events
// of its own, so a test chooses exactly when the watched entry "changes".
type targetWatches struct {
	targets []string
	changed []func()
	live    int
	// during runs inside admission, before the post-arm recheck.
	during func(target string)
}

func (w *targetWatches) start(target string, changed func(), _ func()) (func(), error) {
	w.targets = append(w.targets, target)
	w.changed = append(w.changed, changed)
	w.live++
	if w.during != nil {
		w.during(target)
	}
	return func() { w.live-- }, nil
}

// targetTempDir registers watcher teardown after the TempDir removal cleanup,
// so that handles close first.
func targetTempDir(t *testing.T) string {
	t.Helper()
	dir := wstestutil.CanonicalTempDir(t)
	wstestutil.CloseBeforeTempDir(t, func() error { CloseWatchers(); return nil })
	return dir
}

func loadTargetValue(t *testing.T, path, want string) {
	t.Helper()
	cfg, err := loadConfigView(path, "test")
	if err != nil || cfg.Overrides["x"] != want {
		t.Fatalf("load %s = %+v, %v; want x=%q", path, cfg, err, want)
	}
}

func TestRAMSnapshotTargetDirectConfigFile(t *testing.T) {
	isolateWatchers(t)
	var targets []string
	startConfigWatch = func(target string, changed func(), failed func()) (func(), error) {
		targets = append(targets, target)
		return wsdirwatch.StartFile(target, changed, failed)
	}
	root := targetTempDir(t)
	path := filepath.Join(root, "config.json")
	var started, stopped []string
	t.Cleanup(SetWatchProbeForTest(
		func(dir string) { started = append(started, dir) },
		func(dir string) { stopped = append(stopped, dir) },
	))

	loadTargetValue(t, path, "")
	writeSnapshotFixture(t, path, "created")
	wstestutil.Wait(t, "direct config creation", func() (bool, string) {
		cfg, err := loadConfigView(path, "test")
		return err == nil && cfg.Overrides["x"] == "created", fmt.Sprintf("%+v %v", cfg, err)
	})
	if !slices.Equal(targets, []string{path}) || !slices.Equal(started, []string{root}) || len(stopped) != 0 {
		t.Fatalf("targets=%v started=%v stopped=%v", targets, started, stopped)
	}
	CloseWatchers()
	if !slices.Equal(stopped, []string{root}) {
		t.Fatalf("teardown stopped=%v, want %q", stopped, root)
	}
}

func TestRAMSnapshotTargetStepwiseRearm(t *testing.T) {
	isolateWatchers(t)
	watches := &targetWatches{}
	startConfigWatch = watches.start
	root := targetTempDir(t)
	a := filepath.Join(root, "a")
	b := filepath.Join(a, "b")
	c := filepath.Join(b, "c")
	path := filepath.Join(c, "config.json")
	var started, stopped []string
	t.Cleanup(SetWatchProbeForTest(
		func(dir string) { started = append(started, dir) },
		func(dir string) { stopped = append(stopped, dir) },
	))

	loadTargetValue(t, path, "")
	for _, component := range []string{a, b, c} {
		if err := os.Mkdir(component, 0700); err != nil {
			t.Fatal(err)
		}
		watches.changed[len(watches.changed)-1]()
		loadTargetValue(t, path, "")
	}
	writeSnapshotFixture(t, path, "created")
	watches.changed[len(watches.changed)-1]()
	loadTargetValue(t, path, "created")

	if want := []string{a, b, c, path}; !slices.Equal(watches.targets, want) {
		t.Fatalf("targets=%v, want %v", watches.targets, want)
	}
	CloseWatchers()
	want := []string{root, a, b, c}
	if !slices.Equal(started, want) || !slices.Equal(stopped, want) || watches.live != 0 {
		t.Fatalf("started=%v stopped=%v live=%d, want %v", started, stopped, watches.live, want)
	}
}

// No change callback is ever delivered here: only the post-arm recheck can
// move the watch forward.
func TestRAMSnapshotTargetCreationDuringAdmission(t *testing.T) {
	for _, test := range []struct {
		name string
		// create is how much appears while the first watch is being armed.
		create  string
		value   string
		targets []string
	}{
		{name: "next component", create: "a", targets: []string{"a", "a/b"}},
		{name: "whole path", create: "a/b/config.json", value: "raced", targets: []string{"a", "a/b/config.json"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			isolateWatchers(t)
			watches := &targetWatches{}
			startConfigWatch = watches.start
			root := targetTempDir(t)
			path := filepath.Join(root, "a", "b", "config.json")
			watches.during = func(string) {
				watches.during = nil
				created := filepath.Join(root, filepath.FromSlash(test.create))
				if test.value == "" {
					if err := os.Mkdir(created, 0700); err != nil {
						t.Fatal(err)
					}
					return
				}
				if err := os.MkdirAll(filepath.Dir(created), 0700); err != nil {
					t.Fatal(err)
				}
				writeSnapshotFixture(t, created, test.value)
			}

			loadTargetValue(t, path, test.value)
			loadTargetValue(t, path, test.value)
			var want []string
			for _, target := range test.targets {
				want = append(want, filepath.Join(root, filepath.FromSlash(target)))
			}
			if !slices.Equal(watches.targets, want) || watches.live != 1 {
				t.Fatalf("targets=%v live=%d, want %v and one live watch", watches.targets, watches.live, want)
			}
		})
	}
}

// The probe must see the watched parent for a real missing-directory watch,
// both on ForgetRoot and on the initial admission.
func TestRAMSnapshotTargetProbeRealFallback(t *testing.T) {
	isolateWatchers(t)
	startConfigWatch = wsdirwatch.StartFile
	root := targetTempDir(t)
	path := filepath.Join(root, "missing", "config.json")
	var started, stopped []string
	t.Cleanup(SetWatchProbeForTest(
		func(dir string) { started = append(started, dir) },
		func(dir string) { stopped = append(stopped, dir) },
	))

	loadTargetValue(t, path, "")
	if !slices.Equal(started, []string{root}) || len(stopped) != 0 {
		t.Fatalf("admission started=%v stopped=%v, want %q", started, stopped, root)
	}
	ForgetRoot(root)
	if !slices.Equal(stopped, []string{root}) {
		t.Fatalf("ForgetRoot stopped=%v, want %q", stopped, root)
	}
}

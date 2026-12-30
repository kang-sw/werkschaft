package wsfspipe_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsfspipe"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestPipelineWindowsShellDriveCdStat(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	pipelineFile(t, dir, "input", "payload\n")
	slash := filepath.ToSlash(dir)
	if len(slash) < 3 || slash[1] != ':' {
		t.Skip("drive-letter fixture required; temp directory is UNC")
	}
	shellDir := "/" + strings.ToLower(slash[:1]) + slash[2:]
	var checked []string
	g := &pipelineGuard{path: func(p string) error { checked = append(checked, p); return nil }}
	got := pipelineRun(t, wsfspipe.Options{Dir: dir, Guard: g, Script: `cd ` + pipelineQuote(shellDir) + `; stat -c '%s' ` + pipelineQuote(shellDir+"/input") + `; cat input; pwd`})
	pipelineWant(t, got, "8\npayload\n"+filepath.FromSlash(strings.ToUpper(slash[:1])+slash[1:])+"\n")
	for _, p := range checked {
		if !filepath.IsAbs(p) || filepath.VolumeName(p) == "" {
			t.Fatalf("guard received unnormalized drive path %q", p)
		}
	}
}

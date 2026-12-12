package wsclaudeimport

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func cleanList(in []string) []string {
	out := []string{}
	for _, s := range in {
		if len(out) >= 64 {
			break
		}
		out = append(out, truncateBytes(strings.TrimSpace(s), 2048))
	}
	return out
}
func NewHandoff(p Preprocessed, s Summary, workspace string, names []string, at time.Time) ImportHandoff {
	caveats := []string{}
	seen := map[string]bool{}
	for _, v := range append(append([]string{}, s.Caveats...), p.Caveats...) {
		if !seen[v] {
			seen[v] = true
			caveats = append(caveats, v)
		}
	}
	return ImportHandoff{Version: HandoffVersion, SourceHarness: SourceHarness, SourceSessionID: p.SessionID, SourceWorkspace: workspace, ImportedAt: at.UTC().Format(time.RFC3339Nano), SnapshotPaths: append([]string{}, names...), SnapshotSizeBytes: p.SourceSize, GoalAndContext: s.GoalAndContext, CurrentWork: s.CurrentWork, Decisions: copyList(s.Decisions), FilesAndArtifacts: copyList(s.FilesAndArtifacts), OpenQuestionsOrNextSteps: copyList(s.OpenQuestionsOrNextSteps), Caveats: caveats}
}
func validHandoff(h ImportHandoff) error {
	if h.Version != HandoffVersion {
		return fmt.Errorf("unsupported import handoff version %d", h.Version)
	}
	for _, n := range h.SnapshotPaths {
		if strings.ContainsAny(n, "/\\") || !IsSnapshotPartName(n) {
			return fmt.Errorf("invalid snapshot part name")
		}
	}
	return nil
}
func WriteHandoff(dir string, h ImportHandoff) error {
	if e := validHandoff(h); e != nil {
		return e
	}
	b, e := json.Marshal(h)
	if e != nil {
		return e
	}
	if len(b) > 1<<20 {
		return fmt.Errorf("handoff too large")
	}
	return atomicFile(dir, HandoffFileName, func(f *os.File) error { _, e := f.Write(b); return e })
}
func ReadHandoff(path string) (ImportHandoff, error) {
	var h ImportHandoff
	f, e := fsys.Open(filepath.Clean(path))
	if e != nil {
		return h, e
	}
	defer f.Close()
	b := make([]byte, (1<<20)+1)
	n, e := io.ReadFull(f, b)
	if e != nil && e != io.EOF && e != io.ErrUnexpectedEOF {
		return h, e
	}
	if n > 1<<20 {
		return h, fmt.Errorf("handoff too large")
	}
	if e = json.Unmarshal(b[:n], &h); e != nil {
		return h, e
	}
	return h, validHandoff(h)
}

func copyList(in []string) []string { return append([]string{}, in...) }

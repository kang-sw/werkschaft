package wsagent

import (
	"bytes"
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

type legacySourceBuilder struct {
	err error
}

func (b *legacySourceBuilder) permissionLegacyDeclarations(path string, names ...string) string {
	if b.err != nil {
		return ""
	}
	fixture, err := os.ReadFile(filepath.Join("testdata", "permission-legacy", strings.ReplaceAll(path, "/", "-")+".txt"))
	if err != nil {
		b.err = err
		return ""
	}
	extract := func(raw []byte) (map[string]string, error) {
		fs := token.NewFileSet()
		file, err := parser.ParseFile(fs, path, raw, 0)
		if err != nil {
			return nil, err
		}
		out := make(map[string]string)
		for _, decl := range file.Decls {
			key := ""
			switch d := decl.(type) {
			case *ast.FuncDecl:
				key = d.Name.Name
			case *ast.GenDecl:
				if len(d.Specs) == 1 {
					if typ, ok := d.Specs[0].(*ast.TypeSpec); ok {
						key = typ.Name.Name
					}
				}
			}
			if key != "" {
				out[key] = string(raw[fs.Position(decl.Pos()).Offset:fs.Position(decl.End()).Offset])
			}
		}
		return out, nil
	}
	copied, err := extract(fixture)
	if err != nil {
		b.err = err
		return ""
	}
	var pinned map[string]string
	if output, err := exec.Command("git", "cat-file", "-e", permissionLegacyCommit+"^{commit}").CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "pinned Git object unavailable; skipping byte comparison only: %v\n%s", err, output)
	} else {
		original, err := exec.Command("git", "show", permissionLegacyCommit+":agents-plugin-tool/internal/"+path).CombinedOutput()
		if err != nil {
			b.err = fmt.Errorf("read pinned source: %v\n%s", err, original)
			return ""
		}
		pinned, err = extract(original)
		if err != nil {
			b.err = err
			return ""
		}
	}
	var result strings.Builder
	for _, name := range names {
		body := copied[name]
		if body == "" || (pinned != nil && body != pinned[name]) {
			b.err = fmt.Errorf("fixture %s %s differs from %s", path, name, permissionLegacyCommit)
			return ""
		}
		fmt.Fprintf(&result, "\n// Source: agents-plugin-tool/internal/%s @ %s\n%s\n", path, permissionLegacyCommit, body)
	}
	return result.String()
}

// One process-wide build owns its directory until TestMain removes the temp home.
// Errors are retained by Once too: no fatal exit may strand a partially built cache.
var legacyHarness struct {
	once sync.Once
	dir  string
	err  error
}

func legacyHarnessCommand(t *testing.T, pkg, inner string) *exec.Cmd {
	t.Helper()
	legacyHarness.once.Do(func() { legacyHarness.dir, legacyHarness.err = buildLegacyHarness() })
	if legacyHarness.err != nil {
		t.Fatal(legacyHarness.err)
	}
	suffix := ""
	if runtime.GOOS == "windows" {
		suffix = ".exe"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, filepath.Join(legacyHarness.dir, "bin", pkg+".test"+suffix),
		"-test.timeout=90s", "-test.v", "-test.count=1", "-test.run", "^"+inner+"$")
	cmd.WaitDelay = 5 * time.Second
	cmd.Dir = filepath.Join(legacyHarness.dir, pkg)
	return cmd
}

func buildLegacyHarness() (string, error) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(legacyHarnessHome, "legacy-")
	if err != nil {
		return "", err
	}
	mod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return "", err
	}
	mod = bytes.Replace(mod, []byte("module github.com/kang-sw/devenv"), []byte("module github.com/kang-sw/devenv/permissionlegacy"), 1)
	mod = append(mod, []byte(fmt.Sprintf("\nrequire github.com/kang-sw/devenv v0.0.0\nreplace github.com/kang-sw/devenv => %q\n", root))...)
	sum, err := os.ReadFile(filepath.Join(root, "go.sum"))
	if err != nil {
		return "", err
	}
	files := map[string][]byte{"go.mod": mod, "go.sum": sum}
	for _, spec := range []struct {
		pkg    string
		source func() (string, error)
	}{
		{"playbookmeta", playbookMetaLegacySource},
		{"tierbundle", tierBundleLegacySource},
		{"router", routerLegacySource},
		{"writer", writerLegacySource},
	} {
		source, err := spec.source()
		if err != nil {
			return "", fmt.Errorf("%s: %w", spec.pkg, err)
		}
		files[spec.pkg+"/legacy_test.go"] = []byte(source)
	}
	platform, err := writerLegacyFiles()
	if err != nil {
		return "", err
	}
	for name, body := range platform {
		if !strings.HasPrefix(name, "legacyatomic/") {
			name = "writer/" + name
		}
		files[name] = []byte(body)
	}
	for name, body := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return "", err
		}
		if err := os.WriteFile(path, body, 0600); err != nil {
			return "", err
		}
	}
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		return "", err
	}
	// The playbook-meta inner body and pinned Record codecs are synchronous:
	// JSON/reflection and file reads/writes only, with no goroutines or servers.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "test", "-mod=readonly", "-c", "-o", bin+string(os.PathSeparator),
		"./playbookmeta", "./tierbundle", "./router", "./writer")
	cmd.WaitDelay = 5 * time.Second
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOPROXY=off", "GOSUMDB=off", "GOTOOLCHAIN=local", "GOWORK=off")
	output, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("build legacy harnesses: %w\n%s", err, output)
	}
	return dir, nil
}

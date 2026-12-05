package wsrsrc

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func skillsRootForTest() string {
	return filepath.Join("..", "..", "..", "agents-plugin-wsflow", "skills")
}

// The retained source has curated skills without a tracked manifest. The
// desktop stager synthesizes the same schema and normalized hashes in memory;
// checking its actual output keeps that consumer contract covered without
// regenerating a source artifact that the package deliberately does not ship.
func TestStagedSkillsManifestMatchesCanonicalTree(t *testing.T) {
	root := skillsRootForTest()
	if _, err := os.Stat(filepath.Join(root, "manifest.json")); !os.IsNotExist(err) {
		t.Fatalf("canonical skills must have no generated source manifest: %v", err)
	}
	want, err := GenerateManifest(root)
	if err != nil {
		t.Fatal(err)
	}
	// Reports are browser initiated; the shipped skill inventory must not
	// expose a report-generation entry.
	for name := range want.Files {
		if strings.Contains(strings.ToLower(name), "insights") {
			t.Fatalf("insights entry in shipped skills: %s", name)
		}
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is required for the desktop staging contract")
	}
	cmd := exec.Command(python, "-c", `import importlib.util, pathlib, sys
spec = importlib.util.spec_from_file_location("stage_workflow", sys.argv[1])
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)
sys.stdout.buffer.write(module.package_files(pathlib.Path(sys.argv[2]))["skills/manifest.json"])
`, filepath.Join("..", "..", "desktop", "scripts", "stage-workflow-package.py"), filepath.Dir(root))
	cmd.Env = append(os.Environ(), "PYTHONDONTWRITEBYTECODE=1")
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("desktop skills manifest: %v\n%s", err, output)
	}
	var got Manifest
	if err := json.Unmarshal(output, &got); err != nil {
		t.Fatal(err)
	}
	if len(want.Files) == 0 || !reflect.DeepEqual(got, want) {
		t.Fatalf("staged skills manifest differs from canonical tree:\ngot %+v\nwant %+v", got, want)
	}
}

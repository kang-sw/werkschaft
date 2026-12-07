package cfremoterelay

import (
	"io/fs"
	"reflect"
	"testing"
)

func TestTemplateInventory(t *testing.T) {
	var files []string
	err := fs.WalkDir(TemplateFS, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		files = append(files, path)
		data, err := TemplateFS.ReadFile(path)
		if err != nil {
			return err
		}
		if len(data) == 0 {
			t.Errorf("empty template file %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"package.json", "src/account-records.js", "src/account-relay.js", "src/account.js", "src/blobs.js", "src/mesh-directory.js", "src/mesh-pause.js", "src/mesh-store.js", "src/mesh.js", "src/storage-error.js", "src/store.js", "src/worker.js", "wrangler.toml"}
	if !reflect.DeepEqual(files, want) {
		t.Fatalf("embedded inventory %v; want %v", files, want)
	}
}

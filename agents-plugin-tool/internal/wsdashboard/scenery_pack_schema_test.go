package wsdashboard

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func sceneryPackFixture(t *testing.T, dir string) []sceneryPackFile {
	t.Helper()
	root := filepath.Join("testdata", "shader-pack", filepath.FromSlash(dir))
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	var files []sceneryPackFile
	for _, entry := range entries {
		if entry.IsDir() {
			t.Fatalf("corpus packs must be flat: %s", entry.Name())
		}
		data, err := os.ReadFile(filepath.Join(root, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, sceneryPackFile{Name: entry.Name(), Size: int64(len(data)), Data: data})
	}
	return files
}

func sceneryPackHasCode(issues []sceneryPackIssue, code string) bool {
	for _, issue := range issues {
		if issue.Code == code {
			return true
		}
	}
	return false
}

func TestSceneryPackCorpus(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "shader-pack", "corpus.json"))
	if err != nil {
		t.Fatal(err)
	}
	var corpus struct {
		Cases []struct {
			Dir   string `json:"dir"`
			Valid bool   `json:"valid"`
			Code  string `json:"code"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &corpus); err != nil {
		t.Fatal(err)
	}
	if len(corpus.Cases) == 0 {
		t.Fatal("empty conformance corpus")
	}
	covered := map[string]bool{}
	known := strings.Fields("json schema id reserved_id name slots params camera targets textures signals cadence passes pass_type sim_preset lifecycle expr reference budget file_missing file_name file_type file_size file_count pack_size data_file")
	for _, c := range corpus.Cases {
		t.Run(c.Dir, func(t *testing.T) {
			files := sceneryPackFixture(t, c.Dir)
			info, issues := validateSceneryPackFiles(files)
			if c.Valid != (len(issues) == 0) {
				t.Fatalf("valid=%v, info=%+v, issues=%+v", c.Valid, info, issues)
			}
			if !c.Valid && !sceneryPackHasCode(issues, c.Code) {
				t.Fatalf("want code %q, issues=%+v", c.Code, issues)
			}
			for _, issue := range issues {
				if !sceneryOneOf(issue.Code, known...) || issue.File == "" || issue.Message == "" {
					t.Errorf("invalid diagnostic: %+v", issue)
				}
			}
			covered[c.Code] = true
			for _, file := range files {
				if len(file.Data) >= 40960 || strings.ContainsRune(string(file.Data), '\r') {
					t.Errorf("fixture violates file hygiene: %s", file.Name)
				}
			}
		})
	}
	for _, code := range known {
		if sceneryOneOf(code, "file_size", "file_count", "pack_size") {
			continue // These limits are synthesized below instead of committed.
		}
		if !covered[code] {
			t.Errorf("corpus does not cover %s", code)
		}
	}
}

func TestSceneryPackInfoAndPurity(t *testing.T) {
	files := sceneryPackFixture(t, "valid/minimal")
	before, err := json.Marshal(files)
	if err != nil {
		t.Fatal(err)
	}
	info, issues := validateSceneryPackFiles(files)
	if len(issues) != 0 || !reflect.DeepEqual(info, sceneryPackInfo{ID: "sample", Name: "Sample", Slots: []string{"companionStage"}}) {
		t.Fatalf("info=%+v, issues=%+v", info, issues)
	}
	after, err := json.Marshal(files)
	if err != nil || string(before) != string(after) {
		t.Fatalf("validator mutated its input: %v", err)
	}
	_, again := validateSceneryPackFiles(files)
	if !reflect.DeepEqual(issues, again) {
		t.Fatal("validator changed its verdict on repeat")
	}
}

func TestSceneryPackSizeLimits(t *testing.T) {
	for _, c := range []struct {
		name string
		cap  int
	}{
		{sceneryPackManifestName, sceneryPackManifestCap},
		{"main.glsl", sceneryPackGlslCap},
		{"data.json", sceneryPackJSONCap},
		{"image.png", sceneryPackImageCap},
		{"image.webp", sceneryPackImageCap},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, delta := range []int{0, 1} {
				files := sceneryPackFixture(t, "valid/minimal")
				var data []byte
				if strings.HasSuffix(c.name, ".json") {
					data = []byte("{}")
				}
				found := false
				for i := range files {
					if files[i].Name == c.name {
						files[i].Size = int64(c.cap + delta)
						data = files[i].Data
						found = true
					}
				}
				if !found {
					files = append(files, sceneryPackFile{Name: c.name, Size: int64(c.cap + delta), Data: data})
				}
				_, issues := validateSceneryPackFiles(files)
				if delta == 0 && len(issues) != 0 || delta == 1 && !sceneryPackHasCode(issues, "file_size") {
					t.Fatalf("delta=%d: %+v", delta, issues)
				}
				// A caller cannot bypass the cap by understating Size.
				if delta == 1 {
					for i := range files {
						if files[i].Name == c.name {
							files[i].Size = 0
							files[i].Data = append(append([]byte{}, data...), []byte(strings.Repeat(" ", c.cap+1-len(data)))...)
						}
					}
					_, issues = validateSceneryPackFiles(files)
					if !sceneryPackHasCode(issues, "file_size") {
						t.Fatalf("understated Size bypassed cap: %+v", issues)
					}
				}
			}
		})
	}
	for _, delta := range []int{0, 1} {
		t.Run(fmt.Sprintf("file-count-%d", delta), func(t *testing.T) {
			files := sceneryPackFixture(t, "valid/minimal")
			for len(files) < sceneryPackMaxFiles+delta {
				files = append(files, sceneryPackFile{Name: fmt.Sprintf("extra%d.glsl", len(files))})
			}
			_, issues := validateSceneryPackFiles(files)
			if delta == 0 && len(issues) != 0 || delta == 1 && !sceneryPackHasCode(issues, "file_count") {
				t.Fatalf("delta=%d: %+v", delta, issues)
			}
		})
		t.Run(fmt.Sprintf("pack-size-%d", delta), func(t *testing.T) {
			files := sceneryPackFixture(t, "valid/minimal")
			remaining := int64(sceneryPackSizeCap + delta)
			for _, file := range files {
				remaining -= file.Size
			}
			for remaining > 0 {
				size := min(remaining, int64(sceneryPackImageCap))
				files = append(files, sceneryPackFile{Name: fmt.Sprintf("image%d.png", len(files)), Size: size})
				remaining -= size
			}
			_, issues := validateSceneryPackFiles(files)
			if delta == 0 && len(issues) != 0 || delta == 1 && !sceneryPackHasCode(issues, "pack_size") {
				t.Fatalf("delta=%d: %+v", delta, issues)
			}
		})
	}
}

func TestSceneryPackIndexedBudgets(t *testing.T) {
	for _, c := range []struct {
		name, file string
		cap        int
	}{
		{"vertices", "geometry.json", sceneryPackMaxVertices},
		{"instances", "instances.json", sceneryPackMaxInstances},
	} {
		for _, delta := range []int{0, 1} {
			t.Run(fmt.Sprintf("%s-%d", c.name, delta), func(t *testing.T) {
				files := sceneryPackFixture(t, "valid/indexed")
				obj := sceneryObject{"widths": []int{1}, "data": make([]int, c.cap+delta)}
				if c.file == "geometry.json" {
					obj["indices"] = []int{0, 1, 2}
				}
				data, err := json.Marshal(obj)
				if err != nil {
					t.Fatal(err)
				}
				for i := range files {
					if files[i].Name == c.file {
						files[i].Data, files[i].Size = data, int64(len(data))
					}
				}
				_, issues := validateSceneryPackFiles(files)
				if delta == 0 && len(issues) != 0 || delta == 1 && !sceneryPackHasCode(issues, "budget") {
					t.Fatalf("delta=%d: %+v", delta, issues)
				}
			})
		}
	}
}

func TestSceneryPackExpressions(t *testing.T) {
	for _, source := range []string{
		"0", ".5", "1.", "1e-3 + 2E+4", "!-time", "time / 0",
		"1 + 2 * 3 < 8 && !dragging || quality == 2", "abs(-uAltitude)",
		"min(max(time, dt), 3)", "(a != b) && (c >= d) || (e <= f)",
	} {
		t.Run("valid/"+source, func(t *testing.T) {
			if _, err := sceneryPackExprIdentifiers(source); err != nil {
				t.Fatal(err)
			}
		})
	}
	for _, source := range []string{
		"", " ", "a < b < c", "time.value", "time[0]", "eval(time)",
		"abs()", "abs(time, dt)", "min(time)", "max(time, dt, frame)",
		"min(,time)", "min(time,)", "time;dt", "a = 1", "true ? 1 : 0",
		"'x'", "\"x\"", "0x10", "1e", ".", "1..2", "+1", "1 % 2",
		"(time", "time)", "time dt", "1 & 2", "a ||", "a && && b",
		strings.Repeat(" ", sceneryPackMaxExprLength) + "1",
	} {
		t.Run("invalid/"+source, func(t *testing.T) {
			if _, err := sceneryPackExprIdentifiers(source); err == nil {
				t.Fatal("invalid expression accepted")
			}
		})
	}
	ids, err := sceneryPackExprIdentifiers("max(abs(a), b) + c * a")
	if err != nil || !reflect.DeepEqual(ids, []string{"a", "b", "c", "a"}) {
		t.Fatalf("identifiers=%v, err=%v", ids, err)
	}
	if _, err := sceneryPackExprIdentifiers(strings.Repeat(" ", sceneryPackMaxExprLength-1) + "1"); err != nil {
		t.Fatal("expression at the length cap rejected:", err)
	}
}

func TestSceneryPackReportsIndependentIssues(t *testing.T) {
	files := sceneryPackFixture(t, "valid/minimal")
	for i := range files {
		if files[i].Name == sceneryPackManifestName {
			files[i].Data = []byte(`{"schema":"wrong","id":"off","name":"","slots":[],"passes":[]}`)
			files[i].Size = int64(len(files[i].Data))
		}
	}
	_, issues := validateSceneryPackFiles(files)
	for _, code := range []string{"schema", "reserved_id", "name", "slots", "passes"} {
		if !sceneryPackHasCode(issues, code) {
			t.Errorf("missing independent %s issue: %+v", code, issues)
		}
	}
}

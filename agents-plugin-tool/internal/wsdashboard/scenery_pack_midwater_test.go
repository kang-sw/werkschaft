package wsdashboard

import (
	"bytes"
	"io/fs"
	"net/http"
	"reflect"
	"regexp"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func TestSceneryPackMidwaterOfficial(t *testing.T) {
	const root = "assets/scenery-packs/official/midwater"
	entries, err := fs.ReadDir(sceneryOfficialFS, root)
	if err != nil {
		t.Fatal(err)
	}
	var files []sceneryPackFile
	// Inspect exactly the bytes shipped by the dedicated official-pack embed.
	leaks := regexp.MustCompile(`agents-plugin-tool/|\.ts:|ai-docs|PORT|\b26[0-9]{4}-[a-z][a-z0-9-]*`)
	for _, entry := range entries {
		data, err := sceneryOfficialFS.ReadFile(root + "/" + entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		if len(data) >= 40960 || bytes.ContainsRune(data, '\r') {
			t.Errorf("%s: size/LF contract", entry.Name())
		}
		if leaks.Match(data) {
			t.Errorf("%s: repository reference in shipped text", entry.Name())
		}
		files = append(files, sceneryPackFile{Name: entry.Name(), Data: data})
	}
	info, issues := validateSceneryPackFiles(files)
	if len(issues) != 0 || info.ID != "midwater" {
		t.Fatalf("official pack invalid: %+v %+v", info, issues)
	}
	d := authFixture(t)
	d.config = &ConfigBackend{Options: wsconfig.Options{ConfigHome: t.TempDir()}}
	cookie := authCookie(t, d)
	cat := sceneryTestCatalog(t, companionTestRequest(d, cookie, "GET", sceneryPacksRoute, ""))
	if len(cat.Errors) != 0 {
		t.Fatalf("catalog errors: %+v", cat.Errors)
	}
	var midwater *sceneryPackEntry
	for i := range cat.Packs {
		if cat.Packs[i].ID == "midwater" {
			midwater = &cat.Packs[i]
		}
	}
	if midwater == nil {
		t.Fatalf("missing official midwater: %+v", cat)
	}
	if midwater.Layer != "official" || !reflect.DeepEqual(midwater.Slots, []string{"companionStage"}) ||
		!regexp.MustCompile(`^[0-9a-f]{16}$`).MatchString(midwater.Rev) {
		t.Fatalf("entry: %+v", midwater)
	}
	if len(midwater.Files) != len(files) {
		t.Fatalf("catalog files: %v", midwater.Files)
	}
	for _, file := range files {
		suffix := "/files/" + file.Name
		typ := "text/plain; charset=utf-8"
		if file.Name == sceneryPackManifestName {
			suffix = "/" + file.Name
		}
		if regexp.MustCompile(`\.json$`).MatchString(file.Name) {
			typ = "application/json"
		}
		target := sceneryPacksRoute + "/midwater" + suffix
		w := companionTestRequest(d, cookie, "GET", target+"?rev="+midwater.Rev, "")
		if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), file.Data) ||
			w.Header().Get("Content-Type") != typ ||
			w.Header().Get("Cache-Control") != "private, max-age=31536000, immutable" ||
			w.Header().Get("ETag") != "\""+midwater.Rev+"\"" {
			t.Fatalf("%s: %d %v", file.Name, w.Code, w.Header())
		}
	}
}

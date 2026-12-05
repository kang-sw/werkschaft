package wsdoc

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestReadConventionCompanionAnimClip(t *testing.T) {
	stem, err := ReadConvention("ws-companion-anim-clip")
	if err != nil {
		t.Fatal(err)
	}
	filename, err := ReadConvention("ws-companion-anim-clip.md")
	if err != nil || filename != stem || stem == "" {
		t.Fatalf("filename lookup differs: %v", err)
	}
	_, err = ReadConvention("unknown")
	if err == nil || !strings.Contains(err.Error(), "ws-companion-anim-clip") {
		t.Fatalf("accepted names omit convention: %v", err)
	}
	for _, name := range []string{"../ws-companion-anim-clip", "conventions/ws-companion-anim-clip.md", "conventions\\ws-companion-anim-clip.md"} {
		if _, err := ReadConvention(name); err == nil {
			t.Errorf("accepted path %q", name)
		}
	}
	for _, forbidden := range []string{"agents-plugin-tool/", "agents-plugin-wsflow/", "ai-docs/", "261201-", "00f1173"} {
		if strings.Contains(stem, forbidden) {
			t.Errorf("downstream guide contains repository reference %q", forbidden)
		}
	}
}

func TestCompanionAnimClipGrammarContract(t *testing.T) {
	body, err := ReadConvention("ws-companion-anim-clip")
	if err != nil {
		t.Fatal(err)
	}
	source := animClipSource(t, "companion_pack_clips_v2.go")
	value := animClipSource(t, "companion_pack_clip_v2_value.go")
	cueSection := animClipSection(t, body, "## Cue operators (13)", "### Options and blends")
	rows := regexp.MustCompile("(?m)^\\| \x60([a-z_]+)\x60 \\|.*$").FindAllStringSubmatch(cueSection, -1)
	cues := map[string][]string{}
	for _, row := range rows {
		cells := strings.Split(row[0], "|")
		cues[row[1]] = strings.Fields(strings.Trim(strings.TrimSpace(cells[3]), "\x60— "))
		if len(cues[row[1]]) == 0 {
			cues[row[1]] = nil
		}
	}
	live := map[string][]string{}
	for _, item := range animClipMap(t, source, "clipV2CueForms").Elts {
		pair := item.(*ast.KeyValueExpr)
		name := animClipString(t, pair.Key)
		form := pair.Value.(*ast.CompositeLit)
		var options []string
		if list, ok := form.Elts[2].(*ast.CompositeLit); ok {
			for _, option := range list.Elts {
				options = append(options, animClipString(t, option))
			}
		}
		live[name] = options
	}
	if len(cues) != 13 || !reflect.DeepEqual(cues, live) {
		t.Fatalf("documented cue options differ from live grammar:\ndoc: %v\nlive: %v", cues, live)
	}

	valueSection := animClipSection(t, body, "## Value operators (22)", "## Hard limits")
	var documented []string
	for _, row := range regexp.MustCompile("(?m)^\\| \x60([a-z_]+)\x60 \\|").FindAllStringSubmatch(valueSection, -1) {
		documented = append(documented, row[1])
	}
	operators := map[string]bool{}
	for _, name := range []string{"clipV2NamedArity", "clipV2ScalarArity"} {
		for _, item := range animClipMap(t, value, name).Elts {
			operators[animClipString(t, item.(*ast.KeyValueExpr).Key)] = true
		}
	}
	ast.Inspect(animClipFunction(t, value, "read"), func(node ast.Node) bool {
		if clause, ok := node.(*ast.CaseClause); ok {
			for _, item := range clause.List {
				operators[animClipString(t, item)] = true
			}
		}
		return true
	})
	if len(documented) != 22 || len(operators) != 22 {
		t.Fatalf("value operator counts: doc %d, live %d", len(documented), len(operators))
	}
	for _, op := range documented {
		if !operators[op] {
			t.Errorf("unknown documented value operator %q", op)
		}
		delete(operators, op)
	}
	if len(operators) != 0 {
		t.Errorf("undocumented value operators: %v", operators)
	}

	boneSection := animClipSection(t, body, "## Humanoid bones (55)", "## Anchors, sockets")
	block := animClipSection(t, boneSection, "\x60\x60\x60text", "\x60\x60\x60")
	bones := strings.Fields(block)
	var liveBones []string
	ast.Inspect(animClipFunction(t, source, "clipV2Bone"), func(node ast.Node) bool {
		if literal, ok := node.(*ast.BasicLit); ok && literal.Kind == token.STRING {
			liveBones = append(liveBones, animClipString(t, literal))
		}
		return true
	})
	slices.Sort(bones)
	slices.Sort(liveBones)
	if len(bones) != 55 || !slices.Equal(bones, liveBones) {
		t.Fatalf("documented bones differ: doc %v, live %v", bones, liveBones)
	}

	for _, want := range []string{
		"Scalar", "Vec3", "Point", "256 KiB", "262144", "600 seconds",
		"64 nodes", "depth 72", "8 active IK/prop", "four dependency",
		"32 expanded", "integer-millisecond", "half-open", "Duplicate object keys",
		"hand_l hand_r palm_l palm_r shoulder_l shoulder_r",
		"phone#screen", "coffee#grip", "laptop#keyboard", "desk#spot", "desk#surface",
		"VRM 0.x", "VRM 1.0", "Euler XYZ degrees", "negates X",
		"look\x60 has no offset", "pole\x60 is a Point",
		"mood.energy speech.amp speech.env rail.vel rail.vel.smooth working.weight",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing grammar contract %q", want)
		}
	}
	recipe := animClipSection(t, body, "\x60\x60\x60json", "\x60\x60\x60")
	var document struct {
		Schema string
		Key    string
		Steps  [][]any
		Loop   json.RawMessage
	}
	if err := json.Unmarshal([]byte(recipe), &document); err != nil {
		t.Fatal(err)
	}
	if document.Schema != "ws-companion-clip/v2" || document.Key == "" || len(document.Steps) == 0 || string(document.Loop) != "[0.4, 1.4]" {
		t.Fatalf("recipe envelope drift: %+v", document)
	}
	for _, ref := range regexp.MustCompile("std:([a-z][a-z0-9_-]*)/([a-z][a-z0-9_-]*)").FindAllStringSubmatch(recipe, -1) {
		path := filepath.Join("..", "wsdashboard", "assets", "companion", "clip-std", ref[1], ref[2]+".clip2.json")
		if _, err := os.Stat(path); err != nil {
			t.Errorf("recipe dependency %s: %v", ref[0], err)
		}
	}
	for _, step := range document.Steps {
		op, ok := step[0].(string)
		if _, known := live[op]; !ok || !known {
			t.Errorf("recipe uses unknown cue %v", step)
		}
	}
}

func animClipSource(t *testing.T, name string) *ast.File {
	t.Helper()
	path := filepath.Join("..", "wsdashboard", name)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	file, err := parser.ParseFile(token.NewFileSet(), path, raw, 0)
	if err != nil {
		t.Fatal(err)
	}
	return file
}

func animClipString(t *testing.T, expression ast.Expr) string {
	t.Helper()
	literal, ok := expression.(*ast.BasicLit)
	if !ok || literal.Kind != token.STRING {
		t.Fatalf("expected string literal: %T", expression)
	}
	value, err := strconv.Unquote(literal.Value)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func animClipMap(t *testing.T, source *ast.File, name string) *ast.CompositeLit {
	t.Helper()
	for _, decl := range source.Decls {
		group, ok := decl.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, spec := range group.Specs {
			value, ok := spec.(*ast.ValueSpec)
			if ok && len(value.Names) == 1 && value.Names[0].Name == name {
				return value.Values[0].(*ast.CompositeLit)
			}
		}
	}
	t.Fatalf("missing live map %s", name)
	return nil
}

func animClipFunction(t *testing.T, source *ast.File, name string) *ast.FuncDecl {
	t.Helper()
	for _, decl := range source.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.Name == name {
			return fn
		}
	}
	t.Fatalf("missing live function %s", name)
	return nil
}

func animClipSection(t *testing.T, body, start, end string) string {
	t.Helper()
	_, rest, ok := strings.Cut(body, start)
	if !ok {
		t.Fatalf("missing section %q", start)
	}
	section, _, ok := strings.Cut(rest, end)
	if !ok {
		t.Fatalf("missing section end %q", end)
	}
	return section
}

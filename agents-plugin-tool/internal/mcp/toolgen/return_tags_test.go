package toolgen

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTagTestTypes(t *testing.T, root, src string) {
	t.Helper()
	pkgDir := filepath.Join(root, "internal", "tagtest")
	if err := os.MkdirAll(pkgDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, "types.go"), []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestCheckReturnJSONTags(t *testing.T) {
	t.Run("missing_tag_rejected_while_generate_unchanged", func(t *testing.T) {
		root, dir := shapeFixture(t)
		writeTagTestTypes(t, root, `package tagtest

type Sample struct {
	OK      bool   `+"`json:\"ok\"`"+`
	Missing string
}
`)
		writeShapeDeclaration(t, dir, "@returnsGo tagtest.Sample")

		if _, err := GenerateDir(dir); err != nil {
			t.Fatalf("GenerateDir unexpected error: %v", err)
		}
		err := CheckReturnJSONTags(dir)
		if err == nil {
			t.Fatal("CheckReturnJSONTags succeeded, want error for missing JSON tag")
		}
		if !strings.Contains(err.Error(), "Missing") {
			t.Fatalf("error %q does not name missing field %q", err, "Missing")
		}
	})

	t.Run("empty_name_omitempty_rejected", func(t *testing.T) {
		root, dir := shapeFixture(t)
		writeTagTestTypes(t, root, `package tagtest

type Sample struct {
	EmptyName string `+"`json:\",omitempty\"`"+`
}
`)
		writeShapeDeclaration(t, dir, "@returnsGo tagtest.Sample")

		err := CheckReturnJSONTags(dir)
		if err == nil {
			t.Fatal("CheckReturnJSONTags succeeded, want error for empty-name omitempty tag")
		}
		if !strings.Contains(err.Error(), "EmptyName") {
			t.Fatalf("error %q does not name field %q", err, "EmptyName")
		}
	})

	t.Run("valid_ignored_promoted_shadowed_and_marshaler_fields", func(t *testing.T) {
		root, dir := shapeFixture(t)
		writeTagTestTypes(t, root, `package tagtest

import "fixture.local/shapes/internal/shapes"

type Base struct {
	Promoted string `+"`json:\"promoted\"`"+`
	Shadowed string
}

type PtrBase struct {
	PtrPromoted int `+"`json:\"ptr_promoted\"`"+`
}

type EqualDepthUntagged struct {
	Tie string
}

type EqualDepthTagged struct {
	Tie string `+"`json:\"Tie\"`"+`
}

type CustomMarshaler struct {
	HiddenUntagged string
}

func (CustomMarshaler) MarshalJSON() ([]byte, error) { return nil, nil }

type CustomTextMarshaler struct {
	HiddenText string
}

func (*CustomTextMarshaler) MarshalText() ([]byte, error) { return nil, nil }

type Sample struct {
	Base
	*PtrBase
	EqualDepthUntagged
	EqualDepthTagged
	Shadowed  string               `+"`json:\"Shadowed\"`"+`
	Ignored   string               `+"`json:\"-\"`"+`
	unexported int
	Custom    CustomMarshaler      `+"`json:\"custom\"`"+`
	Text      *CustomTextMarshaler `+"`json:\"text\"`"+`
	Fixture   shapes.CustomJSON    `+"`json:\"fixture\"`"+`
}
`)
		writeShapeDeclaration(t, dir, "@returnsGo tagtest.Sample")

		if err := CheckReturnJSONTags(dir); err != nil {
			t.Fatalf("CheckReturnJSONTags unexpected error: %v", err)
		}
	})

	t.Run("extractor_error_converted_to_error", func(t *testing.T) {
		root, dir := shapeFixture(t)
		writeTagTestTypes(t, root, `package tagtest

type Present struct {
	OK bool `+"`json:\"ok\"`"+`
}
`)
		writeShapeDeclaration(t, dir, "@returnsGo tagtest.DoesNotExist")

		err := CheckReturnJSONTags(dir)
		if err == nil {
			t.Fatal("CheckReturnJSONTags succeeded, want error for missing Go type")
		}
		if !strings.Contains(err.Error(), "DoesNotExist") {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}

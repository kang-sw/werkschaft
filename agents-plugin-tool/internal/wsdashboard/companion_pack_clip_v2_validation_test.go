package wsdashboard

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestCompanionClipV2ValidationConformance(t *testing.T) {
	raw, err := os.ReadFile("testdata/companion-clip-v2-conformance.json")
	if err != nil {
		t.Fatal(err)
	}
	var corpus struct {
		Standalone []struct {
			Name       string
			JSON       string
			Key        string
			Error      string
			Refs       []string
			Warnings   []string
			PadToBytes int
		}
	}
	if err := json.Unmarshal(raw, &corpus); err != nil {
		t.Fatal(err)
	}
	if len(corpus.Standalone) == 0 {
		t.Fatal("no standalone conformance cases")
	}
	for _, fixture := range corpus.Standalone {
		t.Run(fixture.Name, func(t *testing.T) {
			data := fixture.JSON
			if fixture.PadToBytes != 0 {
				if len(data) > fixture.PadToBytes {
					t.Fatal("fixture already exceeds its padding target")
				}
				data += strings.Repeat(" ", fixture.PadToBytes-len(data))
			}
			checked, err := validateCompanionClipV2([]byte(data), fixture.Key)
			if !slices.Equal(checked.Warnings, fixture.Warnings) {
				t.Fatalf("warnings = %q, want %q", checked.Warnings, fixture.Warnings)
			}
			if fixture.Error != "" {
				if err == nil || !strings.Contains(err.Error(), fixture.Error) {
					t.Fatalf("error = %v, want %q", err, fixture.Error)
				}
				if len(checked.Refs) != 0 {
					t.Fatalf("invalid clip returned blend references %q", checked.Refs)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(checked.Refs, fixture.Refs) {
				t.Fatalf("blend references = %q, want %q", checked.Refs, fixture.Refs)
			}
		})
	}
}

func TestCompanionClipV2ValidationRejectsInvalidUTF8(t *testing.T) {
	data := []byte("{\"schema\":\"ws-companion-clip/v2\",\"key\":\"walk\",\"steps\":[[\"mark\",\"\xff\"]]}")
	if _, err := validateCompanionClipV2(data, ""); err == nil || !strings.Contains(err.Error(), "UTF-8") {
		t.Fatalf("error = %v, want UTF-8 error", err)
	}
}

func TestCompanionPackClipV2ValidationIKPin(t *testing.T) {
	cases := []struct {
		name    string
		target  string
		wantErr string
	}{
		{name: "legacy_pin", target: `["pin"]`},
		{name: "anchor_pin", target: `["pin","laptop#keyboard"]`},
		{name: "empty_anchor", target: `["pin",""]`, wantErr: "non-empty anchor name"},
		{name: "number_anchor", target: `["pin",123]`, wantErr: "non-empty anchor name"},
		{name: "null_anchor", target: `["pin",null]`, wantErr: "non-empty anchor name"},
		{name: "expr_anchor", target: `["pin",["pos_of","laptop#keyboard"]]`, wantErr: "non-empty anchor name"},
		{name: "too_many_args", target: `["pin","laptop#keyboard","extra"]`, wantErr: "invalid arity for pin"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte(`{"schema":"ws-companion-clip/v2","key":"typing","steps":[["ik","hand_r",` + tc.target + `]]}`)
			_, err := validateCompanionClipV2(data, "")
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %v, want %q", err, tc.wantErr)
			}
		})
	}
}

func TestCompanionClipV2AdditiveReflex(t *testing.T) {
	for _, step := range []string{
		`["reflex","blink","off"]`, `["ik","hand_r",["pin"]]`,
		`["prop","phone",["detach"]]`, `["look","camera"]`,
	} {
		_, err := validateCompanionClipV2([]byte(`{"schema":"ws-companion-clip/v2","key":"test","blend":"add","steps":[`+step+`]}`), "")
		if strings.Contains(step, "reflex") {
			if err != nil {
				t.Fatal(err)
			}
		} else if err == nil || !strings.Contains(err.Error(), "forbidden with blend add") {
			t.Fatalf("step %s: error %v", step, err)
		}
	}
}

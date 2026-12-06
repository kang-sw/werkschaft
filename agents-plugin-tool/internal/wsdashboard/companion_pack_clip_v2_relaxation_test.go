package wsdashboard

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestCompanionClipV2RelaxationConformance(t *testing.T) {
	data, err := os.ReadFile("testdata/companion-clip-v2-relaxation.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures []struct {
		Name   string
		Clip   json.RawMessage
		Expect struct {
			Warnings []string
			Error    *string
		}
	}
	if err := json.Unmarshal(data, &fixtures); err != nil {
		t.Fatal(err)
	}
	if len(fixtures) != 56 {
		t.Fatalf("relaxation cases = %d, want 56", len(fixtures))
	}
	for _, fixture := range fixtures {
		t.Run(fixture.Name, func(t *testing.T) {
			before := bytes.Clone(fixture.Clip)
			checked, err := validateCompanionClipV2(fixture.Clip, "")
			if !slices.Equal(checked.Warnings, fixture.Expect.Warnings) {
				t.Errorf("warnings = %q, want %q", checked.Warnings, fixture.Expect.Warnings)
			}
			if fixture.Expect.Error != nil {
				if err == nil || !strings.Contains(err.Error(), *fixture.Expect.Error) {
					t.Fatalf("error = %v, want %q", err, *fixture.Expect.Error)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(before, fixture.Clip) {
				t.Fatal("validator mutated raw bytes")
			}
		})
	}
}

func companionRelaxedClip(key string) string {
	return "{\n \"schema\":\"ws-companion-clip/v2\", \"key\":\"" + key + "\",\n" +
		" \"future_header\":{\"keep\":[1, 2]}, \"steps\":[\n" +
		" [\"future_move\",{\"dur\":500}],\n" +
		" [\"bone\",\"head\",0,0,0,{\"dur\":0.1,\"future_option\":{\"keep\":true}}]]\n}"
}

func companionRelaxedWarnings() []string {
	return []string{
		"unknown header field \"future_header\"; ignored",
		"steps[0]: unknown opcode \"future_move\"; step ignored",
		"steps[1]: unknown option \"future_option\" for bone; ignored",
	}
}

func companionAssertRelaxedBytes(t *testing.T, f companionClipFixture, key, raw string) {
	t.Helper()
	if got := f.file(t, companionClipV2File(key)); !bytes.Equal(got, []byte(raw)) {
		t.Fatalf("stored bytes changed: %s", got)
	}
	w := companionTestRequest(f.d, f.cookie, http.MethodGet, companionTestClipV2Path(key+companionClipV2Ext), "")
	if w.Code != http.StatusOK || w.Body.String() != raw {
		t.Fatalf("GET = %d %s, want exact raw bytes", w.Code, w.Body)
	}
}

func TestCompanionClipV2RelaxedWriteWarningsAndRoundTrip(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	raw := companionRelaxedClip("future")
	result := companionTestClipV2Put(t, f, "future", raw)
	if !slices.Equal(result.Warnings, companionRelaxedWarnings()) {
		t.Fatalf("write warnings = %q", result.Warnings)
	}
	companionAssertRelaxedBytes(t, f, "future", raw)
	// Metadata-only and identical saves must keep warnings visible, too.
	w := f.author(http.MethodPut, companionTestClipV2Path("future"), f.rev(t), companionTestPutBody("", companionTestClipV2Entry("future")))
	if w.Code != http.StatusOK {
		t.Fatalf("metadata PUT: %d %s", w.Code, w.Body)
	}
	metadata := companionRouteDecode[companionClipResult](t, w)
	if !slices.Equal(metadata.Warnings, result.Warnings) {
		t.Fatalf("metadata warnings = %q", metadata.Warnings)
	}
	again := companionTestClipV2Put(t, f, "future", raw)
	if !slices.Equal(again.Warnings, result.Warnings) {
		t.Fatalf("no-op warnings = %q", again.Warnings)
	}
	companionAssertRelaxedBytes(t, f, "future", raw)
	pack := f.d.companionPacks.reload(f.opts()).byID[companionClipTestPack]
	if !bytes.Equal(pack.clips[companionClipV2File("future")], []byte(raw)) || len(pack.info.ClipWarnings) != 3 {
		t.Fatalf("reload lost raw clip or warnings: %q", pack.info.ClipWarnings)
	}
}

func TestCompanionClipV2PalmWriteRejectsWithoutMutation(t *testing.T) {
	for _, fixture := range []struct{ name, options, error string }{
		{"unpaired", `{"palm_index":["pos_of","desk#index"]}`, "palm_index and palm_little must appear together"},
		{"own_owner", `{"palm_index":["pos_of","leftHand"],"palm_little":["pos_of","desk#little"]}`, "palm option references its own IK owner"},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			for _, existing := range []bool{false, true} {
				f := newCompanionClipFixture(t, "")
				original := companionTestClipV2("palm", `["bone","head",0,0,0]`)
				if existing {
					companionTestClipV2Put(t, f, "palm", original)
				}
				rev, manifest := f.rev(t), f.file(t, companionManifestName)
				raw := companionTestClipV2("palm", `["ik","hand_l",["pos_of","desk#wrist"],`+fixture.options+`]`)
				w := f.author(http.MethodPut, companionTestClipV2Path("palm"), rev, companionTestPutBody(raw, companionTestClipV2Entry("palm")))
				if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), fixture.error) {
					t.Fatalf("bad palm PUT: %d %s", w.Code, w.Body)
				}
				if f.rev(t) != rev || !bytes.Equal(f.file(t, companionManifestName), manifest) {
					t.Fatal("rejected write mutated pack")
				}
				if existing {
					if string(f.file(t, companionClipV2File("palm"))) != original {
						t.Fatal("rejected write changed existing clip")
					}
				} else {
					f.absent(t, companionClipV2File("palm"))
				}
			}
		})
	}
}

func TestCompanionClipV2RelaxedStudioSync(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	session := companionStudioBind(t, f)
	raw := companionRelaxedClip("future")
	companionStudioWriteClip(t, f, "future", raw)
	if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err != nil {
		t.Fatal(err)
	}
	events := companionStudioRecords(t, f.d, 0)
	if len(events) != 1 || events[0].Error != "" || !slices.Equal(events[0].Warnings, companionRelaxedWarnings()) {
		t.Fatalf("sync events = %+v", events)
	}
	if !bytes.Equal(events[0].Clip, []byte(raw)) {
		// JSON encoding compacts RawMessage; the storage and GET checks below
		// assert exact bytes, while the event must preserve the complete AST.
		var got, want any
		_ = json.Unmarshal(events[0].Clip, &got)
		_ = json.Unmarshal([]byte(raw), &want)
		a, _ := json.Marshal(got)
		b, _ := json.Marshal(want)
		if !bytes.Equal(a, b) {
			t.Fatal("sync event lost unknown data")
		}
	}
	companionAssertRelaxedBytes(t, f, "future", raw)
	inspect, err := f.d.CompanionStudioInspect(session.ReplyID)
	if err != nil {
		t.Fatal(err)
	}
	for _, warning := range companionRelaxedWarnings() {
		if !slices.Contains(inspect.Warnings, companionClipV2File("future")+": "+warning) {
			t.Fatalf("inspect warnings = %q, missing %q", inspect.Warnings, warning)
		}
	}
}

func TestCompanionClipV2RelaxedUnpack(t *testing.T) {
	const ref = "std:motion/nod"
	std := companionClipV2Std()
	before := std[ref]
	raw := companionRelaxedClip("nod") + "\n"
	std[ref] = []byte(raw)
	t.Cleanup(func() { std[ref] = before })
	t.Run("route", func(t *testing.T) {
		f := newCompanionClipFixture(t, "")
		w := f.author(http.MethodPost, companionPacksRoute+"/"+companionClipTestPack+"/clips-v2/unpack", f.rev(t), []byte(`{"refs":["std:motion/nod"]}`))
		if w.Code != http.StatusOK {
			t.Fatalf("unpack: %d %s", w.Code, w.Body)
		}
		result := companionRouteDecode[companionUnpackResult](t, w)
		if !slices.Equal(result.Warnings, companionRelaxedWarnings()) {
			t.Fatalf("unpack warnings = %q", result.Warnings)
		}
		companionAssertRelaxedBytes(t, f, "nod", raw)
	})
	t.Run("MCP host", func(t *testing.T) {
		f := newCompanionClipFixture(t, "")
		session := companionStudioBind(t, f)
		result, err := f.d.CompanionStudioUnpack(session.ReplyID, ref, "", "", false)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(result.Warnings, companionRelaxedWarnings()) {
			t.Fatalf("MCP host warnings = %q", result.Warnings)
		}
		companionAssertRelaxedBytes(t, f, "nod", raw)
	})
}

func TestCompanionClipV2UnicodeWarningParity(t *testing.T) {
	names := []string{"\ue000", "🦴", "a\n", "<&>\u2028"}
	document := map[string]any{"schema": companionClipV2Schema, "key": "unicode"}
	options := map[string]any{}
	for _, name := range names {
		document[name], options[name] = true, true
	}
	document["steps"] = []any{[]any{"bone", "head", 0, 0, 0, options}}
	raw, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	checked, err := validateCompanionClipV2(raw, "")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{}
	// Object.keys(...).sort() uses UTF-16 order, so the astral name precedes
	// the BMP private-use character; JSON.stringify keeps U+2028 literal.
	quoted := []string{"\"<&>\u2028\"", "\"a\\n\"", "\"🦴\"", "\"\ue000\""}
	for _, name := range quoted {
		want = append(want, "unknown header field "+name+"; ignored")
	}
	for _, name := range quoted {
		want = append(want, "steps[0]: unknown option "+name+" for bone; ignored")
	}
	if !slices.Equal(checked.Warnings, want) {
		t.Fatalf("warnings = %q, want %q", checked.Warnings, want)
	}
}

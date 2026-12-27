package wsconfigservice

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

const (
	pinTestShared   = `"shared":{"slots":{"small":{"harness":"codex","model":"s"},"large":{"harness":"claude","model":"l"}}}`
	pinTestGlobal   = `"ws-pin-g":{"harness":"codex","model":"g"}`
	pinTestPointers = `"nodes":{"mine":{"*":"shared:*","small":"ws-pin-g"}}`
)

type pinTransferFixture struct {
	t    *testing.T
	c    *Catalog
	opts wsconfig.Options
}

func newPinTransferFixture(t *testing.T) pinTransferFixture {
	t.Helper()
	return pinTransferFixture{t, transferCatalog(t), wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir(), ProjectRoot: t.TempDir()}}
}

func (f pinTransferFixture) path(scope wsconfig.Scope) string {
	f.t.Helper()
	path, err := wsconfig.GlobalPath(f.opts)
	if scope == wsconfig.ScopeProject {
		path, err = wsconfig.Path(f.opts)
	}
	if err != nil {
		f.t.Fatal(err)
	}
	return path
}

func (f pinTransferFixture) writeFile(scope wsconfig.Scope, text string) {
	f.t.Helper()
	path := f.path(scope)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

// seed also stores a scalar, so a partial apply is visible.
func (f pinTransferFixture) seed(scope wsconfig.Scope, routing string) {
	f.t.Helper()
	f.writeFile(scope, `{"overrides":{"workflow.lang":"en"},"structured_overrides":{"agent.tier_routing":`+routing+`}}`)
}

func (f pinTransferFixture) bytes(scope wsconfig.Scope) []byte {
	f.t.Helper()
	raw, err := os.ReadFile(f.path(scope))
	if err != nil && !os.IsNotExist(err) {
		f.t.Fatal(err)
	}
	return raw
}

func (f pinTransferFixture) stored() json.RawMessage {
	f.t.Helper()
	cfg, _, err := wsconfig.ReadStoredConfig(f.opts, wsconfig.ScopeProject)
	if err != nil {
		f.t.Fatal(err)
	}
	return cfg.StructuredOverrides[wsconfig.ItemAgentTierRouting]
}

func (f pinTransferFixture) preview(records ...TransferRecord) TransferPreview {
	f.t.Helper()
	preview, err := f.c.PreviewTransfer(f.opts, wsconfig.ScopeProject, TransferBundle{Records: records})
	if err != nil {
		f.t.Fatal(err)
	}
	if len(preview.Rows) != len(records) {
		f.t.Fatalf("preview rows = %+v", preview.Rows)
	}
	return preview
}

func (f pinTransferFixture) apply(revision string, records ...TransferRecord) error {
	ids := make([]string, 0, len(records))
	for _, r := range records {
		ids = append(ids, r.ID)
	}
	_, err := f.c.ApplyTransfer(f.opts, wsconfig.ScopeProject, TransferBundle{Records: records}, ids, revision)
	return err
}

// accept previews and applies payload. Both must yield want, and Global must
// keep its bytes.
func (f pinTransferFixture) accept(source wsconfig.Scope, payload, want string) {
	f.t.Helper()
	global := f.bytes(wsconfig.ScopeGlobal)
	r := transferRecord(source, wsconfig.ItemAgentTierRouting, payload, nil)
	preview := f.preview(r)
	row := preview.Rows[0]
	if !row.Applicable || !jsonEqual(row.Value, json.RawMessage(want)) {
		f.t.Fatalf("preview of %s = %s %s, want %s", payload, row.Status, row.Value, want)
	}
	if err := f.apply(preview.Revision, r); err != nil {
		f.t.Fatalf("apply %s: %v", payload, err)
	}
	if got := f.stored(); !jsonEqual(got, row.Value) {
		f.t.Fatalf("stored %s, previewed %s", got, row.Value)
	}
	if !bytes.Equal(global, f.bytes(wsconfig.ScopeGlobal)) {
		f.t.Fatal("a Project import changed Global")
	}
	if again := f.preview(r).Rows[0]; again.Status != "unchanged" {
		f.t.Fatalf("repeated import = %+v, want unchanged", again)
	}
}

// refuseApply submits the records with a scalar ahead of them: none may land.
func (f pinTransferFixture) refuseApply(revision, reason string, records ...TransferRecord) {
	f.t.Helper()
	project, global := f.bytes(wsconfig.ScopeProject), f.bytes(wsconfig.ScopeGlobal)
	scalar := transferRecord(wsconfig.ScopeGlobal, "workflow.lang", `"ko"`, nil)
	err := f.apply(revision, append([]TransferRecord{scalar}, records...)...)
	if err == nil || (reason != "" && err.Error() != reason) {
		f.t.Fatalf("apply = %v, want refusal %q", err, reason)
	}
	if !bytes.Equal(project, f.bytes(wsconfig.ScopeProject)) || !bytes.Equal(global, f.bytes(wsconfig.ScopeGlobal)) {
		f.t.Fatal("a refused import wrote part of its batch")
	}
}

func (f pinTransferFixture) refuse(payload string) {
	f.t.Helper()
	for _, source := range []wsconfig.Scope{wsconfig.ScopeGlobal, wsconfig.ScopeProject} {
		r := transferRecord(source, wsconfig.ItemAgentTierRouting, payload, nil)
		preview := f.preview(r)
		if row := preview.Rows[0]; row.Applicable || row.Status != "project_bundle" {
			f.t.Fatalf("preview of %s = %+v, want project_bundle", payload, row)
		}
		f.refuseApply(preview.Revision, "", r)
	}
}

func TestProjectTierPinTransferStripsGlobalBundles(t *testing.T) {
	// Equal after normalization only: padding, empty optional fields, order.
	const respelled = `{"nodes":{"mine":{"small":"ws-pin-g","*":"shared:*"}},"bundles":{
		"ws-pin-g":{"model":" g ","effort":"","provider":"","harness":"codex"},
		"shared":{"slots":{"large":{"model":"l","harness":" claude"},"small":{"harness":"codex","model":"s","effort":" "}}}}}`
	for _, source := range []wsconfig.Scope{wsconfig.ScopeGlobal, wsconfig.ScopeProject} {
		for name, tc := range map[string]struct{ payload, want string }{
			"all inherited":     {`{` + pinTestPointers + `,"bundles":{` + pinTestShared + `,` + pinTestGlobal + `}}`, `{` + pinTestPointers + `}`},
			"normalized equal":  {respelled, `{` + pinTestPointers + `}`},
			"unreferenced":      {`{"bundles":{` + pinTestShared + `}}`, `{}`},
			"local pin remains": {`{` + pinTestPointers + `,"bundles":{` + pinTestShared + `,"ws-pin-p":{"harness":"claude","model":"p"}}}`, `{` + pinTestPointers + `,"bundles":{"ws-pin-p":{"harness":"claude","model":"p"}}}`},
			"empty bundles":     {`{` + pinTestPointers + `,"bundles":{}}`, `{` + pinTestPointers + `}`},
			"null bundles":      {`{` + pinTestPointers + `,"bundles":null}`, `{` + pinTestPointers + `}`},
		} {
			t.Run(string(source)+"/"+name, func(t *testing.T) {
				f := newPinTransferFixture(t)
				f.seed(wsconfig.ScopeGlobal, `{"bundles":{`+pinTestShared+`,`+pinTestGlobal+`}}`)
				f.accept(source, tc.payload, tc.want)
			})
		}
	}
}

func TestProjectTierPinTransferRetainsStoredShadowBeforeStripping(t *testing.T) {
	const own = `"shared":{"harness":"claude","model":"project"}`
	f := newPinTransferFixture(t)
	f.seed(wsconfig.ScopeGlobal, `{"bundles":{`+pinTestShared+`,`+pinTestGlobal+`}}`)
	// Identical to both layers: the stored Project copies win over stripping.
	identical := `{` + pinTestPointers + `,"bundles":{` + pinTestShared + `,` + pinTestGlobal + `}}`
	f.seed(wsconfig.ScopeProject, identical)
	f.accept(wsconfig.ScopeGlobal, identical, identical)

	// A differing stored shadow is kept as well, but not a third version.
	f.seed(wsconfig.ScopeProject, `{"bundles":{`+own+`}}`)
	kept := `{"nodes":{"mine":{"*":"shared:*"}},"bundles":{` + own + `}}`
	f.accept(wsconfig.ScopeProject, kept, kept)
	f.refuse(`{"bundles":{"shared":{"harness":"claude","model":"third"}}}`)
	// Global's version replaces the shadow by dropping it.
	f.accept(wsconfig.ScopeGlobal, `{"nodes":{"mine":{"*":"shared:*"}},"bundles":{`+pinTestShared+`}}`, `{"nodes":{"mine":{"*":"shared:*"}}}`)
}

func TestProjectTierPinTransferLocalPinsAndOrdinaryBundles(t *testing.T) {
	const legacy = `"legacy":{"harness":"claude","model":"old"}`
	f := newPinTransferFixture(t)
	f.seed(wsconfig.ScopeGlobal, `{"bundles":{`+pinTestShared+`,`+pinTestGlobal+`}}`)
	f.seed(wsconfig.ScopeProject, `{"bundles":{`+legacy+`}}`)
	for _, payload := range []string{
		`{"bundles":{"new":{"harness":"claude","model":"m"}}}`,
		`{"bundles":{"new":{"slots":{"small":{"harness":"claude","model":"m"}}}}}`,
		`{"bundles":{"ws-pin-w":{"slots":{"small":{"harness":"claude","model":"m"}}}}}`,
		`{"bundles":{"legacy":{"harness":"claude","model":"edited"}}}`,
		`{"bundles":{"ws-pin-g":{"harness":"codex","model":"differs"}}}`,
		`{"bundles":{"shared":{"harness":"codex","model":"differs"}}}`,
		// Unchanged, but Global has no bundle to answer for the reference.
		`{"nodes":{"mine":{"*":"legacy:*"}},"bundles":{` + legacy + `}}`,
	} {
		f.refuse(payload)
	}
	for _, payload := range []string{
		// Unreferenced legacy, then an orphan pin, a referenced and a changed one.
		`{"bundles":{` + legacy + `}}`,
		`{"bundles":{` + legacy + `,"ws-pin-p":{"harness":"claude","model":"p"}}}`,
		`{"nodes":{"mine":{"*":"ws-pin-p"}},"bundles":{"ws-pin-p":{"harness":"claude","model":"p"}}}`,
		`{"nodes":{"mine":{"*":"ws-pin-p"}},"bundles":{"ws-pin-p":{"harness":"claude","model":"q"}}}`,
	} {
		f.accept(wsconfig.ScopeProject, payload, payload)
	}
}

func TestProjectTierPinTransferUnreadableGlobal(t *testing.T) {
	const (
		legacy = `"legacy":{"harness":"claude","model":"old"}`
		pin    = `"ws-pin-p":{"harness":"claude","model":"p"}`
		nodes  = `"nodes":{"mine":{"*":"legacy:*","small":"ws-pin-p"}}`
	)
	for name, broken := range map[string]string{
		"empty file":           ``,
		"malformed config":     `{"structured_overrides":`,
		"malformed tier value": `{"structured_overrides":{"agent.tier_routing":{"bundles":[]}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newPinTransferFixture(t)
			f.writeFile(wsconfig.ScopeGlobal, broken)
			f.seed(wsconfig.ScopeProject, `{`+nodes+`,"bundles":{`+legacy+`,`+pin+`}}`)
			for _, payload := range []string{
				`{"bundles":{` + pin + `,"ws-pin-n":{"harness":"claude","model":"n"}}}`,
				`{"bundles":{"ws-pin-p":{"harness":"claude","model":"edited"}}}`,
				// Nothing changed, yet the ordinary bundle's Global
				// counterpart cannot be shown to exist.
				`{` + nodes + `,"bundles":{` + legacy + `,` + pin + `}}`,
			} {
				f.refuse(payload)
			}
			for _, payload := range []string{
				`{"nodes":{"mine":{"small":"ws-pin-p"}},"bundles":{` + legacy + `,` + pin + `}}`,
				`{"nodes":{"mine":{"small":"ws-pin-p"}},"bundles":{` + pin + `}}`,
				`{"nodes":{"mine":{"*":"codex.*"}}}`,
			} {
				f.accept(wsconfig.ScopeProject, payload, payload)
			}
		})
	}
}

// The Project file is untouched between preview and apply, so its revision
// stays valid and only the recheck under the locks can notice Global's change.
func TestProjectTierPinTransferApplyRechecksGlobal(t *testing.T) {
	inherited := `{` + pinTestPointers + `,"bundles":{` + pinTestShared + `,` + pinTestGlobal + `}}`
	const local = `{"nodes":{"mine":{"*":"ws-pin-p"}},"bundles":{"ws-pin-p":{"harness":"claude","model":"p"}}}`
	readable := func(routing string) string {
		return `{"structured_overrides":{"agent.tier_routing":` + routing + `}}`
	}
	before := readable(`{"bundles":{` + pinTestShared + `,` + pinTestGlobal + `}}`)
	for name, tc := range map[string]struct{ payload, after, want string }{
		"inherited bundle edited":   {inherited, readable(`{"bundles":{"shared":{"harness":"codex","model":"edited"},` + pinTestGlobal + `}}`), ""},
		"inherited bundle deleted":  {inherited, readable(`{"bundles":{` + pinTestGlobal + `}}`), ""},
		"pin name taken":            {local, readable(`{"bundles":{"ws-pin-p":{"harness":"codex","model":"other"}}}`), ""},
		"Global broken":             {local, `{"structured_overrides":`, ""},
		"Global emptied":            {local, ``, ""},
		"identical pin now shared":  {local, readable(`{"bundles":{"ws-pin-p":{"harness":"claude","model":"p"}}}`), `{"nodes":{"mine":{"*":"ws-pin-p"}}}`},
		"inherited pin now missing": {inherited, readable(`{"bundles":{` + pinTestShared + `}}`), `{` + pinTestPointers + `,"bundles":{` + pinTestGlobal + `}}`},
	} {
		t.Run(name, func(t *testing.T) {
			f := newPinTransferFixture(t)
			f.writeFile(wsconfig.ScopeGlobal, before)
			f.seed(wsconfig.ScopeProject, `{}`)
			r := transferRecord(wsconfig.ScopeGlobal, wsconfig.ItemAgentTierRouting, tc.payload, nil)
			preview := f.preview(r)
			if !preview.Rows[0].Applicable {
				t.Fatalf("preview = %+v", preview.Rows[0])
			}
			f.writeFile(wsconfig.ScopeGlobal, tc.after)
			if tc.want == "" {
				f.refuseApply(preview.Revision, "", r)
				return
			}
			if err := f.apply(preview.Revision, r); err != nil {
				t.Fatal(err)
			}
			if got := f.stored(); !jsonEqual(got, json.RawMessage(tc.want)) {
				t.Fatalf("stored %s, want the value prepared at apply %s", got, tc.want)
			}
		})
	}
}

// Global and Project exports of one graph differ in raw form. Selecting both is
// a conflict only when the prepared values the preview shows differ.
func TestProjectTierPinTransferBothSourceScopes(t *testing.T) {
	record := func(source wsconfig.Scope, payload string) TransferRecord {
		return transferRecord(source, wsconfig.ItemAgentTierRouting, payload, nil)
	}
	global := record(wsconfig.ScopeGlobal, `{`+pinTestPointers+`,"bundles":{`+pinTestShared+`,`+pinTestGlobal+`}}`)
	project := record(wsconfig.ScopeProject, `{`+pinTestPointers+`,"bundles":{}}`)
	setup := func(t *testing.T) pinTransferFixture {
		f := newPinTransferFixture(t)
		f.seed(wsconfig.ScopeGlobal, `{"bundles":{`+pinTestShared+`,`+pinTestGlobal+`}}`)
		f.seed(wsconfig.ScopeProject, `{}`)
		return f
	}

	t.Run("equal once prepared", func(t *testing.T) {
		for _, records := range [][]TransferRecord{{global, project}, {project, global}} {
			f := setup(t)
			preview := f.preview(records...)
			a, b := preview.Rows[0], preview.Rows[1]
			if !a.Applicable || !b.Applicable || !jsonEqual(a.Value, b.Value) {
				t.Fatalf("rows differ: %s %s / %s %s", a.Status, a.Value, b.Status, b.Value)
			}
			if err := f.apply(preview.Revision, records...); err != nil {
				t.Fatal(err)
			}
			if got := f.stored(); !jsonEqual(got, json.RawMessage(`{`+pinTestPointers+`}`)) {
				t.Fatalf("stored %s", got)
			}
		}
	})
	t.Run("different pointers", func(t *testing.T) {
		f := setup(t)
		other := record(wsconfig.ScopeProject, `{"nodes":{"mine":{"*":"shared:large"}}}`)
		preview := f.preview(global, other)
		a, b := preview.Rows[0], preview.Rows[1]
		if !a.Applicable || !b.Applicable || jsonEqual(a.Value, b.Value) {
			t.Fatalf("rows = %s %s / %s %s", a.Status, a.Value, b.Status, b.Value)
		}
		f.refuseApply(preview.Revision, "conflicting_sources", global, other)
	})
	t.Run("different local pins", func(t *testing.T) {
		f := setup(t)
		a := record(wsconfig.ScopeGlobal, `{"bundles":{"ws-pin-p":{"harness":"claude","model":"one"}}}`)
		b := record(wsconfig.ScopeProject, `{"bundles":{"ws-pin-p":{"harness":"claude","model":"two"}}}`)
		f.refuseApply(f.preview(a, b).Revision, "conflicting_sources", a, b)
	})
	t.Run("diverged after preview", func(t *testing.T) {
		f := setup(t)
		a := record(wsconfig.ScopeGlobal, `{"nodes":{"mine":{"*":"codex.*"}},"bundles":{`+pinTestGlobal+`}}`)
		b := record(wsconfig.ScopeProject, `{"nodes":{"mine":{"*":"codex.*"}}}`)
		preview := f.preview(a, b)
		if !jsonEqual(preview.Rows[0].Value, preview.Rows[1].Value) {
			t.Fatalf("rows = %+v", preview.Rows)
		}
		f.seed(wsconfig.ScopeGlobal, `{}`)
		f.refuseApply(preview.Revision, "conflicting_sources", a, b)
	})
	t.Run("Global destination compares raw sources", func(t *testing.T) {
		f := setup(t)
		bundle := TransferBundle{Records: []TransferRecord{global, project}}
		preview, err := f.c.PreviewTransfer(f.opts, wsconfig.ScopeGlobal, bundle)
		if err != nil {
			t.Fatal(err)
		}
		before := f.bytes(wsconfig.ScopeGlobal)
		if _, err := f.c.ApplyTransfer(f.opts, wsconfig.ScopeGlobal, bundle, []string{global.ID, project.ID}, preview.Revision); err == nil || err.Error() != "conflicting_sources" {
			t.Fatalf("Global import of differing sources = %v", err)
		}
		if !bytes.Equal(before, f.bytes(wsconfig.ScopeGlobal)) {
			t.Fatal("a refused Global import wrote config")
		}
	})
}

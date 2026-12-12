package wsconfigservice

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func companionTransferCatalog(t *testing.T) *Catalog {
	t.Helper()
	c := transferCatalog(t)
	for _, r := range []Rule{
		{Key: wsconfig.ItemCompanionWorkTier, GlobalOnly: true},
		{Key: wsconfig.ItemCompanionWorkBinding, GlobalOnly: true, Structured: true, ReadOnly: true},
	} {
		c.rules[r.Key] = r
		c.keys = append(c.keys, r.Key)
	}
	c.ValidateCompanionChoice = func(choice wsconfig.CompanionModelChoice) error {
		if choice.Model == "denied" || choice.Effort != "" && choice.Effort != "high" {
			return errors.New("unsupported Companion choice")
		}
		return nil
	}
	return c
}

func companionTransferOptions(t *testing.T) wsconfig.Options {
	t.Helper()
	return wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir(), ProjectRoot: t.TempDir()}
}

func readCompanionTransfer(t *testing.T, opts wsconfig.Options) (wsconfig.Config, string) {
	t.Helper()
	cfg, rev, err := wsconfig.ReadStoredConfig(opts, wsconfig.ScopeGlobal)
	if err != nil {
		t.Fatal(err)
	}
	return cfg, rev
}

func TestCompanionTransferProjection(t *testing.T) {
	for _, model := range []string{"raw/model", ""} {
		t.Run(map[bool]string{false: "concrete", true: "harness-default"}[model == ""], func(t *testing.T) {
			c := companionTransferCatalog(t)
			opts := companionTransferOptions(t)
			choice := wsconfig.CompanionModelChoice{Harness: "werk", Provider: "local/absent", Model: model, Effort: "high"}
			cfg := wsconfig.Config{}
			if err := wsconfig.SetCompanionWorkChoice(&cfg, choice); err != nil {
				t.Fatal(err)
			}
			marker := cfg.Overrides[wsconfig.ItemCompanionWorkTier]
			c.ValidateCompanionChoice = func(wsconfig.CompanionModelChoice) error { t.Fatal("export invoked runtime admission"); return nil }
			saveTransferConfig(t, opts, wsconfig.ScopeGlobal, cfg)
			bundle, err := c.StoredTransfer(opts)
			if err != nil {
				t.Fatal(err)
			}
			if len(bundle.Records) != 1 || bundle.Records[0].Key != wsconfig.ItemCompanionWorkBinding {
				t.Fatalf("records=%+v", bundle.Records)
			}
			expected, _ := json.Marshal(choice)
			if !jsonEqual(bundle.Records[0].Value, expected) {
				t.Fatalf("projection=%s", bundle.Records[0].Value)
			}
			rows := c.TransferSourceRows(bundle)
			if len(rows.Rows) != 1 || !rows.Rows[0].Applicable {
				t.Fatalf("source rows=%+v", rows)
			}
			data, err := c.ExportTransfer(opts, []string{bundle.Records[0].ID})
			if err != nil || bytes.Contains(data, []byte("pair_id")) || bytes.Contains(data, []byte(marker)) {
				t.Fatalf("export leaked pair: %s %v", data, err)
			}
			entry := c.Entry(wsconfig.ItemCompanionWorkBinding, nil, wsconfig.ScopeGlobal, Layers{Files: map[wsconfig.Scope]wsconfig.Config{wsconfig.ScopeGlobal: cfg}})
			snapshot, _ := json.Marshal(entry)
			if entry.Editable || bytes.Contains(snapshot, []byte("pair_id")) || bytes.Contains(snapshot, []byte(marker)) {
				t.Fatalf("snapshot=%s", snapshot)
			}
		})
	}
}

func TestCompanionTransferSuppressesInactivePairs(t *testing.T) {
	for _, mode := range []string{"bare", "mismatch", "absent", "invalid", "preset"} {
		t.Run(mode, func(t *testing.T) {
			c := companionTransferCatalog(t)
			opts := companionTransferOptions(t)
			cfg := wsconfig.Config{}
			if err := wsconfig.SetCompanionWorkChoice(&cfg, wsconfig.CompanionModelChoice{Harness: "codex", Model: "m"}); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "bare":
				cfg.Overrides[wsconfig.ItemCompanionWorkTier] = "companion.d"
			case "mismatch":
				cfg.Overrides[wsconfig.ItemCompanionWorkTier] = "companion.d-00000000000000"
			case "absent":
				delete(cfg.StructuredOverrides, wsconfig.ItemCompanionWorkBinding)
			case "invalid":
				cfg.StructuredOverrides[wsconfig.ItemCompanionWorkBinding] = json.RawMessage(`{"pair_id":"secret"}`)
			case "preset":
				cfg.Overrides[wsconfig.ItemCompanionWorkTier] = "codex.small"
			}
			saveTransferConfig(t, opts, wsconfig.ScopeGlobal, cfg)
			bundle, err := c.StoredTransfer(opts)
			if err != nil {
				t.Fatal(err)
			}
			want := 0
			if mode == "preset" {
				want = 1
			}
			if len(bundle.Records) != want || want == 1 && bundle.Records[0].Key != wsconfig.ItemCompanionWorkTier {
				t.Fatalf("records=%+v", bundle.Records)
			}
		})
	}
}

func TestCompanionTransferPartialMerge(t *testing.T) {
	for _, model := range []string{"raw/model", ""} {
		t.Run(map[bool]string{false: "concrete", true: "harness-default"}[model == ""], func(t *testing.T) {
			for _, checked := range []bool{false, true} {
				t.Run(map[bool]string{false: "unchecked", true: "checked"}[checked], func(t *testing.T) {
					c := companionTransferCatalog(t)
					opts := companionTransferOptions(t)
					prior := wsconfig.Config{Overrides: map[string]string{"workflow.lang": "en"}, StructuredOverrides: map[string]json.RawMessage{wsconfig.ItemAgentTierRouting: json.RawMessage(`{"bundles":{"keep":{"harness":"codex","model":"keep"}}}`)}}
					if err := wsconfig.SetCompanionWorkChoice(&prior, wsconfig.CompanionModelChoice{Harness: "claude", Model: "old"}); err != nil {
						t.Fatal(err)
					}
					saveTransferConfig(t, opts, wsconfig.ScopeGlobal, prior)
					incoming := wsconfig.CompanionModelChoice{Harness: "werk", Provider: "local/lab", Model: model, Effort: "high"}
					choiceJSON, _ := json.Marshal(incoming)
					direct := transferRecord(wsconfig.ScopeGlobal, wsconfig.ItemCompanionWorkBinding, string(choiceJSON), nil)
					lang := transferRecord(wsconfig.ScopeGlobal, "workflow.lang", `"ko"`, nil)
					bundle := TransferBundle{Records: []TransferRecord{direct, lang}}
					preview, err := c.PreviewTransfer(opts, wsconfig.ScopeGlobal, bundle)
					if err != nil {
						t.Fatal(err)
					}
					if !preview.Rows[0].Applicable || bytes.Contains(preview.Rows[0].Current, []byte("pair_id")) || bytes.Contains(preview.Rows[0].Current, []byte("companion.d-")) {
						t.Fatalf("preview=%+v", preview)
					}
					selection := []string{lang.ID}
					if checked {
						selection = append(selection, direct.ID)
					}
					if _, err := c.ApplyTransfer(opts, wsconfig.ScopeGlobal, bundle, selection, preview.Revision); err != nil {
						t.Fatal(err)
					}
					cfg, _ := readCompanionTransfer(t, opts)
					choice, active := wsconfig.ActiveCompanionWorkChoice(cfg)
					wantChoice := wsconfig.CompanionModelChoice{Harness: "claude", Model: "old"}
					if checked {
						wantChoice = incoming
					}
					if !active || choice != wantChoice || cfg.Overrides["workflow.lang"] != "ko" || !jsonEqual(cfg.StructuredOverrides[wsconfig.ItemAgentTierRouting], prior.StructuredOverrides[wsconfig.ItemAgentTierRouting]) {
						t.Fatalf("merged=%+v choice=%+v", cfg, choice)
					}
					if checked && cfg.Overrides[wsconfig.ItemCompanionWorkTier] == prior.Overrides[wsconfig.ItemCompanionWorkTier] {
						t.Fatal("import reused pair identifier")
					}
					if _, err := c.ApplyTransfer(opts, wsconfig.ScopeGlobal, bundle, selection, preview.Revision); !errors.Is(err, wsconfig.ErrConfigStale) {
						t.Fatalf("stale apply=%v", err)
					}
				})
			}
		})
	}
}

func TestCompanionTransferRejectsInvalidInput(t *testing.T) {
	for _, raw := range []string{
		`{"harness":"codex","model":"m","pair_id":"private-id"}`,
		`{"Harness":"codex","model":"m"}`,
		`{"harness":"codex","model":"m","effort":null}`,
		`{"harness":"codex","model":"m","model":"other"}`,
		`{"harness":"werk","provider":"https://provider.invalid","model":"m"}`,
		`{"harness":"codex","model":"m","effort":"unsupported"}`,
		`{"harness":"codex","model":"denied"}`,
		`{"harness":"codex"}`,
		`{"harness":"codex","model":null}`,
		`{"harness":"codex","model":0}`,
		`{"harness":"codex","model":false}`,
		`{"harness":"codex","model":[]}`,
		`{"harness":"codex","model":{}}`,
		`{"harness":"codex","model":"","model":"m"}`,
		`{"harness":"codex","model":"m","model":""}`,
		`{"harness":"codex","model":"https://model.invalid"}`,
	} {
		t.Run(raw, func(t *testing.T) {
			c := companionTransferCatalog(t)
			opts := companionTransferOptions(t)
			r := transferRecord(wsconfig.ScopeGlobal, wsconfig.ItemCompanionWorkBinding, raw, nil)
			bundle := TransferBundle{Records: []TransferRecord{r}}
			preview, err := c.PreviewTransfer(opts, wsconfig.ScopeGlobal, bundle)
			if err != nil {
				t.Fatal(err)
			}
			if preview.Rows[0].Applicable || len(preview.Rows[0].Value) != 0 || len(preview.Rows[0].Current) != 0 {
				t.Fatalf("unsafe preview=%+v", preview)
			}
			if _, err := c.ApplyTransfer(opts, wsconfig.ScopeGlobal, bundle, []string{r.ID}, preview.Revision); err == nil {
				t.Fatal("invalid input applied")
			}
			cfg, _ := readCompanionTransfer(t, opts)
			if len(cfg.StructuredOverrides) != 0 || len(cfg.Overrides) != 0 {
				t.Fatalf("refusal changed config=%+v", cfg)
			}
		})
	}
}

func TestCompanionTransferScopeAndAdmissionRecheck(t *testing.T) {
	c := companionTransferCatalog(t)
	opts := companionTransferOptions(t)
	r := transferRecord(wsconfig.ScopeGlobal, wsconfig.ItemCompanionWorkBinding, `{"harness":"codex","model":"m","effort":"high"}`, nil)
	bundle := TransferBundle{Records: []TransferRecord{r}}
	preview, err := c.PreviewTransfer(opts, wsconfig.ScopeProject, bundle)
	if err != nil {
		t.Fatal(err)
	}
	if preview.Rows[0].Applicable || preview.Rows[0].Status != "global_only" {
		t.Fatalf("project preview=%+v", preview)
	}
	preview, err = c.PreviewTransfer(opts, wsconfig.ScopeGlobal, bundle)
	if err != nil || !preview.Rows[0].Applicable {
		t.Fatalf("preview=%+v %v", preview, err)
	}
	c.ValidateCompanionChoice = func(wsconfig.CompanionModelChoice) error { return errors.New("admission changed") }
	if _, err := c.ApplyTransfer(opts, wsconfig.ScopeGlobal, bundle, []string{r.ID}, preview.Revision); err == nil {
		t.Fatal("apply skipped admission recheck")
	}
	c.ValidateCompanionChoice = nil
	if _, err := c.ApplyTransfer(opts, wsconfig.ScopeGlobal, bundle, []string{r.ID}, preview.Revision); err == nil {
		t.Fatal("missing validator admitted")
	}
}

func TestCompanionTransferRoutingFinalState(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		for _, direct := range []bool{false, true} {
			t.Run(map[bool]string{false: "routing-first", true: "choice-first"}[reverse]+map[bool]string{false: "/preset", true: "/direct"}[direct], func(t *testing.T) {
				c := companionTransferCatalog(t)
				opts := companionTransferOptions(t)
				saveTransferConfig(t, opts, wsconfig.ScopeGlobal, wsconfig.Config{Overrides: map[string]string{wsconfig.ItemCompanionWorkTier: "old"}, StructuredOverrides: map[string]json.RawMessage{wsconfig.ItemAgentTierRouting: json.RawMessage(`{"bundles":{"old":{"harness":"codex","model":"m"}}}`)}})
				routing := transferRecord(wsconfig.ScopeGlobal, wsconfig.ItemAgentTierRouting, `{}`, nil)
				choice := transferRecord(wsconfig.ScopeGlobal, wsconfig.ItemCompanionWorkTier, `"auto"`, nil)
				if direct {
					choice = transferRecord(wsconfig.ScopeGlobal, wsconfig.ItemCompanionWorkBinding, `{"harness":"codex","model":"m"}`, nil)
				}
				records := []TransferRecord{routing, choice}
				if reverse {
					records[0], records[1] = records[1], records[0]
				}
				bundle := TransferBundle{Records: records}
				_, rev := readCompanionTransfer(t, opts)
				if _, err := c.ApplyTransfer(opts, wsconfig.ScopeGlobal, bundle, []string{records[0].ID, records[1].ID}, rev); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

func TestCompanionTransferAmbiguityAndRawMarker(t *testing.T) {
	c := companionTransferCatalog(t)
	opts := companionTransferOptions(t)
	direct := transferRecord(wsconfig.ScopeGlobal, wsconfig.ItemCompanionWorkBinding, `{"harness":"codex","model":"m"}`, nil)
	preset := transferRecord(wsconfig.ScopeGlobal, wsconfig.ItemCompanionWorkTier, `"auto"`, nil)
	for _, records := range [][]TransferRecord{{direct, preset}, {preset, direct}} {
		_, rev := readCompanionTransfer(t, opts)
		if _, err := c.ApplyTransfer(opts, wsconfig.ScopeGlobal, TransferBundle{Records: records}, []string{records[0].ID, records[1].ID}, rev); err == nil {
			t.Fatal("ambiguous choice admitted")
		}
	}
	marker := transferRecord(wsconfig.ScopeGlobal, wsconfig.ItemCompanionWorkTier, `"companion.d-private-id"`, nil)
	preview, err := c.PreviewTransfer(opts, wsconfig.ScopeGlobal, TransferBundle{Records: []TransferRecord{marker}})
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(preview)
	if preview.Rows[0].Applicable || bytes.Contains(data, []byte("private-id")) {
		t.Fatalf("marker exposed=%s", data)
	}
}

func TestCompanionRoutingAfterWriteClonesSelector(t *testing.T) {
	c := companionTransferCatalog(t)
	cfg := wsconfig.Config{Overrides: map[string]string{wsconfig.ItemCompanionWorkTier: "old"}, StructuredOverrides: map[string]json.RawMessage{wsconfig.ItemAgentTierRouting: json.RawMessage(`{"bundles":{"old":{"harness":"codex","model":"m"}}}`)}}
	m, err := c.Validate(wsconfig.ScopeGlobal, Operation{Key: wsconfig.ItemAgentTierRouting, Action: "set", Value: map[string]any{"bundles": map[string]any{"new": map[string]any{"harness": "codex", "model": "m"}}}})
	if err != nil {
		t.Fatal(err)
	}
	m.TierBundleRename = &wsconfig.TierBundleRename{From: "old", To: "new"}
	layers := m.AfterWrite(wsconfig.ScopeGlobal, Layers{Files: map[wsconfig.Scope]wsconfig.Config{wsconfig.ScopeGlobal: cfg}})
	if layers.Files[wsconfig.ScopeGlobal].Overrides[wsconfig.ItemCompanionWorkTier] != "new" || cfg.Overrides[wsconfig.ItemCompanionWorkTier] != "old" {
		t.Fatalf("source mutated or rename missing: %+v %+v", cfg, layers)
	}
}

// Admission can change without a config revision. Revalidate inside apply and
// leave the previously active pair, routing and unchecked settings untouched.
func TestCompanionTransferAdmissionChangesPreservePair(t *testing.T) {
	for _, model := range []string{"raw/model", ""} {
		for _, change := range []string{"effort", "provider"} {
			t.Run(map[bool]string{false: "concrete", true: "harness-default"}[model == ""]+"/"+change, func(t *testing.T) {
				c := companionTransferCatalog(t)
				opts := companionTransferOptions(t)
				prior := wsconfig.Config{Overrides: map[string]string{"workflow.lang": "en"}, StructuredOverrides: map[string]json.RawMessage{wsconfig.ItemAgentTierRouting: json.RawMessage(`{"bundles":{"keep":{"harness":"codex","model":"keep"}}}`)}}
				if err := wsconfig.SetCompanionWorkChoice(&prior, wsconfig.CompanionModelChoice{Harness: "codex", Model: "previous", Effort: "high"}); err != nil {
					t.Fatal(err)
				}
				saveTransferConfig(t, opts, wsconfig.ScopeGlobal, prior)
				before, revision := readCompanionTransfer(t, opts)
				choice := wsconfig.CompanionModelChoice{Harness: "werk", Provider: "local/lab", Model: model, Effort: "high"}
				raw, _ := json.Marshal(choice)
				record := transferRecord(wsconfig.ScopeGlobal, wsconfig.ItemCompanionWorkBinding, string(raw), nil)
				bundle := TransferBundle{Records: []TransferRecord{record}}
				allowedEffort, allowedProvider := "high", "local/lab"
				c.ValidateCompanionChoice = func(got wsconfig.CompanionModelChoice) error {
					if got != choice {
						t.Fatalf("admission changed raw choice: %+v", got)
					}
					if got.Effort != allowedEffort {
						return errors.New("unsupported effort")
					}
					if got.Provider != allowedProvider {
						return errors.New("provider permission denied")
					}
					return nil
				}
				preview, err := c.PreviewTransfer(opts, wsconfig.ScopeGlobal, bundle)
				if err != nil || !preview.Rows[0].Applicable {
					t.Fatalf("preview=%+v %v", preview, err)
				}
				if change == "effort" {
					allowedEffort = "low"
				} else {
					allowedProvider = "local/other"
				}
				if _, err := c.ApplyTransfer(opts, wsconfig.ScopeGlobal, bundle, []string{record.ID}, preview.Revision); !errors.Is(err, ErrInvalid) {
					t.Fatalf("changed admission=%v", err)
				}
				after, currentRevision := readCompanionTransfer(t, opts)
				beforeJSON, _ := json.Marshal(before)
				afterJSON, _ := json.Marshal(after)
				if revision != currentRevision || !jsonEqual(beforeJSON, afterJSON) {
					t.Fatalf("refusal changed destination: before=%s after=%s", beforeJSON, afterJSON)
				}
				rejected, err := c.PreviewTransfer(opts, wsconfig.ScopeGlobal, bundle)
				if err != nil || rejected.Rows[0].Applicable || rejected.Rows[0].Status != "companion_unavailable" || len(rejected.Rows[0].Value) != 0 || len(rejected.Rows[0].Current) != 0 {
					t.Fatalf("changed preview=%+v %v", rejected, err)
				}
			})
		}
	}
}

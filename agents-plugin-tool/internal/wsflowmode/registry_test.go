package wsflowmode

import (
	"reflect"
	"testing"
)

func wantWSFlowSpec() ModeSpec {
	return ModeSpec{
		ID:           ModeWSFlow,
		DisplayOrder: 1,
		TitleKey:     "js.workflow.mode.wsflow.title",
		SummaryKey:   "js.workflow.mode.wsflow.summary",
		BadgeKey:     "js.workflow.mode.wsflow.badge",

		RequiresGit:  true,
		FallbackMode: ModeVanilla,

		ManualVariant:            "wsflow",
		IncludeSWBanners:         true,
		IncludeManualsSection:    true,
		IncludeNotesSection:      true,
		HideSWWorkflowTools:      false,
		DefaultUntaggedPlaybooks: true,

		HiddenTutorialChapters: []string{},
		NonSWOnboardingCopy:    false,

		BuiltIn:        true,
		CompatTierNote: "T0",
	}
}

func wantVanillaSpec() ModeSpec {
	return ModeSpec{
		ID:           ModeVanilla,
		DisplayOrder: 2,
		TitleKey:     "js.workflow.mode.vanilla.title",
		SummaryKey:   "js.workflow.mode.vanilla.summary",
		BadgeKey:     "js.workflow.mode.vanilla.badge",

		RequiresGit:  false,
		FallbackMode: "",

		ManualVariant:            "vanilla",
		IncludeSWBanners:         false,
		IncludeManualsSection:    true,
		IncludeNotesSection:      true,
		HideSWWorkflowTools:      true,
		DefaultUntaggedPlaybooks: false,

		HiddenTutorialChapters: []string{"worktree", "review-gates"},
		NonSWOnboardingCopy:    true,

		BuiltIn:        true,
		CompatTierNote: "T0",
	}
}

func TestRegistrySpecsCoverAllPolicySlots(t *testing.T) {
	for _, tc := range []struct {
		name string
		id   ModeID
		want ModeSpec
	}{
		{name: "wsflow", id: ModeWSFlow, want: wantWSFlowSpec()},
		{name: "vanilla", id: ModeVanilla, want: wantVanillaSpec()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := Get(tc.id)
			if !ok {
				t.Fatalf("Get(%q) not found", tc.id)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("Get(%q) =\n%+v\nwant\n%+v", tc.id, got, tc.want)
			}
			if got.HiddenTutorialChapters == nil {
				t.Fatalf("Get(%q).HiddenTutorialChapters is nil, want non-nil", tc.id)
			}
		})
	}
}

func TestRegistryVanillaHidesExactlyTwoOfSevenChapters(t *testing.T) {
	spec, ok := Get(ModeVanilla)
	if !ok {
		t.Fatal("vanilla spec not found")
	}
	want := []string{"worktree", "review-gates"}
	if !reflect.DeepEqual(spec.HiddenTutorialChapters, want) {
		t.Fatalf("vanilla HiddenTutorialChapters = %v, want %v", spec.HiddenTutorialChapters, want)
	}
}

func TestRegistryListOrderAndDefaults(t *testing.T) {
	if got := DefaultID(); got != ModeWSFlow {
		t.Fatalf("DefaultID() = %q, want %q", got, ModeWSFlow)
	}
	list := List()
	want := []ModeSpec{wantWSFlowSpec(), wantVanillaSpec()}
	if !reflect.DeepEqual(list, want) {
		t.Fatalf("List() =\n%+v\nwant\n%+v", list, want)
	}
	for i := 1; i < len(list); i++ {
		if list[i].DisplayOrder <= list[i-1].DisplayOrder {
			t.Fatalf("List() DisplayOrder not ascending at %d: %+v", i, list)
		}
	}
}

func TestRegistryValidity(t *testing.T) {
	for _, tc := range []struct {
		id   ModeID
		want bool
	}{
		{id: ModeWSFlow, want: true},
		{id: ModeVanilla, want: true},
		{id: "", want: false},
		{id: "bogus", want: false},
		{id: "Vanilla", want: false},
		{id: "WSFlow", want: false},
	} {
		if got := IsValid(tc.id); got != tc.want {
			t.Errorf("IsValid(%q) = %v, want %v", tc.id, got, tc.want)
		}
	}

	got, ok := Get("bogus")
	if ok {
		t.Fatalf("Get(bogus) ok = true, want false with zero spec, got %+v", got)
	}
	if !reflect.DeepEqual(got, ModeSpec{}) {
		t.Fatalf("Get(bogus) = %+v, want zero ModeSpec", got)
	}
}

func TestRegistryReturnsDefensiveCopies(t *testing.T) {
	vanilla, ok := Get(ModeVanilla)
	if !ok {
		t.Fatal("vanilla spec not found")
	}
	vanilla.HiddenTutorialChapters[0] = "mutated"
	vanilla.TitleKey = "mutated"

	again, _ := Get(ModeVanilla)
	if !reflect.DeepEqual(again, wantVanillaSpec()) {
		t.Fatalf("Get after mutating a copy =\n%+v\nwant\n%+v", again, wantVanillaSpec())
	}

	list := List()
	list[0].HiddenTutorialChapters = append(list[0].HiddenTutorialChapters, "mutated")
	list[1].HiddenTutorialChapters[1] = "mutated"
	list[0], list[1] = list[1], list[0]

	fresh := List()
	want := []ModeSpec{wantWSFlowSpec(), wantVanillaSpec()}
	if !reflect.DeepEqual(fresh, want) {
		t.Fatalf("List after mutating a copy =\n%+v\nwant\n%+v", fresh, want)
	}
}

func TestResolve(t *testing.T) {
	const reason = "non_git_workspace"
	for _, tc := range []struct {
		name        string
		configured  string
		sourceScope string
		isPlain     bool
		want        ResolvedMode
	}{
		{
			name: "empty defaults to builtin wsflow in git repo",
			want: ResolvedMode{
				ConfiguredID: ModeWSFlow, EffectiveID: ModeWSFlow,
				SourceScope: "builtin",
			},
		},
		{
			name:    "empty defaults to builtin and falls back in plain folder",
			isPlain: true,
			want: ResolvedMode{
				ConfiguredID: ModeWSFlow, EffectiveID: ModeVanilla,
				SourceScope: "builtin", Fallback: true, FallbackReason: reason,
			},
		},
		{
			name:        "empty forces builtin scope even when a scope is passed",
			sourceScope: "global",
			want: ResolvedMode{
				ConfiguredID: ModeWSFlow, EffectiveID: ModeWSFlow,
				SourceScope: "builtin",
			},
		},
		{
			name:       "explicit wsflow in git repo",
			configured: "wsflow", sourceScope: "session",
			want: ResolvedMode{
				ConfiguredID: ModeWSFlow, EffectiveID: ModeWSFlow,
				SourceScope: "session",
			},
		},
		{
			name:       "explicit wsflow falls back in plain folder",
			configured: "wsflow", sourceScope: "project", isPlain: true,
			want: ResolvedMode{
				ConfiguredID: ModeWSFlow, EffectiveID: ModeVanilla,
				SourceScope: "project", Fallback: true, FallbackReason: reason,
			},
		},
		{
			name:       "explicit vanilla in git repo does not fall back",
			configured: "vanilla", sourceScope: "repo",
			want: ResolvedMode{
				ConfiguredID: ModeVanilla, EffectiveID: ModeVanilla,
				SourceScope: "repo",
			},
		},
		{
			name:       "explicit vanilla in plain folder does not fall back",
			configured: "vanilla", sourceScope: "global", isPlain: true,
			want: ResolvedMode{
				ConfiguredID: ModeVanilla, EffectiveID: ModeVanilla,
				SourceScope: "global",
			},
		},
		{
			name:       "unknown keeps configured id and uses wsflow in git repo",
			configured: "bogus", sourceScope: "project",
			want: ResolvedMode{
				ConfiguredID: "bogus", EffectiveID: ModeWSFlow,
				SourceScope: "project",
			},
		},
		{
			name:       "unknown keeps configured id and uses wsflow fallback in plain folder",
			configured: "bogus", sourceScope: "project", isPlain: true,
			want: ResolvedMode{
				ConfiguredID: "bogus", EffectiveID: ModeVanilla,
				SourceScope: "project", Fallback: true, FallbackReason: reason,
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := Resolve(tc.configured, tc.sourceScope, tc.isPlain)
			if got != tc.want {
				t.Fatalf("Resolve(%q, %q, %v) = %+v, want %+v",
					tc.configured, tc.sourceScope, tc.isPlain, got, tc.want)
			}
		})
	}
}

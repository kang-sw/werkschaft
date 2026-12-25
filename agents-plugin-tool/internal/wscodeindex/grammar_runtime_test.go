package wscodeindex

import (
	"context"
	"crypto/sha256"
	"reflect"
	"slices"
	"testing"

	"github.com/odvcencio/gotreesitter"
	grammarruntime "github.com/odvcencio/gotreesitter/grammars/wsruntime"
)

// language is the test shorthand for lease that drops the handout lease at
// once. A remembered SQL language stays loadable through its LRU entry's own
// lease; tests that exercise SQL residency windows call lease directly.
func (l *grammarLoader) language(ctx context.Context, opts Options, name string) (*gotreesitter.Language, string, error) {
	lang, release, status, err := l.lease(ctx, opts, name)
	release()
	return lang, status, err
}

// runtimeLoads decodes one pinned blob three ways: through the code index
// loader (repairs and profile), the pre-fix grammarruntime.LoadLanguage
// (profile, no repairs) and DecodeAndCertifyLanguageBlob (repairs, no
// profile), the runtime's own reference for the post-decode repairs.
type runtimeLoads struct {
	data           []byte
	post, pre, ref *gotreesitter.Language
}

func loadRuntimeVariants(t *testing.T, moduleDir, name string) runtimeLoads {
	t.Helper()
	data := pinnedGrammarBlob(t, moduleDir, name)
	post, release, err := loadGrammarLanguage(name, data)
	if err != nil {
		t.Fatalf("load %s: %v", name, err)
	}
	t.Cleanup(release)
	pre, err := grammarruntime.LoadLanguage(name, data)
	if err != nil {
		t.Fatalf("pre-fix load %s: %v", name, err)
	}
	ref, err := grammarruntime.DecodeAndCertifyLanguageBlob(name, data)
	if err != nil {
		t.Fatalf("reference decode %s: %v", name, err)
	}
	return runtimeLoads{data: data, post: post, pre: pre, ref: ref}
}

func symbolNameCount(lang *gotreesitter.Language, name string) int {
	n := 0
	for _, s := range lang.SymbolNames {
		if s == name {
			n++
		}
	}
	return n
}

// TestGrammarRuntimePostDecodeRepairs pins the tables each post-decode repair
// writes for the eight affected Core98 grammars, against the pre-fix path.
func TestGrammarRuntimePostDecodeRepairs(t *testing.T) {
	moduleDir, _ := pinnedGrammarModule(t)
	t.Run("rust", func(t *testing.T) {
		l := loadRuntimeVariants(t, moduleDir, "rust")
		// END_OF_NON_TERMINAL_EXTRA sentinels the blob stores as zero.
		const lo, hi = 3818, 3825
		if len(l.post.LexModes) < hi || len(l.pre.LexModes) < hi {
			t.Fatalf("rust has %d/%d lex modes, want at least %d", len(l.post.LexModes), len(l.pre.LexModes), hi)
		}
		if got, want := l.post.LexModes[lo:hi], l.ref.LexModes[lo:hi]; !slices.Equal(got, want) {
			t.Errorf("LexModes[%d..%d] = %+v, want %+v", lo, hi-1, got, want)
		}
		if l.post.LexModes[3820] == (gotreesitter.LexMode{}) {
			t.Error("LexModes[3820] holds no no-lookahead sentinel")
		}
		for i, m := range l.pre.LexModes[lo:hi] {
			if m != (gotreesitter.LexMode{}) {
				t.Errorf("pre-fix LexModes[%d] = %+v, want the zero value", lo+i, m)
			}
		}
		if len(l.post.ReduceChainHints) != 1 || len(l.pre.ReduceChainHints) != 0 {
			t.Errorf("ReduceChainHints len = %d, pre-fix %d; want 1 and 0", len(l.post.ReduceChainHints), len(l.pre.ReduceChainHints))
		}
	})
	t.Run("python_reduce_chain", func(t *testing.T) {
		l := loadRuntimeVariants(t, moduleDir, "python")
		if len(l.post.ReduceChainHints) != 1 || len(l.pre.ReduceChainHints) != 0 {
			t.Errorf("ReduceChainHints len = %d, pre-fix %d; want 1 and 0", len(l.post.ReduceChainHints), len(l.pre.ReduceChainHints))
		}
	})
	for _, name := range []string{"python", "javascript", "php"} {
		t.Run(name+"_reserved_words", func(t *testing.T) {
			l := loadRuntimeVariants(t, moduleDir, name)
			if len(l.post.ReservedWords) == 0 || l.post.MaxReservedWordSetSize == 0 {
				t.Errorf("reserved words not attached (ReservedWords=%d, MaxReservedWordSetSize=%d)", len(l.post.ReservedWords), l.post.MaxReservedWordSetSize)
			}
			if len(l.pre.ReservedWords) != 0 || l.pre.MaxReservedWordSetSize != 0 {
				t.Errorf("pre-fix reserved words attached (ReservedWords=%d)", len(l.pre.ReservedWords))
			}
			if !slices.Equal(l.post.ReservedWords, l.ref.ReservedWords) || l.post.MaxReservedWordSetSize != l.ref.MaxReservedWordSetSize {
				t.Error("reserved words differ from the runtime's reference decode")
			}
		})
	}
	for _, name := range []string{"javascript", "typescript", "tsx"} {
		t.Run(name+"_optional_chain", func(t *testing.T) {
			l := loadRuntimeVariants(t, moduleDir, name)
			if n := symbolNameCount(l.post, "?."); n != 1 {
				t.Errorf("%q symbol occurs %d times, want 1", "?.", n)
			}
			if n := symbolNameCount(l.pre, "?."); n != 0 {
				t.Errorf("pre-fix %q symbol occurs %d times, want 0", "?.", n)
			}
		})
	}
	t.Run("dart_collapsed_leaves", func(t *testing.T) {
		l := loadRuntimeVariants(t, moduleDir, "dart")
		// The repair appends "?" for nullable_type; the pinned blob already
		// names a "null" symbol, so the null_literal half adds nothing.
		for name, pre := range map[string]int{"?": 0, "null": 1} {
			if n := symbolNameCount(l.post, name); n != 1 {
				t.Errorf("symbol %q occurs %d times, want 1", name, n)
			}
			if n := symbolNameCount(l.pre, name); n != pre {
				t.Errorf("pre-fix symbol %q occurs %d times, want %d", name, n, pre)
			}
		}
	})
}

// runtimeProfileFields lists every Language field attachBuiltinLanguageRuntimeProfile
// (third_party/gotreesitter-runtime/runtime_profiles.go) writes, except the
// table fields a repair also owns (SymbolNames, SymbolMetadata, LexModes,
// ExternalLexStates), which TestGrammarRuntimeProfileParity checks entry by
// entry, and two fields compared separately: ExternalScanner (by dynamic
// type, its value is bound to its language) and SmallSourceReuseAuthority (by
// presence, it is bound to its language instance).
// legacyReductionContinuationsCertified is unexported and read through reflect.
var runtimeProfileFields = []string{
	"SmallSourceReuseShadowArtifact",
	"RecoveryMissingVersionTurnsCertified",
	"ExternalScannerFullParseRetryPolicy",
	"FullParseAcceptedErrorRetryProfile",
	"AutomaticForestMemoryAllowanceBytes",
	"AutomaticForestEnabledByDefault",
	"FullParseArenaDensityCapEnabled",
	"RecoveryStackVersionOrderEnabled",
	"FullParseGSSConvergenceEnabled",
	"NativeResultCompatibility",
	"NativeUnaryWrapperFlattening",
	"CompactConvergedReductionSplitDropsCertified",
	"CompactEOFAcceptNoActionSiblingsCertified",
	"CompactPrimaryAcceptanceDerivationCertified",
	"CompactAcceptanceStructuralElectionCertified",
	"CompactMixedGSSMergeCertified",
	"legacyReductionContinuationsCertified",
	"LegacyMergeAdmission",
	"CompactLexerSkippedPrefixTilingCertified",
	"ExactStackNodeEquivalenceCertified",
	"ConflictActionVersionOrderCertified",
	"CompactPackedGSSVersionOrderCertified",
	"CompactStrategy2ErrorRegionCertified",
	"CompactS3MixedShiftReduceClosureStates",
	"CompactRecoverEOFArtifactReceipt",
	"CompactRecoverEOFCertified",
	"CompactStackSummaryRecoveryCertified",
	"CompactMissingTokenInsertionCertified",
	"CompactS5EOFMissingInsertionCertified",
	"CompactFaithfulS5RecoveryCertified",
	"CompactOwnedEOFRecoveryCertified",
	"CompactRecoveryTrailingLineageRetirementCertified",
	"CompactRecoveryErrorModeKeywordCaptureCertified",
	"CompactRecoveryTerminalAliasRules",
	"CompactRecoveryPlainFirstCertified",
	"LineContinuationEscapeByte",
	"ConflictPolicies",
}

// profiledCore98Grammars is the number of SHA256SUMS blobs that
// builtinLanguageRuntimeProfiles certifies by name and exact SHA-256.
const profiledCore98Grammars = 37

func languageField(lang *gotreesitter.Language, name string) reflect.Value {
	return reflect.ValueOf(lang).Elem().FieldByName(name)
}

func sameField(a, b *gotreesitter.Language, name string) bool {
	va, vb := languageField(a, name), languageField(b, name)
	if !va.IsValid() {
		panic("gotreesitter.Language has no field " + name)
	}
	if !va.CanInterface() { // unexported: only the bool certification flag
		return va.Bool() == vb.Bool()
	}
	return reflect.DeepEqual(va.Interface(), vb.Interface())
}

// profileWrites reports which profile-owned state the runtime profile changed
// on pre, relative to plain, the same blob decoded and given the same
// scanner support without a profile.
func profileWrites(pre, plain *gotreesitter.Language) []string {
	var changed []string
	for _, f := range runtimeProfileFields {
		if !sameField(pre, plain, f) {
			changed = append(changed, f)
		}
	}
	if !slices.Equal(pre.SymbolNames, plain.SymbolNames) || !reflect.DeepEqual(pre.SymbolMetadata, plain.SymbolMetadata) {
		changed = append(changed, "SymbolNames")
	}
	if !slices.Equal(pre.LexModes, plain.LexModes) || !reflect.DeepEqual(pre.ExternalLexStates, plain.ExternalLexStates) {
		changed = append(changed, "LexModes")
	}
	if reflect.TypeOf(pre.ExternalScanner) != reflect.TypeOf(plain.ExternalScanner) {
		changed = append(changed, "ExternalScanner")
	}
	if (pre.SmallSourceReuseAuthority == nil) != (plain.SmallSourceReuseAuthority == nil) {
		changed = append(changed, "SmallSourceReuseAuthority")
	}
	return changed
}

// TestGrammarRuntimeProfileParity checks, for every Core98 grammar, that the
// code index loader yields the runtime profile of grammarruntime.LoadLanguage
// and the post-decode repairs of DecodeAndCertifyLanguageBlob.
//
// A grammar counts as profiled when grammarruntime.LoadLanguage differs on
// some profile-written field from the same blob decoded by
// gotreesitter.LoadLanguage plus grammarruntime.AttachLanguageSupport, which
// is LoadLanguage without the profile step. The profile table itself is
// unexported, so the count is pinned against the expected 37 to catch drift.
func TestGrammarRuntimeProfileParity(t *testing.T) {
	moduleDir, _ := pinnedGrammarModule(t)
	sums := embeddedGrammarSums(t)
	names := make([]string, 0, len(sums.blobs))
	for name := range sums.blobs {
		names = append(names, name)
	}
	slices.Sort(names)
	var profiled []string
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			l := loadRuntimeVariants(t, moduleDir, name)
			if sha256.Sum256(l.data) != sums.blobs[name] {
				t.Fatalf("%s.bin differs from SHA256SUMS", name)
			}
			plain, err := gotreesitter.LoadLanguage(l.data)
			if err != nil {
				t.Fatal(err)
			}
			grammarruntime.AttachLanguageSupport(name, plain)
			writes := profileWrites(l.pre, plain)
			if len(writes) > 0 {
				profiled = append(profiled, name)
			}
			a, b, c := l.post, l.pre, l.ref
			// Profile-written fields come from the profile.
			for _, f := range runtimeProfileFields {
				if !sameField(a, b, f) {
					t.Errorf("%s differs from grammarruntime.LoadLanguage", f)
				}
			}
			if reflect.TypeOf(a.ExternalScanner) != reflect.TypeOf(b.ExternalScanner) {
				t.Errorf("ExternalScanner is %T, grammarruntime.LoadLanguage has %T", a.ExternalScanner, b.ExternalScanner)
			}
			if (a.SmallSourceReuseAuthority == nil) != (b.SmallSourceReuseAuthority == nil) {
				t.Errorf("SmallSourceReuseAuthority presence %v, grammarruntime.LoadLanguage %v", a.SmallSourceReuseAuthority != nil, b.SmallSourceReuseAuthority != nil)
			}
			// Repair-written fields come from the repairs.
			if !reflect.DeepEqual(a.ReduceChainHints, c.ReduceChainHints) {
				t.Errorf("ReduceChainHints = %+v, reference %+v", a.ReduceChainHints, c.ReduceChainHints)
			}
			if !slices.Equal(a.ReservedWords, c.ReservedWords) || a.MaxReservedWordSetSize != c.MaxReservedWordSetSize {
				t.Error("ReservedWords differ from the reference decode")
			}
			compareSymbolTables(t, a, b, c, plain)
			compareLexModes(t, a, b, c, plain)
		})
	}
	if len(profiled) != profiledCore98Grammars {
		t.Errorf("%d Core98 grammars carry a runtime profile, want %d: %v", len(profiled), profiledCore98Grammars, profiled)
	}
}

// compareSymbolTables requires the loader's symbol names and metadata to
// equal the repaired reference, except entries the profile rewrote
// (visible terminal aliases), which must equal the profiled entry instead.
func compareSymbolTables(t *testing.T, a, b, c, plain *gotreesitter.Language) {
	t.Helper()
	if len(a.SymbolNames) != len(c.SymbolNames) || len(a.SymbolMetadata) != len(c.SymbolMetadata) {
		t.Fatalf("symbol tables have %d/%d entries, reference %d/%d", len(a.SymbolNames), len(a.SymbolMetadata), len(c.SymbolNames), len(c.SymbolMetadata))
	}
	for i := range a.SymbolNames {
		rewritten := i < len(b.SymbolNames) && i < len(plain.SymbolNames) && b.SymbolNames[i] != plain.SymbolNames[i]
		want := c.SymbolNames[i]
		if rewritten {
			want = b.SymbolNames[i]
		}
		if a.SymbolNames[i] != want {
			t.Errorf("SymbolNames[%d] = %q, want %q (profile rewrite %v)", i, a.SymbolNames[i], want, rewritten)
		}
	}
	for i := range a.SymbolMetadata {
		rewritten := i < len(b.SymbolMetadata) && i < len(plain.SymbolMetadata) && b.SymbolMetadata[i] != plain.SymbolMetadata[i]
		want := c.SymbolMetadata[i]
		if rewritten {
			want = b.SymbolMetadata[i]
		}
		if a.SymbolMetadata[i] != want {
			t.Errorf("SymbolMetadata[%d] = %+v, want %+v (profile rewrite %v)", i, a.SymbolMetadata[i], want, rewritten)
		}
	}
}

// compareLexModes requires the loader's lex modes to equal the repaired
// reference, except an ExternalLexState the profile redirected to a row of
// its own (error-mode external symbols), which must name a row equal to the
// profiled one; every reference row stays unchanged.
func compareLexModes(t *testing.T, a, b, c, plain *gotreesitter.Language) {
	t.Helper()
	if len(a.LexModes) != len(c.LexModes) {
		t.Fatalf("%d lex modes, reference %d", len(a.LexModes), len(c.LexModes))
	}
	for i := range a.LexModes {
		got, want := a.LexModes[i], c.LexModes[i]
		redirected := i < len(b.LexModes) && i < len(plain.LexModes) &&
			b.LexModes[i].ExternalLexState != plain.LexModes[i].ExternalLexState
		if redirected {
			row := func(l *gotreesitter.Language, m gotreesitter.LexMode) []bool {
				if int(m.ExternalLexState) < len(l.ExternalLexStates) {
					return l.ExternalLexStates[m.ExternalLexState]
				}
				return nil
			}
			if !slices.Equal(row(a, got), row(b, b.LexModes[i])) {
				t.Errorf("LexModes[%d] external row %v, profiled %v", i, row(a, got), row(b, b.LexModes[i]))
			}
			got.ExternalLexState = want.ExternalLexState
		}
		if got != want {
			t.Errorf("LexModes[%d] = %+v, reference %+v", i, a.LexModes[i], want)
		}
	}
	if len(a.ExternalLexStates) < len(c.ExternalLexStates) || !reflect.DeepEqual(a.ExternalLexStates[:len(c.ExternalLexStates)], c.ExternalLexStates) {
		t.Error("ExternalLexStates do not extend the reference rows")
	}
}

package wscodeindex

import (
	"regexp/syntax"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// literals.go derives the literal prefilters of a pattern: the FTS5 MATCH
// expression of definition queries and git grep's fixed strings. A prefilter
// may only over-select; RE2 decides every match.
//
// The analysis yields branches, of which every match of the pattern satisfies
// at least one. A branch is a string of required runs separated by
// literalGap: each run occurs contiguously in the match. Zero-width nodes
// contribute "" and anything unknown contributes literalGap, so string
// concatenation is exactly regexp concatenation, and a prefix RE2 factored out
// of an alternation (foo|far parses as f(?:oo|ar)) rejoins its branches.

// literalGap separates the runs of a branch. NUL is never trigramSafe, so it
// cannot occur inside a run.
const literalGap = "\x00"

const (
	// maxLiteralBranches and maxLiteralBytes bound the branches kept for any
	// subexpression, and with them the FTS expression and git's argv. Past
	// either the analysis falls back to weaker branches, never to a subset of
	// them, which would lose matches.
	maxLiteralBranches = 32
	maxLiteralBytes    = 8 << 10
	// maxLiteralClass is the largest character class expanded into one branch
	// per rune. RE2 folds single-rune alternatives (foo|fob) into a class.
	maxLiteralClass = 8
	// maxLiteralRun clips one run and maxBranchRuns limits the runs one FTS
	// branch requires; requiring less of a branch stays sound.
	maxLiteralRun = 256
	maxBranchRuns = 16
)

// literalSet is the analysis of one subexpression. common is a single branch
// every match satisfies, ignoring alternatives. alts, when not nil, are the
// more selective branches; each of them implies common, so replacing alts by
// common is always sound.
type literalSet struct {
	common string
	alts   []string
}

func (s literalSet) branches() []string {
	if s.alts == nil {
		return []string{s.common}
	}
	return s.alts
}

// requiredBranches returns re's branches: at least one, at most
// maxLiteralBranches.
func requiredBranches(re *syntax.Regexp) []string {
	return analyzeLiterals(re).branches()
}

func analyzeLiterals(re *syntax.Regexp) literalSet {
	switch re.Op {
	case syntax.OpLiteral:
		return literalSet{common: safeText(re.Rune, re.Flags&syntax.FoldCase != 0)}
	case syntax.OpEmptyMatch, syntax.OpBeginLine, syntax.OpEndLine, syntax.OpBeginText, syntax.OpEndText,
		syntax.OpWordBoundary, syntax.OpNoWordBoundary:
		return literalSet{}
	case syntax.OpCharClass:
		return classLiterals(re.Rune)
	case syntax.OpCapture:
		return analyzeLiterals(re.Sub[0])
	case syntax.OpPlus:
		return repeatedLiterals(re.Sub[0])
	case syntax.OpRepeat:
		if re.Min >= 1 {
			return repeatedLiterals(re.Sub[0])
		}
	case syntax.OpQuest:
		return alternateLiterals([]literalSet{{}, analyzeLiterals(re.Sub[0])})
	case syntax.OpConcat:
		return concatLiterals(re.Sub)
	case syntax.OpAlternate:
		subs := make([]literalSet, len(re.Sub))
		for i, sub := range re.Sub {
			subs[i] = analyzeLiterals(sub)
		}
		return alternateLiterals(subs)
	}
	return literalSet{common: literalGap}
}

// safeText returns runes with every unsafe one replaced by a gap.
func safeText(runes []rune, fold bool) string {
	var b strings.Builder
	for _, r := range runes {
		if trigramSafe(r, fold) {
			b.WriteRune(r)
		} else {
			b.WriteString(literalGap)
		}
	}
	return b.String()
}

// classLiterals expands a small class, given as rune ranges, into one branch
// per rune. The class already lists every case variant it accepts.
func classLiterals(ranges []rune) literalSet {
	var runes []rune
	for i := 0; i+1 < len(ranges); i += 2 {
		if int(ranges[i+1]-ranges[i])+1 > maxLiteralClass-len(runes) {
			return literalSet{common: literalGap}
		}
		for r := ranges[i]; r <= ranges[i+1]; r++ {
			runes = append(runes, r)
		}
	}
	subs := make([]literalSet, len(runes))
	for i, r := range runes {
		subs[i].common = safeText([]rune{r}, false)
	}
	return alternateLiterals(subs)
}

// repeatedLiterals analyzes one or more repetitions of sub: one occurrence is
// required, but its neighbors may be further repetitions.
func repeatedLiterals(sub *syntax.Regexp) literalSet {
	s := analyzeLiterals(sub)
	s.common = joinBranch(joinBranch(literalGap, s.common), literalGap)
	if s.alts != nil {
		s.alts = crossBranches(crossBranches([]string{literalGap}, s.alts), []string{literalGap})
	}
	return s
}

// alternateLiterals unions the branches of every alternative. Over budget it
// first weakens alternatives whose common branch alone is still indexable; if
// that does not fit either, nothing is required.
func alternateLiterals(subs []literalSet) literalSet {
	union := func(weaken bool) ([]string, bool) {
		var out []string
		size := 0
		for _, s := range subs {
			branches := s.branches()
			if weaken && longestRun(s.common) >= minTrigramRunes {
				branches = []string{s.common}
			}
			for _, b := range branches {
				if slices.Contains(out, b) {
					continue
				}
				if size += len(b); len(out) == maxLiteralBranches || size > maxLiteralBytes {
					return nil, false
				}
				out = append(out, b)
			}
		}
		return out, len(out) > 0
	}
	alts, ok := union(false)
	if !ok {
		alts, ok = union(true)
	}
	if !ok {
		return literalSet{common: literalGap}
	}
	return literalSet{common: literalGap, alts: alts}
}

// concatLiterals joins the branches of adjacent subexpressions. When a cross
// product is over budget only one side keeps its alternatives, whichever
// leaves the better worst branch.
func concatLiterals(subs []*syntax.Regexp) literalSet {
	var common strings.Builder
	var alts []string
	for _, sub := range subs {
		s := analyzeLiterals(sub)
		left := common.String()
		if alts != nil || s.alts != nil {
			before := alts
			if before == nil {
				before = []string{left}
			}
			next := crossBranches(before, s.branches())
			if next == nil && alts != nil && s.alts != nil {
				next = crossBranches(alts, []string{s.common})
				if restart := crossBranches([]string{left}, s.alts); worstRun(restart) > worstRun(next) {
					next = restart
				}
			}
			alts = next // nil falls back to common
		}
		if strings.HasSuffix(left, literalGap) {
			common.WriteString(strings.TrimPrefix(s.common, literalGap))
		} else {
			common.WriteString(s.common)
		}
	}
	return literalSet{common: common.String(), alts: alts}
}

// joinBranch concatenates two branches, merging a gap on both sides of the
// seam into one.
func joinBranch(a, b string) string {
	if strings.HasSuffix(a, literalGap) {
		b = strings.TrimPrefix(b, literalGap)
	}
	return a + b
}

// crossBranches joins every branch of a with every branch of b, or returns
// nil when the product may exceed the budget.
func crossBranches(a, b []string) []string {
	if len(a)*len(b) > maxLiteralBranches {
		return nil
	}
	size := 0
	for _, s := range a {
		size += len(s) * len(b)
	}
	for _, s := range b {
		size += len(s) * len(a)
	}
	if size > maxLiteralBytes {
		return nil
	}
	var out []string
	for _, l := range a {
		for _, r := range b {
			if s := joinBranch(l, r); !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
	}
	return out
}

// longestRun is the rune length of a branch's longest run.
func longestRun(branch string) int {
	n := 0
	for _, run := range strings.Split(branch, literalGap) {
		n = max(n, utf8.RuneCountInString(run))
	}
	return n
}

// worstRun is the smallest longestRun of branches, or -1 without branches.
func worstRun(branches []string) int {
	worst := -1
	for i, b := range branches {
		if n := longestRun(b); i == 0 || n < worst {
			worst = n
		}
	}
	return worst
}

// clipRun cuts a run to at most maxLiteralRun bytes on a rune boundary.
func clipRun(run string) string {
	if len(run) <= maxLiteralRun {
		return run
	}
	end := maxLiteralRun
	for !utf8.RuneStart(run[end]) {
		end--
	}
	return run[:end]
}

// trigramSafe reports whether the case-insensitive trigram index matches
// every rune RE2 accepts for r. Without folding RE2 accepts r alone, and the
// index folds identical text identically. With folding RE2 accepts r's whole
// simple-fold orbit; the index folds ASCII exactly, so only caseless runes and
// all-ASCII orbits qualify (k and s are excluded: their orbits include U+212A
// KELVIN SIGN and U+017F LATIN SMALL LETTER LONG S). NUL and U+FFFD, which RE2
// also matches against invalid UTF-8 bytes, are never safe, nor is a rune
// UTF-8 cannot encode.
func trigramSafe(r rune, fold bool) bool {
	if r == 0 || r == utf8.RuneError || !utf8.ValidRune(r) {
		return false
	}
	if !fold {
		return true
	}
	ascii := r < utf8.RuneSelf
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		if f >= utf8.RuneSelf || !ascii {
			return false
		}
	}
	return true
}

// ftsExpression builds the FTS5 MATCH string selecting every row that
// satisfies one of the branches: an OR over the branches of an AND over the
// branch's quoted trigram phrases, in the columns matchIn searches. It returns
// "" when some branch has no run the trigram index can look up, because
// leaving that branch out would drop its matches.
func ftsExpression(branches []string, matchIn string) string {
	var ors [][]string
	for _, b := range branches {
		var ands []string
		for _, run := range strings.Split(b, literalGap) {
			if len(ands) < maxBranchRuns && utf8.RuneCountInString(run) >= minTrigramRunes {
				ands = append(ands, clipRun(run))
			}
		}
		if len(ands) == 0 {
			return ""
		}
		ors = addBranch(ors, ands, true)
	}
	terms := make([]string, len(ors))
	for i, ands := range ors {
		phrases := make([]string, len(ands))
		for j, run := range ands {
			phrases[j] = `"` + strings.ReplaceAll(run, `"`, `""`) + `"`
		}
		terms[i] = strings.Join(phrases, " AND ")
		if len(ors) > 1 && len(ands) > 1 {
			terms[i] = "(" + terms[i] + ")"
		}
	}
	expr := "(" + strings.Join(terms, " OR ") + ")"
	switch matchIn {
	case matchInName:
		return "{name qname} : " + expr
	case matchInSignature:
		return "sig : " + expr
	}
	return expr
}

// gitPrefilter returns fixed strings such that every line matching a pattern
// with these branches holds at least one of them: the longest run of each
// branch, of any length. fold keeps only ASCII runs (see compileText). It
// returns nil when some branch has no run. impossible reports that every
// branch needs a newline, which no line holds; other branches needing one are
// left out.
func gitPrefilter(branches []string, fold bool) (literals []string, impossible bool) {
	impossible = true
	var ors [][]string
	for _, b := range branches {
		if strings.Contains(b, "\n") {
			continue
		}
		impossible = false
		longest := ""
		for _, run := range strings.Split(b, literalGap) {
			runs := []string{run}
			if fold {
				runs = asciiRuns(run)
			}
			for _, r := range runs {
				if len(r) > len(longest) {
					longest = r
				}
			}
		}
		if longest == "" {
			return nil, false
		}
		ors = addBranch(ors, []string{clipRun(longest)}, fold)
	}
	for _, or := range ors {
		literals = append(literals, or[0])
	}
	return literals, impossible
}

// addBranch adds a conjunction of runs to a disjunction, leaving out any
// conjunction another one makes redundant. fold compares runs under ASCII
// case folding, for a matcher that folds ASCII itself.
func addBranch(ors [][]string, ands []string, fold bool) [][]string {
	if slices.ContainsFunc(ors, func(or []string) bool { return impliesRuns(ands, or, fold) }) {
		return ors
	}
	ors = slices.DeleteFunc(ors, func(or []string) bool { return impliesRuns(or, ands, fold) })
	return append(ors, ands)
}

// impliesRuns reports whether text holding every run of a holds every run of b.
func impliesRuns(a, b []string, fold bool) bool {
	for _, want := range b {
		if !slices.ContainsFunc(a, func(have string) bool {
			if fold {
				return strings.Contains(asciiLower(have), asciiLower(want))
			}
			return strings.Contains(have, want)
		}) {
			return false
		}
	}
	return true
}

func asciiLower(s string) string {
	return strings.Map(func(r rune) rune {
		if 'A' <= r && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, s)
}

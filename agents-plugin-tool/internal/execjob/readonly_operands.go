package execjob

import (
	"regexp"
	"slices"
	"strings"
)

// readonly_operands.go finds the words of a checked read-only command that
// name files (261213-bug-exec-readonly-path-confinement). The command policy
// (readonly_policy.go) admits a program and refuses its writing options; this
// file says which of its words the program opens, stats, lists, walks or
// resolves, so confineOperands can hold them to the read-only reach, and
// refuses the options that make a program read a file named somewhere else
// (an indirect file list, a pattern or magic file, a library path) or follow
// symlinks while it walks. Nothing here touches the file system.
//
// Launch-time confinement covers the explicit words and indirect-file and
// link-following options only. A symlink nested inside an admitted tree that
// a recursive tool walks through, a race that swaps a path after the check
// (TOCTOU), and files a parent-granted binary opens on its own are outside
// it: they need the OS runtime file-system sandbox, a separate track.
//
// The parse is getopt-like and fails closed, because one argv runs on GNU,
// BSD/macOS and Windows builds whose grammars differ:
//   - Before a standalone "--", a word starting with "-" (other than "-") is
//     an option, wherever it stands (GNU permutes); after it every word is an
//     operand. A short cluster's value letter takes the rest of the cluster,
//     or else the next word; a long option takes "=value", or the next word
//     when it requires a value. Long options are matched exactly, except that
//     a refused one is also refused under any abbreviation (a word whose name
//     is a prefix of the refused name), so --fi refuses grep's --file while
//     --files-with-matches, a distinct option, does not.
//   - When platforms disagree on whether an option takes a value (stat -f and
//     -t, ls -I/-T/-w/-D, find -depth, grep --label and --context, diff
//     --context and --unified), it is a flag: the next word is then checked
//     as a path. Skipping a word that one platform opens would let it escape;
//     checking a non-path word only risks a false refusal.
//   - BSD getopt stops at the first operand, so a later option-looking word
//     is a file there, and so is a value word that follows such a word. Every
//     option word containing a path separator is therefore also returned
//     whole, and after the first operand a separate option value is returned
//     too (except for rg, jq and git, whose parsers always permute).
//   - An unknown long option without "=" is a flag; an unknown "--x=value"
//     returns value. A short cluster with a letter outside the program's
//     tables that contains a separator (or "..") also returns each suffix
//     word[i:] from i=2 through the first separator, since the unknown letter
//     may take the rest as a path value.

// readOnlyOperands returns the words of args (argv[1:]) that the program
// identity (ReadOnlyProgramIdentity of argv[0], already admitted by
// checkReadOnlyArgvReach) reads as paths, in order; confineOperands resolves
// each against the launch's working directory. It refuses (refuse) an
// option that reads a file named by its value or by a file's content, or
// follows symlinks while walking, and a filesystem-matching pattern value
// (find -name/-path, rg --glob, tree -P, grep --include, ...) that is
// absolute or has a ".." segment. Non-path words (patterns, filters,
// numbers, formats, revisions taken as names) are not returned, except
// where a word is ambiguous: then it is returned, since a non-path word
// resolves as a harmless in-workspace name while a missed path escapes.
//
// An identity outside readOnlyPrograms is a parent-granted extra program
// whose grammar is unknown (2820): every non-option word, every =-attached
// option value, and each attached value of a short-option word that
// contains a path separator is returned.
//
// The word "-" (stdin) is not returned; "/dev/null" is returned like any
// path (confineOperands admits it).
func readOnlyOperands(identity string, args []string) ([]string, error) {
	switch identity {
	case "echo", "basename", "dirname", "pwd", "which", "tr", "uniq":
		// No file operands: uniq's operands are refused by the policy.
		return nil, nil
	case "sed":
		// The policy admits only sed -n '<script>' [file...].
		return sedOperands(args), nil
	case "find":
		return findOperands(args)
	case "git":
		return gitOperands(args)
	case "tar":
		return tarOperands(args)
	case "unzip":
		return unzipOperands(args)
	}
	g, ok := operandGrammars[identity]
	if !ok {
		if readOnlyPrograms[identity] {
			return nil, refuse("%s has no operand grammar", identity)
		}
		return grantedOperands(args), nil
	}
	s, err := g.scan(identity, args)
	if err != nil {
		return nil, err
	}
	switch identity {
	case "grep":
		// The first operand is the pattern unless -e or -f supplied one.
		// Any cluster with e or f, or an abbreviation of --regexp, counts:
		// over-counting only checks the pattern word as a path.
		if !strings.ContainsAny(s.shortSeen, "ef") && !s.longAbbrev("regexp", "file") {
			s.dropFirstOperand(false)
		}
	case "rg":
		if !strings.ContainsAny(s.shortSeen, "ef") && !s.longExact("regexp", "file", "files", "type-list") {
			s.dropFirstOperand(false)
		}
	case "jq":
		filter, ok := s.dropFirstOperand(false)
		if ok {
			if m := jqModuleKeyword.FindString(filter); m != "" {
				return nil, refuse("jq filter uses %s, which loads a module file", m)
			}
		}
	}
	return s.texts(), nil
}

// operandGrammar is one program's option tables. Letters and long names
// outside them are flags; see the parsing notes at the top of the file.
type operandGrammar struct {
	shortValue   string // letters whose value is not a path
	shortPath    string // letters whose value is a path
	shortPattern string // letters whose value is a file-matching pattern
	shortFlags   string // letters known to take no value
	shortRefuse  []optionRefusal

	longValue    []string // required value, not a path
	longOptional []string // optional value, taken only after "="
	longPath     []string // required value that is a path
	longPattern  []string // required value that is a file-matching pattern
	longTwo      []string // two following words, neither a path (jq --arg)
	longFlags    []string // known flags (exact), so a refused prefix does not catch them
	longRefuse   []optionRefusal

	permutes        bool // the parser permutes on every platform (no BSD stop)
	patternBars     bool // a pattern is |-separated alternatives (tree)
	patternNegation bool // a pattern may start with one ! negation
}

// optionRefusal is a refused option (a letter in name for a short one) and
// the reason the refusal states.
type optionRefusal struct{ name, why string }

const (
	whyPatternFile = "reads patterns from a file"
	whyNameFile    = "reads file names from a file"
	whyFollows     = "follows symbolic links"
	whyNamedFile   = "reads a file named by its value"
)

type operandWord struct {
	text          string
	operand       bool // a positional word, not an option value
	afterDashDash bool
}

type operandScan struct {
	words     []operandWord
	shortSeen string   // every short cluster's letters (values included)
	longSeen  []string // every long option's name
}

func (s *operandScan) add(text string) { s.words = append(s.words, operandWord{text: text}) }

func (s *operandScan) texts() []string {
	var out []string
	for _, w := range s.words {
		out = append(out, w.text)
	}
	return out
}

// dropFirstOperand removes the first positional word (only one before "--"
// when beforeDashDash) and returns it.
func (s *operandScan) dropFirstOperand(beforeDashDash bool) (string, bool) {
	for i, w := range s.words {
		if !w.operand {
			continue
		}
		if beforeDashDash && w.afterDashDash {
			return "", false
		}
		s.words = append(s.words[:i:i], s.words[i+1:]...)
		return w.text, true
	}
	return "", false
}

func (s *operandScan) longExact(names ...string) bool {
	for _, n := range s.longSeen {
		for _, want := range names {
			if n == want {
				return true
			}
		}
	}
	return false
}

func (s *operandScan) longAbbrev(names ...string) bool {
	for _, n := range s.longSeen {
		if abbreviates(n, names...) != "" {
			return true
		}
	}
	return false
}

// abbreviates returns the first name that n spells or abbreviates. It is
// not longMatches: an extension of a name (--files-with-matches for file)
// is a distinct option, not the name.
func abbreviates(n string, names ...string) string {
	if n == "" {
		return ""
	}
	for _, want := range names {
		if strings.HasPrefix(want, n) {
			return want
		}
	}
	return ""
}

func inNames(n string, names []string) bool {
	for _, want := range names {
		if n == want {
			return true
		}
	}
	return false
}

// scan parses args by the grammar, refusing a refused option or an escaping
// pattern, and collects the path words.
func (g *operandGrammar) scan(prog string, args []string) (operandScan, error) {
	var s operandScan
	endOpts, operandSeen := false, false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if endOpts || len(a) < 2 || a[0] != '-' {
			if a != "-" {
				s.words = append(s.words, operandWord{text: a, operand: true, afterDashDash: endOpts})
			}
			operandSeen = true
			continue
		}
		if a == "--" {
			endOpts = true
			continue
		}
		next := func() (string, bool) {
			if i+1 < len(args) {
				i++
				return args[i], true
			}
			return "", false
		}
		// value records one option value of kind p (path), g (pattern) or
		// v (other). A separate value after the first operand is a file
		// to a BSD parser, which stopped at that operand.
		value := func(kind byte, opt, v string, separate bool) error {
			switch kind {
			case 'p':
				s.add(v)
				return nil
			case 'g':
				if err := checkPatternValue(prog, opt, v, g.patternBars, g.patternNegation); err != nil {
					return err
				}
			}
			if separate && operandSeen && !g.permutes {
				s.add(v)
			}
			return nil
		}
		if strings.HasPrefix(a, "--") {
			name, v, eq := strings.Cut(a[2:], "=")
			s.longSeen = append(s.longSeen, name)
			var kind byte
			switch {
			case inNames(name, g.longPath):
				kind = 'p'
			case inNames(name, g.longPattern):
				kind = 'g'
			case inNames(name, g.longValue):
				kind = 'v'
			case inNames(name, g.longTwo):
				next()
				next()
			case inNames(name, g.longOptional), inNames(name, g.longFlags):
			default:
				for _, r := range g.longRefuse {
					if abbreviates(name, r.name) != "" {
						return s, refuse("%s %s %s", prog, a, r.why)
					}
				}
				if eq {
					s.add(v)
				}
			}
			if kind != 0 {
				ok, separate := true, false
				if !eq {
					v, ok = next()
					separate = true
				}
				if ok {
					if err := value(kind, "--"+name, v, separate); err != nil {
						return s, err
					}
				}
			}
		} else {
			s.shortSeen += a[1:]
			unknown := false
		cluster:
			for j := 1; j < len(a); j++ {
				c := a[j]
				for _, r := range g.shortRefuse {
					if strings.IndexByte(r.name, c) >= 0 {
						return s, refuse("%s %s %s", prog, a, r.why)
					}
				}
				var kind byte
				switch {
				case strings.IndexByte(g.shortPath, c) >= 0:
					kind = 'p'
				case strings.IndexByte(g.shortPattern, c) >= 0:
					kind = 'g'
				case strings.IndexByte(g.shortValue, c) >= 0:
					kind = 'v'
				default:
					if (c < '0' || c > '9') && strings.IndexByte(g.shortFlags, c) < 0 {
						unknown = true
					}
					continue
				}
				v, separate := a[j+1:], false
				if v == "" {
					var ok bool
					if v, ok = next(); !ok {
						break cluster
					}
					separate = true
				}
				if err := value(kind, "-"+string(c), v, separate); err != nil {
					return s, err
				}
				break cluster
			}
			if unknown {
				for _, w := range clusterSuffixes(a) {
					s.add(w)
				}
			}
		}
		if strings.ContainsAny(a, `/\`) {
			s.add(a)
		}
	}
	return s, nil
}

// clusterSuffixes are the values an unknown letter of short cluster a could
// take: a[i:] for i from 2 through a's first separator, or, without one,
// every suffix when a has "..".
func clusterSuffixes(a string) []string {
	end := strings.IndexAny(a, `/\`)
	if end < 0 {
		if !strings.Contains(a, "..") {
			return nil
		}
		end = len(a) - 1
	}
	var out []string
	for i := 2; i <= end && i < len(a); i++ {
		out = append(out, a[i:])
	}
	return out
}

// checkPatternValue refuses a file-matching pattern that is absolute (a
// leading / or \, or a Windows volume) or has a ".." segment.
func checkPatternValue(prog, opt, v string, bars, negation bool) error {
	parts := []string{v}
	if bars {
		parts = strings.Split(v, "|")
	}
	for _, p := range parts {
		if negation {
			p = strings.TrimPrefix(p, "!")
		}
		if patternEscapes(p) {
			return refuse("%s %s pattern %q must be relative without a .. segment", prog, opt, v)
		}
	}
	return nil
}

func patternEscapes(p string) bool {
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, `\`) {
		return true
	}
	if len(p) >= 2 && p[1] == ':' && (p[0]|0x20 >= 'a' && p[0]|0x20 <= 'z') {
		return true
	}
	for _, seg := range strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == ".." {
			return true
		}
	}
	return false
}

var jqModuleKeyword = regexp.MustCompile(`\b(import|include|modulemeta)\b`)

var checksumRefuse = []optionRefusal{{"c", "reads the file names to check from a file"}}
var checksumLongRefuse = []optionRefusal{{"check", "reads the file names to check from a file"}}

// operandGrammars are the option tables of the allowlisted programs that
// the generic scan parses (find, git and sed have their own parsers; echo
// and the other stdin-only programs return nothing).
var operandGrammars = map[string]*operandGrammar{
	"cat": {shortFlags: "AbeEnstTuvl"},
	"head": {
		shortValue: "nc", shortFlags: "qvz",
		longValue: []string{"lines", "bytes"},
	},
	"tail": {
		shortValue: "ncbs", shortFlags: "fFrqvz",
		longValue:    []string{"lines", "bytes", "sleep-interval", "pid", "max-unchanged-stats"},
		longOptional: []string{"follow"},
	},
	"wc": {
		shortFlags: "clmwL", longValue: []string{"total"}, longOptional: []string{"libxo"},
		longRefuse: []optionRefusal{{"files0-from", whyNameFile}},
	},
	"grep": {
		shortValue: "emABCdD", shortFlags: "abcEFGHhIiJLlMnOopqrsTPUuVvwxXyZz",
		shortRefuse: []optionRefusal{{"f", whyPatternFile}, {"RS", whyFollows}},
		longValue:   []string{"regexp", "max-count", "after-context", "before-context", "devices", "directories", "binary-files", "group-separator"},
		// BSD grep's --context value is optional and its --label a flag.
		longOptional: []string{"context", "label", "color", "colour"},
		longPattern:  []string{"include", "exclude", "exclude-dir", "include-dir"},
		longRefuse:   []optionRefusal{{"file", whyPatternFile}, {"exclude-from", whyPatternFile}, {"include-from", whyPatternFile}, {"dereference-recursive", whyFollows}},
	},
	"rg": {
		shortValue: "etTABCmMdjEr", shortPattern: "g", shortFlags: "sFivxUPSawubhnN0opqHIclV.",
		shortRefuse: []optionRefusal{{"f", whyPatternFile}, {"L", whyFollows}},
		longValue: []string{"regexp", "type", "type-not", "type-add", "type-clear", "max-count", "max-columns", "max-depth", "maxdepth",
			"max-filesize", "threads", "encoding", "replace", "colors", "color", "sort", "sortr", "path-separator", "context-separator",
			"field-context-separator", "field-match-separator", "dfa-size-limit", "regex-size-limit", "engine", "hyperlink-format",
			"generate", "after-context", "before-context", "context"},
		longPattern: []string{"glob", "iglob"},
		longFlags:   []string{"ignore"},
		longRefuse:  []optionRefusal{{"file", whyPatternFile}, {"ignore-file", whyPatternFile}, {"follow", whyFollows}},
		permutes:    true, patternNegation: true,
	},
	"cut": {
		shortValue: "bcdf", shortFlags: "nswz",
		longValue: []string{"bytes", "characters", "delimiter", "fields", "output-delimiter"},
	},
	"nl": {
		shortValue: "bdfhilnsvw", shortFlags: "p",
		longValue: []string{"body-numbering", "section-delimiter", "footer-numbering", "header-numbering", "line-increment",
			"join-blank-lines", "number-format", "number-separator", "starting-line-number", "number-width"},
	},
	"diff": {
		shortValue: "ACDFILSUW", shortPattern: "x", shortFlags: "abBcdeEfHinNpPqrstTuwyZ",
		shortRefuse: []optionRefusal{{"X", whyPatternFile}},
		longValue: []string{"label", "ifdef", "show-function-line", "ignore-matching-lines", "line-format", "old-line-format",
			"new-line-format", "unchanged-line-format", "old-group-format", "new-group-format", "changed-group-format",
			"unchanged-group-format", "horizon-lines", "width", "tabsize", "starting-file", "algorithm", "palette"},
		// --context and --unified take an optional value on GNU only.
		longOptional: []string{"color", "context", "unified"},
		longPattern:  []string{"exclude"},
		longRefuse:   []optionRefusal{{"from-file", whyNamedFile}, {"to-file", whyNamedFile}, {"exclude-from", whyPatternFile}},
	},
	"cmp":  {shortValue: "in", shortFlags: "blsxhz", longValue: []string{"ignore-initial", "bytes"}},
	"comm": {shortFlags: "123iz", longValue: []string{"output-delimiter"}},
	"stat": {
		// stat -f and -t are flags: BSD formats, GNU booleans.
		shortValue: "c", shortFlags: "fFlnqrstx",
		shortRefuse: []optionRefusal{{"L", whyFollows}},
		longValue:   []string{"format", "printf"},
		longRefuse:  []optionRefusal{{"dereference", whyFollows}},
	},
	"file": {
		shortValue: "eFP", shortFlags: "bcdDEhiIklnNrsv",
		shortRefuse: []optionRefusal{{"f", whyNameFile}, {"mM", "reads magic files named by its value"}, {"L", whyFollows}},
		longValue:   []string{"exclude", "exclude-quiet", "separator", "parameter"},
		longRefuse:  []optionRefusal{{"files-from", whyNameFile}, {"magic-file", "reads magic files named by its value"}, {"dereference", whyFollows}},
	},
	"ls": {
		// No short letter takes a value: ls -I, -T, -w and -D disagree
		// between GNU and BSD.
		shortFlags:   "abcdefghijkmnopqrstuvwxyzABCDEFGHIJKMNOPQRSTUVWXYZ@%,",
		shortRefuse:  []optionRefusal{{"L", whyFollows}},
		longValue:    []string{"block-size", "format", "indicator-style", "quoting-style", "sort", "time", "time-style", "tabsize", "width"},
		longOptional: []string{"color", "classify", "hyperlink"},
		longPattern:  []string{"hide", "ignore"},
		longFlags:    []string{"dereference-command-line", "dereference-command-line-symlink-to-dir"},
		longRefuse:   []optionRefusal{{"dereference", whyFollows}},
	},
	"du": {
		shortValue: "Bdt", shortPattern: "I", shortFlags: "0AabcDgHhklmnPSsxv",
		shortRefuse:  []optionRefusal{{"L", whyFollows}, {"X", whyPatternFile}},
		longValue:    []string{"block-size", "max-depth", "threshold", "time-style"},
		longOptional: []string{"time"},
		longPattern:  []string{"exclude"},
		longFlags:    []string{"dereference-args"},
		longRefuse:   []optionRefusal{{"dereference", whyFollows}, {"files0-from", whyNameFile}, {"exclude-from", whyPatternFile}},
	},
	"tree": {
		shortValue: "LHT", shortPattern: "PI", shortFlags: "adfixACDFJnNpqsughQrtUvcSX",
		shortRefuse:  []optionRefusal{{"l", whyFollows}},
		longValue:    []string{"charset", "filelimit", "timefmt"},
		longOptional: []string{"sort"},
		longRefuse: []optionRefusal{{"fromfile", "reads the listing from a file"}, {"fromtabfile", "reads the listing from a file"},
			{"gitfile", whyPatternFile}, {"infofile", whyNamedFile}, {"hintro", whyNamedFile}, {"houtro", whyNamedFile}},
		patternBars: true,
	},
	"sort": {
		shortValue: "ktS", shortFlags: "bcCdfghiRMmnrsuVz",
		longValue:  []string{"key", "field-separator", "buffer-size", "parallel", "batch-size", "sort"},
		longRefuse: []optionRefusal{{"files0-from", whyNameFile}, {"random-source", whyNamedFile}},
	},
	"jq": {
		shortFlags:  "nrjasScCMeEhVRb",
		shortRefuse: []optionRefusal{{"f", "reads the filter from a file"}, {"L", "adds a module library path"}},
		longValue:   []string{"indent"},
		longTwo:     []string{"arg", "argjson"},
		longFlags: []string{"slurp", "raw-input", "null-input", "compact-output", "raw-output", "raw-output0", "join-output",
			"ascii-output", "sort-keys", "color-output", "monochrome-output", "tab", "stream", "stream-errors", "seq",
			"exit-status", "args", "jsonargs", "unbuffered", "binary", "help", "version", "build-configuration"},
		longRefuse: []optionRefusal{{"from-file", "reads the filter from a file"}, {"rawfile", whyNamedFile}, {"slurpfile", whyNamedFile},
			{"argfile", whyNamedFile}, {"library-path", "adds a module library path"}},
		permutes: true,
	},
	"realpath":  {shortFlags: "eEmLPqsz", longPath: []string{"relative-to", "relative-base"}},
	"sha256sum": {shortFlags: "btwz", shortRefuse: checksumRefuse, longRefuse: checksumLongRefuse},
	"sha512sum": {shortFlags: "btwz", shortRefuse: checksumRefuse, longRefuse: checksumLongRefuse},
	"sha1sum":   {shortFlags: "btwz", shortRefuse: checksumRefuse, longRefuse: checksumLongRefuse},
	"md5sum":    {shortFlags: "btwz", shortRefuse: checksumRefuse, longRefuse: checksumLongRefuse},
	"b2sum": {
		shortValue: "l", shortFlags: "btwz", shortRefuse: checksumRefuse,
		longValue: []string{"length"}, longRefuse: checksumLongRefuse,
	},
	"cksum": {
		shortValue: "alo", shortFlags: "btwz", shortRefuse: checksumRefuse,
		longValue: []string{"algorithm", "length"}, longRefuse: checksumLongRefuse,
	},
	"shasum": {
		shortValue: "a", shortFlags: "bt0Uqsw", shortRefuse: checksumRefuse,
		longValue: []string{"algorithm"}, longRefuse: checksumLongRefuse,
	},
}

// sedOperands returns sed's files: the policy admits only
// sed -n '<script>' [file...].
func sedOperands(args []string) []string {
	if len(args) < 2 {
		return nil
	}
	var out []string
	for _, a := range args[2:] {
		if a != "-" {
			out = append(out, a)
		}
	}
	return out
}

// grantedOperands is the grammar-free extraction of a parent-granted extra
// program (2820).
func grantedOperands(args []string) []string {
	var out []string
	end := false
	for _, a := range args {
		switch {
		case a == "-":
		case end || !strings.HasPrefix(a, "-"):
			out = append(out, a)
		case a == "--":
			end = true
		case strings.HasPrefix(a, "--"):
			if _, v, ok := strings.Cut(a, "="); ok {
				out = append(out, v)
			}
		default:
			if _, v, ok := strings.Cut(a, "="); ok {
				out = append(out, v)
			}
			out = append(out, clusterSuffixes(a)...)
		}
	}
	return out
}

var (
	findLeadingCluster = regexp.MustCompile(`^-[EHLPXdsx]+$`)
	findLeadingPath    = regexp.MustCompile(`^-([EHLPXdsx]*)f(.*)$`)
	findLeadingLevel   = regexp.MustCompile(`^-O[0-9]*$`)
	findNewerXY        = regexp.MustCompile(`^-newer[aBcmt][aBcmt]$`)
)

var findPatternPrimaries = map[string]bool{
	"-name": true, "-iname": true, "-path": true, "-ipath": true, "-wholename": true, "-iwholename": true, "-lname": true, "-ilname": true,
}

// findValuePrimaries take a value that is not a path (regexes included).
var findValuePrimaries = map[string]bool{
	"-regex": true, "-iregex": true, "-type": true, "-xtype": true, "-size": true, "-mtime": true, "-mmin": true, "-atime": true,
	"-amin": true, "-ctime": true, "-cmin": true, "-Btime": true, "-Bmin": true, "-perm": true, "-user": true, "-group": true,
	"-uid": true, "-gid": true, "-links": true, "-inum": true, "-maxdepth": true, "-mindepth": true, "-printf": true,
	"-regextype": true, "-used": true, "-fstype": true, "-context": true, "-flags": true, "-xattrname": true,
}

var findPathPrimaries = map[string]bool{
	"-newer": true, "-anewer": true, "-cnewer": true, "-Bnewer": true, "-mnewer": true, "-samefile": true,
}

func findRefused(a string) error {
	switch a {
	case "-follow", "-H", "-L":
		return refuse("find %s %s", a, whyFollows)
	case "-files0-from":
		return refuse("find %s reads starting points from a file", a)
	}
	return nil
}

// findOperands parses find's leading options (GNU -H -L -P -D -O; BSD
// -E -X -d -s -x and -f path, clustered), its starting points (the words
// before the first expression word) and its expression, whose path-valued
// primaries and stray words are returned.
func findOperands(args []string) ([]string, error) {
	var out []string
	i := 0
leading:
	for ; i < len(args); i++ {
		a := args[i]
		if err := findRefused(a); err != nil {
			return nil, err
		}
		switch {
		case a == "--":
			i++
			break leading
		case a == "-D":
			i++ // GNU debug options
		case findLeadingLevel.MatchString(a):
		case findLeadingCluster.MatchString(a):
			if strings.ContainsAny(a, "HL") {
				return nil, refuse("find %s %s", a, whyFollows)
			}
		default:
			// BSD -f path. A GNU primary spelled -f... (-fstype, -false)
			// is read the BSD way here, which returns more words.
			m := findLeadingPath.FindStringSubmatch(a)
			if m == nil {
				break leading
			}
			if strings.ContainsAny(m[1], "HL") {
				return nil, refuse("find %s %s", a, whyFollows)
			}
			if m[2] != "" {
				out = append(out, m[2])
			} else if i+1 < len(args) {
				i++
				out = append(out, args[i])
			}
		}
	}
	for ; i < len(args); i++ {
		a := args[i]
		if (len(a) > 1 && a[0] == '-') || a == "(" || a == ")" || a == "!" || a == "," {
			break
		}
		if a != "-" {
			out = append(out, a)
		}
	}
	for ; i < len(args); i++ {
		a := args[i]
		if err := findRefused(a); err != nil {
			return nil, err
		}
		switch {
		case a == "(" || a == ")" || a == "!" || a == ",":
		case findPatternPrimaries[a]:
			if i+1 < len(args) {
				i++
				if err := checkPatternValue("find", a, args[i], false, false); err != nil {
					return nil, err
				}
			}
		case findValuePrimaries[a]:
			i++
		case findPathPrimaries[a] || findNewerXY.MatchString(a):
			// -newerXt takes a time, returned like a path all the same.
			if i+1 < len(args) {
				i++
				out = append(out, args[i])
			}
		case len(a) > 1 && a[0] == '-':
			if strings.ContainsAny(a, `/\`) {
				out = append(out, a)
			}
		case a != "-":
			out = append(out, a)
		}
	}
	return out, nil
}

// gitFlagLetters are the short letters git's read subcommands use as flags;
// a subcommand's value letters are checked before them.
const gitFlagLetters = "abcdehiklmnpqrstuvwxzBCEFGHIMPRSTWXZ"

var gitLongValue = []string{
	"max-count", "skip", "since", "after", "until", "before", "since-as-filter", "author", "committer", "grep", "grep-reflog",
	"min-parents", "max-parents", "format", "date", "encoding", "diff-filter", "src-prefix", "dst-prefix",
	"ignore-rev", "sort", "points-at", "merged", "no-merged", "contains", "no-contains", "match", "refs", "with-tree",
	"max-depth", "threads", "group", "word-diff-regex", "anchored", "inter-hunk-context", "diff-algorithm", "diff-merges",
	"line-prefix", "output-indicator-new", "output-indicator-old", "output-indicator-context", "stat-width",
	"stat-name-width", "stat-graph-width", "stat-count", "find-object", "skip-to", "rotate-to", "default", "prefix",
	"path-format", "count", "candidates", "decorate-refs", "decorate-refs-exclude", "ws-error-highlight",
}

// gitLongOptional take a value only after "="; git's --pretty, --relative
// and --notes, among others, are complete without one. --unified (and -U,
// which is in no value-letter set below) is one of them: git parses both
// with an optional value, so in "git diff -U <path> /dev/null" the word
// after it is an operand, and an implicit --no-index diff opens it.
var gitLongOptional = []string{
	"unified", "pretty", "abbrev", "relative", "notes", "column", "untracked-files", "ignore-submodules", "color", "color-moved",
	"color-words", "word-diff", "stat", "dirstat", "dirstat-by-file", "submodule", "find-renames", "find-copies",
	"break-rewrites", "decorate", "batch", "batch-check", "batch-command", "short", "abbrev-ref", "porcelain", "hash",
	"exclude-existing", "show-object-format",
}

// gitGrammar is the option table of one read subcommand.
func gitGrammar(sub string) *operandGrammar {
	g := &operandGrammar{
		shortFlags: gitFlagLetters, longValue: gitLongValue, longOptional: gitLongOptional,
		longPath: []string{"resolve-git-dir", "git-path"}, permutes: true,
	}
	switch sub {
	case "log", "show", "rev-list":
		g.shortValue = "nSGLI"
	case "shortlog":
		g.shortValue = "SGLI"
	case "diff":
		g.shortValue = "SGI"
	case "grep":
		g.shortValue = "eABCm"
		g.shortRefuse = []optionRefusal{{"f", whyPatternFile}}
		g.longFlags = []string{"and", "or", "not"}
		g.longRefuse = []optionRefusal{{"file", whyPatternFile}, {"no-index", "reads files outside the repository"}}
	case "blame":
		g.shortValue = "L"
		g.shortRefuse = []optionRefusal{{"S", "reads revisions from a file"}}
		g.longRefuse = []optionRefusal{{"contents", whyNamedFile}, {"ignore-revs-file", "reads revisions from a file"}}
	case "ls-files":
		g.shortPattern = "x"
		g.shortRefuse = []optionRefusal{{"X", whyPatternFile}}
		g.longPattern = []string{"exclude", "exclude-per-directory"}
		g.longRefuse = []optionRefusal{{"exclude-from", whyPatternFile}}
		g.patternNegation = true
	}
	if sub != "ls-files" {
		// Elsewhere --exclude is a ref glob.
		g.longValue = append(g.longValue[:len(g.longValue):len(g.longValue)], "exclude")
	}
	switch sub {
	case "diff":
		// An implicit --no-index diff parses its options with git's
		// parse-options, which takes --default as an abbreviation of the
		// --default-prefix flag, so the next word is an operand there.
		g.longValue = slices.DeleteFunc(slices.Clone(g.longValue), func(n string) bool { return n == "default" })
		g.longRefuse = []optionRefusal{{"no-index", "reads files outside the repository"}, {"orderfile", whyNamedFile}}
	case "log", "show":
		g.longRefuse = []optionRefusal{{"orderfile", whyNamedFile}}
	}
	return g
}

// gitOperands returns every positional word of a read subcommand (revisions
// and paths, before and after "--") except git grep's pattern, plus path
// option values.
func gitOperands(args []string) ([]string, error) {
	if len(args) == 1 && args[0] == "--version" {
		return nil, nil
	}
	i := 0
	for i < len(args) && (args[i] == "--no-pager" || args[i] == "--no-optional-locks") {
		i++
	}
	if i >= len(args) {
		return nil, nil
	}
	sub := args[i]
	s, err := gitGrammar(sub).scan("git "+sub, args[i+1:])
	if err != nil {
		return nil, err
	}
	if sub == "grep" && !strings.ContainsAny(s.shortSeen, "ef") && !s.longAbbrev("file") {
		// The pattern is the first word before "--" unless -e gave one.
		s.dropFirstOperand(true)
	}
	return s.texts(), nil
}

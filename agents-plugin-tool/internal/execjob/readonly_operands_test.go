package execjob

import (
	"slices"
	"strings"
	"testing"
)

func TestReadOnlyOperandsExtraction(t *testing.T) {
	for _, tc := range []struct {
		prog string
		args []string
		want []string
	}{
		// Programs without file operands.
		{"echo", []string{"/etc/passwd"}, nil},
		{"basename", []string{"/etc/passwd"}, nil},
		{"dirname", []string{"/etc/passwd"}, nil},
		{"pwd", nil, nil},
		{"which", []string{"git"}, nil},
		{"tr", []string{"a", "b"}, nil},
		{"uniq", []string{"-c"}, nil},

		{"cat", []string{"-n", "a", "/etc/x"}, []string{"a", "/etc/x"}},
		{"head", []string{"-n", "5", "f"}, []string{"f"}},
		{"head", []string{"-10", "f"}, []string{"f"}},
		{"tail", []string{"-n", "+3", "-f", "f"}, []string{"f"}},
		{"wc", []string{"-l", "a", "b"}, []string{"a", "b"}},

		// grep: the first operand is the pattern unless -e gave one.
		{"grep", []string{"-n", "x", "f"}, []string{"f"}},
		{"grep", []string{"-e", "/api", "f"}, []string{"f"}},
		{"grep", []string{"/api", "f"}, []string{"f"}},
		{"grep", []string{"-r", "--include=*.go", "p", "."}, []string{"."}},
		{"grep", []string{"--files-with-matches", "p", "f"}, []string{"f"}},
		{"grep", []string{"--files-without-match", "p", "f"}, []string{"f"}},
		// --label is a flag on BSD grep, so its next word is the pattern.
		{"grep", []string{"--label", "x", "p", "f"}, []string{"p", "f"}},

		{"rg", []string{"/etc", "src"}, []string{"src"}},
		{"rg", []string{"-g", "*.go", "x"}, nil},
		{"rg", []string{"-g", "!*.md", "p", "src"}, []string{"src"}},
		{"rg", []string{"--files", "a"}, []string{"a"}},
		{"rg", []string{"-e", "x", "a", "b"}, []string{"a", "b"}},
		{"rg", []string{"--ignore", "p", "a"}, []string{"a"}},

		{"cut", []string{"-d/", "-f2", "f"}, []string{"-d/", "f"}},
		{"cut", []string{"-d:", "-f1"}, nil},
		{"nl", []string{"-b", "a", "f"}, []string{"f"}},
		{"diff", []string{"-u", "-x", "*.o", "a", "b"}, []string{"a", "b"}},
		{"cmp", []string{"a", "b", "10"}, []string{"a", "b", "10"}},
		{"comm", []string{"-12", "a", "b"}, []string{"a", "b"}},
		// stat -f is a flag (BSD format value, GNU boolean).
		{"stat", []string{"-f", "%z", "f"}, []string{"%z", "f"}},
		{"stat", []string{"-c", "%s", "f"}, []string{"f"}},
		{"file", []string{"-b", "f"}, []string{"f"}},
		{"ls", []string{"-la", "/tmp"}, []string{"/tmp"}},
		{"ls", []string{"-I", "x", "d"}, []string{"x", "d"}},
		{"ls", []string{"-H", "--color=auto", "d"}, []string{"d"}},
		{"du", []string{"-sh", "-d", "1", "."}, []string{"."}},
		{"tree", []string{"-L", "2", "-I", "node_modules|dist", "."}, []string{"."}},

		{"find", []string{".", "-name", "*.go", "-type", "f"}, []string{"."}},
		{"find", []string{".", "-newer", "ref", "-mtime", "-1"}, []string{".", "ref"}},
		{"find", []string{"-f", "a", "b", "-print"}, []string{"a", "b"}},
		{"find", []string{"-x", ".", "-newermt", "2024-01-01"}, []string{".", "2024-01-01"}},
		{"find", []string{"-depth", "2", "."}, []string{"2", "."}},
		{"find", []string{"-P", "src", "(", "-name", "a", "-o", "-regex", "/x", ")", "-print"}, []string{"src"}},

		{"sort", []string{"-t", "/", "-k2", "f"}, []string{"f"}},
		{"sed", []string{"-n", "1,5p", "f", "-"}, []string{"f"}},
		{"jq", []string{".a", "f.json"}, []string{"f.json"}},
		{"jq", []string{"--arg", "n", "v", "-r", ".x", "a"}, []string{"a"}},
		{"jq", []string{"-n", "--args", ".", "x"}, []string{"x"}},

		{"sha256sum", []string{"-b", "f"}, []string{"f"}},
		{"sha512sum", []string{"f"}, []string{"f"}},
		{"sha1sum", []string{"--tag", "f"}, []string{"f"}},
		{"md5sum", []string{"f"}, []string{"f"}},
		{"b2sum", []string{"-l", "256", "f"}, []string{"f"}},
		{"cksum", []string{"-a", "sha256", "f"}, []string{"f"}},
		{"shasum", []string{"-a", "256", "f"}, []string{"f"}},
		{"realpath", []string{"--relative-to=/x", "a"}, []string{"/x", "--relative-to=/x", "a"}},
		{"realpath", []string{"--relative-base", "/y", "a"}, []string{"/y", "a"}},

		{"git", []string{"--version"}, nil},
		{"git", []string{"diff", "--stat", "/etc/hosts", "/dev/null"}, []string{"/etc/hosts", "/dev/null"}},
		{"git", []string{"diff", "HEAD~1", "--", "README.md"}, []string{"HEAD~1", "README.md"}},
		// -U/--unified take an optional value only when attached, so a
		// separate word is an operand git's implicit --no-index diff opens.
		{"git", []string{"diff", "--unified", "/etc/hosts", "/dev/null"}, []string{"/etc/hosts", "/dev/null"}},
		{"git", []string{"diff", "-U", "/etc/hosts", "/dev/null"}, []string{"/etc/hosts", "/dev/null"}},
		{"git", []string{"diff", "-pU", "/etc/hosts", "/dev/null"}, []string{"/etc/hosts", "/dev/null"}},
		{"git", []string{"diff", "-U3", "README.md", "/dev/null"}, []string{"README.md", "/dev/null"}},
		{"git", []string{"diff", "--unified=3", "README.md", "/dev/null"}, []string{"README.md", "/dev/null"}},
		{"git", []string{"log", "-U", "x", "--", "p"}, []string{"x", "p"}},
		{"git", []string{"show", "--unified", "x"}, []string{"x"}},
		// In a no-index diff --default abbreviates the --default-prefix flag.
		{"git", []string{"diff", "--default", "/etc/hosts", "/dev/null"}, []string{"/etc/hosts", "/dev/null"}},
		{"git", []string{"log", "--default", "HEAD", "--", "p"}, []string{"p"}},
		{"git", []string{"grep", "/api/v1"}, nil},
		{"git", []string{"grep", "-e", "../foo"}, nil},
		{"git", []string{"grep", "-n", "x", "--", "a"}, []string{"a"}},
		{"git", []string{"log", "-n", "5", "--author", "me", "--", "p"}, []string{"p"}},
		{"git", []string{"--no-pager", "log", "-S/api/v1", "--", "p"}, []string{"-S/api/v1", "p"}},
		{"git", []string{"rev-parse", "--resolve-git-dir", "/x"}, []string{"/x"}},
		{"git", []string{"check-ignore", "--no-index", "foo"}, []string{"foo"}},
		{"git", []string{"ls-files", "-x", "*.o"}, nil},
		{"git", []string{"blame", "-L", "1,5", "f"}, []string{"f"}},

		// BSD safety net: an option word with a separator is a file to a
		// parser that stopped at the first operand, as is a later value.
		{"cat", []string{"a", "-x/../.."}, []string{"a", "/../..", "-x/../.."}},
		{"cat", []string{"-X.."}, []string{"..", "."}},
		{"cat", []string{"--foo=/etc/x", "a"}, []string{"/etc/x", "--foo=/etc/x", "a"}},
		{"head", []string{"f", "-n", "/etc/x"}, []string{"f", "/etc/x"}},
		{"sort", []string{"f", "-t", "/"}, []string{"f", "/"}},
	} {
		got, err := readOnlyOperands(tc.prog, tc.args)
		if err != nil {
			t.Errorf("%s %q: %v", tc.prog, tc.args, err)
			continue
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s %q = %q, want %q", tc.prog, tc.args, got, tc.want)
		}
	}
}

func TestReadOnlyOperandsGrantedProgram(t *testing.T) {
	got, err := readOnlyOperands("mytool", []string{"-v", "-I/etc", "--out=/x", "rel", "--", "/abs"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"/etc", "/x", "rel", "/abs"}; !slices.Equal(got, want) {
		t.Fatalf("granted operands = %q, want %q", got, want)
	}
	got, err = readOnlyOperands("mytool", []string{"-o=/y", "-", "--", "-"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"/y", "=/y", "/y"}; !slices.Equal(got, want) {
		t.Fatalf("granted operands = %q, want %q", got, want)
	}
}

// readOnlyOperandRefusals are commands whose operand check refuses an
// indirect-file option, a link-following option or an escaping pattern.
var readOnlyOperandRefusals = []string{
	"find -L .", "find -H .", "find -sL .", "find . -follow", "find . -files0-from f",
	"grep -R x .", "grep -f x y", "grep --file=x y", "grep --fi=x y", "grep --exclude-from=x p .", "grep -rS p .",
	"rg -f x", "rg --ignore-file x y", "rg -L x", "rg --follow x",
	"file -f x", "file -m x y", "file -M x y", "file -L y", "file --files-from x",
	"jq --rawfile a b .", "jq --slurpfile a b .", "jq -L dir .", "jq -Ldir .", "jq -nL/x .", "jq -f prog", "jq --from-file prog",
	`jq 'import "x" as $x {search: "/tmp"}; $x'`, `jq 'include "x"; .'`, `jq 'modulemeta' f`,
	"git diff --no-index a b", "git grep --no-index x", "git grep -f x", "git grep --file=x",
	"git blame --contents f x", "git blame --ignore-revs-file f x", "git blame -S f x",
	"git ls-files -X f", "git ls-files --exclude-from=f", "git diff --orderfile=f", "git log --orderfile f",
	"wc --files0-from=f", "du --files0-from=f", "sort --files0-from=f", "sort --random-source=f x",
	"diff --from-file=f a", "diff --to-file=f a", "diff -X f a b", "diff --exclude-from=f a b",
	"sha256sum -c f", "sha512sum -c f", "sha1sum -c f", "md5sum --check f", "b2sum -c f", "cksum --check f", "shasum -c f",
	"ls -L", "ls -lL .", "ls --dereference .", "du -L", "du -X f .", "stat -L f", "stat --dereference f",
	"tree -l", "tree --fromfile f", "tree --gitfile=f", "tree -P '../x' .", "tree -I 'a|/b' .",
	"rg --glob '/etc/*' x", "rg -g '!../x' p", "find . -path '../*'", "find . -name '/x'",
	"grep --include='../x' -r p", "du --exclude=/x .", "du -I ../x .", "diff -x ../x a b", "ls --hide=/x",
	"git ls-files --exclude=../x",
}

func TestReadOnlyOperandsRefused(t *testing.T) {
	for _, line := range readOnlyOperandRefusals {
		segs, err := parseReadOnlyLine(line)
		if err != nil {
			t.Fatalf("%q does not parse: %v", line, err)
		}
		var argv []string
		for _, w := range segs[0].words {
			argv = append(argv, w.text)
		}
		_, err = readOnlyOperands(ReadOnlyProgramIdentity(argv[0]), argv[1:])
		if _, ok := err.(*ErrReadOnlyLaunch); !ok {
			t.Errorf("%q: got %v, want a read-only refusal", line, err)
		} else if !strings.Contains(err.Error(), argv[0]) {
			t.Errorf("%q: refusal %q does not name the program", line, err)
		}
	}
}

func TestReadOnlyShellLineOperandRefused(t *testing.T) {
	for _, line := range readOnlyOperandRefusals {
		if _, err := readOnlyLine(t, line); err == nil {
			t.Errorf("%q passed", line)
		} else if _, ok := err.(*ErrReadOnlyLaunch); !ok {
			t.Errorf("%q: error %T %v, want a read-only refusal", line, err, err)
		}
	}
}

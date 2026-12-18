package execjob

import (
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsgit"
)

func readOnlyLine(t *testing.T, line string) (HostedLaunch, error) {
	t.Helper()
	return ReadOnlyShellLaunch("w", "exec.shell", t.TempDir(), "", line, os.Environ(), nil)
}

func TestReadOnlyRGOptionValues(t *testing.T) {
	for _, line := range []string{
		`rg -e '-zfoo'`, `rg -e '-\s+zero'`, `rg --regexp '-z'`,
		`rg --regexp=-z`, `rg -e-z`, `rg -ie-z`, `rg -ie '-z'`,
		`rg -- -zfoo`, `rg -- --pre=command`,
		`rg -e '--' -e '-z'`, `rg -e '-z' -- -z`,
		`rg --replace '-z' -e x`, `rg -r-z -e x`,
		`rg --glob '-z' -e x`, `rg -g-z -e x`,
		`rg x | rg -e '-zfoo'`,
	} {
		t.Run(line, func(t *testing.T) {
			segs, err := parseReadOnlyLine(line)
			if err != nil {
				t.Fatal(err)
			}
			for _, seg := range segs {
				words := make([]string, len(seg.words))
				for i, word := range seg.words {
					words[i] = word.text
				}
				if err := checkReadOnlyArgv(words); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
	for _, flag := range []string{"-z", "-iz", "-nzi", "--search-zip", "--pre", "--pre=cat", "--pre-glob", "--pre-glob=*.go", "--hostname-bin", "--hostname-bin=hostname"} {
		for _, prefix := range [][]string{nil, {"-e", "-foo"}, {"x"}, {"-e", "--"}} {
			args := append(append([]string{"rg"}, prefix...), flag)
			t.Run(strings.Join(args, " "), func(t *testing.T) {
				if err := checkReadOnlyArgv(args); err == nil {
					t.Fatal("dangerous flag allowed")
				}
			})
		}
	}
}

func TestReadOnlyShellLineAllowed(t *testing.T) {
	for _, line := range []string{
		"git status",
		"git status || git diff", "git status && git diff",
		"git status | head -n 5 || git diff",
		"git status 2>&1 && git diff >/dev/null",
		"git status >/dev/null || git status 2>/dev/null",
		"git status 2>&1&&git diff",
		"git --no-pager log --oneline -n 5",
		"git version",
		"git --version",
		"git log -n 3 2>&1",
		"git diff --stat HEAD~1 | head -n 20",
		"git ls-files '*.go' | wc -l",
		"git check-ignore -v README.md",
		"git check-ignore -z --stdin",
		"git check-ignore --no-index foo",
		"find . -name '*.go' -type f | sort | uniq -c",
		"rg -g '*.go' 'func main' 2>/dev/null",
		"sed -n '10,40p' README.md",
		"sed -n '1,10p;20,30p' README.md",
		"sed -n '$p' README.md",
		"sort -r names.txt",
		"sort names.txt | uniq -c",
		"git log --diff-merges=first-parent -1",
		"git describe --tags --always",
		"git grep -n -e x",
		"file -b README.md",
		"ls -la >/dev/null",
		`echo "a b" 'c;d' e\;f`,
		"cat README.md | grep -n x | cut -d: -f1",
		"git log --no-textconv -1",
		"git log --no-ext-diff -1",
		"git log --oneline -n 6 -SshouldAutoInjectJSONFormat -- README.md",
		"git log -GFOO -- README.md",
		"git diff -SshouldAutoInjectJSONFormat -- README.md",
		"git tag",
		"git tag -l",
		"git tag --list",
		"git tag -l 'v0.55.*'",
		"git tag --list --sort=-creatordate 'v*'",
		"jq . file.json",
		"sha256sum README.md",
		"sha256sum -b README.md | cut -d' ' -f1",
		"sha512sum README.md",
		"sha1sum README.md",
		"md5sum README.md",
		"b2sum README.md",
		"cksum README.md",
		"shasum README.md",
	} {
		// The matrix does not depend on installed tools: a line whose
		// program is absent or non-native on this host is skipped.
		if segs, err := parseReadOnlyLine(line); err == nil {
			absent := ""
			for _, seg := range segs {
				resolved, lookErr := wsgit.LookPathEnv(seg.words[0].text, os.Environ())
				if lookErr != nil {
					absent = seg.words[0].text
				} else if ext := strings.ToLower(filepath.Ext(resolved)); goruntime.GOOS == "windows" && ext != ".exe" && ext != ".com" {
					absent = resolved + " is not a native executable on Windows"
				}
			}
			if absent != "" {
				t.Logf("skipped %q: unavailable program %s", line, absent)
				continue
			}
		}
		if _, err := readOnlyLine(t, line); err != nil {
			t.Errorf("%q refused: %v", line, err)
		}
	}
}

func TestReadOnlyShellLineRefused(t *testing.T) {
	for _, line := range []string{
		"touch x || git status", "touch x && git status",
		"|| git status", "git status ||", "&& git status", "git status &&",
		"git status || && git diff", "git status && | git diff", "git status | || git diff",
		"git status &&& git diff", "git status ||| git diff", "git status & git diff",
		"git status 2>&1&&&git diff", "git status 2>&1 & git diff",
		"touch x", "rm -rf x", "mv a b", "cp a b", "tee x", "awk '{print}'", "python3 -c 1", "go build ./...", "npm i", "vim x",
		"git status; touch x", "git status && touch x", "git status || touch x", "git status &", "git status\ntouch x", "git status & touch x",
		"echo $(touch x)", "echo `touch x`", "cat <(ls)", "cat >(tee x)", "echo $HOME", `echo "$HOME"`, `echo "$(ls)"`, "echo ${HOME}",
		"echo hi > x", "echo hi >> x", "echo hi 1>x", "echo hi &> x", "echo hi >&2", "ls 2>x", "cat <<EOF\nhi\nEOF", "cat < x", "cat <<< hi",
		"FOO=bar git status", "GIT_EXTERNAL_DIFF=x git diff", "(git status)", "{ git status; }", "git status |& cat", "| cat", "git status |",
		"git merge-tree", "git merge-tree HEAD~1 HEAD", "git merge-tree --write-tree HEAD~1 HEAD",
		"git -c core.pager=x log", "git -C other status", "git --version log", "git --config-env=a=b log", "git commit -m x", "git push", "git checkout x", "git config x y", "git status --output=x",
		"git tag v1.0", "git tag -d v1.0", "git tag -a v1.0 -m msg", "git tag -f v1.0", "git tag -l -d v1.0", "git tag -v v1.0", "git tag --verify v1.0",
		"git log --output=x", "git diff --output x", "git diff --ext-diff", "git diff --ext", "git log -Ofile", "git grep --open-files-in-pager=x y", "git grep -O y",
		"git log -O orderfile", "git log -Oorderfile", "git diff -Oorderfile", "git log -pOorderfile", "git grep -GFOO",
		"git show --textconv HEAD:x", "git cat-file --filters HEAD:x", "git cat-file --textconv HEAD:x", "git log --textconv", "git diff --out=x", "git log --o=x",
		"find . -exec rm {} +", "find . -execdir x", "find . -ok x", "find . -okdir x", "find . -delete", "find . -fprint x", "find . -fprintf x y", "find . -fls x",
		"sort -o x y", "sort --output=x", "sort -ro x", "sort --compress-program=sh", "sort --compress=sh", "uniq a b", "uniq -c a b", "sed -i s/a/b/ f", "sed -n -i p f",
		"sed s/a/b/ f", "sed -n 's/a/b/p' f", "sed -n '1w x' f", "sed -n 1p f -i", "sed -n -e '10,40p' f", "tree -o x", "tree -ao x", "file -C", "file --compile",
		"rg --pre sh x", "rg --pre-glob '*' x", "rg -z x", "rg --search-zip x", "rg -nz x",
		"git grep -nO less x", "git grep -inOless x", "git grep -nO", "git diff -nO x", "git log -mO", "file -p x", "file -bp x", "file --preserve-date x", "file --pres x",
		"uniq names.txt", "uniq -c names.txt", "uniq - out", "uniq -- a", "uniq -c -- a b", "uniq a -b",
		"git describe --dirty", "git describe --broken", "git describe --dir", "git describe --brok", "git describe --dirty=-x",
		"git log --remerge-diff", "git show --remerge-d", "git log --diff-merges=remerge", "git log --diff-merges=r", "git log --diff-merges remerge", "git log --diff-merges r", "git log --diff-m=remerge", "git log --diff-merges=rem",
		"sort -T /tmp x", "sort -rT/tmp x",
		"/bin/ls", "./ls", "../x/git status", "ls *", "ls ?", "ls [a]", "cat ~/x", "cat ~", "echo {a,b}", "echo a # b", "echo 'unterminated", `echo "unterminated`, `echo \`,
	} {
		if _, err := readOnlyLine(t, line); err == nil {
			t.Errorf("%q passed", line)
		} else if _, ok := err.(*ErrReadOnlyLaunch); !ok {
			t.Errorf("%q: error %T %v, want a read-only refusal", line, err, err)
		}
	}
	if _, err := ReadOnlyShellLaunch("w", "exec.shell", t.TempDir(), "", "ls", os.Environ(), map[string]string{"GIT_PAGER": "x"}); err == nil || !strings.Contains(err.Error(), "environment override") {
		t.Errorf("env overlay: %v", err)
	}
}

func TestReadOnlyShellRedirectionRefusalGuidance(t *testing.T) {
	_, err := readOnlyLine(t, "echo hi > x")
	if err == nil {
		t.Fatal("redirection passed")
	}
	if _, ok := err.(*ErrReadOnlyLaunch); !ok {
		t.Fatalf("redirection error %T %v, want a read-only refusal", err, err)
	}
	for _, want := range []string{
		"only 2>&1",
		"read-only exec cannot write files",
		"ws/fs.write",
		"ws/path.generate",
		"ws/path.write",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("redirection refusal %q missing %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "split into separate calls") {
		t.Errorf("redirection refusal retained misleading guidance: %v", err)
	}
}

func TestReadOnlyShellReserialization(t *testing.T) {
	environ := readOnlyEnvironment(os.Environ())
	git, err := wsgit.LookPathEnv("git", environ)
	if err != nil {
		t.Skip("git not on PATH")
	}
	head, err := wsgit.LookPathEnv("head", environ)
	if err != nil {
		t.Skip("head not on PATH")
	}
	conv := func(p string) string { return shQuote(strings.ReplaceAll(p, `\`, "/")) }
	// An apostrophe is refused on Windows; its quoting is checked elsewhere.
	word, wantWord := `'it'\''s'`, `'it'\''s'`
	if goruntime.GOOS == "windows" {
		word, wantWord = `'a b'`, `'a b'`
	}
	line := `git  log   "-n"  1 ` + word + ` 2>&1 | head -n 3 >/dev/null`
	launch, err := readOnlyLine(t, line)
	if err != nil {
		t.Fatal(err)
	}
	want := conv(git) + " 'log' '-n' '1' " + wantWord + " 2>&1 | " + conv(head) + " '-n' '3' >/dev/null"
	if got := launch.Argv[len(launch.Argv)-1]; got != want {
		t.Fatalf("launched line\n got %s\nwant %s", got, want)
	}
	if launch.Argv[len(launch.Argv)-2] != "-c" {
		t.Fatalf("argv = %q", launch.Argv)
	}
	if strings.Contains(launch.Argv[0], "bash") && launch.Argv[1] != "--noprofile" {
		t.Fatalf("bash without --noprofile --norc: %q", launch.Argv)
	}
	if launch.Command != line {
		t.Fatalf("display line = %q", launch.Command)
	}
	// A quoted glob stays one literal word; an unquoted one is refused.
	if l, err := readOnlyLine(t, `git ls-files '*.go'`); err != nil || !strings.HasSuffix(l.Argv[len(l.Argv)-1], " 'ls-files' '*.go'") {
		t.Fatalf("quoted glob = %v %v", l.Argv, err)
	}
	if _, err := readOnlyLine(t, `git ls-files *.go`); err == nil || !strings.Contains(err.Error(), "quote the pattern") {
		t.Fatalf("unquoted glob = %v", err)
	}
}

func TestReadOnlyExternalHelperOptions(t *testing.T) {
	for _, tc := range []struct {
		argv    []string
		refused bool
	}{
		{[]string{"rg", "--hostname-bin", "helper", "pattern"}, true},
		{[]string{"rg", "--hostname-bin=helper", "pattern"}, true},
		{[]string{"rg", "--pre", "helper", "pattern"}, true},
		{[]string{"rg", "--pre=helper", "pattern"}, true},
		{[]string{"rg", "--pre-glob", "*.txt", "pattern"}, true},
		{[]string{"rg", "--pre-glob=*.txt", "pattern"}, true},
		{[]string{"rg", "-z", "pattern"}, true},
		{[]string{"rg", "-nz", "pattern"}, true},
		{[]string{"rg", "-zn", "pattern"}, true},
		{[]string{"rg", "--search-zip", "pattern"}, true},
		{[]string{"rg", "--search-zip=true", "pattern"}, true},
		{[]string{"rg", "--no-config", "--no-pre", "--no-search-zip", "-n", "pattern"}, false},
		{[]string{"sha256sum", "README.md"}, false},
		{[]string{"sha256sum", "-b", "README.md"}, false},
		{[]string{"sha512sum", "-t", "README.md"}, false},
		{[]string{"sha1sum", "--tag", "README.md"}, false},
		{[]string{"md5sum", "-z", "README.md"}, false},
		{[]string{"b2sum", "-b", "README.md"}, false},
		{[]string{"cksum", "-a", "256", "README.md"}, false},
		{[]string{"shasum", "--tag", "README.md"}, false},
		{[]string{"diff", "-l", "old", "new"}, true},
		{[]string{"diff", "-ul", "old", "new"}, true},
		{[]string{"diff", "--paginate", "old", "new"}, true},
		{[]string{"diff", "--pagin", "old", "new"}, true},
		{[]string{"diff", "-u", "old", "new"}, false},
		{[]string{"file", "-z", "file.txt.gz"}, true},
		{[]string{"file", "-Z", "file.txt.gz"}, true},
		{[]string{"file", "-bSz", "file.txt.gz"}, true},
		{[]string{"file", "--uncompress", "file.txt.gz"}, true},
		{[]string{"file", "--uncompress-noreport", "file.txt.gz"}, true},
		{[]string{"file", "--uncompress-norep", "file.txt.gz"}, true},
		{[]string{"file", "-b", "file.txt.gz"}, false},
		{[]string{"tree", "-R", "."}, true},
		{[]string{"tree", "-aR", "."}, true},
		{[]string{"tree", "-L1R", "."}, true},
		{[]string{"tree", "-L1", "."}, false},
		{[]string{"git", "log", "--show-signature"}, true},
		{[]string{"git", "show", "--show-signat"}, true},
		{[]string{"git", "log", "--pretty=format:%GG"}, true},
		{[]string{"git", "show", "--format=%+GS"}, true},
		{[]string{"git", "rev-list", "--format=%-GK", "HEAD"}, true},
		{[]string{"git", "shortlog", "--group=format:% G?", "HEAD"}, true},
		{[]string{"git", "for-each-ref", "--format=%(signature)"}, true},
		{[]string{"git", "for-each-ref", "--format", "%(*signature:grade)"}, true},
		{[]string{"git", "for-each-ref", "--sort=signature:grade"}, true},
		{[]string{"git", "for-each-ref", "--sort", "-version:*signature"}, true},
		{[]string{"git", "diff", "--submodule=diff"}, true},
		{[]string{"git", "diff", "--submod=diff"}, true},
		{[]string{"git", "diff", "--submodule=log"}, false},
		{[]string{"git", "log", "--no-show-signature", "--format=%h %s"}, false},
		{[]string{"git", "log", "--", "literal%GG"}, false},
		{[]string{"git", "shortlog", "--group=format:%ae", "HEAD"}, false},
		{[]string{"git", "for-each-ref", "--sort=-version:refname", "--format=%(refname:short)"}, false},
	} {
		err := checkReadOnlyArgv(tc.argv)
		if tc.refused {
			if _, ok := err.(*ErrReadOnlyLaunch); !ok {
				t.Errorf("%q: got %v, want a read-only refusal", tc.argv, err)
			}
		} else if err != nil {
			t.Errorf("%q: got %v, want read-only admission", tc.argv, err)
		}
	}
}

func TestReadOnlyEnvironmentIsAllowlisted(t *testing.T) {
	in := []string{"PATH=/bin", "HOME=/h", "LC_ALL=C", "LANG=C", "BASH_ENV=/x", "ENV=/x", "GIT_EXTERNAL_DIFF=x", "GIT_PAGER=less", "PAGER=less", "LD_PRELOAD=x", "DYLD_INSERT_LIBRARIES=x", "WS_MCP_SESSION_TOKEN=t", "FOO=1", "GIT_CONFIG_COUNT=3", "GIT_CONFIG_KEY_0=core.pager", "GIT_CONFIG_VALUE_0=sh", "GIT_CONFIG_GLOBAL=/x", "RIPGREP_CONFIG_PATH=/x", "ripgrep_config_path=/y"}
	got := strings.Join(readOnlyEnvironment(in), "\n")
	for _, bad := range []string{"BASH_ENV", "ENV=", "GIT_EXTERNAL_DIFF", "less", "LD_PRELOAD", "DYLD_", "WS_MCP", "FOO", "core.pager", "GIT_CONFIG_COUNT=3", "GIT_CONFIG_GLOBAL", "RIPGREP_CONFIG_PATH", "ripgrep_config_path"} {
		if strings.Contains(got, bad) {
			t.Errorf("environment keeps %s:\n%s", bad, got)
		}
	}
	for _, want := range []string{"GIT_NO_LAZY_FETCH=1", "GIT_CONFIG_COUNT=2", "GIT_CONFIG_KEY_0=diff.autoRefreshIndex", "GIT_CONFIG_VALUE_0=false", "GIT_CONFIG_KEY_1=log.diffMerges", "GIT_CONFIG_VALUE_1=separate", "PATH=/bin", "HOME=/h", "LC_ALL=C", "LANG=C", "GIT_OPTIONAL_LOCKS=0", "GIT_PAGER=cat", "PAGER=cat"} {
		if !strings.Contains(got, want) {
			t.Errorf("environment lacks %s:\n%s", want, got)
		}
	}
}

func TestReadOnlyArgvLaunch(t *testing.T) {
	root := t.TempDir()
	for _, argv := range [][]string{{"touch", "x"}, {"git", "commit"}, {"git", "-c", "a=b", "log"}, {"/bin/ls"}, {"sed", "-i", "x"}, {"find", ".", "-delete"}, {"sh", "-c", "ls"}, {"rg", "--pre", "sh", "x"}} {
		if _, err := ReadOnlyArgvLaunch("w", "exec.run", root, root, argv, os.Environ(), nil); err == nil {
			t.Errorf("%q passed", argv)
		}
	}
	l, err := ReadOnlyArgvLaunch("w", "exec.run", root, root, []string{"git", "log", "-n", "1", "*.go"}, append(os.Environ(), "BASH_ENV=/x"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if want, _ := wsgit.LookPathEnv("git", l.Environ); l.Argv[0] != want || strings.Join(l.Argv[1:], " ") != "log -n 1 *.go" {
		t.Fatalf("argv = %q", l.Argv)
	}
	if strings.Contains(strings.Join(l.Environ, "\n"), "BASH_ENV") {
		t.Fatalf("environment keeps BASH_ENV")
	}
	if _, err := ReadOnlyArgvLaunch("w", "exec.run", root, root, []string{"ls"}, os.Environ(), map[string]string{"PATH": "/tmp"}); err == nil {
		t.Fatal("env override passed")
	}
}

func TestReadOnlyExecutableMustBeAbsoluteNative(t *testing.T) {
	if _, err := checkReadOnlyExecutable("git", "bin/git"); err == nil {
		t.Error("a relative executable passed")
	}
	if _, err := checkReadOnlyExecutable("git", "git"); err == nil {
		t.Error("a bare executable passed")
	}
	abs, _ := filepath.Abs("git")
	if goruntime.GOOS == "windows" {
		for _, name := range []string{`C:\x\git.bat`, `C:\x\git.cmd`, `C:\x\git`, `C:\x\git.ps1`} {
			if _, err := checkReadOnlyExecutable("git", name); err == nil {
				t.Errorf("%s passed", name)
			}
		}
		if _, err := checkReadOnlyExecutable("git", `C:\x\GIT.EXE`); err != nil {
			t.Error(err)
		}
		got := strings.Join(readOnlyEnvironment(os.Environ()), "\n")
		for _, want := range []string{"MSYS_NO_PATHCONV=1", "MSYS2_ARG_CONV_EXCL=*", "MSYS=noglob", "CYGWIN=noglob"} {
			if !strings.Contains(got, want) {
				t.Errorf("Windows environment lacks %s:\n%s", want, got)
			}
		}
	} else if _, err := checkReadOnlyExecutable("git", abs); err != nil {
		t.Error(err)
	}
	// A relative PATH entry resolves an allowlisted program to a relative
	// path, which the launch refuses for its absolute-path requirement.
	parent := t.TempDir()
	if err := os.Mkdir(filepath.Join(parent, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	name := "cat"
	if goruntime.GOOS == "windows" {
		name += ".exe"
	}
	if err := os.WriteFile(filepath.Join(parent, "bin", name), []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Skip(err)
	}
	if err := os.Chdir(parent); err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { _ = os.Chdir(wd) })
	relEnv := []string{"PATH=bin"}
	if found, err := wsgit.LookPathEnv("cat", relEnv); err != nil || filepath.IsAbs(found) {
		t.Fatalf("the fixture lookup = %q, %v; want a relative path", found, err)
	}
	for _, launch := range []func() error{
		func() error {
			_, err := ReadOnlyArgvLaunch("w", "exec.run", parent, parent, []string{"cat", "x"}, relEnv, nil)
			return err
		},
		func() error {
			_, err := ReadOnlyShellLaunch("w", "exec.shell", parent, "", "cat x", relEnv, nil)
			return err
		},
	} {
		if err := launch(); err == nil || !strings.Contains(err.Error(), "not an absolute path") {
			t.Errorf("a program found through a relative PATH entry: %v, want the absolute-path refusal", err)
		}
	}
}

func TestWindowsWordRefusal(t *testing.T) {
	for _, w := range []string{`say "hi"`, `"`, `a"b`, `@file`, `@`, "it's", "x'", "a\nb", "a\rb", "a\x00b", "a\x7fb", "a\x1bb", `e f\`, "e f\\\\", "a\tb\\"} {
		if err := windowsWordRefusal([]string{"echo", w}); err == nil {
			t.Errorf("%q passed", w)
		}
	}
	for _, w := range []string{`a\ b`, `a\`, "a b", "x@y", "a\tb", `C:\x`} {
		if err := windowsWordRefusal([]string{"echo", w}); err != nil {
			t.Errorf("%q refused: %v", w, err)
		}
	}
	// The double-quote refusal must name the MSYS re-parse and explain why
	// a script-level \" escape cannot carry a quote through, instead of
	// leaving the caller to guess at an unrelated syntax cause.
	err := windowsWordRefusal([]string{"echo", `a"b`})
	if err == nil {
		t.Fatal(`a"b passed`)
	}
	for _, want := range []string{"literal double quote", "MSYS runtime", "argument boundary", `\" escape cannot carry the quote through`, "use ws/fs.grep for literal text/code searches"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("double-quote refusal %q missing %q", err, want)
		}
	}
	atErr := windowsWordRefusal([]string{"echo", "@rsp"})
	if atErr == nil {
		t.Fatal("@rsp passed")
	}
	if !strings.Contains(atErr.Error(), "use ws/fs.grep for literal text/code searches") {
		t.Errorf("leading-at refusal %q missing ws/fs.grep remedy hint", atErr)
	}
	if goruntime.GOOS != "windows" {
		return
	}
	// Both builders apply it to every checked word.
	root := t.TempDir()
	if _, err := ReadOnlyArgvLaunch("w", "exec.run", root, root, []string{"echo", `a"b`}, os.Environ(), nil); err == nil {
		t.Error("exec.run: a word with a double quote passed")
	}
	if _, err := ReadOnlyArgvLaunch("w", "exec.run", root, root, []string{"echo", "@rsp"}, os.Environ(), nil); err == nil {
		t.Error("exec.run: a word starting with @ passed")
	}
	for _, line := range []string{`echo 'a"b'`, `echo "a\"b"`, `echo '@rsp'`, `echo 'e f\'`, `echo "it's"`, `echo 'it'\''s'`, "echo $'a\\nb'"} {
		if _, err := readOnlyLine(t, line); err == nil {
			t.Errorf("%s passed", line)
		}
	}
}

func TestReadOnlyQuoteRefusalWording(t *testing.T) {
	// An escaped quote inside a double-quoted string is a literal quote,
	// not a terminator; the refusal must say so instead of leaving the
	// caller to guess why balanced-looking quoting failed.
	_, err := parseReadOnlyLine(`echo "abc\"`)
	if err == nil || !strings.Contains(err.Error(), "unterminated double quote") || !strings.Contains(err.Error(), "literal quote") {
		t.Errorf("parse of an escaped closing quote = %v, want the clarified unterminated-double-quote refusal", err)
	}
}

// Windows' native sort.exe reads /O file as an output file (a write through a
// read-only launch) when System32 precedes Git's usr\bin on PATH. The policy
// decision is a pure argument check, so it runs here on every platform
// without starting sort.exe.
func TestWindowsSortRefusal(t *testing.T) {
	for _, args := range [][]string{
		{"/O", "out.txt"}, {"/o", "out.txt"}, {"/OUTPUT", "out.txt"}, {"/Output", "out.txt"}, {"/output:out.txt"},
		{"/Oout.txt"}, {"names.txt", "/O", "out.txt"}, {"/T", "tmp"}, {"/R", "/O", "x"}, {"/tmp/names.txt"},
	} {
		if err := windowsSortRefusal(args); err == nil {
			t.Errorf("sort %q passed", args)
		}
	}
	for _, args := range [][]string{{}, {"-r"}, {"-r", "names.txt"}, {"names.txt"}, {"a/o"}, {"C:/o.txt"}, {"-"}} {
		if err := windowsSortRefusal(args); err != nil {
			t.Errorf("sort %q refused: %v", args, err)
		}
	}
	if goruntime.GOOS != "windows" {
		return
	}
	// Both builders apply it to a sort launch on Windows.
	root := t.TempDir()
	if _, err := ReadOnlyArgvLaunch("w", "exec.run", root, root, []string{"sort", "/O", "out.txt"}, os.Environ(), nil); err == nil {
		t.Error("exec.run: sort /O passed")
	}
	if _, err := readOnlyLine(t, "sort /OUTPUT out.txt"); err == nil {
		t.Error("exec.shell: sort /OUTPUT passed")
	}
}

func TestReadOnlyGitAllowlistAndGuidance(t *testing.T) {
	for _, argv := range [][]string{
		{"git", "version"},
		{"git", "version", "--build-options"},
		{"git", "--no-pager", "version"},
		{"git", "--version"},
	} {
		if err := checkReadOnlyArgv(argv); err != nil {
			t.Errorf("%q refused: %v", argv, err)
		}
	}

	for _, argv := range [][]string{
		{"git", "check-ignore", "-v", "README.md"},
		{"git", "check-ignore", "-z", "--stdin"},
		{"git", "check-ignore", "--no-index", "foo"},
	} {
		if err := checkReadOnlyArgv(argv); err != nil {
			t.Errorf("%q refused: %v", argv, err)
		}
	}

	for _, argv := range [][]string{
		{"git", "merge-tree"},
		{"git", "merge-tree", "HEAD~1", "HEAD"},
		{"git", "merge-tree", "--write-tree", "HEAD~1", "HEAD"},
		{"git", "merge-tree", "HEAD~2", "HEAD~1", "HEAD"},
		{"git", "--no-optional-locks", "merge-tree", "--write-tree", "HEAD~1", "HEAD"},
		{"git", "--version", "log"},
		{"git", "--version", "--build-options"},
		{"git", "--no-pager", "--version"},
		{"git", "merge-tree", "--output=out.txt", "HEAD~1", "HEAD"},
		{"git", "check-ignore", "--output=x", "foo"},
	} {
		err := checkReadOnlyArgv(argv)
		if _, ok := err.(*ErrReadOnlyLaunch); !ok {
			t.Errorf("%q: got %v, want *ErrReadOnlyLaunch", argv, err)
		}
	}

	err := checkReadOnlyArgv([]string{"git", "-C", "subdir", "status"})
	if _, ok := err.(*ErrReadOnlyLaunch); !ok {
		t.Fatalf("git -C: got %v, want *ErrReadOnlyLaunch", err)
	}
	msg := err.Error()
	for _, want := range []string{"--no-pager", "--no-optional-locks", "cwd"} {
		if !strings.Contains(msg, want) {
			t.Errorf("git -C refusal message %q missing %q", msg, want)
		}
	}
	if strings.Contains(msg, "such as -c") {
		t.Errorf("git -C refusal message %q still contains misleading guidance", msg)
	}
}

func TestReadOnlyChecksumPrograms(t *testing.T) {
	for _, argv := range [][]string{
		{"sha256sum", "README.md"},
		{"sha512sum", "-b", "README.md"},
		{"sha1sum", "-t", "README.md"},
		{"md5sum", "--tag", "README.md"},
		{"b2sum", "-z", "README.md"},
		{"cksum", "-a", "256", "README.md"},
		{"shasum", "-c", "CHECKSUM"},
	} {
		if err := checkReadOnlyArgv(argv); err != nil {
			t.Errorf("%q refused: %v", argv, err)
		}
	}
}

func TestReadOnlyGitPickaxeAttachedValues(t *testing.T) {
	for _, argv := range [][]string{
		{"git", "log", "--oneline", "-n", "6", "-SshouldAutoInjectJSONFormat", "--", "README.md"},
		{"git", "log", "-GFOO", "--", "README.md"},
		{"git", "diff", "-SshouldAutoInjectJSONFormat", "--", "README.md"},
		{"git", "show", "-GFOO", "HEAD"},
	} {
		if err := checkReadOnlyArgv(argv); err != nil {
			t.Errorf("%q refused: %v", argv, err)
		}
	}
	for _, argv := range [][]string{
		{"git", "log", "-O", "orderfile"},
		{"git", "log", "-Oorderfile"},
		{"git", "diff", "-Oorderfile"},
		{"git", "log", "-pOorderfile"},
		{"git", "grep", "-GFOO"},
	} {
		err := checkReadOnlyArgv(argv)
		if _, ok := err.(*ErrReadOnlyLaunch); !ok {
			t.Errorf("%q: got %v, want a read-only refusal", argv, err)
		}
	}
}

func TestReadOnlyGitTagPolicy(t *testing.T) {
	for _, argv := range [][]string{
		{"git", "tag"},
		{"git", "tag", "-l"},
		{"git", "tag", "--list"},
		{"git", "tag", "-l", "v0.55.*"},
		{"git", "tag", "--list", "--sort=-creatordate", "v*"},
		{"git", "tag", "--list", "-n"},
		{"git", "tag", "--list", "--points-at", "HEAD"},
		{"git", "tag", "--list", "--contains", "HEAD"},
		{"git", "tag", "--list", "--no-contains", "HEAD"},
		{"git", "tag", "--list", "--merged", "HEAD", "--no-merged", "HEAD"},
		{"git", "tag", "--list", "--format=%(refname:short)"},
	} {
		if err := checkReadOnlyArgv(argv); err != nil {
			t.Errorf("%q refused: %v", argv, err)
		}
	}
	for _, argv := range [][]string{
		{"git", "tag", "v1.0"},
		{"git", "tag", "-d", "v1.0"},
		{"git", "tag", "-a", "v1.0", "-m", "msg"},
		{"git", "tag", "-f", "v1.0"},
		{"git", "tag", "-l", "-d", "v1.0"},
		{"git", "tag", "-v", "v1.0"},
		{"git", "tag", "--verify", "v1.0"},
		{"git", "tag", "--list", "--file=tags"},
		{"git", "tag", "--list", "--sort=signature"},
		{"git", "tag", "--list", "--unknown"},
		{"git", "tag", "--sort"},
		{"git", "tag", "--format"},
	} {
		err := checkReadOnlyArgv(argv)
		if _, ok := err.(*ErrReadOnlyLaunch); !ok {
			t.Errorf("%q: got %v, want a read-only refusal", argv, err)
		}
	}
}

func TestReadOnlyInspectionPolicy(t *testing.T) {
	for _, line := range []string{
		"git status\ngit log", "git status;git log",
		"git branch", "git branch -a -vv", "git branch --list 'feature/*'",
		"git branch -l -- feature", "git branch --show-current",
		"git branch --merged HEAD --no-contains HEAD --points-at HEAD",
		"git branch --sort=-refname --format='%(refname:short)'",
		"git branch --sort refname --format '%(refname:short)'",
		"git branch --abbrev=8 --color=never --column=never --omit-empty",
		"git worktree list", "git worktree list --porcelain -z",
		"git worktree list -v --verbose", "git show-ref", "git show-ref --verify refs/heads/main",
		"git check-ignore -v README.md", "git check-ignore --no-index foo",
		"sed -n '1p;2p' f", "sed -n '265,360p;595,645p' f", "sed -n '1p ; $p' f",
	} {
		if err := inspectionPolicy(line); err != nil {
			t.Errorf("%q: %v", line, err)
		}
	}
	refused := []string{
		"git status\ntouch x", "git status\r\ngit log",
		"git branch new", "git branch new HEAD", "git branch -a new", "git branch -- new",
		"git branch --merged HEAD new", "git branch --sort refname new",
		"git branch --format '%(signature)'", "git branch --sort=-signature",
		"git branch --format='%(signature:grade)'", "git branch --sort signature:grade",
		"git branch --list x; touch x", "git branch --list $(touch x)",
		"git branch --list x > out", "git branch --list --format", "git branch --sort",
		"git worktree", "git worktree list unexpected", "git worktree list --expire now",
		"git worktree list --output=x", "git worktree list --porcelain=x",
		"git check-ignore --output=x foo",
		"sed -n '1p;' f", "sed -n ';1p' f", "sed -n '1p;;2p' f",
		"sed -n '1p;w /tmp/out' f", "sed -n '1p;e id' f",
		"sed -n '1p;2s/a/b/p' f", "sed -n '1p;2d' f",
		"sed -n '1p' -e 'w out' f", "sed -n '1p' -f script f", "sed -ni '1p' f",
	}
	for _, action := range []string{"add", "remove", "prune", "move", "lock", "unlock", "repair", "unknown"} {
		refused = append(refused, "git worktree "+action)
	}
	for _, flag := range []string{
		"-d", "-D", "-m", "-M", "-c", "-C", "-f", "-u", "-t", "-ld", "-la", "-avd",
		"--delete", "--move", "--copy", "--force", "--set-upstream-to=x", "--unset-upstream",
		"--edit-description", "--track", "--no-track", "--create-reflog", "--recurse-submodules",
		"--unknown", "--lis", "--output=x", "--show-signature",
	} {
		refused = append(refused, "git branch --list "+flag+" x")
	}
	for _, command := range []string{"q", "r x", "i x", "a x", "c x", "y/a/b/", "="} {
		refused = append(refused, "sed -n '1p;2"+command+"' f")
	}
	for _, line := range refused {
		if inspectionPolicy(line) == nil {
			t.Errorf("unsafe line accepted: %q", line)
		}
	}
}

func inspectionPolicy(line string) error {
	segs, err := parseReadOnlyLine(line)
	if err != nil {
		return err
	}
	for _, seg := range segs {
		var argv []string
		for _, w := range seg.words {
			argv = append(argv, w.text)
		}
		if err := checkReadOnlyArgv(argv); err != nil {
			return err
		}
	}
	return nil
}

func TestReadOnlyShellBoundaryWhitespace(t *testing.T) {
	for _, line := range []string{"git status\n", "\r\ngit status\r\n", " \n git status\n\t"} {
		if _, err := readOnlyLine(t, line); err != nil {
			t.Errorf("%q: %v", line, err)
		}
	}
}

func TestReadOnlyShellBooleanReserialization(t *testing.T) {
	env := readOnlyEnvironment(os.Environ())
	git, err := resolveReadOnly("git", env)
	if err != nil {
		t.Fatal(err)
	}
	head, err := resolveReadOnly("head", env)
	if err != nil {
		t.Fatal(err)
	}
	g := shQuote(filepath.ToSlash(git))
	h := shQuote(filepath.ToSlash(head))
	for _, tc := range []struct {
		line, want string
		programs   []string
	}{
		{"git status;git diff", g + " 'status' ; " + g + " 'diff'", []string{"git", "git"}},
		{" \ngit status\ngit diff\n\n ", g + " 'status' ; " + g + " 'diff'", []string{"git", "git"}},
		{"git status 2>&1;git diff | head -n 1", g + " 'status' 2>&1 ; " + g + " 'diff' | " + h + " '-n' '1'", []string{"git", "git", "head"}},
		{"git log -- 'a;b'\ngit diff", g + " 'log' '--' 'a;b' ; " + g + " 'diff'", []string{"git", "git"}},
		{"git status||git diff", g + " 'status' || " + g + " 'diff'", []string{"git", "git"}},
		{"git status&&git diff", g + " 'status' && " + g + " 'diff'", []string{"git", "git"}},
		{"git status | head -n 5 || git diff && git status", g + " 'status' | " + h + " '-n' '5' || " + g + " 'diff' && " + g + " 'status'", []string{"git", "head", "git", "git"}},
		{"git status 2>&1 && git diff >/dev/null", g + " 'status' 2>&1 && " + g + " 'diff' >/dev/null", []string{"git", "git"}},
		{"git status 2>&1&&git diff", g + " 'status' 2>&1 && " + g + " 'diff'", []string{"git", "git"}},
		{"git status >/dev/null || git status 2>/dev/null", g + " 'status' >/dev/null || " + g + " 'status' 2>/dev/null", []string{"git", "git"}},
	} {
		t.Run(tc.line, func(t *testing.T) {
			launch, err := readOnlyLine(t, tc.line)
			if err != nil {
				t.Fatal(err)
			}
			if got := launch.Argv[len(launch.Argv)-1]; got != tc.want {
				t.Errorf("line = %q, want %q", got, tc.want)
			}
			if strings.Join(launch.requestedPrograms, ",") != strings.Join(tc.programs, ",") {
				t.Errorf("programs = %q, want %q", launch.requestedPrograms, tc.programs)
			}
		})
	}
}

func TestReadOnlyControlOperatorHints(t *testing.T) {
	for _, cmd := range []string{"git log &", "git log |& cat"} {
		_, err := parseReadOnlyLine(cmd)
		if err == nil || !strings.Contains(err.Error(), "split into separate calls") {
			t.Fatalf("%q: %v", cmd, err)
		}
	}
	if _, err := parseReadOnlyLine("(git status)"); err == nil || !strings.Contains(err.Error(), "quote it to pass it literally") {
		t.Fatalf("parenthesis quoting hint: %v", err)
	}
}

func TestReadOnlySedScriptHint(t *testing.T) {
	// A semicolon-separated multi-range print script in one quoted word is
	// allowed; the refusal must teach that shape and the -e prohibition
	// instead of leaving agents to guess at unsupported multi-range scripts.
	if err := checkReadOnlyArgv([]string{"sed", "-n", "1,10p;20,30p", "f"}); err != nil {
		t.Fatalf("multi-range script refused: %v", err)
	}
	err := checkReadOnlyArgv([]string{"sed", "-n", "-e", "10,40p", "f"})
	if err == nil {
		t.Fatal("sed -n -e passed")
	}
	for _, want := range []string{"'1,10p;20,30p'", "do not use -e"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("sed refusal %q missing %q", err, want)
		}
	}
}

const wantReadOnlyProgramsHint = "b2sum, basename, cat, cksum, cmp, comm, cut, diff, dirname, du, echo, file, find, git, grep, head, jq, ls, md5sum, nl, pwd, realpath, rg, sed, sha1sum, sha256sum, sha512sum, shasum, sort, stat, tail, tr, tree, uniq, wc, which"

func TestReadOnlyDisallowedProgramAllowlistHint(t *testing.T) {
	err := checkReadOnlyArgv([]string{"awk", "{print}"})
	if err == nil {
		t.Fatal("awk passed")
	}
	for _, want := range []string{
		`program "awk" is not an allowed read command`,
		"(allowed: " + wantReadOnlyProgramsHint + ")",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("awk refusal %q missing %q", err, want)
		}
	}
}

func TestReadOnlyCdCwdHint(t *testing.T) {
	for _, line := range []string{"cd subdir", "cd subdir && git log"} {
		_, err := readOnlyLine(t, line)
		if err == nil {
			t.Fatalf("%q passed", line)
		}
		if _, ok := err.(*ErrReadOnlyLaunch); !ok {
			t.Fatalf("%q: error %T %v, want a read-only refusal", line, err, err)
		}
		for _, want := range []string{`program "cd" is not an allowed read command`, "(allowed: " + wantReadOnlyProgramsHint + ")", "cwd"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%q refusal message %q missing %q", line, err, want)
			}
		}
	}
	_, err := readOnlyLine(t, "touch x")
	if err == nil {
		t.Fatal("touch x passed")
	}
	if _, ok := err.(*ErrReadOnlyLaunch); !ok {
		t.Fatalf("touch x: error %T %v, want a read-only refusal", err, err)
	}
	if msg := err.Error(); !strings.Contains(msg, `program "touch" is not an allowed read command`) || strings.Contains(msg, "cwd") {
		t.Errorf("touch refusal message %q lacks the standard message or carries the cd hint", msg)
	}
}

func TestReadOnlyListBoundaries(t *testing.T) {
	for _, line := range []string{";git status", "git status;", "git status;;git diff", "git status; && git diff", "git status\n\ngit diff", "git status;\ngit diff", "git status\n# comment\ngit diff", "git status\r\ngit diff", "\n", "git status;touch x", "git status\nls *", "git status\ncat >out", "git status\nmissing-program"} {
		if _, err := readOnlyLine(t, line); err == nil {
			t.Errorf("%q passed", line)
		}
	}
	for _, line := range []string{"ls *", "ls ?", "ls [a]", "cat >out", "git status &"} {
		_, err := parseReadOnlyLine(line)
		if err == nil {
			t.Fatalf("%q passed", line)
		}
		if strings.Contains(err.Error(), "put the change") {
			t.Errorf("write-tone diagnostic: %v", err)
		}
	}
	for _, w := range []string{"a\nb", "a\rb", "a\x01b"} {
		if err := windowsWordRefusal([]string{"echo", w}); err == nil {
			t.Errorf("Windows control word %q passed", w)
		}
	}
}

func TestReadOnlyProbeHint(t *testing.T) {
	err := checkReadOnlyArgv([]string{"df", "-h"})
	if err == nil || !strings.Contains(err.Error(), "agent.grant extra_commands") {
		t.Fatalf("df refusal: %v", err)
	}
	root := t.TempDir()
	_, err = ReadOnlyShellLaunch("w", "exec.shell", root, t.TempDir(), "pwd", os.Environ(), nil)
	if err == nil || !strings.Contains(err.Error(), "agent.grant extra_paths") {
		t.Fatalf("cwd refusal: %v", err)
	}
}

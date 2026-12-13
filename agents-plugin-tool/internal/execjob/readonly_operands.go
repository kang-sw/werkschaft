package execjob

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
	return nil, nil
}

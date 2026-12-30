package wsfspipe

import (
	"context"
	"errors"
	"io"

	"mvdan.cc/sh/v3/interp"
)

// Bindings are installed only during package initialization. Run copies them;
// neither extensions nor command implementations can mutate an invocation table.
var coreBuiltins = map[string]ExtensionBuiltin{"cat": catBuiltin}

// InterpreterExtensions returns fresh bindings for the read-only interpreters.
// Run snapshots them alongside the core commands for each pipeline and xargs.
func InterpreterExtensions() map[string]ExtensionBuiltin {
	return map[string]ExtensionBuiltin{
		"awk": awkBuiltin,
		"jq":  jqBuiltin,
		"sed": sedBuiltin,
	}
}

func reservedCore(name string) bool {
	switch name {
	case "cat", "head", "tail", "wc", "sort", "uniq", "cut", "tr",
		"grep", "find", "ls", "stat", "basename", "dirname", "diff", "xargs":
		return true
	}
	return false
}

func shellCommand(name string) bool {
	switch name {
	case "echo", "printf", "true", "false", "pwd", "cd", "test", "[":
		return true
	}
	return false
}

// registerCoreBuiltin is an init-only seam for command-group leaves.
func registerCoreBuiltin(name string, fn ExtensionBuiltin) {
	if !reservedCore(name) || fn == nil || coreBuiltins[name] != nil {
		panic("invalid pipeline core registration")
	}
	coreBuiltins[name] = fn
}

type commandTable map[string]ExtensionBuiltin
type commandTableKey struct{}
type literalDispatchKey struct{}

func snapshotCommands(extensions map[string]ExtensionBuiltin) (commandTable, error) {
	table := make(commandTable, len(coreBuiltins)+len(extensions))
	for name, fn := range coreBuiltins {
		table[name] = fn
	}
	for name, fn := range extensions {
		if !commandName(name) || reservedCore(name) || forbiddenShellCommand(name) || shellCommand(name) || fn == nil {
			return nil, errors.New("invalid pipeline extension registration")
		}
		table[name] = fn
	}
	return table, nil
}

func commandName(name string) bool {
	if len(name) == 0 || len(name) > 64 || name[0] < 'a' || name[0] > 'z' {
		return false
	}
	for _, c := range name {
		if c != '-' && c != '_' && (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			return false
		}
	}
	return true
}

func (t commandTable) accepts(name string) bool {
	return shellCommand(name) || t[name] != nil
}

// dispatchLiteral re-enters exactly the caller's trusted table. xargs must use
// parseXargs and retain the AST-admitted literal target; it never parses shell
// text or resolves PATH. Nested dispatch cannot invoke xargs or dispatch again.
func dispatchLiteral(ctx context.Context, vfs VFS, stdin io.Reader, stdout, stderr io.Writer, budget Budget, argv, env []string) (int, error) {
	if err := checkArgumentBounds(argv); err != nil {
		return 2, err
	}
	table, ok := ctx.Value(commandTableKey{}).(commandTable)
	if !ok || len(argv) == 0 || argv[0] == "xargs" || ctx.Value(literalDispatchKey{}) != nil || !table.accepts(argv[0]) {
		return 2, errors.New("invalid literal pipeline target")
	}
	ctx = context.WithValue(ctx, literalDispatchKey{}, true)
	if shellCommand(argv[0]) {
		if argv[0] == "cd" {
			return 2, errors.New("xargs target cannot change directory")
		}
		_, status, err := runPlumbing(ctx, vfs, stdout, stderr, argv, env)
		return status, err
	}
	return table[argv[0]](ctx, vfs, stdin, stdout, stderr, budget, append([]string(nil), argv...), append([]string(nil), env...))
}

type xargsOptions struct {
	Zero         bool
	MaxArgs      int
	NoRunIfEmpty bool
	Args         []string // includes the literal target, default echo
}

// parseXargs is shared by admission and the xargs command leaf. argv includes
// xargs. Options end at the target or --; counts and invocation work are bounded.
func parseXargs(argv []string) (xargsOptions, error) {
	opts := xargsOptions{MaxArgs: 256}
	at, err := xargsTarget(argv, &opts)
	if err != nil {
		return opts, err
	}
	if at == len(argv) {
		opts.Args = []string{"echo"}
	} else {
		opts.Args = append([]string(nil), argv[at:]...)
	}
	return opts, nil
}

func xargsTarget(argv []string, opts *xargsOptions) (int, error) {
	if len(argv) == 0 || argv[0] != "xargs" {
		return 0, errors.New("invalid xargs arguments")
	}
	for at := 1; at < len(argv); at++ {
		arg := argv[at]
		switch {
		case arg == "--":
			return at + 1, nil
		case arg == "-0":
			opts.Zero = true
		case arg == "-r":
			opts.NoRunIfEmpty = true
		case arg == "-n":
			at++
			if at == len(argv) {
				return 0, errors.New("xargs -n requires a count")
			}
			n, err := boundedDecimal(argv[at], maxArguments)
			if err != nil || n == 0 {
				return 0, errors.New("invalid xargs count")
			}
			opts.MaxArgs = n
		case len(arg) > 2 && arg[:2] == "-n":
			n, err := boundedDecimal(arg[2:], maxArguments)
			if err != nil || n == 0 {
				return 0, errors.New("invalid xargs count")
			}
			opts.MaxArgs = n
		case len(arg) > 0 && arg[0] == '-':
			return 0, errors.New("unsupported xargs option")
		default:
			return at, nil
		}
	}
	return len(argv), nil
}

func boundedDecimal(raw string, limit int) (int, error) {
	if len(raw) == 0 {
		return 0, errors.New("integer required")
	}
	n := 0
	for _, c := range raw {
		if c < '0' || c > '9' || n > (limit-int(c-'0'))/10 {
			return 0, errors.New("integer exceeds limit")
		}
		n = n*10 + int(c-'0')
	}
	if n > limit {
		return 0, errors.New("integer exceeds limit")
	}
	return n, nil
}

func forbiddenShellCommand(name string) bool {
	if interp.IsBuiltin(name) {
		return true
	}
	switch name {
	case "enable", "ulimit", "kill", "jobs", "coproc", "select",
		"sh", "bash", "dash", "zsh", "cmd", "powershell", "pwsh":
		return true
	}
	return false
}

func checkArgumentBounds(argv []string) error {
	if len(argv) == 0 || len(argv) > maxArguments {
		return errors.New("pipeline arguments exceed count limit")
	}
	size := 0
	for _, arg := range argv {
		size += len(arg)
		if len(arg) > maxWordBytes || size > maxExpandedBytes {
			return errors.New("pipeline arguments exceed byte limit")
		}
	}
	return nil
}

package wsfspipe

import (
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"
)

var _ ExtensionBuiltin = sedBuiltin

// sedBuiltin is intentionally unregistered until integration. Its parser admits
// only inline, read-only commands. Records/pattern spaces exclude their framing
// LF and are capped at 4 MiB; even legitimate over-cap inputs are rejected.
// Command visits and substitution matches share 100,000 instructions across all
// operands. Regex programs and cumulative NFA work have additional fixed bounds.
func sedBuiltin(ctx context.Context, vfs VFS, stdin io.Reader, stdout, stderr io.Writer, budget Budget, argv, env []string) (int, error) {
	if err := ctx.Err(); err != nil {
		return sedFinish(ctx, budget, err)
	}
	if len(argv) == 0 {
		return 2, errSedSyntax
	}
	opts, args, err := textOptions(argv[1:], "nEr", "e")
	if err != nil {
		return 2, errors.New("sed unsupported read-only option (including -i/-f); supported options: -n -e -E -r")
	}
	quiet, extended := false, false
	var scripts []string
	scriptBytes := 0
	for _, opt := range opts {
		switch opt.flag {
		case 'n':
			quiet = true
		case 'E', 'r':
			extended = true
		case 'e':
			if len(opt.value) > sedSpaceLimit-scriptBytes {
				return 1, textLimit(budget, "sed_pattern_limit")
			}
			scriptBytes += len(opt.value)
			scripts = append(scripts, opt.value)
		}
	}
	if len(scripts) == 0 {
		if len(args) == 0 {
			return 2, errors.New("sed requires an inline script")
		}
		scripts = append(scripts, args[0])
		args = args[1:]
		scriptBytes = len(scripts[0])
	}
	if scriptBytes > sedSpaceLimit || len(scripts)-1 > sedSpaceLimit-scriptBytes {
		return 1, textLimit(budget, "sed_pattern_limit")
	}
	parser := sedParser{ctx: ctx, budget: budget, script: strings.Join(scripts, "\n"), extended: extended}
	commands, err := parser.commands()
	if err != nil {
		return sedFinish(ctx, budget, err)
	}
	if len(args) == 0 {
		args = []string{"-"}
	}
	input := sedInput{ctx: ctx, vfs: vfs, stdin: stdin, budget: budget, paths: args, meter: textReader{ctx: ctx, budget: budget}}
	for _, cmd := range commands {
		if cmd.op == 'q' {
			input.precise = true
		}
	}
	run := sedRun{ctx: ctx, budget: budget, input: &input, stdout: stdout, quiet: quiet, commands: commands}
	run.matcher.run = &run
	err = run.execute()
	closeErr := input.close()
	if err == nil {
		err = closeErr
	}
	return sedFinish(ctx, budget, err)
}

func sedFinish(ctx context.Context, budget Budget, err error) (int, error) {
	if ctx.Err() != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			budget.Fail(reasonTimeout)
		} else {
			budget.Fail(reasonCancelled)
		}
		if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			err = errors.New("sed cancelled")
		}
	}
	if err != nil {
		return 1, err
	}
	return 0, nil
}

type sedRun struct {
	ctx                context.Context
	budget             Budget
	input              *sedInput
	stdout             io.Writer
	quiet              bool
	commands           []sedCommand
	instructions, work int
	lastRegex          *sedRegex
	matcher            sedMatcher
	body               string
	terminated         bool
}

func (r *sedRun) instruction() error {
	if err := r.ctx.Err(); err != nil {
		return err
	}
	if r.instructions == sedInstructionLimit {
		return textLimit(r.budget, "sed_instruction_limit")
	}
	r.instructions++
	return nil
}

func (r *sedRun) regex(re *sedRegex) (*sedRegex, error) {
	if re != nil {
		r.lastRegex = re
	}
	if r.lastRegex == nil {
		return nil, errors.New("sed empty expression has no previous expression")
	}
	return r.lastRegex, nil
}

func (r *sedRun) address(address *sedAddress) (bool, error) {
	if address.last {
		return r.input.last()
	}
	if !address.isRegex {
		return r.input.number == address.number, nil
	}
	re, err := r.regex(address.regex)
	if err != nil {
		return false, err
	}
	_, hit, err := r.matcher.find(re, r.body, 0)
	return hit, err
}

func (r *sedRun) selected(cmd *sedCommand) (bool, error) {
	hit := true
	if cmd.first != nil {
		var err error
		if cmd.second == nil {
			hit, err = r.address(cmd.first)
		} else {
			opened := false
			if !cmd.active && !cmd.done {
				if cmd.first.number > 0 {
					hit = r.input.number >= cmd.first.number
				} else {
					hit, err = r.address(cmd.first)
				}
				if err != nil {
					return false, err
				}
				cmd.active = hit
				opened = hit
			}
			hit = cmd.active
			if hit && (!opened || !cmd.second.isRegex) {
				end := false
				if cmd.second.number > 0 {
					end = r.input.number >= cmd.second.number
					// n may jump past an endpoint without evaluating this command.
					// An already active range excludes that later record; a fresh
					// range includes it only when its first address matches there.
					if r.input.number > cmd.second.number {
						hit = opened && (cmd.first.number == 0 || cmd.first.number == r.input.number)
					}
				} else {
					end, err = r.address(cmd.second)
				}
				if end {
					cmd.active = false
					cmd.done = cmd.first.number > 0 || cmd.first.last
				}
			}
		}
		if err != nil {
			return false, err
		}
	}
	if cmd.negate {
		hit = !hit
	}
	return hit, nil
}

func (r *sedRun) write(text string) error {
	err := textWrite(r.ctx, r.stdout, text)
	if err == nil || errors.Is(err, io.ErrClosedPipe) {
		return err
	}
	if r.ctx.Err() != nil {
		return r.ctx.Err()
	}
	return errors.New("sed output write failed")
}

func (r *sedRun) print() error {
	if err := r.write(r.body); err != nil {
		return err
	}
	if r.terminated {
		return r.write("\n")
	}
	return nil
}

func (r *sedRun) execute() error {
	for {
		body, terminated, err := r.input.next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		r.body, r.terminated = body, terminated
		deleted := false
		if len(r.commands) == 0 {
			if err := r.instruction(); err != nil {
				return err
			}
		}
		for i := range r.commands {
			if err := r.instruction(); err != nil {
				return err
			}
			cmd := &r.commands[i]
			hit, err := r.selected(cmd)
			if err != nil {
				return err
			}
			if !hit {
				continue
			}
			switch cmd.op {
			case 'p':
				err = r.print()
			case 'd':
				deleted = true
			case 'q':
				if !r.quiet {
					return r.print()
				}
				return nil
			case '=':
				err = r.write(strconv.Itoa(r.input.number) + "\n")
			case 'n':
				if !r.quiet {
					if err := r.print(); err != nil {
						return err
					}
				}
				r.body, r.terminated, err = r.input.next()
				if err == io.EOF {
					return nil
				}
			case 's':
				var changed bool
				r.body, changed, err = r.substitute(cmd)
				if err == nil && changed && cmd.print {
					err = r.print()
				}
			case 'y':
				r.body, err = r.translate(cmd)
			}
			if err != nil {
				return err
			}
			if deleted {
				break
			}
		}
		if !deleted && !r.quiet {
			if err := r.print(); err != nil {
				return err
			}
		}
	}
}

func (r *sedRun) substitute(cmd *sedCommand) (string, bool, error) {
	re, err := r.regex(cmd.re)
	if err != nil {
		return "", false, err
	}
	for _, piece := range cmd.replacement {
		if piece.group > re.groups {
			return "", false, errSedSyntax
		}
	}
	var out strings.Builder
	position, copied, count, previousEnd := 0, 0, 0, -1
	changed := false
	for position <= len(r.body) {
		capture, hit, err := r.matcher.find(re, r.body, position)
		if err != nil {
			return "", false, err
		}
		if !hit {
			break
		}
		if err := r.instruction(); err != nil {
			return "", false, err
		}
		begin, end := capture[0], capture[1]
		if begin == end && end == previousEnd {
			if end == len(r.body) {
				break
			}
			_, width := sedRuneAt(r.body, end)
			position = end + width
			continue
		}
		previousEnd = end
		count++
		if count >= max(1, cmd.occurrence) {
			expanded := 0
			for _, piece := range cmd.replacement {
				if err := r.ctx.Err(); err != nil {
					return "", false, err
				}
				length := len(piece.text)
				if piece.group >= 0 {
					left, right := capture[2*piece.group], capture[2*piece.group+1]
					length = 0
					if left >= 0 && right >= left {
						length = right - left
					}
				}
				if length > sedSpaceLimit-expanded {
					return "", false, textLimit(r.budget, "sed_pattern_limit")
				}
				expanded += length
			}
			// Include the untouched tail in the check before any growth allocation.
			if expanded > sedSpaceLimit-out.Len()-(begin-copied)-(len(r.body)-end) {
				return "", false, textLimit(r.budget, "sed_pattern_limit")
			}
			out.WriteString(r.body[copied:begin])
			for _, piece := range cmd.replacement {
				if err := r.ctx.Err(); err != nil {
					return "", false, err
				}
				if piece.group < 0 {
					out.WriteString(piece.text)
				} else {
					left, right := capture[2*piece.group], capture[2*piece.group+1]
					if left >= 0 && right >= left {
						out.WriteString(r.body[left:right])
					}
				}
			}
			copied = end
			changed = true
			if !cmd.global {
				break
			}
		}
		position = end
		if begin == end {
			if end == len(r.body) {
				break
			}
			_, width := sedRuneAt(r.body, end)
			position += width
		}
	}
	if !changed {
		return r.body, false, nil
	}
	out.WriteString(r.body[copied:])
	return out.String(), true, nil
}

func (r *sedRun) translate(cmd *sedCommand) (string, error) {
	size := 0
	for at := 0; at < len(r.body); {
		if err := r.ctx.Err(); err != nil {
			return "", err
		}
		value, width := utf8.DecodeRuneInString(r.body[at:])
		length := width
		if to, ok := cmd.translate[value]; ok {
			length = utf8.RuneLen(to)
		}
		if length > sedSpaceLimit-size {
			return "", textLimit(r.budget, "sed_pattern_limit")
		}
		size += length
		at += width
	}
	if err := r.ctx.Err(); err != nil {
		return "", err
	}
	var out strings.Builder
	out.Grow(size)
	for at := 0; at < len(r.body); {
		if err := r.ctx.Err(); err != nil {
			return "", err
		}
		value, width := utf8.DecodeRuneInString(r.body[at:])
		if to, ok := cmd.translate[value]; ok {
			out.WriteRune(to)
		} else {
			out.WriteString(r.body[at : at+width])
		}
		at += width
	}
	return out.String(), nil
}

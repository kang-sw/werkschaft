package wsfspipe

import (
	"regexp/syntax"
	"unicode/utf8"
)

type sedRegex struct {
	program *syntax.Prog
	groups  int
}

type sedThread struct {
	pc      uint32
	capture [20]int
}

type sedQueue struct {
	threads []sedThread
	seen    []uint32
	epoch   uint32
}

func (q *sedQueue) reset(size int) {
	q.threads = q.threads[:0]
	if len(q.seen) < size {
		q.seen = make([]uint32, size)
	}
	q.epoch++
}

// sedMatcher is a Thompson NFA over the entire pattern space. Search positions
// are offsets into that space, so ^/$ and word boundaries never restart on a
// suffix. Two reusable queues retain at most one thread per program instruction
// and nine captures per thread, rather than an array of every input match.
// Every epsilon and rune transition shares a cumulative work budget, including
// failed searches and pathological empty alternatives across all operands.
type sedMatcher struct {
	run    *sedRun
	queues [2]sedQueue
}

func (m *sedMatcher) tick() error {
	if m.run.work == sedWorkLimit {
		return textLimit(m.run.budget, "sed_instruction_limit")
	}
	m.run.work++
	if m.run.work&1023 == 0 {
		return m.run.ctx.Err()
	}
	return nil
}

func (m *sedMatcher) add(q *sedQueue, re *sedRegex, pc uint32, position int, condition syntax.EmptyOp, captures [20]int) error {
	if err := m.tick(); err != nil {
		return err
	}
	if pc == 0 || q.seen[pc] == q.epoch {
		return nil
	}
	q.seen[pc] = q.epoch
	inst := &re.program.Inst[pc]
	switch inst.Op {
	case syntax.InstFail:
		return nil
	case syntax.InstAlt, syntax.InstAltMatch:
		if err := m.add(q, re, inst.Out, position, condition, captures); err != nil {
			return err
		}
		return m.add(q, re, inst.Arg, position, condition, captures)
	case syntax.InstCapture:
		if inst.Arg < uint32(len(captures)) {
			captures[inst.Arg] = position
		}
		return m.add(q, re, inst.Out, position, condition, captures)
	case syntax.InstEmptyWidth:
		if syntax.EmptyOp(inst.Arg)&condition != syntax.EmptyOp(inst.Arg) {
			return nil
		}
		return m.add(q, re, inst.Out, position, condition, captures)
	case syntax.InstNop:
		return m.add(q, re, inst.Out, position, condition, captures)
	default:
		q.threads = append(q.threads, sedThread{pc: pc, capture: captures})
		return nil
	}
}

func sedRuneAt(text string, at int) (rune, int) {
	if at == len(text) {
		return -1, 0
	}
	return utf8.DecodeRuneInString(text[at:])
}

func sedCondition(text string, at int) syntax.EmptyOp {
	before := rune(-1)
	if at > 0 {
		before, _ = utf8.DecodeLastRuneInString(text[:at])
	}
	after, _ := sedRuneAt(text, at)
	return syntax.EmptyOpContext(before, after)
}

func (m *sedMatcher) find(re *sedRegex, text string, start int) ([20]int, bool, error) {
	var captures, best [20]int
	for i := range captures {
		captures[i] = -1
	}
	if err := m.run.ctx.Err(); err != nil {
		return best, false, err
	}
	current, next := &m.queues[0], &m.queues[1]
	current.reset(len(re.program.Inst))
	next.reset(len(re.program.Inst))
	matched := false
	for position := start; ; {
		if !matched {
			captures[0] = position
			if err := m.add(current, re, uint32(re.program.Start), position, sedCondition(text, position), captures); err != nil {
				return best, false, err
			}
		}
		r, width := sedRuneAt(text, position)
		condition := sedCondition(text, position+width)
		for _, thread := range current.threads {
			if err := m.tick(); err != nil {
				return best, false, err
			}
			if matched && thread.capture[0] > best[0] {
				continue
			}
			inst := &re.program.Inst[thread.pc]
			if inst.Op == syntax.InstMatch {
				if !matched || thread.capture[0] < best[0] || (thread.capture[0] == best[0] && position > best[1]) {
					best = thread.capture
					best[1] = position
				}
				matched = true
				continue
			}
			if width == 0 {
				continue
			}
			hit := false
			switch inst.Op {
			case syntax.InstRune, syntax.InstRune1:
				hit = inst.MatchRune(r)
			case syntax.InstRuneAny:
				hit = true
			case syntax.InstRuneAnyNotNL:
				hit = r != '\n'
			}
			if hit {
				if err := m.add(next, re, inst.Out, position+width, condition, thread.capture); err != nil {
					return best, false, err
				}
			}
		}
		if width == 0 || (matched && len(next.threads) == 0) {
			return best, matched, nil
		}
		position += width
		current, next = next, current
		next.reset(len(re.program.Inst))
	}
}

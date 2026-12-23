package wsdashboard

import (
	"regexp/syntax"
	"slices"
	"strings"
	"unicode/utf8"
)

// eachLineMatch calls emit with the nonempty matches on one stored line,
// in order, as byte offsets, until emit returns true. A stored seam separates
// the windows for consumption while assertions can still see their neighbours.
func (s auditSearch) eachLineMatch(line string, seam int, emit func(start, end int) bool) {
	if seam < 0 {
		s.eachWindowMatch(line, 0, len(line), emit)
		return
	}
	if !s.eachWindowMatch(line, 0, seam, emit) {
		s.eachWindowMatch(line, seam, len(line), emit)
	}
}

// eachWindowMatch reports whether emit stopped the scan.
func (s auditSearch) eachWindowMatch(line string, lo, hi int, emit func(start, end int) bool) bool {
	if s.spanScan == nil {
		if s.lit == "" {
			return false
		}
		for at := lo; at < hi; {
			i := strings.Index(line[at:hi], s.lit)
			if i < 0 {
				return false
			}
			start := at + i
			at = start + len(s.lit)
			if emit(start, at) {
				return true
			}
		}
		return false
	}
	scan := s.spanScan
	scan.text, scan.left, scan.right = line[lo:hi], -1, -1
	defer scan.reset()
	if s.seamed != nil {
		if lo > 0 {
			scan.left = rune(seamSentinels[sentinelKind(line, lo-1)][0])
		}
		if hi < len(line) {
			scan.right = rune(seamSentinels[sentinelKind(line, hi)][0])
		}
	}
	for start := 0; start < len(scan.text); {
		scan.releaseBefore(start / 64)
		end := scan.findAt(start)
		if end > start {
			if emit(lo+start, lo+end) {
				return true
			}
			start = end
		} else {
			// Both a miss and an empty match advance by one rune.
			_, width := utf8.DecodeRuneInString(scan.text[start:])
			start += width
		}
	}
	return false
}

type spanScan struct {
	prog        *syntax.Prog
	text        string
	left, right rune // assertion context outside text, never consumed

	// One word per reached instruction for every 64 bytes of lookahead.
	// Keep a spare page for the next line or the next step of a short scan.
	pages    []map[uint32]uint64
	spare    map[uint32]uint64
	released int
	atStart  []uint64
	current  []uint32
	next     []uint32

	// Bounded Pike VM scratch for firstMatch: thread lists hold at most
	// one entry per instruction, and stamps mark visited instructions
	// for one list generation without clearing or allocating per
	// position.
	pikeCur, pikeNext []spanThread
	stamp             []uint32
	stampGen          uint32
}

// spanThread is one live Pike VM thread: a rune or match instruction and
// the start of the match attempt that spawned it.
type spanThread struct {
	pc    uint32
	start int
}

func (s *spanScan) releaseBefore(page int) {
	for ; s.released < min(page, len(s.pages)); s.released++ {
		if s.spare == nil && s.pages[s.released] != nil {
			s.spare = s.pages[s.released]
			clear(s.spare)
		}
		s.pages[s.released] = nil
	}
}

func (s *spanScan) reset() {
	s.releaseBefore(len(s.pages))
	s.pages = s.pages[:0]
	s.released = 0
	s.text = ""
	s.left, s.right = -1, -1
	s.pikeCur, s.pikeNext = s.pikeCur[:0], s.pikeNext[:0]
}

func (s *spanScan) seen(pc uint32, pos, start int) bool {
	if pos == start {
		word, bit := pc/64, uint64(1)<<(pc%64)
		if s.atStart[word]&bit != 0 {
			return true
		}
		s.atStart[word] |= bit
		return false
	}
	page, bit := pos/64, uint64(1)<<(pos%64)
	for len(s.pages) <= page {
		s.pages = append(s.pages, nil)
	}
	visited := s.pages[page]
	if visited == nil {
		visited, s.spare = s.spare, nil
		if visited == nil {
			visited = make(map[uint32]uint64)
		}
		s.pages[page] = visited
	}
	if visited[pc]&bit != 0 {
		return true
	}
	visited[pc] |= bit
	return false
}

// findAt advances the live threads in priority order. Each position keeps
// only its first match and advances only higher-priority threads. This
// bounds pending branches by program size, even during long lookahead.
// States visited beyond the final match end have failed and can be reused.
// Use fresh bits at start so the last match's end can be retried.
func (s *spanScan) findAt(start int) int {
	if s.atStart == nil {
		s.atStart = make([]uint64, (len(s.prog.Inst)+63)/64)
	}
	clear(s.atStart)
	s.current = append(s.current[:0], uint32(s.prog.Start))
	prev := s.left
	if start > 0 {
		prev, _ = utf8.DecodeLastRuneInString(s.text[:start])
	}
	end := -1
	for pos := start; len(s.current) > 0; {
		r, width := s.right, 0
		if pos < len(s.text) {
			r, width = utf8.DecodeRuneInString(s.text[pos:])
		}
		s.next = s.next[:0]
	nextBranch:
		for len(s.current) > 0 {
			last := len(s.current) - 1
			pc := s.current[last]
			s.current = s.current[:last]
			for !s.seen(pc, pos, start) {
				inst := &s.prog.Inst[pc]
				switch inst.Op {
				case syntax.InstMatch:
					end = pos
					break nextBranch
				case syntax.InstFail:
					continue nextBranch
				case syntax.InstAlt, syntax.InstAltMatch:
					s.current = append(s.current, inst.Arg)
				case syntax.InstEmptyWidth:
					want := syntax.EmptyOp(inst.Arg)
					if syntax.EmptyOpContext(prev, r)&want != want {
						continue nextBranch
					}
				case syntax.InstRune, syntax.InstRune1, syntax.InstRuneAny, syntax.InstRuneAnyNotNL:
					if width > 0 && spanRuneMatches(inst, r) {
						s.next = append(s.next, inst.Out)
					}
					continue nextBranch
				}
				pc = inst.Out
			}
		}
		// Successors arrive in priority order. Reverse them so the next
		// position can pop the preferred thread and expand its branches first.
		slices.Reverse(s.next)
		s.current, s.next = s.next, s.current
		prev, pos = r, pos+width
	}
	return end
}

// nextStamp starts a new thread-list generation. Stamps are never cleared
// per position; on the (practically unreachable) wrap the whole stamp
// slice is cleared once.
func (s *spanScan) nextStamp() uint32 {
	if s.stamp == nil {
		s.stamp = make([]uint32, len(s.prog.Inst))
	}
	s.stampGen++
	if s.stampGen == 0 {
		clear(s.stamp)
		s.stampGen = 1
	}
	return s.stampGen
}

// addThread appends the rune and match threads reachable from pc by
// epsilon steps to list, in priority order, skipping instructions already
// in this generation's list. prev and next are the runes neighbouring the
// position the list describes (-1 for no rune), used only to decide
// zero-width assertions. Each instruction is visited at most once per
// list, so list stays bounded by the program size.
func (s *spanScan) addThread(list []spanThread, gen uint32, pc uint32, start int, prev, next rune) []spanThread {
	if s.stamp[pc] == gen {
		return list
	}
	s.stamp[pc] = gen
	inst := &s.prog.Inst[pc]
	switch inst.Op {
	case syntax.InstFail:
		return list
	case syntax.InstAlt, syntax.InstAltMatch:
		list = s.addThread(list, gen, inst.Out, start, prev, next)
		return s.addThread(list, gen, inst.Arg, start, prev, next)
	case syntax.InstEmptyWidth:
		want := syntax.EmptyOp(inst.Arg)
		if syntax.EmptyOpContext(prev, next)&want == want {
			return s.addThread(list, gen, inst.Out, start, prev, next)
		}
		return list
	case syntax.InstMatch, syntax.InstRune, syntax.InstRune1, syntax.InstRuneAny, syntax.InstRuneAnyNotNL:
		return append(list, spanThread{pc: pc, start: start})
	default: // InstNop, InstCapture
		return s.addThread(list, gen, inst.Out, start, prev, next)
	}
}

// firstMatch is the leftmost-first match of the program in text, exactly
// as regexp's FindStringIndex reports it: attempts start at every rune
// boundary including len(text), empty matches win at their position, and
// alternation, greedy and lazy choices keep the program's priority order.
// left and right are the assertion context outside text (-1 for none) and
// are never consumed. A Pike VM carries every attempt's threads in
// priority order through one pass, so a long line with no match costs
// linear time and no per-position allocation; when a match thread is
// reached, lower-priority threads are cut while higher-priority ones may
// still overwrite it with a preferred match. text and the sentinel
// context are cleared on every return.
func (s *spanScan) firstMatch(text string, left, right rune) (int, int, bool) {
	s.text, s.left, s.right = text, left, right
	defer s.reset()
	if s.stamp == nil {
		s.stamp = make([]uint32, len(s.prog.Inst))
	}
	s.pikeCur = s.pikeCur[:0]
	gen := s.nextStamp()
	bestStart, bestEnd, found := 0, 0, false
	prev := left
	for pos := 0; ; {
		r, width := right, 0
		if pos < len(s.text) {
			r, width = utf8.DecodeRuneInString(s.text[pos:])
		}
		if !found {
			s.pikeCur = s.addThread(s.pikeCur, gen, uint32(s.prog.Start), pos, prev, r)
		}
		after := right
		if width > 0 && pos+width < len(s.text) {
			after, _ = utf8.DecodeRuneInString(s.text[pos+width:])
		}
		nextGen := s.nextStamp()
		s.pikeNext = s.pikeNext[:0]
	step:
		for _, th := range s.pikeCur {
			inst := &s.prog.Inst[th.pc]
			switch inst.Op {
			case syntax.InstMatch:
				bestStart, bestEnd, found = th.start, pos, true
				break step
			case syntax.InstRune, syntax.InstRune1, syntax.InstRuneAny, syntax.InstRuneAnyNotNL:
				if width > 0 && spanRuneMatches(inst, r) {
					s.pikeNext = s.addThread(s.pikeNext, nextGen, inst.Out, th.start, r, after)
				}
			}
		}
		if pos >= len(s.text) {
			break
		}
		s.pikeCur, s.pikeNext = s.pikeNext, s.pikeCur
		gen = nextGen
		prev, pos = r, pos+width
		if found && len(s.pikeCur) == 0 {
			break
		}
	}
	return bestStart, bestEnd, found
}

func spanRuneMatches(inst *syntax.Inst, r rune) bool {
	switch inst.Op {
	case syntax.InstRune1:
		return r == inst.Rune[0]
	case syntax.InstRuneAny:
		return true
	case syntax.InstRuneAnyNotNL:
		return r != '\n'
	default:
		return inst.MatchRune(r)
	}
}

// Package wsxmlcmd reads the XML-like command language an MCP tool takes as
// one string argument (whiteboard.update, tracker.update). Each caller
// supplies a Grammar: its tag prefix, its command table, and its group, if
// any. The package tokenizes the string against that grammar and records
// every problem it finds, and offers the shared value checks a caller's batch
// validation uses; what a command means stays with the caller.
//
// The language is standard XML text with a tolerant reader: Go's
// encoding/xml would refuse every bare `<` and `&` a caller still writes
// from an older manual. The rules this tokenizer implements:
//
//   - Every command and field tag carries the grammar's literal prefix
//     ("wb:" for the whiteboard); there is no namespace declaration and no
//     root element.
//   - A grammar may declare one level of grouping (Group): a group element at
//     the root passes its attribute to the commands inside it. A scoped
//     command sits only inside a group and every other command only outside
//     one; groups do not nest, and a group takes no command position. A
//     group holds at least one command, unless the grammar declares
//     optional extra group attributes (Group.Extras) and the group carries
//     one.
//   - A body runs to the first exact closing tag of its element
//     (`</wb:why>`). The entities Decode knows are decoded in every body and
//     every attribute value; the decoded text is what a caller stores.
//   - A raw element (`<wb:raw>...</wb:raw>`, the grammar's prefix plus
//     "raw") is a text segment taken exactly as written up to its first
//     closing tag: no decoding, CDATA markers and tags kept. It may appear
//     anywhere body text may, any number of times; where a command or field
//     is expected it is refused as an unknown one. Only the exact forms
//     `<wb:raw>` and `</wb:raw>` are raw tags.
//   - Older input stays accepted: a `<` or `&` that starts no known tag,
//     CDATA section, raw element, or entity is literal text, and a CDATA
//     section (`<![CDATA[...]]>`) passes its content through undecoded.
//     A grammar may also opt into inert Markdown code spans/fences
//     (Grammar.LiteralCode), provided a candidate contains no close of its
//     own body outside CDATA and raw segments; both still open inside code.
//   - A body loses one newline right after its opening tag and one right
//     before its closing tag, so a body written on its own lines keeps its
//     text exactly; a raw segment at either edge keeps its own newlines, and
//     nothing else is trimmed.
//   - An attribute value is quoted with " or ' and runs to the matching
//     quote.
//   - An unknown tag or attribute is a problem; so is text between commands
//     (inside a group too) or between a command's fields. A leaf may declare
//     an alternative of repeated wrapped field sets (Spec.Wrapper).
//
// The workflow manual's shared command-syntax section states these rules to
// the lead; a change here changes that text's contract.
package wsxmlcmd

import (
	"fmt"
	"sort"
	"strings"
)

// Kind is how a command's content is read.
type Kind int

const (
	// Leaf takes a text body (or none, when self-closing).
	Leaf Kind = iota
	// Container takes field tags, each a leaf without attributes.
	Container
	// Empty takes nothing between its tags.
	Empty
)

// Spec is one command of a grammar.
type Spec struct {
	Kind Kind
	// Attrs are the attribute names the command takes, in the order a
	// problem lists them.
	Attrs []string
	// HiddenAttrs are accepted compatibility attributes omitted from hints.
	HiddenAttrs []string
	// Fields are a Container's field tag names without the prefix, in the
	// order a problem lists them.
	Fields []string
	// Scoped marks a command that sits only inside the grammar's group and
	// takes the group's attribute from it (Command.Scoped).
	Scoped bool
	// Wrapper lets a Leaf alternatively hold repeated wrapped field sets.
	// Body retains text outside wrappers so the caller can refuse mixed payloads;
	// Children holds each wrapper's fields in written order.
	Wrapper string
}

// Group is a grammar's one level of grouping: an element at the root whose
// attribute, required and non-blank, passes to the scoped commands inside
// it.
type Group struct {
	// Name is the group's tag name without the prefix.
	Name string
	// Attr is the group's required attribute.
	Attr string
	// Extras, when set, are optional further attributes. A group that
	// carries any of them may hold no commands (or be written self-closing),
	// and it comes out of Parse as a Command of its own ahead of its commands
	// (Command.IsGroup), so the caller sees the attributes even then. A
	// grammar that leaves Extras empty reads groups exactly as before.
	Extras []string
	// HiddenExtras accepts legacy group attributes without advertising them.
	HiddenExtras []string
	// Hint, when set, follows the problem a group with no commands, or with
	// text ahead of its first command, gets: a group that once took a body
	// of its own points its callers at the form that replaced it.
	Hint string
}

// Grammar is a caller's command language: its tag prefix, its command
// table, keyed by command name without the prefix, and its group (nil for
// none). Parsed commands and fields carry the full tag as written (prefix
// included).
type Grammar struct {
	Prefix   string
	Commands map[string]Spec
	Group    *Group
	// RefuseFieldOpenings rejects literal sibling field openings in field bodies.
	RefuseFieldOpenings bool
	// LiteralCode makes non-crossing Markdown code spans and fences inert in bodies.
	// Other grammars retain their original delimiter behavior.
	LiteralCode bool
}

func (g Grammar) isGroup(tag string) bool {
	return g.Group != nil && tag == g.Prefix+g.Group.Name
}

func (g Grammar) lookup(tag string) (Spec, bool) {
	if !strings.HasPrefix(tag, g.Prefix) {
		return Spec{}, false
	}
	spec, ok := g.Commands[tag[len(g.Prefix):]]
	return spec, ok
}

func (g Grammar) commandNames() string {
	names := make([]string, 0, len(g.Commands))
	for name := range g.Commands {
		names = append(names, g.Prefix+name)
	}
	if g.Group != nil {
		names = append(names, g.Prefix+g.Group.Name)
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

func (g Grammar) fieldTags(spec Spec) []string {
	tags := make([]string, len(spec.Fields))
	for i, f := range spec.Fields {
		tags[i] = g.Prefix + f
	}
	return tags
}

// Attr is one attribute of a command tag.
type Attr struct {
	Name, Value string
}

// Field is one field tag inside a container command.
type Field struct {
	// Source retains XML layout before boundary newlines are removed from Body.
	// It is parser metadata, excluded from semantic JSON snapshots.
	Source string `json:"-"`
	Tag    string
	Line   int
	Body   string
	// Literal is Body as written, before entity decoding: CDATA and raw
	// segments contribute their content, every other segment its source
	// text. It equals Body when decoding changed nothing. An exact-match
	// operand uses it to detect a caller who wrote an entity meaning the
	// entity text itself (see LiteralAmbiguous).
	Literal string
}

// Scope is the group a command sits in.
type Scope struct {
	// Source is the original opening tag; Problems belong to the group,
	// not its children. Used only by ParseOrdered's command-local caller.
	Source   string
	Problems []string
	Tag      string // as written, prefix included
	Line     int
	// Attr is the group's attribute name; Value its value, "" when the
	// attribute is missing or blank (a problem Parse records).
	Attr, Value string
	// Extras holds each of the grammar's optional extra group attributes
	// (Group.Extras) the group carries, by name, with its value as written;
	// nil when it carries none.
	Extras map[string]string
	// Commands counts the commands the group holds.
	Commands int
}

// Extra returns the value of the optional extra group attribute named name
// and whether the group carries it.
func (s *Scope) Extra(name string) (string, bool) {
	v, ok := s.Extras[name]
	return v, ok
}

// HasExtra reports whether the group carries any of its grammar's optional
// extra attributes.
func (s *Scope) HasExtra() bool { return len(s.Extras) > 0 }

// Label names the group in a problem: its tag and line.
func (s *Scope) Label() string {
	return fmt.Sprintf("<%s> (line %d)", s.Tag, s.Line)
}

// At names the group's attribute in a problem.
func (s *Scope) At() string {
	return s.Label() + " " + s.Attr
}

// Command is one parsed command, at the root or inside a group. A group
// that carries one of its grammar's extra attributes also comes out as a
// Command: Pos 0, Tag the group's tag, Attrs the group's, and Scope the
// group itself (IsGroup).
type Command struct {
	// Source retains the complete rejected payload without re-encoding bodies.
	// Problems contains only this command's recoverable parse diagnostics.
	Source   string
	Problems []string
	Pos      int // 1-based command position; groups 0; rejected stray fragments -1
	Line     int
	Tag      string
	Attrs    []Attr
	// Body is a leaf command's text.
	Body     string
	Fields   []Field
	Children []Command
	// Scope is the group the command sits in, nil at the root. Commands of
	// one group share it.
	Scope *Scope
}

// Scoped returns the attribute value of the command's group, and false at
// the root or when the group's attribute is missing or blank; Parse has
// recorded the problem either way.
func (c Command) Scoped() (string, bool) {
	if c.Scope == nil || c.Scope.Value == "" {
		return "", false
	}
	return c.Scope.Value, true
}

// IsGroup reports whether c stands for a group that carries one of its
// grammar's extra attributes rather than for a command.
func (c Command) IsGroup() bool {
	return c.Pos == 0 && c.Scope != nil
}

// Label names a command by position, tag, and line, a group by its scope,
// or a stray fragment by its location without inventing a command position.
func (c Command) Label() string {
	if c.Pos < 0 {
		if c.Scope != nil {
			return fmt.Sprintf("stray fragment inside <%s %s=%q> (line %d)", c.Scope.Tag, c.Scope.Attr, c.Scope.Value, c.Line)
		}
		return fmt.Sprintf("stray fragment (line %d)", c.Line)
	}
	if c.IsGroup() {
		return c.Scope.Label()
	}
	return fmt.Sprintf("command %d <%s> (line %d)", c.Pos, c.Tag, c.Line)
}

// At names one attribute or field of the command in a problem.
func (c Command) At(name string) string {
	return c.Label() + " " + name
}

// Attr returns the value of the attribute named name and whether the
// command carries it.
func (c Command) Attr(name string) (string, bool) {
	return attrOf(c.Attrs, name)
}

// FieldsOf returns the bodies of every field tag named tag, in order.
func (c Command) FieldsOf(tag string) []string {
	var out []string
	for _, f := range c.Fields {
		if f.Tag == tag {
			out = append(out, f.Body)
		}
	}
	return out
}

// LiteralAmbiguous reports whether the first field tag named tag is an
// exact-match operand whose entities decoded to different text while its
// as-written spelling also occurs in stored. Such an operand meant either
// spelling, so applying it could patch the wrong occurrence; the caller
// refuses it and points at the raw element.
func (c Command) LiteralAmbiguous(tag, stored string) bool {
	for _, f := range c.Fields {
		if f.Tag == tag {
			return f.Literal != f.Body && strings.Contains(stored, f.Literal)
		}
	}
	return false
}

// Single returns the one field tag named tag; more than one is a problem.
func (c Command) Single(p *Problems, tag string) (string, bool) {
	bodies := c.FieldsOf(tag)
	if len(bodies) > 1 {
		p.Add("%s: more than one <%s>", c.Label(), tag)
	}
	if len(bodies) == 0 {
		return "", false
	}
	return bodies[0], true
}

// Parse reads every command in s under g, recording each problem in p.
// Commands inside a group come out in order among the root's, each carrying
// the group as its Scope.
//
// A problem the tokenizer can step past (an unknown tag with a closing tag,
// stray text) is recorded and reading continues; one it cannot (an
// unterminated body or tag) ends reading, and the commands read before it are
// still returned, so the caller's validation lists as much as it can in one
// refusal.
func Parse(p *Problems, g Grammar, s string) []Command {
	r := &parser{tokenizer: tokenizer{s: s, p: p, raw: newRawTags(g.Prefix)}, g: g}
	r.read()
	return r.out
}

// ParseOrdered also retains rejected commands and group scopes. Complete is
// false when boundaries are uncertain: a caller must not apply even the prefix.
// Parse keeps its existing whole-batch validation contract for other callers.
func ParseOrdered(p *Problems, g Grammar, s string) (commands []Command, complete bool) {
	r := &parser{tokenizer: tokenizer{s: s, p: p, ordered: true, raw: newRawTags(g.Prefix)}, g: g}
	r.read()
	return r.out, !r.fatal
}

func (r *parser) read() {
	g := r.g
	r.literalCode = g.LiteralCode
	for !r.fatal {
		r.skipSpace()
		if r.i >= len(r.s) {
			break
		}
		if r.s[r.i] != '<' {
			r.fragment(nil, func() { r.skipText("outside a command") })
			continue
		}
		if strings.HasPrefix(r.s[r.i:], "</") {
			r.fragment(nil, func() { r.strayClosing() })
			continue
		}
		tag, ok := r.readOpen()
		if !ok {
			break
		}
		if g.isGroup(tag.name) {
			r.group(tag)
			continue
		}
		if !r.command(tag, nil) {
			break
		}
	}
}

// fragment retains soundly delimited non-command input as a failed payload.
func (r *parser) fragment(scope *Scope, read func()) {
	start, before := r.i, len(r.p.List)
	read()
	if r.ordered {
		cmd := Command{Pos: -1, Line: r.lineAt(start), Scope: scope, Source: r.s[start:r.i]}
		for i := before; i < len(r.p.List); i++ {
			r.p.List[i] = cmd.Label() + ": " + strings.TrimPrefix(r.p.List[i], fmt.Sprintf("line %d: ", cmd.Line))
		}
		cmd.Problems = append([]string(nil), r.p.List[before:]...)
		r.out = append(r.out, cmd)
	}
}

// parser is one Parse call: the tokenizer, the grammar, and the commands
// read so far.
type parser struct {
	tokenizer
	g   Grammar
	out []Command
	pos int
}

// command reads the command whose opening tag was just read, inside scope
// (nil at the root); it reports false when reading cannot go on.
func (r *parser) command(tag openTag, scope *Scope) bool {
	r.pos++
	p := r.p
	cmd := Command{Pos: r.pos, Line: r.lineAt(tag.at), Tag: tag.name, Attrs: tag.attrs, Scope: scope}
	before := len(p.List)
	if r.ordered {
		defer func() {
			cmd.Source = r.s[tag.at:r.i]
			cmd.Problems = append([]string(nil), p.List[before:]...)
			r.out = append(r.out, cmd)
		}()
	}
	spec, known := r.g.lookup(tag.name)
	if !known {
		p.Add("%s: unknown command (commands: %s)", cmd.Label(), r.g.commandNames())
		r.skipUnknown(tag)
		return !r.fatal
	}
	if group := r.g.Group; group != nil {
		switch {
		case spec.Scoped && scope == nil:
			p.Add("%s: goes inside a <%s%s %s=\"...\"> group", cmd.Label(), r.g.Prefix, group.Name, group.Attr)
		case !spec.Scoped && scope != nil:
			p.Add("%s: goes at the root, outside %s", cmd.Label(), scope.Label())
		}
	}
	checkAttrs(p, cmd.Label(), tag.attrs, spec.Attrs, spec.HiddenAttrs...)
	if !tag.selfClosing {
		switch spec.Kind {
		case Leaf:
			var wrapper *bodyWrapper
			if spec.Wrapper != "" {
				wrapper = &bodyWrapper{tag: r.g.Prefix + spec.Wrapper, fields: r.g.fieldTags(spec), children: &cmd.Children, refuseOpenings: r.g.RefuseFieldOpenings, parent: cmd}
			}
			body, _, ok := r.readContent(tag.name, tag.at, bodyFieldRules{}, "", wrapper, nil)
			if !ok {
				return false
			}
			cmd.Body = body
		case Empty:
			r.skipSpace()
			closing := "</" + tag.name + ">"
			if strings.HasPrefix(r.s[r.i:], closing) {
				r.i += len(closing)
			} else {
				p.Add("%s: takes no body; write it as <%s .../>", cmd.Label(), tag.name)
				r.skipUnknown(tag)
			}
		case Container:
			if !r.readFields(&cmd, r.g.fieldTags(spec), r.g.RefuseFieldOpenings, cmd.Label()) {
				return false
			}
		}
	}
	if !r.ordered {
		r.out = append(r.out, cmd)
	}
	return true
}

// group reads a group whose opening tag was just read: its attribute, then
// its commands up to its closing tag. Text or an unprefixed tag ahead of the
// first command is read as the body the group does not take: one problem,
// and reading steps past the whole group rather than reading that body as
// commands.
func (r *parser) group(tag openTag) {
	g, p := r.g.Group, r.p
	scope := &Scope{Tag: tag.name, Line: r.lineAt(tag.at), Attr: g.Attr}
	before, groupIndex := len(p.List), len(r.out)
	if r.ordered {
		scope.Source = r.s[tag.at:r.i]
		defer func() {
			// Child diagnostics are command-local; everything else belongs to
			// the scope and blocks its dependent children.
			childProblems := map[string]bool{}
			for _, child := range r.out[groupIndex+1:] {
				for _, problem := range child.Problems {
					childProblems[problem] = true
				}
			}
			for _, problem := range p.List[before:] {
				if !childProblems[problem] {
					scope.Problems = append(scope.Problems, problem)
				}
			}
			r.out[groupIndex].Source = r.s[tag.at:r.i]
		}()
	}
	known := append([]string{g.Attr}, g.Extras...)
	for _, name := range append(append([]string{}, g.Extras...), g.HiddenExtras...) {
		if v, ok := attrOf(tag.attrs, name); ok {
			if scope.Extras == nil {
				scope.Extras = map[string]string{}
			}
			scope.Extras[name] = v
		}
	}
	checkAttrs(p, scope.Label(), tag.attrs, known, g.HiddenExtras...)
	if v, present := attrOf(tag.attrs, g.Attr); !present {
		p.Add("%s: required", scope.At())
	} else if NonEmpty(p, scope.At(), v) {
		scope.Value = v
	}
	if scope.HasExtra() || r.ordered {
		r.out = append(r.out, Command{Line: scope.Line, Tag: tag.name, Attrs: tag.attrs, Scope: scope})
	}
	hint := ""
	if g.Hint != "" {
		hint = "; " + g.Hint
	}
	if tag.selfClosing {
		if !scope.HasExtra() {
			p.Add("%s: holds no commands%s", scope.Label(), hint)
		}
		return
	}
	closing := "</" + tag.name + ">"
	commands := 0
	for {
		r.skipSpace()
		if r.i >= len(r.s) {
			r.fail(len(r.s), "<%s> from line %d has no closing %s", tag.name, scope.Line, closing)
			return
		}
		rest := r.s[r.i:]
		if strings.HasPrefix(rest, closing) {
			r.i += len(closing)
			break
		}
		if commands == 0 && (rest[0] != '<' || !strings.HasPrefix(rest[1:], r.g.Prefix) && !strings.HasPrefix(rest, "</")) {
			if r.ordered {
				body, ok := r.readBodyContent(tag.name, tag.at, nil, scope.Label(), &r.g)
				if ok {
					r.problem(r.i, "%s: text before its first command: %q%s", scope.Label(), excerpt(body), hint)
				}
				return
			}
			end := strings.Index(rest, closing)
			if end < 0 {
				r.fail(tag.at, "<%s> has no closing %s", tag.name, closing)
				return
			}
			r.problem(r.i+end, "%s: text before its first command: %q%s", scope.Label(), excerpt(rest[:end]), hint)
			r.i += end + len(closing)
			return
		}
		if rest[0] != '<' {
			r.fragment(scope, func() { r.skipText("inside " + scope.Label() + " between its commands") })
			continue
		}
		if strings.HasPrefix(rest, "</") {
			r.fragment(scope, func() { r.strayClosing() })
			if r.fatal {
				return
			}
			continue
		}
		inner, ok := r.readOpen()
		if !ok {
			return
		}
		if r.g.isGroup(inner.name) {
			if r.ordered {
				// Nested groups have no grammar-defined command boundary. Do
				// not guess which close belongs to the outer accepted scope.
				r.fail(inner.at, "<%s> inside %s; groups do not nest", inner.name, scope.Label())
				return
			}
			p.Add("line %d: <%s> inside %s; groups do not nest", r.lineAt(inner.at), inner.name, scope.Label())
			r.skipUnknown(inner)
			if r.fatal {
				return
			}
			continue
		}
		commands++
		scope.Commands = commands
		if !r.command(inner, scope) {
			return
		}
	}
	if commands == 0 && !scope.HasExtra() {
		p.Add("%s: holds no commands%s", scope.Label(), hint)
	}
}

func attrOf(attrs []Attr, name string) (string, bool) {
	for _, a := range attrs {
		if a.Name == name {
			return a.Value, true
		}
	}
	return "", false
}

// excerpt is the start of s, trimmed, for a problem that quotes text.
func excerpt(s string) string {
	text := strings.TrimSpace(s)
	if len([]rune(text)) > 40 {
		text = string([]rune(text)[:40]) + "..."
	}
	return text
}

package sas

import (
	"fmt"
	"strings"
)

// Limits that keep runaway recursion, loops and expansion bounded.
const (
	maxMacroFrames = 1000
	maxMacroNest   = 64
	maxMacroWork   = 1 << 27
	maxMacroLoop   = 1000000
)

// maskSet lists the characters that quoting functions hide from the macro
// processor and the statement splitter; maskSet[i] is represented by byte i+1.
const maskSet = ";,&%'\"()"

func maskByte(c byte) byte {
	if i := strings.IndexByte(maskSet, c); i >= 0 {
		return byte(i + 1)
	}
	return c
}

// unmaskMacro restores characters hidden by the quoting functions.
func unmaskMacro(text string) string {
	i := 0
	for i < len(text) && text[i]-1 >= byte(len(maskSet)) {
		i++
	}
	if i == len(text) {
		return text
	}
	b := []byte(text)
	for ; i < len(b); i++ {
		if b[i]-1 < byte(len(maskSet)) {
			b[i] = maskSet[b[i]-1]
		}
	}
	return string(b)
}

// maskChars masks every character of text that occurs in set.
func maskChars(text, set string) string {
	var b strings.Builder
	for i := 0; i < len(text); i++ {
		if strings.IndexByte(set, text[i]) >= 0 {
			b.WriteByte(maskByte(text[i]))
		} else {
			b.WriteByte(text[i])
		}
	}
	return b.String()
}

// maskStr implements the compile-time masking of %STR (nr: %NRSTR): commas,
// semicolons and %-escaped characters are hidden; for nr, & and % too.
func maskStr(raw string, nr bool) string {
	var b strings.Builder
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		switch {
		case c == '%' && i+1 < len(raw) && strings.IndexByte(maskSet, raw[i+1]) >= 0:
			i++
			b.WriteByte(maskByte(raw[i]))
		case c == ';' || c == ',' || nr && (c == '&' || c == '%'):
			b.WriteByte(maskByte(c))
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// macroArgs splits macro call or function arguments on top-level commas that
// are outside quotes, nested parentheses and masking. Slots are trimmed and
// empty slots are preserved; blank input yields no arguments.
func macroArgs(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var out []string
	var q byte
	depth, start := 0, 0
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		switch {
		case q != 0:
			if c == q {
				q = 0
			}
		case c == '\'' || c == '"':
			q = c
		case c == '(':
			depth++
		case c == ')':
			if depth--; depth < 0 {
				return nil, fmt.Errorf("Unbalanced parentheses in macro arguments: %s", unmaskMacro(raw))
			}
		case c == ',' && depth == 0:
			out = append(out, strings.TrimSpace(raw[start:i]))
			start = i + 1
		}
	}
	if q != 0 {
		return nil, fmt.Errorf("Unterminated quoted string in macro arguments: %s", unmaskMacro(raw))
	}
	if depth > 0 {
		return nil, fmt.Errorf("Unbalanced parentheses in macro arguments: %s", unmaskMacro(raw))
	}
	return append(out, strings.TrimSpace(raw[start:])), nil
}

type macroParam struct {
	name string
	def  string // keyword parameter default (unexpanded)
	kw   bool
}

// macroDef is a stored %MACRO definition.
type macroDef struct {
	name   string
	params []macroParam
	body   string
}

// mloop is the state of an iterative, %WHILE or %UNTIL %DO loop.
type mloop struct {
	kind         byte // 'i' iterative, 'w' while, 'u' until
	name         string
	cur, end, by int
	cond         string
	iterations   int
}

// mframe is one input source on the expander's stack: program text, a macro
// body, a loop body or the value of a macro variable.
type mframe struct {
	src         string
	pos         int
	line, line0 int
	fixed       bool // line number does not advance (generated text)
	lit         bool // already expanded; deliver verbatim
	macro       bool // a macro invocation: owns the top macroLocals entry
	loop        *mloop
}

func (f *mframe) adv() {
	if f.src[f.pos] == '\n' && !f.fixed {
		f.line++
	}
	f.pos++
}

func (f *mframe) skipTo(p int) {
	p = min(p, len(f.src))
	if !f.fixed {
		f.line += strings.Count(f.src[f.pos:p], "\n")
	}
	f.pos = p
}

// mshared is the state shared by an expander and its nested expanders.
type mshared struct {
	work, nest int
	abort      bool
}

// expander pulls source through the macro processor one byte at a time.
type expander struct {
	s       *Session
	g       *mshared
	frames  []*mframe
	q       byte // open quote character
	pending byte // second half of a doubled quote
	raw     bool // deliver bytes without macro processing (star comments)
	esc     bool // %' style escapes are active (inside quoting functions)
	plain   bool // only & references are processed
	line    int  // line of the last byte read
	base    int  // macroLocals depth to restore on exit
}

func (s *Session) newExpander(plain bool) *expander {
	if s.macroDefs == nil {
		s.macroDefs = map[string]*macroDef{}
	}
	if s.Macros == nil {
		s.Macros = map[string]string{}
	}
	if s.Log == nil {
		s.Log = &Log{}
	}
	return &expander{s: s, g: &mshared{}, plain: plain, base: len(s.macroLocals)}
}

func (x *expander) err(msg string) { x.s.Log.Error(x.line, msg) }

func (x *expander) fatal(msg string) {
	if !x.g.abort {
		x.g.abort = true
		x.err(msg)
	}
}

func (x *expander) unwind() {
	x.frames = nil
	if len(x.s.macroLocals) > x.base {
		x.s.macroLocals = x.s.macroLocals[:x.base]
	}
}

// push adds an input frame, first discarding finished plain frames so chains
// of references do not grow the stack.
func (x *expander) push(f *mframe) bool {
	for n := len(x.frames); n > 0; n-- {
		t := x.frames[n-1]
		if t.pos < len(t.src) || t.loop != nil || t.macro {
			break
		}
		x.frames = x.frames[:n-1]
	}
	x.g.work += len(f.src) + 1
	switch {
	case len(x.frames) >= maxMacroFrames:
		x.fatal("Macro expansion is nested too deeply (runaway recursion?); processing stopped.")
		return false
	case x.g.work > maxMacroWork:
		x.fatal("Macro expansion limit exceeded (runaway loop or recursion?); processing stopped.")
		return false
	}
	f.line0 = f.line
	x.frames = append(x.frames, f)
	return true
}

func (x *expander) pushLit(text string) {
	if text != "" {
		x.push(&mframe{src: text, lit: true, fixed: true, line: x.line})
	}
}

func (x *expander) pop() {
	f := x.frames[len(x.frames)-1]
	x.frames = x.frames[:len(x.frames)-1]
	if f.macro && len(x.s.macroLocals) > 0 {
		x.s.macroLocals = x.s.macroLocals[:len(x.s.macroLocals)-1]
	}
}

func (x *expander) endFrame(f *mframe) {
	if f.loop != nil && x.loopAgain(f) {
		return
	}
	x.pop()
}

// read returns the next byte of expanded source. quoted reports that the byte
// is part of a quoted string (delimiters included).
func (x *expander) read() (c byte, quoted, ok bool) {
	for !x.g.abort {
		if x.pending != 0 {
			c, x.pending = x.pending, 0
			return c, true, true
		}
		n := len(x.frames)
		if n == 0 {
			return 0, false, false
		}
		f := x.frames[n-1]
		if f.pos >= len(f.src) {
			x.endFrame(f)
			continue
		}
		c = f.src[f.pos]
		x.line = f.line
		if x.raw || f.lit {
			f.adv()
			return c, x.q != 0, true
		}
		if x.q != 0 {
			if c == x.q {
				f.adv()
				if f.pos < len(f.src) && f.src[f.pos] == c {
					f.adv()
					x.pending = c
				} else {
					x.q = 0
				}
				return c, true, true
			}
			if x.q == '\'' || c != '&' && c != '%' {
				f.adv()
				return c, true, true
			}
		} else if c == '\'' || c == '"' {
			x.q = c
			f.adv()
			return c, true, true
		} else if c == '/' && !x.plain && f.pos+1 < len(f.src) && f.src[f.pos+1] == '*' {
			f.skipTo(skipBlockComment(f.src, f.pos))
			continue
		}
		if c == '&' {
			x.amp(f)
			continue
		}
		if c == '%' && !x.plain {
			if o, emit := x.percent(f); emit {
				return o, x.q != 0, true
			}
			continue
		}
		f.adv()
		return c, x.q != 0, true
	}
	return 0, false, false
}

// expand runs src through a nested expander and returns the text (masking kept).
func (x *expander) expand(src string, esc bool) string {
	if x.g.nest >= maxMacroNest {
		x.fatal("Macro expansion is nested too deeply (runaway recursion?); processing stopped.")
		return ""
	}
	x.g.nest++
	sub := &expander{s: x.s, g: x.g, esc: esc, plain: x.plain, line: x.line, base: len(x.s.macroLocals)}
	sub.push(&mframe{src: src, line: x.line, fixed: true})
	var b []byte
	for {
		c, _, ok := sub.read()
		if !ok {
			break
		}
		b = append(b, c)
	}
	sub.unwind()
	x.g.nest--
	return string(b)
}

// amp handles an & reference (or a run of them) at f.pos.
func (x *expander) amp(f *mframe) {
	src, p := f.src, f.pos
	j := p
	for j < len(src) && src[j] == '&' {
		j++
	}
	if j >= len(src) || !isIdentStart(src[j]) {
		f.pos = j
		x.pushLit(src[p:j])
		return
	}
	k := j
	for k < len(src) && (isIdentChar(src[k]) || src[k] == '&' || src[k] == '.') {
		k++
	}
	f.pos = k
	if r := x.resolveRegion(src[p:k]); r != "" {
		x.push(&mframe{src: r, line: f.line, fixed: true})
	}
}

// resolveRegion resolves &name, &name. and indirect (&&name&i) references in
// text, one level per pass. Unresolved references stay as masked text.
func (x *expander) resolveRegion(text string) string {
	for pass := 0; pass < 10 && strings.IndexByte(text, '&') >= 0; pass++ {
		var b strings.Builder
		changed := false
		for i := 0; i < len(text); {
			if text[i] != '&' {
				b.WriteByte(text[i])
				i++
				continue
			}
			j := i
			for j < len(text) && text[j] == '&' {
				j++
			}
			k := j
			for k < len(text) && isIdentChar(text[k]) {
				k++
			}
			n := j - i
			if k == j {
				b.WriteString(maskChars(text[i:j], "&"))
				i = j
				continue
			}
			b.WriteString(strings.Repeat("&", n/2))
			changed = true
			if n%2 == 0 {
				b.WriteString(text[j:k])
				i = k
				continue
			}
			name := strings.ToUpper(text[j:k])
			if v, ok := x.s.macroLookup(name); ok {
				if k < len(text) && text[k] == '.' {
					k++
				}
				b.WriteString(v)
			} else {
				x.s.Log.Warn(x.line, fmt.Sprintf("Apparent symbolic reference %s not resolved.", name))
				b.WriteString(maskChars("&"+text[j:k], "&"))
			}
			i = k
		}
		text = b.String()
		if !changed {
			break
		}
	}
	return text
}

// percent handles a % at f.pos. It returns a byte to deliver when emit is set.
func (x *expander) percent(f *mframe) (out byte, emit bool) {
	src, p := f.src, f.pos
	if p+1 < len(src) {
		n := src[p+1]
		switch {
		case n == '*':
			f.skipTo(endOfStmt(src, p+2))
			return 0, false
		case isIdentStart(n):
			j := p + 2
			for j < len(src) && isIdentChar(src[j]) {
				j++
			}
			f.pos = j
			x.macroWord(f, strings.ToUpper(src[p+1:j]))
			return 0, false
		case x.esc && strings.IndexByte(maskSet, n) >= 0:
			f.pos += 2
			return maskByte(n), true
		}
	}
	f.adv()
	return '%', true
}

// rawLine returns the next raw source line (for DATALINES blocks).
func (x *expander) rawLine() (string, bool) {
	for len(x.frames) > 0 {
		f := x.frames[len(x.frames)-1]
		if f.pos >= len(f.src) {
			x.pop()
			continue
		}
		e := len(f.src)
		if i := strings.IndexByte(f.src[f.pos:], '\n'); i >= 0 {
			e = f.pos + i
		}
		l := f.src[f.pos:e]
		f.skipTo(min(e+1, len(f.src)))
		return l, true
	}
	return "", false
}

// skipLine drops the rest of the current line of the innermost frame.
func (x *expander) skipLine() {
	if n := len(x.frames); n > 0 {
		f := x.frames[n-1]
		if i := strings.IndexByte(f.src[f.pos:], '\n'); i >= 0 {
			f.skipTo(f.pos + i + 1)
		} else {
			f.pos = len(f.src)
		}
	}
}

// scanProgram splits src into statements, running macro code as it goes. emit
// is called synchronously as each statement (with its DATALINES) completes,
// before any later source is read, so steps can run and update macro variables
// that later source depends on.
func (s *Session) scanProgram(src string, emit func(*Stmt)) {
	src = strings.TrimPrefix(strings.ReplaceAll(src, "\r\n", "\n"), "\ufeff")
	x := s.newExpander(false)
	defer x.unwind()
	x.push(&mframe{src: src, line: 1})

	var cur strings.Builder
	curLine := 0
	stmtStart, star := true, false
	flush := func() *Stmt {
		text := strings.TrimSpace(unmaskMacro(cur.String()))
		cur.Reset()
		stmtStart = true
		if text == "" {
			return nil
		}
		st := &Stmt{Line: curLine, Text: text}
		toks, err := Tokenize(text, curLine)
		if err != nil {
			s.Log.Error(curLine, err.Error())
		}
		// statement label  "name: stmt"
		if len(toks) > 2 && toks[0].Kind == TIdent && toks[1].IsOp(":") && toks[2].Kind == TIdent {
			st.Label = toks[0].Text
			toks = toks[2:]
		}
		st.Toks = toks
		return st
	}
	for {
		c, q, ok := x.read()
		if !ok {
			break
		}
		if star { // "* comment;" statement: skipped verbatim
			if c == ';' {
				star, x.raw = false, false
			}
			continue
		}
		if stmtStart {
			if !q && isBlank(c) {
				continue
			}
			if !q && c == '*' {
				star, x.raw = true, true
				continue
			}
			stmtStart = false
			curLine = x.line
		}
		if c != ';' || q {
			cur.WriteByte(c)
			continue
		}
		st := flush()
		if st == nil {
			continue
		}
		if kw := st.Keyword(); datalinesKw[kw] {
			x.skipLine()
			for {
				l, ok := x.rawLine()
				if !ok {
					break
				}
				if strings.HasSuffix(kw, "4") {
					if strings.HasPrefix(strings.TrimSpace(l), ";;;;") {
						break
					}
				} else if strings.Contains(l, ";") {
					break
				}
				st.Datalines = append(st.Datalines, l)
			}
		}
		emit(st)
	}
	if !x.g.abort {
		if st := flush(); st != nil {
			emit(st)
		}
	}
}

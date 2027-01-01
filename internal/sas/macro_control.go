package sas

import (
	"fmt"
	"strconv"
	"strings"
)

// macroFuncs are the built-in macro functions written %name(args).
var macroFuncs = map[string]bool{
	"EVAL": true, "SYSEVALF": true, "SYSFUNC": true,
	"STR": true, "NRSTR": true, "QUOTE": true, "UNQUOTE": true,
}

// macroUnsupported are macro statements sago does not implement.
var macroUnsupported = map[string]bool{
	"INCLUDE": true, "GOTO": true, "LABEL": true, "SYSEXEC": true, "ABORT": true, "WINDOW": true,
	"INPUT": true, "DISPLAY": true, "SYMDEL": true, "COPY": true, "SYSLPUT": true, "SYSRPUT": true,
	"SYSCALL": true, "SELECT": true, "WHEN": true, "OTHERWISE": true, "RETURN": true,
}

func validMacroName(n string) bool {
	if n == "" || !isIdentStart(n[0]) {
		return false
	}
	for i := 1; i < len(n); i++ {
		if !isIdentChar(n[i]) {
			return false
		}
	}
	return true
}

// macroWord runs the macro word w (its '%' and name already consumed from f).
func (x *expander) macroWord(f *mframe, w string) {
	switch w {
	case "LET":
		x.doLet(f)
	case "PUT":
		x.doPut(f)
	case "LOCAL", "GLOBAL":
		x.doScope(f, w == "GLOBAL")
	case "MACRO":
		x.doMacro(f)
	case "IF":
		x.doIf(f)
	case "DO":
		x.doDo(f)
	case "MEND", "END":
		x.err(fmt.Sprintf("The %%%s statement has no matching %%%s.", w, map[string]string{"MEND": "MACRO", "END": "DO"}[w]))
		x.stmtText(f)
	case "ELSE":
		x.err("The %ELSE statement has no matching %IF; its clause was skipped.")
		if end := skipUnit(f.src, f.pos); end >= 0 {
			f.skipTo(end)
		} else {
			x.stmtText(f)
		}
	case "THEN", "TO", "BY", "WHILE", "UNTIL":
		x.err(fmt.Sprintf("The %%%s keyword is not valid here.", w))
	default:
		switch {
		case macroUnsupported[w]:
			x.err(fmt.Sprintf("The %%%s statement is not supported by sago.", w))
			x.stmtText(f)
		case macroFuncs[w]:
			x.doFunc(f, w)
		case x.s.macroDefs[w] != nil:
			x.callMacro(f, x.s.macroDefs[w])
		default:
			x.err(fmt.Sprintf("Apparent invocation of macro %s not resolved.", w))
		}
	}
}

// stmtText consumes a macro statement through its ';' and returns its text.
func (x *expander) stmtText(f *mframe) (string, bool) {
	l := mlex{src: f.src, pos: f.pos, oneLine: true}
	for {
		switch k, _ := l.next(); k {
		case ';':
			t := f.src[f.pos : l.pos-1]
			f.skipTo(l.pos)
			return t, true
		case 0:
			x.err("A macro statement is missing its terminating semicolon.")
			f.skipTo(len(f.src))
			return "", false
		}
	}
}

func (x *expander) doLet(f *mframe) {
	t, ok := x.stmtText(f)
	if !ok {
		return
	}
	i := strings.IndexByte(t, '=')
	if i < 0 {
		x.err("The %LET statement is not valid: expected an = sign.")
		return
	}
	name := strings.ToUpper(strings.TrimSpace(unmaskMacro(x.expand(t[:i], false))))
	if !validMacroName(name) {
		x.err(fmt.Sprintf("Invalid macro variable name %q in %%LET.", name))
		return
	}
	x.s.macroSet(name, strings.TrimSpace(x.expand(t[i+1:], false)))
}

func (x *expander) doPut(f *mframe) {
	t, ok := x.stmtText(f)
	if !ok {
		return
	}
	x.s.Log.Put(unmaskMacro(strings.TrimSpace(x.expand(t, false))))
}

func (x *expander) doScope(f *mframe, global bool) {
	t, ok := x.stmtText(f)
	if !ok {
		return
	}
	for _, n := range strings.FieldsFunc(x.expand(t, false), func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r' }) {
		n = strings.ToUpper(n)
		switch {
		case !validMacroName(n):
			x.err(fmt.Sprintf("Invalid macro variable name %q.", n))
		case global:
			if _, ok := x.s.Macros[n]; !ok {
				x.s.Macros[n] = ""
			}
		case len(x.s.macroLocals) == 0:
			x.err("The %LOCAL statement is only valid inside a macro.")
			return
		default:
			x.s.macroLocals[len(x.s.macroLocals)-1][n] = ""
		}
	}
}

// doMacro stores a %MACRO ... %MEND definition.
func (x *expander) doMacro(f *mframe) {
	hdr, ok := x.stmtText(f)
	if !ok {
		return
	}
	hdr = strings.TrimSpace(hdr)
	n := 0
	for n < len(hdr) && isIdentChar(hdr[n]) {
		n++
	}
	d := &macroDef{name: strings.ToUpper(hdr[:n])}
	rest := strings.TrimSpace(hdr[n:])
	bad := !validMacroName(d.name)
	if !bad && strings.HasPrefix(rest, "(") {
		e := matchParen(rest, 0)
		if e < 0 {
			bad = true
		} else {
			params, err := macroArgs(rest[1 : e-1])
			bad = err != nil
			seenKw := false
			for _, p := range params {
				name, def, kw := strings.Cut(p, "=")
				name = strings.ToUpper(strings.TrimSpace(name))
				if !validMacroName(name) {
					bad = true
					break
				}
				if !kw && seenKw {
					x.err(fmt.Sprintf("Macro %s: positional parameter %s follows a keyword parameter.", d.name, name))
					bad = true
					break
				}
				seenKw = seenKw || kw
				d.params = append(d.params, macroParam{name: name, def: strings.TrimSpace(def), kw: kw})
			}
			rest = strings.TrimSpace(rest[e:])
		}
	}
	if !bad && strings.HasPrefix(rest, "/") {
		x.s.Log.Warn(x.line, fmt.Sprintf("Options on the %%MACRO statement for %s (%s) are ignored.", d.name, strings.TrimSpace(rest[1:])))
		rest = ""
	}
	if bad || rest != "" || macroFuncs[d.name] {
		x.err(fmt.Sprintf("The %%MACRO statement is not valid: %%MACRO %s", hdr))
		// skip the body so its statements do not run as open code
		if _, after := blockEnd(f.src, f.pos, "MACRO", "MEND"); after >= 0 {
			f.skipTo(after)
		}
		return
	}
	end, after := blockEnd(f.src, f.pos, "MACRO", "MEND")
	if end < 0 {
		x.err(fmt.Sprintf("The macro %s has no %%MEND statement; its definition was ignored.", d.name))
		f.skipTo(len(f.src))
		return
	}
	// Blanks and newlines between the header's ';' and the first token, and
	// between the last token and %MEND, are layout of the definition, not
	// part of the macro's text; %STR( ) keeps an intentional edge space.
	d.body = strings.Trim(f.src[f.pos:end], " \t\r\n")
	f.skipTo(after)
	x.s.macroDefs[d.name] = d
}

// kwArg splits a keyword argument "name=value".
func kwArg(a string) (name, val string, ok bool) {
	i := strings.IndexByte(a, '=')
	if i < 0 {
		return "", "", false
	}
	name = strings.ToUpper(strings.TrimSpace(a[:i]))
	return name, strings.TrimSpace(a[i+1:]), validMacroName(name)
}

// callMacro invokes a user macro: it binds arguments and pushes the body.
func (x *expander) callMacro(f *mframe, d *macroDef) {
	src, q := f.src, f.pos
	if len(d.params) > 0 {
		q = skipBlanks(src, q)
	}
	var args []string
	if q < len(src) && src[q] == '(' {
		e := matchParen(src, q)
		if e < 0 {
			x.err(fmt.Sprintf("The call to macro %s has unbalanced parentheses.", d.name))
			f.skipTo(len(src))
			return
		}
		raw := src[q+1 : e-1]
		f.skipTo(e)
		var err error
		if args, err = macroArgs(x.expand(raw, false)); err != nil {
			x.err(fmt.Sprintf("Macro %s: %s", d.name, err))
			return
		}
		if len(d.params) == 0 && len(args) > 0 {
			x.err(fmt.Sprintf("Macro %s was called with arguments but has no parameters.", d.name))
			return
		}
	}
	locals := map[string]string{}
	var pos []string
	for _, p := range d.params {
		if !p.kw {
			pos = append(pos, p.name)
		}
	}
	set := map[string]bool{}
	pi, seenKw := 0, false
	for _, a := range args {
		if name, val, ok := kwArg(a); ok {
			found := false
			for _, p := range d.params {
				found = found || p.name == name
			}
			if !found {
				x.err(fmt.Sprintf("The keyword parameter %s was not defined with macro %s.", name, d.name))
				return
			}
			locals[name], set[name], seenKw = val, true, true
			continue
		}
		if seenKw {
			x.err(fmt.Sprintf("Macro %s: positional argument %q follows a keyword argument.", d.name, a))
			return
		}
		if pi >= len(pos) {
			x.err(fmt.Sprintf("Macro %s was called with too many positional arguments (it defines %d).", d.name, len(pos)))
			return
		}
		locals[pos[pi]], set[pos[pi]] = a, true
		pi++
	}
	for _, p := range d.params {
		switch {
		case set[p.name]:
		case p.kw:
			locals[p.name] = strings.TrimSpace(x.expand(p.def, false))
		default:
			locals[p.name] = ""
		}
	}
	if x.push(&mframe{src: d.body, line: x.line, fixed: true, macro: true}) {
		x.s.macroLocals = append(x.s.macroLocals, locals)
	}
}

// truth evaluates a %IF / %WHILE / %UNTIL condition.
func (x *expander) truth(cond string) (val, ok bool) {
	r, err := macroCompute(x.s, "EVAL", x.expand(cond, false))
	if err != nil {
		x.err(err.Error())
		return false, false
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(unmaskMacro(r)), 64)
	if err != nil {
		x.err(fmt.Sprintf("The condition %q must evaluate to a number, not %q.", strings.TrimSpace(unmaskMacro(cond)), unmaskMacro(r)))
		return false, false
	}
	return v != 0, true
}

// calcInt evaluates already expanded text as an integer expression.
func (x *expander) calcInt(expanded string) (int, error) {
	r, err := macroCompute(x.s, "EVAL", expanded)
	if err != nil {
		return 0, err
	}
	v, err := strconv.Atoi(strings.TrimSpace(unmaskMacro(r)))
	if err != nil {
		return 0, fmt.Errorf("An integer value is required but %q was found.", unmaskMacro(expanded))
	}
	return v, nil
}

func (x *expander) evalInt(expanded string) (int, bool) {
	v, err := x.calcInt(expanded)
	if err != nil {
		x.err(err.Error())
	}
	return v, err == nil
}

// sub pushes src[from:to] of f as a frame (optionally a loop body).
func (x *expander) sub(f *mframe, from, to int, lp *mloop) {
	if from >= to && lp == nil {
		return
	}
	line := f.line
	if !f.fixed {
		line += strings.Count(f.src[f.pos:from], "\n")
	}
	x.push(&mframe{src: f.src[from:to], line: line, fixed: f.fixed, loop: lp})
}

func (x *expander) doIf(f *mframe) {
	src := f.src
	l := mlex{src: src, pos: f.pos}
	thenAt := -1
	for thenAt < 0 {
		switch k, w := l.next(); {
		case k == 'w' && w == "THEN":
			thenAt = l.start
		case k != 'w':
			x.err("The %IF statement has no %THEN clause; the rest of the input was skipped.")
			f.skipTo(len(src))
			return
		}
	}
	cond, thenFrom := src[f.pos:thenAt], l.pos
	thenTo := skipUnit(src, thenFrom)
	if thenTo < 0 {
		x.err("The %THEN clause is not terminated by a semicolon or %END; the rest of the input was skipped.")
		f.skipTo(len(src))
		return
	}
	all, elseFrom := thenTo, -1
	if ee, ok := elseAt(src, thenTo); ok {
		if all = skipUnit(src, ee); all < 0 {
			x.err("The %ELSE clause is not terminated by a semicolon or %END; the rest of the input was skipped.")
			f.skipTo(len(src))
			return
		}
		elseFrom = ee
	}
	if t, ok := x.truth(cond); ok {
		if t {
			x.sub(f, thenFrom, thenTo, nil)
		} else if elseFrom >= 0 {
			x.sub(f, elseFrom, all, nil)
		}
	}
	f.skipTo(all)
}

// indexWord finds the %word w (upper-case) in up outside identifier runs.
func indexWord(up, w string) int {
	for off := 0; ; {
		i := strings.Index(up[off:], w)
		if i < 0 {
			return -1
		}
		i += off
		if e := i + len(w); e >= len(up) || !isIdentChar(up[e]) {
			return i
		}
		off = i + len(w)
	}
}

// parseLoop interprets the header of an iterative, %WHILE or %UNTIL %DO.
func (x *expander) parseLoop(h string) *mloop {
	up := strings.ToUpper(h)
	if strings.HasPrefix(up, "%WHILE") || strings.HasPrefix(up, "%UNTIL") {
		rest := strings.TrimSpace(h[6:])
		if e := matchParen(rest, 0); strings.HasPrefix(rest, "(") && e == len(rest) {
			return &mloop{kind: byte(up[1] + 'a' - 'A'), cond: rest[1 : e-1]}
		}
		x.err(fmt.Sprintf("The %%DO %s condition must be enclosed in parentheses.", up[1:6]))
		return nil
	}
	eq := strings.IndexByte(h, '=')
	iTo := indexWord(up, "%TO")
	if eq < 0 || iTo < eq {
		x.err(fmt.Sprintf("The %%DO statement is not valid: %%DO %s", h))
		return nil
	}
	lp := &mloop{kind: 'i', by: 1, name: strings.ToUpper(strings.TrimSpace(unmaskMacro(x.expand(h[:eq], false))))}
	if !validMacroName(lp.name) {
		x.err(fmt.Sprintf("Invalid %%DO loop variable name %q.", lp.name))
		return nil
	}
	toEnd, by := len(h), ""
	if iBy := indexWord(up, "%BY"); iBy > iTo {
		toEnd, by = iBy, h[iBy+3:]
	}
	var ok bool
	if lp.cur, ok = x.evalInt(x.expand(h[eq+1:iTo], false)); !ok {
		return nil
	}
	if lp.end, ok = x.evalInt(x.expand(h[iTo+3:toEnd], false)); !ok {
		return nil
	}
	if by != "" {
		if lp.by, ok = x.evalInt(x.expand(by, false)); !ok {
			return nil
		}
		if lp.by == 0 {
			x.err("The %BY value of a %DO loop must not be zero.")
			return nil
		}
	}
	return lp
}

// inRange reports whether the iterative loop variable is still within its bounds.
func (lp *mloop) inRange() bool {
	return lp.by > 0 && lp.cur <= lp.end || lp.by < 0 && lp.cur >= lp.end
}

func (x *expander) doDo(f *mframe) {
	hdr, ok := x.stmtText(f)
	if !ok {
		return
	}
	end, after := blockEnd(f.src, f.pos, "DO", "END")
	if end < 0 {
		x.err("The %DO statement has no matching %END; the rest of the input was skipped.")
		f.skipTo(len(f.src))
		return
	}
	var lp *mloop
	if h := strings.TrimSpace(hdr); h != "" {
		if lp = x.parseLoop(h); lp == nil {
			f.skipTo(after)
			return
		}
		run := true
		switch lp.kind {
		case 'i':
			if run = lp.inRange(); run {
				x.s.macroSet(lp.name, strconv.Itoa(lp.cur))
			}
		case 'w':
			run, _ = x.truth(lp.cond)
		}
		if !run {
			f.skipTo(after)
			return
		}
	}
	x.sub(f, f.pos, end, lp)
	f.skipTo(after)
}

// loopAgain decides whether the loop frame f runs another iteration.
func (x *expander) loopAgain(f *mframe) bool {
	lp := f.loop
	if lp.iterations++; lp.iterations >= maxMacroLoop {
		x.fatal(fmt.Sprintf("A %%DO loop ran more than %d iterations; processing stopped.", maxMacroLoop))
		return false
	}
	switch lp.kind {
	case 'i':
		if lp.cur += lp.by; !lp.inRange() {
			return false
		}
		x.s.macroSet(lp.name, strconv.Itoa(lp.cur))
	case 'w':
		if t, _ := x.truth(lp.cond); !t {
			return false
		}
	case 'u':
		if t, ok := x.truth(lp.cond); t || !ok {
			return false
		}
	}
	x.g.work += len(f.src) + 1
	if x.g.work > maxMacroWork {
		x.fatal("Macro expansion limit exceeded (runaway loop or recursion?); processing stopped.")
		return false
	}
	f.pos, f.line = 0, f.line0
	return true
}

// doFunc evaluates a built-in macro function call and delivers its result.
func (x *expander) doFunc(f *mframe, w string) {
	src, p := f.src, skipBlanks(f.src, f.pos)
	if p >= len(src) || src[p] != '(' {
		x.err(fmt.Sprintf("The macro function %%%s requires an argument list in parentheses.", w))
		return
	}
	e := matchParen(src, p)
	if e < 0 {
		x.err(fmt.Sprintf("The macro function %%%s has unbalanced parentheses.", w))
		f.skipTo(len(src))
		return
	}
	raw := src[p+1 : e-1]
	f.skipTo(e)
	res, rescan, ok := x.macroFunc(w, raw)
	switch {
	case !ok || res == "":
	case rescan:
		x.push(&mframe{src: res, line: x.line, fixed: true})
	default:
		x.pushLit(res)
	}
}

func (x *expander) macroFunc(w, raw string) (res string, rescan, ok bool) {
	switch w {
	case "STR":
		return x.expand(maskStr(raw, false), false), false, true
	case "NRSTR":
		return maskStr(raw, true), false, true
	case "QUOTE":
		return maskChars(x.expand(raw, true), ";,'\"()"), false, true
	case "UNQUOTE":
		return unmaskMacro(x.expand(raw, false)), true, true
	case "EVAL", "SYSEVALF", "SYSFUNC":
		r, err := macroCompute(x.s, w, x.expand(raw, false))
		if err != nil {
			x.err(err.Error())
			return "", false, false
		}
		return r, false, true
	}
	return "", false, false
}

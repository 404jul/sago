package sas

import "strings"

// datalinesKw lists the statements whose following lines are raw data.
var datalinesKw = map[string]bool{"DATALINES": true, "CARDS": true, "LINES": true, "DATALINES4": true, "CARDS4": true, "LINES4": true}

func isBlank(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

func skipBlanks(src string, p int) int {
	for p < len(src) && isBlank(src[p]) {
		p++
	}
	return p
}

// endOfStmt returns the offset just past the next ';' at or after p (len(src) if none).
func endOfStmt(src string, p int) int {
	if i := strings.IndexByte(src[p:], ';'); i >= 0 {
		return p + i + 1
	}
	return len(src)
}

// skipQuoted returns the offset after the quoted string opening at src[p].
// An unterminated quote is treated as an ordinary character.
func skipQuoted(src string, p int, oneLine bool) int {
	rest := src[p+1:]
	lim := len(rest)
	if oneLine {
		if i := strings.IndexByte(rest, '\n'); i >= 0 {
			lim = i
		}
	}
	if i := strings.IndexByte(rest[:lim], src[p]); i >= 0 {
		return p + 1 + i + 1
	}
	return p + 1
}

// matchParen returns the offset after the ')' matching the '(' at src[p], or -1.
// Quoted strings and %-escaped characters are skipped.
func matchParen(src string, p int) int {
	depth := 0
	for i := p; i < len(src); i++ {
		switch c := src[i]; {
		case c == '%' && i+1 < len(src) && strings.IndexByte(maskSet, src[i+1]) >= 0:
			i++
		case c == '\'' || c == '"':
			i = skipQuoted(src, i, true) - 1
		case c == '(':
			depth++
		case c == ')':
			if depth--; depth == 0 {
				return i + 1
			}
		}
	}
	return -1
}

// skipDatalines returns the offset after the raw data lines that follow a
// DATALINES-type statement ending just before p (the rest of that line is dropped).
func skipDatalines(src string, p int, four bool) int {
	i := strings.IndexByte(src[p:], '\n')
	if i < 0 {
		return len(src)
	}
	p += i + 1
	for p < len(src) {
		e := len(src)
		if i := strings.IndexByte(src[p:], '\n'); i >= 0 {
			e = p + i
		}
		line := src[p:e]
		p = min(e+1, len(src))
		if four && strings.HasPrefix(strings.TrimSpace(line), ";;;;") || !four && strings.Contains(line, ";") {
			break
		}
	}
	return p
}

// mlex scans source at the macro level: it reports %words and statement ends
// while skipping quotes, comments, %word(...) argument lists and DATALINES blocks.
type mlex struct {
	src     string
	pos     int
	start   int    // offset of the '%' of the last returned word
	stmt    bool   // at the start of a statement
	first   string // first word of the current statement
	oneLine bool   // quoted strings must close on their own line
}

// next returns 'w' with the upper-cased word for %word, ';' at a statement end, or 0 at the end of input.
func (l *mlex) next() (byte, string) {
	src := l.src
	for l.pos < len(src) {
		c := src[l.pos]
		switch {
		case isBlank(c):
			l.pos++
		case c == '/' && l.pos+1 < len(src) && src[l.pos+1] == '*':
			l.pos = skipBlockComment(src, l.pos)
		case c == '\'' || c == '"':
			l.stmt = false
			l.pos = skipQuoted(src, l.pos, l.oneLine)
		case c == '*' && l.stmt:
			l.pos = endOfStmt(src, l.pos)
		case c == ';':
			l.pos++
			if datalinesKw[l.first] {
				l.pos = skipDatalines(src, l.pos, strings.HasSuffix(l.first, "4"))
			}
			l.stmt, l.first = true, ""
			return ';', ""
		case c == '%' && l.pos+1 < len(src) && src[l.pos+1] == '*':
			l.pos = endOfStmt(src, l.pos+2)
		case c == '%' && l.pos+1 < len(src) && isIdentStart(src[l.pos+1]):
			j := l.pos + 2
			for j < len(src) && isIdentChar(src[j]) {
				j++
			}
			w := strings.ToUpper(src[l.pos+1 : j])
			l.start, l.pos, l.stmt = l.pos, j, false
			if j < len(src) && src[j] == '(' {
				if e := matchParen(src, j); e >= 0 {
					l.pos = e
				} else {
					l.pos = len(src)
				}
			}
			return 'w', w
		case isIdentStart(c):
			j := l.pos
			for j < len(src) && isIdentChar(src[j]) {
				j++
			}
			if l.stmt {
				l.first = strings.ToUpper(src[l.pos:j])
			}
			l.stmt, l.pos = false, j
		default:
			l.stmt = false
			l.pos++
		}
	}
	return 0, ""
}

// skipBlockComment returns the offset after the /* */ comment opening at p.
func skipBlockComment(src string, p int) int {
	if i := strings.Index(src[p+2:], "*/"); i >= 0 {
		return p + 2 + i + 2
	}
	return len(src)
}

// peekWord returns the upper-cased %word starting at the next significant
// character at or after p (skipping blanks and block comments) and its end.
func peekWord(src string, p int) (string, int) {
	for {
		p = skipBlanks(src, p)
		if strings.HasPrefix(src[p:], "/*") {
			p = skipBlockComment(src, p)
			continue
		}
		break
	}
	if p+1 < len(src) && src[p] == '%' && isIdentStart(src[p+1]) {
		j := p + 2
		for j < len(src) && isIdentChar(src[j]) {
			j++
		}
		return strings.ToUpper(src[p+1 : j]), j
	}
	return "", p
}

// elseAt reports whether a %ELSE follows p and returns the offset after it.
func elseAt(src string, p int) (int, bool) {
	w, e := peekWord(src, p)
	return e, w == "ELSE"
}

// endTail consumes the optional name and ';' that follow %END or %MEND.
func endTail(src string, p int, name bool) int {
	p = skipBlanks(src, p)
	if name {
		for p < len(src) && isIdentChar(src[p]) {
			p++
		}
		p = skipBlanks(src, p)
	}
	if p < len(src) && src[p] == ';' {
		return p + 1
	}
	return p
}

// blockEnd finds the %shut word matching an already-open %open at depth 1,
// scanning from pos. It returns the offset of the closing '%' and the offset
// after its terminating ';', or -1, -1 when the block is not closed.
func blockEnd(src string, pos int, open, shut string) (int, int) {
	l := mlex{src: src, pos: pos, stmt: true}
	for depth := 1; ; {
		k, w := l.next()
		switch {
		case k == 0:
			return -1, -1
		case k == 'w' && w == open:
			depth++
		case k == 'w' && w == shut:
			if depth--; depth == 0 {
				return l.start, endTail(src, l.pos, shut == "MEND")
			}
		}
	}
}

// skipUnit returns the offset after the %THEN/%ELSE unit starting at pos: a
// %DO block, a nested %IF chain, or a single statement. It returns -1 when
// the unit is not terminated.
func skipUnit(src string, pos int) int {
	w, we := peekWord(src, pos)
	switch w {
	case "DO":
		_, after := blockEnd(src, we, "DO", "END")
		return after
	case "IF":
		l := mlex{src: src, pos: we}
		for {
			k, w := l.next()
			if k == 0 || k == ';' {
				return -1
			}
			if k == 'w' && w == "THEN" {
				break
			}
		}
		end := skipUnit(src, l.pos)
		if end < 0 {
			return -1
		}
		if ee, ok := elseAt(src, end); ok {
			return skipUnit(src, ee)
		}
		return end
	}
	l := mlex{src: src, pos: pos, stmt: true}
	for {
		switch k, _ := l.next(); k {
		case ';':
			return l.pos
		case 0:
			return -1
		}
	}
}

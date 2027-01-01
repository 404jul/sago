package sas

import (
	"encoding/hex"
	"fmt"
	"math"
	"strings"
	"unicode"
)

type TokKind int

const (
	TIdent  TokKind = iota // names, keywords, lib.member, first.x, format names like best12.
	TNumber                // numeric literal; Text keeps source (e.g. "8.2", "15."); "." = missing
	TString                // quoted string; Text is unquoted content
	TOp                    // operator / punctuation
)

type Token struct {
	Kind TokKind
	Text string
	Num  float64 // TNumber value (also date/time literals)
	Line int
	// Quote is the quote char for strings ('\'' or '"'); Suffix is the literal
	// suffix for 'x'd / 'x't / 'x'dt / 'x'n literals.
	Quote  byte
	Suffix string
}

// Is reports whether the token is an identifier equal (case-insensitively) to one of words.
func (t Token) Is(words ...string) bool {
	if t.Kind != TIdent {
		return false
	}
	for _, w := range words {
		if strings.EqualFold(t.Text, w) {
			return true
		}
	}
	return false
}

// IsOp reports whether the token is the given operator.
func (t Token) IsOp(ops ...string) bool {
	if t.Kind != TOp {
		return false
	}
	for _, o := range ops {
		if t.Text == o {
			return true
		}
	}
	return false
}

// Upper returns the upper-cased token text.
func (t Token) Upper() string { return strings.ToUpper(t.Text) }

func (t Token) String() string {
	if t.Kind == TString {
		q := string(t.Quote)
		if q == "\x00" {
			q = "'"
		}
		return q + strings.ReplaceAll(t.Text, q, q+q) + q + t.Suffix
	}
	return t.Text
}

// Stmt is one SAS statement (without the terminating semicolon).
type Stmt struct {
	Toks      []Token
	Line      int
	Text      string   // source text after macro resolution
	Datalines []string // raw data lines following DATALINES/CARDS
	Label     string   // statement label ("x2x3: test ...")
}

// Keyword returns the upper-cased first identifier, or "" if none.
func (s *Stmt) Keyword() string {
	if len(s.Toks) == 0 || s.Toks[0].Kind != TIdent {
		if len(s.Toks) > 0 && s.Toks[0].IsOp("%") && len(s.Toks) > 1 {
			return "%" + s.Toks[1].Upper()
		}
		return ""
	}
	return s.Toks[0].Upper()
}

// Args returns tokens after the keyword.
func (s *Stmt) Args() []Token {
	if len(s.Toks) == 0 {
		return nil
	}
	return s.Toks[1:]
}

func (s *Stmt) String() string { return TokText(s.Toks) }

// TokText renders tokens back to source-like text.
func TokText(toks []Token) string {
	var b strings.Builder
	for i, t := range toks {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(t.String())
	}
	return b.String()
}

// legacySession wraps a macro table and log in a throwaway Session so the
// package-level helpers share the session macro engine.
func legacySession(macros map[string]string, log *Log) *Session {
	if log == nil {
		log = &Log{}
	}
	return &Session{Macros: macros, Log: log}
}

// SplitProgram splits source into statements, handling comments, quoted
// strings, macro code (%LET, %MACRO, %IF, %DO, ...), & references and
// DATALINES/CARDS blocks. The whole program is split before any statement
// runs; Session.RunProgram interleaves splitting with execution instead.
func SplitProgram(src string, macros map[string]string, log *Log) []*Stmt {
	var stmts []*Stmt
	legacySession(macros, log).scanProgram(src, func(st *Stmt) { stmts = append(stmts, st) })
	return stmts
}

// ResolveMacros replaces &name and &name. references (not inside single quotes).
func ResolveMacros(text string, macros map[string]string, log *Log) string {
	if !strings.Contains(text, "&") {
		return text
	}
	x := legacySession(macros, log).newExpander(true)
	return unmaskMacro(x.expand(text, false))
}

func autoMacro(name string) (string, bool) {
	switch name {
	case "SYSDATE9":
		return strings.ToUpper(nowFunc().Format("02Jan2006")), true
	case "SYSDATE":
		return strings.ToUpper(nowFunc().Format("02Jan06")), true
	case "SYSTIME":
		return nowFunc().Format("15:04"), true
	}
	return "", false
}

func isIdentStart(c byte) bool { return c == '_' || unicode.IsLetter(rune(c)) }
func isIdentChar(c byte) bool  { return c == '_' || unicode.IsLetter(rune(c)) || (c >= '0' && c <= '9') }
func isDigit(c byte) bool      { return c >= '0' && c <= '9' }

var multiOps = []string{"**", "||", "!!", "<=", ">=", "^=", "~=", "¬=", "=:", "<>", "><", "@@", "--"}

// Tokenize splits a statement's text into tokens.
func Tokenize(text string, line int) ([]Token, error) {
	var toks []Token
	ln := line
	n := len(text)
	for i := 0; i < n; {
		c := text[i]
		if c == '\n' {
			ln++
			i++
			continue
		}
		if c == ' ' || c == '\t' || c == '\r' || c == '\f' {
			i++
			continue
		}
		start := i
		switch {
		case isIdentStart(c):
			for i < n && isIdentChar(text[i]) {
				i++
			}
			// dotted continuation: lib.member, first.x, best12., date9., dollar8.2
			for i < n && text[i] == '.' {
				i++
				for i < n && isIdentChar(text[i]) {
					i++
				}
			}
			toks = append(toks, Token{Kind: TIdent, Text: text[start:i], Line: ln})
		case isDigit(c) || (c == '.' && i+1 < n && isDigit(text[i+1])):
			for i < n && isDigit(text[i]) {
				i++
			}
			if i < n && text[i] == '.' {
				i++
				for i < n && isDigit(text[i]) {
					i++
				}
			}
			if i < n && (text[i] == 'e' || text[i] == 'E') {
				j := i + 1
				if j < n && (text[j] == '+' || text[j] == '-') {
					j++
				}
				if j < n && isDigit(text[j]) {
					for j < n && isDigit(text[j]) {
						j++
					}
					i = j
				}
			}
			s := text[start:i]
			f, _ := parseNumber(strings.TrimSuffix(s, "."))
			if strings.HasSuffix(s, ".") && s != "." {
				f, _ = parseNumber(s[:len(s)-1])
			}
			// number immediately followed by letters (e.g. 1e, 10b) -> include as ident-ish token
			toks = append(toks, Token{Kind: TNumber, Text: s, Num: f, Line: ln})
		case c == '.':
			// missing value or special missing (.A ... .Z, ._)
			i++
			if i < n && (unicode.IsLetter(rune(text[i])) || text[i] == '_') && (i+1 >= n || !isIdentChar(text[i+1])) {
				i++
			}
			toks = append(toks, Token{Kind: TNumber, Text: ".", Num: math.NaN(), Line: ln})
		case c == '\'' || c == '"':
			q := c
			var b strings.Builder
			i++
			closed := false
			for i < n {
				if text[i] == q {
					if i+1 < n && text[i+1] == q {
						b.WriteByte(q)
						i += 2
						continue
					}
					i++
					closed = true
					break
				}
				if text[i] == '\n' {
					ln++
				}
				b.WriteByte(text[i])
				i++
			}
			if !closed {
				return toks, fmt.Errorf("unterminated quoted string")
			}
			tok := Token{Kind: TString, Text: b.String(), Line: ln, Quote: q}
			// literal suffixes: 'd 'dt 't 'n 'x
			j := i
			for j < n && unicode.IsLetter(rune(text[j])) {
				j++
			}
			suf := strings.ToLower(text[i:j])
			switch suf {
			case "d":
				d, ok := parseDateInformat(tok.Text, "DATE")
				if !ok {
					return toks, fmt.Errorf("invalid date constant '%s'd", tok.Text)
				}
				tok = Token{Kind: TNumber, Text: "'" + tok.Text + "'d", Num: d, Line: ln}
				i = j
			case "t":
				v, ok := ApplyInformat(tok.Text, &FormatSpec{Name: "TIME"}, false)
				if !ok {
					return toks, fmt.Errorf("invalid time constant '%s't", tok.Text)
				}
				tok = Token{Kind: TNumber, Text: "'" + tok.Text + "'t", Num: v.Num, Line: ln}
				i = j
			case "dt":
				dpart, tpart, _ := strings.Cut(tok.Text, ":")
				d, ok := parseDateInformat(dpart, "DATE")
				tv, ok2 := ApplyInformat(tpart, &FormatSpec{Name: "TIME"}, false)
				if !ok || !ok2 {
					return toks, fmt.Errorf("invalid datetime constant '%s'dt", tok.Text)
				}
				tok = Token{Kind: TNumber, Text: "'" + tok.Text + "'dt", Num: d*86400 + tv.Num, Line: ln}
				i = j
			case "n":
				tok = Token{Kind: TIdent, Text: tok.Text, Line: ln}
				i = j
			case "x":
				h, err := hex.DecodeString(tok.Text)
				if err != nil {
					return toks, fmt.Errorf("invalid hexadecimal constant '%s'x", tok.Text)
				}
				tok.Text = string(h)
				i = j
			}
			toks = append(toks, tok)
		default:
			matched := false
			for _, op := range multiOps {
				if strings.HasPrefix(text[i:], op) {
					// "--" only as a var-list operator between names; treat "a - -b" via spaces
					toks = append(toks, Token{Kind: TOp, Text: op, Line: ln})
					i += len(op)
					matched = true
					break
				}
			}
			if !matched {
				r := text[i]
				if r >= 0x80 { // UTF-8 multibyte, e.g. ¬
					_, size := decodeRune(text[i:])
					toks = append(toks, Token{Kind: TOp, Text: text[i : i+size], Line: ln})
					i += size
				} else {
					toks = append(toks, Token{Kind: TOp, Text: string(r), Line: ln})
					i++
				}
			}
		}
	}
	return toks, nil
}

func decodeRune(s string) (rune, int) {
	for i, r := range s {
		if i == 0 {
			size := len(string(r))
			return r, size
		}
	}
	return 0, 1
}

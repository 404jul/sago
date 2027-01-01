package sas

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// macroCompute evaluates the macro functions %EVAL, %SYSEVALF and %SYSFUNC.
// name is upper case; args is the text between the parentheses, with nested
// macro calls already expanded (special characters still masked).
func macroCompute(s *Session, name, args string) (string, error) {
	switch name {
	case "EVAL":
		return mexEval("EVAL", args, false)
	case "SYSEVALF":
		return mexSysevalf(args)
	case "SYSFUNC":
		return mexSysfunc(s, args)
	}
	return "", fmt.Errorf("The macro function %%%s is not supported.", name)
}

// ---------------------------------------------------------------- %EVAL / %SYSEVALF

type mexKind byte

const (
	mexInt mexKind = iota
	mexFloat
	mexText
)

// mexVal is an operand: an integer (%EVAL), a double (%SYSEVALF) or text.
type mexVal struct {
	k mexKind
	i int64
	f float64
	s string
}

// mexTok is an operator/parenthesis (op != "") or an operand word.
type mexTok struct {
	op     string
	word   string
	quoted bool
}

const mexEnd = "\x00"

type mexParser struct {
	fn    string
	src   string
	float bool
	toks  []mexTok
	pos   int
	depth int
}

func mexEval(fn, args string, float bool) (string, error) {
	src := strings.TrimSpace(args)
	if src == "" {
		return "", fmt.Errorf("The %%%s function has no expression to evaluate.", fn)
	}
	toks, err := mexTokens(src, float)
	if err != nil {
		return "", err
	}
	p := &mexParser{fn: fn, src: unmaskMacro(src), float: float, toks: toks}
	v, err := p.parseOr()
	if err != nil {
		return "", err
	}
	if p.pos < len(p.toks) {
		return "", fmt.Errorf("Required operator not found in expression: %s", p.src)
	}
	switch v.k {
	case mexInt:
		return strconv.FormatInt(v.i, 10), nil
	case mexFloat:
		return formatBest(v.f, 16), nil
	}
	return "", p.charErr()
}

func mexSysevalf(args string) (string, error) {
	if strings.TrimSpace(args) == "" {
		return mexEval("SYSEVALF", "", true)
	}
	parts, err := macroArgs(args)
	if err != nil {
		return "", err
	}
	if len(parts) > 2 {
		return "", fmt.Errorf("The %%SYSEVALF function takes an expression and an optional conversion type.")
	}
	conv := ""
	if len(parts) == 2 {
		conv = strings.ToUpper(strings.TrimSpace(unmaskMacro(parts[1])))
	}
	switch conv {
	case "", "BOOLEAN", "CEIL", "FLOOR", "INTEGER":
	default:
		return "", fmt.Errorf("Invalid conversion type %s in the %%SYSEVALF function; use BOOLEAN, CEIL, FLOOR or INTEGER.", conv)
	}
	res, err := mexEval("SYSEVALF", parts[0], true)
	if err != nil || conv == "" {
		return res, err
	}
	x := math.NaN() // "." is missing
	if res != "." {
		x, _ = strconv.ParseFloat(res, 64)
	}
	switch conv {
	case "BOOLEAN":
		return strconv.Itoa(mexBit(x != 0 && !math.IsNaN(x))), nil
	case "CEIL":
		x = math.Ceil(x - 1e-12*math.Max(1, math.Abs(x)))
	case "FLOOR":
		x = math.Floor(x + 1e-12*math.Max(1, math.Abs(x)))
	case "INTEGER":
		x = math.Trunc(x)
	}
	return formatBest(x, 16), nil
}

func mexBit(b bool) int {
	if b {
		return 1
	}
	return 0
}

// mexTokens splits an expression into operands, operators and parentheses.
// Mnemonic operators (AND OR NOT EQ NE LT GT LE GE) become their symbols.
func mexTokens(src string, float bool) ([]mexTok, error) {
	var toks []mexTok
	for i := 0; i < len(src); {
		c := src[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c == '\'' || c == '"':
			j := i + 1
			for ; j < len(src); j++ {
				if src[j] != c {
					continue
				}
				if j+1 < len(src) && src[j+1] == c {
					j++
					continue
				}
				break
			}
			if j >= len(src) {
				return nil, fmt.Errorf("A quoted string in the expression has no closing quote: %s", unmaskMacro(src))
			}
			toks = append(toks, mexTok{word: src[i : j+1], quoted: true})
			i = j + 1
		default:
			if op := mexOpAt(src[i:]); op != "" {
				toks = append(toks, mexTok{op: mexNorm(op)})
				i += len(op)
				continue
			}
			j := i
			for j < len(src) && !mexBreak(src[j:]) {
				j++
				// 1e-3: the sign belongs to the exponent
				if float && (src[j-1] == 'e' || src[j-1] == 'E') && j+1 < len(src) &&
					(src[j] == '+' || src[j] == '-') && src[j+1] >= '0' && src[j+1] <= '9' &&
					mexNumChars(src[i:j-1]) {
					j++
				}
			}
			w := src[i:j]
			switch u := strings.ToUpper(w); u {
			case "AND", "OR", "NOT", "EQ", "NE", "LT", "GT", "LE", "GE":
				toks = append(toks, mexTok{op: mexNorm(u)})
			default:
				toks = append(toks, mexTok{word: w})
			}
			i = j
		}
	}
	return toks, nil
}

func mexNumChars(s string) bool {
	if s == "" || !(s[0] == '.' || (s[0] >= '0' && s[0] <= '9')) {
		return false
	}
	for i := range len(s) {
		if s[i] != '.' && (s[i] < '0' || s[i] > '9') {
			return false
		}
	}
	return true
}

// mexOpAt returns the symbolic operator at the start of s, if any.
func mexOpAt(s string) string {
	for _, op := range [...]string{"**", "<=", ">=", "^=", "~=", "¬=", "¬"} {
		if strings.HasPrefix(s, op) {
			return op
		}
	}
	if strings.IndexByte("+-*/<>=&|^~()", s[0]) >= 0 {
		return s[:1]
	}
	return ""
}

func mexBreak(s string) bool {
	switch s[0] {
	case ' ', '\t', '\n', '\r', '\'', '"':
		return true
	}
	return mexOpAt(s) != ""
}

func mexNorm(op string) string {
	switch op {
	case "^=", "~=", "¬=", "NE":
		return "NE"
	case "~", "¬", "^", "NOT":
		return "^"
	case "AND":
		return "&"
	case "OR":
		return "|"
	case "EQ":
		return "="
	case "LT":
		return "<"
	case "GT":
		return ">"
	case "LE":
		return "<="
	case "GE":
		return ">="
	}
	return op
}

func mexIsCmp(op string) bool {
	switch op {
	case "<", ">", "<=", ">=", "=", "NE":
		return true
	}
	return false
}

func (p *mexParser) peek() mexTok {
	if p.pos < len(p.toks) {
		return p.toks[p.pos]
	}
	return mexTok{op: mexEnd}
}

// accept consumes the next token if it is one of the operators.
func (p *mexParser) accept(ops ...string) (string, bool) {
	t := p.peek()
	if t.op == "" {
		return "", false
	}
	for _, o := range ops {
		if t.op == o {
			p.pos++
			return o, true
		}
	}
	return "", false
}

func (p *mexParser) charErr() error {
	where := "%EVAL function or %IF condition"
	if p.fn != "EVAL" {
		where = "%" + p.fn + " function"
	}
	return fmt.Errorf("A character operand was found in the %s where a numeric operand is required. The condition was: %s", where, p.src)
}

func (p *mexParser) parseOr() (mexVal, error) {
	l, err := p.parseAnd()
	for err == nil {
		if _, ok := p.accept("|"); !ok {
			break
		}
		var r mexVal
		if r, err = p.parseAnd(); err == nil {
			l, err = p.logic(l, r, false)
		}
	}
	return l, err
}

func (p *mexParser) parseAnd() (mexVal, error) {
	l, err := p.parseCmp()
	for err == nil {
		if _, ok := p.accept("&"); !ok {
			break
		}
		var r mexVal
		if r, err = p.parseCmp(); err == nil {
			l, err = p.logic(l, r, true)
		}
	}
	return l, err
}

// operandEnds reports whether the next token cannot start an operand, so a
// comparison side is empty text (%EVAL only).
func (p *mexParser) operandEnds() bool {
	op := p.peek().op
	return op == mexEnd || op == ")" || op == "&" || op == "|" || mexIsCmp(op)
}

func (p *mexParser) parseCmp() (mexVal, error) {
	l := mexVal{k: mexText}
	if p.float || !mexIsCmp(p.peek().op) {
		var err error
		if l, err = p.parseAdd(); err != nil {
			return l, err
		}
	}
	for {
		t := p.peek()
		if !mexIsCmp(t.op) {
			return l, nil
		}
		p.pos++
		r := mexVal{k: mexText}
		if p.float || !p.operandEnds() {
			var err error
			if r, err = p.parseAdd(); err != nil {
				return r, err
			}
		}
		l = p.compare(t.op, l, r)
	}
}

func (p *mexParser) parseAdd() (mexVal, error) {
	l, err := p.parseMul()
	for err == nil {
		op, ok := p.accept("+", "-")
		if !ok {
			break
		}
		var r mexVal
		if r, err = p.parseMul(); err == nil {
			l, err = p.arith(op, l, r)
		}
	}
	return l, err
}

func (p *mexParser) parseMul() (mexVal, error) {
	l, err := p.parseUnary()
	for err == nil {
		op, ok := p.accept("*", "/")
		if !ok {
			break
		}
		var r mexVal
		if r, err = p.parseUnary(); err == nil {
			l, err = p.arith(op, l, r)
		}
	}
	return l, err
}

func (p *mexParser) parseUnary() (mexVal, error) {
	if p.depth++; p.depth > 200 {
		return mexVal{}, fmt.Errorf("The expression is nested too deeply: %s", p.src)
	}
	defer func() { p.depth-- }()
	op, ok := p.accept("+", "-", "^")
	if !ok {
		return p.parsePow()
	}
	x, err := p.parseUnary()
	if err != nil {
		return x, err
	}
	if x, err = p.numeric(x); err != nil {
		return x, err
	}
	switch op {
	case "-":
		if x.k == mexInt {
			if x.i == math.MinInt64 {
				return x, p.overflow()
			}
			x.i = -x.i
		} else {
			x.f = -x.f
		}
	case "^":
		return p.boolean(!p.truth(x)), nil
	}
	return x, nil
}

func (p *mexParser) parsePow() (mexVal, error) {
	b, err := p.parsePrimary()
	if err != nil {
		return b, err
	}
	if _, ok := p.accept("**"); !ok {
		return b, nil
	}
	e, err := p.parseUnary() // right associative, sign allowed in the exponent
	if err != nil {
		return e, err
	}
	return p.arith("**", b, e)
}

func (p *mexParser) parsePrimary() (mexVal, error) {
	t := p.peek()
	if t.op == "(" {
		p.pos++
		v, err := p.parseOr()
		if err != nil {
			return v, err
		}
		if _, ok := p.accept(")"); !ok {
			return v, fmt.Errorf("A closing parenthesis is missing in expression: %s", p.src)
		}
		return v, nil
	}
	if t.op != "" {
		return mexVal{}, fmt.Errorf("A missing operand was found in expression: %s", p.src)
	}
	p.pos++
	if p.float {
		if t.quoted {
			return mexVal{}, p.charErr()
		}
		if t.word == "." {
			return mexVal{k: mexFloat, f: math.NaN()}, nil
		}
		if !mexDecimal(t.word) {
			return mexVal{}, p.charErr()
		}
		f, err := strconv.ParseFloat(t.word, 64)
		if err != nil && !math.IsInf(f, 0) {
			return mexVal{}, p.charErr()
		}
		return mexVal{k: mexFloat, f: f}, nil
	}
	if !t.quoted && mexDigits(t.word) {
		i, err := strconv.ParseInt(t.word, 10, 64)
		if err != nil {
			return mexVal{}, p.overflow()
		}
		return mexVal{k: mexInt, i: i}, nil
	}
	return mexVal{k: mexText, s: t.word}, nil
}

func mexDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// mexDecimal reports whether s is digits[.digits][e[+-]digits] (or .digits).
func mexDecimal(s string) bool {
	i, d := 0, 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i, d = i+1, d+1
	}
	if i < len(s) && s[i] == '.' {
		i++
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i, d = i+1, d+1
		}
	}
	if d == 0 {
		return false
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		i++
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			i++
		}
		e := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == e {
			return false
		}
	}
	return i == len(s)
}

func (p *mexParser) overflow() error {
	return fmt.Errorf("The result of an operation in the %%%s function is outside the range of supported numbers: %s", p.fn, p.src)
}

func (p *mexParser) numeric(v mexVal) (mexVal, error) {
	if v.k == mexText {
		return v, p.charErr()
	}
	return v, nil
}

func (p *mexParser) truth(v mexVal) bool {
	if v.k == mexInt {
		return v.i != 0
	}
	return v.f != 0 && !math.IsNaN(v.f)
}

func (p *mexParser) boolean(b bool) mexVal {
	if p.float {
		return mexVal{k: mexFloat, f: float64(mexBit(b))}
	}
	return mexVal{k: mexInt, i: int64(mexBit(b))}
}

func (p *mexParser) logic(l, r mexVal, and bool) (mexVal, error) {
	var err error
	if l, err = p.numeric(l); err != nil {
		return l, err
	}
	if r, err = p.numeric(r); err != nil {
		return r, err
	}
	if and {
		return p.boolean(p.truth(l) && p.truth(r)), nil
	}
	return p.boolean(p.truth(l) || p.truth(r)), nil
}

// compare orders two operands; in %EVAL anything but two integers compares as text.
func (p *mexParser) compare(op string, l, r mexVal) mexVal {
	var c int
	switch {
	case l.k == mexFloat:
		c = mexCmpF(l.f, r.f)
	case l.k == mexInt && r.k == mexInt:
		c = mexCmpI(l.i, r.i)
	default:
		c = strings.Compare(strings.TrimRight(p.text(l), " "), strings.TrimRight(p.text(r), " "))
	}
	var b bool
	switch op {
	case "<":
		b = c < 0
	case ">":
		b = c > 0
	case "<=":
		b = c <= 0
	case ">=":
		b = c >= 0
	case "=":
		b = c == 0
	default:
		b = c != 0
	}
	return p.boolean(b)
}

func (p *mexParser) text(v mexVal) string {
	if v.k == mexInt {
		return strconv.FormatInt(v.i, 10)
	}
	return unmaskMacro(v.s)
}

func mexCmpI(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// mexCmpF orders doubles with missing (NaN) lowest, as SAS does.
func mexCmpF(a, b float64) int {
	an, bn := math.IsNaN(a), math.IsNaN(b)
	switch {
	case an && bn:
		return 0
	case an:
		return -1
	case bn:
		return 1
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func (p *mexParser) arith(op string, l, r mexVal) (mexVal, error) {
	var err error
	if l, err = p.numeric(l); err != nil {
		return l, err
	}
	if r, err = p.numeric(r); err != nil {
		return r, err
	}
	if p.float {
		var f float64
		switch op {
		case "+":
			f = l.f + r.f
		case "-":
			f = l.f - r.f
		case "*":
			f = l.f * r.f
		case "/":
			if r.f == 0 {
				f = math.NaN()
			} else {
				f = l.f / r.f
			}
		default:
			f = math.Pow(l.f, r.f)
		}
		if math.IsInf(f, 0) {
			f = math.NaN()
		}
		return mexVal{k: mexFloat, f: f}, nil
	}
	a, b := l.i, r.i
	var z int64
	ok := true
	switch op {
	case "+":
		z = a + b
		ok = (z > a) == (b > 0)
	case "-":
		z = a - b
		ok = (z < a) == (b > 0)
	case "*":
		z, ok = mexMul(a, b)
	case "/":
		if b == 0 {
			return l, fmt.Errorf("Division by zero detected in %%EVAL function: %s", p.src)
		}
		if a == math.MinInt64 && b == -1 {
			ok = false
		} else {
			z = a / b // truncates toward zero
		}
	default:
		if z, ok, err = mexPow(a, b); err != nil {
			return l, fmt.Errorf("Division by zero detected in %%EVAL function: %s", p.src)
		}
	}
	if !ok {
		return l, p.overflow()
	}
	return mexVal{k: mexInt, i: z}, nil
}

func mexMul(a, b int64) (int64, bool) {
	if a == 0 || b == 0 {
		return 0, true
	}
	z := a * b
	if z/b != a || (a == -1 && b == math.MinInt64) || (b == -1 && a == math.MinInt64) {
		return 0, false
	}
	return z, true
}

// mexPow is integer exponentiation; a negative exponent truncates to 0 (or ±1).
func mexPow(b, e int64) (int64, bool, error) {
	if e < 0 {
		switch b {
		case 0:
			return 0, true, fmt.Errorf("zero to a negative power")
		case 1:
			return 1, true, nil
		case -1:
			if e%2 == 0 {
				return 1, true, nil
			}
			return -1, true, nil
		}
		return 0, true, nil
	}
	z := int64(1)
	for ok := true; e > 0; e >>= 1 {
		if e&1 == 1 {
			if z, ok = mexMul(z, b); !ok {
				return 0, false, nil
			}
		}
		if e > 1 {
			if b, ok = mexMul(b, b); !ok {
				return 0, false, nil
			}
		}
	}
	return z, true, nil
}

// ---------------------------------------------------------------- %SYSFUNC

// Functions whose arguments are all text, and functions whose first argument
// is text; other numeric-looking arguments are passed as numbers.
var (
	sfTextAll = mexSet("CAT", "CATS", "CATT", "CATX", "COMPRESS", "INDEX", "INDEXC", "FIND", "COUNT",
		"TRANWRD", "TRANSTRN", "TRANSLATE", "COALESCEC")
	sfText0 = mexSet("UPCASE", "LOWCASE", "PROPCASE", "TRIM", "TRIMN", "STRIP", "LEFT", "RIGHT", "LENGTH",
		"LENGTHC", "LENGTHN", "SUBSTR", "SUBSTRN", "SCAN", "COUNTW", "REVERSE", "REPEAT", "INPUT", "INPUTN",
		"INPUTC", "PUTC")
	sfFormatArg = mexSet("PUT", "PUTN", "PUTC", "INPUT", "INPUTN", "INPUTC")
)

// sfMaxText is the longest macro text value; a larger function result is rejected
// before it is built.
const sfMaxText = 65534

// Format widths and decimal counts outside SAS's limits are rejected before a format
// is applied (an unbounded width would be padded out in memory).
const (
	sfMaxFormatW = 32767
	sfMaxFormatD = 31
)

// sfDigammaMin bounds DIGAMMA's argument: below it the recurrence that shifts the
// argument up to 6 takes too long (or never ends).
const sfDigammaMin = -1e7

// sfArity holds the argument counts {min, max} (max -1 = unlimited) of the functions
// that otherwise run on missing arguments or index past the ones given. Functions
// not listed accept any count.
var sfArity = map[string][2]int{
	"UPCASE": {1, 1}, "LOWCASE": {1, 1}, "PROPCASE": {1, 2}, "TRIM": {1, 1}, "TRIMN": {1, 1},
	"STRIP": {1, 1}, "LEFT": {1, 1}, "RIGHT": {1, 1}, "LENGTH": {1, 1}, "LENGTHC": {1, 1},
	"LENGTHN": {1, 1}, "REVERSE": {1, 1}, "BYTE": {1, 1}, "RANK": {1, 1},
	"SUBSTR": {2, 3}, "SUBSTRN": {2, 3}, "SCAN": {2, 4}, "COUNTW": {1, 3}, "INDEX": {2, 2},
	"INDEXC": {2, -1}, "FIND": {2, 4}, "COUNT": {2, 3}, "COMPRESS": {1, 3},
	"TRANWRD": {3, 3}, "TRANSTRN": {3, 3}, "TRANSLATE": {3, -1}, "REPEAT": {2, 2},
	"CAT": {1, -1}, "CATS": {1, -1}, "CATT": {1, -1}, "CATX": {2, -1},
	"COALESCE": {1, -1}, "COALESCEC": {1, -1}, "PCTL": {2, -1}, "MISSING": {1, 1},
	"PUT": {2, 2}, "PUTN": {2, 4}, "PUTC": {2, 4}, "INPUT": {2, 2}, "INPUTN": {2, 4}, "INPUTC": {2, 4},
	"IFN": {3, 4}, "IFC": {3, 4}, "MOD": {2, 2}, "ROUND": {1, 2}, "COMB": {2, 2}, "PERM": {1, 2},
	"BETA": {2, 2}, "TINV": {2, 2}, "CINV": {2, 2}, "FINV": {3, 3}, "BETAINV": {3, 3}, "QTUKEY": {3, 3},
	"ABS": {1, 1}, "SQRT": {1, 1}, "EXP": {1, 1}, "LOG": {1, 1}, "LOG10": {1, 1}, "LOG2": {1, 1},
	"LOG1PX": {1, 1}, "SIN": {1, 1}, "COS": {1, 1}, "TAN": {1, 1}, "ARSIN": {1, 1}, "ARCOS": {1, 1},
	"ATAN": {1, 1}, "SINH": {1, 1}, "COSH": {1, 1}, "TANH": {1, 1}, "ATANH": {1, 1}, "INT": {1, 1},
	"INTZ": {1, 1}, "SIGN": {1, 1}, "GAMMA": {1, 1}, "LGAMMA": {1, 1}, "DIGAMMA": {1, 1}, "FACT": {1, 1},
	"PROBNORM": {1, 1}, "PROBIT": {1, 1},
	"TODAY": {0, 0}, "DATE": {0, 0}, "YEAR": {1, 1}, "MONTH": {1, 1}, "DAY": {1, 1}, "QTR": {1, 1},
	"WEEKDAY": {1, 1}, "DATEPART": {1, 1}, "TIMEPART": {1, 1}, "MDY": {3, 3}, "HMS": {3, 3},
	"DHMS": {4, 4}, "INTCK": {3, 4}, "INTNX": {3, 4},
}

func mexSet(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}

// mexSysfunc handles "func(args)" or "func(args), format".
func mexSysfunc(s *Session, args string) (string, error) {
	src := strings.TrimSpace(args)
	name, inner, rest, ok := sfSplitCall(src)
	if !ok {
		if src == "" {
			return "", fmt.Errorf("The %%SYSFUNC function requires a function call.")
		}
		return "", fmt.Errorf("The %%SYSFUNC argument must be a function call such as upcase(text): %s", unmaskMacro(src))
	}
	v, err := sfCall(s, name, inner, 0)
	if err != nil {
		return "", err
	}
	rest = strings.TrimSpace(rest)
	if rest == "" {
		return sfText(v), nil
	}
	if rest[0] != ',' {
		return "", fmt.Errorf("Unexpected text after the function call in %%SYSFUNC: %s", unmaskMacro(rest))
	}
	ftxt := strings.TrimSpace(unmaskMacro(rest[1:]))
	if ftxt == "" {
		return sfText(v), nil
	}
	if !strings.Contains(ftxt, ".") {
		ftxt += "."
	}
	f, err := sfParseFormat(ftxt)
	if err != nil {
		return "", err
	}
	out := FormatValue(v, f)
	if !v.Char && f.HasW && len(out) < f.W {
		out = strings.Repeat(" ", f.W-len(out)) + out // numeric formats right-align in their width
	}
	return out, nil
}

// sfParseFormat parses a format or informat and rejects one whose width or decimal
// count is outside SAS's limits.
func sfParseFormat(text string) (*FormatSpec, error) {
	f := ParseFormat(text)
	if f == nil {
		return nil, fmt.Errorf("Format %s is invalid in the %%SYSFUNC function.", text)
	}
	if f.HasW && (f.W < 1 || f.W > sfMaxFormatW) || f.HasD && (f.D < 0 || f.D > sfMaxFormatD) {
		return nil, fmt.Errorf("Format %s is invalid in the %%SYSFUNC function: the width must be 1 to %d and the decimals 0 to %d.",
			text, sfMaxFormatW, sfMaxFormatD)
	}
	return f, nil
}

// sfText renders a function result without a format: characters as returned,
// numbers as BEST12. without padding.
func sfText(v Value) string {
	if v.Char {
		return v.Str
	}
	return v.AsStr()
}

// sfSplitCall parses `name(inner)rest`.
func sfSplitCall(src string) (name, inner, rest string, ok bool) {
	i := 0
	for i < len(src) && (src[i] == '_' || src[i] >= 'a' && src[i] <= 'z' || src[i] >= 'A' && src[i] <= 'Z' ||
		i > 0 && src[i] >= '0' && src[i] <= '9') {
		i++
	}
	if i == 0 {
		return
	}
	j := i
	for j < len(src) && (src[j] == ' ' || src[j] == '\t' || src[j] == '\n') {
		j++
	}
	if j >= len(src) || src[j] != '(' {
		return
	}
	end := sfMatchParen(src, j)
	if end < 0 {
		return
	}
	return src[:i], src[j+1 : end], src[end+1:], true
}

// sfMatchParen returns the index of the parenthesis closing src[open], or -1.
// An unterminated quote character is treated as ordinary text.
func sfMatchParen(src string, open int) int {
	depth := 0
	for i := open; i < len(src); i++ {
		switch c := src[i]; c {
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				return i
			}
		case '\'', '"':
			if j := sfCloseQuote(src, i); j > 0 {
				i = j
			}
		}
	}
	return -1
}

// sfCloseQuote returns the index of the quote closing the one at src[i] (doubled quotes
// escape), or -1.
func sfCloseQuote(src string, i int) int {
	q := src[i]
	for j := i + 1; j < len(src); j++ {
		if src[j] != q {
			continue
		}
		if j+1 < len(src) && src[j+1] == q {
			j++
			continue
		}
		return j
	}
	return -1
}

// sfCall runs a registered SAS function on text arguments (which may be
// quoted or themselves function calls).
func sfCall(s *Session, name, inner string, depth int) (Value, error) {
	if depth > 50 {
		return Value{}, fmt.Errorf("Function calls in %%SYSFUNC are nested too deeply.")
	}
	up := strings.ToUpper(name)
	fn, ok := Funcs[up]
	if !ok {
		return Value{}, fmt.Errorf("The function %s referenced by the %%SYSFUNC macro function is not found.", up)
	}
	var parts []string
	if strings.TrimSpace(inner) != "" {
		var err error
		if parts, err = macroArgs(inner); err != nil {
			return Value{}, err
		}
	}
	vals := make([]Value, len(parts))
	for i, a := range parts {
		v, err := sfArg(s, up, i, strings.TrimSpace(a), depth)
		if err != nil {
			return Value{}, err
		}
		vals[i] = v
	}
	if err := sfCheckCall(up, vals); err != nil {
		return Value{}, err
	}
	ctx := &EvalCtx{Sess: s, State: map[*Call]any{}}
	return fn(ctx, &Call{Name: up, RawName: name}, vals), nil
}

// sfCheckCall rejects argument lists a registered function cannot take: the wrong
// number of arguments, an invalid format, and counts or sizes that would build a
// result longer than a macro value can be.
func sfCheckCall(up string, vals []Value) error {
	if ar, ok := sfArity[up]; ok {
		if len(vals) < ar[0] {
			return fmt.Errorf("Too few arguments to function %s referenced by the %%SYSFUNC macro function: %d given, %d required.",
				up, len(vals), ar[0])
		}
		if ar[1] >= 0 && len(vals) > ar[1] {
			return fmt.Errorf("Too many arguments to function %s referenced by the %%SYSFUNC macro function: %d given, at most %d allowed.",
				up, len(vals), ar[1])
		}
	}
	if sfFormatArg[up] {
		if _, err := sfParseFormat(vals[1].AsStr()); err != nil {
			return err
		}
	}
	switch up {
	case "REPEAT":
		n := vals[1].AsNum()
		if math.IsNaN(n) || n < 0 {
			return fmt.Errorf("The repeat count of REPEAT must be a nonnegative number in %%SYSFUNC.")
		}
		if n > sfMaxText || float64(len(sfText(vals[0])))*(math.Floor(n)+1) > sfMaxText {
			return fmt.Errorf("The result of REPEAT is too large in %%SYSFUNC: it would exceed %d characters.", sfMaxText)
		}
	case "TRANWRD", "TRANSTRN":
		s, from, to := sfText(vals[0]), sfText(vals[1]), sfText(vals[2])
		if from != "" && len(to) > len(from) &&
			len(s)+strings.Count(s, from)*(len(to)-len(from)) > sfMaxText {
			return fmt.Errorf("The result of %s is too large in %%SYSFUNC: it would exceed %d characters.", up, sfMaxText)
		}
	case "DIGAMMA":
		if vals[0].AsNum() < sfDigammaMin {
			return fmt.Errorf("The argument of DIGAMMA is out of range in %%SYSFUNC; it must be at least %g.", sfDigammaMin)
		}
	}
	return nil
}

func sfArg(s *Session, fn string, idx int, a string, depth int) (Value, error) {
	if a == "" {
		return StrV(""), nil
	}
	if a[0] == '\'' || a[0] == '"' {
		if j := sfCloseQuote(a, 0); j == len(a)-1 {
			return StrV(unmaskMacro(strings.ReplaceAll(a[1:j], a[:1]+a[:1], a[:1]))), nil
		}
	}
	if n, in, rest, ok := sfSplitCall(a); ok && strings.TrimSpace(rest) == "" {
		if _, known := Funcs[strings.ToUpper(n)]; known {
			return sfCall(s, n, in, depth+1)
		}
	}
	t := unmaskMacro(a)
	if sfTextAll[fn] || idx == 0 && sfText0[fn] || idx == 1 && sfFormatArg[fn] {
		return StrV(t), nil
	}
	if t == "." {
		return Missing, nil
	}
	if mexDecimal(t) || len(t) > 1 && (t[0] == '-' || t[0] == '+') && mexDecimal(t[1:]) {
		if f, err := strconv.ParseFloat(t, 64); err == nil {
			return NumV(f), nil
		}
	}
	return StrV(t), nil
}

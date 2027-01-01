package sas

import (
	"strings"
	"testing"
)

// mevProgram runs src in a fresh session and returns it with the log text.
func mevProgram(t *testing.T, src string) (*Session, string) {
	t.Helper()
	s := NewSession(t.TempDir())
	s.RunProgram(src)
	var b strings.Builder
	for _, e := range s.Log.Entries {
		b.WriteString(e.String())
		b.WriteByte('\n')
	}
	return s, b.String()
}

// mevLet runs "%let r=<call>;" and returns the macro variable R.
func mevLet(t *testing.T, call string) string {
	t.Helper()
	s, log := mevProgram(t, "%let r="+call+";\n")
	if s.Log.Errors > 0 {
		t.Fatalf("%s: unexpected error:\n%s", call, log)
	}
	return s.Macros["R"]
}

func TestMacroEvalIntegerArithmetic(t *testing.T) {
	for call, want := range map[string]string{
		"%eval(7/2*2)":             "6", // division truncates at the operator
		"%eval(2+3*4)":             "14",
		"%eval((2+3)*4)":           "20",
		"%eval(2**3**2)":           "512", // right associative
		"%eval(-2**2)":             "-4",  // ** binds tighter than unary minus
		"%eval(-7/2)":              "-3",  // truncates toward zero
		"%eval(7 - -2)":            "9",
		"%eval(1 + (2 * (3 + 4)))": "15",
		"%eval(2**-1)":             "0",
		"%eval(  42  )":            "42",
	} {
		if got := mevLet(t, call); got != want {
			t.Errorf("%s = %q, want %q", call, got, want)
		}
	}
}

func TestMacroEvalComparisonsAndLogic(t *testing.T) {
	for call, want := range map[string]string{
		"%eval(3 > 2)":            "1",
		"%eval(10 > 9)":           "1", // integers compare numerically, not as text
		"%eval(3 GT 2 AND 1 < 2)": "1",
		"%eval(1=2 OR 2 ne 3)":    "1",
		"%eval(2 ^= 2)":           "0",
		"%eval(2 ~= 3)":           "1",
		"%eval(10 >= 10)":         "1",
		"%eval(3 le 2)":           "0",
		"%eval(not 0)":            "1",
		"%eval(^(1=1))":           "0",
		"%eval(1 & 0)":            "0",
		"%eval(1 | 0)":            "1",
		"%eval(1 + 1 = 2)":        "1", // arithmetic binds tighter than comparison
		"%eval(abc = abc)":        "1",
		"%eval(a = A)":            "0", // text comparison is case sensitive
		"%eval(abc < abd)":        "1",
		"%eval(abc eq 'abc')":     "0", // quotes are part of the operand
		"%eval('a b' = 'a b')":    "1",
		"%eval(1 < 2 < 3)":        "1",
		"%eval((1=1) + (2=2))":    "2",
	} {
		if got := mevLet(t, call); got != want {
			t.Errorf("%s = %q, want %q", call, got, want)
		}
	}
}

func TestMacroEvalEmptyOperandsAndVariables(t *testing.T) {
	s, log := mevProgram(t, `%let e=;
%let a=4;
%let b=%eval(&e = );
%let c=%eval(&e = x);
%let d=%eval(x = &e);
%let f=%eval(&a*&a+1);
%let g=%eval(%eval(2+2)*3);
%let h=%eval(&e = &e);
`)
	if s.Log.Errors > 0 {
		t.Fatal(log)
	}
	for name, want := range map[string]string{"B": "1", "C": "0", "D": "0", "F": "17", "G": "12", "H": "1"} {
		if got := s.Macros[name]; got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	if got, err := macroCompute(s, "EVAL", " = "); err != nil || got != "1" {
		t.Errorf("bare = : %q, %v", got, err)
	}
}

func TestMacroEvalFeedsDataStep(t *testing.T) {
	s, log := mevProgram(t, `%let n=%eval(7/2*2);
data a; v=&n; w=%sysevalf(3/2); run;
`)
	if s.Log.Errors > 0 {
		t.Fatal(log)
	}
	d := s.Dataset("A")
	if d == nil || len(d.Rows) != 1 || d.Rows[0][0].Num != 6 || d.Rows[0][1].Num != 1.5 {
		t.Fatalf("data set A = %+v", d)
	}
}

func TestMacroComputeErrors(t *testing.T) {
	s := NewSession(t.TempDir())
	for _, c := range []struct{ name, args, want string }{
		{"EVAL", "", "no expression"},
		{"EVAL", "1/0", "Division by zero"},
		{"EVAL", "5/(2-2)", "Division by zero"},
		{"EVAL", "0**-1", "Division by zero"},
		{"EVAL", "1.5+1", "character operand"},
		{"EVAL", "abc+1", "character operand"},
		{"EVAL", "-abc", "character operand"},
		{"EVAL", "abc", "character operand"}, // a lone text result is not numeric
		{"EVAL", "abc and 1", "character operand"},
		{"EVAL", "1 +", "missing operand"},
		{"EVAL", "* 2", "missing operand"},
		{"EVAL", "(1+2", "closing parenthesis"},
		{"EVAL", "1)", "Required operator not found"},
		{"EVAL", "1 2", "Required operator not found"},
		{"EVAL", "()", "missing operand"},
		{"EVAL", "(", "missing operand"},
		{"EVAL", ")", "missing operand"},
		{"EVAL", ",", "character operand"},
		{"EVAL", "'abc", "closing quote"},
		{"EVAL", "2**100", "range"},
		{"EVAL", "9223372036854775807 + 1", "range"},
		{"EVAL", "99999999999999999999", "range"},
		{"EVAL", strings.Repeat("(", 1000) + "1" + strings.Repeat(")", 1000), "nested too deeply"},
		{"SYSEVALF", "", "no expression"},
		{"SYSEVALF", "abc", "character operand"},
		{"SYSEVALF", "1 +", "missing operand"},
		{"SYSEVALF", "1,BADCONV", "conversion type"},
		{"SYSEVALF", "1,floor,x", "optional conversion"},
		{"SYSEVALF", "1.2.3", "character operand"},
		{"SYSFUNC", "", "requires a function call"},
		{"SYSFUNC", "hello", "must be a function call"},
		{"SYSFUNC", "upcase(hello", "must be a function call"},
		{"SYSFUNC", "nosuchfn(1)", "NOSUCHFN"},
		{"SYSFUNC", "upcase(nosuchfn(1))x", "Unexpected text"},
		{"SYSFUNC", "mdy(1,1,1960),12ab.", "invalid"},
		{"SYSFUNC", "repeat(x,99999999)", "too large"},
		{"SYSFUNC", "(", "must be a function call"},
		{"SYSFUNC", "()", "must be a function call"},
		{"SYSFUNC", ",", "must be a function call"},
		{"SYSFUNC", "upcase()", "Too few arguments to function UPCASE"},
		{"SYSFUNC", "mdy()", "Too few arguments to function MDY"},
		{"SYSFUNC", "substr(abc)", "Too few arguments to function SUBSTR"},
		{"SYSFUNC", "repeat(x)", "Too few arguments to function REPEAT"},
		{"SYSFUNC", "put(1)", "Too few arguments to function PUT"},
		{"SYSFUNC", "input()", "Too few arguments to function INPUT"},
		{"SYSFUNC", "ifn(1)", "Too few arguments to function IFN"},
		{"SYSFUNC", "pctl()", "Too few arguments to function PCTL"},
		{"SYSFUNC", "catx()", "Too few arguments to function CATX"},
		{"SYSFUNC", "upcase(a,b)", "Too many arguments to function UPCASE"},
		{"SYSFUNC", "upcase(a,)", "Too many arguments to function UPCASE"},
		{"SYSFUNC", "today(1)", "Too many arguments to function TODAY"},
		{"SYSFUNC", "put(1,8)", "invalid"},
		{"SYSFUNC", "put(1,best-5.)", "invalid"},
		{"SYSFUNC", "put(1,best99999.)", "invalid"},
		{"SYSFUNC", "put(1,8.99)", "invalid"},
		{"SYSFUNC", "input(1,date99999999999.)", "invalid"},
		{"SYSFUNC", "mdy(1,1,1960),best99999999.", "invalid"},
		{"SYSFUNC", "mdy(1,1,1960),8.-1", "invalid"},
		{"SYSFUNC", "upcase(a),,", "invalid"},
		{"SYSFUNC", "repeat(x,-1)", "nonnegative"},
		{"SYSFUNC", "repeat(x,abc)", "nonnegative"},
		{"SYSFUNC", "repeat(x,.)", "nonnegative"},
		{"SYSFUNC", "repeat(abc,30000)", "too large"},
		{"SYSFUNC", "repeat(x,1e300)", "too large"},
		{"SYSFUNC", "tranwrd(" + strings.Repeat("a", 40000) + ",a,bb)", "too large"},
		{"SYSFUNC", "digamma(-1e300)", "out of range"},
		{"QSYSFUNC", "upcase(a)", "not supported"},
		{"NOPE", "1", "not supported"},
	} {
		got, err := macroCompute(s, c.name, c.args)
		if err == nil {
			t.Errorf("%%%s(%q) = %q, want error containing %q", c.name, c.args, got, c.want)
		} else if !strings.Contains(err.Error(), c.want) {
			t.Errorf("%%%s(%q) error %q, want it to contain %q", c.name, c.args, err, c.want)
		}
	}
}

func TestMacroEvalErrorIsLogged(t *testing.T) {
	s, log := mevProgram(t, "%let r=%eval(1/0);\n%let ok=1;\n")
	if s.Log.Errors == 0 || !strings.Contains(log, "Division by zero") {
		t.Fatalf("division by zero not logged:\n%s", log)
	}
}

func TestMacroSysevalf(t *testing.T) {
	for call, want := range map[string]string{
		"%sysevalf(3/2)":                "1.5",
		"%sysevalf(1/3)":                "0.33333333333333",
		"%sysevalf(1.5+2.25)":           "3.75",
		"%sysevalf(2*0.5)":              "1",
		"%sysevalf((1+2)*3/4)":          "2.25",
		"%sysevalf(1e-3*1000)":          "1",
		"%sysevalf(2**-1)":              "0.5",
		"%sysevalf(10 > 9.5)":           "1",
		"%sysevalf(1.5 ge 2 or 3 lt 4)": "1",
		"%sysevalf(1/0)":                ".", // missing, not an error
		"%sysevalf(.+1)":                ".",
		"%sysevalf(7/2, INTEGER)":       "3",
		"%sysevalf(7/2,ceil)":           "4",
		"%sysevalf(-7/2,floor)":         "-4",
		"%sysevalf(-7/2,integer)":       "-3",
		"%sysevalf(6/2,ceil)":           "3",
		"%sysevalf(0.5,boolean)":        "1",
		"%sysevalf(0,BOOLEAN)":          "0",
		"%sysevalf(.,boolean)":          "0",
	} {
		if got := mevLet(t, call); got != want {
			t.Errorf("%s = %q, want %q", call, got, want)
		}
	}
}

func TestMacroSysfunc(t *testing.T) {
	for call, want := range map[string]string{
		"%sysfunc(upcase(hello))":                      "HELLO",
		"%sysfunc(mdy(1,1,1960),date9.)":               "01JAN1960",
		"%sysfunc(mdy(1,1,1960))":                      "0",
		"%sysfunc(mdy(13,1,1960))":                     ".", // invalid date is missing
		"%sysfunc(mdy(3,5,2024),date9.)":               "05MAR2024",
		"%sysfunc(putn(mdy(2,29,2024),yymmdd10.))":     "2024-02-29",
		"%sysfunc(sum(1,2,3))":                         "6",
		"%sysfunc(sum(1.5,2))":                         "3.5",
		"%sysfunc(sum(1,2),8.2)":                       "3.00", // %LET strips the format's padding
		"%sysfunc(round(3.14159,.01))":                 "3.14",
		"%sysfunc(upcase(trim(hello)))":                "HELLO",
		"%sysfunc(substr(upcase(abcdef),2,3))":         "BCD",
		"%sysfunc(upcase(cats(a, b ,3)))":              "AB3",
		"%sysfunc(cats('a,b',c))":                      "a,bc", // quoted comma does not split
		"%sysfunc(upcase('it''s'))":                    "IT'S",
		"%sysfunc(lowcase(\"Hello World\"))":           "hello world",
		"%sysfunc(length(abc))":                        "3",
		"%sysfunc(length('a b'))":                      "3",
		"%sysfunc(length(123))":                        "3", // numeric-looking text stays text
		"%sysfunc(scan(a b c,2))":                      "b",
		"%sysfunc(repeat(ab,2))":                       "ababab",
		"%sysfunc(ifc(1,yes,no))":                      "yes",
		"%sysfunc(ifn(0,10,20))":                       "20",
		"%sysfunc(input(42,8.))":                       "42",
		"%sysfunc( upcase( padded ) )":                 "PADDED",
		"%sysfunc(sum(%sysfunc(sum(1,2)),%eval(3*3)))": "12",
		"%sysfunc(sum(1,.,2))":                         "3",
	} {
		if got := mevLet(t, call); got != want {
			t.Errorf("%s = %q, want %q", call, got, want)
		}
	}

	// TODAY depends on the clock, so assert clock-independent properties only.
	for call, want := range map[string]string{
		"%eval(%sysfunc(today()) > %sysfunc(mdy(1,1,2024)))": "1",
		"%sysfunc(length(%sysfunc(today(),date9.)))":         "9",
	} {
		if got := mevLet(t, call); got != want {
			t.Errorf("%s = %q, want %q", call, got, want)
		}
	}

	// Outside %LET the formatted value keeps its leading pad.
	s, log := mevProgram(t, "%put [%sysfunc(sum(1,2),8.2)];\n")
	if s.Log.Errors > 0 {
		t.Fatal(log)
	}
	var puts []string
	for _, e := range s.Log.Entries {
		if e.Level == LogPut {
			puts = append(puts, e.Msg)
		}
	}
	if len(puts) != 1 || puts[0] != "[    3.00]" {
		t.Errorf("inline %%sysfunc with format: %%put output = %q, want [\"[    3.00]\"]", puts)
	}
}

func TestMacroComputeInConditions(t *testing.T) {
	s, log := mevProgram(t, `%let r=none;
%let k=none;
%if %sysfunc(mdy(1,1,1960)) = 0 %then %do;
%let r=epoch;
%end;
%else %do;
%let r=other;
%end;
%if %sysfunc(upcase(yes)) = YES and %sysevalf(1/2) < 1 %then %do;
%let k=ok;
%end;
`)
	if s.Log.Errors > 0 {
		t.Fatal(log)
	}
	if s.Macros["R"] != "epoch" || s.Macros["K"] != "ok" {
		t.Fatalf("R=%q K=%q\n%s", s.Macros["R"], s.Macros["K"], log)
	}
}

// Calls that are legal but yield missing or empty values are results, not errors.
func TestMacroSysfuncLenientCalls(t *testing.T) {
	s := NewSession(t.TempDir())
	for args, want := range map[string]string{
		"substr(abc,99)":   "",
		"scan(,)":          "",
		"mod(1,0)":         ".",
		"log(0)":           ".",
		"sqrt(-1)":         ".",
		"upcase(a),":       "A",
		"repeat(,2)":       "",
		"repeat(ab,32766)": strings.Repeat("ab", 32767), // exactly the longest macro value
	} {
		got, err := macroCompute(s, "SYSFUNC", args)
		if err != nil {
			t.Errorf("%%SYSFUNC(%q): unexpected error %v", args, err)
		} else if got != want {
			t.Errorf("%%SYSFUNC(%q) = %q, want %q", args, got, want)
		}
	}
	if _, err := macroCompute(s, "SYSFUNC", "repeat(ab,32767)"); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Errorf("repeat one past the limit: %v", err)
	}
}

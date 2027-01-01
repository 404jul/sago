package sas

import (
	"reflect"
	"strings"
	"testing"
)

func logPuts(s *Session) []string {
	var out []string
	for _, e := range s.Log.Entries {
		if e.Level == LogPut {
			out = append(out, e.Msg)
		}
	}
	return out
}

func logSources(s *Session) []string {
	var out []string
	for _, e := range s.Log.Entries {
		if e.Level == LogSource {
			out = append(out, e.Msg)
		}
	}
	return out
}

func newQuiet() *Session {
	s := NewSession(".")
	s.Out.SelectNone = true
	return s
}

// A finished DATA step runs before later macro code is expanded, so %IF sees
// the value CALL SYMPUTX assigned at run time.
func TestMacroSeesRuntimeSymputx(t *testing.T) {
	s := newQuiet()
	s.RunProgram(`data _null_; call symputx('n', 3); run;
%macro chk;
  %if &n > 2 %then %put BIG; %else %put SMALL;
%mend;
%chk`)
	if got := logPuts(s); !reflect.DeepEqual(got, []string{"BIG"}) {
		t.Fatalf("puts = %q, log = %v", got, s.Log.Entries)
	}
}

// Assignments take effect in statement order: %LET, then the step, then %PUT.
// A step closed by an implicit PROC boundary also runs before later text.
func TestRuntimeAssignmentOrder(t *testing.T) {
	s := newQuiet()
	s.RunProgram(`%let n = 1;
%put a=&n;
data _null_; call symputx('n', 2); run;
%put b=&n;
data _null_; call symput('m', 'x'||'y');
proc print data=sashelp.class(obs=1); run;
%put c=&m;`)
	want := []string{"a=1", "b=2", "c=xy"}
	if got := logPuts(s); !reflect.DeepEqual(got, want) {
		t.Fatalf("puts = %q, want %q", got, want)
	}
}

// CALL SYMPUT/SYMPUTX arguments are whole expressions: variables, computed
// names, and nested function calls with commas all work, and SYMPUTX trims
// while SYMPUT keeps trailing blanks.
func TestCallSymputExpressions(t *testing.T) {
	s := newQuiet()
	s.RunProgram(`data _null_;
  n = 37;
  call symputx('test', n);
  length w $ 8;
  w = 'ab';
  call symput('keep', w);
  call symputx('trim', w);
  call symputx('v' || put(n, 2.), catx('-', substr('hello', 2, 3), upcase('z')));
run;
%put n=&test;
%put v=&v37;`)
	if s.Macros["KEEP"] != "ab      " || s.Macros["TRIM"] != "ab" {
		t.Fatalf("KEEP=%q TRIM=%q", s.Macros["KEEP"], s.Macros["TRIM"])
	}
	want := []string{"n=37", "v=ell-Z"}
	if got := logPuts(s); !reflect.DeepEqual(got, want) {
		t.Fatalf("puts = %q, want %q, log = %v", got, want, s.Log.Entries)
	}
	if s.Log.Errors != 0 {
		t.Fatalf("errors: %v", s.Log.Entries)
	}
}

// Malformed SYMPUT calls are reported, never a panic.
func TestCallSymputMalformed(t *testing.T) {
	s := newQuiet()
	s.RunProgram(`data _null_; call symputx('a'); call symput(, 1); run;`)
	if s.Log.Errors == 0 {
		t.Fatalf("expected an error, log = %v", s.Log.Entries)
	}
}

// A global FILENAME is visible to everything that follows it immediately.
// A global FILENAME is visible to everything that follows it immediately.
func TestFilenameBeforeMacro(t *testing.T) {
	s := newQuiet()
	s.RunProgram(`filename out "results.csv";
%put done`)
	if s.Filerefs["OUT"] != "results.csv" {
		t.Fatalf("fileref not set: %v", s.Filerefs)
	}
}

// Raw DATALINES text is never macro-expanded and its trailing RUN is optional.
func TestDatalinesRawAndOptionalRun(t *testing.T) {
	src := func(run string) string {
		return `%let n = 5;
data d; length t $ 8; input t $;
datalines;
&n
%let
;
` + run + `
%put after=&n;`
	}
	var echoes [2][]string
	for i, run := range []string{"run;", ""} {
		s := newQuiet()
		s.RunProgram(src(run))
		if s.Log.Errors != 0 {
			t.Fatalf("run=%q errors: %v", run, s.Log.Entries)
		}
		d := s.Dataset("D")
		if d == nil || len(d.Rows) != 2 || d.Rows[0][0].Str != "&n" || d.Rows[1][0].Str != "%let" {
			t.Fatalf("run=%q dataset = %+v", run, d)
		}
		if got := logPuts(s); !reflect.DeepEqual(got, []string{"after=5"}) {
			t.Fatalf("run=%q puts = %q", run, got)
		}
		echoes[i] = logSources(s)
	}
	if !reflect.DeepEqual(echoes[0], echoes[1]) {
		t.Fatalf("trailing RUN changed the echo:\n%q\n%q", echoes[0], echoes[1])
	}
}

// Run(stmts) and RunProgram share one step collector: same log either way.
func TestRunMatchesRunProgram(t *testing.T) {
	src := `title 'T1';
data a; input x; datalines;
1
2
;
run;
data b; set a; y = x * 2;
proc print data=b;
  title2 'T2';
run;
proc sql;
  create table c as select x from a;
  run;
  create table e as select y from b;
quit;
proc print data=c; run;
run;`
	s1 := newQuiet()
	s1.RunProgram(src)
	s2 := newQuiet()
	s2.Run(SplitProgram(src, s2.Macros, s2.Log))
	if !reflect.DeepEqual(s1.Log.Entries, s2.Log.Entries) {
		t.Fatalf("logs differ:\nRunProgram: %v\nRun: %v", s1.Log.Entries, s2.Log.Entries)
	}
	if s1.Log.Errors != 0 {
		t.Fatalf("errors: %v", s1.Log.Entries)
	}
	for _, n := range []string{"A", "B", "C", "E"} {
		if s1.Dataset(n) == nil {
			t.Errorf("data set %s missing", n)
		}
	}
}

// PROC SQL ends only at QUIT: RUN inside it neither ends nor is a body statement.
func TestSQLQuitOnly(t *testing.T) {
	s := newQuiet()
	s.RunProgram(`data a; x = 1; run;
proc sql;
  create table t1 as select x from a;
  run;
  create table t2 as select x from a;
quit;`)
	if s.Log.Errors != 0 || s.Dataset("T1") == nil || s.Dataset("T2") == nil {
		t.Fatalf("log: %v", s.Log.Entries)
	}
}

// A step still open at end of input is executed.
func TestOpenStepRunsAtEOF(t *testing.T) {
	s := newQuiet()
	s.RunProgram(`data a; x = 1;`)
	if s.Dataset("A") == nil {
		t.Fatalf("step not run: %v", s.Log.Entries)
	}
}

// %LET inside nested macros updates the nearest existing binding, and a new
// variable created in a macro stays local to it.
func TestMacroAssignmentScopes(t *testing.T) {
	s := newQuiet()
	s.RunProgram(`%let g = global;
%macro inner;
  %local b;
  %let b = inner;
  %let a = a2;
  %let g = g2;
  %put b=&b;
%mend;
%macro outer;
  %local a;
  %let a = outer;
  %inner
  %put a=&a g=&g;
%mend;
%outer
%let top = t;
%put top=&top g=&g;`)
	if s.Log.Errors != 0 {
		t.Fatalf("errors: %v", s.Log.Entries)
	}
	want := []string{"b=inner", "a=a2 g=g2", "top=t g=g2"}
	if got := logPuts(s); !reflect.DeepEqual(got, want) {
		t.Fatalf("puts = %q, want %q", got, want)
	}
}

// SYMGET and CALL SYMPUTX honor the local frame of the running macro.
func TestSymgetSymputLocalScope(t *testing.T) {
	s := newQuiet()
	s.RunProgram(`%let n = 1;
%macro loc;
  %local n;
  %let n = 7;
  data r1; length x $ 8; x = symget('n'); run;
  data _null_; call symputx('n', 8); run;
  data r2; length x $ 8; x = symget('n'); run;
  %put in=&n;
%mend;
%loc
%put out=&n;
data r3; length x $ 8; x = symget('n'); run;`)
	if s.Log.Errors != 0 {
		t.Fatalf("errors: %v", s.Log.Entries)
	}
	want := map[string]string{"R1": "7", "R2": "8", "R3": "1"}
	for name, v := range want {
		d := s.Dataset(name)
		if d == nil || len(d.Rows) != 1 || strings.TrimSpace(d.Rows[0][0].Str) != v {
			t.Errorf("%s = %+v, want %q", name, d, v)
		}
	}
	if got := logPuts(s); !reflect.DeepEqual(got, []string{"in=8", "out=1"}) {
		t.Fatalf("puts = %q", got)
	}
}

// Stored macro definitions persist for the session and never cross sessions.
func TestMacroDefinitionsSessionScoped(t *testing.T) {
	s := newQuiet()
	s.RunProgram(`%macro hello(who); %put hello &who; %mend;`)
	s.RunProgram(`%hello(world)
%hello(again)`)
	if got := logPuts(s); !reflect.DeepEqual(got, []string{"hello world", "hello again"}) {
		t.Fatalf("puts = %q, log = %v", got, s.Log.Entries)
	}
	if s.Log.Errors != 0 {
		t.Fatalf("errors: %v", s.Log.Entries)
	}

	other := newQuiet()
	other.RunProgram(`%hello(leak)`)
	if other.Log.Errors == 0 {
		t.Error("macro defined in another session was callable")
	}
	for _, p := range logPuts(other) {
		if strings.Contains(p, "leak") {
			t.Errorf("macro ran in a fresh session: %q", p)
		}
	}
}

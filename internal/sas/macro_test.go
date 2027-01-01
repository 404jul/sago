package sas

import (
	"slices"
	"strings"
	"testing"
)

// macExec runs src synchronously in a fresh session.
func macExec(t *testing.T, src string) *Session {
	t.Helper()
	s := NewSession(t.TempDir())
	s.RunProgram(src)
	return s
}

// macRun runs src and fails on any logged error.
func macRun(t *testing.T, src string) *Session {
	t.Helper()
	s := macExec(t, src)
	if s.Log.Errors > 0 {
		for _, e := range s.Log.Entries {
			t.Log(e.String())
		}
		t.Fatalf("program had %d errors", s.Log.Errors)
	}
	return s
}

func macPuts(s *Session) []string {
	var out []string
	for _, e := range s.Log.Entries {
		if e.Level == LogPut {
			out = append(out, e.Msg)
		}
	}
	return out
}

func macColumn(t *testing.T, s *Session, ds, v string) []Value {
	t.Helper()
	d := s.Dataset(ds)
	if d == nil {
		t.Fatalf("dataset %s missing", ds)
	}
	j := d.Index(v)
	if j < 0 {
		t.Fatalf("dataset %s has no variable %s", ds, v)
	}
	col := make([]Value, len(d.Rows))
	for i, r := range d.Rows {
		col[i] = r[j]
	}
	return col
}

func macNums(t *testing.T, s *Session, ds, v string) []float64 {
	t.Helper()
	var out []float64
	for _, x := range macColumn(t, s, ds, v) {
		out = append(out, x.Num)
	}
	return out
}

func macStr(t *testing.T, s *Session, ds, v string) string {
	t.Helper()
	col := macColumn(t, s, ds, v)
	if len(col) != 1 {
		t.Fatalf("dataset %s has %d rows, want 1", ds, len(col))
	}
	return strings.TrimRight(col[0].Str, " ")
}

// macWantNum checks dataset ds has exactly one row with v == want.
func macWantNum(t *testing.T, s *Session, ds, v string, want float64) {
	t.Helper()
	if got := macNums(t, s, ds, v); !slices.Equal(got, []float64{want}) {
		t.Errorf("%s.%s = %v, want [%v]", ds, v, got, want)
	}
}

type macCase struct {
	name, src string
	want      []string // %put lines, in order
	absent    []string // datasets that must not have been created
}

func macRunCases(t *testing.T, cases []macCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := macRun(t, c.src)
			if got := macPuts(s); !slices.Equal(got, c.want) {
				t.Errorf("%%put output = %q, want %q", got, c.want)
			}
			for _, n := range c.absent {
				if s.Dataset(n) != nil {
					t.Errorf("dataset %s must not exist", n)
				}
			}
		})
	}
}

func TestMacroIssueSamples(t *testing.T) {
	s := macRun(t, "%macro m(x);\ndata a; v=&x; run;\n%mend;\n%m(1)\n")
	macWantNum(t, s, "A", "V", 1)

	for _, c := range []struct {
		n    string
		z    float64
		want bool
	}{{"3", 3, true}, {"1", 1, false}} {
		s := macRun(t, "%let n="+c.n+";\n%if &n > 2 %then %do;\ndata c; w=1; run;\n%end;\ndata d; z=&n; run;\n")
		if got := s.Dataset("C") != nil; got != c.want {
			t.Errorf("n=%s: dataset C exists = %v, want %v", c.n, got, c.want)
		}
		macWantNum(t, s, "D", "Z", c.z)
	}
}

func TestMacroInactiveBranchHasNoEffects(t *testing.T) {
	macRunCases(t, []macCase{
		{"false then", `%let k=orig;
%if 1 > 2 %then %do;
%let k=changed;
%put inactive;
%nosuchmacro(1, 2)
%nosuchmacro
data skipped; v=1; run;
%end;
%else %do;
%put took else;
%end;
%put k=&k;`, []string{"took else", "k=orig"}, []string{"SKIPPED"}},
		{"true then skips else", `%let k=orig;
%if 2 > 1 %then %do;
%put took then;
%end;
%else %do;
%let k=changed;
data skipped; v=1; run;
%end;
%put k=&k;`, []string{"took then", "k=orig"}, []string{"SKIPPED"}},
		{"macro call not run", `%let hit=0;
%macro side;
%let hit=1;
%put side ran;
data hit; v=1; run;
%mend;
%if 0 %then %do;
%side
%end;
%put hit=&hit;`, []string{"hit=0"}, []string{"HIT"}},
	})
}

func TestMacroParameters(t *testing.T) {
	s := macRun(t, `%macro id(x);&x%mend id;
%macro add(a, b=10, c=5);
data r&a; v=&a+&b+&c; run;
%mend add;
%add(1)
%add(2, b=20)
%add(3, c=1, b=2)%add(4)
%add(%id(7), b=%id(3))
%add(%id(%id(8)))
%ADD(9)
%add(6, B=1)
`)
	for ds, want := range map[string]float64{"R1": 16, "R2": 27, "R3": 6, "R4": 19, "R6": 12, "R7": 15, "R8": 23, "R9": 24} {
		macWantNum(t, s, ds, "V", want)
	}

	macRunCases(t, []macCase{
		{"defaults and overrides", `%macro g(who=world, n=1);
%put [&who][&n];
%mend g;
%g
%g()
%g(who=sas)
%g(n=2, who=)`, []string{"[world][1]", "[world][1]", "[sas][1]", "[][2]"}, nil},
		{"no parameters", `%macro hi;
%put hi;
%mend;
%hi
%hi;`, []string{"hi", "hi"}, nil},
		{"positional order", `%macro sub(a, b);
%put &a-&b;
%mend;
%sub(10, 3)
%sub(3, 10)`, []string{"10-3", "3-10"}, nil},
	})
}

func TestMacroArgumentBoundaries(t *testing.T) {
	s := macRun(t, `%macro tot(n, x);
data t&n; v=&x; run;
%mend;
%tot(1, max(2,9))
%tot(2, %str(sum(1,2)))
%tot(3, sum(%str(4,5)))
%tot(4, %quote(min(8,6)))
`)
	for ds, want := range map[string]float64{"T1": 9, "T2": 3, "T3": 9, "T4": 6} {
		macWantNum(t, s, ds, "V", want)
	}
}

func TestMacroScopes(t *testing.T) {
	macRunCases(t, []macCase{
		{"callee sees and updates caller local", `%let x=global;
%macro inner;
%put inner sees &x;
%let x=changed;
%mend;
%macro outer;
%local x;
%let x=local;
%inner
%put outer &x;
%mend;
%outer
%put after &x;`, []string{"inner sees local", "outer changed", "after global"}, nil},
		{"parameter shadows global", `%let x=g;
%macro p(x);
%put in &x;
%mend;
%p(arg)
%put out &x;`, []string{"in arg", "out g"}, nil},
		{"%local does not leak", `%let y=0;
%macro l;
%local y;
%let y=1;
%put in &y;
%mend;
%l
%put y=&y;`, []string{"in 1", "y=0"}, nil},
		{"%local starts empty on every call", `%macro c;
%local c;
%put [&c];
%let c=x;
%mend;
%c
%c`, []string{"[]", "[]"}, nil},
		{"existing global updated from macro", `%let total=0;
%macro bump;
%let total=5;
%mend;
%bump
%put total=&total;`, []string{"total=5"}, nil},
		{"%global created in macro survives", `%macro mk;
%global shared;
%let shared=2;
%mend;
%mk
%put [&shared];`, []string{"[2]"}, nil},
	})

	// A %LET of an undeclared name inside a macro is local to that call.
	s := macRun(t, `%macro mk;
%let lone=1;
%mend;
%mk
%put [&lone];`)
	if got := macPuts(s); len(got) != 1 || strings.Contains(got[0], "1") {
		t.Errorf("local macro variable leaked: %q", got)
	}
}

func TestMacroIf(t *testing.T) {
	macRunCases(t, []macCase{
		{"else-if chain", `%macro cls(n);
%if &n < 0 %then %let r=neg;
%else %if &n = 0 %then %let r=zero;
%else %let r=pos;
%put &n &r;
%mend;
%cls(-1)
%cls(0)
%cls(5)`, []string{"-1 neg", "0 zero", "5 pos"}, nil},
		{"nested do blocks", `%macro n(a, b);
%if &a %then %do;
%if &b %then %do;
%put both;
%end;
%else %do;
%put only a;
%end;
%end;
%else %do;
%if &b %then %put only b;
%else %put none;
%end;
%mend;
%n(1,1)
%n(1,0)
%n(0,1)
%n(0,0)`, []string{"both", "only a", "only b", "none"}, nil},
		{"text comparison", `%macro eqs(s);
%if &s=abc %then %put yes;
%else %put no;
%mend;
%eqs(abc)
%eqs(abd)`, []string{"yes", "no"}, nil},
		{"step in selected branch only", `%macro pick(f);
%if &f=1 %then %do;
data t1; v=1; run;
%end;
%else %do;
data t0; v=0; run;
%end;
%mend;
%pick(1)`, nil, []string{"T0"}},
	})
}

func TestMacroIterativeDo(t *testing.T) {
	macRunCases(t, []macCase{
		{"ascending", `%macro m;
%do i=1 %to 3;
%put i&i;
%end;
%mend;
%m`, []string{"i1", "i2", "i3"}, nil},
		{"by 2 stops before end", `%macro m;
%do i=1 %to 6 %by 2;
%put i&i;
%end;
%mend;
%m`, []string{"i1", "i3", "i5"}, nil},
		{"descending by -3", `%macro m;
%do i=10 %to 1 %by -3;
%put i&i;
%end;
%mend;
%m`, []string{"i10", "i7", "i4", "i1"}, nil},
		{"descending inclusive", `%macro m;
%do i=3 %to 1 %by -1;
%put i&i;
%end;
%mend;
%m`, []string{"i3", "i2", "i1"}, nil},
		{"single iteration", `%macro m;
%do i=2 %to 2;
%put i&i;
%end;
%mend;
%m`, []string{"i2"}, nil},
		{"skipped ascending", `%macro m;
%do i=5 %to 1;
%put never&i;
data skipped; v=1; run;
%end;
%put done;
%mend;
%m`, []string{"done"}, []string{"SKIPPED"}},
		{"skipped descending", `%macro m;
%do i=1 %to 5 %by -1;
%put never&i;
%end;
%put done;
%mend;
%m`, []string{"done"}, nil},
		{"bounds from arguments", `%macro m(lo, hi);
%do i=&lo %to &hi;
%put i&i;
%end;
%mend;
%m(2, 4)`, []string{"i2", "i3", "i4"}, nil},
		{"nested", `%macro m;
%do i=1 %to 2;
%do j=1 %to 2;
%put g&i&j;
%end;
%end;
%mend;
%m`, []string{"g11", "g12", "g21", "g22"}, nil},
	})

	s := macRun(t, `%macro mk;
%do i=1 %to 3;
data d&i; v=&i*10; run;
%end;
%mend;
%mk`)
	for i, want := range []float64{10, 20, 30} {
		macWantNum(t, s, "D"+string(rune('1'+i)), "V", want)
	}
}

func TestMacroWhileUntil(t *testing.T) {
	macRunCases(t, []macCase{
		{"while tests before the body", `%let k=5;
%macro m;
%do %while(&k<3);
%put never;
%let k=0;
%end;
%put done k=&k;
%mend;
%m`, []string{"done k=5"}, nil},
		{"until tests after the body", `%let k=5;
%macro m;
%do %until(&k>=3);
%put once;
%end;
%mend;
%m`, []string{"once"}, nil},
		{"counting while", `%let k=0;
%macro m;
%do %while(&k<3);
%let k=%eval(&k+1);
%put w&k;
%end;
%mend;
%m`, []string{"w1", "w2", "w3"}, nil},
		{"counting until", `%let k=0;
%macro m;
%do %until(&k>=3);
%let k=%eval(&k+1);
%put u&k;
%end;
%mend;
%m`, []string{"u1", "u2", "u3"}, nil},
	})
}

func TestMacroQuoting(t *testing.T) {
	macRunCases(t, []macCase{
		{"str protects semicolon", `%let s=%str(a;b);
%let after=ok;
%put [&s] &after;`, []string{"[a;b] ok"}, nil},
		{"str still resolves, nrstr does not", `%let x=1;
%macro nomac;
BAD%mend;
%let u=%str(&x);
%let t=%nrstr(&x and %nomac);
%put [&u] [&t];`, []string{"[1] [&x and %nomac]"}, nil},
		{"commas in arguments", `%macro c(a);
%put [&a];
%mend;
%c(%quote(a,b))
%c(%str(c,d))
%c(f(1,2))`, []string{"[a,b]", "[c,d]", "[f(1,2)]"}, nil},
		{"nrstr argument stays literal", `%let x=1;
%macro c(a);
%put [&a];
%mend;
%c(%nrstr(&x))`, []string{"[&x]"}, nil},
		{"apostrophe", `%let q=%str(it%'s);
%put [&q];`, []string{"[it's]"}, nil},
	})
}

func TestMacroLiteralsAndComments(t *testing.T) {
	s := macRun(t, `%let x=1;
%macro tag;
T%mend tag;
data q;
length a $12 b $12 c $12 d $12 e $12;
a='&x'; b="&x"; c='x;y'; d='%nosuch(1)'; e="%tag-x";
run;`)
	for v, want := range map[string]string{"A": "&x", "B": "1", "C": "x;y", "D": "%nosuch(1)", "E": "T-x"} {
		if got := macStr(t, s, "Q", v); got != want {
			t.Errorf("%s = %q, want %q", v, got, want)
		}
	}

	// Definition layout (the newline after the header, indentation, the newline
	// before %MEND) must not leak into inline or quoted calls, including nested
	// multiline fragments; separation inside a body and %STR( ) spaces survive.
	s = macRun(t, `%macro tg;
T%mend; %put start[%tg]end;
%macro leaf;
  L
%mend leaf;
%macro mid;
  M(%leaf)
%mend mid;
%macro top;
  <%mid>
%mend top;
%macro two;
  A
  B
%mend two;
%macro sp;
  %str( )x%str( )
%mend sp;
%put n[%top];
%put q["%top"];
%put lit['%top'];
%put s[%sp];
%put w[%two];
%macro wrap;
  [%two]
%mend wrap;
%put nested:%wrap:;`)
	got := macPuts(s)
	if len(got) != 7 {
		t.Fatalf("%%put output = %q, want 7 lines", got)
	}
	for i, want := range []string{"start[T]end", "n[<M(L)>]", `q["<M(L)>"]`, `lit['%top']`, "s[ x ]"} {
		if got[i] != want {
			t.Errorf("%%put line %d = %q, want %q", i, got[i], want)
		}
	}
	if f := strings.Fields(got[5]); !slices.Equal(f, []string{"w[A", "B]"}) {
		t.Errorf("body separation lost: %q", got[5])
	}
	if f := strings.Fields(got[6]); !slices.Equal(f, []string{"nested:[A", "B]:"}) {
		t.Errorf("nested multiline fragment: %q", got[6])
	}

	s = macRun(t, `%let c=0;
/* %let c=bad; %put bad; data nope; run; it's "unbalanced; */
%* %let c=bad2;
%let c=ok;
%macro m;
/* %mend; */
data z; v=1 /* ; */ + 1; run;
%mend;
%m
%put c=&c;`)
	if got := macPuts(s); !slices.Equal(got, []string{"c=ok"}) {
		t.Errorf("%%put output = %q, want [c=ok]", got)
	}
	if s.Dataset("NOPE") != nil {
		t.Error("step inside a comment ran")
	}
	macWantNum(t, s, "Z", "V", 2)
}

func TestMacroGeneratedCode(t *testing.T) {
	s := macRun(t, `%let kw=data;
%let nm=gen1;
&kw &nm; v=1; run;
%macro body;
w=2;
%mend;
data gen2; %body x=3; run;
%macro cols;
name age
%mend;
data gen3; set sashelp.class; keep %cols; run;
%macro mkds(p, n);
data &p&n; v=&n; run;
%mend;
%mkds(s,1)%mkds(s,2)
%let base=abc;
data &base.1; v=1; run;
%let i=2;
data &base&i; v=2; run;
%macro twostep;
data first; v=1; run;
data second; set first; v=v+1; run;
%mend;
%twostep
`)
	macWantNum(t, s, "GEN1", "V", 1)
	macWantNum(t, s, "GEN2", "W", 2)
	macWantNum(t, s, "GEN2", "X", 3)
	if d := s.Dataset("GEN3"); d == nil || len(d.Vars) != 2 || d.Index("NAME") < 0 || d.Index("AGE") < 0 {
		t.Errorf("GEN3 should keep exactly NAME and AGE: %+v", d)
	}
	macWantNum(t, s, "S1", "V", 1)
	macWantNum(t, s, "S2", "V", 2)
	macWantNum(t, s, "ABC1", "V", 1)
	macWantNum(t, s, "ABC2", "V", 2)
	macWantNum(t, s, "SECOND", "V", 2)

	macRunCases(t, []macCase{
		{"name delimiter", `%let base=abc;
%put &base.def;
%put &base..txt;
%put &base.;`, []string{"abcdef", "abc.txt", "abc"}, nil},
	})
}

func TestMacroRecursion(t *testing.T) {
	s := macRun(t, `%macro r(n);
%if &n > 0 %then %do;
%r(%eval(&n-1))
%put n=&n;
%end;
%mend;
%r(3)
%macro chain(n);
data c&n; v=&n; run;
%if &n > 1 %then %chain(%eval(&n-1));
%mend;
%chain(4)`)
	if got := macPuts(s); !slices.Equal(got, []string{"n=1", "n=2", "n=3"}) {
		t.Errorf("%%put output = %q", got)
	}
	for i := 1; i <= 4; i++ {
		macWantNum(t, s, "C"+string(rune('0'+i)), "V", float64(i))
	}
}

// Malformed programs must log an error and return.
func TestMacroMalformedProgramsReportErrors(t *testing.T) {
	for _, c := range []struct {
		name, src string
		// notPut lists %put texts from guarded statements that must not run.
		notPut []string
	}{
		{"zero increment", "%macro m;\n%do i=1 %to 3 %by 0;\n%put x;\n%end;\n%mend;\n%m\n", []string{"x"}},
		{"non-numeric bound", "%macro m;\n%do i=a %to 3;\n%put x;\n%end;\n%mend;\n%m\n", []string{"x"}},
		{"unterminated %do in macro", "%macro m;\n%do;\n%put a;\n%mend;\n%m\n", nil},
		{"unterminated %do in open code", "%let n=1;\n%if &n %then %do;\n%put a;\n", nil},
		{"stray %end", "%put a;\n%end;\n", nil},
		{"stray %else", "%else %put a;\n", nil},
		{"stray %mend", "%mend m;\n", nil},
		{"missing %mend", "%macro m;\n%put x;\n%m\n", nil},
		{"unbalanced call", "%macro m(a, b);\n%put &a;\n%mend;\n%m(1,\n", nil},
		{"unclosed %str", "%put %str(abc\n", nil},
		{"too many positionals", "%macro m(a);\n%put &a;\n%mend;\n%m(1, 2)\n", nil},
		{"runaway recursion", "%macro boom;\n%boom\n%mend;\n%boom\n", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := macExec(t, c.src)
			if s.Log.Errors == 0 {
				t.Errorf("no error logged; log: %v", s.Log.Entries)
			}
			puts := macPuts(s)
			for _, bad := range c.notPut {
				if slices.Contains(puts, bad) {
					t.Errorf("guarded statement executed: %%put output = %q", puts)
				}
			}
		})
	}
}

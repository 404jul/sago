package sas

import (
	"os"
	"path/filepath"
	"testing"
)

func TestKlowcase(t *testing.T) {
	log, s := inputLog(t, "", `data d; length n $ 12; n = "ÀB Cd"; y = klowcase(n); put "> " y=; run;
proc sql noprint; create table q as select klowcase(Name) as k from sashelp.class(obs=1); quit;`)
	if s.Log.Errors > 0 {
		t.Fatalf("errors:\n%s", log)
	}
	if got := putLines(log); got != "y=àb cd" {
		t.Errorf("got %s", got)
	}
	if got := s.Dataset("d").Var("y").Length; got != 12 {
		t.Errorf("length of y = %d, want the argument's 12", got)
	}
	if got := s.Dataset("q").Rows[0][0].Str; got != "alfred" {
		t.Errorf("PROC SQL klowcase = %q, want alfred", got)
	}
}

// Function calls in PROC SQL used to crash for lack of an evaluation context.
func TestSqlFunctionCalls(t *testing.T) {
	log, s := inputLog(t, "a\n", `proc sql noprint;
  create table q as
  select upcase(Name) as u, fileexist("t.csv") as yes, fileexist("none.csv") as no
  from sashelp.class where lowcase(Name) = "alfred";
quit;`)
	if s.Log.Errors > 0 {
		t.Fatalf("errors:\n%s", log)
	}
	d := s.Dataset("q")
	if len(d.Rows) != 1 {
		t.Fatalf("got %d rows, want 1", len(d.Rows))
	}
	if r := d.Rows[0]; r[0].Str != "ALFRED" || r[1].Num != 1 || r[2].Num != 0 {
		t.Errorf("got %v, want ALFRED 1 0", r)
	}
}

func TestFileExist(t *testing.T) {
	log, s := inputLog(t, "a\n", `filename z "t.csv";
data _null_;
  length p $ 40; p = "t.csv";
  a = fileexist(p); b = fileexist("none.csv"); c = fileexist("."); d = fileexist(" ");
  e = fileexist("/home/u1/t.csv"); f = fileexist("z");
  put "> " a= b= c= d= e= f=;
run;`)
	if s.Log.Errors > 0 {
		t.Fatalf("errors:\n%s", log)
	}
	// e: INFILE finds that file next to the program, so FILEEXIST must agree.
	// f: FILEEXIST takes a physical name, not a fileref.
	if got, want := putLines(log), "a=1 b=0 c=1 d=0 e=1 f=0"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestDcreate(t *testing.T) {
	log, s := inputLog(t, "", `data d;
  length parent $ 200;
  parent = dcreate("out");
  child = dcreate("sub", parent);
  again = dcreate("out");
  orphan = dcreate("x", "missing");
  noname = dcreate(" ");
  made = fileexist(child);
run;`)
	if s.Log.Errors > 0 {
		t.Fatalf("errors:\n%s", log)
	}
	d := s.Dataset("d")
	get := func(name string) Value { return d.Rows[0][d.Index(name)] }
	want := filepath.Join(s.Dir, "out", "sub")
	if get("child").Str != want || get("made").Num != 1 {
		t.Errorf("child = %q made = %v, want %q and 1", get("child").Str, get("made").Num, want)
	}
	if fi, err := os.Stat(want); err != nil || !fi.IsDir() {
		t.Errorf("directory %s was not created: %v", want, err)
	}
	for _, n := range []string{"again", "orphan", "noname"} {
		if v := get(n); !v.Char || v.Str != "" {
			t.Errorf("%s = %+v, want blank", n, v)
		}
	}
	if _, err := os.Stat(filepath.Join(s.Dir, "missing")); err == nil {
		t.Error("DCREATE created a missing parent")
	}
}

package sas

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// inputLog runs prog next to t.csv and returns the log text. A step that does
// not end within the deadline fails the test instead of hanging the suite.
func inputLog(t *testing.T, data, prog string) (string, *Session) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "t.csv"), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	s := NewSession(dir)
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.RunProgram(prog)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("program did not terminate: %s", prog)
	}
	var b strings.Builder
	for _, e := range s.Log.Entries {
		b.WriteString(e.Msg + "\n")
	}
	return b.String(), s
}

// putLines keeps the log lines written by PUT statements starting with "> ".
func putLines(log string) string {
	var out []string
	for _, l := range strings.Split(log, "\n") {
		if strings.HasPrefix(l, "> ") {
			out = append(out, strings.TrimSpace(l[2:]))
		}
	}
	return strings.Join(out, "|")
}

func TestInputReads(t *testing.T) {
	const csv = "a,b\n1,2\n"
	const people = "ann,13,84.5\nbob\ncy,15,90\n"
	for _, tc := range []struct{ name, data, prog, want string }{
		{"column option", csv, `data _null_; infile "t.csv" column=c; input x $1. @; put "> " x= c=; run;`, "x=a c=2|x=1 c=2"},
		{"encoding and bare input", csv, `data _null_; infile "t.csv" encoding="utf-8"; input; put "> " _infile_; run;`, "a,b|1,2"},
		{"utf-8 byte order mark", "\ufeff" + csv, `data _null_; infile "t.csv"; input; put "> " _infile_; run;`, "a,b|1,2"},
		{"formatted", csv, `data _null_; infile "t.csv"; input x $1. +1 y $1.; put "> " x= y=; run;`, "x=a y=b|x=1 y=2"},
		{"implied decimals", "12345\n", `data _null_; infile "t.csv"; input x 5.2; put "> " x=; run;`, "x=123.45"},
		{"column ranges", "ann 13 x\nbob 14 y\n", `data _null_; infile "t.csv"; input n $ 1-3 a 5-6 c $ 8; put "> " n= a= c=; run;`, "n=ann a=13 c=x|n=bob a=14 c=y"},
		{"colon informat", "Christopher 01jan2020 5\nbo 02jan2020 6\n", `data _null_; infile "t.csv"; input n :$10. d :date9. z; put "> " n= d= z=; run;`, "n=Christophe d=21915 z=5|n=bo d=21916 z=6"},
		{"pointer then list", "xx 1\nxx 2\n", `data _null_; infile "t.csv"; input @3 v; put "> " v=; run;`, "v=1|v=2"},
		{"hold then reread", people, `data _null_; infile "t.csv" dlm="," missover; input @; if _infile_ =: "b" then delete; input n $ a; put "> " n= a=; run;`, "n=ann a=13|n=cy a=15"},
		{"formatted double hold", "abc\nd\n", `data _null_; infile "t.csv"; input x $1. @@; put "> " x=; run;`, "x=a|x=b|x=c|x=d"},
		{"list double hold", "1 2\n3\n", `data _null_; infile "t.csv"; input x @@; put "> " x=; run;`, "x=1|x=2|x=3"},
		{"missover", people, `data _null_; infile "t.csv" dlm="," missover; input n $ a w; put "> " n= a= w=; run;`, "n=ann a=13 w=84.5|n=bob a=. w=.|n=cy a=15 w=90"},
		{"end option", people, `data _null_; infile "t.csv" dlm="," end=eof; input n $; put "> " n= eof=; run;`, "n=ann eof=0|n=bob eof=0|n=cy eof=1"},
		{"hex delimiter", "a\tb\n1\t2\n", `data _null_; infile "t.csv" dlm='09'x; input x $ y $; put "> " x= y=; run;`, "x=a y=b|x=1 y=2"},
		{"dsd defaults to comma", "a,,c\n", `data _null_; infile "t.csv" dsd; input x $ y $ z $; put "> " x= y= z=; run;`, "x=a y= z=c"},
		{"record pointer", "1\n2\n3\n4\n", `data _null_; infile "t.csv"; input a / b; put "> " a= b=; run;`, "a=1 b=2|a=3 b=4"},
		{"empty file", "", `data _null_; infile "t.csv"; input; put "> read"; run;`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log, s := inputLog(t, tc.data, tc.prog)
			if s.Log.Errors > 0 {
				t.Fatalf("errors:\n%s", log)
			}
			if got := putLines(log); got != tc.want {
				t.Errorf("got  %s\nwant %s", got, tc.want)
			}
		})
	}
}

func TestInputWithoutProgressStops(t *testing.T) {
	for _, input := range []string{`input @@;`, `input @1 x $1. @@;`, `input x $ 1-2 @@;`} {
		log, _ := inputLog(t, "abc\ndef\n", `data _null_; infile "t.csv"; `+input+` run;`)
		if !strings.Contains(log, "stopped due to looping") {
			t.Errorf("%s: no looping note:\n%s", input, log)
		}
	}
}

func TestInfileUnsupported(t *testing.T) {
	for _, tc := range []struct{ prog, want string }{
		{"filename z zip \"t.zip\";\ndata _null_; infile z(t.csv); input; put _infile_; run;", "FILENAME ZIP access method is not supported"},
		{`data _null_; infile z; input; run;`, "No logical assign for filename Z."},
		{`filename z "t.csv"; data _null_; infile z(t.csv); input; run;`, "INFILE Z(member) is not supported"},
		{`data _null_; infile "t.csv" encoding="shift-jis"; input; run;`, "ENCODING=shift-jis is not supported"},
		{`data _null_; infile "t.csv" line=l; input; run;`, "INFILE option LINE is not supported"},
		{`data _null_; infile "t.csv"; input @; _infile_ = "x"; run;`, "Assigning a value to _INFILE_"},
	} {
		log, s := inputLog(t, "a,b\n1,2\n", tc.prog)
		if s.Log.Errors == 0 || !strings.Contains(log, tc.want) {
			t.Errorf("%s\nwant error %q, got:\n%s", tc.prog, tc.want, log)
		}
	}
}

func TestInfileOptionVarsNotOutput(t *testing.T) {
	_, s := inputLog(t, "a,b\n1,2\n", `data d; infile "t.csv" column=c end=eof; input x $1.; y = _infile_; run;`)
	d := s.Dataset("d")
	if d == nil || len(d.Rows) != 2 {
		t.Fatalf("want 2 rows, got %+v", d)
	}
	var names []string
	for _, v := range d.Vars {
		names = append(names, v.Name)
	}
	if got := strings.Join(names, " "); got != "x y" {
		t.Errorf("variables = %s, want x y", got)
	}
	if d.Rows[1][1].Str != "1,2" {
		t.Errorf("y = %q, want 1,2", d.Rows[1][1].Str)
	}
}

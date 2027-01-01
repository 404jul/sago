package sas

import (
	"archive/zip"
	"bytes"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// bpRunErrs runs src without failing on errors and returns the session and
// every log line.
func bpRunErrs(t *testing.T, dir, src string) (*Session, string) {
	t.Helper()
	s := NewSession(dir)
	s.RunProgram(src)
	var b strings.Builder
	for _, e := range s.Log.Entries {
		b.WriteString(e.String())
		b.WriteByte('\n')
	}
	return s, b.String()
}

func bpFile(t *testing.T, s *Session, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(s.Dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func bpSameData(t *testing.T, got, want *Dataset) {
	t.Helper()
	if len(got.Rows) != len(want.Rows) || len(got.Vars) != len(want.Vars) {
		t.Fatalf("shape %dx%d, want %dx%d", len(got.Rows), len(got.Vars), len(want.Rows), len(want.Vars))
	}
	for j, v := range want.Vars {
		if !strings.EqualFold(got.Vars[j].Name, v.Name) || got.Vars[j].Char != v.Char {
			t.Fatalf("var %d = %s/%v, want %s/%v", j, got.Vars[j].Name, got.Vars[j].Char, v.Name, v.Char)
		}
	}
	for i, r := range want.Rows {
		for j, a := range r {
			b := got.Rows[i][j]
			switch {
			case a.Char:
				if strings.TrimSpace(a.Str) != strings.TrimSpace(b.Str) {
					t.Fatalf("row %d %s: %q, want %q", i, want.Vars[j].Name, b.Str, a.Str)
				}
			case math.IsNaN(a.Num):
				if !math.IsNaN(b.Num) {
					t.Fatalf("row %d %s: %v, want missing", i, want.Vars[j].Name, b.Num)
				}
			case a.Num != b.Num:
				t.Fatalf("row %d %s: %v, want %v", i, want.Vars[j].Name, b.Num, a.Num)
			}
		}
	}
}

// bpSheetXML returns the first worksheet part of the xlsx workbook bytes,
// read with the standard zip reader independently of the sago importer.
func bpSheetXML(t *testing.T, b []byte) string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatalf("not a zip workbook: %v", err)
	}
	for _, f := range zr.File {
		if f.Name != "xl/worksheets/sheet1.xml" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		defer rc.Close()
		x, err := io.ReadAll(rc)
		if err != nil {
			t.Fatal(err)
		}
		return string(x)
	}
	t.Fatal("workbook has no xl/worksheets/sheet1.xml")
	return ""
}

// Columns past Z roll over to AA, AB when GETNAMES=NO (SAS/ACCESS PC Files
// names them by Excel column letter, not VAR1, VAR2).
func TestBpXlsxGetnamesNoColumnLetters(t *testing.T) {
	s := bpRun(t, `data wide; array v{28} v1-v28; do i=1 to 28; v{i}=i; end; drop i; run;
	proc export data=wide outfile="wide.xlsx" dbms=xlsx replace; putnames=no; run;
	proc import datafile="wide.xlsx" out=w dbms=xlsx replace; getnames=no; run;`)
	w := s.Dataset("W")
	if len(w.Rows) != 1 || len(w.Vars) != 28 {
		t.Fatalf("got %d rows, %d vars", len(w.Rows), len(w.Vars))
	}
	for j, want := range map[int]string{0: "A", 1: "B", 25: "Z", 26: "AA", 27: "AB"} {
		if got := w.Vars[j].Name; got != want {
			t.Errorf("column %d named %q, want %q", j, got, want)
		}
		if w.Rows[0][j].Num != float64(j+1) {
			t.Errorf("column %d value %v, want %d", j, w.Rows[0][j].Num, j+1)
		}
	}
}

// With GETNAMES=YES header cells are sanitised into valid, unique names.
func TestBpXlsxHeaderNames(t *testing.T) {
	s := bpRun(t, `data hdr; length a $12 b $12 c $12 d $12;
	a="Order Total"; b="order total"; c="1st"; d="ORDER_TOTAL"; output;
	a="x"; b="y"; c="z"; d="w"; output;
	run;
	proc export data=hdr outfile="hdr.xlsx" dbms=xlsx replace; putnames=no; run;
	proc import datafile="hdr.xlsx" out=w dbms=xlsx replace; getnames=yes; run;`)
	w := s.Dataset("W")
	want := []string{"Order_Total", "order_total2", "_1st", "ORDER_TOTAL3"}
	if len(w.Vars) != len(want) || len(w.Rows) != 1 {
		t.Fatalf("got %d vars, %d rows", len(w.Vars), len(w.Rows))
	}
	for j, n := range want {
		if w.Vars[j].Name != n {
			t.Errorf("column %d named %q, want %q", j, w.Vars[j].Name, n)
		}
	}
	if w.Rows[0][0].Str != "x" || w.Rows[0][3].Str != "w" {
		t.Errorf("row %v", w.Rows[0])
	}
}

// The exact SASHELP.CLASS example from the issue: a genuine workbook is
// written, not CSV text, and reads back identically.
func TestBpXlsxClassRoundTrip(t *testing.T) {
	s := bpRun(t, `proc export data=sashelp.class outfile="c.xlsx" dbms=xlsx replace; run;
	proc import datafile="c.xlsx" out=w dbms=xlsx replace; run;`)
	if b := bpFile(t, s, "c.xlsx"); !bytes.HasPrefix(b, []byte("PK")) || bytes.Contains(b, []byte("Alfred,M")) {
		t.Fatalf("c.xlsx is not a zip workbook: %.20q", b)
	}
	bpSameData(t, s.Dataset("W"), s.Dataset("SASHELP.CLASS"))
}

func TestBpXlsxTypesMissingSheetRange(t *testing.T) {
	s := bpRun(t, `data src; length name $10 x 8 d 8; format d date9.;
	name="Ann"; x=1.5; d='05MAR2020'd; output;
	name=""; x=.; d=.; output;
	name="Bob, Jr"; x=-2; d='01JAN1960'd; output;
	name="Cy"; x=3; d='15JUN1950'd; output;
	run;
	proc export data=src outfile="t.xlsx" dbms=xlsx replace; sheet="Data"; run;
	proc import datafile="t.xlsx" out=w dbms=xlsx replace; sheet="Data"; getnames=yes; run;
	proc import datafile="t.xlsx" out=r dbms=xlsx replace; range="Data$A1:B3"; run;
	proc import datafile="t.xlsx" out=h dbms=xlsx replace; sheet="Data"; getnames=no; run;`)
	src, w := s.Dataset("SRC"), s.Dataset("W")
	bpSameData(t, w, src)
	if w.Vars[0].Char != true || w.Vars[1].Char || w.Vars[2].Char {
		t.Fatalf("types %v %v %v", w.Vars[0].Char, w.Vars[1].Char, w.Vars[2].Char)
	}
	// SAS dates: 05MAR2020 = 21979, 01JAN1960 = 0, 15JUN1950 = -3487.
	if w.Rows[0][2].Num != 21979 || w.Rows[2][2].Num != 0 || w.Rows[3][2].Num != -3487 {
		t.Fatalf("dates %v %v %v, want 21979 0 -3487", w.Rows[0][2].Num, w.Rows[2][2].Num, w.Rows[3][2].Num)
	}
	// The workbook itself stores Excel serials (SAS date + 21916).
	xml := bpSheetXML(t, bpFile(t, s, "t.xlsx"))
	for _, serial := range []string{"43895", "21916", "18429"} {
		if !strings.Contains(xml, "<v>"+serial+"</v>") {
			t.Errorf("sheet has no Excel serial %s", serial)
		}
	}
	r := s.Dataset("R")
	if len(r.Rows) != 2 || len(r.Vars) != 2 || r.Rows[0][0].Str != "Ann" || r.Rows[0][1].Num != 1.5 || !math.IsNaN(r.Rows[1][1].Num) {
		t.Fatalf("range read: %d rows, %d vars, %v", len(r.Rows), len(r.Vars), r.Rows)
	}
	h := s.Dataset("H")
	if len(h.Rows) != len(src.Rows)+1 || h.Vars[0].Name != "A" || h.Vars[1].Name != "B" || h.Vars[2].Name != "C" {
		t.Fatalf("getnames=no: %d rows, vars %s %s %s", len(h.Rows), h.Vars[0].Name, h.Vars[1].Name, h.Vars[2].Name)
	}
}

// A final observation whose values are all missing is an explicit empty row in
// the exported sheet and must survive the round trip.
func TestBpXlsxTrailingMissingRowKept(t *testing.T) {
	s := bpRun(t, `data src; length name $10 x 8;
	name="a"; x=1; output;
	name="b"; x=2; output;
	name=""; x=.; output;
	run;
	proc export data=src outfile="e.xlsx" dbms=xlsx replace; run;
	proc import datafile="e.xlsx" out=w dbms=xlsx replace; getnames=yes; run;
	proc import datafile="e.xlsx" out=h dbms=xlsx replace; getnames=no; run;`)
	w := s.Dataset("W")
	if len(w.Rows) != 3 {
		t.Fatalf("got %d rows, want 3", len(w.Rows))
	}
	if last := w.Rows[2]; last[0].Str != "" || !math.IsNaN(last[1].Num) {
		t.Errorf("last row %v, want all missing", last)
	}
	if w.Rows[1][0].Str != "b" || w.Rows[1][1].Num != 2 {
		t.Errorf("row 2 %v", w.Rows[1])
	}
	if h := s.Dataset("H"); len(h.Rows) != 4 {
		t.Errorf("getnames=no: got %d rows, want 4", len(h.Rows))
	}
}

func TestBpXlsxPutnamesNo(t *testing.T) {
	s := bpRun(t, `proc export data=sashelp.class outfile="n.xlsx" dbms=xlsx replace; putnames=no; run;
	proc import datafile="n.xlsx" out=w dbms=xlsx replace; getnames=no; run;`)
	w := s.Dataset("W")
	if len(w.Rows) != 19 || w.Vars[0].Name != "A" || w.Rows[0][0].Str != "Alfred" || w.Rows[0][2].Num != 14 {
		t.Fatalf("got %d rows, first %v", len(w.Rows), w.Rows[0])
	}
}

func TestBpXlsxExtensionAndFileref(t *testing.T) {
	s := bpRun(t, `filename wb "ref.xlsx";
	proc export data=sashelp.class outfile="auto.xlsx" replace; run;
	proc export data=sashelp.class outfile=wb replace; run;
	proc export data=sashelp.class outfile="auto.csv" replace; run;
	proc export data=sashelp.class outfile="noext" replace; run;
	proc import datafile="auto.xlsx" out=a replace; run;
	proc import datafile=wb out=b replace; run;`)
	for _, f := range []string{"auto.xlsx", "ref.xlsx"} {
		if !bytes.HasPrefix(bpFile(t, s, f), []byte("PK")) {
			t.Errorf("%s was not written as a workbook", f)
		}
	}
	for _, f := range []string{"auto.csv", "noext"} {
		if !bytes.HasPrefix(bpFile(t, s, f), []byte("Name,Sex,Age,Height,Weight")) {
			t.Errorf("%s was not written as CSV", f)
		}
	}
	for _, n := range []string{"A", "B"} {
		bpSameData(t, s.Dataset(n), s.Dataset("SASHELP.CLASS"))
	}
}

func TestBpXlsxExportReplaceRules(t *testing.T) {
	dir := t.TempDir()
	s, log := bpRunErrs(t, dir, `proc export data=sashelp.class outfile="c.xlsx" dbms=xlsx; run;`)
	if s.Log.Errors != 0 {
		t.Fatalf("first export failed: %s", log)
	}
	first := bpFile(t, s, "c.xlsx")
	s, log = bpRunErrs(t, dir, `proc export data=sashelp.cars outfile="c.xlsx" dbms=xlsx; run;`)
	if s.Log.Errors != 1 || !strings.Contains(log, "already exists") {
		t.Fatalf("want REPLACE error, got:\n%s", log)
	}
	if !bytes.Equal(bpFile(t, s, "c.xlsx"), first) {
		t.Fatal("existing workbook was modified without REPLACE")
	}
	s, log = bpRunErrs(t, dir, `proc export data=sashelp.cars outfile="c.xlsx" dbms=xlsx replace; run;
	proc import datafile="c.xlsx" out=w dbms=xlsx; run;`)
	if s.Log.Errors != 0 || len(s.Dataset("W").Rows) != 428 {
		t.Fatalf("REPLACE export did not replace the workbook:\n%s", log)
	}
}

func TestBpImportDatasetReplaceRules(t *testing.T) {
	s := bpRun(t, `proc export data=sashelp.class outfile="c.xlsx" dbms=xlsx replace; run;
	proc export data=sashelp.cars outfile="d.xlsx" dbms=xlsx replace; run;
	proc import datafile="c.xlsx" out=w dbms=xlsx; run;
	proc import datafile="d.xlsx" out=w dbms=xlsx; run;`)
	if w := s.Dataset("W"); len(w.Rows) != 19 {
		t.Fatalf("W has %d rows; import without REPLACE must keep the existing data set", len(w.Rows))
	}
	s.RunProgram(`proc import datafile="d.xlsx" out=w dbms=xlsx replace; run;`)
	if w := s.Dataset("W"); len(w.Rows) != 428 {
		t.Fatalf("W has %d rows after REPLACE, want 428", len(w.Rows))
	}
}

func TestBpUnsupportedDBMSKeepsTarget(t *testing.T) {
	dir := t.TempDir()
	keep := filepath.Join(dir, "keep.xlsx")
	if err := os.WriteFile(keep, []byte("precious"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, log := bpRunErrs(t, dir, `proc export data=sashelp.class outfile="keep.xlsx" dbms=json replace; run;
	proc export data=sashelp.class outfile="new.csv" dbms=json replace; run;
	proc export data=sashelp.class outfile="new.xlsx" dbms=xls replace; run;
	data w; x=1; run;
	proc import datafile="keep.xlsx" out=w dbms=json replace; run;`)
	if s.Log.Errors != 4 || strings.Count(log, "is not supported") != 4 {
		t.Fatalf("want four DBMS errors, got %d:\n%s", s.Log.Errors, log)
	}
	if got := bpFile(t, s, "keep.xlsx"); string(got) != "precious" {
		t.Fatalf("keep.xlsx overwritten with %.30q", got)
	}
	for _, f := range []string{"new.csv", "new.xlsx"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err == nil {
			t.Errorf("%s was written despite unsupported DBMS", f)
		}
	}
	if w := s.Dataset("W"); len(w.Vars) != 1 || w.Vars[0].Name != "x" && w.Vars[0].Name != "X" {
		t.Fatalf("W replaced by failed import: %v", w.Vars)
	}
}

func TestBpDelimitedDBMS(t *testing.T) {
	s := bpRun(t, `proc export data=sashelp.class outfile="c.csv" replace; run;
	proc export data=sashelp.class outfile="c.tab" dbms=tab replace; run;
	proc export data=sashelp.class outfile="c.dlm" dbms=dlm replace; delimiter='|'; run;
	proc import datafile="c.csv" out=a replace; run;
	proc import datafile="c.tab" out=b replace; run;
	proc import datafile="c.dlm" out=c dbms=dlm replace; delimiter='|'; run;`)
	if h := string(bytes.SplitN(bpFile(t, s, "c.tab"), []byte("\r\n"), 2)[0]); h != "Name\tSex\tAge\tHeight\tWeight" {
		t.Errorf("tab header %q", h)
	}
	if h := string(bytes.SplitN(bpFile(t, s, "c.dlm"), []byte("\r\n"), 2)[0]); h != "Name|Sex|Age|Height|Weight" {
		t.Errorf("dlm header %q", h)
	}
	if bytes.Contains(bpFile(t, s, "c.csv"), []byte("PK")) {
		t.Error("CSV export looks like a workbook")
	}
	for _, n := range []string{"A", "B", "C"} {
		bpSameData(t, s.Dataset(n), s.Dataset("SASHELP.CLASS"))
	}
}

// EXPORT of SASHELP.CARS (formatted values such as $36,945) followed by
// IMPORT must reproduce every value and variable type.
func TestBpExportImportRoundTrip(t *testing.T) {
	s := bpRun(t, `proc export data=sashelp.cars outfile="c.csv" dbms=csv replace; run;
	proc import datafile="c.csv" out=back dbms=csv replace; getnames=yes; run;`)
	orig, back := s.Dataset("SASHELP.CARS"), s.Dataset("BACK")
	if len(back.Rows) != len(orig.Rows) || len(back.Vars) != len(orig.Vars) {
		t.Fatalf("shape %dx%d, want %dx%d", len(back.Rows), len(back.Vars), len(orig.Rows), len(orig.Vars))
	}
	for j, v := range orig.Vars {
		if back.Vars[j].Name != v.Name || back.Vars[j].Char != v.Char {
			t.Fatalf("var %d = %s/%v, want %s/%v", j, back.Vars[j].Name, back.Vars[j].Char, v.Name, v.Char)
		}
	}
	for i, r := range orig.Rows {
		for j := range orig.Vars {
			a, b := r[j], back.Rows[i][j]
			if a.Char {
				if a.Str != b.Str && " "+b.Str != a.Str {
					t.Fatalf("row %d %s: %q vs %q", i, orig.Vars[j].Name, b.Str, a.Str)
				}
			} else if !(math.IsNaN(a.Num) && math.IsNaN(b.Num)) && a.Num != b.Num {
				t.Fatalf("row %d %s: %v vs %v", i, orig.Vars[j].Name, b.Num, a.Num)
			}
		}
	}
}

func TestBpSortNodupkey(t *testing.T) {
	s := bpRun(t, `proc sort data=sashelp.class out=o nodupkey dupout=d; by sex descending age; run;`)
	o, d := s.Dataset("O"), s.Dataset("D")
	// distinct (sex, age) pairs in CLASS: F 11..15 (5), M 11..16 (6)
	if len(o.Rows) != 11 || len(d.Rows) != 8 {
		t.Fatalf("got %d kept, %d dups", len(o.Rows), len(d.Rows))
	}
	if o.Rows[0][1].Str != "F" || o.Rows[0][2].Num != 15 || o.Rows[0][0].Str != "Janet" {
		t.Fatalf("first row %v", o.Rows[0])
	}
}

func TestBpSurveySelectURS(t *testing.T) {
	s := bpRun(t, `proc surveyselect data=sashelp.cars(keep=horsepower) noprint seed=1 out=b method=urs samprate=1 outhits reps=1000; run;`)
	b := s.Dataset("B")
	if len(b.Rows) != 428000 || b.Vars[0].Name != "Replicate" || b.Vars[2].Name != "NumberHits" {
		t.Fatalf("rows=%d vars=%v", len(b.Rows), b.Vars[0].Name)
	}
}

package sas

import (
	"archive/zip"
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

type xwC struct {
	R string `xml:"r,attr"`
	S int    `xml:"s,attr"`
	T string `xml:"t,attr"`
	V string `xml:"v"`
	I string `xml:"is>t"`
}

type xwSheetDoc struct {
	DimR struct {
		Ref string `xml:"ref,attr"`
	} `xml:"dimension"`
	Rows []struct {
		R     int   `xml:"r,attr"`
		Cells []xwC `xml:"c"`
	} `xml:"sheetData>row"`
}

type xwStyleDoc struct {
	NumFmts []struct {
		ID   int    `xml:"numFmtId,attr"`
		Code string `xml:"formatCode,attr"`
	} `xml:"numFmts>numFmt"`
	Xfs []struct {
		NumFmtID int `xml:"numFmtId,attr"`
	} `xml:"cellXfs>xf"`
}

// xwOut is a written workbook, read back with encoding/zip and encoding/xml only.
type xwOut struct {
	t     *testing.T
	path  string
	parts map[string]string
	order []string
	sheet xwSheetDoc
	style xwStyleDoc
}

func xwOpts(src string) *Opts {
	toks, _ := Tokenize(src, 1)
	return ParseOpts(toks)
}

func xwSheetOpt(name string) *Opts {
	return &Opts{List: []Opt{{Key: "SHEET", Eq: true, Val: []Token{{Kind: TString, Text: name}}}}}
}

func xwDS(vars []*Var, rows ...[]Value) *Dataset {
	d := NewDataset("T")
	d.Vars = vars
	d.Rows = rows
	return d
}

func xwNumVar(name, format string) *Var { return &Var{Name: name, Length: 8, Format: format} }
func xwChrVar(name string) *Var         { return &Var{Name: name, Char: true, Length: 200} }

func xwWellFormed(t *testing.T, name, body string) {
	t.Helper()
	dec := xml.NewDecoder(strings.NewReader(body))
	for {
		if _, err := dec.Token(); err == io.EOF {
			return
		} else if err != nil {
			t.Fatalf("%s is not well-formed XML: %v", name, err)
		}
	}
}

func xwUnzip(t *testing.T, path string) (map[string]string, []string) {
	t.Helper()
	zr, err := zip.OpenReader(path)
	if err != nil {
		t.Fatalf("not a ZIP archive: %v", err)
	}
	defer zr.Close()
	parts := map[string]string{}
	var order []string
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		parts[f.Name] = string(b)
		order = append(order, f.Name)
		xwWellFormed(t, f.Name, string(b))
	}
	return parts, order
}

func xwWrite(t *testing.T, d *Dataset, o *Opts) *xwOut {
	t.Helper()
	path := filepath.Join(t.TempDir(), "out.xlsx")
	if err := bpWriteXLSX(path, d, o); err != nil {
		t.Fatal(err)
	}
	x := &xwOut{t: t, path: path}
	x.parts, x.order = xwUnzip(t, path)
	if err := xml.Unmarshal([]byte(x.parts["xl/worksheets/sheet1.xml"]), &x.sheet); err != nil {
		t.Fatal(err)
	}
	if err := xml.Unmarshal([]byte(x.parts["xl/styles.xml"]), &x.style); err != nil {
		t.Fatal(err)
	}
	return x
}

func (x *xwOut) cell(ref string) (xwC, bool) {
	for _, r := range x.sheet.Rows {
		for _, c := range r.Cells {
			if c.R == ref {
				return c, true
			}
		}
	}
	return xwC{}, false
}

func (x *xwOut) wantNum(ref string, want float64) {
	x.t.Helper()
	c, ok := x.cell(ref)
	if !ok || c.T != "" || c.V == "" {
		x.t.Fatalf("%s = %+v (found %v), want a numeric cell", ref, c, ok)
	}
	got, err := strconv.ParseFloat(c.V, 64)
	if err != nil || math.Abs(got-want) > 1e-12*math.Max(1, math.Abs(want)) {
		x.t.Fatalf("%s = %q, want %v", ref, c.V, want)
	}
}

func (x *xwOut) wantExactNum(ref string, want float64) {
	x.t.Helper()
	x.wantNum(ref, want)
	c, _ := x.cell(ref)
	if got, _ := strconv.ParseFloat(c.V, 64); got != want {
		x.t.Fatalf("%s = %q, parses to %v, want exactly %v", ref, c.V, got, want)
	}
}

func (x *xwOut) wantStr(ref, want string) {
	x.t.Helper()
	c, ok := x.cell(ref)
	if !ok || c.T != "inlineStr" || c.V != "" {
		x.t.Fatalf("%s = %+v (found %v), want an inline string cell", ref, c, ok)
	}
	if c.I != want {
		x.t.Fatalf("%s = %q, want %q", ref, c.I, want)
	}
}

func (x *xwOut) wantEmpty(ref string) {
	x.t.Helper()
	if c, ok := x.cell(ref); ok {
		x.t.Fatalf("%s should be empty, got %+v", ref, c)
	}
}

// fmtCode returns the number format code applied to a cell ("" = General).
func (x *xwOut) fmtCode(ref string) string {
	x.t.Helper()
	c, ok := x.cell(ref)
	if !ok {
		x.t.Fatalf("%s missing", ref)
	}
	if c.S < 0 || c.S >= len(x.style.Xfs) {
		x.t.Fatalf("%s uses style %d but only %d cellXfs exist", ref, c.S, len(x.style.Xfs))
	}
	id := x.style.Xfs[c.S].NumFmtID
	if id == 0 {
		return ""
	}
	for _, f := range x.style.NumFmts {
		if f.ID == id {
			return f.Code
		}
	}
	x.t.Fatalf("%s uses undefined numFmtId %d", ref, id)
	return ""
}

func xwNoLeftovers(t *testing.T, dir string, want ...string) {
	t.Helper()
	ents, _ := os.ReadDir(dir)
	var got []string
	for _, e := range ents {
		got = append(got, e.Name())
	}
	sort.Strings(got)
	sort.Strings(want)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("directory holds %v, want %v", got, want)
	}
}

func TestXlsxWritePackageStructure(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "out.xlsx")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	d := xwDS([]*Var{xwNumVar("X", ""), xwChrVar("C")}, []Value{NumV(1), StrV("a")})
	if err := bpWriteXLSX(path, d, &Opts{}); err != nil {
		t.Fatal(err)
	}
	xwNoLeftovers(t, dir, "out.xlsx")
	parts, order := xwUnzip(t, path)
	wantParts := []string{"[Content_Types].xml", "_rels/.rels", "xl/_rels/workbook.xml.rels", "xl/styles.xml", "xl/workbook.xml", "xl/worksheets/sheet1.xml"}
	got := append([]string(nil), order...)
	sort.Strings(got)
	if strings.Join(got, "|") != strings.Join(wantParts, "|") {
		t.Fatalf("parts = %v, want %v", got, wantParts)
	}
	if order[0] != "[Content_Types].xml" {
		t.Errorf("first part = %q, want [Content_Types].xml", order[0])
	}
	for name, sub := range map[string]string{
		"[Content_Types].xml":        `PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"`,
		"_rels/.rels":                `officeDocument" Target="xl/workbook.xml"`,
		"xl/_rels/workbook.xml.rels": `Target="worksheets/sheet1.xml"`,
		"xl/workbook.xml":            `<sheet name="Sheet1" sheetId="1" r:id="rId1"/>`,
	} {
		if !strings.Contains(parts[name], sub) {
			t.Errorf("%s lacks %s:\n%s", name, sub, parts[name])
		}
	}
	if !strings.Contains(parts["[Content_Types].xml"], `/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"`) ||
		!strings.Contains(parts["[Content_Types].xml"], `/xl/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"`) {
		t.Errorf("content types incomplete:\n%s", parts["[Content_Types].xml"])
	}
	if !strings.Contains(parts["xl/workbook.xml"], `date1904="0"`) {
		t.Errorf("workbook must pin the 1900 date system")
	}
	var st xwStyleDoc
	if err := xml.Unmarshal([]byte(parts["xl/styles.xml"]), &st); err != nil || len(st.Xfs) != 1 {
		t.Fatalf("plain workbook cellXfs = %d (%v), want only the default xf", len(st.Xfs), err)
	}
}

func TestXlsxWriteValuesAndTypes(t *testing.T) {
	neg0 := math.Copysign(0, -1)
	d := xwDS([]*Var{xwNumVar("N", "DOLLAR12.2"), xwChrVar("C")},
		[]Value{NumV(0.1 + 0.2), StrV("007")},
		[]Value{NumV(1234567890123.456), StrV("=1+1")},
		[]Value{NumV(neg0), StrV("  lead")},
		[]Value{NumV(1e21), StrV("trail   ")},
		[]Value{Missing, StrV("")},
		[]Value{NumV(123456789.123456789), StrV("   ")},
		[]Value{NumV(-1.5e-300), StrV(`a&b<c>"d'e héllo 世界 😀`)},
		[]Value{NumV(1e-7), StrV("\x01x_x0041_y\ttab\nnl")},
		[]Value{NumV(math.MaxFloat64), StrV("1")},
		[]Value{NumV(-42), StrV("TRUE")},
	)
	x := xwWrite(t, d, &Opts{})
	if x.sheet.DimR.Ref != "A1:B11" {
		t.Errorf("dimension = %q, want A1:B11", x.sheet.DimR.Ref)
	}
	x.wantStr("A1", "N")
	x.wantStr("B1", "C")
	x.wantExactNum("A2", 0.1+0.2)
	x.wantExactNum("A3", 1234567890123.456)
	x.wantExactNum("A4", 0)
	x.wantExactNum("A5", 1e21)
	x.wantEmpty("A6")
	x.wantExactNum("A7", 123456789.123456789)
	x.wantExactNum("A8", -1.5e-300)
	x.wantExactNum("A9", 1e-7)
	x.wantExactNum("A10", math.MaxFloat64)
	x.wantExactNum("A11", -42)
	if c, _ := x.cell("A2"); c.S != 0 {
		t.Errorf("DOLLAR format must not become a cell style (got s=%d); the number is stored as-is", c.S)
	}
	if c, _ := x.cell("A4"); c.V != "0" {
		t.Errorf("negative zero stored as %q, want 0", c.V)
	}
	x.wantStr("B2", "007")
	x.wantStr("B3", "=1+1")
	x.wantStr("B4", "  lead")
	x.wantStr("B5", "trail")
	x.wantEmpty("B6")
	x.wantEmpty("B7")
	x.wantStr("B8", `a&b<c>"d'e héllo 世界 😀`)
	x.wantStr("B9", "_x0001_x_x005F_x0041_y\ttab\nnl")
	x.wantStr("B10", "1")
	x.wantStr("B11", "TRUE")
	raw := x.parts["xl/worksheets/sheet1.xml"]
	if strings.ContainsAny(raw, "\x00\x01") {
		t.Errorf("control characters leaked into the sheet XML")
	}
	for _, sub := range []string{`a&amp;b&lt;c&gt;&#34;d&#39;e`, `<t xml:space="preserve">  lead</t>`, "héllo 世界 😀"} {
		if !strings.Contains(raw, sub) {
			t.Errorf("sheet XML lacks %q", sub)
		}
	}
	if strings.Contains(raw, "<f>") {
		t.Errorf("text starting with '=' must not become a formula")
	}
}

func TestXlsxWriteDatesAreSerialNumbers(t *testing.T) {
	// SAS day counts: 1900-01-01 = -21914, 1900-02-28 = -21856, 1900-03-01 = -21855,
	// 2020-02-29 = 21974, 9999-12-31 = 2936549.
	d := xwDS([]*Var{
		xwNumVar("D", "DATE9."), xwNumVar("D2", "date7."), xwNumVar("M", "MMDDYY10."),
		xwNumVar("DT", "DATETIME20."), xwNumVar("T", "TIME8."), xwNumVar("Y", "YEAR4."), xwNumVar("P", "COMMA10.2"),
	},
		[]Value{NumV(0), NumV(0), NumV(21974), NumV(129600), NumV(3600), NumV(21974), NumV(1234.5678)},
		[]Value{NumV(-21914), NumV(-21856), NumV(-21855), NumV(-86400), NumV(90000), NumV(0), NumV(2)},
		[]Value{NumV(-21856), NumV(-21855), NumV(2936549), NumV(0), NumV(-60), NumV(1), NumV(3)},
		[]Value{NumV(-21855), Missing, Missing, Missing, Missing, Missing, Missing},
		[]Value{NumV(21974), NumV(0.75), NumV(1), NumV(43200), NumV(0), NumV(2), NumV(4)},
		[]Value{NumV(2936549), NumV(2936549), NumV(0), NumV(0.5), NumV(86399), NumV(3), NumV(5)},
	)
	x := xwWrite(t, d, &Opts{})
	for ref, want := range map[string]float64{
		"A2": 21916, // 1960-01-01
		"A3": 1,     // 1900-01-01
		"A4": 59,    // 1900-02-28, before Excel's phantom Feb 29
		"A5": 61,    // 1900-03-01, after it
		"A6": 43890, // 2020-02-29
		"A7": 2958465,
		"B3": 59,
		"B4": 61,
		"B6": 21916, // 0.75 is floored by a date format
		"C2": 43890,
		"C3": 61,
		"C4": 2958465,
		"C6": 21917,
		"D2": 21917.5,
		"D3": 21915, // -86400 s = 1959-12-31
		"D4": 21916,
		"D6": 21916.5,
		"D7": 21916 + 0.5/86400,
		"E2": 1.0 / 24,
		"E3": 90000.0 / 86400,
		"E4": -60, // negative TIME stays a plain number
		"E6": 0,
		"E7": 86399.0 / 86400,
		"F2": 43890,
		"F3": 21916,
		"G2": 1234.5678,
	} {
		x.wantNum(ref, want)
	}
	x.wantExactNum("A2", 21916)
	x.wantExactNum("A5", 61)
	for ref, want := range map[string]string{
		"A2": "ddmmmyyyy", "B2": "ddmmmyy", "C2": "mm/dd/yyyy", "D2": "ddmmmyyyy:hh:mm:ss",
		"E2": "[h]:mm:ss", "F2": "yyyy", "G2": "",
	} {
		if got := x.fmtCode(ref); got != want {
			t.Errorf("%s style = %q, want %q", ref, got, want)
		}
	}
	a, _ := x.cell("A2")
	a7, _ := x.cell("A7")
	if a.S == 0 || a.S != a7.S {
		t.Errorf("date cells share one nonzero style, got %d and %d", a.S, a7.S)
	}
	if e, _ := x.cell("E6"); e.S == 0 || e.V != "0" {
		t.Errorf("time of day 0 cell = %+v, want styled 0", e)
	}
	if c, _ := x.cell("E4"); c.S != 0 || c.V != "-60" {
		t.Errorf("negative TIME cell = %+v, want unstyled -60", c)
	}
	if got, ok := x.cell("A5"); !ok || got.S == 0 {
		t.Errorf("date cell A5 = %+v, want styled", got)
	}
	// A distinct code per distinct format: DATE9, DATE7, MMDDYY10, DATETIME, TIME, YEAR.
	if len(x.style.Xfs) != 7 {
		t.Errorf("cellXfs = %d, want 1 default + 6 distinct formats", len(x.style.Xfs))
	}
}

func TestXlsxWriteTimeNegativeStaysPlain(t *testing.T) {
	d := xwDS([]*Var{xwNumVar("T", "TIME8.")}, []Value{NumV(-60)}, []Value{NumV(60)})
	x := xwWrite(t, d, &Opts{})
	x.wantExactNum("A2", -60)
	if c, _ := x.cell("A2"); c.S != 0 {
		t.Errorf("negative TIME value must stay an unstyled number, got s=%d", c.S)
	}
	x.wantNum("A3", 60.0/86400)
	if got := x.fmtCode("A3"); got != "[h]:mm:ss" {
		t.Errorf("TIME style = %q", got)
	}
}

func TestXlsxWriteDateOutOfRangeFails(t *testing.T) {
	for name, v := range map[string]float64{"before 1900": -21915, "after 9999": 2936550, "far negative": -1e9} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "keep.xlsx")
			if err := os.WriteFile(path, []byte("keep me"), 0o644); err != nil {
				t.Fatal(err)
			}
			d := xwDS([]*Var{xwNumVar("D", "DATE9.")}, []Value{NumV(1)}, []Value{NumV(v)})
			err := bpWriteXLSX(path, d, &Opts{})
			if err == nil || !strings.Contains(err.Error(), "variable D, observation 2") {
				t.Fatalf("error = %v, want one naming variable D observation 2", err)
			}
			if b, _ := os.ReadFile(path); string(b) != "keep me" {
				t.Errorf("existing file was damaged: %q", b)
			}
			xwNoLeftovers(t, dir, "keep.xlsx")
		})
	}
}

func TestXlsxWriteFailureKeepsExistingAndLeavesNothing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "keep.xlsx")
	if err := os.WriteFile(path, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("x", 32768)
	cases := map[string]*Dataset{
		"oversize cell":     xwDS([]*Var{xwChrVar("C")}, []Value{StrV("ok")}, []Value{StrV(long)}),
		"infinity":          xwDS([]*Var{xwNumVar("X", "")}, []Value{NumV(1)}, []Value{NumV(math.Inf(1))}),
		"no variables":      xwDS(nil),
		"too many columns":  xwDS(make([]*Var, 16385)),
		"too many rows":     xwDS([]*Var{xwNumVar("X", "")}, make([][]Value, 1048576)...),
		"oversize variable": xwDS([]*Var{xwChrVar(long)}),
	}
	for i := range cases["too many columns"].Vars {
		cases["too many columns"].Vars[i] = xwNumVar("V"+strconv.Itoa(i), "")
	}
	for name, d := range cases {
		if err := bpWriteXLSX(path, d, &Opts{}); err == nil {
			t.Errorf("%s: expected an error", name)
		}
		if b, _ := os.ReadFile(path); string(b) != "keep me" {
			t.Errorf("%s: existing file was damaged: %q", name, b)
		}
		xwNoLeftovers(t, dir, "keep.xlsx")
	}
	// Exactly at the limits is fine.
	ok := xwDS([]*Var{xwChrVar("C")}, []Value{StrV(strings.Repeat("y", 32767))})
	if err := bpWriteXLSX(filepath.Join(dir, "ok.xlsx"), ok, &Opts{}); err != nil {
		t.Errorf("32767-character cell rejected: %v", err)
	}
	// Error messages name the Excel limit.
	err := bpWriteXLSX(path, cases["too many rows"], &Opts{})
	if err == nil || !strings.Contains(err.Error(), "1048576") {
		t.Errorf("row-limit error = %v", err)
	}
	err = bpWriteXLSX(path, cases["too many columns"], &Opts{})
	if err == nil || !strings.Contains(err.Error(), "16384") {
		t.Errorf("column-limit error = %v", err)
	}
}

func TestXlsxWriteBadSheetNames(t *testing.T) {
	bad := map[string]string{
		"empty":         "",
		"blank":         "   ",
		"slash":         "a/b",
		"backslash":     `a\b`,
		"colon":         "a:b",
		"star":          "a*b",
		"question":      "a?b",
		"open bracket":  "[x",
		"close bracket": "x]",
		"too long":      strings.Repeat("x", 32),
		"long unicode":  strings.Repeat("😀", 16), // 32 UTF-16 units
		"lead quote":    "'q",
		"trail quote":   "q'",
		"history":       "History",
		"history case":  "hIsToRy",
		"newline":       "a\nb",
		"nul":           "a\x00b",
		"bad utf8":      "a\xffb",
	}
	d := xwDS([]*Var{xwNumVar("X", "")}, []Value{NumV(1)})
	for name, sheet := range bad {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			err := bpWriteXLSX(filepath.Join(dir, "o.xlsx"), d, xwSheetOpt(sheet))
			if err == nil || !strings.Contains(err.Error(), "SHEET=") {
				t.Fatalf("error = %v, want a SHEET= error", err)
			}
			xwNoLeftovers(t, dir)
		})
	}
	if err := bpWriteXLSX(filepath.Join(t.TempDir(), "o.xlsx"), d, xwOpts("sheet")); err == nil || !strings.Contains(err.Error(), "SHEET=") {
		t.Errorf("SHEET without a value: error = %v", err)
	}
}

func TestXlsxWriteSheetNames(t *testing.T) {
	d := xwDS([]*Var{xwNumVar("X", "")}, []Value{NumV(7)})
	for _, name := range []string{"My Data", `A&B <1> "q"`, "世界 😀", strings.Repeat("x", 31), "O'Brien", strings.Repeat("😀", 15), "Sheet1"} {
		x := xwWrite(t, d, xwSheetOpt(name))
		var wb struct {
			Sheets []struct {
				Name string `xml:"name,attr"`
				ID   string `xml:"sheetId,attr"`
			} `xml:"sheets>sheet"`
		}
		if err := xml.Unmarshal([]byte(x.parts["xl/workbook.xml"]), &wb); err != nil {
			t.Fatal(err)
		}
		if len(wb.Sheets) != 1 || wb.Sheets[0].Name != name || wb.Sheets[0].ID != "1" {
			t.Errorf("sheet %q: workbook lists %+v", name, wb.Sheets)
		}
		x.wantExactNum("A2", 7)
	}
	// SHEET= given in the options text, with the default when absent.
	x := xwWrite(t, d, xwOpts(`dbms=xlsx sheet="Results"`))
	if !strings.Contains(x.parts["xl/workbook.xml"], `<sheet name="Results"`) {
		t.Errorf("SHEET=Results not applied:\n%s", x.parts["xl/workbook.xml"])
	}
}

func TestXlsxWritePutNames(t *testing.T) {
	d := xwDS([]*Var{xwNumVar("A", ""), xwChrVar("B")},
		[]Value{Missing, StrV("")},
		[]Value{NumV(2), StrV("two")},
	)
	x := xwWrite(t, d, xwOpts("putnames=no"))
	if x.sheet.DimR.Ref != "A1:B2" {
		t.Errorf("dimension = %q, want A1:B2", x.sheet.DimR.Ref)
	}
	if len(x.sheet.Rows) != 2 || x.sheet.Rows[0].R != 1 || x.sheet.Rows[1].R != 2 {
		t.Fatalf("rows = %+v", x.sheet.Rows)
	}
	x.wantEmpty("A1")
	x.wantEmpty("B1")
	x.wantNum("A2", 2)
	x.wantStr("B2", "two")
	if strings.Contains(x.parts["xl/worksheets/sheet1.xml"], ">A<") {
		t.Errorf("header names written despite PUTNAMES=NO")
	}

	// Header-only and fully empty sheets are still valid workbooks.
	h := xwWrite(t, xwDS(d.Vars), &Opts{})
	if h.sheet.DimR.Ref != "A1:B1" || len(h.sheet.Rows) != 1 {
		t.Errorf("header-only sheet: dim %q rows %d", h.sheet.DimR.Ref, len(h.sheet.Rows))
	}
	h.wantStr("A1", "A")
	e := xwWrite(t, xwDS(d.Vars), xwOpts("putnames=no"))
	if len(e.sheet.Rows) != 0 || e.sheet.DimR.Ref != "A1:A1" {
		t.Errorf("empty sheet: dim %q rows %d", e.sheet.DimR.Ref, len(e.sheet.Rows))
	}

	for _, src := range []string{"putnames=maybe", "putnames", `range="a1:b2"`} {
		dir := t.TempDir()
		if err := bpWriteXLSX(filepath.Join(dir, "o.xlsx"), d, xwOpts(src)); err == nil {
			t.Errorf("%s: expected an error", src)
		}
		xwNoLeftovers(t, dir)
	}
}

func TestXlsxWriteColumnLettersAndShortRows(t *testing.T) {
	vars := make([]*Var, 28)
	for i := range vars {
		vars[i] = xwNumVar(fmt.Sprintf("V%d", i+1), "")
	}
	// A short row (fewer values than variables) is treated as missing cells.
	d := xwDS(vars, []Value{NumV(1), NumV(2)})
	x := xwWrite(t, d, &Opts{})
	if x.sheet.DimR.Ref != "A1:AB2" {
		t.Errorf("dimension = %q, want A1:AB2", x.sheet.DimR.Ref)
	}
	x.wantStr("Z1", "V26")
	x.wantStr("AA1", "V27")
	x.wantStr("AB1", "V28")
	x.wantNum("A2", 1)
	x.wantNum("B2", 2)
	x.wantEmpty("AB2")
}

package sas

import (
	"archive/zip"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The fixtures below are authored by hand as Excel-style packages (shared and
// rich strings, root-relative targets, custom date formats), independent of
// the writer in xlsx_write.go.

const (
	xrdTestNS  = `xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"`
	xrdTestRel = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/"
	xrdTestHdr = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`

	xrdTestStyles = xrdTestHdr + `<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">` +
		`<numFmts count="3"><numFmt numFmtId="164" formatCode="yyyy\-mm\-dd\ hh:mm"/><numFmt numFmtId="165" formatCode="[$-409]d\-mmm\-yy;@"/><numFmt numFmtId="166" formatCode="0.00"/></numFmts>` +
		`<cellStyleXfs count="1"><xf numFmtId="0"/></cellStyleXfs>` +
		// 0 General, 1 date(14), 2 custom datetime, 3 time(20), 4 0.00, 5 custom date, 6 [h]:mm:ss(46)
		`<cellXfs count="7"><xf numFmtId="0"/><xf numFmtId="14"/><xf numFmtId="164"/><xf numFmtId="20"/><xf numFmtId="166"/><xf numFmtId="165"/><xf numFmtId="46"/></cellXfs>` +
		`</styleSheet>`

	xrdTestStrings = xrdTestHdr + `<sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" count="9" uniqueCount="7">` +
		`<si><t>id</t></si><si><t>name</t></si><si><t>001</t></si>` +
		`<si><r><rPr><b/></rPr><t>Al</t></r><r><t xml:space="preserve">ice</t></r><rPh sb="0" eb="1"><t>ignored</t></rPh></si>` +
		`<si><t>when</t></si><si><t>ok</t></si><si><t>score</t></si></sst>`

	// Data Sheet: sparse cells, rows/cells without addresses, blank styled cell.
	xrdTestData = `<row r="1"><c r="A1" t="s"><v>0</v></c><c r="B1" t="s"><v>1</v></c><c r="C1" t="s"><v>4</v></c><c r="D1" t="s"><v>5</v></c><c r="E1" t="s"><v>6</v></c></row>` +
		`<row r="2"><c r="A2" t="s"><v>2</v></c><c r="B2" t="s"><v>3</v></c><c r="C2" s="1"><v>43831</v></c><c r="D2" t="b"><v>1</v></c><c r="E2" s="4"><f>1+2.5</f><v>3.5</v></c></row>` +
		`<row r="3"><c r="A3" t="inlineStr"><is><r><t>0</t></r><r><t>02</t></r></is></c><c r="C3" s="1"><v>43832.75</v></c><c r="D3" t="b"><v>0</v></c><c r="E3"><v>1E-2</v></c></row>` +
		`<row><c t="s"><v>2</v></c><c t="inlineStr"><is><t>Bob</t></is></c><c s="1"><v>43833</v></c></row>` +
		`<row r="6"><c r="A6" s="1"/><c r="E6"><v>7</v></c></row>`

	xrdTestSummary = `<row r="1"><c r="A1" t="inlineStr"><is><t>k</t></is></c></row><row r="2"><c r="A2"><v>5</v></c></row>`

	xrdTestNames = `<definedName name="Scores">'Data Sheet'!$B$2:$C$4</definedName>` +
		`<definedName name="Local1" localSheetId="0">Summary!$A$1:$A$2</definedName>` +
		`<definedName name="Multi">Summary!$A$1,Summary!$A$2</definedName>`
)

type xrdFix struct {
	names, xmls     []string
	styles, strs    string
	defined, target string
	d1904           bool
}

// write stores the workbook in a temp dir and returns its path. Sheet XML
// starting with an XML declaration or a <worksheet> element is a whole
// worksheet part (kept verbatim, so malformed documents stay deliberate);
// anything else, including the empty string, is sheetData rows.
func (f xrdFix) write(t *testing.T) string {
	t.Helper()
	parts := map[string]string{
		"_rels/.rels": xrdTestHdr + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="` + xrdTestRel + `officeDocument" Target="/xl/workbook.xml"/></Relationships>`,
	}
	var sheets, rels strings.Builder
	for i, name := range f.names {
		id, target := fmt.Sprintf("rId%d", i+1), fmt.Sprintf("worksheets/sheet%d.xml", i+1)
		parts["xl/"+target] = f.xmls[i]
		if !strings.HasPrefix(f.xmls[i], "<?xml") && !strings.HasPrefix(f.xmls[i], "<worksheet") {
			parts["xl/"+target] = xrdTestHdr + `<worksheet ` + xrdTestNS + `><sheetData>` + f.xmls[i] + `</sheetData></worksheet>`
		}
		if i%2 == 1 {
			target = "/xl/" + target // root-relative
		}
		if i == 0 && f.target != "" {
			target = f.target
		}
		fmt.Fprintf(&sheets, `<sheet name="%s" sheetId="%d" r:id="%s"/>`, name, i+1, id)
		fmt.Fprintf(&rels, `<Relationship Id="%s" Type="%sworksheet" Target="%s"/>`, id, xrdTestRel, target)
	}
	if f.styles != "" {
		parts["xl/styles.xml"] = f.styles
		rels.WriteString(`<Relationship Id="rId100" Type="` + xrdTestRel + `styles" Target="styles.xml"/>`)
	}
	if f.strs != "" {
		parts["xl/sharedStrings.xml"] = f.strs
		rels.WriteString(`<Relationship Id="rId101" Type="` + xrdTestRel + `sharedStrings" Target="sharedStrings.xml"/>`)
	}
	pr := ""
	if f.d1904 {
		pr = `<workbookPr date1904="1"/>`
	}
	dn := ""
	if f.defined != "" {
		dn = "<definedNames>" + f.defined + "</definedNames>"
	}
	parts["xl/workbook.xml"] = xrdTestHdr + `<workbook ` + xrdTestNS + `>` + pr + `<sheets>` + sheets.String() + `</sheets>` + dn + `</workbook>`
	parts["xl/_rels/workbook.xml.rels"] = xrdTestHdr + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` + rels.String() + `</Relationships>`
	return xrdTestZip(t, parts)
}

func xrdTestZip(t *testing.T, parts map[string]string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "w.xlsx")
	fh, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(fh)
	for name, body := range parts {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	fh.Close()
	return p
}

func xrdTestOpts(kv ...string) *Opts {
	o := &Opts{}
	for i := 0; i+1 < len(kv); i += 2 {
		o.List = append(o.List, Opt{Key: kv[i], Eq: true, Val: []Token{{Kind: TString, Text: kv[i+1]}}})
	}
	return o
}

func xrdTestDump(d *Dataset) string {
	rows := make([]string, len(d.Rows))
	for i, r := range d.Rows {
		f := make([]string, len(r))
		for j, v := range r {
			switch {
			case v.Char:
				f[j] = v.Str
			case math.IsNaN(v.Num):
				f[j] = "."
			default:
				f[j] = strconv.FormatFloat(v.Num, 'f', -1, 64)
			}
		}
		rows[i] = strings.Join(f, "|")
	}
	return strings.Join(rows, "\n")
}

func xrdTestVars(d *Dataset) string {
	n := make([]string, len(d.Vars))
	for i, v := range d.Vars {
		n[i] = v.Name
	}
	return strings.Join(n, ",")
}

func xrdTestMain() xrdFix {
	return xrdFix{names: []string{"Summary", "Data Sheet"}, xmls: []string{xrdTestSummary, xrdTestData}, styles: xrdTestStyles, strs: xrdTestStrings, defined: xrdTestNames}
}

func TestXLSXReaderExternalWorkbook(t *testing.T) {
	path := xrdTestMain().write(t)

	// Default sheet is the first one.
	d, err := bpReadXLSX(path, &Opts{})
	if err != nil {
		t.Fatal(err)
	}
	if xrdTestVars(d) != "k" || xrdTestDump(d) != "5" || d.Vars[0].Char {
		t.Errorf("first sheet = %s / %q", xrdTestVars(d), xrdTestDump(d))
	}

	// Case-insensitive SHEET=; shared, rich, inline strings, booleans, cached
	// formulas, sparse and address-less cells, identifiers keep leading zeros.
	d, err = bpReadXLSX(path, xrdTestOpts("SHEET", "data SHEET"))
	if err != nil {
		t.Fatal(err)
	}
	if got := xrdTestVars(d); got != "id,name,when,ok,score" {
		t.Errorf("names = %s", got)
	}
	want := "001|Alice|21915|1|3.5\n002||21916|0|0.01\n001|Bob|21917|.|.\n||.|.|7"
	if got := xrdTestDump(d); got != want {
		t.Errorf("rows:\n%s\nwant:\n%s", got, want)
	}
	if id := d.Vars[0]; !id.Char || id.Length != 3 || id.Format != "$3." {
		t.Errorf("id var = %+v", id)
	}
	if w := d.Vars[2]; w.Char || w.Format != "DATE9." {
		t.Errorf("date var = %+v", w)
	}
	if ok := d.Vars[3]; ok.Char {
		t.Errorf("boolean column must be numeric: %+v", ok)
	}
}

func TestXLSXReaderRanges(t *testing.T) {
	path := xrdTestMain().write(t)
	tests := []struct {
		opts       []string
		vars, rows string
	}{
		{[]string{"SHEET", "Data Sheet", "RANGE", "B1:C3"}, "name,when", "Alice|21915\n|21916"},
		{[]string{"RANGE", "Data Sheet$B1:C3"}, "name,when", "Alice|21915\n|21916"},
		{[]string{"RANGE", "'Data Sheet'!$A$1:$B$2"}, "id,name", "001|Alice"},
		{[]string{"RANGE", "data sheet!A1:A2"}, "id", "001"},
		{[]string{"RANGE", "scores"}, "Alice,_2020_01_01", "|21916\nBob|21917"},
		{[]string{"RANGE", "Local1"}, "k", "5"},
		{[]string{"RANGE", "Data Sheet$A3:0"}, "_002,VAR2,_2020_01_02,FALSE,_0_01", "001|Bob|21917||.\n||.||7"},
		{[]string{"RANGE", "Data Sheet$A2:A2"}, "_001", ""},
		{[]string{"SHEET", "data sheet", "RANGE", "$"}, "id,name,when,ok,score", "001|Alice|21915|1|3.5\n002||21916|0|0.01\n001|Bob|21917|.|.\n||.|.|7"},
		{[]string{"RANGE", "Data Sheet$B:C"}, "name,when", "Alice|21915\n|21916\nBob|21917"},
		{[]string{"RANGE", "Data Sheet$5:6"}, "VAR1,VAR2,VAR3,VAR4,VAR5", ""},
		{[]string{"RANGE", "Data Sheet$C3:B1"}, "name,when", "Alice|21915\n|21916"}, // reversed corners are normalized
		{[]string{"SHEET", "Data Sheet", "RANGE", "A1:XFD1048576"}, "id,name,when,ok,score", "001|Alice|21915|1|3.5\n002||21916|0|0.01\n001|Bob|21917|.|.\n||.|.|7"},
		{[]string{"RANGE", "Data Sheet", "GETNAMES", "NO"}, "A,B,C,D,E", ""},
		{[]string{"RANGE", "Data Sheet$B2:C3", "GETNAMES", "NO"}, "B,C", "Alice|21915\n|21916"},
	}
	for _, tc := range tests {
		d, err := bpReadXLSX(path, xrdTestOpts(tc.opts...))
		if err != nil {
			t.Errorf("%v: %v", tc.opts, err)
			continue
		}
		if got := xrdTestVars(d); got != tc.vars {
			t.Errorf("%v: vars = %s, want %s", tc.opts, got, tc.vars)
		}
		// Rows are only compared when the case pins them.
		if tc.rows != "" || len(d.Rows) == 0 {
			if got := xrdTestDump(d); got != tc.rows {
				t.Errorf("%v: rows:\n%s\nwant:\n%s", tc.opts, got, tc.rows)
			}
		}
	}

	d, err := bpReadXLSX(path, xrdTestOpts("RANGE", "Data Sheet", "GETNAMES", "NO"))
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Rows) != 5 || !strings.HasPrefix(xrdTestDump(d), "id|name|when|ok|score") {
		t.Errorf("GETNAMES=NO keeps the first row as data: %q", xrdTestDump(d))
	}
}

func TestXLSXReaderSelectionErrors(t *testing.T) {
	path := xrdTestMain().write(t)
	tests := []struct {
		opts []string
		want string
	}{
		{[]string{"SHEET", "Nope"}, "Sheet Nope was not found"},
		{[]string{"SHEET", "Nope"}, "Summary, Data Sheet"},
		{[]string{"RANGE", "Nope$A1:B2"}, "Sheet Nope was not found"},
		{[]string{"RANGE", "??"}, "Invalid RANGE"},
		{[]string{"RANGE", "A1:B2:C3"}, "Invalid RANGE"},
		{[]string{"RANGE", "ZZZZ1:B2"}, "Invalid RANGE"},
		{[]string{"RANGE", "A1:B1048577"}, "Invalid RANGE"},
		{[]string{"SHEET", "Summary", "RANGE", "Data Sheet$A1"}, "conflicts"},
		{[]string{"RANGE", "Multi"}, "unsupported"},
	}
	for _, tc := range tests {
		_, err := bpReadXLSX(path, xrdTestOpts(tc.opts...))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v: error = %v, want %q", tc.opts, err, tc.want)
		}
	}
	// A window beyond the data is clipped to a header-only selection.
	d, err := bpReadXLSX(path, xrdTestOpts("RANGE", "Summary$B5:C9"))
	if err != nil || xrdTestVars(d) != "VAR1" || len(d.Rows) != 0 {
		t.Errorf("empty range: %v %v", err, d)
	}
}

func TestXLSXReaderDates(t *testing.T) {
	// 1900 system: serials before 61 are shifted for Excel's phantom 29 Feb 1900.
	rows := `<row r="1"><c r="A1" t="inlineStr"><is><t>d</t></is></c></row>`
	for i, v := range []string{"1", "59", "60", "61", "43831", "-5", "3000000"} {
		rows += fmt.Sprintf(`<row r="%d"><c r="A%d" s="1"><v>%s</v></c></row>`, i+2, i+2, v)
	}
	f := xrdFix{names: []string{"S"}, xmls: []string{rows}, styles: xrdTestStyles}
	d, err := bpReadXLSX(f.write(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	// Serials outside Excel's date range (-5, 3000000) are blank cells and drop their rows.
	if got, want := xrdTestDump(d), "-21914\n-21856\n-21855\n-21855\n21915"; got != want {
		t.Errorf("1900 dates:\n%s\nwant:\n%s", got, want)
	}

	// 1904 system.
	rows = `<row r="1"><c r="A1" t="inlineStr"><is><t>d</t></is></c></row><row r="2"><c r="A2" s="1"><v>0</v></c></row><row r="3"><c r="A3" s="1"><v>42369</v></c></row>`
	f = xrdFix{names: []string{"S"}, xmls: []string{rows}, styles: xrdTestStyles, d1904: true}
	if d, err = bpReadXLSX(f.write(t), nil); err != nil {
		t.Fatal(err)
	}
	if got, want := xrdTestDump(d), "-20454\n21915"; got != want {
		t.Errorf("1904 dates: %s want %s", got, want)
	}

	// ISO t="d" cells, time-of-day and elapsed-time formats, custom datetime.
	rows = `<row r="1"><c r="A1" t="inlineStr"><is><t>iso</t></is></c><c r="B1" t="inlineStr"><is><t>tm</t></is></c><c r="C1" t="inlineStr"><is><t>el</t></is></c><c r="D1" t="inlineStr"><is><t>dt</t></is></c><c r="E1" t="inlineStr"><is><t>txt</t></is></c></row>` +
		`<row r="2"><c r="A2" t="d"><v>2020-01-01</v></c><c r="B2" s="3"><v>0.5</v></c><c r="C2" s="6"><v>1.5</v></c><c r="D2" s="2"><v>43831.5</v></c><c r="E2" s="1"><v>43831</v></c></row>` +
		`<row r="3"><c r="A3" t="d"><v>2020-01-02T12:30:00Z</v></c><c r="B3" s="3"><v>0.75</v></c><c r="D3" s="5"><v>43832</v></c><c r="E3"><v>12</v></c></row>` +
		`<row r="4"><c r="E4" t="b"><v>1</v></c></row><row r="5"><c r="E5" t="inlineStr"><is><t>s</t></is></c></row>`
	f = xrdFix{names: []string{"S"}, xmls: []string{rows}, styles: xrdTestStyles}
	if d, err = bpReadXLSX(f.write(t), nil); err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("%d|43200|129600|%d|2020-01-01\n%d|64800|.|%d|12\n.|.|.|.|TRUE\n.|.|.|.|s", 21915*86400, 21915*86400+43200, 21916*86400+45000, 21916*86400)
	if got := xrdTestDump(d); got != want {
		t.Errorf("date kinds:\n%s\nwant:\n%s", got, want)
	}
	for i, fm := range []string{"DATETIME20.", "TIME8.", "TIME8.", "DATETIME20.", "$10."} {
		if d.Vars[i].Format != fm {
			t.Errorf("var %d format = %s, want %s", i, d.Vars[i].Format, fm)
		}
	}
}

func TestXLSXReaderHeaders(t *testing.T) {
	rows := `<row r="1"><c r="A1" t="inlineStr"><is><t>a b</t></is></c><c r="B1" t="inlineStr"><is><t>a b</t></is></c><c r="D1"><v>2020</v></c><c r="E1" t="inlineStr"><is><t>x_x000D_y</t></is></c></row>` +
		`<row r="2"><c r="A2"><v>1</v></c><c r="B2"><v>2</v></c><c r="C2"><v>3</v></c></row>`
	d, err := bpReadXLSX(xrdFix{names: []string{"S"}, xmls: []string{rows}}.write(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := xrdTestVars(d); got != "a_b,a_b2,VAR3,_2020,x_y" {
		t.Errorf("names = %s", got)
	}
	// An all-blank column is a length-1 character column.
	if v := d.Vars[3]; !v.Char || v.Length != 1 {
		t.Errorf("blank column = %+v", v)
	}
}

// Explicit empty <row> elements are observations; rows that are simply absent
// from the sparse XML are not.
func TestXLSXReaderEmptyRows(t *testing.T) {
	rows := `<row r="1"><c r="A1" t="inlineStr"><is><t>v</t></is></c></row>` +
		`<row r="2"><c r="A2"><v>1</v></c></row>` +
		`<row r="4"><c r="A4"><v>3</v></c></row>` +
		`<row r="5"/>` +
		`<row r="6"><c r="A6"><v>5</v></c></row>` +
		`<row r="7"></row>`
	d, err := bpReadXLSX(xrdFix{names: []string{"S"}, xmls: []string{rows}}.write(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := xrdTestDump(d), "1\n3\n.\n5\n."; got != want {
		t.Errorf("rows:\n%s\nwant:\n%s", got, want)
	}
}

func TestXLSXReaderFormatKinds(t *testing.T) {
	tests := map[string]uint8{
		"yyyy-mm-dd": xrdDKDate, "d-mmm-yy": xrdDKDate, "mmm": xrdDKDate, "dddd": xrdDKDate,
		"hh:mm:ss": xrdDKTime, "mm:ss": xrdDKTime, "[h]:mm": xrdDKTime, "h:mm AM/PM": xrdDKTime,
		"[$-409]dd/mm/yyyy hh:mm": xrdDKDateTime, "m/d/yy h:mm": xrdDKDateTime,
		"General": xrdDKNone, "Standard": xrdDKNone, "0.00E+00": xrdDKNone, `#,##0.00 "d"`: xrdDKNone,
		`"Total "0`: xrdDKNone, "[Red]0.0": xrdDKNone, `0\d`: xrdDKNone, "#,##0_);(#,##0)": xrdDKNone, "0.0%": xrdDKNone,
	}
	for code, want := range tests {
		if got := xrdFmtKind(code); got != want {
			t.Errorf("xrdFmtKind(%q) = %d, want %d", code, got, want)
		}
	}
}

func TestXLSXReaderMalformed(t *testing.T) {
	good := func(cells string) xrdFix {
		return xrdFix{names: []string{"S"}, xmls: []string{`<row r="1">` + cells + `</row>`}, strs: xrdTestStrings, styles: xrdTestStyles}
	}
	tests := []struct {
		name string
		fix  xrdFix
		want string
	}{
		{"shared string index", good(`<c r="A1" t="s"><v>99</v></c>`), "invalid shared string index"},
		{"negative index", good(`<c r="A1" t="s"><v>-1</v></c>`), "invalid shared string index"},
		{"number", good(`<c r="A1"><v>abc</v></c>`), "malformed number"},
		{"infinite number", good(`<c r="A1"><v>Inf</v></c>`), "malformed number"},
		{"boolean", good(`<c r="A1" t="b"><v>maybe</v></c>`), "malformed boolean"},
		{"date", good(`<c r="A1" t="d"><v>yesterday</v></c>`), "malformed ISO date"},
		{"cell type", good(`<c r="A1" t="q"><v>1</v></c>`), "unsupported cell type"},
		{"cell address", good(`<c r="ZZZZ1"><v>1</v></c>`), "invalid cell reference"},
		{"row zero", good(`<c r="A0"><v>1</v></c>`), "invalid cell reference"},
		{"row beyond sheet", good(`<c r="A1048577"><v>1</v></c>`), "invalid cell reference"},
		{"style index", good(`<c r="A1" s="40"><v>1</v></c>`), "invalid style index"},
		{"row number", xrdFix{names: []string{"S"}, xmls: []string{`<row r="x"><c><v>1</v></c></row>`}}, "invalid row number"},
		{"truncated xml", xrdFix{names: []string{"S"}, xmls: []string{`<worksheet ` + xrdTestNS + `><sheetData><row r="1"><c r="A1"><v>1`}}, "Invalid xl/worksheets/sheet1.xml"},
		{"sheet escapes package", xrdFix{names: []string{"S"}, xmls: []string{xrdTestSummary}, target: "../../outside.xml"}, "invalid or external part"},
		{"missing sheet part", xrdFix{names: []string{"S"}, xmls: []string{xrdTestSummary}, target: "worksheets/none.xml"}, "is missing"},
		{"empty sheet", xrdFix{names: []string{"S"}, xmls: []string{``}}, "contains no data"},
	}
	for _, tc := range tests {
		_, err := bpReadXLSX(tc.fix.write(t), nil)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error = %v, want %q", tc.name, err, tc.want)
		}
	}

	// Not a ZIP archive, not a workbook, missing file.
	dir := t.TempDir()
	csv := filepath.Join(dir, "a.xlsx")
	os.WriteFile(csv, []byte("a,b\n1,2\n"), 0o644)
	if _, err := bpReadXLSX(csv, nil); err == nil || !strings.Contains(err.Error(), "not a valid XLSX workbook") {
		t.Errorf("csv: %v", err)
	}
	if _, err := bpReadXLSX(dir, nil); err == nil {
		t.Error("directory should fail")
	}
	if _, err := bpReadXLSX(filepath.Join(dir, "none.xlsx"), nil); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("missing: %v", err)
	}
	if _, err := bpReadXLSX(xrdTestZip(t, map[string]string{"readme.txt": "x"}), nil); err == nil || !strings.Contains(err.Error(), "no workbook part") {
		t.Errorf("zip without workbook: %v", err)
	}
	if _, err := bpReadXLSX(xrdTestZip(t, map[string]string{"xl/workbook.xml": xrdTestHdr + `<workbook ` + xrdTestNS + `><sheets/></workbook>`}), nil); err == nil || !strings.Contains(err.Error(), "no worksheets") {
		t.Errorf("no sheets: %v", err)
	}
	if _, err := bpReadXLSX(xrdTestZip(t, map[string]string{"xl/workbook.xml": `<workbook><sheets><sheet name="A"`}), nil); err == nil || !strings.Contains(err.Error(), "Invalid xl/workbook.xml") {
		t.Errorf("broken workbook xml: %v", err)
	}
}

func TestXLSXReaderBounds(t *testing.T) {
	// Cells at both extremes of the sheet must not allocate the full grid.
	sparse := xrdFix{names: []string{"S"}, xmls: []string{
		`<row r="1"><c r="A1" t="inlineStr"><is><t>h</t></is></c></row><row r="1048576"><c r="XFD1048576"><v>1</v></c></row>`}}
	path := sparse.write(t)
	d, err := bpReadXLSX(path, xrdTestOpts("GETNAMES", "NO"))
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Vars) != xrdMaxCol || d.Vars[xrdMaxCol-1].Name != "XFD" || len(d.Rows) != 2 {
		t.Errorf("sparse extremes: %d vars, %d rows", len(d.Vars), len(d.Rows))
	}
	// An explicit window avoids the wide extent.
	if d, err = bpReadXLSX(path, xrdTestOpts("RANGE", "A1:B1048576")); err != nil || len(d.Vars) != 2 || len(d.Rows) != 0 {
		t.Errorf("window: %v %v", err, d)
	}

	// The product of data rows and columns is capped before allocating.
	lim := xrdDefaultLimits()
	lim.cells = 50000
	var rows strings.Builder
	rows.WriteString(`<row r="1"><c r="A1" t="inlineStr"><is><t>h</t></is></c></row>`)
	for r := 2; r <= 6; r++ {
		fmt.Fprintf(&rows, `<row r="%d"><c r="XFD%d"><v>1</v></c></row>`, r, r)
	}
	_, err = xrdReadFile(xrdFix{names: []string{"S"}, xmls: []string{rows.String()}}.write(t), nil, lim)
	if err == nil || !strings.Contains(err.Error(), "too large") {
		t.Errorf("wide range: %v", err)
	}
	// Stored cells are capped while streaming.
	lim.cells = 3
	_, err = xrdReadFile(xrdTestMain().write(t), xrdTestOpts("SHEET", "Data Sheet"), lim)
	if err == nil || !strings.Contains(err.Error(), "more than 3 cells") {
		t.Errorf("cell cap: %v", err)
	}
	// Cells outside the selected window do not count toward the cap.
	lim.cells = 1
	d, err = xrdReadFile(path, xrdTestOpts("RANGE", "A1:A1048576"), lim)
	if err != nil || len(d.Vars) != 1 || len(d.Rows) != 0 {
		t.Errorf("window under cell cap: %v %v", err, d)
	}
}

func TestXLSXReaderCharLimit(t *testing.T) {
	path := xrdFix{names: []string{"S"}, xmls: []string{
		`<row r="1"><c r="A1" t="inlineStr"><is><t>h</t></is></c></row>` +
			`<row r="2"><c r="A2" t="inlineStr"><is><t>éééé</t></is></c></row>`}}.write(t)
	lim := xrdDefaultLimits()
	lim.charLen = 5 // falls inside the third character; cut back to a boundary
	d, err := xrdReadFile(path, nil, lim)
	if err != nil {
		t.Fatal(err)
	}
	if got := d.Rows[0][0].Str; got != "éé" || d.Vars[0].Length != 4 {
		t.Errorf("truncated to %q (length %d)", got, d.Vars[0].Length)
	}
}

func TestXLSXReaderDecompressionLimit(t *testing.T) {
	// A highly compressible sheet that expands far beyond the limit.
	big := xrdTestHdr + `<worksheet ` + xrdTestNS + `><sheetData><row r="1"><c r="A1"><v>1</v></c></row></sheetData><x>` + strings.Repeat("a", 1<<20) + `</x></worksheet>`
	path := xrdFix{names: []string{"S"}, xmls: []string{big}}.write(t)
	if st, _ := os.Stat(path); st.Size() > 100<<10 {
		t.Fatalf("fixture not compressed: %d bytes", st.Size())
	}
	// The limit is inclusive: a part of exactly that size is read, one byte
	// less is rejected.
	exact := xrdTestHdr + `<worksheet ` + xrdTestNS + `><sheetData><row r="1"><c r="A1"><v>1</v></c></row></sheetData></worksheet>`
	epath := xrdFix{names: []string{"S"}, xmls: []string{exact}}.write(t)
	elim := xrdDefaultLimits()
	elim.sheet = int64(len(exact))
	if _, err := xrdReadFile(epath, nil, elim); err != nil {
		t.Errorf("part at limit: %v", err)
	}
	elim.sheet--
	if _, err := xrdReadFile(epath, nil, elim); err == nil || !strings.Contains(err.Error(), "size limit") {
		t.Errorf("part over limit: %v", err)
	}

	lim := xrdDefaultLimits()
	lim.sheet = 64 << 10
	_, err := xrdReadFile(path, nil, lim)
	if err == nil || !strings.Contains(err.Error(), "size limit") {
		t.Errorf("bomb: %v", err)
	}
	// The budget over all parts is enforced independently of the part limit.
	lim = xrdDefaultLimits()
	lim.total = 64 << 10
	if _, err = xrdReadFile(path, nil, lim); err == nil || !strings.Contains(err.Error(), "size limit") {
		t.Errorf("total budget: %v", err)
	}
	// Small parts are limited too.
	lim = xrdDefaultLimits()
	lim.small = 16
	if _, err = xrdReadFile(path, nil, lim); err == nil || !strings.Contains(err.Error(), "size limit") {
		t.Errorf("small part: %v", err)
	}
	if _, err = bpReadXLSX(path, nil); err != nil {
		t.Errorf("within limit: %v", err)
	}
}

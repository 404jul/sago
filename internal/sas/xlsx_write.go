package sas

import (
	"archive/zip"
	"bufio"
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Excel worksheet limits.
const (
	xwMaxRows      = 1048576
	xwMaxCols      = 16384
	xwMaxCellChars = 32767
	xwMaxSheetName = 31
	xwMaxSerial    = 2958466 // first serial after 9999-12-31
)

// How a numeric column is stored in the worksheet.
const (
	xwPlain = iota
	xwDate
	xwDatetime
	xwTime
)

const (
	xwNSMain = "http://schemas.openxmlformats.org/spreadsheetml/2006/main"
	xwNSRel  = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	xwNSPkg  = "http://schemas.openxmlformats.org/package/2006/relationships"
	xwHeader = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n"
)

var xwStamp = time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)

// xwBook is one single-sheet workbook ready to be serialized.
type xwBook struct {
	d        *Dataset
	sheet    string
	putnames bool
	cols     []string // A1 column letters per variable
	kinds    []int    // xwPlain/xwDate/... per variable
	styles   []int    // cellXfs index per variable (0 = General)
	codes    []string // number format code of cellXfs[i+1]
}

// xwNumFmt classifies a numeric SAS format and returns its Excel format code.
func xwNumFmt(format string) (int, string) {
	f := ParseFormat(format)
	if f == nil || f.Char {
		return xwPlain, ""
	}
	pick := func(w int, short, long string) string {
		if f.HasW && f.W <= w {
			return short
		}
		return long
	}
	switch f.Name {
	case "DATE":
		return xwDate, pick(7, "ddmmmyy", "ddmmmyyyy")
	case "MMDDYY", "MMDDYYS":
		return xwDate, pick(8, "mm/dd/yy", "mm/dd/yyyy")
	case "DDMMYY":
		return xwDate, pick(8, "dd/mm/yy", "dd/mm/yyyy")
	case "YYMMDD":
		return xwDate, pick(8, "yy-mm-dd", "yyyy-mm-dd")
	case "YYMMDDN":
		return xwDate, "yyyymmdd"
	case "MONYY":
		return xwDate, pick(5, "mmmyy", "mmmyyyy")
	case "YEAR":
		return xwDate, "yyyy"
	case "MONTH":
		return xwDate, "m"
	case "DAY":
		return xwDate, "d"
	case "WORDDATE":
		return xwDate, "mmmm d, yyyy"
	case "WEEKDATE":
		return xwDate, "dddd, mmmm d, yyyy"
	case "JULIAN":
		return xwDate, "yyyy-mm-dd"
	case "DATETIME":
		return xwDatetime, "ddmmmyyyy:hh:mm:ss"
	case "TIME":
		return xwTime, "[h]:mm:ss"
	case "HHMM":
		return xwTime, "[h]:mm"
	}
	return xwPlain, ""
}

// xwSerial converts a SAS date/datetime/time value to an Excel serial number
// (1900 date system). styled=false means the value is kept as a plain number.
func xwSerial(kind int, x float64) (serial float64, styled bool, err error) {
	var t float64
	switch kind {
	case xwDate:
		t = math.Floor(x) + float64(xlsxDateOffset)
	case xwDatetime:
		t = x/86400 + float64(xlsxDateOffset)
	case xwTime:
		if x < 0 {
			return x, false, nil
		}
		return x / 86400, true, nil
	}
	whole := math.Floor(t)
	if whole < 2 || t >= xwMaxSerial {
		return 0, false, fmt.Errorf("the value %.15g is outside the dates Excel can store (1900-01-01 through 9999-12-31).", x)
	}
	if whole < 61 {
		// Excel counts a nonexistent 1900-02-29, so serials 1..59 are one
		// less than the proleptic day count.
		t--
	}
	return t, true, nil
}

// xwNum formats a finite double with its shortest exact representation.
func xwNum(x float64) string {
	if x == 0 {
		return "0"
	}
	if a := math.Abs(x); a >= 1e-5 && a < 1e21 {
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return strconv.FormatFloat(x, 'g', -1, 64)
}

func xwLen16(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// xwSheetName validates a worksheet name against Excel's rules.
func xwSheetName(name string) error {
	switch {
	case !utf8.ValidString(name):
		return fmt.Errorf("SHEET= name is not valid text.")
	case strings.TrimSpace(name) == "":
		return fmt.Errorf("SHEET= name must not be blank.")
	case xwLen16(name) > xwMaxSheetName:
		return fmt.Errorf("SHEET= name '%s' is longer than %d characters.", name, xwMaxSheetName)
	case strings.HasPrefix(name, "'") || strings.HasSuffix(name, "'"):
		return fmt.Errorf("SHEET= name '%s' must not begin or end with an apostrophe.", name)
	case strings.EqualFold(name, "History"):
		return fmt.Errorf("SHEET= name 'History' is reserved by Excel.")
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`[]:*?/\`, r) {
			return fmt.Errorf("SHEET= name '%s' contains the invalid character %q.", name, r)
		}
	}
	return nil
}

func xwEsc(s string) string {
	var b strings.Builder
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

// xwEscapeText applies Excel's _xHHHH_ escaping for characters XML cannot hold
// and for literal text that looks like such an escape.
func xwEscapeText(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == '_' && xwLooksEscaped(s[i:]):
			b.WriteString("_x005F_")
		case r == utf8.RuneError && n == 1:
			b.WriteRune('\uFFFD')
		case r < 0x20 && r != '\t' && r != '\n' && r != '\r', r == 0xFFFE, r == 0xFFFF:
			fmt.Fprintf(&b, "_x%04X_", r)
		default:
			b.WriteString(s[i : i+n])
		}
		i += n
	}
	return b.String()
}

func xwLooksEscaped(s string) bool {
	if len(s) < 7 || s[1] != 'x' || s[6] != '_' {
		return false
	}
	for _, c := range []byte(s[2:6]) {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

// bpWriteXLSX writes d as a single-sheet XLSX workbook. The file is built in a
// temporary file next to path and moved into place only when complete, so a
// failure never damages an existing file.
func bpWriteXLSX(path string, d *Dataset, o *Opts) (err error) {
	if o == nil {
		o = &Opts{}
	}
	if d == nil || len(d.Vars) == 0 {
		return fmt.Errorf("XLSX export requires a data set with at least one variable.")
	}
	b := &xwBook{d: d, sheet: "Sheet1", putnames: true}
	if op, ok := o.Get("SHEET"); ok {
		if !op.Eq {
			return fmt.Errorf("SHEET= requires a worksheet name.")
		}
		b.sheet = op.Str()
	}
	if err := xwSheetName(b.sheet); err != nil {
		return err
	}
	if o.Has("RANGE") {
		return fmt.Errorf("RANGE= is not supported for XLSX export.")
	}
	if op, ok := o.Get("PUTNAMES"); ok {
		switch strings.ToUpper(op.Str()) {
		case "YES":
		case "NO":
			b.putnames = false
		default:
			return fmt.Errorf("PUTNAMES= must be YES or NO.")
		}
	}
	if len(d.Vars) > xwMaxCols {
		return fmt.Errorf("The data set has %d variables; an Excel worksheet holds at most %d columns.", len(d.Vars), xwMaxCols)
	}
	total := len(d.Rows)
	if b.putnames {
		total++
	}
	if total > xwMaxRows {
		return fmt.Errorf("The export needs %d rows; an Excel worksheet holds at most %d.", total, xwMaxRows)
	}
	b.cols = make([]string, len(d.Vars))
	b.kinds = make([]int, len(d.Vars))
	b.styles = make([]int, len(d.Vars))
	idx := map[string]int{}
	for j, v := range d.Vars {
		b.cols[j] = xlsxColumn(j)
		if v.Char {
			continue
		}
		kind, code := xwNumFmt(v.Format)
		if kind == xwPlain {
			continue
		}
		i, ok := idx[code]
		if !ok {
			b.codes = append(b.codes, code)
			i = len(b.codes)
			idx[code] = i
		}
		b.kinds[j], b.styles[j] = kind, i
	}

	mode := os.FileMode(0o644)
	if st, serr := os.Stat(path); serr == nil {
		if st.IsDir() {
			return fmt.Errorf("%s is a directory.", path)
		}
		mode = st.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".sago-*.xlsx.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() {
		if err != nil {
			tmp.Close()
			os.Remove(name)
		}
	}()
	if err = b.write(tmp, total); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = os.Chmod(name, mode); err != nil {
		return err
	}
	return os.Rename(name, path)
}

func xwPart(zw *zip.Writer, name string) (io.Writer, error) {
	return zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: xwStamp})
}

func xwPutPart(zw *zip.Writer, name, body string) error {
	w, err := xwPart(zw, name)
	if err != nil {
		return err
	}
	_, err = io.WriteString(w, xwHeader+body)
	return err
}

func (b *xwBook) write(w io.Writer, total int) error {
	zw := zip.NewWriter(w)
	const ct = "application/vnd.openxmlformats-officedocument.spreadsheetml."
	parts := []struct{ name, body string }{
		{"[Content_Types].xml", `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
			`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
			`<Default Extension="xml" ContentType="application/xml"/>` +
			`<Override PartName="/xl/workbook.xml" ContentType="` + ct + `sheet.main+xml"/>` +
			`<Override PartName="/xl/worksheets/sheet1.xml" ContentType="` + ct + `worksheet+xml"/>` +
			`<Override PartName="/xl/styles.xml" ContentType="` + ct + `styles+xml"/></Types>`},
		{"_rels/.rels", `<Relationships xmlns="` + xwNSPkg + `">` +
			`<Relationship Id="rId1" Type="` + xwNSRel + `/officeDocument" Target="xl/workbook.xml"/></Relationships>`},
		{"xl/workbook.xml", `<workbook xmlns="` + xwNSMain + `" xmlns:r="` + xwNSRel + `">` +
			`<workbookPr date1904="0"/><bookViews><workbookView/></bookViews>` +
			`<sheets><sheet name="` + xwEsc(b.sheet) + `" sheetId="1" r:id="rId1"/></sheets></workbook>`},
		{"xl/_rels/workbook.xml.rels", `<Relationships xmlns="` + xwNSPkg + `">` +
			`<Relationship Id="rId1" Type="` + xwNSRel + `/worksheet" Target="worksheets/sheet1.xml"/>` +
			`<Relationship Id="rId2" Type="` + xwNSRel + `/styles" Target="styles.xml"/></Relationships>`},
	}
	for _, p := range parts {
		if err := xwPutPart(zw, p.name, p.body); err != nil {
			return err
		}
	}
	sw, err := xwPart(zw, "xl/worksheets/sheet1.xml")
	if err != nil {
		return err
	}
	if err := b.writeSheet(sw, total); err != nil {
		return err
	}
	if err := xwPutPart(zw, "xl/styles.xml", b.styleXML()); err != nil {
		return err
	}
	return zw.Close()
}

func (b *xwBook) styleXML() string {
	var s strings.Builder
	s.WriteString(`<styleSheet xmlns="` + xwNSMain + `">`)
	if len(b.codes) > 0 {
		fmt.Fprintf(&s, `<numFmts count="%d">`, len(b.codes))
		for i, c := range b.codes {
			fmt.Fprintf(&s, `<numFmt numFmtId="%d" formatCode="%s"/>`, 164+i, xwEsc(c))
		}
		s.WriteString(`</numFmts>`)
	}
	s.WriteString(`<fonts count="1"><font><sz val="11"/><name val="Calibri"/></font></fonts>` +
		`<fills count="2"><fill><patternFill patternType="none"/></fill><fill><patternFill patternType="gray125"/></fill></fills>` +
		`<borders count="1"><border><left/><right/><top/><bottom/><diagonal/></border></borders>` +
		`<cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs>`)
	fmt.Fprintf(&s, `<cellXfs count="%d"><xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"/>`, len(b.codes)+1)
	for i := range b.codes {
		fmt.Fprintf(&s, `<xf numFmtId="%d" fontId="0" fillId="0" borderId="0" xfId="0" applyNumberFormat="1"/>`, 164+i)
	}
	s.WriteString(`</cellXfs><cellStyles count="1"><cellStyle name="Normal" xfId="0" builtinId="0"/></cellStyles></styleSheet>`)
	return s.String()
}

// xwStrCell writes a text cell; blank text (SAS missing) writes nothing.
func xwStrCell(bw *bufio.Writer, ref, s string) error {
	s = strings.TrimRight(s, " ")
	if s == "" {
		return nil
	}
	if n := xwLen16(s); n > xwMaxCellChars {
		return fmt.Errorf("the text has %d characters; Excel allows at most %d in a cell.", n, xwMaxCellChars)
	}
	bw.WriteString(`<c r="` + ref + `" t="inlineStr"><is><t xml:space="preserve">`)
	if err := xml.EscapeText(bw, []byte(xwEscapeText(s))); err != nil {
		return err
	}
	_, err := bw.WriteString(`</t></is></c>`)
	return err
}

func (b *xwBook) writeSheet(w io.Writer, total int) error {
	bw := bufio.NewWriter(w)
	last := "A1"
	if total > 0 {
		last = b.cols[len(b.cols)-1] + strconv.Itoa(total)
	}
	bw.WriteString(xwHeader + `<worksheet xmlns="` + xwNSMain + `"><dimension ref="A1:` + last + `"/>`)
	if total == 0 {
		bw.WriteString(`<sheetData/>`)
	} else {
		bw.WriteString(`<sheetData>`)
	}
	row := 0
	if b.putnames {
		row++
		rs := strconv.Itoa(row)
		bw.WriteString(`<row r="` + rs + `">`)
		for j, v := range b.d.Vars {
			if err := xwStrCell(bw, b.cols[j]+rs, v.Name); err != nil {
				return fmt.Errorf("variable name %s: %v", v.Name, err)
			}
		}
		bw.WriteString(`</row>`)
	}
	for i, r := range b.d.Rows {
		row++
		rs := strconv.Itoa(row)
		bw.WriteString(`<row r="` + rs + `">`)
		for j, v := range b.d.Vars {
			val := Missing
			if j < len(r) {
				val = r[j]
			}
			ref := b.cols[j] + rs
			if val.Char {
				if err := xwStrCell(bw, ref, val.Str); err != nil {
					return fmt.Errorf("variable %s, observation %d: %v", v.Name, i+1, err)
				}
				continue
			}
			x := val.Num
			if math.IsNaN(x) {
				continue
			}
			if math.IsInf(x, 0) {
				return fmt.Errorf("variable %s, observation %d: Excel cannot store an infinite value.", v.Name, i+1)
			}
			style := 0
			if k := b.kinds[j]; k != xwPlain {
				t, styled, err := xwSerial(k, x)
				if err != nil {
					return fmt.Errorf("variable %s, observation %d: %v", v.Name, i+1, err)
				}
				x = t
				if styled {
					style = b.styles[j]
				}
			}
			bw.WriteString(`<c r="` + ref + `"`)
			if style > 0 {
				bw.WriteString(` s="` + strconv.Itoa(style) + `"`)
			}
			bw.WriteString(`><v>` + xwNum(x) + `</v></c>`)
		}
		bw.WriteString(`</row>`)
	}
	if total > 0 {
		bw.WriteString(`</sheetData>`)
	}
	bw.WriteString(`</worksheet>`)
	return bw.Flush()
}

package sas

import (
	"archive/zip"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// xrdLimits are the resource limits protecting against malicious workbooks.
// Each read gets its own copy, so nothing is shared between imports.
type xrdLimits struct {
	sheet   int64 // uncompressed bytes of the worksheet part
	part    int64 // shared strings part
	small   int64 // workbook, styles and relationship parts
	total   int64 // uncompressed bytes over all parts read
	cells   int   // stored or built cells
	charLen int   // longest character value
}

func xrdDefaultLimits() xrdLimits {
	return xrdLimits{
		sheet:   1 << 30,
		part:    256 << 20,
		small:   32 << 20,
		total:   2 << 30,
		cells:   10_000_000,
		charLen: 32767,
	}
}

var errXrdTooBig = errors.New("workbook part exceeds the size limit (possible decompression bomb)")

// Cell kinds and date kinds.
const (
	xrdNum uint8 = iota + 1
	xrdStr
	xrdBool
)

const (
	xrdDKNone uint8 = iota
	xrdDKDate
	xrdDKDateTime
	xrdDKTime
)

// xrdCell is one non-blank worksheet cell. Date-styled numbers hold SAS days
// (date and datetime) or the raw Excel fraction of a day (time).
type xrdCell struct {
	Row, Col int32
	Kind, DK uint8
	Num      float64
	Str      string
}

type xrdScan struct {
	cells      []xrdCell
	empty      []int32 // sorted explicit <row> elements without any cell, inside the wanted rows, sharing no row with cells
	minR, maxR int     // extent of every non-blank cell of the sheet
	minC, maxC int
	has        bool
}

type xrdRel struct {
	ID     string `xml:"Id,attr"`
	Type   string `xml:"Type,attr"`
	Target string `xml:"Target,attr"`
	Mode   string `xml:"TargetMode,attr"`
}

type xrdBook struct {
	files  map[string]*zip.File
	lim    xrdLimits
	budget int64
}

type xrdLimit struct {
	r     io.Reader
	part  int64
	total *int64
}

func (l *xrdLimit) Read(p []byte) (int, error) {
	m := min(l.part, *l.total)
	if m <= 0 {
		// A part of exactly the limit is fine; only further data is too big.
		var one [1]byte
		if n, err := io.ReadFull(l.r, one[:]); n == 0 {
			return 0, err
		}
		return 0, errXrdTooBig
	}
	if int64(len(p)) > m {
		p = p[:m]
	}
	n, err := l.r.Read(p)
	l.part -= int64(n)
	*l.total -= int64(n)
	return n, err
}

func xrdKey(name string) string {
	return strings.ToLower(strings.TrimPrefix(strings.ReplaceAll(name, "\\", "/"), "/"))
}

// read runs fn over the XML part, reporting whether the part exists.
func (b *xrdBook) read(name string, limit int64, fn func(*xml.Decoder) error) (bool, error) {
	f := b.files[xrdKey(name)]
	if f == nil {
		return false, nil
	}
	rc, err := f.Open()
	if err != nil {
		return true, fmt.Errorf("Cannot read %s in the workbook: %v", f.Name, err)
	}
	defer rc.Close()
	if err := fn(xml.NewDecoder(&xrdLimit{rc, limit, &b.budget})); err != nil {
		return true, fmt.Errorf("Invalid %s in the workbook: %v", f.Name, err)
	}
	return true, nil
}

func (b *xrdBook) rels(part string) ([]xrdRel, error) {
	dir, base := path.Split(part)
	var doc struct {
		R []xrdRel `xml:"Relationship"`
	}
	_, err := b.read(dir+"_rels/"+base+".rels", b.lim.small, func(d *xml.Decoder) error { return d.Decode(&doc) })
	return doc.R, err
}

// xrdPartPath resolves a relationship target to a part name inside the
// package; root-relative targets start with "/", others are relative to dir.
func xrdPartPath(dir string, r xrdRel) (string, bool) {
	if strings.EqualFold(r.Mode, "External") {
		return "", false
	}
	t := strings.ReplaceAll(r.Target, "\\", "/")
	if i := strings.IndexAny(t, "#?"); i >= 0 {
		t = t[:i]
	}
	var p string
	if strings.HasPrefix(t, "/") {
		p = path.Clean(t[1:])
	} else {
		p = path.Join(dir, t)
	}
	if t == "" || p == "." || p == ".." || strings.HasPrefix(p, "../") {
		return "", false
	}
	return p, true
}

func xrdFindPart(dir string, rels []xrdRel, suffix, def string) string {
	for _, r := range rels {
		if strings.HasSuffix(r.Type, suffix) {
			if p, ok := xrdPartPath(dir, r); ok {
				return p
			}
		}
	}
	return def
}

type xrdSheetRef struct{ Name, RID string }

type xrdName struct {
	Name, Ref string
	Scope     int // sheet index, or -1 for workbook scope
}

type xrdWorkbook struct {
	date1904 bool
	sheets   []xrdSheetRef
	names    []xrdName
}

func (b *xrdBook) workbook(part string) (*xrdWorkbook, error) {
	var doc struct {
		Pr struct {
			D1904 string `xml:"date1904,attr"`
		} `xml:"workbookPr"`
		Sheets []struct {
			Name string     `xml:"name,attr"`
			Any  []xml.Attr `xml:",any,attr"`
		} `xml:"sheets>sheet"`
		Names []struct {
			Name  string `xml:"name,attr"`
			Local string `xml:"localSheetId,attr"`
			Ref   string `xml:",chardata"`
		} `xml:"definedNames>definedName"`
	}
	if _, err := b.read(part, b.lim.small, func(d *xml.Decoder) error { return d.Decode(&doc) }); err != nil {
		return nil, err
	}
	wb := &xrdWorkbook{date1904: doc.Pr.D1904 == "1" || strings.EqualFold(doc.Pr.D1904, "true")}
	for _, s := range doc.Sheets {
		ref := xrdSheetRef{Name: s.Name}
		for _, a := range s.Any {
			if a.Name.Local == "id" {
				ref.RID = a.Value
			}
		}
		wb.sheets = append(wb.sheets, ref)
	}
	for _, n := range doc.Names {
		scope := -1
		if n.Local != "" {
			if v, err := strconv.Atoi(strings.TrimSpace(n.Local)); err == nil {
				scope = v
			}
		}
		wb.names = append(wb.names, xrdName{n.Name, n.Ref, scope})
	}
	return wb, nil
}

// xrdFmtKind classifies a custom number format code as date, time, datetime
// or neither.
func xrdFmtKind(code string) uint8 {
	if strings.EqualFold(code, "General") || strings.EqualFold(code, "Standard") {
		return xrdDKNone
	}
	var toks []byte
	push := func(c byte) {
		if len(toks) == 0 || toks[len(toks)-1] != c {
			toks = append(toks, c)
		}
	}
scan:
	for i := 0; i < len(code); i++ {
		switch c := code[i] | 0x20; code[i] {
		case '"':
			i++
			for i < len(code) && code[i] != '"' {
				i++
			}
		case '\\', '_', '*':
			i++
		case '[':
			j := strings.IndexByte(code[i:], ']')
			if j < 0 {
				break scan
			}
			in := strings.ToLower(code[i+1 : i+j])
			if in != "" && strings.Trim(in, in[:1]) == "" && strings.ContainsAny(in[:1], "hms") {
				// elapsed [h], [mm], [s]: minutes count as a leading hour unit
				if in[0] == 'm' {
					push('h')
				} else {
					push(in[0])
				}
			}
			i += j
		case ';':
			break scan
		default:
			if c == 'y' || c == 'd' || c == 'h' || c == 's' || c == 'm' {
				push(c)
			}
		}
	}
	date, tm := false, false
	for i, c := range toks {
		switch c {
		case 'y', 'd':
			date = true
		case 'h', 's':
			tm = true
		case 'm':
			if i > 0 && toks[i-1] == 'h' || i+1 < len(toks) && toks[i+1] == 's' {
				tm = true
			} else {
				date = true
			}
		}
	}
	switch {
	case date && tm:
		return xrdDKDateTime
	case date:
		return xrdDKDate
	case tm:
		return xrdDKTime
	}
	return xrdDKNone
}

func xrdBuiltinKind(id int) uint8 {
	switch {
	case id >= 14 && id <= 17, id >= 27 && id <= 31, id >= 34 && id <= 36, id >= 50 && id <= 58:
		return xrdDKDate
	case id == 22:
		return xrdDKDateTime
	case id >= 18 && id <= 21, id == 32, id == 33, id >= 45 && id <= 47:
		return xrdDKTime
	}
	return xrdDKNone
}

// styles returns the date kind of every cell format (xf), or nil if the
// workbook has no styles part.
func (b *xrdBook) styles(part string) ([]uint8, error) {
	var doc struct {
		Fmts []struct {
			ID   int    `xml:"numFmtId,attr"`
			Code string `xml:"formatCode,attr"`
		} `xml:"numFmts>numFmt"`
		Xfs []struct {
			ID int `xml:"numFmtId,attr"`
		} `xml:"cellXfs>xf"`
	}
	if _, err := b.read(part, b.lim.small, func(d *xml.Decoder) error { return d.Decode(&doc) }); err != nil {
		return nil, err
	}
	custom := make(map[int]uint8, len(doc.Fmts))
	for _, f := range doc.Fmts {
		custom[f.ID] = xrdFmtKind(f.Code)
	}
	kinds := make([]uint8, len(doc.Xfs))
	for i, x := range doc.Xfs {
		if k, ok := custom[x.ID]; ok {
			kinds[i] = k
		} else {
			kinds[i] = xrdBuiltinKind(x.ID)
		}
	}
	return kinds, nil
}

// xrdUnescape decodes Excel's _xHHHH_ character escapes.
func xrdUnescape(s string) string {
	if !strings.Contains(s, "_x") {
		return s
	}
	var sb strings.Builder
	for i := 0; i < len(s); {
		if s[i] == '_' && i+7 <= len(s) && s[i+1] == 'x' && s[i+6] == '_' {
			if v, err := strconv.ParseUint(s[i+2:i+6], 16, 32); err == nil {
				sb.WriteRune(rune(v))
				i += 7
				continue
			}
		}
		sb.WriteByte(s[i])
		i++
	}
	return sb.String()
}

// xrdCollectText gathers the text of an <si> or <is> element (plain or rich
// runs, skipping phonetic hints) and consumes it through its end tag.
func xrdCollectText(dec *xml.Decoder) (string, error) {
	var sb strings.Builder
	depth, rph, inT := 1, 0, false
	for depth > 0 {
		tok, err := dec.Token()
		if err != nil {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return "", err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			if rph == 0 && t.Name.Local == "rPh" {
				rph = depth
			} else if rph == 0 && t.Name.Local == "t" {
				inT = true
			}
		case xml.EndElement:
			if t.Name.Local == "t" {
				inT = false
			}
			if rph == depth {
				rph = 0
			}
			depth--
		case xml.CharData:
			if inT {
				sb.Write(t)
			}
		}
	}
	return xrdUnescape(sb.String()), nil
}

func (b *xrdBook) sharedStrings(part string) ([]string, error) {
	var ss []string
	_, err := b.read(part, b.lim.part, func(dec *xml.Decoder) error {
		for {
			tok, err := dec.Token()
			if err == io.EOF {
				return nil
			}
			if err != nil {
				return err
			}
			if st, ok := tok.(xml.StartElement); ok && st.Name.Local == "si" {
				s, err := xrdCollectText(dec)
				if err != nil {
					return err
				}
				ss = append(ss, s)
			}
		}
	})
	return ss, err
}

// xrdDays converts an Excel serial to SAS days (fractional), honoring the
// 1900 leap-year bug (serials below 61 are shifted by one day) and the 1904
// epoch. Out-of-range serials give NaN.
func xrdDays(x float64, d1904 bool) float64 {
	switch {
	case x < 0 || x >= 2958466:
		return math.NaN()
	case d1904:
		return x - (xlsxDateOffset - 1462)
	case x < 61:
		return x - (xlsxDateOffset - 1)
	}
	return x - xlsxDateOffset
}

// xrdISO parses an ISO 8601 date, date-time or time (t="d" cells).
func xrdISO(s string) (num float64, dk uint8, err error) {
	for _, l := range []string{"2006-01-02T15:04:05Z07:00", "2006-01-02T15:04:05", "2006-01-02T15:04Z07:00", "2006-01-02T15:04", "2006-01-02 15:04:05", "2006-01-02"} {
		if t, e := time.Parse(l, s); e == nil {
			u := time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), time.UTC)
			sec := float64(u.Unix()) + float64(t.Nanosecond())/1e9
			dk = xrdDKDateTime
			if l == "2006-01-02" {
				dk = xrdDKDate
			}
			return sec/86400 + 3653, dk, nil
		}
	}
	for _, l := range []string{"15:04:05", "15:04"} {
		if t, e := time.Parse(l, s); e == nil {
			return (float64(t.Hour()*3600+t.Minute()*60+t.Second()) + float64(t.Nanosecond())/1e9) / 86400, xrdDKTime, nil
		}
	}
	return 0, 0, fmt.Errorf("malformed ISO date %q", s)
}

// xrdAddr formats a 1-based cell address for messages.
func xrdAddr(row, col int) string { return xlsxColumn(col-1) + strconv.Itoa(row) }

// xrdParseSheet streams the worksheet XML, keeping non-blank cells that fall
// inside want (open bounds keep everything) and the extent of the whole sheet.
func xrdParseSheet(dec *xml.Decoder, ss []string, styles []uint8, d1904 bool, want xrdRange, maxCells int) (*xrdScan, error) {
	sc := &xrdScan{}
	inData := false
	row, col := 0, 0
	rowOpen, rowHasCell := false, false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.EndElement:
			if t.Name.Local == "sheetData" {
				inData = false
			} else if inData && t.Name.Local == "row" && rowOpen {
				rowOpen = false
				if !rowHasCell && !(want.R1 > 0 && row < want.R1 || want.R2 > 0 && row > want.R2) {
					if len(sc.cells)+len(sc.empty) >= maxCells {
						return nil, fmt.Errorf("worksheet has more than %d cells in the selected range", maxCells)
					}
					sc.empty = append(sc.empty, int32(row))
				}
			}
		case xml.StartElement:
			switch {
			case t.Name.Local == "sheetData":
				inData = true
			case !inData:
			case t.Name.Local == "row":
				row++
				col = 0
				for _, a := range t.Attr {
					if a.Name.Local == "r" {
						n, err := strconv.Atoi(strings.TrimSpace(a.Value))
						if err != nil || n < 1 || n > xrdMaxRow {
							return nil, fmt.Errorf("invalid row number %q", a.Value)
						}
						row = n
					}
				}
				if row > xrdMaxRow {
					return nil, fmt.Errorf("row number exceeds %d", xrdMaxRow)
				}
				rowOpen, rowHasCell = true, false
			case t.Name.Local == "c":
				rowHasCell = true
				var ref, typ, sty string
				for _, a := range t.Attr {
					switch a.Name.Local {
					case "r":
						ref = a.Value
					case "t":
						typ = a.Value
					case "s":
						sty = a.Value
					}
				}
				if ref != "" {
					r, c, ok := xrdCellRef(strings.TrimSpace(ref))
					if !ok {
						return nil, fmt.Errorf("invalid cell reference %q", ref)
					}
					row, col = r, c
				} else if row == 0 {
					return nil, errors.New("cell outside a row has no address")
				} else if col++; col > xrdMaxCol {
					return nil, fmt.Errorf("cell column exceeds %d in row %d", xrdMaxCol, row)
				}
				var v, is string
				var hasIS bool
				for done := false; !done; {
					tk, err := dec.Token()
					if err != nil {
						if err == io.EOF {
							err = io.ErrUnexpectedEOF
						}
						return nil, err
					}
					switch e := tk.(type) {
					case xml.StartElement:
						switch e.Name.Local {
						case "v":
							err = dec.DecodeElement(&v, &e)
						case "is":
							is, err = xrdCollectText(dec)
							hasIS = true
						default:
							err = dec.Skip()
						}
						if err != nil {
							return nil, err
						}
					case xml.EndElement:
						done = true
					}
				}
				cell, ok, err := xrdMakeCell(typ, sty, v, is, hasIS, ss, styles, d1904, row, col)
				if err != nil {
					return nil, err
				}
				if !ok {
					continue
				}
				if !sc.has {
					sc.minR, sc.maxR, sc.minC, sc.maxC, sc.has = row, row, col, col, true
				}
				sc.minR, sc.maxR = min(sc.minR, row), max(sc.maxR, row)
				sc.minC, sc.maxC = min(sc.minC, col), max(sc.maxC, col)
				if want.R1 > 0 && row < want.R1 || want.R2 > 0 && row > want.R2 || want.C1 > 0 && col < want.C1 || want.C2 > 0 && col > want.C2 {
					continue
				}
				if len(sc.cells)+len(sc.empty) >= maxCells {
					return nil, fmt.Errorf("worksheet has more than %d cells in the selected range", maxCells)
				}
				sc.cells = append(sc.cells, cell)
			}
		}
	}
	less := func(a, b xrdCell) int {
		if a.Row != b.Row {
			return int(a.Row - b.Row)
		}
		return int(a.Col - b.Col)
	}
	if !slices.IsSortedFunc(sc.cells, less) {
		slices.SortStableFunc(sc.cells, less)
	}
	// A cell stated twice keeps its last value.
	out := sc.cells[:0]
	for _, c := range sc.cells {
		if n := len(out); n > 0 && out[n-1].Row == c.Row && out[n-1].Col == c.Col {
			out = out[:n-1]
		}
		out = append(out, c)
	}
	sc.cells = out
	// Keep each explicitly empty row once, and only if no cell shares it.
	if len(sc.empty) > 0 {
		slices.Sort(sc.empty)
		e, k := sc.empty[:0], 0
		for _, r := range sc.empty {
			if n := len(e); n > 0 && e[n-1] == r {
				continue
			}
			for k < len(sc.cells) && sc.cells[k].Row < r {
				k++
			}
			if k < len(sc.cells) && sc.cells[k].Row == r {
				continue
			}
			e = append(e, r)
		}
		sc.empty = e
	}
	return sc, nil
}

// xrdMakeCell converts a raw cell; ok is false for blank cells and errors.
func xrdMakeCell(typ, sty, v, is string, hasIS bool, ss []string, styles []uint8, d1904 bool, row, col int) (xrdCell, bool, error) {
	c := xrdCell{Row: int32(row), Col: int32(col)}
	bad := func(what string, val string) error {
		return fmt.Errorf("malformed %s %q in cell %s", what, val, xrdAddr(row, col))
	}
	str := func(s string) (xrdCell, bool, error) {
		if strings.TrimSpace(s) == "" {
			return c, false, nil
		}
		c.Kind, c.Str = xrdStr, s
		return c, true, nil
	}
	switch typ {
	case "", "n":
		v = strings.TrimSpace(v)
		if v == "" {
			return c, false, nil
		}
		x, err := strconv.ParseFloat(v, 64)
		if err != nil || math.IsNaN(x) || math.IsInf(x, 0) {
			return c, false, bad("number", v)
		}
		if sty != "" {
			i, err := strconv.Atoi(strings.TrimSpace(sty))
			if err != nil || i < 0 || len(styles) > 0 && i >= len(styles) {
				return c, false, fmt.Errorf("invalid style index %q in cell %s", sty, xrdAddr(row, col))
			}
			if len(styles) > 0 {
				c.DK = styles[i]
			}
		}
		switch c.DK {
		case xrdDKDate, xrdDKDateTime:
			x = xrdDays(x, d1904)
		case xrdDKTime:
			if x < 0 || x > 1e7 {
				x = math.NaN()
			}
		}
		if math.IsNaN(x) {
			return c, false, nil
		}
		c.Kind, c.Num = xrdNum, x
		return c, true, nil
	case "s":
		v = strings.TrimSpace(v)
		if v == "" {
			return c, false, nil
		}
		i, err := strconv.Atoi(v)
		if err != nil || i < 0 || i >= len(ss) {
			return c, false, fmt.Errorf("invalid shared string index %q in cell %s", v, xrdAddr(row, col))
		}
		return str(ss[i])
	case "str":
		return str(xrdUnescape(v))
	case "inlineStr":
		if !hasIS {
			is = v
		}
		return str(is)
	case "b":
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "1", "true":
			c.Num = 1
		case "0", "false":
		case "":
			return c, false, nil
		default:
			return c, false, bad("boolean", v)
		}
		c.Kind = xrdBool
		return c, true, nil
	case "e":
		return c, false, nil
	case "d":
		v = strings.TrimSpace(v)
		if v == "" {
			return c, false, nil
		}
		x, dk, err := xrdISO(v)
		if err != nil {
			return c, false, fmt.Errorf("%v in cell %s", err, xrdAddr(row, col))
		}
		c.Kind, c.DK, c.Num = xrdNum, dk, x
		return c, true, nil
	}
	return c, false, fmt.Errorf("unsupported cell type %q in cell %s", typ, xrdAddr(row, col))
}

func xrdFloorDay(x float64) float64 { return math.Floor(math.Round(x*86400e3) / 86400e3) }
func xrdSeconds(x float64) float64  { return math.Round(x*86400e3) / 1e3 }

// xrdCellString renders a cell as text (headers and character columns).
func xrdCellString(c *xrdCell) string {
	switch {
	case c.Kind == xrdStr:
		return c.Str
	case c.Kind == xrdBool:
		if c.Num != 0 {
			return "TRUE"
		}
		return "FALSE"
	}
	switch c.DK {
	case xrdDKDate:
		return time.Unix(int64(xrdFloorDay(c.Num)-3653)*86400, 0).UTC().Format("2006-01-02")
	case xrdDKDateTime:
		return time.Unix(int64(math.Floor(xrdSeconds(c.Num)))-3653*86400, 0).UTC().Format("2006-01-02 15:04:05")
	case xrdDKTime:
		s := int64(math.Round(c.Num * 86400))
		return fmt.Sprintf("%02d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return strconv.FormatFloat(c.Num, 'g', 15, 64)
}

type xrdColKind uint8

const (
	xrdKChar xrdColKind = iota
	xrdKNum
	xrdKDate
	xrdKDateTime
	xrdKTime
)

type xrdColStat struct {
	str, plain bool
	dk         uint8 // bit set of date kinds seen
}

func (st xrdColStat) kind() xrdColKind {
	switch {
	case st.str || !st.plain && st.dk == 0:
		return xrdKChar
	case st.plain:
		return xrdKNum
	case st.dk&^(1<<xrdDKDate|1<<xrdDKDateTime) == 0:
		if st.dk&(1<<xrdDKDateTime) != 0 {
			return xrdKDateTime
		}
		return xrdKDate
	case st.dk == 1<<xrdDKTime:
		return xrdKTime
	}
	return xrdKNum
}

// xrdBuild turns the scanned cells into a data set: the selected range, the
// header row (if getnames) and per-column types.
func xrdBuild(sc *xrdScan, area xrdRange, getnames bool, sheet string, lim xrdLimits) (*Dataset, error) {
	if !sc.has {
		return nil, fmt.Errorf("Worksheet %s contains no data.", sheet)
	}
	end := func(v, mx int) int {
		if v == 0 || v > mx {
			return mx
		}
		return v
	}
	r1, c1 := area.R1, area.C1
	if r1 == 0 {
		r1 = sc.minR
	}
	if c1 == 0 {
		c1 = sc.minC
	}
	lastR := sc.maxR
	if n := len(sc.empty); n > 0 {
		lastR = max(lastR, int(sc.empty[n-1]))
	}
	r2, c2 := max(end(area.R2, lastR), r1), max(end(area.C2, sc.maxC), c1)
	width := c2 - c1 + 1
	// Explicitly empty rows inside the selection (never the header row).
	empt := sc.empty
	loR := int32(r1)
	if getnames {
		loR++
	}
	lo, _ := slices.BinarySearch(empt, loR)
	hi, _ := slices.BinarySearch(empt, int32(r2)+1)
	if lo > hi {
		lo = hi
	}
	empt = empt[lo:hi]
	in := func(c *xrdCell) bool {
		return int(c.Row) >= r1 && int(c.Row) <= r2 && int(c.Col) >= c1 && int(c.Col) <= c2
	}
	hdr := make([]string, width)
	stats := make([]xrdColStat, width)
	dataRows, last := 0, int32(0)
	for i := range sc.cells {
		c := &sc.cells[i]
		if !in(c) {
			continue
		}
		j := int(c.Col) - c1
		if getnames && int(c.Row) == r1 {
			hdr[j] = strings.TrimSpace(xrdCellString(c))
			continue
		}
		if c.Row != last {
			dataRows++
			last = c.Row
		}
		st := &stats[j]
		switch {
		case c.Kind == xrdStr:
			st.str = true
		case c.Kind == xrdBool || c.DK == xrdDKNone:
			st.plain = true
		default:
			st.dk |= 1 << c.DK
		}
	}
	dataRows += len(empt)
	if int64(dataRows)*int64(width) > int64(lim.cells) {
		return nil, fmt.Errorf("The range is too large (%d rows by %d columns; the limit is %d cells).", dataRows, width, lim.cells)
	}
	d := &Dataset{}
	used := map[string]bool{}
	kinds := make([]xrdColKind, width)
	tmpl := make([]Value, width)
	for j := range width {
		h := hdr[j]
		if !getnames {
			h = xlsxColumn(c1 + j - 1)
		}
		kinds[j] = stats[j].kind()
		tmpl[j] = MissingOf(kinds[j] == xrdKChar)
		v := &Var{Name: bpImportName(h, j, used), Length: 8}
		switch kinds[j] {
		case xrdKNum:
			v.Format, v.Informat = "BEST12.", "BEST32."
		case xrdKDate:
			v.Format = "DATE9."
		case xrdKDateTime:
			v.Format = "DATETIME20."
		case xrdKTime:
			v.Format = "TIME8."
		default:
			v.Char = true
		}
		d.Vars = append(d.Vars, v)
	}
	maxLen := make([]int, width)
	d.Rows = make([][]Value, 0, dataRows)
	var row []Value
	last = 0
	for i := range sc.cells {
		c := &sc.cells[i]
		if !in(c) || getnames && int(c.Row) == r1 {
			continue
		}
		if c.Row != last {
			for len(empt) > 0 && empt[0] < c.Row {
				d.Rows = append(d.Rows, slices.Clone(tmpl))
				empt = empt[1:]
			}
			row = slices.Clone(tmpl)
			d.Rows = append(d.Rows, row)
			last = c.Row
		}
		j := int(c.Col) - c1
		switch kinds[j] {
		case xrdKChar:
			s := strings.TrimRight(xrdCellString(c), " ")
			if len(s) > lim.charLen {
				n := lim.charLen
				for n > 0 && !utf8.RuneStart(s[n]) {
					n--
				}
				s = s[:n]
			}
			maxLen[j] = max(maxLen[j], len(s))
			row[j] = StrV(s)
		case xrdKDate:
			row[j] = NumV(xrdFloorDay(c.Num))
		case xrdKDateTime, xrdKTime:
			row[j] = NumV(xrdSeconds(c.Num))
		default:
			row[j] = NumV(c.Num)
		}
	}
	for range empt {
		d.Rows = append(d.Rows, slices.Clone(tmpl))
	}
	for j, v := range d.Vars {
		if v.Char {
			v.Length = max(maxLen[j], 1)
			v.Format, v.Informat = fmt.Sprintf("$%d.", v.Length), fmt.Sprintf("$%d.", v.Length)
		}
	}
	return d, nil
}

// bpReadXLSX reads one worksheet of an .xlsx workbook into a data set,
// honoring SHEET=, RANGE= and GETNAMES=.
func bpReadXLSX(file string, o *Opts) (*Dataset, error) {
	return xrdReadFile(file, o, xrdDefaultLimits())
}

// xrdReadFile is bpReadXLSX with explicit resource limits.
func xrdReadFile(file string, o *Opts, lim xrdLimits) (*Dataset, error) {
	if o == nil {
		o = &Opts{}
	}
	g := strings.ToUpper(o.Str("GETNAMES", "YES"))
	getnames := g != "NO" && g != "N"
	f, err := os.Open(file)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("Physical file does not exist, %s.", file)
		}
		return nil, fmt.Errorf("Cannot open %s: %v", file, err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		return nil, fmt.Errorf("Cannot read %s as an XLSX workbook.", file)
	}
	zr, err := zip.NewReader(f, st.Size())
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		return nil, fmt.Errorf("%s is not a valid XLSX workbook (a ZIP archive is expected): %v", file, err)
	}
	b := &xrdBook{files: make(map[string]*zip.File, len(zr.File)), lim: lim, budget: lim.total}
	for _, zf := range zr.File {
		b.files[xrdKey(zf.Name)] = zf
	}
	wbPart := "xl/workbook.xml"
	root, err := b.rels("")
	if err != nil {
		return nil, err
	}
	wbPart = xrdFindPart("", root, "/officeDocument", wbPart)
	if b.files[xrdKey(wbPart)] == nil {
		return nil, fmt.Errorf("%s is not a valid XLSX workbook (no workbook part %s).", file, wbPart)
	}
	wb, err := b.workbook(wbPart)
	if err != nil {
		return nil, err
	}
	if len(wb.sheets) == 0 {
		return nil, fmt.Errorf("%s contains no worksheets.", file)
	}

	// Resolve SHEET= and RANGE= to a sheet and an area.
	sheetOpt := strings.TrimSpace(o.Str("SHEET", ""))
	var area xrdRange
	rangeSheet := ""
	if rng := strings.TrimSpace(o.Str("RANGE", "")); rng != "" {
		found := false
		for pass := 0; pass < 2 && !found; pass++ { // workbook-scoped names first
			for _, n := range wb.names {
				if strings.EqualFold(n.Name, rng) && (pass == 0) == (n.Scope < 0) {
					if rangeSheet, area, err = xrdNameTarget(n.Name, n.Ref); err != nil {
						return nil, err
					}
					found = true
					break
				}
			}
		}
		if !found {
			var ok bool
			if rangeSheet, area, ok = xrdSplitRange(rng); !ok {
				if i := slices.IndexFunc(wb.sheets, func(s xrdSheetRef) bool { return strings.EqualFold(s.Name, rng) }); i >= 0 {
					rangeSheet = wb.sheets[i].Name
				} else {
					return nil, fmt.Errorf("Invalid RANGE=%q; use a range such as 'B2:D5', 'Sheet1$B2:D5' or a defined name.", rng)
				}
			}
		}
	}
	if sheetOpt != "" && rangeSheet != "" && !strings.EqualFold(sheetOpt, rangeSheet) {
		return nil, fmt.Errorf("SHEET=%s conflicts with the sheet named in RANGE=%s.", sheetOpt, rangeSheet)
	}
	if sheetOpt == "" {
		sheetOpt = rangeSheet
	}
	si := 0
	if sheetOpt != "" {
		if si = slices.IndexFunc(wb.sheets, func(s xrdSheetRef) bool { return strings.EqualFold(s.Name, sheetOpt) }); si < 0 {
			names := make([]string, 0, len(wb.sheets))
			for _, s := range wb.sheets[:min(len(wb.sheets), 20)] {
				names = append(names, s.Name)
			}
			return nil, fmt.Errorf("Sheet %s was not found in %s (sheets: %s).", sheetOpt, file, strings.Join(names, ", "))
		}
	}
	sheet := wb.sheets[si]

	wbDir := path.Dir(wbPart)
	if wbDir == "." {
		wbDir = ""
	}
	rels, err := b.rels(wbPart)
	if err != nil {
		return nil, err
	}
	var sheetPart string
	for _, r := range rels {
		if r.ID == sheet.RID && sheet.RID != "" {
			if !strings.HasSuffix(r.Type, "/worksheet") {
				return nil, fmt.Errorf("Sheet %s is not a worksheet (%s).", sheet.Name, r.Type)
			}
			p, ok := xrdPartPath(wbDir, r)
			if !ok {
				return nil, fmt.Errorf("Sheet %s refers to an invalid or external part (%s).", sheet.Name, r.Target)
			}
			sheetPart = p
		}
	}
	if sheetPart == "" || b.files[xrdKey(sheetPart)] == nil {
		return nil, fmt.Errorf("Worksheet part for sheet %s is missing from the workbook.", sheet.Name)
	}
	styles, err := b.styles(xrdFindPart(wbDir, rels, "/styles", "xl/styles.xml"))
	if err != nil {
		return nil, err
	}
	ss, err := b.sharedStrings(xrdFindPart(wbDir, rels, "/sharedStrings", "xl/sharedStrings.xml"))
	if err != nil {
		return nil, err
	}
	var sc *xrdScan
	_, err = b.read(sheetPart, lim.sheet, func(dec *xml.Decoder) (err error) {
		sc, err = xrdParseSheet(dec, ss, styles, wb.date1904, area, lim.cells)
		return err
	})
	if err != nil {
		return nil, err
	}
	return xrdBuild(sc, area, getnames, sheet.Name, lim)
}

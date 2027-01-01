package sas

import (
	"fmt"
	"strconv"
	"strings"
)

// Excel worksheet limits.
const (
	xrdMaxRow = 1048576
	xrdMaxCol = 16384
)

// xrdRange is a rectangular selection. A zero bound is open: it defaults to
// the used extent of the sheet.
type xrdRange struct {
	R1, C1, R2, C2 int // 1-based
}

// xrdColNum converts column letters (A..XFD) to a 1-based index; 0 if invalid.
func xrdColNum(s string) int {
	if s == "" || len(s) > 3 {
		return 0
	}
	n := 0
	for i := range len(s) {
		c := s[i] | 0x20
		if c < 'a' || c > 'z' {
			return 0
		}
		n = n*26 + int(c-'a') + 1
	}
	if n > xrdMaxCol {
		return 0
	}
	return n
}

// xrdRef parses one reference token: cell (B2, $B$2), column (B) or row (2).
// Row 0 (e.g. "A0" or "0") means open. Zero results are unspecified parts.
func xrdRef(t string) (row, col int, ok bool) {
	i := 0
	if i < len(t) && t[i] == '$' {
		i++
	}
	j := i
	for j < len(t) && (t[j]|0x20 >= 'a' && t[j]|0x20 <= 'z') {
		j++
	}
	letters := t[i:j]
	i = j
	if letters != "" {
		if col = xrdColNum(letters); col == 0 {
			return 0, 0, false
		}
		if i < len(t) && t[i] == '$' {
			i++
		}
	}
	digits := t[i:]
	if letters == "" && digits == "" || len(digits) > 8 {
		return 0, 0, false
	}
	for k := range len(digits) {
		if digits[k] < '0' || digits[k] > '9' {
			return 0, 0, false
		}
	}
	if digits != "" {
		row, _ = strconv.Atoi(digits)
		if row > xrdMaxRow {
			return 0, 0, false
		}
	}
	return row, col, true
}

// xrdCellRef parses a strict cell address such as "B12" from an r= attribute.
func xrdCellRef(t string) (row, col int, ok bool) {
	row, col, ok = xrdRef(t)
	return row, col, ok && row > 0 && col > 0 && !strings.Contains(t, "$")
}

// xrdArea parses "B2:D5", "B2", "A3:0", "B:D", "2:5", "A3:" or "" (everything).
func xrdArea(s string) (a xrdRange, ok bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return a, true
	}
	p := strings.Split(s, ":")
	if len(p) > 2 {
		return a, false
	}
	var cs [2][2]int // [end][row,col]
	for k, t := range p {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		r, c, ok := xrdRef(t)
		if !ok {
			return a, false
		}
		cs[k] = [2]int{r, c}
	}
	if len(p) == 1 {
		cs[1] = cs[0]
	}
	a = xrdRange{cs[0][0], cs[0][1], cs[1][0], cs[1][1]}
	if a.R1 > 0 && a.R2 > 0 && a.R1 > a.R2 {
		a.R1, a.R2 = a.R2, a.R1
	}
	if a.C1 > 0 && a.C2 > 0 && a.C1 > a.C2 {
		a.C1, a.C2 = a.C2, a.C1
	}
	return a, true
}

// xrdUnquoteSheet removes the quotes of a 'Sheet Name' reference.
func xrdUnquoteSheet(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		return strings.ReplaceAll(s[1:len(s)-1], "''", "'")
	}
	return s
}

// xrdSplitRange splits a SAS or Excel range into sheet and area:
// "Sheet Name$B2:D5", "'Sheet'!B2:D5", "$B$2:$D$5", "B2:D5", "$" and "Sheet1$A3:0".
func xrdSplitRange(s string) (sheet string, a xrdRange, ok bool) {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '!'); i >= 0 {
		a, ok = xrdArea(s[i+1:])
		return xrdUnquoteSheet(s[:i]), a, ok
	}
	if a, ok = xrdArea(s); ok {
		return "", a, true
	}
	for i := range len(s) {
		if s[i] != '$' {
			continue
		}
		if a, ok = xrdArea(s[i+1:]); ok {
			return xrdUnquoteSheet(s[:i]), a, true
		}
	}
	return "", a, false
}

// xrdNameTarget resolves the formula of a simple defined name such as
// "Sheet1!$A$1:$C$5" or "'My Sheet'!$B$2".
func xrdNameTarget(name, ref string) (string, xrdRange, error) {
	ref = strings.TrimPrefix(strings.TrimSpace(ref), "=")
	i := strings.LastIndexByte(ref, '!')
	if i <= 0 {
		return "", xrdRange{}, fmt.Errorf("Named range %s does not refer to a worksheet range (%s).", name, ref)
	}
	sh := ref[:i]
	quoted := strings.HasPrefix(sh, "'")
	if quoted && !strings.HasSuffix(sh, "'") || !quoted && strings.ContainsAny(sh, "!,()[]") || strings.Contains(sh, "[") {
		return "", xrdRange{}, fmt.Errorf("Named range %s refers to an unsupported or external reference (%s).", name, ref)
	}
	a, ok := xrdArea(ref[i+1:])
	if !ok || strings.TrimSpace(ref[i+1:]) == "" {
		return "", xrdRange{}, fmt.Errorf("Named range %s does not refer to a simple cell range (%s).", name, ref)
	}
	return xrdUnquoteSheet(sh), a, nil
}

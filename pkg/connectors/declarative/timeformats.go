package declarative

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Extra timestamp formats common in government open data. Each accepts the
// value as a string, and the all-digit ones (yyyyMMdd, year-month, dmy, mdy)
// also as a number, since CSV parsing turns 24032016 into a float.
const (
	FormatYearMonth  = "year-month"  // 2024-01, 2024/01, 202401
	FormatYMDCompact = "yyyyMMdd"    // 20240131
	FormatDMY        = "dmy"         // 31/01/2024, 31-01-24, 31012024
	FormatMDY        = "mdy"         // 01/31/2024, 1/31/24, 01312024
	FormatMonthName  = "month-name"  // Jan-24, Jan 2024, January 2024, janvier 2024, Jan 31, 2024
	FormatQuarter    = "quarter"     // 2024Q1, 2024-Q1, Q1 2024, T1 2024
	FormatFiscalYear = "fiscal-year" // 2024-25, 2024/2025 -> April 1 of the first year
)

// digitsOf renders v as a plain digit string: strings as-is (trimmed), whole
// numbers without exponent. ok is false for anything else.
func digitsOf(v interface{}) (string, bool) {
	switch n := v.(type) {
	case string:
		s := strings.TrimSpace(n)
		for _, r := range s {
			if r < '0' || r > '9' {
				return "", false
			}
		}
		return s, s != ""
	case float64:
		if n < 0 || n != math.Trunc(n) || n > 1e12 {
			return "", false
		}
		return strconv.FormatInt(int64(n), 10), true
	}
	return "", false
}

func asString(v interface{}, format string) (string, error) {
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("timestamp format %s needs a string, got %T", format, v)
	}
	return strings.TrimSpace(s), nil
}

func date(y, m, d int) (time.Time, error) {
	if y < 1000 || y > 2999 || m < 1 || m > 12 || d < 1 || d > 31 {
		return time.Time{}, fmt.Errorf("date %04d-%02d-%02d out of range", y, m, d)
	}
	t := time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC)
	if t.Day() != d { // 31 February
		return time.Time{}, fmt.Errorf("date %04d-%02d-%02d does not exist", y, m, d)
	}
	return t, nil
}

// fullYear turns a 2-digit year into 19xx/20xx (pivot 70).
func fullYear(s string) (int, error) {
	y, err := strconv.Atoi(s)
	if err != nil {
		return 0, err
	}
	switch len(s) {
	case 4:
		return y, nil
	case 2:
		if y < 70 {
			return 2000 + y, nil
		}
		return 1900 + y, nil
	}
	return 0, fmt.Errorf("year %q", s)
}

var (
	reYearMonth = regexp.MustCompile(`^(\d{4})[-/.](\d{1,2})$`)
	reYMDSep    = regexp.MustCompile(`^(\d{4})[/.](\d{1,2})[/.](\d{1,2})$`)
	reDMYSep    = regexp.MustCompile(`^(\d{1,2})[-/.](\d{1,2})[-/.](\d{2}|\d{4})$`)
	reQuarter   = regexp.MustCompile(`(?i)^(?:(\d{4})\s*[-/ ]?\s*[QT]([1-4])|[QT]([1-4])\s*[-/ ]?\s*(\d{4}))$`)
	reFiscal    = regexp.MustCompile(`(?i)^(?:FY\s*)?(\d{4})\s*[-/–]\s*(\d{2}|\d{4})$`)
)

func parseYearMonth(v interface{}) (time.Time, error) {
	if d, ok := digitsOf(v); ok && len(d) == 6 {
		y, _ := strconv.Atoi(d[:4])
		m, _ := strconv.Atoi(d[4:])
		return date(y, m, 1)
	}
	s, err := asString(v, FormatYearMonth)
	if err != nil {
		return time.Time{}, err
	}
	if m := reYearMonth.FindStringSubmatch(s); m != nil {
		y, _ := strconv.Atoi(m[1])
		mo, _ := strconv.Atoi(m[2])
		return date(y, mo, 1)
	}
	return time.Time{}, fmt.Errorf("parse %q as YYYY-MM", s)
}

func parseYMDCompact(v interface{}) (time.Time, error) {
	d, ok := digitsOf(v)
	if !ok || len(d) != 8 {
		return time.Time{}, fmt.Errorf("parse %v as yyyyMMdd", v)
	}
	y, _ := strconv.Atoi(d[:4])
	m, _ := strconv.Atoi(d[4:6])
	day, _ := strconv.Atoi(d[6:])
	return date(y, m, day)
}

// parseDayMonth reads day/month/year (dayFirst) or month/day/year dates with
// any of / - . as separator, or as 8 digits.
func parseDayMonth(v interface{}, dayFirst bool) (time.Time, error) {
	name := FormatMDY
	if dayFirst {
		name = FormatDMY
	}
	var a, b, ys string
	if d, ok := digitsOf(v); ok {
		if len(d) == 7 { // a leading zero lost to number parsing: 2032016
			d = "0" + d
		}
		if len(d) != 8 {
			return time.Time{}, fmt.Errorf("parse %v as %s", v, name)
		}
		a, b, ys = d[:2], d[2:4], d[4:]
	} else {
		s, err := asString(v, name)
		if err != nil {
			return time.Time{}, err
		}
		m := reDMYSep.FindStringSubmatch(s)
		if m == nil {
			return time.Time{}, fmt.Errorf("parse %q as %s", s, name)
		}
		a, b, ys = m[1], m[2], m[3]
	}
	y, err := fullYear(ys)
	if err != nil {
		return time.Time{}, err
	}
	x, _ := strconv.Atoi(a)
	z, _ := strconv.Atoi(b)
	if dayFirst {
		return date(y, z, x)
	}
	return date(y, x, z)
}

// monthNames maps English and French month names and abbreviations
// (accents removed, lowercase) to month numbers.
var monthNames = func() map[string]int {
	m := map[string]int{}
	add := func(n int, names ...string) {
		for _, s := range names {
			m[s] = n
		}
	}
	add(1, "jan", "january", "janv", "janvier")
	add(2, "feb", "february", "fev", "fevr", "fevrier")
	add(3, "mar", "march", "mars")
	add(4, "apr", "april", "avr", "avril")
	add(5, "may", "mai")
	add(6, "jun", "june", "juin")
	add(7, "jul", "july", "juil", "juillet")
	add(8, "aug", "august", "aou", "aout")
	add(9, "sep", "sept", "september", "septembre")
	add(10, "oct", "october", "octobre")
	add(11, "nov", "november", "novembre")
	add(12, "dec", "december", "decembre")
	return m
}()

func stripAccents(s string) string {
	r := strings.NewReplacer("é", "e", "è", "e", "ê", "e", "û", "u", "ù", "u", "à", "a", "â", "a", "ô", "o", "î", "i", "ç", "c")
	return r.Replace(s)
}

// parseMonthName reads dates with a month name: "Oct-26", "Oct 2026",
// "October 2026", "janvier 2020", "2026-Oct", "Jan 31, 2024", "31 janv. 2024".
func parseMonthName(v interface{}) (time.Time, error) {
	s, err := asString(v, FormatMonthName)
	if err != nil {
		return time.Time{}, err
	}
	tokens := strings.FieldsFunc(stripAccents(strings.ToLower(s)), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	month, year, day := 0, 0, 1
	var nums []string
	for _, t := range tokens {
		if n, ok := monthNames[t]; ok && month == 0 {
			month = n
			continue
		}
		if _, err := strconv.Atoi(t); err == nil {
			nums = append(nums, t)
			continue
		}
		if t != "" {
			return time.Time{}, fmt.Errorf("parse %q as a month-name date", s)
		}
	}
	switch {
	case month == 0:
		return time.Time{}, fmt.Errorf("parse %q as a month-name date: no month name", s)
	case len(nums) == 1:
		if year, err = fullYear(nums[0]); err != nil {
			return time.Time{}, fmt.Errorf("parse %q as a month-name date", s)
		}
	case len(nums) == 2:
		// Day plus a 4-digit year, in either order.
		d, y := nums[0], nums[1]
		if len(d) == 4 {
			d, y = y, d
		}
		if len(y) != 4 || len(d) > 2 {
			return time.Time{}, fmt.Errorf("parse %q as a month-name date", s)
		}
		year, _ = strconv.Atoi(y)
		day, _ = strconv.Atoi(d)
	default:
		return time.Time{}, fmt.Errorf("parse %q as a month-name date", s)
	}
	return date(year, month, day)
}

func parseQuarter(v interface{}) (time.Time, error) {
	s, err := asString(v, FormatQuarter)
	if err != nil {
		return time.Time{}, err
	}
	m := reQuarter.FindStringSubmatch(s)
	if m == nil {
		return time.Time{}, fmt.Errorf("parse %q as a quarter (2024Q1)", s)
	}
	ys, qs := m[1], m[2]
	if ys == "" {
		ys, qs = m[4], m[3]
	}
	y, _ := strconv.Atoi(ys)
	q, _ := strconv.Atoi(qs)
	return date(y, 3*(q-1)+1, 1)
}

// parseFiscalYear reads Canadian government fiscal years ("2024-25",
// "2024/2025"), which start on April 1 of the first year.
func parseFiscalYear(v interface{}) (time.Time, error) {
	s, err := asString(v, FormatFiscalYear)
	if err != nil {
		return time.Time{}, err
	}
	m := reFiscal.FindStringSubmatch(s)
	if m == nil {
		return time.Time{}, fmt.Errorf("parse %q as a fiscal year (2024-25)", s)
	}
	y1, _ := strconv.Atoi(m[1])
	y2, _ := strconv.Atoi(m[2])
	if len(m[2]) == 2 {
		y2 += y1 / 100 * 100
		if y2 < y1 {
			y2 += 100
		}
	}
	if y2 != y1+1 {
		return time.Time{}, fmt.Errorf("parse %q as a fiscal year: years must be consecutive", s)
	}
	return date(y1, 4, 1)
}

// parseDateLoose reads YYYY-MM-DD, YYYY/MM/DD and YYYY.MM.DD.
func parseDateLoose(s string) (time.Time, error) {
	if t, err := time.Parse("2006-01-02", s); err == nil {
		return t, nil
	}
	if m := reYMDSep.FindStringSubmatch(s); m != nil {
		y, _ := strconv.Atoi(m[1])
		mo, _ := strconv.Atoi(m[2])
		d, _ := strconv.Atoi(m[3])
		return date(y, mo, d)
	}
	return time.Time{}, fmt.Errorf("parse %q as YYYY-MM-DD", s)
}

var (
	reGrouped     = regexp.MustCompile(`^-?\d{1,3}(,\d{3})+(\.\d+)?$`)
	reDecimalComa = regexp.MustCompile(`^-?\d+,\d+$`)
)

// ParseNumber reads numbers as government spreadsheets write them:
// "1,234.5", "1 234,5" (French), "12.5%", "$1,200". ok is false otherwise.
func ParseNumber(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "$")
	s = strings.TrimSuffix(strings.TrimSuffix(s, "%"), " ")
	s = strings.TrimSpace(strings.TrimSuffix(s, "$"))
	// French thousands separators: spaces, including non-breaking ones.
	s = strings.NewReplacer("\u00a0", "", "\u202f", "").Replace(s)
	if strings.Contains(s, " ") {
		if s2 := strings.ReplaceAll(s, " ", ""); allDigitsOrPunct(s2) {
			s = s2
		}
	}
	switch {
	case reGrouped.MatchString(s):
		s = strings.ReplaceAll(s, ",", "")
	case reDecimalComa.MatchString(s):
		s = strings.Replace(s, ",", ".", 1)
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}

func allDigitsOrPunct(s string) bool {
	for _, r := range s {
		if !(r >= '0' && r <= '9') && r != ',' && r != '.' && r != '-' {
			return false
		}
	}
	return s != ""
}

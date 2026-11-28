package declarative

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// Detection describes the row sets found in a sample response, so the query
// editor can offer them as choices instead of making users write paths.
type Detection struct {
	Format     string      `json:"format"` // json | csv
	Candidates []Candidate `json:"candidates"`
}

// Candidate is one set of rows: an array of objects, an array of rows, a
// group of parallel arrays, or CSV columns. Field paths are relative to List
// (List is "" for parallel arrays and CSV, whose field paths are absolute).
type Candidate struct {
	List       string              `json:"list"`
	Label      string              `json:"label"`
	Rows       int                 `json:"rows"`
	Fields     []DetectedField     `json:"fields"`
	Time       string              `json:"time,omitempty"`       // suggested timestamp field
	TimeFormat string              `json:"timeFormat,omitempty"` // its format
	Value      string              `json:"value,omitempty"`      // suggested value field
	Labels     []string            `json:"labels,omitempty"`     // suggested split-by fields
	Preview    []map[string]string `json:"preview"`              // first rows, field path -> value
}

// DetectedField is a field with its guessed kind: time, number, string,
// bool, or empty (only nulls in the sample).
type DetectedField struct {
	Path       string `json:"path"`
	Kind       string `json:"kind"`
	TimeFormat string `json:"timeFormat,omitempty"`
	Example    string `json:"example,omitempty"`
	// Note explains a doubtful guess, e.g. ambiguous day/month order.
	Note string `json:"note,omitempty"`
	// MaybeTime marks a field whose name suggests time but whose values no
	// format reads well enough.
	MaybeTime bool `json:"maybeTime,omitempty"`
	// Formats is the share of sampled values each time format reads (only
	// formats that read some); "auto" is the empty format.
	Formats map[string]float64 `json:"formats,omitempty"`
	// Misses holds a sampled value each partly-fitting format can't read.
	Misses map[string]string `json:"misses,omitempty"`
}

const (
	maxCandidates = 10
	maxSampleRows = 200
	previewRows   = 5
	maxDepth      = 6
	maxFields     = 50
)

// Detect finds candidate row sets in body. format is "json", "csv", or ""
// to try JSON then CSV.
func Detect(format string, body []byte) (*Detection, error) {
	switch format {
	case "csv":
		return detectCSV(body)
	case "json", "geojson":
		return detectJSON(body)
	case "":
		d, jerr := detectJSON(body)
		if jerr == nil {
			return d, nil
		}
		if d, err := detectCSV(body); err == nil {
			return d, nil
		}
		return nil, jerr
	}
	return nil, fmt.Errorf("unsupported format %q", format)
}

func detectJSON(body []byte) (*Detection, error) {
	var doc interface{}
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, fmt.Errorf("response is not valid JSON: %w", err)
	}
	var cands []Candidate
	walkJSON(doc, "", 0, &cands)
	if len(cands) == 0 {
		return nil, fmt.Errorf("no lists of records found in the response; the generic connector needs an array of objects, an array of rows, or parallel arrays")
	}
	return &Detection{Format: "json", Candidates: rank(cands)}, nil
}

func walkJSON(node interface{}, path string, depth int, out *[]Candidate) {
	if depth > maxDepth {
		return
	}
	switch n := node.(type) {
	case map[string]interface{}:
		if c, ok := parallelArrays(n, path); ok {
			*out = append(*out, c)
		}
		for _, k := range sortedKeys(n) {
			if !safeKey(k) {
				continue
			}
			switch n[k].(type) {
			case map[string]interface{}, []interface{}:
				walkJSON(n[k], joinKey(path, k), depth+1, out)
			}
		}
	case []interface{}:
		if len(n) == 0 {
			return
		}
		if c, ok := arrayCandidate(n, path); ok {
			*out = append(*out, c)
		}
		// Nested lists inside records (e.g. data[0].series[*]).
		if first, ok := n[0].(map[string]interface{}); ok {
			walkJSON(first, path+"[0]", depth+1, out)
		}
	}
}

// columns accumulates per-field values for sampled rows, in first-seen order.
type columns struct {
	order []string
	vals  map[string][]interface{}
	rows  int
}

func newColumns() *columns { return &columns{vals: map[string][]interface{}{}} }

// addRow appends one row given as ordered (path, value) pairs.
func (c *columns) addRow(keys []string, vals []interface{}) {
	for i, k := range keys {
		col, ok := c.vals[k]
		if !ok {
			if len(c.order) >= maxFields {
				continue
			}
			c.order = append(c.order, k)
			col = make([]interface{}, c.rows) // nulls for earlier rows
		}
		c.vals[k] = append(col, vals[i])
	}
	c.rows++
	for _, k := range c.order {
		if len(c.vals[k]) < c.rows {
			c.vals[k] = append(c.vals[k], nil)
		}
	}
}

// bookkeeping fields are row numbers and search columns that APIs (CKAN's
// datastore) add to records; they are never the value to chart.
var bookkeeping = map[string]bool{"_id": true, "_full_text": true, "_rank": true}

func (c *columns) candidate(list, label string, rows int) (Candidate, bool) {
	if len(c.order) == 0 {
		return Candidate{}, false
	}
	cand := Candidate{List: list, Label: label, Rows: rows}
	for _, k := range c.order {
		f := classify(k, c.vals[k])
		cand.Fields = append(cand.Fields, f)
		if f.Kind == "time" && cand.Time == "" {
			cand.Time, cand.TimeFormat = f.Path, f.TimeFormat
		}
	}
	for _, f := range cand.Fields {
		if f.Kind == "number" && f.Path != cand.Time && !bookkeeping[f.Path] {
			cand.Value = f.Path
			break
		}
	}
	cand.Labels = suggestLabels(c, cand)
	for i := 0; i < c.rows && i < previewRows; i++ {
		row := make(map[string]string, len(c.order))
		for _, k := range c.order {
			if v := c.vals[k][i]; v != nil {
				row[k] = display(v)
			}
		}
		cand.Preview = append(cand.Preview, row)
	}
	return cand, true
}

func arrayCandidate(arr []interface{}, path string) (Candidate, bool) {
	sample := arr
	if len(sample) > maxSampleRows {
		sample = sample[:maxSampleRows]
	}
	objects, tuples := 0, 0
	for _, el := range sample {
		switch el.(type) {
		case map[string]interface{}:
			objects++
		case []interface{}:
			tuples++
		}
	}
	list := path + "[*]"
	label := path
	if label == "" {
		label = "top-level list"
	}
	cols := newColumns()
	switch {
	case objects*2 > len(sample):
		for _, el := range sample {
			m, _ := el.(map[string]interface{})
			var keys []string
			var vals []interface{}
			flatten(m, "", 0, &keys, &vals)
			cols.addRow(keys, vals)
		}
		return cols.candidate(list, label+" (records)", len(arr))
	case tuples*2 > len(sample):
		for _, el := range sample {
			row, _ := el.([]interface{})
			var keys []string
			var vals []interface{}
			for i, v := range row {
				if i >= 20 {
					break
				}
				if isScalar(v) {
					keys = append(keys, fmt.Sprintf("[%d]", i))
					vals = append(vals, v)
				}
			}
			cols.addRow(keys, vals)
		}
		return cols.candidate(list, label+" (rows)", len(arr))
	}
	return Candidate{}, false
}

// parallelArrays finds two or more equal-length arrays of scalars under one
// object (e.g. Open-Meteo's daily.time[] and daily.temperature_2m_max[]).
func parallelArrays(m map[string]interface{}, path string) (Candidate, bool) {
	byLen := map[int][]string{}
	for _, k := range sortedKeys(m) {
		arr, ok := m[k].([]interface{})
		if !ok || len(arr) == 0 || !safeKey(k) {
			continue
		}
		scalars := true
		for _, v := range arr {
			if !isScalar(v) {
				scalars = false
				break
			}
		}
		if scalars {
			byLen[len(arr)] = append(byLen[len(arr)], k)
		}
	}
	best := -1
	for n, keys := range byLen {
		if len(keys) >= 2 && (best < 0 || len(keys) > len(byLen[best]) || (len(keys) == len(byLen[best]) && n > best)) {
			best = n
		}
	}
	if best < 0 {
		return Candidate{}, false
	}
	keys := byLen[best]
	cols := newColumns()
	rows := best
	if rows > maxSampleRows {
		rows = maxSampleRows
	}
	for i := 0; i < rows; i++ {
		ks := make([]string, len(keys))
		vs := make([]interface{}, len(keys))
		for j, k := range keys {
			ks[j] = joinKey(path, k) + "[*]"
			vs[j] = m[k].([]interface{})[i]
		}
		cols.addRow(ks, vs)
	}
	label := path
	if label == "" {
		label = "top level"
	}
	return cols.candidate("", label+" (parallel arrays)", best)
}

func detectCSV(body []byte) (*Detection, error) {
	r := csv.NewReader(bytes.NewReader(body))
	r.FieldsPerRecord = -1
	records, err := r.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("response is not valid CSV: %w", err)
	}
	if len(records) < 2 {
		return nil, fmt.Errorf("CSV response has no data rows")
	}
	header, rows := records[0], records[1:]
	if len(header) < 2 {
		return nil, fmt.Errorf("CSV response needs at least two columns (time and value)")
	}
	if len(rows) > maxSampleRows {
		rows = rows[:maxSampleRows]
	}
	cols := newColumns()
	for _, row := range rows {
		keys := make([]string, 0, len(header))
		vals := make([]interface{}, 0, len(header))
		for j, h := range header {
			keys = append(keys, strings.TrimSpace(h))
			if j < len(row) && row[j] != "" {
				vals = append(vals, row[j])
			} else {
				vals = append(vals, nil)
			}
		}
		cols.addRow(keys, vals)
	}
	cand, _ := cols.candidate("", "CSV columns", len(records)-1)
	return &Detection{Format: "csv", Candidates: []Candidate{cand}}, nil
}

// timeMatch is the share of sampled values that must parse for a field to
// be offered as time (or number): a stray header or note row shouldn't hide it.
const timeMatch = 0.9

// stringTimeFormats are tried on text fields in order; the first that reads
// timeMatch of the values wins. dmy/mdy are handled together (ambiguity).
var stringTimeFormats = []string{"date-iso", "date", FormatYearMonth, FormatQuarter, FormatFiscalYear, FormatMonthName}

// hintedTimeFormats are only tried when the field name suggests time, since
// IDs and counts look like them (20240131, 2024, 202401).
var hintedTimeFormats = []string{FormatYMDCompact, "yyyyMMddHH", "year", FormatYearMonth}

// ratioFormats are reported per field so the editor can say whether a chosen
// format fits ("auto" stands for the empty format).
var ratioFormats = []string{"auto", "date-iso", "date", FormatYearMonth, FormatYMDCompact, FormatDMY, FormatMDY,
	FormatMonthName, FormatQuarter, FormatFiscalYear, "yyyyMMddHH", "year", "epoch", "epoch-ms"}

// classify guesses a field's kind from sampled values and its name.
func classify(path string, vals []interface{}) (f DetectedField) {
	f = DetectedField{Path: path, Kind: "empty"}
	var nonNil []interface{}
	for _, v := range vals {
		if v != nil {
			nonNil = append(nonNil, v)
		}
	}
	if len(nonNil) == 0 {
		return f
	}
	f.Example = display(nonNil[0])
	if len(f.Example) > 40 {
		f.Example = f.Example[:40] + "…"
	}
	hint := timeHint(path)
	// Named result: runs after every return below.
	defer func() { f.MaybeTime = hint && f.Kind != "time" }()

	ratios := map[string]float64{}
	for _, tf := range ratioFormats {
		format := tf
		if tf == "auto" {
			format = ""
		}
		r, miss := matchRatio(nonNil, format)
		if r > 0 {
			ratios[tf] = math.Round(r*100) / 100
		}
		if r > 0 && r < 1 && miss != "" {
			if f.Misses == nil {
				f.Misses = map[string]string{}
			}
			f.Misses[tf] = miss
		}
	}
	if len(ratios) > 0 {
		f.Formats = ratios
	}
	fits := func(tf string) bool { return ratios[tf] >= timeMatch }

	allNum, allBool := true, true
	for _, v := range nonNil {
		switch v.(type) {
		case float64:
			allBool = false
		case bool:
			allNum = false
		default:
			allNum, allBool = false, false
		}
	}
	setTime := func(tf string) DetectedField {
		f.Kind, f.TimeFormat = "time", tf
		return f
	}

	switch {
	case allBool:
		f.Kind = "bool"
		return f
	case allNum:
		switch {
		case allIn(nonNil, 1e11, 1e13):
			return setTime("epoch-ms")
		case hint && allIn(nonNil, 1e8, 1e10):
			return setTime("epoch")
		case hint && fits("year"):
			return setTime("year")
		case hint && fits(FormatYearMonth):
			return setTime(FormatYearMonth)
		case hint && fits(FormatYMDCompact):
			return setTime(FormatYMDCompact)
		case hint && (fits(FormatDMY) || fits(FormatMDY)):
			return f.dayMonth(path, ratios)
		}
		f.Kind = "number"
		return f
	}

	if fiscalHint(path) && fits(FormatFiscalYear) {
		return setTime(FormatFiscalYear)
	}
	for _, tf := range stringTimeFormats {
		if fits(tf) {
			return setTime(tf)
		}
	}
	if fits(FormatDMY) || fits(FormatMDY) {
		return f.dayMonth(path, ratios)
	}
	if hint {
		for _, tf := range hintedTimeFormats {
			if fits(tf) {
				return setTime(tf)
			}
		}
	}
	numeric := 0
	for _, v := range nonNil {
		if _, err := toFloat(v); err == nil {
			numeric++
		}
	}
	if float64(numeric) >= timeMatch*float64(len(nonNil)) {
		f.Kind = "number"
	} else {
		f.Kind = "string"
	}
	return f
}

// dayMonth picks between day-first and month-first dates. When both read the
// sample (no day above 12), day-first is assumed and the field says so.
func (f DetectedField) dayMonth(path string, ratios map[string]float64) DetectedField {
	f.Kind = "time"
	d, m := ratios[FormatDMY] >= timeMatch, ratios[FormatMDY] >= timeMatch
	switch {
	case d && m:
		f.TimeFormat = FormatDMY
		lower := strings.ToLower(path)
		if strings.Contains(lower, "mm/dd") || strings.Contains(lower, "mdy") {
			f.TimeFormat = FormatMDY
		}
		f.Note = "day/month order is ambiguous in the sample; check the time format"
	case d:
		f.TimeFormat = FormatDMY
	default:
		f.TimeFormat = FormatMDY
	}
	return f
}

// matchRatio is the share of vals that parse in format, plus a value that doesn't.
func matchRatio(vals []interface{}, format string) (float64, string) {
	ok, miss := 0, ""
	for _, v := range vals {
		if _, err := ParseTimestamp(v, format); err == nil {
			ok++
		} else if miss == "" {
			miss = display(v)
			if len(miss) > 40 {
				miss = miss[:40] + "…"
			}
		}
	}
	return float64(ok) / float64(len(vals)), miss
}

// timeWords mark a field name as time-like (accents removed, lowercase).
var timeWords = []string{"time", "date", "period", "year", "month", "hour", "week", "quarter", "fiscal",
	"annee", "mois", "jour", "trimestre", "periode", "semaine", "exercice", "heure"}

func timeHint(path string) bool {
	name := path
	if i := strings.LastIndex(name, "."); i >= 0 {
		name = name[i+1:]
	}
	if i := strings.Index(name, "["); i >= 0 {
		name = name[:i]
	}
	lower := stripAccents(strings.ToLower(name))
	for _, w := range timeWords {
		if strings.Contains(lower, w) {
			return true
		}
	}
	switch lower {
	case "ts", "t", "day", "ym", "yyyymm", "mo", "yr", "fy", "an", "qtr", "dt":
		return true
	}
	return strings.HasSuffix(lower, "_at") || strings.HasSuffix(name, "At")
}

func fiscalHint(path string) bool {
	lower := stripAccents(strings.ToLower(path))
	return strings.Contains(lower, "fiscal") || strings.Contains(lower, "exercice") || lower == "fy"
}

func allIn(vals []interface{}, lo, hi float64) bool {
	for _, v := range vals {
		if f := v.(float64); f < lo || f >= hi {
			return false
		}
	}
	return true
}

// suggestLabels proposes a split-by field when timestamps repeat (several
// series interleaved in one list): the first text field with a handful of
// distinct values.
func suggestLabels(c *columns, cand Candidate) []string {
	if cand.Time == "" || c.rows < 2 {
		return nil
	}
	if distinct(c.vals[cand.Time]) == c.rows {
		return nil
	}
	for _, f := range cand.Fields {
		if f.Kind != "string" {
			continue
		}
		if n := distinct(c.vals[f.Path]); n >= 2 && n <= 20 && n*2 <= c.rows {
			return []string{f.Path}
		}
	}
	return nil
}

func distinct(vals []interface{}) int {
	seen := map[string]bool{}
	for _, v := range vals {
		if v != nil {
			seen[display(v)] = true
		}
	}
	return len(seen)
}

// rank puts candidates with both a time and a value field first, then
// larger ones, and keeps the top maxCandidates.
func rank(c []Candidate) []Candidate {
	score := func(x Candidate) int {
		s := 0
		if x.Value != "" {
			s++
			if x.Time != "" {
				s += 2
			}
		}
		return s
	}
	sort.SliceStable(c, func(i, j int) bool {
		if si, sj := score(c[i]), score(c[j]); si != sj {
			return si > sj
		}
		return c[i].Rows > c[j].Rows
	})
	if len(c) > maxCandidates {
		c = c[:maxCandidates]
	}
	return c
}

// flatten turns nested objects into dotted paths (arrays are skipped).
func flatten(m map[string]interface{}, prefix string, depth int, keys *[]string, vals *[]interface{}) {
	for _, k := range sortedKeys(m) {
		if !safeKey(k) {
			continue
		}
		p := joinKey(prefix, k)
		switch v := m[k].(type) {
		case map[string]interface{}:
			if depth < 3 {
				flatten(v, p, depth+1, keys, vals)
			}
		case []interface{}:
		default:
			*keys = append(*keys, p)
			*vals = append(*vals, v)
		}
	}
}

func isScalar(v interface{}) bool {
	switch v.(type) {
	case map[string]interface{}, []interface{}:
		return false
	}
	return true
}

// safeKey reports whether k can appear in an extraction path segment.
func safeKey(k string) bool { return k != "" && !strings.ContainsAny(k, ".[]") }

func joinKey(path, k string) string {
	if path == "" {
		return k
	}
	return path + "." + k
}

func sortedKeys(m map[string]interface{}) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func display(v interface{}) string {
	if f, ok := v.(float64); ok {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	return fmt.Sprint(v)
}

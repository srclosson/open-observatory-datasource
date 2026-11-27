package declarative

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data"
)

// NormalizeJSON builds data frames from an already-decoded JSON document
// using the spec's extraction paths.
func NormalizeJSON(spec *Spec, doc interface{}) ([]*data.Frame, error) {
	if err := checkSpec(spec); err != nil {
		return nil, err
	}
	switch spec.Response.Format {
	case "", "json", "geojson":
		return normalizeRows(spec, doc)
	case "csv":
		return nil, fmt.Errorf("format \"csv\" requires raw bytes; use NormalizeCSV")
	default:
		return nil, fmt.Errorf("unsupported response format %q", spec.Response.Format)
	}
}

// checkSpec guards the normalization entry points against specs that cannot
// be normalized (missing extraction paths).
func checkSpec(spec *Spec) error {
	if spec == nil {
		return fmt.Errorf("spec is nil")
	}
	if spec.Response.Timestamp.Path == "" || spec.Response.Value.Path == "" {
		return fmt.Errorf("response.timestamp.path and response.value.path are required")
	}
	return nil
}

// normalizeRows extracts parallel rows of timestamps, values, and labels from
// doc and groups them into one frame per distinct label combination.
func normalizeRows(spec *Spec, doc interface{}) ([]*data.Frame, error) {
	// With a list path, every extraction path resolves against each row
	// object: list "items[*]" + value "views" reads "items[*].views", giving
	// one entry per row (null where a row lacks the field).
	prefix := ""
	if spec.Response.List != "" {
		rows, err := extractRows(doc, spec.Response.List)
		if err != nil {
			return nil, fmt.Errorf("list path %q: %w", spec.Response.List, err)
		}
		if len(rows) == 0 {
			return nil, fmt.Errorf("list path %q matched no elements", spec.Response.List)
		}
		prefix = spec.Response.List + "."
	}

	timeVals, err := extractRows(doc, prefix+spec.Response.Timestamp.Path)
	if err != nil {
		return nil, fmt.Errorf("timestamp: %w", err)
	}
	valueVals, err := extractRows(doc, prefix+spec.Response.Value.Path)
	if err != nil {
		return nil, fmt.Errorf("value: %w", err)
	}
	if len(timeVals) != len(valueVals) {
		return nil, fmt.Errorf("timestamp and value paths must align: %d vs %d rows", len(timeVals), len(valueVals))
	}
	n := len(valueVals)
	if n == 0 {
		return nil, fmt.Errorf("extraction paths match no rows")
	}

	labelNames := make([]string, 0, len(spec.Response.Labels))
	for name := range spec.Response.Labels {
		labelNames = append(labelNames, name)
	}
	sort.Strings(labelNames)

	labelVals := make([][]interface{}, len(labelNames))
	for i, name := range labelNames {
		vals, err := extractRows(doc, prefix+spec.Response.Labels[name].Path)
		if err != nil {
			return nil, fmt.Errorf("label %q: %w", name, err)
		}
		if len(vals) != n {
			return nil, fmt.Errorf("label %q and value paths must align: %d vs %d rows", name, len(vals), n)
		}
		labelVals[i] = vals
	}

	// Group row indices by their label combination, keeping first-seen order.
	groups := map[string][]int{}
	firstSeen := map[string]int{}
	for i := 0; i < n; i++ {
		key := make([]string, len(labelVals))
		for j := range labelVals {
			key[j] = fmt.Sprintf("%v", labelVals[j][i])
		}
		k := strings.Join(key, "\x00")
		if _, ok := firstSeen[k]; !ok {
			firstSeen[k] = i
		}
		groups[k] = append(groups[k], i)
	}
	keys := make([]string, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(a, b int) bool { return firstSeen[keys[a]] < firstSeen[keys[b]] })

	frames := make([]*data.Frame, 0, len(keys))
	for _, k := range keys {
		idxs := groups[k]

		times := make([]*time.Time, 0, len(idxs))
		for _, i := range idxs {
			raw := timeVals[i]
			if raw == nil {
				times = append(times, nil)
				continue
			}
			t, err := ParseTimestamp(raw, spec.Response.Timestamp.Format)
			if err != nil {
				return nil, fmt.Errorf("timestamp %v: %w", raw, err)
			}
			tt := t
			times = append(times, &tt)
		}

		vals := make([]interface{}, 0, len(idxs))
		for _, i := range idxs {
			vals = append(vals, valueVals[i])
		}

		labels := data.Labels{}
		for j, name := range labelNames {
			labels[name] = fmt.Sprintf("%v", labelVals[j][idxs[0]])
		}

		frames = append(frames, data.NewFrame(spec.Name,
			data.NewField("Time", labels, times),
			data.NewField("Value", labels, coerceValues(vals)),
		))
	}
	return frames, nil
}

// coerceValues picks the field type for a group of raw values: a numeric
// slice when every non-nil value is numeric, otherwise a string slice.
func coerceValues(vals []interface{}) interface{} {
	nums := make([]*float64, 0, len(vals))
	strs := make([]*string, 0, len(vals))
	numeric := true
	for _, v := range vals {
		if v == nil {
			nums = append(nums, nil)
			strs = append(strs, nil)
			continue
		}
		if f, err := toFloat(v); err == nil {
			nums = append(nums, &f)
			continue
		}
		numeric = false
		s := fmt.Sprintf("%v", v)
		strs = append(strs, &s)
	}
	if numeric {
		return nums
	}
	return strs
}

// extractRows walks an extraction path (the same key / key[N] / key[*]
// grammar Validate checks via parsePath) over doc, returning one value per
// row. [*] expands each array element into its own row. A null, or a key
// absent from only some rows, yields a null row; a key absent from every
// object it was looked up in is an error naming the keys that are present,
// so a typo'd path fails loudly instead of producing an all-null frame.
func extractRows(doc interface{}, path string) ([]interface{}, error) {
	segs, err := parsePath(path)
	if err != nil {
		return nil, err
	}
	nodes := []interface{}{doc}
	for _, seg := range segs {
		if seg.key != "" {
			next := make([]interface{}, 0, len(nodes))
			var firstObj map[string]interface{}
			found := false
			for _, node := range nodes {
				if node == nil {
					next = append(next, nil)
					continue
				}
				obj, ok := node.(map[string]interface{})
				if !ok {
					return nil, fmt.Errorf("path %q: %s is not an object, cannot take key %q", path, describe(node), seg.key)
				}
				if firstObj == nil {
					firstObj = obj
				}
				v, ok := obj[seg.key]
				found = found || ok
				next = append(next, v)
			}
			if firstObj != nil && !found {
				return nil, fmt.Errorf("path %q: key %q not found; keys present at this node: %s", path, seg.key, keysOf(firstObj))
			}
			nodes = next
		}
		if seg.star || seg.idx >= 0 {
			next := make([]interface{}, 0, len(nodes))
			for _, node := range nodes {
				if node == nil {
					next = append(next, nil)
					continue
				}
				arr, ok := node.([]interface{})
				if !ok {
					return nil, fmt.Errorf("path %q: %s is not an array, cannot index it", path, describe(node))
				}
				if seg.star {
					next = append(next, arr...)
					continue
				}
				if seg.idx >= len(arr) {
					return nil, fmt.Errorf("path %q: index %d out of range (length %d)", path, seg.idx, len(arr))
				}
				next = append(next, arr[seg.idx])
			}
			nodes = next
		}
	}
	return nodes, nil
}

// NormalizeCSV builds a data frame from raw CSV bytes: the first record is a
// header, and the columns named by the spec's timestamp and value paths are
// extracted row by row.
func NormalizeCSV(spec *Spec, b []byte) ([]*data.Frame, error) {
	if err := checkSpec(spec); err != nil {
		return nil, err
	}

	r := csv.NewReader(bytes.NewReader(b))
	r.FieldsPerRecord = -1
	records, err := r.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("parsing csv: %w", err)
	}
	if len(records) < 2 {
		return nil, fmt.Errorf("csv document has no data rows")
	}

	header, rows := records[0], records[1:]
	tsCol, err := colIndex(header, spec.Response.Timestamp.Path)
	if err != nil {
		return nil, fmt.Errorf("timestamp: %w", err)
	}
	valCol, err := colIndex(header, spec.Response.Value.Path)
	if err != nil {
		return nil, fmt.Errorf("value: %w", err)
	}

	n := len(rows)
	times := make([]*time.Time, 0, n)
	vals := make([]interface{}, 0, n)
	for i, row := range rows {
		if tsCol < len(row) && row[tsCol] != "" {
			t, err := ParseTimestamp(row[tsCol], spec.Response.Timestamp.Format)
			if err != nil {
				return nil, fmt.Errorf("csv row %d: %w", i+2, err)
			}
			tt := t
			times = append(times, &tt)
		} else {
			times = append(times, nil)
		}

		var v interface{}
		if valCol < len(row) && row[valCol] != "" {
			if f, err := strconv.ParseFloat(row[valCol], 64); err == nil {
				v = f
			} else {
				v = row[valCol]
			}
		}
		vals = append(vals, v)
	}

	frame := data.NewFrame("default",
		data.NewField("Time", nil, times),
		data.NewField("Value", nil, coerceValues(vals)),
	)
	return []*data.Frame{frame}, nil
}

func colIndex(header []string, name string) (int, error) {
	for i, h := range header {
		if strings.TrimSpace(h) == name {
			return i, nil
		}
	}
	return -1, fmt.Errorf("column %q not found in header", name)
}

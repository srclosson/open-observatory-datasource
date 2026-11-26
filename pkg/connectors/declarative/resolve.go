package declarative

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Resolve extracts values from a decoded document (map[string]interface{}
// and []interface{}) following a dotted path. Segments are key or key[idx],
// where idx is a non-negative int or *. A * segment maps each array element
// through the rest of the path and concatenates the results.
func Resolve(doc interface{}, path string) ([]interface{}, error) {
	segments, err := parsePath(path)
	if err != nil {
		return nil, err
	}
	return walk(doc, segments, path)
}

type segment struct {
	key  string
	idx  int // -1 when the segment has no index
	star bool
}

func parsePath(path string) ([]segment, error) {
	if path == "" {
		return nil, fmt.Errorf("empty extraction path")
	}
	segs := make([]segment, 0, strings.Count(path, ".")+1)
	for _, part := range strings.Split(path, ".") {
		seg, err := parseSegment(part)
		if err != nil {
			return nil, fmt.Errorf("bad extraction path %q: %v", path, err)
		}
		segs = append(segs, seg)
	}
	return segs, nil
}

func parseSegment(part string) (segment, error) {
	seg := segment{idx: -1}
	i := strings.IndexByte(part, '[')
	if i < 0 {
		if part == "" {
			return seg, fmt.Errorf("empty segment")
		}
		seg.key = part
		return seg, nil
	}
	if i > 0 {
		seg.key = part[:i]
	}
	rest := part[i:]
	if !strings.HasSuffix(rest, "]") {
		return segment{}, fmt.Errorf("unterminated index in %q", part)
	}
	inner := rest[1 : len(rest)-1]
	if strings.ContainsAny(inner, "[]") {
		return segment{}, fmt.Errorf("nested or multiple indexes in %q", part)
	}
	switch inner {
	case "*":
		seg.star = true
		return seg, nil
	}
	n, err := strconv.Atoi(inner)
	if err != nil || n < 0 {
		return segment{}, fmt.Errorf("index must be a non-negative integer or *, got %q", inner)
	}
	seg.idx = n
	return seg, nil
}

func walk(node interface{}, segs []segment, path string) ([]interface{}, error) {
	if len(segs) == 0 {
		return []interface{}{node}, nil
	}
	seg := segs[0]

	if seg.key == "" {
		arr, ok := node.([]interface{})
		if !ok {
			return nil, fmt.Errorf("path %q: %s is not an array, cannot index it", path, describe(node))
		}
		if seg.star {
			out := []interface{}{}
			for i, el := range arr {
				res, err := walk(el, segs[1:], path)
				if err != nil {
					return nil, fmt.Errorf("element %d: %v", i, err)
				}
				out = append(out, res...)
			}
			return out, nil
		}
		if seg.idx >= len(arr) {
			return nil, fmt.Errorf("path %q: index %d out of range (length %d)", path, seg.idx, len(arr))
		}
		return walk(arr[seg.idx], segs[1:], path)
	}

	m, ok := node.(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("path %q: %s is not an object, cannot take key %q", path, describe(node), seg.key)
	}
	v, found := m[seg.key]
	if !found {
		return nil, fmt.Errorf("path %q: key %q not found; keys present at this node: %s", path, seg.key, keysOf(m))
	}
	if seg.idx < 0 && !seg.star {
		return walk(v, segs[1:], path)
	}

	arr, ok := v.([]interface{})
	if !ok {
		return nil, fmt.Errorf("path %q: %q is not an array, expected one for %s index", path, seg.key, indexLabel(seg))
	}
	if seg.star {
		out := []interface{}{}
		for i, el := range arr {
			res, err := walk(el, segs[1:], path)
			if err != nil {
				return nil, fmt.Errorf("%s[%d]: %v", seg.key, i, err)
			}
			out = append(out, res...)
		}
		return out, nil
	}
	if seg.idx >= len(arr) {
		return nil, fmt.Errorf("path %q: index %d out of range for %q (length %d)", path, seg.idx, seg.key, len(arr))
	}
	return walk(arr[seg.idx], segs[1:], path)
}

func indexLabel(seg segment) string {
	if seg.star {
		return "the *"
	}
	return fmt.Sprintf("the %d", seg.idx)
}

func keysOf(m map[string]interface{}) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return strings.Join(keys, ", ")
}

func describe(node interface{}) string {
	switch node.(type) {
	case map[string]interface{}:
		return "an object"
	case []interface{}:
		return "an array"
	case string:
		return "a string"
	case float64:
		return "a number"
	case nil:
		return "null"
	default:
		return fmt.Sprintf("%T", node)
	}
}

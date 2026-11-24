package connectors

import (
	"errors"
	"fmt"
	"strings"

	"github.com/tidwall/gjson"
)

// Extractor implements the dotted-path extraction syntax.
type Extractor struct {
	// ListPath is the dotted path to the array of items to iterate over (e.g., "items[*]").
	ListPath string
	// TimestampPath is the dotted path to the timestamp field within each item (e.g., "ts").
	TimestampPath string
	// ValuePath is the dotted path to the value field within each item (e.g., "val").
	ValuePath string
	// LabelPaths maps label keys to dotted paths for extracting label values (e.g., {"country": "loc.country"}).
	LabelPaths map[string]string
}

// Extract performs the extraction logic on a JSON input.
// It supports the dotted-path notation and array iteration.
func (e *Extractor) Extract(jsonContent []byte) ([]map[string]interface{}, error) {
	result := gjson.ParseBytes(jsonContent)
	if !result.Exists() {
		return nil, errors.New("invalid json content")
	}

	// Handle array iteration if ListPath contains [*]
	if strings.Contains(e.ListPath, "[*]") {
		return e.extractFromList(result)
	}

	// Otherwise, it's a single object
	item, err := e.extractSingle(result)
	if err != nil {
		return nil, err
	}
	return []map[string]interface{}{item}, nil
}

func (e *Extractor) extractFromList(result gjson.Result) ([]map[string]interface{}, error) {
	// Simplified array extraction for the first level
	// In a real implementation, this would handle nested arrays and complex paths
	listKey := strings.ReplaceAll(e.ListPath, "[*]", "")
	list := result.Get(listKey)
	if !list.IsArray() {
		return nil, fmt.Errorf("path %s is not an array", listKey)
	}

	var items []map[string]interface{}
	for _, item := range list.Array() {
		itemMap, err := e.extractSingle(item)
		if err != nil {
			continue // Skip invalid items
		}
		items = append(items, itemMap)
	}
	return items, nil
}

func (e *Extractor) extractSingle(item gjson.Result) (map[string]interface{}, error) {
	extracted := make(map[string]interface{})

	// Extract Timestamp
	if e.TimestampPath != "" {
		ts := item.Get(e.TimestampPath).String()
		if ts != "" {
			extracted["_timestamp"] = ts
		}
	}

	// Extract Value
	if e.ValuePath != "" {
		val := item.Get(e.ValuePath)
		if val.Exists() {
			extracted["_value"] = val.Value()
		}
	}

	// Extract Labels
	for key, path := range e.LabelPaths {
		labelVal := item.Get(path)
		if labelVal.Exists() {
			extracted[key] = labelVal.String()
		}
	}

	if _, ok := extracted["_timestamp"]; !ok {
		return nil, errors.New("timestamp path not found")
	}

	return extracted, nil
}
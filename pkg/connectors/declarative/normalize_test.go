package declarative_test

import (
	"encoding/json"
	"testing"

	"github.com/srclosson/open-observatory-datasource/pkg/connectors/declarative"
	"github.com/stretchr/testify/require"
)

func TestNormalizeJSONEmptySpec(t *testing.T) {
	doc := map[string]interface{}{"t": "2026-01-01T00:00:00Z", "v": 1.0}

	_, err := declarative.NormalizeJSON(&declarative.Spec{}, doc)
	require.Error(t, err)
}

func TestNormalizeParallelArraysWithNulls(t *testing.T) {
	var doc interface{}
	err := json.Unmarshal([]byte(`{"daily": {"time": ["2026-01-01","2026-01-02","2026-01-03"],
		"temperature_2m_max": [8.5, null, 9.1]}}`), &doc)
	require.NoError(t, err)

	spec := &declarative.Spec{
		ID:      "test-nulls",
		BaseURL: "http://example.com",
		Response: declarative.ResponseSpec{
			Format:    "json",
			Timestamp: declarative.FieldSpec{Path: "daily.time[*]"},
			Value:     declarative.FieldSpec{Path: "daily.temperature_2m_max[*]"},
		},
	}

	frames, err := declarative.NormalizeJSON(spec, doc)
	require.NoError(t, err)
	require.Len(t, frames, 1)
	f := frames[0]
	require.NotNil(t, f.Fields[1])
	require.True(t, f.Fields[1].NilAt(1))
}

func TestNormalizeGroupedByLabels(t *testing.T) {
	// usgs-shaped: features[*].properties.mag with a labels entry source_name:
	// path features[*].properties.place -> 2 distinct places -> 2 frames
	dataStr := `{"features": [{"properties": {"time": 1767225600000, "place": "A", "mag": 1}}, {"properties": {"time": 1767312000000, "place": "B", "mag": 2}}]}`
	var doc interface{}
	err := json.Unmarshal([]byte(dataStr), &doc)
	require.NoError(t, err)

	spec := &declarative.Spec{
		ID:      "test-grouped",
		BaseURL: "http://example.com",
		Response: declarative.ResponseSpec{
			Format:    "geojson",
			Timestamp: declarative.FieldSpec{Path: "features[*].properties.time", Format: "epoch-ms"},
			Value:     declarative.FieldSpec{Path: "features[*].properties.mag"},
			Labels: map[string]declarative.FieldSpec{
				"place": {Path: "features[*].properties.place"},
			},
		},
	}

	frames, err := declarative.NormalizeJSON(spec, doc)
	require.NoError(t, err)
	require.Len(t, frames, 2)
}

func TestNormalizeJSONNumericIndexRows(t *testing.T) {
	var doc interface{}
	require.NoError(t, json.Unmarshal([]byte(`{"values": [[1767225600, 7], [1767312000, 8]]}`), &doc))

	spec := &declarative.Spec{
		ID:      "test-numeric-index",
		BaseURL: "http://example.com",
		Response: declarative.ResponseSpec{
			Format:    "json",
			List:      "values[*]",
			Timestamp: declarative.FieldSpec{Path: "[0]", Format: "epoch"},
			Value:     declarative.FieldSpec{Path: "[1]"},
		},
	}

	frames, err := declarative.NormalizeJSON(spec, doc)
	require.NoError(t, err)
	require.Len(t, frames, 1)
	v0, err := frames[0].Fields[1].FloatAt(0)
	require.NoError(t, err)
	require.Equal(t, float64(7), v0)
	v1, err := frames[0].Fields[1].FloatAt(1)
	require.NoError(t, err)
	require.Equal(t, float64(8), v1)
}

func TestNormalizeCSVEmpty(t *testing.T) {
	spec := &declarative.Spec{ID: "test", BaseURL: "http://example.com", Response: declarative.ResponseSpec{Format: "csv", Timestamp: declarative.FieldSpec{Path: "t"}, Value: declarative.FieldSpec{Path: "v"}}}
	_, err := declarative.NormalizeCSV(spec, []byte(""))
	require.Error(t, err)
}

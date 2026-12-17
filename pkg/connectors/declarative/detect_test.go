package declarative_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/srclosson/open-observatory-datasource/pkg/connectors/declarative"
)

func detect(t *testing.T, format, body string) *declarative.Detection {
	t.Helper()
	d, err := declarative.Detect(format, []byte(body))
	require.NoError(t, err)
	require.NotEmpty(t, d.Candidates)
	return d
}

func TestDetectParallelArrays(t *testing.T) {
	d := detect(t, "", `{"latitude": 48.8, "daily_units": {"time": "iso8601"},
		"daily": {"time": ["2026-01-01", "2026-01-02"], "temperature_2m_max": [8.5, null]}}`)
	c := d.Candidates[0]
	assert.Equal(t, "json", d.Format)
	assert.Equal(t, "", c.List)
	assert.Equal(t, 2, c.Rows)
	assert.Equal(t, "daily.time[*]", c.Time)
	assert.Equal(t, "date", c.TimeFormat)
	assert.Equal(t, "daily.temperature_2m_max[*]", c.Value)
	assert.Equal(t, "8.5", c.Preview[0]["daily.temperature_2m_max[*]"])
}

func TestDetectRecordsWithCompactTimestamps(t *testing.T) {
	d := detect(t, "json", `{"items": [
		{"project": "en.wikipedia", "article": "Grafana", "timestamp": "2026010100", "views": 120},
		{"project": "en.wikipedia", "article": "Grafana", "timestamp": "2026010200", "views": 98}]}`)
	c := d.Candidates[0]
	assert.Equal(t, "items[*]", c.List)
	assert.Equal(t, "timestamp", c.Time)
	assert.Equal(t, "yyyyMMddHH", c.TimeFormat)
	assert.Equal(t, "views", c.Value)
	require.Len(t, c.Preview, 2)
	assert.Equal(t, "98", c.Preview[1]["views"])
	kinds := map[string]string{}
	for _, f := range c.Fields {
		kinds[f.Path] = f.Kind
	}
	assert.Equal(t, "string", kinds["article"])
}

func TestDetectRootRowsWithEpochMillis(t *testing.T) {
	c := detect(t, "", `[[1767225600000, 7], [1767312000000, 8.5]]`).Candidates[0]
	assert.Equal(t, "[*]", c.List)
	assert.Equal(t, "[0]", c.Time)
	assert.Equal(t, "epoch-ms", c.TimeFormat)
	assert.Equal(t, "[1]", c.Value)
}

func TestDetectFlattensNestedObjectsAndRanks(t *testing.T) {
	d := detect(t, "", `{
		"tags": [{"name": "a"}, {"name": "b"}, {"name": "c"}],
		"data": [{"t": "2026-01-01T00:00", "m": {"v": 1.5, "unit": "C"}}]}`)
	c := d.Candidates[0] // the list with time + value ranks first despite fewer rows
	assert.Equal(t, "data[*]", c.List)
	assert.Equal(t, "t", c.Time)
	assert.Equal(t, "date-iso", c.TimeFormat)
	assert.Equal(t, "m.v", c.Value)
	assert.Equal(t, "tags[*]", d.Candidates[1].List)
}

func TestDetectCSV(t *testing.T) {
	d := detect(t, "", "date,region,value\n2026-01-01,north,10\n2026-01-02,south,\n")
	c := d.Candidates[0]
	assert.Equal(t, "csv", d.Format)
	assert.Equal(t, "date", c.Time)
	assert.Equal(t, "value", c.Value)
	assert.Equal(t, 2, c.Rows)
}

func TestDetectErrors(t *testing.T) {
	_, err := declarative.Detect("json", []byte(`{"count": 3}`))
	assert.ErrorContains(t, err, "no lists of records")
	_, err = declarative.Detect("json", []byte(`<html>`))
	assert.ErrorContains(t, err, "not valid JSON")
}

// A spec assembled from a detection's suggestions normalizes the same body.
func TestDetectionSuggestionsNormalize(t *testing.T) {
	body := `{"items": [{"timestamp": "2026010100", "views": 120, "article": "A"},
		{"timestamp": "2026010100", "views": 7, "article": "B"}]}`
	c := detect(t, "json", body).Candidates[0]
	spec := &declarative.Spec{Name: "x", Response: declarative.ResponseSpec{
		Format: "json", List: c.List,
		Timestamp: declarative.FieldSpec{Path: c.Time, Format: c.TimeFormat},
		Value:     declarative.FieldSpec{Path: c.Value},
		Labels:    map[string]declarative.FieldSpec{"article": {Path: "article"}},
	}}
	var doc interface{}
	require.NoError(t, jsonUnmarshal(body, &doc))
	frames, err := declarative.NormalizeJSON(spec, doc)
	require.NoError(t, err)
	assert.Len(t, frames, 2) // one per article
}

func jsonUnmarshal(s string, v interface{}) error { return json.Unmarshal([]byte(s), v) }

func TestDetectYearsAndSuggestsSplitForInterleavedSeries(t *testing.T) {
	c := detect(t, "csv", "Source,Year,Mean\ngcag,2023,1.1\nGISTEMP,2023,1.2\ngcag,2022,0.9\nGISTEMP,2022,0.89\n").Candidates[0]
	assert.Equal(t, "Year", c.Time)
	assert.Equal(t, "year", c.TimeFormat)
	assert.Equal(t, "Mean", c.Value)
	assert.Equal(t, []string{"Source"}, c.Labels)

	single := detect(t, "json", `[{"year": 2020, "v": 1}, {"year": 2021, "v": 2}]`).Candidates[0]
	assert.Equal(t, "year", single.TimeFormat)
	assert.Empty(t, single.Labels, "no split when timestamps are unique")
}

func TestNormalizeCSVSplitsByLabel(t *testing.T) {
	spec := &declarative.Spec{Name: "temps", Response: declarative.ResponseSpec{
		Format:    "csv",
		Timestamp: declarative.FieldSpec{Path: "Year", Format: "year"},
		Value:     declarative.FieldSpec{Path: "Mean"},
		Labels:    map[string]declarative.FieldSpec{"source": {Path: "Source"}},
	}}
	frames, err := declarative.NormalizeCSV(spec, []byte("Source,Year,Mean\ngcag,2023,1.1\nGISTEMP,2023,1.2\ngcag,2022,0.9\n"))
	require.NoError(t, err)
	require.Len(t, frames, 2)
	assert.Equal(t, 2, frames[0].Fields[0].Len())
	assert.Equal(t, "gcag", frames[0].Fields[1].Labels["source"])

	spec.Response.Value.Path = "Avg"
	_, err = declarative.NormalizeCSV(spec, []byte("Source,Year,Mean\ngcag,2023,1.1\n"))
	assert.ErrorContains(t, err, "columns are: Source, Year, Mean")
}

func TestParseTimestampYear(t *testing.T) {
	for _, v := range []interface{}{"1850", 1850.0} {
		got, err := declarative.ParseTimestamp(v, "year")
		require.NoError(t, err)
		assert.Equal(t, 1850, got.Year())
	}
	_, err := declarative.ParseTimestamp("18500", "year")
	assert.Error(t, err)
}

func TestDetectSkipsDatastoreRowIDs(t *testing.T) {
	det, err := declarative.Detect("json", []byte(`{"result": {"records": [
		{"_id": 1, "date": "2026-01-01", "cases": "12"}, {"_id": 2, "date": "2026-01-02", "cases": "15"}]}}`))
	require.NoError(t, err)
	require.Equal(t, "cases", det.Candidates[0].Value)
}

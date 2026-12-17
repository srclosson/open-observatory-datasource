package declarative_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/srclosson/open-observatory-datasource/pkg/connectors/declarative"
)

func fixture() interface{} {
	var d interface{}
	json.Unmarshal([]byte(`{
      "features": [
        {"geometry": {"coordinates": [2.35, 48.85]}, "properties": {"mag": 3.1, "time": "2026-01-02T03:04:05Z"}},
        {"geometry": {"coordinates": [1.2, 45.5]}, "properties": {"mag": null, "time": "2026-01-03T00:00:00Z"}}
      ],
      "meta": {"count": 2}
    }`), &d)
	return d
}

func TestResolveIterate(t *testing.T) {
	got, err := declarative.Resolve(fixture(), "features[*].properties.mag")
	require.NoError(t, err)
	require.Len(t, got, 2)
}

func TestResolveIntIndex(t *testing.T) {
	got, err := declarative.Resolve(fixture(), "features[0].geometry.coordinates[1]")
	require.NoError(t, err)
	require.Len(t, got, 1)
}

func TestResolveMissingKeyNamesSegment(t *testing.T) {
	_, err := declarative.Resolve(fixture(), "features[*].properties.bogus")
	require.Error(t, err)
	require.Contains(t, err.Error(), "bogus")
	require.Contains(t, err.Error(), "mag") // names keys actually present
}

func TestResolveBadGrammar(t *testing.T) {
	_, err := declarative.Resolve(fixture(), "features[-1]")
	require.Error(t, err)
}

func TestResolveIndexOnlySegment(t *testing.T) {
	var d interface{}
	require.NoError(t, json.Unmarshal([]byte(`{"rows": [[1, "a"], [2, "b"]]}`), &d))

	got, err := declarative.Resolve(d, "rows[*].[0]")
	require.NoError(t, err)
	require.Equal(t, []interface{}{1.0, 2.0}, got)

	got, err = declarative.Resolve(d, "rows[0].[1]")
	require.NoError(t, err)
	require.Equal(t, []interface{}{"a"}, got)
}

func TestResolveIndexOnlyOutOfRange(t *testing.T) {
	var d interface{}
	require.NoError(t, json.Unmarshal([]byte(`{"rows": [[1]]}`), &d))

	_, err := declarative.Resolve(d, "rows[5].[0]")
	require.Error(t, err)
}

package declarative_test

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/srclosson/open-observatory-datasource/pkg/connectors/declarative"
)

const minimalYAML = `id: demo
base_url: https://demo.example.com/api
response:
  timestamp: {path: "data[*].t"}
  value: {path: "data[*].v"}
metadata:
  semantics: gauge
`

func TestValidateMinimalSpec(t *testing.T) {
	spec, err := declarative.LoadSpec(strings.NewReader(minimalYAML))
	require.NoError(t, err)
	require.NoError(t, spec.Validate())
}

func TestValidateUnknownFormat(t *testing.T) {
	yaml := `id: demo
base_url: https://demo.example.com/api
response:
  format: xml
  timestamp: {path: "data[*].t"}
  value: {path: "data[*].v"}
`
	_, err := declarative.LoadSpec(strings.NewReader(yaml))
	require.Error(t, err)
	require.Contains(t, err.Error(), "format")
}

func TestParseTimestamp(t *testing.T) {
	expected := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

	cases := []struct {
		v, format string
		want      time.Time
	}{
		{strconv.FormatInt(expected.Unix(), 10), "epoch", expected},
		{strconv.FormatInt(expected.UnixMilli(), 10), "epoch-ms", expected},
		{"2026-01-02T03:04:05Z", "date-iso", expected},
		{"2026-01-02", "date", time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)},
		{"2026-01-02T03:04:05Z", "", expected},                 // auto: date-iso first
		{strconv.FormatInt(expected.Unix(), 10), "", expected}, // auto: then epoch
	}
	for _, c := range cases {
		var v interface{}
		if f, err := strconv.ParseFloat(c.v, 64); err == nil {
			v = f
		} else {
			v = c.v
		}
		got, err := declarative.ParseTimestamp(v, c.format)
		require.NoError(t, err, "ParseTimestamp(%s, %q)", c.v, c.format)
		require.True(t, got.Equal(c.want), "ParseTimestamp(%s, %q) = %v, want %v", c.v, c.format, got, c.want)
	}

	_, err := declarative.ParseTimestamp("not-a-time", "")
	require.Error(t, err)
}

func TestValidateBadPathGrammar(t *testing.T) {
	yaml := `id: demo
base_url: https://demo.example.com/api
response:
  timestamp: {path: "data[*-"}
  value: {path: "data[*].v"}
`
	_, err := declarative.LoadSpec(strings.NewReader(yaml))
	require.Error(t, err)
	require.Contains(t, err.Error(), "data[*-")
}

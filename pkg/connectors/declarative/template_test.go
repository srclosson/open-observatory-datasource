package declarative_test

import (
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/srclosson/open-observatory-datasource/pkg/connectors"
	"github.com/srclosson/open-observatory-datasource/pkg/connectors/declarative"
	"github.com/stretchr/testify/require"
)

func TestExpandParamsAndMacros(t *testing.T) {
	tr := data.TimeRange{
		From: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		To:   time.Date(2026, 1, 8, 0, 0, 0, 0, time.UTC),
	}
	got, err := declarative.Expand("${city} $__from:yyyy-MM-dd/$__to:yyyy-MM-dd",
		map[string]string{"city": "paris"}, tr, connectors.Interval{})
	require.NoError(t, err)
	require.Equal(t, "paris 2026-01-01/2026-01-08", got)
}

func TestExpandUnknownTokenErrors(t *testing.T) {
	_, err := declarative.Expand("${nope}", nil, data.TimeRange{}, connectors.Interval{})
	require.Error(t, err)
	require.Contains(t, err.Error(), "nope")
}

package boc

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/srclosson/open-observatory-datasource/pkg/connectors"
)

func server(t *testing.T, paths *[]string) *Connector {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*paths = append(*paths, r.URL.RequestURI())
		switch r.URL.Path {
		case "/observations/FXUSDCAD,V39079/json":
			fmt.Fprint(w, `{"seriesDetail":{
			  "FXUSDCAD":{"label":"USD/CAD","metadata":{"unit":"Canadian dollars per US dollar","frequency":"Business daily"}},
			  "V39079":{"label":"Policy rate"}},
			 "observations":[{"d":"2026-11-02","FXUSDCAD":{"v":"1.40"},"V39079":{"v":""}},{"d":"2026-11-03","FXUSDCAD":{"v":"1.41"},"V39079":{"v":"2.25"}}]}`)
		case "/observations/group/FX_RATES_DAILY/json":
			fmt.Fprint(w, `{"groupDetail":{"label":"Daily"},"seriesDetail":{"FXEURCAD":{"label":"EUR/CAD"},"FXAUDCAD":{"label":"AUD/CAD"}},
			 "observations":[{"d":"2026-11-02","FXEURCAD":{"v":"1.6"},"FXAUDCAD":{"v":"0.9"}}]}`)
		case "/observations/NOPE/json":
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"message":"Series NOPE not found."}`)
		case "/lists/series/json":
			fmt.Fprint(w, `{"series":{"FXUSDCAD":{"label":"USD/CAD","description":"US dollar"},"V39079":{"label":"Target for the overnight rate","description":"policy rate"}}}`)
		case "/lists/groups/json":
			fmt.Fprint(w, `{"groups":{"FX_RATES_DAILY":{"label":"Daily exchange rates","description":"all currencies"}}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return NewWithBaseURL(srv.URL)
}

var nov = data.TimeRange{From: time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC), To: time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)}

func TestQuerySeriesAndGroups(t *testing.T) {
	var paths []string
	c := server(t, &paths)
	frames, err := c.Query(context.Background(), connectors.QueryParams{
		Params: map[string]string{"series": "FXUSDCAD, V39079, group:FX_RATES_DAILY"}, TimeRange: nov,
	}, connectors.ConnectorConfig{})
	require.NoError(t, err)
	assert.Equal(t, "/observations/FXUSDCAD,V39079/json?end_date=2026-11-27&start_date=2026-11-01", paths[0])
	names := []string{}
	for _, f := range frames {
		names = append(names, f.Name)
	}
	assert.Equal(t, []string{"USD/CAD", "Policy rate", "AUD/CAD", "EUR/CAD"}, names)
	assert.Equal(t, 2, frames[0].Rows())
	assert.Equal(t, 1, frames[1].Rows(), "empty values are skipped")
}

func TestQueryReportsValetMessage(t *testing.T) {
	var paths []string
	c := server(t, &paths)
	_, err := c.Query(context.Background(), connectors.QueryParams{Params: map[string]string{"series": "NOPE"}}, connectors.ConnectorConfig{})
	require.EqualError(t, err, "bank of canada: Series NOPE not found.")
}

func TestSearchCachesAndFindsGroups(t *testing.T) {
	var paths []string
	c := server(t, &paths)
	hits, err := c.Search(context.Background(), "daily")
	require.NoError(t, err)
	require.Len(t, hits, 1)
	assert.Equal(t, "group:FX_RATES_DAILY", hits[0].Value)
	hits, _ = c.Search(context.Background(), "overnight rate")
	require.Len(t, hits, 1)
	assert.Equal(t, "V39079", hits[0].Value)
	hits, _ = c.Search(context.Background(), "")
	assert.Equal(t, "FXUSDCAD", hits[0].Value)
	assert.Len(t, paths, 2, "lists are fetched once")
}

func TestParseDate(t *testing.T) {
	for in, want := range map[string]string{"2026-11-02": "2026-11-02", "2026-10": "2026-10-01", "2025": "2025-01-01", "2026Q3": "2026-07-01", "2026-Q1": "2026-01-01"} {
		got, err := ParseDate(in)
		require.NoError(t, err, in)
		assert.Equal(t, want, got.Format("2006-01-02"), in)
	}
}

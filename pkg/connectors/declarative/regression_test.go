package declarative_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/srclosson/open-observatory-datasource/pkg/connectors"
	"github.com/srclosson/open-observatory-datasource/pkg/connectors/declarative"
)

func TestParseTimestampAutoDetectsEpochMillis(t *testing.T) {
	want := time.Date(2025, 11, 26, 0, 0, 0, 0, time.UTC)

	got, err := declarative.ParseTimestamp(float64(want.UnixMilli()), "")
	require.NoError(t, err)
	require.True(t, want.Equal(got), "millis: got %v", got)

	got, err = declarative.ParseTimestamp(float64(want.Unix()), "")
	require.NoError(t, err)
	require.True(t, want.Equal(got), "seconds: got %v", got)
}

func rowSpec(ts, v string) *declarative.Spec {
	return &declarative.Spec{Name: "x", Response: declarative.ResponseSpec{
		Timestamp: declarative.FieldSpec{Path: ts, Format: "date"},
		Value:     declarative.FieldSpec{Path: v},
	}}
}

func TestNormalizeMisspelledKeyNamesPresentKeys(t *testing.T) {
	doc := map[string]interface{}{"time": []interface{}{"2026-01-01"}, "v": []interface{}{1.0}}
	_, err := declarative.NormalizeJSON(rowSpec("tme[*]", "v[*]"), doc)
	require.Error(t, err)
	require.Contains(t, err.Error(), `"tme"`)
	require.Contains(t, err.Error(), "time, v")
}

func TestNormalizeListModeSparseRowsAreNullButTyposFail(t *testing.T) {
	doc := map[string]interface{}{"items": []interface{}{
		map[string]interface{}{"ts": "2026-01-01", "v": 1.0},
		map[string]interface{}{"ts": "2026-01-02"},
	}}
	spec := rowSpec("ts", "v")
	spec.Response.List = "items[*]"
	frames, err := declarative.NormalizeJSON(spec, doc)
	require.NoError(t, err)
	require.Len(t, frames, 1)
	require.True(t, frames[0].Fields[1].NilAt(1))

	spec.Response.Value.Path = "vv"
	_, err = declarative.NormalizeJSON(spec, doc)
	require.Error(t, err)
	require.Contains(t, err.Error(), `"vv"`)
}

func TestNormalizeKeyWithNumericIndex(t *testing.T) {
	doc := map[string]interface{}{"series": []interface{}{map[string]interface{}{
		"t": []interface{}{"2026-01-01", "2026-01-02"},
		"v": []interface{}{1.0, 2.0},
	}}}
	frames, err := declarative.NormalizeJSON(rowSpec("series[0].t[*]", "series[0].v[*]"), doc)
	require.NoError(t, err)
	require.Len(t, frames, 1)
	require.Equal(t, 2, frames[0].Fields[0].Len())
}

func TestExpandIntervalRendersLikeGrafana(t *testing.T) {
	for d, want := range map[time.Duration]string{
		time.Hour:              "1h",
		30 * time.Second:       "30s",
		90 * time.Second:       "90s",
		48 * time.Hour:         "2d",
		500 * time.Millisecond: "500ms",
	} {
		got, err := declarative.Expand("$__interval", nil, data.TimeRange{}, connectors.Interval{Duration: d})
		require.NoError(t, err)
		require.Equal(t, want, got, "duration %v", d)
	}
}

const rowsResponse = "response: {format: json, list: 'items[*]', timestamp: {path: ts, format: epoch}, value: {path: v}}\n"

func newConnector(t *testing.T, specYAML string) *declarative.Connector {
	t.Helper()
	var spec declarative.Spec
	require.NoError(t, yaml.Unmarshal([]byte(specYAML), &spec))
	c, err := declarative.New(&spec)
	require.NoError(t, err)
	return c
}

type capture struct{ method, path, rawQuery, body string }

func captureServer(t *testing.T, got *capture) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		*got = capture{r.Method, r.URL.Path, r.URL.RawQuery, string(b)}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"items": [{"ts": 1767225600, "v": 1}]}`)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestQueryKeepsUndeclaredParamsOutOfQueryString(t *testing.T) {
	var got capture
	srv := captureServer(t, &got)
	c := newConnector(t, "id: leak\nname: Leak\nbase_url: "+srv.URL+"\nrequest: {path: '/a/${article}'}\n"+
		rowsResponse+"parameters: [{name: article, type: string, default: Main_Page}]\n")

	_, err := c.Query(context.Background(), connectors.QueryParams{
		Params: map[string]string{"article": "Grafana", "apiKey": "secret"},
	}, connectors.ConnectorConfig{})
	require.NoError(t, err)
	require.Equal(t, "/a/Grafana", got.path)
	require.Empty(t, got.rawQuery)
}

func TestQueryBodyUsesParameterDefaults(t *testing.T) {
	var got capture
	srv := captureServer(t, &got)
	c := newConnector(t, "id: body\nname: Body\nbase_url: "+srv.URL+"\n"+
		"request: {method: POST, path: /q, body: '{\"city\": \"${city}\"}'}\n"+
		rowsResponse+"parameters: [{name: city, type: string, default: paris}]\n")

	_, err := c.Query(context.Background(), connectors.QueryParams{}, connectors.ConnectorConfig{})
	require.NoError(t, err)
	require.Equal(t, http.MethodPost, got.method)
	require.Equal(t, `{"city": "paris"}`, got.body)
}

func TestQuerySendsDefaultUserAgent(t *testing.T) {
	var ua string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ua = r.Header.Get("User-Agent")
		fmt.Fprint(w, `{"items": [{"ts": 1767225600, "v": 1}]}`)
	}))
	t.Cleanup(srv.Close)
	c := newConnector(t, "id: ua\nname: UA\nbase_url: "+srv.URL+"\nrequest: {path: /q}\n"+rowsResponse)
	_, err := c.Query(context.Background(), connectors.QueryParams{}, connectors.ConnectorConfig{})
	require.NoError(t, err)
	require.Equal(t, declarative.UserAgent, ua)
}

func TestQueryPassesGrafanaInterval(t *testing.T) {
	var got capture
	srv := captureServer(t, &got)
	c := newConnector(t, "id: step\nname: Step\nbase_url: "+srv.URL+"\n"+
		"request: {path: /q, params: {step: '$__interval'}}\n"+rowsResponse)

	_, err := c.Query(context.Background(), connectors.QueryParams{
		Interval: connectors.Interval{Duration: 30 * time.Second},
	}, connectors.ConnectorConfig{})
	require.NoError(t, err)
	require.Equal(t, "step=30s", got.rawQuery)
}

func TestNormalizeSortsNewestFirstRows(t *testing.T) {
	doc := map[string]interface{}{"items": []interface{}{
		map[string]interface{}{"ts": "2026-01-03", "v": 3.0},
		map[string]interface{}{"ts": "2026-01-01", "v": 1.0},
		map[string]interface{}{"ts": "2026-01-02", "v": 2.0},
	}}
	spec := rowSpec("ts", "v")
	spec.Response.List = "items[*]"
	frames, err := declarative.NormalizeJSON(spec, doc)
	require.NoError(t, err)
	v0, _ := frames[0].Fields[1].ConcreteAt(0)
	v2, _ := frames[0].Fields[1].ConcreteAt(2)
	require.Equal(t, 1.0, v0)
	require.Equal(t, 3.0, v2)
}

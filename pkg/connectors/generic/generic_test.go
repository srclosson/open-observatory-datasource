package generic_test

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
	"github.com/srclosson/open-observatory-datasource/pkg/connectors/declarative"
	"github.com/srclosson/open-observatory-datasource/pkg/connectors/generic"
)

func jsonServer(t *testing.T, body string, gotPath *string) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if gotPath != nil {
			*gotPath = r.URL.RequestURI()
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func query(t *testing.T, c *generic.Connector, spec string, cfg connectors.ConnectorConfig) ([]*data.Frame, error) {
	return c.Query(context.Background(), connectors.QueryParams{Params: map[string]string{"spec": spec}}, cfg)
}

func TestGenericRunsYAMLSpec(t *testing.T) {
	srv := jsonServer(t, `{"values": [[1767225600, 7], [1767312000, 8]]}`, nil)
	spec := "base_url: " + srv.URL + "\nrequest: {path: /data}\n" +
		"response: {format: json, list: 'values[*]', timestamp: {path: '[0]', format: epoch}, value: {path: '[1]'}}\n"

	frames, err := query(t, generic.NewWithHTTPClient(srv.Client()), spec, connectors.ConnectorConfig{})
	require.NoError(t, err)
	require.Len(t, frames, 1)
	v1, err := frames[0].Fields[1].FloatAt(1)
	require.NoError(t, err)
	assert.Equal(t, float64(8), v1)
}

func TestGenericRunsJSONSpecFromEditor(t *testing.T) {
	var gotPath string
	srv := jsonServer(t, `{"items": [{"ts": "2026-01-01", "v": 3}]}`, &gotPath)
	spec := `{"baseUrl": "` + srv.URL + `", "request": {"path": "/q?day=$__from:yyyy-MM-dd&key=${apiKey}"},
		"response": {"format": "json", "list": "items[*]", "timestamp": {"path": "ts", "format": "date"}, "value": {"path": "v"}}}`

	frames, err := generic.NewWithHTTPClient(srv.Client()).Query(context.Background(), connectors.QueryParams{
		Params:    map[string]string{"spec": spec},
		TimeRange: data.TimeRange{From: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)},
	}, connectors.ConnectorConfig{SecureJSONData: map[string]string{"apiKey": "k1"}})
	require.NoError(t, err)
	require.Len(t, frames, 1)
	assert.Equal(t, "/q?day=2026-01-01&key=k1", gotPath)
	assert.Equal(t, "127.0.0.1:"+srv.URL[len("http://127.0.0.1:"):], frames[0].Name, "name defaults to the host")
}

func TestGenericBlocksInternalAddressesByDefault(t *testing.T) {
	srv := jsonServer(t, `{}`, nil)
	spec := `{"baseUrl": "` + srv.URL + `", "response": {"timestamp": {"path": "t"}, "value": {"path": "v"}}}`
	_, err := query(t, generic.New(), spec, connectors.ConnectorConfig{})
	assert.ErrorContains(t, err, "refusing to connect to 127.0.0.1")
}

func TestGenericSpecErrors(t *testing.T) {
	c := generic.New()
	_, err := query(t, c, "", connectors.ConnectorConfig{})
	assert.ErrorContains(t, err, "needs a URL")
	_, err = query(t, c, `{"baseUrl": "file:///etc/passwd", "response": {"timestamp": {"path": "t"}, "value": {"path": "v"}}}`, connectors.ConnectorConfig{})
	assert.ErrorContains(t, err, "absolute http(s) URL")
	_, err = c.Query(context.Background(), connectors.QueryParams{
		Params: map[string]string{"specUrl": "http://169.254.169.254/latest/meta-data"},
	}, connectors.ConnectorConfig{})
	assert.ErrorContains(t, err, "specUrl is not supported")
}

func TestSampleDetectsRows(t *testing.T) {
	srv := jsonServer(t, `{"items": [{"timestamp": "2026010100", "views": 5}]}`, nil)
	det, err := generic.NewWithHTTPClient(srv.Client()).Sample(context.Background(),
		&declarative.Spec{BaseURL: srv.URL, Request: declarative.RequestSpec{Path: "/x"}},
		connectors.ConnectorConfig{}, data.TimeRange{})
	require.NoError(t, err)
	assert.Equal(t, "items[*]", det.Candidates[0].List)
	assert.Equal(t, "views", det.Candidates[0].Value)
}

func TestSampleReportsHTTPErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "no such series", http.StatusNotFound)
	}))
	defer srv.Close()
	_, err := generic.NewWithHTTPClient(srv.Client()).Sample(context.Background(),
		&declarative.Spec{BaseURL: srv.URL}, connectors.ConnectorConfig{}, data.TimeRange{})
	assert.ErrorContains(t, err, "HTTP 404: no such series")
}

func TestSampleTruncatesLargeCSV(t *testing.T) {
	row := "2026-01-01,1\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/csv")
		fmt.Fprint(w, "date,v\n")
		for i := 0; i < (21<<20)/len(row); i++ {
			fmt.Fprint(w, row)
		}
	}))
	defer srv.Close()
	c := generic.NewWithHTTPClient(srv.Client())
	det, err := c.Sample(context.Background(), &declarative.Spec{BaseURL: srv.URL, Request: declarative.RequestSpec{Path: "/big.csv"}}, connectors.ConnectorConfig{}, data.TimeRange{})
	require.NoError(t, err)
	require.Equal(t, "csv", det.Format)
	require.Equal(t, "date", det.Candidates[0].Time)
}

package plugin

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/srclosson/open-observatory-datasource/pkg/connectors"
)

// fakeConnector records the params it was queried with.
type fakeConnector struct {
	id   string
	got  connectors.QueryParams
	cfg  connectors.ConnectorConfig
	fail bool
}

func (f *fakeConnector) ID() string { return f.id }
func (f *fakeConnector) Metadata() connectors.ConnectorMetadata {
	return connectors.ConnectorMetadata{ID: f.id}
}
func (f *fakeConnector) ValidateConfig(connectors.ConnectorConfig) error { return nil }
func (f *fakeConnector) HealthCheck(context.Context) (connectors.Health, error) {
	return connectors.Health{Status: "ok"}, nil
}
func (f *fakeConnector) DiscoverParameters(context.Context) []connectors.Parameter { return nil }
func (f *fakeConnector) DiscoverSeries(context.Context, connectors.QueryParams) ([]connectors.SeriesInfo, error) {
	return nil, nil
}
func (f *fakeConnector) RecommendPanels([]*data.Frame) []connectors.PanelHint { return nil }
func (f *fakeConnector) Query(_ context.Context, p connectors.QueryParams, cfg connectors.ConnectorConfig) ([]*data.Frame, error) {
	f.got, f.cfg = p, cfg
	if f.fail {
		return nil, errors.New("upstream exploded")
	}
	return []*data.Frame{data.NewFrame("x", data.NewField("Value", nil, []float64{1}))}, nil
}

func runQuery(t *testing.T, json string) backend.DataResponse {
	t.Helper()
	ds, err := NewDatasource(context.Background(), backend.DataSourceInstanceSettings{})
	require.NoError(t, err)
	from := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	resp, err := ds.(*Datasource).QueryData(context.Background(), &backend.QueryDataRequest{
		PluginContext: backend.PluginContext{DataSourceInstanceSettings: &backend.DataSourceInstanceSettings{
			DecryptedSecureJSONData: map[string]string{"apiKey": "k"},
		}},
		Queries: []backend.DataQuery{{
			RefID:     "A",
			JSON:      []byte(json),
			Interval:  30 * time.Second,
			TimeRange: backend.TimeRange{From: from, To: from.Add(time.Hour)},
		}},
	})
	require.NoError(t, err)
	return resp.Responses["A"]
}

func TestQueryDataRoutesToConnector(t *testing.T) {
	fake := &fakeConnector{id: "test-route"}
	connectors.Register(fake)

	res := runQuery(t, `{"connectorId": "test-route", "params": {"magnitude": "4.5"}}`)
	require.NoError(t, res.Error)
	require.Len(t, res.Frames, 1)
	require.Equal(t, "A", res.Frames[0].RefID)
	require.Equal(t, "4.5", fake.got.Params["magnitude"])
	require.Equal(t, 30*time.Second, fake.got.Interval.Duration)
	require.Equal(t, time.Hour, fake.got.TimeRange.To.Sub(fake.got.TimeRange.From))
	require.Equal(t, "k", fake.cfg.SecureJSONData["apiKey"])
}

func TestQueryDataErrors(t *testing.T) {
	connectors.Register(&fakeConnector{id: "test-fail", fail: true})
	for name, tc := range map[string]struct{ json, want string }{
		"bad json":        {`{`, "json unmarshal"},
		"no connector":    {`{}`, "no connector selected"},
		"unknown":         {`{"connectorId": "nope"}`, `unknown connector "nope"`},
		"connector error": {`{"connectorId": "test-fail"}`, "test-fail: upstream exploded"},
	} {
		t.Run(name, func(t *testing.T) {
			res := runQuery(t, tc.json)
			require.Error(t, res.Error)
			require.Contains(t, res.Error.Error(), tc.want)
		})
	}
}

func TestBuiltinsRegistered(t *testing.T) {
	RegisterBuiltins()
	for _, id := range []string{"usgs-earthquakes", "generic", "datacommons"} {
		_, ok := connectors.Get(id)
		require.True(t, ok, id)
	}
}

func TestQueryDataPassesFormSpecToConnector(t *testing.T) {
	fake := &fakeConnector{id: "test-spec"}
	connectors.Register(fake)
	res := runQuery(t, `{"connectorId": "test-spec", "params": {"a": "1"}, "spec": {"baseUrl": "https://x.org"}}`)
	require.NoError(t, res.Error)
	require.JSONEq(t, `{"baseUrl": "https://x.org"}`, fake.got.Params["spec"])
	require.Equal(t, "1", fake.got.Params["a"])
}

func TestCheckHealthDoesNotNeedTheGenericKey(t *testing.T) {
	d := &Datasource{}
	check := func(secure map[string]string) *backend.CheckHealthResult {
		res, err := d.CheckHealth(context.Background(), &backend.CheckHealthRequest{PluginContext: backend.PluginContext{
			DataSourceInstanceSettings: &backend.DataSourceInstanceSettings{JSONData: []byte(`{}`), DecryptedSecureJSONData: secure},
		}})
		require.NoError(t, err)
		return res
	}
	res := check(map[string]string{})
	assert.Equal(t, backend.HealthStatusOk, res.Status)
	assert.Contains(t, res.Message, "Data Commons key is not set")

	res = check(map[string]string{"dataCommonsApiKey": "k"})
	assert.Equal(t, backend.HealthStatusOk, res.Status)
	assert.NotContains(t, res.Message, "not set")
}

package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/srclosson/open-observatory-datasource/pkg/connectors/generic"
)

func callResource(t *testing.T, d *Datasource, method, path, body string) (int, map[string]any) {
	t.Helper()
	var res *backend.CallResourceResponse
	err := d.CallResource(context.Background(), &backend.CallResourceRequest{
		Method: method, Path: path, Body: []byte(body),
		PluginContext: backend.PluginContext{DataSourceInstanceSettings: &backend.DataSourceInstanceSettings{
			DecryptedSecureJSONData: map[string]string{"apiKey": "k1"},
		}},
	}, backend.CallResourceResponseSenderFunc(func(r *backend.CallResourceResponse) error { res = r; return nil }))
	require.NoError(t, err)
	var out map[string]any
	require.NoError(t, json.Unmarshal(res.Body, &out))
	return res.Status, out
}

func TestSampleResource(t *testing.T) {
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		fmt.Fprint(w, `{"items": [{"timestamp": "2026010100", "views": 5}]}`)
	}))
	defer srv.Close()
	d := &Datasource{generic: generic.NewWithHTTPClient(srv.Client())}

	status, out := callResource(t, d, http.MethodPost, "generic/sample",
		`{"spec": {"baseUrl": "`+srv.URL+`", "request": {"path": "/x?k=${apiKey}"}}}`)
	require.Equal(t, http.StatusOK, status, out)
	assert.Equal(t, "k=k1", gotQuery)
	cands := out["candidates"].([]any)
	assert.Equal(t, "items[*]", cands[0].(map[string]any)["list"])
}

func TestSampleResourceErrors(t *testing.T) {
	d := &Datasource{generic: generic.New()}
	status, out := callResource(t, d, http.MethodPost, "generic/sample", `{"spec": {"baseUrl": "http://127.0.0.1:1"}}`)
	assert.Equal(t, http.StatusBadRequest, status)
	assert.Contains(t, out["message"], "refusing to connect")

	status, _ = callResource(t, d, http.MethodPost, "generic/sample", `not json`)
	assert.Equal(t, http.StatusBadRequest, status)
	status, _ = callResource(t, d, http.MethodGet, "generic/sample", ``)
	assert.Equal(t, http.StatusMethodNotAllowed, status)
	status, _ = callResource(t, d, http.MethodPost, "nope", `{}`)
	assert.Equal(t, http.StatusNotFound, status)
}

func TestImportResourceConvertsYAML(t *testing.T) {
	d := &Datasource{generic: generic.New()}
	status, out := callResource(t, d, http.MethodPost, "generic/import", `{"yaml": "base_url: https://api.example.org\nresponse:\n  list: items[*]\n  timestamp: {path: ts, format: date}\n  value: {path: v}\n"}`)
	require.Equal(t, http.StatusOK, status, out)
	assert.Equal(t, "https://api.example.org", out["baseUrl"])
	resp := out["response"].(map[string]any)
	assert.Equal(t, "items[*]", resp["list"])
	assert.Equal(t, map[string]any{"path": "ts", "format": "date"}, resp["timestamp"])
}

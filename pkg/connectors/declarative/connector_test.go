package declarative_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/srclosson/open-observatory-datasource/pkg/connectors"
	"github.com/srclosson/open-observatory-datasource/pkg/connectors/declarative"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestConnectorEndToEndAgainstMockServer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1/forecast", r.URL.Path)
		require.Equal(t, "paris", r.URL.Query().Get("city"))
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"items": [{"ts": 1767225600, "v": 4.2}, {"ts": 1767312000, "v": null}]}`)
	}))
	defer srv.Close()

	specYAML := "id: mock\nname: Mock\nbase_url: " + srv.URL + "\n" +
		"request: {path: /v1/forecast, params: {city: '${city}'}}\n" +
		"response: {format: json, list: 'items[*]', timestamp: {path: ts, format: epoch}, value: {path: v}}\n" +
		"metadata: {semantics: gauge}\nparameters: [{name: city, type: string, default: 'paris'}]\n"
	var spec declarative.Spec
	require.NoError(t, yaml.Unmarshal([]byte(specYAML), &spec))

	c, err := declarative.New(&spec)
	require.NoError(t, err)

	frames, err := c.Query(context.Background(), connectors.QueryParams{
		ConnectorID: "mock",
		Params:      map[string]string{"city": "paris"},
		TimeRange:   data.TimeRange{From: time.Unix(1767225600, 0), To: time.Unix(1767484800, 0)},
	}, connectors.ConnectorConfig{})
	require.NoError(t, err)
	require.Len(t, frames, 1)

	// Testing the requirement that nulls are correctly identified.
	// Note: Using NilAt as per SDK v0.302.0 requirements identified in previous task.
	// Row 0 has v=4.2 (not nil), row 1 has v=null (nil).
	require.False(t, frames[0].Fields[1].NilAt(0))
	require.True(t, frames[0].Fields[1].NilAt(1))
}

func TestConnectorQueryCSVFormat(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/csv")
		fmt.Fprint(w, "ts,v\n2026-01-01,10\n2026-01-02,\n")
	}))
	defer srv.Close()

	specYAML := "id: mockcsv\nname: MockCSV\nbase_url: " + srv.URL + "\n" +
		"request: {path: /data}\n" +
		"response: {format: csv, timestamp: {path: ts, format: date}, value: {path: v}}\n" +
		"metadata: {semantics: gauge}\n"
	var spec declarative.Spec
	require.NoError(t, yaml.Unmarshal([]byte(specYAML), &spec))

	c, err := declarative.New(&spec)
	require.NoError(t, err)

	frames, err := c.Query(context.Background(), connectors.QueryParams{
		ConnectorID: "mockcsv",
		Params:      map[string]string{},
		TimeRange:   data.TimeRange{From: time.Unix(1767225600, 0), To: time.Unix(1767484800, 0)},
	}, connectors.ConnectorConfig{})
	require.NoError(t, err)
	require.Len(t, frames, 1)
	require.False(t, frames[0].Fields[1].NilAt(0))
	require.True(t, frames[0].Fields[1].NilAt(1))
}

func TestConnectorQueryUserParamsOverrideSpecParams(t *testing.T) {
	var gotCity string
	var cityCount int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCity = r.URL.Query().Get("city")
		cityCount = len(r.URL.Query()["city"])
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"items": [{"ts": 1767225600, "v": 4.2}]}`)
	}))
	defer srv.Close()

	specYAML := "id: mockoverride\nname: Mock\nbase_url: " + srv.URL + "\n" +
		"request: {path: /v1/forecast, params: {city: 'london'}}\n" +
		"response: {format: json, list: 'items[*]', timestamp: {path: ts, format: epoch}, value: {path: v}}\n" +
		"metadata: {semantics: gauge}\n"
	var spec declarative.Spec
	require.NoError(t, yaml.Unmarshal([]byte(specYAML), &spec))

	c, err := declarative.New(&spec)
	require.NoError(t, err)

	frames, err := c.Query(context.Background(), connectors.QueryParams{
		ConnectorID: "mockoverride",
		Params:      map[string]string{"city": "paris"},
		TimeRange:   data.TimeRange{From: time.Unix(1767225600, 0), To: time.Unix(1767484800, 0)},
	}, connectors.ConnectorConfig{})
	require.NoError(t, err)
	require.Len(t, frames, 1)
	require.Equal(t, "paris", gotCity)
	require.Equal(t, 1, cityCount)
}

func TestConnectorQueryUsesSpecParameterDefaults(t *testing.T) {
	var gotPath, gotCity string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotCity = r.URL.Query().Get("city")
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"items": [{"ts": 1767225600, "v": 4.2}]}`)
	}))
	defer srv.Close()

	specYAML := "id: mockdefaults\nname: Mock\nbase_url: " + srv.URL + "\n" +
		"request: {path: '/v1/${city}', params: {city: '${city}'}}\n" +
		"response: {format: json, list: 'items[*]', timestamp: {path: ts, format: epoch}, value: {path: v}}\n" +
		"metadata: {semantics: gauge}\n" +
		"parameters: [{name: city, type: string, default: 'paris'}]\n"
	var spec declarative.Spec
	require.NoError(t, yaml.Unmarshal([]byte(specYAML), &spec))

	c, err := declarative.New(&spec)
	require.NoError(t, err)

	frames, err := c.Query(context.Background(), connectors.QueryParams{
		ConnectorID: "mockdefaults",
		Params:      map[string]string{},
		TimeRange:   data.TimeRange{From: time.Unix(1767225600, 0), To: time.Unix(1767484800, 0)},
	}, connectors.ConnectorConfig{})
	require.NoError(t, err)
	require.Len(t, frames, 1)
	// No user params: the spec's parameter default "paris" fills ${city}
	// in both the path and the query.
	require.Equal(t, "/v1/paris", gotPath)
	require.Equal(t, "paris", gotCity)
}

func TestRegisterFromDirDuplicateErrors(t *testing.T) {
	connectors.Reset()
	defer connectors.Reset()

	dir := t.TempDir()
	spec := func(id string) string {
		return "id: " + id + "\nname: Dup\nbase_url: https://example.org\n" +
			"request: {path: /x}\n" +
			"response: {format: json, timestamp: {path: ts}, value: {path: v}}\n"
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.yml"), []byte(spec("dup")), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "b.yml"), []byte(spec("dup")), 0o644))

	err := declarative.RegisterFromDir(dir)
	require.Error(t, err)
	require.Contains(t, err.Error(), "dup")
}

func TestShippedYAMLsLoad(t *testing.T) {
	for _, name := range []string{"open-meteo.yml", "wikipedia-pageviews.yml"} {
		t.Run(name, func(t *testing.T) {
			f, err := os.Open(filepath.Join("..", "..", "..", "connectors", name))
			require.NoError(t, err)
			defer f.Close()
			spec, err := declarative.LoadSpec(f)
			require.NoError(t, err)
			require.NotEmpty(t, spec.ID)
		})
	}
}

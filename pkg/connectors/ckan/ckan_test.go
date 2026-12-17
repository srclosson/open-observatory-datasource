package ckan

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/srclosson/open-observatory-datasource/pkg/connectors/generic"
)

func TestSearchKeepsReadableEnglishFiles(t *testing.T) {
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		require.Equal(t, "/data/api/3/action/package_search", r.URL.Path)
		fmt.Fprint(w, `{"success":true,"result":{"results":[
		 {"id":"d1","name":"fires","title":"Fires","title_translated":{"en":"Wildfires","fr":"Feux"},"organization":{"title":"NRCan"},"resources":[
		   {"id":"r1","name":"Fires EN","format":"CSV","url":"https://x.example/fires.csv","language":["en"]},
		   {"id":"r2","name":"Feux FR","format":"CSV","url":"https://x.example/feux.csv","language":["fr"]},
		   {"id":"r3","name_translated":{"en":"Table"},"format":"xlsx","url":"https://x.example/t.xlsx","datastore_active":"True"},
		   {"id":"r4","name":"Map","format":"HTML","url":"https://x.example/map","datastore_active":"false"}]},
		 {"id":"d2","title":"Only PDFs","resources":[{"id":"p","format":"PDF","url":"https://x.example/a.pdf"}]},
		 {"id":"d3","title":"Québec","resources":[{"id":"q","name":"Données","format":"csv","url":"https://x.example/q.csv","language":"fr"}]}]}}`)
	}))
	defer srv.Close()
	c := NewWithClient(srv.Client(), generic.New())

	ds, err := c.Search(context.Background(), srv.URL+"/data/", "wild fire")
	require.NoError(t, err)
	assert.Contains(t, gotQuery, "q=wild+fire&rows=25")
	assert.Contains(t, gotQuery, "fq=res_format")
	require.Len(t, ds, 2)
	assert.Equal(t, "Wildfires", ds[0].Title)
	assert.Equal(t, "NRCan", ds[0].Organization)
	require.Len(t, ds[0].Resources, 2)
	assert.Equal(t, "https://x.example/fires.csv", ds[0].Resources[0].URL)
	assert.Equal(t, srv.URL+"/data/api/3/action/datastore_search?resource_id=r3&limit=10000&sort=_id%20desc", ds[0].Resources[1].URL)
	assert.Equal(t, "Table", ds[0].Resources[1].Name)
	assert.Equal(t, "Données", ds[1].Resources[0].Name, "French-only catalogs keep their files")
}

func TestSearchErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<html>not ckan</html>`)
	}))
	defer srv.Close()
	c := NewWithClient(srv.Client(), generic.New())
	_, err := c.Search(context.Background(), srv.URL, "x")
	assert.ErrorContains(t, err, "doesn't look like a CKAN catalog")
	_, err = c.Search(context.Background(), "ftp://x", "x")
	assert.ErrorContains(t, err, "absolute http(s) URL")

	_, err = New().Search(context.Background(), "http://127.0.0.1:1", "x")
	assert.ErrorContains(t, err, "refusing to connect")
}

func TestNormalizeFormat(t *testing.T) {
	for in, want := range map[string]string{"csv": "CSV", " .json": "JSON", "http://publications.europa.eu/resource/authority/file-type/CSV": "CSV", "GeoJSON": "GEOJSON"} {
		assert.Equal(t, want, normalizeFormat(in), in)
	}
}
